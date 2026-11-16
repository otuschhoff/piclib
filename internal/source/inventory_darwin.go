package source

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func Matches(actual, expected Signature) bool {
	if actual.VolumeUUID != "" && expected.VolumeUUID != "" {
		if actual.VolumeUUID != expected.VolumeUUID {
			return false
		}
		actual.Identity.Device = expected.Identity.Device
	}
	actual.VolumeUUID, expected.VolumeUUID = "", ""
	if expected.Birth == 0 {
		actual.Birth = 0
	}
	return actual == expected
}

func SameFileIdentity(actual, expected Signature) bool {
	if actual.Birth == 0 || expected.Birth == 0 || actual.Birth != expected.Birth || actual.Identity.Inode != expected.Identity.Inode {
		return false
	}
	if actual.VolumeUUID != "" && expected.VolumeUUID != "" {
		return actual.VolumeUUID == expected.VolumeUUID
	}
	return actual.Identity.Device == expected.Identity.Device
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
		actual, err := root.signature(info)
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

func (root Root) Walk(ctx context.Context, visit func(Entry) error, workers ...int) error {
	return root.walk(ctx, "plain", "", visit, workers)
}

func (root Root) WalkCollections(ctx context.Context, visit func(Entry) error, workers ...int) error {
	return root.walk(ctx, "collections", "", visit, workers)
}

func (root Root) WalkTakeout(ctx context.Context, prefix string, visit func(Entry) error, workers ...int) error {
	if prefix != "" {
		if err := Relative(prefix); err != nil {
			return err
		}
	}
	return root.walk(ctx, "takeout", prefix, visit, workers)
}
