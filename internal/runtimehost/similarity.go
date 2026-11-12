package runtimehost

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"piclib/internal/catalog"
	"piclib/internal/scanning"
	"piclib/internal/source"
)

type SimilarityAnalysisCommand struct {
	After string `json:"after"`
	Limit int    `json:"limit"`
}
type SimilarityFailureDTO struct {
	FileID string `json:"fileId"`
	Error  string `json:"error"`
}
type SimilarityAnalysisDTO struct {
	Recipe     string                 `json:"recipe"`
	Attempted  int                    `json:"attempted"`
	Stored     int                    `json:"stored"`
	Failures   []SimilarityFailureDTO `json:"failures"`
	NextCursor string                 `json:"nextCursor"`
	More       bool                   `json:"more"`
}
type SimilarityCandidatesCommand struct {
	FileID string `json:"fileId"`
	After  string `json:"after"`
	Limit  int    `json:"limit"`
}
type SimilarityCandidateDTO struct {
	FileID            string   `json:"fileId"`
	PhotoID           string   `json:"photoId"`
	VersionID         string   `json:"versionId"`
	VersionNumber     int      `json:"versionNumber"`
	RepresentationID  string   `json:"representationId"`
	RootID            string   `json:"rootId"`
	Path              string   `json:"path"`
	Format            string   `json:"format"`
	Role              string   `json:"role"`
	Width             int      `json:"width"`
	Height            int      `json:"height"`
	SourceRevision    string   `json:"sourceRevision"`
	CandidateRevision string   `json:"candidateRevision"`
	MediaRevision     string   `json:"mediaRevision"`
	Kind              string   `json:"kind"`
	HashDistance      int      `json:"hashDistance"`
	PixelDistance     float64  `json:"pixelDistance"`
	AspectDistance    float64  `json:"aspectDistance"`
	Evidence          []string `json:"evidence"`
	ReviewState       string   `json:"reviewState"`
	Decision          string   `json:"decision"`
	ReviewRevision    string   `json:"reviewRevision"`
}
type SimilarityCandidatesDTO struct {
	FileID        string                   `json:"fileId"`
	MediaRevision string                   `json:"mediaRevision"`
	Recipe        string                   `json:"recipe"`
	Candidates    []SimilarityCandidateDTO `json:"candidates"`
	NextCursor    string                   `json:"nextCursor"`
	More          bool                     `json:"more"`
	Examined      int                      `json:"examined"`
	Reranked      int                      `json:"reranked"`
}
type SimilarityReviewCommand struct {
	FileA            string `json:"fileA"`
	FileB            string `json:"fileB"`
	RevisionA        string `json:"revisionA"`
	RevisionB        string `json:"revisionB"`
	Decision         string `json:"decision"`
	ExpectedRevision string `json:"expectedRevision"`
}
type SimilarityReviewDTO struct {
	State    string `json:"state"`
	Decision string `json:"decision"`
	Revision string `json:"revision"`
}

func analysisDTO(p scanning.SimilarityAnalysisPage) SimilarityAnalysisDTO {
	out := SimilarityAnalysisDTO{Recipe: p.Recipe, Attempted: p.Attempted, Stored: p.Stored, Failures: []SimilarityFailureDTO{}, NextCursor: string(p.NextCursor), More: p.HasMore}
	for _, f := range p.Failures {
		out.Failures = append(out.Failures, SimilarityFailureDTO{string(f.FileID), f.Error})
	}
	return out
}
func cursorID(text string) (catalog.ID, error) {
	if text == "" {
		return "", nil
	}
	return catalog.ParseID(text)
}
func (l *listener) analyzeSimilarity(w http.ResponseWriter, r *http.Request) {
	if l.host.scanner == nil {
		problem(w, 503, "Production imaging unavailable")
		return
	}
	var input SimilarityAnalysisCommand
	if !decode(w, r, &input) {
		return
	}
	after, err := cursorID(input.After)
	if err != nil || input.Limit < 1 || input.Limit > 8 {
		problem(w, 400, "Analysis needs a canonical cursor and limit 1–8")
		return
	}
	if !l.host.similarityMu.TryLock() {
		problem(w, 409, "Another similarity analysis page is running")
		return
	}
	defer l.host.similarityMu.Unlock()
	page, err := l.host.scanner.AnalyzeSimilarity(r.Context(), scanning.SimilarityAnalysisRequest{After: after, Limit: input.Limit, Timeout: 20 * time.Second})
	if err != nil {
		status := 500
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			status = 408
		}
		reply(w, status, struct {
			Error     string                `json:"error"`
			Code      string                `json:"code"`
			RequestID string                `json:"requestId"`
			Progress  SimilarityAnalysisDTO `json:"progress"`
		}{err.Error(), "analysis_interrupted", w.Header().Get("X-Piclib-Request-ID"), analysisDTO(page)})
		return
	}
	reply(w, 200, analysisDTO(page))
}
func (l *listener) similarityCandidates(w http.ResponseWriter, r *http.Request) {
	var input SimilarityCandidatesCommand
	if !decode(w, r, &input) {
		return
	}
	id, err := catalog.ParseID(input.FileID)
	if err != nil {
		problem(w, 400, "Invalid anchor file")
		return
	}
	after, err := cursorID(input.After)
	if err != nil || input.Limit < 1 || input.Limit > 32 {
		problem(w, 400, "Candidate page needs a canonical cursor and limit 1–32")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	clock, err := l.host.store.CatalogRevision(ctx)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	page, err := l.host.store.SimilarityCandidates(ctx, id, after, input.Limit)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	anchor, err := l.host.store.ObservedFile(ctx, id)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	out := SimilarityCandidatesDTO{FileID: string(id), MediaRevision: scanning.SourceRevision(anchor), Recipe: page.Recipe, Candidates: []SimilarityCandidateDTO{}, NextCursor: string(page.NextCursor), More: page.HasMore, Examined: page.Examined, Reranked: page.Reranked}
	for _, c := range page.Candidates {
		f, err := l.host.store.ObservedFile(ctx, c.File.ID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if catalog.SimilaritySourceRevision(f) != c.CandidateRevision || catalog.SimilaritySourceRevision(anchor) != c.SourceRevision {
			l.jobProblem(w, catalog.ErrConflict)
			return
		}
		version, err := l.host.store.Version(ctx, c.File.VersionID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		out.Candidates = append(out.Candidates, SimilarityCandidateDTO{FileID: string(c.File.ID), PhotoID: string(c.File.PhotoID), VersionID: string(c.File.VersionID), VersionNumber: version.Number, RepresentationID: string(c.File.RepresentationID), RootID: string(c.File.RootID), Path: c.File.RelativePath, Format: c.File.Format, Role: c.File.Role, Width: c.File.Width, Height: c.File.Height, SourceRevision: c.SourceRevision, CandidateRevision: c.CandidateRevision, MediaRevision: scanning.SourceRevision(f), Kind: c.Match.Kind, HashDistance: c.Match.HashDistance, PixelDistance: c.Match.PixelDistance, AspectDistance: c.Match.AspectDistance, Evidence: c.Evidence, ReviewState: c.Review.State, Decision: c.Review.Decision, ReviewRevision: strconv.FormatInt(c.Review.Revision, 10)})
	}
	current, err := l.host.store.CatalogRevision(ctx)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if current != clock {
		l.jobProblem(w, catalog.ErrConflict)
		return
	}
	reply(w, 200, out)
}
func (l *listener) reviewSimilarity(w http.ResponseWriter, r *http.Request) {
	var input SimilarityReviewCommand
	if !decode(w, r, &input) {
		return
	}
	if input.Decision != "accepted" && input.Decision != "rejected" || !reviewHash(input.RevisionA) || !reviewHash(input.RevisionB) {
		problem(w, 400, "Review requires accepted/rejected and current evidence tokens")
		return
	}
	a, err := catalog.ParseID(input.FileA)
	if err != nil {
		problem(w, 400, "Invalid review anchor")
		return
	}
	b, err := catalog.ParseID(input.FileB)
	if err != nil || a == b {
		problem(w, 400, "Invalid distinct review candidate")
		return
	}
	revision, err := strconv.ParseInt(input.ExpectedRevision, 10, 64)
	if err != nil || revision < 0 || strconv.FormatInt(revision, 10) != input.ExpectedRevision {
		problem(w, 400, "Canonical review revision required")
		return
	}
	for _, id := range []catalog.ID{a, b} {
		f, err := l.host.store.ObservedFile(r.Context(), id)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		root, err := l.host.store.AuthorizedRoot(r.Context(), f.RootID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if !root.Active {
			l.jobProblem(w, catalog.ErrConflict)
			return
		}
		current, err := root.Source.Inspect(f.RelativePath)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if !source.Matches(current, f.Signature) {
			l.jobProblem(w, catalog.ErrConflict)
			return
		}
	}
	review, err := l.host.store.SetSimilarityReview(r.Context(), catalog.SimilarityReviewRequest{FileA: a, FileB: b, RevisionA: input.RevisionA, RevisionB: input.RevisionB, Decision: input.Decision, ExpectedRevision: revision})
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	l.host.Invalidate()
	reply(w, 200, SimilarityReviewDTO{review.State, review.Decision, strconv.FormatInt(review.Revision, 10)})
}
