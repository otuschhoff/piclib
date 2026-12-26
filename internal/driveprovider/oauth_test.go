package driveprovider

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func testConfig(t *testing.T) *Config {
	t.Helper()
	c, err := load(strings.NewReader(`{"installed":{"client_id":"test.apps.googleusercontent.com","client_secret":"server-secret","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func kindIs(t *testing.T, err error, want ErrorKind) {
	t.Helper()
	var got *Error
	if !errors.As(err, &got) || got.Kind != want {
		t.Fatalf("error = %v, want %s", err, want)
	}
}

func TestLoad(t *testing.T) {
	t.Parallel()
	base := `{"client_id":"test.apps.googleusercontent.com","client_secret":"server-secret","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost:8080/auth/callback"]}`
	for _, tt := range []struct {
		name, doc string
		ok        bool
	}{
		{"installed", `{"installed":` + base + `}`, true},
		{"web", `{"web":` + base + `}`, true},
		{"web HTTPS", `{"web":` + strings.ReplaceAll(base, RedirectURI, "https://piclib.example/auth/callback") + `}`, true},
		{"both", `{"web":` + base + `,"installed":` + base + `}`, false},
		{"unofficial token", `{"installed":` + strings.ReplaceAll(base, tokenURL, "https://evil.example/token") + `}`, false},
		{"unofficial auth", `{"installed":` + strings.ReplaceAll(base, authURL, authURL+"/evil") + `}`, false},
		{"no web secret", `{"web":` + strings.ReplaceAll(base, "server-secret", "") + `}`, false},
		{"bad redirect", `{"web":` + strings.ReplaceAll(base, RedirectURI, "http://evil.example/callback") + `}`, false},
		{"no client", `{"installed":` + strings.ReplaceAll(base, "test.apps.googleusercontent.com", "") + `}`, false},
		{"trailing data", `{"installed":` + base + `} {}`, false},
		{"oversize", strings.Repeat("x", responseLimit+1), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := load(strings.NewReader(tt.doc))
			if (err == nil) != tt.ok {
				t.Fatalf("load error = %v; want success %v", err, tt.ok)
			}
		})
	}
	if _, err := Load("./does-not-exist-oauth-config"); err == nil {
		t.Fatal("missing config accepted")
	}
}

func TestOAuthFlowRefreshAndRedaction(t *testing.T) {
	t.Parallel()
	var flow *Flow
	exchanges := 0
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		exchanges++
		if r.URL.String() != tokenURL || r.Method != http.MethodPost || r.URL.RawQuery != "" {
			t.Errorf("unexpected token destination")
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("unbounded token request")
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Form.Get("client_secret") != "server-secret" || r.Form.Get("client_id") != "test.apps.googleusercontent.com" {
			t.Error("missing server-side client credentials")
		}
		if exchanges == 1 {
			if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code_verifier") != flow.verifier || r.Form.Get("redirect_uri") != RedirectURI {
				t.Error("wrong PKCE exchange")
			}
			return reply(200, `{"access_token":"access-secret","refresh_token":"refresh-secret","token_type":"Bearer","expires_in":1,"scope":"`+Scope+`"}`), nil
		}
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-secret" {
			t.Error("wrong offline refresh")
		}
		return reply(200, `{"access_token":"refreshed-secret","token_type":"Bearer","expires_in":3600}`), nil
	})
	oauth, err := NewOAuth(testConfig(t), &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	var browserURL string
	flow, browserURL, err = oauth.Begin()
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(browserURL)
	q := u.Query()
	sum := sha256.Sum256([]byte(flow.verifier))
	if q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(sum[:]) || q.Get("code_challenge_method") != "S256" ||
		q.Get("access_type") != "offline" || q.Get("scope") != Scope || strings.Contains(browserURL, "server-secret") ||
		strings.Contains(browserURL, flow.verifier) {
		t.Fatal("invalid or secret-bearing browser URL")
	}
	_, err = flow.Complete(context.Background(), url.Values{"state": {"incorrect"}, "code": {"code"}})
	kindIs(t, err, Auth)
	if exchanges != 0 {
		t.Fatal("invalid state exchanged code")
	}
	session, err := flow.Complete(context.Background(), url.Values{"state": {q.Get("state")}, "code": {"code"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = flow.Complete(context.Background(), url.Values{"state": {q.Get("state")}, "code": {"code"}})
	kindIs(t, err, Auth)
	if flow.verifier != "" || flow.state != "" {
		t.Fatal("completed flow retained state or verifier")
	}
	auth, err := session.authorization(context.Background())
	if err != nil || auth != "Bearer refreshed-secret" || exchanges != 2 {
		t.Fatal("offline refresh failed")
	}
	for _, value := range []any{testConfig(t), oauth, flow, session} {
		for _, rendered := range []string{fmt.Sprint(value), fmt.Sprintf("%#v", value)} {
			if strings.Contains(rendered, "server-secret") || strings.Contains(rendered, "refresh-secret") || strings.Contains(rendered, "refreshed-secret") {
				t.Fatal("credential leaked by formatting")
			}
		}
		b, err := json.Marshal(value)
		if err != nil || string(b) != "{}" {
			t.Fatal("credential-bearing JSON")
		}
	}
	session.Close()
	_, err = session.authorization(context.Background())
	kindIs(t, err, Auth)
}

func TestOAuthRejectsUnsafeTokenAndRedirect(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, token string
	}{
		{"expanded scope", `{"access_token":"secret","token_type":"Bearer","expires_in":3600,"scope":"drive"}`},
		{"header injection", `{"access_token":"secret\r\nInjected: true","token_type":"Bearer","expires_in":3600}`},
		{"wrong type", `{"access_token":"secret","token_type":"MAC","expires_in":3600}`},
		{"huge expiration", `{"access_token":"secret","token_type":"Bearer","expires_in":9223372036854775807}`},
		{"bad JSON", `secret raw provider body`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o, _ := NewOAuth(testConfig(t), &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return reply(200, tt.token), nil
			})})
			_, err := o.exchange(context.Background(), make(url.Values))
			kindIs(t, err, Auth)
			if strings.Contains(err.Error(), "secret") {
				t.Fatal("provider secret in error")
			}
		})
	}
	calls := 0
	o, _ := NewOAuth(testConfig(t), &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		resp := reply(302, "secret")
		resp.Header.Set("Location", "https://evil.example/token")
		return resp, nil
	})})
	_, err := o.exchange(context.Background(), make(url.Values))
	kindIs(t, err, Auth)
	if calls != 1 {
		t.Fatal("followed credential redirect")
	}
}

func TestOAuthRegisteredRemoteCallback(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.web, c.redirects = true, []string{RedirectURI, "https://piclib.example/auth/callback"}
	for _, tt := range []struct {
		name, redirect string
		ok             bool
	}{
		{"localhost", RedirectURI, true},
		{"registered HTTPS", "https://piclib.example/auth/callback", true},
		{"unregistered", "https://evil.example/callback", false},
		{"userinfo", "https://secret@piclib.example/auth/callback", false},
		{"plaintext remote", "http://piclib.example/auth/callback", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o, err := NewOAuthWithRedirect(c, nil, tt.redirect)
			if (err == nil) != tt.ok {
				t.Fatalf("redirect accepted = %v", err == nil)
			}
			if err == nil && o.RedirectURI() != tt.redirect {
				t.Fatal("redirect mismatch")
			}
		})
	}
}

func TestSessionRefreshConcurrentAndRevoke(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	refreshes := 0
	o, _ := NewOAuth(testConfig(t), &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/revoke" {
			r.ParseForm()
			if r.Form.Get("token") != "refresh-secret" {
				t.Error("missing revocation token")
			}
			return reply(200, ""), nil
		}
		mu.Lock()
		refreshes++
		mu.Unlock()
		return reply(200, `{"access_token":"new-access","token_type":"Bearer","expires_in":3600}`), nil
	})})
	s := &Session{oauth: o, access: "old-access", refresh: "refresh-secret", expires: time.Now().Add(-time.Hour)}
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.authorization(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if refreshes != 1 {
		t.Fatalf("refresh count = %d", refreshes)
	}
	if err := s.Revoke(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.authorization(context.Background()); err == nil {
		t.Fatal("revoked session still usable")
	}
}

func TestClientReactive401SingleflightRefreshAndGETRetry(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	refreshes := 0
	var persisted [][]byte
	o, err := NewOAuth(testConfig(t), &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		refreshes++
		mu.Unlock()
		return reply(200, `{"access_token":"fresh-token","refresh_token":"rotated-refresh","token_type":"Bearer","expires_in":3600,"scope":"`+Scope+`"}`), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	s := &Session{oauth: o, access: "stale-token", refresh: "initial-refresh", expires: time.Now().UTC().Add(30 * time.Minute).Round(0)}
	s.SetOnRefresh(func(b []byte) {
		mu.Lock()
		persisted = append(persisted, append([]byte(nil), b...))
		mu.Unlock()
	})
	var calls int
	client, err := New(s, &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		if r.Header.Get("Authorization") == "Bearer stale-token" {
			return reply(401, `{"error":{"message":"invalid credentials"}}`), nil
		}
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			return reply(403, `{"error":{"message":"unexpected token"}}`), nil
		}
		return reply(200, `{"user":{"permissionId":"perm1","emailAddress":"a@example.com","displayName":"A"}}`), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, idErr := client.Identity(context.Background())
			errs <- idErr
		}()
	}
	wg.Wait()
	close(errs)
	for idErr := range errs {
		if idErr != nil {
			t.Fatalf("concurrent reactive 401 refresh failed: %v", idErr)
		}
	}
	if refreshes != 1 {
		t.Fatalf("expected singleflight refresh (1), got %d", refreshes)
	}
	if len(persisted) != 1 {
		t.Fatalf("expected 1 onRefresh callback, got %d", len(persisted))
	}
	restored, err := o.Restore(persisted[0])
	if err != nil || restored.refresh != "rotated-refresh" {
		t.Fatalf("rotated refresh token not persisted: err=%v", err)
	}

	// Verify transient 503 and 403 rateLimitExceeded on GET retry and succeed.
	var getAttempts int
	retryClient, err := New(s, &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		getAttempts++
		if getAttempts == 1 {
			return reply(503, `{"error":{"message":"backendError"}}`), nil
		}
		if getAttempts == 2 {
			return reply(403, `{"error":{"errors":[{"reason":"userRateLimitExceeded"}],"message":"Rate Limit Exceeded"}}`), nil
		}
		return reply(200, `{"user":{"permissionId":"perm1","emailAddress":"a@example.com","displayName":"A"}}`), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := retryClient.Identity(context.Background()); err != nil {
		t.Fatalf("expected GET 503 + 403 rateLimitExceeded retry to succeed, got %v", err)
	}
	if getAttempts != 3 {
		t.Fatalf("expected 3 GET attempts, got %d", getAttempts)
	}
}
