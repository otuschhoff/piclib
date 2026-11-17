//go:build statisticsbrowser

package statistics_test

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestRealBrowserThumbnailCongestion(t *testing.T) {
	testRealBrowser(t, "congestion")
}

func thumbnailCongestionProxy(t *testing.T, upstream string) (string, string) {
	t.Helper()
	target, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	proxy.Transport = transport
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		if r.Context().Err() != nil {
			return
		}
		t.Logf("congestion fixture proxy: %v", err)
		http.Error(w, "congestion fixture upstream failed", http.StatusBadGateway)
	}
	direct := proxy.Director
	proxy.Director = func(r *http.Request) {
		direct(r)
		r.Host = target.Host
		if r.Header.Get("Origin") != "" {
			r.Header.Set("Origin", target.Scheme+"://"+target.Host)
		}
	}
	control := "/thumbnail-congestion-" + rand.Text()
	var mu sync.Mutex
	var gate chan struct{}
	var active, started, canceled, pages int
	release := func() {
		mu.Lock()
		defer mu.Unlock()
		if gate != nil {
			close(gate)
			gate = nil
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == control && r.Method == http.MethodGet {
			mu.Lock()
			state := map[string]int{"active": active, "started": started, "canceled": canceled, "pages": pages}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(state); err != nil {
				t.Errorf("write congestion state: %v", err)
			}
			return
		}
		if r.URL.Path == control+"/hold" && r.Method == http.MethodPost {
			mu.Lock()
			if gate != nil || active != 0 {
				mu.Unlock()
				http.Error(w, "previous congestion requests have not drained", http.StatusConflict)
				return
			}
			gate = make(chan struct{})
			started, canceled, pages = 0, 0, 0
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == control+"/release" && r.Method == http.MethodPost {
			release()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mu.Lock()
		wait := gate
		thumbnail := wait != nil && strings.HasPrefix(r.URL.Path, "/api/v1/media/files/") && strings.HasSuffix(r.URL.Path, "/thumbnail")
		if wait != nil && r.URL.Path == "/api/v1/library/browse" {
			pages++
		}
		if thumbnail {
			active++
			started++
		}
		mu.Unlock()
		if thumbnail {
			select {
			case <-wait:
			case <-r.Context().Done():
			}
			mu.Lock()
			active--
			if r.Context().Err() != nil {
				canceled++
			}
			mu.Unlock()
			if r.Context().Err() != nil {
				return
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		release()
		server.Close()
		transport.CloseIdleConnections()
	})
	return server.URL, server.URL + control
}
