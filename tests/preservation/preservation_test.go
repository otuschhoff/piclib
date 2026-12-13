//go:build preservation

package preservation_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/preservation"
	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/testutil"
)

func TestSameExecutableOfflineBackupAndPortableRestore(t *testing.T) {
	binary := os.Getenv("PICLIB_TEST_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("fresh native executable required")
	}
	directory := filepath.Join(t.TempDir(), "owned")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(directory, "synthetic.jpg")
	file, err := os.Create(original)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(file, image.NewRGBA(image.Rect(0, 0, 24, 16)), nil); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	bytes, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bytes)
	hash := hex.EncodeToString(sum[:])
	server := testutil.StartRuntime(t, "--server", "--authorize-root="+directory)
	client := testutil.PairRuntime(t, server.Access(t))
	read := func(route string, value any) {
		t.Helper()
		response := client.Request(t, "GET", route, "", 200)
		defer response.Body.Close()
		if err := json.NewDecoder(response.Body).Decode(value); err != nil {
			t.Fatal(err)
		}
	}
	post := func(route string, input, output any) {
		t.Helper()
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		response := client.Request(t, "POST", route, string(data), 200)
		defer response.Body.Close()
		if output != nil {
			if err := json.NewDecoder(response.Body).Decode(output); err != nil {
				t.Fatal(err)
			}
		}
	}
	var roots runtimehost.RootList
	read("/api/v1/roots", &roots)
	if len(roots.Roots) != 1 {
		t.Fatal("owned source grant missing")
	}
	var scan runtimehost.JobDTO
	post("/api/v1/scans/start", runtimehost.ScanCommand{RootID: roots.Roots[0].ID, RequestKey: "offline-preservation-owned-fixture"}, &scan)
	deadline := time.Now().Add(15 * time.Second)
	for {
		var detail runtimehost.JobDetail
		read("/api/v1/jobs/"+scan.ID, &detail)
		if detail.Job.State == "completed" {
			break
		}
		if time.Now().After(deadline) || detail.Job.State == "failed" {
			t.Fatal("owned source scan failed", detail)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var page runtimehost.BrowseResult
	read("/api/v1/library/browse", &page)
	if len(page.Items) != 1 {
		t.Fatal("owned catalog fixture missing", page)
	}
	photo := page.Items[0]
	var portable runtimehost.PortableExportDTO
	post("/api/v1/preservation/exports", runtimehost.PortableExportCommand{RequestID: uuid.NewString(), Photos: []string{photo.ID}, Scope: "all", Comments: true, History: true, Albums: true, Relationships: true, OriginalMetadataConsent: true}, &portable)
	deadline = time.Now().Add(15 * time.Second)
	for {
		read("/api/v1/preservation/exports/"+portable.ID, &portable)
		settled := portable.State == "completed"
		for _, job := range portable.Jobs {
			if job.State != "completed" {
				settled = false
			}
			if job.Failed != 0 {
				t.Fatal("portable job failed", job)
			}
		}
		if settled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("portable job did not settle", portable)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var backup runtimehost.PreservationDTO
	post("/api/v1/preservation/backup", runtimehost.BackupCommand{Consent: true}, &backup)
	save := func(route, name string) string {
		t.Helper()
		response := client.Request(t, "GET", route, "", 200)
		defer response.Body.Close()
		path := filepath.Join(t.TempDir(), name)
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(file, response.Body); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	portableArchive := save("/api/v1/preservation/exports/"+portable.ID+"/download", "portable.tar.gz")
	backupArchive := save("/api/v1/preservation/backups/"+backup.ID, "backup.tar.gz")
	var watermark preservation.Manifest
	if err := json.Unmarshal([]byte(backup.Manifest), &watermark); err != nil {
		t.Fatal(err)
	}
	watermark.HighWater.Photos = 1000
	watermarkPath := filepath.Join(t.TempDir(), "retained-manifest.json")
	data, err := json.Marshal(watermark)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(watermarkPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"backup", "portable"} {
		t.Run(kind, func(t *testing.T) {
			library := filepath.Join(t.TempDir(), "restored")
			args := []string{"--library=" + library, "--restore-watermark=" + watermarkPath}
			originals := filepath.Join(t.TempDir(), "originals")
			if kind == "backup" {
				args = append(args, "--restore-backup="+backupArchive)
			} else {
				args = append(args, "--restore-portable="+portableArchive, "--restore-originals="+originals)
			}
			output, err := exec.Command(binary, args...).CombinedOutput()
			if err != nil {
				t.Fatalf("same executable offline %s: %v: %s", kind, err, output)
			}
			var report preservation.Manifest
			if err := json.Unmarshal(output, &report); err != nil {
				t.Fatalf("offline restore report: %v: %s", err, output)
			}
			if report.Library != watermark.Library {
				t.Fatal("library identity lost")
			}
			store, err := catalog.Open(context.Background(), library)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			id, err := catalog.ParseID(photo.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Photo(context.Background(), id); err != nil {
				t.Fatal("photo identity lost", err)
			}
			next, err := store.CreatePhoto(context.Background(), "After offline restoration")
			if err != nil || next.ID != "z9" {
				t.Fatal("retained higher watermark ignored", next, err)
			}
			grants, err := store.AuthorizedRoots(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			for _, grant := range grants {
				if grant.Active {
					t.Fatal("restored archive authorized external read root")
				}
			}
			if kind == "portable" {
				path := filepath.Join(originals, "root-"+roots.Roots[0].ID, photo.FileID+".jpeg")
				copied, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				got := sha256.Sum256(copied)
				if hex.EncodeToString(got[:]) != hash {
					t.Fatal("portable original bytes changed")
				}
			}
			if output, err := exec.Command(binary, args...).CombinedOutput(); err == nil {
				t.Fatal("offline restore overwrote existing library", string(output))
			}
		})
	}
}
