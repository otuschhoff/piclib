package drivesync

import (
	"errors"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestPendingNativeImportDoesNotOverwriteNewerOwnerComment(t *testing.T) {
	f := fixture(t, true)
	sel := f.selection
	sel.Comments = true
	var err error
	sel, err = f.service.SaveSelection(f.ctx, sel)
	if err != nil {
		t.Fatal(err)
	}
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.store.Versions(f.ctx, files[0].Photo)
	if err != nil {
		t.Fatal(err)
	}
	comment, err := f.store.CreateComment(f.ctx, files[0].Photo, view.Photo.Revision, catalog.CommentInput{Source: "Owner initial", Readable: "Owner initial", Format: "plain", Author: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	syncInitial(t, f)
	sel, err = f.service.selection(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	var base Baseline
	for _, b := range sel.Baseline {
		base = b
	}
	data := []byte("fixture:changed remote payload")
	remote := f.provider.files[base.RemoteID]
	remote.ETag = `"external"`
	remote.Size = int64(len(data))
	remote.AppProperties = nil
	f.provider.files[base.RemoteID] = remote
	f.provider.data[base.RemoteID] = data
	remoteManifestEdit(t, f, func(m *Manifest) {
		m.Items[0].SHA256 = hash(data)
		m.Items[0].Bytes = int64(len(data))
		m.Items[0].Metadata.Comments[0].Source = "Remote changed"
	})
	p, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-remote")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	finishNativeImports(t, f, p.ID)
	if _, err := f.store.EditComment(f.ctx, comment.ID, comment.Revision, catalog.CommentInput{Source: "Newer owner edit", Readable: "Newer owner edit", Format: "plain", Author: "Owner"}, "edit"); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Run(f.ctx, p.ID, nil); !errors.Is(err, ErrReview) {
		t.Fatalf("stale annotation overwritten: %v", err)
	}
	after, err := f.store.Comment(f.ctx, comment.ID)
	if err != nil || after.Source != "Newer owner edit" {
		t.Fatalf("owner annotation lost: %+v %v", after, err)
	}
}
