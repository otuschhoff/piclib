package drivesync

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestKeepBothClonesAnnotationIdentitiesAndDoesNotRegroupOriginal(t *testing.T) {
	f := fixture(t, true)
	sel := f.selection
	sel.Comments, sel.Relationships = true, true
	var err error
	f.selection, err = f.service.SaveSelection(f.ctx, sel)
	if err != nil {
		t.Fatal(err)
	}
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil {
		t.Fatal(err)
	}
	photo, err := f.store.Photo(f.ctx, files[0].Photo)
	if err != nil {
		t.Fatal(err)
	}
	comment, err := f.store.CreateComment(f.ctx, photo.ID, photo.Revision, catalog.CommentInput{Source: "Local annotation", Readable: "Local annotation", Format: "plain", Author: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	syncInitial(t, f)
	sel, err = f.service.selection(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	var before Baseline
	for _, b := range sel.Baseline {
		before = b
	}
	incoming := []byte("fixture:remote concurrent original")
	remote := f.provider.files[before.RemoteID]
	remote.Size, remote.ETag = int64(len(incoming)), `"remote-edited"`
	remote.AppProperties = nil
	f.provider.files[remote.ID], f.provider.data[remote.ID] = remote, incoming
	remoteManifestEdit(t, f, func(m *Manifest) {
		m.Items[0].Metadata.Comments[0].Source = "Remote annotation"
	})
	local := []byte("fixture:local concurrent original")
	if err := os.WriteFile(filepath.Join(f.root.Source.Path, before.Path), local, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-both")
	for range 4 {
		if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
			t.Fatal(err)
		}
		saved, err := f.service.plan(f.ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.State == "verified" {
			break
		}
		finishNativeImports(t, f, p.ID)
	}
	files, err = f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil || len(files) != 2 || files[0].Photo == files[1].Photo {
		t.Fatalf("keep-both regrouped originals: %v %v", files, err)
	}
	for _, file := range files {
		comments, err := f.store.Comments(f.ctx, file.Photo)
		if err != nil || len(comments) != 1 {
			t.Fatalf("annotation copies: %v %v", comments, err)
		}
		if file.Photo == photo.ID {
			if comments[0].ID != comment.ID || comments[0].Source != "Local annotation" {
				t.Fatal("keep-both changed original annotation")
			}
		} else if comments[0].ID == comment.ID || comments[0].Source != "Remote annotation" {
			t.Fatal("keep-both did not clone incoming annotation identity")
		}
	}
	next, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range next.Items {
		if item.Classification != "in_sync" {
			t.Fatalf("keep-both annotation identities did not converge: %s", item.Classification)
		}
	}
}
