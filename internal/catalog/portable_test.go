package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/source"
)

type portableFixture struct {
	store                *Store
	photo                Photo
	version, second      Version
	file, other          FileInstance
	root                 Root
	alias                Photo
	comment              Comment
	folder, album, smart Album
	person, face         string
}

func portableExec(t *testing.T, s *Store, statement string, args ...any) {
	t.Helper()
	if err := s.write(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, statement, args...)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func newPortableFixture(t *testing.T) portableFixture {
	t.Helper()
	ctx := context.Background()
	s, _ := testStore(t)
	p, v, r, root, f := testGraph(t, s)
	current, err := s.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := s.AddVersion(ctx, p.ID, current.Revision, 3, "Alternate label")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := s.AddRepresentation(ctx, v2.ID, v2.Revision, Representation{Role: "rendered", Format: "jpeg", Width: 512, Height: 384})
	if err != nil {
		t.Fatal(err)
	}
	f2, err := s.AddFile(ctx, r2.ID, r2.Revision, FileInstance{RootID: root.ID, RelativePath: "private/SECRET_PERSON.jpg", Status: "present", SizeBytes: 1234})
	if err != nil {
		t.Fatal(err)
	}
	alias, err := s.CreatePhoto(ctx, "Former source photo")
	if err != nil {
		t.Fatal(err)
	}
	portableExec(t, s, "UPDATE photos SET deleted=1,next_version_number=9 WHERE id=?", alias.ID)
	portableExec(t, s, "INSERT INTO photo_id_aliases(alias_id,photo_id) VALUES(?,?)", alias.ID, p.ID)
	portableExec(t, s, "UPDATE photos SET next_version_number=40 WHERE id=?", p.ID)
	portableExec(t, s, "UPDATE photo_versions SET position=7 WHERE id=?", v.ID)
	portableExec(t, s, "UPDATE photo_versions SET position=2 WHERE id=?", v2.ID)
	current, err = s.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateComment(ctx, p.ID, current.Revision, CommentInput{Version: &v2.ID, Source: "Initial comment", Readable: "Initial comment", Author: "Owner", Format: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	c, err = s.EditComment(ctx, c.ID, c.Revision, CommentInput{Source: "Edited comment", Readable: "Edited comment", Author: "Owner", Format: "markdown"}, "edit")
	if err != nil {
		t.Fatal(err)
	}
	portableExec(t, s, "UPDATE comments SET origin_photo_id=?,revision=revision+1 WHERE id=?", alias.ID, c.ID)
	c, err = s.Comment(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	portableExec(t, s, "UPDATE comment_revisions SET photo_id=? WHERE comment_id=? AND revision=1", alias.ID, c.ID)
	folder, err := s.SaveAlbum(ctx, Album{Kind: "folder", Name: "Folder", Position: 1}, 0)
	if err != nil {
		t.Fatal(err)
	}
	album, err := s.SaveAlbum(ctx, Album{Kind: "manual", Name: "Favorites", Parent: &folder.ID, Position: 9}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(ctx, album.ID, album.Revision, []ID{p.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	rating := 3
	smart, err := s.SaveAlbum(ctx, Album{Kind: "smart", Name: "Smart", Parent: &folder.ID, Position: 2, Rule: SmartRule{Format: "jpeg", Year: "2020", MinRating: &rating}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Metadata{
		{Subject: Subject{Photo: p.ID}, Field: "rating", Value: json.RawMessage(`4`), SourceKind: "user"},
		{Subject: Subject{Photo: p.ID, Version: &v.ID, Representation: &r.ID}, Field: "orientation", Value: json.RawMessage(`6`), SourceKind: "embedded"},
		{Subject: Subject{Photo: p.ID}, Field: "capture_date", Value: json.RawMessage(`{"original":"SECRET_GPS","local":"2020-06-07T08:09:10","precision":"second"}`), SourceKind: "embedded"},
		{Subject: Subject{Photo: p.ID}, Field: "location", Value: json.RawMessage(`{"latitude":51.5,"longitude":-0.1,"place":"Opted-in place"}`), SourceKind: "embedded"},
		{Subject: Subject{Photo: p.ID}, Field: "raw", Value: json.RawMessage(`{"GPS":"SECRET_GPS","people":"SECRET_PERSON","path":"/SECRET/source"}`), SourceKind: "source_catalog"},
		{Subject: Subject{Photo: p.ID}, Field: "tags", Value: json.RawMessage(`["SECRET_PERSON"]`), SourceKind: "user"},
	} {
		m.SourceRef = "/SECRET/source"
		m.SourceRevision = "SECRET_SNAPSHOT"
		m.Accepted = true
		putTestMetadata(t, s, m)
	}
	oldSignature := source.Signature{Identity: source.Identity{Device: 99, Inode: 888}, Size: 1234, Modified: 111, Mode: 0100600}
	signature, _ := json.Marshal(oldSignature)
	portableExec(t, s, `INSERT INTO file_observations VALUES(?,?,?,?,?,?,?,?)`, f.ID, "99", "888", "0", string(signature), strings.Repeat("a", 64), ScanPipeline, `{"format":"jpeg","width":1024,"height":768,"metadata":{"GPS":"SECRET_GPS"},"warnings":["SECRET_SNAPSHOT"]}`)
	person, face := uuid.NewString(), uuid.NewString()
	portableExec(t, s, "INSERT INTO people(id,name) VALUES(?,?)", person, "Opted-in person")
	portableExec(t, s, `INSERT INTO faces(id,representation_id,file_id,source_revision,person_id,state,x,y,w,h,basis,provenance) VALUES(?,?,?,'SECRET_SNAPSHOT',?,'confirmed',0.1,0.2,0.3,0.4,'upright_full','{"private":"SECRET_SNAPSHOT"}')`, face, r.ID, f.ID, person)
	// Published counters and unselected records must survive a small selection.
	if err := s.ReconcileCounters(ctx, HighWater{Photos: 7000, Versions: 8000, Representations: 9000, FileInstances: 1<<54 + 19}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePhoto(ctx, "Unselected large ID"); err != nil {
		t.Fatal(err)
	}
	portableExec(t, s, "INSERT INTO sqlite_sequence(name,seq) VALUES('photo_group_history',12345)")
	portableExec(t, s, "INSERT INTO sqlite_sequence(name,seq) VALUES('scan_entries',67890)")
	return portableFixture{s, p, v, v2, f, f2, root, alias, c, folder, album, smart, person, face}
}

func portableOptions(p ID) PortableExportOptions {
	return PortableExportOptions{Photos: []ID{p}, PayloadScope: PortablePreferredVersions}
}
func clonePortable(t *testing.T, g *PortableGraph) *PortableGraph {
	t.Helper()
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	var out PortableGraph
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}
func portableCount(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func portableBinding(t *testing.T) PortableFileBinding {
	t.Helper()
	return PortableFileBinding{
		Root:      source.Root{Path: filepath.Join(t.TempDir(), "fresh-root"), Identity: source.Identity{Device: 7, Inode: 10}, CaseSensitive: false},
		Signature: source.Signature{Identity: source.Identity{Device: 7, Inode: 20}, Birth: 17, Size: 1234, Modified: 222, Changed: 333, Mode: 0100600},
		SHA256:    strings.Repeat("a", 64), RelativePath: "files/1.jpeg", SourceRevision: strings.Repeat("b", 64),
	}
}

func TestPortableRoundTripPrivacyIdentityAndCounters(t *testing.T) {
	f := newPortableFixture(t)
	ctx := context.Background()
	g, err := f.store.ExportPortable(ctx, portableOptions(f.photo.ID))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{f.root.Path, "SECRET_GPS", "SECRET_PERSON", "SECRET_SNAPSHOT", "/SECRET/source"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("privacy leak %q", secret)
		}
	}
	if len(g.Comments) != 0 || len(g.Faces) != 0 || len(g.People) != 0 || len(g.Albums) != 0 || len(g.Members) != 0 || len(g.Pairs) != 0 || len(g.Metadata) != 3 || len(g.Omissions) == 0 {
		t.Fatalf("default privacy: %+v", g)
	}
	if len(g.Photos) != 2 || len(g.Aliases) != 1 || len(g.Versions) != 2 || len(g.Files) != 2 || !g.Files[0].Payload || g.Files[1].Missing != "excluded" {
		t.Fatalf("descriptors lost: %+v", g)
	}
	if g.Counters.Photos != 7001 || g.Counters.Files != 1<<54+19 || g.Counters.GroupHistory != 12345 || g.Counters.ScanEntries != 67890 {
		t.Fatalf("incomplete counters: %+v", g.Counters)
	}
	decoded, err := DecodePortable(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := testStore(t)
	b := portableBinding(t)
	err = dst.ImportPortable(ctx, decoded, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing"), Bindings: map[ID]PortableFileBinding{f.file.ID: b}})
	if err != nil {
		t.Fatal(err)
	}
	info, err := dst.Info(ctx)
	if err != nil || info.UUID != g.LibraryUUID || info.Timezone != g.Timezone {
		t.Fatalf("identity: %+v %v", info, err)
	}
	p, err := dst.Photo(ctx, f.photo.ID)
	if err != nil || p.PreferredVersion == nil || *p.PreferredVersion != f.version.ID {
		t.Fatalf("preference: %+v %v", p, err)
	}
	var next int64
	if err := dst.db.QueryRow("SELECT next_version_number FROM photos WHERE id=?", p.ID).Scan(&next); err != nil || next != 40 {
		t.Fatalf("next=%d %v", next, err)
	}
	if portableCount(t, dst, "photo_id_aliases") != 1 || portableCount(t, dst, "album_photos") != 0 || portableCount(t, dst, "albums") != 0 {
		t.Fatal("aliases lost or excluded albums restored")
	}
	view, err := dst.Versions(ctx, p.ID)
	if err != nil || len(view.Editions) != 2 || view.Editions[0].ID != f.second.ID {
		t.Fatalf("version ordering: %+v %v", view, err)
	}
	present, err := dst.File(ctx, f.file.ID)
	if err != nil || present.Status != "present" || present.ModifiedNS != b.Signature.Modified || present.RelativePath != b.RelativePath {
		t.Fatalf("binding: %+v %v", present, err)
	}
	missing, err := dst.File(ctx, f.other.ID)
	if err != nil || missing.Status != "missing" || missing.ModifiedNS != 0 {
		t.Fatalf("missing descriptor: %+v %v", missing, err)
	}
	var device, inode, signature, extraction, pipeline string
	if err := dst.db.QueryRow("SELECT device,inode,signature,extraction,pipeline FROM file_observations WHERE file_id=?", f.file.ID).Scan(&device, &inode, &signature, &extraction, &pipeline); err != nil {
		t.Fatal(err)
	}
	if device != "7" || inode != "20" || strings.Contains(signature, "888") || strings.Contains(extraction, "SECRET") || pipeline != PortableObservationPipeline {
		t.Fatal("stale observations restored")
	}
	for _, table := range []string{"authorized_roots", "write_authorities", "jobs", "ai_analyses", "ai_faces", "similarity_descriptors", "comments", "people"} {
		if portableCount(t, dst, table) != 0 {
			t.Fatalf("unexpected %s", table)
		}
	}
	for _, c := range g.Counters.entries() {
		var high int64
		if err := dst.db.QueryRow("SELECT seq FROM sqlite_sequence WHERE name=?", c.name).Scan(&high); err != nil || high != *c.value {
			t.Fatalf("counter %s=%d want %d: %v", c.name, high, *c.value, err)
		}
		var clock int64
		if err := dst.db.QueryRow("SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&clock); err != nil || clock <= g.CatalogRevision {
			t.Fatalf("old cursors remain valid: %d %v", clock, err)
		}
	}
	newPhoto, err := dst.CreatePhoto(ctx, "After restore")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := EncodeID(7002)
	if newPhoto.ID != want {
		t.Fatalf("counter reused %s", newPhoto.ID)
	}
	newVersion, err := dst.AddVersion(ctx, p.ID, p.Revision, 40, "Next version")
	if err != nil {
		t.Fatal(err)
	}
	want, _ = EncodeID(8001)
	if newVersion.ID != want {
		t.Fatalf("version counter reused %s", newVersion.ID)
	}
}

func TestPortableOptionalHistoryPeopleLocationAndMissing(t *testing.T) {
	f := newPortableFixture(t)
	ctx := context.Background()
	o := portableOptions(f.photo.ID)
	o.PayloadScope = PortableSelectedVersions
	o.Versions = []ID{f.second.ID}
	o.IncludeComments = true
	o.IncludeHistory = true
	o.IncludeLocation = true
	o.IncludePeople = true
	o.IncludeAlbums = true
	g, err := f.store.ExportPortable(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Comments) != 1 || len(g.CommentHistory) != 3 || len(g.Faces) != 1 || len(g.People) != 1 || len(g.Albums) != 3 || len(g.Members) != 1 || len(g.Metadata) != 4 || g.Files[0].Missing != "excluded" || !g.Files[1].Payload {
		t.Fatalf("optional graph: %+v", g)
	}
	dst, _ := testStore(t)
	missingBase := filepath.Join(t.TempDir(), "missing")
	if err := dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: missingBase}); err != nil {
		t.Fatal(err)
	}
	restoredAlbums, err := dst.Albums(ctx)
	if err != nil || len(restoredAlbums) != 3 || portableCount(t, dst, "album_photos") != 1 {
		t.Fatalf("opted-in album round trip: %+v %v", restoredAlbums, err)
	}
	for _, album := range restoredAlbums {
		if album.ID == f.album.ID && (album.Parent == nil || *album.Parent != f.folder.ID || album.Position != 9) {
			t.Fatal("album hierarchy or position changed")
		}
		if album.ID == f.smart.ID && (album.Rule.Year != "2020" || album.Rule.MinRating == nil || *album.Rule.MinRating != 3) {
			t.Fatal("smart album rule changed")
		}
	}
	c, err := dst.Comment(ctx, f.comment.ID)
	if err != nil || c.Origin != f.alias.ID || c.Version == nil || *c.Version != f.second.ID || c.Revision != f.comment.Revision {
		t.Fatalf("comment identity: %+v %v", c, err)
	}
	h, err := dst.CommentHistory(ctx, c.ID, 0)
	if err != nil || len(h) != 3 || h[0].Source != "Edited comment" || h[2].Source != "Initial comment" || h[2].Photo != f.alias.ID {
		t.Fatalf("comment history: %+v %v", h, err)
	}
	var basis string
	if err := dst.db.QueryRow("SELECT source_revision FROM faces WHERE id=?", f.face).Scan(&basis); err != nil || basis != "portable-stale" {
		t.Fatalf("face geometry not stale: %s %v", basis, err)
	}
	var path string
	if err := dst.db.QueryRow("SELECT path FROM roots WHERE id=?", f.root.ID).Scan(&path); err != nil || path != filepath.Join(missingBase, "root-"+string(f.root.ID)) {
		t.Fatalf("missing root: %s %v", path, err)
	}
	if portableCount(t, dst, "file_observations") != 0 {
		t.Fatal("unbound original has observation")
	}
	for _, file := range g.Files {
		v, err := dst.File(ctx, file.ID)
		if err != nil || v.Status != "missing" {
			t.Fatalf("unbound payload: %+v %v", v, err)
		}
	}
	// Explicit fresh basis binding is the only way to carry geometry forward.
	all := clonePortable(t, g)
	all.Options.PayloadScope = PortableAllVersions
	all.Options.Versions = nil
	for i := range all.Files {
		all.Files[i].Payload = true
		all.Files[i].Missing = ""
	}
	fresh, _ := testStore(t)
	b := portableBinding(t)
	b.FreshFaceBasis = true
	if err := fresh.ImportPortable(ctx, all, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing"), Bindings: map[ID]PortableFileBinding{f.file.ID: b}}); err != nil {
		t.Fatal(err)
	}
	if err := fresh.db.QueryRow("SELECT source_revision FROM faces WHERE id=?", f.face).Scan(&basis); err != nil || basis != b.SourceRevision {
		t.Fatalf("explicit fresh face basis: %s %v", basis, err)
	}
}

func TestPortableStrictSelectionAndGraphValidation(t *testing.T) {
	f := newPortableFixture(t)
	ctx := context.Background()
	for _, o := range []PortableExportOptions{
		{PayloadScope: PortableAllVersions},
		{Photos: []ID{f.photo.ID, f.photo.ID}, PayloadScope: PortableAllVersions},
		{Photos: []ID{"01"}, PayloadScope: PortableAllVersions},
		{Photos: []ID{f.photo.ID}},
		{Photos: []ID{f.photo.ID}, PayloadScope: PortableAllVersions, Versions: []ID{f.version.ID}},
		{Photos: []ID{f.photo.ID}, PayloadScope: PortableSelectedVersions, Versions: []ID{"zzz"}},
		{Photos: []ID{f.alias.ID}, PayloadScope: PortableAllVersions},
		{Photos: []ID{"zzz"}, PayloadScope: PortableAllVersions},
		{Photos: []ID{f.photo.ID}, PayloadScope: PortableAllVersions, IncludeHistory: true},
	} {
		if _, err := f.store.ExportPortable(ctx, o); err == nil {
			t.Fatalf("accepted selection %+v", o)
		}
	}
	validationOptions := portableOptions(f.photo.ID)
	validationOptions.IncludeAlbums = true
	g, err := f.store.ExportPortable(ctx, validationOptions)
	if err != nil {
		t.Fatal(err)
	}
	tooMany := portableOptions(f.photo.ID)
	for i := int64(2); i <= 201; i++ {
		id, _ := EncodeID(i)
		tooMany.Photos = append(tooMany.Photos, id)
	}
	if _, err := f.store.ExportPortable(ctx, tooMany); !errors.Is(err, ErrInvariant) {
		t.Fatalf("unbounded selection: %v", err)
	}
	mutations := map[string]func(*PortableGraph){
		"format downgrade":         func(g *PortableGraph) { g.Version = 0 },
		"schema downgrade":         func(g *PortableGraph) { g.SchemaVersion = 22 },
		"schema newer":             func(g *PortableGraph) { g.SchemaVersion++ },
		"UUID":                     func(g *PortableGraph) { g.LibraryUUID = "invalid" },
		"negative counter":         func(g *PortableGraph) { g.Counters.Jobs = -1 },
		"low counter":              func(g *PortableGraph) { g.Counters.Photos = 1 },
		"duplicate ID":             func(g *PortableGraph) { g.Versions[1].ID = g.Versions[0].ID },
		"malformed ID":             func(g *PortableGraph) { g.Files[0].ID = "00" },
		"foreign preferred":        func(g *PortableGraph) { id := ID("zzz"); g.Photos[0].PreferredVersion = &id },
		"foreign version":          func(g *PortableGraph) { g.Versions[0].PhotoID = g.Aliases[0].Alias },
		"version number":           func(g *PortableGraph) { g.Photos[0].NextVersionNumber = 1 },
		"duplicate version number": func(g *PortableGraph) { g.Versions[1].Number = g.Versions[0].Number },
		"foreign rep":              func(g *PortableGraph) { g.Representations[0].VersionID = "zzz" },
		"foreign file":             func(g *PortableGraph) { g.Files[0].RepresentationID = "zzz" },
		"absolute payload":         func(g *PortableGraph) { g.Files[0].PayloadName = "/SECRET/path" },
		"traversal payload":        func(g *PortableGraph) { g.Files[0].PayloadName = "../path" },
		"root path":                func(g *PortableGraph) { g.Roots[0].Name = "/SECRET/root" },
		"foreign root":             func(g *PortableGraph) { g.Files[0].RootID = "zzz" },
		"payload bypass":           func(g *PortableGraph) { g.Files[1].Payload = true; g.Files[1].Missing = "" },
		"foreign alias":            func(g *PortableGraph) { g.Aliases[0].Photo = "zzz" },
		"album cycle":              func(g *PortableGraph) { g.Albums[0].Parent = &g.Albums[0].ID },
		"albums without consent":   func(g *PortableGraph) { g.Options.IncludeAlbums = false },
		"foreign album member":     func(g *PortableGraph) { g.Members[0].Photo = "zzz" },
		"opaque metadata":          func(g *PortableGraph) { g.Metadata[0].Field = "raw" },
		"location bypass": func(g *PortableGraph) {
			g.Metadata[0].Field = "location"
			g.Metadata[0].Value = json.RawMessage(`{"latitude":1,"longitude":2}`)
		},
		"metadata unknown members": func(g *PortableGraph) {
			g.Metadata[0].Field = "capture_date"
			g.Metadata[0].Value = json.RawMessage(`{"local":"2020","precision":"year","GPS":"SECRET"}`)
		},
		"provenance path": func(g *PortableGraph) { g.Metadata[0].SourceRef = "/SECRET/source" },
		"graph nodes":     func(g *PortableGraph) { g.Roots = make([]PortableRoot, PortableMaxNodes+1) },
		"graph bytes":     func(g *PortableGraph) { g.Photos[0].Description = strings.Repeat("x", PortableMaxBytes+1) },
	}

	dst, _ := testStore(t)
	before, _ := dst.Info(ctx)
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			bad := clonePortable(t, g)
			mutate(bad)
			if err := dst.ImportPortable(ctx, bad, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}); err == nil {
				t.Fatal("accepted bad graph")
			}
			after, _ := dst.Info(ctx)
			if after.UUID != before.UUID || portableCount(t, dst, "photos") != 0 || portableCount(t, dst, "roots") != 0 {
				t.Fatal("rejected import changed target")
			}
		})
	}
	data, _ := json.Marshal(g)
	for _, bad := range [][]byte{append(append([]byte{}, data...), []byte(` {}`)...), []byte(`{"unknown":true}`), bytes.Repeat([]byte(" "), PortableMaxBytes+1)} {
		if _, err := DecodePortable(bytes.NewReader(bad)); err == nil {
			t.Fatal("accepted bad encoded graph")
		}
	}
}

func TestPortableBindingsConflictsAndAtomicity(t *testing.T) {
	f := newPortableFixture(t)
	ctx := context.Background()
	o := portableOptions(f.photo.ID)
	o.PayloadScope = PortableAllVersions
	g, err := f.store.ExportPortable(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := testStore(t)
	before, _ := dst.Info(ctx)
	beforeSequences := portableCount(t, dst, "sqlite_sequence")
	missing := filepath.Join(t.TempDir(), "missing")
	for name, change := range map[string]func(*PortableFileBinding){
		"hash":          func(b *PortableFileBinding) { b.SHA256 = strings.Repeat("c", 64) },
		"size":          func(b *PortableFileBinding) { b.Signature.Size++ },
		"root identity": func(b *PortableFileBinding) { b.Root.Identity.Device++ },
		"unsafe path":   func(b *PortableFileBinding) { b.RelativePath = "../escape" },
		"old revision":  func(b *PortableFileBinding) { b.SourceRevision = "" },
		"mode":          func(b *PortableFileBinding) { b.Signature.Mode = 0040700 },
		"relative root": func(b *PortableFileBinding) { b.Root.Path = "relative" },
	} {
		t.Run(name, func(t *testing.T) {
			b := portableBinding(t)
			change(&b)
			if err := dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: missing, Bindings: map[ID]PortableFileBinding{f.file.ID: b}}); err == nil {
				t.Fatal("accepted bad binding")
			}
		})
	}
	b := portableBinding(t)
	if err := dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: missing, Bindings: map[ID]PortableFileBinding{"zzz": b}}); err == nil {
		t.Fatal("accepted foreign binding")
	}
	collision := b
	collision.Signature.Identity.Inode++
	collision.RelativePath = "FILES/1.JPEG"
	err = dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: missing, Bindings: map[ID]PortableFileBinding{f.file.ID: b, f.other.ID: collision}})
	if !errors.Is(err, ErrInvariant) {
		t.Fatalf("expected transactional path collision: %v", err)
	}
	after, _ := dst.Info(ctx)
	if after.UUID != before.UUID || portableCount(t, dst, "photos") != 0 || portableCount(t, dst, "roots") != 0 || portableCount(t, dst, "sqlite_sequence") != beforeSequences {
		t.Fatalf("partial import after collision: %+v", after)
	}
	if err := dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: missing}); err != nil {
		t.Fatal(err)
	}
	if err := dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: missing}); err == nil {
		t.Fatal("accepted nonempty target")
	}
	stateful, _ := testStore(t)
	if err := stateful.ReconcileCounters(ctx, HighWater{Photos: 100}); err != nil {
		t.Fatal(err)
	}
	if err := stateful.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: missing}); err == nil {
		t.Fatal("accepted published target IDs")
	}
}

func TestPortableNativeOverrideAndProvenanceRemainUsable(t *testing.T) {
	f := newPortableFixture(t)
	ctx := context.Background()
	p, err := f.store.Photo(ctx, f.photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	rating := 5
	if err := f.store.EditMetadata(ctx, p.ID, p.Revision, MetadataEdit{Rating: &rating}); err != nil {
		t.Fatal(err)
	}
	p, err = f.store.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.EditMetadata(ctx, p.ID, p.Revision, MetadataEdit{Clear: []string{"capture_date"}}); err != nil {
		t.Fatal(err)
	}
	g, err := f.store.ExportPortable(ctx, portableOptions(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := testStore(t)
	if err := dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}); err != nil {
		t.Fatal(err)
	}
	view, err := dst.PhotoMetadata(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range view.Fields {
		if field.Name == "rating" && (field.Selection.Value == nil || string(field.Selection.Value.Value) != "5" || field.Selection.Value.SourceRef != overrideRef) {
			t.Fatalf("native override precedence lost: %+v", field)
		}
	}
	rating = 2
	if err := dst.EditMetadata(ctx, p.ID, view.Photo.Revision, MetadataEdit{Rating: &rating}); err != nil {
		t.Fatal(err)
	}
	var active int
	if err := dst.db.QueryRow("SELECT count(*) FROM metadata_values WHERE photo_id=? AND field='rating' AND source_ref=? AND accepted=1", p.ID, overrideRef).Scan(&active); err != nil || active != 1 {
		t.Fatalf("editing did not supersede restored override: %d %v", active, err)
	}
	reexport, err := dst.ExportPortable(ctx, portableOptions(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range g.Metadata {
		for _, again := range reexport.Metadata {
			if m.ID == again.ID && (m.SourceRef != again.SourceRef || m.SourceRevision != again.SourceRevision) {
				t.Fatal("portable provenance unstable across generations")
			}
		}
	}
}

func TestPortablePhotoDescriptionPreservesCurrentMarkdown(t *testing.T) {
	f := newPortableFixture(t)
	viewer := testPrincipal(t, f.store, "caption-exporter", "viewer")
	ctx := WithAuthority(t.Context(), Authority{Principal: viewer, Capability: ReadLibrary})
	p, err := f.store.PhotoDescription(ctx, f.photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	old, err := f.store.SetPhotoDescription(ctx, f.photo.ID, p.Revision, "# Previous text")
	if err != nil {
		t.Fatal(err)
	}
	current, err := f.store.SetPhotoDescription(ctx, f.photo.ID, old.Revision, "**Current source**")
	if err != nil {
		t.Fatal(err)
	}
	graph, err := f.store.ExportPortable(t.Context(), portableOptions(f.photo.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range graph.Metadata {
		if row.Field == "description" && string(row.Value) != `"**Current source**"` {
			t.Fatalf("unexpected description provenance exported: %+v", row)
		}
	}
	dst, _ := testStore(t)
	options := PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}
	if err := dst.ImportPortable(t.Context(), graph, options); err != nil {
		t.Fatal(err)
	}
	restoredViewer := testPrincipal(t, dst, "caption-reader", "viewer")
	restoredCtx := WithAuthority(t.Context(), Authority{Principal: restoredViewer, Capability: ReadLibrary})
	restored, err := dst.PhotoDescription(restoredCtx, f.photo.ID)
	if err != nil || restored.Source != current.Source || restored.HTML != current.HTML {
		t.Fatalf("restored description = %+v, %v; want %+v", restored, err, current)
	}
}

func TestPortableNativePairRelationshipsAndMalformedOptionalData(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	raw, rv, rr, _, rf := testGraph(t, s)
	jpeg, jv, _, _, jf := testGraph(t, s)
	portableExec(t, s, "UPDATE representations SET format='orf',role='raw' WHERE id=?", rr.ID)
	portableExec(t, s, `INSERT INTO raw_jpeg_pairs(raw_file_id,jpeg_file_id,source,active,ended_reason) VALUES(?,?,'manual',0,'unpaired')`, rf.ID, jf.ID)
	options := PortableExportOptions{Photos: []ID{raw.ID, jpeg.ID}, PayloadScope: PortableAllVersions}
	defaultGraph, err := s.ExportPortable(ctx, options)
	if err != nil || len(defaultGraph.Pairs) != 0 || defaultGraph.Counters.Pairs != 1 {
		t.Fatalf("default relationship privacy or source counters: %+v %v", defaultGraph, err)
	}
	options.IncludeRelationships = true
	g, err := s.ExportPortable(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Pairs) != 1 || g.Pairs[0].RawFile != rf.ID || g.Pairs[0].JPEGFile != jf.ID {
		t.Fatalf("native source relation lost: %+v", g.Pairs)
	}
	// The importer keeps an active relationship as invalidated history until
	// separately authorized fresh eligibility can be reviewed.
	g.Pairs[0].Active = true
	g.Pairs[0].EndedReason = ""
	dst, _ := testStore(t)
	if err := dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}); err != nil {
		t.Fatal(err)
	}
	var active bool
	var reason string
	if err := dst.db.QueryRow("SELECT active,ended_reason FROM raw_jpeg_pairs WHERE id=?", g.Pairs[0].ID).Scan(&active, &reason); err != nil || active || reason != "invalidated" {
		t.Fatalf("stale pair eligibility: %t %s %v", active, reason, err)
	}
	for _, change := range []func(*PortableGraph){
		func(g *PortableGraph) { g.Options.IncludeRelationships = false },
		func(g *PortableGraph) { g.Pairs[0].JPEGFile = g.Pairs[0].RawFile },
		func(g *PortableGraph) { g.Versions[0].PreferredRepresentation = g.Versions[1].PreferredRepresentation },
		func(g *PortableGraph) {
			g.Comments = []Comment{{ID: uuid.NewString(), Photo: raw.ID, Origin: raw.ID, Version: &jv.ID, Source: "Foreign", Author: "Owner", Format: "plain", Revision: 1}}
			g.Options.IncludeComments = true
		},
		func(g *PortableGraph) {
			g.Options.Versions = []ID{rv.ID}
			g.Options.PayloadScope = PortableSelectedVersions
		},
	} {
		bad := clonePortable(t, g)
		change(bad)
		if bad.Validate() == nil {
			t.Fatal("accepted malformed native relationship")
		}
	}
}
