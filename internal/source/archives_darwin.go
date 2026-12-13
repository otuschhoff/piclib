package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

// ArchiveStagingRoot is application-owned storage, never a browser path grant.
func ArchiveStagingRoot(library string, create bool) (Root, error) {
	base, err := filepath.EvalSymlinks(library)
	if err != nil {
		return Root{}, err
	}
	root, err := PrivateRoot(base)
	if err != nil {
		return Root{}, err
	}
	parent, err := root.writeParent("staging/archives/.private", create)
	if err != nil {
		return Root{}, err
	}
	defer parent.Close()
	info, err := parent.Stat()
	if err != nil {
		return Root{}, err
	}
	if info.Mode().Perm() != 0o700 {
		return Root{}, fmt.Errorf("archive staging must be private")
	}
	return PrivateRoot(filepath.Join(base, "staging", "archives"))
}

func archiveStageID(id string) error {
	value, err := uuid.Parse(id)
	if err != nil || value.String() != id {
		return fmt.Errorf("canonical archive UUID required")
	}
	return nil
}

// SameDirectory ignores timestamps changed by our own child writes.
func SameDirectory(a, b DirectoryStamp) bool {
	return a.Identity == b.Identity && a.Birth == b.Birth && a.Mode == b.Mode
}

func (root Root) ArchiveStamp() (DirectoryStamp, error) {
	dir, err := root.planningDirectory()
	if err != nil {
		return DirectoryStamp{}, err
	}
	defer dir.Close()
	return directoryStamp(dir)
}

// CreateArchiveStage never adopts an existing inode. Journal the returned
// identity before writing file bytes or reopening any descendant.
func (base Root) CreateArchiveStage(id string) (Root, DirectoryStamp, error) {
	if err := archiveStageID(id); err != nil {
		return Root{}, DirectoryStamp{}, err
	}
	parent, err := base.planningDirectory()
	if err != nil {
		return Root{}, DirectoryStamp{}, err
	}
	defer parent.Close()
	if err := unix.Mkdirat(int(parent.Fd()), id, 0o700); err != nil {
		return Root{}, DirectoryStamp{}, err
	}
	if err := parent.Sync(); err != nil {
		return Root{}, DirectoryStamp{}, err
	}
	root, err := PrivateRoot(filepath.Join(base.Path, id))
	if err != nil {
		return Root{}, DirectoryStamp{}, err
	}
	dir, err := root.planningDirectory()
	if err != nil {
		return Root{}, DirectoryStamp{}, err
	}
	defer dir.Close()
	stamp, err := directoryStamp(dir)
	return root, stamp, err
}

// OpenArchiveStage verifies both the journaled directory and the opened os.Root.
func (base Root) OpenArchiveStage(id string, owned DirectoryStamp) (Root, *os.Root, error) {
	if err := archiveStageID(id); err != nil {
		return Root{}, nil, err
	}
	parent, err := base.writeParent(id+"/.private", false)
	if err != nil {
		return Root{}, nil, err
	}
	stamp, statErr := directoryStamp(parent)
	parent.Close()
	if statErr != nil {
		return Root{}, nil, statErr
	}
	if !SameDirectory(stamp, owned) || stamp.Mode&0o077 != 0 {
		return Root{}, nil, fmt.Errorf("archive stage identity changed")
	}
	root, err := PrivateRoot(filepath.Join(base.Path, id))
	if err != nil {
		return Root{}, nil, err
	}
	opened, err := os.OpenRoot(root.Path)
	if err != nil {
		return Root{}, nil, err
	}
	file, err := opened.Open(".")
	if err != nil {
		opened.Close()
		return Root{}, nil, err
	}
	again, err := directoryStamp(file)
	file.Close()
	if err != nil || !SameDirectory(again, owned) {
		opened.Close()
		return Root{}, nil, errors.Join(err, fmt.Errorf("archive stage identity changed"))
	}
	return root, opened, nil
}

func (root Root) ArchiveDirectory(name string, create bool) (Root, DirectoryStamp, *os.Root, error) {
	if name != "parts" && name != "expanded" {
		return Root{}, DirectoryStamp{}, nil, fmt.Errorf("invalid archive directory")
	}
	parent, err := root.planningDirectory()
	if err != nil {
		return Root{}, DirectoryStamp{}, nil, err
	}
	defer parent.Close()
	if create {
		if err := unix.Mkdirat(int(parent.Fd()), name, 0o700); err != nil {
			return Root{}, DirectoryStamp{}, nil, err
		}
		if err := parent.Sync(); err != nil {
			return Root{}, DirectoryStamp{}, nil, err
		}
	}
	child, err := PrivateRoot(filepath.Join(root.Path, name))
	if err != nil {
		return Root{}, DirectoryStamp{}, nil, err
	}
	dir, err := child.planningDirectory()
	if err != nil {
		return Root{}, DirectoryStamp{}, nil, err
	}
	stamp, err := directoryStamp(dir)
	dir.Close()
	if err != nil || stamp.Mode&0o077 != 0 {
		return Root{}, DirectoryStamp{}, nil, errors.Join(err, fmt.Errorf("archive directory must be private"))
	}
	opened, err := os.OpenRoot(child.Path)
	return child, stamp, opened, err
}

// CreateArchivePart returns a durable empty inode; journal sig before writing.
func (root Root) CreateArchivePart(name string) (*os.File, Signature, error) {
	parent, err := root.writeParent(name, false)
	if err != nil {
		return nil, Signature{}, err
	}
	defer parent.Close()
	fd, err := unix.Openat(int(parent.Fd()), path.Base(name), unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, Signature{}, err
	}
	file := os.NewFile(uintptr(fd), name)
	info, err := file.Stat()
	if err == nil {
		err = errors.Join(durableFile(file), parent.Sync())
	}
	if err != nil || info == nil {
		_ = file.Close()
		return nil, Signature{}, errors.Join(err, errors.New("archive file stat unavailable"))
	}
	sig, err := signature(info)
	if err != nil {
		file.Close()
		return nil, Signature{}, err
	}
	return file, sig, nil
}

func (root Root) OpenArchivePart(name string, owned Signature) (*os.File, error) {
	parent, err := root.writeParent(name, false)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	fd, err := unix.Openat(int(parent.Fd()), path.Base(name), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	info, err := file.Stat()
	if err == nil {
		var actual Signature
		actual, err = signature(info)
		if err == nil && !Matches(actual, owned) {
			err = fmt.Errorf("archive part identity or content changed")
		}
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// WriteArchivePart never writes beyond limit, including on malformed streams.
func WriteArchivePart(ctx context.Context, file *os.File, owned Signature, input io.Reader, limit int64) (Signature, string, error) {
	if limit <= 0 || limit > MaxBytes {
		return Signature{}, "", fmt.Errorf("invalid archive part limit")
	}
	info, err := file.Stat()
	if err != nil {
		return Signature{}, "", err
	}
	before, err := signature(info)
	if err != nil || !Matches(before, owned) || before.Size != 0 {
		return Signature{}, "", errors.Join(err, fmt.Errorf("archive part identity changed"))
	}
	hash := sha256.New()
	var count int64
	buffer := make([]byte, 32<<10)
	for {
		if err := ctx.Err(); err != nil {
			return Signature{}, "", err
		}
		n, readErr := input.Read(buffer[:min(int64(len(buffer)), limit-count+1)])
		if int64(n) > limit-count {
			return Signature{}, "", fmt.Errorf("archive compressed byte budget exceeded")
		}
		if n > 0 {
			if err := ctx.Err(); err != nil {
				return Signature{}, "", err
			}
			if _, err := file.Write(buffer[:n]); err != nil {
				return Signature{}, "", err
			}
			hash.Write(buffer[:n])
			count += int64(n)
		}
		if readErr != nil {
			if readErr != io.EOF {
				return Signature{}, "", readErr
			}
			break
		}
		if n == 0 {
			return Signature{}, "", io.ErrNoProgress
		}
	}
	if count == 0 {
		return Signature{}, "", fmt.Errorf("empty archive part")
	}
	if err := durableFile(file); err != nil {
		return Signature{}, "", err
	}
	info, err = file.Stat()
	if err != nil {
		return Signature{}, "", err
	}
	sig, err := signature(info)
	return sig, hex.EncodeToString(hash.Sum(nil)), err
}

// RemoveArchiveStage removes only a journaled stage, never an unowned inode.
func (base Root) RemoveArchiveStage(id string, owned *DirectoryStamp) error {
	if err := archiveStageID(id); err != nil {
		return err
	}
	parent, err := base.planningDirectory()
	if err != nil {
		return err
	}
	defer parent.Close()
	var info unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), id, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	if owned == nil {
		return fmt.Errorf("unjournaled archive stage retained; manual review required")
	}
	_, opened, err := base.OpenArchiveStage(id, *owned)
	if err != nil {
		return err
	}
	opened.Close()
	root, err := os.OpenRoot(base.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.RemoveAll(id); err != nil {
		return err
	}
	return parent.Sync()
}
