package drivesync

import (
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/jobs"
)

func TestRealSchedulerRunsDriveAndRecoverableNativeImportJobs(t *testing.T) {
	f := fixture(t, false)
	incoming := []byte("fixture:scheduler incoming")
	f.provider.files["incoming"] = driveprovider.File{ID: "incoming", Name: "incoming.jpg", OwnedByMe: true, Parents: []string{"folder"}, Size: int64(len(incoming)), ETag: `"incoming"`}
	f.provider.data["incoming"] = incoming
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-remote")
	scheduler, err := jobs.New(f.ctx, f.store, f.service.cfg.Library, nil, f.service.Handler(), f.service.cfg.Operations.Handler())
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		current, err := f.service.plan(f.ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == "verified" {
			return
		}
		if current.State == "needs_review" {
			t.Fatal("scheduler could not advance approved Drive plan")
		}
		if current.State != "awaiting_import" {
			continue
		}
		complete := true
		for _, checkpoint := range current.Progress {
			if checkpoint.OperationID != "" {
				op, err := f.store.Operation(f.ctx, checkpoint.OperationID)
				if err != nil {
					t.Fatal(err)
				}
				complete = complete && op.State == "completed"
			}
		}
		job, err := f.store.Job(f.ctx, current.JobID)
		if err != nil {
			t.Fatal(err)
		}
		if complete && job.State == "completed" {
			if _, err := f.service.Retry(f.ctx, current.ID); err != nil {
				t.Fatal(err)
			}
			scheduler.Notify()
		}
	}
	current, _ := f.service.plan(f.ctx, p.ID)
	t.Fatalf("real scheduler did not finish durable native sync: %s", current.State)
}
