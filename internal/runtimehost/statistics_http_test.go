package runtimehost

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/statistics"
)

func TestStatisticsRouterRolesOriginCSRFAndDurableRebuild(t *testing.T) {
	h, store, owner := productionHost(t)
	setupOwner(t, owner)
	photo, err := store.CreatePhoto(context.Background(), "Statistics HTTP fixture")
	if err != nil {
		t.Fatal(err)
	}
	version, err := store.AddVersion(context.Background(), photo.ID, photo.Revision, 1, "Original")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := store.AddRepresentation(context.Background(), version.ID, version.Revision, catalog.Representation{Role: "original", Format: "jpeg", Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	root, err := store.AddRoot(context.Background(), catalog.Root{Path: filepath.Join(h.root, "not-mounted"), Kind: "reference", CaseSensitive: true, Normalization: "NFC"})
	if err != nil {
		t.Fatal(err)
	}
	file, err := store.AddFile(context.Background(), rep.ID, rep.Revision, catalog.FileInstance{RootID: root.ID, RelativePath: "fixture.jpg", Status: "missing", SizeBytes: 128, ModifiedNS: 1})
	if err != nil {
		t.Fatal(err)
	}
	var observed atomic.Int64
	release := make(chan struct{})
	service, err := statistics.New(statistics.Config{Store: store, ObserveAuxiliary: func(ctx context.Context) ([]catalog.StatisticsAuxiliary, error) {
		observed.Add(1)
		select {
		case <-release:
			return []catalog.StatisticsAuxiliary{{ID: "staging", State: "observed", Bytes: 42}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	h.SetStatistics(service)
	createNamed(t, owner, "statsreader", "viewer")
	createNamed(t, owner, "statseditor", "editor")
	if err := h.StartBrowser("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	viewer, editor := clientFor(t, h.browser.url), clientFor(t, h.browser.url)
	namedLogin(t, viewer, "statsreader")
	namedLogin(t, editor, "statseditor")
	clientFor(t, h.browser.url).call("GET", "/api/v1/statistics", "", 401).Body.Close()
	for _, client := range []*testClient{owner, viewer, editor} {
		out := decodeResponse[StatisticsDTO](t, client.call("GET", "/api/v1/statistics", "", 200))
		if out.Ready || out.Rebuilding {
			t.Fatal("opening Settings started work", out)
		}
	}
	for _, client := range []*testClient{viewer, editor} {
		client.call("POST", "/api/v1/statistics/rebuild", `{"confirmed":true}`, 403).Body.Close()
		client.call("GET", "/api/v1/statistics/private", "", 403).Body.Close()
	}
	for _, test := range []struct{ name, origin, csrf string }{
		{"foreign-origin", "https://invalid.example", owner.session.CSRF},
		{"missing-origin", "", owner.session.CSRF},
		{"bad-csrf", owner.base, "invalid"},
		{"missing-csrf", owner.base, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			req, err := http.NewRequest("POST", owner.base+"/api/v1/statistics/rebuild", strings.NewReader(`{"confirmed":true}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", test.origin)
			req.Header.Set("X-Piclib-CSRF", test.csrf)
			req.Header.Set("Content-Type", "application/json")
			res, err := owner.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != 403 {
				t.Fatal(res.StatusCode)
			}
		})
	}
	if observed.Load() != 0 {
		t.Fatal("reads or rejected requests observed storage")
	}
	job := decodeResponse[StatisticsRebuildDTO](t, owner.call("POST", "/api/v1/statistics/rebuild", `{"confirmed":true}`, 202))
	second := decodeResponse[StatisticsRebuildDTO](t, owner.call("POST", "/api/v1/statistics/rebuild", `{"confirmed":true}`, 202))
	if job.JobID == "" || second.JobID != job.JobID {
		t.Fatal("rebuilds were not durably deduplicated", job, second)
	}
	close(release)
	var snapshot StatisticsDTO
	deadline := time.Now().Add(5 * time.Second)
	for {
		snapshot = decodeResponse[StatisticsDTO](t, owner.call("GET", "/api/v1/statistics", "", 200))
		if snapshot.Ready && !snapshot.Rebuilding {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(snapshot)
		}
		time.Sleep(time.Millisecond)
	}
	if snapshot.Stale || snapshot.Categories[0].Files != "1" || snapshot.Categories[0].Bytes != "128" {
		t.Fatal(snapshot)
	}
	for _, client := range []*testClient{viewer, editor} {
		read := decodeResponse[StatisticsDTO](t, client.call("GET", "/api/v1/statistics", "", 200))
		if read.Generation != snapshot.Generation || read.Stale {
			t.Fatal(read)
		}
		page := decodeResponse[StatisticsRecordsDTO](t, client.call("GET", "/api/v1/statistics/records?category=tracked&generation="+snapshot.Generation, "", 200))
		if len(page.Records) != 1 || page.Records[0].PhotoID != string(photo.ID) || page.Records[0].FileID != string(file.ID) || page.Records[0].Bytes != "128" || page.Records[0].Year != "Unknown" {
			t.Fatal(page)
		}
	}
	if observed.Load() != 1 {
		t.Fatal("record readers caused observation", observed.Load())
	}
	// A durable catalog mutation invalidates contributor pagination rather than
	// silently mixing the old overview with current owning-photo records.
	if _, err := store.CreatePhoto(context.Background(), "Later catalog mutation"); err != nil {
		t.Fatal(err)
	}
	viewer.call("GET", "/api/v1/statistics/records?category=tracked&generation="+snapshot.Generation, "", 409).Body.Close()
}
