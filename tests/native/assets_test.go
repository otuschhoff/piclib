//go:build integration

package native_test

import (
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib"
	"github.com/otuschhoff/piclib/internal/runtimehost"
)

func TestEmbeddedHTTPAssets(t *testing.T) {
	assets, err := piclib.Frontend()
	if err != nil {
		t.Fatal(err)
	}
	host := runtimehost.New(assets, t.TempDir(), "127.0.0.1:0", false)
	if err := host.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := host.Close(); err != nil {
			t.Error(err)
		}
	})
	base := host.State(false).Browser.URL
	response, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	index, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !strings.Contains(string(index), "<title>Piclib</title>") {
		t.Fatalf("shared HTTP index response: %d %s", response.StatusCode, index)
	}
	count := 0
	err = fs.WalkDir(assets, "assets", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		count++
		t.Run(path, func(t *testing.T) {
			response, err := http.Get(base + "/" + path)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			data, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusOK || len(data) == 0 {
				t.Fatalf("shared HTTP asset response: %d, %d bytes", response.StatusCode, len(data))
			}
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("no compiled assets exercised")
	}
}
