package runtimehost

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/bootstrap"
	"github.com/otuschhoff/piclib/internal/catalog"
)

const sharingPath = "/api/v1/desktop/browser/sharing"

func sharingPair(t *testing.T) int {
	t.Helper()
	for range 100 {
		first, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := first.Addr().(*net.TCPAddr).Port
		if port == 65535 {
			first.Close()
			continue
		}
		second, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port+1)))
		first.Close()
		if err == nil {
			second.Close()
			return port
		}
	}
	t.Fatal("no free adjacent loopback port pair")
	return 0
}

func sharingClient(t *testing.T, base string, certificate *x509.Certificate) *testClient {
	t.Helper()
	client := clientFor(t, base)
	roots := x509.NewCertPool()
	roots.AddCert(certificate)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	t.Cleanup(transport.CloseIdleConnections)
	client.client.Transport = transport
	client.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func TestRemoteSharingSettingsPersistenceAndCertificate(t *testing.T) {
	h, desktopURL := testHost(t)
	owner := desktopClient(t, desktopURL)
	initial := decodeResponse[RemoteSharingDTO](t, owner.call("GET", sharingPath, "", 200))
	if initial.Config != defaultRemoteSharing() || initial.Running || initial.LegacyMode || initial.CertificateFingerprint != "" ||
		initial.HTTPURL != "http://localhost:4444" || initial.HTTPSURL != "https://localhost:4445" ||
		!strings.HasSuffix(initial.Hostname, ".local") || strings.Contains(initial.Hostname, "*") || len(initial.Interfaces) < 2 {
		t.Fatal(initial)
	}
	if _, err := os.Stat(filepath.Join(h.root, "remote-sharing.json")); !os.IsNotExist(err) {
		t.Fatal("GET must not persist configuration", err)
	}
	config := initial.Config
	config.Port = sharingPair(t)
	command := RemoteSharingCommand{Action: "save", Config: config}
	saved := decodeResponse[RemoteSharingDTO](t, owner.call("POST", sharingPath, encoded(t, command), 200))
	if saved.Running || saved.CertificateFingerprint == "" || saved.CertificateExpires == "" {
		t.Fatal(saved)
	}
	for _, name := range []string{"remote-sharing.json", "remote-sharing-identity.pem"} {
		info, err := os.Stat(filepath.Join(h.root, name))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal(name, info, err)
		}
	}
	for _, port := range []int{config.Port, config.Port + 1} {
		socket, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Fatal("save bound a socket", err)
		}
		socket.Close()
	}
	reopened := New(h.assets, h.root, "127.0.0.1:0", false)
	settings, err := reopened.sharingSettings()
	if err != nil || settings.Config != config || settings.Running || settings.CertificateFingerprint != saved.CertificateFingerprint {
		t.Fatal(settings, err)
	}
	identity, err := readSharingIdentity(filepath.Join(h.root, "remote-sharing-identity.pem"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{saved.Hostname, "localhost", "127.0.0.1", "::1"} {
		if err := identity.Leaf.VerifyHostname(name); err != nil {
			t.Fatal(name, err)
		}
	}
	if identity.Leaf.IsCA || identity.Leaf.VerifyHostname("other.local") == nil || identity.Leaf.CheckSignatureFrom(identity.Leaf) == nil {
		// A leaf is self-signed, but intentionally not a CA/trust root installer.
		t.Fatal("certificate must be a non-CA identity for this host only")
	}
	if err := identity.Leaf.CheckSignature(identity.Leaf.SignatureAlgorithm, identity.Leaf.RawTBSCertificate, identity.Leaf.Signature); err != nil {
		t.Fatal("self-signature", err)
	}
	if _, err := identity.Leaf.Verify(x509.VerifyOptions{Roots: x509.NewCertPool(), DNSName: saved.Hostname}); err == nil {
		t.Fatal("identity must require explicit device trust")
	}
	download := owner.call("GET", sharingPath+"/certificate", "", 200)
	public, err := io.ReadAll(download.Body)
	download.Body.Close()
	block, rest := pem.Decode(public)
	if err != nil || block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 || strings.Contains(string(public), "PRIVATE") {
		t.Fatal("public download exposed more than the certificate", err)
	}
	again := decodeResponse[RemoteSharingDTO](t, owner.call("POST", sharingPath, encoded(t, command), 200))
	if again.CertificateFingerprint != saved.CertificateFingerprint {
		t.Fatal("identity changed on repeated save")
	}
	h.clock = func() time.Time { return identity.Leaf.NotAfter.Add(time.Hour) }
	renewed, err := h.sharingIdentity(saved.Hostname, []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")})
	if err != nil || renewed.Leaf.Equal(identity.Leaf) || !renewed.Leaf.NotAfter.After(identity.Leaf.NotAfter) {
		t.Fatal("expired identity not renewed", err)
	}
	h.clock = nil
	changed, err := h.sharingIdentity("another-machine.local", []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")})
	if err != nil || changed.Leaf.VerifyHostname("another-machine.local") != nil || changed.Leaf.Equal(renewed.Leaf) {
		t.Fatal("hostname change did not reissue", err)
	}
}

func TestRemoteSharingValidationAndDesktopBoundary(t *testing.T) {
	h, _, owner := productionHost(t)
	for _, test := range []struct {
		name   string
		config RemoteSharingConfig
	}{
		{"no protocols", RemoteSharingConfig{"localhost", 4444, false, false, false}},
		{"force without TLS", RemoteSharingConfig{"localhost", 4444, true, false, true}},
		{"zero port", RemoteSharingConfig{"localhost", 0, true, true, true}},
		{"overflow port", RemoteSharingConfig{"localhost", 65536, true, false, false}},
		{"TLS overflow port", RemoteSharingConfig{"localhost", 65535, true, true, true}},
		{"stale adapter", RemoteSharingConfig{"adapter-not-assigned", 4444, true, true, true}},
		{"arbitrary address", RemoteSharingConfig{"192.0.2.1", 4444, true, true, true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			owner.call("POST", sharingPath, encoded(t, RemoteSharingCommand{Action: "save", Config: test.config}), 409).Body.Close()
		})
	}
	interfaces, err := sharingInterfaces()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validateSharing(RemoteSharingConfig{"localhost", 65535, true, false, false}, interfaces); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"action":"save","config":{"interfaceId":"localhost","port":4444,"allowHTTP":true,"enableHTTPS":true,"forceHTTPS":true},"unknown":true}`,
		`{"action":"save","action":"start","config":{}}`,
		`{"action":"save","config":{"interfaceId":"localhost","port":4444,"port":4445}}`,
		`{"action":"save","config":null}`,
		`{"action":"save","config":{"interfaceId":"localhost","port":4444,"allowHTTP":true,"enableHTTPS":true,"forceHTTPS":true},"confirmRemote":false}`,
	} {
		response := owner.call("POST", sharingPath, body, 400)
		response.Body.Close()
	}
	owner.call("POST", sharingPath, encoded(t, RemoteSharingCommand{Action: "unknown", Config: defaultRemoteSharing()}), 409).Body.Close()
	config := defaultRemoteSharing()
	config.InterfaceID = "all"
	for _, command := range []RemoteSharingCommand{
		{Action: "start", Config: config},
		{Action: "start", Config: config, ConfirmRemote: true},
		{Action: "start", Config: RemoteSharingConfig{"all", 4444, true, false, false}, ConfirmRemote: true},
	} {
		owner.call("POST", sharingPath, encoded(t, command), 409).Body.Close()
	}
	anonymous := clientFor(t, owner.base)
	anonymous.call("GET", sharingPath, "", 401).Body.Close()
	setupOwner(t, owner)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, h.browser.url)
	passwordLogin(t, browser, testPassword)
	browser.call("GET", sharingPath, "", 404).Body.Close()
	browser.call("GET", sharingPath+"/certificate", "", 404).Body.Close()
	browser.call("POST", sharingPath, `{}`, 404).Body.Close()
	legacy := decodeResponse[RemoteSharingDTO](t, owner.call("GET", sharingPath, "", 200))
	if !legacy.LegacyMode || !legacy.Running || legacy.HTTPURL != h.browser.url {
		t.Fatal(legacy)
	}
	owner.call("POST", sharingPath, encoded(t, RemoteSharingCommand{Action: "save", Config: defaultRemoteSharing()}), 409).Body.Close()
	recorder := httptest.NewRecorder()
	h.desktop.remoteSharingRequest(recorder, httptest.NewRequest("GET", sharingPath, nil), ownerSession{principal: catalog.Principal{Role: "editor"}})
	if recorder.Code != 403 {
		t.Fatal(recorder.Code)
	}
}

func TestRemoteSharingDualProtocolsRedirectAndStop(t *testing.T) {
	h, _, owner := productionHost(t)
	setupOwner(t, owner)
	config := defaultRemoteSharing()
	config.Port = sharingPair(t)
	start := RemoteSharingCommand{Action: "start", Config: config}
	settings := decodeResponse[RemoteSharingDTO](t, owner.call("POST", sharingPath, encoded(t, start), 200))
	if !settings.Running || settings.LegacyMode || h.browserHTTP == nil {
		t.Fatal(settings)
	}
	identity, err := readSharingIdentity(filepath.Join(h.root, "remote-sharing-identity.pem"))
	if err != nil {
		t.Fatal(err)
	}
	plain := sharingClient(t, settings.HTTPURL, identity.Leaf)
	secure := sharingClient(t, settings.HTTPSURL, identity.Leaf)
	for _, path := range []string{"/", "/api/v1/session/login", "/api/v1/library", "/auth/callback?state=synthetic&code=a%2Fb", "//attacker.invalid/path?x=1", "/%2f%2fattacker.invalid/?x=y"} {
		response := plain.call("GET", path, "", 308)
		if response.Header.Get("Location") != settings.HTTPSURL+path || len(response.Cookies()) != 0 {
			t.Fatal("unsafe or inaccurate redirect", path, response.Header)
		}
		response.Body.Close()
	}
	response := plain.call("POST", "/api/v1/session/login", `{"password":"not-a-password"}`, 308)
	if len(response.Cookies()) != 0 {
		t.Fatal("HTTP issued cookie")
	}
	response.Body.Close()
	for _, client := range []*testClient{plain, secure} {
		req, _ := http.NewRequest("GET", client.base+"/?next=https://attacker.invalid", nil)
		req.Host = "attacker.invalid:" + strconv.Itoa(config.Port)
		req.Header.Set("X-Forwarded-Host", "localhost")
		res, err := client.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 || res.Header.Get("Location") != "" {
			t.Fatal("forged Host accepted", res.StatusCode)
		}
		req, _ = http.NewRequest("POST", client.base+"/api/v1/session/login", strings.NewReader(`{}`))
		req.Header.Set("Origin", "https://attacker.invalid")
		res, err = client.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Fatal("cross origin accepted", res.StatusCode)
		}
	}
	response = secure.call("GET", "/", "", 200)
	if response.Header.Get("Strict-Transport-Security") != "" {
		t.Fatal("HSTS would incorrectly upgrade the distinct HTTP port in browsers")
	}
	response.Body.Close()
	passwordLogin(t, secure, testPassword)
	secure.call("GET", "/api/v1/library", "", 200).Body.Close()
	for _, cookie := range secure.client.Jar.Cookies(mustSharingURL(t, secure.base)) {
		if !strings.HasPrefix(cookie.Name, "__Host-") {
			t.Fatal("HTTPS cookie is not __Host scoped", cookie.Name)
		}
	}
	primary, secondary := h.browser, h.browserHTTP
	owner.call("POST", "/api/v1/desktop/browser/stop", `{}`, 200).Body.Close()
	if primary.ctx.Err() == nil || secondary.ctx.Err() == nil || h.State(true).Browser.Running {
		t.Fatal("both transports must stop")
	}
	if _, err := os.Stat(h.AccessFile()); !os.IsNotExist(err) {
		t.Fatal("stale access file", err)
	}
	owner.call("POST", sharingPath, encoded(t, start), 200).Body.Close()
	secure.call("GET", "/api/v1/library", "", 401).Body.Close()
}

func mustSharingURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	value, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestRemoteSharingDualSessionAudiencesAndRevocation(t *testing.T) {
	h, store, owner := productionHost(t)
	setupOwner(t, owner)
	principal := createNamed(t, owner, "sharing-viewer", "viewer")
	config := defaultRemoteSharing()
	config.Port, config.ForceHTTPS = sharingPair(t), false
	command := RemoteSharingCommand{Action: "start", Config: config}
	settings := decodeResponse[RemoteSharingDTO](t, owner.call("POST", sharingPath, encoded(t, command), 200))
	identity, err := readSharingIdentity(filepath.Join(h.root, "remote-sharing-identity.pem"))
	if err != nil {
		t.Fatal(err)
	}
	plain := sharingClient(t, settings.HTTPURL, identity.Leaf)
	secure := sharingClient(t, settings.HTTPSURL, identity.Leaf)
	token := issueEnrollment(t, owner, principal.ID, "viewer", "enroll")
	exchangeEnrollment(t, plain, token.Token)
	exchangeEnrollment(t, secure, token.Token)
	for _, transport := range []struct {
		source *testClient
		target *testClient
		name   string
	}{
		{plain, secure, h.browser.cookie},
		{secure, plain, h.browserHTTP.cookie},
	} {
		impostor := sharingClient(t, transport.target.base, identity.Leaf)
		cookies := transport.source.client.Jar.Cookies(mustSharingURL(t, transport.source.base))
		if len(cookies) != 1 {
			t.Fatal("expected one session cookie", cookies)
		}
		impostor.client.Jar.SetCookies(mustSharingURL(t, impostor.base), []*http.Cookie{{Name: transport.name, Value: cookies[0].Value, Path: "/"}})
		impostor.call("GET", "/api/v1/library", "", 401).Body.Close()
	}
	plainEnd, secureEnd := eventEnd(t, plain), eventEnd(t, secure)
	owner.call("POST", "/api/v1/access/tokens/revoke", encoded(t, AccessRevokeCommand{ID: token.Credential.ID}), 200).Body.Close()
	awaitEventEnd(t, plainEnd)
	awaitEventEnd(t, secureEnd)
	plain.call("GET", "/api/v1/library", "", 401).Body.Close()
	secure.call("GET", "/api/v1/library", "", 401).Body.Close()
	namedLogin(t, plain, "sharing-viewer")
	namedLogin(t, secure, "sharing-viewer")
	plainEnd, secureEnd = eventEnd(t, plain), eventEnd(t, secure)
	h.revokePrincipal(catalog.ID(principal.ID))
	awaitEventEnd(t, plainEnd)
	awaitEventEnd(t, secureEnd)
	// Principal revocation cancels cached work; explicit Stop also revokes durable audiences.
	owner.call("POST", "/api/v1/desktop/browser/stop", `{}`, 200).Body.Close()
	owner.call("POST", sharingPath, encoded(t, command), 200).Body.Close()
	plain.call("GET", "/api/v1/library", "", 401).Body.Close()
	secure.call("GET", "/api/v1/library", "", 401).Body.Close()
	namedLogin(t, plain, "sharing-viewer")
	namedLogin(t, secure, "sharing-viewer")
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if sessions, err := store.RemoteSessions(context.Background(), h.now().Unix()); err != nil || len(sessions) != 0 {
		t.Fatal("Close left simplified-sharing session audiences active", sessions, err)
	}
	for _, port := range []int{config.Port, config.Port + 1} {
		socket, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Fatal("Close leaked listener", err)
		}
		socket.Close()
	}
}

func TestRemoteSharingStopBeforeServeAndUnexpectedFailure(t *testing.T) {
	t.Run("stop before serve", func(t *testing.T) {
		h, _ := testHost(t)
		socket, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := socket.Addr().String()
		l, err := h.prepareListener(socket, address, false, bootstrap.ServerConfig{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.stop(); err != nil {
			t.Fatal(err)
		}
		again, err := net.Listen("tcp", address)
		if err != nil {
			t.Fatal("unserved socket leaked", err)
		}
		again.Close()
		h.serveListener(l)
	})
	t.Run("secondary failure stops both", func(t *testing.T) {
		h, _, owner := productionHost(t)
		config := defaultRemoteSharing()
		config.Port = sharingPair(t)
		owner.call("POST", sharingPath, encoded(t, RemoteSharingCommand{Action: "start", Config: config}), 200).Body.Close()
		primary, secondary := h.browser, h.browserHTTP
		if err := secondary.socket.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case failure := <-h.Errors:
			if failure.Err == nil || failure.Desktop || primary.ctx.Err() == nil || secondary.ctx.Err() == nil {
				t.Fatal(failure)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("listener error was not surfaced")
		}
		if h.State(true).Browser.Running {
			t.Fatal("secondary listener failure left primary running")
		}
		if _, err := os.Stat(h.AccessFile()); !os.IsNotExist(err) {
			t.Fatal("unexpected failure left access file", err)
		}
	})
}
func TestRemoteSharingProtocolCombinationsAndAtomicRollback(t *testing.T) {
	h, _, owner := productionHost(t)
	setupOwner(t, owner)
	config := defaultRemoteSharing()
	config.Port = sharingPair(t)
	occupied, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(config.Port)))
	if err != nil {
		t.Fatal(err)
	}
	command := RemoteSharingCommand{Action: "start", Config: config}
	owner.call("POST", sharingPath, encoded(t, command), 409).Body.Close()
	if h.State(true).Browser.Running {
		t.Fatal("partial startup")
	}
	free, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(config.Port+1)))
	if err != nil {
		t.Fatal("first HTTPS socket leaked after HTTP bind failure", err)
	}
	free.Close()
	occupied.Close()
	if _, err := os.Stat(h.AccessFile()); !os.IsNotExist(err) {
		t.Fatal("failed start published access file", err)
	}
	for _, protocols := range []struct {
		name  string
		http  bool
		https bool
	}{{"HTTPS only", false, true}, {"HTTP only", true, false}, {"dual unforced", true, true}} {
		t.Run(protocols.name, func(t *testing.T) {
			config.Port = sharingPair(t)
			config.AllowHTTP, config.EnableHTTPS, config.ForceHTTPS = protocols.http, protocols.https, false
			command.Config = config
			result := decodeResponse[RemoteSharingDTO](t, owner.call("POST", sharingPath, encoded(t, command), 200))
			identity, err := readSharingIdentity(filepath.Join(h.root, "remote-sharing-identity.pem"))
			if err != nil {
				t.Fatal(err)
			}
			for _, protocol := range []struct {
				enabled bool
				url     string
				port    int
			}{{protocols.http, result.HTTPURL, config.Port}, {protocols.https, result.HTTPSURL, config.Port + 1}} {
				if !protocol.enabled {
					socket, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(protocol.port)))
					if err != nil {
						t.Fatal("disabled protocol bound a socket", err)
					}
					socket.Close()
					continue
				}
				client := sharingClient(t, protocol.url, identity.Leaf)
				response := client.call("GET", "/", "", 200)
				if response.Header.Get("Strict-Transport-Security") != "" {
					t.Fatal("automatic sharing must not set HSTS, even with HTTP currently disabled")
				}
				response.Body.Close()
				passwordLogin(t, client, testPassword)
				client.call("GET", "/api/v1/library", "", 200).Body.Close()
			}
			owner.call("POST", "/api/v1/desktop/browser/stop", `{}`, 200).Body.Close()
		})
	}
	if sessions, err := h.store.RemoteSessions(context.Background(), h.now().Unix()); err != nil || len(sessions) != 0 {
		t.Fatal("stop left remote sessions", sessions, err)
	}
}

func TestRemoteSharingIdentityFailureNeverFallsBackToHTTP(t *testing.T) {
	h, desktopURL := testHost(t)
	owner := desktopClient(t, desktopURL)
	config := defaultRemoteSharing()
	config.Port = sharingPair(t)
	if err := os.WriteFile(filepath.Join(h.root, "remote-sharing-identity.pem"), []byte("damaged protected identity"), 0600); err != nil {
		t.Fatal(err)
	}
	owner.call("GET", sharingPath, "", 409).Body.Close()
	owner.call("POST", sharingPath, encoded(t, RemoteSharingCommand{Action: "start", Config: config}), 409).Body.Close()
	if h.State(true).Browser.Running {
		t.Fatal("damaged identity was silently replaced or HTTP fallback started")
	}
	for _, port := range []int{config.Port, config.Port + 1} {
		socket, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Fatal("identity failure left a bound socket", err)
		}
		socket.Close()
	}
}
