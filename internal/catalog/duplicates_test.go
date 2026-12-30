package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestExactGroupsPaginateAllLocationsAndKeepVersionsDistinct(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	_, _, rep, root, first := testGraph(t, s)
	hash := strings.Repeat("a", 64)
	for i := 0; i < 108; i++ {
		file := first
		if i > 0 {
			current, err := s.Representation(ctx, rep.ID)
			if err != nil {
				t.Fatal(err)
			}
			file, err = s.AddFile(ctx, rep.ID, current.Revision, FileInstance{RootID: root.ID, RelativePath: fmt.Sprintf("copy-%d.jpg", i), Status: "present", SizeBytes: first.SizeBytes})
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.db.Exec(`INSERT INTO file_observations VALUES(?,'1','1','1','{}',?,'test','{"format":"jpeg","width":1024,"height":768}')`, file.ID, hash); err != nil {
			t.Fatal(err)
		}
	}
	groups, err := s.ExactGroups(ctx, "", 50)
	if err != nil || len(groups) != 1 || groups[0].Copies != 108 {
		t.Fatal(groups, err)
	}
	if _, err := s.db.Exec("UPDATE photos SET preferred_version_id=NULL"); err != nil {
		t.Fatal(err)
	}
	a, err := s.ExactMembers(ctx, hash, 0, 100)
	if err != nil || len(a) != 100 {
		t.Fatal(len(a), err)
	}
	b, err := s.ExactMembers(ctx, hash, 100, 100)
	if err != nil || len(b) != 8 {
		t.Fatal(len(b), err)
	}
	seen := map[ID]bool{}
	for _, m := range append(a, b...) {
		if seen[m.File.ID] || m.Version == "" || len(m.Reasons) == 0 {
			t.Fatal("lost distinctions/location", m)
		}
		seen[m.File.ID] = true
	}
	more, err := s.ExactGroups(ctx, hash, 50)
	if err != nil || len(more) != 0 {
		t.Fatal(more, err)
	}
	var detail string
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+exactGroupsQuery, "", true, 50)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c int
		var d string
		if err := rows.Scan(&a, &b, &c, &d); err != nil {
			t.Fatal(err)
		}
		detail += d
	}
	if !strings.Contains(detail, "observation_hash") {
		t.Fatal("hash index not used", detail)
	}
}

func TestDuplicateMetadataMergeExplicitAtomicAndPreservesHistory(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	a, _, _, _, _ := testGraph(t, s)
	b, _, _, _, _ := testGraph(t, s)
	id := putTestMetadata(t, s, Metadata{Subject: Subject{Photo: a.ID}, Field: "rating", Value: []byte("5"), SourceKind: "user", SourceRef: "a", SourceRevision: "1", Accepted: true})
	putTestMetadata(t, s, Metadata{Subject: Subject{Photo: b.ID}, Field: "rating", Value: []byte("2"), SourceKind: "embedded", SourceRef: "b", SourceRevision: "1", Accepted: true})
	a, _ = s.Photo(ctx, a.ID)
	b, _ = s.Photo(ctx, b.ID)
	if err := s.MergeDuplicateMetadata(ctx, a.ID, b.ID, a.Revision, b.Revision, []int64{id, id}); err == nil {
		t.Fatal("duplicate field accepted")
	}
	if err := s.MergeDuplicateMetadata(ctx, a.ID, b.ID, a.Revision, b.Revision, []int64{id}); err != nil {
		t.Fatal(err)
	}
	got, err := s.EffectiveMetadata(ctx, Subject{Photo: b.ID}, "rating")
	if err != nil || string(got.Value.Value) != "5" || !strings.Contains(got.Value.SourceRevision, "duplicate-merge:") {
		t.Fatal(got, err)
	}
	history, err := s.MetadataValues(ctx, Subject{Photo: b.ID}, "rating")
	if err != nil || len(history) != 2 {
		t.Fatal(history, err)
	}
	from, err := s.MetadataValues(ctx, Subject{Photo: a.ID}, "rating")
	if err != nil || len(from) != 1 {
		t.Fatal(from, err)
	}
	if err := s.MergeDuplicateMetadata(ctx, a.ID, b.ID, a.Revision, b.Revision, []int64{id}); !errors.Is(err, ErrConflict) {
		t.Fatal("stale target accepted", err)
	}
	bad := putTestMetadata(t, s, Metadata{Subject: Subject{Photo: a.ID}, Field: "rating", Value: []byte(`"five"`), SourceKind: "embedded", SourceRef: "invalid-rating", SourceRevision: "1", Accepted: true})
	a, _ = s.Photo(ctx, a.ID)
	b, _ = s.Photo(ctx, b.ID)
	if err := s.MergeDuplicateMetadata(ctx, a.ID, b.ID, a.Revision, b.Revision, []int64{bad}); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatal("invalid source value not explicitly refused", err)
	}
	after, err := s.Photo(ctx, b.ID)
	if err != nil || after.Revision != b.Revision {
		t.Fatal("failed merge changed keeper", after, err)
	}
}

func TestExactGroupsPageSortFilterAndBatchPreview(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)

	managedDir := t.TempDir()
	unmanagedDir := t.TempDir()
	managedRoot, err := s.AuthorizeRoot(ctx, source.Root{Path: managedDir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE roots SET kind='managed' WHERE id=?", managedRoot.ID); err != nil {
		t.Fatal(err)
	}
	unmanagedRoot, err := s.AuthorizeRoot(ctx, source.Root{Path: unmanagedDir})
	if err != nil {
		t.Fatal(err)
	}

	addCopy := func(root ID, rel, hash string, size int64, ino uint64, warnings []string) (Photo, ObservedFile) {
		t.Helper()
		p, err := s.CreatePhoto(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		v, err := s.AddVersion(ctx, p.ID, p.Revision, 1, "original")
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.AddRepresentation(ctx, v.ID, v.Revision, Representation{Role: "original", Format: "jpeg", Width: 100, Height: 100})
		if err != nil {
			t.Fatal(err)
		}
		f, err := s.AddFile(ctx, r.ID, r.Revision, FileInstance{
			RootID:       root,
			RelativePath: rel,
			Status:       "present",
			SizeBytes:    size,
			ModifiedNS:   1,
		})
		if err != nil {
			t.Fatal(err)
		}
		sigJSON, err := json.Marshal(source.Signature{Identity: source.Identity{Device: 1, Inode: ino}, Size: size, Modified: 1})
		if err != nil {
			t.Fatal(err)
		}
		extJSON, err := json.Marshal(Extraction{Format: "jpeg", Width: 100, Height: 100, Warnings: warnings})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO file_observations VALUES(?,1,1,1,?,?,'test',?)`, f.ID, string(sigJSON), hash, string(extJSON)); err != nil {
			t.Fatal(err)
		}
		obs, err := s.ObservedFile(ctx, f.ID)
		if err != nil {
			t.Fatal(err)
		}
		return p, obs
	}

	hashBig := strings.Repeat("b", 64)
	hashSmall := strings.Repeat("a", 64)
	hashUnmanaged := strings.Repeat("c", 64)

	// Big group: 2 managed copies (10000 bytes -> 10000 reclaimable)
	_, bigKeep := addCopy(managedRoot.ID, "Archive/big.jpg", hashBig, 10000, 10, nil)
	_, bigDup := addCopy(managedRoot.ID, "Inbox/big.jpg", hashBig, 10000, 11, nil)

	// Small group: 4 copies (1000 bytes -> 3000 reclaimable):
	// 1 Archive keeper, 1 clean Inbox dup, 1 dup with differing metadata, 1 dup with extraction warning
	_, _ = addCopy(managedRoot.ID, "Archive/small.jpg", hashSmall, 1000, 20, nil)
	_, _ = addCopy(managedRoot.ID, "Inbox/small-clean.jpg", hashSmall, 1000, 21, nil)
	metaPhoto, _ := addCopy(managedRoot.ID, "Inbox/small-meta.jpg", hashSmall, 1000, 22, nil)
	putTestMetadata(t, s, Metadata{Subject: Subject{Photo: metaPhoto.ID}, Field: "rating", Value: []byte("5"), SourceKind: "user", SourceRef: "u", SourceRevision: "1", Accepted: true})
	_, _ = addCopy(managedRoot.ID, "Inbox/small-warn.jpg", hashSmall, 1000, 23, []string{"truncated-exif"})

	// Unmanaged-only group: 2 copies in unmanaged root (50000 bytes, 0 actionable managed)
	_, _ = addCopy(unmanagedRoot.ID, "Old/a.jpg", hashUnmanaged, 50000, 30, nil)
	_, _ = addCopy(unmanagedRoot.ID, "Old/b.jpg", hashUnmanaged, 50000, 31, nil)

	// Sort by reclaimable_desc: hashUnmanaged (50000) > hashBig (10000) > hashSmall (3000)
	groups, summary, more, err := s.ExactGroupsPage(ctx, ExactGroupQuery{Limit: 50, Sort: "reclaimable_desc"})
	if err != nil || more || len(groups) != 3 {
		t.Fatal(groups, summary, more, err)
	}
	if groups[0].SHA256 != hashUnmanaged || groups[1].SHA256 != hashBig || groups[2].SHA256 != hashSmall {
		t.Fatalf("unexpected reclaimable_desc order: %+v", groups)
	}
	if summary.TotalGroups != 3 || summary.TotalExtraCopies != 5 || summary.TotalReclaimableBytes != 63000 || summary.ActionableManagedBytes != 13000 {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	// Sort by copies_desc: hashSmall (4) first
	groups, _, _, err = s.ExactGroupsPage(ctx, ExactGroupQuery{Limit: 50, Sort: "copies_desc"})
	if err != nil || groups[0].SHA256 != hashSmall {
		t.Fatalf("unexpected copies_desc order: %+v %v", groups, err)
	}

	// Filter ManagedOnly: excludes hashUnmanaged
	groups, summary, _, err = s.ExactGroupsPage(ctx, ExactGroupQuery{Limit: 50, Sort: "reclaimable_desc", ManagedOnly: true})
	if err != nil || len(groups) != 2 || summary.TotalGroups != 2 || summary.ActionableManagedBytes != 13000 {
		t.Fatalf("managedOnly filter failed: %+v %+v %v", groups, summary, err)
	}

	// Filter PathPrefix + MinBytes
	groups, _, _, err = s.ExactGroupsPage(ctx, ExactGroupQuery{Limit: 50, Sort: "reclaimable_desc", PathPrefix: "Inbox", MinBytes: 5000})
	if err != nil || len(groups) != 1 || groups[0].SHA256 != hashBig {
		t.Fatalf("prefix+minBytes filter failed: %+v %v", groups, err)
	}

	// Batch preview with prefer_prefix="Archive"
	preview, err := s.PreviewBatchExactCleanup(ctx, BatchCleanupRule{
		Strategy:        "prefer_prefix",
		PreferredPrefix: "Archive",
		Query:           ExactGroupQuery{Sort: "reclaimable_desc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Items) != 2 || preview.TotalReclaimableBytes != 11000 {
		t.Fatalf("expected 2 clean managed retirements (11000 bytes), got %+v", preview)
	}
	if preview.Items[0].Keeper.File.ID != bigKeep.ID || preview.Items[0].Remove.File.ID != bigDup.ID {
		t.Fatalf("expected Archive/big.jpg kept and Inbox/big.jpg retired, got %+v", preview.Items[0])
	}
	reasons := map[string]int{}
	for _, sk := range preview.Skipped {
		reasons[sk.Reason]++
	}
	if reasons["unmanaged_root"] != 1 || reasons["metadata_differs"] != 1 || reasons["extraction_warnings"] != 1 {
		t.Fatalf("expected unmanaged_root, metadata_differs, extraction_warnings skips, got %+v", reasons)
	}
}

func TestSearchMatchesRetiredAndSecondaryFilePaths(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	p, _, rep, root, orig := testGraph(t, s)
	if _, err := s.db.ExecContext(ctx, "UPDATE file_instances SET relative_path='Trips/2023-Amalfi-Coast/sunset.jpg', status='retired' WHERE id=?", orig.ID); err != nil {
		t.Fatal(err)
	}
	rep, err := s.Representation(ctx, rep.ID)
	if err != nil {
		t.Fatal(err)
	}
	managed, err := s.AddFile(ctx, rep.ID, rep.Revision, FileInstance{
		RootID:       root.ID,
		RelativePath: "Imported/2023/2023-07/2023-07-14_sunset.jpg",
		Status:       "present",
		SizeBytes:    orig.SizeBytes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO file_observations VALUES(?,1,1,1,'{}',?,'test','{"format":"jpeg","width":1024,"height":768}')`, managed.ID, strings.Repeat("d", 64)); err != nil {
		t.Fatal(err)
	}
	page, err := s.Browse(ctx, BrowseQuery{Search: "Amalfi", Sort: "added", Direction: "asc", Limit: 10})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Photo != p.ID {
		t.Fatalf("expected search for retired origin folder 'Amalfi' to find photo %s, got %+v %v", p.ID, page, err)
	}
}

func TestConsolidateDuplicatePhotoTagsAlbumsMissingFieldsPrivacyAndConflicts(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)

	keeper, _, _, _, _ := testGraph(t, s)
	sourcePhoto, _, _, _, _ := testGraph(t, s)
	keeper, _ = s.Photo(ctx, keeper.ID)
	sourcePhoto, _ = s.Photo(ctx, sourcePhoto.ID)

	// Keeper has tag "sunset"; source has tags ["sunset", "beach"], rating 5, album "Trips", and private=1.
	keeperTags := []string{"sunset"}
	if err := s.EditMetadata(ctx, keeper.ID, keeper.Revision, MetadataEdit{Tags: &keeperTags}); err != nil {
		t.Fatal(err)
	}
	srcTags := []string{"sunset", "beach"}
	rating5 := 5
	if err := s.EditMetadata(ctx, sourcePhoto.ID, sourcePhoto.Revision, MetadataEdit{Tags: &srcTags, Rating: &rating5}); err != nil {
		t.Fatal(err)
	}
	album, err := s.SaveAlbum(ctx, Album{Kind: "manual", Name: "Trips"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(ctx, album.ID, album.Revision, []ID{sourcePhoto.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE photos SET private=1 WHERE id=?", sourcePhoto.ID); err != nil {
		t.Fatal(err)
	}

	analysis, err := s.AnalyzeDuplicateMetadata(ctx, sourcePhoto.ID, keeper.ID)
	if err != nil {
		t.Fatal(err)
	}
	if analysis.Status != "auto_consolidatable" || len(analysis.AddedTags) != 1 || analysis.AddedTags[0] != "beach" || len(analysis.AddedAlbums) != 1 || len(analysis.MissingFields) != 1 || analysis.MissingFields[0] != "rating" {
		t.Fatalf("unexpected analysis: %+v", analysis)
	}
	if !strings.Contains(analysis.Summary, "+1 tag") || !strings.Contains(analysis.Summary, "+1 album") || !strings.Contains(analysis.Summary, "+rating") {
		t.Fatalf("unexpected consolidation summary: %q", analysis.Summary)
	}

	sourcePhoto, _ = s.Photo(ctx, sourcePhoto.ID)
	keeper, _ = s.Photo(ctx, keeper.ID)
	if _, err := s.ConsolidateDuplicatePhoto(ctx, sourcePhoto.ID, keeper.ID, sourcePhoto.Revision, keeper.Revision); err != nil {
		t.Fatal(err)
	}

	// Verify keeper got unioned tags, rating=5, album membership, and private=1.
	gotRating, err := s.EffectiveMetadata(ctx, Subject{Photo: keeper.ID}, "rating")
	if err != nil || string(gotRating.Value.Value) != "5" || !strings.Contains(gotRating.Value.SourceRevision, "duplicate-consolidate:") {
		t.Fatalf("rating not consolidated: %+v %v", gotRating, err)
	}
	gotTags, err := s.EffectiveMetadata(ctx, Subject{Photo: keeper.ID}, "tags")
	if err != nil || !strings.Contains(string(gotTags.Value.Value), "sunset") || !strings.Contains(string(gotTags.Value.Value), "beach") {
		t.Fatalf("tags not unioned: %+v %v", gotTags, err)
	}
	var inAlbum int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM album_photos WHERE album_id=? AND photo_id=?", album.ID, keeper.ID).Scan(&inAlbum); err != nil || inAlbum != 1 {
		t.Fatalf("album membership not transferred: %d %v", inAlbum, err)
	}
	var keeperPrivate bool
	if err := s.db.QueryRowContext(ctx, "SELECT private FROM photos WHERE id=?", keeper.ID).Scan(&keeperPrivate); err != nil || !keeperPrivate {
		t.Fatalf("privacy not propagated: %v %v", keeperPrivate, err)
	}

	// Scalar conflict (source rating=2 vs keeper rating=5) must be rejected with ErrConflict.
	conflictPhoto, _, _, _, _ := testGraph(t, s)
	conflictPhoto, _ = s.Photo(ctx, conflictPhoto.ID)
	rating2 := 2
	if err := s.EditMetadata(ctx, conflictPhoto.ID, conflictPhoto.Revision, MetadataEdit{Rating: &rating2}); err != nil {
		t.Fatal(err)
	}
	conflictPhoto, _ = s.Photo(ctx, conflictPhoto.ID)
	keeper, _ = s.Photo(ctx, keeper.ID)
	if _, err := s.ConsolidateDuplicatePhoto(ctx, conflictPhoto.ID, keeper.ID, conflictPhoto.Revision, keeper.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on scalar conflict, got %v", err)
	}

	// Comment holdout: source with a comment must be classified as has_conflicts and rejected.
	commentPhoto, _, _, _, _ := testGraph(t, s)
	commentPhoto, _ = s.Photo(ctx, commentPhoto.ID)
	if _, err := s.CreateComment(ctx, commentPhoto.ID, commentPhoto.Revision, CommentInput{Source: "Keep this note", Format: "plain", Author: "owner"}); err != nil {
		t.Fatal(err)
	}
	commentAnalysis, err := s.AnalyzeDuplicateMetadata(ctx, commentPhoto.ID, keeper.ID)
	if err != nil || commentAnalysis.Status != "has_conflicts" {
		t.Fatalf("expected has_conflicts for photo with comment, got %+v %v", commentAnalysis, err)
	}
	commentPhoto, _ = s.Photo(ctx, commentPhoto.ID)
	if _, err := s.ConsolidateDuplicatePhoto(ctx, commentPhoto.ID, keeper.ID, commentPhoto.Revision, keeper.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on comment holdout, got %v", err)
	}
}

func TestConsolidateDuplicatePhotoSmartRetainsProperNameOverPlaceholderAndComments(t *testing.T) {
	// Unit checks for placeholder & filename extraction.
	for _, placeholder := range []string{"", "(no name)", "(noname)", "No Name", "IMG_1234", "PXL_20240601_120000", "2021-08-01 - 10-52-40"} {
		if !IsPlaceholderPhotoName(placeholder) {
			t.Fatalf("expected %q to be treated as placeholder", placeholder)
		}
	}
	for _, proper := range []string{"Beach Sunset", "Oma 80th Birthday", "Alpine Hike"} {
		if IsPlaceholderPhotoName(proper) {
			t.Fatalf("expected %q to be recognized as a proper name", proper)
		}
	}
	if got := ExtractMeaningfulNameFromPath("2021/2021-08/2021-08-01 - 10-52-40 - Beach Sunset - v1 (abc).jpg"); got != "Beach Sunset" {
		t.Fatalf("ExtractMeaningfulNameFromPath = %q, want %q", got, "Beach Sunset")
	}
	if got := ExtractMeaningfulNameFromPath("2021/2021-08/2021-08-01 - 10-52-40 - (no name) - v1 (def).jpg"); got != "" {
		t.Fatalf("ExtractMeaningfulNameFromPath((no name)) = %q, want empty", got)
	}
	if got := ExtractMeaningfulNameFromPath("UnknownDate/undated - (no name) (abc).jpg"); got != "" {
		t.Fatalf("ExtractMeaningfulNameFromPath(undated - (no name)) = %q, want empty", got)
	}
	if got := ExtractMeaningfulNameFromPath("2023/2023-06/2023-06-17 - IMG-20230617-WA0003.jpg - v1 (8pa).jpg"); got != "" {
		t.Fatalf("ExtractMeaningfulNameFromPath(nested ext WA) = %q, want empty", got)
	}
	if got := ExtractMeaningfulNameFromPath("UnknownDate/undated - Grandma Portrait (abc).jpg"); got != "Grandma Portrait" {
		t.Fatalf("ExtractMeaningfulNameFromPath(undated named) = %q, want %q", got, "Grandma Portrait")
	}
	if tier, name := PhotoNameTier("", "2013/2013-09/2013-09-04 - 13-25-28 - P9040387 (2x0).orf"); tier != 1 || name != "P9040387" {
		t.Fatalf("PhotoNameTier(camera stem) = (%d, %q), want (1, P9040387)", tier, name)
	}
	if tier, name := PhotoNameTier("", "2013/2013-09/2013-09-04 - 13-25-28 - (no name) (0008ec9c).orf"); tier != 0 || name != "" {
		t.Fatalf("PhotoNameTier((no name)) = (%d, %q), want (0, \"\")", tier, name)
	}
	if compareCatalogID(ID("2x0"), ID("101b")) >= 0 {
		t.Fatal("expected shorter/lower ID 2x0 to sort before 101b")
	}

	ctx := context.Background()
	s, _ := testStore(t)

	// Keeper has "(no name)" and rating=4; retired copy has proper name "Sunset at Santorini",
	// tag "vacation", album "Greece", comment "Great trip!", and conflicting rating=2.
	keeper, _, _, _, _ := testGraph(t, s)
	retired, _, _, _, _ := testGraph(t, s)
	if _, err := s.db.ExecContext(ctx, "UPDATE photos SET description=? WHERE id=?", "(no name)", keeper.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE photos SET description=? WHERE id=?", "Sunset at Santorini", retired.ID); err != nil {
		t.Fatal(err)
	}
	keeper, _ = s.Photo(ctx, keeper.ID)
	rating4 := 4
	if err := s.EditMetadata(ctx, keeper.ID, keeper.Revision, MetadataEdit{Rating: &rating4}); err != nil {
		t.Fatal(err)
	}
	retired, _ = s.Photo(ctx, retired.ID)
	rating2 := 2
	tags := []string{"vacation"}
	if err := s.EditMetadata(ctx, retired.ID, retired.Revision, MetadataEdit{Rating: &rating2, Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	album, err := s.SaveAlbum(ctx, Album{Kind: "manual", Name: "Greece"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(ctx, album.ID, album.Revision, []ID{retired.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	retired, _ = s.Photo(ctx, retired.ID)
	if _, err := s.CreateComment(ctx, retired.ID, retired.Revision, CommentInput{Source: "Great trip!", Format: "plain", Author: "owner"}); err != nil {
		t.Fatal(err)
	}

	// Analysis must recognize "Sunset at Santorini" as replacing placeholder "(no name)", not as a description conflict.
	analysis, err := s.AnalyzeDuplicateMetadata(ctx, retired.ID, keeper.ID)
	if err != nil {
		t.Fatal(err)
	}
	if analysis.ResolvedDescription != "Sunset at Santorini" {
		t.Fatalf("expected ResolvedDescription 'Sunset at Santorini', got %+v", analysis)
	}
	if slices.Contains(analysis.Conflicts, "description") {
		t.Fatalf("placeholder description must not be flagged as description conflict: %+v", analysis)
	}

	// Smart merge retains proper name, tags, album, and comment while keeping keeper's rating=4.
	keeper, _ = s.Photo(ctx, keeper.ID)
	retired, _ = s.Photo(ctx, retired.ID)
	if _, err := s.ConsolidateDuplicatePhotoSmart(ctx, retired.ID, keeper.ID, retired.Revision, keeper.Revision); err != nil {
		t.Fatalf("ConsolidateDuplicatePhotoSmart failed: %v", err)
	}
	gotKeeper, err := s.Photo(ctx, keeper.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotKeeper.Description != "Sunset at Santorini" {
		t.Fatalf("keeper description = %q, want %q", gotKeeper.Description, "Sunset at Santorini")
	}
	gotRating, err := s.EffectiveMetadata(ctx, Subject{Photo: keeper.ID}, "rating")
	if err != nil || string(gotRating.Value.Value) != "4" {
		t.Fatalf("keeper rating should remain 4, got %+v %v", gotRating, err)
	}
	var comments int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM comments WHERE photo_id=? AND deleted=0 AND source='Great trip!'", keeper.ID).Scan(&comments); err != nil || comments != 1 {
		t.Fatalf("expected retired comment copied onto keeper, got %d %v", comments, err)
	}

	// Filename-only proper name fallback when both photos have empty description.
	k2, _, _, fK2, _ := testGraph(t, s)
	r2, _, _, fR2, _ := testGraph(t, s)
	if _, err := s.db.ExecContext(ctx, "UPDATE photos SET description='' WHERE id IN (?,?)", k2.ID, r2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE file_instances SET relative_path=? WHERE id=?", "2021/2021-08/2021-08-01 - 10-52-40 - (no name) - v1 (a1).jpg", fK2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE file_instances SET relative_path=? WHERE id=?", "2021/2021-08/2021-08-01 - 10-52-40 - Alpine Hike - v1 (b2).jpg", fR2.ID); err != nil {
		t.Fatal(err)
	}
	k2, _ = s.Photo(ctx, k2.ID)
	r2, _ = s.Photo(ctx, r2.ID)
	if _, err := s.ConsolidateDuplicatePhoto(ctx, r2.ID, k2.ID, r2.Revision, k2.Revision); err != nil {
		t.Fatalf("filename-title consolidation failed: %v", err)
	}
	k2After, err := s.Photo(ctx, k2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if k2After.Description != "Alpine Hike" {
		t.Fatalf("expected filename title 'Alpine Hike' retained on keeper, got %q", k2After.Description)
	}
}

func TestConsolidateDuplicatePhotoPrefersEarlierPlausibleDateAndIgnores1970(t *testing.T) {
	now := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	if IsPlausibleCaptureTime(time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC), now) {
		t.Fatal("1970-01-01 must be implausible")
	}
	if IsPlausibleCaptureTime(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC), now) {
		t.Fatal("FAT epoch 1980-01-01 00:00:00 must be implausible")
	}
	if IsPlausibleCaptureTime(now.Add(48*time.Hour), now) {
		t.Fatal("future timestamp must be implausible")
	}
	if !IsPlausibleCaptureTime(time.Date(2018, 7, 14, 15, 22, 0, 0, time.UTC), now) {
		t.Fatal("2018-07-14 must be plausible")
	}

	ctx := context.Background()
	s, _ := testStore(t)
	setDate := func(id ID, local string) {
		p, err := s.Photo(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		d := DateInput{Original: local, Local: local, Precision: "second", Zone: "UTC"}
		if err := s.EditMetadata(ctx, p.ID, p.Revision, MetadataEdit{Date: &d}); err != nil {
			t.Fatal(err)
		}
	}

	// Case 1: Keeper has later date (2024), retired has earlier plausible date (2018) -> smart merge keeps 2018.
	keeper, _, _, _, _ := testGraph(t, s)
	earlier, _, _, _, _ := testGraph(t, s)
	setDate(keeper.ID, "2024-11-03T09:10:00")
	setDate(earlier.ID, "2018-07-14T15:22:08")
	kp, _ := s.Photo(ctx, keeper.ID)
	ep, _ := s.Photo(ctx, earlier.ID)
	if _, err := s.ConsolidateDuplicatePhotoSmart(ctx, ep.ID, kp.ID, ep.Revision, kp.Revision); err != nil {
		t.Fatalf("smart merge earlier date failed: %v", err)
	}
	gotDate, err := s.EffectiveMetadata(ctx, Subject{Photo: keeper.ID}, "capture_date")
	if err != nil || !strings.Contains(string(gotDate.Value.Value), "2018-07-14T15:22:08") {
		t.Fatalf("expected keeper date updated to 2018-07-14, got %+v %v", gotDate, err)
	}

	// Case 2: Retired has implausible 1970-01-01 -> must NOT overwrite plausible 2018 date on keeper.
	epoch, _, _, _, _ := testGraph(t, s)
	setDate(epoch.ID, "1970-01-01T00:00:00")
	kp, _ = s.Photo(ctx, keeper.ID)
	zp, _ := s.Photo(ctx, epoch.ID)
	if _, err := s.ConsolidateDuplicatePhotoSmart(ctx, zp.ID, kp.ID, zp.Revision, kp.Revision); err != nil {
		t.Fatalf("smart merge with 1970 source failed: %v", err)
	}
	gotDate, err = s.EffectiveMetadata(ctx, Subject{Photo: keeper.ID}, "capture_date")
	if err != nil || !strings.Contains(string(gotDate.Value.Value), "2018-07-14T15:22:08") {
		t.Fatalf("1970-01-01 must not overwrite plausible keeper date, got %+v %v", gotDate, err)
	}

	// Case 3: Keeper has implausible 1970-01-01, retired has plausible 2021-05-10 -> keeper repaired to 2021-05-10.
	badKeeper, _, _, _, _ := testGraph(t, s)
	goodSrc, _, _, _, _ := testGraph(t, s)
	setDate(badKeeper.ID, "1970-01-01T00:00:00")
	setDate(goodSrc.ID, "2021-05-10T08:30:00")
	bk, _ := s.Photo(ctx, badKeeper.ID)
	gs, _ := s.Photo(ctx, goodSrc.ID)
	if _, err := s.ConsolidateDuplicatePhoto(ctx, gs.ID, bk.ID, gs.Revision, bk.Revision); err != nil {
		t.Fatalf("repairing 1970 keeper date failed: %v", err)
	}
	gotDate, err = s.EffectiveMetadata(ctx, Subject{Photo: badKeeper.ID}, "capture_date")
	if err != nil || !strings.Contains(string(gotDate.Value.Value), "2021-05-10T08:30:00") {
		t.Fatalf("expected 1970 keeper repaired to 2021-05-10, got %+v %v", gotDate, err)
	}
}
