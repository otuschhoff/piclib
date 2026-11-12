package operations

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"piclib/internal/catalog"
	"piclib/internal/source"
)

func (e *Engine) cleanup(ctx context.Context, op catalog.Operation) (source.Result, error) {
	if len(op.Plan.Files) != 1 {
		return source.Result{}, catalog.ErrInvariant
	}
	f := op.Plan.Files[0]
	src, err := e.Source(ctx, f)
	if err != nil {
		return source.Result{}, err
	}
	permit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.Store.CheckOperation(ctx, op); err != nil {
			return err
		}
		g := op.Plan.Cleanup.File
		current, err := op.Plan.Destination.Source.Inspect(g.RelativePath)
		if err != nil {
			return err
		}
		if !source.Matches(current, g.Signature) {
			return fmt.Errorf("keeper identity changed at retirement boundary")
		}
		return nil
	}
	keeper := func() error {
		if err := permit(); err != nil {
			return err
		}
		g := op.Plan.Cleanup.File
		v, err := (&source.Verifier{}).Verify(ctx, op.Plan.Destination.Source, g.RelativePath, g.Signature, nil)
		if err != nil {
			return err
		}
		if v.SHA256 != f.SHA256 {
			return fmt.Errorf("keeper bytes changed")
		}
		return nil
	}
	if err := keeper(); err != nil {
		return source.Result{}, err
	}
	entries, err := e.Store.OperationEntries(ctx, op.ID)
	if err != nil {
		return source.Result{}, err
	}
	if len(entries) != 1 {
		return source.Result{}, catalog.ErrInvariant
	}
	if entries[0].State != "retired" {
		recovered, err := src.Inspect(f.Recovery)
		if err == nil {
			if _, err := verifiedObject(ctx, src, f.Recovery, f.Signature, f.SHA256); err != nil {
				return source.Result{}, err
			}
			if _, err := src.Inspect(f.Source); !errors.Is(err, os.ErrNotExist) {
				return source.Result{}, fmt.Errorf("cleanup source occupied during recovery")
			}
		} else if errors.Is(err, os.ErrNotExist) {
			v, err := (&source.Verifier{}).Verify(ctx, src, f.Source, f.Signature, nil)
			if err != nil {
				return source.Result{}, err
			}
			if v.SHA256 != f.SHA256 {
				return source.Result{}, fmt.Errorf("removed copy bytes changed")
			}
			if op.Plan.Cleanup.ByteCompare {
				g := op.Plan.Cleanup.File
				if err := compareCopies(ctx, op.Plan.Destination.Source, g.RelativePath, g.Signature, src, f.Source, f.Signature); err != nil {
					return source.Result{}, err
				}
			}
			if err := e.point("before_retire", 1); err != nil {
				return source.Result{}, err
			}
			if err := keeper(); err != nil {
				return source.Result{}, err
			}
			recovered, err = src.RecoverRename(ctx, f.Source, f.Recovery, f.Signature, f.SHA256, permit)
			if err != nil {
				return source.Result{}, err
			}
		} else {
			return source.Result{}, err
		}
		if err := e.point("source_renamed", 1); err != nil {
			return source.Result{}, err
		}
		if err := e.Store.OperationCheckpoint(ctx, op.ID, 1, "retire_verified", recovered); err != nil {
			return source.Result{}, err
		}
		if err := keeper(); err != nil {
			return source.Result{}, err
		}
		if err := e.Store.RetireOperationSource(ctx, op, 1); err != nil {
			return source.Result{}, err
		}
		if err := e.point("retired", 1); err != nil {
			return source.Result{}, err
		}
	}
	if err := e.Store.OperationStatus(ctx, op.ID, "completed", ""); err != nil {
		return source.Result{}, err
	}
	return operationResult(), nil
}

func compareCopies(ctx context.Context, a source.Root, ap string, as source.Signature, b source.Root, bp string, bs source.Signature) error {
	return (&source.Verifier{}).WithFile(ctx, a, ap, as, func(af *os.File) error {
		return (&source.Verifier{}).WithFile(ctx, b, bp, bs, func(bf *os.File) error {
			x, y := make([]byte, 128<<10), make([]byte, 128<<10)
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				n, ea := io.ReadFull(af, x)
				m, eb := io.ReadFull(bf, y)
				if n != m || !bytes.Equal(x[:n], y[:m]) {
					return fmt.Errorf("byte-for-byte comparison differs")
				}
				if ea != nil || eb != nil {
					if (ea == io.EOF || ea == io.ErrUnexpectedEOF) && (eb == io.EOF || eb == io.ErrUnexpectedEOF) {
						return nil
					}
					return errors.Join(ea, eb)
				}
			}
		})
	})
}
