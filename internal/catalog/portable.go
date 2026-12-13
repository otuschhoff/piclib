package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strings"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/source"
)

const (
	PortableVersion               = 1
	PortableMaxBytes              = 16 << 20
	PortableMaxNodes              = 20000
	PortableMaxPayloadBytes int64 = 32 << 30
	// A later explicitly authorized scan must re-extract metadata rather than
	// mistake a redacted portable observation for a complete extraction.
	PortableObservationPipeline = "portable-verified-v1"
)

type PortablePayloadScope string

const (
	PortablePreferredVersions PortablePayloadScope = "preferred"
	PortableSelectedVersions  PortablePayloadScope = "selected"
	PortableAllVersions       PortablePayloadScope = "all"
)

// PortableExportOptions always requires an explicit, unique canonical selection.
// Payload scope does not discard descriptors of the other versions.
// Catalog privacy choices do not redact original payload bytes. The filesystem
// bundle layer must obtain any required explicit original-bytes acknowledgement.
type PortableExportOptions struct {
	Photos                                                          []ID
	PayloadScope                                                    PortablePayloadScope
	Versions                                                        []ID
	IncludeComments, IncludeHistory, IncludeLocation, IncludePeople bool
	IncludeAlbums, IncludeRelationships                             bool
	IncludeTags                                                     bool
}

// PortableGraph contains no filesystem authority, source paths, raw extraction,
// opaque undo snapshots, biometric vectors, similarity evidence or AI settings.
// User-authored descriptions, titles, album names/rules and opted-in comments
// remain user text; this is not a general-purpose text anonymizer.
type PortableGraph struct {
	Version                          int
	SchemaVersion                    int
	LibraryUUID, Timezone            string
	LibraryRevision, CatalogRevision int64
	Options                          PortableExportOptions
	Counters                         PortableCounters
	Photos                           []PortablePhoto
	Versions                         []PortableVersionRecord
	Representations                  []Representation
	Roots                            []PortableRoot
	Files                            []PortableFile
	Aliases                          []PortableAlias
	Metadata                         []PortableMetadata
	Albums                           []Album
	Members                          []PortableAlbumMember
	Comments                         []Comment
	CommentHistory                   []PortableCommentRevision
	People                           []PortablePerson
	Faces                            []PortableFace
	Pairs                            []PortablePair
	Tags                             []Tag
	TagAliases                       []tagAlias
	TagHistory                       []PortableTagHistory
	Omissions                        []string
}

// Every AUTOINCREMENT namespace is represented, including unselected/deleted
// records and unpublished reservations. No operational rows are exported.
type PortableCounters struct {
	Photos, Versions, Representations, Files, Roots, Metadata, Albums, Pairs int64
	GroupHistory, Jobs, ScanEntries, ScanDecisions                           int64
	Tags, TagHistory                                                         int64
}

func (c *PortableCounters) entries() []struct {
	name  string
	value *int64
} {
	return []struct {
		name  string
		value *int64
	}{
		{"photos", &c.Photos}, {"photo_versions", &c.Versions},
		{"representations", &c.Representations}, {"file_instances", &c.Files},
		{"roots", &c.Roots}, {"metadata_values", &c.Metadata}, {"albums", &c.Albums},
		{"raw_jpeg_pairs", &c.Pairs}, {"photo_group_history", &c.GroupHistory},
		{"jobs", &c.Jobs}, {"scan_entries", &c.ScanEntries}, {"scan_decisions", &c.ScanDecisions},
		{"tags", &c.Tags}, {"tag_history", &c.TagHistory},
	}
}

type PortablePhoto struct {
	Photo
	CreatedAt         string
	NextVersionNumber int64
}

type PortableVersionRecord struct {
	Version
	Position int
}

type PortableRoot struct {
	ID   ID
	Name string
}

type PortableFile struct {
	ID, RepresentationID, RootID ID
	DisplayName, PayloadName     string
	Payload                      bool
	// Missing is empty for payload candidates, "excluded" for scope exclusions,
	// or "unavailable". Payload is an intent, not proof that bytes were copied.
	Missing   string
	SizeBytes int64
	SHA256    string
	Revision  int64
}

type PortableAlias struct{ Alias, Photo ID }
type PortableAlbumMember struct {
	Album, Photo ID
	Position     int
}
type PortableCommentRevision struct {
	CommentID string
	CommentRevision
}

// PortableMetadata preserves subject, acceptance, source kind and stable
// pseudonymous provenance groups. Only rating, orientation, normalized dates,
// and explicitly opted-in locations are supported. Raw date text is replaced
// by its validated calendar value. Native override tokens remain functional.
type PortableMetadata struct{ Metadata }
type PortableTagHistory struct {
	TagHistory
	Before, After tagSnapshot
}
type PortablePerson struct {
	ID, Name string
	Revision int64
	Deleted  bool
}

// PortableFace carries manual geometry without an old source revision or opaque
// provenance. Import leaves it stale unless FreshFaceBasis is explicitly set.
type PortableFace struct {
	ID                   string
	Representation, File ID
	Person, State        string
	Region               geometry.Rect
	Basis                string
	Revision             int64
	Deleted              bool
}
type PortablePair struct {
	ID, RawFile, JPEGFile  ID
	Source                 string
	Active                 bool
	Revision               int64
	EndedReason, CreatedAt string
}

// PortableFileBinding is trusted, out-of-band evidence supplied by the bundle
// verifier AFTER copying bytes. Never deserialize bindings from an archive.
// FreshFaceBasis means geometry was explicitly verified in the fresh basis.
// Root.Path may name the final publication location before it exists: import
// performs no filesystem probes. The caller verifies staged bytes/identities and
// must not expose the restored catalog before publishing its originals.
type PortableFileBinding struct {
	Root                                 source.Root
	Signature                            source.Signature
	SHA256, RelativePath, SourceRevision string
	FreshFaceBasis                       bool
}

type PortableImportOptions struct {
	// MissingRootPath is a private absolute destination placeholder base, not an
	// archived path. Missing descriptors are put below synthetic root-ID paths.
	MissingRootPath string
	Bindings        map[ID]PortableFileBinding
}

// DecodePortable bounds bytes before decoding and rejects unknown fields,
// trailing values, newer formats and invalid graph relationships.
func DecodePortable(r io.Reader) (*PortableGraph, error) {
	data, err := io.ReadAll(io.LimitReader(r, PortableMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > PortableMaxBytes {
		return nil, fmt.Errorf("%w: portable byte budget", ErrInvariant)
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var g PortableGraph
	if err := d.Decode(&g); err != nil {
		return nil, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("%w: trailing portable data", ErrInvariant)
	}
	if err := g.Validate(); err != nil {
		return nil, err
	}
	return &g, nil
}

func portableError(message string) error { return fmt.Errorf("%w: portable %s", ErrInvariant, message) }

func portableUUID(s string) bool             { u, e := uuid.Parse(s); return e == nil && u.String() == s }
func portableID(id ID) bool                  { _, err := id.Int64(); return err == nil }
func portableCounter(id ID, high int64) bool { n, e := id.Int64(); return e == nil && n <= high }
func portableOptional(id *ID, valid func(ID) bool) bool {
	return id == nil || portableID(*id) && valid(*id)
}
func portableName(s string) bool {
	return text(s, 256) && s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\:")
}

func (o PortableExportOptions) validate() error {
	if err := validIDs(o.Photos, 200); err != nil {
		return err
	}
	if o.IncludeHistory && !o.IncludeComments && !o.IncludeTags {
		return portableError("history requires comments or tags")
	}
	switch o.PayloadScope {
	case PortablePreferredVersions, PortableAllVersions:
		if len(o.Versions) != 0 {
			return portableError("versions require selected scope")
		}
	case PortableSelectedVersions:
		if err := validIDs(o.Versions, 2000); err != nil {
			return err
		}
	default:
		return portableError("explicit payload scope required")
	}
	return nil
}

// Validate is also mandatory for in-memory import callers; SQL constraints are
// a second line of defense, not an archive schema or relationship validator.
func (g *PortableGraph) Validate() error {
	if g == nil {
		return portableError("nil graph")
	}
	nodes := len(g.Photos) + len(g.Versions) + len(g.Representations) + len(g.Roots) + len(g.Files) + len(g.Aliases) + len(g.Metadata) + len(g.Albums) + len(g.Members) + len(g.Comments) + len(g.CommentHistory) + len(g.People) + len(g.Faces) + len(g.Pairs) + len(g.Omissions) + len(g.Tags) + len(g.TagAliases) + len(g.TagHistory)
	if nodes > PortableMaxNodes {
		return portableError("node budget")
	}
	legacySchema := g.SchemaVersion == 23 && !g.Options.IncludeTags && len(g.Tags)+len(g.TagAliases)+len(g.TagHistory) == 0
	if g.Version != PortableVersion || g.SchemaVersion != len(migrationNames) && g.SchemaVersion != 30 && !legacySchema || !portableUUID(g.LibraryUUID) || g.LibraryRevision <= 0 || g.LibraryRevision == math.MaxInt64 || g.CatalogRevision <= 0 || g.CatalogRevision > math.MaxInt64-PortableMaxNodes*20 {
		return portableError("identity/schema/revision")
	}
	if _, err := validateZone(g.Timezone); err != nil {
		return err
	}
	if err := g.Options.validate(); err != nil {
		return err
	}
	if !g.Options.IncludeAlbums && (len(g.Albums) != 0 || len(g.Members) != 0) {
		return portableError("albums require explicit inclusion")
	}
	if !g.Options.IncludeRelationships && len(g.Pairs) != 0 {
		return portableError("relationships require explicit inclusion")
	}
	if !g.Options.IncludeTags && (len(g.Tags) > 0 || len(g.TagAliases) > 0 || len(g.TagHistory) > 0) {
		return portableError("tags require explicit inclusion")
	}
	if !g.Options.IncludeHistory && len(g.TagHistory) > 0 {
		return portableError("tag history requires explicit inclusion")
	}
	for _, c := range g.Counters.entries() {
		if *c.value < 0 {
			return portableError("negative counter")
		}
	}
	photos := map[ID]PortablePhoto{}
	versions := map[ID]PortableVersionRecord{}
	reps := map[ID]Representation{}
	roots := map[ID]bool{}
	files := map[ID]PortableFile{}
	var payloadBytes int64
	albums := map[ID]Album{}
	aliases := map[ID]ID{}
	selected := map[ID]bool{}
	for _, id := range g.Options.Photos {
		selected[id] = true
	}
	for _, p := range g.Photos {
		if _, ok := photos[p.ID]; ok || !portableCounter(p.ID, g.Counters.Photos) || !text(p.Description, 65536) || !text(p.CreatedAt, 64) || p.Revision <= 0 || p.NextVersionNumber <= 0 || p.NextVersionNumber > math.MaxInt32+1 {
			return portableError("photo")
		}
		photos[p.ID] = p
	}
	for _, a := range g.Aliases {
		if _, ok := aliases[a.Alias]; ok || a.Alias == a.Photo || !photos[a.Alias].Deleted || !selected[a.Photo] || photos[a.Photo].ID == "" {
			return portableError("alias")
		}
		aliases[a.Alias] = a.Photo
	}
	for id, p := range photos {
		if !selected[id] && aliases[id] == "" || selected[id] && (p.Deleted || aliases[id] != "") {
			return portableError("unselected or aliased photo")
		}
	}
	for id := range selected {
		if photos[id].ID == "" {
			return portableError("selection absent")
		}
	}
	numbers := map[ID]map[int]bool{}
	for _, v := range g.Versions {
		p, ok := photos[v.PhotoID]
		if _, duplicate := versions[v.ID]; duplicate || !ok || !selected[v.PhotoID] || !portableCounter(v.ID, g.Counters.Versions) || v.Number <= 0 || v.Number > math.MaxInt32 || int64(v.Number) >= p.NextVersionNumber || v.Position < 0 || v.Position > math.MaxInt32 || v.Revision <= 0 || !text(v.Title, 65536) {
			return portableError("version")
		}
		if numbers[v.PhotoID] == nil {
			numbers[v.PhotoID] = map[int]bool{}
		}
		if numbers[v.PhotoID][v.Number] {
			return portableError("duplicate version number")
		}
		numbers[v.PhotoID][v.Number] = true
		versions[v.ID] = v
	}
	payloadVersions := map[ID]bool{}
	for _, id := range g.Options.Versions {
		if versions[id].ID == "" {
			return portableError("foreign selected version")
		}
		payloadVersions[id] = true
	}
	for _, v := range g.Versions {
		if g.Options.PayloadScope == PortableAllVersions || g.Options.PayloadScope == PortablePreferredVersions && photos[v.PhotoID].PreferredVersion != nil && *photos[v.PhotoID].PreferredVersion == v.ID {
			payloadVersions[v.ID] = true
		}
	}
	for _, p := range g.Photos {
		if !portableOptional(p.PreferredVersion, func(id ID) bool { return versions[id].PhotoID == p.ID }) {
			return portableError("foreign preferred version")
		}
	}
	for _, r := range g.Representations {
		_, ok := versions[r.VersionID]
		if _, dup := reps[r.ID]; dup || !ok || !portableCounter(r.ID, g.Counters.Representations) || r.Revision <= 0 || r.Width < 0 || r.Height < 0 || (r.Width == 0) != (r.Height == 0) || r.Width > 1000000 || r.Height > 1000000 {
			return portableError("representation")
		}
		if r.Role != "original" && r.Role != "raw" && r.Role != "rendered" && r.Role != "preview" || r.Format != "orf" && r.Format != "jpeg" && r.Format != "png" && r.Format != "tiff" {
			return portableError("representation format/role")
		}
		reps[r.ID] = r
	}
	for _, v := range g.Versions {
		if !portableOptional(v.PreferredRepresentation, func(id ID) bool { return reps[id].VersionID == v.ID }) {
			return portableError("foreign preferred representation")
		}
	}
	for _, r := range g.Roots {
		if roots[r.ID] || !portableCounter(r.ID, g.Counters.Roots) || !portableName(r.Name) {
			return portableError("root")
		}
		roots[r.ID] = true
	}
	for _, f := range g.Files {
		r, ok := reps[f.RepresentationID]
		if _, dup := files[f.ID]; dup || !ok || !roots[f.RootID] || !portableCounter(f.ID, g.Counters.Files) || f.Revision <= 0 || f.SizeBytes < 0 || f.SizeBytes > source.MaxBytes || !portableName(f.DisplayName) || f.PayloadName != "files/"+string(f.ID)+"."+r.Format || f.SHA256 != "" && !canonicalHash(f.SHA256) {
			return portableError("file descriptor")
		}
		if f.Payload && (!payloadVersions[r.VersionID] || f.Missing != "") || !f.Payload && f.Missing != "excluded" && f.Missing != "unavailable" || !f.Payload && f.Missing == "excluded" && payloadVersions[r.VersionID] {
			return portableError("payload scope")
		}
		if f.Payload {
			if f.SizeBytes > PortableMaxPayloadBytes-payloadBytes {
				return portableError("payload byte budget")
			}
			payloadBytes += f.SizeBytes
		}
		files[f.ID] = f
	}
	activeAlbums := 0
	for _, a := range g.Albums {
		if _, dup := albums[a.ID]; dup || !portableCounter(a.ID, g.Counters.Albums) || a.Revision <= 0 {
			return portableError("album")
		}
		if err := a.Validate(); err != nil {
			return err
		}
		albums[a.ID] = a
		if !a.Deleted {
			activeAlbums++
		}
	}
	if activeAlbums > 500 {
		return portableError("active album budget")
	}
	for _, a := range g.Albums {
		seen := map[ID]bool{a.ID: true}
		for p, depth := a.Parent, 1; p != nil; depth++ {
			parent, ok := albums[*p]
			if !ok || seen[*p] || depth >= 64 || parent.Kind != "folder" || parent.Deleted && !a.Deleted {
				return portableError("album hierarchy")
			}
			seen[*p] = true
			p = parent.Parent
		}
	}
	members := map[[2]ID]bool{}
	for _, m := range g.Members {
		key := [2]ID{m.Album, m.Photo}
		if members[key] || albums[m.Album].ID == "" || albums[m.Album].Kind != "manual" || !selected[m.Photo] || m.Position < 0 || m.Position > 1000000 {
			return portableError("album membership")
		}
		members[key] = true
	}
	subjectOK := func(s Subject) bool {
		return selected[s.Photo] && portableOptional(s.Version, func(id ID) bool { return versions[id].PhotoID == s.Photo }) &&
			(s.Representation == nil || s.Version != nil && reps[*s.Representation].VersionID == *s.Version)
	}
	metadata := map[int64]bool{}
	markdownPhotos := map[ID]bool{}
	for _, m := range g.Metadata {
		safeRef := m.SourceRef == overrideRef || strings.HasPrefix(m.SourceRef, "portable:provenance:") && canonicalHash(strings.TrimPrefix(m.SourceRef, "portable:provenance:"))
		safeRevision := canonicalHash(m.SourceRevision)
		maxValue := 65536
		if portableMarkdownDescription(m.Metadata) {
			revision := strings.TrimPrefix(m.SourceRevision, descriptionMarkdownRevision)
			safeRevision = canonicalHash(revision) && !markdownPhotos[m.Subject.Photo]
			markdownPhotos[m.Subject.Photo] = true
			maxValue = 6*65536 + 2 // JSON escaping can expand each source byte.
			var source string
			if err := json.Unmarshal(m.Value, &source); err != nil {
				return portableError("description source")
			}
			_, caption, err := renderDescription(changeState{Text: source, Markdown: true})
			if err != nil || caption != photos[m.Subject.Photo].Description {
				return portableError("description projection")
			}
		}
		if metadata[m.ID] || m.ID <= 0 || m.ID > g.Counters.Metadata || !subjectOK(m.Subject) || len(m.Value) > maxValue || !portableMetadataValue(m.Metadata, g.Options.IncludeLocation, g.Options.IncludeTags) || !safeRef || !safeRevision || !text(m.CreatedAt, 64) {
			return portableError("metadata/privacy")
		}
		if m.SourceKind != "user" && m.SourceKind != "sidecar" && m.SourceKind != "source_catalog" && m.SourceKind != "embedded" && m.SourceKind != "inferred" && m.SourceKind != "filesystem" {
			return portableError("metadata source")
		}
		if m.Confidence != nil && (*m.Confidence < 0 || *m.Confidence > 1 || math.IsNaN(*m.Confidence)) {
			return portableError("metadata confidence")
		}
		metadata[m.ID] = true
	}
	if err := validatePortableTags(g, metadata, selected); err != nil {
		return err
	}
	comments := map[string]Comment{}
	for _, c := range g.Comments {
		if _, dup := comments[c.ID]; dup || !g.Options.IncludeComments || !portableUUID(c.ID) || !selected[c.Photo] || photos[c.Origin].ID == "" || c.Revision <= 0 || !subjectOK(Subject{Photo: c.Photo, Version: c.Version}) || !text(c.CreatedAt, 64) || !text(c.UpdatedAt, 64) {
			return portableError("comment")
		}
		if err := (CommentInput{Source: c.Source, Readable: c.Readable, Format: c.Format, Author: c.Author}).Validate(); err != nil {
			return err
		}
		comments[c.ID] = c
	}
	history := map[string]map[int64]bool{}
	for _, h := range g.CommentHistory {
		c, ok := comments[h.CommentID]
		owner := h.Photo
		if target := aliases[owner]; target != "" {
			owner = target
		}
		validHistorySubject := photos[h.Photo].ID != "" && portableOptional(h.Version, func(id ID) bool { return versions[id].ID != "" && versions[id].PhotoID == owner })
		if !ok || !g.Options.IncludeHistory || h.Revision <= 0 || h.Revision > c.Revision || !validHistorySubject || !text(h.UpdatedAt, 64) {
			return portableError("comment history")
		}
		if err := (CommentInput{Source: h.Source, Format: h.Format, Author: h.Author}).Validate(); err != nil {
			return err
		}
		if history[h.CommentID] == nil {
			history[h.CommentID] = map[int64]bool{}
		}
		if history[h.CommentID][h.Revision] {
			return portableError("duplicate history")
		}
		history[h.CommentID][h.Revision] = true
		if h.Revision == c.Revision {
			equalVersion := h.Version == nil && c.Version == nil || h.Version != nil && c.Version != nil && *h.Version == *c.Version
			if h.Photo != c.Photo || !equalVersion || h.Source != c.Source || h.Format != c.Format || h.Author != c.Author || h.Deleted != c.Deleted || h.UpdatedAt != c.UpdatedAt {
				return portableError("current comment history mismatch")
			}
		}
	}
	if g.Options.IncludeHistory {
		for _, c := range g.Comments {
			if !history[c.ID][c.Revision] {
				return portableError("missing current comment history")
			}
		}
	}
	people := map[string]bool{}
	for _, p := range g.People {
		if !g.Options.IncludePeople || people[p.ID] || !portableUUID(p.ID) || !text(p.Name, 128) || strings.TrimSpace(p.Name) == "" || p.Revision <= 0 {
			return portableError("person")
		}
		people[p.ID] = true
	}
	faces := map[string]bool{}
	for _, f := range g.Faces {
		if !g.Options.IncludePeople || faces[f.ID] || !portableUUID(f.ID) || !portableID(f.File) || files[f.File].RepresentationID != f.Representation || f.Revision <= 0 || f.Person != "" && !people[f.Person] || (f.State == "confirmed") != (f.Person != "") || f.State != "confirmed" && f.State != "unknown" && f.State != "ignored" && f.State != "not_face" || f.Basis != "upright_full" && f.Basis != "representation_preview" {
			return portableError("face")
		}
		if err := f.Region.Validate(); err != nil {
			return err
		}
		faces[f.ID] = true
	}
	pairs := map[ID]bool{}
	for _, p := range g.Pairs {
		raw, jpeg := files[p.RawFile], files[p.JPEGFile]
		if pairs[p.ID] || !portableCounter(p.ID, g.Counters.Pairs) || raw.ID == "" || jpeg.ID == "" || reps[raw.RepresentationID].Format != "orf" || reps[jpeg.RepresentationID].Format != "jpeg" || versions[reps[raw.RepresentationID].VersionID].PhotoID == versions[reps[jpeg.RepresentationID].VersionID].PhotoID || p.Revision <= 0 || p.Source != "manual" && p.Source != "automatic" || !text(p.CreatedAt, 64) || p.Active && p.EndedReason != "" || !p.Active && p.EndedReason != "unpaired" && p.EndedReason != "invalidated" {
			return portableError("native pair")
		}
		pairs[p.ID] = true
	}
	for _, s := range g.Omissions {
		if !text(s, 256) || strings.ContainsAny(s, "/\\") {
			return portableError("omission")
		}
	}
	optionBytes, _ := json.Marshal(g.Options)
	budget := portableExportBudget{used: 4096 + len(optionBytes)}
	if err := budget.account(g); err != nil {
		return err
	}
	b, err := json.Marshal(g)
	if err != nil || len(b) > PortableMaxBytes {
		return portableError("byte budget or encoding")
	}
	return nil
}

// Only known, structurally validated values cross the privacy boundary.
// Arbitrary strings, tags, raw snapshots and unrecognized fields are omitted.
func portableMetadataValue(m Metadata, location bool, tags ...bool) bool {
	includeTags := len(tags) > 0 && tags[0]
	if bytes.Equal(bytes.TrimSpace(m.Value), []byte("null")) {
		return !m.Accepted && (m.Field == "rating" || m.Field == "orientation" || m.Field == "capture_date" || m.Field == "location" && location || m.Field == "tags" && includeTags)
	}
	d := json.NewDecoder(bytes.NewReader(m.Value))
	d.DisallowUnknownFields()
	switch m.Field {
	case "description":
		var source string
		if !portableMarkdownDescription(m) || d.Decode(&source) != nil || !text(source, 65536) {
			return false
		}
	case "tags":
		if !includeTags {
			return false
		}
		_, err := tagStrings(m.Value)
		return err == nil
	case "rating":
		var n int
		if err := d.Decode(&n); err != nil || n < 0 || n > 5 {
			return false
		}
	case "orientation":
		var n int
		if err := d.Decode(&n); err != nil || n < 1 || n > 8 {
			return false
		}
	case "capture_date":
		var v DateInput
		if err := d.Decode(&v); err != nil || v.Original != v.Local {
			return false
		}
		if _, err := ResolveDate(v, "UTC"); err != nil && !errors.Is(err, ErrAmbiguousTime) && !errors.Is(err, ErrNonexistentTime) {
			return false
		}
	case "location":
		if !location {
			return false
		}
		var v Location
		if err := d.Decode(&v); err != nil || (MetadataEdit{Location: &v}).Validate("UTC") != nil {
			return false
		}
	default:
		return false
	}
	return d.Decode(new(any)) == io.EOF
}

func portableMarkdownDescription(m Metadata) bool {
	return m.Field == "description" && m.Accepted && m.SourceKind == "user" &&
		m.SourceRef == overrideRef && m.Subject.Version == nil && m.Subject.Representation == nil &&
		strings.HasPrefix(m.SourceRevision, descriptionMarkdownRevision)
}

func portablePayloadName(id ID, format string) string {
	return path.Join("files", string(id)+"."+format)
}
