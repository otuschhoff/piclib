package scanning

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"time"

	"piclib/internal/catalog"
	"piclib/internal/source"
)

const ThumbnailRecipe = "orientation-320-jpeg90-v2:" + catalog.ScanPipeline

type Renderer func(context.Context, *os.File) ([]byte, string, error)
type Thumbnail struct {
	JPEG       []byte
	Provenance string
	Offline    bool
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
	return nil
}

func SourceRevision(file catalog.ObservedFile) string {
	data, _ := json.Marshal(struct {
		Signature    source.Signature
		Hash, Recipe string
	}{file.Signature, file.SHA256, ThumbnailRecipe})
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
func (s *Service) Thumbnail(ctx context.Context, id catalog.ID, revision string) (Thumbnail, error) {
	return s.derivative(ctx, id, revision, false)
}
func (s *Service) Preview(ctx context.Context, id catalog.ID, revision string) (Thumbnail, error) {
	return s.derivative(ctx, id, revision, true)
}
func (s *Service) derivative(ctx context.Context, id catalog.ID, revision string, preview bool) (Thumbnail, error) {
	ctx, stop := context.WithTimeout(ctx, 45*time.Second)
	defer stop()
	select {
	case s.thumbnails <- struct{}{}:
		defer func() { <-s.thumbnails }()
	default:
		return Thumbnail{}, catalog.ErrBusy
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
		if !grant.Active || grant.Revision != root.Revision || current.RootID != root.ID || photo.Deleted || current.Status == "retired" || SourceRevision(current) != revision {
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
			return source.Classify(err)
		}
		if !source.Matches(signature, current.Signature) {
			return &source.Failure{Code: "source_changed"}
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
			return Thumbnail{}, source.Classify(err)
		}
		if !source.Matches(signature, file.Signature) {
			return Thumbnail{}, &source.Failure{Code: "source_changed"}
		}
	}
	recipe := "thumbnail"
	render := s.Render
	if preview {
		recipe = "preview-1280-jpeg90-v1"
		render = s.RenderPreview
	}
	keyHash := sha256.Sum256([]byte(string(id) + ":" + revision + ":" + recipe))
	key := hex.EncodeToString(keyHash[:])
	for {
		s.cacheMu.Lock()
		if s.flights == nil {
			s.flights = make(map[string]chan struct{})
		}
		wait, waiting := s.flights[key]
		if !waiting {
			s.flights[key] = make(chan struct{})
		}
		s.cacheMu.Unlock()
		if !waiting {
			break
		}
		select {
		case <-ctx.Done():
			return Thumbnail{}, ctx.Err()
		case <-wait:
		}
	}
	defer func() { s.cacheMu.Lock(); close(s.flights[key]); delete(s.flights, key); s.cacheMu.Unlock() }()
	data, provenance, err := s.Store.CachedThumbnail(ctx, key)
	if err == nil {
		if err := stillAuthorized(); err != nil {
			return Thumbnail{}, err
		}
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
	release, err := s.renderGate.Acquire(ctx, true)
	if err != nil {
		return Thumbnail{}, err
	}
	defer release()
	var renderErr error
	err = s.previewVerifier.WithFile(ctx, root.Source, file.RelativePath, file.Signature, func(input *os.File) error {
		data, provenance, renderErr = render(ctx, input)
		return renderErr
	})
	if err != nil {
		if renderErr == nil && errors.Is(err, os.ErrNotExist) {
			return Thumbnail{}, source.Classify(err)
		}
		return Thumbnail{}, err
	}
	if err := stillAuthorized(); err != nil {
		return Thumbnail{}, err
	}
	if err := s.Store.CacheThumbnail(ctx, key, data, provenance); err != nil {
		return Thumbnail{}, err
	}
	if err := stillAuthorized(); err != nil {
		return Thumbnail{}, err
	}
	return Thumbnail{data, provenance, offline}, nil
}
