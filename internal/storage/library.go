package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type LibraryLock struct{ file *os.File }

func LockLibrary(root string) (*LibraryLock, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create library state directory: %w", err)
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		return nil, fmt.Errorf("library state directory must be private (mode 0700): %s", root)
	}
	file, err := os.OpenFile(filepath.Join(root, ".piclib.lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open library lock: %w", err)
	}
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(fmt.Errorf("library lock must be a regular file"), err, file.Close())
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		closeErr := file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.Join(fmt.Errorf("library is already open by another process: %s", root), closeErr)
		}
		return nil, errors.Join(fmt.Errorf("lock library: %w", err), closeErr)
	}
	if err := os.Remove(filepath.Join(root, "browser-access.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Join(fmt.Errorf("remove stale browser access file: %w", err), file.Close())
	}
	return &LibraryLock{file: file}, nil
}

func (l *LibraryLock) Close() error {
	return l.file.Close()
}
