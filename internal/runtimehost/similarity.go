package runtimehost

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/source"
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

type SimilarityJobCommand struct {
	Action string `json:"action"`
}
type SimilarityJobDTO struct {
	Running     bool   `json:"running"`
	State       string `json:"state"`
	Total       int    `json:"total"`
	Attempted   int    `json:"attempted"`
	Stored      int    `json:"stored"`
	Clusters    int    `json:"clusters"`
	Failures    int    `json:"failures"`
	LastFailure string `json:"lastFailure"`
	Error       string `json:"error"`
	Recipe      string `json:"recipe"`
}
type SimilarityClustersCommand struct {
	Offset      int    `json:"offset"`
	Limit       int    `json:"limit"`
	Rebuild     bool   `json:"rebuild"`
	Kind        string `json:"kind"`
	ManagedOnly bool   `json:"managedOnly"`
	MinBytes    string `json:"minBytes"`
	PathPrefix  string `json:"pathPrefix"`
}
type SimilarityClusterSummaryDTO struct {
	TotalClusters             int    `json:"totalClusters"`
	ResizedClusters           int    `json:"resizedClusters"`
	NearIdenticalClusters     int    `json:"nearIdenticalClusters"`
	TotalReclaimableBytes     string `json:"totalReclaimableBytes"`
	ActionableManagedClusters int    `json:"actionableManagedClusters"`
	ActionableManagedBytes    string `json:"actionableManagedBytes"`
}
type SimilarityClusterMemberDTO struct {
	FileID            string  `json:"fileId"`
	PhotoID           string  `json:"photoId"`
	VersionID         string  `json:"versionId"`
	Version           int     `json:"version"`
	Format            string  `json:"format"`
	Role              string  `json:"role"`
	Path              string  `json:"path"`
	RootID            string  `json:"rootId"`
	RootName          string  `json:"rootName"`
	RootKind          string  `json:"rootKind"`
	Bytes             string  `json:"bytes"`
	Width             int     `json:"width"`
	Height            int     `json:"height"`
	PixelArea         string  `json:"pixelArea"`
	IsHighestRes      bool    `json:"isHighestRes"`
	SourceRevision    string  `json:"sourceRevision"`
	CandidateRevision string  `json:"candidateRevision"`
	CaptureDate       string  `json:"captureDate"`
	Description       string  `json:"description"`
	TagCount          int     `json:"tagCount"`
	AlbumCount        int     `json:"albumCount"`
	CommentCount      int     `json:"commentCount"`
	HasLocation       bool    `json:"hasLocation"`
	HasDescription    bool    `json:"hasDescription"`
	HashDistance      int     `json:"hashDistance"`
	PixelDistance     float64 `json:"pixelDistance"`
	MatchPercent      int     `json:"matchPercent"`
}
type SimilarityClusterDTO struct {
	ClusterID        string                       `json:"clusterId"`
	Kind             string                       `json:"kind"`
	MemberCount      int                          `json:"memberCount"`
	MaxPixels        string                       `json:"maxPixels"`
	ReclaimableBytes string                       `json:"reclaimableBytes"`
	Members          []SimilarityClusterMemberDTO `json:"members"`
}
type SimilarityClustersDTO struct {
	Revision string                      `json:"revision"`
	Recipe   string                      `json:"recipe"`
	Total    int                         `json:"total"`
	More     bool                        `json:"more"`
	Summary  SimilarityClusterSummaryDTO `json:"summary"`
	Clusters []SimilarityClusterDTO      `json:"clusters"`
}
type SimilarCleanupCommand struct {
	RequestID               string `json:"requestId"`
	Keeper                  string `json:"keeper"`
	Remove                  string `json:"remove"`
	KeeperRevision          string `json:"keeperRevision"`
	RemoveRevision          string `json:"removeRevision"`
	ExpectedRevision        string `json:"expectedRevision"`
	Confirmed               bool   `json:"confirmed"`
	VersionRemovalConfirmed bool   `json:"versionRemovalConfirmed"`
}

func (l *listener) similarityJob(w http.ResponseWriter, r *http.Request) {
	if l.host.scanner == nil {
		problem(w, 503, "Production imaging unavailable")
		return
	}
	var input SimilarityJobCommand
	if !decode(w, r, &input) {
		return
	}
	action := input.Action
	if action == "" {
		action = "status"
	}
	switch action {
	case "status":
		l.host.similarityJobMu.Lock()
		state := l.host.similarityState
		if state.State == "" {
			state.State = "idle"
			state.Recipe = catalog.SimilarityRecipe
		}
		l.host.similarityJobMu.Unlock()
		reply(w, 200, state)
	case "cancel":
		l.host.similarityJobMu.Lock()
		if l.host.similarityCancel != nil {
			l.host.similarityCancel()
		}
		state := l.host.similarityState
		if state.State == "" {
			state.State = "idle"
			state.Recipe = catalog.SimilarityRecipe
		}
		l.host.similarityJobMu.Unlock()
		reply(w, 200, state)
	case "start":
		l.host.similarityJobMu.Lock()
		if l.host.similarityState.Running {
			state := l.host.similarityState
			l.host.similarityJobMu.Unlock()
			reply(w, 200, state)
			return
		}
		if !l.host.similarityMu.TryLock() {
			l.host.similarityJobMu.Unlock()
			problem(w, 409, "Another similarity analysis page is running")
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		totalPending, _ := l.host.store.SimilarityPendingCount(r.Context())
		l.host.similarityCancel = cancel
		l.host.similarityDone = done
		l.host.similarityState = SimilarityJobDTO{Running: true, State: "running", Total: totalPending, Recipe: catalog.SimilarityRecipe}
		state := l.host.similarityState
		l.host.similarityJobMu.Unlock()

		go func() {
			defer close(done)
			defer cancel()
			defer l.host.similarityMu.Unlock()
			var after catalog.ID
			var attempted, stored, failures, clusters, storedSinceRebuild int
			var lastFailure string
			var runErr error
			for {
				if err := ctx.Err(); err != nil {
					runErr = err
					break
				}
				page, err := l.host.scanner.AnalyzeSimilarity(ctx, scanning.SimilarityAnalysisRequest{After: after, Limit: scanning.SimilarityAnalysisMaxPage, Timeout: 60 * time.Second})
				attempted += page.Attempted
				stored += page.Stored
				storedSinceRebuild += page.Stored
				failures += len(page.Failures)
				if len(page.Failures) > 0 {
					lastFailure = page.Failures[len(page.Failures)-1].Error
				}
				// Periodically refresh clusters during large scans so users see
				// real cluster counts and can start reviewing before completion.
				if err == nil && storedSinceRebuild >= 1000 {
					if c, cerr := l.host.store.RebuildSimilarityClusters(ctx); cerr == nil {
						clusters = c
						storedSinceRebuild = 0
					}
				}
				l.host.similarityJobMu.Lock()
				l.host.similarityState.Attempted = attempted
				l.host.similarityState.Stored = stored
				l.host.similarityState.Failures = failures
				l.host.similarityState.LastFailure = lastFailure
				l.host.similarityState.Clusters = clusters
				if attempted > l.host.similarityState.Total {
					l.host.similarityState.Total = attempted
				}
				l.host.similarityJobMu.Unlock()
				l.host.Invalidate()
				if err != nil {
					runErr = err
					break
				}
				if !page.HasMore || page.NextCursor == after {
					break
				}
				after = page.NextCursor
			}
			if runErr == nil {
				clusters, runErr = l.host.store.RebuildSimilarityClusters(ctx)
			}
			l.host.similarityJobMu.Lock()
			l.host.similarityState.Running = false
			l.host.similarityState.Clusters = clusters
			switch {
			case errors.Is(runErr, context.Canceled):
				l.host.similarityState.State = "cancelled"
				l.host.similarityState.Error = ""
			case runErr != nil:
				l.host.similarityState.State = "failed"
				l.host.similarityState.Error = runErr.Error()
			default:
				l.host.similarityState.State = "completed"
				l.host.similarityState.Error = ""
			}
			l.host.similarityCancel = nil
			l.host.similarityJobMu.Unlock()
			l.host.Invalidate()
		}()
		reply(w, 200, state)
	default:
		problem(w, 400, "Action must be start, status, or cancel")
	}
}

func (l *listener) similarityClusters(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var input SimilarityClustersCommand
	if !decode(w, r, &input) {
		return
	}
	limit := input.Limit
	if limit == 0 {
		limit = 20
	}
	if input.Offset < 0 || limit < 1 || limit > 50 {
		problem(w, 400, "Valid offset and limit 1–50 required")
		return
	}
	if input.Kind != "" && input.Kind != "resized_recompressed" && input.Kind != "near_identical" {
		problem(w, 400, "Kind must be empty, resized_recompressed, or near_identical")
		return
	}
	var minBytes int64
	if input.MinBytes != "" {
		var parseErr error
		minBytes, parseErr = strconv.ParseInt(input.MinBytes, 10, 64)
		if parseErr != nil || minBytes < 0 {
			problem(w, 400, "Nonnegative minimum reclaimable byte size required")
			return
		}
	}
	if input.Rebuild {
		if _, err := l.host.store.RebuildSimilarityClusters(ctx); err != nil {
			l.jobProblem(w, err)
			return
		}
	}
	rev, err := l.host.store.CatalogRevision(ctx)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	clusters, summary, more, err := l.host.store.SimilarityClustersPage(ctx, catalog.SimilarityClusterQuery{
		Offset:              input.Offset,
		Limit:               limit,
		Kind:                input.Kind,
		ManagedOnly:         input.ManagedOnly,
		MinReclaimableBytes: minBytes,
		PathPrefix:          input.PathPrefix,
	})
	if err != nil {
		if errors.Is(err, catalog.ErrInvariant) {
			problem(w, 400, "Invalid similarity cluster filter")
			return
		}
		l.jobProblem(w, err)
		return
	}
	roots, err := l.host.store.AuthorizedRoots(ctx)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	names := map[catalog.ID]string{}
	for _, root := range roots {
		names[root.ID] = jobs.RootName(root)
	}
	out := SimilarityClustersDTO{
		Revision: strconv.FormatInt(rev, 10),
		Recipe:   catalog.SimilarityRecipe,
		Total:    summary.TotalClusters,
		More:     more,
		Summary: SimilarityClusterSummaryDTO{
			TotalClusters:             summary.TotalClusters,
			ResizedClusters:           summary.ResizedClusters,
			NearIdenticalClusters:     summary.NearIdenticalClusters,
			TotalReclaimableBytes:     strconv.FormatInt(summary.TotalReclaimableBytes, 10),
			ActionableManagedClusters: summary.ActionableManagedClusters,
			ActionableManagedBytes:    strconv.FormatInt(summary.ActionableManagedBytes, 10),
		},
		Clusters: make([]SimilarityClusterDTO, 0, len(clusters)),
	}
	for _, c := range clusters {
		if len(c.Members) < 2 {
			continue
		}
		dto := SimilarityClusterDTO{
			ClusterID:        strconv.FormatInt(c.ClusterID, 10),
			Kind:             c.Kind,
			MemberCount:      len(c.Members),
			MaxPixels:        strconv.FormatInt(c.MaxPixels, 10),
			ReclaimableBytes: strconv.FormatInt(c.ReclaimableBytes, 10),
			Members:          make([]SimilarityClusterMemberDTO, 0, len(c.Members)),
		}
		for _, m := range c.Members {
			dto.Members = append(dto.Members, SimilarityClusterMemberDTO{
				FileID:            string(m.File.ID),
				PhotoID:           string(m.File.PhotoID),
				VersionID:         string(m.Version),
				Version:           m.Number,
				Format:            m.Format,
				Role:              m.Role,
				Path:              m.File.RelativePath,
				RootID:            string(m.File.RootID),
				RootName:          names[m.File.RootID],
				RootKind:          m.RootKind,
				Bytes:             strconv.FormatInt(m.File.SizeBytes, 10),
				Width:             m.File.Extraction.Width,
				Height:            m.File.Extraction.Height,
				PixelArea:         strconv.FormatInt(m.PixelArea, 10),
				IsHighestRes:      m.IsHighestRes,
				SourceRevision:    scanning.SourceRevision(m.File),
				CandidateRevision: m.Revision,
				CaptureDate:       m.CaptureDate,
				Description:       m.Description,
				TagCount:          m.TagCount,
				AlbumCount:        m.AlbumCount,
				CommentCount:      m.CommentCount,
				HasLocation:       m.HasLocation,
				HasDescription:    m.HasDescription,
				HashDistance:      m.HashDistance,
				PixelDistance:     m.PixelDistance,
				MatchPercent:      m.MatchPercent,
			})
		}
		out.Clusters = append(out.Clusters, dto)
	}
	reply(w, 200, out)
}

func (l *listener) cleanupSimilar(w http.ResponseWriter, r *http.Request) {
	if l.host.operations == nil || l.host.jobs == nil {
		problem(w, 503, "Verified operations unavailable")
		return
	}
	var input SimilarCleanupCommand
	if !decode(w, r, &input) {
		return
	}
	id, err := uuid.Parse(input.RequestID)
	if err != nil || id.String() != input.RequestID || !input.Confirmed || !input.VersionRemovalConfirmed {
		problem(w, 400, "Canonical request ID and separate near-duplicate/version removal approval required")
		return
	}
	hash, err := digest(input)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if existing, err := l.host.store.Operation(r.Context(), input.RequestID); err == nil {
		if existing.RequestHash != hash {
			l.jobProblem(w, catalog.ErrConflict)
			return
		}
		reply(w, 200, operationDTO(existing))
		return
	} else if !errorsNotFound(err) {
		l.jobProblem(w, err)
		return
	}
	expected, err := jobRevision(input.ExpectedRevision)
	if err != nil {
		problem(w, http.StatusBadRequest, "Current catalog revision required")
		return
	}
	k, f, status, detail, err := resolveCleanupPair(r.Context(), l.host.store, input.Keeper, input.Remove, input.KeeperRevision, input.RemoveRevision, false)
	if err != nil {
		l.writePairProblem(w, status, detail, err)
		return
	}
	remove := f.ID
	destination, err := l.host.store.AuthorizedRoot(r.Context(), k.RootID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	src, err := l.host.store.AuthorizedRoot(r.Context(), f.RootID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	root := f.RootID
	item := catalog.OperationFile{
		SourceRoot:         &root,
		SourceRevision:     src.Revision,
		Source:             f.RelativePath,
		Signature:          f.Signature,
		SHA256:             f.SHA256,
		SourceFile:         &remove,
		SourceFileRevision: f.Revision,
		Destination:        k.RelativePath,
		Temporary:          catalog.OperationTemporary(k.RelativePath, input.RequestID, 1),
		Recovery:           path.Join(".piclib-recovery", input.RequestID, "similar", path.Base(f.RelativePath)),
		UndoRecovery:       path.Join(".piclib-recovery", input.RequestID, "unused"),
	}
	op, err := l.host.store.CreateOperation(r.Context(), catalog.Operation{
		ID:          input.RequestID,
		RequestHash: hash,
		Mode:        "move",
		Plan: catalog.OperationPlan{
			Destination: destination,
			Files:       []catalog.OperationFile{item},
			Cleanup:     &catalog.CleanupGuard{File: k, ByteCompare: false, AllowDifferentHash: true},
		},
	}, expected)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	l.host.jobs.Notify()
	l.host.Invalidate()
	reply(w, 200, operationDTO(op))
}
