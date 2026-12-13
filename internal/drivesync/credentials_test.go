package drivesync

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestOAuthBoundCallbackProtectedPersistenceAndDisconnect(t *testing.T) {
	f := fixture(t, false)
	configPath := filepath.Join(f.base, "client.json")
	content := `{"web":{"client_id":"test.apps.googleusercontent.com","client_secret":"synthetic-not-a-real-client-secret","auth_uri":"https://accounts.google.com/o/oauth2/v2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost:8080/auth/callback"]}}`
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := driveprovider.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	tokenRequests := 0
	var tokenHook func()
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch {
		case r.URL.Host == "oauth2.googleapis.com" && r.URL.Path == "/token":
			tokenRequests++
			if tokenHook != nil {
				hook := tokenHook
				tokenHook = nil
				hook()
			}
			body = `{"access_token":"synthetic-access-canary","refresh_token":"synthetic-refresh-canary","token_type":"Bearer","expires_in":3600,"scope":"https://www.googleapis.com/auth/drive.file"}`
		case r.URL.Host == "www.googleapis.com" && strings.HasSuffix(r.URL.Path, "/about"):
			body = `{"user":{"permissionId":"account","emailAddress":"fixture@example.invalid","displayName":"Fixture"}}`
		default:
			t.Errorf("unexpected OAuth request %s %s", r.Method, r.URL.Host)
			return nil, errors.New("unexpected request")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	f.service.cfg.HTTPClient = client
	f.service.oauth, err = driveprovider.NewOAuth(c, client)
	if err != nil {
		t.Fatal(err)
	}
	link, err := f.service.BeginConnect(f.ctx, "owner-browser-session")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	state := u.Query().Get("state")
	callback := url.Values{"state": {state}, "code": {"disposable-synthetic-code"}}
	if err := f.service.CompleteConnect(f.ctx, "different-session", callback); !errors.Is(err, catalog.ErrForbidden) {
		t.Fatalf("cross-session callback accepted: %v", err)
	}
	if tokenRequests != 0 {
		t.Fatal("unbound callback reached token endpoint")
	}
	receipt, err := f.service.ReceiveCallback(f.ctx, "owner-browser-session", callback)
	if err != nil {
		t.Fatal(err)
	}
	if tokenRequests != 0 {
		t.Fatal("cross-site callback exchanged credentials before explicit finish")
	}
	if _, err := os.Stat(filepath.Join(f.service.cfg.SecretDirectory, "drive.secret")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("callback persisted credentials before finish")
	}
	pending, err := f.service.PendingConnect(f.ctx, "owner-browser-session")
	if err != nil || pending != receipt {
		t.Fatal("original session could not retrieve receipt")
	}
	other, err := f.service.PendingConnect(f.ctx, "different-session")
	if err != nil || other != "" {
		t.Fatal("receipt leaked to another owner session")
	}
	if err := f.service.FinishConnect(f.ctx, "different-session", receipt); !errors.Is(err, catalog.ErrForbidden) {
		t.Fatal("other session finished callback")
	}
	if err := f.service.FinishConnect(f.ctx, "owner-browser-session", receipt); err != nil {
		t.Fatal(err)
	}
	if tokenRequests != 1 {
		t.Fatalf("exchanges=%d", tokenRequests)
	}
	if err := f.service.CompleteConnect(f.ctx, "owner-browser-session", callback); !errors.Is(err, catalog.ErrForbidden) {
		t.Fatal("callback replay accepted")
	}
	secret := filepath.Join(f.service.cfg.SecretDirectory, "drive.secret")
	info, err := os.Lstat(secret)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("secret is not private: %v", err)
	}
	raw, err := os.ReadFile(secret)
	if err != nil || !strings.Contains(string(raw), "synthetic-refresh-canary") {
		t.Fatal("credential was not durably stored outside catalog")
	}
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(filepath.Join(f.service.cfg.Library, "catalog.sqlite") + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "synthetic-refresh-canary") || strings.Contains(string(data), "synthetic-access-canary") {
			t.Fatal("credential leaked into database/WAL")
		}
	}
	if err := f.service.Close(); err != nil {
		t.Fatal(err)
	}
	// Restart can restore the opaque credential only while the catalog says
	// connected; a restored/disconnected account cannot silently reuse it.
	f.service = &Service{cfg: f.service.cfg, oauth: f.service.oauth, flows: map[string]pendingFlow{}, running: map[string]context.CancelFunc{}}
	if _, _, err := f.service.client(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Disconnect(f.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(secret); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("disconnect retained credential")
	}
	if _, _, err := f.service.client(f.ctx); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("disconnect silently restored credential: %v", err)
	}
	link, err = f.service.BeginConnect(f.ctx, "owner-browser-session")
	if err != nil {
		t.Fatal(err)
	}
	u, err = url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	callback = url.Values{"state": {u.Query().Get("state")}, "code": {"synthetic-racing-code"}}
	receipt, err = f.service.ReceiveCallback(f.ctx, "owner-browser-session", callback)
	if err != nil {
		t.Fatal(err)
	}
	tokenHook = func() {
		if err := f.service.Disconnect(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.service.FinishConnect(f.ctx, "owner-browser-session", receipt); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("in-flight callback undid disconnect: %v", err)
	}
	if _, err := os.Lstat(secret); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("late callback recreated disconnected credential")
	}
	link, err = f.service.BeginConnect(f.ctx, "owner-browser-session")
	if err != nil {
		t.Fatal(err)
	}
	u, err = url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	callback = url.Values{"state": {u.Query().Get("state")}, "code": {"synthetic-closing-code"}}
	receipt, err = f.service.ReceiveCallback(f.ctx, "owner-browser-session", callback)
	if err != nil {
		t.Fatal(err)
	}
	tokenHook = func() {
		if err := f.service.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.service.FinishConnect(f.ctx, "owner-browser-session", receipt); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("in-flight callback reopened closed service: %v", err)
	}
	if _, err := os.Lstat(secret); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("late callback recreated credential after service close")
	}
}
func TestDriveAuthorityCannotBeAssumedWithoutCurrentOwner(t *testing.T) {
	f := fixture(t, false)
	if _, err := f.service.Status(context.Background()); !errors.Is(err, catalog.ErrForbidden) {
		t.Fatalf("missing authority accepted: %v", err)
	}
	p, _ := catalog.ContextAuthority(f.ctx)
	p.Principal.Role = "editor"
	ctx := catalog.WithAuthority(context.Background(), p)
	if _, err := f.service.Status(ctx); !errors.Is(err, catalog.ErrForbidden) {
		t.Fatalf("editor gained owner Drive access: %v", err)
	}
	p, _ = catalog.ContextAuthority(f.ctx)
	p.Principal.Revision++
	if _, err := f.service.Status(catalog.WithAuthority(context.Background(), p)); !errors.Is(err, catalog.ErrForbidden) {
		t.Fatal("stale principal accepted")
	}
}
