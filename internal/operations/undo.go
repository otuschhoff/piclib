package operations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func verifiedObject(ctx context.Context, root source.Root, name string, expected source.Signature, hash string) (source.Signature, error) {
	current, err := root.Inspect(name)
	if err != nil {
		return source.Signature{}, err
	}
	if !source.SameObject(current, expected) {
		return source.Signature{}, fmt.Errorf("recovery identity changed at %s", name)
	}
	check, err := (&source.Verifier{}).Verify(ctx, root, name, current, nil)
	if err != nil {
		return source.Signature{}, err
	}
	if check.SHA256 != hash {
		return source.Signature{}, fmt.Errorf("recovery content changed at %s", name)
	}
	return current, nil
}

func (e *Engine) undo(ctx context.Context, op catalog.Operation) (result source.Result, resultErr error) {
	activeOrdinal := 0
	defer func() {
		if resultErr != nil && activeOrdinal > 0 {
			f := op.Plan.Files[activeOrdinal-1]
			resultErr = fmt.Errorf("undo item %d (%s): %w", activeOrdinal, f.Destination, resultErr)
			statusCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			resultErr = errors.Join(resultErr, e.Store.OperationEntryFailure(statusCtx, op.ID, activeOrdinal, operationDetail(resultErr)))
		}
	}()
	permit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return e.Store.CheckOperation(ctx, op)
	}
	if err := permit(); err != nil {
		return source.Result{}, err
	}
	entries, err := e.Store.OperationEntries(ctx, op.ID)
	if err != nil {
		return source.Result{}, err
	}
	for i, entry := range entries {
		activeOrdinal = i + 1
		if entry.State == "undone" {
			continue
		}
		if entry.PurgedAt > 0 {
			return source.Result{}, fmt.Errorf("%w: recovery file already purged", catalog.ErrConflict)
		}
		op, err = e.Store.Operation(ctx, op.ID)
		if err != nil {
			return source.Result{}, err
		}
		f := op.Plan.Files[i]
		if f.Reuse {
			if err := permit(); err != nil {
				return source.Result{}, err
			}
			if err := e.Store.CommitOperationUndo(ctx, op, i+1, nil); err != nil {
				return source.Result{}, err
			}
			continue
		}
		if err := e.Store.CheckOperationUndoFile(ctx, op, f); err != nil {
			return source.Result{}, err
		}
		var restored *source.Signature
		if op.Plan.RetireSources {
			root, err := e.Source(ctx, f)
			if err != nil {
				return source.Result{}, err
			}
			current, lookup := root.Inspect(f.Source)
			if lookup == nil {
				current, err = verifiedObject(ctx, root, f.Source, f.Signature, f.SHA256)
				if err != nil {
					return source.Result{}, err
				}
				if entry.Recovered != nil || entry.State == "retiring" || entry.State == "retired" {
					restored = &current
				}
			} else if errors.Is(lookup, os.ErrNotExist) {
				recovery, err := verifiedObject(ctx, root, f.Recovery, f.Signature, f.SHA256)
				if err != nil {
					return source.Result{}, err
				}
				current, err = root.RecoverRename(ctx, f.Recovery, f.Source, recovery, f.SHA256, permit)
				if err != nil {
					return source.Result{}, err
				}
				restored = &current
			} else {
				return source.Result{}, lookup
			}
			if restored != nil {
				if err := e.Store.OperationCheckpoint(ctx, op.ID, i+1, "restored", *restored); err != nil {
					return source.Result{}, err
				}
			}
			if err := e.point("undo_source_restored", i+1); err != nil {
				return source.Result{}, err
			}
		}
		if op.Plan.Cleanup != nil {
			if err := e.Store.CommitOperationUndo(ctx, op, i+1, restored); err != nil {
				return source.Result{}, err
			}
			if err := e.point("undo_cataloged", i+1); err != nil {
				return source.Result{}, err
			}
			continue
		}
		expected := entry.Published
		name := f.Destination
		hash := f.SHA256
		if expected == nil {
			expected = entry.Temporary
			name = f.Temporary
			if expected != nil {
				current, err := op.Plan.Destination.Source.Inspect(f.Destination)
				if err == nil {
					if !source.SameObject(current, *expected) {
						return source.Result{}, fmt.Errorf("publication destination occupied by another file")
					}
					expected = &current
					name = f.Destination
				} else if !errors.Is(err, os.ErrNotExist) {
					return source.Result{}, err
				}
			}
		}
		if expected == nil {
			if _, err := op.Plan.Destination.Source.Inspect(f.Temporary); err == nil {
				return source.Result{}, fmt.Errorf("unowned temporary retained for manual review")
			} else if !errors.Is(err, os.ErrNotExist) {
				return source.Result{}, err
			}
		}
		if expected != nil {
			recovered, lookup := op.Plan.Destination.Source.Inspect(f.UndoRecovery)
			if lookup == nil {
				if !source.SameObject(recovered, *expected) {
					return source.Result{}, fmt.Errorf("undo recovery path occupied")
				}
				if name == f.Destination {
					if _, err := verifiedObject(ctx, op.Plan.Destination.Source, f.UndoRecovery, *expected, hash); err != nil {
						return source.Result{}, err
					}
				}
				if _, err := op.Plan.Destination.Source.Inspect(name); !errors.Is(err, os.ErrNotExist) {
					return source.Result{}, fmt.Errorf("undo source unexpectedly occupied")
				}
			} else if errors.Is(lookup, os.ErrNotExist) {
				current, err := op.Plan.Destination.Source.Inspect(name)
				if err != nil {
					return source.Result{}, err
				}
				if !source.SameObject(current, *expected) {
					return source.Result{}, fmt.Errorf("undo file identity changed")
				}
				if name == f.Temporary {
					check, err := (&source.Verifier{}).Verify(ctx, op.Plan.Destination.Source, name, current, nil)
					if err != nil {
						return source.Result{}, err
					}
					hash = check.SHA256
				} else if !source.Matches(current, *expected) {
					return source.Result{}, fmt.Errorf("published file was externally modified")
				}
				recovered, err = op.Plan.Destination.Source.RecoverRename(ctx, name, f.UndoRecovery, current, hash, permit)
				if err != nil {
					return source.Result{}, err
				}
			} else {
				return source.Result{}, lookup
			}
			if err := e.point("undo_destination_saved", i+1); err != nil {
				return source.Result{}, err
			}
			if err := e.Store.OperationCheckpoint(ctx, op.ID, i+1, "undo_saved", recovered); err != nil {
				return source.Result{}, err
			}
		}
		if err := e.Store.CommitOperationUndo(ctx, op, i+1, restored); err != nil {
			return source.Result{}, err
		}
		if err := e.point("undo_cataloged", i+1); err != nil {
			return source.Result{}, err
		}
	}
	if err := e.Store.OperationStatus(ctx, op.ID, "undone", ""); err != nil {
		return source.Result{}, err
	}
	return operationResult(), nil
}
