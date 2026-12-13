package scanning

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestThumbnailGenerationSaturatesConfiguredPoolAndCacheBypassesIt(t *testing.T) {
	for _, workers := range []int{1, 16, 128} {
		t.Run(fmt.Sprint(workers), func(t *testing.T) {
			s, store, _, root, path := setup(t)
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			for i := range workers + 2 {
				photo(t, filepath.Join(path, fmt.Sprintf("%03d.jpg", i)))
			}
			job, err := s.Start(ctx, root.ID, "concurrent-thumbnail-generation", false)
			if err != nil {
				t.Fatal(err)
			}
			var run catalog.Scan
			for {
				run, err = store.Scan(ctx, job.ID)
				if err != nil {
					t.Fatal(err)
				}
				if run.State == "completed" || run.State == "completed_with_errors" || run.State == "failed" {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("bulk thumbnail fixture scan did not finish", ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
			if run.Cataloged != int64(workers+2) {
				t.Fatal("synthetic photos not cataloged", run)
			}
			settings, err := store.SetThumbnailSettings(ctx, 1, 128, workers)
			if err != nil {
				t.Fatal(err)
			}
			s.Render = func(context.Context, *os.File) ([]byte, string, error) {
				return []byte("controlled cached derivative"), `{}`, nil
			}
			cached, err := store.ObservedPath(ctx, root.ID, "000.jpg")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Thumbnail(ctx, cached.ID, SourceRevision(cached)); err != nil {
				t.Fatal(err)
			}
			entered, unblock := make(chan struct{}, workers+1), make(chan struct{})
			var active, peak atomic.Int32
			s.Render = func(ctx context.Context, _ *os.File) ([]byte, string, error) {
				now := active.Add(1)
				defer active.Add(-1)
				for previous := peak.Load(); now > previous; previous = peak.Load() {
					if peak.CompareAndSwap(previous, now) {
						break
					}
				}
				entered <- struct{}{}
				select {
				case <-unblock:
					return []byte("controlled concurrent derivative"), `{}`, nil
				case <-ctx.Done():
					return nil, "", ctx.Err()
				}
			}
			var work sync.WaitGroup
			defer func() { cancel(); work.Wait() }()
			results := make(chan error, workers+1)
			for i := 1; i <= workers+1; i++ {
				file, err := store.ObservedPath(ctx, root.ID, fmt.Sprintf("%03d.jpg", i))
				if err != nil {
					t.Fatal(err)
				}
				work.Go(func() {
					_, err := s.Thumbnail(ctx, file.ID, SourceRevision(file))
					results <- err
				})
			}
			for range workers {
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal("configured generation pool did not saturate", peak.Load(), ctx.Err())
				}
			}
			cacheCtx, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			if _, err := s.Thumbnail(cacheCtx, cached.ID, SourceRevision(cached)); err != nil {
				t.Fatal("cache hit waited behind generation", err)
			}
			select {
			case <-entered:
				t.Fatal("worker limit exceeded")
			default:
			}
			// A stale request/settings snapshot must not restore an older limit.
			if err := s.ConfigureThumbnails(catalog.ThumbnailSettings{FetchWorkers: 128, GenerateWorkers: 1, Revision: settings.Revision - 1}); err != nil {
				t.Fatal(err)
			}
			close(unblock)
			work.Wait()
			for range workers + 1 {
				if err := <-results; err != nil {
					t.Fatal(err)
				}
			}
			if peak.Load() != int32(workers) {
				t.Fatal("generation did not obey the configured ceiling", peak.Load(), workers)
			}
			s.Render = func(context.Context, *os.File) ([]byte, string, error) {
				return nil, "", errors.New("retained thumbnail was regenerated")
			}
			for i := range workers + 2 {
				file, err := store.ObservedPath(ctx, root.ID, fmt.Sprintf("%03d.jpg", i))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.Thumbnail(ctx, file.ID, SourceRevision(file)); err != nil {
					t.Fatal("browsing evicted a generated thumbnail", i, err)
				}
			}
		})
	}
}

func TestScanMissingSourceRemovesCachedDerivatives(t *testing.T) {
	s, store, _, root, directory := setup(t)
	ctx := t.Context()
	filename := filepath.Join(directory, "one.jpg")
	photo(t, filename)
	complete(t, s, root.ID, "cached-source-initial")
	file, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	render := func(context.Context, *os.File) ([]byte, string, error) {
		calls.Add(1)
		return []byte("controlled JPEG"), `{}`, nil
	}
	s.Render, s.RenderPreview = render, render
	revision := SourceRevision(file)
	if _, err := s.Thumbnail(ctx, file.ID, revision); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Preview(ctx, file.ID, revision); err != nil {
		t.Fatal(err)
	}
	complete(t, s, root.ID, "cached-source-unchanged")
	if _, err := s.Thumbnail(ctx, file.ID, revision); err != nil || calls.Load() != 2 {
		t.Fatal("unchanged scan discarded a thumbnail", err, calls.Load())
	}
	if err := os.Remove(filename); err != nil {
		t.Fatal(err)
	}
	complete(t, s, root.ID, "cached-source-removed")
	current, err := store.ObservedFile(ctx, file.ID)
	if err != nil || current.Status != "missing" {
		t.Fatal("scan did not confirm missing source", current, err)
	}
	for _, kind := range []string{catalog.ThumbnailDerivative, catalog.PreviewDerivative} {
		key := catalog.ThumbnailCacheKey(file.ID, revision, kind)
		if _, _, err := store.CachedThumbnail(ctx, key); !errors.Is(err, catalog.ErrNotFound) {
			t.Fatal("scan retained missing-source cache", kind, err)
		}
	}
}
