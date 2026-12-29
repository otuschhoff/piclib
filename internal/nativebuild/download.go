package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func verified(path, digest string) bool {
	data, err := os.ReadFile(path)
	return err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == digest
}

var (
	downloadClient = &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
		},
	}
	downloadMaxAttempts = 3
	downloadRetryDelay  = 2 * time.Second
)

func downloadOnce(address, digest, path string) (retryable bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false, err
	}
	response, err := downloadClient.Do(request)
	if err != nil {
		return true, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		canRetry := response.StatusCode == http.StatusRequestTimeout || response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500
		return canRetry, fmt.Errorf("download %s: %s", address, response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (128<<20)+1))
	if err != nil || len(data) > 128<<20 {
		return err != nil, fmt.Errorf("download failed or exceeded 128 MiB: %s: %w", address, err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return false, fmt.Errorf("download checksum mismatch: %s", address)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return false, err
	}
	return false, os.WriteFile(path, data, 0o600)
}

func download(address, digest, path string) error {
	return downloadAny([]string{address}, digest, path)
}

func downloadAny(addresses []string, digest, path string) error {
	if verified(path, digest) {
		return nil
	}
	if decoded, err := hex.DecodeString(digest); err != nil || len(decoded) != 32 || len(addresses) == 0 {
		return fmt.Errorf("invalid HTTPS/checksum manifest entry: %s", path)
	}
	for _, address := range addresses {
		if !strings.HasPrefix(address, "https://") {
			return fmt.Errorf("invalid HTTPS/checksum manifest entry: %s", path)
		}
	}
	attempts := max(1, downloadMaxAttempts)
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 && downloadRetryDelay > 0 {
			time.Sleep(downloadRetryDelay * time.Duration(1<<(attempt-1)))
		}
		anyRetryable := false
		for _, address := range addresses {
			retryable, err := downloadOnce(address, digest, path)
			if err == nil {
				return nil
			}
			lastErr = err
			if retryable {
				anyRetryable = true
			}
		}
		if !anyRetryable {
			return lastErr
		}
	}
	return lastErr
}
