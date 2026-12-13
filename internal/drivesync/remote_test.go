package drivesync

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

type immutableFake struct {
	*fakeDrive
	reads int
}

func (f *immutableFake) Upload(ctx context.Context, in driveprovider.UploadRequest) (driveprovider.File, error) {
	if in.Update {
		return driveprovider.File{}, ErrReview
	}
	out, err := f.fakeDrive.Upload(ctx, in)
	if err != nil {
		return out, err
	}
	out.ETag = ""
	out.HeadRevisionID = "head-" + hash(in.Content)
	f.files[out.ID] = out
	return out, nil
}

func (f *immutableFake) DownloadRevision(ctx context.Context, expected driveprovider.File, max int64) ([]byte, driveprovider.File, error) {
	current, err := f.Get(ctx, expected.ID)
	if err != nil {
		return nil, current, err
	}
	if !sameRemote(current, expected) {
		return nil, current, ErrReview
	}
	f.reads++
	return append([]byte{}, f.data[expected.ID]...), current, nil
}

func TestImmutableManifestGenerationsWithoutETagStageReplacementAndConverge(t *testing.T) {
	f := fixture(t, true)
	syncInitial(t, f)
	for id, file := range f.provider.files {
		if id == "folder" {
			continue
		}
		file.ETag = ""
		file.HeadRevisionID = "immutable-" + id
		f.provider.files[id] = file
	}
	provider := &immutableFake{fakeDrive: f.provider}
	f.service.provider = provider
	p, err := f.service.Preview(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	if provider.reads < 2 {
		t.Fatal("preview did not use immutable snapshots")
	}
	p = f.approve(t, p, "verify")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	for _, item := range p.Items {
		changed := *item.Remote
		changed.Version++
		if sameRemote(changed, *item.Remote) {
			t.Fatal("empty ETags hid version change")
		}
	}
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	var prior Baseline
	for _, b := range sel.Baseline {
		prior = b
	}
	old := append([]byte{}, f.provider.data[prior.RemoteID]...)
	if err := os.WriteFile(filepath.Join(f.root.Source.Path, prior.Path), []byte("fixture:changed local payload"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err = f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-local")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	next, err := f.service.selection(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range next.Baseline {
		if b.RemoteID == prior.RemoteID {
			t.Fatal("replacement reused old remote ID")
		}
	}
	if string(old) != string(f.provider.data[prior.RemoteID]) {
		t.Fatal("old remote payload overwritten")
	}
	current, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range current.Items {
		if i.Classification != "in_sync" {
			t.Fatalf("immutable sync did not converge: %+v", i)
		}
	}
}
