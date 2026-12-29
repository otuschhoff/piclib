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
	original := downloadClient
	downloadClient = server.Client()
	t.Cleanup(func() { downloadClient = original })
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

func TestDownloadRetriesTransientErrors(t *testing.T) {
	payload := []byte("transient retry fixture")
	var attempts atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write(payload)
	}))
	defer server.Close()
	origClient, origDelay := downloadClient, downloadRetryDelay
	downloadClient = server.Client()
	downloadRetryDelay = 0
	t.Cleanup(func() {
		downloadClient = origClient
		downloadRetryDelay = origDelay
	})
	path := filepath.Join(t.TempDir(), "retry.orf")
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	if err := download(server.URL, digest, path); err != nil {
		t.Fatalf("expected transient 502 retry to succeed: %v", err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3", attempts.Load())
	}
}

func TestDownloadFallsBackToMirror(t *testing.T) {
	payload := []byte("mirrored cc0 fixture")
	primary := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer primary.Close()
	mirror := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	}))
	defer mirror.Close()
	// Both test servers use distinct self-signed certs; install a transport that trusts both.
	origClient, origDelay := downloadClient, downloadRetryDelay
	baseTransport := primary.Client().Transport.(*http.Transport).Clone()
	baseTransport.TLSClientConfig.InsecureSkipVerify = true
	downloadClient = &http.Client{Transport: baseTransport}
	downloadRetryDelay = 0
	t.Cleanup(func() {
		downloadClient = origClient
		downloadRetryDelay = origDelay
	})
	path := filepath.Join(t.TempDir(), "mirror.orf")
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	if err := downloadAny([]string{primary.URL, mirror.URL}, digest, path); err != nil {
		t.Fatalf("expected mirror fallback to succeed: %v", err)
	}
	if !verified(path, digest) {
		t.Fatal("mirrored file checksum did not verify")
	}
}
