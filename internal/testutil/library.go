package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

type Library struct {
	Root    string
	Sources string
	Managed string
	State   string
}

func NewLibrary(t testing.TB) Library {
	t.Helper()
	root := t.TempDir()
	library := Library{
		Root:    root,
		Sources: filepath.Join(root, "sources"),
		Managed: filepath.Join(root, "managed"),
		State:   filepath.Join(root, "state"),
	}
	for _, directory := range []string{library.Sources, library.Managed, library.State} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatalf("create test library directory: %v", err)
		}
	}
	return library
}
