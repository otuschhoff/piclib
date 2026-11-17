package imaging

import (
	"context"
	"sync/atomic"
	"testing"
)

func TestForegroundResourcesNotifyBackgroundAvailability(t *testing.T) {
	tools, err := New()
	if err != nil {
		t.Fatal(err)
	}
	var released atomic.Int64
	tools.ResourceReleased = func() { released.Add(1) }
	for _, metadata := range []bool{false, true} {
		for _, background := range []bool{false, true} {
			ctx := context.Background()
			if background {
				ctx = WithBackgroundRendering(ctx)
			}
			before := released.Load()
			_, release, err := tools.acquireSlot(ctx, metadata)
			if err != nil {
				t.Fatal(err)
			}
			release()
			want := before
			if !background {
				want++
			}
			if got := released.Load(); got != want {
				t.Fatalf("slot metadata=%v background=%v: %d notifications, want %d", metadata, background, got, want)
			}
			before = released.Load()
			freePixels, err := tools.acquirePixels(ctx, 48, 32)
			if err != nil {
				t.Fatal(err)
			}
			freePixels()
			want = before
			if !background {
				want++
			}
			if got := released.Load(); got != want {
				t.Fatalf("pixels background=%v: %d notifications, want %d", background, got, want)
			}
		}
	}
}

func TestFailedBackgroundAdmissionDoesNotWakeItself(t *testing.T) {
	tools, err := New()
	if err != nil {
		t.Fatal(err)
	}
	var released atomic.Int64
	tools.ResourceReleased = func() { released.Add(1) }
	if err := tools.pixels.Acquire(t.Context(), RenderMemoryBytes); err != nil {
		t.Fatal(err)
	}
	defer tools.pixels.Release(RenderMemoryBytes)
	ctx := WithBackgroundRendering(t.Context())
	if _, err := tools.acquirePixels(ctx, 48, 32); err == nil {
		t.Fatal("saturated pixel budget admitted background work")
	}
	if released.Load() != 0 {
		t.Fatal("failed speculative admission woke the background worker")
	}
}
