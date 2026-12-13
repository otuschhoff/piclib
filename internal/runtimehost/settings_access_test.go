package runtimehost

import (
	"net/http"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestSettingsStatisticsRoutesDoNotElevateReaders(t *testing.T) {
	for _, test := range []struct {
		name, method, path string
		want               catalog.Capability
	}{
		{"overview", http.MethodGet, "/api/v1/statistics", catalog.ReadLibrary},
		{"contributors", http.MethodGet, "/api/v1/statistics/records", catalog.ReadLibrary},
		{"rebuild", http.MethodPost, "/api/v1/statistics/rebuild", catalog.AdminLibrary},
		{"read-rebuild", http.MethodGet, "/api/v1/statistics/rebuild", catalog.AdminLibrary},
		{"unknown-statistic", http.MethodGet, "/api/v1/statistics/private", catalog.AdminLibrary},
		{"unknown-action", http.MethodPost, "/api/v1/statistics/records", catalog.AdminLibrary},
		{"drive-admin", http.MethodGet, "/api/v1/drive/status", catalog.AdminLibrary},
		{"user-admin", http.MethodGet, "/api/v1/users", catalog.AdminLibrary},
		{"scan-settings-read", http.MethodGet, "/api/v1/settings/scanning", catalog.AdminLibrary},
		{"scan-settings-write", http.MethodPost, "/api/v1/settings/scanning", catalog.AdminLibrary},
		{"thumbnail-policy-read", http.MethodGet, "/api/v1/settings/thumbnails", catalog.ReadLibrary},
		{"thumbnail-settings-write", http.MethodPost, "/api/v1/settings/thumbnails", catalog.AdminLibrary},
		{"thumbnail-unknown-action", http.MethodPost, "/api/v1/settings/thumbnails/reset", catalog.AdminLibrary},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := routeCapability(test.method, test.path); got != test.want {
				t.Fatalf("capability = %v, want %v", got, test.want)
			}
		})
	}
}
