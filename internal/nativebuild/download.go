package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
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

var downloadClient = &http.Client{Timeout: 3 * time.Minute}

func download(address, digest, path string) error {
	if verified(path, digest) {
		return nil
	}
	if decoded, err := hex.DecodeString(digest); err != nil || len(decoded) != 32 || !strings.HasPrefix(address, "https://") {
		return fmt.Errorf("invalid HTTPS/checksum manifest entry: %s", path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	response, err := downloadClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", address, response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (128<<20)+1))
	if err != nil || len(data) > 128<<20 {
		return fmt.Errorf("download failed or exceeded 128 MiB: %s: %w", address, err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return fmt.Errorf("download checksum mismatch: %s", address)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
