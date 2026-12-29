package scanning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/similarity"
)

const SimilarityAnalysisMaxPage = 64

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

// AnalyzeSimilarity processes one bounded page concurrently with a bounded
// worker pool while preserving deterministic ID-order cursor progression and
// cancellation semantics (the returned cursor never passes an interrupted file).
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
	if len(sources.Files) == 0 {
		return page, nil
	}

	type itemOutcome struct {
		desc     catalog.SimilarityDescriptor
		hasDesc  bool
		err      error
		canceled bool
	}
	outcomes := make([]itemOutcome, len(sources.Files))
	workers := min(len(sources.Files), max(2, min(runtime.NumCPU(), 8)))
	jobs := make(chan int, len(sources.Files))
	for i := range sources.Files {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					outcomes[i] = itemOutcome{canceled: true}
					continue
				}
				file := sources.Files[i].ObservedFile
				fileCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				thumbnail, renderErr := s.Thumbnail(fileCtx, file.ID, SourceRevision(file))
				if renderErr == nil {
					renderErr = similarityProvenance(thumbnail.Provenance)
				}
				if renderErr == nil && thumbnail.Offline {
					renderErr = errors.New("similarity: source is offline; analysis requires verified online pixels")
				}
				var desc catalog.SimilarityDescriptor
				hasDesc := false
				if renderErr == nil {
					d, decodeErr := similarity.FromJPEG(fileCtx, thumbnail.JPEG)
					renderErr = decodeErr
					if renderErr == nil {
						desc = catalog.SimilarityDescriptor{
							FileID:         file.ID,
							SourceRevision: catalog.SimilaritySourceRevision(file),
							Recipe:         catalog.SimilarityRecipe,
							Data:           d.Encode(),
							Provenance:     thumbnail.Provenance,
						}
						hasDesc = true
					}
				}
				cancel()
				if ctx.Err() != nil {
					outcomes[i] = itemOutcome{canceled: true}
					continue
				}
				outcomes[i] = itemOutcome{desc: desc, hasDesc: hasDesc, err: renderErr}
			}
		}()
	}
	wg.Wait()

	// Walk outcomes in deterministic file-ID order, stopping before the first
	// canceled item so NextCursor never skips an interrupted file.
	completed := 0
	var toStore []catalog.SimilarityDescriptor
	var toStoreIdx []int
	for i, res := range outcomes {
		if res.canceled {
			break
		}
		completed = i + 1
		if res.hasDesc {
			toStore = append(toStore, res.desc)
			toStoreIdx = append(toStoreIdx, i)
		}
	}

	if len(toStore) > 0 {
		writeErrs, batchErr := s.Store.PutSimilarityDescriptors(ctx, toStore)
		if batchErr != nil {
			if ctx.Err() != nil {
				return page, ctx.Err()
			}
			return page, batchErr
		}
		for k, perr := range writeErrs {
			if perr != nil {
				idx := toStoreIdx[k]
				outcomes[idx].hasDesc = false
				outcomes[idx].err = perr
			}
		}
	}

	for i := range completed {
		file := sources.Files[i].ObservedFile
		page.Attempted++
		page.NextCursor = file.ID
		if outcomes[i].err != nil {
			page.Failures = append(page.Failures, SimilarityFailure{FileID: file.ID, Error: outcomes[i].err.Error()})
		} else {
			page.Stored++
		}
		page.HasMore = sources.HasMore || i < len(sources.Files)-1
	}
	if completed < len(sources.Files) {
		page.HasMore = true
		if ctx.Err() != nil {
			return page, ctx.Err()
		}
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
		InputWidth       int    `json:"inputWidth"`
		InputHeight      int    `json:"inputHeight"`
		DifferentAspect  bool   `json:"differentAspect"`
		Raw              struct {
			SensorOrientation int `json:"sensorOrientation"`
			ActiveWidth       int `json:"activeWidth"`
			ActiveHeight      int `json:"activeHeight"`
		} `json:"raw"`
	}
	if err := json.Unmarshal([]byte(data), &p); err != nil {
		return fmt.Errorf("similarity: invalid render provenance: %w", err)
	}
	if p.Recipe == "" || p.Orientation < 1 || p.Orientation > 8 {
		return errors.New("similarity: missing normalized render provenance")
	}
	if p.OrientationKnown {
		return nil
	}
	// Missing or invalid EXIF orientation in a raster has a defined identity
	// interpretation (orientation=1).
	if p.Format != "RAW" && strings.HasPrefix(p.OrientationBasis, "assumed") {
		return nil
	}
	// For RAW embedded previews whose container lacks a preview-specific EXIF
	// orientation tag (e.g. landscape Olympus .ORF files), accept identity
	// orientation when the RAW IFD0 explicitly verified sensorOrientation==1
	// and the embedded JPEG has matching landscape geometry.
	if p.Format == "RAW" && p.Orientation == 1 && p.Raw.SensorOrientation == 1 && !p.DifferentAspect &&
		p.InputWidth > 0 && p.InputHeight > 0 && p.Raw.ActiveWidth > 0 && p.Raw.ActiveHeight > 0 &&
		(p.InputWidth >= p.InputHeight) == (p.Raw.ActiveWidth >= p.Raw.ActiveHeight) {
		return nil
	}
	return errors.New("similarity: render orientation is unknown")
}
