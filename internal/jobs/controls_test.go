package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestCancelIsolationAndRunningRootRevocation(t *testing.T) {
	started := make(chan catalog.ID, 2)
	handler := Handler{Kind: VerifyKind, Pool: "io", Run: func(ctx context.Context, _ source.Root, item catalog.JobItem, _ func(int64) error) (source.Result, error) {
		started <- item.JobID
		<-ctx.Done()
		return source.Result{}, ctx.Err()
	}}
	engine, store, root, _ := fixture(t, handler)
	ctx := context.Background()
	first, err := engine.Verify(ctx, root.ID, []string{"one.jpg"}, "cancel-isolation-one")
	if err != nil {
		t.Fatal(err)
	}

	second, err := engine.Verify(ctx, root.ID, []string{"one.jpg"}, "cancel-isolation-two")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("workers did not start")
		}
	}
	current, err := store.Job(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Control(ctx, first.ID, current.Revision, false); err != nil {
		t.Fatal(err)
	}
	if ended := terminal(t, store, first.ID); ended.State != "cancelled" {
		t.Fatalf("first: %+v", ended)
	}
	current, err = store.Job(ctx, second.ID)
	if err != nil || current.Running != 1 || current.State != "running" {
		t.Fatalf("unrelated work was cancelled: %+v %v", current, err)
	}
	if err := engine.Revoke(ctx, root.ID, root.Revision); err != nil {
		t.Fatal(err)
	}
	if ended := terminal(t, store, second.ID); ended.State != "cancelled" || ended.Completed != 0 {
		t.Fatalf("revoked work: %+v", ended)
	}
}

func TestInferencePauseDoesNotConsumeRetryAfterImmediateResume(t *testing.T) {
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{})
	release := make(chan struct{}, 1)
	var attempts atomic.Int32
	handler := Handler{Kind: "inference-pause-fixture", Pool: "inference", Run: func(ctx context.Context, _ source.Root, item catalog.JobItem, _ func(int64) error) (source.Result, error) {
		if attempts.Add(1) == 1 {
			started <- struct{}{}
			<-ctx.Done()
			close(cancelled)
			<-release
			return source.Result{}, ctx.Err()
		}
		hash := sha256.Sum256([]byte("fixture"))
		return source.Result{SHA256: hex.EncodeToString(hash[:]), Bytes: item.Signature.Size}, nil
	}}
	engine, store, root, _ := fixture(t, handler)
	t.Cleanup(func() {
		select {
		case release <- struct{}{}:
		default:
		}
	})
	sig, err := root.Source.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateJob(context.Background(), catalog.Job{Key: "inference-interruption", Intent: "fixture", Kind: handler.Kind, Pool: "inference", RootID: root.ID, RootRevision: root.Revision}, []catalog.JobItem{{Path: "one.jpg", Signature: sig}})
	if err != nil {
		t.Fatal(err)
	}
	engine.signal()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("inference not started")
	}
	engine.SetInteractive(true)
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("inference not paused")
	}
	engine.SetInteractive(false)
	release <- struct{}{}
	if ended := terminal(t, store, id); ended.State != "completed" {
		t.Fatalf("inference did not resume: %+v", ended)
	}
	items, err := store.JobItems(context.Background(), id, 0, 1)
	if err != nil || len(items) != 1 || items[0].Attempts != 1 {
		t.Fatalf("pause consumed failure attempt: %+v %v", items, err)
	}
}

func TestUnavailableRootRestorationResumesPinnedFile(t *testing.T) {
	engine, store, root, path := fixture(t)
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	sig, err := root.Source.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	offline := filepath.Join(filepath.Dir(path), "offline")
	if err := os.Rename(path, offline); err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateJob(context.Background(), catalog.Job{Key: "unavailable-root-fixture", Intent: "fixture", Kind: VerifyKind, Pool: "io", RootID: root.ID, RootRevision: root.Revision}, []catalog.JobItem{{Path: "one.jpg", Signature: sig}})
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := New(context.Background(), store, engine.library, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := resumed.Close(); err != nil {
			t.Error(err)
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		items, err := store.JobItems(context.Background(), id, 0, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 1 && items[0].Error == "root_unavailable" && items[0].State == "pending" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing drive not reported: %+v", items)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.Rename(offline, path); err != nil {
		t.Fatal(err)
	}
	if ended := terminal(t, store, id); ended.State != "completed" || ended.Completed != 1 {
		t.Fatalf("restored root: %+v", ended)
	}
}
