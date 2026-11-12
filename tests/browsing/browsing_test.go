//go:build browsing

package browsing_test

import (
	"crypto/sha256"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"piclib/internal/runtimehost"
	"piclib/internal/testutil"
)

func TestNativeProductionReferenceLibrary(t *testing.T) {
	fixtures := os.Getenv("PICLIB_NATIVE_FIXTURES")
	if fixtures == "" {
		t.Fatal("explicit licensed fixture directory required")
	}
	source := filepath.Join(t.TempDir(), "photos")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one.jpg", "two.jpg"} {
		file, err := os.Create(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := jpeg.Encode(file, image.NewRGBA(image.Rect(0, 0, 64, 48)), nil); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(testutil.NativeFixture(t, "olympus-em5.orf"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "licensed-olympus.orf"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	type fingerprint struct {
		Hash     [32]byte
		Modified time.Time
	}
	inspect := func() map[string]fingerprint {
		result := make(map[string]fingerprint)
		entries, err := os.ReadDir(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			data, err := os.ReadFile(filepath.Join(source, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			info, err := entry.Info()
			if err != nil {
				t.Fatal(err)
			}
			result[entry.Name()] = fingerprint{sha256.Sum256(data), info.ModTime()}
		}
		return result
	}
	before := inspect()
	server := testutil.StartRuntime(t, "--server", "--authorize-root="+source)
	client := testutil.PairRuntime(t, server.Access(t))
	response := client.Request(t, "GET", "/api/v1/roots", "", 200)
	var roots runtimehost.RootList
	if err := json.NewDecoder(response.Body).Decode(&roots); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(roots.Roots) != 1 {
		t.Fatalf("roots: %+v", roots)
	}
	command, _ := json.Marshal(runtimehost.ScanCommand{RootID: roots.Roots[0].ID, RequestKey: "native-production-library"})
	response = client.Request(t, "POST", "/api/v1/scans/start", string(command), 200)
	var job runtimehost.JobDTO
	if err := json.NewDecoder(response.Body).Decode(&job); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	deadline := time.Now().Add(20 * time.Second)
	for {
		response = client.Request(t, "GET", "/api/v1/scans", "", 200)
		var runs runtimehost.ScanList
		if err := json.NewDecoder(response.Body).Decode(&runs); err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		var run runtimehost.ScanDTO
		for _, candidate := range runs.Scans {
			if candidate.ID == job.ID {
				run = candidate
			}
		}
		if run.State == "completed" {
			if run.Cataloged != 3 {
				t.Fatalf("fixture scan: %+v", run)
			}
			break
		}
		if time.Now().After(deadline) || run.State == "failed" {
			t.Fatalf("fixture scan did not complete: %+v", run)
		}
		time.Sleep(25 * time.Millisecond)
	}
	server.Signal(t, os.Interrupt)
	server.Wait(t)
	native := testutil.StartRuntime(t, "--mode=desktop", "--library="+server.Library, "--library-smoke-test")
	native.WaitFor(t, "PICLIB_LIBRARY_COMPLETE")
	native.Wait(t)
	if strings.Contains(native.Output(), "ERROR") {
		t.Fatal(native.Output())
	}
	after := inspect()
	if len(after) != len(before) {
		t.Fatal("native source inventory changed")
	}
	for name, initial := range before {
		if after[name] != initial {
			t.Fatalf("native browsing changed source %s", name)
		}
	}
	t.Log("actual native WebKit: scanned JPEG/ORF, drop intent, selection/views, pair/expand/unpair, zoom, exact originals, metadata/date/conflict drafts, naming previews, safe Markdown/comment conflicts, album membership drop, grouping/compare/undo, edition title/preference/order/detach/undo; source inventory, hashes and modification times unchanged")
}
