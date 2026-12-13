package runtimehost

import (
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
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

func TestPlaceSearchConsentCacheIsolationAndProviderValidation(t *testing.T) {
	_, _, c, _, _, _ := productionMediaHost(t)
	var requests atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Piclib-CSRF") != "" {
			t.Error("credentials leaked upstream")
		}
		q := r.URL.Query()
		if r.URL.Path != "/configured/base/search" || q.Get("q") != "Local city" || q.Get("limit") != "8" || q.Get("format") != "json" || q.Get("language") != "en" || q.Has("lat") || q.Has("lon") {
			t.Error("configured endpoint not preserved or coordinates retained", r.URL)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		io.WriteString(w, `[{"display_name":"Local city","lat":"12.5","lon":"-179.9","upstream_secret":"not retained"}]`)
	}))
	defer upstream.Close()
	config := decodeResponse[MapProviderDTO](t, c.call("GET", "/api/v1/maps/provider", "", 200))
	command := PlaceSearchCommand{Query: "Local city", Revision: config.Revision, Confirmed: true}
	c.call("POST", "/api/v1/maps/search", encoded(t, command), 409).Body.Close()
	settings := MapProviderCommand{Revision: config.Revision, Geocoder: upstream.URL + "/configured/base/reverse?lat={lat}&lon={lon}&format=jsonv2&language=en", Attribution: "Test provider", GeocoderEnabled: true, Confirmed: true}
	config = decodeResponse[MapProviderDTO](t, c.call("POST", "/api/v1/maps/provider", encoded(t, settings), 200))
	command.Revision = config.Revision
	command.Confirmed = false
	c.call("POST", "/api/v1/maps/search", encoded(t, command), 400).Body.Close()
	command.Confirmed = true
	for _, body := range []string{
		`{"query":"","confirmed":true,"revision":"` + config.Revision + `"}`,
		`{"query":"city","confirmed":true,"revision":"` + config.Revision + `","url":"https://unconfigured.invalid"}`,
	} {
		c.call("POST", "/api/v1/maps/search", body, 400).Body.Close()
	}
	if requests.Load() != 0 {
		t.Fatal("nonconsensual/invalid action transmitted query")
	}
	first := decodeResponse[PlaceSearchDTO](t, c.call("POST", "/api/v1/maps/search", encoded(t, command), 200))
	if first.Cached || first.Provider != "127.0.0.1" || first.Attribution != "Test provider" || len(first.Results) != 1 || first.Results[0] != (PlaceResultDTO{"Local city", 12.5, -179.9}) {
		t.Fatal(first)
	}
	upstream.Close()
	second := decodeResponse[PlaceSearchDTO](t, c.call("POST", "/api/v1/maps/search", encoded(t, command), 200))
	if !second.Cached || requests.Load() != 1 {
		t.Fatal("search cache not used", second, requests.Load())
	}
	settings.Revision, settings.Geocoder = config.Revision, upstream.URL+"/custom/{lat}/{lon}"
	config = decodeResponse[MapProviderDTO](t, c.call("POST", "/api/v1/maps/provider", encoded(t, settings), 200))
	command.Revision = config.Revision
	c.call("POST", "/api/v1/maps/search", encoded(t, command), 400).Body.Close()
	settings.Revision, settings.GeocoderEnabled = config.Revision, false
	config = decodeResponse[MapProviderDTO](t, c.call("POST", "/api/v1/maps/provider", encoded(t, settings), 200))
	c.call("POST", "/api/v1/maps/search", encoded(t, command), 409).Body.Close()
	command.Revision = config.Revision
	c.call("POST", "/api/v1/maps/search", encoded(t, command), 409).Body.Close()
}

func TestPlaceSearchPublicResultsValidation(t *testing.T) {
	for _, entry := range []struct {
		name, data string
		valid      bool
	}{
		{"empty array", `[]`, true},
		{"numeric coordinates", `[{"display_name":"Zero","lat":0,"lon":0}]`, true},
		{"null", `null`, false},
		{"object", `{"error":"private upstream details"}`, false},
		{"missing latitude", `[{"display_name":"Missing","lon":"0"}]`, false},
		{"missing longitude", `[{"display_name":"Missing","lat":"0"}]`, false},
		{"empty label", `[{"display_name":"","lat":"0","lon":"0"}]`, false},
		{"nonfinite", `[{"display_name":"NaN","lat":"NaN","lon":"0"}]`, false},
		{"out of range", `[{"display_name":"Bad","lat":"91","lon":"0"}]`, false},
		{"bad UTF8", "[{\"display_name\":\"\xff\",\"lat\":\"0\",\"lon\":\"0\"}]", false},
		{"zero byte label", `[{"display_name":"bad\u0000label","lat":"0","lon":"0"}]`, false},
		{"excess results", `[{}, {}, {}, {}, {}, {}, {}, {}, {}]`, false},
	} {
		t.Run(entry.name, func(t *testing.T) {
			_, err := parsePlaceResults([]byte(entry.data))
			if (err == nil) != entry.valid {
				t.Fatal("unexpected validation", err)
			}
		})
	}
}

func TestSavedPlacesHTTPStrictParametersAndReadableRoles(t *testing.T) {
	h, store, owner := productionHost(t)
	setupOwner(t, owner)
	for _, entry := range []struct {
		label   string
		private bool
	}{{"Public city", false}, {"Private city", true}} {
		p, err := store.CreatePhoto(t.Context(), entry.label)
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.PutMetadata(t.Context(), p.Revision, catalog.Metadata{Subject: catalog.Subject{Photo: p.ID}, Field: "location",
			Value: json.RawMessage(`{"latitude":1,"longitude":2,"place":"` + entry.label + `"}`), SourceKind: "embedded", SourceRef: "fixture", SourceRevision: "1", Accepted: true})
		if err != nil {
			t.Fatal(err)
		}
		if entry.private {
			p, err = store.Photo(t.Context(), p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.SetPhotoPrivacy(t.Context(), []catalog.PhotoPrivacyRevision{{ID: p.ID, Revision: p.Revision}}, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	createNamed(t, owner, "placereader", "viewer")
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	reader := clientFor(t, h.browser.url)
	namedLogin(t, reader, "placereader")
	for _, query := range []string{"", "?q=", "?q=%20", "?q=a&q=b", "?q=a&url=unconfigured", "?q=%xx"} {
		reader.call("GET", "/api/v1/maps/places"+query, "", 400).Body.Close()
	}
	out := decodeResponse[PlaceSearchDTO](t, reader.call("GET", "/api/v1/maps/places?q=city", "", 200))
	if !out.Cached || out.Provider != "catalog" || out.Attribution != "" || len(out.Results) != 1 || out.Results[0].Label != "Public city" {
		t.Fatal("scope or envelope incorrect", out)
	}
	config := decodeResponse[MapProviderDTO](t, reader.call("GET", "/api/v1/maps/provider", "", 200))
	reader.call("POST", "/api/v1/maps/search", encoded(t, PlaceSearchCommand{Query: "city", Confirmed: true, Revision: config.Revision}), 409).Body.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"display_name":"Online city","lat":"1","lon":"2"}]`)
	}))
	defer upstream.Close()
	config = decodeResponse[MapProviderDTO](t, owner.call("POST", "/api/v1/maps/provider", encoded(t, MapProviderCommand{
		Revision: config.Revision, Geocoder: upstream.URL + "/reverse?lat={lat}&lon={lon}", Attribution: "Test provider", GeocoderEnabled: true, Confirmed: true,
	}), 200))
	publicConfig := decodeResponse[MapProviderDTO](t, reader.call("GET", "/api/v1/maps/provider", "", 200))
	if publicConfig.Geocoder != "" {
		t.Fatal("configured provider URL exposed to viewer", publicConfig)
	}
	online := decodeResponse[PlaceSearchDTO](t, reader.call("POST", "/api/v1/maps/search", encoded(t, PlaceSearchCommand{Query: "city", Confirmed: true, Revision: config.Revision}), 200))
	if len(online.Results) != 1 || online.Results[0].Label != "Online city" {
		t.Fatal("viewer cannot explicitly search configured provider", online)
	}
}
