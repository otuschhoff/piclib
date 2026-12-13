package scanning

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func waitScanJob(t *testing.T, s *Service, id catalog.ID) catalog.Scan {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for {
		job, err := s.Store.Job(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		switch job.State {
		case "completed", "completed_with_errors", "failed", "cancelled":
			run, err := s.Store.Scan(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return run
		}
		select {
		case <-ctx.Done():
			t.Fatal("scan did not settle", job, ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestScanUsesConfiguredConcurrentMetadataWorkers(t *testing.T) {
	for _, workers := range []int{1, 3, catalog.MaxScanWorkers} {
		t.Run(fmt.Sprint(workers), func(t *testing.T) {
			s, store, _, root, directory := setup(t)
			ctx := t.Context()
			settings, err := store.SetScanSettings(ctx, 1, workers)
			if err != nil {
				t.Fatal(err)
			}
			for index := range workers * 2 {
				photo(t, filepath.Join(directory, fmt.Sprintf("photo-%02d.jpg", index)))
			}
			extract := s.Extract
			var active, peak atomic.Int64
			entered := make(chan struct{}, workers*2)
			release := make(chan struct{}, workers)
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
				n := active.Add(1)
				defer active.Add(-1)
				for previous := peak.Load(); n > previous && !peak.CompareAndSwap(previous, n); previous = peak.Load() {
				}
				select {
				case entered <- struct{}{}:
				default:
				}
				select {
				case <-release:
					return extract(ctx, file)
				case <-ctx.Done():
					return catalog.Extraction{}, ctx.Err()
				}
			}
			job, err := s.Start(ctx, root.ID, "configured-concurrent-scan", false)
			if err != nil {
				t.Fatal(err)
			}
			for range workers {
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("metadata extraction did not reach configured concurrency", active.Load(), workers)
				}
			}
			if active.Load() != int64(workers) {
				t.Fatal("wrong concurrency", active.Load(), workers)
			}
			if _, err := store.SetScanSettings(ctx, settings.Revision, 1); err != nil {
				t.Fatal(err)
			}
			for range workers {
				release <- struct{}{}
			}
			for range workers {
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("running scan changed its concurrency limit mid-scan", active.Load(), workers)
				}
			}
			close(release)
			run := waitScanJob(t, s, job.ID)
			if run.State != "completed" || run.Cataloged != int64(workers*2) || peak.Load() != int64(workers) || active.Load() != 0 {
				t.Fatal("concurrent scan incomplete or exceeded its limit", run, peak.Load(), active.Load())
			}
			peak.Store(0)
			job, err = s.Start(ctx, root.ID, "configured-next-scan", true)
			if err != nil {
				t.Fatal(err)
			}
			if next := waitScanJob(t, s, job.ID); next.State != "completed" || peak.Load() != 1 {
				t.Fatal("next scan did not adopt changed limit", next, peak.Load())
			}
		})
	}
}

func TestScanCancellationJoinsActiveMetadataWorkers(t *testing.T) {
	s, store, engine, root, directory := setup(t)
	if _, err := store.SetScanSettings(t.Context(), 1, 3); err != nil {
		t.Fatal(err)
	}
	for index := range 8 {
		photo(t, filepath.Join(directory, fmt.Sprintf("photo-%d.jpg", index)))
	}
	var active atomic.Int64
	entered := make(chan struct{}, 3)
	s.Extract = func(ctx context.Context, _ *os.File) (catalog.Extraction, error) {
		active.Add(1)
		defer active.Add(-1)
		entered <- struct{}{}
		<-ctx.Done()
		return catalog.Extraction{}, ctx.Err()
	}
	job, err := s.Start(t.Context(), root.ID, "cancel-concurrent-scan", false)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("workers did not start")
		}
	}
	if err := engine.Revoke(t.Context(), root.ID, root.Revision); err != nil {
		t.Fatal(err)
	}
	run := waitScanJob(t, s, job.ID)
	if run.State == "completed" || run.InventoryComplete || active.Load() != 0 {
		t.Fatal("revocation left active workers or a success-shaped scan", run, active.Load())
	}
}

func TestScanConcurrentExtractionRetriesRemainBounded(t *testing.T) {
	s, _, _, root, directory := setup(t)
	extract := s.Extract
	var attempts atomic.Int64
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		if filepath.Base(file.Name()) == "retry.jpg" {
			attempts.Add(1)
			return catalog.Extraction{}, &source.Failure{Code: "transient_test_failure", Retryable: true}
		}
		return extract(ctx, file)
	}
	photo(t, filepath.Join(directory, "retry.jpg"))
	photo(t, filepath.Join(directory, "okay.jpg"))
	run := complete(t, s, root.ID, "bounded-concurrent-retries")
	if run.State != "completed_with_errors" || run.Cataloged != 1 || run.Failed != 1 || attempts.Load() != 3 {
		t.Fatal("retry budget or independent file progress lost", run, attempts.Load())
	}
}

func TestParallelCancelsAndJoinsOnFirstError(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started, exited := make(chan struct{}), make(chan struct{})
	want := errors.New("stop concurrent processing")
	err := parallel(ctx, 100, 2, func(ctx context.Context, index int) error {
		if index == 0 {
			close(started)
			<-ctx.Done()
			close(exited)
			return ctx.Err()
		}
		<-started
		return want
	})
	if !errors.Is(err, want) {
		t.Fatal("first error lost", err)
	}
	select {
	case <-exited:
	default:
		t.Fatal("parallel returned before joining cancelled work")
	}
}
