package runtimehost

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/alexedwards/argon2id"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type PrincipalDTO struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Disabled bool   `json:"disabled"`
	Revision string `json:"revision"`
}
type PrincipalList struct {
	Users []PrincipalDTO `json:"users"`
}
type AuditEventDTO struct {
	ID          string `json:"id"`
	PrincipalID string `json:"principalId"`
	Username    string `json:"username"`
	Action      string `json:"action"`
	Revision    string `json:"revision"`
	CreatedAt   string `json:"createdAt"`
}
type AuditList struct {
	Events []AuditEventDTO `json:"events"`
}
type PrincipalCommand struct {
	ID               string `json:"id"`
	Username         string `json:"username"`
	Role             string `json:"role"`
	Disabled         bool   `json:"disabled"`
	ExpectedRevision string `json:"expectedRevision"`
	Password         string `json:"password"`
}

func principalDTO(p catalog.Principal) PrincipalDTO {
	return PrincipalDTO{string(p.ID), p.Username, p.Role, p.Disabled, strconv.FormatInt(p.Revision, 10)}
}

func (l *listener) usersRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	if r.URL.Path == "/api/v1/users/audit" {
		if r.Method != "GET" {
			problem(w, 405, "GET required")
			return
		}
		items, err := l.host.store.ActorAudit(r.Context())
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
		out := AuditList{Events: []AuditEventDTO{}}
		for _, item := range items {
			id, err := catalog.EncodeID(item.ID)
			if err != nil {
				l.catalogProblem(w, err)
				return
			}
			out.Events = append(out.Events, AuditEventDTO{string(id), string(item.PrincipalID), item.Username, item.Action, strconv.FormatInt(item.CatalogRevision, 10), time.Unix(0, item.CreatedNS).UTC().Format(time.RFC3339Nano)})
		}
		reply(w, 200, out)
		return
	}
	if r.Method == "GET" {
		users, err := l.host.store.Principals(r.Context())
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
		out := PrincipalList{Users: []PrincipalDTO{}}
		for _, p := range users {
			out.Users = append(out.Users, principalDTO(p))
		}
		reply(w, 200, out)
		return
	}
	var input PrincipalCommand
	if !decode(w, r, &input) {
		return
	}
	p := catalog.Principal{Username: input.Username, Role: input.Role, Disabled: input.Disabled}
	var expected int64
	var err error
	if input.ID != "" {
		p.ID, err = catalog.ParseID(input.ID)
		if err != nil {
			problem(w, 400, "Invalid principal ID")
			return
		}
		expected, err = strconv.ParseInt(input.ExpectedRevision, 10, 64)
		if err != nil || expected < 1 {
			problem(w, 400, "Expected revision required")
			return
		}
	} else if input.ExpectedRevision != "" {
		problem(w, 400, "A new user cannot have an expected revision")
		return
	}
	if input.Password != "" {
		if !validPassword(input.Password) {
			problem(w, 400, "Password requires 12 or more characters, at most 1024 UTF-8 bytes, without NUL")
			return
		}
		select {
		case l.host.authWork <- struct{}{}:
			defer func() { <-l.host.authWork }()
		default:
			problem(w, 429, "Authentication busy; retry later")
			return
		}
		l.host.authMu.Lock()
		p.Hash, err = argon2id.CreateHash(input.Password, &passwordParams)
		l.host.authMu.Unlock()
		if err != nil {
			slog.Error("hash user password", "error", err)
			problem(w, 500, "Could not hash password")
			return
		}
	}
	saved, err := l.host.store.SavePrincipal(r.Context(), p, expected)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	l.host.revokePrincipal(saved.ID)
	reply(w, 200, principalDTO(saved))
}

func (h *Host) revokePrincipal(id catalog.ID) {
	h.cancelVisitors()
	h.mu.Lock()
	listeners := []*listener{h.desktop, h.browser, h.browserHTTP}
	h.catalogChangedLocked()
	h.mu.Unlock()
	for _, l := range listeners {
		if l == nil {
			continue
		}
		l.mu.Lock()
		for token, s := range l.sessions {
			if s.principal.ID == id {
				l.revokeLocked(token)
			}
		}
		l.mu.Unlock()
	}
	if h.jobs != nil {
		h.jobs.RevokePrincipal(id)
		h.jobs.Notify()
	}
}

var (
	readResourceRoute      = regexp.MustCompile(`^(library/photos/[^/]+(/(metadata|files|pairs))?|media/files/[^/]+/(original|preview|thumbnail)|annotations/(photos/[^/]+(/export)?|history/[^/]+)|editions/photos/[^/]+|albums/[^/]+/members|people/photos/[^/]+|jobs/[^/]+|scans/[^/]+/entries)$`)
	editResourceReadRoute  = regexp.MustCompile(`^(operations/[^/]+/(manifest|items)|uploads/[^/]+)$`)
	editResourceWriteRoute = regexp.MustCompile(`^(uploads/[^/]+/(chunk|complete|expire)|jobs/[^/]+/(cancel|retry)|scans/entries/[^/]+/resolve|library/pairs/[^/]+/remove|library/photos/[^/]+/metadata)$`)
)

// Unknown route shapes are owner-only, including new actions on existing resources.
func routeCapability(method, path string) catalog.Capability {
	p := strings.TrimPrefix(path, "/api/v1/")
	if p == "library/changes" || p == "library/changes/stack" {
		return catalog.EditLibrary
	}
	if photoHistoryRoute(path) || photoDescriptionRoute(path) {
		if method == "GET" {
			return catalog.ReadLibrary
		}
		if method == "POST" {
			return catalog.EditDescription
		}
	}
	if regexp.MustCompile(`^library/files/[^/]+/rotation$`).MatchString(p) {
		if method == "GET" {
			return catalog.ReadLibrary
		}
		if method == "POST" {
			return catalog.EditLibrary
		}
	}
	if method == "GET" {
		if p == "tags" || regexp.MustCompile(`^tags/[^/]+(/history)?$`).MatchString(p) || regexp.MustCompile(`^library/photos/[^/]+/tags$`).MatchString(p) {
			return catalog.ReadLibrary
		}
		switch p {
		case "session", "state", "events", "capabilities", "library", "library/photos", "library/browse", "library/places", "roots", "jobs", "scans", "maps/provider", "maps/tile", "maps/places", "people/list", "operations/roots", "albums", "statistics", "statistics/records", "settings/thumbnails":
			return catalog.ReadLibrary
		case "operations", "maps/named-places":
			return catalog.EditLibrary
		}
		if readResourceRoute.MatchString(p) {
			return catalog.ReadLibrary
		}
		if editResourceReadRoute.MatchString(p) {
			return catalog.EditLibrary
		}
	}
	if method == "POST" {
		if p == "tags/selection" || regexp.MustCompile(`^tags/[^/]+/merge-preview$`).MatchString(p) {
			return catalog.ReadLibrary
		}
		if p == "tags" || p == "tags/mutate" || regexp.MustCompile(`^tags/[^/]+/(rename|merge|delete|restore)$`).MatchString(p) {
			return catalog.EditLibrary
		}
		switch p {
		case "session/logout", "duplicates/exact", "duplicates/compare", "duplicates/candidates", "duplicates/clusters", "people/context", "annotations/preview", "organization/preview", "organization/recheck", "editions/group/preview", "maps/reverse", "maps/search":
			return catalog.ReadLibrary
		case "albums", "annotations/save", "jobs/verify", "organization/apply", "imports/preview", "imports/apply", "uploads", "scans/start", "people/edit", "people/face", "duplicates/analyze", "duplicates/analyze/job", "duplicates/review", "duplicates/merge", "library/pairs", "library/pairs/link", "library/pairs/unlink", "editions/edit", "editions/detach", "editions/group/apply", "editions/group/undo", "maps/named-places":
			return catalog.EditLibrary
		}
		if editResourceWriteRoute.MatchString(p) {
			return catalog.EditLibrary
		}
	}
	return catalog.AdminLibrary
}

type admission struct {
	reads, writes, events, plans int
	thumbnails                   int
	media                        chan struct{}
}

func (l *listener) authorize(w http.ResponseWriter, r *http.Request, s ownerSession) (*http.Request, func(), bool) {
	p := s.principal
	capability := routeCapability(r.Method, r.URL.Path)
	if !p.Allows(capability) {
		problemCode(w, 403, "forbidden", "Your role does not permit this action")
		return r, nil, false
	}
	h := l.host
	h.admissionMu.Lock()
	if h.admissions == nil {
		h.admissions = make(map[catalog.ID]admission)
	}
	a := h.admissions[p.ID]
	readOnlyPost := r.Method == "POST" && (r.URL.Path == "/api/v1/collections/files" || r.URL.Path == "/api/v1/drive/preview")
	write := r.Method != "GET" && capability != catalog.ReadLibrary && !readOnlyPost
	maxWrites := 1
	if l.desktop && p.Role == "owner" {
		maxWrites = 4
	}
	event := r.URL.Path == "/api/v1/events"
	plan := r.Method == "POST" && (strings.HasPrefix(r.URL.Path, "/api/v1/organization/") || strings.HasPrefix(r.URL.Path, "/api/v1/imports/") || r.URL.Path == "/api/v1/duplicates/compare")
	thumbnail := r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/media/files/") && strings.HasSuffix(r.URL.Path, "/thumbnail")
	media := !thumbnail && (r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/media/files/") || r.Method == "POST" && r.URL.Path == "/api/v1/people/context")
	if thumbnail && a.thumbnails >= 2*catalog.MaxThumbnailWorkers || !thumbnail && a.reads >= 12 || write && a.writes >= maxWrites || event && a.events >= 2 || plan && a.plans >= 1 {
		h.admissionMu.Unlock()
		problemCode(w, 429, "principal_busy", "Your concurrent request limit is reached; retry after current work finishes")
		return r, nil, false
	}
	if thumbnail {
		a.thumbnails++
	} else {
		a.reads++
	}
	if a.media == nil {
		a.media = make(chan struct{}, 2)
	}
	slots := a.media
	if plan {
		a.plans++
	}
	if write {
		a.writes++
	}
	if event {
		a.events++
	}
	h.admissions[p.ID] = a
	h.admissionMu.Unlock()
	base := r.Context()
	expiryCancel := func() {}
	if !s.expires.IsZero() {
		base, expiryCancel = context.WithTimeoutCause(base, s.expires.Sub(h.now()), catalog.ErrForbidden)
	}
	ctx, cancel := context.WithCancelCause(base)
	if h.store != nil {
		ctx = catalog.WithAuthority(ctx, catalog.Authority{Principal: p, Capability: capability, Action: r.Method + " " + r.URL.Path})
	}
	go func() {
		select {
		case <-s.revoked:
			cancel(catalog.ErrForbidden)
		case <-ctx.Done():
		}
	}()
	held := false
	done := func() {
		if held {
			<-slots
			held = false
		}
		cancel(nil)
		expiryCancel()
		h.admissionMu.Lock()
		a := h.admissions[p.ID]
		if thumbnail {
			a.thumbnails--
		} else {
			a.reads--
		}
		if plan {
			a.plans--
		}
		if write {
			a.writes--
		}
		if event {
			a.events--
		}
		if a.reads == 0 && a.thumbnails == 0 {
			delete(h.admissions, p.ID)
		} else {
			h.admissions[p.ID] = a
		}
		h.admissionMu.Unlock()
	}
	if media {
		select {
		case slots <- struct{}{}:
			held = true
		case <-ctx.Done():
			done()
			if errors.Is(context.Cause(ctx), catalog.ErrForbidden) {
				problem(w, 401, "Session expired or revoked before media admission")
			} else {
				problemCode(w, 503, "canceled", "Media request canceled before admission")
			}
			return r, nil, false
		}
	}
	return r.WithContext(ctx), done, true
}

func principalChanged(err error) bool {
	return errors.Is(err, catalog.ErrForbidden) || errors.Is(err, catalog.ErrNotFound)
}
