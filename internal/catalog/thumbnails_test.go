package catalog

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestThumbnailCacheParallelWritesAndHitsRespectCatalogBackpressure(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	var work sync.WaitGroup
	for index := range 128 {
		work.Go(func() {
			if err := s.CacheThumbnail(ctx, fmt.Sprintf("%064x", index+1), []byte("controlled JPEG"), `{}`); err != nil {
				t.Errorf("parallel publication failed: %v", err)
			}
		})
	}
	work.Wait()
	key := fmt.Sprintf("%064x", 129)
	if err := s.CacheThumbnail(ctx, key, []byte("cached JPEG"), `{}`); err != nil {
		t.Fatal(err)
	}
	for range 128 {
		work.Go(func() {
			data, _, err := s.CachedThumbnail(ctx, key)
			if err != nil || string(data) != "cached JPEG" {
				t.Errorf("parallel cache hit failed: %q %v", data, err)
			}
		})
	}
	work.Wait()
	var retained int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM thumbnail_cache").Scan(&retained); err != nil || retained != 64 {
		t.Fatal("parallel rendering changed cache byte/count bounds", retained, err)
	}
	for range cap(s.thumbnailWrites) {
		s.thumbnailWrites <- struct{}{}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err := s.CacheThumbnail(canceled, key, []byte("canceled JPEG"), `{}`)
	for range cap(s.thumbnailWrites) {
		<-s.thumbnailWrites
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal("cache backpressure ignored cancellation", err)
	}
	if err := s.CacheThumbnail(ctx, key, []byte("recovered JPEG"), `{}`); err != nil {
		t.Fatal("cancellation leaked cache admission", err)
	}
}
