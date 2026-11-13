package runtimehost

import (
	"net/http"
	"time"
)

func (l *listener) allowAttempt(w http.ResponseWriter) bool {
	now := l.host.now()
	if now.Sub(l.failSince) >= time.Minute {
		l.failSince, l.failures = now, 0
	}
	if l.failures >= 10 {
		w.Header().Set("Retry-After", "60")
		problem(w, 429, "Too many authentication attempts; retry in one minute")
		return false
	}
	l.failures++
	return true
}
