package apple

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/storage"
)

func writeFixture(t *testing.T, root, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func fixtureCatalog(t *testing.T, root, name string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"PRAGMA user_version=404",
		"PRAGMA application_id=1346978636",
		"CREATE TABLE piclib_synthetic_assets(id INTEGER PRIMARY KEY, caption TEXT, original_path TEXT, cloud_only INTEGER, trashed INTEGER)",
		"INSERT INTO piclib_synthetic_assets VALUES(1,'PRIVATE SYNTHETIC CAPTION','originals/local.jpg',0,0),(2,'cloud fixture','/Volumes/not-authorized/photo.jpg',1,0),(3,'trash fixture','originals/trash.jpg',0,1)",
		"CREATE TABLE piclib_synthetic_versions(id INTEGER PRIMARY KEY, asset INTEGER, edited INTEGER)",
		"INSERT INTO piclib_synthetic_versions VALUES(1,1,0),(2,1,1)",
		"CREATE TABLE piclib_synthetic_albums(id INTEGER PRIMARY KEY, title TEXT)",
		"INSERT INTO piclib_synthetic_albums VALUES(1,'Synthetic album')",
		"CREATE VIEW piclib_synthetic_view AS SELECT id FROM piclib_synthetic_assets",
	} {
		if _, err := db.Exec(query); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func sourceInventory(t *testing.T, source string) []entry {
	t.Helper()
	root, err := os.OpenRoot(source)
	if err != nil {
		t.Fatal(err)
	}
	entries, _, err := inventory(context.Background(), root)
	closeErr := root.Close()
	if err := errors.Join(err, closeErr); err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestUnknownCatalogIsNotAnAppleAdapter(t *testing.T) {
	for _, extension := range []string{".photoslibrary", ".aplibrary", ".migratedaplibrary", ".renamed"} {
		t.Run(extension, func(t *testing.T) {
			source := filepath.Join(t.TempDir(), "synthetic"+extension)
			fixtureCatalog(t, source, "database/unusual ? name.sqlite")
			writeFixture(t, source, "originals/local.jpg", []byte("synthetic original"))
			writeFixture(t, source, "resources/edited.jpg", []byte("synthetic preview"))
			writeFixture(t, source, "Info.plist", []byte(`<?xml version="1.0"?><plist><dict><key>synthetic</key><true/></dict></plist>`))
			writeFixture(t, source, "resources/binary.plist", []byte("bplist00synthetic-format-marker-not-a-valid-plist"))
			before := sourceInventory(t, source)
			report, err := Inspect(context.Background(), source, true)
			if err != nil {
				t.Fatal(err)
			}
			if report.Status != "unsupported-schema" || report.SourceType != "unidentified" || !report.SourceUnchanged || report.InventorySHA256 != digest(before) {
				t.Fatalf("false compatibility: %+v", report)
			}
			if report.ExpectedAssets != nil || report.Identity != nil || report.RequiredImportBytes != nil || report.ApplicationVersion != nil {
				t.Fatal("invented Apple metadata")
			}
			if len(report.Catalogs) != 1 || report.Catalogs[0].UserVersion != 404 || len(report.Catalogs[0].Tables) != 3 || len(report.Catalogs[0].SchemaSHA256) != 64 {
				t.Fatalf("schema inventory: %+v", report.Catalogs)
			}
			if report.Resources["originals"].Files != 1 || len(report.PropertyLists) != 2 || report.PropertyLists[0].Format != "xml" || report.PropertyLists[1].Format != "binary" {
				t.Fatalf("structural inventory: %+v", report)
			}
			for _, coverage := range report.Coverage {
				if coverage.Status != "unverified" {
					t.Fatal("unsupported metadata marked covered", coverage)
				}
			}
			data, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "PRIVATE SYNTHETIC CAPTION") || strings.Contains(string(data), "/Volumes/not-authorized") {
				t.Fatal("inspector exposed catalog row data")
			}
			if err := compare(before, sourceInventory(t, source)); err != nil {
				t.Fatal(err)
			}
			again, err := Inspect(context.Background(), source, true)
			if err != nil || again.InventorySHA256 != report.InventorySHA256 || again.Catalogs[0].SchemaSHA256 != report.Catalogs[0].SchemaSHA256 {
				t.Fatal("inspection was not repeatable", err)
			}
		})
	}
}

func TestIncompletePackageAndFormatHints(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "Masters/2013/example.orf", []byte("synthetic bytes, not a photograph"))
	writeFixture(t, root, "resources/moments/marker.plist", []byte("unknown"))
	report, err := Inspect(context.Background(), root, true)
	if err != nil || report.Status != "incomplete-package" || report.ExpectedAssets != nil || len(report.Catalogs) != 0 {
		t.Fatalf("incomplete: %+v %v", report, err)
	}
	if !report.SourceUnchanged || report.SourceFiles != 2 {
		t.Fatalf("inventory: %+v", report)
	}
	empty, err := Inspect(context.Background(), t.TempDir(), true)
	if err != nil || empty.Status != "unrecognized-package" {
		t.Fatalf("empty package: %+v %v", empty, err)
	}
	writeFixture(t, root, "database/Photos.sqlite", []byte("not SQLite; do not pretend it is supported"))
	bad, err := Inspect(context.Background(), root, true)
	if err != nil || bad.Status != "unsupported-catalog-format" || bad.Catalogs[0].Status != "unsupported-format" {
		t.Fatalf("non-SQLite: %+v %v", bad, err)
	}
}

func TestSourceSafetyAndCancellation(t *testing.T) {
	root := t.TempDir()
	if _, err := Inspect(context.Background(), root, false); err == nil {
		t.Fatal("accepted live/unconfirmed source")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Inspect(cancelled, root, true); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
	external := writeFixture(t, t.TempDir(), "secret", []byte("outside authorized root"))
	if err := os.Symlink(external, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(context.Background(), root, true); err == nil {
		t.Fatal("followed symlink")
	}
	rootLink := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(root, rootLink); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(context.Background(), rootLink, true); err == nil {
		t.Fatal("accepted root symlink")
	}
}

func TestSnapshotRefusesSourceChanges(t *testing.T) {
	source := t.TempDir()
	file := writeFixture(t, source, "database/catalog.sqlite", []byte("SQLite format 3\x00before"))
	before := sourceInventory(t, source)
	root, err := os.OpenRoot(source)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var catalog entry
	for _, e := range before {
		if e.name == "database/catalog.sqlite" {
			catalog = e
		}
	}
	if err := os.WriteFile(file, []byte("SQLite format 3\x00after modification"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyVerified(context.Background(), root, catalog, filepath.Join(t.TempDir(), "copy.sqlite")); err == nil {
		t.Fatal("staged a changed source")
	}
	if err := compare(before, sourceInventory(t, source)); err == nil {
		t.Fatal("source mutation was not detected")
	}
	writeFixture(t, source, "added-file", []byte("new"))
	if err := compare(before, sourceInventory(t, source)); err == nil {
		t.Fatal("entry addition was not detected")
	}
}

func TestTempDirectoryCannotWriteInsideSource(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "marker", []byte("source"))
	before := sourceInventory(t, root)
	t.Setenv("TMPDIR", root)
	if _, err := Inspect(context.Background(), root, true); err == nil || !strings.Contains(err.Error(), "inside source") {
		t.Fatal("unsafe staging location", err)
	}
	if err := compare(before, sourceInventory(t, root)); err != nil {
		t.Fatal(err)
	}
}

func TestReadonlyCatalogAndCorruption(t *testing.T) {
	root := t.TempDir()
	main := fixtureCatalog(t, root, "database/catalog.sqlite")
	db, err := openSnapshot(context.Background(), main)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.Exec("DELETE FROM piclib_synthetic_assets"); err == nil {
		db.Close()
		t.Fatal("snapshot connection allowed mutation")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(main, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.WriteAt([]byte{0xff, 0xff, 0xff, 0xff}, 100)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(context.Background(), root, true); err == nil {
		t.Fatal("corrupt SQLite catalog was accepted")
	}
}
