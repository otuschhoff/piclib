package drivesync

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/operations"
)

func TestConfiguredFreshLibraryStartupDefaultsProtectedStoreOutsideBackup(t *testing.T) {
	base := t.TempDir()
	library := filepath.Join(base, "library")
	config := filepath.Join(base, "trusted-client.json")
	raw := `{"web":{"client_id":"test.apps.googleusercontent.com","client_secret":"synthetic-client-secret","auth_uri":"https://accounts.google.com/o/oauth2/v2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost:8080/auth/callback"]}}`
	if err := os.WriteFile(config, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := catalog.Open(context.Background(), library)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	noNetwork := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("startup attempted OAuth or provider network before owner connection")
		return nil, errors.New("startup network prohibited")
	})}
	cfg := Config{Store: store, Library: library, OAuthConfigPath: config, HTTPClient: noNetwork, Operations: &operations.Engine{Store: store, Library: library}}
	service, err := New(cfg)
	if err != nil {
		t.Fatalf("production-shaped fresh library with no owner password: %v", err)
	}
	protected := service.cfg.SecretDirectory
	rel, err := filepath.Rel(library, protected)
	if err != nil || rel == "." || !strings.HasPrefix(rel, "../") {
		t.Fatal("default protected credential directory could enter a library backup")
	}
	info, err := os.Lstat(protected)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("default protected credential directory is not private")
	}
	if service.OAuthRedirectURI() != "http://localhost:8080/auth/callback" || service.session != nil || service.provider != nil {
		t.Fatal("constructor did not remain configured but disconnected")
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	infoLibrary, err := store.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetOwnerHash(context.Background(), infoLibrary.Revision, strings.Repeat("x", 64)); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if restarted.cfg.SecretDirectory != protected || restarted.session != nil {
		t.Fatal("configured owner restart changed protected store or silently connected")
	}
	principal, err := store.PrincipalByName(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	ctx := catalog.WithAuthority(context.Background(), catalog.Authority{Principal: principal, Capability: catalog.AdminLibrary, Action: "test configured startup status"})
	status, err := restarted.Status(ctx)
	if err != nil || !status.Configured || status.Connected {
		t.Fatalf("configured owner startup status: %v", err)
	}
}
