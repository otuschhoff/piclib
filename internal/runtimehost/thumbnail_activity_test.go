package runtimehost

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInteractiveThumbnailRequest(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		want               bool
	}{
		{"events", "GET", "/api/v1/events", false},
		{"state polling", "GET", "/api/v1/state", false},
		{"job polling", "GET", "/api/v1/jobs/a", false},
		{"scan polling", "GET", "/api/v1/scans/a", false},
		{"scan list polling", "GET", "/api/v1/scans", false},
		{"root polling", "GET", "/api/v1/roots", false},
		{"operation roots polling", "GET", "/api/v1/operations/roots", false},
		{"operation polling", "GET", "/api/v1/operations", false},
		{"source details polling", "GET", "/api/v1/library/photos/a/files", false},
		{"pair polling", "GET", "/api/v1/library/photos/a/pairs", false},
		{"settings polling", "GET", "/api/v1/settings/thumbnails", false},
		{"browsing", "GET", "/api/v1/library/browse", true},
		{"thumbnail", "GET", "/api/v1/media/files/a/thumbnail", true},
		{"scan command", "POST", "/api/v1/scans/a", true},
		{"settings command", "PUT", "/api/v1/settings/thumbnails", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := interactiveThumbnailRequest(httptest.NewRequest(tc.method, tc.path, nil)); got != tc.want {
				t.Fatal(http.MethodGet, tc.path, got, tc.want)
			}
		})
	}
}
