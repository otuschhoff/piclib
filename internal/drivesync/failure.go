package drivesync

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func (s *Service) recordRunFailure(ctx context.Context, p *Plan, result error) {
	if result == nil {
		return
	}
	statusCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	current, lookup := s.plan(statusCtx, p.ID)
	if lookup == nil {
		if current.State == "paused" {
			return
		}
		p.revision = current.revision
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
	// Record a concise, URL-free reason so upload-session credentials can never leak.
	if pe != nil {
		if pe.Operation != "" {
			p.Error = p.State + " (" + string(pe.Kind) + ": " + pe.Operation + ")"
		} else if p.State != "needs_review" {
			p.Error = p.State
		} else {
			p.Error = string(pe.Kind)
		}
	} else {
		msg := result.Error()
		if len(msg) > 160 {
			msg = msg[:160]
		}
		if strings.Contains(msg, "http://") || strings.Contains(msg, "https://") {
			p.Error = p.State
		} else {
			p.Error = msg
		}
	}
	_ = s.savePlan(statusCtx, p)
}
