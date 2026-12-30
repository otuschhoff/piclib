package runtimehost

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type APIProblem struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	RequestID string `json:"requestId"`
}
type Capabilities struct {
	AccessRole            string `json:"accessRole"`
	PrincipalID           string `json:"principalId"`
	Username              string `json:"username"`
	CanEdit               bool   `json:"canEdit"`
	CanManageUsers        bool   `json:"canManageUsers"`
	JobsAvailable         bool   `json:"jobsAvailable"`
	CanAuthorizeRoots     bool   `json:"canAuthorizeRoots"`
	CanVerifyFiles        bool   `json:"canVerifyFiles"`
	APIVersion            string `json:"apiVersion"`
	Role                  string `json:"role"`
	CatalogAvailable      bool   `json:"catalogAvailable"`
	OwnerConfigured       bool   `json:"ownerConfigured"`
	CanSetupOwner         bool   `json:"canSetupOwner"`
	CanResetOwnerPassword bool   `json:"canResetOwnerPassword"`
	CanControlServer      bool   `json:"canControlServer"`
	CanChooseFiles        bool   `json:"canChooseFiles"`
	CanScan               bool   `json:"canScan"`
	CanImport             bool   `json:"canImport"`
	CanReadMedia          bool   `json:"canReadMedia"`
	SecureTransport       bool   `json:"secureTransport"`
	PublicURL             string `json:"publicURL"`
	TLSConfigured         bool   `json:"tlsConfigured"`
	ReverseProxy          bool   `json:"reverseProxy"`
}
type LibraryInfo struct {
	ID              string `json:"id"`
	SchemaVersion   int64  `json:"schemaVersion"`
	Timezone        string `json:"timezone"`
	Revision        string `json:"revision"`
	PrivacyRevision string `json:"privacyRevision"`
}
type PhotoSummary struct {
	ID               string  `json:"id"`
	Description      string  `json:"description"`
	PreferredVersion *string `json:"preferredVersion"`
	Revision         string  `json:"revision"`
	Private          bool    `json:"private"`
}
type PhotoPage struct {
	Photos     []PhotoSummary `json:"photos"`
	Revision   string         `json:"revision"`
	NextCursor string         `json:"nextCursor"`
}
type TimezoneCommand struct {
	ExpectedRevision string `json:"expectedRevision"`
	Zone             string `json:"zone"`
}
type PasswordSetup struct {
	Password string `json:"password"`
}
type PasswordChange struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}
type OK struct {
	OK bool `json:"ok"`
}

func (h *Host) SetCatalog(store *catalog.Store) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.catalogCancel != nil {
		h.catalogCancel()
		h.catalogCancel = nil
	}
	h.store = store
	if store == nil || h.closed {
		return
	}
	changes, unsubscribe := store.SubscribeChanges(catalog.ChangeCatalog)
	stop, done := make(chan struct{}), make(chan struct{})
	h.catalogCancel = func() { unsubscribe(); close(stop) }
	h.catalogDone = done
	go func() {
		defer close(done)
		const minInterval = 250 * time.Millisecond
		var last time.Time
		var timer *time.Timer
		var pending <-chan time.Time
		defer func() {
			if timer != nil {
				timer.Stop()
			}
		}()
		for {
			select {
			case _, ok := <-changes:
				if !ok {
					return
				}
				if last.IsZero() || time.Since(last) >= minInterval {
					if timer != nil {
						timer.Stop()
						timer = nil
						pending = nil
					}
					last = time.Now()
					h.Invalidate()
				} else if pending == nil {
					timer = time.NewTimer(minInterval - time.Since(last))
					pending = timer.C
				}
			case <-pending:
				timer = nil
				pending = nil
				last = time.Now()
				h.Invalidate()
			case <-stop:
				return
			}
		}
	}()
}

func (l *listener) capabilities(w http.ResponseWriter, r *http.Request) {
	configured := false
	if l.host.store != nil {
		owner, err := l.host.store.Owner(r.Context())
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
		configured = owner.Hash != ""
	}
	l.host.mu.Lock()
	prototype := l.host.prototype != nil
	l.host.mu.Unlock()
	config := l.host.ServerConfig()
	role := "browser"
	if l.desktop {
		role = "desktop"
	}
	principal := catalog.Principal{Role: "owner", Username: "owner"}
	if a, ok := catalog.ContextAuthority(r.Context()); ok {
		principal = a.Principal
	}
	canEdit, owner := principal.Allows(catalog.EditLibrary), principal.Allows(catalog.AdminLibrary)
	reply(w, 200, Capabilities{
		AccessRole: principal.Role, PrincipalID: string(principal.ID), Username: principal.FriendlyName(), CanEdit: canEdit, CanManageUsers: owner && l.host.store != nil,
		JobsAvailable: l.host.jobs != nil, CanAuthorizeRoots: owner && l.desktop && l.host.jobs != nil, CanVerifyFiles: canEdit && l.host.jobs != nil,
		APIVersion: "v1", Role: role, CatalogAvailable: l.host.store != nil, OwnerConfigured: configured,
		CanSetupOwner: owner && l.host.store != nil && !configured && !l.remote, CanResetOwnerPassword: owner && l.desktop,
		CanControlServer: l.desktop, CanChooseFiles: l.desktop && (prototype || l.host.scanner != nil),
		SecureTransport: strings.HasPrefix(l.url, "https://"),
		PublicURL:       config.PublicURL, TLSConfigured: config.TLSCert != "",
		ReverseProxy: config.PublicURL != "" && config.TLSCert == "",
		CanScan:      canEdit && l.host.scanner != nil, CanReadMedia: l.host.scanner != nil,
		CanImport: canEdit && l.host.operations != nil && l.host.scanner != nil && l.host.jobs != nil,
	})
}

func (l *listener) catalogProblem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, catalog.ErrForbidden):
		problemCode(w, 403, "forbidden", "Principal changed or does not permit this action; sign in again")
	case errors.Is(err, catalog.ErrConflict):
		msg := "Record changed; refresh before retrying"
		if detail, ok := strings.CutPrefix(err.Error(), catalog.ErrConflict.Error()+": "); ok && detail != "" {
			msg = detail
		}
		problemCode(w, 409, "revision_conflict", msg)
	case errors.Is(err, catalog.ErrStaleCursor):
		problemCode(w, 409, "stale_cursor", "Catalog changed; restart pagination")
	case errors.Is(err, catalog.ErrNotFound):
		problemCode(w, 404, "not_found", "Record not found")
	case errors.Is(err, catalog.ErrBusy):
		msg := "Catalog busy; retry later"
		if detail, ok := strings.CutPrefix(err.Error(), catalog.ErrBusy.Error()+": "); ok && detail != "" {
			msg = detail
		}
		problemCode(w, 503, "busy", msg)
	case errors.Is(err, context.Canceled):
		slog.Debug("catalog API request canceled", requestLogAttrs(w)...)
		problemCode(w, 503, "canceled", "Request canceled; refresh after reconnecting")
	case errors.Is(err, context.DeadlineExceeded):
		slog.Warn("catalog API deadline exceeded", requestLogAttrs(w)...)
		problemCode(w, 503, "busy", "Catalog operation timed out; refresh before retrying")
	default:
		slog.Error("catalog API failed", requestLogAttrs(w, "error", err)...)
		problemCode(w, 500, "internal_error", "Catalog operation failed; see application log")
	}
}

type cursor struct {
	Version  int        `json:"v"`
	Library  string     `json:"library"`
	Revision int64      `json:"revision"`
	After    catalog.ID `json:"after"`
	Expires  int64      `json:"expires"`
}

func (h *Host) signCursor(c cursor) (string, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, h.cursorKey)
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(data) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
func (h *Host) parseCursor(token string) (cursor, error) {
	if len(token) > 1024 {
		return cursor{}, fmt.Errorf("cursor too long")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return cursor{}, fmt.Errorf("malformed cursor")
	}
	data, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return cursor{}, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return cursor{}, err
	}
	mac := hmac.New(sha256.New, h.cursorKey)
	mac.Write(data)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return cursor{}, fmt.Errorf("invalid cursor signature")
	}
	var c cursor
	if err := json.Unmarshal(data, &c); err != nil {
		return cursor{}, err
	}
	if c.Version != 1 || c.Library == "" || c.Revision <= 0 || c.Expires <= time.Now().Unix() {
		return cursor{}, fmt.Errorf("expired or invalid cursor")
	}
	if _, err := c.After.Int64(); err != nil {
		return cursor{}, err
	}
	return c, nil
}
func summary(photo catalog.Photo) PhotoSummary {
	var preferred *string
	if photo.PreferredVersion != nil {
		s := string(*photo.PreferredVersion)
		preferred = &s
	}
	return PhotoSummary{string(photo.ID), photo.Description, preferred, strconv.FormatInt(photo.Revision, 10), photo.Private}
}
func libraryInfo(info catalog.Info) LibraryInfo {
	return LibraryInfo{info.UUID, int64(info.SchemaVersion), info.Timezone, strconv.FormatInt(info.Revision, 10), strconv.FormatInt(info.PrivacyRevision, 10)}
}

func (l *listener) catalogRequest(w http.ResponseWriter, r *http.Request) {
	store := l.host.store
	if store == nil {
		problemCode(w, 503, "unavailable", "Production catalog is unavailable")
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/v1/library/photos/privacy" {
		l.photoPrivacyRequest(w, r)
		return
	}
	if r.Method == "GET" {
		switch {
		case r.URL.Path == "/api/v1/library":
			info, err := store.Info(r.Context())
			if err != nil {
				l.catalogProblem(w, err)
				return
			}
			reply(w, 200, libraryInfo(info))
		case r.URL.Path == "/api/v1/library/photos":
			query, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil {
				problem(w, 400, "Malformed query parameters")
				return
			}
			for key, values := range query {
				if (key != "cursor" && key != "limit") || len(values) != 1 {
					problem(w, 400, "Unsupported or repeated query parameter")
					return
				}
			}
			limit := 60
			if query.Has("limit") {
				var err error
				limit, err = strconv.Atoi(query.Get("limit"))
				if err != nil || limit < 1 || limit > 200 {
					problem(w, 400, "limit must be 1-200")
					return
				}
			}
			var c cursor
			if query.Get("cursor") != "" {
				var err error
				c, err = l.host.parseCursor(query.Get("cursor"))
				if err != nil {
					problemCode(w, 400, "invalid_cursor", "Invalid or expired cursor")
					return
				}
			}
			page, err := store.ListPhotos(r.Context(), c.After, limit, c.Revision)
			if err != nil {
				l.catalogProblem(w, err)
				return
			}
			if c.Library != "" && c.Library != page.Library {
				problemCode(w, 400, "invalid_cursor", "Cursor belongs to another library")
				return
			}
			result := PhotoPage{Photos: make([]PhotoSummary, 0, len(page.Photos)), Revision: strconv.FormatInt(page.Revision, 10)}
			for _, photo := range page.Photos {
				result.Photos = append(result.Photos, summary(photo))
			}
			if page.More {
				result.NextCursor, err = l.host.signCursor(cursor{1, page.Library, page.Revision, page.Photos[len(page.Photos)-1].ID, time.Now().Add(10 * time.Minute).Unix()})
				if err != nil {
					l.catalogProblem(w, err)
					return
				}
			}
			reply(w, 200, result)
		case strings.HasPrefix(r.URL.Path, "/api/v1/library/photos/"):
			if len(r.URL.Query()) != 0 {
				problem(w, 400, "No query parameters supported")
				return
			}
			id, err := catalog.ParseID(strings.TrimPrefix(r.URL.Path, "/api/v1/library/photos/"))
			if err != nil {
				problem(w, 400, "Invalid photo ID")
				return
			}
			photo, err := store.Photo(r.Context(), id)
			if err != nil {
				l.catalogProblem(w, err)
				return
			}
			if photo.Deleted {
				problemCode(w, 404, "not_found", "Record not found")
				return
			}
			reply(w, 200, summary(photo))
		default:
			problemCode(w, 404, "not_found", "API route not found")
		}
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/v1/library/timezone" {
		var input TimezoneCommand
		if !decode(w, r, &input) {
			return
		}
		revision, err := strconv.ParseInt(input.ExpectedRevision, 10, 64)
		if err != nil || revision <= 0 || strconv.FormatInt(revision, 10) != input.ExpectedRevision {
			problem(w, 400, "Invalid expected revision")
			return
		}
		if _, err := time.LoadLocation(input.Zone); err != nil || input.Zone == "" || input.Zone == "Local" {
			problem(w, 400, "Explicit UTC/IANA timezone required")
			return
		}
		if err := store.SetTimezone(r.Context(), revision, input.Zone); err != nil {
			l.catalogProblem(w, err)
			return
		}
		l.host.mu.Lock()
		l.host.catalogChangedLocked()
		l.host.mu.Unlock()
		info, err := store.Info(r.Context())
		if err != nil {
			l.catalogProblem(w, err)
			return
		}
		reply(w, 200, libraryInfo(info))
		return
	}
	problemCode(w, 405, "method_not_allowed", "Unsupported catalog method")
}
