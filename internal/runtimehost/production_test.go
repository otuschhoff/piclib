package runtimehost

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"piclib/internal/bootstrap"
	"piclib/internal/catalog"
)

const testPassword = "public fixture password, not a production credential"

func productionHost(t *testing.T, libraries ...string) (*Host, *catalog.Store, *testClient) {
	t.Helper()
	h, address := testHost(t)
	library := filepath.Join(t.TempDir(), "library")
	if len(libraries) > 0 {
		library = libraries[0]
	}
	store, err := catalog.Open(context.Background(), library)
	if err != nil {
		t.Fatal(err)
	}
	h.SetCatalog(store)
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	desktop := desktopClient(t, address)
	desktop.client.Timeout = 10 * time.Second
	return h, store, desktop
}

func decodeResponse[T any](t *testing.T, response *http.Response) T {
	t.Helper()
	defer response.Body.Close()
	var value T
	if err := json.NewDecoder(response.Body).Decode(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func passwordLogin(t *testing.T, c *testClient, password string) {
	t.Helper()
	c.client.Timeout = 10 * time.Second
	data, _ := json.Marshal(PasswordSetup{password})
	c.call("POST", "/api/v1/session/login", string(data), 200).Body.Close()
	c.session = decodeResponse[Session](t, c.call("GET", "/api/v1/session", "", 200))
}

func setupOwner(t *testing.T, desktop *testClient) {
	t.Helper()
	data, _ := json.Marshal(PasswordSetup{testPassword})
	desktop.call("POST", "/api/v1/account/setup", string(data), 200).Body.Close()
}

func eventEnd(t *testing.T, c *testClient) <-chan error {
	t.Helper()
	response := c.call("GET", "/api/v1/events", "", 200)
	t.Cleanup(func() { response.Body.Close() })
	end := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, response.Body); end <- err }()
	return end
}
func awaitEventEnd(t *testing.T, end <-chan error) {
	t.Helper()
	select {
	case err := <-end:
		if err != nil {
			t.Fatalf("event transport failed: %v", err)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("revoked/expired event connection stayed open")
	}
}

func TestProductionRouteCoverage(t *testing.T) {
	h, _, _ := productionHost(t)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	c := clientFor(t, h.browser.url)
	routes := []string{"/api", "/api/v2/library", "/api/v1/state", "/api/v1/session", "/api/v1/events", "/api/v1/capabilities", "/api/v1/library", "/api/v1/library/photos", "/api/v1/library/photos/1", "/api/v1/library/timezone", "/api/v1/session/logout", "/api/v1/account/setup", "/api/v1/account/password", "/api/v1/probe", "/api/v1/prototype", "/media", "/media/1", "/downloads/1", "/uploads/1"}
	check := func() {
		for _, path := range routes {
			for _, method := range []string{"GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
				response := c.call(method, path, `{}`, 401)
				id := response.Header.Get("X-Piclib-Request-ID")
				problem := decodeResponse[APIProblem](t, response)
				if problem.Code != "unauthenticated" || id == "" || problem.RequestID != id {
					t.Fatalf("unstable error contract: %+v", problem)
				}
			}
		}
	}
	check()
	for _, path := range routes {
		c.call("HEAD", path, "", 401).Body.Close()
	}
	c = browserClient(t, h)
	h.browser.mu.Lock()
	for token, s := range h.browser.sessions {
		s.expires = time.Now().Add(-time.Second)
		h.browser.sessions[token] = s
	}
	h.browser.mu.Unlock()
	check()
	clientFor(t, h.browser.url).call("POST", "/api/v1/desktop/browser/configure", `{}`, 404).Body.Close()
}

func TestOwnerSetupChangeResetAndImmediateRevocation(t *testing.T) {
	h, store, desktop := productionHost(t)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := browserClient(t, h)
	end := eventEnd(t, browser)
	desktop.call("POST", "/api/v1/account/setup", `{"password":"short"}`, 400).Body.Close()
	setupOwner(t, desktop)
	awaitEventEnd(t, end)
	browser.call("GET", "/api/v1/library", "", 401).Body.Close()
	owner, err := store.Owner(context.Background())
	if err != nil || !strings.HasPrefix(owner.Hash, "$argon2id$") || strings.Contains(owner.Hash, testPassword) {
		t.Fatalf("credential not hashed: %v", err)
	}
	desktop.call("POST", "/api/v1/account/setup", `{"password":"another long fixture password"}`, 409).Body.Close()
	passwordLogin(t, browser, testPassword)
	caps := decodeResponse[Capabilities](t, browser.call("GET", "/api/v1/capabilities", "", 200))
	if !caps.OwnerConfigured || caps.CanResetOwnerPassword || caps.CanControlServer || caps.CanScan || caps.CanImport || caps.CanReadMedia {
		t.Fatalf("capability boundary: %+v", caps)
	}
	browser.call("POST", "/api/v1/account/password", `{"currentPassword":"incorrect","newPassword":"new fixture password"}`, 401).Body.Close()
	end = eventEnd(t, browser)
	browser.call("POST", "/api/v1/account/password", `{"currentPassword":"`+testPassword+`","newPassword":"new public fixture password"}`, 200).Body.Close()
	awaitEventEnd(t, end)
	browser.call("GET", "/api/v1/session", "", 401).Body.Close()
	passwordLogin(t, browser, "new public fixture password")
	end = eventEnd(t, browser)
	desktop.call("POST", "/api/v1/account/password", `{"newPassword":"reset public fixture password"}`, 200).Body.Close()
	awaitEventEnd(t, end)
	browser.call("GET", "/api/v1/session", "", 401).Body.Close()
	desktop.call("GET", "/api/v1/library", "", 200).Body.Close()
	if err := h.StopBrowser(); err != nil {
		t.Fatal(err)
	}
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	restarted := clientFor(t, h.browser.url)
	passwordLogin(t, restarted, "reset public fixture password")
}

func TestLogoutExpiryAndSessionReplacement(t *testing.T) {
	for _, mode := range []string{"logout", "expiry", "replacement", "stop"} {
		t.Run(mode, func(t *testing.T) {
			h, _, desktop := productionHost(t)
			setupOwner(t, desktop)
			if err := h.StartBrowser("127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			browser := clientFor(t, h.browser.url)
			passwordLogin(t, browser, testPassword)
			other := clientFor(t, h.browser.url)
			passwordLogin(t, other, testPassword)
			if mode == "expiry" {
				h.browser.mu.Lock()
				for token, s := range h.browser.sessions {
					s.expires = time.Now().Add(200 * time.Millisecond)
					h.browser.sessions[token] = s
				}
				h.browser.mu.Unlock()
			}
			end := eventEnd(t, browser)
			switch mode {
			case "logout":
				browser.call("POST", "/api/v1/session/logout", `{}`, 200).Body.Close()
			case "replacement":
				passwordLogin(t, browser, testPassword)
			case "stop":
				if err := h.StopBrowser(); err != nil {
					t.Fatal(err)
				}
			}
			awaitEventEnd(t, end)
			if mode == "logout" {
				browser.call("GET", "/api/v1/library", "", 401).Body.Close()
				other.call("GET", "/api/v1/library", "", 200).Body.Close()
			}
			if mode == "replacement" {
				h.browser.mu.Lock()
				count := len(h.browser.sessions)
				h.browser.mu.Unlock()
				if count != 2 {
					t.Fatalf("re-login leaked sessions: %d", count)
				}
			}
		})
	}
}

func TestProductionPaginationAndConflicts(t *testing.T) {
	h, store, desktop := productionHost(t)
	ctx := context.Background()
	for _, name := range []string{"One", "Two", "Three"} {
		if _, err := store.CreatePhoto(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	page := decodeResponse[PhotoPage](t, desktop.call("GET", "/api/v1/library/photos?limit=1", "", 200))
	if len(page.Photos) != 1 || page.Photos[0].ID != "1" || page.NextCursor == "" || page.Revision == "" {
		t.Fatalf("page: %+v", page)
	}
	next := decodeResponse[PhotoPage](t, desktop.call("GET", "/api/v1/library/photos?limit=2&cursor="+url.QueryEscape(page.NextCursor), "", 200))
	if len(next.Photos) != 2 || next.Photos[0].ID != "2" || next.NextCursor != "" {
		t.Fatalf("next: %+v", next)
	}
	for _, query := range []string{"limit=0", "limit=201", "limit=no", "limit=1&limit=2", "offset=1", "limit=%zz", "limit=1;offset=2", "cursor=invalid", "cursor=" + page.NextCursor + "x"} {
		desktop.call("GET", "/api/v1/library/photos?"+query, "", 400).Body.Close()
	}
	original, err := h.parseCursor(page.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"library", "expiry", "version"} {
		c := original
		switch kind {
		case "library":
			c.Library = "other"
		case "expiry":
			c.Expires = time.Now().Add(-time.Second).Unix()
		case "version":
			c.Version = 2
		}
		token, err := h.signCursor(c)
		if err != nil {
			t.Fatal(err)
		}
		desktop.call("GET", "/api/v1/library/photos?cursor="+token, "", 400).Body.Close()
	}
	other := New(nil, t.TempDir(), "127.0.0.1:0", false)
	if _, err := other.parseCursor(page.NextCursor); err == nil {
		t.Fatal("cursor survived key restart")
	}
	info := decodeResponse[LibraryInfo](t, desktop.call("GET", "/api/v1/library", "", 200))
	command := `{"expectedRevision":"` + info.Revision + `","zone":"Europe/Berlin"}`
	desktop.call("POST", "/api/v1/library/timezone", command, 200).Body.Close()
	conflict := decodeResponse[APIProblem](t, desktop.call("POST", "/api/v1/library/timezone", command, 409))
	if conflict.Code != "revision_conflict" {
		t.Fatalf("conflict: %+v", conflict)
	}
	stale := decodeResponse[APIProblem](t, desktop.call("GET", "/api/v1/library/photos?cursor="+page.NextCursor, "", 409))
	if stale.Code != "stale_cursor" {
		t.Fatalf("stale: %+v", stale)
	}
	for _, body := range []string{`{"expectedRevision":1,"zone":"UTC"}`, `{"expectedRevision":"01","zone":"UTC"}`, `{"expectedRevision":"2","zone":"Local"}`, `{"expectedRevision":"2","zone":"UTC","Zone":"UTC"}`, `{"expectedRevision":"2","zone":"UTC","extra":1}`} {
		desktop.call("POST", "/api/v1/library/timezone", body, 400).Body.Close()
	}
	desktop.call("GET", "/api/v1/library/photos/01", "", 400).Body.Close()
}

func TestRemoteOwnerAndProxyBoundary(t *testing.T) {
	h, _, desktop := productionHost(t)
	cfg := bootstrap.ServerConfig{PublicURL: "https://photos.example.test"}
	if err := h.ConfigureServer("127.0.0.1:0", cfg, false); err != nil {
		t.Fatal(err)
	}

	if err := h.StartBrowser("127.0.0.1:0"); err == nil || !strings.Contains(err.Error(), "owner") {
		t.Fatalf("remote allowed before owner: %v", err)
	}
	setupOwner(t, desktop)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if h.browser.code != "" || !h.browser.remote {
		t.Fatal("proxy listener allowed local pairing")
	}
	backend := "http://" + h.browser.socket.Addr().String()
	for _, host := range []string{strings.TrimPrefix(backend, "http://"), "photos.example.test"} {
		req, _ := http.NewRequest("GET", backend+"/api/v1/library", nil)
		req.Host = host
		req.Header.Set("X-Forwarded-Host", "photos.example.test")
		req.Header.Set("X-Forwarded-Proto", "https")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		want := 403
		if host == "photos.example.test" {
			want = 401
		}
		if res.StatusCode != want {
			t.Fatalf("proxy bypass: %d", res.StatusCode)
		}
	}
	desktop.call("POST", "/api/v1/desktop/browser/configure", `{"listen":"127.0.0.1:0"}`, 409).Body.Close()
	if err := h.StopBrowser(); err != nil {
		t.Fatal(err)
	}
	desktop.call("POST", "/api/v1/desktop/browser/configure", `{"listen":"127.0.0.1:0"}`, 200).Body.Close()
	desktop.call("GET", "/api/v1/library", "", 200).Body.Close()
}

func tlsFixture(t *testing.T) (bootstrap.ServerConfig, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Piclib local test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})
	cfg := bootstrap.ServerConfig{TLSCert: filepath.Join(t.TempDir(), "cert.pem"), TLSKey: filepath.Join(t.TempDir(), "key.pem")}
	if err := os.WriteFile(cfg.TLSCert, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.TLSKey, keyPEM, 0600); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("invalid fixture certificate")
	}
	return cfg, roots
}

func TestDirectTLSAndBoundedAuthentication(t *testing.T) {
	h, _, desktop := productionHost(t)
	cfg, roots := tlsFixture(t)
	h.SetServerConfig(cfg)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, h.browser.url)
	browser.client.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	defer browser.client.CloseIdleConnections()
	browser.login(h.browser.code, false)
	uri, _ := url.Parse(browser.base)
	cookies := browser.client.Jar.Cookies(uri)
	if len(cookies) != 1 || !strings.HasPrefix(cookies[0].Name, "__Host-") {
		t.Fatal("HTTPS cookie is not host-scoped")
	}
	res := browser.call("GET", "/api/v1/library", "", 200)
	if res.TLS == nil || res.TLS.Version != tls.VersionTLS13 || res.Header.Get("Strict-Transport-Security") == "" {
		t.Fatal("TLS not enforced")
	}
	res.Body.Close()
	plain, err := http.Get("http://" + h.browser.socket.Addr().String() + "/api/v1/library")
	if err != nil {
		t.Fatal(err)
	}
	plain.Body.Close()
	if plain.StatusCode != 400 {
		t.Fatalf("plaintext reached API: %d", plain.StatusCode)
	}
	if err := h.StopBrowser(); err != nil {
		t.Fatal(err)
	}
	cfg.PublicURL = "https://wrong.example.test:8443"
	if err := h.ConfigureServer("127.0.0.1:8443", cfg, false); err == nil {
		t.Fatal("certificate hostname mismatch accepted")
	}
	h.SetServerConfig(bootstrap.ServerConfig{})
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	c := clientFor(t, h.browser.url)
	h.authWork <- struct{}{}
	h.authWork <- struct{}{}
	c.call("POST", "/api/v1/session/login", `{"password":"invalid"}`, 429).Body.Close()
	<-h.authWork
	<-h.authWork
	for i := 0; i < 10; i++ {
		c.call("POST", "/api/v1/session/login", `{"password":"invalid"}`, 401).Body.Close()
	}
	res = c.call("POST", "/api/v1/session/login", `{"password":"invalid"}`, 429)
	if res.Header.Get("Retry-After") == "" {
		t.Fatal("rate limit has no retry guidance")
	}
	res.Body.Close()
	if _, err := checkPassword("anything", "$argon2id$v=19$m=999999999,t=3,p=2$bad$bad"); err == nil {
		t.Fatal("unbounded hash parameters accepted")
	}
	desktop.call("GET", "/api/v1/library", "", 200).Body.Close()
}
