package scanning

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestExplicitReplacementRelinkPreservesChosenAnnotations(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	name := filepath.Join(path, "one.jpg")
	photo(t, name)
	complete(t, s, root.ID, "manual-initial")
	old, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.Photo(ctx, old.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePhoto(ctx, p.ID, p.Revision, "chosen identity"); err != nil {
		t.Fatal(err)
	}
	photo(t, filepath.Join(path, "replacement.jpg"))
	if err := os.Rename(filepath.Join(path, "replacement.jpg"), name); err != nil {
		t.Fatal(err)
	}
	run := complete(t, s, root.ID, "manual-replacement")
	entries, err := store.Discoveries(ctx, run.JobID, "", "review")
	if err != nil || len(entries) != 1 {
		t.Fatalf("review missing: %+v %v", entries, err)
	}
	entry := entries[0]
	if _, err := s.Resolve(ctx, entry.ID, old.ID, entry.Revision+1, false); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	id, err := s.Resolve(ctx, entry.ID, old.ID, entry.Revision, false)
	if err != nil || id != old.ID {
		t.Fatalf("manual association lost identity: %s %v", id, err)
	}
	p, err = store.Photo(ctx, old.PhotoID)
	if err != nil || p.Description != "chosen identity" {
		t.Fatalf("manual relink lost annotation: %+v %v", p, err)
	}
	run, err = store.Scan(ctx, run.JobID)
	if err != nil || run.Review != 0 || run.State != "completed" {
		t.Fatalf("resolved review remains incomplete: %+v %v", run, err)
	}
	if _, err := s.Resolve(ctx, entry.ID, old.ID, entry.Revision, false); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("decision replay accepted: %v", err)
	}
}
func TestCancelledQueuedControllerUpdatesScanHistory(t *testing.T) {
	s, store, engine, root, _ := setup(t)
	ctx := context.Background()
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateScan(ctx, root, "queued-controller-cancel", false)
	if err != nil {
		t.Fatal(err)
	}
	job, err := store.Job(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ControlJob(ctx, id, job.Revision, false); err != nil {
		t.Fatal(err)
	}
	run, err := store.Scan(ctx, id)
	if err != nil || run.State != "cancelled" || run.InventoryComplete {
		t.Fatalf("queued run stuck active: %+v %v", run, err)
	}
	if _, err := s.Start(ctx, root.ID, "after-queued-cancel", false); err != nil {
		t.Fatalf("cancelled scan blocked later pass: %v", err)
	}
}
