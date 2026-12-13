package scanning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/similarity"
)

const SimilarityAnalysisMaxPage = 32

type SimilarityAnalysisRequest struct {
	After   catalog.ID    `json:"after,omitempty"`
	Limit   int           `json:"limit"`
	Timeout time.Duration `json:"-"`
}

type SimilarityFailure struct {
	FileID catalog.ID `json:"fileId"`
	Error  string     `json:"error"`
}

type SimilarityAnalysisPage struct {
	Recipe     string              `json:"recipe"`
	Attempted  int                 `json:"attempted"`
	Stored     int                 `json:"stored"`
	Failures   []SimilarityFailure `json:"failures"`
	NextCursor catalog.ID          `json:"nextCursor,omitempty"`
	HasMore    bool                `json:"hasMore"`
}

// AnalyzeSimilarity processes one bounded page synchronously. A nonempty cursor
// continues the pass; starting a new pass retries failures and earlier changes.
// On cancellation the returned cursor does not pass the interrupted file.
func (s *Service) AnalyzeSimilarity(ctx context.Context, request SimilarityAnalysisRequest) (page SimilarityAnalysisPage, err error) {
	page = SimilarityAnalysisPage{Recipe: catalog.SimilarityRecipe, Failures: make([]SimilarityFailure, 0), NextCursor: request.After}
	if request.Limit < 1 || request.Limit > SimilarityAnalysisMaxPage {
		return page, catalog.ErrInvariant
	}
	if request.Timeout == 0 {
		request.Timeout = 20 * time.Second
	}
	if request.Timeout < time.Millisecond || request.Timeout > time.Minute {
		return page, catalog.ErrInvariant
	}
	ctx, stop := context.WithTimeout(ctx, request.Timeout)
	defer stop()
	sources, err := s.Store.SimilaritySources(ctx, request.After, request.Limit)
	if err != nil {
		return page, err
	}
	page.HasMore = sources.HasMore || len(sources.Files) > 0
	for i, item := range sources.Files {
		file := item.ObservedFile
		if err := ctx.Err(); err != nil {
			return page, err
		}
		fileCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		thumbnail, renderErr := s.Thumbnail(fileCtx, file.ID, SourceRevision(file))
		if renderErr == nil {
			renderErr = similarityProvenance(thumbnail.Provenance)
		}
		if renderErr == nil && thumbnail.Offline {
			renderErr = errors.New("similarity: source is offline; analysis requires verified online pixels")
		}
		if renderErr == nil {
			descriptor, decodeErr := similarity.FromJPEG(fileCtx, thumbnail.JPEG)
			renderErr = decodeErr
			if renderErr == nil {
				renderErr = s.Store.PutSimilarityDescriptor(fileCtx, catalog.SimilarityDescriptor{
					FileID: file.ID, SourceRevision: catalog.SimilaritySourceRevision(file),
					Recipe: catalog.SimilarityRecipe, Data: descriptor.Encode(), Provenance: thumbnail.Provenance,
				})
			}
		}
		cancel()
		if ctx.Err() != nil {
			return page, ctx.Err()
		}
		page.Attempted++
		page.NextCursor = file.ID
		if renderErr != nil {
			page.Failures = append(page.Failures, SimilarityFailure{FileID: file.ID, Error: renderErr.Error()})
		} else {
			page.Stored++
		}
		page.HasMore = sources.HasMore || i < len(sources.Files)-1
	}
	return page, nil
}

func similarityProvenance(data string) error {
	var p struct {
		Format           string `json:"format"`
		Recipe           string `json:"recipe"`
		Orientation      int    `json:"orientation"`
		OrientationKnown bool   `json:"orientationKnown"`
		OrientationBasis string `json:"orientationBasis"`
	}
	if err := json.Unmarshal([]byte(data), &p); err != nil {
		return fmt.Errorf("similarity: invalid render provenance: %w", err)
	}
	if p.Recipe == "" || p.Orientation < 1 || p.Orientation > 8 {
		return errors.New("similarity: missing normalized render provenance")
	}
	// Missing EXIF in a raster has a defined identity interpretation. An unknown
	// RAW embedded-preview orientation does not, and must not silently match.
	if !p.OrientationKnown && !(p.Format != "RAW" && strings.HasPrefix(p.OrientationBasis, "assumed identity")) {
		return errors.New("similarity: render orientation is unknown")
	}
	return nil
}
