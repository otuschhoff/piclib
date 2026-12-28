package source

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestCollectionGoogleSignatureClaimsLargeAlbumUniverseWithoutCrossProbes(t *testing.T) {
	base := t.TempDir()
	for i := 0; i < 40; i++ {
		album := filepath.Join(base, "Google Photos", "Album "+strconv.Itoa(i))
		if err := os.MkdirAll(album, 0700); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := os.WriteFile(filepath.Join(album, "photo.jpg"), []byte("owned signature fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(album, "photo.jpg.json"), []byte(`{"title":"photo.jpg","photoTakenTime":{"timestamp":"0"},"creationTime":{"timestamp":"1"}}`), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	root, err := Authorize(base, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scope, err := root.InspectCollection(context.Background(), "Google Photos")
	if err != nil || scope == nil || scope.Type != "google_photos_takeout" {
		t.Fatal("verified witness was hidden by unrelated album count", scope, err)
	}
}

func TestCollectionBoundariesOwnTheirSubtrees(t *testing.T) {
	root, _, _ := fixture(t)
	files := map[string]string{
		"ordinary/photo.jpg":                                            "ordinary",
		"Takeout/Google Calendar/events.json":                           "{}",
		"Takeout/Google Photos/Photos from 2024/photo.jpg":              "photo",
		"Takeout/Google Photos/Photos from 2024/photo.jpg.json":         `{"title":"photo.jpg","photoTakenTime":{"timestamp":"0"},"creationTime":{"timestamp":"1"}}`,
		"Takeout/Google Photos/nested/database/Photos.sqlite":           "misleading Apple marker",
		"Takeout/Google Photos/Photos from 2024/database/Photos.sqlite": "misleading marker beside verified Takeout evidence",
		"closed.aplibrary/Google Photos/photo.jpg.json":                 `{"title":"x"}`,
		"renamed/database/Photos.sqlite":                                "closed schema not opened",
		"renamed/Google Photos/photo.jpg":                               "never visited",
		"Google Photos/no-evidence.jpg":                                 "ambiguous",
	}
	for name, data := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root.Path, name)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root.Path, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	collections := map[string]Collection{}
	entries := map[string]Entry{}
	visit := func(entry Entry) error {
		entries[entry.Path] = entry
		if entry.Collection != nil {
			collections[entry.Path] = *entry.Collection
		}
		return nil
	}
	if err := root.WalkCollections(context.Background(), visit); err != nil {
		t.Fatal(err)
	}
	for name, kind := range map[string]string{"Takeout/Google Photos": "google_photos_takeout", "closed.aplibrary": "aperture", "renamed": "apple", "Google Photos": "ambiguous"} {
		if collections[name].Type != kind {
			t.Fatalf("%s: %+v", name, collections)
		}
	}
	if entries["ordinary/photo.jpg"].Kind != "image" || entries["Takeout/Google Calendar/events.json"].Kind != "ignored" {
		t.Fatal("ordinary/product siblings were lost", entries)
	}
	if _, ownedWrapper := collections["Takeout"]; ownedWrapper {
		t.Fatal("multi-product wrapper claimed")
	}
	for _, entry := range entries {
		if entry.Path != "Takeout/Google Photos" && len(entry.Path) > len("Takeout/Google Photos/") && entry.Path[:len("Takeout/Google Photos/")] == "Takeout/Google Photos/" {
			t.Fatal("owned subtree recursively classified", entry)
		}
	}
	first := collections["Takeout/Google Photos"].Fingerprint
	boundary, err := root.InspectCollection(context.Background(), "Takeout/Google Photos")
	if err != nil || boundary == nil || boundary.Fingerprint != first {
		t.Fatal("classification was not deterministic", boundary, err)
	}
	inherited := map[string]Entry{}
	if err := root.WalkTakeout(context.Background(), "Takeout/Google Photos", func(e Entry) error { inherited[e.Path] = e; return nil }); err != nil {
		t.Fatal(err)
	}
	if inherited["Takeout/Google Photos/Photos from 2024/photo.jpg.json"].Kind != "metadata" || inherited["Takeout/Google Photos/nested/database/Photos.sqlite"].Kind != "unsupported" {
		t.Fatal("inherited adapter switched to Apple", inherited)
	}
	for _, e := range inherited {
		if e.Collection != nil {
			t.Fatal("inherited inventory probed another collection", e)
		}
	}
}

func TestCollectionEvidenceChangeAndUnsafeScope(t *testing.T) {
	root, _, _ := fixture(t)
	for name, data := range map[string]string{"photo.jpg": "photo", "photo.jpg.json": `{"title":"photo.jpg","photoTakenTime":{},"creationTime":{}}`} {
		if err := os.WriteFile(filepath.Join(root.Path, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before, err := root.InspectCollection(context.Background(), "")
	if err != nil || before == nil || before.Type != "google_photos_takeout" {
		t.Fatal(before, err)
	}
	if err := os.WriteFile(filepath.Join(root.Path, "photo.jpg.json"), []byte(`{"title":"changed","photoTakenTime":{},"creationTime":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := root.InspectCollection(context.Background(), "")
	if err != nil || after == nil || before.Fingerprint == after.Fingerprint {
		t.Fatal("changed evidence reused old fingerprint", after, err)
	}
	for _, bad := range []string{"../outside", "/absolute", "a/../b", "unsafe.aplibrary"} {
		if err := root.WalkTakeout(context.Background(), bad, func(Entry) error { t.Fatal("unsafe scope visited"); return nil }); err == nil {
			t.Fatal("unsafe scope accepted", bad)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := root.WalkCollections(ctx, func(Entry) error { return nil }); err == nil {
		t.Fatal("cancelled inventory succeeded")
	}
}

func TestCollectionMultipleContainedTakeoutsLocalizedAndDirectRoot(t *testing.T) {
	// 1. Parent directory containing multiple extracted Takeouts (English + German + truncated/numbered sidecars)
	root, _, _ := fixture(t)
	files := map[string]string{
		"ordinary/normal.jpg":                                                                       "normal",
		"takeout-20261130T211648Z-1-003.zip":                                                        "PK\x03\x04",
		"takeout-001/Takeout/Google Photos/Photos from 2024/IMG_0001.jpg":                           "img1",
		"takeout-001/Takeout/Google Photos/Photos from 2024/IMG_0001.jpg.supplemental-metadat.json": `{"title":"IMG_0001.jpg","photoTakenTime":{"timestamp":"1700000000"}}`,
		"takeout-002/Takeout/Google Fotos/Fotos aus 2023/nested/IMG_0002(1).jpg":                    "img2",
		"takeout-002/Takeout/Google Fotos/Fotos aus 2023/nested/IMG_0002.jpg.suppl(1).json":         `{"title":"IMG_0002.jpg","creationTime":{"timestamp":"1690000000"}}`,
	}
	for name, data := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root.Path, name)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root.Path, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	collections := map[string]Collection{}
	entries := map[string]Entry{}
	if err := root.WalkCollections(context.Background(), func(e Entry) error {
		entries[e.Path] = e
		if e.Collection != nil {
			collections[e.Path] = *e.Collection
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"takeout-001/Takeout/Google Photos", "takeout-002/Takeout/Google Fotos"} {
		if collections[want].Type != "google_photos_takeout" {
			t.Fatalf("missing contained Takeout %s: %+v", want, collections)
		}
	}
	if collections["takeout-20261130T211648Z-1-003.zip"].Type != "google_photos_takeout_zip" {
		t.Fatalf("missing detected zipped Takeout: %+v", collections)
	}
	if entries["ordinary/normal.jpg"].Kind != "image" {
		t.Fatalf("normal sibling photo not preserved alongside Takeouts: %+v", entries["ordinary/normal.jpg"])
	}
	if _, claimedRoot := collections[""]; claimedRoot {
		t.Fatalf("parent container of multiple Takeouts should not be claimed as a single collection: %+v", collections)
	}

	// 2. Linking Google Photos directly as the root (relative == "") with nested year folder
	directBase := t.TempDir()
	album := filepath.Join(directBase, "Photos from 2025")
	if err := os.MkdirAll(album, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "pic.jpg"), []byte("pic"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "pic.jpg.supplemental-metadata.json"), []byte(`{"title":"pic.jpg","photoTakenTime":{"timestamp":"1710000000"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	directRoot, err := Authorize(directBase, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scope, err := directRoot.InspectCollection(context.Background(), "")
	if err != nil || scope == nil || scope.Type != "google_photos_takeout" {
		t.Fatalf("direct Google Photos root not detected recursively: scope=%+v err=%v", scope, err)
	}
}

func TestOrdinaryRootWithLargeSubfolderNotMarkedAmbiguous(t *testing.T) {
	base := t.TempDir()
	// An ordinary root containing a subfolder with >256 child dirs alongside a
	// nested Takeout/Google Photos directory must stay ordinary (nil) so
	// WalkCollections descends and discovers the nested Takeout.
	large := filepath.Join(base, "Handy Backup")
	if err := os.MkdirAll(large, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxTakeoutProbeChildren+5; i++ {
		if err := os.Mkdir(filepath.Join(large, fmt.Sprintf("dir-%04d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	takeoutDir := filepath.Join(base, "Pictures.data", "google-photos", "Takeout", "Google Photos", "Album")
	if err := os.MkdirAll(takeoutDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(takeoutDir, "p.jpg"), []byte("pic"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(takeoutDir, "p.jpg.supplemental-metadata.json"), []byte(`{"title":"p.jpg","photoTakenTime":{"timestamp":"1710000000"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := Authorize(base, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	top, err := root.InspectCollection(context.Background(), "")
	if err != nil || top != nil {
		t.Fatalf("ordinary root with large subfolder was misclassified: top=%+v err=%v", top, err)
	}
	foundTakeout := false
	if err := root.WalkCollections(context.Background(), func(e Entry) error {
		if e.Collection != nil && e.Path == "Pictures.data/google-photos/Takeout/Google Photos" && e.Collection.Type == "google_photos_takeout" {
			foundTakeout = true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !foundTakeout {
		t.Fatal("nested Google Photos Takeout was not discovered")
	}
}

func TestCollectionSplitTakeoutPartWithoutJSONSidecars(t *testing.T) {
	base := t.TempDir()
	// Split part like "Takeout 8/Google Fotos/Fotos von 2026/*.jpg" has media
	// files whose JSON sidecars landed in earlier parts.
	splitDir := filepath.Join(base, "Takeout 8", "Google Fotos", "Fotos von 2026")
	if err := os.MkdirAll(splitDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(splitDir, "20260102_142819.jpg"), []byte("jpeg"), 0600); err != nil {
		t.Fatal(err)
	}
	// Empty split part must remain ambiguous.
	if err := os.MkdirAll(filepath.Join(base, "Takeout 9", "Google Fotos"), 0700); err != nil {
		t.Fatal(err)
	}
	// Non-Takeout "Google Photos" folder without JSON must also remain ambiguous.
	if err := os.MkdirAll(filepath.Join(base, "Google Photos"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "Google Photos", "lone.jpg"), []byte("jpeg"), 0600); err != nil {
		t.Fatal(err)
	}

	root, err := Authorize(base, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	if err := root.WalkCollections(context.Background(), func(e Entry) error {
		if e.Collection != nil {
			found[e.Path] = e.Collection.Type
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if found["Takeout 8/Google Fotos"] != "google_photos_takeout" {
		t.Fatalf("expected Takeout 8/Google Fotos to be google_photos_takeout, got %+v", found)
	}
	if found["Takeout 9/Google Fotos"] != "ambiguous" {
		t.Fatalf("expected empty Takeout 9/Google Fotos to stay ambiguous, got %+v", found)
	}
	if found["Google Photos"] != "ambiguous" {
		t.Fatalf("expected standalone Google Photos without JSON to stay ambiguous, got %+v", found)
	}
}
