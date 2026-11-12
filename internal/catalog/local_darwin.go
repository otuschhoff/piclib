package catalog

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func checkLocalFilesystem(path string) error {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return fmt.Errorf("check catalog filesystem: %w", err)
	}

	if stat.Flags&unix.MNT_LOCAL == 0 {
		return fmt.Errorf("catalog state must be on a local filesystem, not a network mount")
	}
	return nil
}

func checkCatalogFile(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 || stat.Flags&unix.SF_DATALESS != 0 {
		return fmt.Errorf("catalog files must be available local files without hardlinks")
	}
	return nil
}
