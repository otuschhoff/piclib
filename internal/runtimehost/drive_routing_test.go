package runtimehost

import (
	"net/http"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/drivesync"
)

func TestDriveProductionRoutingRequiresOwnerOriginAndCSRF(t *testing.T) {
	h, store, owner := productionHost(t)
	setupOwner(t, owner)
	service, err := drivesync.New(drivesync.Config{Store: store, Library: h.root})
	if err != nil {
		t.Fatal(err)
	}
	h.SetDrive(service)
	owner.call("GET", "/api/v1/drive/status", "", 200).Body.Close()
	for _, role := range []string{"editor", "viewer"} {
		createNamed(t, owner, "drive"+role, role)
	}
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	anonymous := clientFor(t, h.browser.url)
	anonymous.call("GET", "/api/v1/drive/status", "", 401).Body.Close()
	for _, role := range []string{"editor", "viewer"} {
		client := clientFor(t, h.browser.url)
		namedLogin(t, client, "drive"+role)
		client.call("GET", "/api/v1/drive/status", "", 403).Body.Close()
		for _, action := range []string{"connect", "disconnect", "selections", "preview", "apply", "pause", "retry"} {
			client.call("POST", "/api/v1/drive/"+action, `{}`, 403).Body.Close()
		}
	}
	for _, test := range []struct{ origin, csrf string }{
		{owner.base, ""},
		{"https://unrelated.example", owner.session.CSRF},
		{"", owner.session.CSRF},
	} {
		req, err := http.NewRequest("POST", owner.base+"/api/v1/drive/disconnect", strings.NewReader(`{"confirmed":true}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", test.origin)
		req.Header.Set("X-Piclib-CSRF", test.csrf)
		req.Header.Set("Content-Type", "application/json")
		response, err := owner.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 403 {
			t.Fatalf("unsafe Drive mutation reached handler: %d", response.StatusCode)
		}
	}
}
