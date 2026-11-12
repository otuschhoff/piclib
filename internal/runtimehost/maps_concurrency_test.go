package runtimehost

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestMapRejectsTruncatedTilesWithoutCaching(t *testing.T) {
	_, _, c, _, _, _ := productionMediaHost(t)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "image/png")
		if _, err := w.Write(data.Bytes()[:33]); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	config := decodeResponse[MapProviderDTO](t, c.call("GET", "/api/v1/maps/provider", "", 200))
	saved := decodeResponse[MapProviderDTO](t, c.call("POST", "/api/v1/maps/provider", encoded(t, MapProviderCommand{Revision: config.Revision, Tiles: server.URL + "/{z}/{x}/{y}", Attribution: "Synthetic tiles", TilesEnabled: true, Confirmed: true}), 200))
	for range 2 {
		c.call("GET", "/api/v1/maps/tile?z=1&x=0&y=0&revision="+saved.Revision, "", 502).Body.Close()
	}
	if requests.Load() != 2 {
		t.Fatal("corrupt tile was cached")
	}
}

func TestMapOverviewQueuesFourTilesWithinTwoActiveSlots(t *testing.T) {
	_, _, c, _, _, _ := productionMediaHost(t)
	var active, peak atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); current > old; old = peak.Load() {
			if peak.CompareAndSwap(old, current) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
		w.Header().Set("Content-Type", "image/png")
		if err := png.Encode(w, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	config := decodeResponse[MapProviderDTO](t, c.call("GET", "/api/v1/maps/provider", "", 200))
	saved := decodeResponse[MapProviderDTO](t, c.call("POST", "/api/v1/maps/provider", encoded(t, MapProviderCommand{Revision: config.Revision, Tiles: server.URL + "/{z}/{x}/{y}", Attribution: "Synthetic tiles", TilesEnabled: true, Confirmed: true}), 200))
	results := make(chan error, 4)
	for x := 0; x < 2; x++ {
		for y := 0; y < 2; y++ {
			go func(x, y int) {
				response, err := c.client.Get(fmt.Sprintf("%s/api/v1/maps/tile?z=1&x=%d&y=%d&revision=%s", c.base, x, y, saved.Revision))
				if err != nil {
					results <- err
					return
				}
				defer response.Body.Close()
				if response.StatusCode != 200 {
					data, _ := io.ReadAll(response.Body)
					results <- fmt.Errorf("overview tile HTTP %d: %s", response.StatusCode, data)
					return
				}
				_, err = io.Copy(io.Discard, response.Body)
				results <- err
			}(x, y)
		}
	}
	for range 4 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if peak.Load() != 2 {
		t.Fatal("provider concurrency budget not enforced", peak.Load())
	}
	c.call("POST", "/api/v1/maps/reverse", `{"revision":"`+saved.Revision+`","confirmed":true}`, 400).Body.Close()
}
