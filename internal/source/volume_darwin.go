package source

import (
	"os"

	"golang.org/x/sys/unix"
)

func volume(file *os.File) (bool, error) {
	var filesystem unix.Statfs_t
	if err := unix.Fstatfs(int(file.Fd()), &filesystem); err != nil {
		return false, err
	}
	if filesystem.Flags&unix.MNT_LOCAL == 0 {
		return false, fail("network_root_unsupported", false)
	}
	kind := unix.ByteSliceToString(filesystem.Fstypename[:])
	if kind != "apfs" && kind != "hfs" {
		return false, fail("filesystem_profile_unsupported", false)
	}
	// Darwin's _PC_CASE_SENSITIVE is 11 (sys/unistd.h); this query writes nothing.
	value, err := unix.Fpathconf(int(file.Fd()), 11)
	if err != nil {
		return false, err
	}
	if value != 0 && value != 1 {
		return false, fail("filesystem_profile_unsupported", false)
	}
	return value == 1, nil
}
