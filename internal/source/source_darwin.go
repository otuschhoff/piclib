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
	"sync"
	"syscall"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const MaxBytes int64 = 8 << 30

type Failure struct {
	Code      string
	Retryable bool
}

func (e *Failure) Error() string         { return e.Code }
func fail(code string, retry bool) error { return &Failure{code, retry} }

func Classify(err error) *Failure {
	var failure *Failure
	if errors.As(err, &failure) {
		return failure
	}
	switch {
	case errors.Is(err, os.ErrPermission):
		return &Failure{"permission_denied", false}
	case errors.Is(err, os.ErrNotExist):
		return &Failure{"file_missing", false}
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENOTDIR):
		return &Failure{"unsafe_path", false}
	case errors.Is(err, unix.EIO), errors.Is(err, unix.ENXIO), errors.Is(err, unix.ESTALE), errors.Is(err, unix.EBUSY), errors.Is(err, unix.ETIMEDOUT):
		return &Failure{"source_unavailable", true}
	default:
		return &Failure{"source_io_error", false}
	}
}

type Identity struct {
	Device uint64
	Inode  uint64
}
type Signature struct {
	Identity   Identity
	VolumeUUID string `json:",omitempty"`
	Birth      int64  `json:",omitempty"`
	Size       int64
	Modified   int64
	Changed    int64
	Mode       uint32
}
type Root struct {
	Path          string
	Identity      Identity
	CaseSensitive bool
	VolumeUUID    string `json:",omitempty"`
}
type Result struct {
	SHA256 string
	Bytes  int64
}

func Relative(name string) error {
	if !utf8.ValidString(name) || len(name) > 4096 || name == "" || name == "." || name == ".." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") || path.Clean(name) != name {
		return fail("unsafe_path", false)
	}
	for _, component := range strings.Split(name, "/") {
		for _, suffix := range []string{".photoslibrary", ".aplibrary", ".photolibrary"} {
			if strings.HasSuffix(strings.ToLower(component), suffix) {
				return fail("apple_package_requires_inspection", false)
			}
		}
	}
	return nil
}

func signature(info os.FileInfo) (Signature, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Signature{}, fail("identity_unavailable", false)
	}
	if stat.Flags&unix.SF_DATALESS != 0 {
		return Signature{}, fail("source_offline", true)
	}
	if !info.Mode().IsRegular() || stat.Nlink != 1 {
		return Signature{}, fail("unsafe_file", false)
	}
	return Signature{Identity: Identity{uint64(uint32(stat.Dev)), stat.Ino}, Birth: stat.Birthtimespec.Nano(), Size: info.Size(), Modified: info.ModTime().UnixNano(), Changed: stat.Ctimespec.Nano(), Mode: uint32(stat.Mode)}, nil
}

func (root Root) signature(info os.FileInfo) (Signature, error) {
	result, err := signature(info)
	if err != nil {
		return Signature{}, err
	}
	result.VolumeUUID = root.VolumeUUID
	return result, nil
}

func directory(absolute string) (*os.File, error) {
	if !filepath.IsAbs(absolute) || filepath.Clean(absolute) != absolute || strings.ContainsRune(absolute, 0) {
		return nil, fail("unsafe_path", false)
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(absolute, "/"), "/") {
		if part == "" {
			continue
		}
		var before unix.Stat_t
		if err := unix.Fstatat(fd, part, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			unix.Close(fd)
			return nil, err
		}
		if before.Flags&unix.SF_DATALESS != 0 {
			unix.Close(fd)
			return nil, fail("source_offline", true)
		}
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), absolute), nil
}

func Authorize(absolute, library string) (Root, error) {
	if !filepath.IsAbs(absolute) {
		return Root{}, fail("unsafe_path", false)
	}
	// Resolve only trusted OS-selected root aliases, never untrusted relative paths.
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return Root{}, err
	}
	canonical, err = filepath.Abs(canonical)
	if err != nil {
		return Root{}, err
	}
	private, err := filepath.EvalSymlinks(library)
	if err != nil {
		return Root{}, err
	}
	inside := func(a, b string) bool {
		rel, err := filepath.Rel(a, b)
		return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, "../"))
	}
	if canonical == "/" || inside(canonical, private) || inside(private, canonical) {
		return Root{}, fail("library_overlap", false)
	}
	if err := Relative(strings.TrimPrefix(canonical, "/")); err != nil {
		return Root{}, err
	}
	file, err := directory(canonical)
	if err != nil {
		return Root{}, err
	}
	defer file.Close()
	caseSensitive, err := volume(file)
	if err != nil {
		return Root{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return Root{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Root{}, fail("identity_unavailable", false)
	}
	if stat.Flags&unix.SF_DATALESS != 0 {
		return Root{}, fail("source_offline", true)
	}
	privateFile, err := directory(private)
	if err != nil {
		return Root{}, err
	}
	privateInfo, err := privateFile.Stat()
	privateFile.Close()
	if err != nil {
		return Root{}, err
	}
	privateStat, ok := privateInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return Root{}, fail("identity_unavailable", false)
	}
	rootID := Identity{uint64(uint32(stat.Dev)), stat.Ino}
	privateID := Identity{uint64(uint32(privateStat.Dev)), privateStat.Ino}
	for _, check := range []struct {
		path string
		id   Identity
	}{{canonical, privateID}, {private, rootID}} {
		for current := check.path; ; current = filepath.Dir(current) {
			ancestor, err := directory(current)
			if err != nil {
				return Root{}, err
			}
			ancestorInfo, err := ancestor.Stat()
			ancestor.Close()
			if err != nil {
				return Root{}, err
			}
			id, ok := ancestorInfo.Sys().(*syscall.Stat_t)
			if !ok {
				return Root{}, fail("identity_unavailable", false)
			}
			if check.id == (Identity{uint64(uint32(id.Dev)), id.Ino}) {
				return Root{}, fail("library_overlap", false)
			}
			if current == "/" {
				break
			}
		}
	}
	uuid, err := volumeUUID(file)
	if err != nil {
		return Root{}, err
	}
	return Root{Path: canonical, Identity: Identity{uint64(uint32(stat.Dev)), stat.Ino}, CaseSensitive: caseSensitive, VolumeUUID: uuid}, nil
}

func (root Root) open(name string) (*os.File, error) {
	if err := Relative(name); err != nil {
		return nil, err
	}
	dir, err := directory(root.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fail("root_unavailable", true)
		}
		return nil, err
	}
	defer func() { dir.Close() }()
	caseSensitive, err := volume(dir)
	if err != nil {
		return nil, err
	}
	if caseSensitive != root.CaseSensitive {
		return nil, fail("root_policy_changed", false)
	}
	if err := root.checkVolume(dir); err != nil {
		return nil, err
	}
	info, err := dir.Stat()
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || root.Identity != (Identity{uint64(uint32(stat.Dev)), stat.Ino}) {
		return nil, fail("root_changed", false)
	}
	if stat.Flags&unix.SF_DATALESS != 0 {
		return nil, fail("source_offline", true)
	}
	parts := strings.Split(name, "/")
	for _, part := range parts[:len(parts)-1] {
		var before unix.Stat_t
		if err := unix.Fstatat(int(dir.Fd()), part, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, err
		}
		if before.Flags&unix.SF_DATALESS != 0 {
			return nil, fail("source_offline", true)
		}
		if before.Mode&unix.S_IFMT != unix.S_IFDIR {
			return nil, fail("unsafe_path", false)
		}
		fd, err := unix.Openat(int(dir.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		dir.Close()
		dir = os.NewFile(uintptr(fd), part)
		info, err := dir.Stat()
		if err != nil {
			return nil, err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || uint64(uint32(stat.Dev)) != root.Identity.Device {
			return nil, fail("mount_boundary", false)
		}
		if stat.Flags&unix.SF_DATALESS != 0 {
			return nil, fail("source_offline", true)
		}
	}
	var before unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), parts[len(parts)-1], &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}
	if before.Flags&unix.SF_DATALESS != 0 {
		return nil, fail("source_offline", true)
	}
	if before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 {
		return nil, fail("unsafe_file", false)
	}
	fd, err := unix.Openat(int(dir.Fd()), parts[len(parts)-1], unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	info, err = file.Stat()
	if err == nil {
		var sig Signature
		sig, err = signature(info)
		if err == nil && sig.Identity.Device != root.Identity.Device {
			err = fail("mount_boundary", false)
		}
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func (root Root) Inspect(name string) (Signature, error) {
	file, err := root.open(name)
	if err != nil {
		return Signature{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Signature{}, err
	}
	sig, err := root.signature(info)
	if err == nil && sig.Size > MaxBytes {
		return Signature{}, fail("file_too_large", false)
	}
	return sig, err
}

func (root Root) Available() error {
	file, err := directory(root.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fail("root_unavailable", true)
		}
		return err
	}
	defer file.Close()
	caseSensitive, err := volume(file)
	if err != nil {
		return err
	}
	if caseSensitive != root.CaseSensitive {
		return fail("root_policy_changed", false)
	}
	if err := root.checkVolume(file); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || root.Identity != (Identity{uint64(uint32(stat.Dev)), stat.Ino}) {
		return fail("root_changed", false)
	}
	if stat.Flags&unix.SF_DATALESS != 0 {
		return fail("source_offline", true)
	}
	return nil
}

type lock struct {
	token chan struct{}
	users int
}
type Verifier struct {
	mu    sync.Mutex
	locks map[Identity]*lock
}

func (v *Verifier) acquire(ctx context.Context, id Identity) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v.mu.Lock()
	if v.locks == nil {
		v.locks = make(map[Identity]*lock)
	}
	entry := v.locks[id]
	if entry == nil {
		entry = &lock{token: make(chan struct{}, 1)}
		v.locks[id] = entry
	}
	entry.users++
	v.mu.Unlock()
	release := func() {
		v.mu.Lock()
		entry.users--
		if entry.users == 0 {
			delete(v.locks, id)
		}
		v.mu.Unlock()
	}
	select {
	case entry.token <- struct{}{}:
		return func() { <-entry.token; release() }, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}

func (v *Verifier) Verify(ctx context.Context, root Root, name string, expected Signature, progress func(int64) error) (result Result, err error) {
	unlock, err := v.acquire(ctx, expected.Identity)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	file, err := root.open(name)
	if err != nil {
		return Result{}, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return Result{}, err
	}
	actual, err := root.signature(info)
	if err != nil {
		return Result{}, err
	}
	if !Matches(actual, expected) {
		return Result{}, fail("source_changed", false)
	}
	if actual.Size > MaxBytes {
		return Result{}, fail("file_too_large", false)
	}
	hash := sha256.New()
	buffer := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		n, readErr := file.Read(buffer)
		result.Bytes += int64(n)
		if result.Bytes > MaxBytes || result.Bytes > expected.Size {
			return Result{}, fail("source_changed", false)
		}
		if n > 0 {
			hash.Write(buffer[:n])
			if progress != nil {
				if err := progress(result.Bytes); err != nil {
					return Result{}, err
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return Result{}, readErr
		}
	}
	info, err = file.Stat()
	if err != nil {
		return Result{}, err
	}
	actual, err = root.signature(info)
	if err != nil {
		return Result{}, err
	}
	current, err := root.Inspect(name)
	if err != nil {
		return Result{}, err
	}
	if !Matches(actual, expected) || !Matches(current, expected) || result.Bytes != expected.Size {
		return Result{}, fail("source_changed", false)
	}
	result.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return result, nil
}

func (root Root) String() string {
	return fmt.Sprintf("authorized source %d:%d", root.Identity.Device, root.Identity.Inode)
}
