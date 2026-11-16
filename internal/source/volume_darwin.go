package source

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

var loadVolumeUUID = sync.OnceValues(func() (func(int32, *unix.Attrlist, *byte, uintptr, uint32) int32, error) {
	handle, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	address, err := purego.Dlsym(handle, "fgetattrlist")
	if err != nil {
		return nil, errors.Join(err, purego.Dlclose(handle))
	}
	var call func(int32, *unix.Attrlist, *byte, uintptr, uint32) int32
	purego.RegisterFunc(&call, address)
	return call, nil
})

func volumeUUID(file *os.File) (string, error) {
	call, err := loadVolumeUUID()
	if err != nil {
		return "", err
	}
	attrs := unix.Attrlist{Bitmapcount: 5, Volattr: unix.ATTR_VOL_UUID}
	var data [20]byte
	if status := call(int32(file.Fd()), &attrs, &data[0], uintptr(len(data)), 0); status != 0 {
		return "", fmt.Errorf("fgetattrlist volume UUID failed (status %d)", status)
	}
	if binary.LittleEndian.Uint32(data[:4]) != uint32(len(data)) || data == ([20]byte{20}) {
		return "", fail("volume_identity_unavailable", false)
	}
	uuid := data[4:]
	return fmt.Sprintf("%x-%x-%x-%x-%x", uuid[:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:]), nil
}

// BindVolume refreshes only the temporary device number of a proven root.
// Legacy roots may acquire a UUID only while their complete old identity matches.
func (root Root) BindVolume() (Root, error) {
	file, err := directory(root.Path)
	if err != nil {
		return Root{}, err
	}
	defer file.Close()
	sensitive, err := volume(file)
	if err != nil {
		return Root{}, err
	}
	stamp, err := directoryStamp(file)
	if err != nil {
		return Root{}, err
	}
	uuid, err := volumeUUID(file)
	if err != nil {
		return Root{}, err
	}
	if sensitive != root.CaseSensitive || stamp.Identity.Inode != root.Identity.Inode ||
		(root.VolumeUUID == "" && stamp.Identity != root.Identity) ||
		(root.VolumeUUID != "" && root.VolumeUUID != uuid) {
		return Root{}, fail("root_changed", false)
	}
	root.Identity, root.VolumeUUID = stamp.Identity, uuid
	return root, nil
}

func (root Root) checkVolume(file *os.File) error {
	if root.VolumeUUID == "" {
		return nil
	}
	uuid, err := volumeUUID(file)
	if err != nil {
		return err
	}
	if uuid != root.VolumeUUID {
		return fail("root_changed", false)
	}
	return nil
}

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
