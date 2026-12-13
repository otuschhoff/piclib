package jobs

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestActiveJobLimitAlsoAppliesToManualRetry(t *testing.T) {
	engine, store, root, _ := fixture(t)
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	job := catalog.Job{Key: "failed-limit-fixture", Intent: "fixture", Kind: VerifyKind, Pool: "io", RootID: root.ID, RootRevision: root.Revision}
	failed, err := store.CreateJob(ctx, job, []catalog.JobItem{{Path: "missing", Error: "file_missing"}})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := root.Source.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	var first catalog.ID
	for i := range 64 {
		job.Key = fmt.Sprintf("queued-limit-fixture-%d", i)
		id, err := store.CreateJob(ctx, job, []catalog.JobItem{{Path: "one.jpg", Signature: sig}})
		if err != nil {
			t.Fatalf("active count %d: %v", i, err)
		}
		if i == 0 {
			first = id
		}
	}
	job.Key = "over-limit-fixture"
	if _, err := store.CreateJob(ctx, job, []catalog.JobItem{{Path: "one.jpg", Signature: sig}}); !errors.Is(err, catalog.ErrBusy) {
		t.Fatalf("65th active job accepted: %v", err)
	}
	current, err := store.Job(ctx, failed)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ControlJob(ctx, failed, current.Revision, true); !errors.Is(err, catalog.ErrBusy) {
		t.Fatalf("retry bypassed capacity: %v", err)
	}
	active, err := store.Job(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ControlJob(ctx, first, active.Revision, false); err != nil {
		t.Fatal(err)
	}
	if err := store.ControlJob(ctx, failed, current.Revision, true); err != nil {
		t.Fatalf("retry not admitted after capacity freed: %v", err)
	}
}
