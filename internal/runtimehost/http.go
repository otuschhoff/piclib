package runtimehost

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"syscall"
	"time"
)

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		logWriteError("write API response", err)
	}
}

func logWriteError(message string, err error) {
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		slog.Debug(message, "error", err)
		return
	}
	slog.Error(message, "error", err)
}

func problem(w http.ResponseWriter, status int, message string) {
	reply(w, status, struct {
		Error string `json:"error"`
	}{message})
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "application/json required")
		return false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || len(bytes.TrimSpace(data)) == 0 || bytes.TrimSpace(data)[0] != '{' {
		problem(w, http.StatusBadRequest, "request must be a JSON object of at most 4096 bytes")
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		problem(w, http.StatusBadRequest, "invalid JSON request")
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		problem(w, http.StatusBadRequest, "request must contain one JSON object")
		return false
	}
	return true
}

func (l *listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	role := "browser"
	if l.desktop {
		role = "desktop"
	}
	w.Header().Set("X-Piclib-Host", role)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data: blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	if r.Host != strings.TrimPrefix(l.url, "http://") {
		problem(w, http.StatusForbidden, "invalid Host")
		return
	}
	origin := r.Header.Get("Origin")
	if (origin != "" && origin != l.url) || (r.Method != http.MethodGet && r.Method != http.MethodHead && origin != l.url) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		problem(w, http.StatusForbidden, "same-origin requests required")
		return
	}
	if l.ctx.Err() != nil {
		problem(w, http.StatusServiceUnavailable, "listener stopped")
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		if strings.HasPrefix(r.URL.Path, "/wails") {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			problem(w, http.StatusMethodNotAllowed, "GET required")
			return
		}
		http.FileServerFS(l.host.assets).ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/desktop/") && !l.desktop {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/api/v1/session/bootstrap" || r.URL.Path == "/api/v1/session/login" {
		if (r.URL.Path == "/api/v1/session/bootstrap") != l.desktop {
			http.NotFound(w, r)
			return
		}
		l.login(w, r)
		return
	}
	session, ok := l.authenticate(w, r)
	if !ok {
		return
	}
	if (r.URL.Path == "/api/v1/prototype" || strings.HasPrefix(r.URL.Path, "/api/v1/prototype/")) && r.Method == http.MethodGet {
		l.prototypeRequest(w, r, session)
		return
	}
	if r.Method == http.MethodGet {
		switch r.URL.Path {
		case "/api/v1/session":
			role := "browser"
			if l.desktop {
				role = "desktop"
			}
			reply(w, http.StatusOK, Session{Role: role, CSRF: session.csrf, Smoke: l.desktop && l.host.smoke})
		case "/api/v1/state":
			reply(w, http.StatusOK, l.host.State(l.desktop))
		case "/api/v1/events":
			l.events(w, r, session)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if r.Method != http.MethodPost {
		problem(w, http.StatusMethodNotAllowed, "GET or POST required")
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Piclib-CSRF")), []byte(session.csrf)) != 1 {
		problem(w, http.StatusForbidden, "invalid CSRF token")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/prototype/") {
		l.prototypeRequest(w, r, session)
		return
	}
	if r.URL.Path == "/api/v1/desktop/browser/start" {
		var input struct {
			Listen string `json:"listen"`
		}
		if !decode(w, r, &input) {
			return
		}
		if err := l.host.StartBrowser(input.Listen); err != nil {
			problem(w, http.StatusConflict, err.Error())
			return
		}
		reply(w, http.StatusOK, l.host.State(true))
		return
	}
	if !decode(w, r, &struct{}{}) {
		return
	}
	h := l.host
	switch r.URL.Path {
	case "/api/v1/probe":
		h.mu.Lock()
		h.checks++
		h.changedLocked()
		h.mu.Unlock()
	case "/api/v1/desktop/browser/stop":
		if err := h.StopBrowser(); err != nil {
			problem(w, http.StatusInternalServerError, err.Error())
			return
		}
	case "/api/v1/desktop/close", "/api/v1/desktop/keep", "/api/v1/desktop/quit", "/api/v1/desktop/ready", "/api/v1/desktop/cancel-close":
		h.mu.Lock()
		actions := h.actions
		action := actions.RequestClose
		switch r.URL.Path {
		case "/api/v1/desktop/ready":
			action = actions.Ready
		case "/api/v1/desktop/quit":
			action = actions.Quit
		case "/api/v1/desktop/keep":
			if h.browser == nil || !h.closeAsked {
				h.mu.Unlock()
				problem(w, http.StatusConflict, "keep-running requires browser access and a pending close")
				return
			}
			action = actions.Keep
			h.closeAsked = false
		case "/api/v1/desktop/cancel-close":
			action = nil
			h.closeAsked = false
		}
		h.changedLocked()
		h.mu.Unlock()
		reply(w, http.StatusOK, h.State(true))
		if action != nil {
			go action()
		}
		return
	default:
		http.NotFound(w, r)
		return
	}
	reply(w, http.StatusOK, h.State(l.desktop))
}

func (l *listener) authenticate(w http.ResponseWriter, r *http.Request) (ownerSession, bool) {
	message := "session expired or invalid; pair this browser again"
	if l.desktop {
		message = "desktop session unavailable or expired; quit and reopen Piclib"
	}
	cookie, err := r.Cookie(l.cookie)
	if err != nil {
		problem(w, http.StatusUnauthorized, message)
		return ownerSession{}, false
	}
	l.mu.Lock()
	session, ok := l.sessions[cookie.Value]
	if ok && time.Now().After(session.expires) {
		delete(l.sessions, cookie.Value)
		ok = false
	}
	l.mu.Unlock()
	if !ok {
		problem(w, http.StatusUnauthorized, message)
	}
	return session, ok
}

func (l *listener) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		problem(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &input) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.failSince) >= time.Minute {
		l.failSince, l.failures = now, 0
	}
	if l.failures >= 10 {
		w.Header().Set("Retry-After", "60")
		problem(w, http.StatusTooManyRequests, "too many pairing attempts; retry in one minute")
		return
	}
	l.failures++
	if l.code == "" || (l.desktop && now.After(l.codeExpires)) || subtle.ConstantTimeCompare([]byte(input.Code), []byte(l.code)) != 1 || l.ctx.Err() != nil {
		problem(w, http.StatusUnauthorized, "invalid or expired one-time access code")
		return
	}
	for token, session := range l.sessions {
		if now.After(session.expires) {
			delete(l.sessions, token)
		}
	}
	if len(l.sessions) >= 32 {
		problem(w, http.StatusTooManyRequests, "session limit reached; restart browser access to revoke sessions")
		return
	}
	oldCode := l.code
	l.code = ""
	if !l.desktop {
		l.code = secret()
		if err := l.writeAccess(); err != nil {
			l.code = oldCode
			slog.Error("rotate browser access code", "error", err)
			problem(w, http.StatusInternalServerError, "could not rotate access code; see application log")
			return
		}
	}
	token := secret()
	l.sessions[token] = ownerSession{csrf: secret(), expires: now.Add(8 * time.Hour)}
	http.SetCookie(w, &http.Cookie{
		Name: l.cookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: 8 * 60 * 60,
	})
	reply(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{true})
}

func (l *listener) events(w http.ResponseWriter, r *http.Request, session ownerSession) {
	h := l.host
	notify := make(chan struct{}, 1)
	h.mu.Lock()
	if len(h.subscribers) >= 64 {
		h.mu.Unlock()
		problem(w, http.StatusTooManyRequests, "event connection limit reached")
		return
	}
	h.subscribers[notify] = struct{}{}
	l.connections.Add(1)
	h.changedLocked()
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.subscribers, notify)
		l.connections.Add(-1)
		h.changedLocked()
		h.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		if time.Now().After(session.expires) || l.ctx.Err() != nil || r.Context().Err() != nil {
			return
		}
		state, err := json.Marshal(h.State(l.desktop))
		if err != nil {
			slog.Error("encode event snapshot", "error", err)
			return
		}
		if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			slog.Error("set event write deadline", "error", err)
			return
		}
		if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", state); err != nil {
			slog.Debug("event client disconnected", "error", err)
			return
		}
		if err := controller.Flush(); err != nil {
			slog.Debug("flush event client", "error", err)
			return
		}
		select {
		case <-notify:
		case <-ticker.C:
		case <-l.ctx.Done():
			return
		case <-r.Context().Done():
			return
		}
	}
}
