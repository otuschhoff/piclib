package drivesync

import (
	"context"
	"errors"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

type tokenlessListing struct{ *immutableFake }

func (p tokenlessListing) ListAll(ctx context.Context, parent string) ([]driveprovider.File, error) {
	files, err := p.fakeDrive.ListAll(ctx, parent)
	for i := range files {
		files[i].ETag = ""
	}
	return files, err
}

func TestInventoryBindsMissingListTokenWithoutRelaxingReviewedValidator(t *testing.T) {
	p := tokenlessListing{&immutableFake{fakeDrive: newFakeDrive()}}
	file := driveprovider.File{ID: "one", Name: "one.jpg", OwnedByMe: true, Parents: []string{"folder"}, Size: 4, Version: 1, HeadRevisionID: "head", ETag: `"native-v2"`}
	p.files[file.ID], p.data[file.ID] = file, []byte("data")
	files, err := remoteInventory(context.Background(), p, "folder", nil)
	if err != nil || len(files) != 1 || files[0].ETag != file.ETag {
		t.Fatalf("conditional token was not bound: %v", err)
	}
	if _, _, err := downloadRemote(context.Background(), p, files[0], MaxFileBytes); err != nil {
		t.Fatal(err)
	}
	changed := file
	changed.ETag = `"different-native-token"`
	if sameRemote(changed, file) || sameListedRemote(file, changed) {
		t.Fatal("reviewed validator mismatch was relaxed")
	}
	cache := map[string]driveprovider.File{file.ID: file}
	changed.Version++
	p.files[file.ID] = changed
	files, err = remoteInventory(context.Background(), p, "folder", cache)
	if err != nil || files[0].ETag != changed.ETag || files[0].Version != changed.Version {
		t.Fatal("changed listed identity reused a stale native validator")
	}
}

type settlingUpload struct {
	*immutableFake
	shift bool
}

func (p *settlingUpload) DownloadRevision(ctx context.Context, expected driveprovider.File, max int64) ([]byte, driveprovider.File, error) {
	if !p.shift {
		p.shift = true
		changed := p.files[expected.ID]
		changed.Version++
		changed.ETag = `"settled"`
		p.files[expected.ID] = changed
		return nil, driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Conflict, Operation: "revision-before-version"}
	}
	return p.immutableFake.DownloadRevision(ctx, expected, max)
}

func TestOwnUnpublishedUploadSettlesOnlyWithExactIntentIdentityAndHash(t *testing.T) {
	p := &settlingUpload{immutableFake: &immutableFake{fakeDrive: newFakeDrive()}}
	data := []byte("generated payload")
	expected := catalog.PlanningFile{Path: "one.jpg", SHA256: hash(data)}
	file := driveprovider.File{ID: "one", Name: "one.jpg", MIMEType: "image/jpeg", OwnedByMe: true, Parents: []string{"folder"}, Size: int64(len(data)), Version: 1, HeadRevisionID: "head", ETag: `"initial"`, AppProperties: map[string]string{driveprovider.OperationKey: "own-intent"}}
	p.files[file.ID], p.data[file.ID] = file, data
	got, err := verifyOwnUpload(context.Background(), p, file.ID, "own-intent", "folder", expected, int64(len(data)), func() error { return nil })
	if err != nil || got.Version != 2 || !p.shift {
		t.Fatalf("own staged immutable verification: %v", err)
	}
	if sameRemote(file, got) {
		t.Fatal("own settlement weakened existing snapshot comparison")
	}
	for _, mutate := range []func(*driveprovider.File){
		func(f *driveprovider.File) { f.Name = "changed.jpg" },
		func(f *driveprovider.File) {
			f.AppProperties = map[string]string{driveprovider.OperationKey: "foreign-intent"}
		},
		func(f *driveprovider.File) { f.Parents = []string{"elsewhere"} },
	} {
		bad := got
		mutate(&bad)
		p.files[file.ID] = bad
		if _, err := verifyOwnUpload(context.Background(), p, file.ID, "own-intent", "folder", expected, int64(len(data)), func() error { return nil }); !errors.Is(err, ErrReview) {
			t.Fatal("foreign staged state was silently adopted")
		}
	}
	p.files[file.ID] = got
	p.data[file.ID] = []byte("unexpected bytes!")
	if _, err := verifyOwnUpload(context.Background(), p, file.ID, "own-intent", "folder", expected, int64(len(data)), func() error { return nil }); !errors.Is(err, ErrReview) {
		t.Fatal("wrong staged bytes were silently adopted")
	}
}
