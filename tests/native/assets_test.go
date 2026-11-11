//go:build integration

package native_test

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"

	"piclib"
)

func TestWailsEmbeddedAssetHandler(t *testing.T) {
	assets, err := piclib.Frontend()
	if err != nil {
		t.Fatal(err)
	}
	handler := application.AssetFileServerFS(assets)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "<title>Piclib</title>") {
		t.Fatalf("Wails index response: %d %s", response.Code, response.Body.String())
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
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/"+path, nil))
			if response.Code != http.StatusOK || response.Body.Len() == 0 {
				t.Fatalf("Wails asset response: %d, %d bytes", response.Code, response.Body.Len())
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
