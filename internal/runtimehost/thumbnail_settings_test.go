package runtimehost

import (
	"net/http"
	"testing"
)

func TestThumbnailSettingsAuthorityValidationAndRevision(t *testing.T) {
	h, _, desktop := productionHost(t)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	anonymous := clientFor(t, h.browser.url)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		anonymous.call(method, "/api/v1/settings/thumbnails", "{}", 401).Body.Close()
	}
	owner := browserClient(t, h)
	settings := decodeResponse[ThumbnailSettingsDTO](t, owner.call("GET", "/api/v1/settings/thumbnails", "", 200))
	if settings.FetchWorkers != 64 || settings.GenerateWorkers != 16 || settings.DefaultFetchWorkers != 64 || settings.DefaultGenerateWorkers != 16 || settings.MaxWorkers != 128 || settings.Revision != "1" {
		t.Fatal(settings)
	}
	for _, body := range []string{
		`{"fetchWorkers":0,"generateWorkers":16,"expectedRevision":"1"}`,
		`{"fetchWorkers":129,"generateWorkers":16,"expectedRevision":"1"}`,
		`{"fetchWorkers":64,"generateWorkers":0,"expectedRevision":"1"}`,
		`{"fetchWorkers":64,"generateWorkers":129,"expectedRevision":"1"}`,
		`{"fetchWorkers":1.5,"generateWorkers":16,"expectedRevision":"1"}`,
		`{"fetchWorkers":64,"generateWorkers":16.5,"expectedRevision":"1"}`,
		`{"fetchWorkers":64,"expectedRevision":"1"}`,
		`{"fetchWorkers":64,"generateWorkers":16,"expectedRevision":"01"}`,
		`{"fetchWorkers":64,"generateWorkers":16,"expectedRevision":""}`,
	} {
		owner.call("POST", "/api/v1/settings/thumbnails", body, 400).Body.Close()
	}
	csrf := owner.session.CSRF
	owner.session.CSRF = "invalid"
	owner.call("POST", "/api/v1/settings/thumbnails", `{"fetchWorkers":128,"generateWorkers":128,"expectedRevision":"1"}`, 403).Body.Close()
	owner.session.CSRF = csrf
	settings = decodeResponse[ThumbnailSettingsDTO](t, owner.call("POST", "/api/v1/settings/thumbnails", `{"fetchWorkers":128,"generateWorkers":128,"expectedRevision":"1"}`, 200))
	if settings.FetchWorkers != 128 || settings.GenerateWorkers != 128 || settings.Revision != "2" {
		t.Fatal(settings)
	}
	owner.call("POST", "/api/v1/settings/thumbnails", `{"fetchWorkers":1,"generateWorkers":1,"expectedRevision":"1"}`, 409).Body.Close()
	for _, role := range []string{"editor", "viewer"} {
		createNamed(t, owner, "thumbnail-"+role, role)
		client := clientFor(t, h.browser.url)
		namedLogin(t, client, "thumbnail-"+role)
		read := decodeResponse[ThumbnailSettingsDTO](t, client.call("GET", "/api/v1/settings/thumbnails", "", 200))
		if read != settings {
			t.Fatal("reader did not receive shared fetch policy", read, settings)
		}
		client.call("POST", "/api/v1/settings/thumbnails", `{"fetchWorkers":1,"generateWorkers":1,"expectedRevision":"2"}`, 403).Body.Close()
	}
	retained := decodeResponse[ThumbnailSettingsDTO](t, desktop.call("GET", "/api/v1/settings/thumbnails", "", 200))
	if retained != settings {
		t.Fatal("desktop and browser settings diverged", retained, settings)
	}
	owner.call("GET", "/api/v1/settings/thumbnails?bad=true", "", 400).Body.Close()
}
