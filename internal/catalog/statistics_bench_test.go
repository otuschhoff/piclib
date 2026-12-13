package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/statistics/testfixture"
)

func statisticsReferenceCatalog(t testing.TB, photos int) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "library"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// Real photo/version/representation hierarchy: one JPEG per photo and one
	// ORF per even-numbered photo. Adjacent JPEGs/ORFs share verified hashes
	// across capture years; 5% of photos have genuinely unknown dates.
	if err := testfixture.Populate(ctx, s.db, photos); err != nil {
		t.Fatal(err)
	}
	if err := s.writeTimeout(ctx, 2*time.Minute, func(context.Context, *sql.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.RebuildStatistics(ctx, false, nil); err != nil {
		t.Fatal(err)
	}
	return s
}

// Explicit acceptance gate measures individual requests, not a b.N average.
// The returned SQL cache contains the entire overview and all effective-year
// rows from the actual reference hierarchy/projection above.
func TestStatisticsCachedReferenceP95(t *testing.T) {
	if os.Getenv("PICLIB_STATISTICS_PERF") != "1" {
		t.Skip("set PICLIB_STATISTICS_PERF=1 for generated reference/stretch acceptance")
	}
	for _, n := range []int{20000, 100000} {
		t.Run(fmt.Sprintf("photos=%d/files=%d", n, n+n/2), func(t *testing.T) {
			s := statisticsReferenceCatalog(t, n)
			var samples []time.Duration
			for i := 0; i < 210; i++ {
				start := time.Now()
				out, err := s.Statistics(context.Background())
				elapsed := time.Since(start)
				if err != nil {
					t.Fatal(err)
				}
				if !out.Ready || out.Stale || len(out.Years) < 20 || out.Categories[0].Photos != int64(n) || out.Categories[0].Files != int64(n+n/2) || out.Categories[3].DuplicateGroups == 0 || out.Categories[0].UniqueBytes == 0 {
					t.Fatal("not the generated overview/year snapshot", out.Categories)
				}
				if i >= 10 {
					samples = append(samples, elapsed)
				}
			}
			sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
			p50, p95, p99 := samples[99], samples[189], samples[197]
			t.Logf("cached overview+all years: OS=%s arch=%s Go=%s CPUs=%d JPEG=4032x3024 ORF=5184x3888 pipeline=reference-v1 warmup=10 samples=%d p50=%s p95=%s p99=%s", runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.NumCPU(), len(samples), p50, p95, p99)
			if p95 > 300*time.Millisecond {
				t.Fatalf("cached p95 %s exceeds 300ms", p95)
			}
		})
	}
}
func BenchmarkStatisticsCachedOverviewYears(b *testing.B) {
	for _, n := range []int{20000, 100000} {
		b.Run(fmt.Sprintf("photos=%d/files=%d", n, n+n/2), func(b *testing.B) {
			s := statisticsReferenceCatalog(b, n)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.Statistics(context.Background()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
