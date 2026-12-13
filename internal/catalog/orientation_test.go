package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestRotateFileScopesCopiesAndPreservesSource(t *testing.T) {
	s, library := testStore(t)
	ctx := t.Context()
	photo, _, rep, root, first := testGraph(t, s)
	if _, err := s.AuthorizeRoot(ctx, source.Root{Path: root.Path, CaseSensitive: root.CaseSensitive, Identity: source.Identity{Device: 1, Inode: 2}}); err != nil {
		t.Fatal(err)
	}
	original := thumbnailObservation(t, s, first)
	currentRep, err := s.Representation(ctx, rep.ID)
	if err != nil {
		t.Fatal(err)
	}
	copyFile, err := s.AddFile(ctx, rep.ID, currentRep.Revision, FileInstance{RootID: root.ID, RelativePath: "copy.jpg", Status: "present", SizeBytes: 1234})
	if err != nil {
		t.Fatal(err)
	}
	copyBefore := thumbnailObservation(t, s, copyFile)
	_, _, _, _, otherFile := testGraph(t, s)
	otherBefore := thumbnailObservation(t, s, otherFile)
	p, err := s.Photo(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	oldRevision := ThumbnailSourceRevision(original)
	if err := s.RotateFile(ctx, first.ID, p.Revision, oldRevision, true); err != nil {
		t.Fatal(err)
	}
	rotated, err := s.ObservedFile(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.Orientation != 6 || rotated.SHA256 != original.SHA256 || rotated.Signature != original.Signature || ThumbnailSourceRevision(rotated) == oldRevision {
		t.Fatal("rotation did not preserve source identity or invalidate derivative identity", rotated)
	}
	if err := s.RotateFile(ctx, first.ID, p.Revision, oldRevision, true); !errors.Is(err, ErrConflict) {
		t.Fatal("stale edit was accepted", err)
	}
	copyAfter, err := s.ObservedFile(ctx, copyFile.ID)
	if err != nil || copyAfter.Orientation != 6 || copyAfter.Signature != copyBefore.Signature || copyAfter.Revision <= copyBefore.Revision {
		t.Fatal("physical copies did not share the representation rotation", copyAfter, err)
	}
	otherAfter, err := s.ObservedFile(ctx, otherFile.ID)
	if err != nil || otherAfter.Orientation != 0 || otherAfter.Revision != otherBefore.Revision {
		t.Fatal("rotation leaked to an unrelated representation", otherAfter, err)
	}
	page, err := s.Browse(ctx, BrowseQuery{Sort: "name", Direction: "asc", Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range page.Items {
		if item.Photo == photo.ID && ThumbnailSourceRevision(item.Observed) != ThumbnailSourceRevision(rotated) {
			t.Fatal("browse used the pre-rotation derivative identity", item.Observed)
		}
	}
	candidates, _, err := s.ThumbnailCandidates(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, candidate := range candidates {
		if candidate.FileID == first.ID {
			found = candidate.Revision == ThumbnailSourceRevision(rotated)
		}
	}
	if !found {
		t.Fatal("idle thumbnail discovery did not discover the rotated derivative")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	durable, err := reopened.ObservedFile(ctx, first.ID)
	if err != nil || durable.Orientation != 6 || ThumbnailSourceRevision(durable) != ThumbnailSourceRevision(rotated) {
		t.Fatal("rotation or derivative identity did not survive restart", durable, err)
	}
}

func TestRotateFileComposesAllExifOrientations(t *testing.T) {
	next := []int{6, 7, 8, 5, 2, 3, 4, 1}
	for orientation := 1; orientation <= 8; orientation++ {
		t.Run(fmt.Sprint(orientation), func(t *testing.T) {
			s, _ := testStore(t)
			ctx := t.Context()
			photo, _, _, _, file := testGraph(t, s)
			observed := thumbnailObservation(t, s, file)
			observed.Extraction.Metadata = json.RawMessage(fmt.Sprintf(`{"orientation":%d}`, orientation))
			extraction, err := json.Marshal(observed.Extraction)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.ExecContext(ctx, "UPDATE file_observations SET extraction=? WHERE file_id=?", string(extraction), file.ID); err != nil {
				t.Fatal(err)
			}
			for index, clockwise := range []bool{true, false, false, false, false, false} {
				current, err := s.ObservedFile(ctx, file.ID)
				if err != nil {
					t.Fatal(err)
				}
				p, err := s.Photo(ctx, photo.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.RotateFile(ctx, file.ID, p.Revision, ThumbnailSourceRevision(current), clockwise); err != nil {
					t.Fatal(err)
				}
				current, err = s.ObservedFile(ctx, file.ID)
				if err != nil {
					t.Fatal(err)
				}
				want := orientation
				if index == 0 {
					want = next[orientation-1]
				} else if index > 1 {
					for range (index - 1) % 4 {
						for range 3 {
							want = next[want-1]
						}
					}
				}
				if current.Orientation != want {
					t.Fatalf("step %d: orientation=%d want %d", index, current.Orientation, want)
				}
			}
		})
	}
}

func TestRotationInvalidatesAIWithoutLosingManualFaces(t *testing.T) {
	s, _ := testStore(t)
	photo, _, analysis := aiFixture(t, s)
	aiEnable(t, s, &analysis, true)
	aiCommit(t, s, analysis)
	aiPage(t, s, analysis.Model, 1)
	file, err := s.ObservedFile(t.Context(), analysis.File)
	if err != nil {
		t.Fatal(err)
	}
	current, err := s.Photo(t.Context(), photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RotateFile(t.Context(), file.ID, current.Revision, ThumbnailSourceRevision(file), true); err != nil {
		t.Fatal(err)
	}
	aiPage(t, s, analysis.Model, 0)
	if err := s.CommitAIAnalysis(context.Background(), analysis); !errors.Is(err, ErrConflict) {
		t.Fatal("old analysis republished after rotation", err)
	}
	var faces, embeddings int
	if err := s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM faces").Scan(&faces); err != nil || faces != 1 {
		t.Fatal("rotation discarded manual-owned face history", faces, err)
	}
	if err := s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM ai_faces WHERE embedding IS NOT NULL").Scan(&embeddings); err != nil || embeddings != 0 {
		t.Fatal("rotation retained a vector for obsolete pixels", embeddings, err)
	}
}
