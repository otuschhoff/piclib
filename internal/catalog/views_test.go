package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func putViewMetadata(t *testing.T, s *Store, photo ID, field, value, ref string) {
	t.Helper()
	p, err := s.Photo(context.Background(), photo)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.PutMetadata(context.Background(), p.Revision, Metadata{Subject: Subject{Photo: photo}, Field: field, Value: json.RawMessage(value), SourceKind: "embedded", SourceRef: ref, SourceRevision: "1", Accepted: true})
	if err != nil {
		t.Fatal(err)
	}
}
func TestTimelineUTCPrecisionConflictAndPolicyRefresh(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	a, _, _, _, _ := testGraph(t, s)
	putViewMetadata(t, s, a.ID, "capture_date", `{"original":"camera","local":"2024-01-01T00:15:00","precision":"second","offsetMinutes":120}`, "camera")
	q := BrowseQuery{Sort: "date", Direction: "asc", Limit: 200}
	page, err := s.Browse(ctx, q)
	if err != nil || page.Items[0].View.Bucket != "2023-12-31" || page.Items[0].View.DateState != "utc" {
		t.Fatalf("UTC rollover: %+v %v", page, err)
	}
	partial, err := s.CreatePhoto(ctx, "month only")
	if err != nil {
		t.Fatal(err)
	}
	putViewMetadata(t, s, partial.ID, "capture_date", `{"original":"2024-02","local":"2024-02","precision":"month"}`, "camera")
	unknown, err := s.CreatePhoto(ctx, "no capture date")
	if err != nil {
		t.Fatal(err)
	}
	groups, err := s.ViewGroups(ctx, q, "timeline", "day", "")
	if err != nil || len(groups.Groups) != 3 {
		t.Fatal(groups, err)
	}
	q.Bucket = "2024-02"
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 1 || page.Items[0].View.Bucket != "2024-02" || page.Items[0].View.DateState != "partial" {
		t.Fatal("invented partial day", page, err)
	}
	q.Bucket = "unknown"
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 1 || page.Items[0].Photo != unknown.ID {
		t.Fatal(page, err)
	}
	putViewMetadata(t, s, unknown.ID, "capture_date", `{"original":"local","local":"2024-06-02T00:30","precision":"minute"}`, "camera")
	q.Bucket = ""
	page, err = s.Browse(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	oldClock := page.Revision
	info, err := s.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTimezone(ctx, info.Revision, "America/New_York"); err != nil {
		t.Fatal(err)
	}
	q.Bucket = "2024-06-02"
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 1 || page.Items[0].View.DateKey != "2024-06-02T04:30:00.000000000Z" {
		t.Fatal("zone projection not refreshed", page, err)
	}
	q.Revision = oldClock
	if _, err := s.Browse(ctx, q); !errors.Is(err, ErrStaleCursor) {
		t.Fatal("timezone failed to invalidate windows", err)
	}
	q.Revision = 0
	putViewMetadata(t, s, unknown.ID, "capture_date", `{"original":"DST","local":"2024-11-03T01:30","precision":"minute","zone":"America/New_York"}`, "camera")
	q.Bucket = "unresolved"
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 1 || page.Items[0].View.DateKey != "" {
		t.Fatal("guessed ambiguous DST", page, err)
	}
	putViewMetadata(t, s, a.ID, "capture_date", `{"original":"other","local":"1999","precision":"year"}`, "competing-camera")
	q.Bucket = "conflict"
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 1 {
		t.Fatal("conflict was guessed", page, err)
	}
}
func TestPlacesDatelineMissingAmbiguousAndSharedFilters(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	for _, item := range []struct{ name, value string }{{"west", `{"latitude":10,"longitude":179,"place":"Pacific holiday"}`}, {"east", `{"latitude":11,"longitude":-179}`}, {"zero", `{"latitude":0,"longitude":0}`}, {"missing", `{"latitude":null,"longitude":null}`}} {
		p, err := s.CreatePhoto(ctx, item.name)
		if err != nil {
			t.Fatal(err)
		}
		putViewMetadata(t, s, p.ID, "location", item.value, "camera")
	}
	q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 200, Bounds: &Bounds{South: 0, West: 170, North: 20, East: -170}}
	page, err := s.Browse(ctx, q)
	if err != nil || page.Total != 2 {
		t.Fatal("date-line bounds", page, err)
	}
	q.Search = "west"
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 1 {
		t.Fatal("combined search/bounds", page, err)
	}
	q.Search = ""
	q.Bounds = nil
	q.Place = "holiday"
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 1 || page.Items[0].View.Place != "Pacific holiday" {
		t.Fatal(page, err)
	}
	q.Place = ""
	q.NoLocation = true
	page, err = s.Browse(ctx, q)
	if err != nil || page.Total != 1 || page.Items[0].Description != "missing" {
		t.Fatal("null GPS invented a point", page, err)
	}
	q.NoLocation = false
	groups, err := s.ViewGroups(ctx, q, "places", "month", "")
	if err != nil || len(groups.Groups) != 4 {
		t.Fatal("offline clusters", groups, err)
	}
	rows, err := s.db.Query(`EXPLAIN QUERY PLAN SELECT photo_id FROM photo_views WHERE location_state='located' AND latitude BETWEEN 1 AND 20 AND longitude BETWEEN 0 AND 180`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plan := ""
	for rows.Next() {
		var a, b, c int
		var detail string
		if err := rows.Scan(&a, &b, &c, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail
	}
	if err := rows.Err(); err != nil || !strings.Contains(plan, "view_spatial") {
		t.Fatal("spatial index unused", plan, err)
	}
}
func TestPhase14MigrationBackfillsEffectiveViews(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(root, "catalog.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, migrationNames[:10]); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO photos(id,description) VALUES(1,'Legacy');
INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(1,'capture_date','{"original":"old","local":"2022-01-01T00:10:00","precision":"second","offsetMinutes":60}','embedded','old','1',1)`)
	if err != nil {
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
	page, err := s.Browse(ctx, BrowseQuery{Sort: "date", Direction: "asc", Limit: 20, Bucket: "2021-12-31"})
	if err != nil || page.Total != 1 {
		t.Fatal("migration lost effective source metadata", page, err)
	}
}
