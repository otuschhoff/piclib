package drivesync

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func TestBaselineLessRenameAndRedundantOldCopyCleanup(t *testing.T) {
	f := fixture(t, true)

	// Read the single local photo's bytes so we can seed an unmanifested Drive
	// file in the same folder under an older filename (simulating baselines=0
	// after a retroactive local rename).
	localFiles, err := f.store.DriveFiles(f.ctx, f.selection.RootID, f.selection.Subpath)
	if err != nil || len(localFiles) != 1 {
		t.Fatalf("expected 1 local file, got %d (%v)", len(localFiles), err)
	}
	localPath := localFiles[0].Path
	rawBytes, err := os.ReadFile(filepath.Join(f.root.Source.Path, localPath))
	if err != nil {
		t.Fatal(err)
	}

	// Case 1: Only the old name exists on Drive (no baseline committed yet).
	oldName := "2024-09-18 - 20-24-06 - 20240918_222407.jpg"
	oldID, err := f.provider.GenerateID(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.provider.Upload(f.ctx, driveprovider.UploadRequest{
		ID:       oldID,
		ParentID: f.selection.FolderID,
		Name:     oldName,
		MIMEType: "image/jpeg",
		Intent:   uuid.NewString(),
		Content:  rawBytes,
	}); err != nil {
		t.Fatal(err)
	}

	plan, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatalf("Preview failed: %v", err)
	}
	if len(plan.Items) != 1 || plan.Items[0].Classification != "local_renamed" {
		t.Fatalf("expected 1 local_renamed item via SHA-256 matching, got %+v", plan.Items)
	}

	// Apply in-place rename-remote and verify zero old copies remain.
	applied, err := f.service.Apply(f.ctx, ApplyRequest{
		ID:             plan.ID,
		Snapshot:       plan.Snapshot,
		Confirmed:      true,
		ApproveRenames: true,
		Decisions:      []Decision{{Key: plan.Items[0].Key, Choice: "rename-remote"}},
	})
	if err != nil {
		t.Fatalf("Apply rename-remote failed: %v", err)
	}
	if err := f.service.Run(f.ctx, applied.ID, nil); err != nil {
		t.Fatalf("Run rename-remote failed: %v", err)
	}
	listed, err := f.provider.ListAll(f.ctx, f.selection.FolderID)
	if err != nil {
		t.Fatal(err)
	}
	var payloadNames []string
	for _, item := range listed {
		if !item.Trashed && !isManifest(item.Name) {
			payloadNames = append(payloadNames, item.Name)
		}
	}
	if len(payloadNames) != 1 || payloadNames[0] != filepath.Base(localPath) {
		t.Fatalf("expected only renamed file %q on Drive, got %v", filepath.Base(localPath), payloadNames)
	}

	// Case 2: Seed a second redundant old-name copy with identical SHA-256
	// alongside the already-synced new name -> Preview classifies as
	// remote_duplicate and trash-remote removes only the redundant old copy.
	dupID, err := f.provider.GenerateID(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.provider.Upload(f.ctx, driveprovider.UploadRequest{
		ID:       dupID,
		ParentID: f.selection.FolderID,
		Name:     oldName,
		MIMEType: "image/jpeg",
		Intent:   uuid.NewString(),
		Content:  rawBytes,
	}); err != nil {
		t.Fatal(err)
	}

	plan2, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatalf("Preview 2 failed: %v", err)
	}
	var dupKey string
	var decisions []Decision
	for _, item := range plan2.Items {
		switch item.Classification {
		case "in_sync":
			decisions = append(decisions, Decision{Key: item.Key, Choice: "verify"})
		case "remote_duplicate":
			dupKey = item.Key
			decisions = append(decisions, Decision{Key: item.Key, Choice: "trash-remote"})
		default:
			t.Fatalf("unexpected item in plan2: %+v", item)
		}
	}
	if dupKey == "" {
		t.Fatalf("expected remote_duplicate item for redundant old copy, got %+v", plan2.Items)
	}
	applied2, err := f.service.Apply(f.ctx, ApplyRequest{
		ID:             plan2.ID,
		Snapshot:       plan2.Snapshot,
		Confirmed:      true,
		ApproveDeletes: true,
		Decisions:      decisions,
	})
	if err != nil {
		t.Fatalf("Apply trash-remote failed: %v", err)
	}
	if err := f.service.Run(f.ctx, applied2.ID, nil); err != nil {
		t.Fatalf("Run trash-remote failed: %v", err)
	}
	listed2, err := f.provider.ListAll(f.ctx, f.selection.FolderID)
	if err != nil {
		t.Fatal(err)
	}
	payloadNames = nil
	for _, item := range listed2 {
		if !item.Trashed && !isManifest(item.Name) {
			payloadNames = append(payloadNames, item.Name)
		}
	}
	if len(payloadNames) != 1 || payloadNames[0] != filepath.Base(localPath) {
		t.Fatalf("expected redundant old copy trashed leaving only %q, got %v", filepath.Base(localPath), payloadNames)
	}
}
