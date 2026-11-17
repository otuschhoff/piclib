package runtimehost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"piclib/internal/catalog"
	"piclib/internal/operations"
)

type WriteApprovalCommand struct {
	RootID           string `json:"rootId"`
	ExpectedRevision string `json:"expectedRevision"`
	Approved         bool   `json:"approved"`
}
type OperationRootDTO struct {
	Root          RootDTO `json:"root"`
	WriteApproved bool    `json:"writeApproved"`
}
type OperationRoots struct {
	Roots []OperationRootDTO `json:"roots"`
}
type OrganizationApplyCommand struct {
	Preview   OrganizationCommand `json:"preview"`
	RequestID string              `json:"requestId"`
	Mode      string              `json:"mode"`
	Confirmed bool                `json:"confirmed"`
}
type OperationDTO struct {
	ID        string `json:"id"`
	JobID     string `json:"jobId"`
	Mode      string `json:"mode"`
	State     string `json:"state"`
	JobState  string `json:"jobState"`
	Processed int64  `json:"processed"`
	Total     int64  `json:"total"`
	Error     string `json:"error"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}
type OperationList struct {
	Operations []OperationDTO `json:"operations"`
	Recovery   RecoveryDTO    `json:"recovery"`
}
type RecoveryDTO struct {
	TrackedBytes          string `json:"trackedBytes"`
	EligibleBytes         string `json:"eligibleBytes"`
	StagingReservedBytes  string `json:"stagingReservedBytes"`
	StagingCommittedBytes string `json:"stagingCommittedBytes"`
}
type OperationCommand struct {
	ID        string `json:"id"`
	Confirmed bool   `json:"confirmed"`
}
type OperationItemDTO struct {
	Ordinal     int64  `json:"ordinal"`
	SourceFile  string `json:"sourceFile"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	State       string `json:"state"`
	Error       string `json:"error"`
	Reuse       bool   `json:"reuse"`
	Sidecar     bool   `json:"sidecar"`
}
type OperationItemsDTO struct {
	ID    string             `json:"id"`
	Items []OperationItemDTO `json:"items"`
}

func (h *Host) SetOperations(engine *operations.Engine) { h.operations = engine }
func operationDTO(op catalog.Operation) OperationDTO {
	job := ""
	if op.Job != nil {
		job = string(*op.Job)
	}
	mode := op.Mode
	if op.Plan.Migration != "" {
		mode = "migration-copy"
	}
	if op.Plan.Cleanup != nil && mode != "undo" {
		mode = "exact-cleanup"
	}
	if op.Plan.Metadata != nil {
		mode = "metadata-sync"
		if op.Mode == "undo" {
			mode = "metadata-sync-undo"
		}
	}
	return OperationDTO{ID: op.ID, JobID: job, Mode: mode, State: op.State, JobState: op.JobState, Processed: op.Processed, Total: op.Total, Error: op.Error, CreatedAt: op.CreatedAt, UpdatedAt: op.UpdatedAt}
}
func (l *listener) operationsRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.operations == nil || l.host.jobs == nil {
		problem(w, 503, "Verified file operations unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Operation queries unsupported")
		return
	}
	store := l.host.store
	switch r.URL.Path {
	case "/api/v1/operations/roots":
		if r.Method != "GET" {
			problem(w, 405, "GET required")
			return
		}
		roots, err := store.AuthorizedRoots(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		out := OperationRoots{Roots: []OperationRootDTO{}}
		for _, root := range roots {
			approved, err := store.WriteApproved(r.Context(), root)
			if err != nil {
				l.jobProblem(w, err)
				return
			}
			dto, err := l.rootDTO(r, root)
			if err != nil {
				l.jobProblem(w, err)
				return
			}
			out.Roots = append(out.Roots, OperationRootDTO{dto, approved})
		}
		reply(w, 200, out)
	case "/api/v1/operations/approval":
		if r.Method != "POST" {
			problem(w, 405, "POST required")
			return
		}
		var input WriteApprovalCommand
		if !decode(w, r, &input) {
			return
		}
		root, err := catalog.ParseID(input.RootID)
		if err != nil {
			problem(w, 400, "Invalid root")
			return
		}
		revision, err := jobRevision(input.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Invalid root revision")
			return
		}
		if err := store.SetWriteAuthority(r.Context(), root, revision, input.Approved); err != nil {
			l.jobProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, OK{true})
	case "/api/v1/operations":
		if r.Method != "GET" {
			problem(w, 405, "GET required")
			return
		}
		ops, err := store.Operations(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		out := OperationList{Operations: []OperationDTO{}}
		summary, err := store.RecoverySummary(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		out.Recovery = RecoveryDTO{strconv.FormatInt(summary.TrackedBytes, 10), strconv.FormatInt(summary.EligibleBytes, 10), strconv.FormatInt(summary.StagingReservedBytes, 10), strconv.FormatInt(summary.StagingCommittedBytes, 10)}
		for _, op := range ops {
			out.Operations = append(out.Operations, operationDTO(op))
		}
		reply(w, 200, out)
	case "/api/v1/operations/undo":
		if r.Method != "POST" {
			problem(w, 405, "POST required")
			return
		}
		var input OperationCommand
		if !decode(w, r, &input) {
			return
		}
		if !input.Confirmed {
			problem(w, 400, "Explicit conditional undo confirmation required")
			return
		}
		op, err := store.QueueOperationUndo(r.Context(), input.ID)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.jobs.Notify()
		reply(w, 200, operationDTO(op))
	default:
		tail := strings.TrimPrefix(r.URL.Path, "/api/v1/operations/")
		parts := strings.Split(tail, "/")
		if r.Method != "GET" || len(parts) != 2 || parts[1] != "manifest" && parts[1] != "items" {
			problem(w, 404, "Operation route not found")
			return
		}
		op, err := store.Operation(r.Context(), parts[0])
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		entries, err := store.OperationEntries(r.Context(), op.ID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if parts[1] == "items" {
			out := OperationItemsDTO{ID: op.ID, Items: []OperationItemDTO{}}
			for _, entry := range entries {
				if entry.Ordinal < 1 || entry.Ordinal > len(op.Plan.Files) {
					l.jobProblem(w, catalog.ErrInvariant)
					return
				}
				file := op.Plan.Files[entry.Ordinal-1]
				sourceFile := ""
				if file.SourceFile != nil {
					sourceFile = string(*file.SourceFile)
				}
				out.Items = append(out.Items, OperationItemDTO{Ordinal: int64(entry.Ordinal), SourceFile: sourceFile, Source: file.Source, Destination: file.Destination, State: entry.State, Error: entry.Error, Reuse: file.Reuse, Sidecar: file.Sidecar})
			}
			reply(w, 200, out)
			return
		}
		reply(w, 200, struct {
			Operation catalog.Operation
			Entries   []catalog.OperationEntry
		}{op, entries})
	}
}
func operationPaths(f *catalog.OperationFile, id string, ordinal int) {
	if f.OriginalName == "" {
		f.OriginalName = f.Source
	}
	f.Temporary = catalog.OperationTemporary(f.Destination, id, ordinal)
	suffix := strconv.Itoa(ordinal) + "-" + path.Base(f.Source)
	f.Recovery = ".piclib-recovery/" + id + "/source/" + suffix
	f.UndoRecovery = ".piclib-recovery/" + id + "/undo/" + suffix
}
func (l *listener) applyOrganization(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if l.host.operations == nil || l.host.jobs == nil {
		problem(w, 503, "Verified file operations unavailable")
		return
	}
	var command OrganizationApplyCommand
	if !decode(w, r, &command) {
		return
	}
	if a, ok := catalog.ContextAuthority(r.Context()); ok && a.Principal.Role != "owner" && command.Mode != "copy" {
		problemCode(w, 403, "forbidden", "Only the owner may move originals")
		return
	}
	id, err := uuid.Parse(command.RequestID)
	if err != nil || id.String() != command.RequestID || !command.Confirmed || (command.Mode != "copy" && command.Mode != "move") {
		problem(w, 400, "Canonical request UUID, copy/move mode and explicit confirmation required")
		return
	}
	intent, err := digest(command)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if err := l.host.store.ResourceRequestAccess(r.Context(), "operation", command.RequestID); err != nil {
		l.jobProblem(w, err)
		return
	}
	existing, err := l.host.store.Operation(r.Context(), command.RequestID)
	if err == nil {
		if existing.RequestHash != intent {
			problem(w, 409, "Request UUID was already used for a different operation")
			return
		}
		reply(w, 200, operationDTO(existing))
		return
	}
	if !errors.Is(err, catalog.ErrNotFound) {
		l.jobProblem(w, err)
		return
	}
	input := command.Preview
	token, err := l.host.parsePlan(input.Token)
	if err != nil {
		problem(w, 409, "Preview expired or invalid; generate a new preview")
		return
	}
	input.Token = ""
	slices.Sort(input.Photos)
	slices.Sort(input.Files)
	hash, err := digest(input)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	sessionHash, _ := digest(session.token)
	if hash != token.Request || sessionHash != token.Session {
		problem(w, 409, "Approval does not match preview/session")
		return
	}
	root, err := catalog.ParseID(input.RootID)
	if err != nil {
		problem(w, 400, "Invalid root")
		return
	}
	ids := []catalog.ID{}
	for _, text := range input.Photos {
		id, err := catalog.ParseID(text)
		if err != nil {
			problem(w, 400, "Invalid photo")
			return
		}
		ids = append(ids, id)
	}
	if len(ids) < 1 || len(ids) > 100 {
		problem(w, 400, "Select 1-100 photos")
		return
	}
	select {
	case l.host.planSlots <- struct{}{}:
		defer func() { <-l.host.planSlots }()
	default:
		problem(w, 429, "Planning capacity busy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	out, fingerprint, err := l.buildOrganization(ctx, ids, root, input)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if fingerprint != token.Snapshot || len(out.Errors) > 0 {
		problem(w, 409, "Preview stale or blocked; generate a new preview")
		return
	}
	dest, err := l.host.store.AuthorizedRoot(ctx, root)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	op := catalog.Operation{ID: command.RequestID, RequestHash: intent, Mode: command.Mode, Plan: catalog.OperationPlan{Destination: dest}}
	for _, item := range out.Items {
		if len(item.Errors) > 0 {
			problem(w, 409, "Preview contains blocking file issues")
			return
		}
		file, err := catalog.ParseID(item.FileID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		observed, err := l.host.store.ObservedFile(ctx, file)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		sourceRoot, err := l.host.store.AuthorizedRoot(ctx, observed.RootID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if command.Mode == "move" && sourceRoot.Kind != "managed" {
			problem(w, 409, "Unmanaged originals stay in place; import a verified managed copy first")
			return
		}
		f := catalog.OperationFile{SourceRoot: &sourceRoot.ID, SourceRevision: sourceRoot.Revision, Source: item.Source, Signature: observed.Signature, SHA256: item.SHA256, Destination: item.Destination, SourceFile: &file, SourceFileRevision: observed.Revision, Extraction: observed.Extraction}
		if item.ReuseFileID != "" {
			reused, err := catalog.ParseID(item.ReuseFileID)
			if err != nil || command.Mode != "copy" {
				problem(w, 409, "Verified reuse is available for copy/import only")
				return
			}
			f.Reuse, f.ReuseFile = true, &reused
		}
		operationPaths(&f, op.ID, len(op.Plan.Files)+1)
		op.Plan.Files = append(op.Plan.Files, f)
		if item.SidecarSource != "" {
			sidecar := catalog.OperationFile{SourceRoot: &sourceRoot.ID, SourceRevision: sourceRoot.Revision, Source: item.SidecarSource, Destination: item.SidecarDestination, SHA256: item.SidecarSHA256, Sidecar: true, Reuse: f.Reuse}
			if err := json.Unmarshal([]byte(item.SidecarSignature), &sidecar.Signature); err != nil {
				l.jobProblem(w, err)
				return
			}
			operationPaths(&sidecar, op.ID, len(op.Plan.Files)+1)
			op.Plan.Files = append(op.Plan.Files, sidecar)
		}
	}
	revision, err := strconv.ParseInt(out.Revision, 10, 64)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if !l.active(session) {
		problem(w, 401, "Session ended before approval")
		return
	}
	created, err := l.host.store.CreateOperation(ctx, op, revision)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	l.host.jobs.Notify()
	reply(w, 200, operationDTO(created))
}
