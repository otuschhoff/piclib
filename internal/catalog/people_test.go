package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"

	"piclib/internal/geometry"
)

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
