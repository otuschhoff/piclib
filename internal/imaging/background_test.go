package imaging

import (
	"context"
	"errors"
	"testing"
)

func TestBackgroundRenderingDoesNotQueueForResources(t *testing.T) {
	tools := descriptorTools(t)
	ctx := WithBackgroundRendering(t.Context())
	if !backgroundRendering(ctx) || backgroundRendering(context.Background()) {
		t.Fatal("render priority escaped its context")
	}
	t.Run("render slots", func(t *testing.T) {
		for range cap(tools.slot) {
			tools.slot <- struct{}{}
		}
		_, release, err := tools.acquire(ctx)
		if release != nil || !errors.Is(err, ErrBackgroundBusy) {
			t.Fatal("background render queued behind full slots", err)
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, _, err := tools.acquire(canceled); !errors.Is(err, context.Canceled) {
			t.Fatal("background admission ignored cancellation", err)
		}
		for range cap(tools.slot) {
			<-tools.slot
		}
		_, release, err = tools.acquire(ctx)
		if err != nil {
			t.Fatal("render slot did not recover", err)
		}
		release()
	})
	t.Run("pixel memory", func(t *testing.T) {
		if err := tools.pixels.Acquire(t.Context(), RenderMemoryBytes); err != nil {
			t.Fatal(err)
		}
		release, err := tools.acquirePixels(ctx, 48, 32)
		if release != nil || !errors.Is(err, ErrBackgroundBusy) {
			t.Fatal("background render queued behind pixel reservations", err)
		}
		tools.pixels.Release(RenderMemoryBytes)
		release, err = tools.acquirePixels(ctx, 48, 32)
		if err != nil {
			t.Fatal("pixel reservation did not recover", err)
		}
		release()
	})
	t.Run("RAW slot", func(t *testing.T) {
		file := descriptorSource(t, encodedRaster(t, "JPEG"))
		tools.rawSlot <- struct{}{}
		result, err := tools.rawOperation(ctx, file, "thumb")
		if result != nil || !errors.Is(err, ErrBackgroundBusy) {
			t.Fatal("background render queued behind RAW work", err)
		}
		<-tools.rawSlot
		if _, err := tools.rawOperation(ctx, file, "thumb"); err == nil || errors.Is(err, ErrBackgroundBusy) {
			t.Fatal("RAW slot did not recover after deferral", err)
		}
		if len(tools.rawSlot) != 0 {
			t.Fatal("unsuccessful RAW decoding leaked its reservation")
		}
	})
}
