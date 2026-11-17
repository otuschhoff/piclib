package imaging

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func waitGateQueue(t *testing.T, gate *PriorityGate, visible, background int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		gate.mu.Lock()
		ready := gate.visible.Len() == visible && gate.background.Len() == background
		gate.mu.Unlock()
		if ready {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("gate queue did not reach expected size")
		}
		runtime.Gosched()
	}
}

func TestPriorityGateTryAcquire(t *testing.T) {
	var gate PriorityGate
	release, ok := gate.TryAcquire()
	if !ok {
		t.Fatal("idle gate refused background work")
	}
	if _, ok := gate.TryAcquire(); ok {
		t.Fatal("background work exceeded the limit")
	}
	release()
	release()
	if err := gate.SetLimit(2); err != nil {
		t.Fatal(err)
	}
	first, ok := gate.TryAcquire()
	if !ok {
		t.Fatal("live increase lost spare capacity")
	}
	second, ok := gate.TryAcquire()
	if !ok {
		t.Fatal("live increase did not admit second worker")
	}
	if err := gate.SetLimit(1); err != nil {
		t.Fatal(err)
	}
	first()
	if _, ok := gate.TryAcquire(); ok {
		t.Fatal("live decrease admitted work before draining")
	}
	second()
	last, ok := gate.TryAcquire()
	if !ok {
		t.Fatal("gate did not recover")
	}
	last()
}

func TestPriorityGateVisiblePrecedesBackground(t *testing.T) {
	var gate PriorityGate
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release, err := gate.Acquire(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan string, 3)
	start := func(name string, visible bool) {
		go func() {
			done, err := gate.Acquire(ctx, visible)
			if err != nil {
				results <- "error: " + err.Error()
				return
			}
			results <- name
			done()
			done()
		}()
	}
	start("background", false)
	waitGateQueue(t, &gate, 0, 1)
	start("visible1", true)
	waitGateQueue(t, &gate, 1, 1)
	start("visible2", true)
	waitGateQueue(t, &gate, 2, 1)
	release()
	release()
	for _, want := range []string{"visible1", "visible2", "background"} {
		select {
		case got := <-results:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestPriorityGateCancellation(t *testing.T) {
	for _, visible := range []bool{false, true} {
		var gate PriorityGate
		release, err := gate.Acquire(context.Background(), false)
		if err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		go func() {
			done, err := gate.Acquire(ctx, visible)
			if done != nil {
				done()
			}
			result <- err
		}()
		v, b := 0, 1
		if visible {
			v, b = 1, 0
		}
		waitGateQueue(t, &gate, v, b)
		cancel()
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("canceled waiter did not return")
		}
		waitGateQueue(t, &gate, 0, 0)
		release()
		if done, err := gate.Acquire(ctx, visible); done != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-canceled acquire: %v", err)
		}
		ctx, stop := context.WithTimeout(context.Background(), time.Second)
		done, err := gate.Acquire(ctx, visible)
		stop()
		if err != nil {
			t.Fatalf("slot leaked: %v", err)
		}
		done()
	}
}

func TestPriorityGateResizesAndDrainsWithoutCancelingActiveWork(t *testing.T) {
	var gate PriorityGate
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, limit := range []int{0, -1, 129} {
		if err := gate.SetLimit(limit); err == nil {
			t.Fatal("invalid limit accepted", limit)
		}
	}
	if err := gate.SetLimit(16); err != nil {
		t.Fatal(err)
	}
	var releases []func()
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	for range 16 {
		release, err := gate.Acquire(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	entered := make(chan func(), 1)
	go func() {
		release, err := gate.Acquire(ctx, true)
		if err == nil {
			entered <- release
		}
	}()
	waitGateQueue(t, &gate, 1, 0)
	if err := gate.SetLimit(128); err != nil {
		t.Fatal(err)
	}
	select {
	case release := <-entered:
		releases = append(releases, release)
	case <-ctx.Done():
		t.Fatal("raising limit did not wake queued work", ctx.Err())
	}
	for range 111 {
		release, err := gate.Acquire(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	if err := gate.SetLimit(1); err != nil {
		t.Fatal(err)
	}
	go func() {
		release, err := gate.Acquire(ctx, true)
		if err == nil {
			entered <- release
		}
	}()
	waitGateQueue(t, &gate, 1, 0)
	for _, release := range releases[:127] {
		release()
	}
	select {
	case release := <-entered:
		release()
		t.Fatal("reduction admitted new work before active workers drained")
	default:
	}
	releases[127]()
	select {
	case release := <-entered:
		release()
	case <-ctx.Done():
		t.Fatal("drained queue did not recover", ctx.Err())
	}
}
