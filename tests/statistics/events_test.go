//go:build statisticsbrowser

package statistics_test

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
)

func eventReconnectProxy(t *testing.T, upstream string) (string, string) {
	t.Helper()
	target, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	proxy.Transport = transport
	direct := proxy.Director
	proxy.Director = func(r *http.Request) {
		direct(r)
		r.Host = target.Host
		if r.Header.Get("Origin") != "" {
			r.Header.Set("Origin", target.Scheme+"://"+target.Host)
		}
	}
	control := "/event-disconnect-" + rand.Text()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != control || r.Method != http.MethodPost {
			proxy.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Length", "2")
		if _, err := fmt.Fprint(w, "ok"); err != nil {
			t.Errorf("write event-disconnect control: %v", err)
			return
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush event-disconnect control: %v", err)
			return
		}
		server.CloseClientConnections()
	}))
	t.Cleanup(func() { server.Close(); transport.CloseIdleConnections() })
	return server.URL, server.URL + control
}
