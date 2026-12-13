package operations

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestOperationRejectsBoundaryChangesWithoutRetiringOriginal(t *testing.T) {
	for _, scenario := range []string{"write revoked", "read revoked", "source changed", "temporary changed", "destination changed", "retirement destination changed"} {
		t.Run(scenario, func(t *testing.T) {
			e, op, original := operationFixture(t, "move")
			ctx := context.Background()
			f := op.Plan.Files[0]
			ran := false
			e.Fault = func(stage string, _ int) error {
				want := "verified"
				if scenario == "destination changed" {
					want = "before_catalog"
				}
				if scenario == "retirement destination changed" {
					want = "before_retire"
				}
				if stage != want {
					return nil
				}
				ran = true
				switch scenario {
				case "write revoked":
					return e.Store.SetWriteAuthority(ctx, op.Plan.Destination.ID, op.Plan.Destination.Revision, false)
				case "read revoked":
					return e.Store.RevokeRoot(ctx, *f.SourceRoot, f.SourceRevision)
				case "source changed":
					return os.WriteFile(original, []byte("external source edit"), 0600)
				case "temporary changed":
					return os.WriteFile(filepath.Join(op.Plan.Destination.Source.Path, f.Temporary), []byte("external temp edit"), 0600)
				default:
					return os.WriteFile(filepath.Join(op.Plan.Destination.Source.Path, f.Destination), []byte("external destination edit"), 0600)
				}
			}
			if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err == nil {
				t.Fatal("boundary mutation accepted")
			}
			if !ran {
				t.Fatal("scenario not exercised")
			}
			if _, err := os.Stat(original); err != nil {
				t.Fatal("source retired after failed verification", err)
			}
		})
	}
}
func TestMutationLocksExcludeScansAndConcurrentPlans(t *testing.T) {
	e, op, _ := operationFixture(t, "copy")
	ctx := context.Background()
	sourceRoot, err := e.Store.AuthorizedRoot(ctx, *op.Plan.Files[0].SourceRoot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.CreateScan(ctx, sourceRoot, "conflicting-scan", false); !errors.Is(err, catalog.ErrBusy) {
		t.Fatal("scan accepted during mutation", err)
	}
	if _, err := e.Store.CreateScan(ctx, op.Plan.Destination, "destination-scan", false); !errors.Is(err, catalog.ErrBusy) {
		t.Fatal("destination scan accepted", err)
	}
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.CreateScan(ctx, sourceRoot, "after-copy-scan", false); err != nil {
		t.Fatal("completed mutation retained lock", err)
	}
}
func TestUndoRefusesLaterCatalogChanges(t *testing.T) {
	e, op, _ := operationFixture(t, "copy")
	ctx := context.Background()
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.CreatePhoto(ctx, "later catalog edit"); err != nil {
		t.Fatal(err)
	}
	current, err := e.Store.Operation(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	current.Mode = "undo"
	if _, err := e.undo(ctx, current); !errors.Is(err, catalog.ErrConflict) {
		t.Fatal("undo accepted later catalog changes", err)
	}
}
