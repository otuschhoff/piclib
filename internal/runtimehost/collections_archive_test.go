package runtimehost

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/importers/migration"
)

func uploadArchiveHTTP(t *testing.T, c *testClient, id string, number int, data []byte, csrf string, want int) ArchiveDTO {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("part-"+strconv.Itoa(number), "untrusted-client-name.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequest("POST", c.base+"/api/v1/archives/"+id+"/parts", &body)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Origin", c.base)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	r.Header.Set("X-Piclib-CSRF", csrf)
	response, err := c.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != want {
		data, _ := io.ReadAll(response.Body)
		response.Body.Close()
		t.Fatalf("multipart HTTP %d != %d: %s", response.StatusCode, want, data)
	}
	if want != 200 {
		response.Body.Close()
		return ArchiveDTO{}
	}
	return decodeResponse[ArchiveDTO](t, response)
}

func TestArchiveHTTPPrivateClassificationManagedImportAndDiscard(t *testing.T) {
	h, s, c, engine, original, file := productionMediaHost(t)
	ctx := context.Background()
	id := uuid.NewString()
	start := decodeResponse[ArchiveDTO](t, c.call("POST", "/api/v1/archives/start", encoded(t, ArchiveStartCommand{ID: id, ExpectedParts: 2, Confirmed: true}), 200))
	if start.State != "incomplete" || start.RootID != "" {
		t.Fatal(start)
	}
	createNamed(t, c, "archive-viewer", "viewer")
	createNamed(t, c, "archive-editor", "editor")
	other := clientFor(t, h.browser.url)
	namedLogin(t, other, "archive-viewer")
	editor := clientFor(t, h.browser.url)
	namedLogin(t, editor, "archive-editor")
	other.call("GET", "/api/v1/archives/"+id, "", 403).Body.Close()
	editor.call("GET", "/api/v1/archives", "", 403).Body.Close()
	editor.call("POST", "/api/v1/collections/archive", `{}`, 403).Body.Close()
	photo, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	makePart := func(name string, data []byte) []byte {
		var buffer bytes.Buffer
		z := zip.NewWriter(&buffer)
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return buffer.Bytes()
	}
	first := makePart("Takeout/Google Photos/Photos from 2024/photo.jpg", photo)
	second := makePart("Takeout/Google Photos/Photos from 2024/photo.jpg.json", []byte(ownedTakeoutJSON))
	uploadArchiveHTTP(t, c, id, 1, first, "wrong", 403)
	incomplete := uploadArchiveHTTP(t, c, id, 1, first, c.session.CSRF, 200)
	if incomplete.State != "incomplete" || len(incomplete.Parts) != 1 || incomplete.RootID != "" {
		t.Fatal(incomplete)
	}
	missing := decodeResponse[ArchiveDTO](t, c.call("POST", "/api/v1/archives/"+id+"/extract", `{"confirmed":true}`, 409))
	if missing.State != "incomplete" || missing.RootID != "" || missing.Error != "missing_parts" {
		t.Fatal("incomplete set misrepresented", missing)
	}
	complete := uploadArchiveHTTP(t, c, id, 2, second, c.session.CSRF, 200)
	if complete.State != "uploaded" || complete.RootID != "" {
		t.Fatal(complete)
	}
	ready := decodeResponse[ArchiveDTO](t, c.call("POST", "/api/v1/archives/"+id+"/extract", `{"confirmed":true}`, 200))
	if ready.State != "ready" || ready.RootID == "" || len(ready.Entries) != 2 || ready.ManifestSHA256 == "" {
		t.Fatal("extraction evidence missing", ready)
	}
	c.call("POST", "/api/v1/scans/start", encoded(t, ScanCommand{RootID: ready.RootID, RequestKey: uuid.NewString()}), 409).Body.Close()
	root, err := s.AuthorizedRoot(ctx, catalog.ID(ready.RootID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateScan(ctx, root, uuid.NewString(), false); !errors.Is(err, catalog.ErrArchiveStage) {
		t.Fatal("internal scan adopted stage", err)
	}
	job := decodeResponse[JobDTO](t, c.call("POST", "/api/v1/collections/archive", encoded(t, ArchiveClassificationCommand{ArchiveID: id, Confirmed: true}), 200))
	until := time.Now().Add(5 * time.Second)
	for {
		run, err := s.Scan(ctx, catalog.ID(job.ID))
		if err != nil {
			t.Fatal(err)
		}
		if run.State == "completed" {
			if run.Discovered != 0 || run.Cataloged != 0 || !run.ClassificationOnly {
				t.Fatal("classification adopted files", run)
			}
			break
		}
		if time.Now().After(until) || run.State == "failed" {
			t.Fatal("classification failed", run)
		}
		time.Sleep(10 * time.Millisecond)
	}
	scope := approveTakeout(t, c, currentTakeout(t, c, ready.RootID))
	if !scope.Staged {
		t.Fatal("stage not identified in collection contract", scope)
	}
	other.call("GET", "/api/v1/collections", "", 403).Body.Close()
	other.call("GET", "/api/v1/collections/"+scope.ID, "", 403).Body.Close()
	c.call("POST", "/api/v1/collections/discover", encoded(t, CollectionCommand{scope.ID, scope.Revision, scope.Fingerprint, true}), 409).Body.Close()
	c.call("POST", "/api/v1/collections/preview", encoded(t, TakeoutPreviewCommand{Mode: "reference", ID: scope.ID}), 409).Body.Close()
	preview := decodeResponse[TakeoutPreviewDTO](t, c.call("POST", "/api/v1/collections/preview", encoded(t, TakeoutPreviewCommand{Mode: "managed", ID: scope.ID}), 200))
	if !preview.Ready || preview.Reused != 0 {
		t.Fatal("private stage claimed permanent reuse", preview)
	}
	var manifest migration.Manifest
	if err := json.Unmarshal([]byte(preview.Manifest), &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Assets[0].Versions[0].Resources[0].ReuseFile = file.ID
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/migrations/preview", encoded(t, MigrationPreviewCommand{RequestID: uuid.NewString(), Manifest: string(raw)}), 409).Body.Close()
	directory := filepath.Join(t.TempDir(), "managed")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := engine.Authorize(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	dest = managedTestRoot(t, s, dest)
	if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
		t.Fatal(err)
	}
	plan := decodeResponse[MigrationDTO](t, c.call("POST", "/api/v1/collections/prepare", encoded(t, TakeoutPrepareCommand{ID: scope.ID, Snapshot: preview.Snapshot, RequestID: uuid.NewString(), DestinationRoot: string(dest.ID), Confirmed: true}), 200))
	if plan.Copies != 1 {
		t.Fatal(plan)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce, released sync.Once
	unblock := func() { released.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	h.operations.Fault = func(stage string, _ int) error {
		if stage == "before_copy" {
			enteredOnce.Do(func() { close(entered) })
			<-release
		}
		return nil
	}
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: plan.ID, Token: plan.Token, Confirmed: true}), 200).Body.Close()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("managed copy did not reach active source fence")
	}
	c.call("POST", "/api/v1/archives/"+id+"/discard", `{"confirmed":true}`, 429).Body.Close()
	unblock()
	waitMigration(t, s, plan.ID)
	discarded := decodeResponse[ArchiveDTO](t, c.call("POST", "/api/v1/archives/"+id+"/discard", `{"confirmed":true}`, 200))
	if discarded.State != "discarded" || discarded.RootID != "" {
		t.Fatal(discarded)
	}
	detail := decodeResponse[MigrationDetailDTO](t, c.call("GET", "/api/v1/migrations/"+plan.ID, "", 200))
	if detail.Report == "" {
		t.Fatal("discard lost durable provenance")
	}
	if _, err := os.Stat(root.Source.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("discard retained stage", err)
	}
	files, err := s.ExactFiles(ctx, fileHash(t, s, file.ID))
	if err != nil || len(files) != 2 {
		t.Fatal("discard removed managed photo", files, err)
	}
}

func TestExtractLocalTakeoutMultiPartMerge(t *testing.T) {
	h, s, c, engine, original, _ := productionMediaHost(t)
	ctx := context.Background()
	mediaBytes, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	makePart := func(name string, data []byte) []byte {
		var buffer bytes.Buffer
		z := zip.NewWriter(&buffer)
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return buffer.Bytes()
	}
	sidecarBytes := []byte(`{"title":"photo.jpg","description":"Merged across local ZIP parts","photoTakenTime":{"timestamp":"1700000000"},"creationTime":{"timestamp":"1700000000"}}`)
	part1 := makePart("Takeout/Google Fotos/Fotos von 2026/photo.jpg", mediaBytes)
	part2 := makePart("Takeout/Google Fotos/Fotos von 2026/photo.jpg.supplemental-metadata.json", sidecarBytes)

	zipDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(zipDir, "takeout-20261130T211648Z-1-001.zip"), part1, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(zipDir, "takeout-20261130T211648Z-1-002.zip"), part2, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := engine.Authorize(ctx, zipDir)
	if err != nil {
		t.Fatal(err)
	}
	payload := encoded(t, ExtractLocalTakeoutCommand{
		RootID:    string(root.ID),
		ZipPaths:  []string{"takeout-20261130T211648Z-1-001.zip", "takeout-20261130T211648Z-1-002.zip"},
		Confirmed: true,
	})
	// Browser sessions must be rejected with 403.
	c.call("POST", "/api/v1/archives/extract-local", payload, 403).Body.Close()

	// Desktop owner extracts & merges both split ZIP parts cleanly.
	h.desktop.mu.Lock()
	h.desktop.code, h.desktop.codeExpires, h.desktop.failures = "test-local-zip-code", time.Now().Add(time.Minute), 0
	h.desktop.mu.Unlock()
	desktop := desktopClient(t, h.desktop.url+"#desktop=test-local-zip-code")
	res := decodeResponse[ExtractLocalTakeoutDTO](t, desktop.call("POST", "/api/v1/archives/extract-local", payload, 200))
	if res.Archive.State != "ready" || res.Archive.RootID == "" || res.Job.ID == "" {
		t.Fatalf("unexpected extract-local result: %+v", res)
	}
	until := time.Now().Add(5 * time.Second)
	for {
		run, err := s.Scan(ctx, catalog.ID(res.Job.ID))
		if err != nil {
			t.Fatal(err)
		}
		if run.State == "completed" {
			break
		}
		if time.Now().After(until) || run.State == "failed" {
			t.Fatalf("classification did not complete: %+v", run)
		}
		time.Sleep(10 * time.Millisecond)
	}
	scope := currentTakeout(t, c, res.Archive.RootID)
	if scope.Path != "Takeout/Google Fotos" || !scope.Staged {
		t.Fatalf("merged local Takeout ZIPs did not reunite photo + sidecar: %+v", scope)
	}
	// Scan zipDir and verify GET /api/v1/collections marks both local ZIPs as ImportedAt != "".
	scanJob, err := h.scanner.Start(ctx, root.ID, "verify-zip-imported", false)
	if err != nil {
		t.Fatal(err)
	}
	until = time.Now().Add(5 * time.Second)
	for {
		run, err := s.Scan(ctx, scanJob.ID)
		if err != nil {
			t.Fatal(err)
		}
		if run.State == "completed" {
			break
		}
		if time.Now().After(until) || run.State == "failed" {
			t.Fatalf("zipDir scan did not complete: %+v", run)
		}
		time.Sleep(10 * time.Millisecond)
	}
	listed := decodeResponse[CollectionsDTO](t, desktop.call("GET", "/api/v1/collections", "", 200))
	matchedZips := 0
	for _, item := range listed.Collections {
		if item.RootID == string(root.ID) && item.Type == "google_photos_takeout_zip" && item.ImportedAt != "" {
			matchedZips++
		}
	}
	if matchedZips != 2 {
		t.Fatalf("expected 2 ZIPs marked ImportedAt via SHA-256 checksum, got %d (%+v)", matchedZips, listed.Collections)
	}
}

func fileHash(t *testing.T, s *catalog.Store, id string) string {
	t.Helper()
	file, err := s.ObservedFile(context.Background(), catalog.ID(id))
	if err != nil {
		t.Fatal(err)
	}
	return file.SHA256
}
