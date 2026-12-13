package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/geometry"
)

func TestPeopleSearchPaginationAndValidation(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	id := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for i := 1; i <= 206; i++ {
			name := "Other"
			if i > 101 {
				name = "Needle"
			}
			if i == 205 {
				name = `Needle %_\`
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO people(id,name,deleted) VALUES(?,?,?)", id(i), name, i == 206); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	first, more, err := s.People(ctx, "")
	if err != nil || len(first) != 100 || !more || first[99].ID != id(100) {
		t.Fatal("unfiltered first page", len(first), more, err)
	}
	found, more, err := s.People(ctx, "", "  nEeDlE  ")
	if err != nil || len(found) != 100 || !more || found[0].ID != id(102) || found[99].ID != id(201) {
		t.Fatal("full collection search", len(found), more, err)
	}
	last, more, err := s.People(ctx, id(201), "needle")
	if err != nil || len(last) != 4 || more || last[3].ID != id(205) {
		t.Fatal("filtered continuation/deleted exclusion", last, more, err)
	}
	for _, query := range []string{"%_", `\`, `Needle %_\`} {
		found, more, err := s.People(ctx, "", query)
		if err != nil || len(found) != 1 || more || found[0].ID != id(205) {
			t.Fatal("literal substring", query, found, more, err)
		}
	}
	for _, query := range []string{"", "   "} {
		found, more, err := s.People(ctx, "", query)
		if err != nil || len(found) != len(first) || !more || found[0].ID != first[0].ID {
			t.Fatal("empty search changed listing", query, more, err)
		}
	}
	found, more, err = s.People(ctx, "", "absent")
	if err != nil || found == nil || len(found) != 0 || more {
		t.Fatal("no matches", found, more, err)
	}
	for _, test := range []struct {
		name, after string
		queries     []string
	}{
		{name: "invalid cursor", after: "not-an-id"},
		{name: "noncanonical cursor", after: strings.ReplaceAll(id(1), "-", "")},
		{name: "long query", queries: []string{strings.Repeat("x", 257)}},
		{name: "invalid UTF8", queries: []string{string([]byte{0xff})}},
		{name: "nul", queries: []string{"a\x00b"}},
		{name: "control", queries: []string{"a\nb"}},
		{name: "multiple queries", queries: []string{"one", "two"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := s.People(ctx, test.after, test.queries...); !errors.Is(err, ErrInvariant) {
				t.Fatal("accepted invalid search", err)
			}
		})
	}
	if _, _, err := s.People(ctx, "", strings.Repeat("é", 128)); err != nil {
		t.Fatal("valid 256-byte query rejected", err)
	}
}

func TestPeopleSearchPreservesPrivacyAndCounts(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	f := newPairingFixture(t, s, "people-search-privacy")
	secret := f.observe(t, "secret.jpg", pairingExtraction("jpeg"), nil)
	public := f.observe(t, "public.jpg", pairingExtraction("jpeg"), nil)
	hidden := createTestPerson(t, s, "Search Hidden")
	shared := createTestPerson(t, s, "Search Shared")
	unassigned := createTestPerson(t, s, "Search Unassigned")
	for _, link := range []struct {
		person Person
		file   ObservedFile
	}{{hidden, secret}, {shared, secret}, {shared, public}} {
		if _, err := s.SaveFace(ctx, FaceInput{Face: Face{Representation: link.file.RepresentationID, File: link.file.ID, SourceRevision: strings.Repeat("a", 64), Person: link.person.ID, State: "confirmed", Region: geometry.Rect{X: .1, Y: .1, W: .2, H: .2}, Basis: "upright_full", Provenance: `{}`}}, "save"); err != nil {
			t.Fatal(err)
		}
	}
	photo, err := s.Photo(ctx, secret.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{photo.ID, photo.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	read := privacyContext(testPrincipal(t, s, "peoplesearchviewer", "viewer"), ReadLibrary)
	people, more, err := s.People(read, "", "search")
	if err != nil || len(people) != 2 || more {
		t.Fatal("private-only identity leaked", people, more, err)
	}
	for _, p := range people {
		if (p.ID == shared.ID && p.Count != 1) || (p.ID == unassigned.ID && p.Count != 0) || p.ID == hidden.ID {
			t.Fatal("private count or identity leaked", p)
		}
	}
	people, more, err = s.People(read, "", "hidden")
	if err != nil || len(people) != 0 || more {
		t.Fatal("exact private-name probe leaked", people, more, err)
	}
	people, more, err = s.People(ctx, "", "search")
	if err != nil || len(people) != 3 || more {
		t.Fatal("owner search lost private identities", people, more, err)
	}
	for _, p := range people {
		if p.ID == shared.ID && p.Count != 2 {
			t.Fatal("owner shared count", p)
		}
	}
}

func createTestPerson(t *testing.T, s *Store, name string) Person {
	t.Helper()
	if _, err := s.SavePerson(context.Background(), "", name, "create", 0); err != nil {
		t.Fatal(err)
	}
	people, _, err := s.People(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range people {
		if p.Name == name {
			return p
		}
	}
	t.Fatal("missing person")
	return Person{}
}
func currentTestPerson(t *testing.T, s *Store, id string) Person {
	t.Helper()
	people, _, err := s.People(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range people {
		if p.ID == id {
			return p
		}
	}
	t.Fatal("missing person", id)
	return Person{}
}
func TestManualPeopleRegionsMergeSplitUndoAndDeletion(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	photo, _, representation, _, file := testGraph(t, s)
	a := createTestPerson(t, s, "Ada")
	b := createTestPerson(t, s, "Grace")
	input := FaceInput{Face: Face{Representation: representation.ID, File: file.ID, SourceRevision: strings.Repeat("a", 64), Person: a.ID, State: "confirmed", Region: geometry.Rect{X: .1, Y: .2, W: .2, H: .3}, Basis: "upright_full", Provenance: `{"orientation":6,"cropMappingKnown":true}`}}
	history, err := s.SaveFace(ctx, input, "save")
	if err != nil {
		t.Fatal(err)
	}
	q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 20, Person: a.ID}
	page, err := s.Browse(ctx, q)
	if err != nil || page.Total != 1 {
		t.Fatal("people/grid link", page, err)
	}
	if err := s.UndoPeople(ctx, history); err != nil {
		t.Fatal(err)
	}
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 0 {
		t.Fatal("region undo did not unassign", page, err)
	}
	if _, err := s.SaveFace(ctx, input, "save"); err != nil {
		t.Fatal(err)
	}
	faces, err := s.Faces(ctx, photo.ID)
	if err != nil || len(faces) != 1 {
		t.Fatal(faces, err)
	}
	a = currentTestPerson(t, s, a.ID)
	b = currentTestPerson(t, s, b.ID)
	merge, err := s.MergeSplitPeople(ctx, "merge", a.ID, b.ID, "", a.Revision, b.Revision, nil)
	if err != nil {
		t.Fatal(err)
	}
	faces, err = s.Faces(ctx, photo.ID)
	if err != nil || faces[0].Person != b.ID {
		t.Fatal(faces, err)
	}
	if err := s.UndoPeople(ctx, merge); err != nil {
		t.Fatal(err)
	}
	faces, err = s.Faces(ctx, photo.ID)
	if err != nil || faces[0].Person != a.ID {
		t.Fatal("merge undo", faces, err)
	}
	a = currentTestPerson(t, s, a.ID)
	split, err := s.MergeSplitPeople(ctx, "split", a.ID, "", "New Ada", a.Revision, 0, []string{faces[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := s.Faces(ctx, photo.ID)
	if err != nil || moved[0].Person == a.ID {
		t.Fatal("split", moved, err)
	}
	if err := s.UndoPeople(ctx, split); err != nil {
		t.Fatal(err)
	}
	a = currentTestPerson(t, s, a.ID)
	deletion, err := s.SavePerson(ctx, a.ID, "", "delete", a.Revision)
	if err != nil {
		t.Fatal(err)
	}
	faces, err = s.Faces(ctx, photo.ID)
	if err != nil || faces[0].State != "unknown" || faces[0].Person != "" {
		t.Fatal("identity deletion", faces, err)
	}
	p, err := s.Photo(ctx, photo.ID)
	if err != nil || p.Deleted {
		t.Fatal("identity deletion removed a photo", p, err)
	}
	if err := s.UndoPeople(ctx, deletion); err != nil {
		t.Fatal(err)
	}
	faces, err = s.Faces(ctx, photo.ID)
	if err != nil || faces[0].Person != a.ID {
		t.Fatal("delete undo", faces, err)
	}
	a = currentTestPerson(t, s, a.ID)
	history, err = s.SavePerson(ctx, a.ID, "Ada renamed", "rename", a.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePhoto(ctx, "later unrelated change"); err != nil {
		t.Fatal(err)
	}
	if err := s.UndoPeople(ctx, history); !errors.Is(err, ErrConflict) {
		t.Fatal("undo overwrote later catalog change", err)
	}
}
func TestPeopleStateValidationRevisionsAndRepresentationScope(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	photo, _, rep, _, file := testGraph(t, s)
	person := createTestPerson(t, s, "Manual")
	in := FaceInput{Face: Face{Representation: rep.ID, File: file.ID, SourceRevision: strings.Repeat("a", 64), State: "unknown", Region: geometry.Rect{X: .1, Y: .2, W: .2, H: .3}, Basis: "representation_preview", Provenance: `{"orientationKnown":false,"cropMappingKnown":false}`}}
	for _, state := range []string{"unknown", "ignored", "not_face"} {
		in.State = state
		if _, err := s.SaveFace(ctx, in, "save"); err != nil {
			t.Fatal(err)
		}

		q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 20, FaceState: state}
		page, err := s.Browse(ctx, q)
		if err != nil || page.Total != 1 {
			t.Fatal(state, page, err)
		}
	}
	in.State = "confirmed"
	if _, err := s.SaveFace(ctx, in, "save"); !errors.Is(err, ErrInvariant) {
		t.Fatal("confirmed without identity", err)
	}
	in.Person = person.ID
	if _, err := s.SaveFace(ctx, in, "save"); err != nil {
		t.Fatal(err)
	}
	faces, err := s.Faces(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	in.Face = faces[0]
	in.Expected = in.Revision - 1
	if _, err := s.SaveFace(ctx, in, "save"); !errors.Is(err, ErrConflict) {
		t.Fatal("stale face edit", err)
	}
	in.Expected = in.Revision
	in.ExpectedClock = currentClock(t, s) - 1
	if _, err := s.SaveFace(ctx, in, "save"); !errors.Is(err, ErrConflict) {
		t.Fatal("changed source/catalog edit", err)
	}
	in.ExpectedClock = 0
	in.Region.W = 2
	if _, err := s.SaveFace(ctx, in, "save"); !errors.Is(err, ErrInvariant) {
		t.Fatal("out-of-bounds region", err)
	}
}
