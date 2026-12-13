package runtimehost

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/similarity"
	"github.com/otuschhoff/piclib/internal/statistics"
	"github.com/otuschhoff/piclib/internal/statistics/testfixture"
	"github.com/otuschhoff/piclib/internal/storage"
)

func TestStatisticsAuthorizedHTTPReferenceP95(t *testing.T) {
	if os.Getenv("PICLIB_STATISTICS_PERF") != "1" {
		t.Skip("set PICLIB_STATISTICS_PERF=1 for authorized HTTP reference/stretch acceptance")
	}
	for _, n := range []int{20000, 100000} {
		t.Run(fmt.Sprintf("photos=%d/files=%d", n, n+n/2), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			library := filepath.Join(t.TempDir(), "library")
			initial, err := catalog.Open(ctx, library)
			if err != nil {
				t.Fatal(err)
			}
			if err := initial.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := storage.Open(filepath.Join(library, "catalog.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			err = testfixture.Populate(ctx, db, n)
			closeErr := db.Close()
			if err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
			// Opening the real catalog runs actual timeline projection upkeep;
			// productionHost authenticates its real HTTP router/session layer.
			h, store, client := productionHost(t, library)
			setupOwner(t, client)
			service, err := statistics.New(statistics.Config{Store: store, ObserveAuxiliary: statistics.LibraryAuxiliary(library, store)})
			if err != nil {
				t.Fatal(err)
			}
			h.SetStatistics(service)
			owner, err := store.PrincipalByName(ctx, "owner")
			if err != nil {
				t.Fatal(err)
			}
			actor := catalog.WithAuthority(ctx, catalog.Authority{Principal: owner, Capability: catalog.AdminLibrary, Action: "statistics HTTP acceptance"})
			pixels, err := similarity.FromImage(ctx, image.NewNRGBA(image.Rect(0, 0, 96, 64)))
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range []catalog.ID{"1", "3"} {
				file, err := store.ObservedFile(actor, id)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.PutSimilarityDescriptor(actor, catalog.SimilarityDescriptor{FileID: id, SourceRevision: catalog.SimilaritySourceRevision(file), Recipe: catalog.SimilarityRecipe, Data: pixels.Encode(), Provenance: `{"recipe":"synthetic-reference-oriented-pixels"}`}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := service.Rebuild(actor); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(30 * time.Second)
			for {
				snapshot, err := service.Snapshot(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if snapshot.Ready && !snapshot.Rebuilding {
					if snapshot.Stale || snapshot.Error != "" {
						t.Fatal(snapshot)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("reference rebuild did not finish", snapshot)
				}
				time.Sleep(10 * time.Millisecond)
			}
			var samples []time.Duration
			for i := 0; i < 210; i++ {
				start := time.Now()
				out := decodeResponse[StatisticsDTO](t, client.call("GET", "/api/v1/statistics", "", 200))
				elapsed := time.Since(start)
				if !out.Ready || out.Stale || len(out.Years) < 20 || out.Categories[0].Photos != fmt.Sprint(n) || out.Categories[0].Files != fmt.Sprint(n+n/2) || out.Categories[3].DuplicateGroups == "0" || out.Categories[0].UniqueBytes == "0" {
					t.Fatal("not the actual reference overview/year response", out.Categories)
				}
				foundCandidates := false
				for _, category := range out.Categories {
					if category.ID == "similar_candidates" && category.Files == "2" && category.RedundantBytes == "0" {
						foundCandidates = true
					}
				}
				if !foundCandidates {
					t.Fatal("reference overview omitted actual cached similarity participants", out.Categories)
				}
				if i >= 10 {
					samples = append(samples, elapsed)
				}
			}
			sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
			p50, p95, p99 := samples[99], samples[189], samples[197]
			t.Logf("authenticated HTTP GET /api/v1/statistics (overview+all years; includes authorization, transport, JSON encoding/decoding): OS=%s arch=%s Go=%s CPUs=%d JPEG=4032x3024 ORF=5184x3888 pipeline=reference-v1 codecs=not-decoded cache=warm warmup=10 samples=%d p50=%s p95=%s p99=%s", runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.NumCPU(), len(samples), p50, p95, p99)
			if p95 > 300*time.Millisecond {
				t.Fatalf("authorized HTTP cached p95 %s exceeds 300ms", p95)
			}
		})
	}
}
