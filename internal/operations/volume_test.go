//go:build operationvolume

package operations

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
	"golang.org/x/sys/unix"
)

func TestVolumeCrossDeviceMoveRestoreAndFullDisk(t *testing.T) {
	base := t.TempDir()
	image := filepath.Join(base, "synthetic.sparseimage")
	mount := filepath.Join(base, "mounted")
	run := func(arguments ...string) {
		t.Helper()
		out, err := exec.Command("hdiutil", arguments...).CombinedOutput()
		if err != nil {
			t.Fatalf("owned synthetic disk image: %v: %s", err, out)
		}
	}
	run("create", "-size", "128m", "-fs", "APFS", "-volname", "Piclib-Operation-Test", "-type", "SPARSE", image)
	run("attach", "-nobrowse", "-mountpoint", mount, image)
	defer run("detach", mount)
	t.Run("cross-device move and restore", func(t *testing.T) {
		dest := filepath.Join(mount, "cross-device")
		if err := os.Mkdir(dest, 0700); err != nil {
			t.Fatal(err)
		}
		e, op, original := operationFixtureAt(t, "move", dest, 0)
		ctx := context.Background()
		root, err := e.Source(ctx, op.Plan.Files[0])
		if err != nil {
			t.Fatal(err)
		}
		if root.Identity.Device == op.Plan.Destination.Source.Identity.Device {
			t.Fatal("cross-device test is not cross-device")
		}
		if _, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil); err != nil {
			t.Fatal(err)
		}
		current, err := e.Store.Operation(ctx, op.ID)
		if err != nil {
			t.Fatal(err)
		}
		current.Mode = "undo"
		if _, err := e.undo(ctx, current); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(original); err != nil || string(data) != "synthetic verified photo payload" {
			t.Fatal("cross-device restore differs", err)
		}
	})
	t.Run("actual ENOSPC keeps original and journals partial copy", func(t *testing.T) {
		dest := filepath.Join(mount, "full-disk")
		if err := os.Mkdir(dest, 0700); err != nil {
			t.Fatal(err)
		}
		e, op, original := operationFixtureAt(t, "move", dest, 512<<20)
		ctx := context.Background()
		_, err := e.run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, nil)
		if !errors.Is(err, unix.ENOSPC) {
			t.Fatal("actual full-disk failure not exercised", err)
		}
		current, err := e.Store.Operation(ctx, op.ID)
		if err != nil || current.State != "needs_review" {
			t.Fatal("disk-full journal lost", err)
		}
		if info, err := os.Stat(original); err != nil || info.Size() != 512<<20 {
			t.Fatal("disk-full operation retired original", err)
		}
		f := current.Plan.Files[0]
		if _, err := current.Plan.Destination.Source.Inspect(f.Destination); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("partial copy was published", err)
		}
		entries, err := e.Store.OperationEntries(ctx, op.ID)
		if err != nil || entries[0].Temporary == nil {
			t.Fatal("partial inode ownership not durable", err)
		}
		partial, err := current.Plan.Destination.Source.Inspect(f.Temporary)
		if err != nil || partial.Size <= 0 {
			t.Fatal("disk was not filled by actual partial write", err)
		}
	})
}
