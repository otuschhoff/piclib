package runtimehost

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/source"
)

type ExactGroupDTO struct {
	SHA256           string `json:"sha256"`
	Bytes            string `json:"bytes"`
	Copies           int64  `json:"copies"`
	ReclaimableBytes string `json:"reclaimableBytes"`
	ManagedCopies    int64  `json:"managedCopies"`
	ActionableCopies int64  `json:"actionableCopies"`
}
type ExactSummaryDTO struct {
	TotalGroups            int64  `json:"totalGroups"`
	TotalExtraCopies       int64  `json:"totalExtraCopies"`
	TotalReclaimableBytes  string `json:"totalReclaimableBytes"`
	ActionableManagedBytes string `json:"actionableManagedBytes"`
}
type ExactMemberDTO struct {
	FileID         string   `json:"fileId"`
	PhotoID        string   `json:"photoId"`
	VersionID      string   `json:"versionId"`
	Version        int      `json:"version"`
	Representation string   `json:"representation"`
	Role           string   `json:"role"`
	Format         string   `json:"format"`
	Width          int      `json:"width"`
	Height         int      `json:"height"`
	Bytes          string   `json:"bytes"`
	CaptureDate    string   `json:"captureDate"`
	Description    string   `json:"description"`
	TagCount       int      `json:"tagCount"`
	AlbumCount     int      `json:"albumCount"`
	CommentCount   int      `json:"commentCount"`
	HasLocation    bool     `json:"hasLocation"`
	Path           string   `json:"path"`
	RootID         string   `json:"rootId"`
	RootName       string   `json:"rootName"`
	RootStatus     string   `json:"rootStatus"`
	RootKind       string   `json:"rootKind"`
	Status         string   `json:"status"`
	SourceRevision string   `json:"sourceRevision"`
	Reasons        []string `json:"reasons"`
}
type ExactCommand struct {
	After            string `json:"after"`
	SHA256           string `json:"sha256"`
	Offset           int    `json:"offset"`
	ExpectedRevision string `json:"expectedRevision"`
	Sort             string `json:"sort"`
	ManagedOnly      bool   `json:"managedOnly"`
	RootID           string `json:"rootId"`
	PathPrefix       string `json:"pathPrefix"`
	MinBytes         string `json:"minBytes"`
}
type ExactPage struct {
	Revision string           `json:"revision"`
	Summary  ExactSummaryDTO  `json:"summary"`
	Groups   []ExactGroupDTO  `json:"groups"`
	Members  []ExactMemberDTO `json:"members"`
	More     bool             `json:"more"`
}
type BatchCleanupPreviewCommand struct {
	Strategy                  string   `json:"strategy"`
	PreferredRootID           string   `json:"preferredRootId"`
	PreferredPrefix           string   `json:"preferredPrefix"`
	AllowVersionRemoval       bool     `json:"allowVersionRemoval"`
	ConsolidateNonConflicting bool     `json:"consolidateNonConflicting"`
	Hashes                    []string `json:"hashes"`
	Sort                      string   `json:"sort"`
	ManagedOnly               bool     `json:"managedOnly"`
	RootID                    string   `json:"rootId"`
	PathPrefix                string   `json:"pathPrefix"`
	MinBytes                  string   `json:"minBytes"`
	MaxGroups                 int      `json:"maxGroups"`
	MaxFiles                  int      `json:"maxFiles"`
}
type BatchCleanupItemDTO struct {
	SHA256               string `json:"sha256"`
	Bytes                string `json:"bytes"`
	Keeper               string `json:"keeper"`
	KeeperPath           string `json:"keeperPath"`
	KeeperRootName       string `json:"keeperRootName"`
	KeeperRevision       string `json:"keeperRevision"`
	Remove               string `json:"remove"`
	RemovePath           string `json:"removePath"`
	RemoveRootName       string `json:"removeRootName"`
	RemoveRevision       string `json:"removeRevision"`
	ConsolidationSummary string `json:"consolidationSummary"`
}
type BatchCleanupSkipDTO struct {
	SHA256   string `json:"sha256"`
	FileID   string `json:"fileId"`
	Path     string `json:"path"`
	RootName string `json:"rootName"`
	Reason   string `json:"reason"`
	Detail   string `json:"detail"`
}
type BatchCleanupPreviewDTO struct {
	Revision              string                `json:"revision"`
	Items                 []BatchCleanupItemDTO `json:"items"`
	Skipped               []BatchCleanupSkipDTO `json:"skipped"`
	TotalGroupsExamined   int                   `json:"totalGroupsExamined"`
	TotalReclaimableBytes string                `json:"totalReclaimableBytes"`
	Truncated             bool                  `json:"truncated"`
}
type BatchCleanupPairCommand struct {
	Keeper         string `json:"keeper"`
	KeeperRevision string `json:"keeperRevision"`
	Remove         string `json:"remove"`
	RemoveRevision string `json:"removeRevision"`
}
type BatchDuplicateCleanupCommand struct {
	RequestID                 string                    `json:"requestId"`
	ExpectedRevision          string                    `json:"expectedRevision"`
	Items                     []BatchCleanupPairCommand `json:"items"`
	ConsolidateNonConflicting bool                      `json:"consolidateNonConflicting"`
	SmartMerge                bool                      `json:"smartMerge"`
	Confirmed                 bool                      `json:"confirmed"`
	VersionRemovalConfirmed   bool                      `json:"versionRemovalConfirmed"`
	ByteCompare               bool                      `json:"byteCompare"`
}
type CloneDedupeOutcomeDTO struct {
	KeeperID string `json:"keeperId"`
	TargetID string `json:"targetId"`
	Path     string `json:"path"`
	Bytes    string `json:"bytes"`
	Status   string `json:"status"`
	Error    string `json:"error"`
}
type CloneDedupeDTO struct {
	ID             string                  `json:"id"`
	ClonedCount    int                     `json:"clonedCount"`
	FailedCount    int                     `json:"failedCount"`
	ReclaimedBytes string                  `json:"reclaimedBytes"`
	Items          []CloneDedupeOutcomeDTO `json:"items"`
}
type DuplicateCleanupCommand struct {
	RequestID               string `json:"requestId"`
	Keeper                  string `json:"keeper"`
	Remove                  string `json:"remove"`
	KeeperRevision          string `json:"keeperRevision"`
	RemoveRevision          string `json:"removeRevision"`
	ExpectedRevision        string `json:"expectedRevision"`
	Confirmed               bool   `json:"confirmed"`
	VersionRemovalConfirmed bool   `json:"versionRemovalConfirmed"`
	ByteCompare             bool   `json:"byteCompare"`
}
type DuplicateCompareCommand struct {
	SourceFile string `json:"sourceFile"`
	TargetFile string `json:"targetFile"`
}
type DuplicateComparison struct {
	Source MetadataResult `json:"source"`
	Target MetadataResult `json:"target"`
}
type DuplicateMergeCommand struct {
	Source         string   `json:"source"`
	Target         string   `json:"target"`
	SourceRevision string   `json:"sourceRevision"`
	TargetRevision string   `json:"targetRevision"`
	Values         []string `json:"values"`
	Confirmed      bool     `json:"confirmed"`
}

func reviewHash(value string) bool {
	data, err := hex.DecodeString(value)
	return err == nil && len(data) == 32 && hex.EncodeToString(data) == value
}

func (l *listener) duplicatesRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		problem(w, 405, "POST without queries required")
		return
	}
	switch r.URL.Path {
	case "/api/v1/duplicates/exact":
		l.exactDuplicates(w, r)
	case "/api/v1/duplicates/cleanup":
		l.cleanupDuplicate(w, r)
	case "/api/v1/duplicates/cleanup/preview":
		l.previewBatchCleanup(w, r)
	case "/api/v1/duplicates/cleanup/batch":
		l.batchCleanupDuplicates(w, r)
	case "/api/v1/duplicates/cleanup/clone":
		l.cloneDeduplicate(w, r)
	case "/api/v1/duplicates/compare":
		l.compareDuplicate(w, r)
	case "/api/v1/duplicates/merge":
		l.mergeDuplicate(w, r)
	case "/api/v1/duplicates/analyze":
		l.analyzeSimilarity(w, r)
	case "/api/v1/duplicates/analyze/job":
		l.similarityJob(w, r)
	case "/api/v1/duplicates/clusters":
		l.similarityClusters(w, r)
	case "/api/v1/duplicates/cleanup/similar":
		l.cleanupSimilar(w, r)
	case "/api/v1/duplicates/cleanup/similar/batch":
		l.batchCleanupSimilar(w, r)
	case "/api/v1/duplicates/candidates":
		l.similarityCandidates(w, r)
	case "/api/v1/duplicates/review":
		l.reviewSimilarity(w, r)
	default:
		problem(w, 404, "Duplicate review route not found")
	}
}

func (l *listener) exactDuplicates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	var input ExactCommand
	if !decode(w, r, &input) {
		return
	}
	if input.Offset < 0 || input.Offset > 10000000 || input.SHA256 != "" && !reviewHash(input.SHA256) || input.After != "" && !reviewHash(input.After) {
		problem(w, 400, "Canonical SHA-256 and a bounded nonnegative location offset required")
		return
	}
	revision, err := l.host.store.CatalogRevision(r.Context())
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	rev := strconv.FormatInt(revision, 10)
	if input.ExpectedRevision != "" && input.ExpectedRevision != rev {
		l.jobProblem(w, catalog.ErrConflict)
		return
	}
	out := ExactPage{
		Revision: rev,
		Summary:  ExactSummaryDTO{TotalReclaimableBytes: "0", ActionableManagedBytes: "0"},
		Groups:   []ExactGroupDTO{},
		Members:  []ExactMemberDTO{},
	}
	if input.SHA256 == "" {
		var rootID catalog.ID
		if input.RootID != "" {
			rootID, err = catalog.ParseID(input.RootID)
			if err != nil {
				problem(w, 400, "Invalid root ID")
				return
			}
		}
		var minBytes int64
		if input.MinBytes != "" {
			minBytes, err = strconv.ParseInt(input.MinBytes, 10, 64)
			if err != nil || minBytes < 0 {
				problem(w, 400, "Nonnegative minimum byte size required")
				return
			}
		}
		groups, summary, more, err := l.host.store.ExactGroupsPage(r.Context(), catalog.ExactGroupQuery{
			After:       input.After,
			Offset:      input.Offset,
			Limit:       50,
			Sort:        input.Sort,
			ManagedOnly: input.ManagedOnly,
			RootID:      rootID,
			PathPrefix:  input.PathPrefix,
			MinBytes:    minBytes,
		})
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		out.Summary = ExactSummaryDTO{
			TotalGroups:            summary.TotalGroups,
			TotalExtraCopies:       summary.TotalExtraCopies,
			TotalReclaimableBytes:  strconv.FormatInt(summary.TotalReclaimableBytes, 10),
			ActionableManagedBytes: strconv.FormatInt(summary.ActionableManagedBytes, 10),
		}
		for _, g := range groups {
			out.Groups = append(out.Groups, ExactGroupDTO{
				SHA256:           g.SHA256,
				Bytes:            strconv.FormatInt(g.Bytes, 10),
				Copies:           g.Copies,
				ReclaimableBytes: strconv.FormatInt(g.ReclaimableBytes, 10),
				ManagedCopies:    g.ManagedCopies,
				ActionableCopies: g.ActionableCopies,
			})
		}
		out.More = more
	} else {
		members, err := l.host.store.ExactMembers(r.Context(), input.SHA256, input.Offset, 100)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		roots, err := l.host.store.AuthorizedRoots(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		names, states, kinds := map[catalog.ID]string{}, map[catalog.ID]string{}, map[catalog.ID]string{}
		needed := map[catalog.ID]bool{}
		for _, member := range members {
			needed[member.File.RootID] = true
		}
		for _, root := range roots {
			if !needed[root.ID] {
				continue
			}
			names[root.ID] = jobs.RootName(root)
			kinds[root.ID] = root.Kind
			state := "revoked"
			if root.Active {
				state = "available"
				if err := root.Source.Available(); err != nil {
					state = source.Classify(err).Code
				}
			}
			states[root.ID] = state
		}
		for _, m := range members {
			f := m.File
			state := states[f.RootID]
			if state == "" {
				state = "not-authorized"
			}
			out.Members = append(out.Members, ExactMemberDTO{FileID: string(f.ID), PhotoID: string(f.PhotoID), VersionID: string(m.Version), Version: m.Number, Representation: string(f.RepresentationID), Role: m.Role, Format: f.Extraction.Format, Width: f.Extraction.Width, Height: f.Extraction.Height, Bytes: strconv.FormatInt(f.SizeBytes, 10), CaptureDate: m.CaptureDate, Description: m.Description, TagCount: m.TagCount, AlbumCount: m.AlbumCount, CommentCount: m.CommentCount, HasLocation: m.HasLocation, Path: f.RelativePath, RootID: string(f.RootID), RootName: names[f.RootID], RootStatus: state, RootKind: kinds[f.RootID], Status: f.Status, SourceRevision: scanning.SourceRevision(f), Reasons: m.Reasons})
		}
		out.More = len(members) == 100
	}
	current, err := l.host.store.CatalogRevision(r.Context())
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if current != revision {
		l.jobProblem(w, catalog.ErrConflict)
		return
	}
	reply(w, 200, out)
}

func (l *listener) cleanupDuplicate(w http.ResponseWriter, r *http.Request) {
	if l.host.operations == nil || l.host.jobs == nil {
		problem(w, 503, "Verified operations unavailable")
		return
	}
	var input DuplicateCleanupCommand
	if !decode(w, r, &input) {
		return
	}
	id, err := uuid.Parse(input.RequestID)
	if err != nil || id.String() != input.RequestID || !input.Confirmed || !input.VersionRemovalConfirmed {
		problem(w, 400, "Canonical request ID and separate exact-file/version removal approval required")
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
	keeper, err := catalog.ParseID(input.Keeper)
	if err != nil {
		problem(w, 400, "Invalid keeper ID")
		return
	}
	remove, err := catalog.ParseID(input.Remove)
	if err != nil || remove == keeper {
		problem(w, 400, "Choose two distinct exact files")
		return
	}
	expected, err := jobRevision(input.ExpectedRevision)
	if err != nil {
		problem(w, 400, "Current catalog revision required")
		return
	}
	k, err := l.host.store.ObservedFile(r.Context(), keeper)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	f, err := l.host.store.ObservedFile(r.Context(), remove)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if k.Status != "present" || f.Status != "present" || k.SHA256 != f.SHA256 || k.SizeBytes != f.SizeBytes || scanning.SourceRevision(k) != input.KeeperRevision || scanning.SourceRevision(f) != input.RemoveRevision {
		l.jobProblem(w, catalog.ErrConflict)
		return
	}
	if source.SameObject(k.Signature, f.Signature) {
		problemCode(w, 409, "shared_inode", "These locations are hard links to one physical file; choose an independent keeper. No paths were moved.")
		return
	}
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
		SourceRoot: &root, SourceRevision: src.Revision, Source: f.RelativePath, Signature: f.Signature, SHA256: f.SHA256, SourceFile: &remove, SourceFileRevision: f.Revision, Destination: k.RelativePath,
		Temporary: catalog.OperationTemporary(k.RelativePath, input.RequestID, 1), Recovery: path.Join(".piclib-recovery", input.RequestID, "exact", path.Base(f.RelativePath)), UndoRecovery: path.Join(".piclib-recovery", input.RequestID, "unused"),
	}
	op, err := l.host.store.CreateOperation(r.Context(), catalog.Operation{ID: input.RequestID, RequestHash: hash, Mode: "move", Plan: catalog.OperationPlan{Destination: destination, Files: []catalog.OperationFile{item}, Cleanup: &catalog.CleanupGuard{File: k, ByteCompare: input.ByteCompare}}}, expected)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	l.host.jobs.Notify()
	l.host.Invalidate()
	reply(w, 200, operationDTO(op))
}

func (l *listener) previewBatchCleanup(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	var input BatchCleanupPreviewCommand
	if !decode(w, r, &input) {
		return
	}
	var rootID, prefRootID catalog.ID
	var err error
	if input.RootID != "" {
		rootID, err = catalog.ParseID(input.RootID)
		if err != nil {
			problem(w, 400, "Invalid root ID")
			return
		}
	}
	if input.PreferredRootID != "" {
		prefRootID, err = catalog.ParseID(input.PreferredRootID)
		if err != nil {
			problem(w, 400, "Invalid preferred root ID")
			return
		}
	}
	var minBytes int64
	if input.MinBytes != "" {
		minBytes, err = strconv.ParseInt(input.MinBytes, 10, 64)
		if err != nil || minBytes < 0 {
			problem(w, 400, "Nonnegative minimum byte size required")
			return
		}
	}
	for _, h := range input.Hashes {
		if !reviewHash(h) {
			problem(w, 400, "Canonical SHA-256 hashes required")
			return
		}
	}
	preview, err := l.host.store.PreviewBatchExactCleanup(r.Context(), catalog.BatchCleanupRule{
		Strategy:                  input.Strategy,
		PreferredRootID:           prefRootID,
		PreferredPrefix:           input.PreferredPrefix,
		AllowVersionRemoval:       input.AllowVersionRemoval,
		ConsolidateNonConflicting: input.ConsolidateNonConflicting,
		Hashes:                    input.Hashes,
		Query: catalog.ExactGroupQuery{
			Sort:        input.Sort,
			ManagedOnly: input.ManagedOnly,
			RootID:      rootID,
			PathPrefix:  input.PathPrefix,
			MinBytes:    minBytes,
		},
		MaxGroups: input.MaxGroups,
		MaxFiles:  input.MaxFiles,
	})
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	roots, err := l.host.store.AuthorizedRoots(r.Context())
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	names := map[catalog.ID]string{}
	for _, root := range roots {
		names[root.ID] = jobs.RootName(root)
	}
	out := BatchCleanupPreviewDTO{
		Revision:              strconv.FormatInt(preview.CatalogRevision, 10),
		Items:                 make([]BatchCleanupItemDTO, 0, len(preview.Items)),
		Skipped:               make([]BatchCleanupSkipDTO, 0, len(preview.Skipped)),
		TotalGroupsExamined:   preview.TotalGroupsExamined,
		TotalReclaimableBytes: strconv.FormatInt(preview.TotalReclaimableBytes, 10),
		Truncated:             preview.Truncated,
	}
	for _, item := range preview.Items {
		out.Items = append(out.Items, BatchCleanupItemDTO{
			SHA256:               item.SHA256,
			Bytes:                strconv.FormatInt(item.Bytes, 10),
			Keeper:               string(item.Keeper.File.ID),
			KeeperPath:           item.Keeper.File.RelativePath,
			KeeperRootName:       names[item.Keeper.File.RootID],
			KeeperRevision:       scanning.SourceRevision(item.Keeper.File),
			Remove:               string(item.Remove.File.ID),
			RemovePath:           item.Remove.File.RelativePath,
			RemoveRootName:       names[item.Remove.File.RootID],
			RemoveRevision:       scanning.SourceRevision(item.Remove.File),
			ConsolidationSummary: item.ConsolidationSummary,
		})
	}
	for _, skip := range preview.Skipped {
		out.Skipped = append(out.Skipped, BatchCleanupSkipDTO{
			SHA256:   skip.SHA256,
			FileID:   string(skip.File.File.ID),
			Path:     skip.File.File.RelativePath,
			RootName: names[skip.File.File.RootID],
			Reason:   skip.Reason,
			Detail:   skip.Detail,
		})
	}
	reply(w, 200, out)
}

var errSharedInode = errors.New("shared_inode")

func (l *listener) writePairProblem(w http.ResponseWriter, status int, detail string, err error) {
	switch {
	case errors.Is(err, errSharedInode):
		problemCode(w, http.StatusConflict, "shared_inode", detail)
	case status != 0:
		problem(w, status, detail)
	default:
		l.jobProblem(w, err)
	}
}

func resolveCleanupPair(ctx context.Context, store *catalog.Store, keeperRaw, removeRaw, kRev, rRev string, requireEqualHash bool) (catalog.ObservedFile, catalog.ObservedFile, int, string, error) {
	keeperID, err := catalog.ParseID(keeperRaw)
	if err != nil {
		return catalog.ObservedFile{}, catalog.ObservedFile{}, http.StatusBadRequest, "Invalid keeper ID", err
	}
	removeID, err := catalog.ParseID(removeRaw)
	if err != nil || removeID == keeperID {
		return catalog.ObservedFile{}, catalog.ObservedFile{}, http.StatusBadRequest, "Choose two distinct files for every pair", catalog.ErrInvariant
	}
	k, err := store.ObservedFile(ctx, keeperID)
	if err != nil {
		return catalog.ObservedFile{}, catalog.ObservedFile{}, 0, "", err
	}
	f, err := store.ObservedFile(ctx, removeID)
	if err != nil {
		return catalog.ObservedFile{}, catalog.ObservedFile{}, 0, "", err
	}
	if k.Status != "present" || f.Status != "present" || scanning.SourceRevision(k) != kRev || scanning.SourceRevision(f) != rRev {
		return catalog.ObservedFile{}, catalog.ObservedFile{}, 0, "", catalog.ErrConflict
	}
	if requireEqualHash && (k.SHA256 != f.SHA256 || k.SizeBytes != f.SizeBytes) {
		return catalog.ObservedFile{}, catalog.ObservedFile{}, 0, "", catalog.ErrConflict
	}
	if source.SameObject(k.Signature, f.Signature) {
		return catalog.ObservedFile{}, catalog.ObservedFile{}, http.StatusConflict, "These locations are hard links to one physical file; choose an independent keeper. No paths were moved.", errSharedInode
	}
	return k, f, 0, "", nil
}

func consolidateBatchPairs(ctx context.Context, store *catalog.Store, files []catalog.OperationFile, cleanupItems []catalog.CleanupItem, expected int64, skipConflicts bool) (int64, error) {
	currentRev, err := store.CatalogRevision(ctx)
	if err != nil {
		return 0, err
	}
	if currentRev != expected {
		return 0, catalog.ErrConflict
	}
	// Pre-check write authority on every retired file's managed root before
	// committing any metadata consolidations so a rejected batch leaves no
	// partial metadata edits behind.
	checkedRoots := map[catalog.ID]bool{}
	for _, f := range files {
		if f.SourceRoot == nil || checkedRoots[*f.SourceRoot] {
			continue
		}
		if _, err := store.CheckRootWriteAuthority(ctx, *f.SourceRoot); err != nil {
			return 0, err
		}
		checkedRoots[*f.SourceRoot] = true
	}
	type photoPair struct{ from, to catalog.ID }
	seenPairs := map[photoPair]bool{}
	var pairsToConsolidate []photoPair
	for i, f := range files {
		if f.SourceFile == nil {
			continue
		}
		obs, err := store.ObservedFile(ctx, *f.SourceFile)
		if err != nil {
			return 0, err
		}
		fromPhoto, toPhoto := obs.PhotoID, cleanupItems[i].File.PhotoID
		if fromPhoto == toPhoto {
			continue
		}
		p := photoPair{from: fromPhoto, to: toPhoto}
		if seenPairs[p] {
			continue
		}
		seenPairs[p] = true
		analysis, err := store.AnalyzeDuplicateMetadata(ctx, fromPhoto, toPhoto)
		if err != nil {
			return 0, err
		}
		if analysis.Status == catalog.ConsolidationConflict {
			if skipConflicts {
				// For explicitly human-reviewed duplicate pairs (exact or similar),
				// still smart-merge every non-conflicting field (proper name over
				// placeholder, tags, albums, comments, missing GPS/date/rating,
				// privacy) while preserving the keeper's conflicting scalar values.
				pairsToConsolidate = append(pairsToConsolidate, p)
				continue
			}
			return 0, catalog.ErrConflict
		}
		if analysis.Status == catalog.ConsolidationAuto {
			pairsToConsolidate = append(pairsToConsolidate, p)
		}
	}
	for _, p := range pairsToConsolidate {
		fromPhoto, err := store.Photo(ctx, p.from)
		if err != nil {
			return 0, err
		}
		toPhoto, err := store.Photo(ctx, p.to)
		if err != nil {
			return 0, err
		}
		if skipConflicts {
			if _, err := store.ConsolidateDuplicatePhotoSmart(ctx, p.from, p.to, fromPhoto.Revision, toPhoto.Revision); err != nil {
				return 0, err
			}
		} else {
			if _, err := store.ConsolidateDuplicatePhoto(ctx, p.from, p.to, fromPhoto.Revision, toPhoto.Revision); err != nil {
				return 0, err
			}
		}
	}
	if len(pairsToConsolidate) == 0 {
		return expected, nil
	}
	return store.CatalogRevision(ctx)
}

func (l *listener) batchCleanupDuplicates(w http.ResponseWriter, r *http.Request) {
	l.executeBatchCleanup(w, r, true)
}

func (l *listener) batchCleanupSimilar(w http.ResponseWriter, r *http.Request) {
	l.executeBatchCleanup(w, r, false)
}

func (l *listener) executeBatchCleanup(w http.ResponseWriter, r *http.Request, requireSameHash bool) {
	if l.host.operations == nil || l.host.jobs == nil {
		problem(w, http.StatusServiceUnavailable, "Verified operations unavailable")
		return
	}
	var input BatchDuplicateCleanupCommand
	if !decode(w, r, &input) {
		return
	}
	id, err := uuid.Parse(input.RequestID)
	if err != nil || id.String() != input.RequestID || !input.Confirmed || !input.VersionRemovalConfirmed {
		problem(w, http.StatusBadRequest, "Canonical request ID and separate file/version removal approval required")
		return
	}
	maxPairs := 1000
	if !requireSameHash {
		maxPairs = 500
	}
	if len(input.Items) < 1 || len(input.Items) > maxPairs {
		problem(w, http.StatusBadRequest, fmt.Sprintf("Between 1 and %d duplicate pairs required", maxPairs))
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
		reply(w, http.StatusOK, operationDTO(existing))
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
	files := make([]catalog.OperationFile, 0, len(input.Items))
	cleanupItems := make([]catalog.CleanupItem, 0, len(input.Items))
	rootCache := map[catalog.ID]catalog.AuthorizedRoot{}
	loadRoot := func(rid catalog.ID) (catalog.AuthorizedRoot, error) {
		if root, ok := rootCache[rid]; ok {
			return root, nil
		}
		root, err := l.host.store.AuthorizedRoot(r.Context(), rid)
		if err != nil {
			return catalog.AuthorizedRoot{}, err
		}
		rootCache[rid] = root
		return root, nil
	}
	retiredIDs := map[catalog.ID]bool{}
	keeperIDs := map[catalog.ID]bool{}
	recoveryBucket := "exact"
	if !requireSameHash {
		recoveryBucket = "similar"
	}
	for i, pair := range input.Items {
		k, f, status, detail, err := resolveCleanupPair(r.Context(), l.host.store, pair.Keeper, pair.Remove, pair.KeeperRevision, pair.RemoveRevision, requireSameHash)
		if err != nil {
			l.writePairProblem(w, status, detail, err)
			return
		}
		if retiredIDs[f.ID] {
			problem(w, http.StatusBadRequest, "Duplicate removed file ID in batch")
			return
		}
		retiredIDs[f.ID] = true
		keeperIDs[k.ID] = true
		kRoot, err := loadRoot(k.RootID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		srcRoot, err := loadRoot(f.RootID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		ordinal := i + 1
		root := f.RootID
		rem := f.ID
		files = append(files, catalog.OperationFile{
			SourceRoot:         &root,
			SourceRevision:     srcRoot.Revision,
			Source:             f.RelativePath,
			Signature:          f.Signature,
			SHA256:             f.SHA256,
			SourceFile:         &rem,
			SourceFileRevision: f.Revision,
			Destination:        k.RelativePath,
			Temporary:          catalog.OperationTemporary(k.RelativePath, input.RequestID, ordinal),
			Recovery:           path.Join(".piclib-recovery", input.RequestID, recoveryBucket, fmt.Sprintf("%04d-%s", ordinal, path.Base(f.RelativePath))),
			UndoRecovery:       path.Join(".piclib-recovery", input.RequestID, "unused"),
		})
		cleanupItems = append(cleanupItems, catalog.CleanupItem{File: k, Root: kRoot})
	}
	for kid := range keeperIDs {
		if retiredIDs[kid] {
			problem(w, http.StatusBadRequest, "A keeper file cannot also be retired in the same batch")
			return
		}
	}
	if input.ConsolidateNonConflicting {
		expected, err = consolidateBatchPairs(r.Context(), l.host.store, files, cleanupItems, expected, input.SmartMerge || !requireSameHash)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
	}
	op, err := l.host.store.CreateOperation(r.Context(), catalog.Operation{
		ID:          input.RequestID,
		RequestHash: hash,
		Mode:        "move",
		Plan: catalog.OperationPlan{
			Destination: cleanupItems[0].Root,
			Files:       files,
			Cleanup: &catalog.CleanupGuard{
				File:               cleanupItems[0].File,
				Items:              cleanupItems,
				ByteCompare:        requireSameHash && input.ByteCompare,
				AllowDifferentHash: !requireSameHash,
			},
		},
	}, expected)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	l.host.jobs.Notify()
	l.host.Invalidate()
	reply(w, http.StatusOK, operationDTO(op))
}

func (l *listener) cloneDeduplicate(w http.ResponseWriter, r *http.Request) {
	if l.host.operations == nil {
		problem(w, http.StatusServiceUnavailable, "Verified operations unavailable")
		return
	}
	var input BatchDuplicateCleanupCommand
	if !decode(w, r, &input) {
		return
	}
	id, err := uuid.Parse(input.RequestID)
	if err != nil || id.String() != input.RequestID || !input.Confirmed {
		problem(w, http.StatusBadRequest, "Canonical request ID and explicit clone-deduplication confirmation required")
		return
	}
	if len(input.Items) < 1 || len(input.Items) > 1000 {
		problem(w, http.StatusBadRequest, "Between 1 and 1000 exact duplicate pairs required")
		return
	}
	hash, err := digest(input)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if priorHash, priorJSON, err := l.host.store.CloneDedupeRecord(r.Context(), input.RequestID); err == nil {
		if priorHash != hash {
			l.jobProblem(w, catalog.ErrConflict)
			return
		}
		var cached CloneDedupeDTO
		if err := json.Unmarshal([]byte(priorJSON), &cached); err != nil {
			l.jobProblem(w, err)
			return
		}
		reply(w, http.StatusOK, cached)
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
	currentRev, err := l.host.store.CatalogRevision(r.Context())
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if currentRev != expected {
		l.jobProblem(w, catalog.ErrConflict)
		return
	}
	pairs := make([]operations.CloneDedupePair, 0, len(input.Items))
	seenTargets := map[catalog.ID]bool{}
	for _, item := range input.Items {
		k, f, status, detail, err := resolveCleanupPair(r.Context(), l.host.store, item.Keeper, item.Remove, item.KeeperRevision, item.RemoveRevision, true)
		if err != nil {
			l.writePairProblem(w, status, detail, err)
			return
		}
		if seenTargets[f.ID] {
			problem(w, http.StatusBadRequest, "Duplicate target file ID in clone batch")
			return
		}
		seenTargets[f.ID] = true
		pairs = append(pairs, operations.CloneDedupePair{Keeper: k, Target: f})
	}
	res, err := l.host.operations.CloneDeduplicate(r.Context(), operations.CloneDedupeRequest{
		RequestID:   input.RequestID,
		Items:       pairs,
		ByteCompare: input.ByteCompare,
	})
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	out := CloneDedupeDTO{
		ID:             res.ID,
		ClonedCount:    res.ClonedCount,
		FailedCount:    res.FailedCount,
		ReclaimedBytes: strconv.FormatInt(res.ReclaimedBytes, 10),
		Items:          make([]CloneDedupeOutcomeDTO, 0, len(res.Items)),
	}
	for _, it := range res.Items {
		out.Items = append(out.Items, CloneDedupeOutcomeDTO{
			KeeperID: it.KeeperID,
			TargetID: it.TargetID,
			Path:     it.Path,
			Bytes:    strconv.FormatInt(it.Bytes, 10),
			Status:   it.Status,
			Error:    it.Error,
		})
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if err := l.host.store.SaveCloneDedupe(r.Context(), out.ID, hash, res.ReclaimedBytes, out.ClonedCount, out.FailedCount, string(encoded)); err != nil {
		l.jobProblem(w, err)
		return
	}
	l.host.Invalidate()
	reply(w, http.StatusOK, out)
}

func (l *listener) compareDuplicate(w http.ResponseWriter, r *http.Request) {
	var input DuplicateCompareCommand
	if !decode(w, r, &input) {
		return
	}
	a, err := catalog.ParseID(input.SourceFile)
	if err != nil {
		problem(w, 400, "Invalid source file")
		return
	}
	b, err := catalog.ParseID(input.TargetFile)
	if err != nil {
		problem(w, 400, "Invalid target file")
		return
	}
	from, err := l.host.store.ObservedFile(r.Context(), a)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	to, err := l.host.store.ObservedFile(r.Context(), b)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	fm, err := l.host.store.PhotoMetadata(r.Context(), from.PhotoID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	tm, err := l.host.store.PhotoMetadata(r.Context(), to.PhotoID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if fm.CatalogRevision != tm.CatalogRevision {
		l.jobProblem(w, catalog.ErrConflict)
		return
	}
	reply(w, 200, DuplicateComparison{metadataDTO(fm), metadataDTO(tm)})
}

func (l *listener) mergeDuplicate(w http.ResponseWriter, r *http.Request) {
	var input DuplicateMergeCommand
	if !decode(w, r, &input) {
		return
	}
	if !input.Confirmed || len(input.Values) < 1 || len(input.Values) > 5 || input.Source == input.Target {
		problem(w, 400, "Explicit metadata merge approval required")
		return
	}
	a, err := catalog.ParseID(input.Source)
	if err != nil {
		problem(w, 400, "Invalid source photo")
		return
	}
	b, err := catalog.ParseID(input.Target)
	if err != nil {
		problem(w, 400, "Invalid target photo")
		return
	}
	ar, err := jobRevision(input.SourceRevision)
	if err != nil {
		problem(w, 400, "Invalid source revision")
		return
	}
	br, err := jobRevision(input.TargetRevision)
	if err != nil {
		problem(w, 400, "Invalid target revision")
		return
	}
	ids := []int64{}
	for _, text := range input.Values {
		id, err := strconv.ParseInt(text, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != text {
			problem(w, 400, "Invalid metadata value ID")
			return
		}
		ids = append(ids, id)
	}
	if err := l.host.store.MergeDuplicateMetadata(r.Context(), a, b, ar, br, ids); err != nil {
		if errors.Is(err, catalog.ErrInvalidMetadata) || errors.Is(err, catalog.ErrInvariant) {
			problem(w, 400, "Selected source metadata is invalid or unsupported; resolve it in Metadata before merging")
		} else {
			l.jobProblem(w, err)
		}
		return
	}
	l.host.Invalidate()
	reply(w, 200, OK{true})
}
