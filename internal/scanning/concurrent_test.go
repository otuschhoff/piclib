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
)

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
