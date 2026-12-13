package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestEventsCoalesceBurstsWithoutIdleCallbacksAndStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var callbacks, unsubscribed int
		e := &Engine{
			ctx: ctx, dirty: make(chan struct{}, 1),
			changed: func() { callbacks++ }, unsubscribe: func() { unsubscribed++ },
		}
		e.wg.Add(1)
		go e.events()
		synctest.Wait()
		time.Sleep(time.Hour)
		if callbacks != 0 {
			t.Fatal("idle callback", callbacks)
		}
		for range 100 {
			e.signal()
		}
		synctest.Wait()
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		if callbacks != 1 {
			t.Fatal("burst not coalesced", callbacks)
		}
		time.Sleep(time.Hour)
		if callbacks != 1 {
			t.Fatal("idle callback after burst", callbacks)
		}
		e.signal()
		synctest.Wait()
		cancel()
		e.wg.Wait()
		time.Sleep(time.Second)
		if callbacks != 1 || unsubscribed != 1 {
			t.Fatal("shutdown left pending work", callbacks, unsubscribed)
		}
	})
}

func TestCatalogEnqueueWakesIdleEngineWithoutNotify(t *testing.T) {
	e, store, root, _ := fixture(t)
	ctx := context.Background()
	first, err := e.Verify(ctx, root.ID, []string{"one.jpg"}, "settle-before-direct")
	if err != nil {
		t.Fatal(err)
	}
	terminal(t, store, first.ID)
	sig, err := root.Source.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		id, err := store.CreateJob(ctx, catalog.Job{Key: fmt.Sprintf("direct-%d", i), Intent: "direct", Kind: VerifyKind, Pool: "io", RootID: root.ID, RootRevision: root.Revision}, []catalog.JobItem{{Path: "one.jpg", Signature: sig}})
		if err != nil {
			t.Fatal(err)
		}
		if out := terminal(t, store, id); out.State != "completed" {
			t.Fatal(out)
		}
	}
}

func TestCatalogEnqueueStartsAllWorkersBeforeCompletion(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	handler := Handler{Kind: VerifyKind, Pool: "io", Run: func(ctx context.Context, _ source.Root, item catalog.JobItem, _ func(int64) error) (source.Result, error) {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return source.Result{}, ctx.Err()
		case <-release:
		}
		hash := sha256.Sum256([]byte("fixture"))
		return source.Result{SHA256: hex.EncodeToString(hash[:]), Bytes: item.Signature.Size}, nil
	}}
	_, store, root, _ := fixture(t, handler)
	sig, err := root.Source.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		_, err := store.CreateJob(t.Context(), catalog.Job{Key: fmt.Sprintf("parallel-direct-%d", i), Intent: "parallel", Kind: VerifyKind, Pool: "io", RootID: root.ID, RootRevision: root.Revision}, []catalog.JobItem{{Path: "one.jpg", Signature: sig}})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("idle worker did not start while another worker remained blocked")
		}
	}
	close(release)
}

func TestCatalogQueuedWorkResumesWithoutNotify(t *testing.T) {
	e, store, root, _ := fixture(t)
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	sig, err := root.Source.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateJob(t.Context(), catalog.Job{Key: "startup-direct", Intent: "startup", Kind: VerifyKind, Pool: "io", RootID: root.ID, RootRevision: root.Revision}, []catalog.JobItem{{Path: "one.jpg", Signature: sig}})
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := New(t.Context(), store, e.library, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if out := terminal(t, store, id); out.State != "completed" {
		t.Fatal(out)
	}
}

func fixture(t *testing.T, handlers ...Handler) (*Engine, *catalog.Store, catalog.AuthorizedRoot, string) {
	t.Helper()
	base := t.TempDir()
	library := filepath.Join(base, "state")
	store, err := catalog.Open(context.Background(), library)
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(context.Background(), store, library, nil, handlers...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	path := filepath.Join(base, "photos")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "one.jpg"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := e.Authorize(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return e, store, root, path
}
func terminal(t *testing.T, store *catalog.Store, id catalog.ID) catalog.Job {
	t.Helper()
	deadline := time.NewTimer(12 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		job, err := store.Job(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		switch job.State {
		case "completed", "completed_with_errors", "failed", "cancelled":
			return job
		}
		select {
		case <-deadline.C:
			t.Fatalf("job did not terminate: %+v", job)
		case <-ticker.C:
		}
	}
}
func TestVerificationPartialOutcomesAndIdempotency(t *testing.T) {
	e, store, root, path := fixture(t)
	ctx := context.Background()
	job, err := e.Verify(ctx, root.ID, []string{"one.jpg", "missing.jpg"}, "request-one")
	if err != nil {
		t.Fatal(err)
	}
	finished := terminal(t, store, job.ID)
	if finished.State != "completed_with_errors" || finished.Completed != 1 || finished.Failed != 1 {
		t.Fatalf("partial: %+v", finished)
	}
	items, err := store.JobItems(ctx, job.ID, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("fixture"))
	if items[0].SHA256 != hex.EncodeToString(hash[:]) || items[1].SHA256 != "" || items[1].State != "failed" || items[1].Error != "file_missing" {
		t.Fatalf("outcomes: %+v", items)
	}
	same, err := e.Verify(ctx, root.ID, []string{"one.jpg", "missing.jpg"}, "request-one")
	if err != nil || same.ID != job.ID {
		t.Fatalf("duplicate job: %+v %v", same, err)
	}
	if _, err := e.Verify(ctx, root.ID, []string{"one.jpg"}, "request-one"); err == nil {
		t.Fatal("request key reused for different intent")
	}
	data, err := os.ReadFile(filepath.Join(path, "one.jpg"))
	if err != nil || string(data) != "fixture" {
		t.Fatal("source mutated")
	}
	if err := e.Revoke(ctx, root.ID, root.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Verify(ctx, root.ID, []string{"one.jpg"}, "request-two"); err == nil {
		t.Fatal("revoked source used")
	}
}
func TestBoundedWorkersCancelAndRetry(t *testing.T) {
	var running, max atomic.Int32
	started := make(chan struct{}, 10)
	release := make(chan struct{})
	handler := Handler{Kind: VerifyKind, Pool: "io", Run: func(ctx context.Context, _ source.Root, item catalog.JobItem, _ func(int64) error) (source.Result, error) {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			old := max.Load()
			if n <= old || max.CompareAndSwap(old, n) {
				break
			}
		}
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return source.Result{}, ctx.Err()
		case <-release:
		}
		hash := sha256.Sum256([]byte("fixture"))
		return source.Result{SHA256: hex.EncodeToString(hash[:]), Bytes: item.Signature.Size}, nil
	}}
	e, store, root, path := fixture(t, handler)
	ctx := context.Background()
	for _, name := range []string{"two.jpg", "three.jpg"} {
		if err := os.WriteFile(filepath.Join(path, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	job, err := e.Verify(ctx, root.ID, []string{"one.jpg", "two.jpg", "three.jpg"}, "bounded-job")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("worker did not begin")
		}
	}
	current, err := store.Job(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Control(ctx, job.ID, current.Revision, false); err != nil {
		t.Fatal(err)
	}
	finished := terminal(t, store, job.ID)
	if finished.State != "cancelled" || finished.Completed != 0 || finished.Cancelled != 3 || max.Load() != 2 {
		t.Fatalf("cancel/pool bound: %+v max=%d", finished, max.Load())
	}
	close(release)
	if err := e.Control(ctx, job.ID, finished.Revision, true); err != nil {
		t.Fatal(err)
	}
	finished = terminal(t, store, job.ID)
	if finished.State != "completed" || finished.Completed != 3 {
		t.Fatalf("retry: %+v", finished)
	}
}
func TestGracefulInterruptionPreservesCheckpoints(t *testing.T) {
	started := make(chan struct{}, 1)
	handler := Handler{Kind: VerifyKind, Pool: "io", Run: func(ctx context.Context, _ source.Root, _ catalog.JobItem, progress func(int64) error) (source.Result, error) {
		if err := progress(2); err != nil {
			return source.Result{}, err
		}
		started <- struct{}{}
		<-ctx.Done()
		return source.Result{}, ctx.Err()
	}}
	e, store, root, _ := fixture(t, handler)
	ctx := context.Background()
	job, err := e.Verify(ctx, root.ID, []string{"one.jpg"}, "restart-job")
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	stopped, err := store.Job(ctx, job.ID)
	if err != nil || stopped.State != "interrupted" || stopped.Completed != 0 {
		t.Fatalf("interrupted: %+v %v", stopped, err)
	}
	next, err := New(ctx, store, e.library, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	finished := terminal(t, store, job.ID)
	if finished.State != "completed" {
		t.Fatalf("restart: %+v", finished)
	}
}
func TestTransientRetriesAreBounded(t *testing.T) {
	var attempts atomic.Int32
	handler := Handler{Kind: VerifyKind, Pool: "io", Run: func(context.Context, source.Root, catalog.JobItem, func(int64) error) (source.Result, error) {
		attempts.Add(1)
		return source.Result{}, &source.Failure{Code: "source_unavailable", Retryable: true}
	}}
	e, store, root, _ := fixture(t, handler)
	job, err := e.Verify(context.Background(), root.ID, []string{"one.jpg"}, "retry-bound")
	if err != nil {
		t.Fatal(err)
	}
	finished := terminal(t, store, job.ID)
	if finished.State != "failed" || finished.Failed != 1 || finished.Completed != 0 || attempts.Load() != 3 {
		t.Fatalf("retry bound: %+v calls=%d", finished, attempts.Load())
	}
}
