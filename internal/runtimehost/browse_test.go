package runtimehost

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/scanning"
)

func productionMediaHost(t *testing.T, libraries ...string) (*Host, *catalog.Store, *testClient, *jobs.Engine, string, FileDTO) {
	t.Helper()
	h, store, desktop := productionHost(t, libraries...)
	scanner := scanning.New(store, func(_ context.Context, file *os.File) (catalog.Extraction, error) {
		c, kind, err := image.DecodeConfig(file)
		return catalog.Extraction{Format: kind, Width: c.Width, Height: c.Height, Metadata: json.RawMessage(`{"tags":{}}`)}, err
	})
	scanner.RenderPreview = func(_ context.Context, file *os.File) ([]byte, string, error) {
		data, err := io.ReadAll(file)
		return data, `{}`, err
	}
	scanner.Render = scanner.RenderPreview
	fileOperations := &operations.Engine{Store: store, Library: h.root}
	h.SetOperations(fileOperations)
	engine, err := jobs.New(context.Background(), store, h.root, h.Invalidate, scanner.Handler(), fileOperations.Handler(), h.Preservation().ExportHandler())
	if err != nil {
		t.Fatal(err)
	}
	h.SetScanner(scanner)
	h.SetJobs(engine)
	scanner.Bind(engine)
	t.Cleanup(func() {
		h.Close()
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	})
	directory := filepath.Join(t.TempDir(), "source")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "photo.jpg")
	fd, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(fd, image.NewRGBA(image.Rect(0, 0, 40, 30)), nil); err != nil {
		t.Fatal(err)
	}
	if err := fd.Close(); err != nil {
		t.Fatal(err)
	}
	root, err := engine.Authorize(context.Background(), directory)
	if err != nil {
		t.Fatal(err)
	}
	job, err := scanner.Start(context.Background(), root.ID, "production-browse-test", false)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		run, err := store.Scan(context.Background(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if run.State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan failed: %+v", run)
		}
		time.Sleep(10 * time.Millisecond)
	}
	observed, err := store.ObservedPath(context.Background(), root.ID, "photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	files := decodeResponse[FileList](t, desktop.call("GET", "/api/v1/library/photos/"+string(observed.PhotoID)+"/files", "", 200))
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	return h, store, browserClient(t, h), engine, path, files.Files[0]
}

func TestThumbnailRootChangedRequiresExplicitReconnectAndRescan(t *testing.T) {
	h, store, client, _, path, file := productionMediaHost(t)
	ctx := context.Background()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	root, err := store.AuthorizedRoot(ctx, catalog.ID(file.RootID))
	if err != nil {
		t.Fatal(err)
	}
	observed, err := store.ObservedFile(ctx, catalog.ID(file.ID))
	if err != nil {
		t.Fatal(err)
	}
	oldDirectory := root.Source.Path + "-old"
	if err := os.Rename(root.Source.Path, oldDirectory); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root.Source.Path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(oldDirectory, filepath.Base(path)), path); err != nil {
		t.Fatal(err)
	}
	thumbnail := "/api/v1/media/files/" + file.ID + "/thumbnail?revision=" + file.SourceRevision
	problem := decodeResponse[APIProblem](t, client.call("GET", thumbnail, "", 409))
	if problem.Code != "root_changed" {
		t.Fatalf("changed root should remain blocked: %+v", problem)
	}
	manage := func(action string) {
		t.Helper()
		current, err := store.AuthorizedRoot(ctx, root.ID)
		if err != nil {
			t.Fatal(err)
		}
		input := RootManageCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(current.Revision, 10), Action: action, Confirmed: true}
		client.call("POST", "/api/v1/roots/manage", jsonCommand(t, input), 200).Body.Close()
	}
	manage("remove")
	manage("reconnect")
	waitDiscovery(t, h, root.ID)
	page := decodeResponse[BrowseResult](t, client.call("GET", "/api/v1/library/browse", "", 200))
	if len(page.Items) != 1 || page.Items[0].ID != string(observed.PhotoID) || page.Items[0].FileID != file.ID {
		t.Fatalf("recovery lost catalog identities: %+v", page)
	}
	client.call("GET", "/api/v1/media/files/"+file.ID+"/thumbnail?revision="+page.Items[0].SourceRevision, "", 200).Body.Close()
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || !current.ModTime().Equal(info.ModTime()) {
		t.Fatal("recovery changed original bytes or modification time")
	}
}

func TestProductionBrowsePreviewOriginalAndDropBoundary(t *testing.T) {
	h, store, client, engine, path, file := productionMediaHost(t)
	page := decodeResponse[BrowseResult](t, client.call("GET", "/api/v1/library/browse?q=photo&sort=name&direction=asc", "", 200))
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].FileID != file.ID || page.Items[0].SourceRevision != file.SourceRevision || strings.Contains(page.Items[0].Path, filepath.Dir(path)) {
		t.Fatalf("browse transport: %+v", page)
	}
	for _, bad := range []string{"?q=%xx", "?q=a&q=b", "?at=-1", "?sort=random", "?format=svg", "?revision=01", "?limit=201", "?coalesce=false", "?coalesce=", "?coalesce=true&coalesce=true"} {
		client.call("GET", "/api/v1/library/browse"+bad, "", 400).Body.Close()
	}
	if _, err := store.CreatePhoto(context.Background(), "catalog-only"); err != nil {
		t.Fatal(err)
	}
	client.call("GET", "/api/v1/library/browse?revision="+page.Revision, "", 409).Body.Close()
	base := "/api/v1/media/files/" + file.ID
	anonymous := clientFor(t, h.browser.url)
	for _, endpoint := range []string{"/api/v1/library/browse", base + "/preview?revision=" + file.SourceRevision, base + "/original?revision=" + file.SourceRevision, "/api/v1/library/photos/" + page.Items[0].ID + "/pairs"} {
		anonymous.call("GET", endpoint, "", 401).Body.Close()
	}
	client.call("GET", base+"/original?revision=stale", "", 409).Body.Close()
	preview := client.call("GET", base+"/preview?revision="+file.SourceRevision, "", 200)
	if _, err := jpeg.Decode(preview.Body); err != nil {
		t.Fatal(err)
	}
	preview.Body.Close()
	response := client.call("GET", base+"/original?revision="+file.SourceRevision, "", 200)
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, expected) || !strings.Contains(response.Header.Get("Content-Disposition"), "attachment") || response.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatal("original not exact protected attachment")
	}
	request, err := http.NewRequest("GET", client.base+base+"/original?revision="+file.SourceRevision, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Range", "bytes=0-9")
	ranged, err := client.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, err = io.ReadAll(ranged.Body)
	ranged.Body.Close()
	if err != nil || ranged.StatusCode != 206 || !bytes.Equal(data, expected[:10]) {
		t.Fatalf("range transfer: %d %v", ranged.StatusCode, err)
	}
	client.call("GET", "/api/v1/desktop/import-intent", "", 404).Body.Close()
	client.call("POST", "/api/v1/desktop/import-intent/choose", "{}", 404).Body.Close()
	if err := h.RecordImportIntent([]string{"/not/read/selected.jpg"}, "synthetic native drop"); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	intent := h.importIntent
	h.mu.Unlock()
	if len(intent.Names) != 1 || intent.Names[0] != "selected.jpg" {
		t.Fatalf("intent leaks paths or reads source: %+v", intent)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	client.call("GET", base+"/original?revision="+file.SourceRevision, "", 409).Body.Close()
	root, err := store.AuthorizedRoot(context.Background(), catalog.ID(file.RootID))
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Revoke(context.Background(), root.ID, root.Revision); err != nil {
		t.Fatal(err)
	}
	client.call("GET", base+"/preview?revision="+file.SourceRevision, "", 409).Body.Close()
}
