package driveprovider

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	Scope       = "https://www.googleapis.com/auth/drive.file"
	RedirectURI = "http://localhost:8080/auth/callback"
	authURL     = "https://accounts.google.com/o/oauth2/auth"
	authURLV2   = "https://accounts.google.com/o/oauth2/v2/auth"
	tokenURL    = "https://oauth2.googleapis.com/token"
)

// Config is opaque to prevent credential serialization into application DTOs.
type Config struct {
	clientID, clientSecret string
	redirects              []string
	web                    bool
}

func (Config) String() string               { return "drive OAuth config [redacted]" }
func (c Config) GoString() string           { return c.String() }
func (Config) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

// Load reads a Google downloaded installed/web client configuration. Web
// credentials need a registered HTTPS or exact local callback and stay server-side.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, &Error{Kind: Invalid}
	}
	defer f.Close()
	return load(f)
}

// LoadBytes parses and validates a Google downloaded installed/web client
// configuration JSON document from memory.
func LoadBytes(data []byte) (*Config, error) {
	if len(data) == 0 {
		return nil, &Error{Kind: Invalid}
	}
	return load(bytes.NewReader(data))
}

// BuildInstalledConfig constructs and validates a canonical Google "installed"
// (Desktop app) OAuth client configuration JSON document from Client ID and
// Client Secret entered in the Desktop GUI.
func BuildInstalledConfig(clientID, clientSecret string) ([]byte, error) {
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	if clientID == "" {
		return nil, &Error{Kind: Invalid}
	}
	doc := map[string]any{
		"installed": map[string]any{
			"client_id":     clientID,
			"client_secret": clientSecret,
			"auth_uri":      authURL,
			"token_uri":     tokenURL,
			"redirect_uris": []string{RedirectURI},
		},
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, &Error{Kind: Invalid}
	}
	if _, err := LoadBytes(data); err != nil {
		return nil, err
	}
	return data, nil
}

func load(r io.Reader) (*Config, error) {
	type credentials struct {
		ClientID     string   `json:"client_id"`
		ClientSecret string   `json:"client_secret"`
		AuthURI      string   `json:"auth_uri"`
		TokenURI     string   `json:"token_uri"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	var document struct {
		Installed *credentials `json:"installed"`
		Web       *credentials `json:"web"`
	}
	if boundedJSON(r, &document) != nil || (document.Installed == nil) == (document.Web == nil) {
		return nil, &Error{Kind: Invalid}
	}
	c := document.Installed
	if c == nil {
		c = document.Web
	}
	if !strings.HasSuffix(c.ClientID, ".apps.googleusercontent.com") || len(c.ClientID) > 512 ||
		strings.ContainsAny(c.ClientID, "\r\n\t ") || (c.AuthURI != authURL && c.AuthURI != authURLV2) || c.TokenURI != tokenURL ||
		len(c.ClientSecret) > 4096 || strings.ContainsAny(c.ClientSecret, "\r\n") {
		return nil, &Error{Kind: Invalid}
	}
	if document.Web != nil {
		found := false
		for _, redirect := range c.RedirectURIs {
			u, err := url.Parse(redirect)
			found = found || redirect == RedirectURI || (err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "")
		}
		if !found || c.ClientSecret == "" {
			return nil, &Error{Kind: Invalid}
		}
	}
	return &Config{clientID: c.ClientID, clientSecret: c.ClientSecret, redirects: append([]string(nil), c.RedirectURIs...), web: document.Web != nil}, nil
}

type OAuth struct {
	config   Config
	client   *http.Client
	redirect string
}

func (OAuth) String() string               { return "drive OAuth [redacted]" }
func (o OAuth) GoString() string           { return o.String() }
func (OAuth) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

func NewOAuth(config *Config, client *http.Client) (*OAuth, error) {
	return NewOAuthWithRedirect(config, client, RedirectURI)
}

// NewOAuthWithRedirect selects a trusted, explicitly registered web callback.
// Only HTTPS callbacks or the exact local feasibility callback are accepted.
// Installed clients remain restricted to the local callback.
func NewOAuthWithRedirect(config *Config, client *http.Client, redirect string) (*OAuth, error) {
	if config == nil || config.clientID == "" {
		return nil, &Error{Kind: Invalid}
	}
	u, err := url.Parse(redirect)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Host == "" ||
		(redirect != RedirectURI && (u.Scheme != "https" || !config.web)) {
		return nil, &Error{Kind: Invalid}
	}
	if config.web {
		found := false
		for _, registered := range config.redirects {
			found = found || registered == redirect
		}
		if !found {
			return nil, &Error{Kind: Invalid}
		}
	}
	return &OAuth{config: *config, client: secureClient(client), redirect: redirect}, nil
}

func (o *OAuth) RedirectURI() string { return o.redirect }

type Flow struct {
	mu       sync.Mutex
	oauth    *OAuth
	state    string
	verifier string
	expires  time.Time
	used     bool
}

func (f *Flow) String() string             { return "drive OAuth flow [redacted]" }
func (f *Flow) GoString() string           { return f.String() }
func (*Flow) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

// Begin returns a browser-safe authorization URL and a one-use, ten-minute flow.
func (o *OAuth) Begin() (*Flow, string, error) {
	random := make([]byte, 64)
	if _, err := rand.Read(random); err != nil {
		return nil, "", &Error{Kind: Auth}
	}
	state := base64.RawURLEncoding.EncodeToString(random[:32])
	verifier := base64.RawURLEncoding.EncodeToString(random[32:])
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {o.config.clientID}, "redirect_uri": {o.redirect},
		"response_type": {"code"}, "scope": {Scope}, "access_type": {"offline"},
		"prompt": {"consent"}, "state": {state}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
	}
	return &Flow{oauth: o, state: state, verifier: verifier, expires: time.Now().Add(10 * time.Minute)}, authURLV2 + "?" + q.Encode(), nil
}

// Complete validates state before exchanging the code. Do not log callback URLs.
func (f *Flow) Complete(ctx context.Context, callback url.Values) (*Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.used || time.Now().After(f.expires) || len(callback["state"]) != 1 ||
		subtle.ConstantTimeCompare([]byte(callback.Get("state")), []byte(f.state)) != 1 {
		return nil, &Error{Kind: Auth}
	}
	f.used = true
	defer func() { f.state, f.verifier = "", "" }()
	code := callback.Get("code")
	if callback.Get("error") != "" || len(callback["code"]) != 1 || code == "" || len(code) > 8192 {
		return nil, &Error{Kind: Auth}
	}
	token, err := f.oauth.exchange(ctx, url.Values{
		"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {f.oauth.redirect}, "code_verifier": {f.verifier},
	})
	if err != nil {
		return nil, err
	}
	return &Session{oauth: f.oauth, access: token.Access, refresh: token.Refresh, expires: time.Now().UTC().Add(time.Duration(token.Expires) * time.Second).Round(0)}, nil
}

type tokenReply struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Type    string `json:"token_type"`
	Expires int64  `json:"expires_in"`
	Scope   string `json:"scope"`
}

func (o *OAuth) exchange(ctx context.Context, values url.Values) (tokenReply, error) {
	values.Set("client_id", o.config.clientID)
	if o.config.clientSecret != "" {
		values.Set("client_secret", o.config.clientSecret)
	}
	headers := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	resp, cancel, err := request(ctx, o.client, http.MethodPost, tokenURL, strings.NewReader(values.Encode()), headers)
	if err != nil {
		return tokenReply{}, err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return tokenReply{}, &Error{Kind: Auth, Status: resp.StatusCode}
	}
	var token tokenReply
	if boundedJSON(resp.Body, &token) != nil || token.Access == "" || len(token.Access) > 16384 ||
		strings.ContainsAny(token.Access, "\r\n") || len(token.Refresh) > 16384 ||
		token.Expires <= 0 || token.Expires > 86400 || !strings.EqualFold(token.Type, "Bearer") {
		return tokenReply{}, &Error{Kind: Auth}
	}
	// Scope omission is allowed by OAuth when unchanged; expanded grants are not.
	if token.Scope != "" && strings.Join(strings.Fields(token.Scope), " ") != Scope {
		return tokenReply{}, &Error{Kind: Auth}
	}
	return token, nil
}

// Session owns tokens and serializes refresh. Ordinary DTO serialization is
// redacted; restart recovery requires the explicit protected-secret-store API.
type Session struct {
	mu              sync.Mutex
	oauth           *OAuth
	access, refresh string
	expires         time.Time
	onRefresh       func([]byte)
}

func (*Session) String() string               { return "drive session [redacted]" }
func (s *Session) GoString() string           { return s.String() }
func (*Session) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

// SetOnRefresh registers a callback invoked with fresh MarshalSecret bytes
// whenever the session refreshes its OAuth token.
func (s *Session) SetOnRefresh(fn func([]byte)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onRefresh = fn
}

const proactiveRefreshMargin = 5 * time.Minute

func (s *Session) authorization(ctx context.Context) (string, error) {
	s.mu.Lock()
	if s.oauth == nil {
		s.mu.Unlock()
		return "", &Error{Kind: Auth}
	}
	var refreshed []byte
	var cb func([]byte)
	// Compare wall-clock UTC times so macOS sleep (which pauses Go's monotonic
	// clock) cannot mask an already-expired access token.
	if s.expires.Sub(time.Now().UTC()) < proactiveRefreshMargin {
		var err error
		refreshed, cb, err = s.refreshLocked(ctx)
		if err != nil {
			s.mu.Unlock()
			return "", err
		}
	}
	auth := "Bearer " + s.access
	s.mu.Unlock()
	if cb != nil && len(refreshed) > 0 {
		defer clear(refreshed)
		cb(refreshed)
	}
	return auth, nil
}

func (s *Session) hasRefresh() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.oauth != nil && s.refresh != ""
}

// forceRefresh handles a reactive HTTP 401 by refreshing the access token once
// across concurrent callers. If another worker already rotated away from
// failedAuth, the newly refreshed token is returned without another /token call.
func (s *Session) forceRefresh(ctx context.Context, failedAuth string) (string, error) {
	s.mu.Lock()
	if s.oauth == nil {
		s.mu.Unlock()
		return "", &Error{Kind: Auth}
	}
	if "Bearer "+s.access != failedAuth && s.expires.Sub(time.Now().UTC()) >= time.Minute {
		auth := "Bearer " + s.access
		s.mu.Unlock()
		return auth, nil
	}
	refreshed, cb, err := s.refreshLocked(ctx)
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	auth := "Bearer " + s.access
	s.mu.Unlock()
	if cb != nil && len(refreshed) > 0 {
		defer clear(refreshed)
		cb(refreshed)
	}
	return auth, nil
}

func (s *Session) refreshLocked(ctx context.Context) ([]byte, func([]byte), error) {
	if s.refresh == "" {
		return nil, nil, &Error{Kind: Auth}
	}
	token, err := s.oauth.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.refresh}})
	if err != nil {
		return nil, nil, err
	}
	s.access = token.Access
	s.expires = time.Now().UTC().Add(time.Duration(token.Expires) * time.Second).Round(0)
	if token.Refresh != "" {
		s.refresh = token.Refresh
	}
	if s.onRefresh == nil {
		return nil, nil, nil
	}
	data, err := json.Marshal(secretRecord{
		ClientID: s.oauth.config.clientID, Scope: Scope, Access: s.access,
		Refresh: s.refresh, Expires: s.expires.Unix(),
	})
	if err != nil {
		return nil, nil, nil
	}
	return data, s.onRefresh, nil
}

// Close clears references to credentials; Go does not guarantee memory erasure.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.oauth, s.access, s.refresh = nil, "", ""
}

// Revoke revokes this application's Google grant, then clears local tokens.
// Revocation can invalidate other tokens for the same application/account.
func (s *Session) Revoke(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() { s.oauth, s.access, s.refresh = nil, "", "" }()
	if s.oauth == nil {
		return &Error{Kind: Auth}
	}
	token := s.refresh
	if token == "" {
		token = s.access
	}
	resp, cancel, err := request(ctx, s.oauth.client, http.MethodPost, "https://oauth2.googleapis.com/revoke",
		strings.NewReader(url.Values{"token": {token}}.Encode()),
		http.Header{"Content-Type": {"application/x-www-form-urlencoded"}})
	if err != nil {
		return err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &Error{Kind: Auth, Status: resp.StatusCode}
	}
	return nil
}

// Keep fmt's reflective formatting from accidentally bypassing redaction.
var _ fmt.GoStringer = (*Session)(nil)
var _ json.Marshaler = (*Config)(nil)
