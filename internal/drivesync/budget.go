package drivesync

import "context"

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
