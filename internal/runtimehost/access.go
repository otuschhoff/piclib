package runtimehost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func (h *Host) now() time.Time {
	if h.clock != nil {
		return h.clock()
	}
	return time.Now()
}

func NewAccessSecret() string { return "pltk_" + secret() }

func AccessVerifier(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func AccessTokenView(t catalog.AccessToken) AccessTokenDTO {
	return AccessTokenDTO{t.ID, string(t.PrincipalID), t.Username, t.Role, t.Scope, t.Label,
		strconv.FormatInt(t.CreatedAt, 10), strconv.FormatInt(t.ExpiresAt, 10), strconv.FormatInt(t.Revision, 10), t.Revoked}
}
func RemotePolicyView(p catalog.RemotePolicy) RemotePolicyDTO {
	return RemotePolicyDTO{strconv.FormatInt(p.MaxAgeSeconds, 10), strconv.FormatInt(p.Revision, 10)}
}
func DeviceView(d catalog.RemoteSession) DeviceDTO {
	return DeviceDTO{d.ID, string(d.PrincipalID), d.Username, d.Role, d.Label, d.Origin, d.TokenID,
		strconv.FormatInt(d.CreatedAt, 10), strconv.FormatInt(d.ExpiresAt, 10), strconv.FormatInt(d.LastSeen, 10)}
}
func validDeviceLabel(label string) bool {
	return label != "" && len(label) <= 128 && utf8.ValidString(label) && !strings.ContainsAny(label, "\x00\r\n")
}
func seconds(value string) (int64, error) {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 3600 || n > 90*24*60*60 || strconv.FormatInt(n, 10) != value {
		return 0, catalog.ErrInvariant
	}
	return n, nil
}

func (l *listener) accessProblem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, catalog.ErrInvariant):
		problem(w, 400, "Invalid access principal, role ceiling, scope, label, revision or expiry")
	case errors.Is(err, catalog.ErrBusy):
		problem(w, 429, "Access or writer capacity reached; retry after current work or revoke unused devices")
	default:
		l.catalogProblem(w, err)
	}
}

func (l *listener) accessRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Access administration requires a durable catalog")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Access queries are not supported")
		return
	}
	s, now := l.host.store, l.host.now().Unix()
	if r.Method == "GET" && r.URL.Path == "/api/v1/access" {
		policy, err := s.RemotePolicy(r.Context())
		if err != nil {
			l.accessProblem(w, err)
			return
		}
		tokens, err := s.AccessTokens(r.Context())
		if err != nil {
			l.accessProblem(w, err)
			return
		}
		devices, err := s.RemoteSessions(r.Context(), now)
		if err != nil {
			l.accessProblem(w, err)
			return
		}
		out := AccessSettingsDTO{Policy: RemotePolicyView(policy), Tokens: []AccessTokenDTO{}, Devices: []DeviceDTO{}}
		for _, t := range tokens {
			out.Tokens = append(out.Tokens, AccessTokenView(t))
		}
		for _, d := range devices {
			out.Devices = append(out.Devices, DeviceView(d))
		}
		reply(w, 200, out)
		return
	}
	if r.Method != "POST" {
		problem(w, 405, "POST required")
		return
	}
	switch r.URL.Path {
	case "/api/v1/access/policy":
		var input RemotePolicyCommand
		if !decode(w, r, &input) {
			return
		}
		revision, err := jobRevision(input.ExpectedRevision)
		if err != nil {
			l.accessProblem(w, catalog.ErrInvariant)
			return
		}
		age, err := seconds(input.MaxAgeSeconds)
		if err != nil {
			problem(w, 400, "Remote sessions require 1 hour through 90 days")
			return
		}
		p, err := s.SetRemotePolicy(r.Context(), revision, age, now)
		if err != nil {
			l.accessProblem(w, err)
			return
		}
		l.host.invalidateAccess("", "", true)
		reply(w, 200, RemotePolicyView(p))
	case "/api/v1/access/tokens/issue":
		var input TokenIssueCommand
		if !decode(w, r, &input) {
			return
		}
		id, err := catalog.ParseID(input.PrincipalID)
		age, ageErr := seconds(input.LifetimeSeconds)
		if err != nil || ageErr != nil || !validDeviceLabel(input.Label) {
			problem(w, 400, "Choose a principal, role ceiling, scope, device label and 1-hour to 90-day token lifetime")
			return
		}
		credential := NewAccessSecret()
		t, err := s.IssueAccessToken(r.Context(), id, input.Role, input.Scope, input.Label, AccessVerifier(credential), now+age, now)
		if err != nil {
			l.accessProblem(w, err)
			return
		}
		reply(w, 200, TokenIssuedDTO{credential, AccessTokenView(t)})
	case "/api/v1/access/tokens/rotate":
		var input TokenRotateCommand
		if !decode(w, r, &input) {
			return
		}
		revision, err := jobRevision(input.ExpectedRevision)
		if err != nil {
			l.accessProblem(w, catalog.ErrInvariant)
			return
		}
		credential := NewAccessSecret()
		t, err := s.RotateAccessToken(r.Context(), input.ID, AccessVerifier(credential), revision, now)
		if err != nil {
			l.accessProblem(w, err)
			return
		}
		l.host.invalidateAccess(t.ID, "", false)
		reply(w, 200, TokenIssuedDTO{credential, AccessTokenView(t)})
	case "/api/v1/access/tokens/revoke":
		var input AccessRevokeCommand
		if !decode(w, r, &input) {
			return
		}
		if err := s.RevokeAccessToken(r.Context(), input.ID); err != nil {
			l.accessProblem(w, err)
			return
		}
		l.host.invalidateAccess(input.ID, "", false)
		reply(w, 200, OK{true})
	case "/api/v1/access/devices/revoke":
		var input AccessRevokeCommand
		if !decode(w, r, &input) {
			return
		}
		if err := s.RevokeRemoteSession(r.Context(), input.ID); err != nil {
			l.accessProblem(w, err)
			return
		}
		l.host.invalidateAccess("", input.ID, false)
		reply(w, 200, OK{true})
	default:
		problem(w, 404, "Access route not found")
	}
}

func (h *Host) invalidateAccess(tokenID, deviceID string, all bool) {
	h.cancelVisitors()
	h.mu.Lock()
	browsers := []*listener{h.browser, h.browserHTTP}
	h.catalogChangedLocked()
	h.mu.Unlock()
	for _, browser := range browsers {
		if browser == nil {
			continue
		}
		browser.mu.Lock()
		for key, s := range browser.sessions {
			if all || tokenID != "" && s.tokenID == tokenID || deviceID != "" && s.deviceID == deviceID {
				browser.revokeLocked(key)
			}
		}
		browser.mu.Unlock()
	}
}

func (l *listener) deviceSession(ctx context.Context, token string) (ownerSession, error) {
	d, p, err := l.host.store.RemoteSession(ctx, AccessVerifier(token), l.url, l.host.now().Unix())
	if err != nil {
		return ownerSession{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.sessions[token]
	if !ok {
		s = ownerSession{token: token, revoked: make(chan struct{}), csrf: l.remoteCSRF(token)}
	}
	s.principal, s.expires, s.deviceID, s.tokenID = p, time.Unix(d.ExpiresAt, 0), d.ID, d.TokenID
	l.sessions[token] = s
	return s, nil
}

func (l *listener) bearerSession(w http.ResponseWriter, r *http.Request) (ownerSession, bool) {
	select {
	case l.host.authWork <- struct{}{}:
		defer func() { <-l.host.authWork }()
	default:
		problem(w, 429, "Authentication busy; retry later")
		return ownerSession{}, false
	}
	value := r.Header.Get("Authorization")
	token := strings.TrimPrefix(value, "Bearer ")
	if l.desktop || l.host.store == nil || value == token || len(token) != 48 || !strings.HasPrefix(token, "pltk_") || len(r.Header.Values("Authorization")) != 1 {
		problem(w, 401, "Invalid API credential")
		return ownerSession{}, false
	}
	t, p, err := l.host.store.ValidateAccessToken(r.Context(), AccessVerifier(token), "api", l.host.now().Unix())
	if err != nil {
		if !principalChanged(err) {
			l.catalogProblem(w, err)
		} else {
			l.mu.Lock()
			allowed := l.allowAttempt(w)
			l.mu.Unlock()
			if !allowed {
				return ownerSession{}, false
			}
			problem(w, 401, "Invalid API credential")
		}
		return ownerSession{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.sessions[token]
	if !ok {
		count := 0
		for key, existing := range l.sessions {
			if !l.host.now().Before(existing.expires) {
				l.revokeLocked(key)
			} else if existing.principal.ID == p.ID {
				count++
			}
		}
		if count >= 4 {
			problem(w, 429, "User active credential limit reached")
			return ownerSession{}, false
		}
		if len(l.sessions) >= 32 {
			problem(w, 429, "Active API credential limit reached")
			return ownerSession{}, false
		}
		s = ownerSession{token: token, revoked: make(chan struct{}), bearer: true}
	}
	s.principal, s.expires, s.tokenID = p, time.Unix(t.ExpiresAt, 0), t.ID
	l.sessions[token] = s
	return s, true
}

func (l *listener) exchangeToken(w http.ResponseWriter, r *http.Request) {
	select {
	case l.host.authWork <- struct{}{}:
		defer func() { <-l.host.authWork }()
	default:
		problem(w, 429, "Authentication busy; retry later")
		return
	}
	var input TokenExchangeCommand
	if !decode(w, r, &input) {
		return
	}
	if len(input.Token) != 48 || !strings.HasPrefix(input.Token, "pltk_") || !validDeviceLabel(input.Label) {
		problem(w, 401, "Invalid enrollment credential or device label")
		return
	}
	t, p, err := l.host.store.ValidateAccessToken(r.Context(), AccessVerifier(input.Token), "enroll", l.host.now().Unix())
	if err != nil {
		if errors.Is(err, catalog.ErrForbidden) || errors.Is(err, catalog.ErrNotFound) {
			problem(w, 401, "Invalid or expired enrollment credential")
		} else {
			l.catalogProblem(w, err)
		}
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.issueSession(w, r, p, catalog.RemoteSession{Label: input.Label, TokenID: t.ID, TokenRevision: t.Revision})
}
