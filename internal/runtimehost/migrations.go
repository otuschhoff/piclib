package runtimehost

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/importers/migration"
	"github.com/otuschhoff/piclib/internal/organize"
	"github.com/otuschhoff/piclib/internal/source"
)

type MigrationPreviewCommand struct {
	RequestID       string `json:"requestId"`
	DestinationRoot string `json:"destinationRoot"`
	Manifest        string `json:"manifest"`
}
type MigrationDTO struct {
	DestinationRoot string `json:"destinationRoot"`
	ID              string `json:"id"`
	Library         string `json:"library"`
	State           string `json:"state"`
	Snapshot        string `json:"snapshot"`
	Assets          int    `json:"assets"`
	Copies          int    `json:"copies"`
	Bytes           string `json:"bytes"`
	Expires         string `json:"expires"`
	Token           string `json:"token"`
	Detail          string `json:"detail"`
}
type MigrationListDTO struct {
	Runs []MigrationDTO `json:"runs"`
}
type MigrationConflictDTO struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	Field    string `json:"field"`
	Local    string `json:"local"`
	Incoming string `json:"incoming"`
	State    string `json:"state"`
	Revision string `json:"revision"`
}
type MigrationDetailDTO struct {
	Run       MigrationDTO           `json:"run"`
	Manifest  string                 `json:"manifest"`
	Report    string                 `json:"report"`
	Conflicts []MigrationConflictDTO `json:"conflicts"`
}
type MigrationResolveCommand struct {
	Run      string `json:"run"`
	ID       string `json:"id"`
	Decision string `json:"decision"`
	Revision string `json:"revision"`
}
type MigrationAdaptersDTO struct {
	NormalizedFormat string `json:"normalizedFormat"`
	AppleSupported   bool   `json:"appleSupported"`
	Reason           string `json:"reason"`
}

func migrationDTO(p catalog.MigrationRun) MigrationDTO {
	var bytes int64
	for _, f := range p.Plan.Files {
		bytes += f.Signature.Size
	}
	return MigrationDTO{DestinationRoot: string(p.Plan.Destination.ID), ID: p.ID, Library: p.Manifest.Library, State: p.State, Snapshot: p.Manifest.Snapshot, Assets: len(p.Manifest.Assets), Copies: len(p.Plan.Files), Bytes: strconv.FormatInt(bytes, 10), Expires: time.Unix(p.Expires, 0).UTC().Format(time.RFC3339)}
}
func (l *listener) migrationDetail(ctx context.Context, p catalog.MigrationRun) (out MigrationDetailDTO, err error) {
	out.Run = migrationDTO(p)
	out.Conflicts = []MigrationConflictDTO{}
	manifest, err := json.MarshalIndent(p.Manifest, "", "  ")
	if err != nil {
		return out, err
	}
	out.Manifest = string(manifest)
	if p.State == "approved" {
		op, err := l.host.store.Operation(ctx, p.ID)
		if err != nil {
			return out, err
		}
		out.Run.State = "copying: " + op.State
		out.Run.Detail = op.Error
	}
	if p.State == "completed" || p.State == "completed_with_gaps" {
		out.Report, err = l.host.store.MigrationReport(ctx, p.ID)
		if err != nil {
			return out, err
		}
	}
	conflicts, err := l.host.store.MigrationConflicts(ctx, p.ID)
	if err != nil {
		return out, err
	}
	for _, c := range conflicts {
		out.Conflicts = append(out.Conflicts, MigrationConflictDTO{c.ID, c.Source, c.Field, c.Local, c.Incoming, c.State, strconv.FormatInt(c.Revision, 10)})
	}
	return out, nil
}
func (l *listener) migrationToken(ctx context.Context, p catalog.MigrationRun, session ownerSession) (string, error) {
	snapshot := p.RequestHash
	if len(p.Plan.Files) > 0 {
		var err error
		snapshot, err = stableDestination(ctx, p.Plan)
		if err != nil {
			return "", err
		}
	}
	hash, err := digest(session.token)
	if err != nil {
		return "", err
	}
	return l.host.signPlan(planToken{Request: p.ID, Snapshot: snapshot, Session: hash, Expires: p.Expires})
}
func (l *listener) migrationsRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if l.host.store == nil || l.host.operations == nil || l.host.jobs == nil || l.host.scanner == nil {
		problem(w, 503, "Migration infrastructure unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Migration routes do not accept query parameters")
		return
	}
	part := strings.TrimPrefix(r.URL.Path, "/api/v1/migrations")
	if r.Method == "GET" && part == "/adapters" {
		reply(w, 200, MigrationAdaptersDTO{migration.Format, false, "Aperture and Photos schema adapters are blocked pending complete, consented, fixture-backed schema verification. No file-only fallback is performed."})
		return
	}
	if r.Method == "GET" && part == "" {
		runs, err := l.host.store.MigrationRuns(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		out := MigrationListDTO{Runs: []MigrationDTO{}}
		for _, run := range runs {
			out.Runs = append(out.Runs, migrationDTO(run))
		}
		reply(w, 200, out)
		return
	}
	if r.Method == "GET" {
		id := strings.TrimPrefix(part, "/")
		if value, err := uuid.Parse(id); err != nil || value.String() != id {
			problem(w, 400, "Canonical migration UUID required")
			return
		}
		p, err := l.host.store.MigrationRun(r.Context(), id)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		out, err := l.migrationDetail(r.Context(), p)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		reply(w, 200, out)
		return
	}
	if part == "/preview" {
		l.prepareMigration(w, r, session)
		return
	}
	if part == "/apply" {
		l.applyMigration(w, r, session)
		return
	}
	if part == "/resolve" {
		var input MigrationResolveCommand
		if !decode(w, r, &input) {
			return
		}
		expected, err := jobRevision(input.Revision)
		if err != nil {
			problem(w, 400, "Valid conflict revision required")
			return
		}
		if err := l.host.store.ResolveMigrationConflict(r.Context(), input.Run, input.ID, input.Decision, expected); err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, OK{OK: true})
		return
	}
	problem(w, 404, "Migration route unavailable")
}
func (l *listener) verifyMigrationFile(ctx context.Context, f catalog.ObservedFile) error {
	if f.Status != "present" {
		return fmt.Errorf("%w: mapped/reused file is not present", catalog.ErrConflict)
	}
	grant, err := l.host.store.AuthorizedRoot(ctx, f.RootID)
	if err != nil {
		return err
	}
	if !grant.Active {
		return catalog.ErrConflict
	}
	current, err := grant.Source.Inspect(f.RelativePath)
	if err != nil {
		return err
	}
	if !source.Matches(current, f.Signature) {
		return fmt.Errorf("%w: mapped/reused source changed", catalog.ErrConflict)
	}
	result, err := (&source.Verifier{}).Verify(ctx, grant.Source, f.RelativePath, current, nil)
	if err != nil {
		return err
	}
	if result.SHA256 != f.SHA256 {
		return catalog.ErrConflict
	}
	return nil
}
func (l *listener) prepareMigration(w http.ResponseWriter, r *http.Request, session ownerSession) {
	var input MigrationPreviewCommand
	if !decode(w, r, &input) {
		return
	}
	l.prepareMigrationInput(w, r, session, input, nil, false)
}

func (l *listener) prepareMigrationInput(w http.ResponseWriter, r *http.Request, session ownerSession, input MigrationPreviewCommand, checks []catalog.MigrationCheck, retainSourceGraph bool) {
	l.host.importMu.Lock()
	defer l.host.importMu.Unlock()
	if id, err := uuid.Parse(input.RequestID); err != nil || id.String() != input.RequestID {
		problem(w, 400, "Canonical request UUID required")
		return
	}
	manifest, err := migration.Decode(input.Manifest)
	if err != nil {
		problem(w, 400, err.Error())
		return
	}
	hash, err := digest(struct {
		Manifest    migration.Manifest
		Destination string
	}{manifest, input.DestinationRoot})
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if prior, err := l.host.store.MigrationRun(r.Context(), input.RequestID); err == nil {
		if prior.RequestHash != hash || prior.State != "prepared" || prior.Expires <= time.Now().Unix() {
			problem(w, 409, "Request UUID already used or expired")
			return
		}
		out := migrationDTO(prior)
		out.Token, err = l.migrationToken(r.Context(), prior, session)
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
		problem(w, 429, "Migration inspection capacity busy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	var destination catalog.ID
	var dest catalog.AuthorizedRoot
	if input.DestinationRoot != "" {
		destination, err = catalog.ParseID(input.DestinationRoot)
		if err != nil {
			problem(w, 400, "Authorized managed destination root required")
			return
		}
		dest, err = l.host.store.AuthorizedRoot(ctx, destination)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if !dest.Active {
			problem(w, 400, "Active destination required")
			return
		}
		approved, err := l.host.store.WriteApproved(ctx, dest)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if !approved {
			problem(w, 400, "Separate current destination write approval required")
			return
		}
	}
	info, err := l.host.store.Info(ctx)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	var resourceIDs []string
	for _, a := range manifest.Assets {
		for _, v := range a.Versions {
			for _, r := range v.Resources {
				resourceIDs = append(resourceIDs, r.ID)
			}
		}
	}
	old, err := l.host.store.MigrationResourceObjects(ctx, manifest.Library, resourceIDs)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	objects := map[string]catalog.MigrationObject{}
	for _, o := range old {
		if o.Kind == "resource" {
			objects[o.Source] = o
		}
	}
	var probes []catalog.MigrationProbe
	dates := map[string]catalog.DateValue{}
	for _, asset := range manifest.Assets {
		for _, version := range asset.Versions {
			for _, resource := range version.Resources {
				if resource.Availability != "present" {
					continue
				}
				rootID, err := catalog.ParseID(resource.Root)
				if err != nil {
					problem(w, 400, "Every present resource requires an authorized root ID")
					return
				}
				grant, err := l.host.store.AuthorizedRoot(ctx, rootID)
				if err != nil {
					l.jobProblem(w, err)
					return
				}
				if destination == "" {
					staged, lookup := l.host.store.ArchiveRoot(ctx, grant.ID)
					if lookup != nil {
						l.jobProblem(w, lookup)
						return
					}
					if staged {
						problem(w, 409, "Private archive stages cannot become permanent references")
						return
					}
				}
				if !grant.Active {
					problem(w, 409, "Source root revoked")
					return
				}
				overlaps := [][2]string{}
				if destination != "" {
					overlaps = [][2]string{{grant.Source.Path, dest.Source.Path}, {dest.Source.Path, grant.Source.Path}}
				}
				for _, paths := range overlaps {
					a, b := paths[0], paths[1]
					if !grant.Source.CaseSensitive || !dest.Source.CaseSensitive {
						a, b = strings.ToLower(a), strings.ToLower(b)
					}
					relative, err := filepath.Rel(a, b)
					if err != nil {
						l.uploadFailure(w, err)
						return
					}
					if relative == "." || relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
						problem(w, 400, "Migration destination must be disjoint from all present-resource source roots")
						return
					}
				}
				sig, err := grant.Source.Inspect(resource.Path)
				if err != nil {
					l.uploadFailure(w, err)
					return
				}
				result, err := (&source.Verifier{}).Verify(ctx, grant.Source, resource.Path, sig, nil)
				if err != nil {
					l.uploadFailure(w, err)
					return
				}
				if result.SHA256 != resource.SHA256 {
					problem(w, 409, "Manifest resource hash differs from authorized source")
					return
				}
				probe := catalog.MigrationProbe{Resource: resource.ID, File: catalog.OperationFile{SourceRoot: &rootID, SourceRevision: grant.Revision, Source: resource.Path, Signature: sig, SHA256: result.SHA256}}
				if resource.Kind == "media" {
					probe.File.Extraction, err = l.inspectImport(ctx, grant.Source, resource.Path, sig)
					if err != nil {
						l.uploadFailure(w, err)
						return
					}
					if probe.File.Extraction.Format != resource.Format {
						problem(w, 409, "Manifest media format differs from inspected content")
						return
					}
					dates[resource.ID], err = l.host.store.ImportDate(ctx, probe.File.Extraction, resource.Path)
					if err != nil {
						l.jobProblem(w, err)
						return
					}
					for _, field := range append(append([]migration.Field{}, asset.Fields...), version.Fields...) {
						if field.Name == "capture_date" {
							var input catalog.DateInput
							if err := json.Unmarshal(field.Value, &input); err != nil {
								problem(w, 400, "Invalid source capture date")
								return
							}
							value, err := catalog.ResolveDate(input, info.Timezone)
							dates[resource.ID] = catalog.DateValue{DateInput: catalog.DateInput{Precision: "unknown"}}
							if err == nil {
								dates[resource.ID] = value
							} else if !errors.Is(err, catalog.ErrAmbiguousTime) && !errors.Is(err, catalog.ErrNonexistentTime) {
								problem(w, 400, err.Error())
								return
							}
						}
					}
				}
				o, exists := objects[resource.ID]
				reuse := resource.ReuseFile
				if exists && (o.State == "copied" || o.State == "reused") {
					if o.File != nil {
						reuse = string(*o.File)
						if retainSourceGraph && destination != "" && o.State == "reused" {
							old, err := l.host.store.ObservedFile(ctx, *o.File)
							if err != nil {
								l.jobProblem(w, err)
								return
							}
							oldRoot, err := l.host.store.AuthorizedRoot(ctx, old.RootID)
							if err != nil {
								l.jobProblem(w, err)
								return
							}
							if oldRoot.Kind == "reference" {
								if err := l.verifyMigrationFile(ctx, old); err != nil {
									l.uploadFailure(w, err)
									return
								}
								probe.SourceGraph, reuse = &old, ""
								probe.Checks = append(probe.Checks, catalog.MigrationCheck{Root: old.RootID, Revision: oldRoot.Revision, Path: old.RelativePath, SHA256: old.SHA256, Signature: old.Signature})
							}
						}
					} else {
						publication, err := l.host.store.MigrationPublication(ctx, manifest.Library, resource.ID)
						if err != nil {
							l.jobProblem(w, err)
							return
						}
						target, err := l.host.store.AuthorizedRoot(ctx, publication.Root)
						if err != nil {
							l.jobProblem(w, err)
							return
						}
						if !target.Active {
							problem(w, 409, "Preserved artifact root revoked")
							return
						}
						result, err := (&source.Verifier{}).Verify(ctx, target.Source, publication.Path, publication.Signature, nil)
						if err != nil {
							l.uploadFailure(w, err)
							return
						}
						if result.SHA256 != resource.SHA256 {
							problem(w, 409, "Preserved artifact changed")
							return
						}
						probe.Checks = append(probe.Checks, catalog.MigrationCheck{Root: target.ID, Revision: target.Revision, Path: publication.Path, SHA256: publication.SHA256, Signature: publication.Signature})
					}
				}
				if reuse != "" {
					id, err := catalog.ParseID(reuse)
					if err != nil {
						problem(w, 400, "Invalid reused file ID")
						return
					}
					f, err := l.host.store.ObservedFile(ctx, id)
					if err != nil {
						l.jobProblem(w, err)
						return
					}
					if f.SHA256 != resource.SHA256 {
						problem(w, 409, "Reused file hash differs")
						return
					}
					if err := l.verifyMigrationFile(ctx, f); err != nil {
						l.uploadFailure(w, err)
						return
					}
					probe.Reuse = &f
					target, err := l.host.store.AuthorizedRoot(ctx, f.RootID)
					if err != nil {
						l.jobProblem(w, err)
						return
					}
					probe.Checks = append(probe.Checks, catalog.MigrationCheck{Root: target.ID, Revision: target.Revision, Path: f.RelativePath, SHA256: f.SHA256, Signature: f.Signature})
				}
				if retainSourceGraph && destination != "" && resource.Kind == "media" && probe.Reuse == nil && probe.SourceGraph == nil {
					observed, err := l.host.store.ObservedPath(ctx, grant.ID, resource.Path)
					if err != nil && !errors.Is(err, catalog.ErrNotFound) {
						l.jobProblem(w, err)
						return
					}
					if err == nil && observed.SHA256 == resource.SHA256 {
						if err := l.verifyMigrationFile(ctx, observed); err != nil {
							l.uploadFailure(w, err)
							return
						}
						probe.SourceGraph = &observed
					}
				}
				probes = append(probes, probe)
			}
		}
	}
	revision, err := l.host.store.CatalogRevision(ctx)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	p, err := l.host.store.PrepareMigration(ctx, catalog.MigrationRun{ID: input.RequestID, RequestHash: hash, Manifest: manifest, Plan: catalog.OperationPlan{Destination: dest, MigrationChecks: checks}, Revision: revision, Expires: time.Now().Add(10 * time.Minute).Unix()}, probes, func(f catalog.OperationFile) (string, error) {
		if f.Sidecar {
			return fmt.Sprintf("Migration artifacts/%s/%x.bin", manifest.Library, sha256.Sum256([]byte(f.MigrationResource))), nil
		}
		date := dates[f.MigrationResource]
		prefix := "Migration/" + manifest.Library
		if manifest.Schema == "takeout-json-v1" {
			prefix = ""
		}
		plan, err := organize.Build([]organize.File{{Photo: *f.Photo, Version: *f.Version, Representation: *f.Representation, ID: *f.File, Root: destination, Revision: 1, VersionNumber: f.VersionNumber, Description: f.Description, Path: f.Source, Format: f.Extraction.Format, Date: date, SHA256: f.SHA256, Signature: f.Signature}}, organize.Options{Prefix: prefix, BaseBytes: len(dest.Source.Path) + 1, NameBytes: 255, PathBytes: 1023, LabelOriginal: true})
		if err != nil {
			return "", err
		}
		if len(plan.Items[0].Errors) > 0 {
			return "", fmt.Errorf("%w: %v", catalog.ErrInvariant, plan.Items[0].Errors)
		}
		return plan.Items[0].Destination, nil
	})
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	out := migrationDTO(p)
	out.Token, err = l.migrationToken(ctx, p, session)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	reply(w, 200, out)
}
func (l *listener) applyMigration(w http.ResponseWriter, r *http.Request, session ownerSession) {
	var input ImportApplyCommand
	if !decode(w, r, &input) {
		return
	}
	if !input.Confirmed {
		problem(w, 400, "Explicit normalized migration and source-preservation approval required")
		return
	}
	p, err := l.host.store.MigrationRun(r.Context(), input.ID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if p.State != "prepared" {
		out, err := l.migrationDetail(r.Context(), p)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		reply(w, 200, out)
		return
	}
	token, err := l.host.parsePlan(input.Token)
	if err != nil {
		problem(w, 409, "Migration preview expired or invalid")
		return
	}
	sessionHash, err := digest(session.token)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	snapshot := p.RequestHash
	if len(p.Plan.Files) > 0 {
		snapshot, err = stableDestination(r.Context(), p.Plan)
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
	}
	if token.Request != p.ID || token.Session != sessionHash || token.Snapshot != snapshot || token.Expires != p.Expires {
		problem(w, 409, "Migration approval does not match preview/session")
		return
	}
	for _, f := range p.Plan.Files {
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
			problem(w, 409, "Migration source changed; prepare a new snapshot")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	for _, check := range p.Plan.MigrationChecks {
		grant, err := l.host.store.AuthorizedRoot(ctx, check.Root)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if !grant.Active || grant.Revision != check.Revision {
			problem(w, 409, "Migration resource grant changed")
			return
		}
		result, err := (&source.Verifier{}).Verify(ctx, grant.Source, check.Path, check.Signature, nil)
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
		if result.SHA256 != check.SHA256 {
			problem(w, 409, "Migration resource changed")
			return
		}
	}
	if !l.active(session) {
		problem(w, 401, "Session ended before approval")
		return
	}
	if len(p.Plan.Files) == 0 {
		if err := l.host.store.ApplyMetadataMigration(r.Context(), p.ID); err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.Invalidate()
	} else {
		if _, err := l.host.store.CreateOperation(r.Context(), catalog.Operation{ID: p.ID, RequestHash: p.RequestHash, Mode: "copy", Plan: p.Plan}, p.Revision); err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.jobs.Notify()
	}
	current, err := l.host.store.MigrationRun(r.Context(), p.ID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	out, err := l.migrationDetail(r.Context(), current)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	reply(w, 200, out)
}
