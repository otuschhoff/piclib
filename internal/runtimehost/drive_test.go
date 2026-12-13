package runtimehost

import (
	"encoding/json"
	"net/http/httptest"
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
