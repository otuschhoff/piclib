package operations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"piclib/internal/catalog"
	"piclib/internal/source"
)

func (e *Engine) cleanup(ctx context.Context, op catalog.Operation, activeOrdinal *int) (source.Result, error) {
	if len(op.Plan.Files) < 1 || op.Plan.Cleanup == nil {
		return source.Result{}, catalog.ErrInvariant
	}
	entries, err := e.Store.OperationEntries(ctx, op.ID)
	if err != nil {
		return source.Result{}, err
	}
	if len(entries) != len(op.Plan.Files) {
		return source.Result{}, catalog.ErrInvariant
	}
	// Cache full-content SHA-256 verification per keeper within this batch run.
	// Live signature identity is still revalidated at every retirement boundary.
	verifiedKeepers := map[catalog.ID]bool{}

	for i, entry := range entries {
		ordinal := i + 1
		*activeOrdinal = ordinal
		if entry.State == "retired" {
			continue
		}
		op, err = e.Store.Operation(ctx, op.ID)
		if err != nil {
			return source.Result{}, err
		}
		f := op.Plan.Files[i]
		keeperFile, keeperRoot, ok := op.Plan.Cleanup.KeeperFor(i, op.Plan.Destination)
		if !ok {
			return source.Result{}, catalog.ErrInvariant
		}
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
			current, err := keeperRoot.Source.Inspect(keeperFile.RelativePath)
			if err != nil {
				return err
			}
			if !source.Matches(current, keeperFile.Signature) {
				return fmt.Errorf("keeper identity changed at retirement boundary")
			}
			return nil
		}
		verifyKeeper := func() error {
			if err := permit(); err != nil {
				return err
			}
			if verifiedKeepers[keeperFile.ID] {
				return nil
			}
			v, err := (&source.Verifier{}).Verify(ctx, keeperRoot.Source, keeperFile.RelativePath, keeperFile.Signature, nil)
			if err != nil {
				return err
			}
			if v.SHA256 != keeperFile.SHA256 {
				return fmt.Errorf("keeper bytes changed")
			}
			verifiedKeepers[keeperFile.ID] = true
			return nil
		}

		recovered, err := src.Inspect(f.Recovery)
		if err == nil {
			if err := verifyKeeper(); err != nil {
				return source.Result{}, err
			}
			if _, err := verifiedObject(ctx, src, f.Recovery, f.Signature, f.SHA256); err != nil {
				return source.Result{}, err
			}
			if _, err := src.Inspect(f.Source); !errors.Is(err, os.ErrNotExist) {
				return source.Result{}, fmt.Errorf("cleanup source occupied during recovery")
			}
		} else if errors.Is(err, os.ErrNotExist) {
			if err := permit(); err != nil {
				return source.Result{}, err
			}
			if op.Plan.Cleanup.ByteCompare {
				if err := compareAndHashCopies(ctx, keeperRoot.Source, keeperFile.RelativePath, keeperFile.Signature, src, f.Source, f.Signature, f.SHA256); err != nil {
					return source.Result{}, err
				}
				verifiedKeepers[keeperFile.ID] = true
			} else {
				if err := verifyKeeper(); err != nil {
					return source.Result{}, err
				}
				v, err := (&source.Verifier{}).Verify(ctx, src, f.Source, f.Signature, nil)
				if err != nil {
					return source.Result{}, err
				}
				if v.SHA256 != f.SHA256 {
					return source.Result{}, fmt.Errorf("removed copy bytes changed")
				}
			}
			if err := e.point("before_retire", ordinal); err != nil {
				return source.Result{}, err
			}
			if err := permit(); err != nil {
				return source.Result{}, err
			}
			recovered, err = src.RecoverRename(ctx, f.Source, f.Recovery, f.Signature, f.SHA256, permit)
			if err != nil {
				return source.Result{}, err
			}
		} else {
			return source.Result{}, err
		}
		if err := e.point("source_renamed", ordinal); err != nil {
			return source.Result{}, err
		}
		if err := e.Store.OperationCheckpoint(ctx, op.ID, ordinal, "retire_verified", recovered); err != nil {
			return source.Result{}, err
		}
		if err := permit(); err != nil {
			return source.Result{}, err
		}
		if err := e.Store.RetireOperationSource(ctx, op, ordinal); err != nil {
			return source.Result{}, err
		}
		if err := e.point("retired", ordinal); err != nil {
			return source.Result{}, err
		}
	}
	*activeOrdinal = 0
	if err := e.Store.OperationStatus(ctx, op.ID, "completed", ""); err != nil {
		return source.Result{}, err
	}
	return operationResult(), nil
}

// compareAndHashCopies verifies byte-for-byte equality and expected SHA-256 of
// both files in a single streaming pass.
func compareAndHashCopies(ctx context.Context, a source.Root, ap string, as source.Signature, b source.Root, bp string, bs source.Signature, expectedSHA256 string) error {
	return (&source.Verifier{}).WithFile(ctx, a, ap, as, func(af *os.File) error {
		return (&source.Verifier{}).WithFile(ctx, b, bp, bs, func(bf *os.File) error {
			x, y := make([]byte, 128<<10), make([]byte, 128<<10)
			ha := sha256.New()
			hb := sha256.New()
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				n, ea := io.ReadFull(af, x)
				m, eb := io.ReadFull(bf, y)
				if n > 0 {
					ha.Write(x[:n])
				}
				if m > 0 {
					hb.Write(y[:m])
				}
				if n != m || !bytes.Equal(x[:n], y[:m]) {
					return fmt.Errorf("byte-for-byte comparison differs")
				}
				if ea != nil || eb != nil {
					if (ea == io.EOF || ea == io.ErrUnexpectedEOF) && (eb == io.EOF || eb == io.ErrUnexpectedEOF) {
						if hex.EncodeToString(ha.Sum(nil)) != expectedSHA256 {
							return fmt.Errorf("keeper bytes changed")
						}
						if hex.EncodeToString(hb.Sum(nil)) != expectedSHA256 {
							return fmt.Errorf("removed copy bytes changed")
						}
						return nil
					}
					return errors.Join(ea, eb)
				}
			}
		})
	})
}
