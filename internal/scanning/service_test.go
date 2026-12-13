package scanning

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
)

func setup(t *testing.T) (*Service, *catalog.Store, *jobs.Engine, catalog.AuthorizedRoot, string) {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	state := filepath.Join(base, "state")
	store, err := catalog.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	service := New(store, func(_ context.Context, file *os.File) (catalog.Extraction, error) {
		info, kind, err := image.DecodeConfig(file)
		return catalog.Extraction{Format: kind, Width: info.Width, Height: info.Height, Metadata: json.RawMessage(`{"tags":{}}`)}, err
	})
	engine, err := jobs.New(ctx, store, state, nil, service.Handler())
	if err != nil {
		t.Fatal(err)
	}
	service.Bind(engine)
	path := filepath.Join(base, "photos")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := engine.Authorize(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return service, store, engine, root, path
}
func photo(t *testing.T, path string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(file, image.NewRGBA(image.Rect(0, 0, 12, 8)), nil); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
func complete(t *testing.T, s *Service, root catalog.ID, key string) catalog.Scan {
	t.Helper()
	job, err := s.Start(context.Background(), root, key, false)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		j, err := s.Store.Job(context.Background(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == "completed" || j.State == "failed" {
			run, err := s.Store.Scan(context.Background(), job.ID)
			if err != nil {
				t.Fatal(err)
			}
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan not settled: %+v", j)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestInventoryIncrementalRenameAndSourcePreservation(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	before, err := os.ReadFile(filepath.Join(path, "one.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	first := complete(t, s, root.ID, "initial-scan")
	if first.Cataloged != 1 || first.State != "completed" {
		t.Fatalf("first: %+v", first)
	}
	file, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.Photo(ctx, file.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePhoto(ctx, p.ID, p.Revision, "retained annotation"); err != nil {
		t.Fatal(err)
	}
	again := complete(t, s, root.ID, "incremental-scan")
	if again.Unchanged != 1 || again.Cataloged != 0 {
		t.Fatalf("incremental: %+v", again)
	}
	if err := os.Rename(filepath.Join(path, "one.jpg"), filepath.Join(path, "renamed.jpg")); err != nil {
		t.Fatal(err)
	}
	moved := complete(t, s, root.ID, "rename-scan")
	if moved.Cataloged != 1 || moved.Review != 0 {
		t.Fatalf("rename: %+v", moved)
	}
	retained, err := store.ObservedPath(ctx, root.ID, "renamed.jpg")
	if err != nil || retained.ID != file.ID || retained.PhotoID != p.ID {
		t.Fatalf("IDs changed: %+v %v", retained, err)
	}
	p, err = store.Photo(ctx, p.ID)
	if err != nil || p.Description != "retained annotation" {
		t.Fatal("annotation lost")
	}
	after, err := os.ReadFile(filepath.Join(path, "renamed.jpg"))
	if err != nil || string(before) != string(after) {
		t.Fatal("source changed")
	}
}
func TestReplacementAndAmbiguousCopiesRequireReview(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	complete(t, s, root.ID, "replacement-initial")
	old, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(path, "one.jpg"), filepath.Join(path, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	photo(t, filepath.Join(path, "one.jpg"))
	run := complete(t, s, root.ID, "replacement-new")
	if run.Review != 1 || run.Cataloged != 0 {
		t.Fatalf("replacement adopted: %+v", run)
	}
	entries, err := store.Discoveries(ctx, run.JobID, "", "review")
	if err != nil || len(entries) != 1 {
		t.Fatalf("reviews: %+v %v", entries, err)
	}
	newID, err := s.Resolve(ctx, entries[0].ID, "", entries[0].Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	if newID == old.ID {
		t.Fatal("new source inherited old identity")
	}
}
