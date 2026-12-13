package statistics

import (
	"context"
	"image"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/similarity"
)

func TestServiceAutomaticSQLMaintenanceSimilarityEvidenceAndReview(t *testing.T) {
	store, service, owner, observed, _ := maintenanceFixture(t)
	pixels, err := similarity.FromImage(context.Background(), image.NewNRGBA(image.Rect(0, 0, 96, 64)))
	if err != nil {
		t.Fatal(err)
	}
	var sources []catalog.ObservedFile
	for _, id := range []catalog.ID{"1", "3"} {
		file, err := store.ObservedFile(owner, id)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, file)
		if err := store.PutSimilarityDescriptor(owner, catalog.SimilarityDescriptor{FileID: id, SourceRevision: catalog.SimilaritySourceRevision(file), Recipe: catalog.SimilarityRecipe, Data: pixels.Encode(), Provenance: `{}`}); err != nil {
			t.Fatal(err)
		}
	}
	out := maintenanceMatchesFullRebuild(t, store, service, observed)
	found := false
	for _, category := range out.Categories {
		if category.ID == "similar_candidates" {
			found = true
			if category.Files != 2 || category.Photos != 2 || category.RedundantBytes != 0 || category.DuplicateGroups != 0 {
				t.Fatal("descriptor evidence did not automatically converge", category)
			}
		}
	}
	if !found {
		t.Fatal("similar candidate category omitted")
	}
	if _, err := store.SetSimilarityReview(owner, catalog.SimilarityReviewRequest{FileA: "1", FileB: "3", RevisionA: catalog.SimilaritySourceRevision(sources[0]), RevisionB: catalog.SimilaritySourceRevision(sources[1]), Decision: "rejected"}); err != nil {
		t.Fatal(err)
	}
	out = maintenanceMatchesFullRebuild(t, store, service, observed)
	for _, category := range out.Categories {
		if category.ID == "similar_candidates" && category.Files != 0 {
			t.Fatal("durable rejected review did not automatically converge", category)
		}
	}
}
