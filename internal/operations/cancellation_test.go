package operations

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestSafeCancellationCanBeConditionallyUndone(t *testing.T) {
	for _, stage := range []string{"verified", "before_retire"} {
		t.Run(stage, func(t *testing.T) {
			e, op, original := operationFixture(t, "move")
			ctx := context.Background()
			e.Fault = func(point string, _ int) error {
				if point != stage {
					return nil
				}
				job, err := e.Store.Job(ctx, *op.Job)
				if err != nil {
					return err
				}
				return e.Store.ControlJob(ctx, job.ID, job.Revision, false)
			}
			if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation not observed at safe checkpoint", err)
			}
			if _, err := os.Stat(original); err != nil {
				t.Fatal("cancelled move retired original", err)
			}
			e.Fault = nil
			undo, err := e.Store.QueueOperationUndo(ctx, op.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *undo.Job}, nil); err != nil {
				t.Fatal("cancelled operation undo", err)
			}
			current, err := e.Store.Operation(ctx, op.ID)
			if err != nil || current.State != "undone" {
				t.Fatal("undo checkpoint lost", err)
			}
		})
	}
}
