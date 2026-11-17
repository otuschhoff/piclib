package runtimehost

import (
	"net/http"
	"strings"
)

func interactiveThumbnailRequest(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return true
	}
	switch r.URL.Path {
	case "/api/v1/events", "/api/v1/state", "/api/v1/session", "/api/v1/capabilities",
		"/api/v1/roots", "/api/v1/jobs", "/api/v1/scans", "/api/v1/settings/thumbnails",
		"/api/v1/operations", "/api/v1/operations/roots",
		"/api/v1/settings/scanning", "/api/v1/statistics":
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/library/photos/") &&
		(strings.HasSuffix(r.URL.Path, "/files") || strings.HasSuffix(r.URL.Path, "/pairs")) {
		return false
	}
	return !strings.HasPrefix(r.URL.Path, "/api/v1/jobs/") &&
		!strings.HasPrefix(r.URL.Path, "/api/v1/scans/") &&
		!strings.HasPrefix(r.URL.Path, "/api/v1/drive/status")
}
