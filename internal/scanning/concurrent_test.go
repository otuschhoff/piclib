package scanning

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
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
				if boundary == "cached" {
					recipe := catalog.ThumbnailDerivative
					if kind == "preview" {
						recipe = catalog.PreviewDerivative
					}
					key := catalog.ThumbnailCacheKey(file.ID, SourceRevision(file), recipe)
					if _, _, err := store.CachedThumbnail(ctx, key); !errors.Is(err, catalog.ErrNotFound) {
						t.Fatal("missing source retained cached bytes", err)
					}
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

func TestThumbnailCoalescingSharesSuccessAndFailure(t *testing.T) {
	for _, name := range []string{"success", "failure"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var s Service
				var calls atomic.Int32
				entered, release := make(chan struct{}), make(chan struct{})
				failure := errors.New("controlled render failure")
				run := func() (Thumbnail, error) {
					calls.Add(1)
					close(entered)
					<-release
					if name == "failure" {
						return Thumbnail{}, failure
					}
					return Thumbnail{JPEG: []byte("coalesced JPEG")}, nil
				}
				var work sync.WaitGroup
				call := func() {
					result, err := s.coalesceThumbnail(t.Context(), "same-source-and-recipe", run)
					if name == "failure" {
						if !errors.Is(err, failure) {
							t.Error("waiter did not receive shared failure", err)
						}
					} else if err != nil || string(result.JPEG) != "coalesced JPEG" {
						t.Error("waiter did not receive shared result", result, err)
					}
				}
				work.Go(call)
				<-entered
				for range 32 {
					work.Go(call)
				}
				synctest.Wait()
				close(release)
				work.Wait()
				if calls.Load() != 1 {
					t.Fatal("duplicate generation for coalesced requests", calls.Load())
				}
				result, err := s.coalesceThumbnail(t.Context(), "same-source-and-recipe", func() (Thumbnail, error) {
					return Thumbnail{JPEG: []byte("explicit retry")}, nil
				})
				if err != nil || string(result.JPEG) != "explicit retry" {
					t.Fatal("completed flight prevented retry", result, err)
				}
			})
		})
	}
}

func TestThumbnailCoalescingWaiterCancellationDoesNotCancelGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s Service
		entered, release := make(chan struct{}), make(chan struct{})
		var work sync.WaitGroup
		work.Go(func() {
			result, err := s.coalesceThumbnail(t.Context(), "source", func() (Thumbnail, error) {
				close(entered)
				<-release
				return Thumbnail{JPEG: []byte("JPEG")}, nil
			})
			if err != nil || string(result.JPEG) != "JPEG" {
				t.Error("waiter cancellation interrupted leader", err)
			}

		})
		<-entered
		ctx, cancel := context.WithCancel(t.Context())
		work.Go(func() {
			_, err := s.coalesceThumbnail(ctx, "source", func() (Thumbnail, error) {
				t.Error("cancelled waiter started another render")
				return Thumbnail{}, nil
			})
			if !errors.Is(err, context.Canceled) {
				t.Error("waiter ignored cancellation", err)
			}
		})
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(release)
		work.Wait()
	})
}

func TestThumbnailCoalescingReplacementDoesNotInheritInterruptedLeader(t *testing.T) {
	for _, test := range []struct {
		name      string
		failure   error
		interrupt bool
	}{
		{"canceled leader", context.Canceled, true},
		{"expired leader", context.DeadlineExceeded, true},
		{"nested cancellation remains a failure", context.Canceled, false},
		{"nested deadline remains a failure", context.DeadlineExceeded, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var s Service
				ctx, cancel := context.WithCancel(t.Context())
				if test.interrupt && errors.Is(test.failure, context.DeadlineExceeded) {
					cancel()
					ctx, cancel = context.WithTimeout(t.Context(), time.Second)
				}
				defer cancel()
				entered, release := make(chan struct{}), make(chan struct{})
				var work sync.WaitGroup
				work.Go(func() {
					_, err := s.coalesceThumbnail(ctx, "source", func() (Thumbnail, error) {
						close(entered)
						<-release
						return Thumbnail{}, test.failure
					})
					if !errors.Is(err, test.failure) {
						t.Error("leader lost its failure", err)
					}
				})
				<-entered
				work.Go(func() {
					result, err := s.coalesceThumbnail(t.Context(), "source", func() (Thumbnail, error) {
						if !test.interrupt {
							t.Error("nested render failure was retried")
						}
						return Thumbnail{JPEG: []byte("replacement JPEG")}, nil
					})
					if test.interrupt {
						if err != nil || string(result.JPEG) != "replacement JPEG" {
							t.Error("replacement inherited an interrupted request", result, err)
						}
					} else if !errors.Is(err, test.failure) {
						t.Error("live leader failure was hidden", err)
					}
				})
				synctest.Wait()
				if test.interrupt {
					if errors.Is(test.failure, context.DeadlineExceeded) {
						time.Sleep(time.Second)
					} else {
						cancel()
					}
					synctest.Wait()
				}
				close(release)
				work.Wait()
			})
		})
	}
}
