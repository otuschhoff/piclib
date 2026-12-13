package runtimehost

import (
	"crypto/rand"
	"crypto/subtle"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/sessions"
	"github.com/otuschhoff/piclib/internal/catalog"
)

type connectionRequest struct {
	id, binding, label, origin string
	listener                   *listener
	choices                    []string
	correct                    string
	expires                    time.Time
	status                     string
	answered                   bool
	principal                  catalog.Principal
	subscribers                connectionSubscribers
	deadline                   *time.Timer
}
type enrollmentRate struct {
	start time.Time
	count int
}

func ceilingPrincipal(p catalog.Principal, role string) (catalog.Principal, bool) {
	capability := map[string]catalog.Capability{"viewer": catalog.ReadLibrary, "editor": catalog.EditLibrary, "owner": catalog.AdminLibrary}[role]
	if capability == "" || !p.Allows(capability) {
		return p, false
	}
	p.Role = role
	return p, true
}

func (l *listener) enrollmentRequest(w http.ResponseWriter, r *http.Request) {
	if l.desktop {
		problem(w, 404, "Enrollment requires browser access")
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		problem(w, 400, "Enrollment requires a same-origin JSON POST without a query")
		return
	}
	if l.host.store == nil {
		problem(w, 503, "Enrollment requires a durable catalog")
		return
	}
	switch r.URL.Path {
	case "/api/v1/enrollment/token", "/api/v1/enrollment/start", "/api/v1/enrollment/answer", "/api/v1/enrollment/complete":
		l.mu.Lock()
		allowed := l.allowAttempt(w)
		l.mu.Unlock()
		if !allowed {
			return
		}
	case "/api/v1/enrollment/status":
	default:
		problem(w, 404, "Enrollment route not found")
		return
	}
	if !l.allowEnrollment(w, r) {
		return
	}
	if r.URL.Path == "/api/v1/enrollment/token" {
		l.exchangeToken(w, r)
		return
	}
	if r.URL.Path == "/api/v1/enrollment/start" {
		l.startConnection(w, r)
		return
	}
	var id, answer string
	if r.URL.Path == "/api/v1/enrollment/answer" {
		var input ConnectionAnswerCommand
		if !decode(w, r, &input) {
			return
		}
		id, answer = input.ID, input.Number
	} else {
		var input ConnectionCommand
		if !decode(w, r, &input) {
			return
		}
		id = input.ID
	}
	cookie, err := l.cookies.Get(r, l.cookie+"-request")
	if err != nil {
		problem(w, 401, "Connection request is not bound to this browser")
		return
	}
	binding, _ := cookie.Values["binding"].(string)
	h := l.host
	h.enrollmentMu.Lock()
	request := h.enrollments[id]
	if request == nil || request.listener != l || request.origin != r.Header.Get("Origin") || binding == "" || subtle.ConstantTimeCompare([]byte(request.binding), []byte(AccessVerifier(binding))) != 1 {
		h.enrollmentMu.Unlock()
		problem(w, 401, "Connection request is unavailable for this browser")
		return
	}
	expired := !connectionTerminal(request.status) && !h.now().Before(request.expires)
	if expired {
		request.status = "expired"
		h.publishConnection(request)
	}
	if r.URL.Path == "/api/v1/enrollment/status" {
		out := connectionDTO(request)
		h.enrollmentMu.Unlock()
		if expired {
			h.Invalidate()
		}
		reply(w, 200, out)
		return
	}
	if request.status != "pending" && request.status != "approved" && request.status != "ready" {
		h.enrollmentMu.Unlock()
		if expired {
			h.Invalidate()
		}
		problem(w, 409, "Connection request was consumed, rejected or expired")
		return
	}
	if r.URL.Path == "/api/v1/enrollment/answer" {
		if request.answered {
			h.enrollmentMu.Unlock()
			problem(w, 409, "Only one answer is allowed")
			return
		}
		request.answered = true
		if answer != request.correct {
			request.status = "wrong"
			h.publishConnection(request)
			h.enrollmentMu.Unlock()
			h.Invalidate()
			problem(w, 401, "Incorrect number; the request is consumed")
			return
		}
		if request.status == "approved" {
			request.status = "ready"
		}
		out := connectionDTO(request)
		h.publishConnection(request)
		h.enrollmentMu.Unlock()
		h.Invalidate()
		reply(w, 200, out)
		return
	}
	if request.status != "ready" {
		h.enrollmentMu.Unlock()
		problem(w, 409, "Explicit owner approval and the correct browser answer are both required")
		return
	}
	principal, label := request.principal, request.label
	request.status = "consumed"
	h.publishConnection(request)
	h.enrollmentMu.Unlock()
	h.Invalidate()
	http.SetCookie(w, &http.Cookie{Name: l.cookie + "-request", Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: strings.HasPrefix(l.url, "https://"), SameSite: http.SameSiteStrictMode})
	l.mu.Lock()
	defer l.mu.Unlock()
	l.issueSession(w, r, principal, catalog.RemoteSession{Label: label})
}

func connectionDTO(r *connectionRequest) ConnectionDTO {
	return ConnectionDTO{r.id, append([]string{}, r.choices...), strconv.FormatInt(r.expires.Unix(), 10), r.status}
}

func (l *listener) allowEnrollment(w http.ResponseWriter, r *http.Request) bool {
	h := l.host
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		problem(w, 400, "Invalid connection address")
		return false
	}
	h.enrollmentMu.Lock()
	defer h.enrollmentMu.Unlock()
	now := h.now()
	if h.enrollmentRates == nil {
		h.enrollmentRates = make(map[string]enrollmentRate)
	}
	for key, rate := range h.enrollmentRates {
		if !now.Before(rate.start.Add(time.Minute)) {
			delete(h.enrollmentRates, key)
		}
	}
	limits := map[string]int{"global": 600, "client:" + host: 120}
	if r.URL.Path == "/api/v1/enrollment/start" || r.URL.Path == "/api/v1/visitor/start" {
		limits["start-global"], limits["start:"+host] = 10, 3
	}
	if len(h.enrollmentRates)+len(limits) > 256 {
		problem(w, 429, "Enrollment client capacity reached; retry in one minute")
		return false
	}
	for key, limit := range limits {
		if h.enrollmentRates[key].count >= limit {
			w.Header().Set("Retry-After", "60")
			problem(w, 429, "Enrollment attempt limit reached; retry in one minute")
			return false
		}
	}
	for key := range limits {
		rate := h.enrollmentRates[key]
		if rate.count == 0 {
			rate.start = now
		}
		rate.count++
		h.enrollmentRates[key] = rate
	}
	return true
}

func (l *listener) startConnection(w http.ResponseWriter, r *http.Request) {
	var input ConnectionStartCommand
	if !decode(w, r, &input) {
		return
	}
	if !validDeviceLabel(input.Label) {
		problem(w, 400, "A device label of 1 through 128 bytes is required")
		return
	}
	h := l.host
	h.mu.Lock()
	desktop := h.desktop
	available := desktop != nil && desktop.ctx.Err() == nil && !h.closed
	show := h.actions.ConnectionRequested
	h.mu.Unlock()
	if available {
		available = false
		desktop.mu.Lock()
		for _, session := range desktop.sessions {
			if session.principal.Allows(catalog.AdminLibrary) && h.now().Before(session.expires) {
				available = true
				break
			}
		}
		desktop.mu.Unlock()
	}
	if !available {
		problemCode(w, 503, "desktop_unavailable", "No trusted desktop is available; use an owner-issued enrollment token or your password")
		return
	}
	choices := make([]string, 0, 3)
	seen := map[string]bool{}
	for len(choices) < 3 {
		n, err := rand.Int(rand.Reader, big.NewInt(90))
		if err != nil {
			problem(w, 500, "Could not create connection challenge")
			return
		}
		value := strconv.FormatInt(n.Int64()+10, 10)
		if !seen[value] {
			seen[value] = true
			choices = append(choices, value)
		}
	}
	index, err := rand.Int(rand.Reader, big.NewInt(3))
	if err != nil {
		problem(w, 500, "Could not create connection challenge")
		return
	}
	binding := secret()
	request := &connectionRequest{id: uuid.NewString(), binding: AccessVerifier(binding), label: input.Label, origin: r.Header.Get("Origin"),
		listener: l, choices: choices, correct: choices[index.Int64()], expires: h.now().Add(2 * time.Minute), status: "pending"}
	h.enrollmentMu.Lock()
	if h.enrollments == nil {
		h.enrollments = make(map[string]*connectionRequest)
	}
	for id, old := range h.enrollments {
		if !h.now().Before(old.expires) {
			if !connectionTerminal(old.status) {
				old.status = "expired"
				h.publishConnection(old)
			}
			delete(h.enrollments, id)
		}
	}
	if len(h.enrollments) >= 8 {
		h.enrollmentMu.Unlock()
		problem(w, 429, "Connection request queue is full; reject or wait for existing requests to expire")
		return
	}
	cookie := sessions.NewSession(l.cookies, l.cookie+"-request")
	cookie.Values = map[interface{}]interface{}{"binding": binding}
	cookie.Options = &sessions.Options{Path: "/", MaxAge: 120, HttpOnly: true, Secure: strings.HasPrefix(l.url, "https://"), SameSite: http.SameSiteStrictMode}
	if err := cookie.Save(r, w); err != nil {
		h.enrollmentMu.Unlock()
		problem(w, 500, "Could not bind connection request to this browser")
		return
	}
	h.enrollments[request.id] = request
	h.connectionDeadline(request)
	h.enrollmentMu.Unlock()
	h.Invalidate()
	if show != nil {
		show(DesktopConnectionDTO{request.id, request.label, request.origin, request.correct,
			strconv.FormatInt(request.expires.Unix(), 10), false, "pending"})
	}
	reply(w, 200, connectionDTO(request))
}

func (l *listener) desktopConnections(w http.ResponseWriter, r *http.Request) {
	if !l.desktop || r.URL.RawQuery != "" {
		problem(w, 404, "Trusted desktop connection approval is unavailable")
		return
	}
	h := l.host
	if r.Method == "GET" {
		out := DesktopConnectionsDTO{Requests: []DesktopConnectionDTO{}}
		h.enrollmentMu.Lock()
		for _, request := range h.enrollments {
			if request.listener.ctx.Err() == nil && h.now().Before(request.expires) && (request.status == "pending" || request.status == "approved" || request.status == "ready") {
				out.Requests = append(out.Requests, DesktopConnectionDTO{request.id, request.label, request.origin, request.correct,
					strconv.FormatInt(request.expires.Unix(), 10), request.answered, request.status})
			}
		}
		h.enrollmentMu.Unlock()
		reply(w, 200, out)
		return
	}
	var input ConnectionDecisionCommand
	if !decode(w, r, &input) {
		return
	}
	var p catalog.Principal
	if input.Approve {
		id, err := catalog.ParseID(input.PrincipalID)
		if err != nil || h.store == nil {
			problem(w, 400, "Choose an enabled named principal and permitted role")
			return
		}
		p, err = h.store.Principal(r.Context(), id)
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
		var allowed bool
		p, allowed = ceilingPrincipal(p, input.Role)
		if !allowed {
			problem(w, 403, "The approved role exceeds the principal's current role")
			return
		}
	}
	h.enrollmentMu.Lock()
	request := h.enrollments[input.ID]
	if request == nil || request.listener.ctx.Err() != nil || !h.now().Before(request.expires) ||
		input.Approve && request.status != "pending" ||
		!input.Approve && request.status != "pending" && request.status != "approved" && request.status != "ready" {
		h.enrollmentMu.Unlock()
		problem(w, 409, "Connection request is expired, consumed or already decided")
		return
	}
	if !input.Approve {
		request.status = "rejected"
	} else {
		request.principal = p
		request.status = "approved"
		if request.answered {
			request.status = "ready"
		}
	}
	h.publishConnection(request)
	h.enrollmentMu.Unlock()
	h.Invalidate()
	reply(w, 200, OK{true})
}

func (h *Host) cancelConnections(l *listener) {
	h.enrollmentMu.Lock()
	defer func() { h.enrollmentMu.Unlock(); h.Invalidate() }()
	for id, request := range h.visitors {
		if request.listener == l || l.desktop {
			if !connectionTerminal(request.status) {
				request.status, request.pin = "cancelled", ""
				h.publishVisitor(request)
			}
			delete(h.visitors, id)
		}
	}
	for id, request := range h.enrollments {
		if request.listener == l || l.desktop {
			if !connectionTerminal(request.status) {
				request.status = "cancelled"
				h.publishConnection(request)
			}
			delete(h.enrollments, id)
		}
	}
}
