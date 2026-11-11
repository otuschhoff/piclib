package main

import (
	"archive/tar"
	"compress/gzip"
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

type dependency struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	License string `json:"license"`
}

func verified(path, digest string) bool {
	data, err := os.ReadFile(path)
	return err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == digest
}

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
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", address, response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (128<<20)+1))
	if err != nil || len(data) > 128<<20 {
		return fmt.Errorf("download failed or exceeded 128 MiB: %s: %v", address, err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return fmt.Errorf("download checksum mismatch: %s", address)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func extract(archive, target string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	var total int64
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		parts := strings.SplitN(filepath.ToSlash(header.Name), "/", 2)
		if len(parts) != 2 || parts[1] == "" {
			continue
		}
		name := filepath.Clean(filepath.FromSlash(parts[1]))
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			return fmt.Errorf("unsafe archive entry: %s", header.Name)
		}
		path := filepath.Join(target, name)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += header.Size
			if header.Size < 0 || total > 512<<20 {
				return fmt.Errorf("archive exceeds extraction budget")
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			data, err := io.ReadAll(reader)
			if err != nil {
				return err
			}
			if err := os.WriteFile(path, data, os.FileMode(header.Mode)&0o755); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported archive entry type for %s", header.Name)
		}
	}
}
