// Package takeout interprets metadata in an already authorized, bounded Takeout
// inventory. It never enumerates directories, opens files, or discovers formats.
package takeout

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/importers/migration"
	"github.com/otuschhoff/piclib/internal/source"
)

const (
	MaxFiles         = 400
	MaxMetadataBytes = 512 << 10
	MaxSidecarBytes  = 64 << 10
)

// File is supplied by the inherited source inventory, not inferred from a name.
// JSON files require Metadata containing the exact bytes hashed by SHA256.
// Other files must have empty Metadata; Format is the caller's classification.
type File struct {
	Path     string          `json:"path"`
	SHA256   string          `json:"sha256"`
	Format   string          `json:"format"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
}

// Choice explicitly assigns one valid photo sidecar to one non-JSON file in the
// same collection. Both paths remain root-relative (not boundary-relative).
type Choice struct {
	Sidecar string `json:"sidecar"`
	Media   string `json:"media"`
}

type Request struct {
	Namespace string   `json:"namespace"` // Persisted canonical collection UUID.
	Root      string   `json:"root"`      // Already authorized source root ID.
	Boundary  string   `json:"boundary"`  // Root-relative collection directory; "" means root.
	Partial   bool     `json:"partial"`   // Explicit selected batch; disables automatic title fallback.
	Files     []File   `json:"files"`
	Choices   []Choice `json:"choices,omitempty"`
}

type Finding struct {
	Code   string `json:"code"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
}

type Association struct {
	Sidecar    string   `json:"sidecar"`
	Media      string   `json:"media,omitempty"`
	Method     string   `json:"method,omitempty"` // exact_legacy, exact_supplemental, title, manual
	Status     string   `json:"status"`           // associated, ambiguous, missing, invalid, unsupported
	Candidates []string `json:"candidates,omitempty"`
}

type Coverage struct {
	Path   string `json:"path"`
	State  string `json:"state"` // normalized, partial, missing_metadata, raw_only, unsupported
	Detail string `json:"detail,omitempty"`
	Scope  string `json:"scope"` // supplied_inventory or selected_batch
}

// MetadataRecord stores source bytes as a string so JSON re-encoding cannot
// compact whitespace, reorder keys or discard invalid JSON evidence.
type MetadataRecord struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Raw    string `json:"raw"`
}

type Counts struct {
	Files         int `json:"files"`
	Media         int `json:"media"`
	Sidecars      int `json:"sidecars"`
	Associated    int `json:"associated"`
	Assets        int `json:"assets"`
	Resources     int `json:"resources"`
	Albums        int `json:"albums"`
	MetadataBytes int `json:"metadataBytes"`
}

type Report struct {
	Manifest     migration.Manifest `json:"manifest"`
	Snapshot     string             `json:"snapshot"`
	Associations []Association      `json:"associations"`
	Findings     []Finding          `json:"findings"`
	Coverage     []Coverage         `json:"coverage"`
	Raw          []MetadataRecord   `json:"raw"`
	Counts       Counts             `json:"counts"`
	Partial      bool               `json:"partial"`
	Ready        bool               `json:"ready"`    // A validated, bounded manifest is available.
	Complete     bool               `json:"complete"` // No missing, ambiguous, unsupported or partial evidence.
}

func digest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func sourceID(kind, name string) string { return kind + ":" + digest([]byte(name)) }

// ResourceID returns the canonical migration_objects source_id for a Takeout
// media path so callers can check which files were already imported.
func ResourceID(filePath string) string { return sourceID("resource", filePath) }

func validText(s string, limit int) bool {
	return utf8.ValidString(s) && len(s) <= limit && !strings.ContainsRune(s, 0)
}

func (r *Report) finding(code, name, detail string) {
	r.Findings = append(r.Findings, Finding{code, name, detail})
}

// Preview never checks authorization itself: the caller must authorize and
// classify the inherited inventory first. It verifies paths, hashes and limits,
// and never treats user choices as authority to escape that inventory/boundary.
// Errors return Ready=false and no usable Manifest (never a truncated manifest).
// Findings are reviewable data, not fatal errors. A Ready report may be incomplete.
func Preview(request Request) (report Report, err error) {
	report.Partial = request.Partial
	defer func() {
		if err != nil {
			report.Manifest = migration.Manifest{}
			report.Ready, report.Complete = false, false
		}
	}()
	id, e := uuid.Parse(request.Namespace)
	if e != nil || id.String() != request.Namespace || request.Root == "" || !validText(request.Root, 256) {
		return report, fmt.Errorf("canonical collection namespace UUID and authorized root ID required")
	}
	if request.Boundary != "" {
		if e := source.Relative(request.Boundary); e != nil {
			return report, fmt.Errorf("invalid collection boundary: %w", e)
		}
	}
	if len(request.Files) == 0 || len(request.Files) > MaxFiles || len(request.Choices) > MaxFiles {
		return report, fmt.Errorf("inventory requires 1-%d files and at most %d choices", MaxFiles, MaxFiles)
	}
	files := append([]File(nil), request.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	byPath := map[string]File{}
	var media []File
	parsed := map[string]metadata{}
	for _, f := range files {
		if e := source.Relative(f.Path); e != nil {
			return report, fmt.Errorf("invalid inventory path %q: %w", f.Path, e)
		}
		if request.Boundary != "" && !strings.HasPrefix(f.Path, request.Boundary+"/") {
			return report, fmt.Errorf("file %q is outside collection boundary", f.Path)
		}
		if _, exists := byPath[f.Path]; exists || !migration.Hash(f.SHA256) || f.Format == "" || !validText(f.Format, 64) {
			return report, fmt.Errorf("duplicate path, invalid hash or format: %q", f.Path)
		}
		byPath[f.Path] = f
		report.Counts.Files++
		if f.Format != "json" {
			if len(f.Metadata) != 0 {
				return report, fmt.Errorf("metadata bytes require caller-classified JSON: %q", f.Path)
			}
			media = append(media, f)
			report.Counts.Media++
			continue
		}
		report.Counts.Sidecars++
		report.Counts.MetadataBytes += len(f.Metadata)
		if len(f.Metadata) == 0 || len(f.Metadata) > MaxSidecarBytes || report.Counts.MetadataBytes > MaxMetadataBytes || !utf8.Valid(f.Metadata) {
			return report, fmt.Errorf("JSON evidence must be UTF-8, nonempty, at most 64 KiB each / 512 KiB total")
		}
		if digest(f.Metadata) != f.SHA256 {
			return report, fmt.Errorf("metadata SHA-256 mismatch: %q", f.Path)
		}
		report.Raw = append(report.Raw, MetadataRecord{f.Path, f.SHA256, string(f.Metadata)})
		p, findings := parseMetadata(f.Metadata)
		for _, finding := range findings {
			report.finding(finding.Code, f.Path, finding.Detail)
		}
		parsed[f.Path] = p
	}
	choices := append([]Choice(nil), request.Choices...)
	sort.Slice(choices, func(i, j int) bool { return choices[i].Sidecar < choices[j].Sidecar })
	explicit, used := map[string]string{}, map[string]string{}
	for _, c := range choices {
		sidecar, exists := byPath[c.Sidecar]
		target, targetExists := byPath[c.Media]
		if !exists || sidecar.Format != "json" || !parsed[c.Sidecar].supported || !targetExists || target.Format == "json" || explicit[c.Sidecar] != "" || used[c.Media] != "" {
			return report, fmt.Errorf("invalid or reused manual resolution %q -> %q", c.Sidecar, c.Media)
		}
		explicit[c.Sidecar], used[c.Media] = c.Media, c.Sidecar
	}
	// Hash the raw bytes as strings, not RawMessage (whose encoding compacts JSON).
	type snapshotFile struct{ Path, SHA256, Format, Raw string }
	var snapshotFiles []snapshotFile
	for _, f := range files {
		snapshotFiles = append(snapshotFiles, snapshotFile{f.Path, f.SHA256, f.Format, string(f.Metadata)})
	}
	snapshotBytes, _ := json.Marshal(struct {
		Version, Namespace, Root, Boundary string
		Partial                            bool
		Files                              []snapshotFile
		Choices                            []Choice
	}{"takeout-v1", request.Namespace, request.Root, request.Boundary, request.Partial, snapshotFiles, choices})
	report.Snapshot = digest(snapshotBytes)
	if request.Partial {
		report.finding("partial_batch", request.Boundary, "counts and coverage describe only an explicitly selected batch, not the whole collection; automatic title fallback is disabled")
	}

	for _, f := range files {
		if f.Format != "json" {
			continue
		}
		p := parsed[f.Path]
		a := Association{Sidecar: f.Path}
		switch {
		case !p.valid:
			a.Status = "invalid"
		case !p.supported:
			a.Status = "unsupported"
		case explicit[f.Path] != "":
			a.Media, a.Method, a.Status = explicit[f.Path], "manual", "associated"
		default:
			a.Candidates, a.Method = candidates(f, p, media, request.Partial)
			if len(a.Candidates) == 0 {
				a.Status = "missing"
			} else {
				a.Status = "ambiguous" // Resolved after reverse candidate counts.
			}
		}
		report.Associations = append(report.Associations, a)
	}
	reverse := map[string]int{}
	for _, a := range report.Associations {
		if a.Method == "manual" {
			continue
		}
		for _, candidate := range a.Candidates {
			reverse[candidate]++
		}
	}
	assigned := map[string]string{}
	for i := range report.Associations {
		a := &report.Associations[i]
		if a.Status == "ambiguous" && len(a.Candidates) == 1 && reverse[a.Candidates[0]] == 1 && used[a.Candidates[0]] == "" {
			a.Media, a.Status = a.Candidates[0], "associated"
		}
		if a.Status == "associated" {
			assigned[a.Media] = a.Sidecar
			report.Counts.Associated++
		} else {
			report.finding("sidecar_"+a.Status, a.Sidecar, "metadata remains raw evidence; no automatic assignment")
		}
	}

	manifest := migration.Manifest{
		Format: migration.Format, Library: request.Namespace, Application: "Google Photos Takeout",
		Schema: "takeout-json-v1", Snapshot: report.Snapshot,
	}
	albums := map[string][]string{}
	content := map[string][]string{}
	annotations := map[string]string{}
	for _, f := range media {
		assetID := sourceID("asset", f.Path)
		title := path.Base(f.Path)
		var fields []migration.Field
		state := "missing_metadata"
		if name := assigned[f.Path]; name != "" {
			p := parsed[name]
			if p.title != "" {
				title = p.title
			}
			if p.description != "" {
				title = p.description
			}
			fields = p.fields
			state = "normalized"
			if p.partial {
				state = "partial"
			}
			annotations[f.Path] = p.annotation
		} else {
			report.finding("missing_metadata", f.Path, "no unambiguous supported photo sidecar")
		}
		kind, availability, role := "media", "present", "original"
		switch f.Format {
		case "jpeg", "png", "tiff", "orf":
		default:
			kind, availability, role, state = "artifact", "unsupported", "", "unsupported"
			report.finding("unsupported_media", f.Path, "caller-classified format "+f.Format+" is preserved as an artifact")
		}
		if !validText(title, 2048) {
			return report, fmt.Errorf("normalized title exceeds 2048 bytes or contains NUL: %q", f.Path)
		}
		r := migration.Resource{
			ID: sourceID("resource", f.Path), Kind: kind, Availability: availability,
			Root: request.Root, Path: f.Path, SHA256: f.SHA256, Format: f.Format, Role: role,
		}
		manifest.Assets = append(manifest.Assets, migration.Asset{
			ID: assetID, Title: title, Fields: fields,
			Versions: []migration.Version{{ID: sourceID("version", f.Path), Resources: []migration.Resource{r}}},
		})
		report.Coverage = append(report.Coverage, Coverage{Path: f.Path, State: state})
		folder := path.Dir(f.Path)
		if folder != "." && folder != request.Boundary {
			albums[folder] = append(albums[folder], assetID)
		}
		content[f.SHA256] = append(content[f.SHA256], f.Path)
	}
	// Distinct source paths remain distinct assets. In particular, differing
	// annotations must not be overwritten merely because the media bytes match.
	for _, f := range media {
		duplicates := content[f.SHA256]
		if len(duplicates) < 2 || duplicates[0] != f.Path {
			continue
		}
		report.finding("duplicate_content", f.Path, "same bytes at "+strings.Join(duplicates, ", ")+"; separate assets retained")
		for _, other := range duplicates[1:] {
			if annotations[other] != annotations[f.Path] {
				report.finding("conflicting_annotations", other, "same media hash, differing sidecar evidence; no metadata merge")
			}
		}
	}
	var folders []string
	for folder := range albums {
		folders = append(folders, folder)
	}
	sort.Strings(folders)
	for _, folder := range folders {
		manifest.Albums = append(manifest.Albums, migration.Album{
			ID: sourceID("album", folder), Name: path.Base(folder), Kind: "manual", Assets: albums[folder],
			Preserved: rawJSON(struct {
				Path string `json:"path"`
			}{folder}),
		})
	}
	for _, a := range report.Associations {
		state := "raw_only"
		if a.Status == "associated" {
			state = "normalized"
			if parsed[a.Sidecar].partial {
				state = "partial"
			}
		}
		report.Coverage = append(report.Coverage, Coverage{Path: a.Sidecar, State: state, Detail: a.Status})
	}
	sort.Slice(report.Coverage, func(i, j int) bool { return report.Coverage[i].Path < report.Coverage[j].Path })
	scope := "supplied_inventory"
	if request.Partial {
		scope = "selected_batch"
	}
	for i := range report.Coverage {
		report.Coverage[i].Scope = scope
	}
	manifest.Preserved = rawJSON(struct {
		Boundary     string           `json:"boundary"`
		Partial      bool             `json:"partial"`
		CountsScope  string           `json:"countsScope"`
		Raw          []MetadataRecord `json:"raw"`
		Associations []Association    `json:"associations"`
	}{request.Boundary, request.Partial, scope, report.Raw, report.Associations})
	report.Counts.Assets, report.Counts.Resources, report.Counts.Albums = len(manifest.Assets), len(media), len(manifest.Albums)
	if e := manifest.Validate(); e != nil {
		return report, fmt.Errorf("normalized Takeout limits/validation (split collection into explicit bounded batches): %w", e)
	}
	encoded, e := json.Marshal(manifest)
	if e != nil || len(encoded) > 768<<10 {
		return report, fmt.Errorf("normalized Takeout manifest exceeds 768 KiB; split into explicit bounded batches")
	}
	report.Manifest, report.Ready = manifest, true
	report.Complete = len(report.Findings) == 0
	return report, nil
}

func rawJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func candidates(f File, p metadata, media []File, partial bool) ([]string, string) {
	if strings.HasSuffix(f.Path, ".json") {
		stem := strings.TrimSuffix(f.Path, ".json")
		// 1. Exact supplemental-metadata.json
		if strings.HasSuffix(f.Path, ".supplemental-metadata.json") {
			base := strings.TrimSuffix(f.Path, ".supplemental-metadata.json")
			for _, m := range media {
				if base == m.Path {
					return []string{m.Path}, "exact_supplemental"
				}
			}
		}
		// 2. Exact legacy <media>.json
		for _, m := range media {
			if stem == m.Path {
				return []string{m.Path}, "exact_legacy"
			}
		}
		// 3. Truncated ".supplemental-metadata" prefix and/or numbered "(N)" suffix
		//    (e.g. photo.jpg.supplemental-metadat.json, photo.jpg.suppl(1).json -> photo(1).jpg).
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
		const fullTag = "supplemental-metadata"
		var candidateNames []string
		method := "exact_legacy"
		if dot := strings.LastIndexByte(baseName, '.'); dot > 0 {
			suffix := baseName[dot+1:]
			if len(suffix) > 0 && strings.HasPrefix(fullTag, suffix) {
				method = "exact_supplemental"
				trimmed := baseName[:dot]
				if dupSuffix == "" {
					candidateNames = append(candidateNames, trimmed)
				} else {
					ext := path.Ext(trimmed)
					candidateNames = append(candidateNames, strings.TrimSuffix(trimmed, ext)+dupSuffix+ext, trimmed+dupSuffix)
				}
			}
		}
		if dupSuffix != "" {
			ext := path.Ext(baseName)
			candidateNames = append(candidateNames, strings.TrimSuffix(baseName, ext)+dupSuffix+ext)
		}
		for _, cn := range candidateNames {
			full := cn
			if dir != "." {
				full = dir + "/" + cn
			}
			for _, m := range media {
				if full == m.Path {
					return []string{m.Path}, method
				}
			}
		}
	}
	if partial {
		return nil, ""
	}
	var matches []string
	// A basename, never a path, must uniquely identify a same-folder file.
	if p.title != "" && path.Base(p.title) == p.title && !strings.ContainsAny(p.title, "\\\x00") {
		for _, m := range media {
			if path.Dir(f.Path) == path.Dir(m.Path) && path.Base(m.Path) == p.title {
				matches = append(matches, m.Path)
			}
		}
	}
	return matches, "title"
}
