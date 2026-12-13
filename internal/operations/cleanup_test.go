package operations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func cleanupFixture(t *testing.T) (*Engine, catalog.Operation, string, string) {
	t.Helper()
	ctx := context.Background()
	e, first, _ := operationFixture(t, "copy")
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *first.Job}, nil); err != nil {
		t.Fatal(err)
	}
	first, err := e.Store.Operation(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	k, err := e.Store.ObservedFile(ctx, *first.Plan.Files[0].File)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := e.Store.AuthorizedRoot(ctx, *first.Plan.Files[0].SourceRoot)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	item := catalog.OperationFile{SourceRoot: &k.RootID, SourceRevision: first.Plan.Destination.Revision, Source: k.RelativePath, Signature: k.Signature, SHA256: k.SHA256, SourceFile: &k.ID, SourceFileRevision: k.Revision, Destination: "duplicate.jpg", Temporary: catalog.OperationTemporary("duplicate.jpg", id, 1), Recovery: ".piclib-recovery/" + id + "/source.jpg", UndoRecovery: ".piclib-recovery/" + id + "/undo.jpg"}
	rev, err := e.Store.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copyOp, err := e.Store.CreateOperation(ctx, catalog.Operation{ID: id, RequestHash: fixtureHash(id), Mode: "copy", Plan: catalog.OperationPlan{Destination: dest, Files: []catalog.OperationFile{item}}}, rev)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *copyOp.Job}, nil); err != nil {
		t.Fatal(err)
	}
	copyOp, err = e.Store.Operation(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	f, err := e.Store.ObservedFile(ctx, *copyOp.Plan.Files[0].File)
	if err != nil {
		t.Fatal(err)
	}
	id = uuid.NewString()
	item = catalog.OperationFile{SourceRoot: &f.RootID, SourceRevision: dest.Revision, Source: f.RelativePath, Signature: f.Signature, SHA256: f.SHA256, SourceFile: &f.ID, SourceFileRevision: f.Revision, Destination: k.RelativePath, Temporary: catalog.OperationTemporary(k.RelativePath, id, 1), Recovery: ".piclib-recovery/" + id + "/exact/duplicate.jpg", UndoRecovery: ".piclib-recovery/" + id + "/unused"}
	rev, err = e.Store.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	op, err := e.Store.CreateOperation(ctx, catalog.Operation{ID: id, RequestHash: fixtureHash(id), Mode: "move", Plan: catalog.OperationPlan{Destination: first.Plan.Destination, Files: []catalog.OperationFile{item}, Cleanup: &catalog.CleanupGuard{File: k, ByteCompare: true}}}, rev)
	if err != nil {
		t.Fatal(err)
	}
	return e, op, filepath.Join(dest.Source.Path, f.RelativePath), filepath.Join(first.Plan.Destination.Source.Path, k.RelativePath)
}

func fixtureHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func TestExactCleanupCrashRecoveryAndUndo(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"before_retire", "source_renamed", "retired"} {
		t.Run(stage, func(t *testing.T) {
			e, op, removed, keeper := cleanupFixture(t)
			if err := e.Store.Close(); err != nil {
				t.Fatal(err)
			}
			child := exec.Command(exe, "-test.run=^TestOperationCrashHelper$")
			child.Env = append(os.Environ(), "PICLIB_OPERATION_CRASH_LIBRARY="+e.Library, "PICLIB_OPERATION_CRASH_ID="+op.ID, "PICLIB_OPERATION_CRASH_STAGE="+stage)
			output, err := child.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 99 {
				t.Fatalf("crash not exercised: %v %s", err, output)
			}
			store, err := catalog.Open(context.Background(), e.Library)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			e.Store = store
			if _, err := e.run(context.Background(), source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(removed); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("removed copy not retired", err)
			}
			before, err := os.ReadFile(keeper)
			if err != nil {
				t.Fatal(err)
			}
			current, err := store.Operation(context.Background(), op.ID)
			if err != nil {
				t.Fatal(err)
			}
			current.Mode = "undo"
			if _, err := e.undo(context.Background(), current); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(removed)
			if err != nil || string(after) != string(before) {
				t.Fatal("undo lost bytes", err)
			}
			if _, err := os.Stat(keeper); err != nil {
				t.Fatal("undo touched keeper", err)
			}
		})
	}
}

func TestExactCleanupRefusesChangedKeeperOrRemovedBytes(t *testing.T) {
	for _, which := range []string{"keeper", "removed", "catalog", "late-keeper"} {
		t.Run(which, func(t *testing.T) {
			e, op, removed, keeper := cleanupFixture(t)
			switch which {
			case "keeper":
				if err := os.WriteFile(keeper, []byte("external edit"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "removed":
				if err := os.WriteFile(removed, []byte("external edit"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "catalog":
				if _, err := e.Store.CreatePhoto(context.Background(), "Later annotation"); err != nil {
					t.Fatal(err)
				}
			case "late-keeper":
				e.Fault = func(stage string, _ int) error {
					if stage == "before_retire" {
						return os.WriteFile(keeper, []byte("late edit"), 0o600)
					}
					return nil
				}
			}
			if _, err := e.run(context.Background(), source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err == nil {
				t.Fatal("unsafe cleanup accepted")
			}
			if _, err := os.Stat(removed); err != nil {
				t.Fatal("source lost", err)
			}
		})
	}
}

func TestExactCleanupNeedsWriteConsentOnlyOnRemovedRoot(t *testing.T) {
	e, op, _, _ := cleanupFixture(t)
	ctx := context.Background()
	if err := e.Store.SetWriteAuthority(ctx, op.Plan.Destination.ID, op.Plan.Destination.Revision, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
		t.Fatal("read-only keeper should suffice", err)
	}
	e, op, removed, _ := cleanupFixture(t)
	f := op.Plan.Files[0]
	if err := e.Store.SetWriteAuthority(ctx, *f.SourceRoot, f.SourceRevision, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err == nil {
		t.Fatal("cleanup without write approval")
	}
	if _, err := os.Stat(removed); err != nil {
		t.Fatal("source lost without consent", err)
	}
}

func TestExactCleanupChangedKeeperAfterRenameRetainsRecoverableCopy(t *testing.T) {
	e, op, removed, keeper := cleanupFixture(t)
	ctx := context.Background()
	e.Fault = func(stage string, _ int) error {
		if stage == "source_renamed" {
			return os.WriteFile(keeper, []byte("external keeper revision"), 0o600)
		}
		return nil
	}
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err == nil {
		t.Fatal("changed keeper not detected")
	}
	current, err := e.Store.Operation(ctx, op.ID)
	if err != nil || current.State != "needs_review" {
		t.Fatal(current, err)
	}
	entries, err := e.Store.OperationEntries(ctx, op.ID)
	if err != nil || entries[0].Recovered == nil {
		t.Fatal("recovered ownership lost", err)
	}
	e.Fault = nil
	current.Mode = "undo"
	if _, err := e.undo(ctx, current); err != nil {
		t.Fatal("could not restore safely after external keeper edit", err)
	}
	data, err := os.ReadFile(removed)
	if err != nil || string(data) != "synthetic verified photo payload" {
		t.Fatal("removed bytes lost", err)
	}
	data, err = os.ReadFile(keeper)
	if err != nil || string(data) != "external keeper revision" {
		t.Fatal("undo overwrote keeper edit", err)
	}
}

func TestBatchExactCleanupCrashRecoveryAndUndo(t *testing.T) {
	ctx := context.Background()
	e, first, _ := operationFixture(t, "copy")
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *first.Job}, nil); err != nil {
		t.Fatal(err)
	}
	first, err := e.Store.Operation(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	k, err := e.Store.ObservedFile(ctx, *first.Plan.Files[0].File)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := e.Store.AuthorizedRoot(ctx, *first.Plan.Files[0].SourceRoot)
	if err != nil {
		t.Fatal(err)
	}
	// Create 2 extra copies of keeper k in dest.
	var copies []catalog.ObservedFile
	for _, name := range []string{"dup-a.jpg", "dup-b.jpg"} {
		id := uuid.NewString()
		item := catalog.OperationFile{
			SourceRoot:         &k.RootID,
			SourceRevision:     first.Plan.Destination.Revision,
			Source:             k.RelativePath,
			Signature:          k.Signature,
			SHA256:             k.SHA256,
			SourceFile:         &k.ID,
			SourceFileRevision: k.Revision,
			Destination:        name,
			Temporary:          catalog.OperationTemporary(name, id, 1),
			Recovery:           ".piclib-recovery/" + id + "/source.jpg",
			UndoRecovery:       ".piclib-recovery/" + id + "/undo.jpg",
		}
		rev, err := e.Store.CatalogRevision(ctx)
		if err != nil {
			t.Fatal(err)
		}
		copyOp, err := e.Store.CreateOperation(ctx, catalog.Operation{
			ID:          id,
			RequestHash: fixtureHash(id),
			Mode:        "copy",
			Plan:        catalog.OperationPlan{Destination: dest, Files: []catalog.OperationFile{item}},
		}, rev)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *copyOp.Job}, nil); err != nil {
			t.Fatal(err)
		}
		copyOp, err = e.Store.Operation(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		f, err := e.Store.ObservedFile(ctx, *copyOp.Plan.Files[0].File)
		if err != nil {
			t.Fatal(err)
		}
		copies = append(copies, f)
	}

	batchID := uuid.NewString()
	var files []catalog.OperationFile
	var guardItems []catalog.CleanupItem
	for i, f := range copies {
		rid := f.ID
		rootID := f.RootID
		files = append(files, catalog.OperationFile{
			SourceRoot:         &rootID,
			SourceRevision:     dest.Revision,
			Source:             f.RelativePath,
			Signature:          f.Signature,
			SHA256:             f.SHA256,
			SourceFile:         &rid,
			SourceFileRevision: f.Revision,
			Destination:        k.RelativePath,
			Temporary:          catalog.OperationTemporary(k.RelativePath, batchID, i+1),
			Recovery:           ".piclib-recovery/" + batchID + "/exact/" + f.RelativePath,
			UndoRecovery:       ".piclib-recovery/" + batchID + "/unused",
		})
		guardItems = append(guardItems, catalog.CleanupItem{File: k, Root: first.Plan.Destination})
	}
	rev, err := e.Store.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	op, err := e.Store.CreateOperation(ctx, catalog.Operation{
		ID:          batchID,
		RequestHash: fixtureHash(batchID),
		Mode:        "move",
		Plan: catalog.OperationPlan{
			Destination: first.Plan.Destination,
			Files:       files,
			Cleanup:     &catalog.CleanupGuard{File: k, Items: guardItems, ByteCompare: true},
		},
	}, rev)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate interruption right before retiring ordinal 2, then resume cleanly.
	injected := false
	e.Fault = func(stage string, ordinal int) error {
		if stage == "before_retire" && ordinal == 2 && !injected {
			injected = true
			return errors.New("simulated interruption at ordinal 2")
		}
		return nil
	}
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err == nil {
		t.Fatal("expected simulated interruption")
	}
	e.Fault = nil
	if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
		t.Fatalf("resume after ordinal-2 interruption failed: %v", err)
	}

	for _, f := range copies {
		if _, err := os.Stat(filepath.Join(dest.Source.Path, f.RelativePath)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("batch copy %s not retired: %v", f.RelativePath, err)
		}
	}
	keeperPath := filepath.Join(first.Plan.Destination.Source.Path, k.RelativePath)
	keeperBytes, err := os.ReadFile(keeperPath)
	if err != nil {
		t.Fatal(err)
	}

	// Full batch undo restores all retired copies.
	current, err := e.Store.Operation(ctx, op.ID)
	if err != nil || current.State != "completed" {
		t.Fatalf("expected completed batch op, got %+v %v", current, err)
	}
	current.Mode = "undo"
	if _, err := e.undo(ctx, current); err != nil {
		t.Fatalf("batch undo failed: %v", err)
	}
	for _, f := range copies {
		restored, err := os.ReadFile(filepath.Join(dest.Source.Path, f.RelativePath))
		if err != nil || string(restored) != string(keeperBytes) {
			t.Fatalf("batch undo lost bytes for %s: %v", f.RelativePath, err)
		}
	}
}

func TestExactCleanupRejectsSharedIdentityBeforeQueuing(t *testing.T) {
	e, op, removed, keeper := cleanupFixture(t)
	op.ID = uuid.NewString()
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(keeper, removed); err != nil {
		t.Fatal(err)
	}
	root, err := e.Source(context.Background(), op.Plan.Files[0])
	if err != nil {
		t.Fatal(err)
	}
	a, err := os.Stat(removed)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(keeper)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(a, b) {
		t.Fatal("actual hard-link fixture did not share an inode")
	}
	if _, err := root.Inspect(op.Plan.Files[0].Source); err == nil || source.Classify(err).Code != "unsafe_file" {
		t.Fatal("hard-linked source was not refused", err)
	}
	op.Plan.Files[0].Signature = op.Plan.Cleanup.File.Signature
	rev, err := e.Store.CatalogRevision(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.CreateOperation(context.Background(), op, rev); !errors.Is(err, catalog.ErrConflict) {
		t.Fatal("shared inode was not refused", err)
	}
	for _, name := range []string{removed, keeper} {
		if _, err := os.Stat(name); err != nil {
			t.Fatal("rejected plan mutated files", err)
		}
	}
}

func TestExactCleanupUndoBoundariesAndConservativeCatalogGuard(t *testing.T) {
	for _, stage := range []string{"queued", "source_renamed", "retired", "undo_source_restored", "undo_cataloged", "later-edit"} {
		t.Run(stage, func(t *testing.T) {
			e, op, removed, keeper := cleanupFixture(t)
			ctx := context.Background()
			stop := errors.New("injected cleanup boundary")
			if stage == "source_renamed" || stage == "retired" {
				e.Fault = func(point string, _ int) error {
					if point == stage {
						return stop
					}
					return nil
				}
			}
			if stage != "queued" {
				_, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil)
				if err != nil && !errors.Is(err, stop) {
					t.Fatal(err)
				}
			}
			current, err := e.Store.Operation(ctx, op.ID)
			if err != nil {
				t.Fatal(err)
			}
			current.Mode = "undo"
			e.Fault = nil
			if stage == "later-edit" {
				if _, err := e.Store.CreatePhoto(ctx, "later catalog edit"); err != nil {
					t.Fatal(err)
				}
				if _, err := e.undo(ctx, current); !errors.Is(err, catalog.ErrConflict) {
					t.Fatal("later edit not protected", err)
				}
				if _, err := os.Stat(removed); !os.IsNotExist(err) {
					t.Fatal("blocked undo restored unexpectedly", err)
				}
				return
			}
			if stage == "undo_source_restored" || stage == "undo_cataloged" {
				e.Fault = func(point string, _ int) error {
					if point == stage {
						return stop
					}
					return nil
				}
				if _, err := e.undo(ctx, current); !errors.Is(err, stop) {
					t.Fatal("undo checkpoint not exercised", err)
				}
				if err := e.Store.Close(); err != nil {
					t.Fatal(err)
				}
				store, err := catalog.Open(ctx, e.Library)
				if err != nil {
					t.Fatal(err)
				}
				defer store.Close()
				e.Store = store
				current, err = store.Operation(ctx, op.ID)
				if err != nil {
					t.Fatal(err)
				}
				current.Mode = "undo"
				e.Fault = nil
			}
			if _, err := e.undo(ctx, current); err != nil {
				t.Fatal(err)
			}
			a, err := os.ReadFile(removed)
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(keeper)
			if err != nil || string(a) != string(b) {
				t.Fatal("cleanup undo lost copies", err)
			}
		})
	}
}
