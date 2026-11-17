package source

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMetadataPlainFilesystemMetadata(t *testing.T) {
	root, _ := replacementFixture(t)
	f, err := root.open("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := replacementMetadataSupported(f); err != nil {
		t.Fatal(err)
	}
}

func replacementDigest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func TestORFReplacementRequiresOrientationOnlyPermit(t *testing.T) {
	old := Signature{Size: 64}
	base := MetadataReplacement{
		Destination: "sensor.orf", Temporary: "temporary", Recovery: "original", BackupTemporary: "backup",
		Old: &old, OldSHA256: strings.Repeat("a", 64), NewSHA256: strings.Repeat("b", 64), NewBytes: 64,
	}
	if err := base.validate(); err == nil {
		t.Fatal("ordinary metadata replacement gained ORF write access")
	}
	base.OrientationOnly = true
	if err := base.validate(); err != nil {
		t.Fatal("explicit orientation-only ORF replacement was refused", err)
	}
	base.Destination = "sensor.xmp"
	if err := base.validate(); err == nil {
		t.Fatal("orientation-only permission could create sidecars")
	}
}

func replacementFixture(t *testing.T) (Root, []byte) {
	t.Helper()
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(".replacement-fixtures", hex.EncodeToString(nonce[:]))
	if err := os.MkdirAll(filepath.Join(base, "photos"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(base, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(base); err != nil {
			t.Error(err)
		}
		_ = os.Remove(".replacement-fixtures")
	})
	absolute, err := filepath.Abs(base)
	if err != nil {
		t.Fatal(err)
	}
	root, err := Authorize(filepath.Join(absolute, "photos"), filepath.Join(absolute, "state"))
	if err != nil {
		t.Fatal(err)
	}
	original := []byte(strings.Repeat("opaque original EXIF MakerNote payload ", 100))
	if err := os.WriteFile(filepath.Join(root.Path, "one.jpg"), original, 0600); err != nil {
		t.Fatal(err)
	}
	return root, original
}

func TestMetadataPermissionsAndXattrsPreserved(t *testing.T) {
	root, old := replacementFixture(t)
	name := filepath.Join(root.Path, "one.jpg")
	if err := os.Chmod(name, 0640); err != nil {
		t.Fatal(err)
	}
	attrs := map[string][]byte{"com.piclib.test.opaque": {0, 255, 1, 128, 0}, "com.piclib.test.empty": {}}
	for key, value := range attrs {
		if err := unix.Setxattr(name, key, value, 0); err != nil {
			t.Fatal(err)
		}
	}
	next := []byte("updated metadata")
	p := replacementPlan(t, root, old, next)
	result, err := root.ReplaceMetadata(context.Background(), p, ReplacementState{}, replacementBuild(next), replacementPermit, replacementJournal)
	if err != nil {
		t.Fatal(err)
	}
	if result.Signature.Mode&0777 != 0640 || result.State.Recovery.Mode&0777 != 0600 || result.State.Displaced.Mode&0777 != 0640 || result.State.FilesystemMetadataHash == "" {
		t.Fatalf("%#v", result)
	}
	for _, relative := range []string{p.Destination, p.Temporary, p.Recovery} {
		for key, want := range attrs {
			path := filepath.Join(root.Path, relative)
			n, err := unix.Getxattr(path, key, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]byte, n)
			if _, err := unix.Getxattr(path, key, got); err != nil || string(got) != string(want) {
				t.Fatalf("%s/%s attribute changed: %v", relative, key, err)
			}
		}
	}
	if _, err := root.ReplaceMetadata(context.Background(), p, result.State, replacementBuild(next), replacementPermit, replacementJournal); err != nil {
		t.Fatal("metadata-aware crash reconciliation", err)
	}
	if err := unix.Setxattr(name, "com.piclib.test.opaque", []byte("external metadata edit"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := root.ReplaceMetadata(context.Background(), p, result.State, replacementBuild(next), replacementPermit, replacementJournal); err == nil {
		t.Fatal("silently accepted external xattr change")
	}
}

func TestMetadataACLTargetRejectedBeforeStaging(t *testing.T) {
	root, old := replacementFixture(t)
	// attrreference + kauth_filesec with an everyone read-data ACE.
	data := make([]byte, 8+68)
	binary.LittleEndian.PutUint32(data[0:], 8)
	binary.LittleEndian.PutUint32(data[4:], 68)
	security := data[8:]
	binary.LittleEndian.PutUint32(security[0:], 0x012cc16d)
	binary.LittleEndian.PutUint32(security[36:], 1)
	everyone := []byte{0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0, 0, 0, 12}
	copy(security[44:], everyone)
	binary.LittleEndian.PutUint32(security[60:], 1)
	binary.LittleEndian.PutUint32(security[64:], 2)
	attr := unix.Attrlist{Bitmapcount: 5, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	if err := unix.Setattrlist(filepath.Join(root.Path, "one.jpg"), &attr, data, 0); err != nil {
		t.Fatal("set owned ACL fixture", err)
	}
	p := replacementPlan(t, root, old, []byte("new"))
	called := false
	_, err := root.ReplaceMetadata(context.Background(), p, ReplacementState{}, replacementBuild([]byte("new")), replacementPermit, func(ReplacementCheckpoint) error { called = true; return nil })
	if err == nil || Classify(err).Code != "replacement_filesystem_metadata_unsupported" || called {
		t.Fatal("ACL target not rejected before staging", err, called)
	}
	replacementAssertBytes(t, root, p.Destination, old)
	for _, name := range []string{p.Temporary, p.Recovery, p.Recovery + ".tmp"} {
		if _, err := root.Inspect(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected staging mutation", name, err)
		}
	}
}

func replacementPlan(t *testing.T, root Root, old, new []byte) MetadataReplacement {
	t.Helper()
	sig, err := root.Inspect("one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	return MetadataReplacement{Destination: "one.jpg", Temporary: ".new-metadata", Recovery: ".original-recovery", Old: &sig, OldSHA256: replacementDigest(old), NewSHA256: replacementDigest(new), NewBytes: int64(len(new))}
}
func replacementBuild(b []byte) MetadataBuilder {
	return func(ctx context.Context, _ io.Reader, w io.Writer) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := w.Write(b)
		return err
	}
}
func replacementPermit() error                       { return nil }
func replacementJournal(ReplacementCheckpoint) error { return nil }
func replacementAssertBytes(t *testing.T, root Root, name string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root.Path, name))
	if err != nil || string(got) != string(want) {
		t.Fatalf("%s bytes mismatch: %v", name, err)
	}
}

func TestMetadataReplacementAndGuardedRestore(t *testing.T) {
	root, old := replacementFixture(t)
	next := []byte("rewritten metadata container")
	p := replacementPlan(t, root, old, next)
	var stages []string
	result, err := root.ReplaceMetadata(context.Background(), p, ReplacementState{}, replacementBuild(next), replacementPermit, func(c ReplacementCheckpoint) error { stages = append(stages, c.Stage); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if result.SHA256 != p.NewSHA256 || result.State.New == nil || result.State.Recovery == nil || result.State.Displaced == nil || result.State.Published == nil || !SameObject(result.Signature, *result.State.New) {
		t.Fatalf("%#v", result)
	}
	replacementAssertBytes(t, root, p.Destination, next)
	replacementAssertBytes(t, root, p.Temporary, old)
	replacementAssertBytes(t, root, p.Recovery, old)
	if strings.Join(stages, ",") != "backup_temporary,backup_verified,backup_verified,temporary,verified,published" {
		t.Fatal(stages)
	}
	again, err := root.ReplaceMetadata(context.Background(), p, result.State, replacementBuild([]byte("must not execute")), replacementPermit, replacementJournal)
	if err != nil || !again.Reconciled {
		t.Fatalf("reconcile %#v: %v", again, err)
	}
	restore := MetadataReplacement{Destination: p.Destination, Temporary: ".restore-new", Recovery: ".pre-restore-recovery", Old: &result.Signature, OldSHA256: p.NewSHA256, NewSHA256: p.OldSHA256, NewBytes: int64(len(old))}
	reversed, err := root.RestoreMetadata(context.Background(), restore, ReplacementState{}, p.Recovery, *result.State.Recovery, replacementPermit, replacementJournal)
	if err != nil || reversed.SHA256 != p.OldSHA256 {
		t.Fatal(reversed, err)
	}
	replacementAssertBytes(t, root, p.Destination, old)
	replacementAssertBytes(t, root, p.Recovery, old)
	replacementAssertBytes(t, root, restore.Recovery, next)
	replacementAssertBytes(t, root, restore.Temporary, next)
}

func TestMetadataReplacementCheckpointCrashRetries(t *testing.T) {
	for _, stage := range []string{"backup_temporary", "backup_verified", "temporary", "verified", "published"} {
		t.Run(stage, func(t *testing.T) {
			root, old := replacementFixture(t)
			next := []byte("new metadata")
			p := replacementPlan(t, root, old, next)
			var state ReplacementState
			stop := errors.New("simulated journal/process interruption")
			_, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild(next), replacementPermit, func(c ReplacementCheckpoint) error {
				state = c.State
				if c.Stage == stage {
					return stop
				}
				return nil
			})
			if !errors.Is(err, stop) {
				t.Fatal("missing fault", err)
			}
			encoded, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			var restored ReplacementState
			if err := json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			state = restored
			result, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild(next), replacementPermit, func(c ReplacementCheckpoint) error { state = c.State; return nil })
			if err != nil || result.SHA256 != p.NewSHA256 {
				t.Fatalf("retry %#v: %v", result, err)
			}
			replacementAssertBytes(t, root, p.Destination, next)
			replacementAssertBytes(t, root, p.Recovery, old)
			replacementAssertBytes(t, root, p.Temporary, old)
		})
	}
}

func TestMetadataMissingSidecarExclusiveAndRetry(t *testing.T) {
	root, _ := replacementFixture(t)
	data := []byte("<owned-xmp/>")
	p := MetadataReplacement{Destination: "one.xmp", Temporary: ".xmp-new", NewBytes: int64(len(data)), NewSHA256: replacementDigest(data)}
	var state ReplacementState
	stop := errors.New("stop after rename")
	_, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild(data), replacementPermit, func(c ReplacementCheckpoint) error {
		state = c.State
		if c.Stage == "published" {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	got, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild(data), replacementPermit, replacementJournal)
	if err != nil || !got.Reconciled {
		t.Fatal(got, err)
	}
	replacementAssertBytes(t, root, p.Destination, data)
	if _, err := root.Inspect(p.Temporary); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := root.ReplaceMetadata(context.Background(), p, ReplacementState{}, replacementBuild(data), replacementPermit, replacementJournal); err == nil {
		t.Fatal("adopted equal-content unowned sidecar")
	}
}

func TestMetadataReconcilesSwapBeforePublishedCheckpoint(t *testing.T) {
	root, old := replacementFixture(t)
	next := []byte("new metadata")
	p := replacementPlan(t, root, old, next)
	p.Recovery = "recovery/operation-1/original"
	var state ReplacementState
	stop := errors.New("stop before swap")
	_, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild(next), replacementPermit, func(c ReplacementCheckpoint) error {
		state = c.State
		if c.Stage == "verified" {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	// Simulate the atomic swap succeeding, followed by process death before the
	// published journal callback. The persisted New stamp still names the temp.
	parent, err := root.writeParent(p.Destination, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.RenameatxNp(int(parent.Fd()), filepath.Base(p.Temporary), int(parent.Fd()), filepath.Base(p.Destination), unix.RENAME_SWAP); err != nil {
		parent.Close()
		t.Fatal(err)
	}
	if err := parent.Sync(); err != nil {
		parent.Close()
		t.Fatal(err)
	}
	parent.Close()
	got, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild([]byte("must not build")), replacementPermit, replacementJournal)
	if err != nil || !got.Reconciled {
		t.Fatalf("%#v: %v", got, err)
	}
	replacementAssertBytes(t, root, p.Recovery, old)
	replacementAssertBytes(t, root, p.Temporary, old)
	replacementAssertBytes(t, root, p.Destination, next)
	if _, err := root.Inspect(p.Recovery + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("backup temp not exclusively published", err)
	}
}

func TestMetadataReplacementRetainsExternalEdits(t *testing.T) {
	for _, target := range []string{"destination", "temporary", "recovery", "post-publication"} {
		t.Run(target, func(t *testing.T) {
			root, old := replacementFixture(t)
			next := []byte("new metadata")
			p := replacementPlan(t, root, old, next)
			external := []byte("EXTERNAL edit must survive")
			name := p.Destination
			if target == "temporary" {
				name = p.Temporary
			}
			if target == "recovery" {
				name = p.Recovery
			}
			var state ReplacementState
			journal := func(c ReplacementCheckpoint) error {
				state = c.State
				if c.Stage == "verified" && target != "post-publication" {
					return os.WriteFile(filepath.Join(root.Path, name), external, 0600)
				}
				if c.Stage == "published" && target == "post-publication" {
					return os.WriteFile(filepath.Join(root.Path, name), external, 0600)
				}
				return nil
			}
			_, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild(next), replacementPermit, journal)
			if target == "post-publication" {
				if err != nil {
					t.Fatal(err)
				}
				_, err = root.ReplaceMetadata(context.Background(), p, state, replacementBuild(next), replacementPermit, replacementJournal)
			}
			if err == nil {
				t.Fatal("accepted external edit")
			}
			replacementAssertBytes(t, root, name, external)
			if target != "destination" && target != "post-publication" {
				replacementAssertBytes(t, root, p.Destination, old)
			}
		})
	}
}

func TestMetadataReplacementUnsafeEntriesAndPartialWrite(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		root, old := replacementFixture(t)
		data := []byte("new")
		p := replacementPlan(t, root, old, data)
		if err := os.Symlink("one.jpg", filepath.Join(root.Path, p.Temporary)); err != nil {
			t.Fatal(err)
		}
		if _, err := root.ReplaceMetadata(context.Background(), p, ReplacementState{}, replacementBuild(data), replacementPermit, replacementJournal); err == nil {
			t.Fatal("accepted symlink")
		}
		replacementAssertBytes(t, root, p.Destination, old)
	})
	t.Run("hardlink", func(t *testing.T) {
		root, old := replacementFixture(t)
		data := []byte("new")
		p := replacementPlan(t, root, old, data)
		if err := os.Link(filepath.Join(root.Path, p.Destination), filepath.Join(root.Path, "alias")); err != nil {
			t.Fatal(err)
		}
		if _, err := root.ReplaceMetadata(context.Background(), p, ReplacementState{}, replacementBuild(data), replacementPermit, replacementJournal); err == nil {
			t.Fatal("accepted hardlink")
		}
	})
	t.Run("partial-retained", func(t *testing.T) {
		root, old := replacementFixture(t)
		data := []byte("new complete metadata")
		p := replacementPlan(t, root, old, data)
		var state ReplacementState
		stop := errors.New("interrupted mid-stream")
		_, err := root.ReplaceMetadata(context.Background(), p, state, func(_ context.Context, _ io.Reader, w io.Writer) error {
			_, err := w.Write(data[:3])
			if err != nil {
				return err
			}
			return stop
		}, replacementPermit, func(c ReplacementCheckpoint) error { state = c.State; return nil })
		if !errors.Is(err, stop) {
			t.Fatal(err)
		}
		if _, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild(data), replacementPermit, replacementJournal); err == nil {
			t.Fatal("overwrote ambiguous partial/external data")
		}
		replacementAssertBytes(t, root, p.Temporary, data[:3])
		replacementAssertBytes(t, root, p.Destination, old)
	})
	t.Run("no-follow-parent", func(t *testing.T) {
		root, old := replacementFixture(t)
		data := []byte("new")
		if err := os.Symlink(".", filepath.Join(root.Path, "alias")); err != nil {
			t.Fatal(err)
		}
		p := replacementPlan(t, root, old, data)
		p.Destination = "alias/one.jpg"
		p.Temporary = "alias/.new"
		p.Recovery = "alias/.old"
		if _, err := root.ReplaceMetadata(context.Background(), p, ReplacementState{}, replacementBuild(data), replacementPermit, replacementJournal); err == nil {
			t.Fatal("followed parent symlink")
		}
	})
}

func TestMetadataReplacementBoundsCancellationAndSourceGuard(t *testing.T) {
	root, old := replacementFixture(t)
	data := []byte("new")
	p := replacementPlan(t, root, old, data)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := root.ReplaceMetadata(ctx, p, ReplacementState{}, replacementBuild(data), replacementPermit, replacementJournal); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	invalid := p
	invalid.NewBytes = MaxBytes + 1
	if _, err := root.ReplaceMetadata(context.Background(), invalid, ReplacementState{}, replacementBuild(data), replacementPermit, replacementJournal); err == nil {
		t.Fatal("accepted oversized plan")
	}
	invalid = p
	invalid.Destination = "one.orf"
	if _, err := root.ReplaceMetadata(context.Background(), invalid, ReplacementState{}, replacementBuild(data), replacementPermit, replacementJournal); err == nil {
		t.Fatal("accepted ORF")
	}
	wrong := p
	wrong.OldSHA256 = replacementDigest([]byte("wrong"))
	if _, err := root.ReplaceMetadata(context.Background(), wrong, ReplacementState{}, replacementBuild(data), replacementPermit, replacementJournal); err == nil {
		t.Fatal("accepted wrong original hash")
	}
	if _, err := root.ReplaceMetadata(context.Background(), p, ReplacementState{}, replacementBuild([]byte("too long")), replacementPermit, replacementJournal); err == nil {
		t.Fatal("accepted oversized builder")
	}
	replacementAssertBytes(t, root, p.Destination, old)
}

func TestMetadataSwapConflictRetainsDisplacedExternalInode(t *testing.T) {
	root, old := replacementFixture(t)
	data := []byte("new")
	p := replacementPlan(t, root, old, data)
	external := []byte("external")
	var state ReplacementState
	stop := errors.New("simulate crash in swap verification window")
	_, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild(data), replacementPermit, func(c ReplacementCheckpoint) error {
		state = c.State
		if c.Stage == "published" {
			// Simulate an external replacement of the displaced path. It must not
			// be deleted or mistaken for the original on retry.
			if err := os.WriteFile(filepath.Join(root.Path, "external"), external, 0600); err != nil {
				return err
			}
			if err := unix.Rename(filepath.Join(root.Path, "external"), filepath.Join(root.Path, p.Temporary)); err != nil {
				return err
			}
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if _, err := root.ReplaceMetadata(context.Background(), p, state, replacementBuild(data), replacementPermit, replacementJournal); err == nil {
		t.Fatal("accepted unknown displaced inode")
	}
	replacementAssertBytes(t, root, p.Temporary, external)
	replacementAssertBytes(t, root, p.Recovery, old)
	replacementAssertBytes(t, root, p.Destination, data)
}
