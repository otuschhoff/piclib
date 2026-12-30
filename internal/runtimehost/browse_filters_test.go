package runtimehost

import (
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestBrowseUnifiedFiltersHTTPValidationAndCombinations(t *testing.T) {
	_, store, c, _, _, _ := productionMediaHost(t)
	for _, entry := range []struct {
		name, query string
	}{
		{"duplicate name", "name=a&name=b"},
		{"empty name", "name="},
		{"nul name", "name=%00"},
		{"duplicate dir", "dir=a&dir=b"},
		{"empty dir", "dir="},
		{"slash-only dir", "dir=/"},
		{"nul dir", "dir=%00"},
		{"invalid date", "dateFrom=2023-02-29"},
		{"invalid end", "dateTo=2024-02-30"},
		{"empty date", "dateFrom="},
		{"reversed dates", "dateFrom=2024-01-02&dateTo=2024-01-01"},
		{"datetime", "dateFrom=2024-01-01T00:00:00Z"},
		{"duplicate start", "dateFrom=2024-01-01&dateFrom=2024-01-02"},
		{"incomplete radius", "near=0,0"},
		{"extra radius element", "near=0,0,1,1"},
		{"bad coordinate", "near=word,0,1"},
		{"nan latitude", "near=NaN,0,1"},
		{"infinite longitude", "near=0,Inf,1"},
		{"infinite radius", "near=0,0,Inf"},
		{"zero radius", "near=0,0,0"},
		{"negative radius", "near=0,0,-1"},
		{"excess radius", "near=0,0,21000"},
		{"excess latitude", "near=91,0,1"},
		{"excess longitude", "near=0,181,1"},
		{"no location conflict", "near=0,0,1&noLocation=true"},
		{"duplicate radius", "near=0,0,1&near=0,0,2"},
		{"empty album set", "albumAll="},
		{"noncanonical album", "albumAny=01"},
		{"duplicate album", "albumAll=1,1"},
		{"trailing album comma", "albumAny=1,"},
		{"empty person set", "personAll="},
		{"bad person", "personAny=1"},
		{"noncanonical person", "personAll=AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA"},
		{"duplicate person", "personAny=aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa,aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"},
		{"excess album set", "albumAny=" + strings.Repeat("1,", 100) + "1"},
		{"excess person set", "personAny=" + strings.Repeat("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa,", 100) + "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"},
	} {
		t.Run(entry.name, func(t *testing.T) {
			c.call("GET", "/api/v1/library/browse?"+entry.query, "", 400).Body.Close()
		})
	}
	page := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse", "", 200))
	if len(page.Items) != 1 {
		t.Fatal(page)
	}
	id := catalog.ID(page.Items[0].ID)
	for _, entry := range []struct{ field, value string }{
		{"capture_date", `{"original":"fixture","local":"2024-02-29T23:59:59.999999999","precision":"subsecond","offsetMinutes":0}`},
		{"location", `{"latitude":0,"longitude":179.9,"place":"Saved dateline"}`},
	} {
		photo, err := store.Photo(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.PutMetadata(t.Context(), photo.Revision, catalog.Metadata{Subject: catalog.Subject{Photo: id},
			Field: entry.field, Value: json.RawMessage(entry.value), SourceKind: "embedded", SourceRef: "fixture", SourceRevision: "1", Accepted: true}); err != nil {
			t.Fatal(err)
		}
	}
	album, err := store.SaveAlbum(t.Context(), catalog.Album{Kind: "manual", Name: "Selected album"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EditAlbumMembers(t.Context(), album.ID, album.Revision, []catalog.ID{id}, "add"); err != nil {
		t.Fatal(err)
	}
	folder, err := store.SaveAlbum(t.Context(), catalog.Album{Kind: "folder", Name: "No folder membership"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.call("GET", "/api/v1/library/browse?albumAll=999999", "", 404).Body.Close()
	c.call("GET", "/api/v1/library/browse?albumAny="+string(folder.ID), "", 400).Body.Close()
	values := url.Values{
		"name": {"PHOTO"}, "dateFrom": {"2024-02-29"}, "dateTo": {"2024-02-29"}, "near": {"0,-179.9,30"},
		"albumAll": {string(album.ID)}, "albumAny": {string(album.ID)}, "coalesce": {"true"},
	}
	page = decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?"+values.Encode(), "", 200))
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != string(id) {
		t.Fatal("combined filters changed result", page)
	}
	values.Set("groups", "places")
	groups := decodeResponse[ViewGroupsDTO](t, c.call("GET", "/api/v1/library/browse?"+values.Encode(), "", 200))
	if len(groups.Groups) != 1 || groups.Groups[0].Count != 1 {
		t.Fatal("group count differs from grid", groups)
	}
	values.Del("groups")
	values.Set("personAny", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	page = decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?"+values.Encode(), "", 200))
	if page.Total != 0 {
		t.Fatal("person filter ignored", page)
	}
}

func TestBrowseStorageRootAndDirectoryFilters(t *testing.T) {
	h, store, c, _, photoPath, file := productionMediaHost(t)
	unmanagedDir := filepath.Dir(photoPath)
	writeJPEG := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		fd, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := jpeg.Encode(fd, image.NewRGBA(image.Rect(0, 0, 24, 18)), nil); err != nil {
			t.Fatal(err)
		}
		if err := fd.Close(); err != nil {
			t.Fatal(err)
		}
	}
	runScan := func(rootID catalog.ID, key string) {
		t.Helper()
		job, err := h.scanner.Start(t.Context(), rootID, key, false)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			run, err := store.Scan(t.Context(), job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if run.State == "completed" {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("scan %s did not complete: %+v", key, run)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// Add a nested photo inside the existing unmanaged root (which already has root-level photo.jpg).
	writeJPEG(filepath.Join(unmanagedDir, "trips", "italy", "rome.jpg"))
	unmanagedRootID := catalog.ID(file.RootID)
	runScan(unmanagedRootID, "unmanaged-dir-filter")

	// Create and scan a managed root with nested year/month directories.
	managedDir := filepath.Join(t.TempDir(), "managed")
	writeJPEG(filepath.Join(managedDir, "2024", "2024-06", "summer.jpg"))
	managedSrc, err := source.Authorize(managedDir, h.root)
	if err != nil {
		t.Fatal(err)
	}
	managedRoot, err := store.AuthorizeRoot(t.Context(), managedSrc)
	if err != nil {
		t.Fatal(err)
	}
	managedRootID(t, store, string(managedRoot.ID))
	runScan(managedRoot.ID, "managed-dir-filter")

	// All photos = 3 (photo.jpg, trips/italy/rome.jpg, 2024/2024-06/summer.jpg).
	all := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse", "", 200))
	if all.Total != 3 {
		t.Fatalf("expected 3 total photos, got %d", all.Total)
	}

	// Filter by storage=managed + dir.
	managedDirRes := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?storage=managed&dir=2024/2024-06", "", 200))
	if managedDirRes.Total != 1 || managedDirRes.Items[0].Path != "2024/2024-06/summer.jpg" {
		t.Fatalf("expected managed 2024/2024-06 photo, got %+v", managedDirRes)
	}

	// Mismatched storage + dir returns 0.
	mismatch := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?storage=unmanaged&dir=2024/2024-06", "", 200))
	if mismatch.Total != 0 {
		t.Fatalf("expected 0 photos for unmanaged+2024/2024-06, got %d", mismatch.Total)
	}

	// Partial directory name matches nested subdirectory regardless of leading/trailing slashes.
	italy := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?dir=/ITALY/", "", 200))
	if italy.Total != 1 || italy.Items[0].Path != "trips/italy/rome.jpg" {
		t.Fatalf("expected trips/italy/rome.jpg, got %+v", italy)
	}

	// Root-level files match dir=. scoped to root.
	rootOnly := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?root="+string(unmanagedRootID)+"&dir=.", "", 200))
	if rootOnly.Total != 1 || rootOnly.Items[0].Path != "photo.jpg" {
		t.Fatalf("expected root-level photo.jpg, got %+v", rootOnly)
	}

	// groups=dirs discovers saved directories with counts, scoped by storage/root.
	allDirs := decodeResponse[ViewGroupsDTO](t, c.call("GET", "/api/v1/library/browse?groups=dirs", "", 200))
	if len(allDirs.Groups) != 3 {
		t.Fatalf("expected 3 dir groups (., 2024/2024-06, trips/italy), got %+v", allDirs.Groups)
	}
	managedDirs := decodeResponse[ViewGroupsDTO](t, c.call("GET", "/api/v1/library/browse?groups=dirs&storage=managed", "", 200))
	if len(managedDirs.Groups) != 1 || managedDirs.Groups[0].Key != "2024/2024-06" || managedDirs.Groups[0].Count != 1 {
		t.Fatalf("expected managed dir group 2024/2024-06 (1), got %+v", managedDirs.Groups)
	}
}

func TestOrganizationRequestAcceptsLargeBatchPayloadOver32KB(t *testing.T) {
	_, _, c, _, _, _ := productionMediaHost(t)
	// Build a >40KB valid JSON body (simulating a 7,000+ photo batch) to verify the
	// 32KB decode limit no longer rejects large organization previews.
	photos := make([]string, 7000)
	for i := range photos {
		photos[i] = "100000"
	}
	payload, err := json.Marshal(OrganizationCommand{Photos: photos, RootID: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) <= 32<<10 {
		t.Fatalf("expected payload >32KB, got %d bytes", len(payload))
	}
	// Duplicate IDs trigger handler-level 400 ("Invalid or duplicate photo ID"),
	// proving decode() accepted the >32KB JSON body.
	problem := decodeResponse[APIProblem](t, c.call("POST", "/api/v1/organization/preview", string(payload), 400))
	if strings.Contains(problem.Error, "32768") {
		t.Fatalf("organization preview still rejected by 32KB limit: %+v", problem)
	}
	if problem.Error != "Invalid or duplicate photo ID" {
		t.Fatalf("expected handler validation after body decode, got: %+v", problem)
	}
}

func TestUnmanagedFilterAndPlanningSkipUnbackedPhotos(t *testing.T) {
	_, store, c, _, _, _ := productionMediaHost(t)
	unbacked, err := store.CreatePhoto(t.Context(), "retired-only ghost")
	if err != nil {
		t.Fatal(err)
	}
	unmanaged := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?storage=unmanaged", "", 200))
	for _, item := range unmanaged.Items {
		if item.ID == string(unbacked.ID) {
			t.Fatalf("unbacked photo %s must not match storage=unmanaged", unbacked.ID)
		}
	}
	if unmanaged.Total != 1 || unmanaged.Items[0].FileID == "" {
		t.Fatalf("expected only the 1 backed unmanaged photo, got %+v", unmanaged)
	}
	backedID := catalog.ID(unmanaged.Items[0].ID)
	// Multi-photo PlanningSnapshot skips unbacked photos rather than failing the batch.
	snap, err := store.PlanningSnapshot(t.Context(), []catalog.ID{backedID, unbacked.ID})
	if err != nil {
		t.Fatalf("expected mixed PlanningSnapshot to succeed, got: %v", err)
	}
	if len(snap.Files) != 1 || snap.Files[0].Photo != backedID {
		t.Fatalf("expected only backed photo %s in snapshot, got %+v", backedID, snap.Files)
	}
	// Selecting only an unbacked photo still returns ErrPlanningInput.
	if _, err := store.PlanningSnapshot(t.Context(), []catalog.ID{unbacked.ID}); !errors.Is(err, catalog.ErrPlanningInput) {
		t.Fatalf("expected ErrPlanningInput for unbacked-only selection, got: %v", err)
	}
}
