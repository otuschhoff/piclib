package runtimehost

import (
	"bufio"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type eventFrame struct {
	state     State
	catalog   int64
	jobs      int64
	heartbeat bool
	err       error
}

func hostEventFrames(t *testing.T, client *testClient) <-chan eventFrame {
	t.Helper()
	client.client.Timeout = 25 * time.Second
	response := client.call("GET", "/api/v1/events", "", 200)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop); response.Body.Close() })
	frames := make(chan eventFrame, 16)
	go func() {
		reader := bufio.NewReader(response.Body)
		for {
			var frame eventFrame
			for {
				line, err := reader.ReadString('\n')
				if err != nil {
					frame.err = err
					break
				}
				if line == "\n" {
					break
				}
				if strings.HasPrefix(line, ": heartbeat") {
					frame.heartbeat = true
				}
				if data, ok := strings.CutPrefix(line, "data: "); ok {
					var snapshot struct {
						State
						CatalogRevision int64 `json:"catalogRevision"`
						JobRevision     int64 `json:"jobRevision"`
					}
					frame.err = json.Unmarshal([]byte(data), &snapshot)
					frame.state, frame.catalog, frame.jobs = snapshot.State, snapshot.CatalogRevision, snapshot.JobRevision
				}
			}
			select {
			case frames <- frame:
			case <-stop:
				return
			}
			if frame.err != nil {
				return
			}
		}
	}()
	return frames
}

func nextHostFrame(t *testing.T, frames <-chan eventFrame, accept func(eventFrame) bool) eventFrame {
	t.Helper()
	timeout := time.NewTimer(18 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case frame := <-frames:
			if frame.err != nil {
				t.Fatal(frame.err)
			}
			if accept(frame) {
				return frame
			}
		case <-timeout.C:
			t.Fatal("event transition was not delivered")
		}
	}
}

func TestEventHeartbeatAndRuntimeStateDoNotInvalidateCatalog(t *testing.T) {
	h, address := testHost(t)
	client := desktopClient(t, address)
	frames := hostEventFrames(t, client)
	initial := nextHostFrame(t, frames, func(frame eventFrame) bool { return !frame.heartbeat })
	h.mu.Lock()
	h.checks++
	h.changedLocked()
	h.mu.Unlock()
	runtime := nextHostFrame(t, frames, func(frame eventFrame) bool { return frame.state.Checks == 1 })
	if runtime.catalog != initial.catalog {
		t.Fatal("runtime-only event invalidated the catalog")
	}
	h.InvalidateJobs()
	jobOnly := nextHostFrame(t, frames, func(frame eventFrame) bool { return frame.jobs > initial.jobs })
	if jobOnly.jobs != initial.jobs+1 || jobOnly.catalog != initial.catalog {
		t.Fatalf("job-only invalidation should advance jobRevision without touching catalogRevision: got jobs=%d catalog=%d want jobs=%d catalog=%d", jobOnly.jobs, jobOnly.catalog, initial.jobs+1, initial.catalog)
	}
	h.Invalidate()
	changed := nextHostFrame(t, frames, func(frame eventFrame) bool { return frame.catalog > initial.catalog })
	if changed.catalog != initial.catalog+1 {
		t.Fatal("catalog transition did not advance its invalidation revision exactly once")
	}
	nextHostFrame(t, frames, func(frame eventFrame) bool { return frame.heartbeat })
}

func TestCatalogCommitsInvalidateHostAndWatcherStops(t *testing.T) {
	h, store, client := productionHost(t)
	frames := hostEventFrames(t, client)
	initial := nextHostFrame(t, frames, func(frame eventFrame) bool { return !frame.heartbeat })
	if _, err := store.CreatePhoto(context.Background(), "Committed event fixture"); err != nil {
		t.Fatal(err)
	}
	nextHostFrame(t, frames, func(frame eventFrame) bool { return frame.catalog > initial.catalog })
	h.mu.Lock()
	done := h.catalogDone
	h.mu.Unlock()
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("host Close returned before stopping its catalog subscription")
	}
}
