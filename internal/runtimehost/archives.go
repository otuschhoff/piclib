package runtimehost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/importers/takeoutarchive"
	"github.com/otuschhoff/piclib/internal/source"
)

type ArchiveStartCommand struct {
	ID            string `json:"id"`
	ExpectedParts int    `json:"expectedParts"`
	Confirmed     bool   `json:"confirmed"`
}

type ArchiveActionCommand struct {
	Confirmed bool `json:"confirmed"`
}

type ArchivePartDTO struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Bytes  string `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type ArchiveEntryDTO struct {
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
	Part      int    `json:"part"`
	Bytes     string `json:"bytes"`
	SHA256    string `json:"sha256"`
}

type ArchiveDTO struct {
	ID             string            `json:"id"`
	ExpectedParts  int               `json:"expectedParts"`
	State          string            `json:"state"`
	Revision       string            `json:"revision"`
	RootID         string            `json:"rootId"`
	Error          string            `json:"error"`
	ManifestSHA256 string            `json:"manifestSha256"`
	ExpandedBytes  string            `json:"expandedBytes"`
	Parts          []ArchivePartDTO  `json:"parts"`
	Entries        []ArchiveEntryDTO `json:"entries"`
}

type ArchivesDTO struct {
	Archives []ArchiveDTO `json:"archives"`
}

func archiveDTO(a catalog.Archive) ArchiveDTO {
	out := ArchiveDTO{
		ID: a.ID, ExpectedParts: a.ExpectedParts, State: a.State, Revision: strconv.FormatInt(a.Revision, 10),
		Error: a.Error, ExpandedBytes: "0", Parts: []ArchivePartDTO{}, Entries: []ArchiveEntryDTO{},
	}
	for _, p := range a.Parts {
		out.Parts = append(out.Parts, ArchivePartDTO{p.Number, p.State, strconv.FormatInt(p.Bytes, 10), p.SHA256})
	}
	if a.State == "ready" && a.Evidence != nil && a.Evidence.Complete {
		out.RootID, out.ManifestSHA256 = string(a.RootID), a.Evidence.ManifestSHA256
		out.ExpandedBytes = strconv.FormatUint(a.Evidence.ExpandedBytes, 10)
		for _, entry := range a.Evidence.Entries {
			out.Entries = append(out.Entries, ArchiveEntryDTO{entry.Path, entry.Directory, entry.Part, strconv.FormatUint(entry.Size, 10), entry.SHA256})
		}
	}
	return out
}

func (l *listener) archiveProblem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, catalog.ErrForbidden):
		problem(w, 403, "Archive owner authority changed or access denied")
	case errors.Is(err, catalog.ErrNotFound):
		problem(w, 404, "Archive not found")
	case errors.Is(err, catalog.ErrBusy):
		problem(w, 429, "Archive quota or active migration prevents this action")
	case errors.Is(err, catalog.ErrConflict), errors.Is(err, catalog.ErrArchiveStage):
		problem(w, 409, "Archive state, identity or source grant changed")
	case errors.Is(err, catalog.ErrInvariant):
		problem(w, 400, "Invalid archive command or duplicate part")
	default:
		problem(w, 500, "Archive journal unavailable; staging retained")
	}
}

func (l *listener) archiveResponse(w http.ResponseWriter, ctx context.Context, id string, status int) {
	a, err := l.host.store.Archive(ctx, id)
	if err != nil {
		l.archiveProblem(w, err)
		return
	}
	reply(w, status, archiveDTO(a))
}

func (l *listener) archiveFailed(w http.ResponseWriter, ctx context.Context, id, code string) {
	// Cancellation cannot turn an interrupted private stage into a success. The
	// same principal/revision must still authorize this failure journal update.
	durable, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := l.host.store.FailArchive(durable, id, code); err != nil {
		l.archiveProblem(w, err)
		return
	}
	l.archiveResponse(w, durable, id, 409)
}

// archivesRequest requires the normal authenticated, CSRF-protected owner route.
// It also independently checks principal role, expiry, revocation and revision.
// The parent must wire /api/v1/archives and its subroutes; this file does not
// register routes or enable ordinary scanning/reference adoption of stage roots.
//
// Contract:
//   - POST /api/v1/archives/start accepts ArchiveStartCommand.
//   - GET /api/v1/archives returns ArchivesDTO, GET /{id} returns ArchiveDTO.
//   - POST /{id}/parts streams multipart/form-data file fields part-1..part-N.
//     Partial sets remain incomplete; retries may supply missing parts only.
//   - POST /{id}/extract accepts ArchiveActionCommand with confirmed=true.
//   - DELETE /{id} or POST /{id}/discard requires the same confirmation body.
//
// Successful commands return ArchiveDTO with HTTP 200. Persisted ingestion
// failures return ArchiveDTO with HTTP 409 and a fixed, path-free Error code.
// Missing parts return incomplete/missing_parts, never ready. Authentication,
// malformed commands, missing IDs and capacity conflicts use APIProblem with
// 403/400/404/429 respectively. RootID/Entries/ManifestSHA256 appear only ready.
// Byte counts and revisions are decimal strings; no private paths or credentials
// are serialized. The parent must register migration 019, add owner route/CSRF
// checks, register the DTOs with its generator, reject Store.ArchiveRoot roots
// from ordinary scanning/reference previews, and use ArchiveReadyRoot only for
// explicit owner classification or managed-copy migration.
func (l *listener) archivesRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if l.host.store == nil {
		problem(w, 503, "Archives require a durable catalog")
		return
	}
	if !session.principal.Allows(catalog.AdminLibrary) || !session.expires.After(l.host.now()) {
		problem(w, 403, "Current owner session required")
		return
	}
	select {
	case <-session.revoked:
		problem(w, 403, "Owner session revoked")
		return
	default:
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Archive queries unsupported")
		return
	}
	if !l.host.importMu.TryLock() {
		problem(w, 429, "Archive/import work busy; retry after current work")
		return
	}
	defer l.host.importMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), min(3*time.Minute, session.expires.Sub(l.host.now())))
	defer cancel()
	ctx = catalog.WithAuthority(ctx, catalog.Authority{Principal: session.principal, Capability: catalog.AdminLibrary, Action: r.Method + " archives"})
	if session.revoked != nil {
		go func() {
			select {
			case <-session.revoked:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	r = r.WithContext(ctx)
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(3 * time.Minute))
	defer controller.SetReadDeadline(time.Time{})
	if err := l.host.store.RecoverArchives(ctx); err != nil {
		l.archiveProblem(w, err)
		return
	}
	const prefix = "/api/v1/archives"
	if r.URL.Path == prefix {
		if r.Method != "GET" {
			problem(w, 405, "GET required")
			return
		}
		items, err := l.host.store.Archives(ctx)
		if err != nil {
			l.archiveProblem(w, err)
			return
		}
		out := ArchivesDTO{Archives: []ArchiveDTO{}}
		for _, a := range items {
			out.Archives = append(out.Archives, archiveDTO(a))
		}
		reply(w, 200, out)
		return
	}
	if r.URL.Path == prefix+"/start" && r.Method == "POST" {
		l.startArchive(w, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, prefix+"/") {
		problem(w, 404, "Archive route not found")
		return
	}
	segments := strings.Split(strings.TrimPrefix(r.URL.Path, prefix+"/"), "/")
	if len(segments) > 2 {
		problem(w, 404, "Archive route not found")
		return
	}
	id, err := uuid.Parse(segments[0])
	if err != nil || id.String() != segments[0] {
		problem(w, 400, "Canonical archive UUID required")
		return
	}
	a, err := l.host.store.Archive(ctx, id.String())
	if err != nil {
		l.archiveProblem(w, err)
		return
	}
	if len(segments) == 1 && r.Method == "GET" {
		reply(w, 200, archiveDTO(a))
		return
	}
	discard := len(segments) == 1 && r.Method == "DELETE" || len(segments) == 2 && segments[1] == "discard" && r.Method == "POST"
	if discard {
		var input ArchiveActionCommand
		if !decode(w, r, &input) {
			return
		}
		if !input.Confirmed {
			problem(w, 400, "Explicit private staging discard confirmation required")
			return
		}
		l.discardArchive(w, r, a)
		return
	}
	if len(segments) != 2 || r.Method != "POST" {
		problem(w, 405, "POST archive action required")
		return
	}
	switch segments[1] {
	case "parts":
		l.uploadArchiveParts(w, r, a)
	case "extract":
		var input ArchiveActionCommand
		if !decode(w, r, &input) {
			return
		}
		if !input.Confirmed {
			problem(w, 400, "Explicit bounded ZIP extraction confirmation required")
			return
		}
		l.extractArchive(w, r, a)
	default:
		problem(w, 404, "Archive action not found")
	}
}

func (l *listener) startArchive(w http.ResponseWriter, r *http.Request) {
	var input ArchiveStartCommand
	if !decode(w, r, &input) {
		return
	}
	id, err := uuid.Parse(input.ID)
	if err != nil || id.String() != input.ID || !input.Confirmed || input.ExpectedParts < 1 || input.ExpectedParts > catalog.ArchiveMaxParts {
		problem(w, 400, "Confirmed canonical UUID and 1-16 declared ZIP parts required")
		return
	}
	if old, err := l.host.store.Archive(r.Context(), input.ID); err == nil {
		if old.ExpectedParts != input.ExpectedParts {
			problem(w, 409, "Archive UUID already used with a different declaration")
			return
		}
		reply(w, 200, archiveDTO(old))
		return
	} else if !errors.Is(err, catalog.ErrNotFound) {
		l.archiveProblem(w, err)
		return
	}
	if err := l.host.store.CreateArchive(r.Context(), input.ID, input.ExpectedParts); err != nil {
		l.archiveProblem(w, err)
		return
	}
	base, err := source.ArchiveStagingRoot(l.host.root, true)
	if err != nil {
		l.archiveFailed(w, r.Context(), input.ID, "staging_identity_changed")
		return
	}
	space, err := base.InspectDestination(r.Context(), nil)
	if err != nil || space.ReadOnly || space.AvailableBytes < catalog.ArchiveMaxInputBytes+catalog.ArchiveMaxExpanded+catalog.ArchiveDiskHeadroom {
		l.archiveFailed(w, r.Context(), input.ID, "disk_budget")
		return
	}
	root, stamp, err := base.CreateArchiveStage(input.ID)
	if err != nil {
		l.archiveFailed(w, r.Context(), input.ID, "staging_identity_changed")
		return
	}
	_, parts, opened, err := root.ArchiveDirectory("parts", true)
	if err != nil {
		l.archiveFailed(w, r.Context(), input.ID, "staging_identity_changed")
		return
	}
	opened.Close()
	if err := l.host.store.AttachArchiveStage(r.Context(), input.ID, catalog.ArchiveStage{Root: root, Stamp: stamp, Parts: parts}); err != nil {
		l.archiveFailed(w, r.Context(), input.ID, "interrupted")
		return
	}
	l.archiveResponse(w, r.Context(), input.ID, 200)
}

func (l *listener) archiveStage(a catalog.Archive) (source.Root, *os.Root, error) {
	if a.Stage == nil {
		return source.Root{}, nil, fmt.Errorf("archive stage was not journaled")
	}
	base, err := source.ArchiveStagingRoot(l.host.root, false)
	if err != nil {
		return source.Root{}, nil, err
	}
	root, opened, err := base.OpenArchiveStage(a.ID, a.Stage.Stamp)
	if err == nil && (root.Identity != a.Stage.Root.Identity || root.Path != a.Stage.Root.Path) {
		opened.Close()
		return source.Root{}, nil, fmt.Errorf("archive stage identity changed")
	}
	return root, opened, err
}

func archivePartName(number int) string { return fmt.Sprintf("part-%d.zip", number) }

func (l *listener) uploadArchiveParts(w http.ResponseWriter, r *http.Request, a catalog.Archive) {
	if a.State != "incomplete" {
		problem(w, 409, "Archive is not accepting missing declared parts")
		return
	}
	root, opened, err := l.archiveStage(a)
	if err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "staging_identity_changed")
		return
	}
	opened.Close()
	partsRoot, stamp, directory, err := root.ArchiveDirectory("parts", false)
	if err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "staging_identity_changed")
		return
	}
	directory.Close()
	if !source.SameDirectory(stamp, a.Stage.Parts) {
		l.archiveFailed(w, r.Context(), a.ID, "staging_identity_changed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, catalog.ArchiveMaxInputBytes+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		problem(w, 400, "Streaming multipart/form-data with part-N ZIP files required")
		return
	}
	if err := l.host.store.BeginArchiveUpload(r.Context(), a.ID); err != nil {
		l.archiveProblem(w, err)
		return
	}
	seen := make(map[int]bool)
	var total int64
	for _, existing := range a.Parts {
		seen[existing.Number] = true
		total += existing.Bytes
	}
	received := 0
	for {
		filePart, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			l.archiveFailed(w, r.Context(), a.ID, "upload_failed")
			return
		}
		name := filePart.FormName()
		number, parseErr := strconv.Atoi(strings.TrimPrefix(name, "part-"))
		if parseErr != nil || name != "part-"+strconv.Itoa(number) || number < 1 || number > a.ExpectedParts ||
			seen[number] || filePart.FileName() == "" || strings.ToLower(path.Ext(filePart.FileName())) != ".zip" {
			l.archiveFailed(w, r.Context(), a.ID, "upload_failed")
			return
		}
		seen[number] = true
		limit := min(catalog.ArchiveMaxPartBytes, catalog.ArchiveMaxInputBytes-total)
		space, spaceErr := partsRoot.InspectDestination(r.Context(), nil)
		if spaceErr != nil || space.ReadOnly || space.AvailableBytes < limit+catalog.ArchiveDiskHeadroom {
			l.archiveFailed(w, r.Context(), a.ID, "disk_budget")
			return
		}
		if err := l.host.store.ReserveArchivePart(r.Context(), a.ID, number); err != nil {
			l.archiveFailed(w, r.Context(), a.ID, "upload_failed")
			return
		}
		file, initial, err := partsRoot.CreateArchivePart(archivePartName(number))
		if err != nil {
			l.archiveFailed(w, r.Context(), a.ID, "staging_identity_changed")
			return
		}
		if err := l.host.store.OwnArchivePart(r.Context(), a.ID, number, initial); err != nil {
			file.Close()
			l.archiveFailed(w, r.Context(), a.ID, "interrupted")
			return
		}
		sig, hash, writeErr := source.WriteArchivePart(r.Context(), file, initial, filePart, limit)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			l.archiveFailed(w, r.Context(), a.ID, "upload_failed")
			return
		}
		if err := l.host.store.CompleteArchivePart(r.Context(), a.ID, number, sig, hash); err != nil {
			l.archiveFailed(w, r.Context(), a.ID, "interrupted")
			return
		}
		total += sig.Size
		received++
	}
	if received == 0 {
		l.archiveFailed(w, r.Context(), a.ID, "upload_failed")
		return
	}
	if err := l.host.store.FinishArchiveUpload(r.Context(), a.ID); err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "interrupted")
		return
	}
	l.archiveResponse(w, r.Context(), a.ID, 200)
}

func (l *listener) extractArchive(w http.ResponseWriter, r *http.Request, a catalog.Archive) {
	if a.State != "uploaded" {
		// Incomplete sets remain visibly incomplete, never an extraction report.
		l.archiveResponse(w, r.Context(), a.ID, 409)
		return
	}
	if err := l.host.store.BeginArchiveExtraction(r.Context(), a.ID); err != nil {
		l.archiveProblem(w, err)
		return
	}
	root, opened, err := l.archiveStage(a)
	if err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "staging_identity_changed")
		return
	}
	opened.Close()
	partsRoot, stamp, dir, err := root.ArchiveDirectory("parts", false)
	if err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "staging_identity_changed")
		return
	}
	dir.Close()
	if !source.SameDirectory(stamp, a.Stage.Parts) {
		l.archiveFailed(w, r.Context(), a.ID, "staging_identity_changed")
		return
	}
	state, err := root.InspectDestination(r.Context(), nil)
	if err != nil || state.ReadOnly || state.AvailableBytes < catalog.ArchiveMaxExpanded+catalog.ArchiveDiskHeadroom {
		l.archiveFailed(w, r.Context(), a.ID, "disk_budget")
		return
	}
	extracted, expanded, destination, err := root.ArchiveDirectory("expanded", true)
	if err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "staging_identity_changed")
		return
	}
	defer destination.Close()
	if err := l.host.store.OwnArchiveExpanded(r.Context(), a.ID, expanded); err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "interrupted")
		return
	}
	var files []*os.File
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	var parts []takeoutarchive.Part
	for _, p := range a.Parts {
		if p.State != "complete" || p.Signature == nil {
			l.archiveFailed(w, r.Context(), a.ID, "interrupted")
			return
		}
		file, err := partsRoot.OpenArchivePart(archivePartName(p.Number), *p.Signature)
		if err != nil {
			l.archiveFailed(w, r.Context(), a.ID, "staging_identity_changed")
			return
		}
		files = append(files, file)
		parts = append(parts, takeoutarchive.Part{Number: p.Number, Name: archivePartName(p.Number), Reader: file, Size: p.Bytes})
	}
	report, err := takeoutarchive.Extract(r.Context(), destination, a.ExpectedParts, parts, catalog.ArchiveLimits())
	if err != nil {
		code := "extraction_failed"
		switch {
		case errors.Is(err, takeoutarchive.ErrLimit):
			code = "extraction_limit"
		case errors.Is(err, takeoutarchive.ErrUnsupported):
			code = "unsupported_archive"
		case errors.Is(err, takeoutarchive.ErrInvalid):
			code = "unsafe_archive"
		case r.Context().Err() != nil:
			code = "interrupted"
		}
		l.archiveFailed(w, r.Context(), a.ID, code)
		return
	}
	if err := syncArchiveTree(r.Context(), destination, report); err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "extraction_failed")
		return
	}
	if _, err := l.host.store.CompleteArchive(r.Context(), a.ID, extracted, report); err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "interrupted")
		return
	}
	l.archiveResponse(w, r.Context(), a.ID, 200)
}

func syncArchiveTree(ctx context.Context, root *os.Root, report takeoutarchive.Report) error {
	directories := map[string]bool{".": true}
	for _, entry := range report.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Directory {
			directories[entry.Path] = true
		} else {
			file, err := root.OpenFile(entry.Path, os.O_RDWR, 0)
			if err != nil {
				return err
			}
			err = errors.Join(file.Sync(), file.Close())
			if err != nil {
				return err
			}
		}
		for parent := path.Dir(entry.Path); parent != "."; parent = path.Dir(parent) {
			directories[parent] = true
		}
	}
	// Children must be durable before their parent directory entry is committed.
	names := make([]string, 0, len(directories))
	for name := range directories {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.Count(names[i], "/"), strings.Count(names[j], "/")
		if a == b {
			return names[i] > names[j]
		}
		return a > b
	})
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, err := root.Open(name)
		if err != nil {
			return err
		}
		err = errors.Join(file.Sync(), file.Close())
		if err != nil {
			return err
		}
	}
	return nil
}

func (l *listener) discardArchive(w http.ResponseWriter, r *http.Request, a catalog.Archive) {
	if a.State == "discarded" {
		reply(w, 200, archiveDTO(a))
		return
	}
	if err := l.host.store.BeginArchiveDiscard(r.Context(), a.ID); err != nil {
		l.archiveProblem(w, err)
		return
	}
	base, err := source.ArchiveStagingRoot(l.host.root, false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := l.host.store.FinishArchiveDiscard(r.Context(), a.ID); err != nil {
				l.archiveProblem(w, err)
				return
			}
			l.archiveResponse(w, r.Context(), a.ID, 200)
			return
		}
		l.archiveFailed(w, r.Context(), a.ID, "discard_failed")
		return
	}
	var stamp *source.DirectoryStamp
	if a.Stage != nil {
		stamp = &a.Stage.Stamp
	}
	if err := base.RemoveArchiveStage(a.ID, stamp); err != nil {
		l.archiveFailed(w, r.Context(), a.ID, "discard_failed")
		return
	}
	if err := l.host.store.FinishArchiveDiscard(r.Context(), a.ID); err != nil {
		l.archiveProblem(w, err)
		return
	}
	l.archiveResponse(w, r.Context(), a.ID, 200)
}
