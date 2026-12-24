package driveprovider

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

// secretRecord is exclusively a protected credential-store format, never an
// application DTO. In particular it must not enter library DBs or backups.
type secretRecord struct {
	ClientID string `json:"client_id"`
	Scope    string `json:"scope"`
	Access   string `json:"access"`
	Refresh  string `json:"refresh"`
	Expires  int64  `json:"expires"`
}

// MarshalSecret crosses the explicit protected-credential-store boundary.
// The returned bytes ARE SECRETS: write only to an owner-only external store
// excluded from backups. Never print, log, serialize into DTOs, or put in a DB.
func (s *Session) MarshalSecret() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.oauth == nil {
		return nil, &Error{Kind: Auth}
	}
	return json.Marshal(secretRecord{
		ClientID: s.oauth.config.clientID, Scope: Scope, Access: s.access,
		Refresh: s.refresh, Expires: s.expires.Unix(),
	})
}

// Restore accepts only the protected bytes emitted by MarshalSecret for this
// OAuth client and drive.file scope. It performs no network access.
func (o *OAuth) Restore(secret []byte) (*Session, error) {
	var record secretRecord
	if len(secret) > 65536 || boundedJSON(bytes.NewReader(secret), &record) != nil ||
		record.ClientID != o.config.clientID || record.Scope != Scope ||
		record.Access == "" || len(record.Access) > 16384 || len(record.Refresh) > 16384 ||
		strings.ContainsAny(record.Access+record.Refresh, "\r\n") || record.Expires <= 0 ||
		record.Expires > time.Now().Add(24*time.Hour).Unix() {
		return nil, &Error{Kind: Auth}
	}
	return &Session{oauth: o, access: record.Access, refresh: record.Refresh, expires: time.Unix(record.Expires, 0).UTC()}, nil
}
