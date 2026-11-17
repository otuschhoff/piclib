package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func variantExtraction(t *testing.T, format, date string) Extraction {
	t.Helper()
	x := Extraction{Format: format, Width: 4000, Height: 3000, Metadata: json.RawMessage(`{"tags":{}}`)}
	if date == "" {
		return x
	}
	instant, err := time.Parse(time.RFC3339Nano, date)
	if err != nil {
		t.Fatal(err)
	}
	x.Metadata, err = json.Marshal(map[string]any{"tags": map[string]string{
		"IFD0/Exif:DateTimeOriginal":   instant.Format("2006:01:02 15:04:05"),
		"IFD0/Exif:SubSecTimeOriginal": instant.Format(".000000000")[1:],
		"IFD0/Exif:OffsetTimeOriginal": instant.Format("-07:00"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestBrowseVariantsCaptureEvidence(t *testing.T) {
	for _, tt := range []struct {
		name, jpegDate, rawDate string
		group                   bool
	}{
		{"same instant", "2020-01-02T03:04:05Z", "2020-01-02T03:04:05Z", true},
		{"just below five seconds", "2020-01-02T03:04:05Z", "2020-01-02T03:04:09.999999999Z", true},
		{"earlier just below five seconds", "2020-01-02T03:04:09.999999999Z", "2020-01-02T03:04:05Z", true},
		{"exactly five seconds", "2020-01-02T03:04:05Z", "2020-01-02T03:04:10Z", false},
		{"earlier exactly five seconds", "2020-01-02T03:04:10Z", "2020-01-02T03:04:05Z", false},
		{"above five seconds", "2020-01-02T03:04:05Z", "2020-01-02T03:04:10.000000001Z", false},
		{"different offsets", "2020-01-02T04:04:05+01:00", "2020-01-02T03:04:06Z", true},
		{"pre epoch bucket boundary", "1969-12-31T23:59:55.000000001Z", "1970-01-01T00:00:00Z", true},
		{"no JPEG time", "", "2020-01-02T03:04:05Z", false},
		{"no RAW time", "2020-01-02T03:04:05Z", "", false},
		{"neither time", "", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store, _ := testStore(t)
			a, b := newPairingFixture(t, store, "display-a"), newPairingFixture(t, store, "display-b")
			jpeg := a.observe(t, "one/IMG_123.JpEg", variantExtraction(t, "jpeg", tt.jpegDate), nil)
			raw := b.observe(t, "another/IMG_123.ORF", variantExtraction(t, "orf", tt.rawDate), nil)
			q := BrowseQuery{Sort: "name", Direction: "asc", Limit: 200, Coalesce: true}
			page, err := store.Browse(t.Context(), q)
			want := 2
			if tt.group {
				want = 1
			}
			if err != nil || page.Total != want || len(page.Items) != want {
				t.Fatalf("capture grouping: total=%d items=%+v err=%v", page.Total, page.Items, err)
			}
			if tt.group {
				item := page.Items[0]
				if item.Photo != jpeg.PhotoID || item.File == nil || *item.File != jpeg.ID || !item.Coalesced || len(item.Variants) != 2 || item.Variants[1].Photo != raw.PhotoID {
					t.Fatalf("JPEG default and independent variants: %+v", item)
				}
			}
			q.Coalesce = false
			physical, err := store.Browse(t.Context(), q)
			if err != nil || physical.Total != 2 {
				t.Fatalf("physical browse changed: %+v %v", physical, err)
			}
		})
	}
}

func TestBrowseVariantsFiltersPaginationAndUnpair(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	a, b := newPairingFixture(t, store, "display-a"), newPairingFixture(t, store, "display-b")
	date := "2020-01-02T03:04:05Z"
	raw := a.observe(t, "a/pair.ORF", variantExtraction(t, "orf", date), nil)
	jpeg := b.observe(t, "b/pair.jpg", variantExtraction(t, "jpeg", date), nil)
	other := a.observe(t, "c/unrelated.jpg", variantExtraction(t, "jpeg", date), nil)
	q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 1, Coalesce: true}
	page, err := store.Browse(ctx, q)
	if err != nil || page.Total != 2 || len(page.Items) != 1 || page.Items[0].Photo != jpeg.PhotoID || !page.Items[0].Coalesced {
		t.Fatalf("group before page boundary: %+v %v", page, err)
	}
	q.Offset = 1
	next, err := store.Browse(ctx, q)
	if err != nil || next.Total != 2 || len(next.Items) != 1 || next.Items[0].Photo != other.PhotoID {
		t.Fatalf("second tile: %+v %v", next, err)
	}
	q.Offset = 2
	empty, err := store.Browse(ctx, q)
	if err != nil || empty.Total != 2 || len(empty.Items) != 0 {
		t.Fatalf("empty page retains grouped count: %+v %v", empty, err)
	}
	q.Offset = 0
	for _, tt := range []struct {
		name string
		q    BrowseQuery
		id   ID
	}{
		{"format", BrowseQuery{Format: "orf"}, raw.PhotoID},
		{"root", BrowseQuery{Root: a.root.ID, Search: "pair"}, raw.PhotoID},
		{"search", BrowseQuery{Search: ".ORF"}, raw.PhotoID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			filter := tt.q
			filter.Sort, filter.Direction, filter.Limit, filter.Coalesce = "added", "asc", 200, true
			result, err := store.Browse(ctx, filter)
			if err != nil || result.Total != 1 || len(result.Items) != 1 || result.Items[0].Photo != tt.id || result.Items[0].Coalesced || len(result.Items[0].Variants) != 2 {
				t.Fatalf("filter preserves matching standalone member and available variants: %+v %v", result, err)
			}
		})
	}
	groups, err := store.ViewGroups(ctx, q, "timeline", "month", "")
	if err != nil || len(groups.Groups) != 1 || groups.Groups[0].Count != 2 {
		t.Fatalf("navigator agrees with display count: %+v %v", groups, err)
	}
	for _, tt := range []struct {
		name    string
		rule    SmartRule
		members []ID
		total   int
		sort    string
	}{
		{"manual pair", SmartRule{}, []ID{raw.PhotoID, jpeg.PhotoID}, 1, "album"},
		{"manual RAW only", SmartRule{}, []ID{raw.PhotoID}, 1, "album"},
		{"smart year", SmartRule{Year: "2020"}, nil, 2, "date"},
		{"smart search", SmartRule{Search: ".ORF"}, nil, 1, "date"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			kind := "smart"
			if tt.members != nil {
				kind = "manual"
			}
			album, err := store.SaveAlbum(ctx, Album{Kind: kind, Name: tt.name, Rule: tt.rule}, 0)
			if err != nil {
				t.Fatal(err)
			}
			if tt.members != nil {
				if err := store.EditAlbumMembers(ctx, album.ID, album.Revision, tt.members, "add"); err != nil {
					t.Fatal(err)
				}
			}
			filter := BrowseQuery{Album: album.ID, Sort: tt.sort, Direction: "asc", Limit: 200, Coalesce: true}
			result, err := store.Browse(ctx, filter)
			if err != nil || result.Total != tt.total || len(result.Items) != tt.total {
				t.Fatalf("album display filtering/order: %+v %v", result, err)
			}
		})
	}
	pair, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision)
	if err != nil {
		t.Fatal(err)
	}
	q.Revision = page.Revision
	if _, err := store.Browse(ctx, q); !errors.Is(err, ErrStaleCursor) {
		t.Fatalf("association mutation requires fresh page: %v", err)
	}
	q.Revision = 0
	if err := store.Unpair(ctx, pair.ID, pair.Revision); err != nil {
		t.Fatal(err)
	}
	separate, err := store.Browse(ctx, q)
	if err != nil || separate.Total != 3 || separate.Items[0].Coalesced || len(separate.Items[0].Variants) != 0 {
		t.Fatalf("explicit unpair suppresses display association: %+v %v", separate, err)
	}
}

func TestBrowseVariantsAcrossPhysicalPageBoundary(t *testing.T) {
	store, _ := testStore(t)
	a, b := newPairingFixture(t, store, "display-a"), newPairingFixture(t, store, "display-b")
	date := "2020-01-02T03:04:05Z"
	jpeg := a.observe(t, "pair.jpg", variantExtraction(t, "jpeg", date), nil)
	for range 199 {
		if _, err := store.CreatePhoto(t.Context(), "Unbacked intervening photo"); err != nil {
			t.Fatal(err)
		}
	}
	raw := b.observe(t, "pair.ORF", variantExtraction(t, "orf", date), nil)
	q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 200, Offset: 200}
	physical, err := store.Browse(t.Context(), q)
	if err != nil || physical.Total != 201 || len(physical.Items) != 1 || physical.Items[0].Photo != raw.PhotoID {
		t.Fatalf("physical second page fixture: %+v %v", physical, err)
	}
	q.Offset, q.Coalesce = 0, true
	grouped, err := store.Browse(t.Context(), q)
	if err != nil || grouped.Total != 200 || len(grouped.Items) != 200 || grouped.Items[0].Photo != jpeg.PhotoID || len(grouped.Items[0].Variants) != 2 {
		t.Fatalf("cross-page display association: count=%d length=%d err=%v", grouped.Total, len(grouped.Items), err)
	}
	q.Offset = 200
	next, err := store.Browse(t.Context(), q)
	if err != nil || next.Total != 200 || len(next.Items) != 0 {
		t.Fatalf("phantom second display page: %+v %v", next, err)
	}
}

func TestBrowseVariantsChangedEvidence(t *testing.T) {
	for _, action := range []string{"deleted", "retired", "revoked", "missing", "partial", "different date", "different basename"} {
		t.Run(action, func(t *testing.T) {
			store, _ := testStore(t)
			a, b := newPairingFixture(t, store, "display-a"), newPairingFixture(t, store, "display-b")
			date := "2020-01-02T03:04:05Z"
			a.observe(t, "one/pair.jpg", variantExtraction(t, "jpeg", date), nil)
			raw := b.observe(t, "another/pair.ORF", variantExtraction(t, "orf", date), nil)
			q := BrowseQuery{Sort: "date", Direction: "desc", Limit: 200, Coalesce: true}
			before, err := store.Browse(t.Context(), q)
			if err != nil || before.Total != 1 || !before.Items[0].Coalesced {
				t.Fatalf("initial pair: %+v %v", before, err)
			}
			want := 2
			switch action {
			case "deleted":
				want = 1
				err = store.DeletePhoto(t.Context(), raw.PhotoID, 1)
			case "retired":
				err = store.RetireFile(t.Context(), raw.ID, raw.Revision)
			case "revoked":
				err = store.RevokeRoot(t.Context(), b.root.ID, b.root.Revision)
			case "missing":
				_, err = store.db.ExecContext(t.Context(), "UPDATE file_instances SET status='missing' WHERE id=?", raw.ID)
			case "different basename":
				_, err = store.db.ExecContext(t.Context(), "UPDATE file_instances SET relative_path='different.ORF' WHERE id=?", raw.ID)
			default:
				value := `{"original":"2020-01-03T03:04:05","local":"2020-01-03T03:04:05","precision":"second","offsetMinutes":0}`
				if action == "partial" {
					value = `{"original":"2020-01-02T03:04","local":"2020-01-02T03:04","precision":"minute","offsetMinutes":0}`
				}
				_, err = store.PutMetadata(t.Context(), 1, Metadata{Subject: Subject{Photo: raw.PhotoID}, Field: "capture_date", Value: json.RawMessage(value), SourceKind: "user", SourceRef: "piclib:override", SourceRevision: "display-test", Accepted: true})
			}
			if err != nil {
				t.Fatal(err)
			}
			after, err := store.Browse(t.Context(), q)
			if err != nil || after.Total != want {
				t.Fatalf("updated evidence: %+v %v", after, err)
			}
			for _, item := range after.Items {
				if item.Coalesced || len(item.Variants) != 0 {
					t.Fatalf("stale association after %s: %+v", action, item)
				}
			}
		})
	}
}

func TestBrowseVariantsAmbiguityIsLibraryWide(t *testing.T) {
	for _, format := range []string{"jpeg", "orf"} {
		t.Run(format, func(t *testing.T) {
			store, _ := testStore(t)
			a, b := newPairingFixture(t, store, "display-a"), newPairingFixture(t, store, "display-b")
			date := "2020-01-02T03:04:05Z"
			a.observe(t, "one/pair.jpg", variantExtraction(t, "jpeg", date), nil)
			a.observe(t, "two/pair.orf", variantExtraction(t, "orf", date), nil)
			extension := ".jpg"
			if format == "orf" {
				extension = ".orf"
			}
			b.observe(t, "outside-filter/pair"+extension, variantExtraction(t, format, date), nil)
			q := BrowseQuery{Sort: "added", Direction: "asc", Limit: 200, Coalesce: true}
			page, err := store.Browse(t.Context(), q)
			if err != nil || page.Total != 3 {
				t.Fatalf("ambiguous %s grouping: %+v %v", format, page, err)
			}
			q.Root = a.root.ID
			filtered, err := store.Browse(t.Context(), q)
			if err != nil || filtered.Total != 2 {
				t.Fatalf("filter cannot manufacture uniqueness: %+v %v", filtered, err)
			}
			for _, item := range filtered.Items {
				if item.Coalesced || len(item.Variants) != 0 {
					t.Fatalf("ambiguous variants exposed: %+v", item)
				}
			}
		})
	}
}
