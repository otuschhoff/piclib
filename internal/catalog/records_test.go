package catalog

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestOwnershipRevisionAndPathInvariants(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	photo, version, representation, root, file := testGraph(t, store)
	otherPhoto, otherVersion, otherRepresentation, _, _ := testGraph(t, store)
	for _, action := range []struct {
		name string
		run  func() error
	}{
		{"wrong-photo-preferred-version", func() error { return store.SetPreferredVersion(ctx, photo.ID, otherVersion.ID, 2) }},
		{"wrong-version-preferred-representation", func() error { return store.SetPreferredRepresentation(ctx, version.ID, otherRepresentation.ID, 2) }},
		{"duplicate-version-number", func() error {
			_, err := store.AddVersion(ctx, photo.ID, 2, 1, "Duplicate")
			return err
		}},
		{"invalid-representation-format", func() error {
			_, err := store.AddRepresentation(ctx, version.ID, 2, Representation{Role: "original", Format: "invented"})
			return err
		}},
		{"invalid-dimensions", func() error {
			_, err := store.AddRepresentation(ctx, version.ID, 2, Representation{Role: "raw", Format: "orf", Width: 12, Height: 0})
			return err
		}},
		{"missing-representation", func() error {
			_, err := store.db.Exec("INSERT INTO file_instances(representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(999,?,'x','x','present',0,0)", root.ID)
			return catalogError(err)
		}},
	} {
		t.Run(action.name, func(t *testing.T) {
			if err := action.run(); !errors.Is(err, ErrInvariant) {
				t.Fatalf("invalid ownership/domain record not rejected: %v", err)
			}
		})
	}
	got, err := store.Photo(ctx, photo.ID)
	if err != nil || got.Revision != 2 || *got.PreferredVersion != version.ID {
		t.Fatalf("failed transaction leaked photo mutation: %+v %v", got, err)
	}
	if err := store.UpdatePhoto(ctx, photo.ID, 1, "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	if _, err := store.AddVersion(ctx, photo.ID, 0, 2, "invalid revision"); err == nil {
		t.Fatal("accepted invalid expected revision")
	}
	if err := store.UpdatePhoto(ctx, "01", 2, "bad ID"); err == nil {
		t.Fatal("SQL binding accepted a noncanonical ID")
	}
	if _, err := store.Photo(ctx, "zzz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing photo did not return repository sentinel: %v", err)
	}
	for _, relative := range []string{"2020/CAMERA.jpg", "2020/camera.JPG"} {
		if _, err := store.AddFile(ctx, representation.ID, 2, FileInstance{RootID: root.ID, RelativePath: relative, Status: "offline"}); !errors.Is(err, ErrInvariant) {
			t.Fatalf("duplicate active location accepted: %q %v", relative, err)
		}
	}
	if err := store.RetireFile(ctx, file.ID, 1); err != nil {
		t.Fatal(err)
	}
	replacement, err := store.AddFile(ctx, representation.ID, 2, FileInstance{RootID: root.ID, RelativePath: "2020/CAMERA.jpg", Status: "present"})
	if err != nil || replacement.ID == file.ID {
		t.Fatalf("retirement did not preserve history/identity: %+v %v", replacement, err)
	}
	if err := store.UpdateFileLocation(ctx, file.ID, 2, root.ID, "cannot-revive.jpg"); !errors.Is(err, ErrConflict) {
		t.Fatalf("revived retired instance: %v", err)
	}
	if err := store.SetPreferredVersion(ctx, photo.ID, version.ID, 2); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPreferredRepresentation(ctx, version.ID, representation.ID, 2); err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePhoto(ctx, otherPhoto.ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddVersion(ctx, otherPhoto.ID, 3, 2, "Deleted owner"); !errors.Is(err, ErrConflict) {
		t.Fatalf("added a version to a tombstone: %v", err)
	}
	if _, err := store.AddRepresentation(ctx, otherVersion.ID, 2, Representation{Role: "raw", Format: "orf"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("added a representation below a tombstone: %v", err)
	}
	if _, err := store.AddFile(ctx, otherRepresentation.ID, 2, FileInstance{RootID: root.ID, RelativePath: "new.jpg", Status: "present"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("added a file below a tombstone: %v", err)
	}
}

func TestPathComparisonPoliciesAndValidation(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	_, _, representation, _, _ := testGraph(t, store)
	for _, policy := range []struct {
		sensitive bool
		norm      string
		first     string
		second    string
		collision bool
	}{
		{false, "NFC", "A.JPG", "a.jpg", true},
		{true, "NFC", "A.JPG", "a.jpg", false},
		{true, "NFC", "é.jpg", "e\u0301.jpg", true},
		{true, "none", "é.jpg", "e\u0301.jpg", false},
		{false, "NFC", "Σ.jpg", "ς.jpg", true},
		{false, "NFC", "ß.jpg", "ss.jpg", true},
	} {
		root, err := store.AddRoot(ctx, Root{Path: filepath.Join(t.TempDir(), "photos"), Kind: "reference", CaseSensitive: policy.sensitive, Normalization: policy.norm})
		if err != nil {
			t.Fatal(err)
		}
		rep, err := store.Representation(ctx, representation.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.AddFile(ctx, rep.ID, rep.Revision, FileInstance{RootID: root.ID, RelativePath: policy.first, Status: "missing"}); err != nil {
			t.Fatal(err)
		}
		_, err = store.AddFile(ctx, rep.ID, rep.Revision+1, FileInstance{RootID: root.ID, RelativePath: policy.second, Status: "present"})
		if policy.collision != errors.Is(err, ErrInvariant) || (!policy.collision && err != nil) {
			t.Fatalf("policy %+v: %v", policy, err)
		}
	}
	for _, invalid := range []string{"", ".", "..", "../x", "/x", "a/../x", "a/./x", "a//x", "a/", `a\b`, "a\x00b", string([]byte{0xff})} {
		if _, err := pathKey(invalid, false, "NFC"); err == nil {
			t.Fatalf("accepted unsafe root-relative path %q", invalid)
		}
	}
	for _, invalid := range []Root{
		{Path: "relative", Kind: "reference", Normalization: "NFC"},
		{Path: "/root/../source", Kind: "reference", Normalization: "NFC"},
		{Path: "/unknown-root", Kind: "unknown", Normalization: "NFC"},
		{Path: "/unknown-root", Kind: "reference", Normalization: ""},
	} {
		if _, err := store.AddRoot(ctx, invalid); err == nil {
			t.Fatalf("accepted invalid root %+v", invalid)
		}
	}
	if _, err := pathKey("valid", true, "unknown"); err == nil {
		t.Fatal("accepted unknown normalization")
	}
	if _, err := store.CreatePhoto(ctx, strings.Repeat("x", 65537)); err == nil {
		t.Fatal("accepted unbounded photo description")
	}
}
