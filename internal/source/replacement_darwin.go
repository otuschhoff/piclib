package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"runtime"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// MetadataReplacement is an immutable, caller-journaled plan. Names are
// root-relative. Destination/Temporary share an existing directory.
// Recovery/BackupTemporary share a safely created root-local recovery directory;
// an empty BackupTemporary defaults to Recovery+".tmp".
// Old=nil permits only exclusive creation of a missing XMP sidecar.
// Recovery is an immutable pre-edit copy, distinct from Temporary, which retains
// the displaced original after a swap.
type MetadataReplacement struct {
	OrientationOnly bool
	Destination     string
	Temporary       string
	Recovery        string
	BackupTemporary string
	Old             *Signature
	OldSHA256       string
	NewSHA256       string
	NewBytes        int64
}

// ReplacementState must come from the caller's durable journal, never from
// content equality alone. New always identifies the new inode, even after it
// moves to Destination. No helper deletes a displaced or recovery file.
type ReplacementState struct {
	New       *Signature
	Recovery  *Signature
	Published *Signature
	Displaced *Signature
	// Canonical xattr hash; permission modes remain part of each Signature.
	FilesystemMetadataHash string
}

type ReplacementCheckpoint struct {
	Stage string
	State ReplacementState
}

const (
	ReplacementBackupTemporary = "backup_temporary"
	ReplacementBackupVerified  = "backup_verified"
	ReplacementTemporary       = "temporary"
	ReplacementVerified        = "verified"
	ReplacementPublished       = "published"
)

type ReplacementResult struct {
	State      ReplacementState
	Signature  Signature
	SHA256     string
	Reconciled bool
}

type MetadataBuilder func(context.Context, io.Reader, io.Writer) error
type ReplacementJournal func(ReplacementCheckpoint) error

func replacementHashValid(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == sha256.Size && strings.ToLower(s) == s
}

func (p MetadataReplacement) validate() error {
	if !replacementHashValid(p.NewSHA256) || p.NewBytes < 0 || p.NewBytes > MaxBytes {
		return fail("invalid_replacement", false)
	}
	ext := strings.ToLower(path.Ext(p.Destination))
	if ext != ".jpg" && ext != ".jpeg" && ext != ".xmp" && !(ext == ".orf" && p.OrientationOnly) {
		return fail("unsupported_metadata_target", false)
	}
	if p.OrientationOnly && (ext == ".xmp" || p.Old == nil) {
		return fail("invalid_replacement", false)
	}
	if ext == ".xmp" && p.NewBytes > 4<<20 {
		return fail("invalid_replacement", false)
	}
	if path.Dir(p.Temporary) != path.Dir(p.Destination) {
		return fail("invalid_replacement", false)
	}
	names := []string{p.Destination, p.Temporary}
	if p.Old != nil {
		if !replacementHashValid(p.OldSHA256) || p.Old.Size < 0 || p.Old.Size > MaxBytes {
			return fail("invalid_replacement", false)
		}
		if path.Dir(p.Recovery) != path.Dir(p.BackupTemporary) {
			return fail("invalid_replacement", false)
		}
		names = append(names, p.Recovery, p.BackupTemporary)
	} else if p.OldSHA256 != "" || p.Recovery != "" || p.BackupTemporary != "" || ext != ".xmp" {
		return fail("invalid_replacement", false)
	}
	seen := map[string]bool{}
	for _, name := range names {
		if Relative(name) != nil || seen[name] {
			return fail("invalid_replacement", false)
		}
		seen[name] = true
	}
	return nil
}

func replacementOpen(parent *os.File, name string, write, create bool) (*os.File, Signature, error) {
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if write {
		flags = unix.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	}
	if create {
		flags |= unix.O_CREAT | unix.O_EXCL
	}
	fd, err := unix.Openat(int(parent.Fd()), path.Base(name), flags, 0600)
	if err != nil {
		return nil, Signature{}, err
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := f.Stat()
	var sig Signature
	if err == nil {
		sig, err = signature(info)
	}
	if err == nil {
		err = replacementMetadataSupported(f)
	}
	if err != nil {
		return nil, Signature{}, errors.Join(err, f.Close())
	}
	return f, sig, nil
}

// Darwin's descriptor getattrlist syscall exposes ACLs not reliably included in
// listxattr. Reject rather than discard ACLs or BSD flags on replacement.
func replacementMetadataSupported(f *os.File) error {
	reject := func(err error) error {
		return errors.Join(fail("replacement_filesystem_metadata_unsupported", false), err)
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &stat); err != nil {
		return reject(err)
	}
	if stat.Flags != 0 || stat.Mode&07000 != 0 {
		return reject(nil)
	}
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &fs); err != nil {
		return reject(err)
	}
	kind := string(bytes.TrimRight(fs.Fstypename[:], "\x00"))
	if kind != "apfs" && kind != "hfs" {
		return reject(nil)
	}
	attr := unix.Attrlist{Bitmapcount: 5, Commonattr: unix.ATTR_CMN_RETURNED_ATTRS | unix.ATTR_CMN_EXTENDED_SECURITY}
	var data [256]byte
	_, _, errno := unix.Syscall6(unix.SYS_FGETATTRLIST, f.Fd(), uintptr(unsafe.Pointer(&attr)), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), unix.FSOPT_REPORT_FULLSIZE, 0)
	runtime.KeepAlive(&attr)
	runtime.KeepAlive(&data)
	runtime.KeepAlive(f)
	if errno != 0 {
		return reject(errno)
	}
	length := int(binary.LittleEndian.Uint32(data[:4]))
	if length < 24 || length > len(data) {
		return reject(nil)
	}
	// On supported local filesystems an absent returned attribute means no ACL.
	if binary.LittleEndian.Uint32(data[4:8])&unix.ATTR_CMN_EXTENDED_SECURITY == 0 {
		return nil
	}
	if length < 32 {
		return reject(nil)
	}
	offset := 24 + int(int32(binary.LittleEndian.Uint32(data[24:28])))
	size := int(binary.LittleEndian.Uint32(data[28:32]))
	if size == 0 {
		return nil
	}
	if offset < 32 || size < 44 || offset > length || size > length-offset {
		return reject(nil)
	}
	security := data[offset : offset+size]
	if binary.LittleEndian.Uint32(security[:4]) != 0x012cc16d {
		return reject(nil)
	}
	// NOACL is distinct from an explicitly empty ACL (which is unsupported).
	if binary.LittleEndian.Uint32(security[36:40]) != ^uint32(0) {
		return reject(nil)
	}
	for _, b := range security[4:36] {
		if b != 0 {
			return reject(nil)
		}
	}
	return nil
}

// Xattrs are copied opaquely with a deterministic hash. Resource forks or other
// attributes beyond these bounds fail closed before target publication.
const replacementMaxXattrBytes = 1 << 20
const replacementMaxXattrs = 128

func replacementAttributes(f *os.File) (map[string][]byte, string, error) {
	reject := func(err error) (map[string][]byte, string, error) {
		return nil, "", errors.Join(fail("replacement_xattrs_unsupported", false), err)
	}
	size, err := unix.Flistxattr(int(f.Fd()), nil)
	if err != nil || size < 0 || size > 64<<10 {
		return reject(err)
	}
	data := make([]byte, size)
	n, err := unix.Flistxattr(int(f.Fd()), data)
	if err != nil || n < 0 || n > len(data) {
		return reject(err)
	}
	attrs := map[string][]byte{}
	names := []string{}
	total := n
	for _, name := range strings.Split(string(data[:n]), "\x00") {
		if name == "" {
			continue
		}
		if len(names) >= replacementMaxXattrs || attrs[name] != nil {
			return reject(nil)
		}
		size, err := unix.Fgetxattr(int(f.Fd()), name, nil)
		if err != nil || size < 0 || size > replacementMaxXattrBytes-total {
			return reject(err)
		}
		value := make([]byte, size)
		read, err := unix.Fgetxattr(int(f.Fd()), name, value)
		if err != nil || read != size {
			return reject(err)
		}
		attrs[name] = value
		names = append(names, name)
		total += size
	}
	sort.Strings(names)
	h := sha256.New()
	var length [8]byte
	for _, name := range names {
		binary.LittleEndian.PutUint64(length[:], uint64(len(name)))
		h.Write(length[:])
		h.Write([]byte(name))
		binary.LittleEndian.PutUint64(length[:], uint64(len(attrs[name])))
		h.Write(length[:])
		h.Write(attrs[name])
	}
	return attrs, hex.EncodeToString(h.Sum(nil)), nil
}

func replacementCopyAttributes(f *os.File, want map[string][]byte) error {
	current, _, err := replacementAttributes(f)
	if err != nil {
		return err
	}
	for name := range current {
		if _, ok := want[name]; !ok {
			if err := unix.Fremovexattr(int(f.Fd()), name); err != nil {
				return errors.Join(fail("replacement_xattrs_unsupported", false), err)
			}
		}
	}
	for name, value := range want {
		if err := unix.Fsetxattr(int(f.Fd()), name, value, 0); err != nil {
			return errors.Join(fail("replacement_xattrs_unsupported", false), err)
		}
	}
	return nil
}

func replacementInspect(parent *os.File, name string) (Signature, error) {
	f, sig, err := replacementOpen(parent, name, false, false)
	if err != nil {
		return sig, err
	}
	return sig, f.Close()
}

func replacementVerify(ctx context.Context, parent *os.File, name string, owned Signature, size int64, want string, exact bool, metadataHash ...string) (sig Signature, result error) {
	f, sig, err := replacementOpen(parent, name, false, false)
	if err != nil {
		return sig, err
	}
	defer func() { result = errors.Join(result, f.Close()) }()
	if !SameObject(sig, owned) || exact && !Matches(sig, owned) || sig.Size != size {
		return sig, fail("replacement_identity_or_content_changed", false)
	}
	if len(metadataHash) > 0 {
		_, hash, err := replacementAttributes(f)
		if err != nil || hash != metadataHash[0] {
			return sig, errors.Join(err, fail("replacement_filesystem_metadata_changed", false))
		}
	}
	hash, err := hashStream(ctx, nil, f, size)
	if err != nil || hash != want {
		return sig, errors.Join(err, fail("replacement_content_changed", false))
	}
	info, err := f.Stat()
	if err != nil {
		return sig, err
	}
	after, err := signature(info)
	if err != nil {
		return sig, err
	}
	atName, err := replacementInspect(parent, name)
	if err != nil || !Matches(sig, after) || !Matches(sig, atName) {
		return sig, errors.Join(err, fail("replacement_changed_during_verification", false))
	}
	return sig, nil
}

type replacementWriter struct {
	ctx            context.Context
	file           *os.File
	limit, written int64
}

func (w *replacementWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(b)) > w.limit-w.written {
		return 0, fail("replacement_size_mismatch", false)
	}
	n, err := w.file.Write(b)
	w.written += int64(n)
	return n, err
}

// replacementPrepare only writes a brand-new inode or a journaled inode still
// exactly matching its empty creation signature. Ambiguous interrupted partial
// writes are retained, never truncated: retry with fresh journaled names.
func replacementPrepare(ctx context.Context, parent *os.File, name string, owned *Signature, size int64, hash string, mode uint32, attrs map[string][]byte, metadataHash *string, created, ready func(Signature) error, build func(io.Writer) error) (sig Signature, result error) {
	f, sig, err := replacementOpen(parent, name, true, owned == nil)
	if err != nil {
		return sig, err
	}
	defer func() { result = errors.Join(result, f.Close()) }()
	if owned != nil {
		if !replacementHashValid(*metadataHash) {
			return sig, fail("replacement_filesystem_metadata_basis_missing", false)
		}
		if !SameObject(sig, *owned) {
			return sig, fail("replacement_owned_identity_changed", false)
		}
		if sig.Size == size {
			verified, err := replacementVerify(ctx, parent, name, *owned, size, hash, false, *metadataHash)
			if err == nil {
				if err := durableFile(f); err != nil {
					return sig, err
				}
				if err := parent.Sync(); err != nil {
					return sig, err
				}
				return verified, ready(verified)
			}
		}
		if sig.Size != 0 || !Matches(sig, *owned) {
			return sig, fail("replacement_partial_or_external_edit_retained", false)
		}
	} else {
		if attrs != nil {
			if err := replacementCopyAttributes(f, attrs); err != nil {
				return sig, err
			}
		}
		_, actual, err := replacementAttributes(f)
		if err != nil {
			return sig, err
		}
		if *metadataHash == "" {
			*metadataHash = actual
		} else if actual != *metadataHash {
			return sig, fail("replacement_filesystem_metadata_changed", false)
		}
		if err := unix.Fchmod(int(f.Fd()), mode); err != nil {
			return sig, err
		}
		info, err := f.Stat()
		if err != nil {
			return sig, err
		}
		sig, err = signature(info)
		if err != nil {
			return sig, err
		}
		if err := durableFile(f); err != nil {
			return sig, err
		}
		if err := parent.Sync(); err != nil {
			return sig, err
		}
		if err := created(sig); err != nil {
			return sig, err
		}
	}
	out := &replacementWriter{ctx: ctx, file: f, limit: size}
	if err := build(out); err != nil {
		return sig, err
	}
	if out.written != size {
		return sig, fail("replacement_size_mismatch", false)
	}
	if err := durableFile(f); err != nil {
		return sig, err
	}
	info, err := f.Stat()
	if err != nil {
		return sig, err
	}
	current, err := signature(info)
	if err != nil {
		return sig, err
	}
	sig, err = replacementVerify(ctx, parent, name, current, size, hash, true, *metadataHash)
	if err != nil {
		return sig, err
	}
	if err := parent.Sync(); err != nil {
		return sig, err
	}
	return sig, ready(sig)
}

// ReplaceMetadata durably prepares an immutable recovery copy and an exclusive
// same-directory new inode, then uses RENAME_SWAP (existing target) or RENAME_EXCL
// (missing sidecar). Journal callbacks MUST commit durably before returning nil.
// Permit must check current authority/revisions; the caller owns operation locks.
//
// The builder streams at most NewBytes <= MaxBytes. Errors retain every inode.
// An owned complete candidate can be adopted on retry; an interrupted partial
// candidate requires fresh names and explicit caller reconciliation. No file is
// truncated or deleted, including on failure or rollback.
// Replacement permission bits match Old; private recovery/new sidecars are
// mode 0600. Xattrs are preserved opaquely (128 attributes, 1 MiB total limit).
// ACLs, BSD flags, special mode bits and filesystems other than APFS/HFS are
// rejected before staging; metadata checks repeat at final inode guards.
//
// macOS has no compare-and-swap rename against an inode signature. A concurrent
// external rename in the final check/swap window is detected afterward and the
// displaced file is retained at Temporary, not deleted or silently accepted.
// The caller must surface that conflict for recovery, not retry an unguarded
// swap-back. External noncooperating in-place writes cannot be prevented here.
func (root Root) ReplaceMetadata(ctx context.Context, p MetadataReplacement, state ReplacementState, build MetadataBuilder, permit func() error, journal ReplacementJournal) (out ReplacementResult, result error) {
	if ctx == nil || build == nil || permit == nil || journal == nil {
		return out, fail("invalid_replacement_callbacks", false)
	}
	if p.Old != nil && p.BackupTemporary == "" {
		p.BackupTemporary = p.Recovery + ".tmp"
	}
	if err := p.validate(); err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if err := permit(); err != nil {
		return out, err
	}
	var attributes map[string][]byte
	if p.Old != nil {
		f, err := root.open(p.Destination)
		if err != nil {
			return out, err
		}
		err = replacementMetadataSupported(f)
		var metadataHash string
		if err == nil {
			attributes, metadataHash, err = replacementAttributes(f)
		}
		err = errors.Join(err, f.Close())
		if err != nil {
			return out, err
		}
		if state.FilesystemMetadataHash == "" && state.New == nil && state.Recovery == nil {
			state.FilesystemMetadataHash = metadataHash
		}
		if state.FilesystemMetadataHash != metadataHash {
			return out, fail("replacement_filesystem_metadata_changed", false)
		}
	}
	parent, err := root.writeParent(p.Destination, false)
	if err != nil {
		return out, err
	}
	defer func() { result = errors.Join(result, parent.Close()); out.State = state }()
	backupParent := parent
	if p.Old != nil {
		backupParent, err = root.writeParent(p.Recovery, true)
		if err != nil {
			return out, err
		}
		defer func() { result = errors.Join(result, backupParent.Close()) }()
	}
	emit := func(stage string) error { return journal(ReplacementCheckpoint{Stage: stage, State: state}) }
	checkParent := func() error {
		current, err := root.writeParent(p.Destination, false)
		if err != nil {
			return err
		}
		defer current.Close()
		a, err := directoryStamp(parent)
		if err != nil {
			return err
		}
		b, err := directoryStamp(current)
		if err != nil {
			return err
		}
		if a.Identity != b.Identity || a.Birth != b.Birth {
			return fail("replacement_parent_changed", false)
		}
		if p.Old != nil {
			current, err := root.writeParent(p.Recovery, false)
			if err != nil {
				return err
			}
			defer current.Close()
			a, err := directoryStamp(backupParent)
			if err != nil {
				return err
			}
			b, err := directoryStamp(current)
			if err != nil {
				return err
			}
			if a.Identity != b.Identity || a.Birth != b.Birth {
				return fail("replacement_recovery_parent_changed", false)
			}
		}
		return nil
	}
	recoveryCheck := func() error {
		if p.Old == nil {
			return nil
		}
		if state.Recovery == nil {
			return fail("replacement_recovery_identity_missing", false)
		}
		_, err := replacementVerify(ctx, backupParent, p.Recovery, *state.Recovery, p.Old.Size, p.OldSHA256, false, state.FilesystemMetadataHash)
		return err
	}
	finish := func(reconciled bool) error {
		if state.New == nil {
			return fail("replacement_new_identity_missing", false)
		}
		published, err := replacementVerify(ctx, parent, p.Destination, *state.New, p.NewBytes, p.NewSHA256, false, state.FilesystemMetadataHash)
		if err != nil {
			return err
		}
		if err := recoveryCheck(); err != nil {
			return err
		}
		if p.Old != nil {
			displaced, err := replacementVerify(ctx, parent, p.Temporary, *p.Old, p.Old.Size, p.OldSHA256, false, state.FilesystemMetadataHash)
			if err != nil {
				return errors.Join(err, fail("replacement_swap_conflict_retained", false))
			}
			state.Displaced = &displaced
		} else if _, err := replacementInspect(parent, p.Temporary); !errors.Is(err, os.ErrNotExist) {
			return errors.Join(err, fail("replacement_temporary_reappeared", false))
		}
		if err := checkParent(); err != nil {
			return err
		}
		if err := parent.Sync(); err != nil {
			return err
		}
		state.Published = &published
		out.Signature = published
		out.SHA256 = p.NewSHA256
		out.Reconciled = reconciled
		return emit(ReplacementPublished)
	}
	destination, lookup := replacementInspect(parent, p.Destination)
	if lookup == nil && state.New != nil && SameObject(destination, *state.New) {
		err := finish(true)
		return out, err
	}
	if p.Old == nil {
		if !errors.Is(lookup, os.ErrNotExist) {
			return out, errors.Join(lookup, fail("destination_exists", false))
		}
	} else {
		if lookup != nil || !Matches(destination, *p.Old) {
			return out, errors.Join(lookup, fail("source_changed", false))
		}
		if _, err := replacementVerify(ctx, parent, p.Destination, *p.Old, p.Old.Size, p.OldSHA256, true, state.FilesystemMetadataHash); err != nil {
			return out, err
		}
		if existing, lookup := replacementInspect(backupParent, p.Recovery); lookup == nil {
			if state.Recovery == nil || !SameObject(existing, *state.Recovery) {
				return out, fail("replacement_recovery_unowned", false)
			}
			if err := recoveryCheck(); err != nil {
				return out, err
			}
		} else if !errors.Is(lookup, os.ErrNotExist) {
			return out, lookup
		} else {
			_, err := replacementPrepare(ctx, backupParent, p.BackupTemporary, state.Recovery, p.Old.Size, p.OldSHA256, 0600, attributes, &state.FilesystemMetadataHash,
				func(sig Signature) error { state.Recovery = &sig; return emit(ReplacementBackupTemporary) },
				func(sig Signature) error { state.Recovery = &sig; return emit(ReplacementBackupVerified) },
				func(w io.Writer) error {
					return (&Verifier{}).WithFile(ctx, root, p.Destination, *p.Old, func(f *os.File) error {
						hash, err := hashStream(ctx, w, f, p.Old.Size)
						if err != nil || hash != p.OldSHA256 {
							return errors.Join(err, fail("source_hash_changed", false))
						}
						return nil
					})
				})
			if err != nil {
				return out, err
			}
			if err := checkParent(); err != nil {
				return out, err
			}
			if err := ctx.Err(); err != nil {
				return out, err
			}
			if state.Recovery == nil {
				return out, fail("replacement_recovery_identity_missing", false)
			}
			if _, err := replacementVerify(ctx, backupParent, p.BackupTemporary, *state.Recovery, p.Old.Size, p.OldSHA256, true, state.FilesystemMetadataHash); err != nil {
				return out, err
			}
			if err := unix.RenameatxNp(int(backupParent.Fd()), path.Base(p.BackupTemporary), int(backupParent.Fd()), path.Base(p.Recovery), unix.RENAME_EXCL); err != nil {
				return out, err
			}
			if err := backupParent.Sync(); err != nil {
				return out, err
			}
			sig, err := replacementVerify(ctx, backupParent, p.Recovery, *state.Recovery, p.Old.Size, p.OldSHA256, false, state.FilesystemMetadataHash)
			if err != nil {
				return out, err
			}
			state.Recovery = &sig
			if err := emit(ReplacementBackupVerified); err != nil {
				return out, err
			}
		}
	}
	mode := uint32(0600)
	if p.Old != nil {
		mode = p.Old.Mode & 0777
	}
	_, err = replacementPrepare(ctx, parent, p.Temporary, state.New, p.NewBytes, p.NewSHA256, mode, attributes, &state.FilesystemMetadataHash,
		func(sig Signature) error { state.New = &sig; return emit(ReplacementTemporary) },
		func(sig Signature) error { state.New = &sig; return emit(ReplacementVerified) },
		func(w io.Writer) error {
			if p.Old == nil {
				return build(ctx, bytes.NewReader(nil), w)
			}
			return (&Verifier{}).WithFile(ctx, root, p.Destination, *p.Old, func(f *os.File) error { return build(ctx, f, w) })
		})
	if err != nil {
		return out, err
	}
	if err := permit(); err != nil {
		return out, err
	}
	if err := checkParent(); err != nil {
		return out, err
	}
	if err := recoveryCheck(); err != nil {
		return out, err
	}
	if state.New == nil {
		return out, fail("replacement_new_identity_missing", false)
	}
	if _, err := replacementVerify(ctx, parent, p.Temporary, *state.New, p.NewBytes, p.NewSHA256, true, state.FilesystemMetadataHash); err != nil {
		return out, err
	}
	if p.Old != nil {
		if _, err := replacementVerify(ctx, parent, p.Destination, *p.Old, p.Old.Size, p.OldSHA256, true, state.FilesystemMetadataHash); err != nil {
			return out, err
		}
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	flag := uint32(unix.RENAME_EXCL)
	if p.Old != nil {
		flag = unix.RENAME_SWAP
	}
	if err := unix.RenameatxNp(int(parent.Fd()), path.Base(p.Temporary), int(parent.Fd()), path.Base(p.Destination), flag); err != nil {
		return out, err
	}
	if err := parent.Sync(); err != nil {
		return out, err
	}
	// No callback runs between the final guard and rename.
	err = finish(false)
	return out, err
}

// RestoreMetadata uses the same guarded primitive, retaining both the untouched
// original recovery copy and a new pre-restore backup. The immutable recovery
// name must be distinct from all names in the new reversal plan.
func (root Root) RestoreMetadata(ctx context.Context, p MetadataReplacement, state ReplacementState, recovery string, recoverySignature Signature, permit func() error, journal ReplacementJournal) (ReplacementResult, error) {
	if recovery == p.Destination || recovery == p.Temporary || recovery == p.Recovery || recovery == p.BackupTemporary || recovery == p.Recovery+".tmp" || recoverySignature.Size != p.NewBytes {
		return ReplacementResult{}, fail("invalid_restore", false)
	}
	if err := Relative(recovery); err != nil {
		return ReplacementResult{}, err
	}
	return root.ReplaceMetadata(ctx, p, state, func(ctx context.Context, _ io.Reader, w io.Writer) error {
		return (&Verifier{}).WithFile(ctx, root, recovery, recoverySignature, func(f *os.File) error {
			hash, err := hashStream(ctx, w, f, p.NewBytes)
			if err != nil || hash != p.NewSHA256 {
				return errors.Join(err, fail("recovery_content_changed", false))
			}
			return nil
		})
	}, permit, journal)
}
