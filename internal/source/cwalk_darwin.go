package source

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/otuschhoff/cwalk"
	"golang.org/x/sys/unix"
)

const MaxScanWorkers = 128

// cwalk schedules directories; this adapter retains descriptor-relative access,
// collection boundaries and whole-inventory change detection.
type inventoryFS struct {
	ctx          context.Context
	cancel       context.CancelCauseFunc
	root         Root
	mode, prefix string
	visit        func(Entry) error
	visitMu      sync.Mutex
	mu           sync.Mutex
	directories  map[string]os.FileInfo
	count        atomic.Int64
}

func (root Root) walk(ctx context.Context, mode, prefix string, visit func(Entry) error, configured []int) error {
	workers := 4
	if len(configured) > 1 || len(configured) == 1 && (configured[0] < 1 || configured[0] > MaxScanWorkers) {
		return fail("invalid_worker_limit", false)
	}
	if len(configured) == 1 {
		workers = configured[0]
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := root.Available(); err != nil {
		return err
	}
	workCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	adapter := &inventoryFS{ctx: workCtx, cancel: cancel, root: root, mode: mode, prefix: prefix, visit: visit, directories: make(map[string]os.FileInfo)}
	if prefix != "" {
		if _, err := adapter.Lstat("."); err != nil {
			return err
		}
	}
	walker := cwalk.NewWalkerWithFS(".", workers, cwalk.Callbacks{}, adapter)
	stop := context.AfterFunc(workCtx, walker.Stop)
	defer stop()
	defer walker.Stop()
	err := walker.Run()
	if cause := context.Cause(workCtx); cause != nil {
		return cause
	}
	if err != nil {
		return err
	}
	if err := adapter.verifyDirectories(workers); err != nil {
		return err
	}
	return root.Available()
}

func (f *inventoryFS) relative(name string) string {
	if name == "." {
		return f.prefix
	}
	return path.Join(f.prefix, name)
}

func sameDirectory(before, after os.FileInfo) bool {
	a, ok := before.Sys().(*syscall.Stat_t)
	b, ok2 := after.Sys().(*syscall.Stat_t)
	return ok && ok2 && a.Dev == b.Dev && a.Ino == b.Ino && a.Mtimespec == b.Mtimespec && a.Ctimespec == b.Ctimespec && b.Flags&unix.SF_DATALESS == 0
}

func (f *inventoryFS) remember(relative string, info os.FileInfo) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if before := f.directories[relative]; before != nil && !sameDirectory(before, info) {
		return fail("inventory_changed", true)
	}
	f.directories[relative] = info
	return nil
}

func (f *inventoryFS) Lstat(name string) (info os.FileInfo, result error) {
	defer func() {
		if result != nil {
			f.cancel(result)
		}
	}()
	if err := f.ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := f.root.collectionDirectory(f.relative(name))
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, dir.Close()) }()
	info, err = dir.Stat()
	if err != nil {
		return nil, err
	}
	return info, f.remember(f.relative(name), info)
}

func (f *inventoryFS) emit(item Entry) error {
	// Callers retain the original serialized callback contract and backpressure.
	f.visitMu.Lock()
	defer f.visitMu.Unlock()
	if err := f.ctx.Err(); err != nil {
		return err
	}
	return f.visit(item)
}

func (f *inventoryFS) ReadDir(name string) ([]os.DirEntry, error) {
	entries, err := f.ReadDirPlus(name)
	out := make([]os.DirEntry, len(entries))
	for index, entry := range entries {
		out[index] = entry.Entry
	}
	return out, err
}

func (f *inventoryFS) ReadDirPlus(name string) ([]cwalk.DirEntryInfo, error) {
	entries, err := f.readDirectory(f.relative(name))
	if err != nil {
		f.cancel(err)
	}
	return entries, err
}

func (f *inventoryFS) readDirectory(relative string) (out []cwalk.DirEntryInfo, result error) {
	if err := f.ctx.Err(); err != nil {
		return nil, err
	}
	depth := strings.TrimPrefix(strings.TrimPrefix(relative, f.prefix), "/")
	if depth != "" && strings.Count(depth, "/")+1 > 128 {
		return nil, fail("inventory_depth_limit", false)
	}
	dir, err := f.root.collectionDirectory(relative)
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, dir.Close()) }()
	before, err := dir.Stat()
	if err != nil {
		return nil, err
	}
	if err := f.remember(relative, before); err != nil {
		return nil, err
	}
	if f.mode == "collections" {
		boundary, err := collectionAt(f.ctx, dir, relative)
		if err != nil {
			return nil, err
		}
		if boundary != nil {
			return nil, f.emit(Entry{Path: relative, Kind: "collection", Collection: boundary})
		}
	}
	if f.mode == "plain" && appleDirectory(dir) {
		if relative == f.prefix {
			return nil, fail("apple_package_requires_inspection", false)
		}
		return nil, f.emit(Entry{Path: relative, Kind: "apple", Error: "apple_package_requires_inspection"})
	}
	for {
		if err := f.ctx.Err(); err != nil {
			return nil, err
		}
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			if f.count.Add(1) > 1_000_000 {
				return nil, fail("inventory_entry_limit", false)
			}
			item := Entry{Path: path.Join(relative, entry.Name()), Kind: "ignored"}
			if f.mode == "collections" && namedApple(entry.Name()) != "" {
				boundary := collectionEvidence(item.Path, namedApple(entry.Name()), []string{"Apple package extension; schema unsupported"})
				item.Kind, item.Collection = "collection", &boundary
			} else if err := Relative(item.Path); err != nil {
				item.Error = Classify(err).Code
				if item.Error == "apple_package_requires_inspection" {
					item.Kind = "apple"
				}
			} else {
				var stat unix.Stat_t
				if err := unix.Fstatat(int(dir.Fd()), entry.Name(), &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
					return nil, err
				}
				if stat.Mode&unix.S_IFMT == unix.S_IFDIR {
					if stat.Flags&unix.SF_DATALESS != 0 {
						return nil, fail("source_offline", true)
					}
					if uint64(uint32(stat.Dev)) != f.root.Identity.Device {
						item.Error = "mount_boundary"
					} else if entry.Name() == ".piclib" || entry.Name() == ".piclib-cache" || entry.Name() == ".piclib-recovery" {
						item.Error = "application_directory"
					} else {
						info, err := f.childDirectory(dir, entry.Name(), item.Path, stat)
						if err != nil {
							return nil, err
						}
						out = append(out, cwalk.DirEntryInfo{Entry: fs.FileInfoToDirEntry(info), Info: info})
						continue
					}
				} else if f.mode == "collections" && stat.Mode&unix.S_IFMT == unix.S_IFREG && IsTakeoutZipName(entry.Name()) {
					boundary := collectionEvidence(item.Path, "google_photos_takeout_zip", []string{"Google Takeout ZIP archive filename pattern (" + entry.Name() + "); stage or extract to import"})
					item.Kind, item.Collection = "collection", &boundary
				} else {
					item = f.fileEntry(item, stat)
				}
			}
			if err := f.emit(item); err != nil {
				return nil, err
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	after, err := dir.Stat()
	if err != nil {
		return nil, err
	}
	if !sameDirectory(before, after) {
		return nil, fail("inventory_changed", true)
	}
	return out, nil
}

func (f *inventoryFS) childDirectory(parent *os.File, name, relative string, before unix.Stat_t) (info os.FileInfo, result error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	child := os.NewFile(uintptr(fd), name)
	defer func() { result = errors.Join(result, child.Close()) }()
	var opened unix.Stat_t
	if err := unix.Fstat(fd, &opened); err != nil {
		return nil, err
	}
	if opened.Dev != before.Dev || opened.Ino != before.Ino || opened.Flags&unix.SF_DATALESS != 0 {
		return nil, fail("inventory_changed", true)
	}
	info, err = child.Stat()
	if err != nil {
		return nil, err
	}
	return info, f.remember(relative, info)
}

func (f *inventoryFS) fileEntry(item Entry, stat unix.Stat_t) Entry {
	switch strings.ToLower(path.Ext(item.Path)) {
	case ".jpg", ".jpeg", ".orf", ".png", ".tif", ".tiff":
		item.Kind = "image"
	case ".xmp", ".aae", ".thm":
		item.Kind = "sidecar"
	case ".json":
		if f.mode == "takeout" {
			item.Kind = "metadata"
		}
	case ".heic", ".heif", ".webp", ".gif", ".avif", ".dng", ".cr2", ".nef", ".arw":
		item.Kind, item.Error = "unsupported", "unsupported_format"
	}
	if f.mode == "takeout" && item.Kind == "ignored" && stat.Mode&unix.S_IFMT == unix.S_IFREG {
		item.Kind = "unsupported"
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 {
		item.Kind, item.Error = "ignored", "unsafe_file"
	} else if item.Kind == "image" || item.Kind == "sidecar" || item.Kind == "metadata" {
		var err error
		item.Signature, err = f.root.Inspect(item.Path)
		if err != nil {
			item.Error = Classify(err).Code
		}
	}
	return item
}

func (f *inventoryFS) verifyDirectories(workers int) error {
	all := make([]string, 0, len(f.directories))
	for name := range f.directories {
		all = append(all, name)
	}
	depth := func(name string) int {
		if name == "" {
			return -1
		}
		return strings.Count(name, "/")
	}
	sort.Slice(all, func(i, j int) bool { return depth(all[i]) > depth(all[j]) })
	// Verify ancestors only after all their descendants, as in the original
	// post-order walk; concurrent traversal must not shorten that safety window.
	for start := 0; start < len(all); {
		end := start + 1
		for end < len(all) && depth(all[end]) == depth(all[start]) {
			end++
		}
		batch := all[start:end]
		var next atomic.Int64
		var group sync.WaitGroup
		for range min(workers, len(batch)) {
			group.Go(func() {
				for {
					index := int(next.Add(1) - 1)
					if index >= len(batch) || f.ctx.Err() != nil {
						return
					}
					_, err := f.Lstat(strings.TrimPrefix(strings.TrimPrefix(batch[index], f.prefix), "/"))
					if err != nil {
						f.cancel(err)
						return
					}
				}
			})
		}
		group.Wait()
		if err := context.Cause(f.ctx); err != nil {
			return err
		}
		start = end
	}
	return nil
}
