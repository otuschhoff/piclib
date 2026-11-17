package scanning

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"piclib/internal/catalog"
	"piclib/internal/source"
)

const thumbnailQuietPeriod = 2 * time.Second

// BeginForeground covers meaningful interactive work, not polling or event streams.
func (s *Service) BeginForeground() func() {
	s.warmMu.Lock()
	s.foreground++
	s.warmMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.warmMu.Lock()
			s.foreground--
			s.lastForeground = time.Now()
			s.warmMu.Unlock()
		})
	}
}

func (s *Service) thumbnailIdle() bool {
	s.warmMu.Lock()
	defer s.warmMu.Unlock()
	return s.foreground == 0 && time.Since(s.lastForeground) >= thumbnailQuietPeriod
}

func (s *Service) StartThumbnailWarming(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.warmMu.Lock()
	defer s.warmMu.Unlock()
	if s.warmClosed || s.warmDone != nil || s.Store == nil || s.Render == nil {
		return fmt.Errorf("thumbnail warmer requires an open service and renderer and may only start once")
	}
	ctx, s.warmCancel = context.WithCancel(ctx)
	s.warmDone = make(chan struct{})
	s.lastForeground = time.Now()
	go func() {
		defer close(s.warmDone)
		for {
			if err := s.warmThumbnails(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("background thumbnail pass failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(30 * time.Second):
			}
		}
	}()
	return nil
}

// Close cancels background work and waits before its catalog may be closed.
func (s *Service) Close() error {
	s.warmMu.Lock()
	s.warmClosed = true
	done := s.warmDone
	if s.warmCancel != nil {
		s.warmCancel()
	}
	s.warmMu.Unlock()
	if done != nil {
		<-done
	}
	return nil
}

func (s *Service) waitThumbnailIdle(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.thumbnailIdle() {
			busy, err := s.Store.ThumbnailBackgroundBusy(ctx)
			if err != nil {
				return err
			}
			if !busy {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (s *Service) warmThumbnails(ctx context.Context) error {
	var cursor catalog.ID
	for {
		if err := s.waitThumbnailIdle(ctx); err != nil {
			return err
		}
		files, next, err := s.Store.ThumbnailCandidates(ctx, cursor)
		if err != nil || next == "" {
			return err
		}
		settings, err := s.Store.ThumbnailSettings(ctx)
		if err != nil {
			return err
		}
		work := make(chan catalog.ThumbnailCandidate)
		var workers sync.WaitGroup
		var deferred atomic.Bool
		for range min(settings.GenerateWorkers, len(files)) {
			workers.Go(func() {
				for file := range work {
					_, err := s.derivative(ctx, file.FileID, file.Revision, false, true)
					if errors.Is(err, errThumbnailDeferred) {
						deferred.Store(true)
					}
					if err != nil && ctx.Err() == nil && !errors.Is(err, errThumbnailDeferred) {
						failure := source.Classify(err)
						if failure.Code == "root_unavailable" || failure.Code == "source_unavailable" || failure.Code == "source_offline" {
							slog.Debug("background thumbnail source offline", "file", file.FileID, "error", err)
						} else {
							slog.Warn("background thumbnail generation failed", "file", file.FileID, "error", err)
						}
					}
				}
			})
		}
		for _, file := range files {
			if err = s.waitThumbnailIdle(ctx); err != nil {
				break
			}
			select {
			case work <- file:
			case <-ctx.Done():
				err = ctx.Err()
			}
			if err != nil {
				break
			}
		}
		close(work)
		workers.Wait()
		if err != nil {
			return err
		}
		if !deferred.Load() {
			cursor = next
		} else {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
}
