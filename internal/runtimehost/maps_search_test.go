package runtimehost

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPlaceSearchRejectsUpstreamFailuresWithoutCachingOrLeaking(t *testing.T) {
	_, _, c := productionHost(t)
	var requests atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Query().Get("q") {
		case "html":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `[{"display_name":"private upstream","lat":"0","lon":"0"}]`)
		case "status":
			http.Error(w, "private upstream response body", 500)
		case "oversized":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, strings.Repeat("x", 524289))
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"error":"private upstream response body"}`)
		}
	}))
	defer upstream.Close()
	config := decodeResponse[MapProviderDTO](t, c.call("GET", "/api/v1/maps/provider", "", 200))
	config = decodeResponse[MapProviderDTO](t, c.call("POST", "/api/v1/maps/provider", encoded(t, MapProviderCommand{
		Revision: config.Revision, Geocoder: upstream.URL + "/reverse?lat={lat}&lon={lon}", Attribution: "Test provider", GeocoderEnabled: true, Confirmed: true,
	}), 200))
	for _, query := range []string{"html", "status", "oversized", "invalid"} {
		t.Run(query, func(t *testing.T) {
			in := PlaceSearchCommand{Query: query, Confirmed: true, Revision: config.Revision}
			for i := 0; i < 2; i++ {
				response := c.call("POST", "/api/v1/maps/search", encoded(t, in), 502)
				data, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil || strings.Contains(string(data), "private upstream") {
					t.Fatal("upstream details leaked", string(data), err)
				}
			}
		})
	}
	if requests.Load() != 8 {
		t.Fatal("invalid provider result cached", requests.Load())
	}
}

func TestPlaceSearchRevocationDuringFetchAndCSRF(t *testing.T) {
	_, _, c := productionHost(t)
	started, release := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"display_name":"Revoked result","lat":"0","lon":"0"}]`)
	}))
	defer upstream.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	config := decodeResponse[MapProviderDTO](t, c.call("GET", "/api/v1/maps/provider", "", 200))
	settings := MapProviderCommand{Revision: config.Revision, Geocoder: upstream.URL + "/reverse?lat={lat}&lon={lon}", Attribution: "Test provider", GeocoderEnabled: true, Confirmed: true}
	config = decodeResponse[MapProviderDTO](t, c.call("POST", "/api/v1/maps/provider", encoded(t, settings), 200))
	body := encoded(t, PlaceSearchCommand{Query: "city", Confirmed: true, Revision: config.Revision})
	request, err := http.NewRequest("POST", c.base+"/api/v1/maps/search", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", c.base)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal("search bypassed CSRF", response.StatusCode)
	}
	request, err = http.NewRequest("POST", c.base+"/api/v1/maps/search", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", c.base)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Piclib-CSRF", c.session.CSRF)
	done := make(chan error, 1)
	go func() {
		response, err := c.client.Do(request)
		if err != nil {
			done <- err
			return
		}
		defer response.Body.Close()
		if response.StatusCode != 409 {
			done <- fmt.Errorf("revoked search returned %d", response.StatusCode)
			return
		}
		done <- nil
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("provider request did not start")
	}
	settings.Revision, settings.GeocoderEnabled = config.Revision, false
	c.call("POST", "/api/v1/maps/provider", encoded(t, settings), 200).Body.Close()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPlaceSearchAddressPreservesConfiguredEndpointOnly(t *testing.T) {
	for _, entry := range []struct {
		name, template string
	}{
		{"custom path", "https://configured.example/custom?lat={lat}&lon={lon}"},
		{"coordinates in path", "https://configured.example/{lat}/{lon}/reverse"},
		{"coordinates in host", "https://{lat}.configured.example/reverse?lon={lon}"},
		{"coordinates in keys", "https://configured.example/reverse?{lat}=0&lon={lon}"},
		{"missing coordinate placeholder", "https://configured.example/reverse?lat=0&lon={lon}"},
	} {
		t.Run(entry.name, func(t *testing.T) {
			if _, err := placeSearchAddress(entry.template, "city"); err == nil {
				t.Fatal("unsupported search template accepted")
			}
		})
	}
	address, err := placeSearchAddress("https://configured.example/base/reverse?lat={lat}&lon={lon}&token=configured-token", "City & district")
	if err != nil || address != "https://configured.example/base/search?format=json&limit=8&q=City+%26+district&token=configured-token" {
		t.Fatal("configured endpoint not retained", address, err)
	}
	address, err = placeSearchAddress("https://configured.example/base%2Fpath/reverse?lat={lat}&lon={lon}", "city")
	if err != nil || address != "https://configured.example/base%2Fpath/search?format=json&limit=8&q=city" {
		t.Fatal("escaped configured base path not retained", address, err)
	}
}
