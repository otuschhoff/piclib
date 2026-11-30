package catalog

import (
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func TestCatalogChangeHistoryRestartAndReplay(t *testing.T) {
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "library")
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	editor := testPrincipal(t, s, "alice", "editor")
	other := testPrincipal(t, s, "bob", "editor")
	a, b := principalContext(editor), principalContext(other)
	create := func(title string) Photo {
		t.Helper()
		p, err := s.CreatePhoto(a, title)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	first, second, third := create("First"), create("Second"), create("Third")
	album, err := s.SaveAlbum(a, Album{Kind: "manual", Name: "Family"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(a, album.ID, album.Revision, []ID{first.ID, second.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(a, album.ID, album.Revision+3, []ID{first.ID}, "remove"); err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(b, album.ID, album.Revision+5, []ID{third.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	tag, err := s.CreateTag(a, "Vacation")
	if err != nil {
		t.Fatal(err)
	}
	input := []TagPhotoInput{{Photo: first.ID, ExpectedRevision: first.Revision}, {Photo: second.ID, ExpectedRevision: second.Revision}}
	added, err := s.MutateTags(a, tag.ID, tag.Revision, "add", input)
	if err != nil || len(added.Outcomes) != len(input) {
		t.Fatalf("add tags: %+v %v", added, err)
	}
	for i := range input {
		input[i].ExpectedRevision = added.Outcomes[i].Revision
	}
	removed, err := s.MutateTags(a, tag.ID, added.Tag.Revision, "remove", input)
	if err != nil || len(removed.Outcomes) != len(input) {
		t.Fatalf("remove tags: %+v %v", removed, err)
	}
	if err := s.UpdatePhoto(b, second.ID, removed.Outcomes[1].Revision, "Edited by Bob"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePhoto(a, third.ID, third.Revision, "Renamed"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	a = principalContext(editor)
	mustList := func(kind string, photo, target ID) CatalogChange {
		t.Helper()
		list, err := s.ListCatalogChanges(a, 0, kind, photo, target)
		if err != nil || len(list.Changes) == 0 {
			t.Fatalf("list %s: %+v %v", kind, list, err)
		}
		return list.Changes[0]
	}
	replay := func(row CatalogChange, direction string, changed, skipped int) {
		t.Helper()
		id, e1 := strconv.ParseInt(row.ID, 10, 64)
		version, e2 := strconv.ParseInt(row.Version, 10, 64)
		if row.Direction != direction || e1 != nil || e2 != nil {
			t.Fatalf("invalid replay state: %+v", row)
		}
		if _, err := s.ReplayCatalogChange(b, id, version, direction); !errors.Is(err, ErrNotFound) {
			t.Fatalf("actor isolation: %v", err)
		}
		if out, err := s.ReplayCatalogChange(a, id, version, direction); err != nil || out != (CatalogReplay{Changed: changed, Skipped: skipped}) {
			t.Fatalf("replay %s: %+v %v", direction, out, err)
		}
		if _, err := s.ReplayCatalogChange(a, id, version, direction); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale replay: %v", err)
		}
	}
	replay(mustList("label", first.ID, tag.ID), "undo", 1, 1)
	if got := tagPhotoLabelsForTest(t, s, first.ID); !slices.Equal(got, []string{"Vacation"}) {
		t.Fatal(got)
	}
	if got := tagPhotoLabelsForTest(t, s, second.ID); len(got) != 0 {
		t.Fatal(got)
	}
	replay(mustList("label", first.ID, tag.ID), "redo", 1, 0)
	if got := tagPhotoLabelsForTest(t, s, first.ID); len(got) != 0 {
		t.Fatal(got)
	}
	replay(mustList("album", first.ID, album.ID), "undo", 1, 0)
	if got, err := s.AlbumMembers(a, album.ID); err != nil || !slices.Equal(got, []ID{first.ID, second.ID, third.ID}) {
		t.Fatalf("restored album position: %v %v", got, err)
	}
	replay(mustList("album", first.ID, album.ID), "redo", 1, 0)
	if got, err := s.AlbumMembers(a, album.ID); err != nil || !slices.Equal(got, []ID{second.ID, third.ID}) {
		t.Fatalf("redone album removal: %v %v", got, err)
	}
	for _, step := range []struct{ direction, title string }{{"undo", "Third"}, {"redo", "Renamed"}} {
		replay(mustList("title", third.ID, ""), step.direction, 1, 0)
		if got, err := s.Photo(a, third.ID); err != nil || got.Description != step.title {
			t.Fatalf("description: %+v %v", got, err)
		}
	}
}
