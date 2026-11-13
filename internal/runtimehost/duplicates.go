package runtimehost

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/google/uuid"
	"piclib/internal/catalog"
	"piclib/internal/jobs"
	"piclib/internal/scanning"
	"piclib/internal/source"
)

type ExactGroupDTO struct {
	SHA256 string `json:"sha256"`
	Bytes  string `json:"bytes"`
	Copies int64  `json:"copies"`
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
}
type ExactPage struct {
	Revision string           `json:"revision"`
	Groups   []ExactGroupDTO  `json:"groups"`
	Members  []ExactMemberDTO `json:"members"`
	More     bool             `json:"more"`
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
	case "/api/v1/duplicates/compare":
		l.compareDuplicate(w, r)
	case "/api/v1/duplicates/merge":
		l.mergeDuplicate(w, r)
	case "/api/v1/duplicates/analyze":
		l.analyzeSimilarity(w, r)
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
	out := ExactPage{Revision: rev, Groups: []ExactGroupDTO{}, Members: []ExactMemberDTO{}}
	if input.SHA256 == "" {
		groups, err := l.host.store.ExactGroups(r.Context(), input.After, 50)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		for _, g := range groups {
			out.Groups = append(out.Groups, ExactGroupDTO{g.SHA256, strconv.FormatInt(g.Bytes, 10), g.Copies})
		}
		out.More = len(groups) == 50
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
			out.Members = append(out.Members, ExactMemberDTO{FileID: string(f.ID), PhotoID: string(f.PhotoID), VersionID: string(m.Version), Version: m.Number, Representation: string(f.RepresentationID), Role: m.Role, Format: f.Extraction.Format, Width: f.Extraction.Width, Height: f.Extraction.Height, Path: f.RelativePath, RootID: string(f.RootID), RootName: names[f.RootID], RootStatus: state, RootKind: kinds[f.RootID], Status: f.Status, SourceRevision: scanning.SourceRevision(f), Reasons: m.Reasons})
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
	item := catalog.OperationFile{SourceRoot: &root, SourceRevision: src.Revision, Source: f.RelativePath, Signature: f.Signature, SHA256: f.SHA256, SourceFile: &remove, SourceFileRevision: f.Revision, Destination: k.RelativePath,
		Temporary: catalog.OperationTemporary(k.RelativePath, input.RequestID, 1), Recovery: path.Join(".piclib-recovery", input.RequestID, "exact", path.Base(f.RelativePath)), UndoRecovery: path.Join(".piclib-recovery", input.RequestID, "unused")}
	op, err := l.host.store.CreateOperation(r.Context(), catalog.Operation{ID: input.RequestID, RequestHash: hash, Mode: "move", Plan: catalog.OperationPlan{Destination: destination, Files: []catalog.OperationFile{item}, Cleanup: &catalog.CleanupGuard{File: k, ByteCompare: input.ByteCompare}}}, expected)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	l.host.jobs.Notify()
	l.host.Invalidate()
	reply(w, 200, operationDTO(op))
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
