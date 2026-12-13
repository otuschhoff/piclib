package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/bootstrap"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/runtimehost"
)

func TestOfflineAccessAdministrationDurableSafeAndExclusive(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	options := bootstrap.Options{Library: root, AccessTokenIssue: "owner", AccessRole: "viewer", AccessScope: "enroll", AccessLabel: "Synthetic tablet"}
	var output bytes.Buffer
	if err := administerAccess(options, &output); err != nil {
		t.Fatal(err)
	}
	var issued runtimehost.TokenIssuedDTO
	if err := json.Unmarshal(output.Bytes(), &issued); err != nil || len(issued.Token) != 48 || issued.Credential.Role != "viewer" {
		t.Fatal("invalid show-once token result", err)
	}
	output.Reset()
	if err := administerAccess(bootstrap.Options{Library: root, AccessList: true}, &output); err != nil {
		t.Fatal(err)
	}
	var settings runtimehost.AccessSettingsDTO
	if err := json.Unmarshal(output.Bytes(), &settings); err != nil || len(settings.Tokens) != 1 || settings.Policy.MaxAgeSeconds != "2592000" {
		t.Fatal(settings, err)
	}
	if strings.Contains(output.String(), issued.Token) || strings.Contains(output.String(), runtimehost.AccessVerifier(issued.Token)) || strings.Contains(output.String(), "argon2") {
		t.Fatal("secret material in offline access listing")
	}
	output.Reset()
	if err := administerAccess(bootstrap.Options{Library: root, AccessTokenRotate: issued.Credential.ID, AccessRevision: issued.Credential.Revision}, &output); err != nil {
		t.Fatal(err)
	}
	var rotated runtimehost.TokenIssuedDTO
	if err := json.Unmarshal(output.Bytes(), &rotated); err != nil || rotated.Token == issued.Token {
		t.Fatal("rotation did not issue distinct secret", err)
	}
	output.Reset()
	if err := administerAccess(bootstrap.Options{Library: root, AccessTokenRotate: issued.Credential.ID, AccessRevision: issued.Credential.Revision}, &output); err == nil || output.Len() != 0 {
		t.Fatal("stale rotation succeeded or disclosed new secret")
	}
	if err := administerAccess(bootstrap.Options{Library: root, RemoteSessionMaxAge: "1h", AccessRevision: settings.Policy.Revision}, &output); err != nil {
		t.Fatal(err)
	}
	store, err := catalog.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ValidateAccessToken(context.Background(), runtimehost.AccessVerifier(issued.Token), "enroll", time.Now().Unix()); err == nil {
		t.Fatal("old token survived rotation")
	}
	if _, _, err := store.ValidateAccessToken(context.Background(), runtimehost.AccessVerifier(rotated.Token), "enroll", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if err := administerAccess(bootstrap.Options{Library: root, AccessList: true}, &output); err == nil {
		t.Fatal("offline access administration bypassed exclusive writer lock")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := administerAccess(bootstrap.Options{Library: root, AccessTokenRevoke: issued.Credential.ID}, &output); err != nil {
		t.Fatal(err)
	}
}
