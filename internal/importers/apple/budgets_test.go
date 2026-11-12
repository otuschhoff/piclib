package apple

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInventoryBudgets(t *testing.T) {
	t.Run("source-bytes", func(t *testing.T) {
		root := t.TempDir()
		file, err := os.OpenFile(filepath.Join(root, "sparse-file"), os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(file.Truncate(maxSourceBytes+1), file.Close()); err != nil {
			t.Fatal(err)
		}
		if _, err := Inspect(context.Background(), root, true); err == nil || !strings.Contains(err.Error(), "source budget") {
			t.Fatal("unbounded source", err)
		}
	})
	t.Run("depth", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, strings.Repeat("x/", maxDepth+1)), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := Inspect(context.Background(), root, true); err == nil || !strings.Contains(err.Error(), "depth") {
			t.Fatal("unbounded nesting", err)
		}
	})
	t.Run("catalog-bytes", func(t *testing.T) {
		root := t.TempDir()
		file, err := os.OpenFile(filepath.Join(root, "large.sqlite"), os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(file.Truncate(maxCatalogBytes+1), file.Close()); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(root, "large.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		source, err := os.OpenRoot(root)
		if err != nil {
			t.Fatal(err)
		}
		defer source.Close()
		if err := copyVerified(context.Background(), source, entry{name: "large.sqlite", info: info}, filepath.Join(t.TempDir(), "copy.sqlite")); err == nil {
			t.Fatal("unbounded catalog copy")
		}
	})
}
