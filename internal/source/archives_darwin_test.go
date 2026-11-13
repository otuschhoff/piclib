package source

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

func TestArchiveStagingByteBoundsAndOwnedCleanup(t *testing.T) {
	name := ".archive-source-" + uuid.NewString()
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(name) })
	library, err := filepath.Abs(name)
	if err != nil {
		t.Fatal(err)
	}
	base, err := ArchiveStagingRoot(library, true)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	stage, stamp, err := base.CreateArchiveStage(id)
	if err != nil {
		t.Fatal(err)
	}
	parts, _, opened, err := stage.ArchiveDirectory("parts", true)
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	file, initial, err := parts.CreateArchivePart("part-1.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteArchivePart(context.Background(), file, initial, bytes.NewReader(bytes.Repeat([]byte("x"), 100)), 10); err == nil {
		t.Fatal("oversized stream accepted")
	}
	info, err := file.Stat()
	file.Close()
	if err != nil || info.Size() > 10 {
		t.Fatal("byte limit exceeded on disk", info, err)
	}
	if _, _, err := parts.CreateArchivePart("part-1.zip"); !errors.Is(err, os.ErrExist) {
		t.Fatal("existing part was overwritten", err)
	}
	file, initial, err = parts.CreateArchivePart("part-2.zip")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := WriteArchivePart(ctx, file, initial, bytes.NewReader([]byte("x")), 10); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored", err)
	}
	file.Close()
	if err := base.RemoveArchiveStage(id, nil); err == nil {
		t.Fatal("unjournaled stage adopted for deletion")
	}
	changed := stamp
	changed.Birth++
	if _, opened, err := base.OpenArchiveStage(id, changed); err == nil {
		opened.Close()
		t.Fatal("different birth identity adopted")
	}
	if err := base.RemoveArchiveStage(id, &stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stage.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("owned cleanup did not remove stage", err)
	}
}
