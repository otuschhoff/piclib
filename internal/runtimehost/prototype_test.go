package runtimehost

import (
	"encoding/json"
	"os"
	"testing"
	"testing/fstest"

	"github.com/otuschhoff/piclib/internal/prototype"
)

func TestPrototypeHTTPAccessAndValidation(t *testing.T) {
	h := New(fstest.MapFS{"index.html": {Data: []byte("prototype")}}, t.TempDir(), "127.0.0.1:0", false)
	p, err := prototype.New(20_000, []prototype.Asset{{Width: 4, Height: 3, Small: []byte("jpeg"), Large: []byte("preview")}})
	if err != nil {
		t.Fatal(err)
	}
	h.SetPrototype(p)
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	address, err := h.StartDesktop()
	if err != nil {
		t.Fatal(err)
	}
	desktop := desktopClient(t, address)
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(h.AccessFile())
	if err != nil {
		t.Fatal(err)
	}
	var access Access
	if err := json.Unmarshal(data, &access); err != nil {
		t.Fatal(err)
	}
	browser := clientFor(t, access.URL)
	for _, path := range []string{"/api/v1/prototype", "/api/v1/prototype/photos?scope=all", "/api/v1/prototype/thumb/f1?size=320&version=1"} {
		browser.call("GET", path, "", 401).Body.Close()
	}
	browser.login(access.Code, false)
	res := browser.call("GET", "/api/v1/prototype/photos?scope=all", "", 200)
	var page prototype.Page
	if err := json.NewDecoder(res.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if len(page.Items) != 200 || page.Total != 20_000 {
		t.Fatalf("unbounded page: %+v", page)
	}
	browser.call("POST", "/api/v1/prototype/tick", `{}`, 200).Body.Close()
	browser.call("GET", "/api/v1/prototype/photos?scope=all&cursor="+page.Next, "", 409).Body.Close()
	browser.call("POST", "/api/v1/prototype/report", `{}`, 422).Body.Close()
	for _, path := range []string{
		"/api/v1/prototype/photos?scope=all&at=-1",
		"/api/v1/prototype/photos?scope=all&at=0&cursor=bad",
		"/api/v1/prototype/thumb/f1?size=4000&version=1",
		"/api/v1/prototype/thumb/f1?size=320&version=4",
		"/api/v1/prototype/thumb/not-a-photo?size=320&version=1",
	} {
		browser.call("GET", path, "", 400).Body.Close()
	}
	browser.call("POST", "/api/v1/prototype/choose", `{}`, 404).Body.Close()
	desktop.call("POST", "/api/v1/prototype/choose", `{}`, 409).Body.Close()
	browser.call("POST", "/api/v1/prototype/files", `{"names":["/private/file.jpg"]}`, 400).Body.Close()
	browser.call("POST", "/api/v1/prototype/files", `{"names":["file.jpg"],"extra":1}`, 400).Body.Close()
	csrf := browser.session.CSRF
	browser.session.CSRF = ""
	browser.call("POST", "/api/v1/prototype/tick", `{}`, 403).Body.Close()
	browser.session.CSRF = csrf
	browser.call("POST", "/api/v1/prototype/selection", `{"op":"replace","to":"f1"}`, 200).Body.Close()
	browser.call("POST", "/api/v1/prototype/album", `{}`, 200).Body.Close()
	desktop.call("POST", "/api/v1/prototype/album", `{}`, 400).Body.Close()
	res = browser.call("GET", "/api/v1/prototype/thumb/f1?size=320&version=1", "", 200)
	if res.Header.Get("Content-Type") != "image/jpeg" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("thumbnail privacy headers", res.Header)
	}
	res.Body.Close()
}

func TestGridReportThresholds(t *testing.T) {
	valid := GridReport{Count: 20_000, Engine: "test WebKit", WarmP95: 1000, FrameP95: 33, WarmSamples: 5, Frames: 200, MaxCells: 40, CellLimit: 48, MaxImages: 6, MaxPages: 2, MaxCachedImages: 240, MaxCachedPages: 6, Cancelled: 1, Interactions: true, Updates: 14, Invalidations: 14, WarmVisible: 100}
	if err := valid.Validate(20_000); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*GridReport){
		func(r *GridReport) { r.Count = 100_000 }, func(r *GridReport) { r.WarmP95 = 1000.01 },
		func(r *GridReport) { r.FrameP95 = 33.01 }, func(r *GridReport) { r.WarmSamples = 4 },
		func(r *GridReport) { r.Frames = 179 }, func(r *GridReport) { r.MaxCells = 49 },
		func(r *GridReport) { r.MaxImages = 7 }, func(r *GridReport) { r.MaxPages = 3 },
		func(r *GridReport) { r.MaxCachedImages = 241 }, func(r *GridReport) { r.MaxCachedImages = 99 },
		func(r *GridReport) { r.MaxCachedPages = 7 }, func(r *GridReport) { r.Cancelled = 0 },
		func(r *GridReport) { r.Interactions = false }, func(r *GridReport) { r.Error = "failed" },
		func(r *GridReport) { r.Updates = 9 }, func(r *GridReport) { r.Invalidations = 9 }, func(r *GridReport) { r.WarmVisible = 99 },
	} {
		r := valid
		change(&r)
		if err := r.Validate(20_000); err == nil {
			t.Fatalf("accepted failed measurement: %+v", r)
		}
	}
}
