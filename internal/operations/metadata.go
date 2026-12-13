package operations

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/metasync"
	"github.com/otuschhoff/piclib/internal/orientation"
	"github.com/otuschhoff/piclib/internal/source"
)

func (e *Engine) metadata(ctx context.Context, op catalog.Operation) (source.Result, error) {
	g, f := op.Plan.Metadata, op.Plan.Files[0]
	entries, err := e.Store.OperationEntries(ctx, op.ID)
	if err != nil {
		return source.Result{}, err
	}
	if g == nil || len(entries) != 1 {
		return source.Result{}, catalog.ErrInvariant
	}
	entry := entries[0]
	if op.Mode == "undo" {
		return e.undoMetadata(ctx, op, entry)
	}
	root := op.Plan.Destination.Source
	permit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return e.Store.CheckOperation(ctx, op)
	}
	if err := permit(); err != nil {
		return source.Result{}, err
	}
	if entry.State == "cataloged" {
		if entry.Published == nil {
			return source.Result{}, catalog.ErrInvariant
		}
		actual, err := (&source.Verifier{}).Verify(ctx, root, f.Destination, *entry.Published, nil)
		if err != nil {
			return source.Result{}, err
		}
		if actual.SHA256 != g.NewHash {
			return source.Result{}, catalog.ErrConflict
		}
		return operationResult(), e.Store.OperationStatus(ctx, op.ID, "completed", "")
	}
	if !g.ContainerWrite() {
		checked, err := (&source.Verifier{}).Verify(ctx, root, f.Source, f.Signature, nil)
		if err != nil {
			return source.Result{}, err
		}
		if checked.SHA256 != f.SHA256 {
			return source.Result{}, catalog.ErrConflict
		}
	}
	replacement := source.MetadataReplacement{Destination: f.Destination, Temporary: f.Temporary, Recovery: f.Recovery, Old: g.Existing, OldSHA256: g.ExistingHash, NewSHA256: g.NewHash, NewBytes: g.NewBytes, OrientationOnly: g.Orientation != 0}
	if g.Existing == nil {
		replacement.Recovery = ""
	}
	build := func(ctx context.Context, input io.Reader, output io.Writer) error {
		if g.Orientation != 0 {
			reader, ok := input.(io.ReaderAt)
			if !ok {
				return fmt.Errorf("orientation replacement requires offset-independent source reads")
			}
			report, err := orientation.Rewrite(ctx, reader, g.Existing.Size, output, f.Extraction.Format, g.Orientation)
			if err != nil {
				return err
			}
			if report.InputHash != f.SHA256 || report.OutputHash != g.NewHash || report.OutputBytes != g.NewBytes {
				return fmt.Errorf("orientation preservation proof differs from approved preview")
			}
			return nil
		}
		if !g.JPEG {
			n, err := io.WriteString(output, g.Packet)
			if err == nil && n != len(g.Packet) {
				return io.ErrShortWrite
			}
			return err
		}
		var metadata metasync.Metadata
		if err := json.Unmarshal([]byte(g.Packet), &metadata); err != nil {
			return err
		}
		report, err := metasync.RewriteJPEG(ctx, input, output, metadata)
		if err != nil {
			return err
		}
		if !report.NonXMPUnchanged || report.InputHash != f.SHA256 || report.OutputHash != g.NewHash || report.OutputBytes != g.NewBytes {
			return fmt.Errorf("JPEG preservation proof differs from approved metadata preview")
		}
		return nil
	}
	published, err := root.ReplaceMetadata(ctx, replacement, entry.Replacement, build, permit, func(checkpoint source.ReplacementCheckpoint) error {
		if err := e.Store.MetadataReplacementCheckpoint(ctx, op.ID, false, checkpoint); err != nil {
			return err
		}
		return e.point("metadata_"+checkpoint.Stage, 1)
	})
	if err != nil {
		return source.Result{}, err
	}
	if err := e.point("metadata_before_catalog", 1); err != nil {
		return source.Result{}, err
	}
	if err := e.Store.CommitMetadataSync(ctx, op, published.Signature, false); err != nil {
		return source.Result{}, err
	}
	return operationResult(), e.Store.OperationStatus(ctx, op.ID, "completed", "")
}
func (e *Engine) undoMetadata(ctx context.Context, op catalog.Operation, entry catalog.OperationEntry) (source.Result, error) {
	g, f := op.Plan.Metadata, op.Plan.Files[0]
	root := op.Plan.Destination.Source
	if entry.State == "undone" {
		return operationResult(), e.Store.OperationStatus(ctx, op.ID, "undone", "")
	}
	if entry.Published == nil {
		return source.Result{}, fmt.Errorf("metadata publication needs reconciliation before undo")
	}
	permit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.Store.CheckOperation(ctx, op); err != nil {
			return err
		}
		return e.Store.CheckOperationUndoFile(ctx, op, f)
	}
	if err := permit(); err != nil {
		return source.Result{}, err
	}
	var restored source.Signature
	if g.Existing == nil {
		if entry.UndoReplacement.Published != nil {
			current, err := root.Inspect(f.UndoRecovery)
			if err != nil {
				return source.Result{}, err
			}
			if !source.Matches(current, *entry.UndoReplacement.Published) {
				return source.Result{}, catalog.ErrConflict
			}
			check, err := (&source.Verifier{}).Verify(ctx, root, f.UndoRecovery, current, nil)
			if err != nil {
				return source.Result{}, err
			}
			if check.SHA256 != g.NewHash {
				return source.Result{}, catalog.ErrConflict
			}
			if _, err := root.Inspect(f.Destination); !os.IsNotExist(err) {
				return source.Result{}, fmt.Errorf("metadata sidecar destination changed after undo retirement")
			}
		} else {
			current, err := root.Inspect(f.Destination)
			if os.IsNotExist(err) {
				saved, err := root.Inspect(f.UndoRecovery)
				if err != nil {
					return source.Result{}, err
				}
				if !source.SameObject(saved, *entry.Published) {
					return source.Result{}, catalog.ErrConflict
				}
				check, err := (&source.Verifier{}).Verify(ctx, root, f.UndoRecovery, saved, nil)
				if err != nil {
					return source.Result{}, err
				}
				if check.SHA256 != g.NewHash {
					return source.Result{}, catalog.ErrConflict
				}
				current = saved
			} else if err != nil {
				return source.Result{}, err
			} else {
				current, err = root.RecoverRename(ctx, f.Destination, f.UndoRecovery, *entry.Published, g.NewHash, permit)
				if err != nil {
					return source.Result{}, err
				}
			}
			state := source.ReplacementState{Published: &current}
			if err := e.Store.MetadataReplacementCheckpoint(ctx, op.ID, true, source.ReplacementCheckpoint{Stage: source.ReplacementPublished, State: state}); err != nil {
				return source.Result{}, err
			}
		}
	} else {
		if entry.Replacement.Recovery == nil {
			return source.Result{}, catalog.ErrInvariant
		}
		inverse := source.MetadataReplacement{Destination: f.Destination, Temporary: f.Temporary + ".undo", Recovery: f.UndoRecovery, Old: entry.Published, OldSHA256: g.NewHash, NewSHA256: g.ExistingHash, NewBytes: g.Existing.Size, OrientationOnly: g.Orientation != 0}
		result, err := root.RestoreMetadata(ctx, inverse, entry.UndoReplacement, f.Recovery, *entry.Replacement.Recovery, permit, func(checkpoint source.ReplacementCheckpoint) error {
			if err := e.Store.MetadataReplacementCheckpoint(ctx, op.ID, true, checkpoint); err != nil {
				return err
			}
			return e.point("metadata_undo_"+checkpoint.Stage, 1)
		})
		if err != nil {
			return source.Result{}, err
		}
		restored = result.Signature
	}
	if err := e.point("metadata_undo_before_catalog", 1); err != nil {
		return source.Result{}, err
	}
	if err := e.Store.CommitMetadataSync(ctx, op, restored, true); err != nil {
		return source.Result{}, err
	}
	return operationResult(), e.Store.OperationStatus(ctx, op.ID, "undone", "")
}
