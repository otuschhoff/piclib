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

var ErrCloneUnsupported = errors.New("source: copy-on-write clone deduplication requires two files on the same APFS volume")

func isAPFS(fd int) bool {
	var st unix.Statfs_t
	if err := unix.Fstatfs(fd, &st); err != nil {
		return false
	}
	name := bytes.TrimRight(st.Fstypename[:], "\x00")
	return string(name) == "apfs"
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
) (result Signature, err error) {
	if err := Relative(keeperRel); err != nil {
		return result, err
	}
	if err := Relative(targetRel); err != nil {
		return result, err
	}
	if keeperSig.Identity.Device != targetSig.Identity.Device {
		return result, ErrCloneUnsupported
	}
	if SameObject(keeperSig, targetSig) {
		return result, fmt.Errorf("cannot clone-deduplicate hard-linked locations sharing one inode")
	}
	if err := permit(); err != nil {
		return result, err
	}

	// Verify both live files match expected signatures and SHA-256 before cloning.
	kv, err := (&Verifier{}).Verify(ctx, keeperRoot, keeperRel, keeperSig, nil)
	if err != nil {
		return result, err
	}
	if kv.SHA256 != expectedSHA256 {
		return result, fail("keeper_content_changed", false)
	}
	tv, err := (&Verifier{}).Verify(ctx, targetRoot, targetRel, targetSig, nil)
	if err != nil {
		return result, err
	}
	if tv.SHA256 != expectedSHA256 {
		return result, fail("target_content_changed", false)
	}

	kParent, err := keeperRoot.writeParent(keeperRel, false)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, kParent.Close()) }()
	tParent, err := targetRoot.writeParent(targetRel, false)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, tParent.Close()) }()

	if !isAPFS(int(kParent.Fd())) || !isAPFS(int(tParent.Fd())) {
		return result, ErrCloneUnsupported
	}

	prefix := tag
	if len(prefix) > 8 {
		prefix = prefix[:8]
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
		return result, err
	}
	if err := unix.Clonefileat(int(kParent.Fd()), path.Base(keeperRel), int(tParent.Fd()), tmpName, unix.CLONE_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EXDEV) {
			return result, errors.Join(ErrCloneUnsupported, err)
		}
		return result, err
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = unix.Unlinkat(int(tParent.Fd()), tmpName, 0)
		}
	}()

	clonedSig, err := targetRoot.Inspect(tmpRel)
	if err != nil || clonedSig.Size != targetSig.Size {
		return result, errors.Join(err, fmt.Errorf("cloned file size mismatch"))
	}
	// Re-verify neither keeper nor target changed before the atomic swap.
	curKeeper, err := keeperRoot.Inspect(keeperRel)
	if err != nil || !Matches(curKeeper, keeperSig) {
		return result, errors.Join(err, fail("keeper_changed", false))
	}
	curTarget, err := targetRoot.Inspect(targetRel)
	if err != nil || !Matches(curTarget, targetSig) {
		return result, errors.Join(err, fail("target_changed", false))
	}
	if err := permit(); err != nil {
		return result, err
	}
	if err := unix.Renameat(int(tParent.Fd()), tmpName, int(tParent.Fd()), base); err != nil {
		return result, err
	}
	cleanupTmp = false
	if err := tParent.Sync(); err != nil {
		return result, err
	}
	result, err = targetRoot.Inspect(targetRel)
	if err != nil || result.Size != targetSig.Size {
		return result, errors.Join(err, fmt.Errorf("cloned target inspection failed"))
	}
	return result, nil
}
