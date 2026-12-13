package runtimehost

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/statistics/testfixture"
	"github.com/otuschhoff/piclib/internal/storage"
)

func TestBrowseAuthorizedHTTPReferenceP95(t *testing.T) {
	if os.Getenv("PICLIB_BROWSE_PERF") != "1" {
		t.Skip("set PICLIB_BROWSE_PERF=1 for indexed reference/stretch HTTP acceptance")
	}
	for _, count := range []int{20_000, 100_000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			ctx := t.Context()
			library := filepath.Join(t.TempDir(), "library")
			store, err := catalog.Open(ctx, library)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := storage.Open(filepath.Join(library, "catalog.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			populateErr := testfixture.Populate(ctx, db, count)
			closeErr := db.Close()
			if populateErr != nil || closeErr != nil {
				t.Fatal(populateErr, closeErr)
			}
			h, opened, client := productionHost(t, library)
			h.SetScanner(scanning.New(opened, func(context.Context, *os.File) (catalog.Extraction, error) {
				return catalog.Extraction{}, fmt.Errorf("reference browsing must never extract originals")
			}))
			setupOwner(t, client)
			samples := make([]time.Duration, 0, 80)
			for index := range 90 {
				start := time.Now()
				page := decodeResponse[BrowseResult](t, client.call("GET", "/api/v1/library/browse?format=jpeg&sort=date&direction=asc&limit=200", "", 200))
				elapsed := time.Since(start)
				if len(page.Items) != 200 || page.Total != int64(count) || page.Offset != 0 {
					t.Fatal("indexed first-page shape or count differs from the reference catalog")
				}
				for index, item := range page.Items {
					expected, err := catalog.EncodeID(int64((index + 1) * 20))
					if err != nil {
						t.Fatal(err)
					}
					if item.ID != string(expected) || item.Format != "jpeg" {
						t.Fatal("indexed first-page ordering or representation differs from the independent fixture oracle")
					}
				}
				if index >= 10 {
					samples = append(samples, elapsed)
				}
			}
			slices.Sort(samples)
			p50, p95, p99 := samples[39], samples[75], samples[79]
			t.Logf("authenticated indexed JPEG/date first page: OS=%s arch=%s Go=%s CPUs=%d photos=%d files=%d limit=200 observations=seeded JPEG/ORF pixels=not-decoded cache=warm warmup=10 samples=80 p50=%s p95=%s p99=%s", runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.NumCPU(), count, count+count/2, p50, p95, p99)
			if p95 > 300*time.Millisecond {
				t.Fatalf("indexed first-page p95 %s exceeds 300ms", p95)
			}
		})
	}
}
