package scanning

import (
	"context"
	"sync"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func (s *Service) processInventory(ctx context.Context, root source.Root, run catalog.Scan, workers int, walk func(context.Context, func(source.Entry) error) error) ([]source.Collection, error) {
	workCtx, cancel := context.WithCancel(ctx)
	if run.ClassificationOnly {
		workers = 0
	}
	tasks, results, stop := s.processors(workCtx, root, run, workers)
	entries := make(chan source.Entry)
	walked := make(chan error, 1)
	var finished <-chan error = walked
	var walking sync.WaitGroup
	defer func() { cancel(); walking.Wait(); stop() }()
	walking.Go(func() {
		walked <- walk(workCtx, func(entry source.Entry) error {
			select {
			case <-workCtx.Done():
				return workCtx.Err()
			case entries <- entry:
				return nil
			}
		})
	})
	var boundaries []source.Collection
	var pending *catalog.Discovery
	var prepared bool
	var inFlight int
	var delay time.Duration
	for finished != nil || pending != nil || inFlight > 0 {
		var incoming <-chan source.Entry
		if finished != nil && pending == nil {
			incoming = entries
		}
		var dispatch chan<- catalog.Discovery
		var next catalog.Discovery
		if pending != nil && inFlight < workers {
			if !prepared {
				attempt, err := s.Store.AttemptDiscovery(ctx, *pending)
				if err != nil {
					return nil, err
				}
				pending, prepared = &attempt, true
			}
			dispatch, next = tasks, *pending
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err := <-finished:
			if err != nil {
				return nil, err
			}
			finished = nil
			if !run.ClassificationOnly {
				if err := s.Store.ScanStage(ctx, run.JobID, "processing", "", false); err != nil {
					return nil, err
				}
				s.changed()
			}
		case entry := <-incoming:
			if entry.Collection != nil {
				boundaries = append(boundaries, *entry.Collection)
				if err := s.Store.ObserveCollection(ctx, run, *entry.Collection); err != nil {
					return nil, err
				}
			} else if !run.ClassificationOnly && entry.Kind != "metadata" {
				discovery, err := s.Store.Discover(ctx, run, entry)
				if err != nil {
					return nil, err
				}
				if discovery.State == "pending" {
					pending = &discovery
				}
				s.changed()
			}
		case dispatch <- next:
			pending = nil
			prepared = false
			inFlight++
		case result := <-results:
			inFlight--
			backoff, err := s.checkpointEntry(ctx, result)
			if err != nil {
				return nil, err
			}
			delay = max(delay, backoff)
		}
	}
	if err := waitRetry(ctx, delay); err != nil {
		return nil, err
	}
	return boundaries, nil
}
