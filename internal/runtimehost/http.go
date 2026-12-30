package runtimehost

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/otuschhoff/piclib/internal/bootstrap"
	"github.com/otuschhoff/piclib/internal/catalog"
)

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		logResponseWriteError("write API response", err)
	}
}

func logResponseWriteError(message string, err error) {
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		slog.Debug(message, "error", err)
		return
	}
	slog.Error(message, "error", err)
}

func problem(w http.ResponseWriter, status int, message string) {
	codes := map[int]string{400: "invalid_request", 401: "unauthenticated", 403: "forbidden", 404: "not_found", 405: "method_not_allowed", 409: "conflict", 415: "unsupported_media_type", 429: "rate_limited", 431: "headers_too_large", 500: "internal_error", 503: "unavailable"}
	code, ok := codes[status]
	if !ok {
		code = "request_failed"
	}
	problemCode(w, status, code, message)
}

func problemCode(w http.ResponseWriter, status int, code, message string) {
	reply(w, status, APIProblem{message, code, w.Header().Get("X-Piclib-Request-ID")})
}

var auditReference = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "application/json required")
		return false
	}
	limit := int64(4096)
	if r.URL.Path == "/api/v1/migrations/preview" {
		limit = 1 << 20
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/collections/") {
		limit = 1 << 20
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/annotations/") {
		limit = 512 << 10
	}
	if photoDescriptionRoute(r.URL.Path) {
		limit = 512 << 10
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/editions/") {
		limit = 1 << 20
	}
	if r.URL.Path == "/api/v1/albums" {
		limit = 64 << 10
	}
	if r.URL.Path == "/api/v1/account/password" {
		limit = 8192
	}
	if r.URL.Path == "/api/v1/jobs/verify" {
		limit = 64 << 10
	}
	if strings.HasSuffix(r.URL.Path, "/metadata") {
		limit = 32 << 10
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/organization/") {
		limit = 2 << 20
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/imports/") {
		limit = 128 << 10
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/drive/") {
		limit = 2 << 20
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || !utf8.Valid(data) || len(bytes.TrimSpace(data)) == 0 || bytes.TrimSpace(data)[0] != '{' {
		problem(w, http.StatusBadRequest, fmt.Sprintf("request must be a JSON object of at most %d bytes", limit))
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := uniqueKeys(json.NewDecoder(bytes.NewReader(data))); err != nil {
		problem(w, 400, "Duplicate or invalid JSON members")
		return false
	}
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		problem(w, http.StatusBadRequest, "invalid JSON request")
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		problem(w, http.StatusBadRequest, "request must contain one JSON object")
		return false
	}
	if a, ok := catalog.ContextAuthority(r.Context()); ok {
		var references map[string]json.RawMessage
		if err := json.Unmarshal(data, &references); err != nil {
			problem(w, 400, "Invalid audit references")
			return false
		}
		for _, key := range []string{"action", "id", "photoId", "versionId", "rootId", "requestId"} {
			var value string
			if json.Unmarshal(references[key], &value) == nil && auditReference.MatchString(value) {
				a.Action += " " + key + "=" + value
			}
		}
		*r = *r.WithContext(catalog.WithAuthority(r.Context(), a))
	}
	return true
}

type requestResponseWriter struct {
	http.ResponseWriter
	method string
	path   string
}

func (rw *requestResponseWriter) Unwrap() http.ResponseWriter { return rw.ResponseWriter }

func requestLogAttrs(w http.ResponseWriter, extra ...any) []any {
	attrs := make([]any, 0, 6+len(extra))
	if id := w.Header().Get("X-Piclib-Request-ID"); id != "" {
		attrs = append(attrs, "request_id", id)
	}
	for current := w; current != nil; {
		if rw, ok := current.(*requestResponseWriter); ok {
			if rw.method != "" {
				attrs = append(attrs, "method", rw.method)
			}
			if rw.path != "" {
				attrs = append(attrs, "path", rw.path)
			}
			break
		}
		u, ok := current.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			break
		}
		current = u.Unwrap()
	}
	return append(attrs, extra...)
}

func (l *listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w = &requestResponseWriter{ResponseWriter: w, method: r.Method, path: r.URL.Path}
	role := "browser"
	if l.desktop {
		role = "desktop"
	}
	w.Header().Set("X-Piclib-Host", role)
	w.Header().Set("X-Piclib-Request-ID", secret())
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; "+
		"img-src 'self' data: blob: https://tile.openstreetmap.org; object-src 'none'; "+
		"base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	// HSTS cannot represent a redirect from the HTTP port to a different TLS port.
	if strings.HasPrefix(l.url, "https://") && l.origins == nil {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
	if r.URL.Path == "/auth/callback" && l.origins == nil {
		if l.ctx.Err() != nil {
			problem(w, http.StatusServiceUnavailable, "listener stopped")
			return
		}
		l.host.DriveCallback(w, r)
		return
	}
	authority := strings.TrimPrefix(strings.TrimPrefix(l.url, "http://"), "https://")
	requestOrigin := l.url
	if l.origins != nil {
		requestOrigin = l.origins[r.Host]
	}
	if requestOrigin == "" || l.origins == nil && r.Host != authority {
		problem(w, http.StatusForbidden, "invalid Host")
		return
	}
	origin := r.Header.Get("Origin")
	// OAuth redirects from accounts.google.com to /auth/callback are inherently
	// cross-site GET navigations; allow them through to the state-bound callback
	// handler when not redirecting HTTP to HTTPS.
	isDriveCallback := r.Method == http.MethodGet && r.URL.Path == "/auth/callback" && l.origins != nil && l.redirectURL == ""
	if !isDriveCallback && ((origin != "" && origin != requestOrigin) || (r.Method != http.MethodGet && r.Method != http.MethodHead && origin != requestOrigin) || r.Header.Get("Sec-Fetch-Site") == "cross-site") {
		problem(w, http.StatusForbidden, "same-origin requests required")
		return
	}
	if l.ctx.Err() != nil {
		problem(w, http.StatusServiceUnavailable, "listener stopped")
		return
	}
	if l.redirectURL != "" {
		// Never derive a redirect authority from request Host or forwarding headers.
		w.Header().Set("Location", l.redirectURL+r.URL.EscapedPath()+sharingQuery(r.URL.RawQuery))
		w.WriteHeader(http.StatusPermanentRedirect)
		return
	}
	if r.URL.Path == "/auth/callback" && l.origins != nil {
		l.host.DriveCallback(w, r)
		return
	}
	if recoverCookieHeaders(w, r) {
		return
	}
	protected := strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api"
	for _, prefix := range []string{"/media", "/downloads", "/uploads"} {
		protected = protected || r.URL.Path == prefix || strings.HasPrefix(r.URL.Path, prefix+"/")
	}
	if !protected {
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
	if l.connectionEvents(w, r) {
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/enrollment/") {
		l.enrollmentRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/visitor/start" || r.URL.Path == "/api/v1/visitor/status" || r.URL.Path == "/api/v1/visitor/answer" || r.URL.Path == "/api/v1/visitor/cancel" {
		l.visitorPublic(w, r)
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
	if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
		problem(w, 404, "Resource route is unavailable")
		return
	}
	r, release, allowed := l.authorize(w, r, session)
	if !allowed {
		return
	}
	defer release()
	if r.URL.Path == "/api/v1/visitor/requests" || r.URL.Path == "/api/v1/visitor/decision" {
		l.visitorAdmin(w, r, session)
		return
	}
	if r.URL.Path == "/api/v1/desktop/browser/sharing" || r.URL.Path == "/api/v1/desktop/browser/sharing/certificate" {
		l.remoteSharingRequest(w, r, session)
		return
	}
	if l.host.scanner != nil && interactiveThumbnailRequest(r) {
		defer l.host.scanner.BeginForeground()()
	}
	if r.URL.Path == "/api/v1/settings/thumbnails" && r.Method == http.MethodGet {
		l.thumbnailSettingsRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/settings/scanning" {
		if r.Method == http.MethodGet {
			l.scanSettingsRequest(w, r)
			return
		}
	}
	if r.Method == "GET" && r.URL.Path == "/api/v1/library/changes" {
		l.changeHistoryRequest(w, r)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/changes/stack" {
		l.changeStackRequest(w, r)
		return
	}
	if r.Method == http.MethodGet && photoHistoryRoute(r.URL.Path) {
		l.photoHistoryRequest(w, r)
		return
	}
	if r.Method == http.MethodGet && photoDescriptionRoute(r.URL.Path) {
		l.photoDescriptionRequest(w, r)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/v1/tags" || strings.HasPrefix(r.URL.Path, "/api/v1/tags/") || strings.HasPrefix(r.URL.Path, "/api/v1/library/photos/") && strings.HasSuffix(r.URL.Path, "/tags")) {
		l.tagsRequest(w, r)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/statistics" {
		l.statisticsOverview(w, r)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/statistics/records" {
		l.statisticsRecords(w, r)
		return
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/drive/") {
		l.driveRequest(w, r, session)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/v1/access" || r.URL.Path == "/api/v1/desktop/connections") {
		if r.URL.Path == "/api/v1/access" {
			l.accessRequest(w, r)
		} else {
			l.desktopConnections(w, r)
		}
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/v1/users" || r.URL.Path == "/api/v1/users/audit") {
		l.usersRequest(w, r)
		return
	}
	if r.Method == "GET" && l.host.store != nil && strings.HasPrefix(r.URL.Path, "/api/v1/library/photos/") {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/library/photos/"), "/")
		if id, err := catalog.ParseID(parts[0]); err == nil {
			canonical, err := l.host.store.ResolvePhotoID(r.Context(), id)
			if err != nil {
				l.catalogProblem(w, err)
				return
			}
			if canonical != id {
				location := "/api/v1/library/photos/" + string(canonical)
				if len(parts) > 1 {
					location += "/" + strings.Join(parts[1:], "/")
				}
				if r.URL.RawQuery != "" {
					location += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, location, http.StatusTemporaryRedirect)
				return
			}
		}
	}
	if r.Method == "GET" && r.URL.Path == "/api/v1/library/browse" {
		l.browseRequest(w, r)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/v1/library/places" {
		l.placeChoicesRequest(w, r)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/preservation/") {
		l.preservationRequest(w, r)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/v1/archives" || strings.HasPrefix(r.URL.Path, "/api/v1/archives/")) {
		l.archivesRequest(w, r, session)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/v1/collections" || strings.HasPrefix(r.URL.Path, "/api/v1/collections/")) {
		l.collectionsRequest(w, r, session)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/v1/migrations" || strings.HasPrefix(r.URL.Path, "/api/v1/migrations/")) {
		l.migrationsRequest(w, r, session)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/duplicates/") {
		l.duplicatesRequest(w, r)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/v1/operations" || strings.HasPrefix(r.URL.Path, "/api/v1/operations/")) {
		l.operationsRequest(w, r)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/uploads/") {
		l.uploadsRequest(w, r)
		return
	}
	if r.Method == "GET" {
		if strings.HasPrefix(r.URL.Path, "/api/v1/annotations/") {
			l.annotationsRequest(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/editions/") {
			l.editionsRequest(w, r)
			return
		}
		if r.URL.Path == "/api/v1/albums" || strings.HasPrefix(r.URL.Path, "/api/v1/albums/") {
			l.albumsRequest(w, r)
			return
		}
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/library/photos/") && strings.HasSuffix(r.URL.Path, "/metadata") {
		l.metadataRequest(w, r)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/library/files/") && strings.HasSuffix(r.URL.Path, "/rotation") {
		l.rotationRequest(w, r)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/ai/") {
		l.aiRequest(w, r)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/people/") {
		l.peopleRequest(w, r)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/maps/") {
		l.mapsRequest(w, r)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/library/photos/") && strings.HasSuffix(r.URL.Path, "/pairs") {
		l.pairingRequest(w, r)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/v1/desktop/import-intent" {
		l.importIntentRequest(w, r)
		return
	}
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/media/files/") && (strings.HasSuffix(r.URL.Path, "/original") || strings.HasSuffix(r.URL.Path, "/preview")) {
		l.mediaRequest(w, r, session)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/capabilities" {
		l.capabilities(w, r)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/api/v1/roots" || r.URL.Path == "/api/v1/jobs" || strings.HasPrefix(r.URL.Path, "/api/v1/jobs/")) {
		l.jobsRequest(w, r)
		return
	}
	if r.Method == "GET" && (strings.HasPrefix(r.URL.Path, "/api/v1/scans") || strings.HasPrefix(r.URL.Path, "/api/v1/media/files/") || strings.HasSuffix(r.URL.Path, "/files")) {
		l.scansRequest(w, r)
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
			reply(w, http.StatusOK, Session{Role: role, CSRF: session.csrf, Smoke: l.desktop && l.host.smoke, ExpiresAt: strconv.FormatInt(session.expires.Unix(), 10)})
		case "/api/v1/state":
			reply(w, http.StatusOK, l.host.State(l.desktop))
		case "/api/v1/events":
			l.events(w, r, session)
		case "/api/v1/desktop/sidebar-appearance":
			l.sidebarAppearanceRequest(w, r)
		default:
			if r.URL.Path == "/api/v1/library" || strings.HasPrefix(r.URL.Path, "/api/v1/library/") {
				l.catalogRequest(w, r)
				return
			}
			problem(w, 404, "API route not found")
		}
		return
	}
	if r.Method != http.MethodPost && !(r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/archives/")) {
		problem(w, http.StatusMethodNotAllowed, "GET or POST required")
		return
	}
	if !session.bearer && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Piclib-CSRF")), []byte(session.csrf)) != 1 {
		problem(w, http.StatusForbidden, "invalid CSRF token")
		return
	}
	if r.URL.Path == "/api/v1/desktop/sidebar-appearance" {
		l.sidebarAppearanceRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/settings/thumbnails" {
		l.thumbnailSettingsRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/settings/scanning" {
		l.scanSettingsRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/library/changes" {
		l.changeHistoryRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/library/changes/stack" {
		l.changeStackRequest(w, r)
		return
	}
	if photoHistoryRoute(r.URL.Path) {
		l.photoHistoryRequest(w, r)
		return
	}
	if photoDescriptionRoute(r.URL.Path) {
		l.photoDescriptionRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/tags" || strings.HasPrefix(r.URL.Path, "/api/v1/tags/") {
		l.tagsRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/statistics/rebuild" {
		l.rebuildStatistics(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/drive/") {
		l.driveRequest(w, r, session)
		return
	}
	if r.URL.Path == "/api/v1/archives" || strings.HasPrefix(r.URL.Path, "/api/v1/archives/") {
		l.archivesRequest(w, r, session)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/access/") {
		l.accessRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/desktop/connections/decide" {
		l.desktopConnections(w, r)
		return
	}
	if r.URL.Path == "/api/v1/users" {
		l.usersRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/preservation/") {
		l.preservationRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/sync/") {
		l.metadataSyncRequest(w, r, session)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/library/files/") && strings.HasSuffix(r.URL.Path, "/rotation") {
		l.rotationRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/uploads" || strings.HasPrefix(r.URL.Path, "/api/v1/uploads/") {
		l.uploadsRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/imports/") {
		l.importsRequest(w, r, session)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/collections/") {
		l.collectionsRequest(w, r, session)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/migrations/") {
		l.migrationsRequest(w, r, session)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/duplicates/") {
		l.duplicatesRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/ai/") {
		l.aiRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/people/") {
		l.peopleRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/maps/") {
		l.mapsRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/operations/") {
		l.operationsRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/annotations/") {
		l.annotationsRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/editions/") {
		l.editionsRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/albums" || strings.HasPrefix(r.URL.Path, "/api/v1/albums/") {
		l.albumsRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/desktop/import-intent/choose" {
		l.chooseImportIntent(w, r)
		return
	}
	if r.URL.Path == "/api/v1/desktop/roots/choose" {
		l.chooseFolder(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/library/photos/") && strings.HasSuffix(r.URL.Path, "/metadata") {
		l.metadataRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/organization/") {
		l.organizationRequest(w, r, session)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/library/pairs") {
		l.pairingRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/account/") {
		l.accountRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/scans") {
		l.scansRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/jobs/") || strings.HasPrefix(r.URL.Path, "/api/v1/roots/") || strings.HasPrefix(r.URL.Path, "/api/v1/desktop/roots/") {
		l.jobsRequest(w, r)
		return
	}
	if r.URL.Path == "/api/v1/desktop/library-check-failure" {
		if !l.desktop || !l.host.smoke || l.host.scanner == nil {
			problem(w, 404, "Production library check unavailable")
			return
		}
		var input struct {
			Error string `json:"error"`
		}
		if !decode(w, r, &input) {
			return
		}
		if input.Error == "" {
			problem(w, 400, "Check error required")
			return
		}
		l.host.mu.Lock()
		action := l.host.actions.LibraryFailure
		l.host.mu.Unlock()
		if action == nil {
			problem(w, 409, "Library check callback unavailable")
			return
		}
		reply(w, 200, l.host.State(true))
		go action(input.Error)
		return
	}
	if r.URL.Path == "/api/v1/session/logout" {
		if !decode(w, r, &struct{}{}) {
			return
		}
		l.logout(w, r, session)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/library/") {
		l.catalogRequest(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/prototype/") {
		l.prototypeRequest(w, r, session)
		return
	}
	if r.URL.Path == "/api/v1/desktop/browser/configure" {
		var input struct {
			Listen        string `json:"listen"`
			PublicURL     string `json:"publicURL"`
			TLSCert       string `json:"tlsCert"`
			TLSKey        string `json:"tlsKey"`
			ConfirmRemote bool   `json:"confirmRemote"`
		}
		if !decode(w, r, &input) {
			return
		}
		if err := l.host.ConfigureServer(input.Listen, bootstrap.ServerConfig{PublicURL: input.PublicURL, TLSCert: input.TLSCert, TLSKey: input.TLSKey}, input.ConfirmRemote); err != nil {
			problem(w, 409, err.Error())
			return
		}
		reply(w, 200, l.host.State(true))
		return
	}
	if r.URL.Path == "/api/v1/desktop/browser/start" {
		var input struct {
			Listen        string `json:"listen"`
			ConfirmRemote bool   `json:"confirmRemote"`
		}
		if !decode(w, r, &input) {
			return
		}
		if err := l.host.StartBrowserConfirmed(input.Listen, input.ConfirmRemote); err != nil {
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
		if h.smoke && h.scanner != nil {
			slog.Info("production library checkpoint", "step", h.checks)
		}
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
	if errors.Is(context.Cause(r.Context()), catalog.ErrForbidden) {
		problem(w, 401, "Session revoked; sign in again")
		return ownerSession{}, false
	}
	if r.Header.Get("Authorization") != "" {
		return l.bearerSession(w, r)
	}
	message := "session expired or invalid; sign in again"
	if l.desktop {
		message = "desktop session unavailable or expired; quit and reopen Piclib"
	}
	cookie, err := l.cookies.Get(r, l.cookie)
	if err != nil {
		problem(w, http.StatusUnauthorized, message)
		return ownerSession{}, false
	}
	token, _ := cookie.Values["id"].(string)
	if !l.desktop && l.host.store != nil {
		s, err := l.deviceSession(r.Context(), token)
		if err != nil {
			if principalChanged(err) || errors.Is(context.Cause(r.Context()), catalog.ErrForbidden) {
				l.mu.Lock()
				l.revokeLocked(token)
				l.mu.Unlock()
				problem(w, 401, message)
			} else {
				l.catalogProblem(w, err)
			}
			return ownerSession{}, false
		}
		if err := l.host.store.TouchRemoteSession(r.Context(), s.deviceID, l.host.now().Unix()); err != nil {
			if errors.Is(err, catalog.ErrBusy) && r.Context().Err() == nil {
				slog.Debug("device activity timestamp deferred; session already validated", "request_id", w.Header().Get("X-Piclib-Request-ID"))
			} else {
				if principalChanged(err) || errors.Is(context.Cause(r.Context()), catalog.ErrForbidden) {
					problem(w, 401, "Session revoked; sign in again")
					return ownerSession{}, false
				}
				l.catalogProblem(w, err)
				return ownerSession{}, false
			}
		}
		return s, true
	}
	l.mu.Lock()
	session, ok := l.sessions[token]
	now := l.host.now()
	if ok && !now.Before(session.expires) {
		l.revokeLocked(token)
		ok = false
	} else if ok && l.desktop && session.expires.Sub(now) < 15*24*time.Hour {
		// Slide live desktop sessions forward so long-running native windows never
		// lock the local owner out overnight, while still honoring explicit expiry.
		session.expires = now.Add(30 * 24 * time.Hour)
		l.sessions[token] = session
	}
	l.mu.Unlock()
	if ok && l.host.store != nil {
		p, err := l.host.store.Principal(r.Context(), session.principal.ID)
		if err != nil && !principalChanged(err) {
			l.catalogProblem(w, err)
			return ownerSession{}, false
		}
		if err != nil || p.Disabled || p.Revision != session.principal.Revision && !l.desktop {
			l.mu.Lock()
			l.revokeLocked(token)
			l.mu.Unlock()
			ok = false
		} else if l.desktop && p.Revision != session.principal.Revision {
			session.principal = p
			l.mu.Lock()
			if _, exists := l.sessions[token]; exists {
				l.sessions[token] = session
			}
			l.mu.Unlock()
		}
	}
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
		Code     string `json:"code"`
		Password string `json:"password"`
		Username string `json:"username"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.Code != "" && input.Password != "" {
		problem(w, 400, "Choose pairing or password, not both")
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
	defer l.host.authMu.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if !l.allowAttempt(w) {
		return
	}
	if !l.desktop && input.Password != "" {
		if len(input.Password) > 1024 || l.host.store == nil {
			problem(w, 401, "Invalid credentials")
			return
		}
		if input.Username == "" {
			input.Username = "owner"
		}
		owner, err := l.host.store.PrincipalByName(r.Context(), input.Username)
		missing := errors.Is(err, catalog.ErrNotFound)
		if err != nil && !missing {
			l.catalogProblem(w, err)
			return
		}
		if missing {
			owner.Hash = "$argon2id$v=19$m=65536,t=3,p=2$cGljbGliLWR1bW15LXNhbA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		}
		if owner.Hash == "" {
			problem(w, 401, "Invalid credentials")
			return
		}
		match, err := checkPassword(input.Password, owner.Hash)
		if err != nil {
			slog.Error("verify owner hash", "error", err)
			problem(w, 500, "Stored credential is invalid")
			return
		}
		if !match || missing || owner.Disabled {
			problem(w, 401, "Invalid credentials")
			return
		}
		l.issue(w, r, owner)
		return
	}
	if l.remote {
		problem(w, 401, "Password authentication required")
		return
	}
	if l.code == "" || (l.desktop && now.After(l.codeExpires)) || subtle.ConstantTimeCompare([]byte(input.Code), []byte(l.code)) != 1 || l.ctx.Err() != nil {
		problem(w, http.StatusUnauthorized, "invalid or expired one-time access code")
		return
	}
	for token, session := range l.sessions {
		if now.After(session.expires) {
			l.revokeLocked(token)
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
	l.issue(w, r)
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
	defer func() {
		if err := controller.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
			slog.Debug("set event closing deadline", "error", err)
		}
	}()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	expiry := time.NewTimer(session.expires.Sub(h.now()))
	defer expiry.Stop()
	sendState := true
	for {
		if !l.active(session) || l.ctx.Err() != nil || r.Context().Err() != nil {
			return
		}
		if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			slog.Error("set event write deadline", "error", err)
			return
		}
		frame := ": heartbeat\n\n"
		if sendState {
			h.mu.Lock()
			snapshot := struct {
				State
				CatalogRevision int64 `json:"catalogRevision"`
				JobRevision     int64 `json:"jobRevision"`
			}{h.stateLocked(l.desktop), h.catalogRevision, h.jobRevision}
			h.mu.Unlock()
			state, err := json.Marshal(snapshot)
			if err != nil {
				slog.Error("encode event snapshot", "error", err)
				return
			}
			frame = fmt.Sprintf("event: state\ndata: %s\n\n", state)
		}
		if _, err := fmt.Fprint(w, frame); err != nil {
			slog.Debug("event client disconnected", "error", err)
			return
		}
		if err := controller.Flush(); err != nil {
			slog.Debug("flush event client", "error", err)
			return
		}
		select {
		case <-notify:
			sendState = true
		case <-ticker.C:
			sendState = false
		case <-l.ctx.Done():
			return
		case <-r.Context().Done():
			return
		case <-session.revoked:
			return
		case <-expiry.C:
			return
		}
	}
}

func uniqueKeys(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	keys := make(map[string]bool)
	for decoder.More() {
		if delim == '{' {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok {
				return fmt.Errorf("invalid member")
			}
			name = strings.ToLower(name)
			if keys[name] {
				return fmt.Errorf("duplicate member")
			}
			keys[name] = true
		}
		if err := uniqueKeys(decoder); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}
