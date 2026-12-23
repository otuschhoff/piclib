package runtimehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/drivesync"
)

type driveOAuthTransport struct{ exchanges atomic.Int64 }

func (transport *driveOAuthTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body := `{}`
	switch {
	case request.URL.Host == "oauth2.googleapis.com" && request.URL.Path == "/token":
		if err := request.ParseForm(); err != nil || request.PostForm.Get("code_verifier") == "" || request.PostForm.Get("code") != "synthetic-authorization-code" {
			return nil, fmt.Errorf("invalid synthetic PKCE exchange")
		}
		transport.exchanges.Add(1)
		body = `{"access_token":"synthetic-access","refresh_token":"synthetic-refresh","token_type":"Bearer","expires_in":3600,"scope":"https://www.googleapis.com/auth/drive.file"}`
	case request.URL.Host == "www.googleapis.com" && request.URL.Path == "/drive/v3/about":
		body = `{"user":{"permissionId":"synthetic-account","emailAddress":"owner@example.test","displayName":"Synthetic owner"}}`
	case request.URL.Host == "oauth2.googleapis.com" && request.URL.Path == "/revoke":
	default:
		return nil, fmt.Errorf("unexpected synthetic OAuth endpoint %s%s", request.URL.Host, request.URL.Path)
	}
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func driveOAuthHost(t *testing.T) (*Host, *testClient, *testClient, *driveOAuthTransport) {
	t.Helper()
	h, store, owner := productionHost(t)
	h.SetActions(Actions{OpenOAuthURL: func(string) error { return nil }})
	setupOwner(t, owner)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browserOwner := clientFor(t, h.browser.url)
	passwordLogin(t, browserOwner, testPassword)
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secretDirectory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secretDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "synthetic-client.json")
	config, err := json.Marshal(map[string]any{"web": map[string]any{
		"client_id": "synthetic.apps.googleusercontent.com", "client_secret": "synthetic-secret",
		"auth_uri": "https://accounts.google.com/o/oauth2/auth", "token_uri": "https://oauth2.googleapis.com/token",
		"redirect_uris": []string{"http://localhost:8080/auth/callback"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	transport := &driveOAuthTransport{}
	service, err := drivesync.New(drivesync.Config{
		Store: store, Library: h.root, OAuthConfigPath: configPath,
		SecretDirectory: secretDirectory, HTTPClient: &http.Client{Transport: transport},
	})
	if err != nil {
		var failure *driveprovider.Error
		if errors.As(err, &failure) {
			t.Fatalf("synthetic OAuth setup: %s (%s)", failure.Kind, failure.Operation)
		}
		t.Fatal(err)
	}
	h.SetDrive(service)
	return h, owner, browserOwner, transport
}

func receiveDriveCallback(t *testing.T, h *Host, authorization string, expected int, hostOverride string) {
	t.Helper()
	auth, err := url.Parse(authorization)
	if err != nil || auth.Query().Get("state") == "" {
		t.Fatal("invalid synthetic authorization URL")
	}
	target := h.browser.url + "/auth/callback?" + url.Values{"state": {auth.Query().Get("state")}, "code": {"synthetic-authorization-code"}}.Encode()
	request, err := http.NewRequest("GET", target, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", "https://accounts.google.com")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	redirect, err := url.Parse(auth.Query().Get("redirect_uri"))
	if err != nil {
		t.Fatal("invalid registered synthetic callback")
	}
	request.Host = redirect.Host
	if hostOverride != "" {
		request.Host = hostOverride
	}
	response, err := (&http.Client{}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil || response.StatusCode != expected {
		t.Fatalf("synthetic callback status %d, expected %d; read error %v", response.StatusCode, expected, readErr)
	}
	if strings.Contains(string(body), "synthetic-authorization-code") || strings.Contains(string(body), auth.Query().Get("state")) || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("callback exposed private query data or allowed caching")
	}
	if expected == 200 && strings.Contains(string(body), h.desktop.url) {
		t.Fatal("desktop OAuth callback must not link the system browser to the private desktop loopback URL")
	}
}

func driveFinishRejected(t *testing.T, client *testClient, receipt string) {
	t.Helper()
	request, err := http.NewRequest("POST", client.base+"/api/v1/drive/finish", strings.NewReader(encoded(t, DriveFinishCommand{Confirmed: true, Receipt: receipt})))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", client.base)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Piclib-CSRF", client.session.CSRF)
	response, err := client.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode < 400 {
		t.Fatal("unbound or replayed OAuth finish accepted")
	}
}

func TestDriveOAuthCallbackRequiresOriginalSessionFinishAndRejectsReplay(t *testing.T) {
	h, owner, browserOwner, transport := driveOAuthHost(t)
	// Browser owner cannot set up or change the Drive sync backend.
	for _, route := range []string{"config", "config/clear", "connect", "disconnect", "folder", "selection", "selection/state"} {
		browserOwner.call("POST", "/api/v1/drive/"+route, `{"confirmed":true}`, 403).Body.Close()
	}
	authorization := decodeResponse[DriveConnectDTO](t, owner.call("POST", "/api/v1/drive/connect", encoded(t, DriveConfirmCommand{Confirmed: true}), 200))
	receiveDriveCallback(t, h, authorization.URL, 400, "unrelated.example")
	receiveDriveCallback(t, h, authorization.URL, 200, "")
	if transport.exchanges.Load() != 0 {
		t.Fatal("cross-site callback exchanged tokens without original owner confirmation")
	}
	receipt := decodeResponse[DriveConnectReceiptDTO](t, owner.call("GET", "/api/v1/drive/connect", "", 200))
	if !receipt.Ready || receipt.Receipt == "" {
		t.Fatal("original owner could not recover its private receipt")
	}
	driveFinishRejected(t, browserOwner, receipt.Receipt)
	driveFinishRejected(t, owner, "wrong-receipt")
	if transport.exchanges.Load() != 0 {
		t.Fatal("unbound owner or invalid receipt reached OAuth token endpoint")
	}
	result := decodeResponse[OK](t, owner.call("POST", "/api/v1/drive/finish", encoded(t, DriveFinishCommand{Confirmed: true, Receipt: receipt.Receipt}), 200))
	if !result.OK || transport.exchanges.Load() != 1 {
		t.Fatal("explicit owner finish did not exchange exactly once")
	}
	status := decodeResponse[DriveStatusDTO](t, owner.call("GET", "/api/v1/drive/status", "", 200))
	if !status.Connected {
		t.Fatal("finished OAuth connection not visible")
	}
	driveFinishRejected(t, owner, receipt.Receipt)
	if transport.exchanges.Load() != 1 {
		t.Fatal("OAuth finish replay exchanged another token")
	}
	if _, err := h.drive.Status(context.Background()); err == nil {
		t.Fatal("service status accepted missing owner authority")
	}
}

func TestDriveOAuthCallbackAfterOriginalSessionLogoutDoesNotExchange(t *testing.T) {
	h, owner, _, transport := driveOAuthHost(t)
	authorization := decodeResponse[DriveConnectDTO](t, owner.call("POST", "/api/v1/drive/connect", encoded(t, DriveConfirmCommand{Confirmed: true}), 200))
	owner.call("POST", "/api/v1/session/logout", `{}`, 200).Body.Close()
	receiveDriveCallback(t, h, authorization.URL, 403, "")
	if transport.exchanges.Load() != 0 {
		t.Fatal("revoked original session exchanged OAuth tokens")
	}
}

func TestDriveDesktopAdminCanConfigureAndClearCredentials(t *testing.T) {
	h, store, owner := productionHost(t)
	setupOwner(t, owner)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	// Mark the test browser listener as handling :8080 so this test never collides
	// with a live Piclib instance already listening on localhost:8080.
	h.listen = "127.0.0.1:8080"
	browserOwner := clientFor(t, h.browser.url)
	passwordLogin(t, browserOwner, testPassword)
	secretDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secretDir, 0700); err != nil {
		t.Fatal(err)
	}
	service, err := drivesync.New(drivesync.Config{Store: store, Library: h.root, SecretDirectory: secretDir})
	if err != nil {
		t.Fatal(err)
	}
	h.SetDrive(service)

	// Initially unconfigured.
	before := decodeResponse[DriveStatusDTO](t, owner.call("GET", "/api/v1/drive/status", "", 200))
	if before.Configured {
		t.Fatal("expected unconfigured Drive initially")
	}

	// Browser owner is rejected even with valid credentials.
	cmd := DriveConfigCommand{ClientID: "desktop-gui.apps.googleusercontent.com", ClientSecret: "desktop-secret", Confirmed: true}
	browserOwner.call("POST", "/api/v1/drive/config", encoded(t, cmd), 403).Body.Close()

	// Desktop admin configures credentials via Client ID + Secret (live, no restart).
	configured := decodeResponse[DriveStatusDTO](t, owner.call("POST", "/api/v1/drive/config", encoded(t, cmd), 200))
	if !configured.Configured {
		t.Fatal("expected Drive to be configured after desktop admin POST /api/v1/drive/config")
	}

	// Persists across drivesync.New restart without CLI OAuthConfigPath.
	reloaded, err := drivesync.New(drivesync.Config{Store: store, Library: h.root, SecretDirectory: secretDir})
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.OAuthRedirectURI() == "" {
		t.Fatal("expected GUI-saved OAuth credentials to auto-load on restart")
	}

	// Browser owner cannot clear credentials.
	browserOwner.call("POST", "/api/v1/drive/config/clear", encoded(t, DriveConfirmCommand{Confirmed: true}), 403).Body.Close()

	// Desktop admin can clear credentials.
	cleared := decodeResponse[DriveStatusDTO](t, owner.call("POST", "/api/v1/drive/config/clear", encoded(t, DriveConfirmCommand{Confirmed: true}), 200))
	if cleared.Configured {
		t.Fatal("expected Drive to be unconfigured after desktop admin clear")
	}
}
