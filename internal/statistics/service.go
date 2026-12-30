// Package statistics owns the bounded owner rebuild and SQL maintenance worker.
// Reads use only the published catalog projection; no provider is injected.
package statistics

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type Config struct {
	Store           *catalog.Store
	DriveConfigured bool
	// ObserveAuxiliary may inspect application-owned or granted managed-artifact
	// storage only. It runs exclusively inside an explicit owner rebuild.
	ObserveAuxiliary func(context.Context) ([]catalog.StatisticsAuxiliary, error)
	Changed          func()
}
type Service struct {
	cfg         Config
	ctx         context.Context
	cancel      context.CancelFunc
	wake        chan struct{}
	wg          sync.WaitGroup
	maintaining atomic.Bool
	changes     <-chan struct{}
	unsubscribe func()
}

func New(cfg Config) (*Service, error) {
	if cfg.Store == nil {
		return nil, catalog.ErrInvariant
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{cfg: cfg, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1)}
	s.changes, s.unsubscribe = cfg.Store.SubscribeChanges(catalog.ChangeCatalog | catalog.ChangeStatistics)
	s.wg.Add(1)
	go s.work()
	return s, nil
}
func (s *Service) Close() error { s.cancel(); s.wg.Wait(); return nil }
func (s *Service) Snapshot(ctx context.Context) (catalog.StatisticsSnapshot, error) {
	out, err := s.cfg.Store.Statistics(ctx)
	if out.Ready && out.Drive.Configured != s.cfg.DriveConfigured {
		out.Stale = true
	}
	out.Drive.Configured = s.cfg.DriveConfigured
	out.Drive.Connected = out.Drive.Connected && s.cfg.DriveConfigured
	if s.maintaining.Load() {
		out.Rebuilding = true
		out.Stale = true
	}
	return out, err
}
func (s *Service) Records(ctx context.Context, q catalog.StatisticsRecordsQuery) (catalog.StatisticsRecordsPage, error) {
	return s.cfg.Store.StatisticsRecords(ctx, q)
}
func (s *Service) Rebuild(ctx context.Context) (string, error) {
	if a, ok := catalog.ContextAuthority(ctx); !ok || a.Capability != catalog.AdminLibrary || !a.Principal.Allows(catalog.AdminLibrary) {
		return "", catalog.ErrForbidden
	}
	select {
	case <-s.ctx.Done():
		return "", catalog.ErrClosed
	default:
	}
	id, err := s.cfg.Store.QueueStatisticsRebuild(ctx)
	if err == nil {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return id, err
}
func (s *Service) work() {
	defer s.wg.Done()
	defer s.unsubscribe()
	for {
		retry := s.run()
		retry = s.maintain() || retry
		if !s.waitForWork(retry) {
			return
		}
	}
}

func (s *Service) waitForWork(retry bool) bool {
	var timer *time.Timer
	var deadline <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	schedule := func() {
		if timer == nil {
			timer = time.NewTimer(time.Second)
			deadline = timer.C
		}
	}
	if retry {
		schedule()
	}
	for {
		select {
		case <-s.ctx.Done():
			return false
		case <-s.wake:
			return true
		case <-s.changes:
			// Bound publication frequency during thumbnail/scan bursts without
			// resetting the deadline indefinitely under continuous activity.
			schedule()
		case <-deadline:
			return true
		}
	}
}

// Domain clocks are durable invalidation, not a trigger attached to GET.
// Only an already-published cache is maintained automatically, and this path
// never invokes the filesystem observer or grants source/provider authority.
func (s *Service) maintain() bool {
	if locked, err := s.cfg.Store.HasActiveMutationLock(s.ctx); err == nil && locked {
		return true
	}
	out, err := s.cfg.Store.Statistics(s.ctx)
	if err != nil || !out.Ready || out.Rebuilding {
		return errors.Is(err, catalog.ErrBusy)
	}
	if out.CatalogRevision == out.CurrentRevision && out.SyncRevision == out.CurrentSyncRevision && out.Drive.Configured == s.cfg.DriveConfigured {
		return false
	}
	s.maintaining.Store(true)
	defer s.maintaining.Store(false)
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()
	var auxiliary []catalog.StatisticsAuxiliary
	for _, a := range out.Auxiliary {
		if a.ID == "thumbnail_cache" {
			continue
		}
		a.CatalogRevision, a.EvidenceRevision = 0, 0
		const note = " SQL maintenance retains last-observed filesystem totals; no filesystem re-observation was performed."
		if !strings.Contains(a.Note, note) {
			a.Note += note
		}
		auxiliary = append(auxiliary, a)
	}
	err = s.cfg.Store.RebuildStatistics(ctx, s.cfg.DriveConfigured, auxiliary)
	s.maintaining.Store(false)
	if err == nil && s.cfg.Changed != nil {
		s.cfg.Changed()
	}
	return err != nil && s.ctx.Err() == nil
}
func (s *Service) run() bool {
	job, actor, err := s.cfg.Store.ClaimStatisticsRebuild(s.ctx)
	if err != nil || job == "" {
		return errors.Is(err, catalog.ErrBusy)
	}
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()
	if actor != nil {
		ctx = catalog.WithAuthority(ctx, *actor)
	}
	// Optimistic conflicts retain the old complete projection. Reobserve and
	// retry only inside this bounded job, never in the Settings request.
	for attempt := 0; attempt < 3; attempt++ {
		var auxiliary []catalog.StatisticsAuxiliary
		err = nil
		if s.cfg.ObserveAuxiliary != nil {
			auxiliary, err = s.cfg.ObserveAuxiliary(ctx)
		}
		if err == nil {
			err = s.cfg.Store.RebuildStatistics(ctx, s.cfg.DriveConfigured, auxiliary, job)
		}
		if !errors.Is(err, catalog.ErrConflict) {
			break
		}
	}
	if s.ctx.Err() != nil {
		return false
	} // running is durably resumed by the next worker
	if err == nil {
		if s.cfg.Changed != nil {
			s.cfg.Changed()
		}
		return false
	}
	failure := ""
	if err != nil {
		failure = "Statistics rebuild failed; previous complete snapshot retained"
		if errors.Is(err, catalog.ErrConflict) {
			failure = "Catalog changed during rebuild; retry when catalog activity settles"
		}
		if errors.Is(err, catalog.ErrForbidden) {
			failure = "Submitting owner authorization changed"
		}
	}
	finishCtx, finishCancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer finishCancel()
	for {
		finishErr := s.cfg.Store.FinishStatisticsRebuild(finishCtx, job, failure)
		if !errors.Is(finishErr, catalog.ErrBusy) {
			break
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-finishCtx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
	if s.cfg.Changed != nil {
		s.cfg.Changed()
	}
	return false
}
