package drivesync

import (
	"context"
	"errors"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func (s *Service) recordRunFailure(ctx context.Context, p *Plan, result error) {
	if result == nil {
		return
	}
	statusCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	current, lookup := s.plan(statusCtx, p.ID)
	if lookup == nil && current.State == "paused" {
		return
	}
	p.State = "needs_review"
	if errors.Is(result, ErrDisconnected) {
		p.State = "authorization_expired"
	}
	if errors.Is(result, context.Canceled) {
		p.State = "paused"
	}
	var pe *driveprovider.Error
	if errors.As(result, &pe) {
		switch pe.Kind {
		case driveprovider.Auth:
			p.State = "authorization_expired"
		case driveprovider.Quota:
			p.State = "quota"
			delay := min(max(pe.RetryAfter, 30*time.Second), time.Hour)
			p.RetryAt = time.Now().Add(delay).UTC().Format(time.RFC3339Nano)
		case driveprovider.Transport:
			p.State = "offline"
			p.RetryAt = time.Now().Add(2 * time.Second).UTC().Format(time.RFC3339Nano)
		case driveprovider.Conflict, driveprovider.NotFound, driveprovider.Incomplete, driveprovider.Unsupported, driveprovider.Invalid, driveprovider.Integrity:
			// Keep p.State = "needs_review".
		}
	}
	// Provider errors can contain credential-bearing upload-session URLs.
	p.Error = p.State
	_ = s.savePlan(statusCtx, p)
}
