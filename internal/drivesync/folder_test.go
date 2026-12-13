package drivesync

import (
	"errors"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestCreateFolderDurableIntentAndDriveFileSelection(t *testing.T) {
	f := fixture(t, false)
	folder, err := f.service.CreateFolder(f.ctx, "Piclib Sync")
	if err != nil {
		t.Fatal(err)
	}
	if folder.ID == "" || folder.Name != "Piclib Sync" || folder.Account != "account" {
		t.Fatalf("invalid folder result %+v", folder)
	}
	a, revision, err := f.service.loadAccount(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Folders) != 1 || !a.Folders[0].Complete || a.MyDriveRoot != "root" {
		t.Fatalf("intent not durable %+v", a)
	}
	// Simulate response-loss after successful create, before completion commit.
	a.Folders[0].Complete = false
	if _, err := f.service.save(f.ctx, "account", "account", revision, a); err != nil {
		t.Fatal(err)
	}
	reconciled, err := f.service.CreateFolder(f.ctx, "Piclib Sync")
	if err != nil {
		t.Fatal(err)
	}
	if reconciled.ID != folder.ID {
		t.Fatal("ambiguous create duplicated folder")
	}
	if _, err := f.service.SaveSelection(f.ctx, Selection{RootID: f.root.ID, Subpath: "Other", FolderID: folder.ID, Privacy: Privacy{OriginalMetadataConsent: true}}); err != nil {
		t.Fatalf("app-created folder could not be selected under drive.file: %v", err)
	}
	for _, name := range []string{"", "../outside", " name", "a\\b", "a\nb"} {
		if _, err := f.service.CreateFolder(f.ctx, name); !errors.Is(err, catalog.ErrInvariant) {
			t.Fatalf("invalid folder name accepted %q: %v", name, err)
		}
	}
}
