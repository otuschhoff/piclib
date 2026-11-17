package scanning

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"piclib/internal/imaging"
)

func TestThumbnailWarmerUsesSpareCapacityYieldsAndCoalesces(t *testing.T) {
	for _, workers := range []int{2, 128} {
		t.Run(fmt.Sprint(workers), func(t *testing.T) {
			testThumbnailWarmerCapacity(t, workers)
		})
	}
}

func testThumbnailWarmerCapacity(t *testing.T, workers int) {
	t.Helper()
	s, store, _, root, directory := setup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	count := workers + 3
	for i := range count {
		photo(t, filepath.Join(directory, fmt.Sprintf("%d.jpg", i)))
	}
	job, err := s.Start(ctx, root.ID, "warm-existing", false)
	if err != nil {
		t.Fatal(err)
	}
	for {
		run, err := store.Scan(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if run.State == "completed" {
			if run.Cataloged != int64(count) {
				t.Fatal(run)
			}
			break
		}
		if run.State == "failed" || run.State == "completed_with_errors" {
			t.Fatal(run)
		}
		select {
		case <-ctx.Done():
			t.Fatal("fixture scan did not finish", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := store.SetThumbnailSettings(ctx, 1, 64, workers); err != nil {
		t.Fatal(err)
	}
	entered := make(chan string, count)
	permits := make(chan struct{}, count)
	var calls, active, peak atomic.Int32
	s.Render = func(ctx context.Context, file *os.File) ([]byte, string, error) {
		calls.Add(1)
		now := active.Add(1)
		defer active.Add(-1)
		for previous := peak.Load(); now > previous; previous = peak.Load() {
			if peak.CompareAndSwap(previous, now) {
				break
			}
		}
		entered <- filepath.Base(file.Name())
		select {
		case <-permits:
			return []byte("background JPEG"), `{}`, nil
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}
	releaseInitial := s.BeginForeground()
	defer releaseInitial()
	if err := s.StartThumbnailWarming(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case name := <-entered:
		t.Fatal("foreground activity did not suppress initial warming", name)
	case <-time.After(100 * time.Millisecond):
	}
	releaseInitial()
	var first string
	for i := range workers {
		select {
		case name := <-entered:
			if i == 0 {
				first = name
			}
			if len(s.thumbnails) != 0 {
				t.Fatal("background warming consumed foreground request admission")
			}
		case <-ctx.Done():
			t.Fatal("configured background capacity was not used", ctx.Err())
		}
	}
	releaseForeground := s.BeginForeground()
	defer releaseForeground()
	file, err := store.ObservedPath(ctx, root.ID, first)
	if err != nil {
		t.Fatal(err)
	}
	visible := make(chan error, 1)
	go func() {
		result, err := s.Thumbnail(ctx, file.ID, SourceRevision(file))
		if err == nil && string(result.JPEG) != "background JPEG" {
			err = errors.New("visible request did not share the background result")
		}
		visible <- err
	}()
	for range workers {
		permits <- struct{}{}
	}
	select {
	case err := <-visible:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case name := <-entered:
		t.Fatal("background work launched while foreground was active", name)
	case <-time.After(100 * time.Millisecond):
	}
	if peak.Load() != int32(workers) || calls.Load() != int32(workers) {
		t.Fatal("background limit or coalescing failed", peak.Load(), calls.Load())
	}
	releaseForeground()
	for range 3 {
		permits <- struct{}{}
	}
	for range 3 {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("warming did not resume after demand subsided", ctx.Err())
		}
	}
	for {
		missing, _, err := store.ThumbnailCandidates(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(missing) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("not all existing photos were cached", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if calls.Load() != int32(count) || peak.Load() > int32(workers) {
		t.Fatal("duplicate generation or limit exceeded", calls.Load(), peak.Load())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartThumbnailWarming(ctx); err == nil {
		t.Fatal("closed service restarted background work")
	}
}

func TestThumbnailWarmerCloseCancelsAndJoinsRender(t *testing.T) {
	s, _, _, root, directory := setup(t)
	photo(t, filepath.Join(directory, "cancel.jpg"))
	complete(t, s, root.ID, "warm-close")
	entered, exited := make(chan struct{}), make(chan struct{})
	s.Render = func(ctx context.Context, _ *os.File) ([]byte, string, error) {
		close(entered)
		defer close(exited)
		<-ctx.Done()
		return nil, "", ctx.Err()
	}
	if err := s.StartThumbnailWarming(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("background render never started")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	default:
		t.Fatal("Close returned before renderer exited")
	}
}

func TestBackgroundThumbnailDefersWithoutBlockingVisibleRequest(t *testing.T) {
	s, store, _, root, directory := setup(t)
	photo(t, filepath.Join(directory, "defer.jpg"))
	complete(t, s, root.ID, "warm-deferral")
	file, err := store.ObservedPath(t.Context(), root.ID, "defer.jpg")
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	s.Render = func(context.Context, *os.File) ([]byte, string, error) {
		calls.Add(1)
		return []byte("visible JPEG"), `{}`, nil
	}
	done := s.BeginForeground()
	defer done()
	if _, err := s.derivative(t.Context(), file.ID, SourceRevision(file), false, true); !errors.Is(err, errThumbnailDeferred) {
		t.Fatal("background work did not defer", err)
	}
	if _, err := s.Thumbnail(t.Context(), file.ID, SourceRevision(file)); err != nil {
		t.Fatal("visible request exposed internal deferral", err)
	}
	if calls.Load() != 1 {
		t.Fatal("deferred work consumed rendering capacity", calls.Load())
	}
}

func TestBackgroundRendererSaturationIsRetriedByForeground(t *testing.T) {
	s, store, _, root, directory := setup(t)
	photo(t, filepath.Join(directory, "busy.jpg"))
	complete(t, s, root.ID, "warm-native-busy")
	file, err := store.ObservedPath(t.Context(), root.ID, "busy.jpg")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	s.Render = func(context.Context, *os.File) ([]byte, string, error) {
		if calls.Add(1) == 1 {
			return nil, "", imaging.ErrBackgroundBusy
		}
		return []byte("visible JPEG"), `{}`, nil
	}
	if _, err := s.derivative(t.Context(), file.ID, SourceRevision(file), false, true); !errors.Is(err, errThumbnailDeferred) {
		t.Fatal("renderer saturation was not deferred", err)
	}
	if _, err := s.Thumbnail(t.Context(), file.ID, SourceRevision(file)); err != nil {
		t.Fatal("foreground request exposed background saturation", err)
	}
	if calls.Load() != 2 {
		t.Fatal("foreground request did not retry the deferred render", calls.Load())
	}
}
