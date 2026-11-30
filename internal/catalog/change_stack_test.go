package catalog

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func TestCatalogChangeStackMigrationPreservesLegacyReplay(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "library")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "catalog.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := migrate(ctx, db, migrationNames[:33]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO photos(id,description,revision) VALUES(37,'Legacy edit',2)`); err != nil {
		t.Fatal(err)
	}
	photo, err := EncodeID(37)
	if err != nil {
		t.Fatal(err)
	}
	ownerID, err := EncodeID(1)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	legacy, err := insertCatalogChange(ctx, tx, ownerID, "title", "", "Edited photo description", "edit", nil, nil, changePayload{
		Items: []changeItem{{Photo: photo, Before: changeState{Text: "Original"}, After: changeState{Text: "Legacy edit"}, Revision: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	owner, err := s.Principal(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	editor := principalContext(owner)
	if got := mustChangeStack(t, s, editor); got.Undo != "" || got.Redo != "" {
		t.Fatalf("legacy history unexpectedly seeded stack: %+v", got)
	}
	if got, err := s.ReplayCatalogChange(editor, legacy, legacy, "undo"); err != nil || got != (CatalogReplay{Changed: 1}) {
		t.Fatalf("migrated legacy replay: %+v %v", got, err)
	}
	if got := stackPhoto(t, s, editor, photo).Description; got != "Original" {
		t.Fatalf("migrated legacy replay produced title %q", got)
	}
}

func TestCatalogChangeStackRestartAndLineage(t *testing.T) {
	t.Parallel()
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
	editor := principalContext(testPrincipal(t, s, "alice", "editor"))
	other := principalContext(testPrincipal(t, s, "bob", "editor"))
	p := makeStackPhoto(t, s, editor)
	if err := s.UpdatePhoto(editor, p.ID, p.Revision, "First title"); err != nil {
		t.Fatal(err)
	}
	tag, err := s.CreateTag(editor, "Travel")
	if err != nil {
		t.Fatal(err)
	}
	applyStackLabel(t, s, editor, tag, p.ID)
	p = stackPhoto(t, s, editor, p.ID)
	if err := s.UpdatePhoto(editor, p.ID, p.Revision, "Second title"); err != nil {
		t.Fatal(err)
	}
	album, err := s.SaveAlbum(editor, Album{Kind: "manual", Name: "Family"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(editor, album.ID, album.Revision, []ID{p.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(editor, album.ID, album.Revision+2, []ID{p.ID}, "remove"); err != nil {
		t.Fatal(err)
	}
	version := mustChangeStack(t, s, editor).Version
	if got := mustChangeStack(t, s, other); got.Undo != "" || got.Redo != "" {
		t.Fatalf("other actor sees stack: %+v", got)
	}
	if _, err := s.StepChangeStack(other, version, "undo"); !errors.Is(err, ErrConflict) {
		t.Fatalf("other actor used stack token: %v", err)
	}
	for range 3 {
		stepCatalogStack(t, s, editor, "undo", 1)
	}
	if got := stackPhoto(t, s, editor, p.ID); got.Description != "First title" || got.Revision <= p.Revision {
		t.Fatalf("first undo reached wrong photo state: %+v", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	stepCatalogStack(t, s, editor, "undo", 1)
	if got := tagPhotoLabelsForTest(t, s, p.ID); len(got) != 0 {
		t.Fatalf("undo did not remove label: %v", got)
	}
	stepCatalogStack(t, s, editor, "undo", 1)
	if got := stackPhoto(t, s, editor, p.ID).Description; got != "Original" {
		t.Fatalf("undo produced title %q", got)
	}
	if got := mustChangeStack(t, s, editor); got.Undo != "" || got.Redo == "" {
		t.Fatalf("wrong stack after undo: %+v", got)
	}
	for range 4 {
		stepCatalogStack(t, s, editor, "redo", 1)
	}
	if got, err := s.AlbumMembers(editor, album.ID); err != nil || !slices.Equal(got, []ID{p.ID}) {
		t.Fatalf("redo did not restore membership: %v %v", got, err)
	}
	stepCatalogStack(t, s, editor, "redo", 1)
	if got, err := s.AlbumMembers(editor, album.ID); err != nil || len(got) != 0 {
		t.Fatalf("redo did not remove membership: %v %v", got, err)
	}
	if got := tagPhotoLabelsForTest(t, s, p.ID); !slices.Equal(got, []string{"Travel"}) {
		t.Fatalf("redo did not restore label: %v", got)
	}
	if got := stackPhoto(t, s, editor, p.ID).Description; got != "Second title" {
		t.Fatalf("redo produced title %q", got)
	}
	if got := mustChangeStack(t, s, editor); got.Redo != "" {
		t.Fatalf("redo not exhausted: %+v", got)
	}
}

func TestCatalogChangeStackGroupIsAtomic(t *testing.T) {
	t.Parallel()
	for _, conflict := range []bool{false, true} {
		name := "overlapping chunks"
		if conflict {
			name = "conflict in older chunk"
		}
		t.Run(name, func(t *testing.T) {
			s, editor := newCatalogStackFixture(t)
			first, second := makeStackPhoto(t, s, editor), makeStackPhoto(t, s, editor)
			a, err := s.CreateTag(editor, "First")
			if err != nil {
				t.Fatal(err)
			}
			b, err := s.CreateTag(editor, "Second")
			if err != nil {
				t.Fatal(err)
			}
			batch := WithChangeGroup(editor, "batch-1")
			applyStackLabel(t, s, batch, a, first.ID)
			beforeAppend := mustChangeStack(t, s, editor)
			later := first.ID
			if conflict {
				later = second.ID
			}
			applyStackLabel(t, s, batch, b, later)
			stack := mustChangeStack(t, s, editor)
			if stack.Undo != "Edited labels" || stack.Version == beforeAppend.Version {
				t.Fatalf("group append did not update head: %+v => %+v", beforeAppend, stack)
			}
			if _, err := s.StepChangeStack(editor, beforeAppend.Version, "undo"); !errors.Is(err, ErrConflict) {
				t.Fatalf("stale grouped step: %v", err)
			}
			if conflict {
				other := principalContext(testPrincipal(t, s, "bob", "editor"))
				p := stackPhoto(t, s, other, first.ID)
				if err := s.UpdatePhoto(other, p.ID, p.Revision, "Concurrent title"); err != nil {
					t.Fatal(err)
				}
				history, err := s.ListCatalogChanges(editor, 0, "label", second.ID, b.ID)
				if err != nil || len(history.Changes) != 1 {
					t.Fatalf("history before conflict: %+v %v", history, err)
				}
				if got, err := s.StepChangeStack(editor, stack.Version, "undo"); !errors.Is(err, ErrConflict) || got != (CatalogReplay{}) {
					t.Fatalf("conflicting group: %+v %v", got, err)
				}
				if got := tagPhotoLabelsForTest(t, s, second.ID); !slices.Equal(got, []string{"Second"}) {
					t.Fatalf("newest chunk was not rolled back: %v", got)
				}
				newHistory, err := s.ListCatalogChanges(editor, 0, "label", second.ID, b.ID)
				if err != nil || !slices.Equal(newHistory.Changes, history.Changes) {
					t.Fatalf("conflicting step changed journal: %+v %v", newHistory, err)
				}
				if got := mustChangeStack(t, s, editor); got != stack {
					t.Fatalf("conflicting step advanced stack: %+v => %+v", stack, got)
				}
				return
			}
			stepCatalogStack(t, s, editor, "undo", 2)
			if got := tagPhotoLabelsForTest(t, s, first.ID); len(got) != 0 {
				t.Fatalf("group undo left labels: %v", got)
			}
			stepCatalogStack(t, s, editor, "redo", 2)
			if got := tagPhotoLabelsForTest(t, s, first.ID); !slices.Equal(got, []string{"First", "Second"}) {
				t.Fatalf("group redo produced labels: %v", got)
			}
		})
	}
}

func TestCatalogChangeStackBranchAndTargetedReplay(t *testing.T) {
	t.Parallel()
	s, editor := newCatalogStackFixture(t)
	p, q := makeStackPhoto(t, s, editor), makeStackPhoto(t, s, editor)
	if err := s.UpdatePhoto(editor, p.ID, p.Revision, "First edit"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePhoto(editor, q.ID, q.Revision, "Second edit"); err != nil {
		t.Fatal(err)
	}
	stepCatalogStack(t, s, editor, "undo", 1)
	stack := mustChangeStack(t, s, editor)
	q = stackPhoto(t, s, editor, q.ID)
	if err := s.UpdatePhoto(editor, q.ID, q.Revision, "New branch"); err != nil {
		t.Fatal(err)
	}
	if got := mustChangeStack(t, s, editor); got.Redo != "" || got.Version == stack.Version {
		t.Fatalf("new edit did not clear redo: %+v", got)
	}
	list, err := s.ListCatalogChanges(editor, 0, "title", p.ID, "")
	if err != nil || len(list.Changes) != 1 {
		t.Fatalf("history: %+v %v", list, err)
	}
	id, err := strconv.ParseInt(list.Changes[0].ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReplayCatalogChange(editor, id, id, "undo"); err != nil || got != (CatalogReplay{Changed: 1}) {
		t.Fatalf("targeted replay did not work: %+v %v", got, err)
	}
	stepCatalogStack(t, s, editor, "undo", 1)
	if got := mustChangeStack(t, s, editor); got.Undo != "" || got.Redo == "" {
		t.Fatalf("replayed unit stayed on stack or unrelated unit was invalidated: %+v", got)
	}
}

func TestCatalogChangeStackPrivateGroupDoesNotSkipHead(t *testing.T) {
	t.Parallel()
	s, editor := newCatalogStackFixture(t)
	first, second := makeStackPhoto(t, s, editor), makeStackPhoto(t, s, editor)
	if err := s.UpdatePhoto(editor, first.ID, first.Revision, "Older visible edit"); err != nil {
		t.Fatal(err)
	}
	tag, err := s.CreateTag(editor, "Travel")
	if err != nil {
		t.Fatal(err)
	}
	batch := WithChangeGroup(editor, "batch-1")
	applyStackLabel(t, s, batch, tag, first.ID)
	applyStackLabel(t, s, batch, currentStackTag(t, s, editor, tag.ID), second.ID)
	version := mustChangeStack(t, s, editor).Version
	second = stackPhoto(t, s, editor, second.ID)
	if _, _, err := s.SetPhotoPrivacy(t.Context(), []PhotoPrivacyRevision{{ID: second.ID, Revision: second.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	if got := mustChangeStack(t, s, editor); got.Undo != "" {
		t.Fatalf("private group leaked or skipped to an older edit: %+v", got)
	}
	if _, err := s.StepChangeStack(editor, version, "undo"); !errors.Is(err, ErrConflict) {
		t.Fatalf("private group replay: %v", err)
	}
	if got := tagPhotoLabelsForTest(t, s, first.ID); !slices.Equal(got, []string{"Travel"}) {
		t.Fatalf("visible part of hidden group was replayed: %v", got)
	}
}

func TestCatalogChangeStackLabelIdentityChangeBlocksRedo(t *testing.T) {
	t.Parallel()
	s, editor := newCatalogStackFixture(t)
	p := makeStackPhoto(t, s, editor)
	tag, err := s.CreateTag(editor, "Travel")
	if err != nil {
		t.Fatal(err)
	}
	applyStackLabel(t, s, editor, tag, p.ID)
	stepCatalogStack(t, s, editor, "undo", 1)
	for _, name := range []string{"Trips", "Travel"} {
		tag = currentStackTag(t, s, editor, tag.ID)
		if _, err := s.ManageTag(editor, tag.ID, tag.Revision, "rename", name, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	stack := mustChangeStack(t, s, editor)
	if _, err := s.StepChangeStack(editor, stack.Version, "redo"); !errors.Is(err, ErrConflict) {
		t.Fatalf("redo after label identity changed and returned: %v", err)
	}
	if got := tagPhotoLabelsForTest(t, s, p.ID); len(got) != 0 {
		t.Fatalf("conflicting redo applied label: %v", got)
	}
}

func newCatalogStackFixture(t *testing.T) (*Store, context.Context) {
	t.Helper()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "library"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, principalContext(testPrincipal(t, s, "alice", "editor"))
}

func makeStackPhoto(t *testing.T, s *Store, ctx context.Context) Photo {
	t.Helper()
	p, err := s.CreatePhoto(ctx, "Original")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func stackPhoto(t *testing.T, s *Store, ctx context.Context, id ID) Photo {
	t.Helper()
	p, err := s.Photo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func applyStackLabel(t *testing.T, s *Store, ctx context.Context, tag Tag, id ID) {
	t.Helper()
	photo := stackPhoto(t, s, ctx, id)
	got, err := s.MutateTags(ctx, tag.ID, tag.Revision, "add", []TagPhotoInput{{Photo: id, ExpectedRevision: photo.Revision}})
	if err != nil || len(got.Outcomes) != 1 || got.Outcomes[0].Status != "applied" {
		t.Fatalf("apply label %s: %+v %v", tag.ID, got, err)
	}
}

func currentStackTag(t *testing.T, s *Store, ctx context.Context, id ID) Tag {
	t.Helper()
	tag, err := s.Tag(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return tag
}

func mustChangeStack(t *testing.T, s *Store, ctx context.Context) CatalogStack {
	t.Helper()
	stack, err := s.ChangeStack(ctx)
	if err != nil || stack.Version == "" {
		t.Fatalf("read catalog stack: %+v %v", stack, err)
	}
	return stack
}

func stepCatalogStack(t *testing.T, s *Store, ctx context.Context, direction string, count int) {
	t.Helper()
	stack := mustChangeStack(t, s, ctx)
	got, err := s.StepChangeStack(ctx, stack.Version, direction)
	if err != nil || got != (CatalogReplay{Changed: count}) {
		t.Fatalf("%s stack %+v: %+v %v", direction, stack, got, err)
	}
}
