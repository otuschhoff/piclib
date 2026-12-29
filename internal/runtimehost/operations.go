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

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/operations"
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
	Preview         OrganizationCommand `json:"preview"`
	RequestID       string              `json:"requestId"`
	Mode            string              `json:"mode"`
	Confirmed       bool                `json:"confirmed"`
	RetireUnmanaged bool                `json:"retireUnmanaged"`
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
	PurgedBytes           string `json:"purgedBytes"`
	StagingReservedBytes  string `json:"stagingReservedBytes"`
	StagingCommittedBytes string `json:"stagingCommittedBytes"`
}
type RecoveryItemsCommand struct {
	EligibleOnly bool `json:"eligibleOnly"`
	Limit        int  `json:"limit"`
}
type RecoveryItemDTO struct {
	OperationID        string `json:"operationId"`
	Ordinal            int    `json:"ordinal"`
	OperationMode      string `json:"operationMode"`
	IsDuplicateCleanup bool   `json:"isDuplicateCleanup"`
	RootID             string `json:"rootId"`
	RootName           string `json:"rootName"`
	RecoveryPath       string `json:"recoveryPath"`
	OriginalPath       string `json:"originalPath"`
	SHA256             string `json:"sha256"`
	Bytes              string `json:"bytes"`
	RecoveredAt        string `json:"recoveredAt"`
	AgeDays            int64  `json:"ageDays"`
	Eligible30d        bool   `json:"eligible30d"`
	LiveKeeperCount    int    `json:"liveKeeperCount"`
}
type RecoveryItemsDTO struct {
	Summary RecoveryDTO       `json:"summary"`
	Items   []RecoveryItemDTO `json:"items"`
}
type RecoveryPurgeSelectionCommand struct {
	OperationID string `json:"operationId"`
	Ordinal     int    `json:"ordinal"`
}
type RecoveryPurgeCommand struct {
	RequestID             string                          `json:"requestId"`
	Mode                  string                          `json:"mode"`
	Items                 []RecoveryPurgeSelectionCommand `json:"items"`
	OverrideCoolingOff    bool                            `json:"overrideCoolingOff"`
	AllowUnverifiedKeeper bool                            `json:"allowUnverifiedKeeper"`
	Confirmed             bool                            `json:"confirmed"`
}
type RecoveryPurgeItemOutcomeDTO struct {
	OperationID string `json:"operationId"`
	Ordinal     int    `json:"ordinal"`
	Path        string `json:"path"`
	Bytes       string `json:"bytes"`
	Status      string `json:"status"`
	Error       string `json:"error"`
}
type RecoveryPurgeDTO struct {
	ID             string                        `json:"id"`
	Mode           string                        `json:"mode"`
	PurgedCount    int                           `json:"purgedCount"`
	FailedCount    int                           `json:"failedCount"`
	ReclaimedBytes string                        `json:"reclaimedBytes"`
	Items          []RecoveryPurgeItemOutcomeDTO `json:"items"`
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
		out.Recovery = RecoveryDTO{
			TrackedBytes:          strconv.FormatInt(summary.TrackedBytes, 10),
			EligibleBytes:         strconv.FormatInt(summary.EligibleBytes, 10),
			PurgedBytes:           strconv.FormatInt(summary.PurgedBytes, 10),
			StagingReservedBytes:  strconv.FormatInt(summary.StagingReservedBytes, 10),
			StagingCommittedBytes: strconv.FormatInt(summary.StagingCommittedBytes, 10),
		}
		for _, op := range ops {
			out.Operations = append(out.Operations, operationDTO(op))
		}
		reply(w, 200, out)
	case "/api/v1/operations/recovery/items":
		if r.Method != "POST" {
			problem(w, 405, "POST required")
			return
		}
		var input RecoveryItemsCommand
		if !decode(w, r, &input) {
			return
		}
		summary, err := store.RecoverySummary(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		items, err := store.RecoveryItems(r.Context(), input.EligibleOnly, input.Limit)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		roots, err := store.AuthorizedRoots(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		names := map[catalog.ID]string{}
		for _, root := range roots {
			names[root.ID] = jobs.RootName(root)
		}
		out := RecoveryItemsDTO{
			Summary: RecoveryDTO{
				TrackedBytes:          strconv.FormatInt(summary.TrackedBytes, 10),
				EligibleBytes:         strconv.FormatInt(summary.EligibleBytes, 10),
				PurgedBytes:           strconv.FormatInt(summary.PurgedBytes, 10),
				StagingReservedBytes:  strconv.FormatInt(summary.StagingReservedBytes, 10),
				StagingCommittedBytes: strconv.FormatInt(summary.StagingCommittedBytes, 10),
			},
			Items: make([]RecoveryItemDTO, 0, len(items)),
		}
		for _, it := range items {
			out.Items = append(out.Items, RecoveryItemDTO{
				OperationID:        it.OperationID,
				Ordinal:            it.Ordinal,
				OperationMode:      it.OperationMode,
				IsDuplicateCleanup: it.IsDuplicateCleanup,
				RootID:             string(it.RootID),
				RootName:           names[it.RootID],
				RecoveryPath:       it.RecoveryPath,
				OriginalPath:       it.OriginalPath,
				SHA256:             it.SHA256,
				Bytes:              strconv.FormatInt(it.SizeBytes, 10),
				RecoveredAt:        strconv.FormatInt(it.RecoveredAt, 10),
				AgeDays:            it.AgeDays,
				Eligible30d:        it.Eligible30d,
				LiveKeeperCount:    it.LiveKeeperCount,
			})
		}
		reply(w, 200, out)
	case "/api/v1/operations/recovery/purge":
		if r.Method != "POST" {
			problem(w, 405, "POST required")
			return
		}
		if l.host.operations == nil {
			problem(w, 503, "Verified operations unavailable")
			return
		}
		var input RecoveryPurgeCommand
		if !decode(w, r, &input) {
			return
		}
		parsedID, err := uuid.Parse(input.RequestID)
		if err != nil || parsedID.String() != input.RequestID || !input.Confirmed {
			problem(w, 400, "Canonical request ID and explicit purge confirmation required")
			return
		}
		if input.Mode != "trash" && input.Mode != "unlink" {
			problem(w, 400, "Purge mode must be trash or unlink")
			return
		}
		if len(input.Items) < 1 || len(input.Items) > 1000 {
			problem(w, 400, "Between 1 and 1000 recovery items required")
			return
		}
		hash, err := digest(input)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if priorHash, priorJSON, err := store.RecoveryPurgeRecord(r.Context(), input.RequestID); err == nil {
			if priorHash != hash {
				l.jobProblem(w, catalog.ErrConflict)
				return
			}
			var cached RecoveryPurgeDTO
			if err := json.Unmarshal([]byte(priorJSON), &cached); err != nil {
				l.jobProblem(w, err)
				return
			}
			reply(w, 200, cached)
			return
		} else if !errorsNotFound(err) {
			l.jobProblem(w, err)
			return
		}
		reqItems := make([]operations.PurgeRecoveryItemRequest, 0, len(input.Items))
		for _, sel := range input.Items {
			if sel.OperationID == "" || sel.Ordinal < 1 {
				problem(w, 400, "Valid operation ID and positive ordinal required for every recovery item")
				return
			}
			reqItems = append(reqItems, operations.PurgeRecoveryItemRequest{OperationID: sel.OperationID, Ordinal: sel.Ordinal})
		}
		res, err := l.host.operations.PurgeRecovery(r.Context(), operations.PurgeRecoveryRequest{
			RequestID:             input.RequestID,
			Mode:                  input.Mode,
			Items:                 reqItems,
			OverrideCoolingOff:    input.OverrideCoolingOff,
			AllowUnverifiedKeeper: input.AllowUnverifiedKeeper,
		})
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		out := RecoveryPurgeDTO{
			ID:             res.ID,
			Mode:           res.Mode,
			PurgedCount:    res.PurgedCount,
			FailedCount:    res.FailedCount,
			ReclaimedBytes: strconv.FormatInt(res.ReclaimedBytes, 10),
			Items:          make([]RecoveryPurgeItemOutcomeDTO, 0, len(res.Items)),
		}
		for _, item := range res.Items {
			out.Items = append(out.Items, RecoveryPurgeItemOutcomeDTO{
				OperationID: item.OperationID,
				Ordinal:     item.Ordinal,
				Path:        item.Path,
				Bytes:       strconv.FormatInt(item.Bytes, 10),
				Status:      item.Status,
				Error:       item.Error,
			})
		}
		encoded, err := json.Marshal(out)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if err := store.SaveRecoveryPurge(r.Context(), out.ID, hash, out.Mode, res.ReclaimedBytes, out.PurgedCount, out.FailedCount, string(encoded)); err != nil {
			l.jobProblem(w, err)
			return
		}
		l.host.Invalidate()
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
	if len(ids) < 1 || len(ids) > 10000 {
		problem(w, 400, "Select 1-10000 photos")
		return
	}
	select {
	case l.host.planSlots <- struct{}{}:
		defer func() { <-l.host.planSlots }()
	default:
		problem(w, 429, "Planning capacity busy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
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
	op := catalog.Operation{ID: command.RequestID, RequestHash: intent, Mode: command.Mode, Plan: catalog.OperationPlan{Destination: dest, AllowUnmanagedMove: command.Mode == "move" && command.RetireUnmanaged}}
	for _, item := range out.Items {
		if len(item.Errors) > 0 {
			problem(w, 409, "Preview contains blocking file issues")
			return
		}
		if item.AlreadyInPlace {
			continue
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
		if command.Mode == "move" && sourceRoot.Kind != "managed" && !command.RetireUnmanaged {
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
	if len(op.Plan.Files) == 0 {
		problem(w, 409, "All selected files are already at their destination paths")
		return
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
