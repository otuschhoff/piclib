package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

const VerifyKind = "verify-sha256-v1"

var ErrInvalid = errors.New("invalid job request")
var errInferencePaused = errors.New("inference paused for interactive work")

type Handler struct {
	Kind, Pool string
	Timeout    time.Duration
	Run        func(context.Context, source.Root, catalog.JobItem, func(int64) error) (source.Result, error)
}
type running struct {
	root, job catalog.ID
	actor     catalog.ID
	pool      string
	cancel    context.CancelCauseFunc
}

func (e *Engine) RevokePrincipal(id catalog.ID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, item := range e.active {
		if item.actor == id {
			item.cancel(catalog.ErrForbidden)
		}
	}
}

type Engine struct {
	store               *catalog.Store
	library             string
	ctx                 context.Context
	cancel              context.CancelFunc
	wg                  sync.WaitGroup
	mu                  sync.Mutex
	closed, interactive bool
	err                 error
	active              map[string]running
	handlers            []Handler
	wake                map[string]chan struct{}
	dirty               chan struct{}
	changed             func()
	Errors              chan error
	jobChanges          <-chan struct{}
	unsubscribe         func()
}

func New(ctx context.Context, store *catalog.Store, library string, changed func(), handlers ...Handler) (*Engine, error) {
	hasVerifier := false
	for _, handler := range handlers {
		if handler.Kind == VerifyKind {
			hasVerifier = true
		}
	}
	if !hasVerifier {
		verifier := &source.Verifier{}
		handlers = append(handlers, Handler{Kind: VerifyKind, Pool: "io", Run: func(ctx context.Context, root source.Root, item catalog.JobItem, progress func(int64) error) (source.Result, error) {
			return verifier.Verify(ctx, root, item.Path, item.Signature, progress)
		}})
	}
	limits := map[string]int{"io": 2, "raw": 1, "metadata": 2, "inference": 1}
	seen := make(map[string]bool)
	for _, handler := range handlers {
		if handler.Kind == "" || handler.Run == nil || limits[handler.Pool] == 0 || seen[handler.Kind] || handler.Kind == VerifyKind && handler.Pool != "io" {
			return nil, ErrInvalid
		}
		seen[handler.Kind] = true
	}
	if err := store.RecoverJobs(ctx); err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithCancel(context.Background())
	e := &Engine{store: store, library: library, ctx: runCtx, cancel: cancel, active: make(map[string]running), handlers: handlers, wake: make(map[string]chan struct{}), dirty: make(chan struct{}, 1), changed: changed, Errors: make(chan error, 1)}
	e.jobChanges, e.unsubscribe = store.SubscribeChanges(catalog.ChangeJobs)
	for _, handler := range handlers {
		if e.wake[handler.Pool] == nil {
			e.wake[handler.Pool] = make(chan struct{}, 1)
		}
	}
	e.wg.Add(1)
	go e.events()
	for pool := range e.wake {
		for i := 0; i < limits[pool]; i++ {
			e.wg.Add(1)
			go e.worker(pool)
		}
	}
	e.signal()
	return e, nil
}
func (e *Engine) events() {
	defer e.wg.Done()
	defer e.unsubscribe()
	var timer *time.Timer
	var pending <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-e.jobChanges:
			e.signal()
		case <-e.dirty:
			if pending == nil {
				timer = time.NewTimer(250 * time.Millisecond)
				pending = timer.C
			}
		case <-pending:
			pending = nil
			if e.changed != nil {
				e.changed()
			}
		}
	}
}
func (e *Engine) signal() {
	select {
	case e.dirty <- struct{}{}:
	default:
	}
	for _, channel := range e.wake {
		select {
		case channel <- struct{}{}:
		default:
		}
	}
}
func (e *Engine) Notify() { e.signal() }

func (e *Engine) fatal(err error) {
	e.mu.Lock()
	if e.err == nil {
		e.err = err
	}
	e.mu.Unlock()
	slog.Error("job scheduler failed", "error", err)
	select {
	case e.Errors <- err:
	default:
	}
	e.cancel()
}
func (e *Engine) Close() error {
	e.mu.Lock()
	e.closed = true
	e.cancel()
	for _, item := range e.active {
		item.cancel(nil)
	}
	e.mu.Unlock()
	e.wg.Wait()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.err
}
func (e *Engine) SetInteractive(active bool) {
	e.mu.Lock()
	e.interactive = active
	if active {
		for _, item := range e.active {
			if item.pool == "inference" {
				item.cancel(errInferencePaused)
			}
		}
	}
	e.mu.Unlock()
	e.signal()
}
func (e *Engine) Authorize(ctx context.Context, path string) (catalog.AuthorizedRoot, error) {
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return catalog.AuthorizedRoot{}, catalog.ErrClosed
	}
	result, err := Authorize(ctx, e.store, e.library, path)
	if err == nil {
		e.signal()
	}
	return result, err
}
func (e *Engine) Revoke(ctx context.Context, id catalog.ID, revision int64) error {
	if err := e.store.RevokeRoot(ctx, id, revision); err != nil {
		return err
	}
	e.mu.Lock()
	for _, item := range e.active {
		if item.root == id {
			item.cancel(nil)
		}
	}
	e.mu.Unlock()
	e.signal()
	return nil
}
func (e *Engine) Verify(ctx context.Context, rootID catalog.ID, paths []string, key string) (catalog.Job, error) {
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed || e.ctx.Err() != nil {
		return catalog.Job{}, catalog.ErrClosed
	}
	if len(paths) < 1 || len(paths) > 200 || len(key) < 8 || len(key) > 128 {
		return catalog.Job{}, ErrInvalid
	}
	for _, character := range []byte(key) {
		if character < 33 || character > 126 {
			return catalog.Job{}, ErrInvalid
		}
	}
	seen := make(map[string]bool)
	for _, path := range paths {
		if err := source.Relative(path); err != nil {
			return catalog.Job{}, errors.Join(ErrInvalid, err)
		}
		if seen[path] {
			return catalog.Job{}, ErrInvalid
		}
		seen[path] = true
	}
	data, err := json.Marshal(struct {
		Root  catalog.ID
		Paths []string
		Kind  string
	}{rootID, paths, VerifyKind})
	if err != nil {
		return catalog.Job{}, err
	}
	digest := sha256.Sum256(data)
	intent := hex.EncodeToString(digest[:])
	old, err := e.store.JobByKey(ctx, key)
	if err == nil {
		if old.Intent != intent {
			return catalog.Job{}, catalog.ErrConflict
		}
		return old, nil
	}
	if !errors.Is(err, catalog.ErrNotFound) {
		return catalog.Job{}, err
	}
	root, err := e.store.AuthorizedRoot(ctx, rootID)
	if err != nil {
		return catalog.Job{}, err
	}
	if !root.Active {
		return catalog.Job{}, catalog.ErrConflict
	}
	if err := root.Source.Available(); err != nil {
		return catalog.Job{}, err
	}
	items := make([]catalog.JobItem, 0, len(paths))
	identities := make(map[source.Identity]bool)
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return catalog.Job{}, err
		}
		sig, err := root.Source.Inspect(path)
		if err == nil {
			if identities[sig.Identity] {
				return catalog.Job{}, ErrInvalid
			}
			identities[sig.Identity] = true
		}
		item := catalog.JobItem{Path: path, Signature: sig}
		if err != nil {
			failure := source.Classify(err)
			item.Error = failure.Code
			item.Retryable = failure.Retryable
		}
		items = append(items, item)
	}
	id, err := e.store.CreateJob(ctx, catalog.Job{Key: key, Intent: intent, Kind: VerifyKind, Pool: "io", RootID: root.ID, RootRevision: root.Revision}, items)
	if err != nil {
		return catalog.Job{}, err
	}
	e.signal()
	return e.store.Job(ctx, id)
}
func (e *Engine) Control(ctx context.Context, id catalog.ID, revision int64, retry bool) error {
	if retry {
		job, err := e.store.Job(ctx, id)
		if err != nil {
			return err
		}
		if job.Kind == catalog.ScanKind {
			return ErrInvalid
		}
	}
	if err := e.store.ControlJob(ctx, id, revision, retry); err != nil {
		return err
	}
	if !retry {
		e.mu.Lock()
		for _, item := range e.active {
			if item.job == id {
				item.cancel(nil)
			}
		}
		e.mu.Unlock()
	}
	e.signal()
	return nil
}
func (e *Engine) worker(pool string) {
	defer e.wg.Done()
	for {
		if e.ctx.Err() != nil {
			return
		}
		e.mu.Lock()
		paused := pool == "inference" && e.interactive
		e.mu.Unlock()
		found := false
		var retryAt time.Time
		if !paused {
			for _, handler := range e.handlers {
				if handler.Pool != pool {
					continue
				}
				job, item, err := e.store.ClaimJobItem(e.ctx, handler.Kind, pool)
				if errors.Is(err, catalog.ErrNotFound) {
					deadline, retryErr := e.store.NextJobRetry(e.ctx, handler.Kind, pool)
					if retryErr != nil && e.ctx.Err() == nil {
						if errors.Is(retryErr, catalog.ErrBusy) || errors.Is(retryErr, context.DeadlineExceeded) {
							retryAt = time.Now().Add(250 * time.Millisecond)
							break
						}
						e.fatal(retryErr)
						return
					}
					if !deadline.IsZero() && (retryAt.IsZero() || deadline.Before(retryAt)) {
						retryAt = deadline
					}
					continue
				}
				if err != nil {
					if e.ctx.Err() != nil {
						return
					}
					if errors.Is(err, catalog.ErrBusy) || errors.Is(err, context.DeadlineExceeded) {
						retryAt = time.Now().Add(250 * time.Millisecond)
						break
					}
					e.fatal(err)
					return
				}
				found = true
				e.execute(job, item, handler)
				break
			}
		}
		if found {
			continue
		}
		var timer *time.Timer
		var retry <-chan time.Time
		if !retryAt.IsZero() {
			timer = time.NewTimer(time.Until(retryAt))
			retry = timer.C
		}
		select {
		case <-e.ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-e.wake[pool]:
		case <-retry:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}
func (e *Engine) execute(job catalog.Job, item catalog.JobItem, handler Handler) {
	base, stop := context.WithCancelCause(e.ctx)
	authority, attributed, authorityErr := e.store.JobAuthority(base, job.ID)
	if attributed {
		base = catalog.WithAuthority(base, authority)
	}
	timeout := handler.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(base, timeout)
	e.mu.Lock()
	e.active[item.Lease] = running{root: job.RootID, job: job.ID, actor: authority.Principal.ID, pool: handler.Pool, cancel: stop}
	if handler.Pool == "inference" && e.interactive {
		stop(errInferencePaused)
	}
	e.mu.Unlock()
	defer func() { cancel(); stop(nil); e.mu.Lock(); delete(e.active, item.Lease); e.mu.Unlock() }()
	e.signal()
	var result source.Result
	root, err := e.store.AuthorizedRoot(ctx, job.RootID)
	if authorityErr != nil {
		err = authorityErr
	}
	current, lookupErr := e.store.Job(ctx, job.ID)
	if err == nil && lookupErr != nil {
		err = lookupErr
	}
	if err == nil && (!root.Active || root.Revision != job.RootRevision) {
		err = &source.Failure{Code: "root_revoked"}
	}
	if err == nil && current.State == "cancel_requested" {
		cancel()
		err = context.Canceled
	}
	if err == nil {
		err = e.store.CheckJobItem(ctx, job, item)
	}
	if err == nil {
		err = ctx.Err()
	}
	last := time.Time{}
	var checkpointErr error
	if err == nil {
		result, err = handler.Run(ctx, root.Source, item, func(bytes int64) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if time.Since(last) < 250*time.Millisecond {
				return nil
			}
			if err := e.store.JobProgress(ctx, item, bytes); err != nil {
				checkpointErr = err
				return err
			}
			last = time.Now()
			e.signal()
			return nil
		})
	}
	if checkpointErr != nil && ctx.Err() == nil && !errors.Is(checkpointErr, catalog.ErrBusy) && !errors.Is(checkpointErr, catalog.ErrForbidden) {
		e.fatal(fmt.Errorf("persist job %s progress: %w", job.ID, checkpointErr))
	}
	if err == nil {
		digest, decodeErr := hex.DecodeString(result.SHA256)
		if decodeErr != nil || len(digest) != 32 || hex.EncodeToString(digest) != result.SHA256 || result.Bytes != item.Signature.Size {
			err = &source.Failure{Code: "invalid_worker_result"}
		}
	}
	interrupted := e.ctx.Err() != nil || errors.Is(context.Cause(ctx), errInferencePaused)
	var failure *source.Failure
	if err != nil {
		if errors.Is(err, catalog.ErrForbidden) || errors.Is(context.Cause(ctx), catalog.ErrForbidden) {
			failure = &source.Failure{Code: "principal_revoked"}
		} else if errors.Is(checkpointErr, catalog.ErrBusy) {
			failure = &source.Failure{Code: "checkpoint_busy", Retryable: true}
		} else if errors.Is(err, context.DeadlineExceeded) {
			failure = &source.Failure{Code: "operation_timeout", Retryable: true}
		} else if errors.Is(err, context.Canceled) {
			failure = &source.Failure{Code: "interrupted", Retryable: true}
		} else {
			failure = source.Classify(err)
		}
		slog.Info("job item not completed", "job_id", job.ID, "item", item.Ordinal, "code", failure.Code, "retryable", failure.Retryable)
	}
	finishCtx, done := context.WithTimeout(context.Background(), 30*time.Second)
	defer done()
	if err := e.store.FinishJobItem(finishCtx, item, result, failure, interrupted); err != nil {
		e.fatal(fmt.Errorf("persist job %s item %d: %w", job.ID, item.Ordinal, err))
	}
	e.signal()
}
func RootName(root catalog.AuthorizedRoot) string { return filepath.Base(root.Source.Path) }
