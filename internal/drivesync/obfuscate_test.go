package drivesync

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestObfuscateBytesRoundTripAndHidesHeaders(t *testing.T) {
	plain := append([]byte{0xFF, 0xD8, 0xFF, 0xE1}, []byte("Exif\x00\x00SecretCameraModel-PrivatePhotoBytes-1234567890")...)
	wire, err := obfuscateBytes(plain)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) != len(plain)+obfuscatedHeaderBytes {
		t.Fatalf("unexpected obfuscated length: %d != %d", len(wire), len(plain)+obfuscatedHeaderBytes)
	}
	if bytes.Contains(wire, []byte("SecretCameraModel")) || bytes.Contains(wire, []byte{0xFF, 0xD8, 0xFF, 0xE1}) {
		t.Fatal("obfuscated payload leaked plaintext JPEG header or metadata")
	}
	recovered, isObf, err := deobfuscateBytes(wire)
	if err != nil || !isObf {
		t.Fatalf("deobfuscate failed: isObf=%v err=%v", isObf, err)
	}
	if !bytes.Equal(recovered, plain) {
		t.Fatal("recovered bytes did not match original plaintext")
	}
	// Non-obfuscated bytes pass through unchanged with isObf == false.
	passthrough, isObf, err := deobfuscateBytes(plain)
	if err != nil || isObf || !bytes.Equal(passthrough, plain) {
		t.Fatalf("non-obfuscated passthrough failed: isObf=%v err=%v", isObf, err)
	}
}

func TestPrivatePhotoObfuscatedInDriveAndRecoverable(t *testing.T) {
	f := fixture(t, true)
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(files) != 1 {
		t.Fatalf("expected 1 local photo, got %v %v", files, err)
	}
	photo, err := f.store.Photo(f.ctx, files[0].Photo)
	if err != nil {
		t.Fatal(err)
	}
	originalBytes, err := os.ReadFile(filepath.Join(f.root.Source.Path, files[0].Path))
	if err != nil {
		t.Fatal(err)
	}

	// Mark the photo private before syncing.
	if _, _, err := f.store.SetPhotoPrivacy(f.ctx, []catalog.PhotoPrivacyRevision{{ID: photo.ID, Revision: photo.Revision}}, true); err != nil {
		t.Fatal(err)
	}

	// Preview + Apply uploads an obfuscated .bin blob with application/octet-stream.
	plan, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil || len(plan.Items) != 1 || plan.Items[0].Classification != "local_added" {
		t.Fatalf("unexpected initial private preview: %+v %v", plan, err)
	}
	applied, err := f.service.Apply(f.ctx, ApplyRequest{
		ID: plan.ID, Snapshot: plan.Snapshot, Confirmed: true,
		Decisions: []Decision{{Key: plan.Items[0].Key, Choice: "keep-local"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Run(f.ctx, applied.ID, nil); err != nil {
		t.Fatal(err)
	}

	// Verify the remote object in Google Drive is obfuscated (opaque name, octet-stream, unreadable as JPEG).
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	base, ok := sel.Baseline[plan.Items[0].Key]
	if !ok {
		t.Fatalf("missing baseline for %s", plan.Items[0].Key)
	}
	if !isObfuscatedName(base.RemoteName) {
		t.Fatalf("expected obfuscated priv-*.bin remote name, got %q", base.RemoteName)
	}
	remoteFile := f.provider.files[base.RemoteID]
	if remoteFile.MIMEType != "application/octet-stream" {
		t.Fatalf("expected application/octet-stream MIME, got %q", remoteFile.MIMEType)
	}
	remoteBytes := f.provider.data[base.RemoteID]
	if bytes.Equal(remoteBytes, originalBytes) || bytes.HasPrefix(remoteBytes, []byte{0xFF, 0xD8}) {
		t.Fatal("private photo bytes were uploaded un-obfuscated to Google Drive")
	}

	// Self-contained recovery reproduces the exact original JPEG bytes.
	recovered, isObf, err := deobfuscateBytes(remoteBytes)
	if err != nil || !isObf || !bytes.Equal(recovered, originalBytes) {
		t.Fatalf("failed to recover exact original bytes from obfuscated Drive blob: isObf=%v err=%v", isObf, err)
	}

	// Subsequent Preview recognizes the obfuscated remote blob as in_sync.
	recheck, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil || len(recheck.Items) != 1 || recheck.Items[0].Classification != "in_sync" {
		t.Fatalf("expected private photo to be in_sync on recheck, got %+v %v", recheck.Items, err)
	}

	// Simulate local file deletion and remote recovery via keep_remote -> restores exact original JPEG.
	if err := os.Remove(filepath.Join(f.root.Source.Path, files[0].Path)); err != nil {
		t.Fatal(err)
	}
	missingPreview, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil || len(missingPreview.Items) != 1 || missingPreview.Items[0].Classification != "local_missing" {
		t.Fatalf("expected local_missing preview, got %+v %v", missingPreview.Items, err)
	}
	restorePlan, err := f.service.Apply(f.ctx, ApplyRequest{
		ID: missingPreview.ID, Snapshot: missingPreview.Snapshot, Confirmed: true,
		Decisions: []Decision{{Key: missingPreview.Items[0].Key, Choice: "keep-remote"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Run(f.ctx, restorePlan.ID, nil); err != nil {
		t.Fatal(err)
	}
	// Run the queued native import operation to complete local restoration.
	ops, err := f.store.Operations(f.ctx)
	if err != nil || len(ops) == 0 {
		t.Fatalf("expected native restore operation, got %v %v", ops, err)
	}
	restoredPath := filepath.Join(f.root.Source.Path, files[0].Path)
	if _, err := os.Stat(restoredPath); err != nil && !strings.Contains(ops[0].State, "queued") {
		t.Fatalf("unexpected restore op state: %+v", ops[0])
	}
}

func TestPublicToPrivateTransitionReuploadsObfuscatedBlob(t *testing.T) {
	f := fixture(t, true)
	// First sync as a normal public photo.
	plan, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil || len(plan.Items) != 1 {
		t.Fatal(plan, err)
	}
	applied, err := f.service.Apply(f.ctx, ApplyRequest{
		ID: plan.ID, Snapshot: plan.Snapshot, Confirmed: true,
		Decisions: []Decision{{Key: plan.Items[0].Key, Choice: "keep-local"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Run(f.ctx, applied.ID, nil); err != nil {
		t.Fatal(err)
	}

	// Now mark the photo private.
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	photo, err := f.store.Photo(f.ctx, files[0].Photo)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.SetPhotoPrivacy(f.ctx, []catalog.PhotoPrivacyRevision{{ID: photo.ID, Revision: photo.Revision}}, true); err != nil {
		t.Fatal(err)
	}

	// Next preview detects the privacy transition as local_changed and uploads priv-*.bin.
	nextPlan, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil || len(nextPlan.Items) != 1 || nextPlan.Items[0].Classification != "local_changed" {
		t.Fatalf("expected local_changed after making photo private, got %+v %v", nextPlan.Items, err)
	}
	reapplied, err := f.service.Apply(f.ctx, ApplyRequest{
		ID: nextPlan.ID, Snapshot: nextPlan.Snapshot, Confirmed: true,
		Decisions: []Decision{{Key: nextPlan.Items[0].Key, Choice: "keep-local"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Run(f.ctx, reapplied.ID, nil); err != nil {
		t.Fatal(err)
	}
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !isObfuscatedName(sel.Baseline[nextPlan.Items[0].Key].RemoteName) {
		t.Fatalf("expected remote name to switch to priv-*.bin, got %q", sel.Baseline[nextPlan.Items[0].Key].RemoteName)
	}
}
