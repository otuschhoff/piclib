package catalog

import (
	"context"
	"database/sql"
	"sync"
)

// ChangeKind selects invalidations, not a stream of individual mutations.
type ChangeKind uint8

const (
	// ChangeCatalog and ChangeStatistics follow their durable domain clocks.
	ChangeCatalog ChangeKind = 1 << iota
	ChangeStatistics
	// ChangeJobs invalidates runnable work after enqueue, retry, or unblocking.
	ChangeJobs
	// ChangeThumbnailIdle signals job completion or thumbnail setting changes.
	ChangeThumbnailIdle
)

type changeSubscriber struct {
	kinds ChangeKind
	wake  chan struct{}
}

type transactionChangesKey struct{}

func noteChange(ctx context.Context, kinds ChangeKind) {
	if changes, ok := ctx.Value(transactionChangesKey{}).(*ChangeKind); ok {
		*changes |= kinds
	}
}

// SubscribeChanges coalesces committed changes in an independent bounded
// channel. Subscribe before inspecting durable state to avoid lost wakeups.
// The idempotent unsubscribe releases the subscription; channels are not closed.
func (s *Store) SubscribeChanges(kinds ChangeKind) (<-chan struct{}, func()) {
	sub := &changeSubscriber{kinds: kinds, wake: make(chan struct{}, 1)}
	s.mu.RLock()
	s.changesMu.Lock()
	if !s.closed && s.subscribers == nil {
		s.subscribers = make(map[*changeSubscriber]struct{})
	}
	if !s.closed {
		s.subscribers[sub] = struct{}{}
	}
	s.changesMu.Unlock()
	s.mu.RUnlock()
	var once sync.Once
	return sub.wake, func() {
		once.Do(func() {
			s.changesMu.Lock()
			delete(s.subscribers, sub)
			s.changesMu.Unlock()
		})
	}
}

func (s *Store) publishChanges(kinds ChangeKind) {
	s.changesMu.Lock()
	defer s.changesMu.Unlock()
	for sub := range s.subscribers {
		if sub.kinds&kinds != 0 {
			select {
			case sub.wake <- struct{}{}:
			default:
			}
		}
	}
}

func readChangeClocks(ctx context.Context, tx *sql.Tx) (catalog, statistics int64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT c.revision,s.revision FROM catalog_clock c CROSS JOIN statistics_clock s WHERE c.singleton=1 AND s.singleton=1`).Scan(&catalog, &statistics)
	return
}
