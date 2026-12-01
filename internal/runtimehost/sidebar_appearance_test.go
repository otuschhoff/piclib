package runtimehost

import (
	"net/http"
	"testing"
)

func TestDesktopSidebarAppearance(t *testing.T) {
	t.Parallel()

	const path = "/api/v1/desktop/sidebar-appearance"
	h, address := testHost(t)
	client := desktopClient(t, address)
	read := func() sidebarAppearance {
		t.Helper()
		return decodeResponse[sidebarAppearance](t, client.call(http.MethodGet, path, "", 200))
	}
	if got := read(); got.Size != 32 || got.Spacing == nil || *got.Spacing != 2 {
		t.Fatalf("unexpected defaults: %+v", got)
	}
	client.call(http.MethodPost, path, `{"size":44,"spacing":0}`, 200).Body.Close()
	for _, invalid := range []string{`{"size":44}`, `{"size":44,"spacing":null}`, `{"size":44,"spacing":9}`, `{"size":1,"spacing":0}`} {
		client.call(http.MethodPost, path, invalid, 400).Body.Close()
	}
	if got := read(); got.Size != 44 || got.Spacing == nil || *got.Spacing != 0 {
		t.Fatalf("unexpected saved settings: %+v", got)
	}
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	browser := browserClient(t, h)
	browser.call(http.MethodGet, path, "", 404).Body.Close()
	browser.call(http.MethodPost, path, `{"size":32,"spacing":2}`, 404).Body.Close()
}
