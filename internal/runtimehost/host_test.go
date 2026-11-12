package runtimehost

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func testHost(t *testing.T) (*Host, string) {
	t.Helper()
	h := New(fstest.MapFS{"index.html": {Data: []byte("<h1>Piclib</h1>")}}, t.TempDir(), "127.0.0.1:0", false)
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	desktop, err := h.StartDesktop()
	if err != nil {
		t.Fatal(err)
	}
	return h, desktop
}

type testClient struct {
	t       *testing.T
	client  *http.Client
	base    string
	session Session
}

func clientFor(t *testing.T, base string) *testClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &testClient{t: t, base: base, client: &http.Client{Jar: jar, Timeout: 3 * time.Second}}
}

func (c *testClient) call(method, path, body string, status int) *http.Response {
	c.t.Helper()
	req, err := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Origin", c.base)
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Piclib-CSRF", c.session.CSRF)
	}
	res, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	if res.StatusCode != status {
		data, _ := io.ReadAll(res.Body)
		res.Body.Close()
		c.t.Fatalf("%s %s: %d != %d: %s", method, path, res.StatusCode, status, data)
	}
	return res
}

func (c *testClient) login(code string, desktop bool) {
	c.t.Helper()
	path := "/api/v1/session/login"
	if desktop {
		path = "/api/v1/session/bootstrap"
	}
	data, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		c.t.Fatal(err)
	}
	res := c.call("POST", path, string(data), 200)
	cookie := res.Cookies()
	if len(cookie) != 1 || !cookie[0].HttpOnly || cookie[0].SameSite != http.SameSiteStrictMode {
		c.t.Fatal("session cookie is not protected")
	}
	if cookie[0].Secure != strings.HasPrefix(c.base, "https://") || cookie[0].Path != "/" || cookie[0].Domain != "" {
		c.t.Fatal("session cookie transport/scope is incorrect")
	}
	res.Body.Close()
	res = c.call("GET", "/api/v1/session", "", 200)
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(&c.session); err != nil {
		c.t.Fatal(err)
	}
}

func desktopClient(t *testing.T, address string) *testClient {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	code := strings.TrimPrefix(u.Fragment, "desktop=")
	c := clientFor(t, u.Scheme+"://"+u.Host)
	c.login(code, true)
	replay := clientFor(t, c.base)
	replay.call("POST", "/api/v1/session/bootstrap", `{"code":"`+code+`"}`, 401).Body.Close()
	return c
}

func browserClient(t *testing.T, h *Host) *testClient {
	t.Helper()
	data, err := os.ReadFile(h.AccessFile())
	if err != nil {
		t.Fatal(err)
	}
	var access Access
	if err := json.Unmarshal(data, &access); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(h.AccessFile())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("access file must be private: %v", err)
	}
	c := clientFor(t, access.URL)
	c.login(access.Code, false)
	clientFor(t, access.URL).call("POST", "/api/v1/session/login", `{"code":"`+access.Code+`"}`, 401).Body.Close()
	return c
}

func (c *testClient) state() State {
	c.t.Helper()
	res := c.call("GET", "/api/v1/state", "", 200)
	defer res.Body.Close()
	var state State
	if err := json.NewDecoder(res.Body).Decode(&state); err != nil {
		c.t.Fatal(err)
	}
	return state
}

func TestSharedServiceAndListenerLifecycle(t *testing.T) {
	h, address := testHost(t)
	desktop := desktopClient(t, address)
	if desktop.session.Role != "desktop" || desktop.state().Browser.Running {
		t.Fatal("desktop-only startup has unexpected browser access")
	}
	desktop.call("POST", "/api/v1/desktop/browser/start", `{"listen":"127.0.0.1:0"}`, 200).Body.Close()
	browser := browserClient(t, h)
	if browser.session.Role != "browser" || browser.session.Smoke || browser.state().Browser.AccessFile != "" {
		t.Fatal("native-only capabilities leaked to browser")
	}
	desktop.call("POST", "/api/v1/probe", `{}`, 200).Body.Close()
	if got := browser.state().Checks; got != 1 {
		t.Fatalf("browser does not share service: %d", got)
	}
	browser.call("POST", "/api/v1/probe", `{}`, 200).Body.Close()
	if got := desktop.state().Checks; got != 2 {
		t.Fatalf("desktop does not share service: %d", got)
	}
	browser.call("POST", "/api/v1/desktop/quit", `{}`, 404).Body.Close()
	browser.call("POST", "/api/v1/session/bootstrap", `{"code":"bad"}`, 404).Body.Close()
	browser.call("GET", "/wails/runtime", "", 404).Body.Close()
	stream := browser.call("GET", "/api/v1/events", "", 200)
	reader := bufio.NewReader(stream.Body)
	if line, err := reader.ReadString('\n'); err != nil || line != "event: state\n" {
		t.Fatalf("missing authenticated event snapshot: %q, %v", line, err)
	}
	if !h.RequestClose() || !desktop.state().CloseRequested {
		t.Fatal("closing with an active server did not ask for a decision")
	}
	desktop.call("POST", "/api/v1/desktop/cancel-close", `{}`, 200).Body.Close()
	if desktop.state().CloseRequested {
		t.Fatal("cancel did not clear close request")
	}
	desktop.call("POST", "/api/v1/desktop/browser/stop", `{}`, 200).Body.Close()
	if _, err := io.ReadAll(stream.Body); err != nil {
		t.Fatal(err)
	}
	stream.Body.Close()
	if _, err := os.Stat(h.AccessFile()); !os.IsNotExist(err) {
		t.Fatalf("stopping browser did not remove code file: %v", err)
	}
	if desktop.state().Checks != 2 || h.RequestClose() {
		t.Fatal("stopping browser disrupted service or close behavior")
	}
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	next := browserClient(t, h)
	if next.state().Checks != 2 {
		t.Fatal("restarting browser discarded service state")
	}
	// Even when cookies are transplanted to the new origin, old sessions are invalid.
	u, err := url.Parse(browser.base)
	if err != nil {
		t.Fatal(err)
	}
	old := browser.client.Jar.Cookies(u)
	nextURL, err := url.Parse(next.base)
	if err != nil {
		t.Fatal(err)
	}
	stale := clientFor(t, next.base)
	stale.client.Jar.SetCookies(nextURL, old)
	stale.call("GET", "/api/v1/state", "", 401).Body.Close()
	if err := h.StartBrowser("127.0.0.1:0"); err == nil {
		t.Fatal("duplicate start accepted")
	}
}

func TestBoundaryRejections(t *testing.T) {
	h, address := testHost(t)
	desktop := desktopClient(t, address)
	anonymous := clientFor(t, desktop.base)
	for _, path := range []string{"/api/v1/state", "/api/v1/events"} {
		anonymous.call("GET", path, "", 401).Body.Close()
	}
	for _, test := range []struct {
		host, origin, csrf, body, contentType string
		status                                int
	}{
		{host: "attacker.example", origin: desktop.base, status: 403},
		{origin: "http://attacker.example", status: 403},
		{status: 403},
		{origin: desktop.base, status: 403},
		{origin: desktop.base, csrf: desktop.session.CSRF, body: `{}`, contentType: "text/plain", status: 415},
		{origin: desktop.base, csrf: desktop.session.CSRF, body: `{"unexpected":1}`, contentType: "application/json", status: 400},
		{origin: desktop.base, csrf: desktop.session.CSRF, body: `{} {}`, contentType: "application/json", status: 400},
		{origin: desktop.base, csrf: desktop.session.CSRF, body: `null`, contentType: "application/json", status: 400},
		{origin: desktop.base, csrf: desktop.session.CSRF, body: `[]`, contentType: "application/json", status: 400},
		{origin: desktop.base, csrf: desktop.session.CSRF, body: `{"padding":"` + strings.Repeat("x", 4096) + `"}`, contentType: "application/json", status: 400},
	} {
		req, err := http.NewRequest("POST", desktop.base+"/api/v1/probe", strings.NewReader(test.body))
		if err != nil {
			t.Fatal(err)
		}
		if test.host != "" {
			req.Host = test.host
		}
		req.Header.Set("Origin", test.origin)
		req.Header.Set("X-Piclib-CSRF", test.csrf)
		req.Header.Set("Content-Type", test.contentType)
		res, err := desktop.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != test.status {
			t.Errorf("%+v: %d", test, res.StatusCode)
		}
	}
	if desktop.state().Checks != 0 {
		t.Fatal("a rejected request mutated service state")
	}
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := browserClient(t, h)
	u, _ := url.Parse(desktop.base)
	target, _ := url.Parse(browser.base)
	cookies := desktop.client.Jar.Cookies(u)
	outsider := clientFor(t, browser.base)
	outsider.client.Jar.SetCookies(target, cookies)
	outsider.call("GET", "/api/v1/state", "", 401).Body.Close()
}

func TestExpiryAndLoginLimits(t *testing.T) {
	h, address := testHost(t)
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	l := h.desktop
	l.mu.Lock()
	l.codeExpires = time.Now().Add(-time.Second)
	l.mu.Unlock()
	anonymous := clientFor(t, u.Scheme+"://"+u.Host)
	anonymous.call("POST", "/api/v1/session/bootstrap", `{"code":"`+strings.TrimPrefix(u.Fragment, "desktop=")+`"}`, 401).Body.Close()
	for i := 0; i < 9; i++ {
		anonymous.call("POST", "/api/v1/session/bootstrap", `{"code":"wrong"}`, 401).Body.Close()
	}
	anonymous.call("POST", "/api/v1/session/bootstrap", `{"code":"wrong"}`, 429).Body.Close()
	l.mu.Lock()
	l.codeExpires, l.failures = time.Now().Add(time.Minute), 0
	l.mu.Unlock()
	desktop := desktopClient(t, address)
	l.mu.Lock()
	for token, session := range l.sessions {
		session.expires = time.Now().Add(-time.Second)
		l.sessions[token] = session
	}
	l.mu.Unlock()
	desktop.call("GET", "/api/v1/events", "", 401).Body.Close()
}

func TestBindFailurePreservesDesktop(t *testing.T) {
	h, address := testHost(t)
	desktop := desktopClient(t, address)
	socket, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := h.StartBrowser(socket.Addr().String()); err == nil {
		t.Fatal("expected bind failure")
	}
	state := desktop.state()
	if state.Browser.Running || state.Browser.Error == "" {
		t.Fatal("bind failure not reflected in desktop state")
	}
	desktop.call("POST", "/api/v1/probe", `{}`, 200).Body.Close()
	if err := h.StartBrowser("0.0.0.0:8080"); err == nil {
		t.Fatal("non-loopback bind accepted")
	}
}

func TestLibraryLock(t *testing.T) {
	root := filepath.Join(t.TempDir(), "library")
	first, err := LockLibrary(root)
	if err != nil {
		t.Fatal(err)
	}
	if next, err := LockLibrary(root); err == nil {
		next.Close()
		t.Fatal("second writer lock accepted")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "browser-access.json"), []byte("stale after crash"), 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := LockLibrary(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "browser-access.json")); !os.IsNotExist(err) {
		t.Fatalf("new library owner did not remove stale access code: %v", err)
	}
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := LockLibrary(root); err == nil {
		t.Fatal("public state directory accepted")
	}
}

func TestUnexpectedBrowserFailurePreservesDesktop(t *testing.T) {
	h, address := testHost(t)
	desktop := desktopClient(t, address)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	browser := h.browser
	h.mu.Unlock()
	if err := browser.socket.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case failure := <-h.Errors:
		if failure.Desktop || failure.Err == nil {
			t.Fatalf("wrong listener failure: %+v", failure)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("listener failure was not reported")
	}
	state := desktop.state()
	if state.Browser.Running || state.Browser.Error == "" {
		t.Fatal("unexpected browser failure was reported as running")
	}
	if _, err := os.Stat(h.AccessFile()); !os.IsNotExist(err) {
		t.Fatalf("listener failure left a pairing credential: %v", err)
	}
	desktop.call("POST", "/api/v1/probe", `{}`, 200).Body.Close()
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
}

func TestShutdownWithIncompleteConnection(t *testing.T) {
	h, address := testHost(t)
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	socket, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if _, err := socket.Write([]byte("GET / HTTP/1.1\r\n")); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("incomplete connection caused graceful shutdown failure: %v", err)
	}
	if _, err := h.StartDesktop(); err == nil {
		t.Fatal("closed host reopened desktop")
	}
}
