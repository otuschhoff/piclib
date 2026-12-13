package scanning

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/source"
)

const ThumbnailRecipe = catalog.ThumbnailRecipe

var errThumbnailDeferred = errors.New("thumbnail background work deferred")

type Renderer func(context.Context, *os.File) ([]byte, string, error)
type Thumbnail struct {
	JPEG       []byte
	Provenance string
	Offline    bool
}

type thumbnailFlight struct {
	done        chan struct{}
	result      Thumbnail
	err         error
	interrupted bool
}

func (s *Service) coalesceThumbnail(ctx context.Context, key string, run func() (Thumbnail, error)) (result Thumbnail, err error) {
	for {
		if err := ctx.Err(); err != nil {
			return Thumbnail{}, err
		}
		s.cacheMu.Lock()
		if s.flights == nil {
			s.flights = make(map[string]*thumbnailFlight)
		}
		if flight, ok := s.flights[key]; ok {
			s.cacheMu.Unlock()
			select {
			case <-ctx.Done():
				return Thumbnail{}, ctx.Err()
			case <-flight.done:
				if flight.interrupted {
					continue
				}
				return flight.result, flight.err
			}
		}
		flight := &thumbnailFlight{done: make(chan struct{})}
		s.flights[key] = flight
		s.cacheMu.Unlock()
		defer func() {
			s.cacheMu.Lock()
			flight.result, flight.err = result, err
			flight.interrupted = ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
			close(flight.done)
			delete(s.flights, key)
			s.cacheMu.Unlock()
		}()
		return run()
	}
}

func (s *Service) ConfigureThumbnails(settings catalog.ThumbnailSettings) error {
	s.renderMu.Lock()
	defer s.renderMu.Unlock()
	if settings.Revision <= s.renderRevision {
		return nil
	}
	if err := s.renderGate.SetLimit(settings.GenerateWorkers); err != nil {
		return err
	}
	s.renderRevision = settings.Revision
	s.NotifyThumbnailIdle()
	return nil
}

func SourceRevision(file catalog.ObservedFile) string {
	return catalog.ThumbnailSourceRevision(file)
}
func (s *Service) Thumbnail(ctx context.Context, id catalog.ID, revision string) (Thumbnail, error) {
	defer s.BeginForeground()()
	return s.derivative(ctx, id, revision, false, false)
}
func (s *Service) Preview(ctx context.Context, id catalog.ID, revision string) (Thumbnail, error) {
	defer s.BeginForeground()()
	return s.derivative(ctx, id, revision, true, false)
}
func (s *Service) derivative(ctx context.Context, id catalog.ID, revision string, preview, background bool) (Thumbnail, error) {
	ctx, stop := context.WithTimeout(ctx, 45*time.Second)
	defer stop()
	if background {
		if !s.thumbnailIdle() {
			return Thumbnail{}, errThumbnailDeferred
		}
		ctx = imaging.WithBackgroundRendering(ctx)
	} else {
		select {
		case s.thumbnails <- struct{}{}:
			defer func() { <-s.thumbnails }()
		default:
			return Thumbnail{}, catalog.ErrBusy
		}
	}
	settings, err := s.Store.ThumbnailSettings(ctx)
	if err != nil {
		return Thumbnail{}, err
	}
	if err := s.ConfigureThumbnails(settings); err != nil {
		return Thumbnail{}, err
	}
	file, err := s.Store.ObservedFile(ctx, id)
	if err != nil {
		return Thumbnail{}, err
	}
	photo, err := s.Store.Photo(ctx, file.PhotoID)
	if err != nil {
		return Thumbnail{}, err
	}
	if photo.Deleted || file.Status == "retired" {
		return Thumbnail{}, catalog.ErrNotFound
	}
	if file.Status == "missing" {
		return Thumbnail{}, &source.Failure{Code: "file_missing"}
	}
	if SourceRevision(file) != revision {
		return Thumbnail{}, catalog.ErrConflict
	}
	root, err := s.Store.AuthorizedRoot(ctx, file.RootID)
	if err != nil {
		return Thumbnail{}, err
	}
	if !root.Active {
		return Thumbnail{}, catalog.ErrConflict
	}
	sourceIssue := func(err error) error {
		failure := source.Classify(err)
		if failure.Code == "file_missing" || failure.Code == "source_changed" {
			if err := root.Source.Available(); err != nil {
				return source.Classify(err)
			}
			if err := s.Store.DeleteFileThumbnails(ctx, id, revision); err != nil {
				return errors.Join(failure, err)
			}
		}
		return failure
	}
	offline := false
	stillAuthorized := func() error {
		current, err := s.Store.ObservedFile(ctx, id)
		if err != nil {
			return err
		}
		grant, err := s.Store.AuthorizedRoot(ctx, current.RootID)
		if err != nil {
			return err
		}
		photo, err := s.Store.Photo(ctx, current.PhotoID)
		if err != nil {
			return err
		}
		if !grant.Active || grant.Revision != root.Revision || current.RootID != root.ID || photo.Deleted || current.Status == "retired" || current.Status == "missing" || SourceRevision(current) != revision {
			return catalog.ErrConflict
		}
		if err := grant.Source.Available(); err != nil {
			code := source.Classify(err).Code
			if code == "root_unavailable" || code == "source_unavailable" || code == "source_offline" {
				offline = true
				return nil
			}
			return source.Classify(err)
		}
		signature, err := grant.Source.Inspect(current.RelativePath)
		if err != nil {
			return sourceIssue(err)
		}
		if !source.Matches(signature, current.Signature) {
			return sourceIssue(&source.Failure{Code: "source_changed"})
		}
		offline = false
		return nil
	}
	if err := root.Source.Available(); err != nil {
		code := source.Classify(err).Code
		if code != "root_unavailable" && code != "source_unavailable" && code != "source_offline" {
			return Thumbnail{}, source.Classify(err)
		}
		offline = true
	} else {
		signature, err := root.Source.Inspect(file.RelativePath)
		if err != nil {
			return Thumbnail{}, sourceIssue(err)
		}
		if !source.Matches(signature, file.Signature) {
			return Thumbnail{}, sourceIssue(&source.Failure{Code: "source_changed"})
		}
	}
	recipe := catalog.ThumbnailDerivative
	render := s.Render
	if preview {
		recipe = catalog.PreviewDerivative
		render = s.RenderPreview
	}
	key := catalog.ThumbnailCacheKey(id, revision, recipe)
	generate := func() (Thumbnail, error) {
		data, provenance, err := s.Store.CachedFileThumbnail(ctx, file, revision, recipe, key)
		if err == nil {
			return Thumbnail{data, provenance, offline}, nil
		}
		if !errors.Is(err, catalog.ErrNotFound) {
			return Thumbnail{}, err
		}
		if offline {
			return Thumbnail{}, &source.Failure{Code: "root_unavailable", Retryable: true}
		}
		if render == nil {
			return Thumbnail{}, &source.Failure{Code: "renderer_unavailable"}
		}
		var release func()
		if background {
			if !s.thumbnailIdle() {
				return Thumbnail{}, errThumbnailDeferred
			}
			var admitted bool
			release, admitted = s.renderGate.TryAcquire()
			if !admitted {
				return Thumbnail{}, errThumbnailDeferred
			}
		} else {
			release, err = s.renderGate.Acquire(ctx, true)
			if err != nil {
				return Thumbnail{}, err
			}
		}
		var renderErr error
		defer func() {
			release()
			if !errors.Is(renderErr, imaging.ErrBackgroundBusy) {
				s.NotifyThumbnailIdle()
			}
		}()
		err = s.previewVerifier.WithFile(ctx, root.Source, file.RelativePath, file.Signature, func(input *os.File) error {
			data, provenance, renderErr = render(imaging.WithOrientation(ctx, file.Orientation), input)
			return renderErr
		})
		if err != nil {
			if errors.Is(err, imaging.ErrBackgroundBusy) {
				return Thumbnail{}, errThumbnailDeferred
			}
			if renderErr == nil && source.Classify(err).Code == "file_missing" {
				return Thumbnail{}, sourceIssue(err)
			}
			return Thumbnail{}, err
		}
		if err := stillAuthorized(); err != nil {
			return Thumbnail{}, err
		}
		if err := s.Store.CacheFileThumbnail(ctx, file, revision, recipe, key, data, provenance); err != nil {
			return Thumbnail{}, err
		}
		return Thumbnail{data, provenance, offline}, nil
	}
	result, err := s.coalesceThumbnail(ctx, key, generate)
	// A foreground waiter may have joined a background flight before admission.
	for !background && errors.Is(err, errThumbnailDeferred) {
		if err := ctx.Err(); err != nil {
			return Thumbnail{}, err
		}
		result, err = s.coalesceThumbnail(ctx, key, generate)
	}
	if err != nil {
		return Thumbnail{}, err
	}
	if err := stillAuthorized(); err != nil {
		return Thumbnail{}, err
	}
	result.Offline = offline
	return result, nil
}
