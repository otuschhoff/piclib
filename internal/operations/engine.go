package operations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/source"
)

type Engine struct {
	Store   *catalog.Store
	Library string
	// TrashDir overrides OS Trash destination in tests; production leaves it empty.
	TrashDir string
	// Fault is used by boundary tests; production leaves it nil.
	Fault func(string, int) error
}

func (e *Engine) Handler() jobs.Handler {
	return jobs.Handler{Kind: catalog.OperationKind, Pool: "io", Timeout: 24 * time.Hour, Run: e.run}
}

func (e *Engine) point(stage string, ordinal int) error {
	if e.Fault != nil {
		return e.Fault(stage, ordinal)
	}
	return nil
}

func (e *Engine) Source(ctx context.Context, f catalog.OperationFile) (source.Root, error) {
	if f.SourceRoot == nil {
		if f.Upload == "" {
			return source.Root{}, catalog.ErrInvariant
		}
		return source.UploadRoot(e.Library, false)
	}
	g, err := e.Store.AuthorizedRoot(ctx, *f.SourceRoot)
	if err != nil {
		return source.Root{}, err
	}
	if !g.Active || g.Revision != f.SourceRevision {
		return source.Root{}, catalog.ErrConflict
	}
	return g.Source, nil
}

func (e *Engine) run(ctx context.Context, _ source.Root, item catalog.JobItem, _ func(int64) error) (result source.Result, err error) {
	op, err := e.Store.OperationForJob(ctx, item.JobID)
	if err != nil {
		return result, err
	}
	activeOrdinal := 0
	defer func() {
		if err != nil {
			if activeOrdinal > 0 {
				f := op.Plan.Files[activeOrdinal-1]
				destination := f.Destination
				if op.Plan.Cleanup != nil {
					destination = f.Recovery
				}
				err = fmt.Errorf("item %d (%s -> %s): %w", activeOrdinal, f.Source, destination, err)
			}
			statusCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			detail := operationDetail(err)
			if activeOrdinal > 0 {
				err = errors.Join(err, e.Store.OperationEntryFailure(statusCtx, op.ID, activeOrdinal, detail))
			}
			err = errors.Join(err, e.Store.OperationStatus(statusCtx, op.ID, "needs_review", detail))
		}
	}()
	if op.State == "undone" || op.State == "completed" && op.Mode != "undo" {
		if op.Plan.Migration != "" && op.State == "completed" {
			return operationResult(), e.completeMigration(ctx, op)
		}
		return operationResult(), nil
	}
	if err = e.Store.OperationStatus(ctx, op.ID, "running", ""); err != nil {
		return result, err
	}
	if op.Plan.Metadata != nil {
		activeOrdinal = 1
		return e.metadata(ctx, op)
	}
	if op.Mode == "undo" {
		return e.undo(ctx, op)
	}
	if op.Plan.Cleanup != nil {
		return e.cleanup(ctx, op, &activeOrdinal)
	}
	var permitMu sync.Mutex
	var lastPermit time.Time
	permit := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.Fault == nil {
			permitMu.Lock()
			recent := !lastPermit.IsZero() && time.Since(lastPermit) < 200*time.Millisecond
			permitMu.Unlock()
			if recent {
				return nil
			}
		}
		if err := e.Store.CheckOperation(ctx, op); err != nil {
			return err
		}
		if e.Fault == nil {
			permitMu.Lock()
			lastPermit = time.Now()
			permitMu.Unlock()
		}
		return nil
	}
	if err = e.Store.CheckOperation(ctx, op); err != nil {
		return result, err
	}
	lastPermit = time.Now()
	type sourceCacheKey struct {
		root     catalog.ID
		revision int64
	}
	var srcMu sync.Mutex
	sourceCache := map[sourceCacheKey]source.Root{}
	getSource := func(f catalog.OperationFile) (source.Root, error) {
		if f.SourceRoot == nil {
			return e.Source(ctx, f)
		}
		k := sourceCacheKey{root: *f.SourceRoot, revision: f.SourceRevision}
		srcMu.Lock()
		cached, ok := sourceCache[k]
		srcMu.Unlock()
		if ok {
			return cached, nil
		}
		r, err := e.Source(ctx, f)
		if err != nil {
			return source.Root{}, err
		}
		srcMu.Lock()
		sourceCache[k] = r
		srcMu.Unlock()
		return r, nil
	}
	entries, err := e.Store.OperationEntries(ctx, op.ID)
	if err != nil {
		return result, err
	}
	verifiedInRun := map[int]source.Signature{}
	// Fast parallel publish path for multi-file copy/move operations in production
	// (no fault injection, non-reuse, non-migration): clone + verify SHA-256 +
	// RENAME_EXCL across up to 4 workers while serializing catalog commits.
	if e.Fault == nil && op.Plan.Migration == "" && len(entries) > 1 {
		var workIdx []int
		for i, entry := range entries {
			if entry.State == "cataloged" || entry.State == "retiring" || entry.State == "retired" {
				continue
			}
			if op.Plan.Files[i].Reuse {
				continue
			}
			workIdx = append(workIdx, i)
		}
		if len(workIdx) > 1 {
			workers := min(4, max(2, runtime.NumCPU()/2), len(workIdx))
			type pubResult struct {
				idx int
				sig source.Signature
				err error
			}
			workCh := make(chan int, len(workIdx))
			resCh := make(chan pubResult, len(workIdx))
			workCtx, workCancel := context.WithCancel(ctx)
			defer workCancel()
			var wg sync.WaitGroup
			for range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := range workCh {
						if workCtx.Err() != nil {
							return
						}
						f := op.Plan.Files[i]
						entry := entries[i]
						src, lookup := getSource(f)
						if lookup != nil {
							resCh <- pubResult{idx: i, err: lookup}
							workCancel()
							return
						}
						sig, pubErr := op.Plan.Destination.Source.Publish(workCtx, src, f.Source, f.Signature, f.SHA256, f.Temporary, f.Destination, entry.Temporary, permit, func(stage string, sig source.Signature) error {
							return e.Store.OperationCheckpoint(workCtx, op.ID, i+1, stage, sig)
						})
						if pubErr != nil {
							resCh <- pubResult{idx: i, err: pubErr}
							workCancel()
							return
						}
						actual, lookup := op.Plan.Destination.Source.Inspect(f.Destination)
						if lookup != nil {
							resCh <- pubResult{idx: i, err: lookup}
							workCancel()
							return
						}
						if !source.Matches(actual, sig) {
							resCh <- pubResult{idx: i, err: fmt.Errorf("published destination changed before catalog checkpoint")}
							workCancel()
							return
						}
						resCh <- pubResult{idx: i, sig: sig}
					}
				}()
			}
			for _, i := range workIdx {
				workCh <- i
			}
			close(workCh)
			go func() {
				wg.Wait()
				close(resCh)
			}()
			var firstErr error
			firstOrdinal := 0
			for r := range resCh {
				if r.err != nil {
					if firstErr == nil {
						firstErr = r.err
						firstOrdinal = r.idx + 1
					}
					continue
				}
				if firstErr != nil {
					continue
				}
				activeOrdinal = r.idx + 1
				id, commitErr := e.Store.CommitPublication(ctx, op, r.idx+1, r.sig)
				if commitErr != nil {
					firstErr = commitErr
					firstOrdinal = r.idx + 1
					workCancel()
					continue
				}
				f := op.Plan.Files[r.idx]
				if !f.Sidecar {
					op.Plan.Files[r.idx].File = &id
				}
				verifiedInRun[r.idx] = r.sig
				sigCopy := r.sig
				entries[r.idx].State = "cataloged"
				entries[r.idx].Published = &sigCopy
			}
			if firstErr != nil {
				activeOrdinal = firstOrdinal
				return result, firstErr
			}
		}
	}
	for i, entry := range entries {
		activeOrdinal = i + 1
		if _, done := verifiedInRun[i]; done {
			continue
		}
		if entry.State == "cataloged" || entry.State == "retiring" || entry.State == "retired" {
			f := op.Plan.Files[i]
			if entry.Published == nil {
				return result, catalog.ErrInvariant
			}
			current, lookup := op.Plan.Destination.Source.Inspect(f.Destination)
			if lookup != nil {
				return result, lookup
			}
			if !source.Matches(current, *entry.Published) {
				return result, fmt.Errorf("published destination changed during recovery")
			}
			check, lookup := (&source.Verifier{}).Verify(ctx, op.Plan.Destination.Source, f.Destination, current, nil)
			if lookup != nil {
				return result, lookup
			}
			if check.SHA256 != f.SHA256 {
				return result, fmt.Errorf("published destination hash changed during recovery")
			}
			continue
		}
		f := op.Plan.Files[i]
		if f.Reuse {
			if err = permit(); err != nil {
				return result, err
			}
			src, lookup := getSource(f)
			if lookup != nil {
				return result, lookup
			}
			check, lookup := (&source.Verifier{}).Verify(ctx, src, f.Source, f.Signature, nil)
			if lookup != nil {
				return result, lookup
			}
			if check.SHA256 != f.SHA256 {
				return result, catalog.ErrConflict
			}
			actual, lookup := op.Plan.Destination.Source.Inspect(f.Destination)
			if lookup != nil {
				return result, lookup
			}
			check, lookup = (&source.Verifier{}).Verify(ctx, op.Plan.Destination.Source, f.Destination, actual, nil)
			if lookup != nil {
				return result, lookup
			}
			if check.SHA256 != f.SHA256 {
				return result, catalog.ErrConflict
			}
			if err = permit(); err != nil {
				return result, err
			}
			if err = e.Store.CommitReuse(ctx, op, i+1, actual); err != nil {
				return result, err
			}
			if err = e.point("reuse_cataloged", i+1); err != nil {
				return result, err
			}
			continue
		}
		if err = e.point("before_copy", i+1); err != nil {
			return result, err
		}
		src, lookup := getSource(f)
		if lookup != nil {
			return result, lookup
		}
		sig, publishErr := op.Plan.Destination.Source.Publish(ctx, src, f.Source, f.Signature, f.SHA256, f.Temporary, f.Destination, entry.Temporary, permit, func(stage string, sig source.Signature) error {
			if err := e.Store.OperationCheckpoint(ctx, op.ID, i+1, stage, sig); err != nil {
				return err
			}
			return e.point(stage, i+1)
		})
		if publishErr != nil {
			return result, publishErr
		}
		if err = e.point("before_catalog", i+1); err != nil {
			return result, err
		}
		actual, lookup := op.Plan.Destination.Source.Inspect(f.Destination)
		if lookup != nil {
			return result, lookup
		}
		if !source.Matches(actual, sig) {
			return result, fmt.Errorf("published destination changed before catalog checkpoint")
		}
		if e.Fault != nil {
			check, lookup := (&source.Verifier{}).Verify(ctx, op.Plan.Destination.Source, f.Destination, actual, nil)
			if lookup != nil {
				return result, lookup
			}
			if check.SHA256 != f.SHA256 {
				return result, fmt.Errorf("published destination hash changed before catalog checkpoint")
			}
		}
		id, commitErr := e.Store.CommitPublication(ctx, op, i+1, sig)
		if commitErr != nil {
			return result, commitErr
		}
		if !f.Sidecar {
			op.Plan.Files[i].File = &id
		}
		verifiedInRun[i] = sig
		if err = e.point("cataloged", i+1); err != nil {
			return result, err
		}
	}
	if op.Mode == "move" {
		if err = e.Store.CheckOperation(ctx, op); err != nil {
			return result, err
		}
		lastPermit = time.Now()
		entries, err = e.Store.OperationEntries(ctx, op.ID)
		if err != nil {
			return result, err
		}
		for i, entry := range entries {
			activeOrdinal = i + 1
			if entry.State == "retired" {
				continue
			}
			if entry.State != "cataloged" && entry.State != "retiring" {
				return result, catalog.ErrConflict
			}
			f := op.Plan.Files[i]
			if entry.Published == nil {
				return result, catalog.ErrInvariant
			}
			// A move never retires the source unless the published copy is still
			// the verified inode and bytes from the durable catalog checkpoint.
			actual, lookup := op.Plan.Destination.Source.Inspect(f.Destination)
			if lookup != nil {
				return result, lookup
			}
			if !source.Matches(actual, *entry.Published) {
				return result, fmt.Errorf("published destination changed before source retirement")
			}
			freshlyVerified := e.Fault == nil && verifiedInRun[i] == *entry.Published
			if !freshlyVerified {
				verified, lookup := (&source.Verifier{}).Verify(ctx, op.Plan.Destination.Source, f.Destination, actual, nil)
				if lookup != nil {
					return result, lookup
				}
				if verified.SHA256 != f.SHA256 {
					return result, fmt.Errorf("published destination hash changed")
				}
			}
			src, lookup := getSource(f)
			if lookup != nil {
				return result, lookup
			}
			if err = e.point("before_retire", i+1); err != nil {
				return result, err
			}
			current, lookup := op.Plan.Destination.Source.Inspect(f.Destination)
			if lookup != nil {
				return result, lookup
			}
			if !source.Matches(current, *entry.Published) {
				return result, fmt.Errorf("destination changed at retirement boundary")
			}
			recovered, lookup := src.Inspect(f.Recovery)
			if lookup == nil {
				if !source.SameObject(recovered, f.Signature) {
					return result, fmt.Errorf("recovery path belongs to another file")
				}
				check, verifyErr := (&source.Verifier{}).Verify(ctx, src, f.Recovery, recovered, nil)
				if verifyErr != nil {
					return result, verifyErr
				}
				if check.SHA256 != f.SHA256 {
					return result, fmt.Errorf("recovery bytes changed")
				}
				if _, originalErr := src.Inspect(f.Source); !errors.Is(originalErr, os.ErrNotExist) {
					return result, fmt.Errorf("source path is occupied during retirement reconciliation")
				}
			} else if errors.Is(lookup, os.ErrNotExist) {
				if freshlyVerified {
					recovered, lookup = src.RecoverRenameVerified(ctx, f.Source, f.Recovery, f.Signature, permit)
				} else {
					recovered, lookup = src.RecoverRename(ctx, f.Source, f.Recovery, f.Signature, f.SHA256, permit)
				}
				if lookup != nil {
					return result, lookup
				}
			} else {
				return result, lookup
			}
			if err = e.point("source_renamed", i+1); err != nil {
				return result, err
			}
			if err = e.Store.OperationCheckpoint(ctx, op.ID, i+1, "retire_verified", recovered); err != nil {
				return result, err
			}
			if err = e.Store.RetireOperationSource(ctx, op, i+1); err != nil {
				return result, err
			}
			pruneEmptySourceDirs(src, f.Source)
			if err = e.point("retired", i+1); err != nil {
				return result, err
			}
		}
	}
	if err = e.Store.OperationStatus(ctx, op.ID, "completed", ""); err != nil {
		return result, err
	}
	if op.Plan.Migration != "" {
		if err = e.point("migration_before_finalize", 0); err != nil {
			return result, err
		}
		if err = e.completeMigration(ctx, op); err != nil {
			return result, err
		}
	}
	return operationResult(), nil
}

func (e *Engine) completeMigration(ctx context.Context, op catalog.Operation) error {
	run, err := e.Store.MigrationRun(ctx, op.Plan.Migration)
	if err != nil {
		return err
	}
	if run.State == "completed" || run.State == "completed_with_gaps" {
		return nil
	}
	entries, err := e.Store.OperationEntries(ctx, op.ID)
	if err != nil {
		return err
	}
	if len(entries) != len(op.Plan.Files) {
		return catalog.ErrInvariant
	}
	for i, entry := range entries {
		if entry.State != "cataloged" || entry.Published == nil {
			return catalog.ErrConflict
		}
		f := op.Plan.Files[i]
		result, err := (&source.Verifier{}).Verify(ctx, op.Plan.Destination.Source, f.Destination, *entry.Published, nil)
		if err != nil {
			return err
		}
		if result.SHA256 != f.SHA256 {
			return fmt.Errorf("%w: migration publication changed before annotation commit", catalog.ErrConflict)
		}
	}
	for _, check := range op.Plan.MigrationChecks {
		grant, err := e.Store.AuthorizedRoot(ctx, check.Root)
		if err != nil {
			return err
		}
		if !grant.Active || grant.Revision != check.Revision {
			return catalog.ErrConflict
		}
		result, err := (&source.Verifier{}).Verify(ctx, grant.Source, check.Path, check.Signature, nil)
		if err != nil {
			return err
		}
		if result.SHA256 != check.SHA256 {
			return fmt.Errorf("%w: normalized migration resource changed before finalization", catalog.ErrConflict)
		}
	}
	return e.Store.CompleteMigration(ctx, op.Plan.Migration)
}

func operationResult() source.Result {
	sum := sha256.Sum256(nil)
	return source.Result{SHA256: hex.EncodeToString(sum[:]), Bytes: 0}
}

// pruneEmptySourceDirs removes now-empty parent directories inside src after a
// verified move retires a file, stopping at the root boundary, any reserved
// .piclib* namespace, or the first non-empty directory. Undo remains safe
// because RecoverRename recreates missing parent directories on restore.
func pruneEmptySourceDirs(src source.Root, relSource string) {
	if src.Path == "" {
		return
	}
	dir := path.Dir(relSource)
	for dir != "." && dir != "" && dir != "/" {
		base := path.Base(dir)
		if strings.HasPrefix(strings.ToLower(base), ".piclib") {
			return
		}
		if err := os.Remove(filepath.Join(src.Path, filepath.FromSlash(dir))); err != nil {
			return
		}
		dir = path.Dir(dir)
	}
}

func operationDetail(err error) string {
	detail := err.Error()
	if len(detail) > 4096 {
		detail = detail[:4096]
	}
	for !utf8.ValidString(detail) {
		detail = detail[:len(detail)-1]
	}
	return detail
}
