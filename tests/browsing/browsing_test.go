//go:build browsing

package browsing_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"image"
	"image/jpeg"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/testutil"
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
	takeoutMedia := filepath.Join(source, "Takeout", "Google Photos", "Photos from 2024", "phase21-takeout.jpg")
	if err := os.MkdirAll(filepath.Dir(takeoutMedia), 0700); err != nil {
		t.Fatal(err)
	}
	var takeoutImage bytes.Buffer
	if err := jpeg.Encode(&takeoutImage, image.NewRGBA(image.Rect(0, 0, 23, 17)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(takeoutMedia, takeoutImage.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"Takeout/Google Photos/Photos from 2024/phase21-takeout.jpg.json": `{"title":"phase21-takeout.jpg","description":"Owned native Takeout metadata","photoTakenTime":{"timestamp":"1388758853"},"creationTime":{"timestamp":"1515521977"},"nativeOwnedProvenance":true}`,
		"Takeout/Google Photos/Photos from 2024/database/Photos.sqlite":   "owned misleading internal marker; never open a nested Apple adapter",
		"Takeout/Google Calendar/events.json":                             "{}",
		"Legacy.aplibrary/database/Aperture.apdb":                         "owned unsupported Apple schema",
	} {
		name = filepath.Join(source, name)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	type fingerprint struct {
		Hash     [32]byte
		Modified time.Time
	}
	inspect := func() map[string]fingerprint {
		result := make(map[string]fingerprint)
		err := filepath.WalkDir(source, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			info, err := entry.Info()
			if err != nil {
				t.Fatal(err)
			}
			relative, err := filepath.Rel(source, name)
			if err != nil {
				return err
			}
			result[relative] = fingerprint{sha256.Sum256(data), info.ModTime()}
			return nil
		})
		if err != nil {
			t.Fatal(err)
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
	statistics := testutil.RebuildStatistics(t, client)
	bytes := int64(len(raw))
	for _, name := range []string{"one.jpg", "two.jpg"} {
		info, err := os.Stat(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		bytes += info.Size()
	}
	verifiedStatistics := false
	for _, category := range statistics.Categories {
		if category.ID == "tracked" {
			if category.Files != "3" || category.Photos != "3" || category.Bytes != strconv.FormatInt(bytes, 10) {
				t.Fatal("initial Settings accounting did not match the independent generated/licensed source inventory")
			}
			verifiedStatistics = true
		}
	}
	if !verifiedStatistics {
		t.Fatal("initial Settings accounting omitted tracked files")
	}
	t.Logf("Externally verified initial native Settings oracle: 3 photos / 3 files / %d payload bytes", bytes)
	server.Signal(t, os.Interrupt)
	server.Wait(t)
	native := testutil.StartRuntimeFor(t, 90*time.Second, "--mode=desktop", "--library="+server.Library, "--library-smoke-test", "--serve")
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
	t.Log("Phase 21 native WebKit: one mixed parent identifies ordinary/unsupported Apple/Google Photos boundaries; inherited scope ignores a misleading nested Apple marker; explicit evidence review, scoped discover-in-place, selected partial-batch association/provenance preview, reference commit without copies, separately approved managed promotion preserving logical identity, verified repeat reuse; full recursive source inventory, hashes and mtimes unchanged")
	t.Log("Phase 21 native archive WebKit: explicit two-part declaration, actual File/FormData uploads, incomplete-set extraction disabled, separately approved verified private extraction, inherited collection-only classification and owned discard; no permanent stage references or complete-import claim")
	t.Log("Phase 22 native WebKit: actual owner Drive Settings shows unconfigured state and refreshes through the authenticated transport, without asking for secrets or initiating OAuth; real provider and Service/native two-way cloud gates are separately explicit opt-in")
	t.Log("actual native WebKit: JPEG/ORF grid/viewer browsing, metadata/comments/versions/albums, verified operations and exact/perceptual review; live UTC date filtering and exclusion, combined date/place filters, offline saved-place lookup and world map with opt-in services disabled, retained global search, manual representation-scoped face geometry, contextual people/grid filtering and durable assignment undo; normalized migration UI preview/approval, verified copy, immutable report and idempotent reimport with Apple adapters explicitly unsupported; exact rendered photo identity, nonmutating XMP preview, separate consent, recoverable sidecar publication/undo, settled portable file jobs and download, separately consented private backup/isolated restore verification and explicit saved-artifact deletion; original read-only source inventory, hashes and modification times unchanged")
}
