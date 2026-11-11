package testutil

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

//go:embed testdata/*
var fixtures embed.FS

type fixtureRecord struct {
	SHA256 string `json:"sha256"`
	Origin string `json:"origin"`
}

func fixtureBytes(name string) ([]byte, string, error) {
	if !fs.ValidPath(name) {
		return nil, "", fmt.Errorf("invalid fixture path %q", name)
	}
	manifest, err := fixtures.ReadFile("testdata/manifest.json")
	if err != nil {
		return nil, "", fmt.Errorf("read fixture manifest: %w", err)
	}
	var records map[string]fixtureRecord
	if err := json.Unmarshal(manifest, &records); err != nil {
		return nil, "", fmt.Errorf("decode fixture manifest: %w", err)
	}
	record, ok := records[name]
	if !ok {
		return nil, "", fmt.Errorf("fixture %q is not in the manifest", name)
	}
	digest, err := hex.DecodeString(record.SHA256)
	if err != nil || len(digest) != sha256.Size || record.Origin == "" {
		return nil, "", fmt.Errorf("invalid fixture manifest entry for %q", name)
	}
	data, err := fixtures.ReadFile("testdata/" + name)
	if err != nil {
		return nil, "", fmt.Errorf("read fixture %q: %w", name, err)
	}
	actual := fmt.Sprintf("%x", sha256.Sum256(data))
	if actual != record.SHA256 {
		return nil, "", fmt.Errorf("fixture %q checksum mismatch: got %s, want %s", name, actual, record.SHA256)
	}
	return data, record.SHA256, nil
}

// Fixture creates a read-only, checksum-guarded copy; mutation tests use WritableFixture instead.
func Fixture(t testing.TB, name string) string {
	t.Helper()
	path, expected := materialize(t, name, 0o444)
	t.Cleanup(func() {
		if err := VerifySHA256(path, expected); err != nil {
			t.Errorf("read-only fixture was changed: %v", err)
		}
	})
	return path
}

func WritableFixture(t testing.TB, name string) string {
	t.Helper()
	path, _ := materialize(t, name, 0o600)
	return path
}

func materialize(t testing.TB, name string, mode fs.FileMode) (string, string) {
	t.Helper()
	data, digest, err := fixtureBytes(name)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	return path, digest
}

func VerifySHA256(path, expected string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open fixture: %w", err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return fmt.Errorf("hash fixture: %w", err)
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if actual != expected {
		return fmt.Errorf("fixture %q checksum mismatch: got %s, want %s", path, actual, expected)
	}
	return nil
}
