package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewLibrary(t *testing.T) {
	first := NewLibrary(t)
	second := NewLibrary(t)
	if first.Root == second.Root {
		t.Fatal("test libraries share a directory")
	}
	for _, path := range []string{first.Sources, first.Managed, first.State} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() || filepath.Dir(path) != first.Root {
			t.Fatalf("unsafe test directory %q", path)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("test directory %q is accessible to other users", path)
		}
	}
}

func TestLibraryCleanup(t *testing.T) {
	var root string
	t.Run("owner", func(t *testing.T) {
		root = NewLibrary(t).Root
	})
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("temporary library was not cleaned: %v", err)
	}
}
