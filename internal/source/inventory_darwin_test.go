package source

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestInventoryExcludesPackagesAliasesAndPrivateDirectories(t *testing.T) {
	root, _, _ := fixture(t)
	for _, directory := range []string{"nested", ".piclib", "Album.photoslibrary", "renamed-package/database"} {
		if err := os.MkdirAll(filepath.Join(root.Path, directory), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"nested/photo.jpg", ".piclib/private.jpg", "Album.photoslibrary/original.jpg", "renamed-package/database/Photos.sqlite", "renamed-package/original.jpg"} {
		if err := os.WriteFile(filepath.Join(root.Path, name), []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root.Path, "nested"), filepath.Join(root.Path, "link")); err != nil {
		t.Fatal(err)
	}
	entries := map[string]Entry{}
	if err := root.Walk(context.Background(), func(e Entry) error { entries[e.Path] = e; return nil }); err != nil {
		t.Fatal(err)
	}
	if entries["nested/photo.jpg"].Kind != "image" || entries["Album.photoslibrary"].Kind != "apple" || entries["renamed-package"].Kind != "apple" {
		t.Fatalf("inventory classification: %+v", entries)
	}
	for _, private := range []string{".piclib/private.jpg", "Album.photoslibrary/original.jpg", "renamed-package/original.jpg", "link/photo.jpg"} {
		if _, found := entries[private]; found {
			t.Fatalf("excluded tree traversed: %s", private)
		}
	}
}
