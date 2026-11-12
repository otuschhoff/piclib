package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestChecksumDownloadAndCache(t *testing.T) {
	payload := []byte("public native source fixture")
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write(payload)
	}))
	defer server.Close()
	original := http.DefaultClient
	http.DefaultClient = server.Client()
	t.Cleanup(func() { http.DefaultClient = original })
	path := filepath.Join(t.TempDir(), "source.tar.gz")
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	for range 2 {
		if err := download(server.URL, digest, path); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 1 {
		t.Fatal("verified source cache was not reused")
	}
	bad := filepath.Join(t.TempDir(), "invalid.tar.gz")
	if err := download(server.URL, fmt.Sprintf("%064d", 0), bad); err == nil {
		t.Fatal("incorrect source checksum accepted")
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatal("failed download left an apparent source archive")
	}
	if err := download("http://example.invalid", digest, bad); err == nil {
		t.Fatal("non-HTTPS source accepted")
	}
}
