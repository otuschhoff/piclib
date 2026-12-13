package runtimehost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/organize"
	"github.com/otuschhoff/piclib/internal/source"
)

type ImportCommand struct {
	RequestID       string `json:"requestId"`
	SourceRoot      string `json:"sourceRoot"`
	Source          string `json:"source"`
	UploadID        string `json:"uploadId"`
	DestinationRoot string `json:"destinationRoot"`
	Prefix          string `json:"prefix"`
	Description     string `json:"description"`
	Decision        string `json:"decision"`
	ReuseFile       string `json:"reuseFile"`
	TargetPhoto     string `json:"targetPhoto"`
}
type DuplicateDTO struct {
	PhotoID string `json:"photoId"`
	FileID  string `json:"fileId"`
	Path    string `json:"path"`
}
type ImportPreviewDTO struct {
	ID                 string         `json:"id"`
	Token              string         `json:"token"`
	Destination        string         `json:"destination"`
	SHA256             string         `json:"sha256"`
	Bytes              string         `json:"bytes"`
	Format             string         `json:"format"`
	Width              int            `json:"width"`
	Height             int            `json:"height"`
	Expires            string         `json:"expires"`
	Decision           string         `json:"decision"`
	Duplicates         []DuplicateDTO `json:"duplicates"`
	SidecarSource      string         `json:"sidecarSource"`
	SidecarDestination string         `json:"sidecarDestination"`
	SidecarSHA256      string         `json:"sidecarSha256"`
	Warnings           []string       `json:"warnings"`
}
type ImportApplyCommand struct {
	ID        string `json:"id"`
	Token     string `json:"token"`
	Confirmed bool   `json:"confirmed"`
}

func errorsNotFound(err error) bool { return errors.Is(err, catalog.ErrNotFound) }
func stableDestination(ctx context.Context, p catalog.OperationPlan) (string, error) {
	names := make([]string, 0, len(p.Files))
	var bytes int64
	for _, f := range p.Files {
		names = append(names, f.Destination)
		bytes += f.Signature.Size
	}
	state, err := p.Destination.Source.InspectDestination(ctx, names)
	if err != nil {
		return "", err
	}
	if state.ReadOnly || state.AvailableBytes < bytes || len(state.Collisions) > 0 || len(state.Issues) > 0 {
		return "", fmt.Errorf("%w: destination unsafe, occupied, read-only or lacks space", catalog.ErrConflict)
	}
	state.AvailableBytes = 0
	return digest(state)
}

func (l *listener) importPreviewDTO(ctx context.Context, p catalog.ImportPreview, session ownerSession) (out ImportPreviewDTO, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	f := p.Plan.Files[0]
	out = ImportPreviewDTO{ID: p.ID, Destination: f.Destination, SHA256: f.SHA256, Bytes: strconv.FormatInt(f.Signature.Size, 10), Format: f.Extraction.Format, Width: f.Extraction.Width, Height: f.Extraction.Height, Expires: time.Unix(p.Expires, 0).UTC().Format(time.RFC3339), Decision: "prepared", Duplicates: []DuplicateDTO{}}
	out.Warnings = append([]string{}, p.Plan.Warnings...)
	if len(p.Plan.Files) > 1 {
		sidecar := p.Plan.Files[1]
		out.SidecarSource = sidecar.Source
		out.SidecarDestination = sidecar.Destination
		out.SidecarSHA256 = sidecar.SHA256
	}
	snapshot, err := stableDestination(ctx, p.Plan)
	if err != nil {
		return out, err
	}
	hash, _ := digest(session.token)
	out.Token, err = l.host.signPlan(planToken{Request: p.ID, Snapshot: snapshot, Session: hash, Expires: p.Expires})
	return
}

func (l *listener) importsRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if l.host.operations == nil || l.host.jobs == nil || l.host.scanner == nil {
		problem(w, 503, "Verified imports unavailable")
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		problem(w, 400, "Import commands require POST without queries")
		return
	}
	switch r.URL.Path {
	case "/api/v1/imports/preview":
		l.prepareImport(w, r, session)
	case "/api/v1/imports/apply":
		l.applyImport(w, r, session)
	default:
		problem(w, 404, "Import command unavailable")
	}
}

func (l *listener) prepareImport(w http.ResponseWriter, r *http.Request, session ownerSession) {
	l.host.importMu.Lock()
	defer l.host.importMu.Unlock()
	var input ImportCommand
	if !decode(w, r, &input) {
		return
	}
	id, err := uuid.Parse(input.RequestID)
	if err != nil || id.String() != input.RequestID {
		problem(w, 400, "Canonical request UUID required")
		return
	}
	hash, err := digest(input)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	old, err := l.host.store.ImportPreview(r.Context(), input.RequestID)
	if err == nil {
		if old.RequestHash != hash || old.Expires <= time.Now().Unix() {
			problem(w, 409, "Import UUID already used or expired")
			return
		}
		out, err := l.importPreviewDTO(r.Context(), old, session)
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
		reply(w, 200, out)
		return
	} else if !errorsNotFound(err) {
		l.jobProblem(w, err)
		return
	}
	select {
	case l.host.planSlots <- struct{}{}:
		defer func() { <-l.host.planSlots }()
	default:
		problem(w, 429, "Import/organization inspection capacity busy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	var root source.Root
	f := catalog.OperationFile{Source: input.Source}
	if input.UploadID != "" {
		if input.SourceRoot != "" || input.Source != "" {
			problem(w, 400, "Choose one authorized source file or one completed upload")
			return
		}
		u, err := l.host.store.Upload(ctx, input.UploadID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if u.State != "complete" || u.Signature == nil || u.Expires <= time.Now().Unix() {
			problem(w, 409, "Completed unexpired upload required")
			return
		}
		root, err = l.host.uploadRoot()
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
		f.Source = uploadName(u)
		f.OriginalName = u.Name
		f.Upload = u.ID
		f.Signature = *u.Signature
	} else {
		id, err := catalog.ParseID(input.SourceRoot)
		if err != nil {
			problem(w, 400, "Authorized source root required")
			return
		}
		grant, err := l.host.store.AuthorizedRoot(ctx, id)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if !grant.Active {
			problem(w, 409, "Source root revoked")
			return
		}
		root = grant.Source
		f.SourceRoot = &id
		f.SourceRevision = grant.Revision
		f.Signature, err = root.Inspect(f.Source)
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
	}
	verified, err := (&source.Verifier{}).Verify(ctx, root, f.Source, f.Signature, nil)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	f.SHA256 = verified.SHA256
	x, err := l.inspectImport(ctx, root, f.Source, f.Signature)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	candidates, err := l.host.store.ExactFiles(ctx, f.SHA256)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	out := ImportPreviewDTO{ID: input.RequestID, SHA256: f.SHA256, Bytes: strconv.FormatInt(f.Signature.Size, 10), Format: x.Format, Width: x.Width, Height: x.Height, Decision: input.Decision, Duplicates: []DuplicateDTO{}, Warnings: []string{}}
	for _, candidate := range candidates {
		out.Duplicates = append(out.Duplicates, DuplicateDTO{string(candidate.PhotoID), string(candidate.ID), candidate.RelativePath})
	}
	if input.Decision == "inspect" || input.Decision == "skip" {
		reply(w, 200, out)
		return
	}
	destination, err := catalog.ParseID(input.DestinationRoot)
	if err != nil {
		problem(w, 400, "Destination root required")
		return
	}
	dest, err := l.host.store.AuthorizedRoot(ctx, destination)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if !dest.Active {
		problem(w, 409, "Destination revoked")
		return
	}
	var named organize.File
	switch input.Decision {
	case "separate", "version":
		var target *catalog.ID
		if input.Decision == "version" {
			id, err := catalog.ParseID(input.TargetPhoto)
			if err != nil {
				problem(w, 400, "Existing target photo required for add-as-version")
				return
			}
			target = &id
		}
		reserved, err := l.host.store.ReserveImport(ctx, destination, input.Description, x, target)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		f.File = reserved.File
		f.Photo = reserved.Photo
		f.Version = reserved.Version
		f.Representation = reserved.Representation
		f.TargetPhoto = reserved.TargetPhoto
		f.TargetRevision = reserved.TargetRevision
		f.VersionNumber = reserved.VersionNumber
		photo := *f.Photo
		if target != nil {
			photo = *target
		}
		named = organize.File{Photo: photo, Version: *f.Version, Representation: *f.Representation, ID: *f.File, Root: destination, VersionNumber: f.VersionNumber, Revision: 1}
	case "reuse":
		var candidate *catalog.ObservedFile
		for i := range candidates {
			if string(candidates[i].ID) == input.ReuseFile {
				candidate = &candidates[i]
				break
			}
		}
		if candidate == nil {
			problem(w, 400, "Choose a verified exact-match file from inspection")
			return
		}
		f.SourceFile = &candidate.ID
		f.SourceFileRevision = candidate.Revision
		rep, err := l.host.store.Representation(ctx, candidate.RepresentationID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		version, err := l.host.store.Version(ctx, rep.VersionID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		named = organize.File{Photo: candidate.PhotoID, Version: rep.VersionID, Representation: candidate.RepresentationID, ID: candidate.ID, Root: destination, VersionNumber: version.Number, Revision: candidate.Revision}
	default:
		problem(w, 400, "Explicit inspect, skip, separate, reuse or version decision required")
		return
	}
	named.Path = f.Source
	if f.OriginalName != "" {
		named.Path = f.OriginalName
	}
	named.Format = x.Format
	named.SHA256 = f.SHA256
	named.Signature = f.Signature
	named.Description = input.Description
	named.Date, err = l.host.store.ImportDate(ctx, x, named.Path)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	var sidecar *source.PlannedSidecar
	if f.Upload == "" {
		found, issues, err := root.PlanSidecars(ctx, f.Source)
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
		if len(issues) > 0 {
			problem(w, 409, fmt.Sprint(issues))
			return
		}
		sidecar = found
		if found != nil {
			named.Sidecar = &organize.Sidecar{Path: found.Path, Signature: found.Signature}
		}
	}
	plan, err := organize.Build([]organize.File{named}, organize.Options{Prefix: input.Prefix, BaseBytes: len(dest.Source.Path) + 1, NameBytes: 255, PathBytes: 1023, LabelOriginal: true})
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	if len(plan.Items[0].Errors) > 0 {
		problem(w, 409, fmt.Sprint(plan.Items[0].Errors))
		return
	}
	f.Destination = plan.Items[0].Destination
	f.Extraction = x
	f.Description = input.Description
	operationPaths(&f, input.RequestID, 1)
	prepared := catalog.ImportPreview{ID: input.RequestID, RequestHash: hash, Plan: catalog.OperationPlan{Destination: dest, Files: []catalog.OperationFile{f}}, Expires: time.Now().Add(10 * time.Minute).Unix()}
	prepared.Plan.Warnings = append([]string{}, plan.Items[0].Warnings...)
	if sidecar != nil {
		check, err := (&source.Verifier{}).Verify(ctx, root, sidecar.Path, sidecar.Signature, nil)
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
		s := catalog.OperationFile{SourceRoot: f.SourceRoot, SourceRevision: f.SourceRevision, Source: sidecar.Path, Destination: plan.Items[0].SidecarDestination, Signature: sidecar.Signature, SHA256: check.SHA256, Sidecar: true}
		operationPaths(&s, prepared.ID, 2)
		prepared.Plan.Files = append(prepared.Plan.Files, s)
	}
	if _, err := stableDestination(ctx, prepared.Plan); err != nil {
		l.uploadFailure(w, err)
		return
	}
	prepared.Revision, err = l.host.store.CatalogRevision(ctx)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if err := l.host.store.SaveImportPreview(ctx, prepared); err != nil {
		l.jobProblem(w, err)
		return
	}
	out, err = l.importPreviewDTO(ctx, prepared, session)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	out.Duplicates = []DuplicateDTO{}
	for _, candidate := range candidates {
		out.Duplicates = append(out.Duplicates, DuplicateDTO{string(candidate.PhotoID), string(candidate.ID), candidate.RelativePath})
	}
	reply(w, 200, out)
}

func (l *listener) applyImport(w http.ResponseWriter, r *http.Request, session ownerSession) {
	var input ImportApplyCommand
	if !decode(w, r, &input) {
		return
	}
	if !input.Confirmed {
		problem(w, 400, "Explicit verified-copy import approval required")
		return
	}
	p, err := l.host.store.ImportPreview(r.Context(), input.ID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if existing, err := l.host.store.Operation(r.Context(), input.ID); err == nil {
		reply(w, 200, operationDTO(existing))
		return
	} else if !errorsNotFound(err) {
		l.jobProblem(w, err)
		return
	}
	token, err := l.host.parsePlan(input.Token)
	if err != nil {
		problem(w, 409, "Import preview expired or invalid")
		return
	}
	sessionHash, _ := digest(session.token)
	if token.Request != p.ID || token.Session != sessionHash || p.Expires != token.Expires {
		problem(w, 409, "Import approval does not match preview/session")
		return
	}
	fingerprint, err := stableDestination(r.Context(), p.Plan)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	if token.Snapshot != fingerprint {
		problem(w, 409, "Destination changed; prepare a new import")
		return
	}
	f := p.Plan.Files[0]
	root, err := l.host.operations.Source(r.Context(), f)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	current, err := root.Inspect(f.Source)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	if !source.Matches(current, f.Signature) {
		problem(w, 409, "Import source changed; prepare a new import")
		return
	}
	if !l.active(session) {
		problem(w, 401, "Session ended before approval")
		return
	}
	op, err := l.host.store.CreateOperation(r.Context(), catalog.Operation{ID: p.ID, RequestHash: p.RequestHash, Mode: "copy", Plan: p.Plan}, p.Revision)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	l.host.jobs.Notify()
	reply(w, 200, operationDTO(op))
}
