package statistics

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestMaintenanceWakeBatchesDirtyBurstsWithoutIdleTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		changes := make(chan struct{}, 1)
		s := &Service{ctx: ctx, changes: changes, wake: make(chan struct{}, 1)}
		done := make(chan bool, 1)
		go func() { done <- s.waitForWork(false) }()
		synctest.Wait()
		time.Sleep(time.Hour)
		select {
		case <-done:
			t.Fatal("idle worker woke without a mutation")
		default:
		}
		for range 10 {
			changes <- struct{}{}
			synctest.Wait()
			select {
			case <-done:
				t.Fatal("clock burst escaped one-second batching")
			default:
			}
			time.Sleep(100 * time.Millisecond)
		}
		synctest.Wait()
		if !<-done {
			t.Fatal("continuous changes postponed the bounded deadline")
		}
		go func() { done <- s.waitForWork(false) }()
		s.wake <- struct{}{}
		synctest.Wait()
		if !<-done {
			t.Fatal("explicit rebuild did not wake immediately")
		}
		go func() { done <- s.waitForWork(false) }()
		synctest.Wait()
		cancel()
		if <-done {
			t.Fatal("shutdown requested another pass")
		}
	})
}

func serviceStore(t *testing.T) (*catalog.Store, context.Context) {
	t.Helper()
	s, err := catalog.Open(context.Background(), filepath.Join(t.TempDir(), "library"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	p, err := s.PrincipalByName(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	return s, catalog.WithAuthority(context.Background(), catalog.Authority{Principal: p, Capability: catalog.AdminLibrary, Action: "statistics.rebuild"})
}
func waitSnapshot(t *testing.T, s *Service, predicate func(catalog.StatisticsSnapshot) bool) catalog.StatisticsSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		out, err := s.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		if predicate(out) {
			return out
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("statistics worker did not reach expected durable state")
	return catalog.StatisticsSnapshot{}
}
func TestServiceCatalogQueuedRebuildWakesAndResumesAtStartup(t *testing.T) {
	store, owner := serviceStore(t)
	first, err := store.QueueStatisticsRebuild(owner)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	waitSnapshot(t, s, func(out catalog.StatisticsSnapshot) bool {
		return out.Ready && !out.Rebuilding && out.JobID == first
	})
	second, err := store.QueueStatisticsRebuild(owner)
	if err != nil || second == first {
		t.Fatal(second, err)
	}
	waitSnapshot(t, s, func(out catalog.StatisticsSnapshot) bool {
		return out.Ready && !out.Rebuilding && out.JobID == second && out.Generation == 2
	})
}

func TestServiceReadDoesNotObserveAndOwnerRebuildIsDurable(t *testing.T) {
	store, owner := serviceStore(t)
	var observed atomic.Int64
	s, err := New(Config{Store: store, ObserveAuxiliary: func(context.Context) ([]catalog.StatisticsAuxiliary, error) {
		observed.Add(1)
		return []catalog.StatisticsAuxiliary{{ID: "staging", State: "observed", Bytes: 42}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for range 10 {
		if _, err := s.Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if observed.Load() != 0 {
		t.Fatal("Settings reads observed filesystem")
	}
	time.Sleep(1100 * time.Millisecond)
	unbuilt, err := s.Snapshot(context.Background())
	if err != nil || unbuilt.Ready || unbuilt.Rebuilding || unbuilt.JobID != "" || observed.Load() != 0 {
		t.Fatal("first publication must remain explicitly owner-triggered", unbuilt, err)
	}
	if _, err := s.Rebuild(context.Background()); !errors.Is(err, catalog.ErrForbidden) {
		t.Fatal(err)
	}
	job, err := s.Rebuild(owner)
	if err != nil || job == "" {
		t.Fatal(job, err)
	}
	out := waitSnapshot(t, s, func(out catalog.StatisticsSnapshot) bool { return out.Ready && !out.Rebuilding })
	if out.Stale || out.Error != "" || out.Generation != 1 || observed.Load() != 1 || out.JobID != job {
		t.Fatal(out, observed.Load())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(Config{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close() })
	out, err = restarted.Snapshot(context.Background())
	if err != nil || out.Generation != 1 || out.Stale {
		t.Fatal(out, err)
	}
	if _, err := s.Rebuild(owner); !errors.Is(err, catalog.ErrClosed) {
		t.Fatal(err)
	}
}
func TestServiceInterruptedRebuildResumesAndFailedJobRetainsOldSnapshot(t *testing.T) {
	store, owner := serviceStore(t)
	if err := store.RebuildStatistics(owner, false, nil); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	s, err := New(Config{Store: store, ObserveAuxiliary: func(ctx context.Context) ([]catalog.StatisticsAuxiliary, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.Rebuild(owner)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	out, err := s.Snapshot(context.Background())
	if err != nil || !out.Ready || !out.Stale || !out.Rebuilding || out.Generation != 1 {
		t.Fatal(out, err)
	}
	same, err := s.Rebuild(owner)
	if err != nil || same != job {
		t.Fatal("concurrent job not deduplicated", same, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(Config{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	out = waitSnapshot(t, restarted, func(out catalog.StatisticsSnapshot) bool { return out.Ready && !out.Rebuilding && out.Generation == 2 })
	if out.Stale || out.Error != "" {
		t.Fatal(out)
	}
	_ = restarted.Close()
	failed, err := New(Config{Store: store, ObserveAuxiliary: func(context.Context) ([]catalog.StatisticsAuxiliary, error) {
		return nil, errors.New("secret directory path")
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = failed.Close() })
	if _, err := failed.Rebuild(owner); err != nil {
		t.Fatal(err)
	}
	out = waitSnapshot(t, failed, func(out catalog.StatisticsSnapshot) bool { return out.Error != "" && !out.Rebuilding })
	if !out.Ready || !out.Stale || out.Generation != 2 || out.Error == "secret directory path" {
		t.Fatal(out)
	}
}
func TestServiceRevokedOwnerCannotResumeJob(t *testing.T) {
	store, owner := serviceStore(t)
	if _, err := store.QueueStatisticsRebuild(owner); err != nil {
		t.Fatal(err)
	}
	p, _ := catalog.ContextAuthority(owner)
	if err := store.SetOwnerHash(context.Background(), p.Principal.Revision, strings.Repeat("changed", 20)); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	out := waitSnapshot(t, s, func(out catalog.StatisticsSnapshot) bool { return out.Error != "" && !out.Rebuilding })
	if out.Ready || out.Generation != 0 {
		t.Fatal("revoked owner published snapshot", out)
	}
}
