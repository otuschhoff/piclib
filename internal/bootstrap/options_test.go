package bootstrap

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

func TestParse(t *testing.T) {
	for _, test := range []struct {
		args []string
		mode string
		fail bool
	}{
		{mode: "auto"},
		{args: []string{"--revoke-root=1", "--revoke-root=2"}, mode: "auto"},
		{args: []string{"--revoke-root=1", "--version"}, fail: true},
		{args: []string{"--authorize-root=/explicit/photos", "--authorize-root=/second/photos"}, mode: "auto"},
		{args: []string{"--authorize-root=/explicit/photos", "--version"}, fail: true},
		{args: []string{"--authorize-root=/explicit/photos", "--prototype-fixtures=fixtures"}, fail: true},
		{args: []string{"--server"}, mode: "server"},
		{args: []string{"--mode=server", "--serve"}, mode: "server"},
		{args: []string{"--server", "--mode=auto"}, fail: true},
		{args: []string{"--mode=bad"}, fail: true},
		{args: []string{"--listen=0.0.0.0:8080"}, fail: true},
		{args: []string{"--listen=localhost:8080"}, fail: true},
		{args: []string{"--listen=127.0.0.1:-1"}, fail: true},
		{args: []string{"--listen=[::1]:65536"}, fail: true},
		{args: []string{"--listen=[::1]:0"}, mode: "auto"},
		{args: []string{"--version", "--smoke-test"}, fail: true},
		{args: []string{"--smoke-test"}, fail: true},
		{args: []string{"--library-smoke-test"}, fail: true},
		{args: []string{"--library-smoke-test", "--library=disposable"}, mode: "auto"},
		{args: []string{"--library-smoke-test", "--library=disposable", "--server"}, fail: true},
		{args: []string{"--library-smoke-test", "--library=disposable", "--serve"}, mode: "auto"},
		{args: []string{"--library-smoke-test", "--library=disposable", "--serve", "--listen=0.0.0.0:0"}, fail: true},
		{args: []string{"--library-smoke-test", "--library=disposable", "--serve", "--public-url=https://photos.example"}, fail: true},
		{args: []string{"--library-smoke-test", "--library=disposable", "--authorize-root=/photos"}, fail: true},
		{args: []string{"--library-smoke-test", "--library=disposable", "--prototype-fixtures=fixtures"}, fail: true},
		{args: []string{"--unknown"}, fail: true},
		{args: []string{"library"}, fail: true},
		{args: []string{"--inspect=photo.orf"}, mode: "auto"},
		{args: []string{"--inspect=photo.orf", "--raw-decode", "--preview-out=new.jpg"}, mode: "auto"},
		{args: []string{"--raw-decode"}, fail: true},
		{args: []string{"--preview-out=new.jpg"}, fail: true},
		{args: []string{"--native-dir=/tmp/tools"}, fail: true},
		{args: []string{"--inspect=photo.orf", "--server"}, fail: true},
		{args: []string{"--inspect=photo.orf", "--serve"}, fail: true},
		{args: []string{"--inspect=photo.orf", "--version"}, fail: true},
		{args: []string{"--inspect=photo.orf", "--smoke-test"}, fail: true},
		{args: []string{"--prototype-fixtures=fixtures"}, mode: "auto"},
		{args: []string{"--prototype-fixtures=fixtures", "--server", "--prototype-count=100000"}, mode: "server"},
		{args: []string{"--prototype-fixtures=fixtures", "--native-dir=/tmp/tools"}, fail: true},
		{args: []string{"--prototype-fixtures=fixtures", "--library=temp", "--grid-smoke-test"}, mode: "auto"},
		{args: []string{"--prototype-count=20000"}, fail: true},
		{args: []string{"--prototype-count=100000"}, fail: true},
		{args: []string{"--grid-smoke-test"}, fail: true},
		{args: []string{"--prototype-fixtures=fixtures", "--grid-smoke-test"}, fail: true},
		{args: []string{"--prototype-fixtures=fixtures", "--library=temp", "--grid-smoke-test", "--server"}, fail: true},
		{args: []string{"--prototype-fixtures=fixtures", "--prototype-count=50000"}, fail: true},
		{args: []string{"--prototype-fixtures=fixtures", "--inspect=photo.orf"}, fail: true},
		{args: []string{"--prototype-fixtures=fixtures", "--version"}, fail: true},
		{args: []string{"--inspect-apple=copy.photoslibrary", "--apple-closed-copy"}, mode: "auto"},
		{args: []string{"--inspect-apple=copy.photoslibrary"}, fail: true},
		{args: []string{"--apple-closed-copy"}, fail: true},
		{args: []string{"--inspect-apple=copy", "--apple-closed-copy", "--server"}, fail: true},
		{args: []string{"--inspect-apple=copy", "--apple-closed-copy", "--serve"}, fail: true},
		{args: []string{"--inspect-apple=copy", "--apple-closed-copy", "--library=state"}, fail: true},
		{args: []string{"--inspect-apple=copy", "--apple-closed-copy", "--inspect=photo.orf"}, fail: true},
		{args: []string{"--inspect-apple=copy", "--apple-closed-copy", "--prototype-fixtures=fixtures"}, fail: true},
		{args: []string{"--inspect-apple=copy", "--apple-closed-copy", "--prototype-count=20000"}, fail: true},
		{args: []string{"--inspect-apple=copy", "--apple-closed-copy", "--version"}, fail: true},
		{args: []string{"--inspect-apple=copy", "--apple-closed-copy", "--native-dir=/tmp/tools"}, fail: true},
	} {
		t.Run(stringJoin(test.args), func(t *testing.T) {
			got, err := Parse(test.args, new(bytes.Buffer))
			if (err != nil) != test.fail {
				t.Fatalf("Parse(%v): %v", test.args, err)
			}
			if !test.fail && got.Mode != test.mode {
				t.Fatalf("mode = %q, want %q", got.Mode, test.mode)
			}
		})
	}
}

func stringJoin(args []string) string {
	if len(args) == 0 {
		return "default"
	}
	return args[0]
}

func TestConfigPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"mode":"server","serve":true,"listen":"127.0.0.1:9000","library":"saved"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Parse([]string{"--config", path, "--mode=desktop", "--serve=false", "--listen=127.0.0.1:0", "--library=chosen"}, new(bytes.Buffer))
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "desktop" || got.Serve || got.Listen != "127.0.0.1:0" || filepath.Base(got.Library) != "chosen" {
		t.Fatalf("CLI did not override saved settings: %+v", got)
	}
	got, err = Parse([]string{"--config", path}, new(bytes.Buffer))
	if err != nil || got.Mode != "server" || !got.Serve || got.Listen != "127.0.0.1:9000" {
		t.Fatalf("saved settings not loaded: %+v, %v", got, err)
	}
	for _, data := range []string{`{"typo":1}`, `{"mode":4}`, `{} {}`, `null`, `{"listen":""}`} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Parse([]string{"--config", path}, new(bytes.Buffer))
		if err == nil {
			t.Fatalf("accepted invalid config %s", data)
		}
	}
}

func TestResolve(t *testing.T) {
	for _, os := range []string{"darwin", "linux"} {
		for _, mode := range []string{"auto", "desktop", "server"} {
			for _, display := range []string{"", ":0"} {
				for _, wayland := range []string{"", "wayland-0"} {
					want := mode
					if mode == "auto" {
						want = "desktop"
						if os == "linux" && display == "" && wayland == "" {
							want = "server"
						}
					}
					if got := Resolve(mode, os, display, wayland); got != want {
						t.Errorf("%s %s DISPLAY=%q WAYLAND_DISPLAY=%q: %s != %s", os, mode, display, wayland, got, want)
					}
				}
			}
		}
	}
}

func TestHelpAndVersion(t *testing.T) {
	var output bytes.Buffer
	if _, err := Parse([]string{"--help"}, &output); !errors.Is(err, flag.ErrHelp) || output.Len() == 0 {
		t.Fatalf("help: %q, %v", output.String(), err)
	}
	if got, err := Parse([]string{"--version"}, &output); err != nil || !got.Version {
		t.Fatalf("version: %+v, %v", got, err)
	}
}
