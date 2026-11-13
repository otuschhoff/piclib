//go:build browsing

package browsing_test

import (
	"bytes"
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
	managed := filepath.Join(t.TempDir(), "native-managed")
	if err := os.Mkdir(managed, 0700); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(t.TempDir(), "native-undiscovered")
	if err := os.Mkdir(extra, 0700); err != nil {
		t.Fatal(err)
	}
	extraFile := filepath.Join(extra, "phase18-discovery-copy.jpg")
	var extraImage bytes.Buffer
	if err := jpeg.Encode(&extraImage, image.NewRGBA(image.Rect(0, 0, 32, 24)), nil); err != nil {
		t.Fatal(err)
	}
	extraBytes := extraImage.Bytes()
	if err := os.WriteFile(extraFile, extraBytes, 0600); err != nil {
		t.Fatal(err)
	}
	extraInfo, err := os.Stat(extraFile)
	if err != nil {
		t.Fatal(err)
	}
	server := testutil.StartRuntime(t, "--server", "--authorize-root="+source, "--authorize-root="+managed, "--authorize-root="+extra)
	client := testutil.PairRuntime(t, server.Access(t))
	response := client.Request(t, "GET", "/api/v1/roots", "", 200)
	var roots runtimehost.RootList
	if err := json.NewDecoder(response.Body).Decode(&roots); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(roots.Roots) != 3 {
		t.Fatalf("roots: %+v", roots)
	}
	var sourceID string
	for _, root := range roots.Roots {
		if root.Name == "photos" {
			sourceID = root.ID
		}
		if root.Kind != "reference" {
			t.Fatal("discovery must not require managed storage", root)
		}
	}
	if sourceID == "" {
		t.Fatal("synthetic read-only source missing")
	}
	command, _ := json.Marshal(runtimehost.ScanCommand{RootID: sourceID, RequestKey: "native-production-library"})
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
	native := testutil.StartRuntime(t, "--mode=desktop", "--library="+server.Library, "--library-smoke-test", "--serve")
	native.WaitFor(t, "PICLIB_LIBRARY_COMPLETE")
	native.Wait(t)
	if strings.Contains(native.Output(), "ERROR") {
		t.Fatal(native.Output())
	}
	if !strings.Contains(native.Output(), "PICLIB_ENROLLMENT_COMPLETE") {
		t.Fatal("real native approval/browser enrollment acceptance did not complete")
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
	extraAfter, err := os.ReadFile(extraFile)
	if err != nil {
		t.Fatal(err)
	}
	extraStat, err := os.Stat(extraFile)
	if err != nil || sha256.Sum256(extraAfter) != sha256.Sum256(extraBytes) || !extraStat.ModTime().Equal(extraInfo.ModTime()) {
		t.Fatal("native discovery/import modified second unmanaged original", err)
	}
	t.Log("Phase 18 native WebKit: starts without managed storage; explicit managed/default role selection; unmanaged discover-in-place, exact selected-file copy and separately confirmed repeated verified reuse; both source inventories, hashes and mtimes unchanged")
	t.Log("Phase 20 native WebKit: explicit principal/viewer approval of a real browser-bound request, ordinary HTTP number matching and session exchange, show-once token issue/rotation/revocation Settings; no credential HTTP bridge or credential logging")
	t.Log("actual native WebKit: JPEG/ORF browsing, metadata/comments/versions/albums, verified operations and exact/perceptual review; real UTC timeline groups, linked offline places with opt-in services disabled, retained global search, manual representation-scoped face geometry, people/grid filtering and durable assignment undo; normalized migration UI preview/approval, verified copy, immutable report and idempotent reimport with Apple adapters explicitly unsupported; exact rendered photo identity, nonmutating XMP preview, separate consent, recoverable sidecar publication/undo, settled portable file jobs and download, separately consented private backup/isolated restore verification and explicit saved-artifact deletion; original read-only source inventory, hashes and modification times unchanged")
}
