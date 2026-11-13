package catalog

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestSnapshotWriterBarrierAndHighWater(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	if err := store.ReconcileCounters(ctx, HighWater{Photos: 12345, Versions: 23456, Representations: 34567, FileInstances: 45678}); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	done := make(chan error, 1)
	go func() {
		done <- store.Snapshot(ctx, filepath.Join(t.TempDir(), "copy.sqlite"), func(inventory SnapshotInventory) error {
			if inventory.HighWater.Photos != 12345 || inventory.HighWater.FileInstances != 45678 {
				return ErrInvariant
			}
			close(entered)
			<-release
			return nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot did not reach companion barrier")
	}
	bounded, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	if _, err := store.CreatePhoto(bounded, "must wait"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("writer escaped snapshot barrier: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreatePhoto(ctx, "after"); err != nil {
		t.Fatal(err)
	}
}
