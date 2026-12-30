package runtimehost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/importers/migration"
	"github.com/otuschhoff/piclib/internal/importers/takeout"
	"github.com/otuschhoff/piclib/internal/source"
)

type CollectionDTO struct {
	Staged        bool   `json:"staged"`
	ID            string `json:"id"`
	RootID        string `json:"rootId"`
	Path          string `json:"path"`
	Type          string `json:"type"`
	State         string `json:"state"`
	Namespace     string `json:"namespace"`
	Classifier    string `json:"classifier"`
	Evidence      string `json:"evidence"`
	Fingerprint   string `json:"fingerprint"`
	Revision      string `json:"revision"`
	RootRevision  string `json:"rootRevision"`
	ScanJob       string `json:"scanJob"`
	ImportedAt    string `json:"importedAt"`
	ImportedCount int    `json:"importedCount"`
	TotalCount    int    `json:"totalCount"`
}
type CollectionsDTO struct {
	Collections []CollectionDTO `json:"collections"`
}
type ArchiveClassificationCommand struct {
	ArchiveID string `json:"archiveId"`
	Confirmed bool   `json:"confirmed"`
}
type CollectionCommand struct {
	ID          string `json:"id"`
	Revision    string `json:"revision"`
	Fingerprint string `json:"fingerprint"`
	Confirmed   bool   `json:"confirmed"`
}
type TakeoutChoiceDTO struct {
	Sidecar string `json:"sidecar"`
	Media   string `json:"media"`
}
type TakeoutPreviewCommand struct {
	Mode      string             `json:"mode"`
	ID        string             `json:"id"`
	Choices   []TakeoutChoiceDTO `json:"choices"`
	Selection []string           `json:"selection"`
}
type TakeoutAssociationDTO struct {
	Sidecar    string   `json:"sidecar"`
	Media      string   `json:"media"`
	Method     string   `json:"method"`
	Status     string   `json:"status"`
	Candidates []string `json:"candidates"`
}
type TakeoutPreviewDTO struct {
	Mode         string                  `json:"mode"`
	Collection   CollectionDTO           `json:"collection"`
	Snapshot     string                  `json:"snapshot"`
	Ready        bool                    `json:"ready"`
	Complete     bool                    `json:"complete"`
	Assets       int                     `json:"assets"`
	Albums       int                     `json:"albums"`
	Reused       int                     `json:"reused"`
	Associations []TakeoutAssociationDTO `json:"associations"`
	Report       string                  `json:"report"`
	Manifest     string                  `json:"manifest"`
}
type TakeoutPrepareCommand struct {
	ID              string   `json:"id"`
	Snapshot        string   `json:"snapshot"`
	RequestID       string   `json:"requestId"`
	DestinationRoot string   `json:"destinationRoot"`
	DefaultTags     []string `json:"defaultTags"`
	DefaultAlbum    string   `json:"defaultAlbum"`
	Confirmed       bool     `json:"confirmed"`
}
type TakeoutFilesCommand struct {
	ID    string `json:"id"`
	After string `json:"after"`
}
type TakeoutFileDTO struct {
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Bytes    string `json:"bytes"`
	Error    string `json:"error"`
	Imported bool   `json:"imported"`
}
type TakeoutFilesDTO struct {
	Files []TakeoutFileDTO `json:"files"`
	Next  string           `json:"next"`
	Total int              `json:"total"`
}

func collectionDTO(scope catalog.CollectionScope) CollectionDTO {
	return CollectionDTO{scope.Staged, scope.ID, string(scope.RootID), scope.Path, scope.Type, scope.State, scope.Namespace, scope.Classifier, scope.Evidence, scope.Fingerprint, strconv.FormatInt(scope.Revision, 10), strconv.FormatInt(scope.RootRevision, 10), string(scope.ScanJob), "", 0, 0}
}

func (h *Host) zipHashCachePath() string {
	if h.root == "" {
		return ""
	}
	return filepath.Join(h.root, "zip-hashes.json")
}

func (h *Host) loadZipHashesLocked() {
	if h.zipHashLoaded {
		return
	}
	h.zipHashLoaded = true
	if h.zipHashes == nil {
		h.zipHashes = map[string]string{}
	}
	p := h.zipHashCachePath()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var loaded map[string]string
	if json.Unmarshal(raw, &loaded) == nil {
		for k, v := range loaded {
			if len(v) == 64 {
				h.zipHashes[k] = v
			}
		}
	}
}

func (h *Host) saveZipHashesLocked() {
	p := h.zipHashCachePath()
	if p == "" || len(h.zipHashes) == 0 {
		return
	}
	raw, err := json.Marshal(h.zipHashes)
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, raw, 0600) == nil {
		_ = os.Rename(tmp, p)
	}
}

func (h *Host) lookupZipSHA256(rootPath string, rootID catalog.ID, relPath string, size, modNS int64) (string, bool) {
	cacheKey := fmt.Sprintf("%s:%s:%d:%d", rootID, relPath, size, modNS)
	h.zipHashMu.Lock()
	h.loadZipHashesLocked()
	if sha, ok := h.zipHashes[cacheKey]; ok {
		h.zipHashMu.Unlock()
		return sha, true
	}
	// Hash small ZIPs (<64 MiB) synchronously; warm multi-GB Takeout ZIPs in
	// the background so GET /api/v1/collections responds immediately instead of
	// hanging the UI for 10+ seconds on startup.
	if size > 64<<20 {
		if h.zipHashInFlight == nil {
			h.zipHashInFlight = map[string]bool{}
		}
		if !h.zipHashInFlight[cacheKey] {
			h.zipHashInFlight[cacheKey] = true
			go func() {
				defer func() {
					h.zipHashMu.Lock()
					delete(h.zipHashInFlight, cacheKey)
					h.zipHashMu.Unlock()
				}()
				_, _ = h.computeZipSHA256(rootPath, cacheKey, relPath)
			}()
		}
		h.zipHashMu.Unlock()
		return "", false
	}
	h.zipHashMu.Unlock()
	sha, err := h.computeZipSHA256(rootPath, cacheKey, relPath)
	if err != nil {
		return "", false
	}
	return sha, true
}

func (h *Host) computeZipSHA256(rootPath, cacheKey, relPath string) (string, error) {
	srcRoot, err := os.OpenRoot(rootPath)
	if err != nil {
		return "", err
	}
	defer srcRoot.Close()
	f, err := srcRoot.Open(relPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	sha := hex.EncodeToString(sum.Sum(nil))
	h.zipHashMu.Lock()
	h.loadZipHashesLocked()
	h.zipHashes[cacheKey] = sha
	h.saveZipHashesLocked()
	h.zipHashMu.Unlock()
	return sha, nil
}

func (l *listener) collectionsRequest(w http.ResponseWriter, r *http.Request, session ownerSession) {
	if l.host.store == nil || l.host.scanner == nil {
		problem(w, 503, "Collection discovery is unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Collection routes do not accept query parameters")
		return
	}
	part := strings.TrimPrefix(r.URL.Path, "/api/v1/collections")
	if r.Method == "GET" && part == "" {
		scopes, err := l.host.store.Collections(r.Context())
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		var importedBySize map[int64]map[string]string
		var completedDirs map[string]string
		var importedCounts map[string]int
		for _, scope := range scopes {
			if scope.Type == "google_photos_takeout_zip" && scope.State != "missing" && importedBySize == nil {
				importedBySize, _ = l.host.store.ImportedArchiveParts(r.Context())
			}
			if scope.Type == "google_photos_takeout" && scope.State != "missing" && completedDirs == nil {
				completedDirs, _ = l.host.store.CompletedMigrationLibraries(r.Context())
				importedCounts, _ = l.host.store.ImportedManagedMediaCounts(r.Context())
			}
		}
		rootGrants := map[catalog.ID]catalog.AuthorizedRoot{}
		rootPaths := map[catalog.ID]string{}
		out := CollectionsDTO{Collections: []CollectionDTO{}}
		for _, scope := range scopes {
			if scope.Staged {
				if _, err := l.host.store.AuthorizedRoot(r.Context(), scope.RootID); errors.Is(err, catalog.ErrForbidden) {
					continue
				} else if err != nil {
					l.jobProblem(w, err)
					return
				}
			}
			dto := collectionDTO(scope)
			if scope.Type == "google_photos_takeout" && scope.State != "missing" {
				imported := importedCounts[scope.Namespace]
				dto.ImportedCount = imported
				if ts, matched := completedDirs[scope.Namespace]; matched {
					grant, seen := rootGrants[scope.RootID]
					if !seen {
						if g, gErr := l.host.store.AuthorizedRoot(r.Context(), scope.RootID); gErr == nil {
							grant = g
						}
						rootGrants[scope.RootID] = grant
					}
					total := l.takeoutImageCount(r.Context(), scope, grant)
					dto.TotalCount = total
					// Only mark the folder as fully imported when every
					// supported photo in the folder is accounted for.
					if total == 0 || imported >= total {
						dto.ImportedAt = ts
					}
				}
			}
			if scope.Type == "google_photos_takeout_zip" && scope.State != "missing" && len(importedBySize) > 0 {
				rp, seenRoot := rootPaths[scope.RootID]
				if !seenRoot {
					if g, gErr := l.host.store.AuthorizedRoot(r.Context(), scope.RootID); gErr == nil && g.Active && !g.Forgotten {
						rp = g.Source.Path
					}
					rootPaths[scope.RootID] = rp
				}
				if rp != "" {
					if srcRoot, openErr := os.OpenRoot(rp); openErr == nil {
						if info, statErr := srcRoot.Stat(scope.Path); statErr == nil && info.Mode().IsRegular() {
							if hashes, sizeMatch := importedBySize[info.Size()]; sizeMatch {
								if sha, ready := l.host.lookupZipSHA256(rp, scope.RootID, scope.Path, info.Size(), info.ModTime().UnixNano()); ready {
									if ts, matched := hashes[sha]; matched {
										dto.ImportedAt = ts
									}
								}
							}
						}
						srcRoot.Close()
					}
				}
			}
			out.Collections = append(out.Collections, dto)
		}
		reply(w, 200, out)
		return
	}
	if r.Method == "GET" {
		id := strings.TrimPrefix(part, "/")
		if value, err := uuid.Parse(id); err != nil || value.String() != id {
			problem(w, 400, "Canonical collection UUID required")
			return
		}
		scope, err := l.host.store.Collection(r.Context(), id)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		if scope.Staged {
			if _, err := l.host.store.AuthorizedRoot(r.Context(), scope.RootID); err != nil {
				l.jobProblem(w, err)
				return
			}
		}
		preview, err := l.host.store.CollectionPreview(r.Context(), id)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		var report takeout.Report
		if err := json.Unmarshal([]byte(preview.Report), &report); err != nil {
			l.jobProblem(w, err)
			return
		}
		reply(w, 200, takeoutPreviewDTO(scope, preview, report))
		return
	}
	if r.Method != "POST" {
		problem(w, 405, "POST required")
		return
	}
	if part == "/preview" {
		l.previewTakeout(w, r)
		return
	}
	if part == "/archive" {
		var input ArchiveClassificationCommand
		if !decode(w, r, &input) {
			return
		}
		if !input.Confirmed {
			problem(w, 400, "Explicit private archive classification approval required")
			return
		}
		root, err := l.host.store.ArchiveReadyRoot(r.Context(), input.ArchiveID)
		if err != nil {
			l.archiveProblem(w, err)
			return
		}
		job, err := l.host.scanner.ClassifyArchive(r.Context(), root, uuid.NewString())
		if err != nil {
			l.archiveProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, jobDTO(job))
		return
	}
	if part == "/files" {
		l.takeoutFiles(w, r)
		return
	}
	if part == "/prepare" {
		l.prepareTakeout(w, r, session)
		return
	}
	if part != "/review" && part != "/discover" {
		problem(w, 404, "Collection route unavailable")
		return
	}
	var input CollectionCommand
	if !decode(w, r, &input) {
		return
	}
	scope, grant, err := l.takeoutScope(r.Context(), input.ID, false)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	expected, err := jobRevision(input.Revision)
	if err != nil || !input.Confirmed || expected != scope.Revision || input.Fingerprint != scope.Fingerprint {
		problem(w, 409, "Explicit approval of the current collection evidence/revision required")
		return
	}
	boundary, err := grant.Source.InspectCollection(r.Context(), scope.Path)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	if boundary == nil || boundary.Type != scope.Type || boundary.Fingerprint != scope.Fingerprint {
		problem(w, 409, "Collection evidence changed; rediscover the authorized root and review again")
		return
	}
	if part == "/review" {
		if err := l.host.store.ReviewCollection(r.Context(), scope.ID, scope.Fingerprint, expected); err != nil {
			l.organizationProblem(w, err)
			return
		}
		current, err := l.host.store.Collection(r.Context(), scope.ID)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, collectionDTO(current))
		return
	}
	job, err := l.host.scanner.StartCollection(r.Context(), scope, uuid.NewString())
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	l.host.Invalidate()
	reply(w, 200, jobDTO(job))
}

func (l *listener) takeoutScope(ctx context.Context, id string, reviewed bool) (scope catalog.CollectionScope, grant catalog.AuthorizedRoot, err error) {
	value, parseErr := uuid.Parse(id)
	if parseErr != nil || value.String() != id {
		return scope, grant, fmt.Errorf("%w: canonical collection UUID required", catalog.ErrInvariant)
	}
	scope, err = l.host.store.Collection(ctx, id)
	if err != nil {
		return
	}
	if scope.Type != "google_photos_takeout" || scope.State == "missing" || reviewed && scope.State != "reviewed" {
		err = fmt.Errorf("%w: this collection is unsupported or requires fresh review", catalog.ErrConflict)
		return
	}
	grant, err = l.host.store.AuthorizedRoot(ctx, scope.RootID)
	if err == nil && (!grant.Active || grant.Revision != scope.RootRevision) {
		err = fmt.Errorf("%w: collection grant changed", catalog.ErrConflict)
	}
	return
}

func isTakeoutWrapperDir(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "takeout" || strings.HasPrefix(lower, "takeout-") || strings.HasPrefix(lower, "takeout ")
}

func splitTakeoutScopePath(scopePath string) (outerParent, product string, ok bool) {
	if scopePath == "" {
		return "", "", false
	}
	wrapperPath := path.Dir(scopePath)
	if wrapperPath == "." || wrapperPath == "/" {
		return "", "", false
	}
	if !isTakeoutWrapperDir(path.Base(wrapperPath)) {
		return "", "", false
	}
	return path.Dir(wrapperPath), path.Base(scopePath), true
}

func (l *listener) siblingTakeoutPrefixes(ctx context.Context, scope catalog.CollectionScope) []string {
	outerParent, product, ok := splitTakeoutScopePath(scope.Path)
	if !ok {
		return nil
	}
	scopes, err := l.host.store.Collections(ctx)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, other := range scopes {
		if other.ID == scope.ID || other.RootID != scope.RootID || other.RootRevision != scope.RootRevision || other.State == "missing" {
			continue
		}
		if other.Type != "google_photos_takeout" && other.Type != "ambiguous" {
			continue
		}
		otherParent, otherProduct, ok := splitTakeoutScopePath(other.Path)
		if !ok || otherParent != outerParent || !strings.EqualFold(otherProduct, product) {
			continue
		}
		if !seen[other.Path] {
			seen[other.Path] = true
			out = append(out, other.Path)
		}
	}
	sort.Strings(out)
	return out
}

func (l *listener) takeoutImageCount(ctx context.Context, scope catalog.CollectionScope, grant catalog.AuthorizedRoot) int {
	if !grant.Active || grant.Forgotten || grant.Revision != scope.RootRevision {
		return 0
	}
	cacheKey := scope.ID + ":" + scope.Fingerprint
	l.host.takeoutFilesMu.Lock()
	if count, ok := l.host.takeoutCountsCache[cacheKey]; ok {
		l.host.takeoutFilesMu.Unlock()
		return count
	}
	if cached, ok := l.host.takeoutFilesCache[cacheKey]; ok && time.Now().Before(cached.expires) {
		count := 0
		for _, entry := range cached.entries {
			if entry.Kind == "image" {
				count++
			}
		}
		if l.host.takeoutCountsCache == nil {
			l.host.takeoutCountsCache = map[string]int{}
		}
		l.host.takeoutCountsCache[cacheKey] = count
		l.host.takeoutFilesMu.Unlock()
		return count
	}
	l.host.takeoutFilesMu.Unlock()

	if err := grant.Source.Available(); err != nil {
		return 0
	}
	count := 0
	if err := grant.Source.WalkTakeout(ctx, scope.Path, func(entry source.Entry) error {
		if entry.Kind == "image" {
			count++
		}
		return nil
	}); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			l.host.takeoutFilesMu.Lock()
			if l.host.takeoutCountsCache == nil {
				l.host.takeoutCountsCache = map[string]int{}
			}
			l.host.takeoutCountsCache[cacheKey] = 0
			l.host.takeoutFilesMu.Unlock()
		}
		return 0
	}
	l.host.takeoutFilesMu.Lock()
	if l.host.takeoutCountsCache == nil {
		l.host.takeoutCountsCache = map[string]int{}
	}
	l.host.takeoutCountsCache[cacheKey] = count
	l.host.takeoutFilesMu.Unlock()
	return count
}

func (l *listener) takeoutInventory(ctx context.Context, scope catalog.CollectionScope, grant catalog.AuthorizedRoot, selection []string, choices []takeout.Choice) (files []takeout.File, checks []catalog.MigrationCheck, err error) {
	if len(selection) > 100 || len(choices) > 100 {
		return nil, nil, fmt.Errorf("%w: select at most 100 media and association choices per batch", catalog.ErrInvariant)
	}
	selected, sidecars := map[string]bool{}, map[string]bool{}
	for _, name := range selection {
		if source.Relative(name) != nil || !catalog.WithinCollection(name, scope.Path) || selected[name] {
			return nil, nil, fmt.Errorf("%w: invalid, duplicate or out-of-collection selection", catalog.ErrInvariant)
		}
		selected[name] = true
		sidecars[name+".json"] = true
		sidecars[name+".supplemental-metadata.json"] = true
	}
	for _, choice := range choices {
		if source.Relative(choice.Sidecar) != nil || !catalog.WithinCollection(choice.Sidecar, scope.Path) || len(selection) > 0 && !selected[choice.Media] {
			return nil, nil, fmt.Errorf("%w: manual association lies outside this collection/batch", catalog.ErrInvariant)
		}
		sidecars[choice.Sidecar] = true
	}
	boundary, err := grant.Source.InspectCollection(ctx, scope.Path)
	if err != nil {
		return nil, nil, err
	}
	if boundary == nil || boundary.Type != scope.Type || boundary.Fingerprint != scope.Fingerprint {
		return nil, nil, fmt.Errorf("%w: changed collection evidence requires rediscovery", catalog.ErrConflict)
	}
	verifier := &source.Verifier{}
	files, checks = []takeout.File{}, []catalog.MigrationCheck{}
	var metadataBytes int64
	found := map[string]bool{}
	walkedImages := map[string]bool{}
	walkedSidecars := map[string]bool{}
	seenWalked := map[string]bool{}
	walkPrefixes := []string{scope.Path}
	if len(selection) > 0 {
		// Walk only the unique subdirectories containing the selected batch
		// instead of re-walking all tens of thousands of files in the Takeout
		// root on every 50-photo batch.
		dirSet := map[string]bool{}
		fallbackFull := false
		addDir := func(rel string) {
			d := path.Dir(rel)
			if d == "." {
				d = ""
			}
			if d == scope.Path || !catalog.WithinCollection(d, scope.Path) {
				fallbackFull = true
				return
			}
			dirSet[d] = true
		}
		for _, name := range selection {
			addDir(name)
		}
		for _, c := range choices {
			addDir(c.Media)
			addDir(c.Sidecar)
		}
		if !fallbackFull && len(dirSet) > 0 {
			dirs := make([]string, 0, len(dirSet))
			for d := range dirSet {
				dirs = append(dirs, d)
			}
			sort.Strings(dirs)
			// Drop any subdir already covered by a shorter ancestor in dirs.
			minimal := make([]string, 0, len(dirs))
			for _, d := range dirs {
				covered := false
				for _, prev := range minimal {
					if strings.HasPrefix(d, prev+"/") {
						covered = true
						break
					}
				}
				if !covered {
					minimal = append(minimal, d)
				}
			}
			walkPrefixes = minimal
		}
	}
	visitEntry := func(entry source.Entry) error {
		if seenWalked[entry.Path] {
			return nil
		}
		seenWalked[entry.Path] = true
		if len(selection) > 0 && !selected[entry.Path] && !sidecars[entry.Path] && !(entry.Kind == "metadata" && takeoutSidecarMatchesSelection(entry.Path, selected)) {
			return nil
		}
		if entry.Error != "" && entry.Error != "unsupported_format" {
			return fmt.Errorf("%w: %s: %s", catalog.ErrConflict, entry.Path, entry.Error)
		}
		if entry.Kind != "image" && entry.Kind != "metadata" && entry.Kind != "unsupported" && entry.Kind != "sidecar" {
			return nil
		}
		if len(files) >= takeout.MaxFiles {
			return fmt.Errorf("%w: Takeout batch exceeds %d files; split into narrower collections", catalog.ErrInvariant, takeout.MaxFiles)
		}
		sig := entry.Signature
		if entry.Kind == "unsupported" {
			var err error
			sig, err = grant.Source.Inspect(entry.Path)
			if err != nil {
				return err
			}
		}
		value := takeout.File{Path: entry.Path}
		if entry.Kind == "metadata" {
			metadataBytes += sig.Size
			if sig.Size > takeout.MaxSidecarBytes || metadataBytes > takeout.MaxMetadataBytes {
				return fmt.Errorf("%w: Takeout JSON exceeds the per-file metadata budget", catalog.ErrInvariant)
			}
		}
		result, err := verifier.Verify(ctx, grant.Source, entry.Path, sig, nil)
		if err != nil {
			return err
		}
		value.SHA256 = result.SHA256
		switch entry.Kind {
		case "metadata":
			value.Format = "json"
			err = verifier.WithFile(ctx, grant.Source, entry.Path, sig, func(file *os.File) error {
				data, err := io.ReadAll(io.LimitReader(file, takeout.MaxSidecarBytes+1))
				value.Metadata = json.RawMessage(data)
				return err
			})
		case "image":
			var extraction catalog.Extraction
			extraction, err = l.inspectImport(ctx, grant.Source, entry.Path, sig)
			value.Format = extraction.Format
		default:
			value.Format = strings.TrimPrefix(strings.ToLower(path.Ext(entry.Path)), ".")
			if value.Format == "" {
				value.Format = "unsupported"
			}
		}
		if err != nil {
			return err
		}
		files = append(files, value)
		found[entry.Path] = true
		if entry.Kind == "image" {
			walkedImages[entry.Path] = true
		} else if entry.Kind == "metadata" {
			walkedSidecars[entry.Path] = true
		}
		checks = append(checks, catalog.MigrationCheck{Root: grant.ID, Revision: grant.Revision, Path: entry.Path, SHA256: result.SHA256, Signature: sig})
		return nil
	}
	for _, prefix := range walkPrefixes {
		if err = grant.Source.WalkTakeout(ctx, prefix, visitEntry); err != nil {
			break
		}
	}
	if err == nil {
		for name := range selected {
			if !found[name] {
				err = fmt.Errorf("%w: selected media missing from inventory: %s", catalog.ErrConflict, name)
				break
			}
		}
	}
	// Multi-part Google Takeout exports frequently place a photo in one part
	// (e.g. "Takeout 2/Google Fotos/Fotos von 2026/IMG.jpg") and its JSON
	// sidecar in a sibling part ("Takeout 7/Google Fotos/Fotos von 2026/IMG.jpg.supplemental-metadata.json").
	// Probe sibling Takeout parts under the same authorized root for any media
	// file whose JSON sidecar was not present inside scope.Path.
	if err == nil && scope.Path != "" && len(walkedImages) > 0 {
		siblings := l.siblingTakeoutPrefixes(ctx, scope)
		if len(siblings) > 0 {
			prefixSlash := scope.Path + "/"
			missingRel := map[string]bool{}
			relDirSet := map[string]bool{}
			for imgPath := range walkedImages {
				if walkedSidecars[imgPath+".json"] || walkedSidecars[imgPath+".supplemental-metadata.json"] {
					continue
				}
				single := map[string]bool{imgPath: true}
				matched := false
				for sc := range walkedSidecars {
					if takeoutSidecarMatchesSelection(sc, single) {
						matched = true
						break
					}
				}
				if matched {
					continue
				}
				rel, ok := strings.CutPrefix(imgPath, prefixSlash)
				if !ok || rel == "" {
					continue
				}
				missingRel[rel] = true
				relDirSet[path.Dir(rel)] = true
			}
			if len(missingRel) > 0 {
				relDirs := make([]string, 0, len(relDirSet))
				for d := range relDirSet {
					relDirs = append(relDirs, d)
				}
				sort.Strings(relDirs)
				for _, sibPrefix := range siblings {
					sibSlash := sibPrefix + "/"
					for _, relDir := range relDirs {
						walkDir := sibPrefix
						if relDir != "." && relDir != "" {
							walkDir = path.Join(sibPrefix, relDir)
						}
						walkErr := grant.Source.WalkTakeout(ctx, walkDir, func(entry source.Entry) error {
							if entry.Kind != "metadata" || entry.Error != "" {
								return nil
							}
							relSidecar, ok := strings.CutPrefix(entry.Path, sibSlash)
							if !ok || relSidecar == "" {
								return nil
							}
							if !missingRel[strings.TrimSuffix(relSidecar, ".json")] &&
								!missingRel[strings.TrimSuffix(relSidecar, ".supplemental-metadata.json")] &&
								!takeoutSidecarMatchesSelection(relSidecar, missingRel) {
								return nil
							}
							virtualPath := path.Join(scope.Path, relSidecar)
							if found[virtualPath] {
								return nil
							}
							sig := entry.Signature
							if len(files) >= takeout.MaxFiles || sig.Size > takeout.MaxSidecarBytes || metadataBytes+sig.Size > takeout.MaxMetadataBytes {
								return nil
							}
							result, vErr := verifier.Verify(ctx, grant.Source, entry.Path, sig, nil)
							if vErr != nil {
								return vErr
							}
							var data []byte
							if rErr := verifier.WithFile(ctx, grant.Source, entry.Path, sig, func(file *os.File) error {
								var ioErr error
								data, ioErr = io.ReadAll(io.LimitReader(file, takeout.MaxSidecarBytes+1))
								return ioErr
							}); rErr != nil {
								return rErr
							}
							metadataBytes += sig.Size
							found[virtualPath] = true
							files = append(files, takeout.File{
								Path:     virtualPath,
								SHA256:   result.SHA256,
								Format:   "json",
								Metadata: json.RawMessage(data),
							})
							checks = append(checks, catalog.MigrationCheck{
								Root:      grant.ID,
								Revision:  grant.Revision,
								Path:      entry.Path,
								SHA256:    result.SHA256,
								Signature: sig,
							})
							return nil
						})
						if walkErr != nil && source.Classify(walkErr).Code != "file_missing" {
							err = walkErr
							break
						}
					}
					if err != nil {
						break
					}
				}
			}
		}
	}
	return
}

// takeoutSidecarMatchesSelection checks whether a JSON metadata path is a
// truncated supplemental-metadata or numbered-duplicate sidecar for any media
// path in selected (e.g. "dir/IMG.jpg.supplemental-metadat.json" or
// "dir/IMG.jpg.supplemental-metadata(1).json" -> "dir/IMG(1).jpg").
func takeoutSidecarMatchesSelection(entryPath string, selected map[string]bool) bool {
	if !strings.HasSuffix(entryPath, ".json") {
		return false
	}
	stem := strings.TrimSuffix(entryPath, ".json")
	dir, name := path.Dir(stem), path.Base(stem)
	dupSuffix := ""
	baseName := name
	if strings.HasSuffix(baseName, ")") {
		if open := strings.LastIndexByte(baseName, '('); open > 0 {
			num := baseName[open+1 : len(baseName)-1]
			if len(num) > 0 && len(num) <= 4 {
				allDigits := true
				for i := 0; i < len(num); i++ {
					if num[i] < '0' || num[i] > '9' {
						allDigits = false
						break
					}
				}
				if allDigits {
					dupSuffix = baseName[open:]
					baseName = baseName[:open]
				}
			}
		}
	}
	check := func(candidate string) bool {
		full := candidate
		if dir != "." {
			full = dir + "/" + candidate
		}
		return selected[full]
	}
	const fullTag = "supplemental-metadata"
	if dot := strings.LastIndexByte(baseName, '.'); dot > 0 {
		suffix := baseName[dot+1:]
		if len(suffix) > 0 && strings.HasPrefix(fullTag, suffix) {
			trimmed := baseName[:dot]
			if dupSuffix == "" && check(trimmed) {
				return true
			}
			if dupSuffix != "" {
				ext := path.Ext(trimmed)
				if check(strings.TrimSuffix(trimmed, ext)+dupSuffix+ext) || check(trimmed+dupSuffix) {
					return true
				}
			}
		}
	}
	if dupSuffix != "" {
		ext := path.Ext(baseName)
		if check(strings.TrimSuffix(baseName, ext) + dupSuffix + ext) {
			return true
		}
	}
	return false
}

func takeoutPreviewDTO(scope catalog.CollectionScope, preview catalog.CollectionPreview, report takeout.Report) TakeoutPreviewDTO {
	out := TakeoutPreviewDTO{Mode: preview.Mode, Collection: collectionDTO(scope), Snapshot: preview.Snapshot, Ready: report.Ready, Complete: report.Complete, Assets: report.Counts.Assets, Albums: report.Counts.Albums, Associations: []TakeoutAssociationDTO{}, Report: preview.Report, Manifest: preview.Manifest}
	for _, association := range report.Associations {
		candidates := append([]string{}, association.Candidates...)
		out.Associations = append(out.Associations, TakeoutAssociationDTO{association.Sidecar, association.Media, association.Method, association.Status, candidates})
	}
	for _, asset := range report.Manifest.Assets {
		for _, version := range asset.Versions {
			for _, resource := range version.Resources {
				if resource.ReuseFile != "" {
					out.Reused++
				}
			}
		}
	}
	return out
}

func (l *listener) previewTakeout(w http.ResponseWriter, r *http.Request) {
	var input TakeoutPreviewCommand
	if !decode(w, r, &input) {
		return
	}
	if input.Mode != "reference" && input.Mode != "managed" {
		problem(w, 400, "Explicit reference or managed Takeout mode required")
		return
	}
	select {
	case l.host.planSlots <- struct{}{}:
		defer func() { <-l.host.planSlots }()
	default:
		problem(w, 429, "Takeout inspection capacity busy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	scope, grant, err := l.takeoutScope(ctx, input.ID, true)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	if scope.Staged && input.Mode != "managed" {
		problem(w, 409, "Private archive stages require managed-copy mode, never permanent references")
		return
	}
	choices := make([]takeout.Choice, len(input.Choices))
	for i, choice := range input.Choices {
		choices[i] = takeout.Choice{Sidecar: choice.Sidecar, Media: choice.Media}
	}
	files, checks, err := l.takeoutInventory(ctx, scope, grant, input.Selection, choices)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	report, err := takeout.Preview(takeout.Request{Namespace: scope.Namespace, Root: string(grant.ID), Boundary: scope.Path, Files: files, Choices: choices, Partial: len(input.Selection) > 0})
	if err != nil {
		problem(w, 400, err.Error())
		return
	}
	// Reuse only an unambiguous existing logical file, and verify it independently.
	for ai := range report.Manifest.Assets {
		for vi := range report.Manifest.Assets[ai].Versions {
			for ri := range report.Manifest.Assets[ai].Versions[vi].Resources {
				resource := &report.Manifest.Assets[ai].Versions[vi].Resources[ri]
				if resource.Kind != "media" || resource.Availability != "present" {
					continue
				}
				existing, err := l.host.store.ObservedPath(ctx, grant.ID, resource.Path)
				search := errors.Is(err, catalog.ErrNotFound)
				if err == nil && input.Mode == "managed" {
					target, lookup := l.host.store.AuthorizedRoot(ctx, existing.RootID)
					if lookup != nil {
						l.jobProblem(w, lookup)
						return
					}
					search = target.Kind != "managed"
				}
				if search {
					candidates, lookup := l.host.store.ExactFiles(ctx, resource.SHA256)
					if lookup != nil {
						l.jobProblem(w, lookup)
						return
					}
					if input.Mode == "managed" {
						managed := []catalog.ObservedFile{}
						for _, candidate := range candidates {
							root, lookup := l.host.store.AuthorizedRoot(ctx, candidate.RootID)
							if lookup != nil {
								l.jobProblem(w, lookup)
								return
							}
							if root.Kind == "managed" && root.Active && !root.Forgotten {
								managed = append(managed, candidate)
							}
						}
						candidates = managed
					}
					if len(candidates) == 0 || (input.Mode != "managed" && len(candidates) != 1) {
						continue
					}
					sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID < candidates[j].ID })
					existing, err = candidates[0], nil
				}
				if err != nil {
					l.jobProblem(w, err)
					return
				}
				if existing.SHA256 != resource.SHA256 {
					continue
				}
				target, err := l.host.store.AuthorizedRoot(ctx, existing.RootID)
				if err != nil {
					l.jobProblem(w, err)
					return
				}
				if input.Mode == "managed" && target.Kind != "managed" {
					continue
				}
				if err := l.verifyMigrationFile(ctx, existing); err != nil {
					l.uploadFailure(w, err)
					return
				}
				resource.ReuseFile = string(existing.ID)
			}
		}
	}
	var batchDeduped int
	if input.Mode == "managed" {
		batchDeduped = deduplicateBatchAssets(&report.Manifest)
		report.Counts.Assets = len(report.Manifest.Assets)
	}
	manifest, err := json.Marshal(report.Manifest)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	data, err := json.Marshal(report)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	snapshot, err := digest(struct {
		Source, Mode, Manifest string
		RootRevision           int64
	}{report.Snapshot, input.Mode, string(manifest), scope.RootRevision})
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	preview := catalog.CollectionPreview{Mode: input.Mode, Snapshot: snapshot, Manifest: string(manifest), Report: string(data), Checks: checks, Selection: append([]string{}, input.Selection...)}
	if err := l.host.store.SaveCollectionPreview(ctx, scope, preview); err != nil {
		l.organizationProblem(w, err)
		return
	}
	current, err := l.host.store.Collection(ctx, scope.ID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	dto := takeoutPreviewDTO(current, preview, report)
	dto.Reused += batchDeduped
	reply(w, 200, dto)
}

// deduplicateBatchAssets removes exact-SHA-256 duplicate assets within a single
// managed Takeout batch (e.g. a photo appearing in both a year folder and an
// album folder) while merging album memberships onto the kept asset.
func deduplicateBatchAssets(manifest *migration.Manifest) int {
	if manifest == nil || len(manifest.Assets) < 2 {
		return 0
	}
	firstByHash := map[string]string{}
	remap := map[string]string{}
	kept := make([]migration.Asset, 0, len(manifest.Assets))
	removed := 0
	for _, asset := range manifest.Assets {
		sha := ""
		reused := false
		if len(asset.Versions) == 1 && len(asset.Versions[0].Resources) == 1 {
			res := asset.Versions[0].Resources[0]
			if res.Kind == "media" && res.Availability == "present" && res.SHA256 != "" {
				sha = res.SHA256
				reused = res.ReuseFile != ""
			}
		}
		if sha != "" && !reused {
			if keeper, dup := firstByHash[sha]; dup {
				remap[asset.ID] = keeper
				removed++
				continue
			}
			firstByHash[sha] = asset.ID
		}
		kept = append(kept, asset)
	}
	if removed == 0 {
		return 0
	}
	manifest.Assets = kept
	for i := range manifest.Albums {
		seen := map[string]bool{}
		merged := make([]string, 0, len(manifest.Albums[i].Assets))
		for _, id := range manifest.Albums[i].Assets {
			if target, ok := remap[id]; ok {
				id = target
			}
			if !seen[id] {
				seen[id] = true
				merged = append(merged, id)
			}
		}
		manifest.Albums[i].Assets = merged
	}
	return removed
}

func (l *listener) prepareTakeout(w http.ResponseWriter, r *http.Request, session ownerSession) {
	var input TakeoutPrepareCommand
	if !decode(w, r, &input) {
		return
	}
	if !input.Confirmed {
		problem(w, 400, "Explicit approval of Takeout coverage, provenance and any gaps required")
		return
	}
	scope, grant, err := l.takeoutScope(r.Context(), input.ID, true)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	preview, err := l.host.store.CollectionPreview(r.Context(), scope.ID)
	if err != nil {
		l.jobProblem(w, err)
		return
	}
	if preview.Snapshot != input.Snapshot {
		problem(w, 409, "Takeout preview changed; review the saved coverage report again")
		return
	}
	if preview.Mode == "reference" && input.DestinationRoot != "" || preview.Mode == "managed" && input.DestinationRoot == "" {
		problem(w, 409, "Import mode differs from the saved preview")
		return
	}
	manifest, err := migration.Decode(preview.Manifest)
	if err != nil || manifest.Library != scope.Namespace {
		problem(w, 409, "Saved Takeout manifest is not ready for this collection")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	var report takeout.Report
	if err := json.Unmarshal([]byte(preview.Report), &report); err != nil {
		l.jobProblem(w, err)
		return
	}
	choices := []takeout.Choice{}
	for _, association := range report.Associations {
		if association.Method == "manual" {
			choices = append(choices, takeout.Choice{Sidecar: association.Sidecar, Media: association.Media})
		}
	}
	_, freshChecks, err := l.takeoutInventory(ctx, scope, grant, preview.Selection, choices)
	if err != nil {
		l.uploadFailure(w, err)
		return
	}
	if len(freshChecks) != len(preview.Checks) {
		problem(w, 409, "Collection inventory changed; preview again")
		return
	}
	byPath := map[string]string{}
	for _, check := range freshChecks {
		byPath[check.Path] = check.SHA256
	}
	for _, check := range preview.Checks {
		if byPath[check.Path] != check.SHA256 {
			problem(w, 409, "Collection bytes or metadata changed; preview again")
			return
		}
	}
	manifestJSON := preview.Manifest
	if len(input.DefaultTags) > 0 || strings.TrimSpace(input.DefaultAlbum) != "" {
		updated, err := applyTakeoutDefaults(manifest, input.DefaultTags, input.DefaultAlbum)
		if err != nil {
			problem(w, 400, err.Error())
			return
		}
		encoded, err := json.Marshal(updated)
		if err != nil {
			l.jobProblem(w, err)
			return
		}
		manifestJSON = string(encoded)
	}
	l.prepareMigrationInput(w, r, session, MigrationPreviewCommand{RequestID: input.RequestID, DestinationRoot: input.DestinationRoot, Manifest: manifestJSON}, preview.Checks, true)
}

func applyTakeoutDefaults(manifest migration.Manifest, rawTags []string, rawAlbum string) (migration.Manifest, error) {
	if len(rawTags) > 20 {
		return manifest, fmt.Errorf("at most 20 default tags are allowed")
	}
	seenTags := map[string]bool{}
	defaultTags := make([]string, 0, len(rawTags))
	for _, raw := range rawTags {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if len(t) > 64 || strings.ContainsRune(t, 0) {
			return manifest, fmt.Errorf("invalid default tag %q", t)
		}
		key := strings.ToLower(t)
		if !seenTags[key] {
			seenTags[key] = true
			defaultTags = append(defaultTags, t)
		}
	}
	defaultAlbum := strings.TrimSpace(rawAlbum)
	if len(defaultAlbum) > 128 || strings.ContainsRune(defaultAlbum, 0) {
		return manifest, fmt.Errorf("invalid default album name")
	}
	if len(defaultTags) > 0 {
		for ai := range manifest.Assets {
			asset := &manifest.Assets[ai]
			existingIdx := -1
			merged := []string{}
			present := map[string]bool{}
			for fi, field := range asset.Fields {
				if field.Name != "tags" {
					continue
				}
				existingIdx = fi
				var cur []string
				if err := json.Unmarshal(field.Value, &cur); err == nil {
					for _, t := range cur {
						if k := strings.ToLower(strings.TrimSpace(t)); k != "" && !present[k] {
							present[k] = true
							merged = append(merged, t)
						}
					}
				}
				break
			}
			for _, t := range defaultTags {
				if k := strings.ToLower(t); !present[k] {
					present[k] = true
					merged = append(merged, t)
				}
			}
			encoded, err := json.Marshal(merged)
			if err != nil {
				return manifest, err
			}
			field := migration.Field{Name: "tags", Value: encoded}
			if existingIdx >= 0 {
				asset.Fields[existingIdx] = field
			} else {
				asset.Fields = append(asset.Fields, field)
			}
		}
	}
	if defaultAlbum != "" {
		assetIDs := make([]string, 0, len(manifest.Assets))
		for _, a := range manifest.Assets {
			assetIDs = append(assetIDs, a.ID)
		}
		matched := false
		for i := range manifest.Albums {
			if manifest.Albums[i].Kind == "manual" && strings.EqualFold(manifest.Albums[i].Name, defaultAlbum) {
				have := map[string]bool{}
				for _, id := range manifest.Albums[i].Assets {
					have[id] = true
				}
				for _, id := range assetIDs {
					if !have[id] {
						manifest.Albums[i].Assets = append(manifest.Albums[i].Assets, id)
					}
				}
				matched = true
				break
			}
		}
		if !matched {
			if len(manifest.Albums) >= 100 {
				return manifest, fmt.Errorf("manifest already reached the 100-album limit")
			}
			albumID := "default-album:" + uuid.NewSHA1(uuid.NameSpaceOID, []byte("piclib-takeout-album:"+strings.ToLower(defaultAlbum))).String()
			manifest.Albums = append(manifest.Albums, migration.Album{
				ID:     albumID,
				Name:   defaultAlbum,
				Kind:   "manual",
				Assets: assetIDs,
			})
		}
	}
	if err := manifest.Validate(); err != nil {
		return manifest, err
	}
	return manifest, nil
}

type cachedTakeoutFiles struct {
	entries []source.Entry
	expires time.Time
}

func (l *listener) takeoutFiles(w http.ResponseWriter, r *http.Request) {
	var input TakeoutFilesCommand
	if !decode(w, r, &input) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	scope, grant, err := l.takeoutScope(ctx, input.ID, true)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	if input.After != "" && (source.Relative(input.After) != nil || !catalog.WithinCollection(input.After, scope.Path)) {
		problem(w, 400, "Invalid collection pagination cursor")
		return
	}
	const pageSize = 500
	cacheKey := scope.ID + ":" + scope.Fingerprint
	var all []source.Entry
	fromCache := false
	if input.After != "" {
		l.host.takeoutFilesMu.Lock()
		if cached, ok := l.host.takeoutFilesCache[cacheKey]; ok && time.Now().Before(cached.expires) {
			all = cached.entries
			fromCache = true
		}
		l.host.takeoutFilesMu.Unlock()
	}
	if !fromCache {
		boundary, err := grant.Source.InspectCollection(ctx, scope.Path)
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
		if boundary == nil || boundary.Type != scope.Type || boundary.Fingerprint != scope.Fingerprint {
			problem(w, 409, "Collection evidence changed; rediscover and review again")
			return
		}
		err = grant.Source.WalkTakeout(ctx, scope.Path, func(entry source.Entry) error {
			if entry.Kind != "image" && entry.Kind != "unsupported" {
				return nil
			}
			all = append(all, entry)
			return nil
		})
		if err != nil {
			l.uploadFailure(w, err)
			return
		}
		sort.Slice(all, func(i, j int) bool { return all[i].Path < all[j].Path })
		imageCount := 0
		for _, entry := range all {
			if entry.Kind == "image" {
				imageCount++
			}
		}
		l.host.takeoutFilesMu.Lock()
		if l.host.takeoutFilesCache == nil {
			l.host.takeoutFilesCache = map[string]cachedTakeoutFiles{}
		}
		l.host.takeoutFilesCache[cacheKey] = cachedTakeoutFiles{entries: all, expires: time.Now().Add(10 * time.Minute)}
		if l.host.takeoutCountsCache == nil {
			l.host.takeoutCountsCache = map[string]int{}
		}
		l.host.takeoutCountsCache[cacheKey] = imageCount
		l.host.takeoutFilesMu.Unlock()
	}
	importedIDs, _ := l.host.store.MigrationImportedManagedMedia(ctx, scope.Namespace)
	start := 0
	if input.After != "" {
		start = sort.Search(len(all), func(i int) bool { return all[i].Path > input.After })
	}
	end := min(len(all), start+pageSize)
	page := all[start:end]
	out := TakeoutFilesDTO{Files: make([]TakeoutFileDTO, 0, len(page)), Total: len(all)}
	if end < len(all) && len(page) > 0 {
		out.Next = page[len(page)-1].Path
	}
	for _, entry := range page {
		if entry.Kind == "unsupported" && entry.Signature.Size == 0 {
			signature, err := grant.Source.Inspect(entry.Path)
			if err != nil {
				l.uploadFailure(w, err)
				return
			}
			entry.Signature = signature
		}
		out.Files = append(out.Files, TakeoutFileDTO{
			Path:     entry.Path,
			Kind:     entry.Kind,
			Bytes:    strconv.FormatInt(entry.Signature.Size, 10),
			Error:    entry.Error,
			Imported: entry.Kind == "image" && importedIDs[takeout.ResourceID(entry.Path)],
		})
	}
	reply(w, 200, out)
}
