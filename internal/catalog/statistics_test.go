package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func statisticsFixture(t *testing.T) *Store {
	t.Helper()
	s, _ := testStore(t)
	err := s.write(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO roots(id,path,kind,case_sensitive,normalization) VALUES(1,'/not-mounted/managed','managed',1,'NFC'),(2,'/not-mounted/unmanaged','reference',1,'NFC');
INSERT INTO authorized_roots(root_id,device,inode) VALUES(1,'1','1'),(2,'1','2');
INSERT INTO photos(id,description) VALUES(1,'First'),(2,'Second'),(3,'Unknown'),(4,'Offline'),(5,'Deleted');
INSERT INTO photo_versions(id,photo_id,number,title) SELECT id,id,1,description FROM photos;
INSERT INTO representations(id,version_id,role,format,width,height) SELECT id,id,'original','jpeg',10,10 FROM photos;
INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES
(1,1,1,'a.jpg','a.jpg','present',100,1),(2,2,2,'b.jpg','b.jpg','present',100,1),
(3,2,1,'c.jpg','c.jpg','present',50,1),(4,3,2,'d.jpg','d.jpg','missing',200,1),
(5,4,1,'e.jpg','e.jpg','offline',100,1),(6,1,2,'empty.jpg','empty.jpg','present',0,1),
(7,5,1,'deleted.jpg','deleted.jpg','present',999,1),(8,1,1,'retired.jpg','retired.jpg','retired',999,1);
INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction)
SELECT id,'1',cast(id AS TEXT),'1',json_object('Size',size_bytes,'Modified',modified_ns),printf('%064d',CASE WHEN id IN (1,2,5) THEN 1 ELSE 2 END),'fixture','{}'
FROM file_instances WHERE id IN (1,2,3,5);
INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES
(1,'capture_date','{"original":"2020","local":"2020","precision":"year"}','embedded','fixture','1',1),
(2,'capture_date','{"original":"2021","local":"2021","precision":"year"}','embedded','fixture','1',1),
(4,'capture_date','{"original":"2020","local":"2020","precision":"year"}','embedded','fixture','1',1);
UPDATE photos SET deleted=1 WHERE id=5;
INSERT INTO thumbnail_cache VALUES(printf('%064d',1),3,printf('%064d',1),'{}',1,'thumbnail');`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func statsMetric(t *testing.T, s StatisticsSnapshot, category, year string) StatisticsMetrics {
	t.Helper()
	categories := s.Categories
	if year != "" {
		categories = nil
		for _, y := range s.Years {
			if y.Year == year {
				categories = y.Categories
				break
			}
		}
	}
	for _, c := range categories {
		if c.ID == category {
			return c.StatisticsMetrics
		}
	}
	t.Fatalf("missing %s/%s", category, year)
	return StatisticsMetrics{}
}
func requireStatisticsReconcile(t *testing.T, s *Store) StatisticsSnapshot {
	t.Helper()
	if err := s.RebuildStatistics(context.Background(), true, nil); err != nil {
		t.Fatal(err)
	}
	out, err := s.Statistics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range out.Categories {
		var sum StatisticsMetrics
		for _, y := range out.Years {
			m := statsMetric(t, out, c.ID, y.Year)
			sum.Photos += m.Photos
			sum.Files += m.Files
			sum.Bytes += m.Bytes
			sum.UnknownSizes += m.UnknownSizes
			sum.Missing += m.Missing
			sum.Offline += m.Offline
			sum.UniqueBytes += m.UniqueBytes
			sum.DuplicateGroups += m.DuplicateGroups
			sum.RedundantBytes += m.RedundantBytes
		}
		if sum != c.StatisticsMetrics {
			t.Fatalf("%s years=%+v total=%+v", c.ID, sum, c.StatisticsMetrics)
		}
		for _, year := range append([]StatisticsYear{{Year: ""}}, out.Years...) {
			q := StatisticsRecordsQuery{Category: c.ID, Year: year.Year, Generation: out.Generation, Limit: 2}
			var total StatisticsMetrics
			photos := map[ID]bool{}
			for {
				page, err := s.StatisticsRecords(context.Background(), q)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range page.Records {
					total.Files++
					total.Bytes += f.Bytes
					total.UniqueBytes += f.UniqueBytes
					total.DuplicateGroups += f.DuplicateGroups
					total.RedundantBytes += f.RedundantBytes
					if f.Status == "missing" {
						total.Missing++
					}
					if f.Status == "offline" {
						total.Offline++
					}
					if f.UnknownSize {
						total.UnknownSizes++
					}
					photos[f.PhotoID] = true
				}
				if page.NextCursor == "" {
					break
				}
				q.Cursor = page.NextCursor
			}
			total.Photos = int64(len(photos))
			if want := statsMetric(t, out, c.ID, year.Year); total != want {
				t.Fatalf("records %s/%s=%+v want=%+v", c.ID, year.Year, total, want)
			}
		}
	}
	return out
}
func TestStatisticsExactFixtureAndYearContributors(t *testing.T) {
	s := statisticsFixture(t)
	out := requireStatisticsReconcile(t, s)
	for _, tt := range []struct {
		name, category, year string
		want                 StatisticsMetrics
	}{
		{"tracked", "tracked", "", StatisticsMetrics{Photos: 4, Files: 6, Bytes: 550, Missing: 1, Offline: 1, UniqueBytes: 150}},
		{"managed", "managed", "", StatisticsMetrics{Photos: 3, Files: 3, Bytes: 250, Offline: 1, UniqueBytes: 150}},
		{"unmanaged", "unmanaged", "", StatisticsMetrics{Photos: 3, Files: 3, Bytes: 300, Missing: 1, UniqueBytes: 100}},
		{"duplicates", "exact_duplicates", "", StatisticsMetrics{Photos: 3, Files: 3, Bytes: 300, Offline: 1, UniqueBytes: 100, DuplicateGroups: 1, RedundantBytes: 200}},
		{"keeper-year", "exact_duplicates", "2020", StatisticsMetrics{Photos: 2, Files: 2, Bytes: 200, Offline: 1, UniqueBytes: 100, DuplicateGroups: 1, RedundantBytes: 100}},
		{"nonkeeper-year", "exact_duplicates", "2021", StatisticsMetrics{Photos: 1, Files: 1, Bytes: 100, RedundantBytes: 100}},
		{"unknown", "tracked", "Unknown", StatisticsMetrics{Photos: 1, Files: 1, Bytes: 200, Missing: 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := statsMetric(t, out, tt.category, tt.year); got != tt.want {
				t.Fatalf("got %+v want %+v", got, tt.want)
			}
		})
	}
	if !out.Ready || out.Stale || out.Generation != 1 {
		t.Fatal(out)
	}
	if len(out.Auxiliary) != 1 || out.Auxiliary[0].Bytes != 3 {
		t.Fatal(out.Auxiliary)
	}
}
func TestStatisticsInvalidationCursorAndDurableSync(t *testing.T) {
	s := statisticsFixture(t)
	out := requireStatisticsReconcile(t, s)
	q := StatisticsRecordsQuery{Category: "tracked", Generation: out.Generation, Limit: 1}
	page, err := s.StatisticsRecords(context.Background(), q)
	if err != nil || page.NextCursor == "" {
		t.Fatal(page, err)
	}
	q.Cursor = page.NextCursor
	q.Category = "managed"
	if _, err := s.StatisticsRecords(context.Background(), q); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`INSERT INTO drive_records VALUES('account','account',1,'{"connected":true}',1)`)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := s.Statistics(context.Background())
	if err != nil || !stale.Stale || stale.SyncRevision == stale.CurrentSyncRevision || stale.Generation != out.Generation {
		t.Fatal(stale, err)
	}
	q.Cursor = ""
	q.Category = "tracked"
	if _, err := s.StatisticsRecords(context.Background(), q); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	next := requireStatisticsReconcile(t, s)
	if next.Generation != out.Generation+1 {
		t.Fatal(next.Generation)
	}
	if _, err := s.StatisticsRecords(context.Background(), q); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}
func TestStatisticsObservationInvalidationAndOverflowRetainSnapshot(t *testing.T) {
	s := statisticsFixture(t)
	initial := requireStatisticsReconcile(t, s)
	if _, err := s.db.Exec("UPDATE file_observations SET sha256=printf('%064d',3) WHERE file_id=2"); err != nil {
		t.Fatal(err)
	}
	out, err := s.Statistics(context.Background())
	if err != nil || !out.Stale || out.Generation != initial.Generation {
		t.Fatal(out, err)
	}
	rebuilt := requireStatisticsReconcile(t, s)
	if m := statsMetric(t, rebuilt, "exact_duplicates", ""); m.Files != 2 || m.RedundantBytes != 100 {
		t.Fatal(m)
	}
	if _, err := s.db.Exec("UPDATE file_instances SET size_bytes=9223372036854775807 WHERE id=4"); err != nil {
		t.Fatal(err)
	}
	if err := s.RebuildStatistics(context.Background(), true, nil); !errors.Is(err, ErrInvariant) {
		t.Fatal("overflow accepted", err)
	}
	out, err = s.Statistics(context.Background())
	if err != nil || !out.Stale || out.Generation != rebuilt.Generation || !reflect.DeepEqual(out.Categories, rebuilt.Categories) {
		t.Fatal("failed rebuild published partial or overflowed totals", out, err)
	}
}
func TestStatisticsConcurrentPublicationIsAtomic(t *testing.T) {
	s := statisticsFixture(t)
	initial := requireStatisticsReconcile(t, s)
	if err := s.write(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(9,1,2,'new.jpg','new.jpg','present',30,1)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				out, err := s.Statistics(context.Background())
				if err != nil {
					failures <- err
					return
				}
				m := out.Categories[0].StatisticsMetrics
				if out.Generation == initial.Generation && m.Files == 6 && m.Bytes == 550 {
					continue
				}
				if out.Generation == initial.Generation+1 && m.Files == 7 && m.Bytes == 580 {
					continue
				}
				failures <- fmt.Errorf("partial publication generation=%d files=%d bytes=%d", out.Generation, m.Files, m.Bytes)
				return
			}
		}()
	}
	if err := s.RebuildStatistics(context.Background(), true, nil); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
}
func TestStatisticsUsesTimelineUTCYearAndPartialPrecision(t *testing.T) {
	s := statisticsFixture(t)
	if err := s.write(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE metadata_values SET value_json='{"original":"2020-12-31T23:30:00-02:00","local":"2020-12-31T23:30:00","precision":"second","offsetMinutes":-120}' WHERE photo_id=1`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	out := requireStatisticsReconcile(t, s)
	if m := statsMetric(t, out, "exact_duplicates", "2021"); m.DuplicateGroups != 1 || m.UniqueBytes != 100 || m.RedundantBytes != 100 {
		t.Fatal("UTC keeper year or nonkeeper apportionment incorrect", m)
	}
	if m := statsMetric(t, out, "exact_duplicates", "2020"); m.DuplicateGroups != 0 || m.RedundantBytes != 100 {
		t.Fatal("partial precision year lost", m)
	}
}
func TestStatisticsEditScanGroupingMoveDateAndUndoRebuildEquality(t *testing.T) {
	s := statisticsFixture(t)
	initial := requireStatisticsReconcile(t, s)
	for _, tt := range []struct{ name, change, undo string }{
		{"description", `UPDATE photos SET description='Edited',revision=revision+1 WHERE id=1`, `UPDATE photos SET description='First',revision=revision+1 WHERE id=1`},
		{"scan-add", `INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(9,1,2,'new.jpg','new.jpg','present',30,1)`, `DELETE FROM file_instances WHERE id=9`},
		{"grouping", `UPDATE photo_versions SET photo_id=1,number=2 WHERE id=2`, `UPDATE photo_versions SET photo_id=2,number=1 WHERE id=2`},
		{"managed-move", `UPDATE file_instances SET root_id=2 WHERE id=3`, `UPDATE file_instances SET root_id=1 WHERE id=3`},
		{"date-correction", `UPDATE metadata_values SET value_json='{"original":"2022","local":"2022","precision":"year"}' WHERE photo_id=1`, `UPDATE metadata_values SET value_json='{"original":"2020","local":"2020","precision":"year"}' WHERE photo_id=1`},
		{"missing-resumed", `UPDATE file_instances SET status='present' WHERE id IN (4,5)`, `UPDATE file_instances SET status=CASE id WHEN 4 THEN 'missing' ELSE 'offline' END WHERE id IN (4,5)`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			exec := func(query string) {
				t.Helper()
				if err := s.write(context.Background(), func(ctx context.Context, tx *sql.Tx) error { _, err := tx.ExecContext(ctx, query); return err }); err != nil {
					t.Fatal(err)
				}
			}
			exec(tt.change)
			stale, err := s.Statistics(context.Background())
			if err != nil || !stale.Stale {
				t.Fatal(stale, err)
			}
			fresh := requireStatisticsReconcile(t, s)
			repeat := requireStatisticsReconcile(t, s)
			if !reflect.DeepEqual(fresh.Categories, repeat.Categories) || !reflect.DeepEqual(fresh.Years, repeat.Years) {
				t.Fatal("consecutive full rebuilds differ")
			}
			exec(tt.undo)
			restored := requireStatisticsReconcile(t, s)
			if !reflect.DeepEqual(initial.Categories, restored.Categories) || !reflect.DeepEqual(initial.Years, restored.Years) {
				t.Fatal("undo accounting differs")
			}
		})
	}
}
func TestStatisticsDriveDedupMetadataPartialFailureResume(t *testing.T) {
	s := statisticsFixture(t)
	sum := sha256.Sum256([]byte("{}"))
	emptyHash := hex.EncodeToString(sum[:])
	a, err := s.PrincipalByName(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithAuthority(context.Background(), Authority{Principal: a, Capability: AdminLibrary, Action: "statistics fixture"})
	writeRecord := func(kind, id string, data interface{}) {
		t.Helper()
		wire, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		var revision int64
		_ = s.db.QueryRow("SELECT revision FROM drive_records WHERE kind=? AND id=?", kind, id).Scan(&revision)
		if _, err := s.SaveDriveRecord(ctx, DriveRecord{Kind: kind, ID: id, Revision: revision, Data: wire}); err != nil {
			t.Fatal(err)
		}
	}
	writeRecord("account", "account", struct {
		Connected bool `json:"connected"`
	}{true})
	sel := statisticsSelection{ID: "first", RootID: "1", Enabled: true, OriginalMetadataConsent: true, RootRevision: 1, VerifiedAt: "2026-11-14T07:00:00Z", Baselines: map[string]statisticsSyncBaseline{}}
	sel.Baselines["a"] = statisticsSyncBaseline{File: "1", Path: "a.jpg", Hash: fmt.Sprintf("%064d", 1), MetadataHash: emptyHash}
	sel.Baselines["c"] = statisticsSyncBaseline{File: "3", Path: "c.jpg", Hash: fmt.Sprintf("%064d", 2), MetadataHash: emptyHash}
	writeRecord("selection", sel.ID, sel)
	out := requireStatisticsReconcile(t, s)
	if m := statsMetric(t, out, "drive_selected", ""); m.Files != 3 || m.Bytes != 250 {
		t.Fatal(m)
	}
	if m := statsMetric(t, out, "drive_verified", ""); m.Files != 2 || m.Bytes != 150 {
		t.Fatal(m)
	}
	sel.ID = "second"
	sel.Subpath = "a.jpg"
	sel.Baselines = nil
	writeRecord("selection", sel.ID, sel)
	out = requireStatisticsReconcile(t, s)
	if m := statsMetric(t, out, "drive_selected", ""); m.Files != 3 {
		t.Fatal("selection double counted", m)
	}
	if m := statsMetric(t, out, "drive_verified", ""); m.Files != 1 || m.Bytes != 50 {
		t.Fatal("multiple destinations incorrectly verified", m)
	}
	sel.Enabled = false
	writeRecord("selection", sel.ID, sel)
	plan := map[string]interface{}{"selectionId": "first", "state": "failed", "error": "private path must not escape", "Entries": []interface{}{map[string]interface{}{"path": "a.jpg", "classification": "local_added", "localFile": map[string]string{"ID": "1"}}}}
	writeRecord("plan", "plan", plan)
	out = requireStatisticsReconcile(t, s)
	if m := statsMetric(t, out, "drive_failed", ""); m.Files != 1 || m.Bytes != 100 {
		t.Fatal(m)
	}
	plan["state"] = "conflicted"
	delete(plan, "error")
	writeRecord("plan", "plan", plan)
	out = requireStatisticsReconcile(t, s)
	if m := statsMetric(t, out, "drive_conflicted", ""); m.Files != 1 {
		t.Fatal(m)
	}
	plan["state"] = "verified"
	writeRecord("plan", "plan", plan)
	out = requireStatisticsReconcile(t, s)
	if m := statsMetric(t, out, "drive_verified", ""); m.Files != 2 {
		t.Fatal(m)
	}
	// Required approved comment metadata changing invalidates only this file.
	var original statisticsSelection
	rows, err := s.DriveRecords(ctx, "selection")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID == "first" {
			if err = json.Unmarshal(r.Data, &original); err != nil {
				t.Fatal(err)
			}
		}
	}
	original.Comments = true
	writeRecord("selection", "first", original)
	if _, err := s.CreateComment(ctx, "1", 1, CommentInput{Source: "changed", Readable: "changed", Format: "plain", Author: "owner"}); err != nil {
		t.Fatal(err)
	}
	out = requireStatisticsReconcile(t, s)
	if m := statsMetric(t, out, "drive_verified", ""); m.Files != 1 || m.Bytes != 50 {
		t.Fatal("required metadata divergence missed", m)
	}
	wire, _ := json.Marshal(out)
	if strings.Contains(string(wire), "private path") {
		t.Fatal("private sync errors leaked")
	}
}
func TestStatisticsReadRolesAndRebuildOwnership(t *testing.T) {
	s := statisticsFixture(t)
	requireStatisticsReconcile(t, s)
	for _, role := range []string{"viewer", "editor"} {
		t.Run(role, func(t *testing.T) {
			p := testPrincipal(t, s, "stats-"+role, role)
			ctx := WithAuthority(context.Background(), Authority{Principal: p, Capability: ReadLibrary})
			if _, err := s.Statistics(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := s.QueueStatisticsRebuild(ctx); !errors.Is(err, ErrForbidden) {
				t.Fatal(err)
			}
			if err := s.RebuildStatistics(ctx, true, nil); !errors.Is(err, ErrForbidden) {
				t.Fatal(err)
			}
		})
	}
}
func TestStatisticsRestoreDiscardsProjectionAndPendingBinding(t *testing.T) {
	s := statisticsFixture(t)
	requireStatisticsReconcile(t, s)
	if _, err := s.QueueStatisticsRebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.PrepareRestoredSnapshot(context.Background(), HighWater{}); err != nil {
		t.Fatal(err)
	}
	out, err := s.Statistics(context.Background())
	if err != nil || out.Ready || out.Generation != 0 || out.JobID != "" || out.Rebuilding {
		t.Fatal("restored obsolete accounting or a pending owner job", out, err)
	}
	var records int
	if err := s.db.QueryRow("SELECT count(*) FROM statistics_files").Scan(&records); err != nil || records != 0 {
		t.Fatal(records, err)
	}
}
