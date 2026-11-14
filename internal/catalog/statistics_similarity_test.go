package catalog

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func statisticsSimilarityFixture(t *testing.T) *Store {
	t.Helper()
	store := statisticsFixture(t)
	err := store.write(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			UPDATE file_observations SET extraction=json_object('format','jpeg','width',4000,'height',3000) WHERE file_id IN (1,2);
			UPDATE file_observations SET extraction=json_object('format','jpeg','width',1000,'height',750) WHERE file_id=3;
			UPDATE metadata_values SET value_json='{"original":"2021-01-01T00:30:00","local":"2021-01-01T00:30:00","precision":"second","offsetMinutes":120}' WHERE photo_id=1 AND field='capture_date';`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	pixels := similarityPixels(t, 0)
	for _, id := range []ID{"1", "2", "3"} {
		file, err := store.ObservedFile(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		putSimilarity(t, store, file, pixels)
	}
	return store
}

func TestStatisticsSimilarityDistinctParticipantsUTCYearsNoSavings(t *testing.T) {
	store := statisticsSimilarityFixture(t)
	snapshot := requireStatisticsReconcile(t, store)
	similar := statsMetric(t, snapshot, "similar_candidates", "")
	low := statsMetric(t, snapshot, "low_resolution_candidates", "")
	if similar.Photos != 2 || similar.Files != 3 || similar.Bytes != 250 || similar.UniqueBytes != 150 || similar.DuplicateGroups != 0 || similar.RedundantBytes != 0 {
		t.Fatal("incorrect deduplicated similarity participants", similar)
	}
	if low.Photos != 1 || low.Files != 1 || low.Bytes != 50 || low.RedundantBytes != 0 || low.DuplicateGroups != 0 {
		t.Fatal("incorrect smaller pixel-area participants", low)
	}
	if statsMetric(t, snapshot, "similar_candidates", "2020").Files != 1 || statsMetric(t, snapshot, "similar_candidates", "2021").Files != 2 {
		t.Fatal("similarity contributors do not use effective UTC years", snapshot.Years)
	}
	for _, category := range []string{"similar_candidates", "low_resolution_candidates"} {
		page, err := store.StatisticsRecords(context.Background(), StatisticsRecordsQuery{Category: category, Generation: snapshot.Generation, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, record := range page.Records {
			if record.Redundant || record.RedundantBytes != 0 || record.DuplicateGroups != 0 || record.Reason == "" {
				t.Fatal("similarity suggested byte savings or lacked an explanation", record)
			}
			if category == "low_resolution_candidates" && record.FileID != "3" {
				t.Fatal("larger or equal-resolution file incorrectly classified", record)
			}
		}
	}
	if err := store.write(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM metadata_values WHERE photo_id=2 AND field='capture_date'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	undated := requireStatisticsReconcile(t, store)
	if statsMetric(t, undated, "similar_candidates", "Unknown").Files != 2 || statsMetric(t, undated, "low_resolution_candidates", "Unknown").Files != 1 {
		t.Fatal("unknown-date candidate contributors did not reconcile", undated.Years)
	}
}

func TestStatisticsSimilarityReviewsFreshnessAndBoundedFailure(t *testing.T) {
	store := statisticsSimilarityFixture(t)
	ctx := context.Background()
	initial := requireStatisticsReconcile(t, store)
	err := store.read(ctx, func(ctx context.Context, db *sql.DB) error {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		return statisticsSimilarity(ctx, tx, []statisticsFile{{StatisticsRecord: StatisticsRecord{FileID: "1", Hash: "hash"}}, {StatisticsRecord: StatisticsRecord{FileID: "2", Hash: "hash"}}, {StatisticsRecord: StatisticsRecord{FileID: "3", Hash: "hash"}}}, 1)
	})
	if !errors.Is(err, ErrInvariant) {
		t.Fatal("bounded retrieval did not reject partial counts", err)
	}
	after, err := store.Statistics(ctx)
	if err != nil || after.Generation != initial.Generation {
		t.Fatal("failed candidate computation replaced a complete snapshot", after, err)
	}
	a, err := store.ObservedFile(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.ObservedFile(ctx, "3")
	if err != nil {
		t.Fatal(err)
	}
	review, err := store.SetSimilarityReview(ctx, SimilarityReviewRequest{FileA: a.ID, FileB: b.ID, RevisionA: SimilaritySourceRevision(a), RevisionB: SimilaritySourceRevision(b), Decision: "rejected"})
	if err != nil {
		t.Fatal(err)
	}
	stale, err := store.Statistics(ctx)
	if err != nil || !stale.Stale {
		t.Fatal("review was not durable statistics invalidation", stale, err)
	}
	if _, err := store.StatisticsRecords(ctx, StatisticsRecordsQuery{Category: "similar_candidates", Generation: initial.Generation, Limit: 100}); !errors.Is(err, ErrConflict) {
		t.Fatal("stale candidate generation accepted", err)
	}
	rejected := requireStatisticsReconcile(t, store)
	if statsMetric(t, rejected, "similar_candidates", "").Files != 2 {
		t.Fatal("rejected pair counted or remaining pair lost")
	}
	if _, err := store.SetSimilarityReview(ctx, SimilarityReviewRequest{FileA: a.ID, FileB: b.ID, RevisionA: SimilaritySourceRevision(a), RevisionB: SimilaritySourceRevision(b), Decision: "accepted", ExpectedRevision: review.Revision}); err != nil {
		t.Fatal(err)
	}
	if statsMetric(t, requireStatisticsReconcile(t, store), "similar_candidates", "").Files != 3 {
		t.Fatal("accepted current candidate did not return")
	}
	// Native extraction evidence can change without changing recorded bytes.
	if err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE file_observations SET extraction=json_set(extraction,'$.width',900) WHERE file_id=3`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The existing recipe omits extraction from descriptor freshness keys;
	// reranking therefore rereads current source dimensions coherently.
	changed := requireStatisticsReconcile(t, store)
	if statsMetric(t, changed, "low_resolution_candidates", "").Files != 1 {
		t.Fatal("changed native dimension evidence was not reevaluated")
	}
	if err := store.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE file_observations SET pipeline='new-render-pipeline' WHERE file_id=3`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	invalid := requireStatisticsReconcile(t, store)
	if statsMetric(t, invalid, "similar_candidates", "").Files != 0 || statsMetric(t, invalid, "low_resolution_candidates", "").Files != 0 {
		t.Fatal("stale descriptor or byte-identical-only pair entered candidate counts")
	}
}
