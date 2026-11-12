package bootstrap

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestServerConfigCLIAndConfirmation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"mode":"server","listen":"0.0.0.0:8443","server":{"publicURL":"https://photos.example.test:8443","tlsCert":"cert","tlsKey":"key"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse([]string{"--config=" + path}, new(bytes.Buffer)); err == nil {
		t.Fatal("saved settings bypassed fresh exposure confirmation")
	}
	got, err := Parse([]string{"--config=" + path, "--allow-remote", "--tls-key=replacement"}, new(bytes.Buffer))
	if err != nil || got.Server.TLSKey != "replacement" || !got.Server.AllowRemote {
		t.Fatalf("CLI precedence: %+v %v", got.Server, err)
	}
	if err := os.WriteFile(path, []byte(`{"server":{"allowRemote":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse([]string{"--config=" + path}, new(bytes.Buffer)); err == nil {
		t.Fatal("remote consent was accepted from JSON")
	}
}

func TestHTTPSDeploymentValidation(t *testing.T) {
	tests := []struct {
		name, address    string
		config           ServerConfig
		confirmed, valid bool
	}{
		{"private", "127.0.0.1:0", ServerConfig{}, false, true},
		{"IPv6 private", "[::1]:8080", ServerConfig{}, false, true},
		{"proxy", "127.0.0.1:8080", ServerConfig{PublicURL: "https://photos.example.test"}, false, true},
		{"direct", "0.0.0.0:8443", ServerConfig{PublicURL: "https://photos.example.test:8443", TLSCert: "cert", TLSKey: "key"}, true, true},
		{"default HTTPS port", "[::]:443", ServerConfig{PublicURL: "https://photos.example.test", TLSCert: "cert", TLSKey: "key"}, true, true},
		{"no consent", "0.0.0.0:8443", ServerConfig{PublicURL: "https://photos.example.test:8443", TLSCert: "cert", TLSKey: "key"}, false, false},
		{"plaintext remote", "0.0.0.0:8080", ServerConfig{}, true, false},
		{"remote proxy backend", "0.0.0.0:8080", ServerConfig{PublicURL: "https://photos.example.test"}, true, false},
		{"DNS bind", "localhost:8080", ServerConfig{}, false, false},
		{"incomplete TLS", "127.0.0.1:0", ServerConfig{TLSCert: "cert"}, false, false},
		{"port mismatch", "127.0.0.1:8080", ServerConfig{PublicURL: "https://photos.example.test", TLSCert: "cert", TLSKey: "key"}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate(tt.address, tt.confirmed)
			if (err == nil) != tt.valid {
				t.Fatalf("validation: %v", err)
			}
		})
	}
	for _, origin := range []string{"https://127.1", "https://0x7f000001", "http://photos.example.test", "https://Photos.example.test", "https://photos.example.test/", "https://user:pass@photos.example.test", "https://photos.example.test?", "https://photos.example.test#x", "https://photos.example.test:443", "https://photos.example.test:08443", "https://photos.example.test.", "https://bücher.example", "https://0.0.0.0", "https://[::]"} {
		t.Run(origin, func(t *testing.T) {
			if err := (ServerConfig{PublicURL: origin}).Validate("127.0.0.1:0", false); err == nil {
				t.Fatal("noncanonical origin accepted")
			}
		})
	}
}
