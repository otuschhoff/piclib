//go:build imaging

package imaging_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/runtimehost"
	"github.com/otuschhoff/piclib/internal/testutil"
	"golang.org/x/image/tiff"
)

func responseJSON[T any](t *testing.T, c *testutil.RuntimeClient, path string) T {
	t.Helper()
	response := c.Request(t, "GET", path, "", 200)
	defer response.Body.Close()
	var result T
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}

	return result
}

func TestRejectedORFsRemainUntouchedWithPreciseScanFailures(t *testing.T) {
	source := t.TempDir()
	expected := map[string]string{"olympus-c7070.orf": "raw_unsupported", "olympus-ep3.orf": "raw_corrupt"}
	for name := range expected {
		data, err := os.ReadFile(testutil.NativeFixture(t, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(source, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	before := sourceFingerprint(t, source)
	process := testutil.StartRuntime(t, "--server", "--authorize-root="+source)
	client := testutil.PairRuntime(t, process.Access(t))
	roots := responseJSON[runtimehost.RootList](t, client, "/api/v1/roots")
	if len(roots.Roots) != 1 {
		t.Fatalf("roots: %+v", roots)
	}
	run := referenceScan(t, client, roots.Roots[0].ID, "rejected-orf-backend-migration")
	if run.State != "completed_with_errors" || run.Cataloged != 0 || run.Failed != 2 || !run.InventoryComplete {
		t.Fatalf("rejected RAW scan claimed success: %+v", run)
	}
	entries := responseJSON[runtimehost.DiscoveryPage](t, client, "/api/v1/scans/"+run.ID+"/entries")
	if len(entries.Items) != len(expected) {
		t.Fatalf("missing rejected discoveries: %+v", entries)
	}
	for _, entry := range entries.Items {
		if entry.State != "failed" || entry.Error != expected[entry.Path] {
			t.Fatalf("RAW decoder failure was lost: %+v", entry)
		}
	}
	if after := sourceFingerprint(t, source); !reflect.DeepEqual(before, after) {
		t.Fatal("unsupported originals changed")
	}
	process.Signal(t, os.Interrupt)
	process.Wait(t)
}
func referenceScan(t *testing.T, c *testutil.RuntimeClient, root, key string) runtimehost.ScanDTO {
	t.Helper()
	data, _ := json.Marshal(runtimehost.ScanCommand{RootID: root, RequestKey: key})
	response := c.Request(t, "POST", "/api/v1/scans/start", string(data), 200)
	var job runtimehost.JobDTO
	if err := json.NewDecoder(response.Body).Decode(&job); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	deadline := time.Now().Add(25 * time.Second)
	for {
		runs := responseJSON[runtimehost.ScanList](t, c, "/api/v1/scans")
		for _, run := range runs.Scans {
			if run.ID == job.ID && (run.State == "completed" || run.State == "completed_with_errors" || run.State == "failed") {
				return run
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("real scan did not complete: %+v", runs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
func sourceFingerprint(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			result[name] = fmt.Sprintf("%x:%d:%s", sha256.Sum256(data), info.ModTime().UnixNano(), info.Mode())
		} else {
			result[name] = info.Mode().String()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func TestRealReferenceScannerMixedTreeAndRestart(t *testing.T) {
	source := t.TempDir()
	pixels := image.NewRGBA(image.Rect(0, 0, 40, 24))
	for y := range 24 {
		for x := range 40 {
			pixels.Set(x, y, color.RGBA{R: uint8(x * 6), G: uint8(y * 10), B: 90, A: 255})
		}
	}
	for name, encode := range map[string]func(*os.File) error{
		"photo.jpg": func(f *os.File) error { return jpeg.Encode(f, pixels, nil) },
		"photo.png": func(f *os.File) error { return png.Encode(f, pixels) },
		"photo.tif": func(f *os.File) error { return tiff.Encode(f, pixels, nil) },
	} {
		file, err := os.Create(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := encode(file); err != nil {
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
	if err := os.WriteFile(filepath.Join(source, "camera.orf"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"photo.xmp": "<synthetic-sidecar/>", "unsupported.heic": "unsupported synthetic fixture", "readme.txt": "not a picture"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(source, "Archive.photoslibrary"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "Archive.photoslibrary", "private.jpg"), []byte("excluded package"), 0600); err != nil {
		t.Fatal(err)
	}
	before := sourceFingerprint(t, source)
	process := testutil.StartRuntime(t, "--server", "--authorize-root="+source)
	client := testutil.PairRuntime(t, process.Access(t))
	client.HTTP.Timeout = 45 * time.Second
	roots := responseJSON[runtimehost.RootList](t, client, "/api/v1/roots")
	if len(roots.Roots) != 1 {
		t.Fatalf("root authorization: %+v", roots)
	}
	run := referenceScan(t, client, roots.Roots[0].ID, "mixed-executable-initial")
	if run.State != "completed" || run.Discovered != 7 || run.Cataloged != 4 || run.Ignored != 3 || !run.InventoryComplete {
		t.Fatalf("mixed inventory: %+v\n%s", run, process.Output())
	}
	collections := responseJSON[runtimehost.CollectionsDTO](t, client, "/api/v1/collections")
	var packageFound bool
	for _, collection := range collections.Collections {
		if collection.RootID == roots.Roots[0].ID && collection.Path == "Archive.photoslibrary" {
			packageFound = true
			if collection.Type != "photos" || collection.State != "unsupported" || collection.Staged {
				t.Fatalf("Apple package boundary: %+v", collection)
			}
		}
	}
	if !packageFound {
		t.Fatalf("Apple package was not recorded as a collection boundary: %+v", collections)
	}
	photos := responseJSON[runtimehost.PhotoPage](t, client, "/api/v1/library/photos?limit=100")
	if len(photos.Photos) != 4 {
		t.Fatalf("real catalog query: %+v", photos)
	}
	var pngFile runtimehost.FileDTO
	var rawFile, jpegFile runtimehost.FileDTO
	var pngPhoto string
	for _, p := range photos.Photos {
		files := responseJSON[runtimehost.FileList](t, client, "/api/v1/library/photos/"+p.ID+"/files")
		if len(files.Files) != 1 {
			t.Fatalf("source graph: %+v", files)
		}
		file := files.Files[0]
		if file.Format == "orf" {
			rawFile = file
		}
		if file.Format == "jpeg" {
			jpegFile = file
		}
		if file.Format == "orf" && (!strings.Contains(file.Metadata, "E-M5") || !strings.Contains(file.Metadata, "libraw-go")) {
			t.Fatalf("real ORF metadata absent: %+v", file)
		}
		response := client.Request(t, "GET", "/api/v1/media/files/"+file.ID+"/thumbnail?revision="+file.SourceRevision, "", 200)
		picture, err := jpeg.Decode(response.Body)
		response.Body.Close()
		if err != nil || picture.Bounds().Dx() > 320 || picture.Bounds().Dy() > 320 || picture.Bounds().Empty() {
			t.Fatalf("invalid actual %s derivative: %v", file.Format, err)
		}
		if file.Format == "png" {
			pngFile = file
			pngPhoto = p.ID
		}
		response = client.Request(t, "GET", "/api/v1/media/files/"+file.ID+"/preview?revision="+file.SourceRevision, "", 200)
		viewer, err := jpeg.Decode(response.Body)
		response.Body.Close()
		if err != nil || viewer.Bounds().Dx() > 1280 || viewer.Bounds().Dy() > 1280 {
			t.Fatalf("actual %s viewer invalid: %v", file.Format, err)
		}
		response = client.Request(t, "GET", "/api/v1/media/files/"+file.ID+"/original?revision="+file.SourceRevision, "", 200)
		var original bytes.Buffer
		if _, err := original.ReadFrom(response.Body); err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		expected, err := os.ReadFile(filepath.Join(source, file.Path))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(original.Bytes(), expected) {
			t.Fatalf("%s original download changed bytes", file.Format)
		}
	}
	browse := responseJSON[runtimehost.BrowseResult](t, client, "/api/v1/library/browse?format=orf&q=E-M5&sort=name&direction=asc")
	if browse.Total != 1 || len(browse.Items) != 1 || browse.Items[0].FileID != rawFile.ID {
		t.Fatalf("real camera search/format filter: %+v", browse)
	}
	command, _ := json.Marshal(runtimehost.PairCommand{RawFileID: rawFile.ID, JPEGFileID: jpegFile.ID, ExpectedRawRevision: rawFile.Revision, ExpectedJPEGRevision: jpegFile.Revision})
	response := client.Request(t, "POST", "/api/v1/library/pairs", string(command), 200)
	var pair runtimehost.PairDTO
	if err := json.NewDecoder(response.Body).Decode(&pair); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	pairs := responseJSON[runtimehost.PairList](t, client, "/api/v1/library/photos/"+pair.Raw.PhotoID+"/pairs")
	if len(pairs.Pairs) != 1 || pairs.Pairs[0].JPEG.FileID != jpegFile.ID || pair.Raw.PhotoID == pair.JPEG.PhotoID {
		t.Fatalf("real independent RAW JPEG pair: %+v", pairs)
	}
	if after := sourceFingerprint(t, source); !reflect.DeepEqual(before, after) {
		t.Fatalf("scanner/render modified source bytes, names or mtimes:\nbefore %+v\nafter %+v", before, after)
	}
	process.Signal(t, os.Interrupt)
	process.Wait(t)
	store, err := catalog.Open(context.Background(), process.Library)
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.Photo(context.Background(), catalog.ID(pngPhoto))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePhoto(context.Background(), p.ID, p.Revision, "annotation survives real rename"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(source, "photo.png"), filepath.Join(source, "renamed.png")); err != nil {
		t.Fatal(err)
	}
	before = sourceFingerprint(t, source)
	next := testutil.StartRuntime(t, "--server", "--library="+process.Library)
	next.Library = process.Library
	client = testutil.PairRuntime(t, next.Access(t))
	client.HTTP.Timeout = 45 * time.Second
	run = referenceScan(t, client, roots.Roots[0].ID, "mixed-executable-renamed")
	if run.State != "completed" || run.Unchanged != 3 || run.Cataloged != 1 {
		t.Fatalf("incremental renamed scan: %+v", run)
	}
	pairs = responseJSON[runtimehost.PairList](t, client, "/api/v1/library/photos/"+pair.Raw.PhotoID+"/pairs")
	if len(pairs.Pairs) != 1 || pairs.Pairs[0].ID != pair.ID {
		t.Fatalf("manual pair lost across actual restart/rescan: %+v", pairs)
	}
	client.Request(t, "POST", "/api/v1/library/pairs/"+pair.ID+"/remove", `{"expectedRevision":"999"}`, 409).Body.Close()
	remove, _ := json.Marshal(runtimehost.RevisionCommand{ExpectedRevision: pairs.Pairs[0].Revision})
	client.Request(t, "POST", "/api/v1/library/pairs/"+pair.ID+"/remove", string(remove), 200).Body.Close()
	pairs = responseJSON[runtimehost.PairList](t, client, "/api/v1/library/photos/"+pair.Raw.PhotoID+"/pairs")
	if len(pairs.Pairs) != 0 {
		t.Fatalf("pair was not removed: %+v", pairs)
	}
	files := responseJSON[runtimehost.FileList](t, client, "/api/v1/library/photos/"+pngPhoto+"/files")
	if len(files.Files) != 1 || files.Files[0].ID != pngFile.ID || files.Files[0].Path != "renamed.png" {
		t.Fatalf("rename lost stable IDs: %+v", files)
	}
	client.Request(t, "GET", "/api/v1/media/files/"+pngFile.ID+"/thumbnail?revision="+pngFile.SourceRevision, "", 409).Body.Close()
	response = client.Request(t, "GET", "/api/v1/media/files/"+pngFile.ID+"/thumbnail?revision="+files.Files[0].SourceRevision, "", 200)
	if _, err := jpeg.Decode(response.Body); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	photos = responseJSON[runtimehost.PhotoPage](t, client, "/api/v1/library/photos?limit=100")
	found := false
	for _, p := range photos.Photos {
		if p.ID == pngPhoto && p.Description == "annotation survives real rename" {
			found = true
		}
	}
	if !found {
		t.Fatal("rename lost annotation")
	}
	if !reflect.DeepEqual(before, sourceFingerprint(t, source)) {
		t.Fatal("incremental scan modified source")
	}
	offline := source + "-offline"
	if err := os.Rename(source, offline); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(offline, source); err != nil {
			t.Error(err)
		}
	}()
	files = responseJSON[runtimehost.FileList](t, client, "/api/v1/library/photos/"+pngPhoto+"/files")
	if files.Files[0].Status != "root_unavailable" {
		t.Fatalf("disconnected source hidden: %+v", files)
	}
	response = client.Request(t, "GET", "/api/v1/media/files/"+pngFile.ID+"/thumbnail?revision="+files.Files[0].SourceRevision, "", 200)
	var cached bytes.Buffer
	if _, err := cached.ReadFrom(response.Body); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.Header.Get("X-Piclib-Source-State") != "offline" {
		t.Fatal("cached offline preview falsely marked online")
	}
	if _, err := jpeg.Decode(&cached); err != nil {
		t.Fatalf("cached derivative corrupted after restart: %v", err)
	}
	next.Signal(t, os.Interrupt)
	next.Wait(t)
}
