package scanning

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"piclib/internal/catalog"
	"piclib/internal/source"
)

func parallel(ctx context.Context, count, workers int, work func(context.Context, int) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var next atomic.Int64
	var group sync.WaitGroup
	for range min(workers, count) {
		group.Go(func() {
			for ctx.Err() == nil {
				index := int(next.Add(1) - 1)
				if index >= count {
					return
				}
				if err := work(ctx, index); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	group.Wait()
	return context.Cause(ctx)
}

type processed struct {
	hash  string
	data  catalog.Extraction
	code  string
	retry bool
}

type processedEntry struct {
	entry catalog.Discovery
	out   processed
	err   error
}

func (s *Service) extractEntry(ctx context.Context, root source.Root, run catalog.Scan, entry catalog.Discovery) (out processed, err error) {
	ctx, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	old, lookup := s.Store.ObservedPath(ctx, run.RootID, entry.Path)
	if lookup != nil && !errors.Is(lookup, catalog.ErrNotFound) {
		return out, lookup
	}
	if lookup == nil && !run.ForceHash && old.Pipeline == catalog.ScanPipeline && len(old.Extraction.Metadata) > 0 && string(old.Extraction.Metadata) != "null" && source.Matches(entry.Signature, old.Signature) {
		out.hash, out.data = old.SHA256, old.Extraction
		return out, nil
	}
	verified, lookup := s.Verifier.Verify(ctx, root, entry.Path, entry.Signature, nil)
	if lookup == nil {
		out.hash = verified.SHA256
		if entry.Kind == "image" {
			lookup = s.Verifier.WithFile(ctx, root, entry.Path, entry.Signature, func(file *os.File) error {
				var err error
				out.data, err = s.Extract(ctx, file)
				return err
			})
		}
	}
	if lookup != nil {
		failure := source.Classify(lookup)
		out.code, out.retry = failure.Code, failure.Retryable && entry.Attempts < 3
	}
	return out, nil
}

func (s *Service) processEntries(ctx context.Context, root source.Root, run catalog.Scan, entries []catalog.Discovery, workers int) error {
	workCtx, cancel := context.WithCancel(ctx)
	var group sync.WaitGroup
	defer func() { cancel(); group.Wait() }()
	tasks := make(chan catalog.Discovery)
	results := make(chan processedEntry)
	for range min(workers, len(entries)) {
		group.Go(func() {
			for {
				select {
				case <-workCtx.Done():
					return
				case entry := <-tasks:
					out, err := s.extractEntry(workCtx, root, run, entry)
					select {
					case results <- processedEntry{entry, out, err}:
					case <-workCtx.Done():
						return
					}
				}
			}
		})
	}
	// Only the coordinator writes checkpoints. Unbuffered handoffs bound retained
	// payloads to the worker count and let fast files progress past a slow peer.
	var next, inFlight int
	var delay time.Duration
	for next < len(entries) || inFlight > 0 {
		if inFlight < workers && next < len(entries) {
			entry, err := s.Store.AttemptDiscovery(ctx, entries[next])
			if err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case tasks <- entry:
				next++
				inFlight++
			}
			continue
		}
		var result processedEntry
		select {
		case <-ctx.Done():
			return ctx.Err()
		case result = <-results:
			inFlight--
		}
		if result.err != nil {
			return result.err
		}
		entry, out := result.entry, result.out
		if out.retry {
			if err := s.Store.RetryDiscovery(ctx, entry, out.code); err != nil {
				return err
			}
			delay = max(delay, time.Duration(entry.Attempts)*100*time.Millisecond)
		} else if err := s.Store.ProcessDiscovery(ctx, entry, out.hash, out.data, out.code); err != nil {
			return err
		}
		s.changed()
	}
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}
