package drivesync

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/geometry"
)

func TestConsentedNativePeopleRoundtripRetainsIdentitiesAndMarksGeometryStale(t *testing.T) {
	f := fixture(t, true)
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.SavePerson(f.ctx, "", "Generated person", "create", 0); err != nil {
		t.Fatal(err)
	}
	people, _, err := f.store.People(f.ctx, "")
	if err != nil || len(people) != 1 {
		t.Fatalf("native person: %v %v", people, err)
	}
	region := geometry.Rect{X: .1, Y: .2, W: .2, H: .3}
	_, err = f.store.SaveFace(f.ctx, catalog.FaceInput{Face: catalog.Face{Representation: files[0].Representation, File: files[0].ID, SourceRevision: strings.Repeat("a", 64), Person: people[0].ID, State: "confirmed", Region: region, Basis: "upright_full", Provenance: `{"orientation":1,"cropMappingKnown":true}`}}, "save")
	if err != nil {
		t.Fatal(err)
	}
	unconsented, err := f.service.metadata(f.ctx, f.selection, files[0])
	if err != nil || len(unconsented.People) != 0 {
		t.Fatal("people disclosed without separate selection consent", err)
	}
	sel := f.selection
	sel.People = true
	f.selection, err = f.service.SaveSelection(f.ctx, sel)
	if err != nil {
		t.Fatal(err)
	}
	syncInitial(t, f)
	faces, err := f.store.Faces(f.ctx, files[0].Photo)
	if err != nil || len(faces) != 1 {
		t.Fatal("native face", err)
	}
	originalFace := faces[0].ID
	for _, name := range []string{"Generated renamed person", "Generated renamed again"} {
		region.X += .05
		body, err := json.Marshal(region)
		if err != nil {
			t.Fatal(err)
		}
		remoteManifestEdit(t, f, func(m *Manifest) {
			m.Items[0].Metadata.People[0].Name = name
			m.Items[0].Metadata.People[0].Region = body
		})
		p, err := f.service.Preview(f.ctx, sel.ID)
		if err != nil {
			t.Fatal(err)
		}
		p = f.approve(t, p, "keep-remote")
		if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
			t.Fatal(err)
		}
		current, _, err := f.store.People(f.ctx, "")
		if err != nil || len(current) != 1 || current[0].ID != people[0].ID || current[0].Name != name {
			t.Fatalf("native person duplicated on roundtrip: %v %v", current, err)
		}
		faces, err = f.store.Faces(f.ctx, files[0].Photo)
		if err != nil || len(faces) != 1 || faces[0].ID != originalFace || faces[0].Region != region || faces[0].SourceRevision != strings.Repeat("0", 64) || !strings.Contains(faces[0].Provenance, "unverified-stale") {
			t.Fatalf("face identity/geometry provenance lost: %v %v", faces, err)
		}
	}
}

func TestMetadataMergeRejectsEditBetweenFinalGuardAndTransaction(t *testing.T) {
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
	photo, err := f.store.Photo(f.ctx, files[0].Photo)
	if err != nil {
		t.Fatal(err)
	}
	comment, err := f.store.CreateComment(f.ctx, photo.ID, photo.Revision, catalog.CommentInput{Source: "Original", Readable: "Original", Format: "plain", Author: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	remote := Metadata{Comments: []SyncComment{{ID: comment.ID, Source: "Reviewed remote", Format: "plain", Author: "owner"}}}
	err = f.service.mergeMetadata(f.ctx, sel, files[0].ID, &remote, func() error {
		_, err := f.store.EditComment(f.ctx, comment.ID, comment.Revision, catalog.CommentInput{Source: "Concurrent local", Readable: "Concurrent local", Format: "plain", Author: "owner"}, "edit")
		return err
	})
	if !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("concurrent metadata clock change was accepted: %v", err)
	}
	comments, err := f.store.Comments(f.ctx, photo.ID)
	if err != nil || len(comments) != 1 || comments[0].Source != "Concurrent local" {
		t.Fatalf("reviewed merge overwrote a concurrent edit: %v %v", comments, err)
	}
}

func TestImportedMetadataReexportsStablePortableIdentities(t *testing.T) {
	f := fixture(t, true)
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.SaveAlbum(f.ctx, catalog.Album{Kind: "manual", Name: "Unrelated local album"}, 0); err != nil {
		t.Fatal(err)
	}
	sel := f.selection
	sel.Comments, sel.Albums, sel.People, sel.Relationships = true, true, true, true
	sel, err = f.service.SaveSelection(f.ctx, sel)
	if err != nil {
		t.Fatal(err)
	}
	region, err := json.Marshal(geometry.Rect{X: .1, Y: .2, W: .2, H: .3})
	if err != nil {
		t.Fatal(err)
	}
	incoming := Metadata{
		Comments: []SyncComment{{ID: "portable-comment", Source: "Generated imported comment", Format: "plain", Author: "Generated"}},
		Albums:   []SyncAlbum{{ID: "portable-album", Name: "Generated imported album"}},
		People:   []SyncFace{{ID: "portable-face", Person: "portable-person", Name: "Generated imported person", State: "confirmed", Region: region}},
		Version:  &SyncVersion{Photo: "1000", Version: "1001", Representation: "1002", Role: "original", Position: 1, Title: "Generated imported edition", Preferred: true, PreferredRepresentation: true},
	}
	for range 2 {
		if err := f.service.mergeMetadata(f.ctx, sel, files[0].ID, &incoming, nil); err != nil {
			t.Fatal(err)
		}
		actual, err := f.service.metadata(f.ctx, sel, files[0])
		if err != nil {
			t.Fatal(err)
		}
		if digest(actual) != digest(incoming) {
			t.Fatalf("native catalog IDs replaced stable portable provenance: got %s want %s", digest(actual), digest(incoming))
		}
		incoming.Comments[0].Source = "Generated second imported edit"
		incoming.Albums[0].Name = "Generated second imported album"
		incoming.People[0].Name = "Generated second imported person"
	}
	albums, err := f.store.Albums(f.ctx)
	if err != nil || len(albums) != 2 {
		t.Fatalf("portable album duplicated or adopted unrelated native album: %v %v", albums, err)
	}
}

func TestNativeMetadataRoundtripPreservesOriginalAlbumAndCommentIdentities(t *testing.T) {
	f := fixture(t, true)
	sel := f.selection
	sel.Albums, sel.Comments = true, true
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
	comment, err := f.store.CreateComment(f.ctx, photo.ID, photo.Revision, catalog.CommentInput{Source: "Original", Readable: "Original", Format: "plain", Author: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	album, err := f.store.SaveAlbum(f.ctx, catalog.Album{Kind: "manual", Name: "Original native album"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.EditAlbumMembers(f.ctx, album.ID, album.Revision, []catalog.ID{photo.ID}, "add"); err != nil {
		t.Fatal(err)
	}
	syncInitial(t, f)
	if _, err := f.store.EditComment(f.ctx, comment.ID, comment.Revision, catalog.CommentInput{Source: "Local edited", Readable: "Local edited", Format: "plain", Author: "owner"}, "edit"); err != nil {
		t.Fatal(err)
	}
	before := f.provider.uploads
	p, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-local")
	if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	if f.provider.uploads != before+1 {
		t.Fatal("local metadata-only change uploaded a payload instead of only a manifest")
	}
	for _, text := range []string{"First remote edit", "Second remote edit"} {
		remoteManifestEdit(t, f, func(m *Manifest) {
			m.Items[0].Metadata.Comments[0].Source = text
			m.Items[0].Metadata.Albums[0].Name = "Remotely edited native album"
		})
		p, err = f.service.Preview(f.ctx, sel.ID)
		if err != nil {
			t.Fatal(err)
		}
		p = f.approve(t, p, "keep-remote")
		if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
			t.Fatal(err)
		}
		albums, err := f.store.Albums(f.ctx)
		if err != nil || len(albums) != 1 || albums[0].ID != album.ID {
			t.Fatalf("native album identity duplicated on roundtrip: %v %v", albums, err)
		}
		comments, err := f.store.Comments(f.ctx, photo.ID)
		if err != nil || len(comments) != 1 || comments[0].ID != comment.ID || comments[0].Source != text {
			t.Fatalf("native comment identity changed on roundtrip: %v %v", comments, err)
		}
	}
}
