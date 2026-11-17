package runtimehost

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// connectionSubscribers is protected by enrollmentMu. One notification slot
// coalesces transitions; readers snapshot the latest state instead of a history.
type connectionSubscribers map[chan struct{}]struct{}

func (s connectionSubscribers) publish() {
	for subscriber := range s {
		select {
		case subscriber <- struct{}{}:
		default:
		}
	}
}

func (h *Host) publishVisitor(v *visitorRequest) {
	if connectionTerminal(v.status) && v.deadline != nil {
		v.deadline.Stop()
	}
	v.subscribers.publish()
}

func (h *Host) publishConnection(v *connectionRequest) {
	if connectionTerminal(v.status) && v.deadline != nil {
		v.deadline.Stop()
	}
	v.subscribers.publish()
}

func (h *Host) visitorDeadline(v *visitorRequest) {
	v.deadline = time.AfterFunc(max(0, v.expires.Sub(h.now())), func() {
		h.enrollmentMu.Lock()
		changed := !connectionTerminal(v.status)
		if changed {
			v.status, v.pin = "expired", ""
			h.publishVisitor(v)
		}
		h.enrollmentMu.Unlock()
		if changed {
			h.Invalidate()
		}
	})
}

func (h *Host) connectionDeadline(v *connectionRequest) {
	v.deadline = time.AfterFunc(max(0, v.expires.Sub(h.now())), func() {
		h.enrollmentMu.Lock()
		changed := !connectionTerminal(v.status)
		if changed {
			v.status = "expired"
			h.publishConnection(v)
		}
		h.enrollmentMu.Unlock()
		if changed {
			h.Invalidate()
		}
	})
}

func connectionTerminal(status string) bool {
	return status != "pending" && status != "approved" && status != "ready"
}

// connectionEvents is routed before authentication, but after host validation.
// The signed request cookie grants observation only; only POSTs grant sessions.
func (l *listener) connectionEvents(w http.ResponseWriter, r *http.Request) bool {
	visitor := r.URL.Path == "/api/v1/visitor/events"
	if !visitor && r.URL.Path != "/api/v1/enrollment/events" {
		return false
	}
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	id := query.Get("id")
	origin := l.url
	if l.origins != nil {
		origin = l.origins[r.Host]
	}
	if l.desktop || l.host.store == nil || l.ctx.Err() != nil {
		problem(w, 404, "Connection events are unavailable")
		return true
	}
	if r.Method != http.MethodGet || queryErr != nil || id == "" || len(query) != 1 || len(query["id"]) != 1 {
		problem(w, 400, "Connection events require GET with one request id")
		return true
	}
	if origin == "" || r.Header.Get("Origin") != "" && r.Header.Get("Origin") != origin || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		problem(w, 403, "Connection events require the request origin")
		return true
	}
	suffix := "-request"
	if visitor {
		suffix = "-visitor"
	}
	cookie, err := l.cookies.Get(r, l.cookie+suffix)
	if err != nil {
		problem(w, 403, "Connection request is not bound to this browser")
		return true
	}
	binding, _ := cookie.Values["binding"].(string)
	h := l.host
	h.enrollmentMu.Lock()
	var subscribers connectionSubscribers
	var snapshot func() ([]byte, string)
	var expires time.Time
	v, c := h.visitors[id], h.enrollments[id]
	authorized := false
	if visitor && v != nil {
		authorized = v.listener == l && v.origin == origin && binding != "" && subtle.ConstantTimeCompare([]byte(v.binding), []byte(AccessVerifier(binding))) == 1
		if authorized {
			if v.subscribers == nil {
				v.subscribers = make(connectionSubscribers)
			}
			subscribers, expires = v.subscribers, v.expires
			snapshot = func() ([]byte, string) {
				h.expireVisitor(v)
				data, _ := json.Marshal(visitorDTO(v))
				return data, v.status
			}
		}
	} else if !visitor && c != nil {
		authorized = c.listener == l && c.origin == origin && binding != "" && subtle.ConstantTimeCompare([]byte(c.binding), []byte(AccessVerifier(binding))) == 1
		if authorized {
			if c.subscribers == nil {
				c.subscribers = make(connectionSubscribers)
			}
			subscribers, expires = c.subscribers, c.expires
			snapshot = func() ([]byte, string) {
				if !connectionTerminal(c.status) && !h.now().Before(c.expires) {
					c.status = "expired"
					h.publishConnection(c)
				}
				data, _ := json.Marshal(connectionDTO(c))
				return data, c.status
			}
		}
	}
	if !authorized {
		h.enrollmentMu.Unlock()
		problem(w, 403, "Connection request is unavailable for this browser")
		return true
	}
	if len(subscribers) >= 2 {
		h.enrollmentMu.Unlock()
		problem(w, 429, "Connection event subscriber limit reached")
		return true
	}
	notify := make(chan struct{}, 1)
	subscribers[notify] = struct{}{}
	data, status := snapshot()
	h.enrollmentMu.Unlock()
	if status == "expired" {
		h.Invalidate()
	}
	defer func() {
		h.enrollmentMu.Lock()
		delete(subscribers, notify)
		h.enrollmentMu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	write := func(data []byte) bool {
		if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return false
		}
		if data == nil {
			_, err = fmt.Fprint(w, ": heartbeat\n\n")
		} else {
			_, err = fmt.Fprintf(w, "event: connection\ndata: %s\n\n", data)
		}
		return err == nil && controller.Flush() == nil
	}
	defer func() { _ = controller.SetWriteDeadline(time.Now().Add(time.Second)) }()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	deadline := time.NewTimer(max(0, expires.Sub(h.now())))
	defer deadline.Stop()
	if !write(data) || connectionTerminal(status) {
		return true
	}
	for {
		select {
		case <-notify:
			// Snapshot under the lock, write only after releasing it. This also
			// observes terminal cancellation after removal from the host map.
			h.enrollmentMu.Lock()
			data, status = snapshot()
			h.enrollmentMu.Unlock()
			if status == "expired" {
				h.Invalidate()
			}
			if !write(data) || connectionTerminal(status) {
				return true
			}
		case <-deadline.C:
			h.enrollmentMu.Lock()
			if visitor && !connectionTerminal(v.status) {
				v.status, v.pin = "expired", ""
				h.publishVisitor(v)
			} else if !visitor && !connectionTerminal(c.status) {
				c.status = "expired"
				h.publishConnection(c)
			}
			data, _ = snapshot()
			h.enrollmentMu.Unlock()
			h.Invalidate()
			write(data)
			return true
		case <-heartbeat.C:
			if !write(nil) {
				return true
			}
		case <-r.Context().Done():
			return true
		case <-l.ctx.Done():
			return true
		}
	}
}
