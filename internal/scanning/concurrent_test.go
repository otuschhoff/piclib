package scanning

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"piclib/internal/catalog"
	"piclib/internal/source"
)

func TestDerivativeMissingSourceIsExplicitAndRendererErrorsArePreserved(t *testing.T) {
	for _, kind := range []string{"thumbnail", "preview"} {
		for _, boundary := range []string{"before", "cached", "during", "renderer_error"} {
			t.Run(kind+"/"+boundary, func(t *testing.T) {
				s, store, _, root, path := setup(t)
				ctx := context.Background()
				directory := filepath.Join(path, "nested")
				if err := os.Mkdir(directory, 0700); err != nil {
					t.Fatal(err)
				}
				name := filepath.Join(directory, "one.jpg")
				photo(t, name)
				complete(t, s, root.ID, "missing-derivative-boundary")
				file, err := store.ObservedPath(ctx, root.ID, "nested/one.jpg")
				if err != nil {
					t.Fatal(err)
				}
				render := func(context.Context, *os.File) ([]byte, string, error) {
					if boundary == "during" {
						if err := os.Rename(directory, filepath.Join(path, "moved")); err != nil {
							return nil, "", err
						}
					}
					if boundary == "renderer_error" {
						return nil, "", os.ErrNotExist
					}
					return []byte("controlled derivative"), `{}`, nil
				}
				s.Render, s.RenderPreview = render, render
				run := s.Thumbnail
				if kind == "preview" {
					run = s.Preview
				}
				if boundary == "cached" {
					if _, err := run(ctx, file.ID, SourceRevision(file)); err != nil {
						t.Fatal(err)
					}
				}
				if boundary == "before" || boundary == "cached" {
					if err := os.Remove(name); err != nil {
						t.Fatal(err)
					}
				}
				out, err := run(ctx, file.ID, SourceRevision(file))
				var failure *source.Failure
				if boundary == "renderer_error" {
					if !errors.Is(err, os.ErrNotExist) || errors.As(err, &failure) {
						t.Fatalf("renderer error misclassified: %v", err)
					}
				} else if !errors.As(err, &failure) || failure.Code != "file_missing" {
					t.Fatalf("missing source was not classified: %v", err)
				}
				if len(out.JPEG) != 0 {
					t.Fatal("missing source served derivative bytes")
				}
			})
		}
	}
}

func TestConcurrentThumbnailRequestsCoalesceAndRevocationFencesResults(t *testing.T) {
	s, store, engine, root, path := setup(t)
	ctx := context.Background()
	photo(t, filepath.Join(path, "one.jpg"))
	complete(t, s, root.ID, "thumbnail-coalescing")
	file, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	s.Render = func(context.Context, *os.File) ([]byte, string, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return []byte("controlled result"), `{}`, nil
	}
	results := make(chan error, 8)
	var work sync.WaitGroup
	for range 8 {
		work.Add(1)
		go func() { defer work.Done(); _, err := s.Thumbnail(ctx, file.ID, SourceRevision(file)); results <- err }()
	}
	<-entered
	close(release)
	work.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("concurrent render duplicated %d times", calls.Load())
	}
	if err := engine.Revoke(ctx, root.ID, root.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Thumbnail(ctx, file.ID, SourceRevision(file)); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("revoked source served cached bytes: %v", err)
	}
}
