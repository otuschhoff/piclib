package runtimehost

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestDriveStatusUnconfiguredAndOwnerFence(t *testing.T) {
	h := &Host{}
	l := &listener{host: h, sessions: map[string]ownerSession{}}
	h.clock = time.Now
	session := ownerSession{token: "owner-session", expires: time.Now().Add(time.Hour), principal: catalog.Principal{Role: "owner"}}
	l.sessions[session.token] = session
	response := httptest.NewRecorder()
	l.driveRequest(response, httptest.NewRequest("GET", "/api/v1/drive/status", nil), session)
	if response.Code != 200 {
		t.Fatalf("unconfigured status=%d %s", response.Code, response.Body.String())
	}
	var status DriveStatusDTO
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || status.Configured || status.Connected || status.Selections == nil || status.Plans == nil {
		t.Fatalf("invalid public status: %+v %v", status, err)
	}
	for _, role := range []string{"editor", "viewer"} {
		t.Run(role, func(t *testing.T) {
			subject := session
			subject.principal.Role = role
			w := httptest.NewRecorder()
			l.driveRequest(w, httptest.NewRequest("GET", "/api/v1/drive/status", nil), subject)
			if w.Code != 403 {
				t.Fatalf("%s gained Drive access: %d", role, w.Code)
			}
		})
	}
	delete(l.sessions, session.token)
	w := httptest.NewRecorder()
	l.driveRequest(w, httptest.NewRequest("POST", "/api/v1/drive/connect", nil), session)
	if w.Code != 403 {
		t.Fatal("revoked session accepted")
	}
}

func TestCatalogAndDriveProblemLogsIncludeRouteAndSafeInvariantHandling(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prev)

	l := &listener{}

	// Descriptive single-line Drive invariant returns 400 with detail and logs method/path.
	rec := httptest.NewRecorder()
	rec.Header().Set("X-Piclib-Request-ID", "req-drive-400")
	rw := &requestResponseWriter{ResponseWriter: rec, method: "POST", path: "/api/v1/drive/preview"}
	l.driveProblem(rw, fmt.Errorf("%w: selected folder exceeds 20000 files", catalog.ErrInvariant))
	if rec.Code != 400 {
		t.Fatalf("expected 400 for descriptive Drive invariant, got %d: %s", rec.Code, rec.Body.String())
	}
	var problem APIProblem
	if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil || !strings.Contains(problem.Error, "exceeds 20000 files") {
		t.Fatalf("unexpected Drive 400 body: %+v %v", problem, err)
	}
	logged := logs.String()
	for _, want := range []string{"request_id=req-drive-400", "method=POST", "path=/api/v1/drive/preview", "exceeds 20000 files"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("expected %q in log output:\n%s", want, logged)
		}
	}

	// Joined SQLite-like multi-line invariant must remain HTTP 500 without leaking raw details over HTTP,
	// while still logging method, path, request_id and full error.
	logs.Reset()
	rec500 := httptest.NewRecorder()
	rec500.Header().Set("X-Piclib-Request-ID", "req-drive-500")
	rw500 := &requestResponseWriter{ResponseWriter: rec500, method: "POST", path: "/api/v1/drive/apply"}
	l.driveProblem(rw500, errors.Join(catalog.ErrInvariant, errors.New("constraint failed: secret_table")))
	if rec500.Code != 500 {
		t.Fatalf("expected 500 for joined invariant, got %d: %s", rec500.Code, rec500.Body.String())
	}
	if strings.Contains(rec500.Body.String(), "secret_table") {
		t.Fatalf("internal constraint leaked in HTTP response: %s", rec500.Body.String())
	}
	logged = logs.String()
	for _, want := range []string{"catalog API failed", "request_id=req-drive-500", "method=POST", "path=/api/v1/drive/apply", "secret_table"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("expected %q in 500 log output:\n%s", want, logged)
		}
	}
}
