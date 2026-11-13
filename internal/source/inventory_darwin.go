package source

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func Matches(actual, expected Signature) bool {
	if expected.Birth == 0 {
		actual.Birth = 0
	}
	return actual == expected
}

func (v *Verifier) WithFile(ctx context.Context, root Root, name string, expected Signature, read func(*os.File) error) (result error) {
	unlock, err := v.acquire(ctx, expected.Identity)
	if err != nil {
		return err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := root.open(name)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	check := func() error {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		actual, err := signature(info)
		if err != nil {
			return err
		}
		if !Matches(actual, expected) {
			return fail("source_changed", false)
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	if err := read(file); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	current, err := root.Inspect(name)
	if err != nil {
		return err
	}
	if !Matches(current, expected) {
		return fail("source_changed", false)
	}
	return nil
}

type Entry struct {
	Path, Kind, Error string
	Signature         Signature
	Collection        *Collection
}

func appleDirectory(file *os.File) bool {
	var parent unix.Stat_t
	if unix.Fstat(int(file.Fd()), &parent) != nil {
		return false
	}
	for _, name := range []string{"database", "Database", "Aperture.aplib"} {
		var before unix.Stat_t
		if unix.Fstatat(int(file.Fd()), name, &before, unix.AT_SYMLINK_NOFOLLOW) != nil || before.Mode&unix.S_IFMT != unix.S_IFDIR || before.Dev != parent.Dev || before.Flags&unix.SF_DATALESS != 0 {
			continue
		}
		fd, err := unix.Openat(int(file.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		var stat unix.Stat_t
		if unix.Fstat(fd, &stat) != nil || stat.Dev != before.Dev || stat.Ino != before.Ino || stat.Flags&unix.SF_DATALESS != 0 {
			unix.Close(fd)
			continue
		}
		found := false
		for _, marker := range []string{"Photos.sqlite", "Library.apdb", "Aperture.apdb"} {
			if unix.Fstatat(fd, marker, &stat, unix.AT_SYMLINK_NOFOLLOW) == nil {
				found = true
			}
		}
		unix.Close(fd)
		if found {
			return true
		}
	}
	return false
}

func (root Root) Walk(ctx context.Context, visit func(Entry) error) error {
	return root.walk(ctx, "plain", "", visit)
}

func (root Root) WalkCollections(ctx context.Context, visit func(Entry) error) error {
	return root.walk(ctx, "collections", "", visit)
}

func (root Root) WalkTakeout(ctx context.Context, prefix string, visit func(Entry) error) error {
	if prefix != "" {
		if err := Relative(prefix); err != nil {
			return err
		}
	}
	return root.walk(ctx, "takeout", prefix, visit)
}

func (root Root) walk(ctx context.Context, mode, prefix string, visit func(Entry) error) error {
	if err := root.Available(); err != nil {
		return err
	}
	top, err := root.collectionDirectory(prefix)
	if err != nil {
		return err
	}
	defer top.Close()
	info, err := top.Stat()
	if err != nil {
		return err
	}
	pinned, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(uint32(pinned.Dev)) != root.Identity.Device || prefix == "" && root.Identity.Inode != pinned.Ino {
		return fail("root_changed", false)
	}
	if pinned.Flags&unix.SF_DATALESS != 0 {
		return fail("source_offline", true)
	}
	count := 0
	var walk func(*os.File, string, int) error
	walk = func(dir *os.File, relative string, depth int) error {
		if depth > 128 {
			return fail("inventory_depth_limit", false)
		}
		if mode == "collections" {
			boundary, err := collectionAt(ctx, dir, relative)
			if err != nil {
				return err
			}
			if boundary != nil {
				return visit(Entry{Path: relative, Kind: "collection", Collection: boundary})
			}
		}
		before, err := dir.Stat()
		if err != nil {
			return err
		}
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			entries, readErr := dir.ReadDir(128)
			for _, entry := range entries {
				count++
				if count > 1_000_000 {
					return fail("inventory_entry_limit", false)
				}
				name := path.Join(relative, entry.Name())
				item := Entry{Path: name, Kind: "ignored"}
				if mode == "collections" && namedApple(entry.Name()) != "" {
					boundary := collectionEvidence(name, namedApple(entry.Name()), []string{"Apple package extension; schema unsupported"})
					item.Kind, item.Collection = "collection", &boundary
					if err := visit(item); err != nil {
						return err
					}
					continue
				}
				if err := Relative(name); err != nil {
					item.Error = Classify(err).Code
					if item.Error == "apple_package_requires_inspection" {
						item.Kind = "apple"
					}
					if err := visit(item); err != nil {
						return err
					}
					continue
				}
				var stat unix.Stat_t
				if err := unix.Fstatat(int(dir.Fd()), entry.Name(), &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
					return err
				}
				if stat.Mode&unix.S_IFMT == unix.S_IFDIR {
					if stat.Flags&unix.SF_DATALESS != 0 {
						return fail("source_offline", true)
					}
					if uint64(uint32(stat.Dev)) != root.Identity.Device {
						item.Error = "mount_boundary"
						if err := visit(item); err != nil {
							return err
						}
						continue
					}
					if entry.Name() == ".piclib" || entry.Name() == ".piclib-cache" || entry.Name() == ".piclib-recovery" {
						item.Error = "application_directory"
						if err := visit(item); err != nil {
							return err
						}
						continue
					}
					fd, err := unix.Openat(int(dir.Fd()), entry.Name(), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
					if err != nil {
						return err
					}
					child := os.NewFile(uintptr(fd), name)
					var opened unix.Stat_t
					if err := unix.Fstat(fd, &opened); err != nil {
						child.Close()
						return err
					}
					if opened.Dev != stat.Dev || opened.Ino != stat.Ino || opened.Flags&unix.SF_DATALESS != 0 {
						child.Close()
						return fail("inventory_changed", true)
					}
					if mode == "plain" && appleDirectory(child) {
						item.Kind = "apple"
						item.Error = "apple_package_requires_inspection"
						err = visit(item)
					} else {
						err = walk(child, name, depth+1)
					}
					err = errors.Join(err, child.Close())
					if err != nil {
						item.Error = Classify(err).Code
						return errors.Join(err, visit(item))
					}
					continue
				}
				switch strings.ToLower(path.Ext(name)) {
				case ".jpg", ".jpeg", ".orf", ".png", ".tif", ".tiff":
					item.Kind = "image"
				case ".xmp", ".aae", ".thm":
					item.Kind = "sidecar"
				case ".json":
					if mode == "takeout" {
						item.Kind = "metadata"
					}
				case ".heic", ".heif", ".webp", ".gif", ".avif", ".dng", ".cr2", ".nef", ".arw":
					item.Kind = "unsupported"
					item.Error = "unsupported_format"
				}
				if mode == "takeout" && item.Kind == "ignored" && stat.Mode&unix.S_IFMT == unix.S_IFREG {
					item.Kind = "unsupported"
				}
				if stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 {
					item.Kind = "ignored"
					item.Error = "unsafe_file"
				} else if item.Kind == "image" || item.Kind == "sidecar" || item.Kind == "metadata" {
					item.Signature, err = root.Inspect(name)
					if err != nil {
						item.Error = Classify(err).Code
					}
				}
				if err := visit(item); err != nil {
					return err
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				return readErr
			}
		}
		after, err := dir.Stat()
		if err != nil {
			return err
		}
		a, ok := before.Sys().(*syscall.Stat_t)
		b, ok2 := after.Sys().(*syscall.Stat_t)
		if !ok || !ok2 || a.Ino != b.Ino || a.Dev != b.Dev || a.Mtimespec != b.Mtimespec || a.Ctimespec != b.Ctimespec {
			return fail("inventory_changed", true)
		}
		return nil
	}
	if mode == "plain" && appleDirectory(top) {
		return fail("apple_package_requires_inspection", false)
	}
	if err := walk(top, prefix, 0); err != nil {
		return err
	}
	return root.Available()
}
