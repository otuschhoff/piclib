//go:build integration

package native_test

import (
	"debug/buildinfo"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCGOFreeArtifact(t *testing.T) {
	binary := os.Getenv("PICLIB_TEST_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("PICLIB_TEST_BINARY must identify the freshly built artifact; use make test-native")
	}
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	settings := make(map[string]string)
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if settings["CGO_ENABLED"] != "0" {
		t.Fatalf("artifact used CGO: %q", settings["CGO_ENABLED"])
	}
	tags := strings.Split(settings["-tags"], ",")
	for _, required := range []string{"purego", "production"} {
		found := false
		for _, tag := range tags {
			found = found || tag == required
		}
		if !found {
			t.Errorf("artifact is missing %q build tag: %v", required, tags)
		}
	}
	foundWails := false
	for _, dependency := range info.Deps {
		if dependency.Path == "github.com/wailsapp/wails/v3" {
			foundWails = true
			if dependency.Version != "v3.1.0" || dependency.Replace != nil {
				t.Errorf("artifact did not use pinned Wails v3.1.0: %+v", dependency)
			}
		}
	}
	if !foundWails {
		t.Fatal("artifact is not linked with Wails")
	}
}
