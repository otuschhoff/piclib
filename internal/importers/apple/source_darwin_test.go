package apple

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type flagsInfo struct {
	os.FileInfo
	flags uint32
}

func (i flagsInfo) Sys() any { return &syscall.Stat_t{Flags: i.flags} }

func TestOfflinePlaceholdersAreNeverHydrated(t *testing.T) {
	if err := sourceAvailable(flagsInfo{flags: unix.SF_DATALESS}); err == nil {
		t.Fatal("dataless source was accepted for reading")
	}
	if err := sourceAvailable(flagsInfo{}); err != nil {
		t.Fatal("local file rejected", err)
	}
}

func TestSpecialFilesAreRejectedWithoutBlocking(t *testing.T) {
	root := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := Inspect(ctx, root, true); err == nil {
		t.Fatal("special file was accepted")
	}
}
