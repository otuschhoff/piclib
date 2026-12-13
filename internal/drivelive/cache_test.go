package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func cacheFixture(t *testing.T) (string, *driveprovider.OAuth, *driveprovider.Session) {
	t.Helper()
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	dir := ".live-cache-test-" + hex.EncodeToString(random)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	configPath := filepath.Join(dir, "client.json")
	if err := os.WriteFile(configPath, []byte(`{"installed":{"client_id":"test.apps.googleusercontent.com","client_secret":"server-canary","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := driveprovider.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	oauth, err := driveprovider.NewOAuth(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := json.Marshal(map[string]any{"client_id": "test.apps.googleusercontent.com", "scope": driveprovider.Scope, "access": "access-canary", "refresh": "refresh-canary", "expires": time.Now().Add(time.Hour).Unix()})
	session, err := oauth.Restore(secret)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	return filepath.Join(dir, "grant.json"), oauth, session
}

func TestProtectedEphemeralGrantCache(t *testing.T) {
	t.Parallel()
	path, oauth, session := cacheFixture(t)
	missing, folder, err := loadGrantCache(path, oauth)
	if err != nil || missing != nil || folder != "" {
		t.Fatal("missing cache did not request consent")
	}
	if err := saveGrantCache(path, session, "generated-folder"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("cache file not private0600")
	}
	restored, folder, err := loadGrantCache(path, oauth)
	if err != nil || restored == nil || folder != "generated-folder" {
		t.Fatalf("protected cache restore failed: %v", err)
	}
	restored.Close()
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 2 {
		t.Fatal("pending credential file leaked")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadGrantCache(path, oauth); err == nil {
		t.Fatal("insecure cache accepted")
	}
}

func TestCacheRejectsExpiredAndSymlink(t *testing.T) {
	t.Parallel()
	path, oauth, session := cacheFixture(t)
	if err := saveGrantCache(path, session, "generated-folder"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record grantCache
	if json.Unmarshal(raw, &record) != nil {
		t.Fatal("cache invalid")
	}
	record.Expires = time.Now().Add(-time.Minute).Unix()
	raw, _ = json.Marshal(record)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadGrantCache(path, oauth); err == nil {
		t.Fatal("expired cache accepted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("client.json", path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadGrantCache(path, oauth); err == nil {
		t.Fatal("symlink cache accepted")
	}
	if err := saveGrantCache(path, session, "generated-folder"); err == nil {
		t.Fatal("symlink cache overwritten")
	}
}
