package catalog

import (
	"context"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/geometry"
)

func TestTimelineFractionalSecondsSortChronologically(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	a, err := s.CreatePhoto(ctx, "whole second")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreatePhoto(ctx, "later fraction")
	if err != nil {
		t.Fatal(err)
	}
	putViewMetadata(t, s, a.ID, "capture_date", `{"original":"whole","local":"2024-01-01T00:00:00","precision":"second","offsetMinutes":0}`, "camera")
	putViewMetadata(t, s, b.ID, "capture_date", `{"original":"fraction","local":"2024-01-01T00:00:00.1","precision":"subsecond","offsetMinutes":0}`, "camera")
	page, err := s.Browse(ctx, BrowseQuery{Sort: "date", Direction: "asc", Limit: 20})
	if err != nil || page.Items[0].Photo != a.ID {
		t.Fatal("lexical fractional seconds reversed time", page, err)
	}
}

func TestMapCellEdgesMatchClusterCounts(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	for _, location := range []string{`{"latitude":0,"longitude":0}`, `{"latitude":10,"longitude":10}`, `{"latitude":90,"longitude":180}`, `{"latitude":80,"longitude":170}`} {
		p, err := s.CreatePhoto(ctx, "edge")
		if err != nil {
			t.Fatal(err)
		}
		putViewMetadata(t, s, p.ID, "location", location, "camera")
	}
	q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 20}
	groups, err := s.ViewGroups(ctx, q, "places", "day", "")
	if err != nil {
		t.Fatal(err)
	}
	var seen int64
	for _, group := range groups.Groups {
		q.Cell = group.Key
		page, err := s.Browse(ctx, q)
		if err != nil || int64(page.Total) != group.Count {
			t.Fatal("cluster and linked grid disagree at an edge", group, page, err)
		}
		seen += group.Count
	}
	if seen != 4 {
		t.Fatal("map cells lost or duplicated polar/edge points", seen)
	}
}

func TestTimelinePartialGroupsMatchTheirLinkedGrid(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	for _, value := range []string{
		`{"original":"year","local":"2024","precision":"year"}`,
		`{"original":"month","local":"2024-02","precision":"month"}`,
		`{"original":"day","local":"2024-02-01","precision":"day"}`,
		`{"original":"instant","local":"2024-02-01T12:00","precision":"minute","offsetMinutes":0}`,
	} {
		photo, err := s.CreatePhoto(ctx, "partial fixture")
		if err != nil {
			t.Fatal(err)
		}
		putViewMetadata(t, s, photo.ID, "capture_date", value, "camera")
	}
	for _, level := range []string{"year", "month", "day"} {
		q := BrowseQuery{Sort: "date", Direction: "asc", Limit: 20}
		groups, err := s.ViewGroups(ctx, q, "timeline", level, "")
		if err != nil {
			t.Fatal(err)
		}
		var count int64
		for _, group := range groups.Groups {
			q.Bucket = group.Key
			page, err := s.Browse(ctx, q)
			if err != nil || int64(page.Total) != group.Count {
				t.Fatal("partial precision selected additional dates", level, group, page, err)
			}
			count += group.Count
		}
		if count != 4 {
			t.Fatal("precision grouping omitted records", level, groups)
		}
	}
}

func TestGlobalAndSmartAlbumSearchIncludeUTCPlacesAndPeople(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	photo, _, representation, _, file := testGraph(t, s)
	if _, err := s.CreatePhoto(ctx, "HarborX100wrong AdaX100wrong"); err != nil {
		t.Fatal(err)
	}
	putViewMetadata(t, s, photo.ID, "capture_date", `{"original":"camera","local":"2024-01-01T00:15","precision":"minute","offsetMinutes":120}`, "camera")
	putViewMetadata(t, s, photo.ID, "location", `{"latitude":0,"longitude":0,"place":"Harbor_100%"}`, "camera")
	person := createTestPerson(t, s, "Ada_100%")
	input := FaceInput{Face: Face{Representation: representation.ID, File: file.ID, SourceRevision: strings.Repeat("a", 64), Person: person.ID, State: "confirmed", Region: geometry.Rect{X: .1, Y: .1, W: .2, H: .2}, Basis: "representation_preview", Provenance: `{"orientationKnown":false}`}}
	if _, err := s.SaveFace(ctx, input, "save"); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"2023-12-31", "Harbor_100%", "Ada_100%"} {
		page, err := s.Browse(ctx, BrowseQuery{Search: query, Sort: "added", Direction: "asc", Limit: 20})
		if err != nil || page.Total != 1 || page.Items[0].Photo != photo.ID {
			t.Fatal("search omitted derived metadata or people", query, page, err)
		}
		album, err := s.SaveAlbum(ctx, Album{Kind: "smart", Name: query, Rule: SmartRule{Search: query}}, 0)
		if err != nil {
			t.Fatal(err)
		}
		page, err = s.Browse(ctx, BrowseQuery{Album: album.ID, Sort: "added", Direction: "asc", Limit: 20})
		if err != nil || page.Total != 1 {
			t.Fatal("smart album search differs from global search", query, page, err)
		}
	}
	for _, query := range []string{"HarborZ100", "AdaZ100"} {
		page, err := s.Browse(ctx, BrowseQuery{Search: query, Sort: "added", Direction: "asc", Limit: 20})
		if err != nil || page.Total != 0 {
			t.Fatal("search treated literal punctuation as a wildcard", query, page, err)
		}
	}
}

func TestFacesFollowVersionsThroughGroupingAndRestore(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	a, av, _, _, _ := testGraph(t, s)
	b, _, br, _, bf := testGraph(t, s)
	in := FaceInput{Face: Face{Representation: br.ID, File: bf.ID, SourceRevision: strings.Repeat("a", 64), State: "unknown", Region: geometry.Rect{X: .1, Y: .1, W: .2, H: .2}, Basis: "representation_preview", Provenance: `{"orientationKnown":false}`}}
	if _, err := s.SaveFace(ctx, in, "save"); err != nil {
		t.Fatal(err)
	}
	group, err := s.GroupPhotos(ctx, GroupInput{Photos: []ID{a.ID, b.ID}, Retained: a.ID, Preferred: av.ID, MetadataPhoto: a.ID, ExpectedCatalogRevision: currentClock(t, s), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	faces, err := s.Faces(ctx, a.ID)
	if err != nil || len(faces) != 1 || faces[0].Representation != br.ID {
		t.Fatal("group detached region from its representation", faces, err)
	}
	if _, err := s.UndoGroup(ctx, group.ID); err != nil {
		t.Fatal(err)
	}
	faces, err = s.Faces(ctx, b.ID)
	if err != nil || len(faces) != 1 || faces[0].Representation != br.ID {
		t.Fatal("group undo lost region", faces, err)
	}
	faces, err = s.Faces(ctx, a.ID)
	if err != nil || len(faces) != 0 {
		t.Fatal("region leaked across restored identities", faces, err)
	}
}
