package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestDriveProtectedDirectoryBlocksCurrentAndFutureRootGrants(t *testing.T) {
	for _, kind := range []string{"managed", "reference"} {
		t.Run(kind, func(t *testing.T) {
			store, library := testStore(t)
			parent := t.TempDir()
			private := filepath.Join(parent, "protected")
			if err := os.Mkdir(private, 0700); err != nil {
				t.Fatal(err)
			}
			if err := store.RegisterDriveProtectedPath(context.Background(), private); err != nil {
				t.Fatal(err)
			}
			child := filepath.Join(private, "child")
			if err := os.Mkdir(child, 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{parent, private, child} {
				if _, err := store.AddRoot(context.Background(), Root{Path: name, Kind: kind, CaseSensitive: true, Normalization: "NFC"}); !errors.Is(err, ErrRootOverlap) {
					t.Fatalf("private directory could be registered through AddRoot: %v", err)
				}
				root, err := source.Authorize(name, library)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := store.AuthorizeRoot(context.Background(), root); !errors.Is(err, ErrRootOverlap) {
					t.Fatalf("private directory could be captured by root %s: %v", filepath.Base(name), err)
				}
			}
			ordinary := t.TempDir()
			src, err := source.Authorize(ordinary, library)
			if err != nil {
				t.Fatal(err)
			}
			root, err := store.AuthorizeRoot(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.ConfigureRoot(context.Background(), root.ID, root.Revision, kind, false); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{ordinary, filepath.Join(ordinary, "would-be-private"), filepath.Dir(ordinary)} {
				if err := store.RegisterDriveProtectedPath(context.Background(), name); !errors.Is(err, ErrRootOverlap) {
					t.Fatalf("existing %s root captured by protected directory: %v", kind, err)
				}
			}
		})
	}
}

func TestDriveProtectedDirectoryResolvesTrustedAliasesAndMissingLeaves(t *testing.T) {
	for _, missing := range []bool{false, true} {
		name := "existing"
		if missing {
			name = "missing"
		}
		t.Run(name, func(t *testing.T) {
			store, library := testStore(t)
			base := t.TempDir()
			real, alias := filepath.Join(base, "real"), filepath.Join(base, "alias")
			if err := os.Mkdir(real, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, alias); err != nil {
				t.Fatal(err)
			}
			private := filepath.Join(real, "protected")
			if !missing {
				if err := os.Mkdir(private, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.RegisterDriveProtectedPath(context.Background(), filepath.Join(alias, "protected")); err != nil {
				t.Fatal(err)
			}
			if missing {
				if err := os.Mkdir(private, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, parent := range []string{real, alias} {
				for _, path := range []string{parent, filepath.Join(parent, "protected")} {
					raw, err := source.Authorize(path, library)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := store.AuthorizeRoot(context.Background(), raw); !errors.Is(err, ErrRootOverlap) {
						t.Fatalf("alias bypassed authorization fence: %v", err)
					}
					for _, kind := range []string{"managed", "reference"} {
						if _, err := store.AddRoot(context.Background(), Root{Path: path, Kind: kind, CaseSensitive: true, Normalization: "NFC"}); !errors.Is(err, ErrRootOverlap) {
							t.Fatalf("alias bypassed %s root registration fence: %v", kind, err)
						}
					}
				}
			}
		})
	}
}

func TestDriveProtectedDirectoryRejectsAliasedExistingRoots(t *testing.T) {
	for _, kind := range []string{"managed", "reference"} {
		t.Run(kind, func(t *testing.T) {
			store, _ := testStore(t)
			base := t.TempDir()
			real, alias := filepath.Join(base, "real"), filepath.Join(base, "alias")
			if err := os.Mkdir(real, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, alias); err != nil {
				t.Fatal(err)
			}
			if _, err := store.AddRoot(context.Background(), Root{Path: alias, Kind: kind, CaseSensitive: true, Normalization: "NFC"}); err != nil {
				t.Fatal(err)
			}
			if err := store.RegisterDriveProtectedPath(context.Background(), filepath.Join(real, "private")); !errors.Is(err, ErrRootOverlap) {
				t.Fatalf("canonical private path captured an aliased existing %s root: %v", kind, err)
			}
		})
	}
}
