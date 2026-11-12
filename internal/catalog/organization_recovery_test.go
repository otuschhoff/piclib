package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestPhase11MigrationBackfillsSearchOrderAndVersionCounter(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "catalog.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate(ctx, db, migrationNames[:7]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO photos(id,description) VALUES(37,'Legacy expedition');
INSERT INTO photo_versions(id,photo_id,number,title) VALUES(57,37,7,'Legacy corrected');
UPDATE photos SET preferred_version_id=57 WHERE id=37`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id, _ := EncodeID(37)
	view, err := s.Versions(ctx, id)
	if err != nil || len(view.Editions) != 1 || view.Editions[0].Number != 7 || view.Editions[0].Position != 7 {
		t.Fatalf("migration changed existing edition: %+v %v", view, err)
	}
	for _, query := range []string{"expedition", "corrected", "v7"} {
		page, err := s.Browse(ctx, BrowseQuery{Search: query, Sort: "added", Direction: "asc", Limit: 10})
		if err != nil || page.Total != 1 {
			t.Fatalf("migration search %q: %+v %v", query, page, err)
		}
	}
	var indexed int
	if err := s.db.QueryRow("SELECT (SELECT count(*) FROM photo_search WHERE rowid=37)+(SELECT count(*) FROM version_search WHERE rowid=57)").Scan(&indexed); err != nil || indexed != 2 {
		t.Fatal("FTS did not retain direct rowid lookup", indexed, err)
	}
	if _, err := s.AddVersion(ctx, id, view.Photo.Revision, 7, "Reuse"); !errors.Is(err, ErrInvariant) {
		t.Fatal("migration lost version high-water", err)
	}
	if _, err := s.AddVersion(ctx, id, view.Photo.Revision, 8, "Next"); err != nil {
		t.Fatal(err)
	}
}

func TestGroupingAliasChainRestorativeDetachAndUndo(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	a, av, _, _, _ := testGraph(t, s)
	b, bv, _, _, _ := testGraph(t, s)
	c, cv, _, _, _ := testGraph(t, s)
	group := func(ids []ID, retained, preferred ID) {
		t.Helper()
		if _, err := s.GroupPhotos(ctx, GroupInput{Photos: ids, Retained: retained, MetadataPhoto: retained, Preferred: preferred, Confirm: true, ExpectedCatalogRevision: currentClock(t, s)}); err != nil {
			t.Fatal(err)
		}
	}
	group([]ID{a.ID, b.ID}, a.ID, av.ID)
	group([]ID{c.ID, a.ID}, c.ID, cv.ID)
	for _, id := range []ID{a.ID, b.ID} {
		if got, err := s.ResolvePhotoID(ctx, id); err != nil || got != c.ID {
			t.Fatalf("alias not flattened: %s %s %v", id, got, err)
		}
	}
	detached, err := s.DetachVersion(ctx, c.ID, bv.ID, currentClock(t, s))
	if err != nil || detached.Photo != b.ID {
		t.Fatalf("original identity not recovered: %+v %v", detached, err)
	}
	if _, err := s.UndoGroup(ctx, detached.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []ID{a.ID, b.ID} {
		if got, err := s.ResolvePhotoID(ctx, id); err != nil || got != c.ID {
			t.Fatalf("undo did not restore aliases: %s %s %v", id, got, err)
		}
	}
	view, err := s.Versions(ctx, c.ID)
	if err != nil || len(view.Editions) != 3 {
		t.Fatal("undo lost editions", view, err)
	}
}

func TestSmartSearchMatchesGlobalAndPreservesVersionProvenance(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	a, av, _, _, _ := testGraph(t, s)
	b, bv, _, _, _ := testGraph(t, s)
	subject := Subject{Photo: b.ID, Version: &bv.ID}
	putTestMetadata(t, s, Metadata{Subject: subject, Field: "caption", Value: json.RawMessage(`"Current edition"`), SourceKind: "embedded", SourceRef: "stable:file", SourceRevision: "1", Accepted: true})
	if _, err := s.GroupPhotos(ctx, GroupInput{Photos: []ID{a.ID, b.ID}, Retained: a.ID, MetadataPhoto: a.ID, Preferred: av.ID, Confirm: true, ExpectedCatalogRevision: currentClock(t, s)}); err != nil {
		t.Fatal(err)
	}
	subject.Photo = a.ID
	history, err := s.MetadataValues(ctx, subject, "caption")
	if err != nil || len(history) != 1 || history[0].SourceRef != "stable:file" || !history[0].Accepted {
		t.Fatalf("group rewrote version-scoped provenance: %+v %v", history, err)
	}
	putTestMetadata(t, s, Metadata{Subject: subject, Field: "caption", Value: json.RawMessage(`"Updated edition"`), SourceKind: "embedded", SourceRef: "stable:file", SourceRevision: "2", Accepted: true})
	selected, err := s.EffectiveMetadata(ctx, subject, "caption")
	if err != nil || selected.Value == nil || string(selected.Value.Value) != `"Updated edition"` || len(selected.Conflicts) != 0 {
		t.Fatalf("grouped edition refresh retained a stale competing source: %+v %v", selected, err)
	}
	if err := s.EditVersion(ctx, a.ID, bv.ID, livePhoto(t, s, a.ID).Revision, "Smart expedition", false, nil); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"Smart expedition", string(a.ID), "v2", "no match", `" OR *`} {
		album, err := s.SaveAlbum(ctx, Album{Kind: "smart", Name: query, Rule: SmartRule{Search: query}}, 0)
		if err != nil {
			t.Fatal(err)
		}
		global, err := s.Browse(ctx, BrowseQuery{Search: query, Sort: "added", Direction: "asc", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		saved, err := s.Browse(ctx, BrowseQuery{Album: album.ID, Sort: "added", Direction: "asc", Limit: 10})
		if err != nil || saved.Total != global.Total {
			t.Fatalf("saved search differs for %q: %+v / %+v %v", query, global, saved, err)
		}
		if _, err := s.Browse(ctx, BrowseQuery{Album: album.ID, Sort: "album", Direction: "asc", Limit: 10}); !errors.Is(err, ErrInvariant) {
			t.Fatal("smart custom order accepted", err)
		}
	}
}

func TestOrganizationRestartAndConditionalUndo(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	a, av, _, _, _ := testGraph(t, s)
	b, bv, _, _, _ := testGraph(t, s)
	album, err := s.SaveAlbum(ctx, Album{Kind: "manual", Name: "Persistent"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(ctx, album.ID, album.Revision, []ID{a.ID, b.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	in := GroupInput{Photos: []ID{a.ID, b.ID}, Retained: a.ID, MetadataPhoto: b.ID, Preferred: bv.ID, Confirm: true, ExpectedCatalogRevision: currentClock(t, s)}
	result, err := s.GroupPhotos(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GroupPhotos(ctx, in); !errors.Is(err, ErrConflict) {
		t.Fatal("stale plan applied", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	view, err := reopened.Versions(ctx, a.ID)
	if err != nil || len(view.Editions) != 2 || len(view.History) != 1 || view.History[0].ID != result.ID || *view.Photo.PreferredVersion != bv.ID {
		t.Fatalf("restart %+v %v", view, err)
	}
	if _, err := reopened.UndoGroup(ctx, result.ID); err != nil {
		t.Fatal("restart undo", err)
	}
	got, err := reopened.Versions(ctx, b.ID)
	if err != nil || len(got.Editions) != 1 || got.Editions[0].ID != bv.ID || got.Editions[0].Number != 1 {
		t.Fatalf("restored %+v %v", got, err)
	}
	if v, err := reopened.Version(ctx, av.ID); err != nil || v.PhotoID != a.ID {
		t.Fatal("retained changed", v, err)
	}
	albums, err := reopened.Albums(ctx)
	if err != nil || len(albums) != 1 {
		t.Fatal("album lost", err)
	}
}
func TestNewDetachUndoNumberNoReuseAndMetadataPreservation(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	p, first, _, _, _ := testGraph(t, s)
	second, err := s.AddVersion(ctx, p.ID, livePhoto(t, s, p.ID).Revision, 2, "Second")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateComment(ctx, p.ID, livePhoto(t, s, p.ID).Revision, CommentInput{Source: "scoped", Readable: "scoped", Format: "plain", Author: "Owner", Version: &second.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.DetachVersion(ctx, p.ID, second.ID, currentClock(t, s))
	if err != nil {
		t.Fatal(err)
	}
	if result.Photo == p.ID {
		t.Fatal("detach reused active identity")
	}
	if _, err := s.AddVersion(ctx, p.ID, livePhoto(t, s, p.ID).Revision, 2, "reuse"); !errors.Is(err, ErrInvariant) {
		t.Fatal("vacated number reused", err)
	}
	if _, err := s.UndoGroup(ctx, result.ID); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Version(ctx, second.ID); err != nil || v.PhotoID != p.ID || v.Number != 2 {
		t.Fatal("detach undo lost identity", v, err)
	}
	if got, err := s.Comment(ctx, c.ID); err != nil || got.Photo != p.ID || got.Version == nil || *got.Version != second.ID {
		t.Fatal("detach undo lost annotation", got, err)
	}
	if got, err := s.ResolvePhotoID(ctx, result.Photo); err != nil || got != p.ID {
		t.Fatal("retired allocated ID missing alias", got, err)
	}
	third, err := s.AddVersion(ctx, p.ID, livePhoto(t, s, p.ID).Revision, 3, "Third")
	if err != nil {
		t.Fatal(err)
	}
	appended, err := s.Versions(ctx, p.ID)
	if err != nil || len(appended.Editions) != 3 || appended.Editions[2].ID != third.ID {
		t.Fatal("new version did not append to presentation order", appended, err)
	}
	if err := s.EditVersion(ctx, p.ID, third.ID, livePhoto(t, s, p.ID).Revision, "Travel edition", true, []ID{third.ID, first.ID, second.ID}); err != nil {
		t.Fatal(err)
	}
	view, err := s.Versions(ctx, p.ID)
	if err != nil || view.Editions[0].ID != third.ID || view.Editions[1].Number != 1 || *view.Photo.PreferredVersion != third.ID {
		t.Fatal("presentation reordered labels", view, err)
	}
	page, err := s.Browse(ctx, BrowseQuery{Search: "Travel edition", Sort: "added", Direction: "asc", Limit: 10})
	if err != nil || page.Total != 1 {
		t.Fatal("version title FTS", page, err)
	}
}
func TestGroupingFailureRollsBackOwnershipAndConcurrentComments(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	fixture := newPairingFixture(t, s, "rollback")
	one := fixture.observe(t, "one.jpg", pairingExtraction("jpeg"), nil)
	two := fixture.observe(t, "two.jpg", pairingExtraction("jpeg"), nil)
	p := livePhoto(t, s, two.PhotoID)
	if _, err := s.db.Exec(`CREATE TRIGGER injected_group_abort BEFORE UPDATE OF photo_id ON metadata_values WHEN NEW.photo_id!=OLD.photo_id BEGIN SELECT RAISE(ABORT,'injected ownership failure'); END`); err != nil {
		t.Fatal(err)
	}
	before := currentClock(t, s)
	_, err := s.GroupPhotos(ctx, GroupInput{Photos: []ID{one.PhotoID, two.PhotoID}, Retained: one.PhotoID, MetadataPhoto: one.PhotoID, Preferred: *p.PreferredVersion, ExpectedCatalogRevision: before, Confirm: true})
	if !errors.Is(err, ErrInvariant) {
		t.Fatal("injected failure not surfaced", err)
	}
	if currentClock(t, s) != before {
		t.Fatal("failed transaction changed clock")
	}
	v, err := s.Version(ctx, *p.PreferredVersion)
	if err != nil || v.PhotoID != two.PhotoID {
		t.Fatal("ownership partially committed", v, err)
	}
	if _, err := s.ResolvePhotoID(ctx, two.PhotoID); err != nil {
		t.Fatal("failed group retired identity", err)
	}
	c, err := s.CreateComment(ctx, p.ID, p.Revision, CommentInput{Source: "start", Readable: "start", Format: "plain", Author: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.EditComment(ctx, c.ID, c.Revision, CommentInput{Source: "change", Readable: "change", Format: "plain", Author: "Owner"}, "edit")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	ok, conflicts := 0, 0
	for err := range results {
		if err == nil {
			ok++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatalf("comment CAS %d/%d", ok, conflicts)
	}
}
