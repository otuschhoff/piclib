//go:build apple

package apple_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/importers/apple"
	"github.com/otuschhoff/piclib/internal/storage"
)

func packageHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	hashes := map[string]string{}
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(data)
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		hashes[relative] = hex.EncodeToString(hash[:])
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return hashes
}

func TestPackagedAppleInspection(t *testing.T) {
	binary := os.Getenv("PICLIB_TEST_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("PICLIB_TEST_BINARY must identify the freshly built executable")
	}
	for _, withCatalog := range []bool{false, true} {
		name := "incomplete"
		if withCatalog {
			name = "unknown-schema"
		}
		t.Run(name, func(t *testing.T) {
			source := filepath.Join(t.TempDir(), "synthetic.photoslibrary")
			if err := os.MkdirAll(filepath.Join(source, "originals"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(source, "originals", "fixture.jpg"), []byte("synthetic original"), 0o400); err != nil {
				t.Fatal(err)
			}
			if withCatalog {
				db, err := storage.Open(filepath.Join(source, "catalog.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec("CREATE TABLE synthetic_not_an_apple_schema(id INTEGER PRIMARY KEY, caption TEXT); INSERT INTO synthetic_not_an_apple_schema VALUES(1,'PRIVATE SYNTHETIC ROW')"); err != nil {
					db.Close()
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			before := packageHashes(t, source)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "--inspect-apple="+source, "--apple-closed-copy")
			home := t.TempDir()
			staging := t.TempDir()
			cmd.Env = append(os.Environ(), "HOME="+home, "TMPDIR="+staging)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			output, err := cmd.Output()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 2 {
				t.Fatalf("unsupported inspection must exit 2: %v\n%s\n%s", err, output, stderr.String())
			}
			var report apple.Report
			if err := json.Unmarshal(output, &report); err != nil {
				t.Fatal(err)
			}
			expected := "incomplete-package"
			if withCatalog {
				expected = "unsupported-schema"
			}
			if report.Status != expected || !report.SourceUnchanged || report.ExpectedAssets != nil || len(report.Coverage) != 14 {
				t.Fatalf("false success: %+v", report)
			}
			if strings.Contains(string(output), "PRIVATE SYNTHETIC ROW") || strings.Contains(stderr.String(), "initializing native desktop host") {
				t.Fatal("inspection exposed catalog rows or initialized Wails")
			}
			if !reflect.DeepEqual(before, packageHashes(t, source)) {
				t.Fatal("source file set/bytes changed")
			}
			entries, err := os.ReadDir(staging)
			if err != nil || len(entries) != 0 {
				t.Fatalf("private staging files leaked: %v %v", entries, err)
			}
			entries, err = os.ReadDir(home)
			if err != nil || len(entries) != 0 {
				t.Fatalf("standalone inspection created application state: %v %v", entries, err)
			}
			for _, args := range [][]string{{"--inspect-apple=" + source}, {"--inspect-apple=" + source, "--apple-closed-copy", "--server"}} {
				bad := exec.CommandContext(ctx, binary, args...)
				var rejected bytes.Buffer
				bad.Stdout, bad.Stderr = &rejected, &rejected
				if err := bad.Run(); err == nil || !strings.Contains(rejected.String(), "standalone") {
					t.Fatalf("unsafe options accepted: %v %s", err, rejected.String())
				}
			}
		})
	}
}
