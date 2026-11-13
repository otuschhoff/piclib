package runtimehost

import (
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alexedwards/argon2id"
	"github.com/gorilla/sessions"
	"piclib/internal/catalog"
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
	l.mu.Lock()
	defer l.mu.Unlock()
	current, ok := l.sessions[session.token]
	return ok && time.Now().Before(current.expires)
}
func (h *Host) revokeBrowsers() {
	h.mu.Lock()
	browser := h.browser
	h.changedLocked()
	h.mu.Unlock()
	if browser != nil {
		browser.mu.Lock()
		for token := range browser.sessions {
			browser.revokeLocked(token)
		}
		browser.mu.Unlock()
	}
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
	now := time.Now()
	if previous, err := l.cookies.Get(r, l.cookie); err == nil {
		if token, ok := previous.Values["id"].(string); ok {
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
	session := ownerSession{principal: principal, csrf: secret(), expires: now.Add(8 * time.Hour), revoked: make(chan struct{}), token: token}
	l.sessions[token] = session
	if err := cookie.Save(r, w); err != nil {
		l.revokeLocked(token)
		slog.Error("save session cookie", "error", err)
		problem(w, 500, "Could not create session")
		return
	}
	reply(w, 200, OK{true})
}
func (l *listener) logout(w http.ResponseWriter, r *http.Request, session ownerSession) {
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
	h.revokeBrowsers()
	reply(w, 200, OK{true})
}
