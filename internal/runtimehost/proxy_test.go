package runtimehost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"testing"

	"github.com/otuschhoff/piclib/internal/bootstrap"
)

func TestCatalogCancellationIsAnExplicitNonSuccess(t *testing.T) {
	h, _, _ := productionHost(t)
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		response := httptest.NewRecorder()
		h.desktop.catalogProblem(response, err)
		if response.Code != 503 {
			t.Fatalf("cancellation became an internal error or success: %d", response.Code)
		}
		problem := decodeResponse[APIProblem](t, response.Result())
		if problem.Code != "canceled" && problem.Code != "busy" {
			t.Fatalf("cancellation contract: %+v", problem)
		}
	}
}

func TestHTTPSProxyAuthenticatesApplicationAndRevokesEvents(t *testing.T) {
	h, _, desktop := productionHost(t)
	setupOwner(t, desktop)
	proxy := httptest.NewUnstartedServer(nil)
	defer proxy.Close()
	origin := "https://" + proxy.Listener.Addr().String()
	h.SetServerConfig(bootstrap.ServerConfig{PublicURL: origin})
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse("http://" + h.browser.socket.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	proxy.Config.Handler = &httputil.ReverseProxy{FlushInterval: -1, Rewrite: func(request *httputil.ProxyRequest) {
		request.SetURL(target)
		request.Out.Host = request.In.Host
	}}
	proxy.StartTLS()
	browser := clientFor(t, proxy.URL)
	browser.client.Transport = proxy.Client().Transport
	defer browser.client.CloseIdleConnections()
	passwordLogin(t, browser, testPassword)
	caps := decodeResponse[Capabilities](t, browser.call("GET", "/api/v1/capabilities", "", 200))
	if !caps.ReverseProxy || !caps.SecureTransport || caps.TLSConfigured || caps.CanSetupOwner {
		t.Fatalf("proxy capabilities: %+v", caps)
	}
	uri, _ := url.Parse(browser.base)
	outsider := clientFor(t, desktop.base)
	desktopURI, _ := url.Parse(desktop.base)
	cookies := browser.client.Jar.Cookies(uri)
	outsider.client.Jar.SetCookies(desktopURI, []*http.Cookie{{Name: h.desktop.cookie, Value: cookies[0].Value, Path: "/"}})
	outsider.call("GET", "/api/v1/library", "", 401).Body.Close()
	end := eventEnd(t, browser)
	browser.call("POST", "/api/v1/session/logout", `{}`, 200).Body.Close()
	awaitEventEnd(t, end)
	browser.call("GET", "/api/v1/library", "", 401).Body.Close()
}

func TestTLSFilesAreBoundedAndPrivate(t *testing.T) {
	cfg, _ := tlsFixture(t)
	if err := os.Chmod(cfg.TLSKey, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := validateTLS(cfg, "127.0.0.1:0"); err == nil {
		t.Fatal("publicly readable TLS key accepted")
	}
	if _, err := readTLSFile("/dev/zero", false); err == nil {
		t.Fatal("unbounded device accepted as TLS certificate")
	}
	if err := os.WriteFile(cfg.TLSCert, make([]byte, (1<<20)+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readTLSFile(cfg.TLSCert, false); err == nil {
		t.Fatal("oversized TLS certificate accepted")
	}
}
