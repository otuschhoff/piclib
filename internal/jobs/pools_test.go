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

func TestIndependentPoolsAndInferencePause(t *testing.T) {
	rawStarted := make(chan struct{}, 4)
	inferenceStarted := make(chan struct{}, 1)
	release := make(chan struct{})
	var active, max atomic.Int32
	success := func(item catalog.JobItem) source.Result {
		sum := sha256.Sum256([]byte("fixture"))
		return source.Result{SHA256: hex.EncodeToString(sum[:]), Bytes: item.Signature.Size}
	}
	raw := Handler{Kind: "raw-fixture", Pool: "raw", Run: func(ctx context.Context, _ source.Root, item catalog.JobItem, _ func(int64) error) (source.Result, error) {
		n := active.Add(1)
		defer active.Add(-1)
		max.Store(maximum(max.Load(), n))
		rawStarted <- struct{}{}
		select {
		case <-ctx.Done():
			return source.Result{}, ctx.Err()
		case <-release:
		}
		return success(item), nil
	}}
	inference := Handler{Kind: "inference-fixture", Pool: "inference", Run: func(_ context.Context, _ source.Root, item catalog.JobItem, _ func(int64) error) (source.Result, error) {
		inferenceStarted <- struct{}{}
		return success(item), nil
	}}
	e, store, root, path := fixture(t, raw, inference)
	ctx := context.Background()
	e.SetInteractive(true)
	if err := os.WriteFile(filepath.Join(path, "two.jpg"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	sig, err := root.Source.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	two, err := root.Source.Inspect("two.jpg")
	if err != nil {
		t.Fatal(err)
	}
	rawID, err := store.CreateJob(ctx, catalog.Job{Key: "raw-pool-key", Intent: "raw", Kind: raw.Kind, Pool: raw.Pool, RootID: root.ID, RootRevision: root.Revision}, []catalog.JobItem{{Path: "one.jpg", Signature: sig}, {Path: "two.jpg", Signature: two}})
	if err != nil {
		t.Fatal(err)
	}
	inferenceID, err := store.CreateJob(ctx, catalog.Job{Key: "inference-key", Intent: "inference", Kind: inference.Kind, Pool: inference.Pool, RootID: root.ID, RootRevision: root.Revision}, []catalog.JobItem{{Path: "one.jpg", Signature: sig}})
	if err != nil {
		t.Fatal(err)
	}
	e.signal()
	select {
	case <-rawStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("RAW worker did not begin")
	}
	select {
	case <-inferenceStarted:
		t.Fatal("inference ran during interactive work")
	case <-time.After(50 * time.Millisecond):
	}
	verify, err := e.Verify(ctx, root.ID, []string{"one.jpg"}, "io-independent")
	if err != nil {
		t.Fatal(err)
	}
	if job := terminal(t, store, verify.ID); job.State != "completed" {
		t.Fatalf("RAW blocked I/O: %+v", job)
	}
	close(release)
	if job := terminal(t, store, rawID); job.State != "completed" || max.Load() != 1 {
		t.Fatalf("RAW pool limit: %+v max=%d", job, max.Load())
	}
	e.SetInteractive(false)
	if job := terminal(t, store, inferenceID); job.State != "completed" {
		t.Fatalf("inference did not resume: %+v", job)
	}
}
func maximum(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}
