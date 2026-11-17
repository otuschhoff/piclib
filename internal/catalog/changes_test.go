package catalog

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func assertChange(t *testing.T, ch <-chan struct{}, want bool) {
	t.Helper()
	select {
	case <-ch:
		if !want {
			t.Fatal("unexpected invalidation")
		}
	default:
		if want {
			t.Fatal("committed invalidation missing")
		}
	}
}

func TestChangesFollowCommittedClocksAndCoalesceIndependently(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	catalog, stopCatalog := s.SubscribeChanges(ChangeCatalog)
	defer stopCatalog()
	statistics, stopStatistics := s.SubscribeChanges(ChangeStatistics)
	defer stopStatistics()
	both, stopBoth := s.SubscribeChanges(ChangeCatalog | ChangeStatistics)
	defer stopBoth()

	for range 3 {
		if _, err := s.CreatePhoto(ctx, "change"); err != nil {
			t.Fatal(err)
		}
	}
	assertChange(t, catalog, true)
	assertChange(t, catalog, false)
	assertChange(t, both, true)
	assertChange(t, both, false)
	assertChange(t, statistics, false)

	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE statistics_clock SET revision=revision+1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	assertChange(t, statistics, true)
	assertChange(t, both, true)
	assertChange(t, catalog, false)
	stopCatalog()
	stopCatalog()
	if _, err := s.CreatePhoto(ctx, "after unsubscribe"); err != nil {
		t.Fatal(err)
	}
	assertChange(t, catalog, false)
	assertChange(t, both, true)
}

func TestChangesIgnoreNoopsRollbacksAndPublication(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	ch, stop := s.SubscribeChanges(ChangeCatalog | ChangeStatistics | ChangeJobs | ChangeThumbnailIdle)
	defer stop()
	rollbackErr := errors.New("rollback")
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		noteChange(ctx, ChangeJobs)
		if _, err := tx.ExecContext(ctx, "UPDATE catalog_clock SET revision=revision+1"); err != nil {
			return err
		}
		return rollbackErr
	}); !errors.Is(err, rollbackErr) {
		t.Fatal(err)
	}
	if err := s.write(ctx, func(context.Context, *sql.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.RebuildStatistics(ctx, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ClaimJobItem(ctx, "empty", "io"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	assertChange(t, ch, false)
	if _, err := s.CreatePhoto(ctx, "commit after rollback"); err != nil {
		t.Fatal(err)
	}
	assertChange(t, ch, true)
}

func TestChangesCloseReleasesSubscriptionsWithoutClosingChannels(t *testing.T) {
	s, _ := testStore(t)
	ch, stop := s.SubscribeChanges(ChangeCatalog)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	stop()
	after, stopAfter := s.SubscribeChanges(ChangeCatalog)
	defer stopAfter()
	s.changesMu.Lock()
	count := len(s.subscribers)
	s.changesMu.Unlock()
	if count != 0 {
		t.Fatal("closed store retained subscribers", count)
	}
	assertChange(t, ch, false)
	assertChange(t, after, false)
}
