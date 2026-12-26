package runtimehost

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alexedwards/argon2id"
	"github.com/gorilla/sessions"
	"github.com/otuschhoff/piclib/internal/catalog"
)

var passwordParams = argon2id.Params{Memory: 65536, Iterations: 3, Parallelism: 2, SaltLength: 16, KeyLength: 32}

func cookieStore() *sessions.CookieStore {
	auth, encryption := make([]byte, 32), make([]byte, 32)
	rand.Read(auth)
	rand.Read(encryption)
	return sessions.NewCookieStore(auth, encryption)
}
func validPassword(password string) bool {
	return utf8.ValidString(password) && utf8.RuneCountInString(password) >= 12 && len(password) <= 1024 && !strings.ContainsRune(password, 0)
}
func HashPassword(password string) (string, error) {
	if !validPassword(password) {
		return "", errors.New("password requires 12 or more characters, at most 1024 UTF-8 bytes, without NUL")
	}
	return argon2id.CreateHash(password, &passwordParams)
}
func checkPassword(password, hash string) (bool, error) {
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=3,p=2$") || len(hash) > 256 {
		return false, errors.New("unsupported stored owner password hash")
	}
	return argon2id.ComparePasswordAndHash(password, hash)
}
func (l *listener) revokeLocked(token string) {
	if session, ok := l.sessions[token]; ok {
		if session.revoked != nil {
			close(session.revoked)
		}
		delete(l.sessions, token)
	}
}
func (l *listener) active(session ownerSession) bool {
	if l.host.store != nil && (session.deviceID != "" || session.bearer) {
		if session.bearer {
			_, _, err := l.host.store.ValidateAccessToken(context.Background(), AccessVerifier(session.token), "api", l.host.now().Unix())
			if err != nil {
				if !principalChanged(err) {
					slog.Error("validate active API credential", "error", err)
				}
				return false
			}
		} else {
			_, _, err := l.host.store.RemoteSession(context.Background(), AccessVerifier(session.token), l.url, l.host.now().Unix())
			if err != nil {
				if !principalChanged(err) {
					slog.Error("validate active device session", "error", err)
				}
				return false
			}
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	current, ok := l.sessions[session.token]
	return ok && l.host.now().Before(current.expires)
}
func (h *Host) revokeBrowsers() error {
	h.cancelVisitors()
	if h.store != nil {
		if err := h.store.RevokeRemoteSessions(context.Background(), ""); err != nil {
			return err
		}
	}
	h.mu.Lock()
	browsers := []*listener{h.browser, h.browserHTTP}
	h.catalogChangedLocked()
	h.mu.Unlock()
	for _, browser := range browsers {
		if browser == nil {
			continue
		}
		browser.mu.Lock()
		for token := range browser.sessions {
			browser.revokeLocked(token)
		}
		browser.mu.Unlock()
	}
	return nil
}
func (l *listener) issue(w http.ResponseWriter, r *http.Request, principals ...catalog.Principal) {
	principal := catalog.Principal{Role: "owner", Username: "owner"}
	if len(principals) > 0 {
		principal = principals[0]
	} else if l.host.store != nil {
		var err error
		principal, err = l.host.store.PrincipalByName(r.Context(), "owner")
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
	}
	l.issueSession(w, r, principal, catalog.RemoteSession{Label: "Password or private local sign-in"})
}

// The caller holds l.mu while replacing the browser's current session.
func (l *listener) issueSession(w http.ResponseWriter, r *http.Request, principal catalog.Principal, device catalog.RemoteSession) {
	now := l.host.now()
	if previous, err := l.cookies.Get(r, l.cookie); err == nil {
		if token, ok := previous.Values["id"].(string); ok {
			old := l.sessions[token]
			if old.deviceID == "" && !l.desktop && l.host.store != nil {
				device, _, err := l.host.store.RemoteSession(r.Context(), AccessVerifier(token), l.url, now.Unix())
				if err != nil && !principalChanged(err) {
					l.catalogProblem(w, err)
					return
				}
				if err == nil {
					old.deviceID = device.ID
				}
			}
			if old.deviceID != "" {
				if err := l.host.store.RevokeRemoteSession(r.Context(), old.deviceID); err != nil {
					l.catalogProblem(w, err)
					return
				}
			}
			l.revokeLocked(token)
		}
	}
	for token, session := range l.sessions {
		if !now.Before(session.expires) {
			l.revokeLocked(token)
		}
	}
	userSessions := 0
	for _, session := range l.sessions {
		if session.principal.ID == principal.ID {
			userSessions++
		}
	}
	if userSessions >= 4 {
		problem(w, 429, "User session limit reached; log out an unused session")
		return
	}
	if len(l.sessions) >= 32 {
		problem(w, 429, "Session limit reached; log out unused sessions or restart browser access")
		return
	}
	token := secret()
	cookie := sessions.NewSession(l.cookies, l.cookie)
	cookie.Values = map[interface{}]interface{}{"id": token}
	cookie.Options = &sessions.Options{Path: "/", HttpOnly: true, Secure: strings.HasPrefix(l.url, "https://"), SameSite: http.SameSiteStrictMode, MaxAge: 8 * 60 * 60}
	if l.desktop {
		cookie.Options.MaxAge = 0
	}
	desktopTTL := 8 * time.Hour
	if l.desktop {
		desktopTTL = 30 * 24 * time.Hour
	}
	session := ownerSession{principal: principal, csrf: secret(), expires: now.Add(desktopTTL), revoked: make(chan struct{}), token: token}
	if !l.desktop && l.host.store != nil {
		device.PrincipalID, device.PrincipalRevision = principal.ID, principal.Revision
		device.Role, device.Origin = principal.Role, l.url
		device.CreatedAt, device.LastSeen = now.Unix(), now.Unix()
		device.ExpiresAt = now.Add(90 * 24 * time.Hour).Unix()
		saved, err := l.host.store.CreateRemoteSession(r.Context(), device, AccessVerifier(token), now.Unix())
		if err != nil {
			l.accessProblem(w, err)
			return
		}
		session.deviceID, session.tokenID = saved.ID, saved.TokenID
		session.expires = time.Unix(saved.ExpiresAt, 0)
		session.csrf = l.remoteCSRF(token)
		cookie.Options.MaxAge = int(saved.ExpiresAt - now.Unix())
	}
	l.sessions[token] = session
	if err := cookie.Save(r, w); err != nil {
		l.revokeLocked(token)
		if session.deviceID != "" {
			if revokeErr := l.host.store.RevokeRemoteSession(context.Background(), session.deviceID); revokeErr != nil {
				slog.Error("revoke unpublished device session", "error", revokeErr)
			}
		}
		slog.Error("save session cookie", "error", err)
		problem(w, 500, "Could not create session")
		return
	}
	reply(w, 200, OK{true})
}
func (l *listener) remoteCSRF(token string) string {
	mac := hmac.New(sha256.New, l.csrfKey)
	mac.Write([]byte(l.url + "\x00" + token))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (l *listener) logout(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if session.bearer {
		problem(w, 400, "API credentials do not use cookie logout; ask the owner to revoke the token")
		return
	}
	if session.deviceID != "" {
		if err := l.host.store.RevokeRemoteSession(r.Context(), session.deviceID); err != nil {
			l.catalogProblem(w, err)
			return
		}
	}
	l.mu.Lock()
	l.revokeLocked(session.token)
	l.mu.Unlock()
	cookie, err := l.cookies.New(r, l.cookie)
	if err != nil {
		problem(w, 400, "Invalid session cookie")
		return
	}
	cookie.Values = map[interface{}]interface{}{}
	cookie.Options = &sessions.Options{Path: "/", HttpOnly: true, Secure: strings.HasPrefix(l.url, "https://"), SameSite: http.SameSiteStrictMode, MaxAge: -1}
	if err := cookie.Save(r, w); err != nil {
		problem(w, 500, "Could not clear session cookie")
		return
	}
	reply(w, 200, OK{true})
}
func (l *listener) accountRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		problem(w, 405, "POST required")
		return
	}
	h := l.host
	if h.store == nil {
		problem(w, 503, "Owner credential store is unavailable")
		return
	}
	select {
	case h.authWork <- struct{}{}:
		defer func() { <-h.authWork }()
	default:
		problem(w, 429, "Authentication busy; retry later")
		return
	}
	h.authMu.Lock()
	defer h.authMu.Unlock()
	l.mu.Lock()
	allowed := l.allowAttempt(w)
	l.mu.Unlock()
	if !allowed {
		return
	}
	owner, err := h.store.Owner(r.Context())
	if err != nil {
		l.catalogProblem(w, err)
		return
	}
	var password string
	switch r.URL.Path {
	case "/api/v1/account/setup":
		var input PasswordSetup
		if !decode(w, r, &input) {
			return
		}
		if l.remote || owner.Hash != "" {
			problem(w, 409, "Owner is already configured, or setup requires a private local session")
			return
		}
		password = input.Password
	case "/api/v1/account/password":
		var input PasswordChange
		if !decode(w, r, &input) {
			return
		}
		if owner.Hash == "" {
			problem(w, 409, "Set up the owner first")
			return
		}
		if !l.desktop {
			match, err := checkPassword(input.CurrentPassword, owner.Hash)
			if err != nil {
				slog.Error("verify owner hash", "error", err)
				problem(w, 500, "Stored credential is invalid")
				return
			}
			if !match {
				problemCode(w, 401, "invalid_credentials", "Invalid current password")
				return
			}
		}

		password = input.NewPassword
	default:
		problem(w, 404, "Account route not found")
		return
	}
	if !validPassword(password) {
		problem(w, 400, "Password requires 12 or more characters, at most 1024 UTF-8 bytes, without NUL")
		return
	}
	hash, err := argon2id.CreateHash(password, &passwordParams)
	if err != nil {
		slog.Error("hash owner password", "error", err)
		problem(w, 500, "Could not hash password")
		return
	}
	if err := h.store.SetOwnerHash(r.Context(), owner.Revision, hash); err != nil {
		l.catalogProblem(w, err)
		return
	}
	if err := h.revokeBrowsers(); err != nil {
		l.catalogProblem(w, err)
		return
	}
	reply(w, 200, OK{true})
}
