//go:build darwin

package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"time"

	"golang.org/x/sys/unix"
)

const (
	apfsFilesystem = "apfs"
	cloneTagMaxLen = 8
)

var ErrCloneUnsupported = errors.New("source: copy-on-write clone deduplication requires two files on the same APFS volume")

func isAPFS(fd int) bool {
	var st unix.Statfs_t
	if err := unix.Fstatfs(fd, &st); err != nil {
		return false
	}
	name := bytes.TrimRight(st.Fstypename[:], "\x00")
	return string(name) == apfsFilesystem
}

// CloneDeduplicate replaces targetRel with a verified APFS copy-on-write clone
// of keeperRel on the same volume, keeping both paths intact while immediately
// releasing duplicate data blocks.
func (targetRoot Root) CloneDeduplicate(
	ctx context.Context,
	keeperRoot Root,
	keeperRel string,
	keeperSig Signature,
	targetRel string,
	targetSig Signature,
	expectedSHA256 string,
	tag string,
	permit func() error,
) (Signature, error) {
	if err := validateCloneInputs(keeperRel, targetRel, keeperSig, targetSig, permit); err != nil {
		return Signature{}, err
	}
	if err := verifyCloneHashes(ctx, keeperRoot, keeperRel, keeperSig, targetRoot, targetRel, targetSig, expectedSHA256); err != nil {
		return Signature{}, err
	}

	kParent, err := keeperRoot.writeParent(keeperRel, false)
	if err != nil {
		return Signature{}, err
	}
	tParent, err := targetRoot.writeParent(targetRel, false)
	if err != nil {
		return Signature{}, errors.Join(err, kParent.Close())
	}
	result, err := swapCloneInPlace(keeperRoot, keeperRel, keeperSig, targetRoot, targetRel, targetSig, kParent, tParent, tag, permit)
	return result, errors.Join(err, tParent.Close(), kParent.Close())
}

func validateCloneInputs(keeperRel, targetRel string, keeperSig, targetSig Signature, permit func() error) error {
	if err := Relative(keeperRel); err != nil {
		return err
	}
	if err := Relative(targetRel); err != nil {
		return err
	}
	if keeperSig.Identity.Device != targetSig.Identity.Device {
		return ErrCloneUnsupported
	}
	if SameObject(keeperSig, targetSig) {
		return errors.New("cannot clone-deduplicate hard-linked locations sharing one inode")
	}
	return permit()
}

func verifyCloneHashes(ctx context.Context, keeperRoot Root, keeperRel string, keeperSig Signature, targetRoot Root, targetRel string, targetSig Signature, expectedSHA256 string) error {
	kv, err := (&Verifier{}).Verify(ctx, keeperRoot, keeperRel, keeperSig, nil)
	if err != nil {
		return err
	}
	if kv.SHA256 != expectedSHA256 {
		return fail("keeper_content_changed", false)
	}
	tv, err := (&Verifier{}).Verify(ctx, targetRoot, targetRel, targetSig, nil)
	if err != nil {
		return err
	}
	if tv.SHA256 != expectedSHA256 {
		return fail("target_content_changed", false)
	}
	return nil
}

func swapCloneInPlace(
	keeperRoot Root,
	keeperRel string,
	keeperSig Signature,
	targetRoot Root,
	targetRel string,
	targetSig Signature,
	kParent, tParent interface {
		Fd() uintptr
		Sync() error
	},
	tag string,
	permit func() error,
) (Signature, error) {
	if !isAPFS(int(kParent.Fd())) || !isAPFS(int(tParent.Fd())) {
		return Signature{}, ErrCloneUnsupported
	}
	prefix := tag
	if len(prefix) > cloneTagMaxLen {
		prefix = prefix[:cloneTagMaxLen]
	}
	if prefix == "" {
		prefix = "dedupe"
	}
	base := path.Base(targetRel)
	tmpName := fmt.Sprintf(".piclib-clone-%s-%d-%s", prefix, time.Now().UnixNano(), base)
	tmpRel := tmpName
	if dir := path.Dir(targetRel); dir != "." {
		tmpRel = path.Join(dir, tmpName)
	}
	if err := permit(); err != nil {
		return Signature{}, err
	}
	if err := unix.Clonefileat(int(kParent.Fd()), path.Base(keeperRel), int(tParent.Fd()), tmpName, unix.CLONE_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EXDEV) {
			return Signature{}, errors.Join(ErrCloneUnsupported, err)
		}
		return Signature{}, err
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = unix.Unlinkat(int(tParent.Fd()), tmpName, 0)
		}
	}()

	clonedSig, err := targetRoot.Inspect(tmpRel)
	if err != nil || clonedSig.Size != targetSig.Size {
		return Signature{}, errors.Join(err, errors.New("cloned file size mismatch"))
	}
	curKeeper, err := keeperRoot.Inspect(keeperRel)
	if err != nil || !Matches(curKeeper, keeperSig) {
		return Signature{}, errors.Join(err, fail("keeper_changed", false))
	}
	curTarget, err := targetRoot.Inspect(targetRel)
	if err != nil || !Matches(curTarget, targetSig) {
		return Signature{}, errors.Join(err, fail("target_changed", false))
	}
	if err := permit(); err != nil {
		return Signature{}, err
	}
	if err := unix.Renameat(int(tParent.Fd()), tmpName, int(tParent.Fd()), base); err != nil {
		return Signature{}, err
	}
	cleanupTmp = false
	if err := tParent.Sync(); err != nil {
		return Signature{}, err
	}
	result, err := targetRoot.Inspect(targetRel)
	if err != nil || result.Size != targetSig.Size {
		return Signature{}, errors.Join(err, errors.New("cloned target inspection failed"))
	}
	return result, nil
}

// tryCloneToTemporary attempts a same-volume APFS copy-on-write clone of src/name
// into dstParent/tmpBase. It returns (false, nil) when APFS cloning is unavailable
// (different volume, non-APFS filesystem, or source changed) so Publish seamlessly
// falls back to verified byte-streaming copy.
func tryCloneToTemporary(src Root, name string, expected Signature, dstParent interface{ Fd() uintptr }, tmpBase string) (bool, error) {
	if !isAPFS(int(dstParent.Fd())) {
		return false, nil
	}
	var dstStat unix.Stat_t
	if err := unix.Fstat(int(dstParent.Fd()), &dstStat); err != nil {
		return false, nil
	}
	if uint64(uint32(dstStat.Dev)) != expected.Identity.Device {
		return false, nil
	}
	srcParent, err := src.writeParent(name, false)
	if err != nil {
		return false, nil
	}
	defer func() { _ = srcParent.Close() }()
	if !isAPFS(int(srcParent.Fd())) {
		return false, nil
	}
	if err := unix.Clonefileat(int(srcParent.Fd()), path.Base(name), int(dstParent.Fd()), tmpBase, unix.CLONE_NOFOLLOW); err != nil {
		if errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
			return false, nil
		}
		if errors.Is(err, unix.EEXIST) {
			return false, err
		}
		return false, nil
	}
	return true, nil
}
