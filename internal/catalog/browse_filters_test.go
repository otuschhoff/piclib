package catalog

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/geometry"
)

func TestBrowseRadiusGreatCircleAndSQLiteMath(t *testing.T) {
	s, _ := testStore(t)
	var haversine float64
	if err := s.db.QueryRow(`SELECT 2*atan2(sqrt(pow(sin(radians(1)/2),2)),sqrt(1-pow(sin(radians(1)/2),2)))*6371.0088`).Scan(&haversine); err != nil || math.Abs(haversine-111.1950802335329) > 1e-9 {
		t.Fatalf("actual SQLite math support: %g %v", haversine, err)
	}
	for _, entry := range []struct {
		name string
		lat  float64
		lon  float64
	}{
		{"center", 0, 0}, {"within", 0, .7}, {"bbox diagonal outside", .7, .7},
		{"dateline", 0, -179.8}, {"north pole neighbor", 89.8, 180}, {"south pole neighbor", -89.8, 180},
	} {
		p, err := s.CreatePhoto(t.Context(), entry.name)
		if err != nil {
			t.Fatal(err)
		}
		putViewMetadata(t, s, p.ID, "location", fmt.Sprintf(`{"latitude":%g,"longitude":%g}`, entry.lat, entry.lon), "camera")
	}
	for _, entry := range []struct {
		name string
		near Near
		want int
	}{
		{"exact not bbox", Near{0, 0, 100}, 2},
		{"dateline crossing", Near{0, 179.8, 50}, 1},
		{"north pole", Near{90, 0, 30}, 1},
		{"south pole", Near{-90, 0, 30}, 1},
		{"whole earth", Near{0, 0, math.Pi * earthRadiusKm}, 6},
	} {
		t.Run(entry.name, func(t *testing.T) {
			for _, coalesce := range []bool{false, true} {
				q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 200, Near: &entry.near, Coalesce: coalesce}
				page, err := s.Browse(t.Context(), q)
				if err != nil || page.Total != entry.want || len(page.Items) != entry.want {
					t.Fatalf("coalesce=%v: %+v %v", coalesce, page, err)
				}
				groups, err := s.ViewGroups(t.Context(), q, "places", "month", "")
				count := int64(0)
				for _, g := range groups.Groups {
					count += g.Count
				}
				if err != nil || count != int64(entry.want) {
					t.Fatalf("groups disagree: %+v %v", groups, err)
				}
			}
		})
	}
}

func TestBrowseInclusiveUTCDateRangeExcludesPartial(t *testing.T) {
	s, _ := testStore(t)
	for _, entry := range []struct {
		name, local, precision string
		offset                 int
	}{
		{"start", "2024-02-29T00:00:00", "second", 0},
		{"last nanosecond", "2024-02-29T23:59:59.999999999", "subsecond", 0},
		{"next day", "2024-03-01T00:00:00", "second", 0},
		{"offset resolves into day", "2024-03-01T00:30:00", "second", 120},
		{"partial year", "2024", "year", 0},
		{"partial month", "2024-02", "month", 0},
		{"partial day", "2024-02-29", "day", 0},
	} {
		p, err := s.CreatePhoto(t.Context(), entry.name)
		if err != nil {
			t.Fatal(err)
		}
		putViewMetadata(t, s, p.ID, "capture_date", fmt.Sprintf(`{"original":"fixture","local":%q,"precision":%q,"offsetMinutes":%d}`, entry.local, entry.precision, entry.offset), "camera")
	}
	for _, entry := range []struct {
		name, from, to string
		want           int
	}{
		{"both inclusive", "2024-02-29", "2024-02-29", 3},
		{"upper only", "", "2024-02-29", 3},
		{"lower only", "2024-03-01", "", 1},
		{"no date filter preserves partial", "", "", 7},
	} {
		t.Run(entry.name, func(t *testing.T) {
			q := BrowseQuery{Sort: "date", Direction: "asc", Limit: 200, DateFrom: entry.from, DateTo: entry.to, Coalesce: true}
			page, err := s.Browse(t.Context(), q)
			if err != nil || page.Total != entry.want {
				t.Fatalf("%+v %v", page, err)
			}
			groups, err := s.ViewGroups(t.Context(), q, "timeline", "day", "")
			count := int64(0)
			for _, g := range groups.Groups {
				count += g.Count
			}
			if err != nil || count != int64(entry.want) {
				t.Fatal(groups, err)
			}
		})
	}
}

func TestBrowseMultiPeopleAlbumsCombinationsAndPrivacy(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	f := newPairingFixture(t, s, "unified")
	date := "2020-01-02T03:04:05Z"
	raw := f.observe(t, "folder/pair.ORF", variantExtraction(t, "orf", date), nil)
	jpeg := f.observe(t, "folder/pair.jpg", variantExtraction(t, "jpeg", date), nil)
	other := f.observe(t, "folder/unrelated.jpg", variantExtraction(t, "jpeg", date), nil)
	a, b := createTestPerson(t, s, "Ada"), createTestPerson(t, s, "Grace")
	for _, entry := range []struct {
		file   ObservedFile
		person string
		x      float64
	}{{raw, a.ID, .1}, {raw, b.ID, .5}, {jpeg, a.ID, .1}, {other, b.ID, .1}} {
		if _, err := s.SaveFace(ctx, FaceInput{Face: Face{
			Representation: entry.file.RepresentationID, File: entry.file.ID, SourceRevision: strings.Repeat("a", 64),
			Person: entry.person, State: "confirmed", Region: geometry.Rect{X: entry.x, Y: .1, W: .2, H: .2},
			Basis: "upright_full", Provenance: `{"orientation":1,"cropMappingKnown":true}`,
		}}, "save"); err != nil {
			t.Fatal(err)
		}
	}
	manual := func(name string, ids ...ID) Album {
		t.Helper()
		album, err := s.SaveAlbum(ctx, Album{Kind: "manual", Name: name}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.EditAlbumMembers(ctx, album.ID, album.Revision, ids, "add"); err != nil {
			t.Fatal(err)
		}
		return album
	}
	first := manual("pair", raw.PhotoID, jpeg.PhotoID)
	second := manual("raw and other", raw.PhotoID, other.PhotoID)
	smart, err := s.SaveAlbum(ctx, Album{Kind: "smart", Name: "smart year", Rule: SmartRule{Year: "2020", Search: "pair"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := s.SaveAlbum(ctx, Album{Kind: "folder", Name: "not an album"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	editTagLabelsForTest(t, s, raw.PhotoID, []string{"shared", "raw-only"})
	editTagLabelsForTest(t, s, jpeg.PhotoID, []string{"shared"})
	sharedTag := tagByLabelForTest(t, s, "shared")
	rawTag := tagByLabelForTest(t, s, "raw-only")
	excluded, err := s.CreateTag(ctx, "not-assigned")
	if err != nil {
		t.Fatal(err)
	}
	putViewMetadata(t, s, raw.PhotoID, "location", `{"latitude":0,"longitude":179.9}`, "camera")
	putViewMetadata(t, s, jpeg.PhotoID, "location", `{"latitude":0,"longitude":179.9}`, "camera")
	for _, entry := range []struct {
		name string
		q    BrowseQuery
		want int
	}{
		{"people all", BrowseQuery{PersonAll: []string{a.ID, b.ID}}, 1},
		{"people any", BrowseQuery{PersonAny: []string{a.ID, b.ID}}, 2},
		{"both people sets", BrowseQuery{PersonAll: []string{a.ID}, PersonAny: []string{b.ID}}, 1},
		{"albums all", BrowseQuery{AlbumAll: []ID{first.ID, second.ID}}, 1},
		{"albums any", BrowseQuery{AlbumAny: []ID{first.ID, second.ID}}, 2},
		{"manual and smart", BrowseQuery{AlbumAll: []ID{first.ID, smart.ID}}, 1},
		{"smart or manual", BrowseQuery{AlbumAny: []ID{smart.ID, second.ID}}, 2},
		{"album sets coexist", BrowseQuery{AlbumAll: []ID{first.ID}, AlbumAny: []ID{second.ID}}, 1},
		{"all categories", BrowseQuery{AlbumAll: []ID{first.ID, smart.ID}, PersonAll: []string{a.ID}, PersonAny: []string{b.ID}, Name: "pair", DateFrom: "2020-01-02", DateTo: "2020-01-02", Root: f.root.ID,
			Near: &Near{0, -179.9, 30}, TagAll: []ID{sharedTag.ID}, TagAny: []ID{rawTag.ID}, TagExclude: []ID{excluded.ID}}, 1},
		{"root smart", BrowseQuery{AlbumAll: []ID{smart.ID}, Root: f.root.ID}, 1},
		{"root multi album", BrowseQuery{AlbumAll: []ID{first.ID, smart.ID}, Root: f.root.ID}, 1},
		{"root multiple people", BrowseQuery{PersonAll: []string{a.ID}, PersonAny: []string{b.ID}, Root: f.root.ID}, 1},
		{"smart and multiple people", BrowseQuery{AlbumAll: []ID{first.ID, smart.ID}, PersonAll: []string{a.ID}, PersonAny: []string{b.ID}, Root: f.root.ID}, 1},
		{"smart and dates", BrowseQuery{AlbumAll: []ID{first.ID, smart.ID}, DateFrom: "2020-01-02", DateTo: "2020-01-02", Root: f.root.ID}, 1},
		{"basename not directory", BrowseQuery{Name: "folder"}, 0},
		{"literal percent", BrowseQuery{Name: "%"}, 0},
		{"filename extension", BrowseQuery{Name: ".ORF"}, 1},
	} {
		t.Run(entry.name, func(t *testing.T) {
			q := entry.q
			q.Sort, q.Direction, q.Limit, q.Coalesce = "added", "asc", 200, true
			page, err := s.Browse(ctx, q)
			if err != nil || page.Total != entry.want || len(page.Items) != entry.want {
				t.Fatalf("%+v %v", page, err)
			}
			physicalTotal := page.Total
			for _, item := range page.Items {
				if item.Coalesced {
					physicalTotal++
				}
			}
			q.Coalesce = false
			physical, err := s.Browse(ctx, q)
			if err != nil || physical.Total != physicalTotal {
				t.Fatalf("physical filters disagree: %+v %v", physical, err)
			}
			q.Coalesce = true
			groups, err := s.ViewGroups(ctx, q, "timeline", "day", "")
			var total int64
			for _, group := range groups.Groups {
				total += group.Count
			}
			if err != nil || total != int64(entry.want) {
				t.Fatal(groups, err)
			}
			if entry.want == 1 && len(page.Items[0].Variants) != 2 {
				t.Fatal("filter lost independent paired variant", page)
			}
		})
	}
	for _, entry := range []struct {
		name string
		ids  []ID
		err  error
	}{{"missing album", []ID{"999999"}, ErrNotFound}, {"folder rejected", []ID{folder.ID}, ErrInvariant}} {
		t.Run(entry.name, func(t *testing.T) {
			for _, all := range []bool{false, true} {
				q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 200}
				if all {
					q.AlbumAll = entry.ids
				} else {
					q.AlbumAny = entry.ids
				}
				if _, err := s.Browse(ctx, q); !errors.Is(err, entry.err) {
					t.Fatal("invalid album filter", err)
				}
			}
		})
	}
	photo, err := s.Photo(ctx, raw.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{ID: photo.ID, Revision: photo.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	reader := testPrincipal(t, s, "unifiedreader", "viewer")
	scoped := privacyContext(reader, ReadLibrary)
	for _, q := range []BrowseQuery{
		{PersonAll: []string{a.ID, b.ID}},
		{AlbumAll: []ID{first.ID, second.ID}},
		{Name: ".ORF"},
		{DateFrom: "2020-01-02", DateTo: "2020-01-02", Near: &Near{0, -179.9, 30}},
	} {
		q.Sort, q.Direction, q.Limit, q.Coalesce = "added", "asc", 200, true
		page, err := s.Browse(scoped, q)
		if err != nil || page.Total != 0 {
			t.Fatalf("private filter leaked: %+v %v", page, err)
		}
		groups, err := s.ViewGroups(scoped, q, "timeline", "day", "")
		if err != nil || len(groups.Groups) != 0 {
			t.Fatalf("private grouping leaked: %+v %v", groups, err)
		}
	}
}

func TestBrowseUnifiedFilterValidation(t *testing.T) {
	for _, entry := range []struct {
		name string
		q    BrowseQuery
	}{
		{"invalid leap day", BrowseQuery{DateFrom: "2023-02-29"}},
		{"not padded", BrowseQuery{DateTo: "2024-2-29"}},
		{"year zero", BrowseQuery{DateFrom: "0000-01-01"}},
		{"date time", BrowseQuery{DateFrom: "2024-01-01T00:00:00Z"}},
		{"reversed dates", BrowseQuery{DateFrom: "2024-02-01", DateTo: "2024-01-31"}},
		{"duplicate album", BrowseQuery{AlbumAll: []ID{"1", "1"}}},
		{"bad album", BrowseQuery{AlbumAny: []ID{"01"}}},
		{"bad uuid", BrowseQuery{PersonAny: []string{"not-a-uuid"}}},
		{"noncanonical uuid", BrowseQuery{PersonAny: []string{"AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA"}}},
		{"duplicate person", BrowseQuery{PersonAll: []string{"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}}},
		{"too many albums", BrowseQuery{AlbumAny: make([]ID, 101)}},
		{"too many people", BrowseQuery{PersonAll: make([]string, 101)}},
		{"invalid name", BrowseQuery{Name: "\x00"}},
		{"nonfinite radius", BrowseQuery{Near: &Near{0, 0, math.Inf(1)}}},
		{"nan center", BrowseQuery{Near: &Near{math.NaN(), 0, 1}}},
		{"zero radius", BrowseQuery{Near: &Near{0, 0, 0}}},
		{"negative radius", BrowseQuery{Near: &Near{0, 0, -1}}},
		{"excess radius", BrowseQuery{Near: &Near{0, 0, 21000}}},
		{"invalid latitude", BrowseQuery{Near: &Near{91, 0, 1}}},
		{"invalid longitude", BrowseQuery{Near: &Near{0, -181, 1}}},
		{"no location conflict", BrowseQuery{Near: &Near{0, 0, 1}, NoLocation: true}},
	} {
		t.Run(entry.name, func(t *testing.T) {
			q := entry.q
			q.Sort, q.Direction, q.Limit = "added", "asc", 200
			if err := q.Validate(); err == nil {
				t.Fatal("invalid query accepted", q)
			}
		})
	}
}

func TestBrowseAlbumSelectionBounds(t *testing.T) {
	s, _ := testStore(t)
	f := newPairingFixture(t, s, "album-bound")
	photo := f.observe(t, "pair.jpg", variantExtraction(t, "jpeg", "2020-01-02T03:04:05Z"), nil)
	var manualIDs, smartIDs []ID
	for i := 0; i < 100; i++ {
		a, err := s.SaveAlbum(t.Context(), Album{Kind: "manual", Name: fmt.Sprintf("manual %03d", i)}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.EditAlbumMembers(t.Context(), a.ID, a.Revision, []ID{photo.PhotoID}, "add"); err != nil {
			t.Fatal(err)
		}
		manualIDs = append(manualIDs, a.ID)
	}
	rating := 0
	for i := 0; i < 9; i++ {
		a, err := s.SaveAlbum(t.Context(), Album{Kind: "smart", Name: fmt.Sprintf("smart %02d", i), Rule: SmartRule{Search: "pair", Year: "2020", Format: "jpeg", MinRating: &rating}}, 0)
		if err != nil {
			t.Fatal(err)
		}
		smartIDs = append(smartIDs, a.ID)
	}
	for _, entry := range []struct {
		name string
		q    BrowseQuery
		want int
	}{
		{"100 manual all", BrowseQuery{AlbumAll: manualIDs}, 1},
		{"100 manual any", BrowseQuery{AlbumAny: manualIDs}, 1},
		{"8 smart all", BrowseQuery{AlbumAll: smartIDs[:8]}, 0},
		{"8 smart any", BrowseQuery{AlbumAny: smartIDs[:8]}, 0},
		{"8 smart combined", BrowseQuery{AlbumAll: smartIDs[:8], Album: manualIDs[0], Search: "pair", Name: "pair", Root: f.root.ID,
			PersonAll: []string{"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}, PersonAny: []string{"bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"},
			DateFrom: "2020-01-02", DateTo: "2020-01-02", Near: &Near{0, 0, 10}, TagAny: []ID{"1"}, TagAll: []ID{"2"}, TagExclude: []ID{"3"}}, 0},
	} {
		t.Run(entry.name, func(t *testing.T) {
			q := entry.q
			q.Sort, q.Direction, q.Limit, q.Coalesce = "added", "asc", 200, true
			page, err := s.Browse(t.Context(), q)
			if err != nil || page.Total != entry.want {
				t.Fatal(page, err)
			}
		})
	}
	q := BrowseQuery{AlbumAll: smartIDs, Sort: "added", Direction: "asc", Limit: 200}
	if _, err := s.Browse(t.Context(), q); !errors.Is(err, ErrInvariant) {
		t.Fatal("excess smart albums not rejected explicitly", err)
	}
}
