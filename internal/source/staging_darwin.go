package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func UploadRoot(library string, create bool) (Root, error) {
	base, err := filepath.EvalSymlinks(library)
	if err != nil {
		return Root{}, err
	}
	root, err := PrivateRoot(base)
	if err != nil {
		return Root{}, err
	}
	dir, err := root.writeParent("staging/uploads/.private", create)
	if err != nil {
		return Root{}, err
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return Root{}, err
	}
	if info.Mode().Perm() != 0700 {
		return Root{}, fmt.Errorf("private upload staging requires mode 0700")
	}
	return PrivateRoot(filepath.Join(base, "staging", "uploads"))
}

// StageChunk only writes an exclusive new file or the journal's owned inode.
func (root Root) StageChunk(ctx context.Context, name string, owned *Signature, offset, length int64, hash string, input io.Reader) (out Signature, result error) {
	if offset < 0 || length < 0 || length > 8<<20 || offset+length > MaxBytes {
		return out, fmt.Errorf("invalid upload chunk bounds")
	}
	parent, err := root.writeParent(name, false)
	if err != nil {
		return out, err
	}
	defer parent.Close()
	flags := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if owned == nil {
		flags |= unix.O_CREAT | unix.O_EXCL
		if offset != 0 {
			return out, fmt.Errorf("unowned upload offset")
		}
	}
	fd, err := unix.Openat(int(parent.Fd()), path.Base(name), flags, 0600)
	if err != nil {
		return out, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer func() { result = errors.Join(result, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return out, err
	}
	before, err := signature(info)
	if err != nil {
		return out, err
	}
	if owned != nil && !SameObject(before, *owned) {
		return out, fmt.Errorf("upload identity changed")
	}
	if before.Size < offset {
		return out, fmt.Errorf("upload prefix shortened")
	}
	if err := file.Truncate(offset); err != nil {
		return out, err
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return out, err
	}
	actual, err := hashStream(ctx, file, input, length)
	if err != nil || actual != hash {
		return out, errors.Join(fmt.Errorf("upload chunk checksum/length mismatch"), err, file.Truncate(offset), durableFile(file))
	}
	if err := durableFile(file); err != nil {
		return out, err
	}
	if err := parent.Sync(); err != nil {
		return out, err
	}
	info, err = file.Stat()
	if err != nil {
		return out, err
	}
	return signature(info)
}

func (root Root) RemoveStaged(name string, owned Signature) error {
	parent, err := root.writeParent(name, false)
	if err != nil {
		return err
	}
	defer parent.Close()
	current, err := root.Inspect(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !SameObject(current, owned) {
		return fmt.Errorf("upload identity changed; staging retained")
	}
	if err := unix.Unlinkat(int(parent.Fd()), path.Base(name), 0); err != nil {
		return err
	}
	return parent.Sync()
}
