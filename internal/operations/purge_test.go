package operations

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func completedCleanupFixture(t *testing.T) (*Engine, catalog.Operation, string) {
	t.Helper()
	ctx := context.Background()
	e, op, removed, keeper := cleanupFixture(t)
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
		t.Fatal(err)
	}
	op, err := e.Store.Operation(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if op.State != "completed" {
		t.Fatalf("expected completed cleanup, got %+v", op)
	}
	if _, err := os.Stat(removed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected removed file retired, got %v", err)
	}
	return e, op, keeper
}

func TestRecoveryPurgeGuardsUnlinkAndUndoConflict(t *testing.T) {
	ctx := context.Background()
	e, op, keeper := completedCleanupFixture(t)
	f := op.Plan.Files[0]
	srcRoot, err := e.Store.AuthorizedRoot(ctx, *f.SourceRoot)
	if err != nil {
		t.Fatal(err)
	}
	recoveryDiskPath := filepath.Join(srcRoot.Source.Path, f.Recovery)
	expectedBytes, err := os.ReadFile(recoveryDiskPath)
	if err != nil {
		t.Fatal(err)
	}

	items, err := e.Store.RecoveryItems(ctx, false, 100)
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 recovery item, got %+v %v", items, err)
	}
	if items[0].Eligible30d || items[0].LiveKeeperCount != 1 || !items[0].IsDuplicateCleanup {
		t.Fatalf("unexpected recovery item metadata: %+v", items[0])
	}

	// 1. Within 30-day cooling-off without override -> blocked, file retained.
	res, err := e.PurgeRecovery(ctx, PurgeRecoveryRequest{
		RequestID: uuid.NewString(),
		Mode:      "unlink",
		Items:     []PurgeRecoveryItemRequest{{OperationID: op.ID, Ordinal: 1}},
	})
	if err != nil || res.PurgedCount != 0 || res.FailedCount != 1 || !strings.Contains(res.Items[0].Error, "cooling_off_active") {
		t.Fatalf("expected cooling_off_active block, got %+v %v", res, err)
	}
	if _, err := os.Stat(recoveryDiskPath); err != nil {
		t.Fatalf("recovery file should remain during cooling-off: %v", err)
	}

	// 2. Keeper missing on disk -> blocked by live-keeper verification.
	keeperBackup := keeper + ".bak"
	if err := os.Rename(keeper, keeperBackup); err != nil {
		t.Fatal(err)
	}
	res, err = e.PurgeRecovery(ctx, PurgeRecoveryRequest{
		RequestID:          uuid.NewString(),
		Mode:               "unlink",
		Items:              []PurgeRecoveryItemRequest{{OperationID: op.ID, Ordinal: 1}},
		OverrideCoolingOff: true,
	})
	if err != nil || res.PurgedCount != 0 || res.FailedCount != 1 || !strings.Contains(res.Items[0].Error, "no_live_keeper") {
		t.Fatalf("expected no_live_keeper block, got %+v %v", res, err)
	}
	if err := os.Rename(keeperBackup, keeper); err != nil {
		t.Fatal(err)
	}

	// 3. Revoked write authority on recovery root -> blocked.
	if err := e.Store.SetWriteAuthority(ctx, srcRoot.ID, srcRoot.Revision, false); err != nil {
		t.Fatal(err)
	}
	res, err = e.PurgeRecovery(ctx, PurgeRecoveryRequest{
		RequestID:          uuid.NewString(),
		Mode:               "unlink",
		Items:              []PurgeRecoveryItemRequest{{OperationID: op.ID, Ordinal: 1}},
		OverrideCoolingOff: true,
	})
	if err != nil || res.PurgedCount != 0 || res.FailedCount != 1 {
		t.Fatalf("expected write-authority rejection, got %+v %v", res, err)
	}
	if err := e.Store.SetWriteAuthority(ctx, srcRoot.ID, srcRoot.Revision, true); err != nil {
		t.Fatal(err)
	}

	// 4. Valid unlink with cooling-off override -> physically removes file, updates summary, blocks undo.
	res, err = e.PurgeRecovery(ctx, PurgeRecoveryRequest{
		RequestID:          uuid.NewString(),
		Mode:               "unlink",
		Items:              []PurgeRecoveryItemRequest{{OperationID: op.ID, Ordinal: 1}},
		OverrideCoolingOff: true,
	})
	if err != nil || res.PurgedCount != 1 || res.FailedCount != 0 || res.ReclaimedBytes != int64(len(expectedBytes)) {
		t.Fatalf("expected successful unlink purge, got %+v %v", res, err)
	}
	if _, err := os.Stat(recoveryDiskPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery file still exists after unlink: %v", err)
	}
	summary, err := e.Store.RecoverySummary(ctx)
	if err != nil || summary.TrackedBytes != 0 || summary.PurgedBytes != int64(len(expectedBytes)) {
		t.Fatalf("unexpected recovery summary after purge: %+v %v", summary, err)
	}
	if _, err := e.Store.QueueOperationUndo(ctx, op.ID); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("expected ErrConflict when undoing purged operation, got %v", err)
	}
}

func TestRecoveryPurgeTrashModeMovesFileToTrash(t *testing.T) {
	ctx := context.Background()
	trashDir := t.TempDir()

	e, op, _ := completedCleanupFixture(t)
	e.TrashDir = trashDir
	f := op.Plan.Files[0]
	srcRoot, err := e.Store.AuthorizedRoot(ctx, *f.SourceRoot)
	if err != nil {
		t.Fatal(err)
	}
	recoveryDiskPath := filepath.Join(srcRoot.Source.Path, f.Recovery)
	expectedBytes, err := os.ReadFile(recoveryDiskPath)
	if err != nil {
		t.Fatal(err)
	}

	res, err := e.PurgeRecovery(ctx, PurgeRecoveryRequest{
		RequestID:          uuid.NewString(),
		Mode:               "trash",
		Items:              []PurgeRecoveryItemRequest{{OperationID: op.ID, Ordinal: 1}},
		OverrideCoolingOff: true,
	})
	if err != nil || res.PurgedCount != 1 || res.FailedCount != 0 || res.ReclaimedBytes != int64(len(expectedBytes)) {
		t.Fatalf("expected successful trash purge, got %+v %v", res, err)
	}
	if _, err := os.Stat(recoveryDiskPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery file still exists after trash move: %v", err)
	}
	entries, err := os.ReadDir(trashDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 file in trash dir, got %v %v", entries, err)
	}
	trashed, err := os.ReadFile(filepath.Join(trashDir, entries[0].Name()))
	if err != nil || string(trashed) != string(expectedBytes) {
		t.Fatalf("trashed file content mismatch: %v", err)
	}
}
