package bootstrap

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestDriveOAuthConfigurationIsTrustedRuntimeOnly(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		fail bool
	}{
		{"desktop", []string{"--drive-oauth-config=client.json"}, false},
		{"server", []string{"--server", "--drive-oauth-config=client.json"}, false},
		{"no config", nil, false},
		{"redirect without config", []string{"--drive-oauth-redirect-uri=https://photos.example/auth/callback"}, true},
		{"secrets without config", []string{"--drive-secrets-dir=private-secrets"}, true},
		{"private secrets override", []string{"--drive-oauth-config=client.json", "--drive-secrets-dir=private-secrets"}, false},
		{"registered callback", []string{"--server", "--drive-oauth-config=client.json", "--drive-oauth-redirect-uri=https://photos.example/auth/callback"}, false},
		{"version", []string{"--version", "--drive-oauth-config=client.json"}, true},
		{"inspection", []string{"--inspect=photo.jpg", "--drive-oauth-config=client.json"}, true},
		{"prototype", []string{"--prototype-fixtures=fixtures", "--drive-oauth-config=client.json"}, true},
		{"native smoke", []string{"--library-smoke-test", "--library=disposable", "--drive-oauth-config=client.json"}, true},
		{"administration", []string{"--users-list", "--library=state", "--drive-oauth-config=client.json"}, true},
		{"restore", []string{"--restore-backup=backup.zip", "--library=new", "--drive-oauth-config=client.json"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := Parse(test.args, new(bytes.Buffer))
			if (err != nil) != test.fail {
				t.Fatal(got, err)
			}
			if err != nil {
				return
			}
			if strings.Contains(strings.Join(test.args, " "), "drive-oauth-config") && !filepath.IsAbs(got.DriveOAuthConfig) {
				t.Fatal("config path not resolved")
			}
			if got.DriveSecretDirectory != "" && !filepath.IsAbs(got.DriveSecretDirectory) {
				t.Fatal("secret directory not resolved")
			}
			data, err := json.Marshal(got)
			if err != nil || strings.Contains(string(data), "client.json") || strings.Contains(string(data), "DriveOAuthConfig") || strings.Contains(string(data), "private-secrets") {
				t.Fatal("trusted config path leaked to saved settings", string(data), err)
			}
		})
	}
}
