package scanning

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestTransientEntryRetriesAreBoundedAndPersisted(t *testing.T) {
	s, store, _, root, path := setup(t)
	var attempts atomic.Int32
	s.Extract = func(context.Context, *os.File) (catalog.Extraction, error) {
		attempts.Add(1)
		return catalog.Extraction{}, &source.Failure{Code: "source_unavailable", Retryable: true}
	}
	photo(t, filepath.Join(path, "one.jpg"))
	run := complete(t, s, root.ID, "bounded-transient-retries")
	entries, err := store.Discoveries(context.Background(), run.JobID, "", "")
	if err != nil || len(entries) != 1 || entries[0].Attempts != 3 || attempts.Load() != 3 || run.Failed != 1 {
		t.Fatalf("unbounded/lost attempts: %+v %+v %v", run, entries, err)
	}
}
func TestInterruptedScanResumesDurableEntryCheckpoints(t *testing.T) {
	s, store, engine, root, path := setup(t)
	for index := range 8 {
		photo(t, filepath.Join(path, fmt.Sprintf("photo-%02d.jpg", index)))
	}
	var calls atomic.Int32
	blocked := make(chan struct{})
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		if calls.Add(1) == 2 {
			close(blocked)
			<-ctx.Done()
			return catalog.Extraction{}, ctx.Err()
		}
		config, kind, err := image.DecodeConfig(file)
		return catalog.Extraction{Format: kind, Width: config.Width, Height: config.Height}, err
	}
	job, err := s.Start(context.Background(), root.ID, "interrupted-scan-checkpoints", false)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("second entry did not start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		ready, err := store.Discoveries(t.Context(), job.ID, "", "ready")
		if err != nil {
			t.Fatal(err)
		}
		if len(ready) == 7 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("completed extraction did not checkpoint while its peer remained blocked")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := store.Discoveries(context.Background(), job.ID, "", "ready")
	if err != nil || len(entries) != 7 {
		t.Fatalf("verified checkpoint lost: %+v %v", entries, err)
	}
	var resumed atomic.Int32
	next := New(store, func(_ context.Context, file *os.File) (catalog.Extraction, error) {
		resumed.Add(1)
		config, kind, err := image.DecodeConfig(file)
		return catalog.Extraction{Format: kind, Width: config.Width, Height: config.Height}, err
	})
	restarted, err := jobs.New(context.Background(), store, filepath.Join(filepath.Dir(path), "state"), nil, next.Handler())
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	next.Bind(restarted)
	run := complete(t, next, root.ID, "interrupted-scan-checkpoints")
	if run.State != "completed" || run.Cataloged != 8 || resumed.Load() != 1 {
		t.Fatalf("recovery reread completed extraction or lost identity: %+v calls=%d", run, resumed.Load())
	}
}
func TestDeletedPhotoIsNotResurrectedByRename(t *testing.T) {
	s, store, _, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	complete(t, s, root.ID, "deleted-initial")
	old, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.Photo(ctx, old.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePhoto(ctx, p.ID, p.Revision); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(path, "one.jpg"), filepath.Join(path, "moved.jpg")); err != nil {
		t.Fatal(err)
	}
	run := complete(t, s, root.ID, "deleted-renamed")
	if run.Review != 1 || run.Cataloged != 0 {
		t.Fatalf("deleted photo resurrected: %+v", run)
	}
}
