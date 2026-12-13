package drivesync

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func TestMultipleRepresentationsAndVersionOrderSurviveRestart(t *testing.T) {
	f := fixture(t, false)
	sel := f.selection
	sel.Relationships = true
	sel.Comments = true
	var err error
	sel, err = f.service.SaveSelection(f.ctx, sel)
	if err != nil {
		t.Fatal(err)
	}
	info, err := f.store.Info(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	m := Manifest{Version: 1, Namespace: info.UUID, SelectionID: sel.ID, Generation: 1, Items: []ManifestItem{}}
	for _, item := range []struct {
		id, name, data, version, rep, role string
		position                           int
		preferred, preferredRep            bool
	}{
		{"a", "a.orf", "fixture:raw exact:orf", "2", "4", "raw", 2, false, false},
		{"b", "b.jpg", "fixture:rendered jpeg", "2", "5", "rendered", 2, false, true},
		{"c", "c.jpg", "fixture:preferred first", "3", "6", "original", 1, true, true},
	} {
		data := []byte(item.data)
		f.provider.files[item.id] = driveprovider.File{ID: item.id, Name: item.name, OwnedByMe: true, Parents: []string{"folder"}, Size: int64(len(data)), ETag: `"initial"`}
		f.provider.data[item.id] = data
		m.Items = append(m.Items, ManifestItem{Key: item.id, Path: "Photos/" + item.name, RemoteID: item.id, SHA256: hash(data), Bytes: int64(len(data)), Metadata: Metadata{Comments: []SyncComment{{ID: "comment-" + item.version, Source: "Scoped edition " + item.version, Format: "plain", Author: "Fixture", VersionScoped: true}}, Version: &SyncVersion{Photo: "1", Version: item.version, Representation: item.rep, Role: item.role, Title: item.version, Position: item.position, Preferred: item.preferred, PreferredRepresentation: item.preferredRep}}})
	}
	data, _ := json.Marshal(m)
	f.provider.files["manifest"] = driveprovider.File{ID: "manifest", Name: ".piclib-sync.json", OwnedByMe: true, Parents: []string{"folder"}, Size: int64(len(data)), ETag: `"manifest-initial"`}
	f.provider.data["manifest"] = data
	p, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "keep-remote")
	for iteration := range 8 {
		if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
			saved, _ := f.service.plan(f.ctx, p.ID)
			t.Fatalf("iteration%d state=%s progress=%+v: %v", iteration, saved.State, saved.Progress, err)
		}
		saved, err := f.service.plan(f.ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.State == "verified" {
			break
		}
		finishNativeImports(t, f, p.ID)
		// New service instance, same durable catalog and protected store.
		f.service = &Service{cfg: f.service.cfg, provider: f.provider, running: map[string]context.CancelFunc{}, flows: map[string]pendingFlow{}}
	}
	files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("representation count=%d", len(files))
	}
	photos := map[catalog.ID]bool{}
	versions := map[catalog.ID]int{}
	for _, file := range files {
		photos[file.Photo] = true
		versions[file.Version]++
		raw, err := os.ReadFile(filepath.Join(f.root.Source.Path, file.Path))
		if err != nil {
			t.Fatal(err)
		}
		if file.Format == "orf" && string(raw) != "fixture:raw exact:orf" {
			t.Fatal("ORF bytes changed")
		}
	}
	if len(photos) != 1 || len(versions) != 2 {
		t.Fatalf("split editions: photos=%v versions=%v", photos, versions)
	}
	var photo catalog.ID
	for id := range photos {
		photo = id
	}
	view, err := f.store.Versions(f.ctx, photo)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Editions) != 2 || view.Editions[0].Title != "3" || view.Editions[1].Title != "2" {
		t.Fatalf("order/title lost: %+v", view.Editions)
	}
	if view.Photo.PreferredVersion == nil || *view.Photo.PreferredVersion != view.Editions[0].ID {
		t.Fatal("preferred edition lost")
	}
	comments, err := f.store.Comments(f.ctx, photo)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 {
		t.Fatalf("edition-scoped comments lost: %+v", comments)
	}
	for _, comment := range comments {
		if comment.Version == nil {
			t.Fatal("edition comment became globally visible")
		}
	}
	for _, file := range files {
		if file.Version == view.Editions[1].ID && file.Format == "jpeg" && (view.Editions[1].PreferredRepresentation == nil || *view.Editions[1].PreferredRepresentation != file.Representation) {
			t.Fatal("preferred rendered representation lost")
		}
	}
	next, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range next.Items {
		if item.Classification != "in_sync" {
			t.Fatalf("representation did not converge: %+v", item)
		}
	}
}
