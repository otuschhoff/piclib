package runtimehost

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/statistics"
)

func TestStatisticsDTOExactStringsAndNonNullArrays(t *testing.T) {
	out := statisticsDTO(catalog.StatisticsSnapshot{
		Generation: math.MaxInt64,
		Categories: []catalog.StatisticsCategory{{ID: "tracked", StatisticsMetrics: catalog.StatisticsMetrics{Bytes: math.MaxInt64, Files: 9007199254740993}}},
	})
	wire, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"generation":"9223372036854775807"`, `"bytes":"9223372036854775807"`, `"files":"9007199254740993"`, `"notes":[]`, `"years":[]`, `"auxiliary":[]`} {
		if !bytes.Contains(wire, []byte(expected)) {
			t.Fatalf("missing %s in %s", expected, wire)
		}
	}
	if bytes.Contains(wire, []byte("rootId")) || bytes.Contains(wire, []byte("account")) || bytes.Contains(wire, []byte("folder")) {
		t.Fatal("private identifier in public projection")
	}
	records, err := json.Marshal(statisticsRecordsDTO(catalog.StatisticsRecordsPage{}))
	if err != nil || !bytes.Contains(records, []byte(`"records":[]`)) {
		t.Fatal(string(records), err)
	}
}
func TestStatisticsHandlersCachedReadValidationGenerationAndOwnerRebuild(t *testing.T) {
	store, err := catalog.Open(context.Background(), filepath.Join(t.TempDir(), "library"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var observed atomic.Int64
	service, err := statistics.New(statistics.Config{Store: store, ObserveAuxiliary: func(context.Context) ([]catalog.StatisticsAuxiliary, error) { observed.Add(1); return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	l := &listener{host: &Host{store: store, statistics: service}}
	owner, err := store.PrincipalByName(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := store.SavePrincipal(context.Background(), catalog.Principal{Username: "statsviewer", Role: "viewer", Hash: strings.Repeat("x", 100)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, method, url, body string
		principal               catalog.Principal
		capability              catalog.Capability
		handler                 func(http.ResponseWriter, *http.Request)
		code                    int
	}{
		{"cached-viewer", "GET", "/api/v1/statistics", "", viewer, catalog.ReadLibrary, l.statisticsOverview, 200},
		{"cached-query-rejected", "GET", "/api/v1/statistics?scan=true", "", viewer, catalog.ReadLibrary, l.statisticsOverview, 400},
		{"generation-required", "GET", "/api/v1/statistics/records?category=tracked", "", viewer, catalog.ReadLibrary, l.statisticsRecords, 400},
		{"repeated-category", "GET", "/api/v1/statistics/records?category=tracked&category=managed&generation=1", "", viewer, catalog.ReadLibrary, l.statisticsRecords, 400},
		{"owner-confirmation", "POST", "/api/v1/statistics/rebuild", `{"confirmed":false}`, owner, catalog.AdminLibrary, l.rebuildStatistics, 400},
		{"viewer-rebuild-forbidden", "POST", "/api/v1/statistics/rebuild", `{"confirmed":true}`, viewer, catalog.ReadLibrary, l.rebuildStatistics, 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(tt.method, tt.url, strings.NewReader(tt.body))
			if tt.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			request = request.WithContext(catalog.WithAuthority(request.Context(), catalog.Authority{Principal: tt.principal, Capability: tt.capability, Action: "statistics test"}))
			response := httptest.NewRecorder()
			tt.handler(response, request)
			if response.Code != tt.code {
				t.Fatal(response.Code, response.Body.String())
			}
		})
	}
	if observed.Load() != 0 {
		t.Fatal("cached reads or rejected commands observed source storage")
	}
	request := httptest.NewRequest("POST", "/api/v1/statistics/rebuild", strings.NewReader(`{"confirmed":true}`))
	request.Header.Set("Content-Type", "application/json")
	request = request.WithContext(catalog.WithAuthority(request.Context(), catalog.Authority{Principal: owner, Capability: catalog.AdminLibrary, Action: "statistics rebuild"}))
	response := httptest.NewRecorder()
	l.rebuildStatistics(response, request)
	if response.Code != 202 {
		t.Fatal(response.Code, response.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		s, err := service.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if s.Ready && !s.Rebuilding {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("rebuild did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	for _, tt := range []struct {
		name, query string
		code        int
	}{
		{"valid", "category=tracked&generation=1", 200},
		{"bad-category", "category=secret&generation=1", 400},
		{"bad-limit", "category=tracked&generation=1&limit=201", 400},
		{"bad-year", "category=tracked&generation=1&year=unknown", 400},
		{"wrong-generation", "category=tracked&generation=2", 409},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/v1/statistics/records?"+tt.query, nil)
			req = req.WithContext(catalog.WithAuthority(req.Context(), catalog.Authority{Principal: viewer, Capability: catalog.ReadLibrary}))
			res := httptest.NewRecorder()
			l.statisticsRecords(res, req)
			if res.Code != tt.code {
				t.Fatal(res.Code, res.Body.String())
			}
		})
	}
	if _, err := store.CreatePhoto(context.Background(), "Catalog edit"); err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	l.statisticsRecords(response, httptest.NewRequest("GET", "/api/v1/statistics/records?category=tracked&generation=1", nil))
	if response.Code != 409 {
		t.Fatal(response.Code, response.Body.String())
	}
	if observed.Load() != 1 {
		t.Fatal("records triggered auxiliary rebuild", observed.Load())
	}
}
