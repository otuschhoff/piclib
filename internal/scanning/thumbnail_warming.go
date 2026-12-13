package scanning

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

const thumbnailQuietPeriod = 2 * time.Second

var errThumbnailRetry = errors.New("thumbnail candidates require retry")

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
			s.notifyThumbnailIdleLocked()
			s.warmMu.Unlock()
		})
	}
}

// NotifyThumbnailIdle wakes deferred work after shared renderer resources become
// available. It does not start a new candidate pass in an otherwise idle warmer.
func (s *Service) NotifyThumbnailIdle() {
	s.warmMu.Lock()
	s.notifyThumbnailIdleLocked()
	s.warmMu.Unlock()
}

func (s *Service) notifyThumbnailIdleLocked() {
	if s.warmChanged != nil {
		close(s.warmChanged)
	}
	s.warmChanged = make(chan struct{})
}

func (s *Service) thumbnailActivity() (<-chan struct{}, time.Duration) {
	s.warmMu.Lock()
	defer s.warmMu.Unlock()
	if s.warmChanged == nil {
		s.warmChanged = make(chan struct{})
	}
	delay := time.Duration(0)
	if s.foreground == 0 {
		delay = max(0, thumbnailQuietPeriod-time.Since(s.lastForeground))
	}
	return s.warmChanged, delay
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
	changes, unsubscribe := s.Store.SubscribeChanges(catalog.ChangeCatalog | catalog.ChangeThumbnailIdle)
	go func() {
		defer close(s.warmDone)
		defer unsubscribe()
		for {
			err := s.warmThumbnails(ctx)
			if err != nil && !errors.Is(err, errThumbnailRetry) && ctx.Err() == nil {
				slog.Warn("background thumbnail pass failed", "error", err)
			}
			if !waitThumbnailCandidates(ctx, changes, err != nil) {
				return
			}
		}
	}()
	return nil
}

func waitThumbnailCandidates(ctx context.Context, changes <-chan struct{}, retry bool) bool {
	var timer *time.Timer
	var deadline <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	if retry {
		timer = time.NewTimer(30 * time.Second)
		deadline = timer.C
	}
	select {
	case <-ctx.Done():
		return false
	case <-deadline:
		return true
	case <-changes:
	}
	if timer != nil {
		timer.Stop()
	}
	timer = time.NewTimer(250 * time.Millisecond)
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		case <-changes:
		}
	}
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
	changes, unsubscribe := s.Store.SubscribeChanges(catalog.ChangeThumbnailIdle)
	defer unsubscribe()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		activity, delay := s.thumbnailActivity()
		if s.thumbnailIdle() {
			busy, err := s.Store.ThumbnailBackgroundBusy(ctx)
			if err != nil {
				return err
			}
			if !busy {
				return nil
			}
		}
		var timer *time.Timer
		var quiet <-chan time.Time
		if delay > 0 {
			timer = time.NewTimer(delay)
			quiet = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return ctx.Err()
		case <-activity:
		case <-changes:
		case <-quiet:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (s *Service) warmThumbnails(ctx context.Context) error {
	changes, unsubscribe := s.Store.SubscribeChanges(catalog.ChangeCatalog | catalog.ChangeThumbnailIdle)
	defer unsubscribe()
	var retryErr error
	var cursor catalog.ID
	for {
		activity, _ := s.thumbnailActivity()
		if err := s.waitThumbnailIdle(ctx); err != nil {
			return err
		}
		files, next, err := s.Store.ThumbnailCandidates(ctx, cursor)
		if err != nil {
			return err
		}
		if next == "" {
			return retryErr
		}
		settings, err := s.Store.ThumbnailSettings(ctx)
		if err != nil {
			return err
		}
		work := make(chan catalog.ThumbnailCandidate)
		var workers sync.WaitGroup
		var deferred atomic.Bool
		var retry atomic.Bool
		for range min(settings.GenerateWorkers, len(files)) {
			workers.Go(func() {
				for file := range work {
					_, err := s.derivative(ctx, file.FileID, file.Revision, false, true)
					if errors.Is(err, errThumbnailDeferred) {
						deferred.Store(true)
					}
					if err != nil && ctx.Err() == nil && !errors.Is(err, errThumbnailDeferred) {
						if failure := source.Classify(err); failure.Retryable || errors.Is(err, catalog.ErrBusy) {
							retry.Store(true)
						}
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
		if retry.Load() {
			retryErr = errThumbnailRetry
		}
		if err != nil {
			return err
		}
		if !deferred.Load() {
			cursor = next
		} else {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-activity:
			case <-changes:
			}
		}
	}
}
