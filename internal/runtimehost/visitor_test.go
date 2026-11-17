package runtimehost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

func visitorStart(t *testing.T, browser *testClient, name string) VisitorConnectionDTO {
	t.Helper()
	response := browser.call("POST", "/api/v1/visitor/start", encoded(t, VisitorStartCommand{Name: name}), 200)
	cookies := response.Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].MaxAge != 300 {
		t.Fatal("unprotected request cookie", cookies)
	}
	out := decodeResponse[VisitorConnectionDTO](t, response)
	if out.Status != "pending" || out.AttemptsRemaining != 3 || out.Name != name {
		t.Fatal(out)
	}
	return out
}
func visitorApprove(t *testing.T, owner *testClient, id, role string) VisitorRequestDTO {
	t.Helper()
	out := decodeResponse[VisitorRequestDTO](t, owner.call("POST", "/api/v1/visitor/decision", encoded(t, VisitorDecisionCommand{ID: id, Approve: true, Role: role}), 200))
	if !regexp.MustCompile(`^[0-9]{4}$`).MatchString(out.PIN) || out.Status != "approved" {
		t.Fatal(out)
	}
	return out
}
func visitorAnswer(t *testing.T, browser *testClient, id, pin string) VisitorConnectionDTO {
	t.Helper()
	return decodeResponse[VisitorConnectionDTO](t, browser.call("POST", "/api/v1/visitor/answer", encoded(t, VisitorAnswerCommand{ID: id, PIN: pin}), 200))
}
func TestVisitorPINFlowDistinctIdentityAndRoleFences(t *testing.T) {
	for _, role := range []string{"viewer", "editor"} {
		t.Run(role, func(t *testing.T) {
			h, store, owner := productionHost(t)
			if err := h.StartBrowser("127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			browser := clientFor(t, h.browser.url)
			request := visitorStart(t, browser, "owner")
			if got := visitorAnswer(t, browser, request.ID, "bad before approval"); got.AttemptsRemaining != 3 || got.Status != "pending" {
				t.Fatal(got)
			}
			pending := decodeResponse[VisitorRequestsDTO](t, owner.call("GET", "/api/v1/visitor/requests", "", 200))
			if len(pending.Requests) != 1 || pending.Requests[0].PIN != "" || pending.Requests[0].Role != "viewer" {
				t.Fatal(pending)
			}
			owner.call("POST", "/api/v1/visitor/decision", encoded(t, VisitorDecisionCommand{ID: request.ID, Approve: true, Role: "owner"}), 400).Body.Close()
			approved := visitorApprove(t, owner, request.ID, role)
			wrong := "0000"
			if approved.PIN == wrong {
				wrong = "1111"
			}
			for remaining := 2; remaining >= 1; remaining-- {
				response := browser.call("POST", "/api/v1/visitor/answer", encoded(t, VisitorAnswerCommand{ID: request.ID, PIN: wrong}), 200)
				if len(response.Cookies()) != 0 {
					t.Fatal("wrong PIN published an authentication cookie")
				}
				got := decodeResponse[VisitorConnectionDTO](t, response)
				if got.Status != "approved" || got.AttemptsRemaining != remaining {
					t.Fatal("wrong PIN did not preserve approved challenge", got)
				}
				browser.call("GET", "/api/v1/session", "", 401).Body.Close()
			}
			public := decodeResponse[map[string]any](t, browser.call("POST", "/api/v1/visitor/status", encoded(t, VisitorCommand{ID: request.ID}), 200))
			if len(public) != 5 || public["pin"] != nil || public["role"] != nil || public["binding"] != nil {
				t.Fatal(public)
			}
			other := clientFor(t, h.browser.url)
			other.call("POST", "/api/v1/visitor/answer", encoded(t, VisitorAnswerCommand{ID: request.ID, PIN: approved.PIN}), 403).Body.Close()
			response := browser.call("POST", "/api/v1/visitor/answer", encoded(t, VisitorAnswerCommand{ID: request.ID, PIN: approved.PIN}), 200)
			cookies := response.Cookies()
			if len(cookies) != 1 || cookies[0].MaxAge != 30*24*3600 || !cookies[0].HttpOnly {
				t.Fatal(cookies)
			}
			if got := decodeResponse[VisitorConnectionDTO](t, response); got.Status != "authenticated" {
				t.Fatal(got)
			}
			browser.session = decodeResponse[Session](t, browser.call("GET", "/api/v1/session", "", 200))
			caps := decodeResponse[Capabilities](t, browser.call("GET", "/api/v1/capabilities", "", 200))
			if caps.AccessRole != role || caps.PrincipalID == "1" || caps.Username != "owner" || caps.CanEdit != (role == "editor") || caps.CanManageUsers {
				t.Fatal(caps)
			}
			p, err := store.PrincipalByName(context.Background(), "owner")
			if err != nil || p.ID != "1" || p.Role != "owner" {
				t.Fatal(p, err)
			}
			browser.call("GET", "/api/v1/visitor/requests", "", 403).Body.Close()
			browser.call("POST", "/api/v1/visitor/decision", encoded(t, VisitorDecisionCommand{ID: request.ID, Approve: true, Role: "viewer"}), 403).Body.Close()
			before := decodeResponse[AccessSettingsDTO](t, owner.call("GET", "/api/v1/access", "", 200))
			replay := browser.call("POST", "/api/v1/visitor/answer", encoded(t, VisitorAnswerCommand{ID: request.ID, PIN: approved.PIN}), 200)
			if len(replay.Cookies()) != 0 {
				t.Fatal("replay issued a cookie")
			}
			replay.Body.Close()
			after := decodeResponse[AccessSettingsDTO](t, owner.call("GET", "/api/v1/access", "", 200))
			if len(before.Devices) != 1 || len(after.Devices) != 1 {
				t.Fatal(before, after)
			}
		})
	}
}

func TestVisitorThreeGuessesConcurrentAndRestart(t *testing.T) {
	h, _, owner := productionHost(t)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}

	browser := clientFor(t, h.browser.url)
	request := visitorStart(t, browser, "Friendly Visitor")
	approved := visitorApprove(t, owner, request.ID, "viewer")
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() { defer wg.Done(); visitorAnswer(t, browser, request.ID, "malformed") }()
	}
	wg.Wait()
	status := decodeResponse[VisitorConnectionDTO](t, browser.call("POST", "/api/v1/visitor/status", encoded(t, VisitorCommand{ID: request.ID}), 200))
	if status.Status != "locked" || status.AttemptsRemaining != 0 {
		t.Fatal(status)
	}
	if got := visitorAnswer(t, browser, request.ID, approved.PIN); got.Status != "locked" {
		t.Fatal(got)
	}
	browser.call("GET", "/api/v1/session", "", 401).Body.Close()
	second := visitorStart(t, browser, "Friendly Visitor")
	visitorApprove(t, owner, second.ID, "viewer")
	third := visitorStart(t, browser, "Friendly Visitor")
	old := decodeResponse[VisitorRequestsDTO](t, owner.call("GET", "/api/v1/visitor/requests", "", 200))
	if len(old.Requests) != 1 || old.Requests[0].ID != third.ID {
		t.Fatal(old)
	}
	status = decodeResponse[VisitorConnectionDTO](t, browser.call("POST", "/api/v1/visitor/cancel", encoded(t, VisitorCommand{ID: third.ID}), 200))
	if status.Status != "cancelled" {
		t.Fatal(status)
	}
}

func TestVisitorExactlyThreeAttemptsAndConcurrentSuccess(t *testing.T) {
	for _, mode := range []string{"wrong", "success"} {
		t.Run(mode, func(t *testing.T) {
			h, _, owner := productionHost(t)
			if err := h.StartBrowser("127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			browser := clientFor(t, h.browser.url)
			request := visitorStart(t, browser, "Visitor")
			approved := visitorApprove(t, owner, request.ID, "viewer")
			if mode == "wrong" {
				for i := 1; i <= 3; i++ {
					got := visitorAnswer(t, browser, request.ID, "")
					want := "approved"
					if i == 3 {
						want = "locked"
					}
					if got.Status != want || got.AttemptsRemaining != 3-i {
						t.Fatal(i, got)
					}
				}
				return
			}
			var wg sync.WaitGroup
			for range 8 {
				wg.Add(1)
				go func() { defer wg.Done(); visitorAnswer(t, browser, request.ID, approved.PIN) }()
			}
			wg.Wait()
			access := decodeResponse[AccessSettingsDTO](t, owner.call("GET", "/api/v1/access", "", 200))
			if len(access.Devices) != 1 {
				t.Fatal("concurrent success minted multiple sessions", access)
			}
		})
	}
}

func TestVisitorExpiryOriginAndLifecycleCancellation(t *testing.T) {
	for _, mode := range []string{"expiry", "reject", "cancel", "revoke", "password", "stop"} {
		t.Run(mode, func(t *testing.T) {
			h, _, owner := productionHost(t)
			_, advance := controlledClock(h)
			if err := h.StartBrowser("127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			browser := clientFor(t, h.browser.url)
			request := visitorStart(t, browser, "Unverified Name")
			approved := visitorApprove(t, owner, request.ID, "viewer")
			r := httptest.NewRequest("POST", h.browser.url+"/api/v1/visitor/answer", strings.NewReader(encoded(t, VisitorAnswerCommand{ID: request.ID, PIN: approved.PIN})))
			r.Header.Set("Origin", "https://evil.invalid")
			r.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			h.browser.ServeHTTP(recorder, r)
			if recorder.Code != 403 {
				t.Fatal(recorder.Code)
			}
			want := "cancelled"
			switch mode {
			case "expiry":
				advance(5 * time.Minute)
				want = "expired"
			case "reject":
				owner.call("POST", "/api/v1/visitor/decision", encoded(t, VisitorDecisionCommand{ID: request.ID}), 200).Body.Close()
				want = "rejected"
			case "cancel":
				browser.call("POST", "/api/v1/visitor/cancel", encoded(t, VisitorCommand{ID: request.ID}), 200).Body.Close()
			case "revoke":
				h.invalidateAccess("", "", true)
			case "password":
				if err := h.revokeBrowsers(); err != nil {
					t.Fatal(err)
				}
			case "stop":
				address := strings.TrimPrefix(browser.base, "http://")
				if err := h.StopBrowser(); err != nil {
					t.Fatal(err)
				}
				if err := h.StartBrowser(address); err != nil {
					t.Fatal(err)
				}
				browser.call("POST", "/api/v1/visitor/answer", encoded(t, VisitorAnswerCommand{ID: request.ID, PIN: approved.PIN}), 403).Body.Close()
				return
			}
			if got := visitorAnswer(t, browser, request.ID, approved.PIN); got.Status != want {
				t.Fatal(got)
			}
			browser.call("GET", "/api/v1/session", "", 401).Body.Close()
		})
	}
}

func TestVisitorBrowserOwnerApprovalAndPersistentAbsoluteTicket(t *testing.T) {
	h, store, desktop := productionHost(t)
	setupOwner(t, desktop)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	owner := clientFor(t, h.browser.url)
	passwordLogin(t, owner, testPassword)
	if err := h.desktop.stop(); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, h.browser.url)
	request := visitorStart(t, browser, "Zoë Guest")
	approved := visitorApprove(t, owner, request.ID, "editor")
	visitorAnswer(t, browser, request.ID, approved.PIN)
	browser.session = decodeResponse[Session](t, browser.call("GET", "/api/v1/session", "", 200))
	original := browser.session
	address := strings.TrimPrefix(browser.base, "http://")
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	next := New(fstest.MapFS{"index.html": {Data: []byte("synthetic application")}}, h.root, address, false)
	next.SetCatalog(store)
	t.Cleanup(func() {
		if err := next.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := next.StartBrowser(address); err != nil {
		t.Fatal(err)
	}
	retained := decodeResponse[Session](t, browser.call("GET", "/api/v1/session", "", 200))
	if retained != original {
		t.Fatal(retained, original)
	}
	caps := decodeResponse[Capabilities](t, browser.call("GET", "/api/v1/capabilities", "", 200))
	if caps.Username != "Zoë Guest" || caps.AccessRole != "editor" {
		t.Fatal(caps)
	}
	deadline, err := strconv.ParseInt(retained.ExpiresAt, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	next.clock = func() time.Time { return time.Unix(deadline, 0) }
	browser.call("GET", "/api/v1/session", "", 401).Body.Close()
}

func TestVisitorIssuedTicketRevocationAndPrincipalChanges(t *testing.T) {
	for _, mode := range []string{"device", "disable", "password"} {
		t.Run(mode, func(t *testing.T) {
			h, store, owner := productionHost(t)
			if err := h.StartBrowser("127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			browser := clientFor(t, h.browser.url)
			request := visitorStart(t, browser, "Display Name")
			approved := visitorApprove(t, owner, request.ID, "viewer")
			visitorAnswer(t, browser, request.ID, approved.PIN)
			browser.session = decodeResponse[Session](t, browser.call("GET", "/api/v1/session", "", 200))
			caps := decodeResponse[Capabilities](t, browser.call("GET", "/api/v1/capabilities", "", 200))
			if mode == "device" {
				access := decodeResponse[AccessSettingsDTO](t, owner.call("GET", "/api/v1/access", "", 200))
				owner.call("POST", "/api/v1/access/devices/revoke", encoded(t, AccessRevokeCommand{ID: access.Devices[0].ID}), 200).Body.Close()
			} else {
				principals, err := store.Principals(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range principals {
					if string(p.ID) != caps.PrincipalID {
						continue
					}
					input := PrincipalCommand{ID: string(p.ID), Username: p.Username, Role: p.Role, Disabled: mode == "disable", ExpectedRevision: strconv.FormatInt(p.Revision, 10)}
					if mode == "password" {
						input.Password = testPassword
					}
					owner.call("POST", "/api/v1/users", encoded(t, input), 200).Body.Close()
				}
			}
			browser.call("GET", "/api/v1/session", "", 401).Body.Close()
		})
	}
}

func TestVisitorNoPINBeforeApprovalAndFailureIsAtomic(t *testing.T) {
	h, store, owner := productionHost(t)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, h.browser.url)
	request := visitorStart(t, browser, "New Person")
	h.enrollmentMu.Lock()
	if h.visitors[request.ID].pin != "" {
		t.Fatal("PIN generated before approval")
	}
	h.enrollmentMu.Unlock()
	approved := visitorApprove(t, owner, request.ID, "viewer")
	before, err := store.Principals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// A stale approving principal must fail transactionally without allocating a visitor or ticket.
	h.enrollmentMu.Lock()
	h.visitors[request.ID].approver.Revision++
	h.enrollmentMu.Unlock()
	response := browser.call("POST", "/api/v1/visitor/answer", encoded(t, VisitorAnswerCommand{ID: request.ID, PIN: approved.PIN}), 403)
	if len(response.Cookies()) != 0 {
		t.Fatal("failure published cookie")
	}
	response.Body.Close()
	after, err := store.Principals(context.Background())
	if err != nil || len(before) != len(after) {
		t.Fatal(after, err)
	}
	public := decodeResponse[map[string]any](t, browser.call("POST", "/api/v1/visitor/status", encoded(t, VisitorCommand{ID: request.ID}), 200))
	bytes, _ := json.Marshal(public)
	if public["status"] != "approved" || public["attemptsRemaining"] != float64(3) || strings.Contains(string(bytes), `"pin"`) {
		t.Fatal(public)
	}
}
