package runtimehost

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/importers/migration"
)

const ownedTakeoutJSON = `{"title":"photo.jpg","description":"Owned Takeout source description","photoTakenTime":{"timestamp":"1388758853"},"creationTime":{"timestamp":"1515521977"},"geoDataExif":{"latitude":0,"longitude":15,"altitude":0},"opaqueFixture":{"must":"survive"}}`

func currentTakeout(t *testing.T, c *testClient, root string) CollectionDTO {
	t.Helper()
	all := decodeResponse[CollectionsDTO](t, c.call("GET", "/api/v1/collections", "", 200))
	for _, scope := range all.Collections {
		if scope.RootID == root && scope.Type == "google_photos_takeout" {
			return scope
		}
	}
	t.Fatalf("Takeout scope not found: %+v", all)
	return CollectionDTO{}
}

func approveTakeout(t *testing.T, c *testClient, scope CollectionDTO) CollectionDTO {
	t.Helper()
	return decodeResponse[CollectionDTO](t, c.call("POST", "/api/v1/collections/review", encoded(t, CollectionCommand{scope.ID, scope.Revision, scope.Fingerprint, true}), 200))
}

func previewTakeoutForTest(t *testing.T, c *testClient, scope CollectionDTO, mode string) TakeoutPreviewDTO {
	t.Helper()
	value := decodeResponse[TakeoutPreviewDTO](t, c.call("POST", "/api/v1/collections/preview", encoded(t, TakeoutPreviewCommand{Mode: mode, ID: scope.ID, Choices: []TakeoutChoiceDTO{}, Selection: []string{}}), 200))
	if !value.Ready || value.Assets != 1 || len(value.Associations) != 1 || value.Associations[0].Media != "photo.jpg" {
		t.Fatalf("unexpected normalized preview: %+v", value)
	}
	return value
}

func TestTakeoutReferenceThenManagedPromotionKeepsGraphAndRawProvenance(t *testing.T) {
	h, s, c, engine, original, file := productionMediaHost(t)
	ctx := context.Background()
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original+".json", []byte(ownedTakeoutJSON), 0600); err != nil {
		t.Fatal(err)
	}
	waitDiscovery(t, h, catalog.ID(file.RootID))
	scope := currentTakeout(t, c, file.RootID)
	if scope.State != "review_required" {
		t.Fatal(scope)
	}
	c.call("POST", "/api/v1/collections/preview", encoded(t, TakeoutPreviewCommand{Mode: "reference", ID: scope.ID}), 409).Body.Close()
	scope = approveTakeout(t, c, scope)
	preview := previewTakeoutForTest(t, c, scope, "reference")
	if preview.Reused != 1 || !strings.Contains(preview.Report, "opaqueFixture") || !strings.Contains(preview.Report, `\"latitude\":0`) {
		t.Fatal("reference/provenance incomplete", preview)
	}
	saved := decodeResponse[TakeoutPreviewDTO](t, c.call("GET", "/api/v1/collections/"+scope.ID, "", 200))
	if saved.Snapshot != preview.Snapshot || saved.Report != preview.Report {
		t.Fatal("saved preview changed")
	}
	p := TakeoutPrepareCommand{ID: scope.ID, Snapshot: preview.Snapshot, RequestID: uuid.NewString(), Confirmed: true}
	prepared := decodeResponse[MigrationDTO](t, c.call("POST", "/api/v1/collections/prepare", encoded(t, p), 200))
	if prepared.Copies != 0 || prepared.DestinationRoot != "" {
		t.Fatal("reference unexpectedly copied", prepared)
	}
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: prepared.ID, Token: prepared.Token, Confirmed: true}), 200).Body.Close()
	waitMigration(t, s, prepared.ID)
	var manifest migration.Manifest
	if err := json.Unmarshal([]byte(preview.Manifest), &manifest); err != nil {
		t.Fatal(err)
	}
	objects, err := s.MigrationObjects(ctx, scope.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := s.ObservedFile(ctx, catalog.ID(file.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range objects {
		if object.Kind == "asset" && (object.Photo == nil || *object.Photo != observed.PhotoID) {
			t.Fatal("reference duplicated graph", object)
		}
	}
	photo, err := s.Photo(ctx, observed.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	local := "User-owned annotation survives managed promotion"
	if err := s.EditMetadata(ctx, photo.ID, photo.Revision, catalog.MetadataEdit{Description: &local}); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "managed")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := engine.Authorize(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	dest = managedTestRoot(t, s, dest)
	if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
		t.Fatal(err)
	}
	managed := previewTakeoutForTest(t, c, scope, "managed")
	if managed.Reused != 0 || managed.Snapshot == preview.Snapshot {
		t.Fatal("managed mode silently reused unmanaged original", managed)
	}
	p.Snapshot, p.RequestID, p.DestinationRoot = managed.Snapshot, uuid.NewString(), string(dest.ID)
	prepared = decodeResponse[MigrationDTO](t, c.call("POST", "/api/v1/collections/prepare", encoded(t, p), 200))
	if prepared.Copies != 1 {
		t.Fatal("promotion did not reserve a real managed copy", prepared)
	}
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: prepared.ID, Token: prepared.Token, Confirmed: true}), 200).Body.Close()
	waitMigration(t, s, prepared.ID)
	page, err := s.Browse(ctx, catalog.BrowseQuery{Sort: "added", Direction: "asc", Limit: 20})
	if err != nil || page.Total != 1 {
		t.Fatal("managed promotion created a second logical photo", page, err)
	}
	metadata, err := s.Photo(ctx, observed.PhotoID)
	if err != nil || metadata.Description != local {
		t.Fatal("local annotation overwritten", metadata, err)
	}
	exact, err := s.ExactFiles(ctx, observed.SHA256)
	if err != nil || len(exact) != 2 {
		t.Fatal("missing source or managed physical copy", exact, err)
	}
	for _, f := range exact {
		if f.PhotoID != observed.PhotoID || f.RepresentationID != observed.RepresentationID {
			t.Fatal("copied graph identity drift", f)
		}
	}
	report := decodeResponse[MigrationDetailDTO](t, c.call("GET", "/api/v1/migrations/"+prepared.ID, "", 200))
	if !strings.Contains(report.Report, "opaqueFixture") {
		t.Fatal("raw source provenance absent from completion report", report.Report)
	}
	again := previewTakeoutForTest(t, c, scope, "managed")
	p.Snapshot, p.RequestID = again.Snapshot, uuid.NewString()
	reimport := decodeResponse[MigrationDTO](t, c.call("POST", "/api/v1/collections/prepare", encoded(t, p), 200))
	if reimport.Copies != 0 {
		t.Fatal("managed reimport copied twice", reimport)
	}
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: reimport.ID, Token: reimport.Token, Confirmed: true}), 200).Body.Close()
	waitMigration(t, s, reimport.ID)
	after, err := os.ReadFile(original)
	if err != nil || string(after) != string(before) {
		t.Fatal("original content changed", err)
	}
	afterInfo, err := os.Stat(original)
	if err != nil || !afterInfo.ModTime().Equal(info.ModTime()) {
		t.Fatal("original modification time changed", err)
	}
	sidecar, err := os.ReadFile(original + ".json")
	if err != nil || string(sidecar) != ownedTakeoutJSON {
		t.Fatal("Takeout JSON modified", err)
	}
}

func TestTakeoutRawJSONRemainsFencedAfterPreparation(t *testing.T) {
	h, s, c, _, original, file := productionMediaHost(t)
	if err := os.WriteFile(original+".json", []byte(ownedTakeoutJSON), 0600); err != nil {
		t.Fatal(err)
	}
	waitDiscovery(t, h, catalog.ID(file.RootID))
	scope := approveTakeout(t, c, currentTakeout(t, c, file.RootID))
	preview := previewTakeoutForTest(t, c, scope, "reference")
	plan := decodeResponse[MigrationDTO](t, c.call("POST", "/api/v1/collections/prepare", encoded(t, TakeoutPrepareCommand{ID: scope.ID, Snapshot: preview.Snapshot, RequestID: uuid.NewString(), Confirmed: true}), 200))
	if err := os.WriteFile(original+".json", []byte(strings.ReplaceAll(ownedTakeoutJSON, "Owned Takeout", "Unapproved changed Takeout")), 0600); err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: plan.ID, Token: plan.Token, Confirmed: true}), 409).Body.Close()
	run, err := s.MigrationRun(context.Background(), plan.ID)
	if err != nil || run.State != "prepared" {
		t.Fatal("changed raw metadata was committed", run.State, err)
	}
	if _, err := s.MigrationReport(context.Background(), plan.ID); err == nil {
		t.Fatal("failed source fence produced a completion report")
	}
}

func TestTakeoutMixedSiblingIsolationPartialBatchesAndChangedEvidence(t *testing.T) {
	h, s, c, _, original, file := productionMediaHost(t)
	base := filepath.Dir(original)
	for name, data := range map[string]string{
		"Takeout/Google Photos/Photos from 2024/photo.jpg.json": ownedTakeoutJSON,
		"Takeout/Google Calendar/events.json":                   "{}",
		"Unsupported.aplibrary/database/Aperture.apdb":          "owned unsupported schema",
		"Google Photos/nothing.txt":                             "ambiguous name only",
	} {
		name = filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	photo, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	media := "Takeout/Google Photos/Photos from 2024/photo.jpg"
	if err := os.WriteFile(filepath.Join(base, media), photo, 0600); err != nil {
		t.Fatal(err)
	}
	waitDiscovery(t, h, catalog.ID(file.RootID))
	all := decodeResponse[CollectionsDTO](t, c.call("GET", "/api/v1/collections", "", 200))
	kinds := map[string]bool{}
	for _, scope := range all.Collections {
		kinds[scope.Type] = true
	}
	for _, kind := range []string{"ordinary", "aperture", "google_photos_takeout", "ambiguous"} {
		if !kinds[kind] {
			t.Fatalf("missing sibling %s: %+v", kind, all)
		}
	}
	scope := approveTakeout(t, c, currentTakeout(t, c, file.RootID))
	list := decodeResponse[TakeoutFilesDTO](t, c.call("POST", "/api/v1/collections/files", encoded(t, TakeoutFilesCommand{ID: scope.ID}), 200))
	if list.Total != 1 || len(list.Files) != 1 || list.Files[0].Path != media || list.Files[0].Bytes != fmt.Sprint(len(photo)) {
		t.Fatal("inherited media listing leaked siblings", list)
	}
	partial := decodeResponse[TakeoutPreviewDTO](t, c.call("POST", "/api/v1/collections/preview", encoded(t, TakeoutPreviewCommand{Mode: "reference", ID: scope.ID, Selection: []string{media}}), 200))
	if partial.Complete || !partial.Ready || !strings.Contains(partial.Report, "selected_batch") || !strings.Contains(partial.Report, "partial_batch") {
		t.Fatal("selected batch overclaimed coverage", partial)
	}
	command := TakeoutPrepareCommand{ID: scope.ID, Snapshot: partial.Snapshot, RequestID: uuid.NewString(), Confirmed: true}
	if err := os.WriteFile(filepath.Join(base, media+".json"), []byte(strings.ReplaceAll(ownedTakeoutJSON, "Owned Takeout", "Changed Takeout")), 0600); err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/collections/prepare", encoded(t, command), 409).Body.Close()
	waitDiscovery(t, h, catalog.ID(file.RootID))
	stale := currentTakeout(t, c, file.RootID)
	if stale.State != "review_required" || stale.Namespace != scope.Namespace || stale.Fingerprint == scope.Fingerprint {
		t.Fatal("changed evidence lost review/namespace", stale)
	}
	c.call("POST", "/api/v1/collections/review", encoded(t, CollectionCommand{scope.ID, scope.Revision, scope.Fingerprint, true}), 409).Body.Close()
	stale = approveTakeout(t, c, stale)
	if err := os.WriteFile(filepath.Join(base, "Takeout/Google Photos/oversized.json"), []byte(strings.Repeat(" ", (64<<10)+1)), 0600); err != nil {
		t.Fatal(err)
	}
	rejected := c.call("POST", "/api/v1/collections/preview", encoded(t, TakeoutPreviewCommand{Mode: "reference", ID: stale.ID}), 409)
	reason, err := io.ReadAll(rejected.Body)
	rejected.Body.Close()
	if err != nil || !strings.Contains(string(reason), "Takeout JSON exceeds") {
		t.Fatal("metadata byte budget was not surfaced", string(reason), err)
	}
	visible, err := s.Browse(context.Background(), catalog.BrowseQuery{Sort: "added", Direction: "asc", Limit: 20})
	if err != nil || visible.Total != 1 {
		t.Fatal("classification copied/cataloged owned branch without approval", visible, err)
	}
}

func TestTakeoutPrepareAppliesDefaultTagsAndAlbumIntoManagedDir(t *testing.T) {
	h, s, c, engine, original, file := productionMediaHost(t)
	if err := os.WriteFile(original+".json", []byte(ownedTakeoutJSON), 0600); err != nil {
		t.Fatal(err)
	}
	waitDiscovery(t, h, catalog.ID(file.RootID))
	scope := approveTakeout(t, c, currentTakeout(t, c, file.RootID))
	preview := previewTakeoutForTest(t, c, scope, "managed")

	managedDir := filepath.Join(t.TempDir(), "managed-takeout")
	if err := os.Mkdir(managedDir, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := engine.Authorize(context.Background(), managedDir)
	if err != nil {
		t.Fatal(err)
	}
	dest = managedTestRoot(t, s, dest)
	if err := s.SetWriteAuthority(context.Background(), dest.ID, dest.Revision, true); err != nil {
		t.Fatal(err)
	}

	prep := decodeResponse[MigrationDTO](t, c.call("POST", "/api/v1/collections/prepare", encoded(t, TakeoutPrepareCommand{
		ID:              scope.ID,
		Snapshot:        preview.Snapshot,
		RequestID:       uuid.NewString(),
		DestinationRoot: string(dest.ID),
		DefaultTags:     []string{"google-takeout", "2024-archive", "Google-Takeout"},
		DefaultAlbum:    "Takeout Default Album",
		Confirmed:       true,
	}), 200))
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: prep.ID, Token: prep.Token, Confirmed: true}), 200).Body.Close()
	waitMigration(t, s, prep.ID)

	albums, err := s.Albums(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	foundAlbum := false
	for _, a := range albums {
		if a.Name == "Takeout Default Album" && a.Kind == "manual" {
			foundAlbum = true
			break
		}
	}
	if !foundAlbum {
		t.Fatalf("expected default album 'Takeout Default Album' to be created, got %+v", albums)
	}
	tags, err := s.Tags(context.Background(), "", "", 100, false)
	if err != nil {
		t.Fatal(err)
	}
	tagNames := map[string]bool{}
	for _, tg := range tags.Tags {
		tagNames[tg.Label] = true
	}
	if !tagNames["google-takeout"] || !tagNames["2024-archive"] {
		t.Fatalf("expected default tags google-takeout and 2024-archive, got %+v", tags.Tags)
	}
}

func TestDeduplicateBatchAssets(t *testing.T) {
	t.Parallel()
	hashA := strings.Repeat("a", 64)
	hashB := strings.Repeat("b", 64)
	m := migration.Manifest{
		Assets: []migration.Asset{
			{ID: "asset-1", Versions: []migration.Version{{ID: "v1", Resources: []migration.Resource{{ID: "r1", Kind: "media", Availability: "present", SHA256: hashA}}}}},
			{ID: "asset-2", Versions: []migration.Version{{ID: "v2", Resources: []migration.Resource{{ID: "r2", Kind: "media", Availability: "present", SHA256: hashA}}}}},
			{ID: "asset-3", Versions: []migration.Version{{ID: "v3", Resources: []migration.Resource{{ID: "r3", Kind: "media", Availability: "present", SHA256: hashB}}}}},
		},
		Albums: []migration.Album{
			{ID: "alb-year", Name: "Fotos von 2024", Assets: []string{"asset-1", "asset-3"}},
			{ID: "alb-trip", Name: "Vacation", Assets: []string{"asset-2"}},
		},
	}
	removed := deduplicateBatchAssets(&m)
	if removed != 1 || len(m.Assets) != 2 {
		t.Fatalf("expected 1 duplicate removed and 2 assets kept, got removed=%d len=%d", removed, len(m.Assets))
	}
	if len(m.Albums[1].Assets) != 1 || m.Albums[1].Assets[0] != "asset-1" {
		t.Fatalf("expected duplicate's album membership remapped to keeper asset-1, got %+v", m.Albums[1].Assets)
	}
}

func TestTakeoutSplitPartCrossPartSidecarAndPartialResume(t *testing.T) {
	h, s, c, engine, original, _ := productionMediaHost(t)
	ctx := context.Background()
	sampleJPEG, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	// Create a second distinct valid JPEG by appending a harmless trailing comment byte
	// or encoding a distinct JPEG; wait — reuse sampleJPEG with an extra JPEG COM segment
	// before EOI so both decode cleanly and have different SHA-256 hashes.
	secondJPEG := append([]byte{}, sampleJPEG[:len(sampleJPEG)-2]...)
	secondJPEG = append(secondJPEG, 0xff, 0xfe, 0x00, 0x04, 'b', '2', 0xff, 0xd9)

	takeoutRootDir := filepath.Join(t.TempDir(), "multi-takeout")
	part2 := filepath.Join(takeoutRootDir, "Takeout 2", "Google Fotos", "Fotos von 2026")
	part7 := filepath.Join(takeoutRootDir, "Takeout 7", "Google Fotos", "Fotos von 2026")
	for _, d := range []string{part2, part7} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Takeout 2 has 2 JPEGs and 0 JSONs; a.jpg's sidecar is in sibling Takeout 7.
	if err := os.WriteFile(filepath.Join(part2, "a.jpg"), sampleJPEG, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(part2, "b.jpg"), secondJPEG, 0600); err != nil {
		t.Fatal(err)
	}
	siblingJSON := `{"title":"a.jpg","description":"Cross-part sibling caption","photoTakenTime":{"timestamp":"1795183203"}}`
	if err := os.WriteFile(filepath.Join(part7, "a.jpg.supplemental-metadata.json"), []byte(siblingJSON), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(part7, "other.jpg"), sampleJPEG, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(part7, "other.jpg.supplemental-metadata.json"), []byte(`{"title":"other.jpg","photoTakenTime":{"timestamp":"1795183210"}}`), 0600); err != nil {
		t.Fatal(err)
	}

	srcRoot, err := engine.Authorize(ctx, takeoutRootDir)
	if err != nil {
		t.Fatal(err)
	}
	waitDiscovery(t, h, srcRoot.ID)

	destDir := filepath.Join(t.TempDir(), "managed")
	if err := os.Mkdir(destDir, 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := engine.Authorize(ctx, destDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureRoot(ctx, dest.ID, dest.Revision, "managed", true); err != nil {
		t.Fatal(err)
	}
	dest, err = s.AuthorizedRoot(ctx, dest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
		t.Fatal(err)
	}

	findPart2 := func() CollectionDTO {
		all := decodeResponse[CollectionsDTO](t, c.call("GET", "/api/v1/collections", "", 200))
		for _, sc := range all.Collections {
			if sc.RootID == string(srcRoot.ID) && sc.Path == "Takeout 2/Google Fotos" {
				return sc
			}
		}
		t.Fatalf("Takeout 2/Google Fotos not detected: %+v", all.Collections)
		return CollectionDTO{}
	}

	part2Scope := findPart2()
	if part2Scope.Type != "google_photos_takeout" {
		t.Fatalf("expected split zero-JSON Takeout 2 to be google_photos_takeout, got %+v", part2Scope)
	}
	part2Scope = approveTakeout(t, c, part2Scope)

	// Import only a.jpg (1 of 2) and verify sibling JSON from Takeout 7 is associated.
	pathA := "Takeout 2/Google Fotos/Fotos von 2026/a.jpg"
	pathB := "Takeout 2/Google Fotos/Fotos von 2026/b.jpg"
	prevA := decodeResponse[TakeoutPreviewDTO](t, c.call("POST", "/api/v1/collections/preview", encoded(t, TakeoutPreviewCommand{
		Mode:      "managed",
		ID:        part2Scope.ID,
		Selection: []string{pathA},
	}), 200))
	if !prevA.Ready || len(prevA.Associations) != 1 || prevA.Associations[0].Status != "associated" || prevA.Associations[0].Media != pathA {
		t.Fatalf("cross-part sidecar from Takeout 7 not associated: %+v", prevA.Associations)
	}
	if !strings.Contains(prevA.Manifest, "Cross-part sibling caption") {
		t.Fatalf("cross-part description missing from manifest: %s", prevA.Manifest)
	}
	prepA := decodeResponse[MigrationDTO](t, c.call("POST", "/api/v1/collections/prepare", encoded(t, TakeoutPrepareCommand{
		ID:              part2Scope.ID,
		Snapshot:        prevA.Snapshot,
		RequestID:       uuid.NewString(),
		DestinationRoot: string(dest.ID),
		Confirmed:       true,
	}), 200))
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: prepA.ID, Token: prepA.Token, Confirmed: true}), 200).Body.Close()
	waitMigration(t, s, prepA.ID)

	// After 1/2 imported: ImportedCount=1, TotalCount=2, ImportedAt="" (partial, NOT done).
	midScope := findPart2()
	if midScope.ImportedCount != 1 || midScope.TotalCount != 2 || midScope.ImportedAt != "" {
		t.Fatalf("expected partial status (1/2, empty ImportedAt), got %+v", midScope)
	}
	// takeoutFiles must flag a.jpg as imported and b.jpg as not imported.
	listed := decodeResponse[TakeoutFilesDTO](t, c.call("POST", "/api/v1/collections/files", encoded(t, TakeoutFilesCommand{ID: part2Scope.ID}), 200))
	importedMap := map[string]bool{}
	for _, f := range listed.Files {
		importedMap[f.Path] = f.Imported
	}
	if !importedMap[pathA] || importedMap[pathB] {
		t.Fatalf("expected a.jpg imported=true and b.jpg imported=false, got %+v", importedMap)
	}

	// Import remaining b.jpg (2/2) -> now ImportedAt must be populated.
	prevB := decodeResponse[TakeoutPreviewDTO](t, c.call("POST", "/api/v1/collections/preview", encoded(t, TakeoutPreviewCommand{
		Mode:      "managed",
		ID:        part2Scope.ID,
		Selection: []string{pathB},
	}), 200))
	prepB := decodeResponse[MigrationDTO](t, c.call("POST", "/api/v1/collections/prepare", encoded(t, TakeoutPrepareCommand{
		ID:              part2Scope.ID,
		Snapshot:        prevB.Snapshot,
		RequestID:       uuid.NewString(),
		DestinationRoot: string(dest.ID),
		Confirmed:       true,
	}), 200))
	c.call("POST", "/api/v1/migrations/apply", encoded(t, ImportApplyCommand{ID: prepB.ID, Token: prepB.Token, Confirmed: true}), 200).Body.Close()
	waitMigration(t, s, prepB.ID)

	doneScope := findPart2()
	if doneScope.ImportedCount != 2 || doneScope.TotalCount != 2 || doneScope.ImportedAt == "" {
		t.Fatalf("expected completed status (2/2, non-empty ImportedAt), got %+v", doneScope)
	}
}
