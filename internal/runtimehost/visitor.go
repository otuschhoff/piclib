package runtimehost

import (
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/gorilla/sessions"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type VisitorStartCommand struct {
	Name string `json:"name"`
}
type VisitorCommand struct {
	ID string `json:"id"`
}
type VisitorAnswerCommand struct {
	ID  string `json:"id"`
	PIN string `json:"pin"`
}
type VisitorDecisionCommand struct {
	ID      string `json:"id"`
	Approve bool   `json:"approve"`
	Role    string `json:"role"`
}
type VisitorConnectionDTO struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Status            string `json:"status"`
	ExpiresAt         string `json:"expiresAt"`
	AttemptsRemaining int    `json:"attemptsRemaining"`
}
type VisitorRequestDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Origin    string `json:"origin"`
	Status    string `json:"status"`
	ExpiresAt string `json:"expiresAt"`
	PIN       string `json:"pin"`
	Role      string `json:"role"`
}
type VisitorRequestsDTO struct {
	Requests []VisitorRequestDTO `json:"requests"`
}
type visitorRequest struct {
	id, name, origin, binding, status, pin, role string
	listener                                     *listener
	expires                                      time.Time
	attempts                                     int
	approver                                     catalog.Principal
	subscribers                                  connectionSubscribers
	deadline                                     *time.Timer
}

func visitorDTO(v *visitorRequest) VisitorConnectionDTO {
	return VisitorConnectionDTO{v.id, v.name, v.status, strconv.FormatInt(v.expires.Unix(), 10), 3 - v.attempts}
}

func visitorAdminDTO(v *visitorRequest) VisitorRequestDTO {
	pin := ""
	if v.status == "approved" {
		pin = v.pin
	}
	return VisitorRequestDTO{v.id, v.name, v.origin, v.status, strconv.FormatInt(v.expires.Unix(), 10), pin, v.role}
}

func validVisitorName(name string) bool {
	if name == "" || strings.TrimSpace(name) != name || len(name) > 128 || !utf8.ValidString(name) {
		return false
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}

func (h *Host) expireVisitor(v *visitorRequest) bool {
	if (v.status == "pending" || v.status == "approved") && !h.now().Before(v.expires) {
		v.status, v.pin = "expired", ""
		h.publishVisitor(v)
		return true
	}
	return false
}

func (l *listener) visitorPublic(w http.ResponseWriter, r *http.Request) {
	if l.desktop {
		problem(w, 404, "Visitor sign-in requires browser access")
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		problem(w, 400, "Visitor sign-in requires a same-origin JSON POST without a query")
		return
	}
	h := l.host
	if h.store == nil {
		problem(w, 503, "Visitor sign-in requires a durable catalog")
		return
	}
	if !l.allowEnrollment(w, r) {
		return
	}
	if r.URL.Path == "/api/v1/visitor/start" {
		l.startVisitor(w, r)
		return
	}
	var id, pin string
	if r.URL.Path == "/api/v1/visitor/answer" {
		var input VisitorAnswerCommand
		if !decode(w, r, &input) {
			return
		}
		id, pin = input.ID, input.PIN
	} else {
		var input VisitorCommand
		if !decode(w, r, &input) {
			return
		}
		id = input.ID
	}
	cookie, err := l.cookies.Get(r, l.cookie+"-visitor")
	if err != nil {
		problem(w, 403, "Visitor request is not bound to this browser")
		return
	}
	binding, _ := cookie.Values["binding"].(string)
	h.enrollmentMu.Lock()
	changed := false
	defer func() {
		h.enrollmentMu.Unlock()
		if changed {
			h.Invalidate()
		}
	}()
	v := h.visitors[id]
	if v == nil || v.listener != l || v.origin != r.Header.Get("Origin") || binding == "" || subtle.ConstantTimeCompare([]byte(v.binding), []byte(AccessVerifier(binding))) != 1 {
		problem(w, 403, "Visitor request is unavailable for this browser")
		return
	}
	before := visitorDTO(v)
	changed = h.expireVisitor(v)
	switch r.URL.Path {
	case "/api/v1/visitor/cancel":
		if v.status == "pending" || v.status == "approved" {
			v.status, v.pin = "cancelled", ""
		}
	case "/api/v1/visitor/answer":
		if v.status == "approved" {
			if subtle.ConstantTimeCompare([]byte(v.pin), []byte(pin)) != 1 {
				v.attempts++
				if v.attempts == 3 {
					v.status, v.pin = "locked", ""
				}
			} else if !l.issueVisitor(w, r, v) {
				return
			} else {
				v.status, v.pin = "authenticated", ""
			}
		}
	}
	if before != visitorDTO(v) {
		h.publishVisitor(v)
		changed = true
	}
	reply(w, 200, visitorDTO(v))
}

func (l *listener) startVisitor(w http.ResponseWriter, r *http.Request) {
	var input VisitorStartCommand
	if !decode(w, r, &input) {
		return
	}
	if !validVisitorName(input.Name) {
		problem(w, 400, "A display name of 1 through 128 bytes without control characters is required")
		return
	}
	h := l.host
	binding := secret()
	v := &visitorRequest{
		id: uuid.NewString(), name: input.Name, origin: r.Header.Get("Origin"), binding: AccessVerifier(binding),
		listener: l, status: "pending", role: "viewer", expires: h.now().Add(5 * time.Minute),
	}
	var oldBinding string
	if previous, _ := l.cookies.Get(r, l.cookie+"-visitor"); previous != nil {
		oldBinding, _ = previous.Values["binding"].(string)
	}
	h.enrollmentMu.Lock()
	changed := false
	defer func() {
		h.enrollmentMu.Unlock()
		if changed {
			h.Invalidate()
		}
	}()
	if h.visitors == nil {
		h.visitors = map[string]*visitorRequest{}
	}
	active := 0
	for id, old := range h.visitors {
		if !h.now().Before(old.expires) {
			changed = h.expireVisitor(old) || changed
			delete(h.visitors, id)
			continue
		}
		if old.listener == l && oldBinding != "" && old.binding == AccessVerifier(oldBinding) && !connectionTerminal(old.status) {
			old.status, old.pin = "cancelled", ""
			h.publishVisitor(old)
			changed = true
		}
		if old.status == "pending" || old.status == "approved" {
			active++
		}
	}
	if active >= 8 || len(h.visitors) >= 64 {
		problem(w, 429, "Visitor request queue is full; wait for requests to expire")
		return
	}
	cookie := sessions.NewSession(l.cookies, l.cookie+"-visitor")
	cookie.Values["binding"] = binding
	cookie.Options = &sessions.Options{Path: "/", MaxAge: 300, HttpOnly: true, Secure: strings.HasPrefix(l.url, "https://"), SameSite: http.SameSiteStrictMode}
	if err := cookie.Save(r, w); err != nil {
		problem(w, 500, "Could not bind visitor request")
		return
	}
	h.visitors[v.id] = v
	h.visitorDeadline(v)
	changed = true
	reply(w, 200, visitorDTO(v))
}

func (l *listener) visitorAdmin(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if l.host.store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Visitor queries are not supported")
		return
	}
	h := l.host
	if r.URL.Path == "/api/v1/visitor/requests" && r.Method == "GET" {
		out := VisitorRequestsDTO{Requests: []VisitorRequestDTO{}}
		h.enrollmentMu.Lock()
		changed := false
		for _, v := range h.visitors {
			changed = h.expireVisitor(v) || changed
			if v.listener.ctx.Err() == nil && (v.status == "pending" || v.status == "approved") {
				out.Requests = append(out.Requests, visitorAdminDTO(v))
			}
		}
		h.enrollmentMu.Unlock()
		if changed {
			h.Invalidate()
		}
		sort.Slice(out.Requests, func(i, j int) bool { return out.Requests[i].ID < out.Requests[j].ID })
		reply(w, 200, out)
		return
	}
	if r.URL.Path != "/api/v1/visitor/decision" || r.Method != "POST" {
		problem(w, 405, "Unsupported visitor administration method")
		return
	}
	var input VisitorDecisionCommand
	if !decode(w, r, &input) {
		return
	}
	if input.Role == "" {
		input.Role = "viewer"
	}
	if input.Approve && input.Role != "viewer" && input.Role != "editor" {
		problem(w, 400, "Visitors may only be viewers or editors")
		return
	}
	h.enrollmentMu.Lock()
	changed := false
	defer func() {
		h.enrollmentMu.Unlock()
		if changed {
			h.Invalidate()
		}
	}()
	v := h.visitors[input.ID]
	if v != nil {
		changed = h.expireVisitor(v)
	}
	if v == nil || v.listener.ctx.Err() != nil || (v.status != "pending" && v.status != "approved") || input.Approve && v.status != "pending" {
		problem(w, 409, "Visitor request is no longer pending")
		return
	}
	if !input.Approve {
		v.status, v.pin = "rejected", ""
	} else {
		n, err := rand.Int(rand.Reader, big.NewInt(10000))
		if err != nil {
			problem(w, 500, "Could not generate PIN")
			return
		}
		v.pin, v.status, v.role, v.approver = fmt.Sprintf("%04d", n.Int64()), "approved", input.Role, session.principal
	}
	h.publishVisitor(v)
	changed = true
	reply(w, 200, visitorAdminDTO(v))
}

// The enrollment lock serializes guesses, approval revocation and ticket publication.
func (l *listener) issueVisitor(w http.ResponseWriter, r *http.Request, v *visitorRequest) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.sessions) >= 32 {
		problem(w, 429, "Browser session capacity reached")
		return false
	}
	token := secret()
	cookie := sessions.NewSession(l.cookies, l.cookie)
	cookie.Values["id"] = token
	policy, err := l.host.store.RemotePolicy(catalog.WithAuthority(r.Context(), catalog.Authority{Principal: v.approver, Capability: catalog.AdminLibrary}))
	if err != nil {
		l.accessProblem(w, err)
		return false
	}
	age := min(policy.MaxAgeSeconds, int64(30*24*3600))
	cookie.Options = &sessions.Options{Path: "/", MaxAge: int(age), HttpOnly: true, Secure: strings.HasPrefix(l.url, "https://"), SameSite: http.SameSiteStrictMode}
	if err := cookie.Save(r, w); err != nil {
		problem(w, 500, "Could not create session cookie")
		return false
	}
	ctx := catalog.WithAuthority(r.Context(), catalog.Authority{Principal: v.approver, Capability: catalog.AdminLibrary, Action: "Approve unverified visitor request " + v.id})
	now := l.host.now()
	device, principal, err := l.host.store.CreateVisitorSession(ctx, catalog.RemoteSession{Role: v.role, Origin: l.url, Label: "Unverified visitor: " + v.name}, v.name, AccessVerifier(token), now.Unix())
	if err != nil {
		w.Header().Del("Set-Cookie")
		l.accessProblem(w, err)
		return false
	}
	l.sessions[token] = ownerSession{principal: principal, csrf: l.remoteCSRF(token), expires: time.Unix(device.ExpiresAt, 0), revoked: make(chan struct{}), token: token, deviceID: device.ID}
	return true
}

func (h *Host) cancelVisitors() {
	h.enrollmentMu.Lock()
	changed := false
	defer func() {
		h.enrollmentMu.Unlock()
		if changed {
			h.Invalidate()
		}
	}()
	for _, v := range h.visitors {
		if v.status == "pending" || v.status == "approved" {
			v.status, v.pin = "cancelled", ""
			h.publishVisitor(v)
			changed = true
		}
	}
}
