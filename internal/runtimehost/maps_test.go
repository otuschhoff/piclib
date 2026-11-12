package runtimehost

import (
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestOptionalMapProviderConsentCachingAndDisable(t *testing.T) {
	_, _, c, _, _, _ := productionMediaHost(t)
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Piclib-CSRF") != "" {
			t.Error("application credentials sent to map provider")
		}
		switch r.URL.Path {
		case "/tile/1/0/0.png":
			w.Header().Set("Content-Type", "image/png")
			if err := png.Encode(w, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
				t.Error(err)
			}
		case "/reverse":
			if r.URL.Query().Get("lat") != "0.0000000" || r.URL.Query().Get("lon") != "0.0000000" {
				t.Error("unexpected coordinates", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"display_name":"Fixture ocean","unneeded_provider_data":"not retained"}`)
		default:
			http.Error(w, "not found", 404)
		}
	}))
	defer server.Close()
	defaults := decodeResponse[MapProviderDTO](t, c.call("GET", "/api/v1/maps/provider", "", 200))
	if defaults.TilesEnabled || defaults.GeocoderEnabled {
		t.Fatal("online providers enabled by default", defaults)
	}
	c.call("GET", "/api/v1/maps/tile?z=1&x=0&y=0&revision="+defaults.Revision, "", 409).Body.Close()
	in := MapProviderCommand{Revision: defaults.Revision, Tiles: server.URL + "/tile/{z}/{x}/{y}.png", Geocoder: server.URL + "/reverse?lat={lat}&lon={lon}", Attribution: "Synthetic fixture provider", TilesEnabled: true, GeocoderEnabled: true}
	c.call("POST", "/api/v1/maps/provider", encoded(t, in), 400).Body.Close()
	in.Confirmed = true
	saved := decodeResponse[MapProviderDTO](t, c.call("POST", "/api/v1/maps/provider", encoded(t, in), 200))
	if requests.Load() != 0 {
		t.Fatal("configuring provider transmitted data")
	}
	zero := 0.0
	geocode := GeocodeCommand{Latitude: &zero, Longitude: &zero, Revision: saved.Revision}
	c.call("POST", "/api/v1/maps/reverse", encoded(t, geocode), 400).Body.Close()
	geocode.Confirmed = true
	c.call("POST", "/api/v1/maps/reverse", `{"revision":"`+saved.Revision+`","confirmed":true}`, 400).Body.Close()
	missing := geocode
	missing.Latitude = nil
	c.call("POST", "/api/v1/maps/reverse", encoded(t, missing), 400).Body.Close()
	result := decodeResponse[GeocodeDTO](t, c.call("POST", "/api/v1/maps/reverse", encoded(t, geocode), 200))
	if result.Cached || result.Label != "Fixture ocean" || result.Attribution != in.Attribution || result.Provider != "127.0.0.1" {
		t.Fatal(result)
	}
	tileURL := "/api/v1/maps/tile?z=1&x=0&y=0&revision=" + saved.Revision
	first := c.call("GET", tileURL, "", 200)
	if first.Header.Get("Content-Type") != "image/png" || first.Header.Get("X-Piclib-Map-Cached") != "false" {
		t.Fatal(first.Header)
	}
	if _, err := io.Copy(io.Discard, first.Body); err != nil {
		t.Fatal(err)
	}
	first.Body.Close()
	server.Close()
	result = decodeResponse[GeocodeDTO](t, c.call("POST", "/api/v1/maps/reverse", encoded(t, geocode), 200))
	if !result.Cached {
		t.Fatal("offline geocode cache unavailable")
	}
	cached := c.call("GET", tileURL, "", 200)
	if cached.Header.Get("X-Piclib-Map-Cached") != "true" {
		t.Fatal("offline tiles unavailable")
	}
	cached.Body.Close()
	if requests.Load() != 2 {
		t.Fatal("cache transmitted extra data", requests.Load())
	}
	c.call("GET", "/api/v1/maps/tile?z=1&x=1&y=1&revision="+saved.Revision, "", 502).Body.Close()
	in.Revision = saved.Revision
	in.TilesEnabled = false
	in.GeocoderEnabled = false
	in.Confirmed = false
	c.call("POST", "/api/v1/maps/provider", encoded(t, in), 200).Body.Close()
	c.call("GET", tileURL, "", 409).Body.Close()
	c.call("POST", "/api/v1/maps/reverse", encoded(t, geocode), 409).Body.Close()
}
func TestProviderTemplateAndTileBoundsValidation(t *testing.T) {
	for _, bad := range []string{"http://example.com/{z}/{x}/{y}", "https://user:password@example.com/{z}/{x}/{y}", "https://example.com/{z}/{x}", "file:///tmp/{z}/{x}/{y}", "https://example.com/{z}/{x}/{y}/{unknown}"} {
		if err := validProviderTemplate(bad, []string{"z", "x", "y"}); err == nil {
			t.Fatal("invalid provider accepted", bad)
		}
	}
	if err := validProviderTemplate("https://example.com/{z}/{x}/{y}", []string{"z", "x", "y"}); err != nil {
		t.Fatal(err)
	}
}
