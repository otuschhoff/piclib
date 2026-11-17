package statistics

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLibraryAuxiliaryBoundedOwnedStorageAndNoSymlinkTraversal(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "staging"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "staging", "pending.jpg"), []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.jpg"), []byte("not counted"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "staging", "source")); err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{
		"cache/model.bin":                             5,
		"cache/thumbnails/aa/fixture.jpg":             23,
		"cache/previews/bb/fixture.jpg":               29,
		"preservation/backup.tar.gz":                  11,
		"preservation/export-fixture/run.json":        3,
		"preservation/export-fixture/portable.tar.gz": 13,
		"preservation/export-fixture/sidecars/1.xmp":  17,
		"preservation/export-fixture/media/1.jpg":     19,
		"recovery/spare.jpg":                          21,
	} {
		target := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}
	observe := LibraryAuxiliary(root)
	out, err := observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range out {
		if a.ID == "staging" && (a.Files != 2 || a.Bytes != 26 || a.State != "incomplete") {
			t.Fatal(a)
		}
		if a.ID == "backups" && (a.Bytes != 11 || a.State != "observed") {
			t.Fatal(a)
		}
		for id, size := range map[string]int64{"cache": 5, "manifests": 3, "exports": 13, "sidecars": 17, "recovery": 21} {
			if a.ID == id && (a.Bytes != size || a.State != "observed") {
				t.Fatal(a)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := observe(ctx); err == nil {
		t.Fatal("canceled auxiliary job kept observing")
	}
}
