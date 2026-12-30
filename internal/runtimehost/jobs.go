package runtimehost

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/source"
)

type RootDTO struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	PathHint     string `json:"pathHint"`
	Revision     string `json:"revision"`
	Active       bool   `json:"active"`
	Availability string `json:"availability"`
	Kind         string `json:"kind"`
	Default      bool   `json:"default"`
	Forgotten    bool   `json:"forgotten"`
	Photos       int64  `json:"photos"`
	Files        int64  `json:"files"`
	Bytes        string `json:"bytes"`
	Missing      int64  `json:"missing"`
	LastScan     string `json:"lastScan"`
	ScanState    string `json:"scanState"`
	ScanError    string `json:"scanError"`
}
type RootList struct {
	Roots []RootDTO `json:"roots"`
}
type JobDTO struct {
	ActorID   string `json:"actorId"`
	ActorName string `json:"actorName"`
	ID        string `json:"id"`
	RootID    string `json:"rootId"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	Revision  string `json:"revision"`
	Total     int64  `json:"total"`
	Completed int64  `json:"completed"`
	Failed    int64  `json:"failed"`
	Cancelled int64  `json:"cancelled"`
	Running   int64  `json:"running"`
}
type JobItemDTO struct {
	Ordinal   int64  `json:"ordinal"`
	Path      string `json:"path"`
	State     string `json:"state"`
	Attempts  int64  `json:"attempts"`
	Bytes     string `json:"bytes"`
	SHA256    string `json:"sha256"`
	ErrorCode string `json:"errorCode"`
	Retryable bool   `json:"retryable"`
}
type JobList struct {
	Jobs       []JobDTO `json:"jobs"`
	NextBefore string   `json:"nextBefore"`
}
type JobDetail struct {
	Job       JobDTO       `json:"job"`
	Items     []JobItemDTO `json:"items"`
	NextAfter int64        `json:"nextAfter"`
}
type VerifyCommand struct {
	RootID     string   `json:"rootId"`
	Paths      []string `json:"paths"`
	RequestKey string   `json:"requestKey"`
}
type RevisionCommand struct {
	ExpectedRevision string `json:"expectedRevision"`
}
type AuthorizeCommand struct {
	Path string `json:"path"`
}

func (h *Host) SetJobs(engine *jobs.Engine) { h.jobs = engine }
func (h *Host) Invalidate() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.catalogChangedLocked()
	}
}
func (h *Host) InvalidateJobs() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.jobChangedLocked()
	}
}
func jobDTO(job catalog.Job) JobDTO {
	return JobDTO{string(job.ActorID), job.ActorName, string(job.ID), string(job.RootID), job.Kind, job.State, strconv.FormatInt(job.Revision, 10), int64(job.Total), int64(job.Completed), int64(job.Failed), int64(job.Cancelled), int64(job.Running)}
}
func (l *listener) jobProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, catalog.ErrUnmanaged) || errors.Is(err, catalog.ErrRootOverlap) || errors.Is(err, catalog.ErrArchiveStage) {
		problemCode(w, 409, "root_policy", err.Error())
		return
	}
	var rawFailure interface{ DecodeFailure() (string, string) }
	if errors.As(err, &rawFailure) {
		code, message := rawFailure.DecodeFailure()
		problemCode(w, 409, code, message)
		return
	}
	if errors.Is(err, jobs.ErrInvalid) {
		problem(w, 400, "Invalid verification request; use 1-200 unique safe relative paths and a request key of 8-128 characters")
		return
	}
	var failure *source.Failure
	if errors.As(err, &failure) {
		problemCode(w, 409, failure.Code, "Source unavailable or unsafe: "+failure.Code)
		return
	}
	l.catalogProblem(w, err)
}
func jobRevision(raw string) (int64, error) {
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 || strconv.FormatInt(value, 10) != raw {
		return 0, jobs.ErrInvalid
	}
	return value, nil
}
func (l *listener) jobsRequest(w http.ResponseWriter, r *http.Request) {
	engine, store := l.host.jobs, l.host.store
	if engine == nil || store == nil {
		problem(w, 503, "Job service unavailable")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, 400, "Malformed query")
		return
	}
	tail := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	if r.Method == "POST" {
		if len(query) != 0 {
			problem(w, 400, "Commands do not accept query parameters")
			return
		}
		switch tail {
		case "roots/manage":
			l.manageRoot(w, r)
			return
		case "desktop/roots/managed":
			l.createManagedRoot(w, r)
			return
		case "desktop/roots/authorize", "desktop/roots/discover":
			var command AuthorizeCommand
			if !decode(w, r, &command) {
				return
			}
			root, err := engine.Authorize(r.Context(), command.Path)
			if err != nil {
				if tail == "desktop/roots/discover" && errors.Is(err, catalog.ErrRootOverlap) {
					if resolved, msg, reconciled, ok := l.resolveOverlappingDiscoverRoot(r.Context(), command.Path); ok {
						out, dtoErr := l.rootDTO(r, resolved)
						if dtoErr != nil {
							l.jobProblem(w, dtoErr)
							return
						}
						reply(w, 200, out)
						return
					} else if reconciled {
						root, err = engine.Authorize(r.Context(), command.Path)
						if err != nil {
							l.jobProblem(w, err)
							return
						}
						goto authorizedDiscover
					} else if msg != "" {
						problemCode(w, 409, "root_policy", msg)
						return
					}
				}
				l.jobProblem(w, err)
				return
			}
		authorizedDiscover:
			if tail == "desktop/roots/discover" {
				if root.Kind != "reference" {
					problem(w, 409, "This directory is already managed; scan it from Sources instead")
					return
				}
				out, err := l.rootDTO(r, root)
				if err != nil {
					l.jobProblem(w, err)
					return
				}
				reply(w, 200, out)
				return
			}
			reply(w, 200, OK{true})
			return
		case "jobs/verify":
			var command VerifyCommand
			if !decode(w, r, &command) {
				return
			}
			root, err := catalog.ParseID(command.RootID)
			if err != nil {
				problem(w, 400, "Invalid root ID")
				return
			}
			job, err := engine.Verify(r.Context(), root, command.Paths, command.RequestKey)
			if err != nil {
				l.jobProblem(w, err)
				return
			}
			reply(w, 200, jobDTO(job))
			return
		}
		parts := strings.Split(tail, "/")
		if len(parts) != 3 {
			problem(w, 404, "Job command not found")
			return
		}
		id, err := catalog.ParseID(parts[1])
		if err != nil {
			problem(w, 400, "Invalid ID")
			return
		}
		var command RevisionCommand
		if !decode(w, r, &command) {
			return
		}
		revision, err := jobRevision(command.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Invalid revision")
			return
		}
		switch {
		case parts[0] == "desktop":
			problem(w, 404, "Root command not found")
			return
		case parts[0] == "roots" && parts[2] == "revoke" && l.desktop:
			err = engine.Revoke(r.Context(), id, revision)
		case parts[0] == "jobs" && (parts[2] == "cancel" || parts[2] == "retry"):
			err = engine.Control(r.Context(), id, revision, parts[2] == "retry")
		default:
			problem(w, 404, "Command not found")
			return
		}
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		reply(w, 200, OK{true})
		return
	}
	if r.Method != "GET" {
		problem(w, 405, "GET or POST required")
		return
	}
	if tail == "roots" {
		if len(query) != 0 {
			problem(w, 400, "No root query parameters supported")
			return
		}
		roots, err := store.AuthorizedRoots(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		result := RootList{Roots: make([]RootDTO, 0, len(roots))}
		for _, root := range roots {
			dto, err := l.rootDTO(r, root)
			if err != nil {
				l.jobProblem(w, err)
				return
			}
			result.Roots = append(result.Roots, dto)
		}
		reply(w, 200, result)
		return
	}
	if tail == "jobs" {
		for key, values := range query {
			if key != "before" || len(values) != 1 {
				problem(w, 400, "Unsupported job query")
				return
			}
		}
		var before catalog.ID
		if query.Get("before") != "" {
			before, err = catalog.ParseID(query.Get("before"))
			if err != nil {
				problem(w, 400, "Invalid page boundary")
				return
			}
		}
		list, err := store.Jobs(r.Context(), before, 51)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		result := JobList{Jobs: make([]JobDTO, 0, len(list))}
		if len(list) > 50 {
			list = list[:50]
			result.NextBefore = string(list[len(list)-1].ID)
		}
		for _, job := range list {
			result.Jobs = append(result.Jobs, jobDTO(job))
		}
		reply(w, 200, result)
		return
	}
	parts := strings.Split(tail, "/")
	if len(parts) != 2 || parts[0] != "jobs" {
		problem(w, 404, "Job query not found")
		return
	}
	for key, values := range query {
		if key != "after" || len(values) != 1 {
			problem(w, 400, "Unsupported item query")
			return
		}
	}
	after := 0
	if query.Has("after") {
		after, err = strconv.Atoi(query.Get("after"))
		if err != nil || after < 0 || after > 200 {
			problem(w, 400, "Invalid item boundary")
			return
		}
	}
	id, err := catalog.ParseID(parts[1])
	if err != nil {
		problem(w, 400, "Invalid job ID")
		return
	}
	job, items, err := store.JobSnapshot(r.Context(), id, after, 101)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	result := JobDetail{Job: jobDTO(job), Items: make([]JobItemDTO, 0, len(items))}
	if len(items) > 100 {
		items = items[:100]
		result.NextAfter = int64(items[len(items)-1].Ordinal)
	}
	for _, item := range items {
		result.Items = append(result.Items, JobItemDTO{int64(item.Ordinal), item.Path, item.State, int64(item.Attempts), strconv.FormatInt(item.Bytes, 10), item.SHA256, item.Error, item.Retryable})
	}
	reply(w, 200, result)
}

func (l *listener) resolveOverlappingDiscoverRoot(ctx context.Context, rawPath string) (catalog.AuthorizedRoot, string, bool, bool) {
	if l.host.store == nil {
		return catalog.AuthorizedRoot{}, "", false, false
	}
	target := filepath.Clean(strings.TrimSpace(rawPath))
	if real, err := filepath.EvalSymlinks(target); err == nil {
		target = filepath.Clean(real)
	}
	roots, err := l.host.store.AuthorizedRoots(ctx)
	if err != nil {
		return catalog.AuthorizedRoot{}, "", false, false
	}
	normTarget := strings.ToLower(target)
	sep := string(filepath.Separator)
	var activeChildren []string
	var offlineRefChildren []catalog.AuthorizedRoot
	for _, existing := range roots {
		if existing.Forgotten {
			continue
		}
		ep := filepath.Clean(existing.Source.Path)
		if real, err := filepath.EvalSymlinks(ep); err == nil {
			ep = filepath.Clean(real)
		}
		normExisting := strings.ToLower(ep)
		name := filepath.Base(existing.Source.Path)
		if normTarget == normExisting || strings.HasPrefix(normTarget, normExisting+sep) {
			if existing.Kind != "reference" {
				return catalog.AuthorizedRoot{}, "This directory is already inside managed folder \"" + name + "\"; pick a folder outside managed storage or rescan it from Folders.", false, false
			}
			if !existing.Active {
				return catalog.AuthorizedRoot{}, "This directory is covered by offline folder \"" + name + "\"; reconnect it in the Folders tab first.", false, false
			}
			return existing, "", false, true
		}
		if strings.HasPrefix(normExisting, normTarget+sep) {
			if !existing.Active && existing.Kind == "reference" {
				offlineRefChildren = append(offlineRefChildren, existing)
			} else {
				activeChildren = append(activeChildren, "\""+name+"\"")
			}
		}
	}
	if len(activeChildren) > 0 {
		return catalog.AuthorizedRoot{}, "This folder contains already-linked active subfolder(s) (" + strings.Join(activeChildren, ", ") + "). Rescan an existing folder below, or remove the subfolder in the Folders tab before linking its parent.", false, false
	}
	if len(offlineRefChildren) > 0 {
		// All overlapping children were already removed by the user (offline reference roots).
		// Forget their retired registrations so the user can cleanly link the parent folder.
		for _, child := range offlineRefChildren {
			if err := l.host.store.ForgetDiscovery(ctx, child.ID, child.Revision); err != nil {
				return catalog.AuthorizedRoot{}, "Could not clear removed subfolder \"" + filepath.Base(child.Source.Path) + "\"; forget it in the Folders tab first.", false, false
			}
		}
		return catalog.AuthorizedRoot{}, "", true, false
	}
	return catalog.AuthorizedRoot{}, "", false, false
}
