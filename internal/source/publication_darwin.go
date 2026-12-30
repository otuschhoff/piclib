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
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// PrivateRoot is only for application-owned staging, never a user path grant.
func PrivateRoot(absolute string) (Root, error) {
	dir, err := directory(absolute)
	if err != nil {
		return Root{}, err
	}
	defer dir.Close()
	stamp, err := directoryStamp(dir)
	if err != nil {
		return Root{}, err
	}
	sensitive, err := volume(dir)
	if err != nil {
		return Root{}, err
	}
	return Root{Path: absolute, Identity: stamp.Identity, CaseSensitive: sensitive}, nil
}

func (root Root) writeParent(name string, create bool) (_ *os.File, result error) {
	if err := Relative(name); err != nil {
		return nil, err
	}
	if len(strings.Split(name, "/")) > 128 {
		return nil, fail("destination_depth_limit", false)
	}
	dir, err := root.planningDirectory()
	if err != nil {
		return nil, err
	}
	defer func() {
		if result != nil {
			dir.Close()
		}
	}()
	parts := strings.Split(name, "/")
	for _, part := range parts[:len(parts)-1] {
		if create {
			err := unix.Mkdirat(int(dir.Fd()), part, 0o700)
			if err != nil && !errors.Is(err, unix.EEXIST) {
				return nil, err
			}
			if err == nil {
				if err := dir.Sync(); err != nil {
					return nil, err
				}
			}
		}
		fd, err := unix.Openat(int(dir.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		next := os.NewFile(uintptr(fd), part)
		stamp, err := directoryStamp(next)
		if err != nil || stamp.Identity.Device != root.Identity.Device {
			next.Close()
			if err != nil {
				return nil, err
			}
			return nil, fail("mount_boundary", false)
		}
		if err := dir.Close(); err != nil {
			next.Close()
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func SameObject(a, b Signature) bool {
	if a.VolumeUUID != "" && b.VolumeUUID != "" {
		if a.VolumeUUID != b.VolumeUUID {
			return false
		}
		a.Identity.Device = b.Identity.Device
	}
	return a.Identity == b.Identity && a.Birth == b.Birth && a.Mode == b.Mode
}

func durableFile(file *os.File) error {
	if err := file.Sync(); err != nil {
		return err
	}
	_, err := unix.FcntlInt(file.Fd(), unix.F_FULLFSYNC, 0)
	return err
}

func hashStream(ctx context.Context, dst io.Writer, src io.Reader, expected int64) (string, error) {
	hash := sha256.New()
	buffer := make([]byte, 128<<10)
	var count int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, readErr := src.Read(buffer)
		count += int64(n)
		if count > expected || count > MaxBytes {
			return "", fail("source_changed", false)
		}
		if n > 0 {
			if _, err := hash.Write(buffer[:n]); err != nil {
				return "", err
			}
			if dst != nil {
				written, err := dst.Write(buffer[:n])
				if err != nil {
					return "", err
				}
				if written != n {
					return "", io.ErrShortWrite
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	if count != expected {
		return "", fail("source_changed", false)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Publish copies into an owned temporary inode, verifies both reads, and publishes
// with RENAME_EXCL. The durable temporary identity permits crash reconciliation
// without treating an unrelated equal-content destination as our publication.
func (root Root) Publish(ctx context.Context, src Root, name string, expected Signature, hash, temporary, destination string, owned *Signature, permit func() error, checkpoint func(string, Signature) error) (result Signature, err error) {
	if path.Dir(temporary) != path.Dir(destination) || temporary == destination || len(hash) != 64 {
		return result, fail("invalid_publication", false)
	}
	if err := permit(); err != nil {
		return result, err
	}
	if existing, lookup := root.Inspect(destination); lookup == nil {
		if owned == nil || !SameObject(existing, *owned) {
			return result, fail("destination_exists", false)
		}
		verified, err := (&Verifier{}).Verify(ctx, root, destination, existing, nil)
		if err != nil {
			return result, err
		}
		if verified.SHA256 != hash {
			return result, fail("published_content_changed", false)
		}
		return existing, checkpoint("published", existing)
	} else if !errors.Is(lookup, os.ErrNotExist) {
		return result, lookup
	}
	parent, err := root.writeParent(destination, true)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, parent.Close()) }()
	cloned := false
	if owned == nil {
		if ok, cloneErr := tryCloneToTemporary(src, name, expected, parent, path.Base(temporary)); cloneErr != nil {
			return result, cloneErr
		} else if ok {
			cloned = true
		}
	}
	flags := unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if cloned {
		flags |= unix.O_RDONLY
	} else {
		flags |= unix.O_RDWR
		if owned == nil {
			flags |= unix.O_CREAT | unix.O_EXCL
		}
	}
	fd, err := unix.Openat(int(parent.Fd()), path.Base(temporary), flags, 0o600)
	if err != nil {
		return result, err
	}
	file := os.NewFile(uintptr(fd), temporary)
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return result, err
	}
	initial, err := signature(info)
	if err != nil {
		return result, err
	}
	if owned != nil && !SameObject(initial, *owned) {
		return result, fail("temporary_identity_changed", false)
	}
	if err := parent.Sync(); err != nil {
		return result, err
	}
	if err := checkpoint("temporary", initial); err != nil {
		return result, err
	}
	if !cloned {
		if err := file.Truncate(0); err != nil {
			return result, err
		}
		err = (&Verifier{}).WithFile(ctx, src, name, expected, func(input *os.File) error {
			actual, err := hashStream(ctx, file, input, expected.Size)
			if err != nil {
				return err
			}
			if actual != hash {
				return fail("source_hash_changed", false)
			}
			return nil
		})
		if err != nil {
			return result, err
		}
		if err := durableFile(file); err != nil {
			return result, err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return result, err
		}
	}
	verified, err := hashStream(ctx, nil, file, expected.Size)
	if err != nil {
		return result, err
	}
	if verified != hash {
		return result, fail("copy_verification_failed", false)
	}
	if err := permit(); err != nil {
		return result, err
	}
	current, err := root.Inspect(temporary)
	if err != nil || !SameObject(initial, current) {
		return result, errors.Join(err, fail("temporary_identity_changed", false))
	}
	if err := checkpoint("verified", current); err != nil {
		return result, err
	}
	stable, err := root.Inspect(temporary)
	if err != nil {
		return result, err
	}
	if !Matches(stable, current) {
		return result, fail("temporary_content_changed", false)
	}
	original, err := src.Inspect(name)
	if err != nil {
		return result, err
	}
	if !Matches(original, expected) {
		return result, fail("source_changed", false)
	}
	if root.CaseSensitive {
		state, err := root.InspectDestination(ctx, []string{destination})
		if err != nil {
			return result, err
		}
		if state.ReadOnly || len(state.Collisions) > 0 || len(state.Issues) > 0 {
			return result, fail("destination_changed", false)
		}
	} else if _, lookup := root.Inspect(destination); lookup == nil {
		return result, fail("destination_changed", false)
	} else if !errors.Is(lookup, os.ErrNotExist) {
		return result, lookup
	}
	if err := permit(); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := unix.RenameatxNp(int(parent.Fd()), path.Base(temporary), int(parent.Fd()), path.Base(destination), unix.RENAME_EXCL); err != nil {
		return result, err
	}
	if err := parent.Sync(); err != nil {
		return result, err
	}
	result, err = root.Inspect(destination)
	if err != nil || !SameObject(initial, result) {
		return result, errors.Join(err, fail("publication_identity_changed", false))
	}
	return result, checkpoint("published", result)
}

// RecoverRename never unlinks data: source retirement and restore are exclusive,
// verified renames within the same root, including the root-local recovery area.
func (root Root) RecoverRename(ctx context.Context, from, to string, expected Signature, hash string, permit func() error) (result Signature, err error) {
	return root.recoverRename(ctx, from, to, expected, hash, true, permit)
}

// RecoverRenameVerified performs the same exclusive inode-verified rename as
// RecoverRename when the caller already verified the source bytes during the
// current operation and confirmed its inode/size/mtime signature is unchanged.
func (root Root) RecoverRenameVerified(ctx context.Context, from, to string, expected Signature, permit func() error) (result Signature, err error) {
	return root.recoverRename(ctx, from, to, expected, "", false, permit)
}

func (root Root) recoverRename(ctx context.Context, from, to string, expected Signature, hash string, verifyBytes bool, permit func() error) (result Signature, err error) {
	if err := permit(); err != nil {
		return result, err
	}
	if verifyBytes {
		verified, err := (&Verifier{}).Verify(ctx, root, from, expected, nil)
		if err != nil {
			return result, err
		}
		if verified.SHA256 != hash {
			return result, fail("recovery_content_changed", false)
		}
	}
	old, err := root.writeParent(from, false)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, old.Close()) }()
	next, err := root.writeParent(to, true)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, next.Close()) }()
	actual, err := root.Inspect(from)
	if err != nil || !Matches(actual, expected) {
		return result, errors.Join(err, fail("source_changed", false))
	}
	if err := permit(); err != nil {
		return result, err
	}
	if err := unix.RenameatxNp(int(old.Fd()), path.Base(from), int(next.Fd()), path.Base(to), unix.RENAME_EXCL); err != nil {
		return result, err
	}
	if err := errors.Join(old.Sync(), next.Sync()); err != nil {
		return result, err
	}
	result, err = root.Inspect(to)
	if err != nil || !SameObject(result, expected) {
		return result, errors.Join(err, fmt.Errorf("recovery rename identity changed; retained at %s", to))
	}
	return result, nil
}

const (
	recoveryDirPrefix = ".piclib-recovery/"
	purgeModeUnlink   = "unlink"
	purgeModeTrash    = "trash"
)

// RemoveRecovered permanently unlinks or moves to OS Trash a verified file
// strictly inside the root-local .piclib-recovery/ directory. When mode is
// "trash" and trashDir is empty, the user's ~/.Trash directory is used.
func (root Root) RemoveRecovered(ctx context.Context, relPath string, expected Signature, hash, mode, tag, trashDir string, permit func() error) error {
	if mode != purgeModeUnlink && mode != purgeModeTrash {
		return fmt.Errorf("unsupported recovery purge mode %q", mode)
	}
	if err := Relative(relPath); err != nil {
		return err
	}
	if !strings.HasPrefix(relPath, recoveryDirPrefix) {
		return fmt.Errorf("refusing to purge path outside %s: %s", recoveryDirPrefix, relPath)
	}
	if err := permit(); err != nil {
		return err
	}
	verified, err := (&Verifier{}).Verify(ctx, root, relPath, expected, nil)
	if err != nil {
		return err
	}
	if verified.SHA256 != hash {
		return fail("recovery_content_changed", false)
	}
	parent, err := root.writeParent(relPath, false)
	if err != nil {
		return err
	}
	actual, err := root.Inspect(relPath)
	if err != nil || !SameObject(actual, expected) {
		return errors.Join(err, fail("recovery_identity_changed", false), parent.Close())
	}
	if err := permit(); err != nil {
		return errors.Join(err, parent.Close())
	}
	base := path.Base(relPath)
	if mode == purgeModeUnlink {
		if err := unix.Unlinkat(int(parent.Fd()), base, 0); err != nil {
			return errors.Join(err, parent.Close())
		}
		return errors.Join(parent.Sync(), parent.Close())
	}
	moveErr := moveRecoveredToTrash(parent, base, expected.Size, tag, trashDir, permit)
	return errors.Join(moveErr, parent.Close())
}

func moveRecoveredToTrash(parent *os.File, base string, expectedSize int64, tag, trashPath string, permit func() error) error {
	if trashPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("resolve home directory for OS Trash: %w", err)
		}
		trashPath = filepath.Join(home, ".Trash")
	}
	trashPath = filepath.Clean(trashPath)
	if !filepath.IsAbs(trashPath) {
		return errors.New("trash directory must be an absolute path")
	}
	if err := os.MkdirAll(trashPath, 0o700); err != nil {
		return fmt.Errorf("prepare OS Trash directory: %w", err)
	}
	trashFD, err := unix.Open(trashPath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open OS Trash directory: %w", err)
	}
	trashDir := os.NewFile(uintptr(trashFD), trashPath)
	prefix := tag
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	if prefix == "" {
		prefix = "purge"
	}
	targetName := fmt.Sprintf("piclib-%s-%s", prefix, base)
	renameErr := unix.RenameatxNp(int(parent.Fd()), base, int(trashDir.Fd()), targetName, unix.RENAME_EXCL)
	if errors.Is(renameErr, unix.EEXIST) {
		targetName = fmt.Sprintf("piclib-%s-%d-%s", prefix, time.Now().UnixNano(), base)
		renameErr = unix.RenameatxNp(int(parent.Fd()), base, int(trashDir.Fd()), targetName, unix.RENAME_EXCL)
	}
	if renameErr == nil {
		return errors.Join(parent.Sync(), trashDir.Sync(), trashDir.Close())
	}
	if !errors.Is(renameErr, unix.EXDEV) {
		return errors.Join(renameErr, trashDir.Close())
	}
	copyErr := copyToTrashAndUnlink(parent, trashDir, base, targetName, expectedSize, permit)
	return errors.Join(copyErr, trashDir.Close())
}

func copyToTrashAndUnlink(parent, trashDir *os.File, base, targetName string, expectedSize int64, permit func() error) error {
	srcFD, err := unix.Openat(int(parent.Fd()), base, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	srcFile := os.NewFile(uintptr(srcFD), base)
	dstFD, err := unix.Openat(int(trashDir.Fd()), targetName, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return errors.Join(err, srcFile.Close())
	}
	dstFile := os.NewFile(uintptr(dstFD), targetName)
	n, copyErr := io.Copy(dstFile, srcFile)
	syncErr := dstFile.Sync()
	closeErr := errors.Join(dstFile.Close(), srcFile.Close())
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		_ = unix.Unlinkat(int(trashDir.Fd()), targetName, 0)
		return err
	}
	if n != expectedSize {
		_ = unix.Unlinkat(int(trashDir.Fd()), targetName, 0)
		return fmt.Errorf("trash copy size mismatch: got %d want %d", n, expectedSize)
	}
	if err := permit(); err != nil {
		return err
	}
	if err := unix.Unlinkat(int(parent.Fd()), base, 0); err != nil {
		return err
	}
	return errors.Join(parent.Sync(), trashDir.Sync())
}
