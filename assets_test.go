package piclib

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedFrontend(t *testing.T) {
	assets, err := Frontend()
	if err != nil {
		t.Fatal(err)
	}
	index, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), "<title>Piclib</title>") {
		t.Fatal("embedded frontend is not the Piclib production build")
	}
	scripts := regexp.MustCompile(`src="/(assets/[^"]+\.js)"`).FindAllSubmatch(index, -1)
	if len(scripts) == 0 {
		t.Fatal("embedded frontend has no compiled JavaScript entry")
	}
	for _, script := range scripts {
		if _, err := fs.ReadFile(assets, string(script[1])); err != nil {
			t.Errorf("missing compiled script %s: %v", script[1], err)
		}
	}
	if _, err := fs.Stat(assets, "../package.json"); err == nil {
		t.Fatal("embedded frontend exposes files outside dist")
	}
}
