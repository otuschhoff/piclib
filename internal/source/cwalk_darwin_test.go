package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/cwalk"
)

type gatedInventoryFS struct {
	*inventoryFS
	entered      chan struct{}
	release      <-chan struct{}
	active, peak atomic.Int64
}

func (f *gatedInventoryFS) ReadDirPlus(name string) ([]cwalk.DirEntryInfo, error) {
	if name != "." {
		active := f.active.Add(1)
		defer f.active.Add(-1)
		for peak := f.peak.Load(); active > peak && !f.peak.CompareAndSwap(peak, active); peak = f.peak.Load() {
		}
		f.entered <- struct{}{}
		select {
		case <-f.release:
		case <-f.ctx.Done():
			return nil, f.ctx.Err()
		}
	}
	return f.inventoryFS.ReadDirPlus(name)
}

func TestCwalkInventoryUsesBoundedConcurrentDirectoryReaders(t *testing.T) {
	root, _, _ := fixture(t)
	for index := range 12 {
		directory := filepath.Join(root.Path, fmt.Sprintf("branch-%02d", index))
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "photo.jpg"), []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	workCtx, stopWork := context.WithCancelCause(ctx)
	defer stopWork(nil)
	visited := map[string]Entry{}
	adapter := &inventoryFS{ctx: workCtx, cancel: stopWork, root: root, mode: "plain", directories: map[string]os.FileInfo{}, visit: func(entry Entry) error {
		visited[entry.Path] = entry
		return nil
	}}
	release := make(chan struct{})
	gated := &gatedInventoryFS{inventoryFS: adapter, entered: make(chan struct{}, 12), release: release}
	walker := cwalk.NewWalkerWithFS(".", 3, cwalk.Callbacks{}, gated)
	defer walker.Stop()
	stop := context.AfterFunc(ctx, walker.Stop)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- walker.Run() }()
	for range 3 {
		select {
		case <-gated.entered:
		case <-ctx.Done():
			t.Fatal("cwalk did not read directory branches concurrently", ctx.Err())
		}
	}
	if gated.active.Load() != 3 {
		t.Fatal("unexpected active readers", gated.active.Load())
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if gated.peak.Load() != 3 || gated.active.Load() != 0 {
		t.Fatal("directory worker bound or shutdown failed", gated.peak.Load(), gated.active.Load())
	}
	if err := adapter.verifyDirectories(3); err != nil {
		t.Fatal(err)
	}
	for index := range 12 {
		name := fmt.Sprintf("branch-%02d/photo.jpg", index)
		if visited[name].Kind != "image" {
			t.Fatal("concurrent branch omitted", name, visited[name])
		}
	}
}

func TestCwalkInventoryCancellationCallbackFailureAndDirectoryChanges(t *testing.T) {
	for _, mode := range []string{"cancelled", "callback-error", "directory-changed", "bad-workers"} {
		t.Run(mode, func(t *testing.T) {
			root, _, _ := fixture(t)
			if err := os.WriteFile(filepath.Join(root.Path, "image.jpg"), []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := errors.New("visitor failed")
			workers := 4
			if mode == "bad-workers" {
				workers = MaxScanWorkers + 1
			}
			seen := 0
			err := root.Walk(ctx, func(entry Entry) error {
				seen++
				switch mode {
				case "cancelled":
					cancel()
				case "callback-error":
					return want
				case "directory-changed":
					if seen == 1 {
						return os.WriteFile(filepath.Join(root.Path, "new-file.txt"), []byte("changed"), 0600)
					}
				case "bad-workers":
					t.Error("invalid worker count invoked visitor")
				}
				return nil
			}, workers)
			switch mode {
			case "cancelled":
				if !errors.Is(err, context.Canceled) {
					t.Fatal("cancellation lost", err)
				}
			case "callback-error":
				if !errors.Is(err, want) {
					t.Fatal("visitor failure lost", err)
				}
			case "directory-changed":
				if err == nil || Classify(err).Code != "inventory_changed" {
					t.Fatal("directory mutation accepted", err)
				}
			case "bad-workers":
				if err == nil || Classify(err).Code != "invalid_worker_limit" {
					t.Fatal("invalid limit accepted", err)
				}
			}
		})
	}
}

func TestCwalkQueuedDirectoryCannotBeReplacedBySymlink(t *testing.T) {
	root, _, _ := fixture(t)
	nested := filepath.Join(root.Path, "nested")
	outside := t.TempDir()
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "private.jpg"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	adapter := &inventoryFS{ctx: ctx, cancel: cancel, root: root, mode: "plain", directories: map[string]os.FileInfo{}, visit: func(entry Entry) error {
		if entry.Path != "one.jpg" {
			t.Errorf("unexpected outside visit: %+v", entry)
		}
		return nil
	}}
	entries, err := adapter.ReadDirPlus(".")
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if err := os.Rename(nested, nested+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, nested); err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.ReadDirPlus("nested"); err == nil {
		t.Fatal("queued directory followed substituted symlink")
	}
}

func TestWalkTakeoutMissingPrefixReturnsNotExist(t *testing.T) {
	root, _, _ := fixture(t)
	err := root.WalkTakeout(t.Context(), "deleted/takeout", func(Entry) error {
		t.Fatal("unexpected entry visited for missing prefix")
		return nil
	})
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist for missing prefix, got: %v", err)
	}
}
