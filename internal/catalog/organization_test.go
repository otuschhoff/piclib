package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func livePhoto(t *testing.T, s *Store, id ID) Photo {
	t.Helper()
	p, err := s.Photo(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func currentClock(t *testing.T, s *Store) int64 {
	t.Helper()
	var n int64
	if err := s.db.QueryRow("SELECT revision FROM catalog_clock").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func albumRevision(t *testing.T, s *Store, id ID) int64 {
	t.Helper()
	var revision int64
	if err := s.db.QueryRow("SELECT revision FROM albums WHERE id=?", id).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	return revision
}
func TestCommentScopeHistoryFTSConflictsAndRestart(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	p, v, _, _, _ := testGraph(t, s)
	other, ov, _, _, _ := testGraph(t, s)
	input := CommentInput{Source: "**München expedition**", Readable: "München expedition", Format: "markdown", Author: "Owner", Version: &v.ID}
	c, err := s.CreateComment(ctx, p.ID, livePhoto(t, s, p.ID).Revision, input)
	if err != nil {
		t.Fatal(err)
	}
	if c.Version == nil || *c.Version != v.ID || c.Origin != p.ID || len(c.ID) != 36 {
		t.Fatalf("scope lost %+v", c)
	}
	input.Version = &ov.ID
	before := livePhoto(t, s, p.ID).Revision
	if _, err := s.CreateComment(ctx, p.ID, before, input); !errors.Is(err, ErrInvariant) {
		t.Fatalf("foreign scope accepted %v", err)
	}
	if livePhoto(t, s, p.ID).Revision != before {
		t.Fatal("failed comment leaked photo revision")
	}
	q := BrowseQuery{Search: "München", Sort: "added", Direction: "asc", Limit: 200}
	page, err := s.Browse(ctx, q)
	if err != nil || page.Total != 1 || page.Items[0].Photo != p.ID {
		t.Fatalf("FTS %+v %v", page, err)
	}
	input.Version = nil
	input.Source = "edited"
	input.Readable = "edited"
	edited, err := s.EditComment(ctx, c.ID, c.Revision, input, "edit")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditComment(ctx, c.ID, c.Revision, input, "delete"); !errors.Is(err, ErrConflict) {
		t.Fatal("stale comment edit accepted", err)
	}
	deleted, err := s.EditComment(ctx, c.ID, edited.Revision, CommentInput{}, "delete")
	if err != nil {
		t.Fatal(err)
	}
	q.Search = "edited"
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 0 {
		t.Fatal("deleted comment remained searchable", err)
	}
	restored, err := s.EditComment(ctx, c.ID, deleted.Revision, CommentInput{}, "restore")
	if err != nil || restored.Deleted {
		t.Fatal(err)
	}
	history, err := s.CommentHistory(ctx, c.ID, 0)
	if err != nil || len(history) != 4 || history[0].Revision != 4 || !history[1].Deleted || history[3].Source != c.Source {
		t.Fatalf("history %+v %v", history, err)
	}
	if _, err := s.CreateComment(ctx, other.ID, livePhoto(t, s, other.ID).Revision, CommentInput{Source: "", Format: "plain", Author: "Owner"}); err == nil {
		t.Fatal("empty accepted")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.Comment(ctx, c.ID)
	if err != nil || got.Source != "edited" || got.Version == nil || *got.Version != v.ID || got.Revision != 4 {
		t.Fatalf("restart %+v %v", got, err)
	}
}
func TestGroupingUndoDetachPreservesGraphsAndAnnotations(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	fixture := newPairingFixture(t, s, "organization")
	raw := fixture.observe(t, "one.orf", pairingExtraction("orf"), nil)
	jpeg := fixture.observe(t, "one.jpg", pairingExtraction("jpeg"), nil)
	pair, err := s.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision)
	if err != nil {
		t.Fatal(err)
	}
	a, b := livePhoto(t, s, raw.PhotoID), livePhoto(t, s, jpeg.PhotoID)
	av, bv := *a.PreferredVersion, *b.PreferredVersion
	c1, err := s.CreateComment(ctx, a.ID, a.Revision, CommentInput{Source: "photo-one", Readable: "photo-one", Format: "plain", Author: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := s.CreateComment(ctx, b.ID, b.Revision, CommentInput{Source: "version-two", Readable: "version-two", Format: "plain", Author: "Owner", Version: &bv})
	if err != nil {
		t.Fatal(err)
	}
	album, err := s.SaveAlbum(ctx, Album{Kind: "manual", Name: "Both"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(ctx, album.ID, album.Revision, []ID{a.ID, b.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	in := GroupInput{Photos: []ID{a.ID, b.ID}, Retained: a.ID, MetadataPhoto: a.ID, Preferred: bv, Order: []ID{bv, av}, Titles: map[ID]string{bv: "Corrected"}, Confirm: true}
	before := currentClock(t, s)
	preview, err := s.PreviewGroup(ctx, in)
	if err != nil || preview.Comments != 2 || preview.Memberships != 2 || len(preview.Editions) != 2 || preview.Editions[0].Number != 2 {
		t.Fatalf("preview %+v %v", preview, err)
	}
	if currentClock(t, s) != before {
		t.Fatal("preview mutated catalog")
	}
	in.ExpectedCatalogRevision = preview.CatalogRevision
	result, err := s.GroupPhotos(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.Versions(ctx, a.ID)
	if err != nil || len(view.Editions) != 2 || view.Editions[0].ID != bv || *view.Photo.PreferredVersion != bv {
		t.Fatalf("group %+v %v", view, err)
	}
	if resolved, err := s.ResolvePhotoID(ctx, b.ID); err != nil || resolved != a.ID {
		t.Fatal("alias lost", err)
	}
	comments, err := s.Comments(ctx, a.ID)
	if err != nil || len(comments) != 2 {
		t.Fatal("comments lost", err)
	}
	if got, err := s.Comment(ctx, c2.ID); err != nil || got.Photo != a.ID || got.Origin != b.ID || got.Version == nil || *got.Version != bv {
		t.Fatal("version comment scope lost", got, err)
	}
	pairs, err := s.PairsByPhoto(ctx, a.ID)
	if err != nil || len(pairs) != 1 || pairs[0].ID != pair.ID {
		t.Fatalf("RAW/JPEG link lost %+v %v", pairs, err)
	}
	members, err := s.AlbumMembers(ctx, album.ID)
	if err != nil || len(members) != 1 || members[0] != a.ID {
		t.Fatal("memberships not unioned", err)
	}
	for _, f := range []ObservedFile{raw, jpeg} {
		got, err := s.ObservedFile(ctx, f.ID)
		if err != nil || got.Revision != f.Revision || got.RelativePath != f.RelativePath || got.SHA256 != f.SHA256 || got.RepresentationID != f.RepresentationID {
			t.Fatalf("source graph changed %+v %v", got, err)
		}
	}
	if _, err := s.UndoGroup(ctx, result.ID); err != nil {
		t.Fatal("undo", err)
	}
	if resolved, err := s.ResolvePhotoID(ctx, b.ID); err != nil || resolved != b.ID {
		t.Fatal("identity not restored", err)
	}
	if got, err := s.Comment(ctx, c2.ID); err != nil || got.Photo != b.ID {
		t.Fatal("comment undo", got, err)
	}
	if got, err := s.Comment(ctx, c1.ID); err != nil || got.Photo != a.ID {
		t.Fatal("photo comment undo", got, err)
	}
	members, err = s.AlbumMembers(ctx, album.ID)
	if err != nil || len(members) != 2 {
		t.Fatal("membership undo", err)
	}
	in.ExpectedCatalogRevision = currentClock(t, s)
	result, err = s.GroupPhotos(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	detached, err := s.DetachVersion(ctx, a.ID, bv, currentClock(t, s))
	if err != nil {
		t.Fatal(err)
	}
	if detached.Photo != b.ID {
		t.Fatalf("recoverable origin identity replaced: %s != %s", detached.Photo, b.ID)
	}
	got, err := s.Comment(ctx, c2.ID)
	if err != nil || got.Photo != detached.Photo || got.Version == nil || *got.Version != bv {
		t.Fatal("detach lost scope", got, err)
	}
	if got, err := s.Comment(ctx, c1.ID); err != nil || got.Photo != a.ID {
		t.Fatal("photo scope followed unrelated edition", got, err)
	}
	if _, err := s.UndoGroup(ctx, detached.ID); err != nil {
		t.Fatal("detach undo", err)
	}
	in.ExpectedCatalogRevision = currentClock(t, s)
	if _, err := s.UndoGroup(ctx, result.ID); !errors.Is(err, ErrConflict) {
		t.Fatal("ABA undo accepted catalog changes", err)
	}
	p := livePhoto(t, s, a.ID)
	if _, err := s.AddVersion(ctx, a.ID, p.Revision, 2, "reused"); !errors.Is(err, ErrInvariant) {
		t.Fatal("reused v2 number", err)
	}
}
func TestAlbumsSmartRulesOrderingHierarchyAndConcurrentCAS(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	p, _, _, _, _ := testGraph(t, s)
	other, _, _, _, _ := testGraph(t, s)
	folder, err := s.SaveAlbum(ctx, Album{Kind: "folder", Name: "Trips"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	album, err := s.SaveAlbum(ctx, Album{Kind: "manual", Name: "2024", Parent: &folder.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bad := folder
	bad.Parent = &folder.ID
	if _, err := s.SaveAlbum(ctx, bad, folder.Revision); err == nil {
		t.Fatal("cycle accepted")
	}
	if err := s.DeleteAlbum(ctx, folder.ID, folder.Revision); err == nil {
		t.Fatal("nonempty folder removed")
	}
	if err := s.EditAlbumMembers(ctx, album.ID, 1, []ID{other.ID, p.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(ctx, album.ID, albumRevision(t, s, album.ID), []ID{p.ID, other.ID}, "order"); err != nil {
		t.Fatal(err)
	}
	page, err := s.Browse(ctx, BrowseQuery{Album: album.ID, Sort: "album", Direction: "asc", Limit: 200})
	if err != nil || page.Total != 2 || page.Items[0].Photo != p.ID {
		t.Fatalf("ordered browse %+v %v", page, err)
	}
	rating := 4
	tags := []string{"Travel"}
	info, err := s.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	edit := MetadataEdit{ExpectedPolicyRevision: info.Revision, Rating: &rating, Tags: &tags, Date: &DateInput{Original: "2024-01-02", Local: "2024-01-02", Precision: "day"}}
	if err := s.EditMetadata(ctx, p.ID, livePhoto(t, s, p.ID).Revision, edit); err != nil {
		t.Fatal(err)
	}
	smart, err := s.SaveAlbum(ctx, Album{Kind: "smart", Name: "Rated 2024", Rule: SmartRule{Year: "2024", MinRating: &rating}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	page, err = s.Browse(ctx, BrowseQuery{Album: smart.ID, Sort: "added", Direction: "asc", Limit: 200})
	if err != nil || page.Total != 1 || page.Items[0].Photo != p.ID {
		t.Fatalf("smart browse %+v %v", page, err)
	}
	if err := s.EditAlbumMembers(ctx, smart.ID, 1, []ID{other.ID}, "add"); !errors.Is(err, ErrConflict) {
		t.Fatal("smart manual membership", err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	expectedAlbumRevision := albumRevision(t, s, album.ID)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- s.EditAlbumMembers(ctx, album.ID, expectedAlbumRevision, []ID{p.ID}, "remove")
		}()
	}
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("CAS %d/%d", successes, conflicts)
	}
	if p2 := livePhoto(t, s, p.ID); p2.Deleted {
		t.Fatal("album edit deleted photo")
	}
	// A user search is a quoted FTS phrase, never executable FTS syntax.
	for _, q := range []string{`" OR *`, fmt.Sprint(p.ID), "Travel"} {
		if _, err := s.Browse(ctx, BrowseQuery{Search: q, Sort: "added", Direction: "asc", Limit: 10}); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.Marshal(smart.Rule)
	if !json.Valid(data) {
		t.Fatal("invalid smart filter serialization")
	}
}
