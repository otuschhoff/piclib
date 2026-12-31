package runtimehost

import (
	"errors"
	"html"
	"log/slog"
	"net/http"
	"strconv"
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
	BackupCatalog           bool   `json:"backupCatalog"`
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
type DriveConfigCommand struct {
	CredentialsJSON string `json:"credentialsJson"`
	ClientID        string `json:"clientId"`
	ClientSecret    string `json:"clientSecret"`
	Confirmed       bool   `json:"confirmed"`
}
type DriveWorkersCommand struct {
	Workers int `json:"workers"`
}
type DriveRateLimitCommand struct {
	BytesPerSec string `json:"bytesPerSec"`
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
				l.driveRequest(&requestResponseWriter{ResponseWriter: w, method: r.Method, path: r.URL.Path}, r, session)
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
		problem(w, 403, "Owner permission required")
	case errors.Is(err, catalog.ErrBusy):
		problemCode(w, 409, "busy", "A Google Drive sync is already running for this folder. Pause it before starting a new sync.")
	case errors.Is(err, drivesync.ErrDisconnected):
		problem(w, 409, "Google Drive is disconnected. Reconnect your Google account first.")
	case errors.Is(err, drivesync.ErrReview), errors.Is(err, catalog.ErrConflict):
		slog.Warn("google drive review required", requestLogAttrs(w, "error", err)...)
		problem(w, 409, "Files changed since the last preview. Run a fresh preview before syncing.")
	case errors.Is(err, drivesync.ErrUnsupported):
		slog.Warn("google drive unsupported request", requestLogAttrs(w, "error", err)...)
		problem(w, 422, "Unsupported folder or transfer size (max 50,000 files, 128 MiB/file, 512 GiB/run).")
	case errors.Is(err, catalog.ErrInvariant):
		if detail, ok := strings.CutPrefix(err.Error(), catalog.ErrInvariant.Error()+": "); ok && detail != "" && !strings.ContainsRune(detail, '\n') {
			slog.Warn("google drive invariant rejected", requestLogAttrs(w, "error", err)...)
			problemCode(w, 400, "invalid_request", detail)
			return
		}
		l.jobProblem(w, err)
	case errors.As(err, &provider):
		switch provider.Kind {
		case driveprovider.Auth:
			problem(w, 401, "Google Drive authorization expired. Please reconnect your Google account.")
		case driveprovider.Quota:
			problem(w, 429, "Google Drive rate limit or quota reached. Wait a moment and retry.")
		case driveprovider.Conflict:
			problem(w, 409, "A file changed on Google Drive. Run a fresh preview before syncing.")
		case driveprovider.NotFound:
			problem(w, 404, "Google Drive folder or file not found (or Piclib cannot access it). Piclib can only access folders it created — create a new Drive folder below and use that folder.")
		case driveprovider.Incomplete, driveprovider.Unsupported, driveprovider.Invalid, driveprovider.Transport, driveprovider.Integrity:
			slog.Warn("google drive provider error", requestLogAttrs(w, "kind", provider.Kind, "status", provider.Status, "operation", provider.Operation, "error", provider.Error())...)
			problem(w, 502, "Could not verify the Google Drive response ("+provider.Error()+"). Check your connection and try again.")
		default:
			slog.Warn("google drive provider error", requestLogAttrs(w, "kind", provider.Kind, "status", provider.Status, "operation", provider.Operation, "error", provider.Error())...)
			problem(w, 502, "Could not verify the Google Drive response ("+provider.Error()+"). Check your connection and try again.")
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
	requireDesktopAdmin := func() bool {
		if l.desktop {
			return true
		}
		problemCode(w, 403, "forbidden", "Only the local desktop admin can set up or change the Google Drive sync backend")
		return false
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
	case r.Method == "POST" && route == "config":
		if !requireDesktopAdmin() {
			return
		}
		var in DriveConfigCommand
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			problem(w, 400, "Explicit desktop admin approval required to save Google Drive credentials")
			return
		}
		if err := service.ConfigureOAuth(ctx, []byte(in.CredentialsJSON), in.ClientID, in.ClientSecret); err != nil {
			l.driveProblem(w, err)
			return
		}
		if err := l.host.EnsureDriveCallback(service.OAuthRedirectURI()); err != nil {
			problem(w, 502, err.Error())
			return
		}
		out, err := service.Status(ctx)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, driveStatusView(out))
	case r.Method == "POST" && route == "config/clear":
		if !requireDesktopAdmin() {
			return
		}
		var in DriveConfirmCommand
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			problem(w, 400, "Explicit desktop admin approval required to remove Google Drive credentials")
			return
		}
		if err := service.ClearOAuth(ctx); err != nil {
			l.driveProblem(w, err)
			return
		}
		_ = l.host.StopDriveCallback()
		out, err := service.Status(ctx)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, driveStatusView(out))
	case r.Method == "POST" && route == "workers":
		if !requireDesktopAdmin() {
			return
		}
		var in DriveWorkersCommand
		if !decode(w, r, &in) {
			return
		}
		out, err := service.SetUploadWorkers(ctx, in.Workers)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, driveStatusView(out))
	case r.Method == "POST" && route == "rate-limit":
		if !requireDesktopAdmin() {
			return
		}
		var in DriveRateLimitCommand
		if !decode(w, r, &in) {
			return
		}
		bps, err := strconv.ParseInt(strings.TrimSpace(in.BytesPerSec), 10, 64)
		if err != nil || bps < 0 {
			problem(w, 400, "Upload rate limit must be a non-negative integer in bytes per second")
			return
		}
		out, err := service.SetUploadRateLimit(ctx, bps)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, driveStatusView(out))
	case r.Method == "POST" && route == "connect":
		if !requireDesktopAdmin() {
			return
		}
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
		if l.desktop {
			_, _ = w.Write([]byte("<!doctype html><title>Drive consent received</title><p>Google Drive consent received. You can close this browser tab and return to the Piclib desktop app to finish connecting.</p>"))
		} else {
			_, _ = w.Write([]byte("<!doctype html><title>Drive consent received</title><p>Return to the original Piclib session and explicitly finish the connection.</p><a href=\"" + html.EscapeString(l.url) + "/\">Return to Piclib</a>"))
		}
	case r.Method == "GET" && route == "connect":
		if !requireDesktopAdmin() {
			return
		}
		receipt, err := service.PendingConnect(ctx, session.token)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, DriveConnectReceiptDTO{Ready: receipt != "", Receipt: receipt})
	case r.Method == "POST" && route == "finish":
		if !requireDesktopAdmin() {
			return
		}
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
		if !requireDesktopAdmin() {
			return
		}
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
		if !requireDesktopAdmin() {
			return
		}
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
		if !requireDesktopAdmin() {
			return
		}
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
		if !requireDesktopAdmin() {
			return
		}
		var in DriveSelectionCommand
		if !decode(w, r, &in) {
			return
		}
		id, err := catalog.ParseID(in.RootID)
		if err != nil {
			problem(w, 400, "Managed root ID required")
			return
		}
		out, err := service.SaveSelection(ctx, drivesync.Selection{ID: in.ID, RootID: id, Subpath: in.Subpath, FolderID: in.FolderID, Privacy: drivesync.Privacy{OriginalMetadataConsent: in.OriginalMetadataConsent, Comments: in.Comments, Albums: in.Albums, Relationships: in.Relationships, People: in.People, Tags: in.Tags, BackupCatalog: in.BackupCatalog}})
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
	case r.Method == "POST" && route == "backup":
		if !requireDesktopAdmin() {
			return
		}
		var in DriveActionCommand
		if !decode(w, r, &in) {
			return
		}
		out, err := service.BackupCatalog(ctx, in.ID)
		if err != nil {
			l.driveProblem(w, err)
			return
		}
		reply(w, 200, driveSelectionView(out))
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
