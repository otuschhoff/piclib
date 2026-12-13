package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestDurableLeaseRecoveryAndCompletedCheckpoints(t *testing.T) {
	ctx := context.Background()
	store, library := testStore(t)
	path := filepath.Join(t.TempDir(), "photos")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "one"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "two"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := source.Authorize(path, library)
	if err != nil {
		t.Fatal(err)
	}
	authorized, err := store.AuthorizeRoot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := root.Inspect("one")
	if err != nil {
		t.Fatal(err)
	}
	two, err := root.Inspect("two")
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateJob(ctx, Job{Key: "durable-key", Intent: "intent", Kind: "verify-sha256-v1", Pool: "io", RootID: authorized.ID, RootRevision: authorized.Revision}, []JobItem{{Path: "one", Signature: sig}, {Path: "two", Signature: two}})
	if err != nil {
		t.Fatal(err)
	}

	_, first, err := store.ClaimJobItem(ctx, "verify-sha256-v1", "io")
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("data"))
	if err := store.FinishJobItem(ctx, first, source.Result{SHA256: hex.EncodeToString(digest[:]), Bytes: 4}, nil, false); err != nil {
		t.Fatal(err)
	}
	_, second, err := store.ClaimJobItem(ctx, "verify-sha256-v1", "io")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.JobProgress(ctx, second, 2); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.RecoverJobs(ctx); err != nil {
		t.Fatal(err)
	}
	job, err := reopened.Job(ctx, id)
	if err != nil || job.Completed != 1 || job.State != "interrupted" {
		t.Fatalf("restart state: %+v %v", job, err)
	}
	_, reclaimed, err := reopened.ClaimJobItem(ctx, "verify-sha256-v1", "io")
	if err != nil {
		t.Fatal(err)
	}
	if reclaimed.Ordinal != second.Ordinal || reclaimed.Lease == second.Lease || reclaimed.Bytes != 0 {
		t.Fatalf("lease recovery: %+v", reclaimed)
	}
	if err := reopened.FinishJobItem(ctx, second, source.Result{}, &source.Failure{Code: "late"}, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale worker accepted: %v", err)
	}
	if err := reopened.ControlJob(ctx, id, job.Revision, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale control accepted: %v", err)
	}
}
