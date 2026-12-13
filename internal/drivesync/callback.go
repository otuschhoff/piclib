package drivesync

import (
	"context"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
)

func (s *Service) AcceptsCallbackHost(host string) bool {
	if s.oauth == nil {
		return false
	}

	u, err := url.Parse(s.oauth.RedirectURI())
	return err == nil && u.Host == host
}

// OAuthRedirectURI is the trusted registered callback, never a request override.
func (s *Service) OAuthRedirectURI() string {
	if s.oauth == nil {
		return ""
	}
	return s.oauth.RedirectURI()
}

// ReceiveCallback records a one-use receipt without exchanging or persisting
// credentials. The original owner must explicitly finish from its own session.
func (s *Service) ReceiveCallback(ctx context.Context, binding string, q url.Values) (string, error) {
	if err := s.owner(ctx); err != nil {
		return "", err
	}
	a, _ := catalog.ContextAuthority(ctx)
	if len(q["state"]) != 1 || len(q["code"]) != 1 || q.Get("code") == "" || len(q.Encode()) > 8192 || q.Get("error") != "" {
		return "", catalog.ErrForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := q.Get("state")
	flow, ok := s.flows[state]
	if !ok || flow.callback != nil || flow.binding != hash([]byte(binding)) || flow.actor != a.Principal.ID || flow.revision != a.Principal.Revision || time.Now().After(flow.expires) {
		return "", catalog.ErrForbidden
	}
	flow.callback = url.Values{"state": {state}, "code": {q.Get("code")}}
	flow.receipt = uuid.NewString()
	s.flows[state] = flow
	return flow.receipt, nil
}

func (s *Service) PendingConnect(ctx context.Context, binding string) (string, error) {
	if err := s.owner(ctx); err != nil {
		return "", err
	}
	a, _ := catalog.ContextAuthority(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, flow := range s.flows {
		if flow.binding == hash([]byte(binding)) && flow.actor == a.Principal.ID && flow.revision == a.Principal.Revision && time.Now().Before(flow.expires) && flow.callback != nil {
			return flow.receipt, nil
		}
	}
	return "", nil
}

func (s *Service) FinishConnect(ctx context.Context, binding, receipt string) error {
	if err := s.owner(ctx); err != nil {
		return err
	}
	a, _ := catalog.ContextAuthority(ctx)
	s.mu.Lock()
	var q url.Values
	for _, flow := range s.flows {
		if receipt != "" && flow.receipt == receipt && flow.binding == hash([]byte(binding)) && flow.actor == a.Principal.ID && flow.revision == a.Principal.Revision && time.Now().Before(flow.expires) {
			q = flow.callback
			break
		}
	}
	s.mu.Unlock()
	if q == nil {
		return catalog.ErrForbidden
	}
	return s.CompleteConnect(ctx, binding, q)
}
