package scanning

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/source"
)

func inventoryFixture(t *testing.T, count int) (*Service, catalog.AuthorizedRoot, catalog.Scan, []source.Entry) {
	t.Helper()
	s, store, engine, root, directory := setup(t)
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	entries := make([]source.Entry, count)
	for index := range entries {
		name := fmt.Sprintf("photo-%02d.jpg", index)
		photo(t, filepath.Join(directory, name))
		signature, err := root.Source.Inspect(name)
		if err != nil {
			t.Fatal(err)
		}
		entries[index] = source.Entry{Path: name, Kind: "image", Signature: signature}
	}
	id, err := store.CreateScan(t.Context(), root, "pipelined-inventory-checkpoints", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BeginInventory(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	run, err := store.Scan(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s, root, run, entries
}

func startInventory(t *testing.T, s *Service, root catalog.AuthorizedRoot, run catalog.Scan, workers int, walk func(context.Context, func(source.Entry) error) error) (<-chan error, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan error, 1)
	go func() {
		_, err := s.processInventory(ctx, root.Source, run, workers, walk)
		done <- err
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("inventory did not join its walker and workers")
		}
	})
	return done, cancel
}

func waitInventory(t *testing.T, test func() bool) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !test() {
		select {
		case <-deadline.C:
			t.Fatal("inventory condition did not become true")
		case <-tick.C:
		}
	}
}

func TestInventoryReadsAndCheckpointsBeforeWalkFinishes(t *testing.T) {
	s, root, run, entries := inventoryFixture(t, 3)
	finishWalk := make(chan struct{})
	done, _ := startInventory(t, s, root, run, 2, func(ctx context.Context, visit func(source.Entry) error) error {
		for _, entry := range entries[:2] {
			if err := visit(entry); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-finishWalk:
			return visit(entries[2])
		}
	})
	waitInventory(t, func() bool {
		current, err := s.Store.Scan(t.Context(), run.JobID)
		if err != nil {
			t.Fatal(err)
		}
		return current.Ready == 2
	})
	current, err := s.Store.Scan(t.Context(), run.JobID)
	if err != nil || current.State != "inventory" || current.InventoryComplete || current.Discovered != 2 || current.Cataloged != 0 {
		t.Fatal("reads did not overlap an incomplete inventory", current, err)
	}
	for _, entry := range entries[:2] {
		if _, err := s.Store.ObservedPath(t.Context(), root.ID, entry.Path); !errors.Is(err, catalog.ErrNotFound) {
			t.Fatal("staged read published a file identity", err)
		}
	}
	close(finishWalk)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	current, err = s.Store.Scan(t.Context(), run.JobID)
	if err != nil || current.Ready != 3 || current.State != "processing" || current.InventoryComplete {
		t.Fatal("walk did not drain reads while retaining reconciliation barrier", current, err)
	}
}

func TestInventoryBackpressureBoundsCrawlAndReaders(t *testing.T) {
	const workers = 3
	s, root, run, entries := inventoryFixture(t, 20)
	extract := s.Extract
	var active, peak, offered atomic.Int64
	release := make(chan struct{})
	s.Extract = func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for previous := peak.Load(); n > previous && !peak.CompareAndSwap(previous, n); previous = peak.Load() {
		}
		select {
		case <-ctx.Done():
			return catalog.Extraction{}, ctx.Err()
		case <-release:
			return extract(ctx, file)
		}
	}
	done, _ := startInventory(t, s, root, run, workers, func(_ context.Context, visit func(source.Entry) error) error {
		for _, entry := range entries {
			offered.Add(1)
			if err := visit(entry); err != nil {
				return err
			}
		}
		return nil
	})
	waitInventory(t, func() bool {
		current, err := s.Store.Scan(t.Context(), run.JobID)
		if err != nil {
			t.Fatal(err)
		}
		return active.Load() == workers && offered.Load() == workers+2 && current.Discovered == workers+1
	})
	current, err := s.Store.Scan(t.Context(), run.JobID)
	if err != nil || current.Discovered != workers+1 || current.Ready != 0 || current.InventoryComplete {
		t.Fatal("crawl outran bounded processing handoffs", current, err)
	}
	pending, err := s.Store.Discoveries(t.Context(), run.JobID, "", "pending")
	if err != nil || len(pending) != workers+1 || pending[workers].Attempts != 0 {
		t.Fatal("queued work consumed a retry before a reader was available", pending, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	current, err = s.Store.Scan(t.Context(), run.JobID)
	if err != nil || current.Ready != int64(len(entries)) || peak.Load() != workers || active.Load() != 0 {
		t.Fatal("bounded readers did not finish and join", current, peak.Load(), active.Load(), err)
	}
}

func TestInventoryWalkFailureCancelsAndJoinsReaders(t *testing.T) {
	s, root, run, entries := inventoryFixture(t, 2)
	var active atomic.Int64
	s.Extract = func(ctx context.Context, _ *os.File) (catalog.Extraction, error) {
		active.Add(1)
		defer active.Add(-1)
		<-ctx.Done()
		return catalog.Extraction{}, ctx.Err()
	}
	failWalk := make(chan struct{})
	want := &source.Failure{Code: "inventory_changed", Retryable: true}
	done, _ := startInventory(t, s, root, run, 2, func(ctx context.Context, visit func(source.Entry) error) error {
		for _, entry := range entries {
			if err := visit(entry); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-failWalk:
			return want
		}
	})
	waitInventory(t, func() bool { return active.Load() == 2 })
	close(failWalk)
	if err := <-done; !errors.Is(err, want) {
		t.Fatal("walk failure was lost", err)
	}
	current, err := s.Store.Scan(t.Context(), run.JobID)
	if err != nil || current.InventoryComplete || current.Cataloged != 0 || active.Load() != 0 {
		t.Fatal("failed walk left live readers or authoritative results", current, active.Load(), err)
	}
}

func TestInventoryCoordinatorFailureCancelsWalkerAndReaders(t *testing.T) {
	s, root, run, entries := inventoryFixture(t, 1)
	var active atomic.Int64
	entered, walkExited := make(chan struct{}), make(chan struct{})
	s.Extract = func(ctx context.Context, _ *os.File) (catalog.Extraction, error) {
		active.Add(1)
		defer active.Add(-1)
		close(entered)
		<-ctx.Done()
		return catalog.Extraction{}, ctx.Err()
	}
	done, _ := startInventory(t, s, root, run, 2, func(ctx context.Context, visit func(source.Entry) error) error {
		defer close(walkExited)
		if err := visit(entries[0]); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-entered:
		}
		invalid := entries[0]
		invalid.Path = "../outside.jpg"
		if err := visit(invalid); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	})
	if err := <-done; err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("coordinator failure was lost", err)
	}
	select {
	case <-walkExited:
	default:
		t.Fatal("coordinator failure did not join the walker")
	}
	if active.Load() != 0 {
		t.Fatal("coordinator failure did not join the reader")
	}
}

func TestInventoryCancellationUnblocksBackpressuredWalker(t *testing.T) {
	s, root, run, entries := inventoryFixture(t, 8)
	var active atomic.Int64
	walkExited := make(chan struct{})
	s.Extract = func(ctx context.Context, _ *os.File) (catalog.Extraction, error) {
		active.Add(1)
		defer active.Add(-1)
		<-ctx.Done()
		return catalog.Extraction{}, ctx.Err()
	}
	done, cancel := startInventory(t, s, root, run, 1, func(_ context.Context, visit func(source.Entry) error) error {
		defer close(walkExited)
		for _, entry := range entries {
			if err := visit(entry); err != nil {
				return err
			}
		}
		return nil
	})
	waitInventory(t, func() bool {
		current, err := s.Store.Scan(t.Context(), run.JobID)
		if err != nil {
			t.Fatal(err)
		}
		return current.Discovered == 2 && active.Load() == 1
	})
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
	select {
	case <-walkExited:
	default:
		t.Fatal("backpressured walker outlived inventory")
	}
	if active.Load() != 0 {
		t.Fatal("reader outlived cancelled inventory")
	}
}

func TestInventoryLatePathCollisionRetainsFailures(t *testing.T) {
	s, root, run, entries := inventoryFixture(t, 1)
	if root.Source.CaseSensitive {
		t.Skip("case-folding collision requires a case-insensitive source")
	}
	collision := entries[0]
	collision.Path = strings.ToUpper(collision.Path)
	entered, release := make(chan struct{}), make(chan struct{})
	s.Extract = func(ctx context.Context, _ *os.File) (catalog.Extraction, error) {
		close(entered)
		select {
		case <-ctx.Done():
			return catalog.Extraction{}, ctx.Err()
		case <-release:
			return catalog.Extraction{Format: "jpeg", Width: 12, Height: 8}, nil
		}
	}
	done, _ := startInventory(t, s, root, run, 1, func(ctx context.Context, visit func(source.Entry) error) error {
		if err := visit(entries[0]); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-entered:
			return visit(collision)
		}
	})
	waitInventory(t, func() bool {
		current, err := s.Store.Scan(t.Context(), run.JobID)
		if err != nil {
			t.Fatal(err)
		}
		return current.Failed == 2
	})
	close(release)
	if err := <-done; err != nil {
		t.Fatal("late collision failed the entire pipeline", err)
	}
	found, err := s.Store.Discoveries(t.Context(), run.JobID, "", "")
	if err != nil || len(found) != 2 {
		t.Fatal(found, err)
	}
	for _, entry := range found {
		if entry.State != "failed" || entry.Error != "path_comparison_collision" || entry.SHA256 != "" {
			t.Fatal("reader overwrote collision evidence", entry)
		}
	}
}

func TestInventoryTraversalFailureNeverPublishesOrMarksMissing(t *testing.T) {
	s, store, _, root, directory := setup(t)
	photo(t, filepath.Join(directory, "original.jpg"))
	initial := complete(t, s, root.ID, "pipeline-original-inventory")
	if initial.State != "completed" || initial.Cataloged != 1 {
		t.Fatal(initial)
	}
	original, err := store.ObservedPath(t.Context(), root.ID, "original.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(directory, "original.jpg")); err != nil {
		t.Fatal(err)
	}
	photo(t, filepath.Join(directory, "new.jpg"))
	deep := directory
	for range 129 {
		deep = filepath.Join(deep, "d")
		if err := os.Mkdir(deep, 0700); err != nil {
			t.Fatal(err)
		}
	}
	job, err := s.Start(t.Context(), root.ID, "pipeline-incomplete-inventory", false)
	if err != nil {
		t.Fatal(err)
	}
	failed := waitScanJob(t, s, job.ID)
	if failed.State != "failed" || failed.Error != "inventory_depth_limit" || failed.InventoryComplete || failed.Cataloged != 0 {
		t.Fatal("incomplete crawl reached authoritative reconciliation", failed)
	}
	retained, err := store.ObservedPath(t.Context(), root.ID, "original.jpg")
	if err != nil || retained.ID != original.ID || retained.Status != "present" {
		t.Fatal("incomplete inventory changed missing-file state", retained, err)
	}
	if _, err := store.ObservedPath(t.Context(), root.ID, "new.jpg"); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatal("incomplete inventory published a new photo", err)
	}
}

func TestInventoryInterruptedDuringCrawlReusesReadyCheckpoints(t *testing.T) {
	s, root, run, entries := inventoryFixture(t, 3)
	done, cancel := startInventory(t, s, root, run, 2, func(ctx context.Context, visit func(source.Entry) error) error {
		for _, entry := range entries[:2] {
			if err := visit(entry); err != nil {
				return err
			}
		}

		<-ctx.Done()
		return ctx.Err()
	})
	waitInventory(t, func() bool {
		current, err := s.Store.Scan(t.Context(), run.JobID)
		if err != nil {
			t.Fatal(err)
		}
		return current.Ready == 2 && current.State == "inventory"
	})
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var calls atomic.Int64
	next := New(s.Store, func(ctx context.Context, file *os.File) (catalog.Extraction, error) {
		calls.Add(1)
		return s.Extract(ctx, file)
	})
	engine, err := jobs.New(t.Context(), s.Store, filepath.Join(filepath.Dir(root.Source.Path), "state"), nil, next.Handler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	})
	next.Bind(engine)
	finished := waitScanJob(t, next, run.JobID)
	if finished.State != "completed" || finished.Cataloged != 3 || !finished.InventoryComplete || calls.Load() != 1 {
		t.Fatal("resumed crawl reread ready checkpoints or lost publication", finished, calls.Load())
	}
}
