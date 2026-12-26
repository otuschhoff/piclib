package drivesync

import (
	"context"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
)

// Only one preview or transfer run may hold payload buffers for this library.
// Acquiring the budget remains cancellable during disconnect and shutdown.
func (s *Service) acquireWork(ctx context.Context) (func(), error) {
	s.mu.Lock()
	if s.work == nil {
		s.work = make(chan struct{}, 1)
	}
	work := s.work
	s.mu.Unlock()
	select {
	case work <- struct{}{}:
		return func() { <-work }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// acquireWorkOrBusy waits briefly for an active run to finish, then fails fast
// with catalog.ErrBusy instead of letting Preview hang for 5 minutes behind a
// long-running upload job and misreport context.DeadlineExceeded as a catalog
// timeout.
func (s *Service) acquireWorkOrBusy(ctx context.Context, wait time.Duration) (func(), error) {
	s.mu.Lock()
	if s.work == nil {
		s.work = make(chan struct{}, 1)
	}
	work := s.work
	s.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case work <- struct{}{}:
		return func() { <-work }, nil
	case <-timer.C:
		return nil, catalog.ErrBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
