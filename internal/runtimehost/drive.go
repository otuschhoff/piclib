package runtimehost

import (
	"errors"
	"html"
	"net/http"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/drivesync"
)

type DriveSelectionCommand struct {
	ID                      string `json:"id"`
	RootID                  string `json:"rootId"`
	Subpath                 string `json:"subpath"`
	FolderID                string `json:"folderId"`
	OriginalMetadataConsent bool   `json:"originalMetadataConsent"`
	Comments                bool   `json:"comments"`
	Albums                  bool   `json:"albums"`
	Relationships           bool   `json:"relationships"`
	People                  bool   `json:"people"`
	Tags                    bool   `json:"tags"`
}
type DrivePreviewCommand struct {
	SelectionID string `json:"selectionId"`
}
type DriveApplyCommand struct {
	ID             string             `json:"id"`
	Snapshot       string             `json:"snapshot"`
	Confirmed      bool               `json:"confirmed"`
	ApproveDeletes bool               `json:"approveDeletes"`
	ApproveRenames bool               `json:"approveRenames"`
	Decisions      []DriveDecisionDTO `json:"decisions"`
}
type DriveActionCommand struct {
	ID string `json:"id"`
}
type DriveConfirmCommand struct {
	Confirmed bool `json:"confirmed"`
}
type DriveConnectDTO struct {
	URL string `json:"url"`
}
type DriveConnectReceiptDTO struct {
	Ready   bool   `json:"ready"`
	Receipt string `json:"receipt"`
}
type DriveFinishCommand struct {
	Confirmed bool   `json:"confirmed"`
	Receipt   string `json:"receipt"`
}
type DriveFolderCommand struct {
	Name      string `json:"name"`
	Confirmed bool   `json:"confirmed"`
}
type DriveFolderDTO struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account string `json:"account"`
}
type DriveSelectionStateCommand struct {
	ID        string `json:"id"`
	Enabled   bool   `json:"enabled"`
	Confirmed bool   `json:"confirmed"`
}

func (h *Host) SetDrive(service *drivesync.Service) {
	h.driveMu.Lock()
	defer h.driveMu.Unlock()
	h.drive = service
}

func (h *Host) driveService() *drivesync.Service {
	h.driveMu.Lock()
	defer h.driveMu.Unlock()
	return h.drive
}

// DriveCallback can serve a dedicated trusted loopback callback socket without
// creating a second session store or exposing the application's desktop token.
func (h *Host) DriveCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" || r.URL.Path != "/auth/callback" || len(r.URL.Query()["state"]) != 1 {
		problem(w, 400, "Invalid Drive callback")
		return
	}
	service := h.driveService()
	if service == nil {
		problem(w, 503, "Drive is not configured")
		return
	}
	if !service.AcceptsCallbackHost(r.Host) {
		problem(w, 400, "Registered Drive callback Host required")
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		problem(w, 410, "Piclib host closed")
		return
	}
	listeners := []*listener{h.desktop, h.browser, h.browserHTTP}
	h.mu.Unlock()
	for _, l := range listeners {
		if l == nil {
			continue
		}
		l.mu.Lock()
		candidates := make([]ownerSession, 0, len(l.sessions))
		for _, session := range l.sessions {
			candidates = append(candidates, session)
		}
		l.mu.Unlock()
		for _, session := range candidates {
			h.mu.Lock()
			current := !h.closed && (h.desktop == l || h.browser == l || h.browserHTTP == l)
			h.mu.Unlock()
			if current && service.MatchesCallback(r.URL.Query().Get("state"), session.token, session.principal) && l.active(session) {
				l.driveRequest(w, r, session)
				return
			}
		}
	}
	problem(w, 403, "Original active owner session required for Drive callback")
}

func (l *listener) driveProblem(w http.ResponseWriter, err error) {
	var provider *driveprovider.Error
	switch {
	case errors.Is(err, catalog.ErrForbidden):
		problem(w, 403, "Current owner authority required")
	case errors.Is(err, drivesync.ErrDisconnected):
		problem(w, 409, "Drive disconnected; reconnect and reconfirm folder selections")
	case errors.Is(err, drivesync.ErrReview), errors.Is(err, catalog.ErrConflict):
		problem(w, 409, "Drive state changed or needs explicit review; prepare a new plan")
	case errors.Is(err, drivesync.ErrUnsupported):
		problem(w, 422, "Unsupported Drive folder, content or bounded transfer budget")
	case errors.As(err, &provider):
		switch provider.Kind {
		case driveprovider.Auth:
			problem(w, 401, "Drive authorization expired; reconnect")
		case driveprovider.Quota:
			problem(w, 429, "Drive quota unavailable; retry after backoff")
		case driveprovider.Conflict:
			problem(w, 409, "Drive revision changed; prepare a new plan")
		case driveprovider.NotFound:
			problem(w, 404, "Drive object unavailable; absence is not deletion permission")
		case driveprovider.Incomplete, driveprovider.Unsupported, driveprovider.Invalid, driveprovider.Transport, driveprovider.Integrity:
			problem(w, 502, "Drive request could not be verified; no complete baseline advanced")
		default:
			problem(w, 502, "Drive request could not be verified; no complete baseline advanced")
		}
	default:
		l.jobProblem(w, err)
	}
}

func (l *listener) driveRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	service := l.host.driveService()
	route := strings.TrimPrefix(r.URL.Path, "/api/v1/drive/")
	if r.URL.Path == "/auth/callback" {
		route = "callback"
	}
	if route == "callback" && r.Method == "GET" && service != nil && len(r.URL.Query()["state"]) == 1 {
		// OAuth is a cross-site navigation, so the strict session cookie is
		// normally absent. Only the exact state-bound original session may
		// finish the flow; an unrelated logged-in owner cannot adopt it.
		l.mu.Lock()
		candidates := make([]ownerSession, 0, len(l.sessions))
		for _, candidate := range l.sessions {
			candidates = append(candidates, candidate)
		}
		l.mu.Unlock()
		session = ownerSession{}
		for _, candidate := range candidates {
			if service.MatchesCallback(r.URL.Query().Get("state"), candidate.token, candidate.principal) && l.active(candidate) {
				session = candidate
				break
			}
		}
	}
	if !session.principal.Allows(catalog.AdminLibrary) || !l.active(session) {
		problem(w, 403, "Current owner session required")
		return
	}
	ctx := catalog.WithAuthority(r.Context(), catalog.Authority{Principal: session.principal, Capability: catalog.AdminLibrary, Action: r.Method + " Drive synchronization"})
	r = r.WithContext(ctx)
	if route != "callback" && r.URL.RawQuery != "" {
		problem(w, 400, "Drive query parameters unsupported")
		return
	}
	if service == nil {
		if r.Method == "GET" && route == "status" {
			reply(w, 200, driveStatusView(drivesync.Status{Selections: []drivesync.Selection{}, Plans: []drivesync.Plan{}, Limits: drivesync.Limits{Files: drivesync.MaxFiles, FileBytes: drivesync.MaxFileBytes, RunBytes: drivesync.MaxRunBytes}, Warnings: []string{"Drive requires trusted local OAuth configuration and protected external credential storage."}}))
			return
		}
		problem(w, 503, "Drive synchronization is not configured")
		return
	}
	switch {
	case r.Method == "GET" && route == "status":
		out, err := service.Status(ctx)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, driveStatusView(out))
	case r.Method == "GET" && route == "history":
		out, err := service.History(ctx)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, drivePlansView(out))
	case r.Method == "POST" && route == "connect":
		var in DriveConfirmCommand
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			problem(w, 400, "Explicit owner Drive connection approval required")
			return
		}
		link, err := service.BeginConnect(ctx, session.token)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		if l.desktop {
			l.host.mu.Lock()
			open := l.host.actions.OpenOAuthURL
			l.host.mu.Unlock()
			if open == nil {
				problem(w, 503, "System browser OAuth action unavailable")
				return
			}
			if err := open(link); err != nil {
				problem(w, 502, "System browser could not open Drive consent")
				return
			}
		}
		reply(w, 200, DriveConnectDTO{URL: link})
	case r.Method == "GET" && route == "callback":
		_, err := service.ReceiveCallback(ctx, session.token, r.URL.Query())
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		_, _ = w.Write([]byte("<!doctype html><title>Drive consent received</title><p>Return to the original Piclib session and explicitly finish the connection.</p><a href=\"" + html.EscapeString(l.url) + "/\">Return to Piclib</a>"))
	case r.Method == "GET" && route == "connect":
		receipt, err := service.PendingConnect(ctx, session.token)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, DriveConnectReceiptDTO{Ready: receipt != "", Receipt: receipt})
	case r.Method == "POST" && route == "finish":
		var in DriveFinishCommand
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			problem(w, 400, "Explicit owner connection finish approval required")
			return
		}
		if err := service.FinishConnect(ctx, session.token, in.Receipt); err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, OK{true})
	case r.Method == "POST" && route == "folder":
		var in DriveFolderCommand
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			problem(w, 400, "Explicit owner folder creation approval required")
			return
		}
		out, err := service.CreateFolder(ctx, in.Name)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, DriveFolderDTO{ID: out.ID, Name: out.Name, Account: out.Account})
	case r.Method == "POST" && route == "disconnect":
		var in DriveConfirmCommand
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			problem(w, 400, "Explicit owner disconnect approval required")
			return
		}
		if err := service.Disconnect(ctx); err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, OK{true})
	case r.Method == "GET" && route == "selections":
		out, err := service.Status(ctx)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, driveSelectionsView(out.Selections))
	case r.Method == "POST" && route == "selection/state":
		var in DriveSelectionStateCommand
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			problem(w, 400, "Explicit owner selection-state approval required")
			return
		}
		out, err := service.SetSelectionState(ctx, in.ID, in.Enabled)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, driveSelectionView(out))
	case r.Method == "POST" && (route == "selection" || route == "selections"):
		var in DriveSelectionCommand
		if !decode(w, r, &in) {
			return
		}
		id, err := catalog.ParseID(in.RootID)
		if err != nil {
			problem(w, 400, "Managed root ID required")
			return
		}
		out, err := service.SaveSelection(ctx, drivesync.Selection{ID: in.ID, RootID: id, Subpath: in.Subpath, FolderID: in.FolderID, Privacy: drivesync.Privacy{OriginalMetadataConsent: in.OriginalMetadataConsent, Comments: in.Comments, Albums: in.Albums, Relationships: in.Relationships, People: in.People, Tags: in.Tags}})
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, driveSelectionView(out))
	case r.Method == "POST" && route == "preview":
		var in DrivePreviewCommand
		if !decode(w, r, &in) {
			return
		}
		out, err := service.Preview(ctx, in.SelectionID)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, drivePlanView(out))
	case r.Method == "POST" && route == "apply":
		var in DriveApplyCommand
		if !decode(w, r, &in) {
			return
		}
		command := drivesync.ApplyRequest{ID: in.ID, Snapshot: in.Snapshot, Confirmed: in.Confirmed, ApproveDeletes: in.ApproveDeletes, ApproveRenames: in.ApproveRenames, Decisions: []drivesync.Decision{}}
		for _, d := range in.Decisions {
			command.Decisions = append(command.Decisions, drivesync.Decision{Key: d.Key, Choice: d.Choice})
		}
		out, err := service.Apply(ctx, command)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		if l.host.jobs != nil {
			l.host.jobs.Notify()
		}
		reply(w, 200, drivePlanView(out))
	case r.Method == "POST" && (route == "pause" || route == "retry"):
		var in DriveActionCommand
		if !decode(w, r, &in) {
			return
		}
		var out drivesync.Plan
		var err error
		if route == "pause" {
			out, err = service.Pause(ctx, in.ID)
		} else {
			out, err = service.Retry(ctx, in.ID)
		}
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		if l.host.jobs != nil {
			l.host.jobs.Notify()
		}
		reply(w, 200, drivePlanView(out))
	default:
		problem(w, 404, "Drive route not found")
	}
}
