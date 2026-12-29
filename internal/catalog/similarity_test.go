package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/similarity"
	"github.com/otuschhoff/piclib/internal/source"
)

func similarityPixels(t *testing.T, shift byte) similarity.Descriptor {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 96, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 96; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x*2) + shift, uint8(y * 3), 50, 255})
		}
	}
	d, err := similarity.FromImage(context.Background(), img)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func putSimilarity(t *testing.T, store *Store, file ObservedFile, d similarity.Descriptor) {
	t.Helper()
	err := store.PutSimilarityDescriptor(context.Background(), SimilarityDescriptor{
		FileID: file.ID, SourceRevision: SimilaritySourceRevision(file), Recipe: SimilarityRecipe, Data: d.Encode(),
		Provenance: `{"recipe":"synthetic-oriented-pixels","orientation":1}`,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSimilarityPagesReviewsAndStaleness(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	fixture := newPairingFixture(t, store, "similarity")
	var files []ObservedFile
	for i := 0; i < 5; i++ {
		files = append(files, fixture.observe(t, fmt.Sprintf("photo-%d.jpg", i), pairingExtraction("jpeg"), nil))
	}
	first, err := store.SimilaritySources(ctx, "", 2)
	if err != nil || len(first.Files) != 2 || !first.HasMore || first.NextCursor != files[1].ID {
		t.Fatalf("first: %+v %v", first, err)
	}
	second, err := store.SimilaritySources(ctx, first.NextCursor, 2)
	if err != nil || len(second.Files) != 2 || !second.HasMore || second.NextCursor != files[3].ID {
		t.Fatalf("second: %+v %v", second, err)
	}
	last, err := store.SimilaritySources(ctx, second.NextCursor, 2)
	if err != nil || len(last.Files) != 1 || last.HasMore || last.NextCursor != files[4].ID {
		t.Fatalf("last: %+v %v", last, err)
	}
	d := similarityPixels(t, 0)
	for _, f := range files {
		putSimilarity(t, store, f, d)
	}
	empty, err := store.SimilaritySources(ctx, "", 10)
	if err != nil || len(empty.Files) != 0 || empty.HasMore {
		t.Fatalf("current descriptors requeued: %+v %v", empty, err)
	}
	page, err := store.SimilarityCandidates(ctx, files[0].ID, "", 10)
	if err != nil || len(page.Candidates) != 4 || page.Reranked != 4 || page.HasMore {
		t.Fatalf("candidates: %+v %v", page, err)
	}
	c := page.Candidates[0]
	if c.Match.Kind != "similar" || c.Review.State != "unreviewed" || !strings.Contains(strings.Join(c.Evidence, ","), "same_dimensions_recompression_or_burst") {
		t.Fatalf("candidate: %+v", c)
	}
	req := SimilarityReviewRequest{FileA: files[0].ID, FileB: c.File.ID, RevisionA: c.SourceRevision, RevisionB: c.CandidateRevision, Decision: "rejected"}
	review, err := store.SetSimilarityReview(ctx, req)
	if err != nil || review.State != "rejected" || review.Revision != 1 {
		t.Fatalf("reject: %+v %v", review, err)
	}
	if _, err := store.SetSimilarityReview(ctx, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("lost review CAS: %v", err)
	}
	reloaded, err := store.SimilarityReview(ctx, c.File.ID, files[0].ID)
	if err != nil || reloaded.State != "rejected" || reloaded.Revision != 1 {
		t.Fatalf("reverse pair persistence: %+v %v", reloaded, err)
	}
	page, err = store.SimilarityCandidates(ctx, files[0].ID, "", 10)
	if err != nil || page.Candidates[0].Review.State != "rejected" {
		t.Fatalf("rejected state lost: %+v %v", page, err)
	}
	req.ExpectedRevision = review.Revision
	req.Decision = "accepted"
	review, err = store.SetSimilarityReview(ctx, req)
	if err != nil || review.State != "accepted" || review.Revision != 2 {
		t.Fatalf("accept: %+v %v", review, err)
	}
	// Any changed source observation invalidates descriptors and decisions,
	// even before the descriptor worker reaches this ID again.
	if _, err = store.db.ExecContext(ctx, `UPDATE file_observations SET sha256=? WHERE file_id=?`, strings.Repeat("a", 64), c.File.ID); err != nil {
		t.Fatal(err)
	}
	review, err = store.SimilarityReview(ctx, files[0].ID, c.File.ID)
	if err != nil || review.State != "stale" || review.Decision != "accepted" {
		t.Fatalf("stale review: %+v %v", review, err)
	}
	page, err = store.SimilarityCandidates(ctx, files[0].ID, "", 10)
	if err != nil || len(page.Candidates) != 3 {
		t.Fatalf("stale descriptor reused: %+v %v", page, err)
	}
	need, err := store.SimilaritySources(ctx, "", 10)
	if err != nil || len(need.Files) != 1 || need.Files[0].ID != c.File.ID {
		t.Fatalf("stale not queued: %+v %v", need, err)
	}
	old := SimilarityDescriptor{FileID: c.File.ID, Recipe: SimilarityRecipe, SourceRevision: c.CandidateRevision, Data: d.Encode(), Provenance: `{}`}
	if err := store.PutSimilarityDescriptor(ctx, old); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale write accepted: %v", err)
	}
	putSimilarity(t, store, need.Files[0].ObservedFile, d)
	page, err = store.SimilarityCandidates(ctx, files[0].ID, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, candidate := range page.Candidates {
		if candidate.File.ID == c.File.ID {
			found = true
			if candidate.Review.State != "stale" {
				t.Fatalf("reanalysis reused old decision: %+v", candidate.Review)
			}
		}
	}
	if !found {
		t.Fatal("refreshed candidate missing")
	}
	req.ExpectedRevision = 2
	if _, err = store.SetSimilarityReview(ctx, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("old evidence accepted: %v", err)
	}
}

func TestSimilarityCandidateBoundAndIndexes(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	fixture := newPairingFixture(t, store, "similarity-bound")
	d := similarityPixels(t, 0)
	// All descriptors share bands, the worst case for index selectivity.
	var files []ObservedFile
	for i := 0; i < 140; i++ {
		f := fixture.observe(t, fmt.Sprintf("bounded-%03d.jpg", i), pairingExtraction("jpeg"), nil)
		files = append(files, f)
		putSimilarity(t, store, f, d)
	}
	seen := map[ID]bool{}
	var cursor ID
	for pages := 0; pages < 30; pages++ {
		page, err := store.SimilarityCandidates(ctx, files[0].ID, cursor, 11)
		if err != nil {
			t.Fatal(err)
		}
		if page.Examined > 11 || page.Reranked > 11 || len(page.Candidates) > 11 {
			t.Fatalf("candidate bound: %+v", page)
		}
		for _, c := range page.Candidates {
			if seen[c.File.ID] {
				t.Fatalf("duplicate cursor candidate: %s", c.File.ID)
			}
			seen[c.File.ID] = true
		}
		cursor = page.NextCursor
		if !page.HasMore {
			break
		}
		if pages == 29 {
			t.Fatal("cursor did not terminate")
		}
	}
	if len(seen) != 139 {
		t.Fatalf("cursor lost eligible candidates: %d", len(seen))
	}
	maximum, err := store.SimilarityCandidates(ctx, files[0].ID, "", SimilarityMaxPage)
	if err != nil || maximum.Examined != SimilarityMaxPage || maximum.Reranked > SimilarityMaxPage || !maximum.HasMore {
		t.Fatalf("maximum retrieval budget: %+v %v", maximum, err)
	}
	if _, err := store.SimilarityCandidates(ctx, files[0].ID, "", SimilarityMaxPage+1); !errors.Is(err, ErrInvariant) {
		t.Fatalf("unbounded candidate request accepted: %v", err)
	}
	query, args := similarityBandQuery(d.Bands(), 0, 12)
	rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	seeks := 0
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, "SEARCH similarity_bands USING PRIMARY KEY") {
			seeks++
		}
		if strings.Contains(detail, "SCAN similarity_bands") {
			t.Fatalf("unindexed band scan: %s", detail)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	if seeks != 8 {
		t.Fatalf("expected eight bounded band seeks, got %d", seeks)
	}
	plan := `EXPLAIN QUERY PLAN SELECT ` + observedColumns + similarityJoins + ` WHERE f.id>? AND ` + similarityLive + ` AND NOT EXISTS(SELECT 1 FROM similarity_descriptors d WHERE d.file_id=f.id AND ` + similarityFresh + `) ORDER BY f.id LIMIT ?`
	rows, err = store.db.QueryContext(ctx, plan, 0, SimilarityRecipe, 10)
	if err != nil {
		t.Fatal(err)
	}
	sourceSeek, descriptorSeek := false, false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		sourceSeek = sourceSeek || strings.Contains(detail, "SEARCH f USING INTEGER PRIMARY KEY (rowid>?)")
		descriptorSeek = descriptorSeek || strings.Contains(detail, "SEARCH d USING INTEGER PRIMARY KEY")
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	if !sourceSeek || !descriptorSeek {
		t.Fatalf("source cursor/descriptors are not indexed: %t/%t", sourceSeek, descriptorSeek)
	}
}

func TestSimilarityEligibilityRecipeAndEvidence(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	fixture := newPairingFixture(t, store, "similarity-evidence")
	raw := fixture.observe(t, "camera.orf", pairingExtraction("orf"), nil)
	jpeg := fixture.observe(t, "camera.jpg", pairingExtraction("jpeg"), nil)
	d := similarityPixels(t, 0)
	putSimilarity(t, store, raw, d)
	putSimilarity(t, store, jpeg, d)
	page, err := store.SimilarityCandidates(ctx, raw.ID, "", 10)
	if err != nil || len(page.Candidates) != 1 {
		t.Fatalf("RAW/JPEG: %+v %v", page, err)
	}

	if !strings.Contains(strings.Join(page.Candidates[0].Evidence, ","), "raw_jpeg") {
		t.Fatalf("RAW/JPEG evidence absent: %+v", page)
	}
	for _, statement := range []string{
		`UPDATE file_instances SET revision=revision+1 WHERE id=?`,
		`UPDATE file_observations SET signature='{"Size":124}' WHERE file_id=?`,
		`UPDATE file_observations SET pipeline='changed-pipeline' WHERE file_id=?`,
		`UPDATE similarity_descriptors SET recipe='old-recipe' WHERE file_id=?`,
	} {
		if _, err := store.db.ExecContext(ctx, statement, raw.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SimilarityCandidates(ctx, raw.ID, "", 10); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale anchor reused for %s: %v", statement, err)
		}
		current, err := store.ObservedFile(ctx, raw.ID)
		if err != nil {
			t.Fatal(err)
		}
		putSimilarity(t, store, current, d)
	}
	if err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE authorized_roots SET active=0 WHERE root_id=?`, fixture.root.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sources, err := store.SimilaritySources(ctx, "", 10)
	if err != nil || len(sources.Files) != 0 {
		t.Fatalf("revoked source eligible: %+v %v", sources, err)
	}
	if _, err := store.SimilarityCandidates(ctx, raw.ID, "", 10); !errors.Is(err, ErrConflict) {
		t.Fatalf("revoked source candidates: %v", err)
	}
	for _, limit := range []int{0, SimilarityMaxPage + 1} {
		if _, err := store.SimilaritySources(ctx, "", limit); !errors.Is(err, ErrInvariant) {
			t.Fatalf("invalid limit accepted: %v", err)
		}
	}
}

func TestSimilarityRejectedReviewSurvivesRestartAndBecomesStale(t *testing.T) {
	ctx := context.Background()
	store, location := testStore(t)
	fixture := newPairingFixture(t, store, "similarity-restart")
	a := fixture.observe(t, "a.jpg", pairingExtraction("jpeg"), nil)
	b := fixture.observe(t, "b.jpg", pairingExtraction("jpeg"), nil)
	d := similarityPixels(t, 0)
	putSimilarity(t, store, a, d)
	putSimilarity(t, store, b, d)
	_, err := store.SetSimilarityReview(ctx, SimilarityReviewRequest{
		FileA: a.ID, FileB: b.ID, RevisionA: SimilaritySourceRevision(a), RevisionB: SimilaritySourceRevision(b), Decision: "rejected",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, location)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	review, err := reopened.SimilarityReview(ctx, a.ID, b.ID)
	if err != nil || review.State != "rejected" || review.Revision != 1 {
		t.Fatalf("rejected decision did not survive restart: %+v %v", review, err)
	}
	if _, err := reopened.db.ExecContext(ctx, `UPDATE similarity_descriptors SET recipe='previous-recipe' WHERE file_id=?`, b.ID); err != nil {
		t.Fatal(err)
	}
	review, err = reopened.SimilarityReview(ctx, a.ID, b.ID)
	if err != nil || review.State != "stale" || review.Decision != "rejected" {
		t.Fatalf("recipe mismatch did not stale persisted decision: %+v %v", review, err)
	}
	sources, err := reopened.SimilaritySources(ctx, "", 10)
	if err != nil || len(sources.Files) != 1 || sources.Files[0].ID != b.ID {
		t.Fatalf("recipe mismatch not queued for rebuilding: %+v %v", sources, err)
	}
	putSimilarity(t, reopened, b, d)
	if _, err := reopened.db.ExecContext(ctx, `UPDATE file_instances SET revision=revision+1 WHERE id=?`, b.ID); err != nil {
		t.Fatal(err)
	}
	review, err = reopened.SimilarityReview(ctx, a.ID, b.ID)
	if err != nil || review.State != "stale" || review.Decision != "rejected" {
		t.Fatalf("old rejected decision not stale: %+v %v", review, err)
	}
}

func TestSimilarityVersionEvidenceUsesCurrentGraph(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	fixture := newPairingFixture(t, store, "similarity-versions")
	a := fixture.observe(t, "a.jpg", pairingExtraction("jpeg"), nil)
	b := fixture.observe(t, "b.jpg", pairingExtraction("jpeg"), nil)
	d := similarityPixels(t, 0)
	putSimilarity(t, store, a, d)
	putSimilarity(t, store, b, d)
	var av, bv ID
	if err := store.db.QueryRowContext(ctx, `SELECT version_id FROM representations WHERE id=?`, a.RepresentationID).Scan(&av); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRowContext(ctx, `SELECT version_id FROM representations WHERE id=?`, b.RepresentationID).Scan(&bv); err != nil {
		t.Fatal(err)
	}
	err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `PRAGMA defer_foreign_keys=ON`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE photos SET preferred_version_id=NULL WHERE id=?`, b.PhotoID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET photo_id=? WHERE photo_id=?`, a.PhotoID, b.PhotoID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE photo_versions SET photo_id=?,number=2 WHERE id=?`, a.PhotoID, bv)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.SimilarityCandidates(ctx, a.ID, "", 10)
	if err != nil || len(page.Candidates) != 1 || !strings.Contains(strings.Join(page.Candidates[0].Evidence, ","), "same_photo_different_versions") {
		t.Fatalf("different-version evidence: %+v %v", page, err)
	}
	err = store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `PRAGMA defer_foreign_keys=ON`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE photo_versions SET preferred_representation_id=NULL WHERE id=?`, bv); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET version_id=? WHERE representation_id=?`, av, b.RepresentationID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE representations SET version_id=? WHERE id=?`, av, b.RepresentationID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err = store.SimilarityCandidates(ctx, a.ID, "", 10)
	if err != nil || len(page.Candidates) != 1 || !strings.Contains(strings.Join(page.Candidates[0].Evidence, ","), "same_version") {
		t.Fatalf("same-version evidence: %+v %v", page, err)
	}
}

func TestSimilarityConservativeEvidence(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	fixture := newPairingFixture(t, store, "similarity-conservative")
	base := fixture.observe(t, "base.jpg", pairingExtraction("jpeg"), nil)
	d := similarityPixels(t, 0)
	putSimilarity(t, store, base, d)
	resized := pairingExtraction("jpeg")
	resized.Width, resized.Height = 2000, 1500
	conflicting := resized
	conflicting.Metadata = json.RawMessage(strings.Replace(string(conflicting.Metadata), `"123"`, `"124"`, 1))
	raw := resized
	raw.Format = "orf"
	unknown := pairingExtraction("jpeg")
	unknown.Width, unknown.Height = 0, 0
	quietBurst := d
	quietBurst.RGB[0]++
	different := d
	for i := range different.RGB {
		different.RGB[i] = 255
	}
	cases := []struct {
		name     string
		x        Extraction
		pixels   similarity.Descriptor
		kind     string
		evidence string
	}{
		{"quiet-burst.jpg", pairingExtraction("jpeg"), quietBurst, "similar", "same_dimensions_recompression_or_burst"},
		{"resized.jpg", resized, d, "resized_recompressed", "different_source_dimensions"},
		{"resized-burst.jpg", conflicting, d, "similar", "different_embedded_capture_times"},
		{"raw.orf", raw, d, "similar", "raw_jpeg"},
		{"unknown-size.jpg", unknown, d, "similar", "source_dimensions_unavailable"},
		{"exact-copy.jpg", pairingExtraction("jpeg"), d, "similar", "matching_sha256"},
		{"unrelated-raw.orf", raw, different, "different", ""},
	}
	for _, tc := range cases {
		input := tc.x
		if input.Width == 0 {
			input = pairingExtraction("jpeg")
		}
		file := fixture.observe(t, tc.name, input, nil)
		if tc.name == "unknown-size.jpg" {
			data, err := json.Marshal(tc.x)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.ExecContext(ctx, `UPDATE file_observations SET extraction=? WHERE file_id=?`, string(data), file.ID); err != nil {
				t.Fatal(err)
			}
			file, err = store.ObservedFile(ctx, file.ID)
			if err != nil {
				t.Fatal(err)
			}
		}
		if tc.name == "exact-copy.jpg" {
			if _, err := store.db.ExecContext(ctx, `UPDATE file_observations SET sha256=? WHERE file_id=?`, base.SHA256, file.ID); err != nil {
				t.Fatal(err)
			}
			var err error
			file, err = store.ObservedFile(ctx, file.ID)
			if err != nil {
				t.Fatal(err)
			}
		}
		putSimilarity(t, store, file, tc.pixels)
	}
	page, err := store.SimilarityCandidates(ctx, base.ID, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	candidates := make(map[string]SimilarityCandidate)
	for _, candidate := range page.Candidates {
		candidates[candidate.File.RelativePath] = candidate
	}
	for _, tc := range cases {
		candidate, found := candidates[tc.name]
		if tc.kind == "different" {
			if found {
				t.Fatalf("RAW relationship promoted unrelated pixels: %+v", candidate)
			}
			continue
		}
		if !found || candidate.Match.Kind != tc.kind || !strings.Contains(strings.Join(candidate.Evidence, ","), tc.evidence) {
			t.Fatalf("%s evidence/classification: %+v", tc.name, candidate)
		}
		if tc.name == "quiet-burst.jpg" && (!candidate.Match.NearIdentical() || candidate.Match.PixelDistance == 0) {
			t.Fatalf("quiet burst is not measurably near-identical: %+v", candidate)
		}
		if tc.name == "exact-copy.jpg" && strings.Contains(strings.Join(candidate.Evidence, ","), "same_dimensions_recompression_or_burst") {
			t.Fatalf("matching SHA incorrectly reported ambiguous: %+v", candidate)
		}
	}
}

func TestSimilarityEmbeddedCapturePrecision(t *testing.T) {
	extraction := func(stamp, fraction, offset string) Extraction {
		tags := map[string]string{"IFD0/Exif:DateTimeOriginal": stamp}
		if fraction != "" {
			tags["IFD0/Exif:SubSecTimeOriginal"] = fraction
		}
		if offset != "" {
			tags["IFD0/Exif:OffsetTimeOriginal"] = offset
		}
		data, err := json.Marshal(struct {
			Tags map[string]string `json:"tags"`
		}{tags})
		if err != nil {
			t.Fatal(err)
		}
		return Extraction{Metadata: data}
	}
	tests := []struct {
		name      string
		a, b      Extraction
		different bool
	}{
		{"different-seconds", extraction("2020:01:02 03:04:05", "", ""), extraction("2020:01:02 03:04:06", "", ""), true},
		{"different-subseconds", extraction("2020:01:02 03:04:05", "123", "+01:00"), extraction("2020:01:02 03:04:05", "124", "+01:00"), true},
		{"fraction-trailing-zero", extraction("2020:01:02 03:04:05", "123", "+01:00"), extraction("2020:01:02 03:04:05", "1230", "+01:00"), false},
		{"coarser-precision", extraction("2020:01:02 03:04:05", "123", ""), extraction("2020:01:02 03:04:05", "", ""), false},
		{"same-instant-offsets", extraction("2020:01:02 03:04:05", "123", "+01:00"), extraction("2020:01:02 02:04:05", "123", "+00:00"), false},
		{"different-instants-offsets", extraction("2020:01:02 03:04:05", "123", "+01:00"), extraction("2020:01:02 03:04:05", "123", "+02:00"), true},
		{"missing-offset", extraction("2020:01:02 03:04:05", "", "+01:00"), extraction("2020:01:02 02:04:05", "", ""), false},
		{"malformed-date", extraction("not a date", "", ""), extraction("2020:01:02 03:04:05", "", ""), false},
		{"malformed-fraction", extraction("2020:01:02 03:04:05", "12x", ""), extraction("2020:01:02 03:04:05", "123", ""), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := similarityCaptureTimesDiffer(tc.a, tc.b); got != tc.different {
				t.Fatalf("different capture times=%t, want %t", got, tc.different)
			}
		})
	}
}

func TestSimilarityAcceptedReviewSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	store, location := testStore(t)
	fixture := newPairingFixture(t, store, "similarity-accepted-restart")
	a := fixture.observe(t, "a.jpg", pairingExtraction("jpeg"), nil)
	b := fixture.observe(t, "b.jpg", pairingExtraction("jpeg"), nil)
	d := similarityPixels(t, 0)
	putSimilarity(t, store, a, d)
	putSimilarity(t, store, b, d)
	_, err := store.SetSimilarityReview(ctx, SimilarityReviewRequest{
		FileA: a.ID, FileB: b.ID, RevisionA: SimilaritySourceRevision(a), RevisionB: SimilaritySourceRevision(b), Decision: "accepted",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, location)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	review, err := reopened.SimilarityReview(ctx, a.ID, b.ID)
	if err != nil || review.State != "accepted" || review.Decision != "accepted" || review.Revision != 1 {
		t.Fatalf("accepted decision did not survive reopening: %+v %v", review, err)
	}
	page, err := reopened.SimilarityCandidates(ctx, a.ID, "", 10)
	if err != nil || len(page.Candidates) != 1 || page.Candidates[0].Review.State != "accepted" {
		t.Fatalf("candidate lost persisted acceptance: %+v %v", page, err)
	}
}

func TestSimilarityClustersPageFiltersMetadataAndPrivacy(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)

	// Managed root with a resized_recompressed cluster under "2024/Trip/".
	managedRoot, err := store.AuthorizeRoot(ctx, source.Root{Path: "/synthetic-pairing-sim-managed", CaseSensitive: true, Identity: source.Identity{Device: 1, Inode: 21}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ConfigureRoot(ctx, managedRoot.ID, managedRoot.Revision, "managed", true); err != nil {
		t.Fatal(err)
	}
	managedRoot, err = store.AuthorizedRoot(ctx, managedRoot.ID)
	if err != nil {
		t.Fatal(err)
	}
	managedScanID, err := store.CreateScan(ctx, managedRoot, "pairing-scan-sim-managed", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BeginInventory(ctx, managedScanID); err != nil {
		t.Fatal(err)
	}
	managedRun, err := store.Scan(ctx, managedScanID)
	if err != nil {
		t.Fatal(err)
	}
	managedFixture := pairingFixture{store, managedRoot, managedRun}
	hiExt := pairingExtraction("jpeg")
	hiExt.Width, hiExt.Height = 4000, 3000
	loExt := pairingExtraction("jpeg")
	loExt.Width, loExt.Height = 1600, 1200

	hi := managedFixture.observe(t, "2024/Trip/high.jpg", hiExt, nil)
	lo := managedFixture.observe(t, "2024/Trip/low.jpg", loExt, nil)
	// Make hi/lo have distinct sizes and SHA-256 hashes (non-exact near-duplicates).
	if _, err := store.db.ExecContext(ctx, `UPDATE file_instances SET size_bytes=6000000 WHERE id=?`, hi.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE file_instances SET size_bytes=2000000 WHERE id=?`, lo.ID); err != nil {
		t.Fatal(err)
	}
	hi, _ = store.ObservedFile(ctx, hi.ID)
	lo, _ = store.ObservedFile(ctx, lo.ID)

	// Attach rich metadata (caption, tag, manual album, comment, GPS location) to hi.
	pHi, err := store.Photo(ctx, hi.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	desc := "Alpine summit"
	tags := []string{"mountains", "hiking"}
	lat, lon := 47.2692, 11.4041
	if err := store.EditMetadata(ctx, hi.PhotoID, pHi.Revision, MetadataEdit{
		Description: &desc,
		Tags:        &tags,
		Location:    &Location{Latitude: &lat, Longitude: &lon},
	}); err != nil {
		t.Fatal(err)
	}
	album, err := store.SaveAlbum(ctx, Album{Kind: "manual", Name: "Alps 2024"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EditAlbumMembers(ctx, album.ID, album.Revision, []ID{hi.PhotoID}, "add"); err != nil {
		t.Fatal(err)
	}
	pHi, _ = store.Photo(ctx, hi.PhotoID)
	if _, err := store.CreateComment(ctx, hi.PhotoID, pHi.Revision, CommentInput{Source: "Best frame", Readable: "Best frame", Format: "plain", Author: "owner"}); err != nil {
		t.Fatal(err)
	}

	dManaged := similarityPixels(t, 0)
	putSimilarity(t, store, hi, dManaged)
	putSimilarity(t, store, lo, dManaged)

	// Reference (unmanaged) root with a near_identical cluster under "Archive/".
	refFixture := newPairingFixture(t, store, "sim-unmanaged")
	refA := refFixture.observe(t, "Archive/a.jpg", pairingExtraction("jpeg"), nil)
	refB := refFixture.observe(t, "Archive/b.jpg", pairingExtraction("jpeg"), nil)
	if _, err := store.db.ExecContext(ctx, `UPDATE file_instances SET size_bytes=500000 WHERE id IN (?,?)`, refA.ID, refB.ID); err != nil {
		t.Fatal(err)
	}
	refA, _ = store.ObservedFile(ctx, refA.ID)
	refB, _ = store.ObservedFile(ctx, refB.ID)
	dRef := similarityPixels(t, 200)
	dRefNear := dRef
	dRefNear.RGB[0]++
	putSimilarity(t, store, refA, dRef)
	putSimilarity(t, store, refB, dRefNear)

	// Private cluster under managed root (must be hidden from non-owners).
	privHi := managedFixture.observe(t, "Private/p_hi.jpg", hiExt, nil)
	privLo := managedFixture.observe(t, "Private/p_lo.jpg", loExt, nil)
	p1, _ := store.Photo(ctx, privHi.PhotoID)
	p2, _ := store.Photo(ctx, privLo.PhotoID)
	if _, _, err := store.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{ID: p1.ID, Revision: p1.Revision}, {ID: p2.ID, Revision: p2.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	dPriv := similarityPixels(t, 100)
	privHi, _ = store.ObservedFile(ctx, privHi.ID)
	privLo, _ = store.ObservedFile(ctx, privLo.ID)
	putSimilarity(t, store, privHi, dPriv)
	putSimilarity(t, store, privLo, dPriv)

	rebuilt, err := store.RebuildSimilarityClusters(ctx)
	if err != nil || rebuilt != 3 {
		t.Fatalf("expected 3 clusters rebuilt, got %d err=%v", rebuilt, err)
	}

	// Owner sees all 3 clusters + accurate summary.
	all, summary, more, err := store.SimilarityClustersPage(ctx, SimilarityClusterQuery{Limit: 10})
	if err != nil || more || len(all) != 3 || summary.TotalClusters != 3 || summary.ResizedClusters != 2 || summary.NearIdenticalClusters != 1 || summary.ActionableManagedClusters != 2 {
		t.Fatalf("unexpected unfiltered owner cluster page: len=%d summary=%+v more=%v err=%v", len(all), summary, more, err)
	}

	// Kind filter: resized_recompressed only.
	resized, rSum, _, err := store.SimilarityClustersPage(ctx, SimilarityClusterQuery{Limit: 10, Kind: clusterKindResized})
	if err != nil || len(resized) != 2 || rSum.TotalClusters != 2 || rSum.NearIdenticalClusters != 0 {
		t.Fatalf("resized filter failed: len=%d sum=%+v err=%v", len(resized), rSum, err)
	}

	// ManagedOnly filter excludes Archive/ unmanaged cluster.
	managed, mSum, _, err := store.SimilarityClustersPage(ctx, SimilarityClusterQuery{Limit: 10, ManagedOnly: true})
	if err != nil || len(managed) != 2 || mSum.TotalClusters != 2 || mSum.ActionableManagedClusters != 2 {
		t.Fatalf("managedOnly filter failed: len=%d sum=%+v err=%v", len(managed), mSum, err)
	}

	// MinReclaimableBytes + PathPrefix filter isolates 2024/Trip cluster and verifies metadata enrichment.
	filtered, fSum, _, err := store.SimilarityClustersPage(ctx, SimilarityClusterQuery{Limit: 10, MinReclaimableBytes: 1_000_000, PathPrefix: "2024/Trip"})
	if err != nil || len(filtered) != 1 || fSum.TotalClusters != 1 || len(filtered[0].Members) != 2 {
		t.Fatalf("prefix+minBytes filter failed: len=%d sum=%+v err=%v", len(filtered), fSum, err)
	}
	hiMember := filtered[0].Members[0]
	if !hiMember.IsHighestRes || hiMember.TagCount != 2 || hiMember.AlbumCount != 1 || hiMember.CommentCount != 1 || !hiMember.HasLocation || !hiMember.HasDescription || hiMember.CaptureDate == "" {
		t.Fatalf("cluster member metadata enrichment incomplete: %+v", hiMember)
	}

	// Non-owner (viewer) must not see the private cluster in count or results.
	viewer := testPrincipal(t, store, "simviewer", "viewer")
	viewerCtx := privacyContext(viewer, ReadLibrary)
	viewerClusters, vSum, _, err := store.SimilarityClustersPage(viewerCtx, SimilarityClusterQuery{Limit: 10})
	if err != nil || len(viewerClusters) != 2 || vSum.TotalClusters != 2 {
		t.Fatalf("private cluster leaked to viewer: len=%d sum=%+v err=%v", len(viewerClusters), vSum, err)
	}

	// Invalid queries rejected with ErrInvariant.
	for _, bad := range []SimilarityClusterQuery{
		{Limit: 0},
		{Limit: maxSimilarityClusterLimit + 1},
		{Offset: -1, Limit: 10},
		{Limit: 10, Kind: "unknown"},
		{Limit: 10, MinReclaimableBytes: -1},
		{Limit: 10, PathPrefix: "../escape"},
	} {
		if _, _, _, err := store.SimilarityClustersPage(ctx, bad); !errors.Is(err, ErrInvariant) {
			t.Fatalf("invalid query %+v was not rejected with ErrInvariant: %v", bad, err)
		}
	}
}
