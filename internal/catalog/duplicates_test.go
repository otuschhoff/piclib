package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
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
