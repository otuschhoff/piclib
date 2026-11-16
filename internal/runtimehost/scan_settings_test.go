package runtimehost

import (
	"net/http"
	"testing"
)

func TestScanSettingsAuthorityValidationAndRevision(t *testing.T) {
	h, _, desktop := productionHost(t)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	anonymous := clientFor(t, h.browser.url)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		anonymous.call(method, "/api/v1/settings/scanning", "{}", 401).Body.Close()
	}
	owner := browserClient(t, h)
	settings := decodeResponse[ScanSettingsDTO](t, owner.call("GET", "/api/v1/settings/scanning", "", 200))
	if settings.Workers != 4 || settings.DefaultWorkers != 4 || settings.MaxWorkers != 128 || settings.Revision != "1" {
		t.Fatal(settings)
	}
	for _, body := range []string{
		`{"workers":0,"expectedRevision":"1"}`,
		`{"workers":129,"expectedRevision":"1"}`,
		`{"workers":1.5,"expectedRevision":"1"}`,
		`{"workers":2,"expectedRevision":"01"}`,
		`{"workers":2,"expectedRevision":""}`,
	} {
		owner.call("POST", "/api/v1/settings/scanning", body, 400).Body.Close()
	}
	csrf := owner.session.CSRF
	owner.session.CSRF = "invalid"
	owner.call("POST", "/api/v1/settings/scanning", `{"workers":2,"expectedRevision":"1"}`, 403).Body.Close()
	owner.session.CSRF = csrf
	settings = decodeResponse[ScanSettingsDTO](t, owner.call("POST", "/api/v1/settings/scanning", `{"workers":128,"expectedRevision":"1"}`, 200))
	if settings.Workers != 128 || settings.Revision != "2" {
		t.Fatal(settings)
	}
	owner.call("POST", "/api/v1/settings/scanning", `{"workers":3,"expectedRevision":"1"}`, 409).Body.Close()
	for _, role := range []string{"editor", "viewer"} {
		createNamed(t, owner, "worker-"+role, role)
		client := clientFor(t, h.browser.url)
		namedLogin(t, client, "worker-"+role)
		client.call("GET", "/api/v1/settings/scanning", "", 403).Body.Close()
		client.call("POST", "/api/v1/settings/scanning", `{"workers":3,"expectedRevision":"2"}`, 403).Body.Close()
	}
	retained := decodeResponse[ScanSettingsDTO](t, desktop.call("GET", "/api/v1/settings/scanning", "", 200))
	if retained != settings {
		t.Fatal("desktop and browser settings diverged", retained, settings)
	}
	owner.call("GET", "/api/v1/settings/scanning?bad=true", "", 400).Body.Close()
}
