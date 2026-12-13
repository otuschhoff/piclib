package runtimehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func controlledClock(h *Host) (time.Time, func(time.Duration)) {
	now := time.Now().Truncate(time.Second)
	var ns atomic.Int64
	ns.Store(now.UnixNano())
	h.clock = func() time.Time { return time.Unix(0, ns.Load()) }
	return now, func(d time.Duration) { ns.Add(int64(d)) }
}

func issueEnrollment(t *testing.T, owner *testClient, principal, role, scope string) TokenIssuedDTO {
	t.Helper()
	return decodeResponse[TokenIssuedDTO](t, owner.call("POST", "/api/v1/access/tokens/issue", encoded(t, TokenIssueCommand{
		PrincipalID: principal, Role: role, Scope: scope, Label: "Synthetic enrollment device", LifetimeSeconds: "7776000",
	}), 200))
}

func exchangeEnrollment(t *testing.T, browser *testClient, token string) {
	t.Helper()
	browser.call("POST", "/api/v1/enrollment/token", encoded(t, TokenExchangeCommand{Token: token, Label: "Synthetic browser"}), 200).Body.Close()
	browser.session = decodeResponse[Session](t, browser.call("GET", "/api/v1/session", "", 200))
}

func TestEnrollmentTokenScopesCeilingsRotationAndDeviceRevocation(t *testing.T) {
	h, _, owner := productionHost(t)
	setupOwner(t, owner)
	principal := createNamed(t, owner, "editor", "editor")
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	token := issueEnrollment(t, owner, principal.ID, "viewer", "enroll")
	viewer := clientFor(t, h.browser.url)
	exchangeEnrollment(t, viewer, token.Token)
	caps := decodeResponse[Capabilities](t, viewer.call("GET", "/api/v1/capabilities", "", 200))
	if caps.AccessRole != "viewer" || caps.CanEdit {
		t.Fatal("enrollment raised role ceiling", caps)
	}
	viewer.call("POST", "/api/v1/albums", `{}`, 403).Body.Close()
	viewer.call("GET", "/api/v1/access", "", 403).Body.Close()
	stream := eventEnd(t, viewer)
	settings := decodeResponse[AccessSettingsDTO](t, owner.call("GET", "/api/v1/access", "", 200))
	if len(settings.Devices) != 1 || len(settings.Tokens) != 1 || settings.Policy.MaxAgeSeconds != "2592000" {
		t.Fatal(settings)
	}
	data, _ := json.Marshal(settings)
	if strings.Contains(string(data), token.Token) || strings.Contains(string(data), AccessVerifier(token.Token)) {
		t.Fatal("token secret or verifier in owner listing")
	}
	owner.call("POST", "/api/v1/access/devices/revoke", encoded(t, AccessRevokeCommand{ID: settings.Devices[0].ID}), 200).Body.Close()
	awaitEventEnd(t, stream)
	viewer.call("GET", "/api/v1/library", "", 401).Body.Close()
	exchangeEnrollment(t, viewer, token.Token)
	rotated := decodeResponse[TokenIssuedDTO](t, owner.call("POST", "/api/v1/access/tokens/rotate",
		encoded(t, TokenRotateCommand{ID: token.Credential.ID, ExpectedRevision: token.Credential.Revision}), 200))
	if rotated.Token == token.Token || rotated.Credential.Revision == token.Credential.Revision {
		t.Fatal("rotation did not replace verifier/revision")
	}
	viewer.call("GET", "/api/v1/library", "", 401).Body.Close()
	fresh := clientFor(t, h.browser.url)
	fresh.call("POST", "/api/v1/enrollment/token", encoded(t, TokenExchangeCommand{Token: token.Token, Label: "Old credential"}), 401).Body.Close()
	owner.call("POST", "/api/v1/access/tokens/rotate", encoded(t, TokenRotateCommand{ID: token.Credential.ID, ExpectedRevision: token.Credential.Revision}), 409).Body.Close()
	exchangeEnrollment(t, fresh, rotated.Token)
	owner.call("POST", "/api/v1/access/tokens/revoke", encoded(t, AccessRevokeCommand{ID: token.Credential.ID}), 200).Body.Close()
	fresh.call("GET", "/api/v1/library", "", 401).Body.Close()
	api := issueEnrollment(t, owner, principal.ID, "viewer", "api")
	fresh.call("POST", "/api/v1/enrollment/token", encoded(t, TokenExchangeCommand{Token: api.Token, Label: "Wrong scope"}), 401).Body.Close()
	apiRequest := func(method, path, body string, status int, credential string) {
		t.Helper()
		request, err := http.NewRequest(method, h.browser.url+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+credential)
		request.Header.Set("Origin", h.browser.url)
		request.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != status {
			data, _ := io.ReadAll(response.Body)
			t.Fatalf("API %s %s: %d != %d: %s", method, path, response.StatusCode, status, data)
		}
	}
	apiRequest("GET", "/api/v1/library", "", 200, api.Token)
	apiRequest("POST", "/api/v1/annotations/preview", `{"source":"read","format":"plain"}`, 200, api.Token)
	apiRequest("POST", "/api/v1/albums", `{}`, 403, api.Token)
	apiRequest("GET", "/api/v1/library", "", 401, rotated.Token)
	owner.call("POST", "/api/v1/access/tokens/revoke", encoded(t, AccessRevokeCommand{ID: api.Credential.ID}), 200).Body.Close()
	apiRequest("GET", "/api/v1/library", "", 401, api.Token)
}

func TestRemoteSessionsPersistAcrossOrdinaryRestartButNotExplicitStop(t *testing.T) {
	h, store, owner := productionHost(t)
	setupOwner(t, owner)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, h.browser.url)
	passwordLogin(t, browser, testPassword)
	originalCSRF := browser.session.CSRF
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
	if retained.CSRF != originalCSRF || retained.ExpiresAt != browser.session.ExpiresAt {
		t.Fatal("restart changed CSRF or slid absolute expiry")
	}
	browser.call("POST", "/api/v1/annotations/preview", `{"source":"read","format":"plain"}`, 200).Body.Close()
	if err := next.StopBrowser(); err != nil {
		t.Fatal(err)
	}
	if err := next.StartBrowser(address); err != nil {
		t.Fatal(err)
	}
	browser.call("GET", "/api/v1/session", "", 401).Body.Close()
}

func TestRemoteSessionConcurrentReadsAndOverdueActivity(t *testing.T) {
	h, store, owner := productionHost(t)
	issued, advance := controlledClock(h)
	setupOwner(t, owner)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, h.browser.url)
	passwordLogin(t, browser, testPassword)
	expiry := browser.session.ExpiresAt
	advance(time.Minute)
	const count = 8
	start, results := make(chan struct{}), make(chan error, count)
	for range count {
		go func() {
			<-start
			response, err := browser.client.Get(browser.base + "/api/v1/library")
			if err == nil {
				if response.StatusCode != http.StatusOK {
					err = fmt.Errorf("library HTTP %d", response.StatusCode)
				}
				_, readErr := io.Copy(io.Discard, response.Body)
				err = errors.Join(err, readErr, response.Body.Close())
			}
			results <- err
		}()
	}
	close(start)
	owner.call("GET", "/api/v1/library", "", 200).Body.Close()
	for range count {
		if err := <-results; err != nil {
			t.Error("parallel authenticated read failed", err)
		}
	}
	devices, err := store.RemoteSessions(context.Background(), issued.Add(time.Minute).Unix())
	if err != nil || len(devices) != 1 {
		t.Fatal("reading concurrently changed device count", len(devices), err)
	}
	if devices[0].LastSeen != issued.Add(time.Minute).Unix() || strconv.FormatInt(devices[0].ExpiresAt, 10) != expiry {
		t.Fatal("concurrent activity lost last-seen update or slid absolute expiry")
	}
	owner.call("POST", "/api/v1/access/devices/revoke", encoded(t, AccessRevokeCommand{ID: devices[0].ID}), 200).Body.Close()
	browser.call("GET", "/api/v1/library", "", 401).Body.Close()
}

func TestRemoteSessionAbsoluteExpiryPolicyAndLogout(t *testing.T) {
	for _, seconds := range []string{"3600", "2592000", "7776000"} {
		t.Run(seconds, func(t *testing.T) {
			h, _, owner := productionHost(t)
			issued, advance := controlledClock(h)
			settings := decodeResponse[AccessSettingsDTO](t, owner.call("GET", "/api/v1/access", "", 200))
			decodeResponse[RemotePolicyDTO](t, owner.call("POST", "/api/v1/access/policy",
				encoded(t, RemotePolicyCommand{ExpectedRevision: settings.Policy.Revision, MaxAgeSeconds: seconds}), 200))
			if err := h.StartBrowser("127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			browser := browserClient(t, h)
			age, err := time.ParseDuration(seconds + "s")
			if err != nil {
				t.Fatal(err)
			}
			if browser.session.ExpiresAt != strconv.FormatInt(issued.Add(age).Unix(), 10) {
				t.Fatal("session did not use configured absolute lifetime", browser.session)
			}
			advance(age - time.Second)
			browser.call("GET", "/api/v1/library", "", 200).Body.Close()
			advance(time.Second)
			browser.call("GET", "/api/v1/library", "", 401).Body.Close()
		})
	}
}

func TestRemotePolicyReductionCapsExistingSessionAndStopsEvents(t *testing.T) {
	h, _, owner := productionHost(t)
	_, advance := controlledClock(h)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := browserClient(t, h)
	end := eventEnd(t, browser)
	advance(2 * time.Hour)
	settings := decodeResponse[AccessSettingsDTO](t, owner.call("GET", "/api/v1/access", "", 200))
	owner.call("POST", "/api/v1/access/policy", encoded(t, RemotePolicyCommand{ExpectedRevision: settings.Policy.Revision, MaxAgeSeconds: "3600"}), 200).Body.Close()
	awaitEventEnd(t, end)
	browser.call("GET", "/api/v1/library", "", 401).Body.Close()
	owner.call("POST", "/api/v1/access/policy", encoded(t, RemotePolicyCommand{ExpectedRevision: settings.Policy.Revision, MaxAgeSeconds: "7776000"}), 409).Body.Close()
	settings = decodeResponse[AccessSettingsDTO](t, owner.call("GET", "/api/v1/access", "", 200))
	owner.call("POST", "/api/v1/access/policy", encoded(t, RemotePolicyCommand{ExpectedRevision: settings.Policy.Revision, MaxAgeSeconds: "7776000"}), 200).Body.Close()
	browser.call("GET", "/api/v1/library", "", 401).Body.Close()
}

func TestEnrollmentReloginRetiresUncachedPreviousDeviceAndRejectsBadCommands(t *testing.T) {
	h, _, owner := productionHost(t)
	setupOwner(t, owner)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, h.browser.url)
	passwordLogin(t, browser, testPassword)
	u, err := url.Parse(browser.base)
	if err != nil {
		t.Fatal(err)
	}
	replay := clientFor(t, browser.base)
	replay.client.Jar.SetCookies(u, browser.client.Jar.Cookies(u))
	h.browser.mu.Lock()
	for key := range h.browser.sessions {
		h.browser.revokeLocked(key)
	}
	h.browser.mu.Unlock()
	passwordLogin(t, browser, testPassword)
	replay.call("GET", "/api/v1/library", "", 401).Body.Close()
	settings := decodeResponse[AccessSettingsDTO](t, owner.call("GET", "/api/v1/access", "", 200))
	if len(settings.Devices) != 1 {
		t.Fatal("uncached previous device survived successful sign-in", len(settings.Devices))
	}
	owner.call("POST", "/api/v1/access/policy", `{"expectedRevision":"bad","maxAgeSeconds":"3600"}`, 400).Body.Close()
	owner.call("POST", "/api/v1/access/tokens/issue", encoded(t, TokenIssueCommand{
		PrincipalID: "1", Role: "invalid", Scope: "enroll", Label: "Synthetic", LifetimeSeconds: "3600",
	}), 400).Body.Close()
	owner.call("POST", "/api/v1/access/tokens/issue", encoded(t, TokenIssueCommand{
		PrincipalID: "1", Role: "viewer", Scope: "invalid", Label: "Synthetic", LifetimeSeconds: "3600",
	}), 400).Body.Close()
}

func TestEnrollmentRejectsQueryCredentialsAndUntrustedOrigins(t *testing.T) {
	h, _, owner := productionHost(t)
	token := issueEnrollment(t, owner, "1", "viewer", "enroll")
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}

	browser := clientFor(t, h.browser.url)
	browser.call("POST", "/api/v1/enrollment/token?token="+url.QueryEscape(token.Token), `{}`, 400).Body.Close()
	request, err := http.NewRequest("POST", h.browser.url+"/api/v1/enrollment/token", strings.NewReader(encoded(t, TokenExchangeCommand{Token: token.Token, Label: "Cross origin"})))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", "https://untrusted.invalid")
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal(response.StatusCode)
	}
}

func TestRemoteSessionExpiryCancelsAdmittedWork(t *testing.T) {
	h, _, _ := productionHost(t)
	now, _ := controlledClock(h)
	request := httptest.NewRequest("GET", "/api/v1/library", nil)
	recorder := httptest.NewRecorder()
	session := ownerSession{principal: catalog.Principal{ID: "1", Role: "viewer", Revision: 1},
		revoked: make(chan struct{}), expires: now.Add(50 * time.Millisecond)}
	admitted, done, ok := h.desktop.authorize(recorder, request, session)
	if !ok {
		t.Fatal(recorder.Code, recorder.Body.String())
	}
	defer done()
	select {
	case <-admitted.Context().Done():
		if !errors.Is(context.Cause(admitted.Context()), catalog.ErrForbidden) {
			t.Fatal("expiry did not fence the admitted request", context.Cause(admitted.Context()))
		}
	case <-time.After(time.Second):
		t.Fatal("expired session left admitted work running")
	}
}
