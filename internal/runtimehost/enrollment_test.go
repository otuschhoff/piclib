package runtimehost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func startConnection(t *testing.T, browser *testClient) ConnectionDTO {
	t.Helper()
	response := browser.call("POST", "/api/v1/enrollment/start", encoded(t, ConnectionStartCommand{Label: "Unverified synthetic browser"}), 200)
	if len(response.Cookies()) != 1 || !response.Cookies()[0].HttpOnly || response.Cookies()[0].MaxAge != 120 || response.Cookies()[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("request binding cookie is not protected")
	}
	return decodeResponse[ConnectionDTO](t, response)
}

func TestDesktopConnectionRequiresBoundAnswerAndExplicitApprovalInEitherOrder(t *testing.T) {
	for _, before := range []bool{false, true} {
		t.Run(map[bool]string{true: "approval-first", false: "answer-first"}[before], func(t *testing.T) {
			h, _, owner := productionHost(t)
			if err := h.StartBrowser("127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			browser := clientFor(t, h.browser.url)
			request := startConnection(t, browser)
			if len(request.Choices) != 3 || request.Choices[0] == request.Choices[1] || request.Choices[0] == request.Choices[2] || request.Choices[1] == request.Choices[2] {
				t.Fatal("choices are not three distinct numbers", request)
			}
			pending := decodeResponse[DesktopConnectionsDTO](t, owner.call("GET", "/api/v1/desktop/connections", "", 200))
			if len(pending.Requests) != 1 || pending.Requests[0].ID != request.ID {
				t.Fatal(pending)
			}
			number := pending.Requests[0].CorrectNumber
			public := decodeResponse[map[string]any](t, browser.call("POST", "/api/v1/enrollment/status", encoded(t, ConnectionCommand{ID: request.ID}), 200))
			if len(public) != 4 || public["correctNumber"] != nil || public["principalId"] != nil {
				t.Fatal("unapproved public challenge disclosed hidden state", public)
			}
			unbound := clientFor(t, h.browser.url)
			unbound.call("POST", "/api/v1/enrollment/answer", encoded(t, ConnectionAnswerCommand{ID: request.ID, Number: number}), 401).Body.Close()
			browser.call("GET", "/api/v1/desktop/connections", "", 404).Body.Close()
			browser.call("POST", "/api/v1/enrollment/complete", encoded(t, ConnectionCommand{ID: request.ID}), 409).Body.Close()
			approve := func() {
				owner.call("POST", "/api/v1/desktop/connections/decide", encoded(t, ConnectionDecisionCommand{
					ID: request.ID, Approve: true, PrincipalID: "1", Role: "viewer",
				}), 200).Body.Close()
			}
			if before {
				approve()
			}
			browser.call("POST", "/api/v1/enrollment/answer", encoded(t, ConnectionAnswerCommand{ID: request.ID, Number: number}), 200).Body.Close()
			if !before {
				browser.call("GET", "/api/v1/library", "", 401).Body.Close()
				approve()
			}
			status := decodeResponse[ConnectionDTO](t, browser.call("POST", "/api/v1/enrollment/status", encoded(t, ConnectionCommand{ID: request.ID}), 200))
			if status.Status != "ready" {
				t.Fatal(status)
			}
			browser.call("POST", "/api/v1/enrollment/complete", encoded(t, ConnectionCommand{ID: request.ID}), 200).Body.Close()
			browser.session = decodeResponse[Session](t, browser.call("GET", "/api/v1/session", "", 200))
			caps := decodeResponse[Capabilities](t, browser.call("GET", "/api/v1/capabilities", "", 200))
			if caps.AccessRole != "viewer" || caps.PrincipalID != "1" || caps.CanEdit {
				t.Fatal("approval did not retain explicit identity/role ceiling", caps)
			}
			browser.call("POST", "/api/v1/enrollment/complete", encoded(t, ConnectionCommand{ID: request.ID}), 401).Body.Close()
			owner.call("POST", "/api/v1/desktop/connections/decide", encoded(t, ConnectionDecisionCommand{ID: request.ID, Approve: true, PrincipalID: "1", Role: "owner"}), 409).Body.Close()
		})
	}
}

func TestDesktopConnectionRejectsWrongReplayExpiryRejectionAndStop(t *testing.T) {
	for _, mode := range []string{"wrong", "replay", "expiry", "reject", "cancel-approved", "stop", "owner-cancel", "principal-change"} {
		t.Run(mode, func(t *testing.T) {
			h, _, owner := productionHost(t)
			_, advance := controlledClock(h)
			if err := h.StartBrowser("127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			browser := clientFor(t, h.browser.url)
			request := startConnection(t, browser)
			pending := decodeResponse[DesktopConnectionsDTO](t, owner.call("GET", "/api/v1/desktop/connections", "", 200))
			correct := pending.Requests[0].CorrectNumber
			complete := func(status int) {
				browser.call("POST", "/api/v1/enrollment/complete", encoded(t, ConnectionCommand{ID: request.ID}), status).Body.Close()
			}
			switch mode {
			case "wrong":
				browser.call("POST", "/api/v1/enrollment/answer", encoded(t, ConnectionAnswerCommand{ID: request.ID, Number: "wrong"}), 401).Body.Close()
				browser.call("POST", "/api/v1/enrollment/answer", encoded(t, ConnectionAnswerCommand{ID: request.ID, Number: correct}), 409).Body.Close()
				complete(409)
			case "replay":
				browser.call("POST", "/api/v1/enrollment/answer", encoded(t, ConnectionAnswerCommand{ID: request.ID, Number: correct}), 200).Body.Close()
				browser.call("POST", "/api/v1/enrollment/answer", encoded(t, ConnectionAnswerCommand{ID: request.ID, Number: correct}), 409).Body.Close()
				complete(409)
			case "expiry":
				advance(2 * time.Minute)
				complete(409)
				status := decodeResponse[ConnectionDTO](t, browser.call("POST", "/api/v1/enrollment/status", encoded(t, ConnectionCommand{ID: request.ID}), 200))
				if status.Status != "expired" {
					t.Fatal(status)
				}
			case "reject":
				owner.call("POST", "/api/v1/desktop/connections/decide", encoded(t, ConnectionDecisionCommand{ID: request.ID}), 200).Body.Close()
				complete(409)
			case "cancel-approved":
				owner.call("POST", "/api/v1/desktop/connections/decide", encoded(t, ConnectionDecisionCommand{ID: request.ID, Approve: true, PrincipalID: "1", Role: "viewer"}), 200).Body.Close()
				browser.call("POST", "/api/v1/enrollment/answer", encoded(t, ConnectionAnswerCommand{ID: request.ID, Number: correct}), 200).Body.Close()
				owner.call("POST", "/api/v1/desktop/connections/decide", encoded(t, ConnectionDecisionCommand{ID: request.ID}), 200).Body.Close()
				complete(409)
			case "stop":
				address := strings.TrimPrefix(browser.base, "http://")
				if err := h.StopBrowser(); err != nil {
					t.Fatal(err)
				}
				if err := h.StartBrowser(address); err != nil {
					t.Fatal(err)
				}
				complete(401)
			case "owner-cancel":
				if err := h.desktop.stop(); err != nil {
					t.Fatal(err)
				}
				complete(401)
			case "principal-change":
				p := createNamed(t, owner, "newviewer", "viewer")
				owner.call("POST", "/api/v1/desktop/connections/decide", encoded(t, ConnectionDecisionCommand{ID: request.ID, Approve: true, PrincipalID: p.ID, Role: "viewer"}), 200).Body.Close()
				browser.call("POST", "/api/v1/enrollment/answer", encoded(t, ConnectionAnswerCommand{ID: request.ID, Number: correct}), 200).Body.Close()
				owner.call("POST", "/api/v1/users", encoded(t, PrincipalCommand{ID: p.ID, Username: p.Username, Role: "viewer", Disabled: true, ExpectedRevision: p.Revision}), 200).Body.Close()
				complete(403)
			}
			browser.call("GET", "/api/v1/library", "", 401).Body.Close()
		})
	}
}

func TestDesktopConnectionUnavailableAndBoundedQueueAttempts(t *testing.T) {
	h, _, _ := productionHost(t)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, h.browser.url)
	for range 3 {
		startConnection(t, browser)
	}
	browser.call("POST", "/api/v1/enrollment/start", encoded(t, ConnectionStartCommand{Label: "Limited"}), 429).Body.Close()
	for i := 0; i < 6; i++ {
		r := httptest.NewRequest("POST", h.browser.url+"/api/v1/enrollment/start", strings.NewReader(`{"label":"Another synthetic client"}`))
		r.RemoteAddr = "192.0.2." + string(rune('1'+i)) + ":50000"
		r.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		if !h.browser.allowEnrollment(recorder, r) {
			t.Fatal("independent client unexpectedly limited", recorder.Code)
		}
		h.browser.startConnection(recorder, r)
		want := 200
		if i == 5 {
			want = 429
		}
		if recorder.Code != want {
			t.Fatal(recorder.Code, recorder.Body.String())
		}
	}
	h.enrollmentMu.Lock()
	if len(h.enrollments) != 8 {
		t.Fatal("pending queue exceeded hard cap", len(h.enrollments))
	}
	h.enrollmentMu.Unlock()
	if err := h.desktop.stop(); err != nil {
		t.Fatal(err)
	}
	response := browser.call("POST", "/api/v1/enrollment/start", `{"label":"No desktop"}`, 429)
	response.Body.Close()
	h.enrollmentMu.Lock()
	h.enrollmentRates = nil
	h.enrollmentMu.Unlock()
	response = browser.call("POST", "/api/v1/enrollment/start", `{"label":"No desktop"}`, 503)
	problem := decodeResponse[APIProblem](t, response)
	if problem.Code != "desktop_unavailable" || !strings.Contains(problem.Error, "token") {
		t.Fatal(problem)
	}
}

func TestEnrollmentJSONNeverContainsAnswerOrCookieBinding(t *testing.T) {
	dto := connectionDTO(&connectionRequest{id: "public", binding: "private-binding", label: "unverified", choices: []string{"10", "20", "30"}, correct: "20", expires: time.Now(), status: "pending"})
	data, err := json.Marshal(dto)
	if err != nil || strings.Contains(string(data), "binding") || strings.Contains(string(data), "correct") {
		t.Fatal(string(data), err)
	}
}
