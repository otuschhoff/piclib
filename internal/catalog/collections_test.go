package catalog

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestCollectionReviewPersistsAndChangedEvidenceRequiresReview(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	root, err := s.AuthorizeRoot(ctx, source.Root{Path: t.TempDir(), CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.CreateScan(ctx, root, uuid.NewString(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginInventory(ctx, job); err != nil {
		t.Fatal(err)
	}
	run, err := s.Scan(ctx, job)
	if err != nil {
		t.Fatal(err)
	}
	evidence := source.Collection{Path: "Takeout/Google Photos", Type: "google_photos_takeout", Classifier: source.CollectionClassifier, Evidence: "verified signature", Fingerprint: fmt.Sprintf("%x", sha256.Sum256([]byte("fixture")))}
	if err := s.ObserveCollection(ctx, run, evidence); err != nil {
		t.Fatal(err)
	}
	all, err := s.Collections(ctx)
	if err != nil || len(all) != 1 || all[0].State != "review_required" {
		t.Fatal(all, err)
	}
	scope := all[0]
	if err := s.ReviewCollection(ctx, scope.ID, scope.Fingerprint, scope.Revision); err != nil {
		t.Fatal(err)
	}
	if err := s.ReviewCollection(ctx, scope.ID, scope.Fingerprint, scope.Revision); err == nil {
		t.Fatal("stale review revision accepted")
	}
	if err := s.ObserveCollection(ctx, run, evidence); err != nil {
		t.Fatal(err)
	}
	same, err := s.Collection(ctx, scope.ID)
	if err != nil || same.Namespace != scope.Namespace || same.State != "reviewed" {
		t.Fatal("resumed discovery lost review/namespace", same, err)
	}
	evidence.Fingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte("changed")))
	if err := s.ObserveCollection(ctx, run, evidence); err != nil {
		t.Fatal(err)
	}
	changed, err := s.Collection(ctx, scope.ID)
	if err != nil || changed.Namespace != scope.Namespace || changed.State != "review_required" {
		t.Fatal(changed, err)
	}
	run.Epoch++
	if err := s.FinishCollectionInventory(ctx, run); err != nil {
		t.Fatal(err)
	}
	missing, err := s.Collection(ctx, scope.ID)
	if err != nil || missing.State != "missing" {
		t.Fatal(missing, err)
	}
	if err := s.ReviewCollection(ctx, missing.ID, missing.Fingerprint, missing.Revision); err == nil {
		t.Fatal("missing collection approved")
	}
}
