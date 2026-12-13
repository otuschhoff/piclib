//go:build statisticsbrowser

package statistics_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/source"
	"github.com/otuschhoff/piclib/internal/statistics/testfixture"
	"github.com/otuschhoff/piclib/internal/storage"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestRealBrowserProductionScale(t *testing.T) {
	if os.Getenv("PICLIB_SCALE_BROWSER") != "1" {
		t.Skip("set PICLIB_SCALE_BROWSER=1 for physical 20k/30k and 100k/150k production acceptance")
	}
	for _, count := range []int{20_000, 100_000} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			library, root, verify := productionScaleFixture(t, count)
			start := time.Now()
			server := testutil.StartRuntimeAt(t, library, "--server")
			t.Cleanup(func() {
				if t.Failed() {
					for _, line := range strings.Split(server.Output(), "\n") {
						if strings.Contains(line, "catalog API failed") {
							t.Log(line)
						}
					}
				}
			})
			access := server.Access(t)
			startup := time.Since(start)
			client := testutil.PairRuntime(t, access)
			password := "Isolated-scale-" + rand.Text()
			body, err := json.Marshal(runtimehost.PasswordSetup{Password: password})
			if err != nil {
				t.Fatal(err)
			}
			response := client.Request(t, "POST", "/api/v1/account/setup", string(body), 200)
			if err := response.Body.Close(); err != nil {
				t.Fatal(err)
			}
			fixture := struct {
				URL                string           `json:"url"`
				Scenario           string           `json:"scenario"`
				NavigationAccounts []browserAccount `json:"navigationAccounts"`
				InitialRoot        string           `json:"initialRoot"`
				Scale              int              `json:"scale"`
			}{
				URL: client.URL, Scenario: "scale", InitialRoot: root, Scale: count,
				NavigationAccounts: []browserAccount{{Username: "owner", Password: password, Role: "owner"}},
			}
			body, err = json.Marshal(fixture)
			if err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(t.TempDir(), "fixture.json")
			if err := os.WriteFile(config, body, 0600); err != nil {
				t.Fatal(err)
			}
			runBrowser(t, "scale", config)
			rss, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(server.PID())).Output()
			if err != nil {
				t.Fatal(err)
			}
			kib, err := strconv.ParseInt(strings.TrimSpace(string(rss)), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			server.Signal(t, os.Interrupt)
			server.Wait(t)
			verify()
			t.Logf("warm existing catalog: photos=%d files=%d physical_ORF=16 generated_JPEG=%d startup=%s idle_backend_RSS=%.1fMiB", count, count+count/2, count+count/2-16, startup, float64(kib)/1024)
			if startup > 3*time.Second {
				t.Errorf("existing-catalog startup %s exceeds 3s", startup)
			}
			if kib > 250*1024 {
				t.Errorf("idle backend RSS %.1fMiB exceeds 250MiB", float64(kib)/1024)
			}
		})
	}
}

func productionScaleFixture(t *testing.T, count int) (string, string, func()) {
	t.Helper()
	ctx := t.Context()
	library := filepath.Join(t.TempDir(), "library")
	store, err := catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "generated-scale-originals")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := source.Authorize(directory, library)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(testutil.NativeFixture(t, "olympus-em5.orf"))
	if err != nil {
		t.Fatal(err)
	}
	pixels := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			pixels.SetRGBA(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 5), B: 100, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, pixels, nil); err != nil {
		t.Fatal(err)
	}
	jpegBytes := encoded.Bytes()
	db, err := storage.Open(filepath.Join(library, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := testfixture.Populate(ctx, db, count); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `
UPDATE file_instances SET root_id=1,status='present';
DELETE FROM authorized_roots WHERE root_id=2;
DELETE FROM roots WHERE id=2;
UPDATE representations SET width=64,height=48;`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE roots SET kind='reference',path=?,case_sensitive=? WHERE id=1`, root.Path, root.CaseSensitive); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE authorized_roots SET device=?,inode=? WHERE root_id=1`, fmt.Sprint(root.Identity.Device), fmt.Sprint(root.Identity.Inode)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE representations SET role='rendered',format='jpeg' WHERE id>?`, count); err != nil {
		t.Fatal(err)
	}
	fileStatement, err := tx.PrepareContext(ctx, `UPDATE file_instances SET relative_path=?,path_key=?,size_bytes=?,modified_ns=? WHERE id=?`)
	if err != nil {
		t.Fatal(err)
	}
	defer fileStatement.Close()
	observationStatement, err := tx.PrepareContext(ctx, `UPDATE file_observations SET device=?,inode=?,birth=?,signature=?,sha256=?,pipeline=?,extraction=? WHERE file_id=?`)
	if err != nil {
		t.Fatal(err)
	}
	defer observationStatement.Close()
	type original struct {
		name     string
		hash     [32]byte
		modified int64
	}
	originals := make([]original, 0, count+count/2)
	directoryCounts := map[string]int{}
	for id := 1; id <= count*2; id++ {
		if id > count && (id-count)%2 != 0 {
			continue
		}
		data, format, width, height := jpegBytes, "jpeg", 64, 48
		if id > count && id <= count+32 {
			data, format, width, height = raw, "orf", 0, 0
			if _, err := tx.ExecContext(ctx, `UPDATE representations SET role='raw',format='orf',width=0,height=0 WHERE id=?`, id); err != nil {
				t.Fatal(err)
			}
		}
		group := fmt.Sprintf("%03d", (id-1)/1000)
		if directoryCounts[group] == 0 {
			if err := os.Mkdir(filepath.Join(directory, group), 0700); err != nil {
				t.Fatal(err)
			}
		}
		directoryCounts[group]++
		name := fmt.Sprintf("%s/photo-%06d.%s", group, id, format)
		if err := os.WriteFile(filepath.Join(directory, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		signature, err := root.Inspect(name)
		if err != nil {
			t.Fatal(err)
		}
		signatureJSON, err := json.Marshal(signature)
		if err != nil {
			t.Fatal(err)
		}
		extractionJSON, err := json.Marshal(catalog.Extraction{Format: format, Width: width, Height: height, Metadata: json.RawMessage(`{"tags":{}}`)})
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(data)
		if _, err := fileStatement.ExecContext(ctx, name, name, len(data), signature.Modified, id); err != nil {
			t.Fatal(err)
		}
		_, err = observationStatement.ExecContext(ctx,
			fmt.Sprint(signature.Identity.Device), fmt.Sprint(signature.Identity.Inode), fmt.Sprint(signature.Birth),
			string(signatureJSON), fmt.Sprintf("%x", hash), catalog.ScanPipeline, string(extractionJSON), id)
		if err != nil {
			t.Fatal(err)
		}
		originals = append(originals, original{name: name, hash: hash, modified: signature.Modified})
	}
	if err := errors.Join(tx.Commit(), fileStatement.Close(), observationStatement.Close()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Complete first-time projection upkeep before timing an existing catalog.
	store, err = catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthorizedRoot(ctx, "1"); err != nil {
		t.Fatal("physical fixture root:", err)
	}
	page, err := store.Browse(ctx, catalog.BrowseQuery{Sort: "added", Direction: "asc", Limit: 200})
	if err != nil || page.Total != count || len(page.Items) != 200 {
		t.Fatal("physical fixture browsing:", page.Total, len(page.Items), err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	return library, "1", func() {
		entries, err := os.ReadDir(directory)
		if err != nil || len(entries) != len(directoryCounts) {
			t.Fatal("production scale gate changed the physical source inventory")
		}
		for group, count := range directoryCounts {
			entries, err := os.ReadDir(filepath.Join(directory, group))
			if err != nil || len(entries) != count {
				t.Fatal("production scale gate changed a physical source directory")
			}
		}
		for _, before := range originals {
			path := filepath.Join(directory, before.name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if sha256.Sum256(data) != before.hash || info.ModTime().UnixNano() != before.modified {
				t.Fatal("production scale gate changed a physical original")
			}
		}
	}
}
