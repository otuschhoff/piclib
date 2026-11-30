package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestNormalizeTag(t *testing.T) {
	for _, tt := range []struct {
		name, input, label, key string
		invalid                 bool
	}{
		{"nfc", "  Cafe\u0301 ", "Café", "café", false},
		{"full_casefold", "Straße", "Straße", "strasse", false},
		{"greek_sigma", "ΟΣ", "ΟΣ", "οσ", false},
		{"flat_punctuation", "one/two", "one/two", "one/two", false},
		{"empty", " \u2003 ", "", "", true},
		{"control", " label\n ", "", "", true},
		{"nul", "one\x00two", "", "", true},
		{"invalid_utf8", string([]byte{0xff}), "", "", true},
		{"byte_limit", strings.Repeat("é", 128), strings.Repeat("é", 128), strings.Repeat("é", 128), false},
		{"byte_overflow", strings.Repeat("é", 129), "", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			label, key, err := NormalizeTag(tt.input)
			if (err != nil) != tt.invalid || !tt.invalid && (label != tt.label || key != tt.key) {
				t.Fatalf("%q: %q %q %v", tt.input, label, key, err)
			}
		})
	}
}

func tagPhotoLabelsForTest(t *testing.T, s *Store, id ID) []string {
	t.Helper()
	page, err := s.TagSelection(context.Background(), []ID{id}, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{}
	for _, tag := range page.Tags {
		labels = append(labels, tag.Label)
	}
	slices.Sort(labels)
	return labels
}
func tagByLabelForTest(t *testing.T, s *Store, label string) Tag {
	t.Helper()
	page, err := s.Tags(context.Background(), label, "", 100, true)
	if err != nil || len(page.Tags) != 1 {
		t.Fatalf("tag %q: %+v %v", label, page, err)
	}
	return page.Tags[0]
}
func editTagLabelsForTest(t *testing.T, s *Store, id ID, labels []string) {
	t.Helper()
	p, err := s.Photo(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMetadata(context.Background(), id, p.Revision, MetadataEdit{Tags: &labels}); err != nil {
		t.Fatal(err)
	}
}

func TestSortedTagsAcrossPages(t *testing.T) {
	s, _ := testStore(t)
	f := newPairingFixture(t, s, "label-order")
	a := f.observe(t, "a.jpg", pairingExtraction("jpeg"), nil)
	b := f.observe(t, "b.jpg", pairingExtraction("jpeg"), nil)
	editTagLabelsForTest(t, s, a.PhotoID, []string{"Trip 10", "Trip 2", "Trip 1", "Other"})
	editTagLabelsForTest(t, s, b.PhotoID, []string{"Trip 10"})
	ctx := t.Context()
	for _, tc := range []struct {
		order string
		want  []string
	}{
		{"name", []string{"Trip 1", "Trip 2", "Trip 10"}},
		{"count", []string{"Trip 10", "Trip 1", "Trip 2"}},
	} {
		t.Run(tc.order, func(t *testing.T) {
			var got []string
			cursor := ""
			for range len(tc.want) {
				page, err := s.SortedTags(ctx, "trip", cursor, 1, false, tc.order)
				if err != nil || len(page.Tags) != 1 {
					t.Fatalf("page %q: %+v, %v", cursor, page, err)
				}
				got = append(got, page.Tags[0].Label)
				cursor = page.NextCursor
			}
			if cursor != "" || !slices.Equal(got, tc.want) {
				t.Fatalf("got %v with next %q, want %v", got, cursor, tc.want)
			}
		})
	}
	first, err := s.SortedTags(ctx, "trip", "", 1, false, "name")
	if err != nil || first.NextCursor == "" {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	if _, err := s.SortedTags(ctx, "trip", first.NextCursor, 1, false, "count"); !errors.Is(err, ErrStaleCursor) {
		t.Fatalf("switched order: %v", err)
	}
	editTagLabelsForTest(t, s, b.PhotoID, []string{"Trip 2"})
	if _, err := s.SortedTags(ctx, "trip", first.NextCursor, 1, false, "name"); !errors.Is(err, ErrStaleCursor) {
		t.Fatalf("changed catalog: %v", err)
	}
}

func TestTagsMigrationPreservesNormalizationCollisionsAndScopedAuthority(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(state, "catalog.sqlite")
	db, err := sql.Open("sqlite", filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, migrationNames[:23]); err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO photos(id,description) VALUES(1,'legacy'),(2,'scoped');
INSERT INTO photo_versions(id,photo_id,number,title) VALUES(1,2,1,'one'),(2,2,2,'two');
INSERT INTO representations(id,version_id,role,format,width,height) VALUES(1,1,'original','jpeg',10,10),(2,2,'original','jpeg',10,10);
INSERT INTO roots(id,path,kind,case_sensitive,normalization) VALUES(1,'/synthetic','reference',1,'NFC');
INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(1,1,1,'one.jpg','one.jpg','missing',10,0),(2,2,1,'two.jpg','two.jpg','missing',10,0);
UPDATE photos SET preferred_version_id=1 WHERE id=2;
INSERT INTO metadata_values(photo_id,version_id,representation_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES
(1,NULL,NULL,'tags','["Straße","STRASSE","Café","Café"]','user','piclib:override','1',1),
(2,1,1,'tags','["Scope one"]','embedded','file:one','1',1),
(2,2,2,'tags','["Scope two"]','embedded','file:two','1',1);
INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(2,'tags','["Explicit"]','user','piclib:override','1',1);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filename, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := tagPhotoLabelsForTest(t, s, "1"); !slices.Equal(got, []string{"Café", "Straße"}) {
		t.Fatal(got)
	}
	if got := tagPhotoLabelsForTest(t, s, "2"); !slices.Equal(got, []string{"Explicit"}) {
		t.Fatal(got)
	}
	p, err := s.Photo(ctx, "2")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMetadata(ctx, "2", p.Revision, MetadataEdit{Clear: []string{"tags"}}); err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, "2"); !slices.Equal(got, []string{"Scope one"}) {
		t.Fatal(got)
	}
	values, err := s.MetadataValues(ctx, Subject{Photo: "2", Version: ptrID("2"), Representation: ptrID("2")}, "tags")
	if err != nil || len(values) != 1 || string(values[0].Value) != `["Scope two"]` || !values[0].Accepted {
		t.Fatal("source scope was lost", values, err)
	}
	var raw string
	if err := s.db.QueryRowContext(ctx, "SELECT value_json FROM metadata_values WHERE photo_id=1 AND field='tags'").Scan(&raw); err != nil || raw != `["Straße","STRASSE","Café","Café"]` {
		t.Fatal("collision destroyed original provenance", raw, err)
	}
}
func ptrID(id ID) *ID { return &id }

func TestTagsManyAssignmentsFilteredSelectionAndRestart(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	p, err := s.CreatePhoto(ctx, "many")
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{}
	for i := range 1107 {
		labels = append(labels, fmt.Sprintf("label-%04d", i))
	}
	editTagLabelsForTest(t, s, p.ID, labels)
	page, err := s.TagSelection(ctx, []ID{p.ID}, "", 100)
	if err != nil || len(page.Tags) != 100 || page.NextCursor == "" {
		t.Fatal("first chip page", page, err)
	}
	count := len(page.Tags)
	for page.NextCursor != "" {
		page, err = s.TagSelection(ctx, []ID{p.ID}, page.NextCursor, 100)
		if err != nil {
			t.Fatal(err)
		}
		count += len(page.Tags)
	}
	if count != 1107 {
		t.Fatalf("assignments truncated to %d", count)
	}
	extra, err := s.CreateTag(ctx, "not assigned")
	if err != nil {
		t.Fatal(err)
	}
	page, err = s.TagSelection(ctx, []ID{p.ID}, "", 100, []ID{extra.ID})
	if err != nil || len(page.Tags) != 1 || page.Tags[0].Assigned != 0 || page.Tags[0].Total != 1 || len(page.Photos) != 1 {
		t.Fatal("zero selected membership", page, err)
	}
	last := tagByLabelForTest(t, s, "label-1106")
	p, err = s.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.MutateTags(ctx, last.ID, last.Revision, "remove", []TagPhotoInput{{p.ID, p.Revision}})
	if err != nil || m.Outcomes[0].Status != "applied" {
		t.Fatal(m, err)
	}
	view, err := s.PhotoMetadata(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var effective []string
	if err := json.Unmarshal(view.Fields[2].Selection.Value.Value, &effective); err != nil || len(effective) != 1106 {
		t.Fatal("legacy effective truncation", len(effective), err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	m, err = s.RestoreTagHistory(ctx, last.ID, m.HistoryID, m.Tag.Revision)
	if err != nil {
		t.Fatal("durable restart recovery", err)
	}
	view, err = s.PhotoMetadata(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(view.Fields[2].Selection.Value.Value, &effective); err != nil || len(effective) != 1107 {
		t.Fatal("restart restore lost assignments", len(effective), err)
	}
}

func TestTagsAssignmentConflictHistoryAndConcurrentRevisionFences(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, err := s.CreatePhoto(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreatePhoto(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	editTagLabelsForTest(t, s, a.ID, []string{"unrelated"})
	tag, err := s.CreateTag(ctx, "bulk")
	if err != nil {
		t.Fatal(err)
	}
	a, err = s.Photo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.MutateTags(ctx, tag.ID, tag.Revision, "add", []TagPhotoInput{{a.ID, a.Revision}, {b.ID, b.Revision + 1}, {"999", 1}})
	if err != nil || m.Completed != 1 || m.Total != 3 || m.Outcomes[0].Status != "applied" || m.Outcomes[1].Status != "conflict" || m.Outcomes[2].Status != "not_found" {
		t.Fatal("explicit bounded outcomes", m, err)
	}
	if got := tagPhotoLabelsForTest(t, s, a.ID); !slices.Equal(got, []string{"bulk", "unrelated"}) {
		t.Fatal("unrelated assignments erased", got)
	}
	h, err := s.TagHistory(ctx, tag.ID, "", 100)
	if err != nil || len(h.History) != 2 || len(h.History[1].Outcomes) != 3 {
		t.Fatal("durable outcomes", h, err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			_, err := s.MutateTags(ctx, tag.ID, m.Tag.Revision, "remove", []TagPhotoInput{{a.ID, m.Outcomes[0].Revision}})
			results <- err
		})
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal(success, conflict)
	}
	tag, err = s.Tag(ctx, tag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreTagHistory(ctx, tag.ID, m.HistoryID, tag.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("stale recovery overwrote later assignment", err)
	}
}

func TestTagsRenameMergeDeleteRestoreAndImmediateQueries(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, err := s.CreatePhoto(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreatePhoto(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	editTagLabelsForTest(t, s, a.ID, []string{"Straße", "keep"})
	editTagLabelsForTest(t, s, b.ID, []string{"other", "keep"})
	tag := tagByLabelForTest(t, s, "strasse")
	rename, err := s.ManageTag(ctx, tag.ID, tag.Revision, "rename", "Renamed/flat", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, a.ID); !slices.Equal(got, []string{"Renamed/flat", "keep"}) {
		t.Fatal(got)
	}
	q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 100, Search: "RENAMED"}
	page, err := s.Browse(ctx, q)
	if err != nil || page.Total != 1 || page.Items[0].Photo != a.ID {
		t.Fatal("global tag search stale", page, err)
	}
	keep := tagByLabelForTest(t, s, "keep")
	other := tagByLabelForTest(t, s, "other")
	q.Search = ""
	q.TagAny = []ID{rename.Tag.ID, other.ID}
	q.TagAll = []ID{keep.ID}
	q.TagExclude = []ID{other.ID}
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 1 || page.Items[0].Photo != a.ID {
		t.Fatal("any/all/exclude", page, err)
	}
	groups, err := s.ViewGroups(ctx, q, "timeline", "month", "")
	if err != nil || len(groups.Groups) != 1 || groups.Groups[0].Count != 1 {
		t.Fatal("shared filtered grouping", groups, err)
	}
	if _, err := s.ManageTag(ctx, tag.ID, rename.Tag.Revision, "rename", "OTHER", "", 0); !errors.Is(err, ErrConflict) {
		t.Fatal("implicit collision merge", err)
	}
	preview, err := s.PreviewTagMerge(ctx, tag.ID, other.ID, rename.Tag.Revision, other.Revision)
	if err != nil || preview.Photos != 2 || preview.Shared != 0 {
		t.Fatal(preview, err)
	}
	merge, err := s.ManageTag(ctx, tag.ID, rename.Tag.Revision, "merge", "", other.ID, other.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, a.ID); !slices.Equal(got, []string{"keep", "other"}) {
		t.Fatal(got)
	}
	restore, err := s.RestoreTagHistory(ctx, tag.ID, merge.HistoryID, merge.Tag.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, a.ID); !slices.Equal(got, []string{"Renamed/flat", "keep"}) {
		t.Fatal("merge recovery", got)
	}
	deleteResult, err := s.ManageTag(ctx, tag.ID, restore.Tag.Revision, "delete", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, a.ID); !slices.Equal(got, []string{"keep"}) {
		t.Fatal("delete removed unrelated", got)
	}
	restore, err = s.RestoreTagHistory(ctx, tag.ID, deleteResult.HistoryID, deleteResult.Tag.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, a.ID); !slices.Equal(got, []string{"Renamed/flat", "keep"}) {
		t.Fatal("delete recovery", got)
	}
	if _, err := s.CreateTag(ctx, "STRASSE"); !errors.Is(err, ErrConflict) {
		t.Fatal("restored historical alias missing or silent reuse", err)
	}
	if _, err := s.RestoreTagHistory(ctx, tag.ID, rename.HistoryID, restore.Tag.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("stale rename history accepted", err)
	}
}

func TestTagsResetRestoresScopedKeywordsAndExplicitOverrideHistory(t *testing.T) {
	s, _ := testStore(t)
	p, v, r, _, _ := testGraph(t, s)
	ctx := context.Background()
	putTestMetadata(t, s, Metadata{Subject: Subject{Photo: p.ID, Version: &v.ID, Representation: &r.ID}, Field: "tags", Value: json.RawMessage(`["imported","preserved"]`), SourceKind: "embedded", SourceRef: "file:synthetic", SourceRevision: "1", Accepted: true})
	editTagLabelsForTest(t, s, p.ID, []string{"explicit", "many"})
	explicit := tagByLabelForTest(t, s, "explicit")
	p, err := s.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMetadata(ctx, p.ID, p.Revision, MetadataEdit{Clear: []string{"tags"}}); err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, p.ID); !slices.Equal(got, []string{"imported", "preserved"}) {
		t.Fatal(got)
	}
	h, err := s.TagHistory(ctx, explicit.ID, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	var reset ID
	for _, item := range h.History {
		if item.Action == "reset" {
			reset = item.ID
		}
	}
	explicit, err = s.Tag(ctx, explicit.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreTagHistory(ctx, explicit.ID, reset, explicit.Revision); err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, p.ID); !slices.Equal(got, []string{"explicit", "many"}) {
		t.Fatal("reset recovery lost explicit override", got)
	}
	values, err := s.MetadataValues(ctx, Subject{Photo: p.ID, Version: &v.ID, Representation: &r.ID}, "tags")
	if err != nil || len(values) != 1 || !values[0].Accepted || string(values[0].Value) != `["imported","preserved"]` {
		t.Fatal("source authority modified", values, err)
	}
}

func TestTagsGroupingDetachUndoPreservesExactAssignments(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, av, _, _, _ := testGraph(t, s)
	b, err := s.CreatePhoto(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	bv, err := s.AddVersion(ctx, b.ID, b.Revision, 1, "B")
	if err != nil {
		t.Fatal(err)
	}
	editTagLabelsForTest(t, s, a.ID, []string{"only-a", "shared"})
	editTagLabelsForTest(t, s, b.ID, []string{"only-b", "shared"})
	clock, err := s.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	group, err := s.GroupPhotos(ctx, GroupInput{Photos: []ID{a.ID, b.ID}, Retained: a.ID, Preferred: av.ID, MetadataPhoto: a.ID, Order: []ID{av.ID, bv.ID}, ExpectedCatalogRevision: clock, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, s, a.ID); !slices.Equal(got, []string{"only-a", "only-b", "shared"}) {
		t.Fatal("group lost assignments", got)
	}
	selection, err := s.TagSelection(ctx, []ID{a.ID, b.ID}, "", 100)
	if err != nil || len(selection.Photos) != 1 || selection.Photos[0].Photo != a.ID || len(selection.Conflicts) != 1 {
		t.Fatal("alias selection", selection, err)
	}
	clock, err = s.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	detach, err := s.DetachVersion(ctx, a.ID, bv.ID, clock)
	if err != nil {
		t.Fatal(err)
	}
	if detach.Photo != b.ID {
		t.Fatal("original alias identity not restored", detach)
	}
	if got := tagPhotoLabelsForTest(t, s, a.ID); !slices.Equal(got, []string{"only-a", "shared"}) {
		t.Fatal("retained detach assignments", got)
	}
	if got := tagPhotoLabelsForTest(t, s, b.ID); !slices.Equal(got, []string{"only-b", "shared"}) {
		t.Fatal("origin detach assignments", got)
	}
	if _, err := s.UndoGroup(ctx, detach.ID); err != nil {
		t.Fatal("detach undo", err)
	}
	if got := tagPhotoLabelsForTest(t, s, a.ID); !slices.Equal(got, []string{"only-a", "only-b", "shared"}) {
		t.Fatal("detach undo", got)
	}
	// A detach/undo cycle advances the clock; grouping undo remains deliberately
	// fenced. A fresh independent group proves exact original assignment undo.
	if _, err := s.UndoGroup(ctx, group.ID); !errors.Is(err, ErrConflict) {
		t.Fatal("stale group undo accepted", err)
	}
}

func TestTagsPortableStableIDsAliasesHistoryAndScopedRoundtrip(t *testing.T) {
	s, _ := testStore(t)
	p, v, r, _, _ := testGraph(t, s)
	ctx := context.Background()
	putTestMetadata(t, s, Metadata{Subject: Subject{Photo: p.ID, Version: &v.ID, Representation: &r.ID}, Field: "tags", Value: json.RawMessage(`["source-keyword"]`), SourceKind: "embedded", SourceRef: "file:private-source", SourceRevision: "1", Accepted: true})
	editTagLabelsForTest(t, s, p.ID, []string{"portable", "unrelated"})
	tag := tagByLabelForTest(t, s, "portable")
	rename, err := s.ManageTag(ctx, tag.ID, tag.Revision, "rename", "Portable renamed", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{}
	for i := range 1100 {
		labels = append(labels, fmt.Sprintf("export-%04d", i))
	}
	labels = append(labels, "Portable renamed", "unrelated")
	editTagLabelsForTest(t, s, p.ID, labels)
	current, err := s.Photo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	tag, err = s.Tag(ctx, tag.ID)
	if err != nil {
		t.Fatal(err)
	}
	remove, err := s.MutateTags(ctx, tag.ID, tag.Revision, "remove", []TagPhotoInput{{p.ID, current.Revision}})
	if err != nil {
		t.Fatal(err)
	}
	graph, err := s.ExportPortable(ctx, PortableExportOptions{Photos: []ID{p.ID}, PayloadScope: PortableAllVersions, IncludeTags: true, IncludeHistory: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Tags) != 1103 || len(graph.TagHistory) < 3 {
		t.Fatal("portable tag graph truncated", len(graph.Tags), len(graph.TagHistory))
	}
	target, _ := testStore(t)
	if err := target.ImportPortable(ctx, graph, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "unavailable")}); err != nil {
		t.Fatal(err)
	}
	imported, err := target.Tag(ctx, tag.ID)
	if err != nil || imported.Label != "Portable renamed" || imported.Revision != remove.Tag.Revision {
		t.Fatal("stable tag identity lost", imported, err)
	}
	oldAlias, err := target.Tags(ctx, "portable", "", 100, false)
	if err != nil || len(oldAlias.Tags) != 1 || oldAlias.Tags[0].ID != tag.ID {
		t.Fatal("portable alias lost", oldAlias, err)
	}
	if _, err := target.RestoreTagHistory(ctx, tag.ID, remove.HistoryID, imported.Revision); err != nil {
		t.Fatal("portable recovery history unusable", err)
	}
	view, err := target.PhotoMetadata(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var restored []string
	if err := json.Unmarshal(view.Fields[2].Selection.Value.Value, &restored); err != nil || len(restored) != 1102 {
		t.Fatal("portable assignments lost", len(restored), err)
	}
	values, err := target.MetadataValues(ctx, Subject{Photo: p.ID, Version: &v.ID, Representation: &r.ID}, "tags")
	if err != nil || len(values) != 1 || string(values[0].Value) != `["source-keyword"]` || !strings.HasPrefix(values[0].SourceRef, "portable:provenance:") {
		t.Fatal("portable scope/provenance lost", values, err)
	}
	if _, err := target.RestoreTagHistory(ctx, tag.ID, rename.HistoryID, imported.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("portable stale rename fence lost", err)
	}
}
