package runtimehost

import (
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/scanning"
)

func TestScansAuthenticationPagingAndSourceRevision(t *testing.T) {
	h, store, desktop := productionHost(t)
	scanner := scanning.New(store, func(_ context.Context, file *os.File) (catalog.Extraction, error) {
		c, kind, err := image.DecodeConfig(file)
		return catalog.Extraction{Format: kind, Width: c.Width, Height: c.Height}, err
	})
	engine, err := jobs.New(context.Background(), store, h.root, h.Invalidate, scanner.Handler())
	if err != nil {
		t.Fatal(err)
	}
	scanner.Bind(engine)
	h.SetScanner(scanner)
	h.SetJobs(engine)
	t.Cleanup(func() {
		h.Close()
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	})
	path := filepath.Join(t.TempDir(), "source")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(path, "photo.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(file, image.NewRGBA(image.Rect(0, 0, 12, 8)), nil); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(AuthorizeCommand{Path: path})
	desktop.call("POST", "/api/v1/desktop/roots/authorize", string(body), 200).Body.Close()
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	anonymous := clientFor(t, h.browser.url)
	for _, endpoint := range []string{"/api/v1/scans", "/api/v1/scans/start", "/api/v1/scans/1/entries", "/api/v1/scans/entries/1/resolve", "/api/v1/library/photos/1/files", "/api/v1/media/files/1/thumbnail?revision=x"} {
		for _, method := range []string{"GET", "POST"} {
			anonymous.call(method, endpoint, "{}", 401).Body.Close()
		}
	}
	client := browserClient(t, h)
	roots := decodeResponse[RootList](t, client.call("GET", "/api/v1/roots", "", 200))
	command, _ := json.Marshal(ScanCommand{RootID: roots.Roots[0].ID, RequestKey: "scan-api-test"})
	csrf := client.session.CSRF
	client.session.CSRF = "invalid"
	client.call("POST", "/api/v1/scans/start", string(command), 403).Body.Close()
	client.session.CSRF = csrf
	client.call("GET", "/api/v1/scans?bad=%xx", "", 400).Body.Close()
	client.call("GET", "/api/v1/scans/1/entries?after=1&after=2", "", 400).Body.Close()
	job := decodeResponse[JobDTO](t, client.call("POST", "/api/v1/scans/start", string(command), 200))
	deadline := time.Now().Add(5 * time.Second)
	for {
		run, err := store.Scan(context.Background(), catalog.ID(job.ID))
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
	page := decodeResponse[DiscoveryPage](t, client.call("GET", "/api/v1/scans/"+job.ID+"/entries", "", 200))
	if len(page.Items) != 1 || page.Items[0].Attempts != 1 || page.Items[0].FileID == "" {
		t.Fatalf("inventory contract: %+v", page)
	}
	observed, err := store.ObservedFile(context.Background(), catalog.ID(page.Items[0].FileID))
	if err != nil {
		t.Fatal(err)
	}
	files := decodeResponse[FileList](t, client.call("GET", "/api/v1/library/photos/"+string(observed.PhotoID)+"/files", "", 200))
	if len(files.Files) != 1 || files.Files[0].Path != "photo.jpg" || files.Files[0].Status != "present" || len(files.Files[0].SourceRevision) != 64 {
		t.Fatalf("source contract: %+v", files)
	}
	repair := ScanCommand{RootID: roots.Roots[0].ID, RequestKey: "verified-device-repair-api", RepairDeviceChanges: true}
	repairBody, _ := json.Marshal(repair)
	client.call("POST", "/api/v1/scans/start", string(repairBody), 400).Body.Close()
	repair.ExpectedRootRevision = "999999"
	repairBody, _ = json.Marshal(repair)
	client.call("POST", "/api/v1/scans/start", string(repairBody), 409).Body.Close()
	repair.ExpectedRootRevision = roots.Roots[0].Revision
	repairBody, _ = json.Marshal(repair)
	for _, role := range []string{"editor", "viewer"} {
		createNamed(t, client, "repair-"+role, role)
		named := clientFor(t, h.browser.url)
		namedLogin(t, named, "repair-"+role)
		named.call("POST", "/api/v1/scans/start", string(repairBody), 403).Body.Close()
	}
	repaired := decodeResponse[JobDTO](t, client.call("POST", "/api/v1/scans/start", string(repairBody), 200))
	deadline = time.Now().Add(5 * time.Second)
	for {
		run, err := store.Scan(context.Background(), catalog.ID(repaired.ID))
		if err != nil {
			t.Fatal(err)
		}
		if run.State == "completed" {
			if !run.ForceHash || !run.RepairDeviceChanges || run.Unchanged != 1 {
				t.Fatal("API did not persist forced-hash repair policy", run)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("repair did not finish", run)
		}
		time.Sleep(10 * time.Millisecond)
	}
	client.call("GET", "/api/v1/media/files/"+string(observed.ID)+"/thumbnail?revision=stale", "", 409).Body.Close()
	client.call("POST", "/api/v1/scans/entries/"+page.Items[0].ID+"/resolve", `{"expectedRevision":"1","targetFileId":"","asNew":true}`, 409).Body.Close()
	if err := os.WriteFile(filepath.Join(path, "photo.jpg"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	files = decodeResponse[FileList](t, client.call("GET", "/api/v1/library/photos/"+string(observed.PhotoID)+"/files", "", 200))
	if files.Files[0].Status != "source_changed" {
		t.Fatalf("changed source hidden: %+v", files)
	}
	client.call("POST", "/api/v1/session/logout", "{}", 200).Body.Close()
	client.call("GET", "/api/v1/media/files/"+string(observed.ID)+"/thumbnail?revision="+files.Files[0].SourceRevision, "", 401).Body.Close()
}
