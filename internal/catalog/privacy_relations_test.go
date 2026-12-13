package catalog

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/geometry"
)

func TestPhotoPrivacyRelationalCountsAndEdits(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	f := newPairingFixture(t, s, "privacy-relations")
	secret := f.observe(t, "secret.jpg", pairingExtraction("jpeg"), nil)
	public := f.observe(t, "public.jpg", pairingExtraction("jpeg"), nil)
	public2 := f.observe(t, "public2.jpg", pairingExtraction("jpeg"), nil)
	editor := testPrincipal(t, s, "relationseditor", "editor")
	read := privacyContext(editor, ReadLibrary)
	edit := privacyContext(editor, EditLibrary)
	secretTags := []string{"SecretTag", "SharedTag"}
	publicTags := []string{"SharedTag"}
	if err := s.EditMetadata(ctx, secret.PhotoID, 1, MetadataEdit{Tags: &secretTags}); err != nil {
		t.Fatal(err)
	}
	if err := s.EditMetadata(ctx, public.PhotoID, 1, MetadataEdit{Tags: &publicTags}); err != nil {
		t.Fatal(err)
	}
	person := createTestPerson(t, s, "SecretPerson")
	if _, err := s.SaveFace(ctx, FaceInput{Face: Face{Representation: secret.RepresentationID, File: secret.ID, SourceRevision: strings.Repeat("a", 64), Person: person.ID, State: "confirmed", Region: geometry.Rect{X: .1, Y: .1, W: .2, H: .2}, Basis: "upright_full", Provenance: `{}`}}, "save"); err != nil {
		t.Fatal(err)
	}
	album, err := s.SaveAlbum(ctx, Album{Kind: "manual", Name: "Mixed album"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(ctx, album.ID, album.Revision, []ID{secret.PhotoID, public.PhotoID, public2.PhotoID}, "add"); err != nil {
		t.Fatal(err)
	}
	privatePhoto, _ := s.Photo(ctx, secret.PhotoID)
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{privatePhoto.ID, privatePhoto.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	members, err := s.AlbumMembers(read, album.ID)
	if err != nil || len(members) != 2 {
		t.Fatal("album exposed private member", members, err)
	}
	if err := s.EditAlbumMembers(edit, album.ID, albumRevision(t, s, album.ID), []ID{public2.PhotoID, public.PhotoID}, "order"); err != nil {
		t.Fatal("public-only album ordering disabled", err)
	}
	if err := s.DeleteAlbum(edit, album.ID, albumRevision(t, s, album.ID)); !errors.Is(err, ErrNotFound) {
		t.Fatal("album deletion changed private membership visibility", err)
	}
	tags, err := s.Tags(read, "", "", 100, false)
	if err != nil || len(tags.Tags) != 1 || tags.Tags[0].Label != "SharedTag" || tags.Tags[0].Assigned != 1 {
		t.Fatal("tag label/count leaked", tags, err)
	}
	ranked, err := s.SortedTags(read, "", "", 1, false, "count")
	if err != nil || len(ranked.Tags) != 1 || ranked.Tags[0].Label != "SharedTag" || ranked.Tags[0].Assigned != 1 || ranked.NextCursor != "" {
		t.Fatal("count sort exposed a private label or count", ranked, err)
	}
	if _, err := s.ManageTag(edit, tags.Tags[0].ID, tags.Tags[0].Revision, "rename", "Renamed", "", 0); !errors.Is(err, ErrNotFound) {
		t.Fatal("shared management mutated private photo", err)
	}
	people, _, err := s.People(read, "")
	if err != nil || len(people) != 0 {
		t.Fatal("private-only person leaked", people, err)
	}
	if _, err := s.SavePerson(edit, person.ID, "New name", "rename", person.Revision); !errors.Is(err, ErrNotFound) {
		t.Fatal("private person renamed", err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE file_observations SET sha256=?", secret.SHA256); err != nil {
		t.Fatal(err)
	}
	groups, err := s.ExactGroups(read, "", 50)
	if err != nil || len(groups) != 1 || groups[0].Copies != 2 {
		t.Fatal("duplicate count leaked private file", groups, err)
	}
	duplicates, err := s.ExactMembers(read, secret.SHA256, 0, 100)
	if err != nil || len(duplicates) != 2 {
		t.Fatal("duplicate members leaked", duplicates, err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE jobs SET state='completed' WHERE id=?", f.run.JobID); err != nil {
		t.Fatal(err)
	}
	f.root = managedTestRoot(t, s, f.root)
	owner, err := s.PrincipalByName(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	driveCtx := privacyContext(owner, AdminLibrary)
	if _, err := s.SaveDriveRecord(driveCtx, DriveRecord{Kind: "account", ID: "account", Data: json.RawMessage(`{"connected":true}`)}); err != nil {
		t.Fatal(err)
	}
	for _, file := range []ObservedFile{secret, public} {
		data, err := json.Marshal(statisticsSelection{ID: file.RelativePath, RootID: file.RootID, Subpath: file.RelativePath, Enabled: true, OriginalMetadataConsent: true, RootRevision: f.root.Revision})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SaveDriveRecord(driveCtx, DriveRecord{Kind: "selection", ID: file.RelativePath, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RebuildStatistics(ctx, true, nil); err != nil {
		t.Fatal(err)
	}
	stats, err := s.Statistics(read)
	if err != nil || !stats.Ready || stats.Categories[0].Files != 2 || stats.Categories[0].Photos != 2 || len(stats.Auxiliary) != 0 {
		t.Fatal("statistics leaked private inventory", stats, err)
	}
	if !stats.Drive.Configured || !stats.Drive.Connected || stats.Drive.EnabledSelections != 1 || statsMetric(t, stats, "drive_selected", "").Files != 1 {
		t.Fatal("Drive scope or public classification is inaccurate", stats.Drive, stats.Categories)
	}
	root, err := s.RootSummary(read, f.root.ID)
	if err != nil || root.Photos != 2 || root.Files != 2 {
		t.Fatal("source root counts leaked", root, err)
	}
	records, err := s.StatisticsRecords(read, StatisticsRecordsQuery{Category: "exact_duplicates", Generation: stats.Generation, Limit: 200})
	if err != nil || len(records.Records) != 2 {
		t.Fatal("scoped statistics drilldown", records, err)
	}

}

func TestPhotoPrivacyJobSnapshotHidesPathsAndCounts(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	f := newPairingFixture(t, s, "privacy-jobs")
	secret := f.observe(t, "secret.jpg", pairingExtraction("jpeg"), nil)
	public := f.observe(t, "public.jpg", pairingExtraction("jpeg"), nil)
	editor := testPrincipal(t, s, "snapshoteditor", "editor")
	edit := privacyContext(editor, EditLibrary)
	id, err := s.CreateJob(edit, Job{Key: "privacy-job-snapshot", Intent: "privacy", Kind: "verify", Pool: "io", RootID: f.root.ID, RootRevision: f.root.Revision}, []JobItem{{Path: secret.RelativePath, Signature: secret.Signature}, {Path: public.RelativePath, Signature: public.Signature}})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Photo(ctx, secret.PhotoID)
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{p.ID, p.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	read := privacyContext(editor, ReadLibrary)
	job, items, err := s.JobSnapshot(read, id, 0, 100)
	if err != nil || job.Total != 1 || len(items) != 1 || items[0].Path != public.RelativePath {
		t.Fatal("snapshot exposed private work", job, items, err)
	}
	if err := s.CheckJobItem(edit, job, JobItem{Path: secret.RelativePath}); !errors.Is(err, ErrNotFound) {
		t.Fatal("queued generic worker bypassed privacy", err)
	}
	if err := s.CheckJobItem(edit, job, items[0]); err != nil {
		t.Fatal("public work disabled", err)
	}
	list, err := s.Jobs(read, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range list {
		if entry.ID == id && entry.Total != 1 {
			t.Fatal("job listing count leaked", entry)
		}
	}
}

func TestPhotoPrivacyPortablePreservesClassification(t *testing.T) {
	f := newPortableFixture(t)
	s := f.store
	ctx := t.Context()
	p, _ := s.Photo(ctx, f.photo.ID)
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{p.ID, p.Revision}}, true); err != nil {
		t.Fatal(err)
	}

	editor := testPrincipal(t, s, "portableeditor", "editor")
	options := PortableExportOptions{Photos: []ID{p.ID}, PayloadScope: PortableAllVersions}
	if _, err := s.ExportPortable(privacyContext(editor, ReadLibrary), options); !errors.Is(err, ErrNotFound) {
		t.Fatal("private graph exported by editor", err)
	}
	graph, err := s.ExportPortable(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	protected := false
	for _, photo := range graph.Photos {
		protected = protected || photo.Private
	}
	if !protected {
		t.Fatal("portable graph lost privacy")
	}
	fresh, _ := testStore(t)
	if err := fresh.ImportPortable(ctx, graph, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}); err != nil {
		t.Fatal(err)
	}
	imported, err := fresh.Photo(ctx, p.ID)
	if err != nil || !imported.Private {
		t.Fatal("portable import declassified photo", imported, err)
	}
}

func TestPhotoPrivacyDurablePairAndGroupUndoStayPrivate(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	f := newPairingFixture(t, s, "privacy-durable")
	raw := f.observe(t, "raw.ORF", pairingExtraction("orf"), nil)
	jpeg := f.observe(t, "different.jpg", pairingExtraction("jpeg"), nil)
	p, _ := s.Photo(ctx, raw.PhotoID)
	if _, changed, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{p.ID, p.Revision}}, true); err != nil || len(changed) != 1 {
		t.Fatal("different stems unexpectedly expanded", changed, err)
	}
	if _, err := s.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision); err != nil {
		t.Fatal(err)
	}
	linked, err := s.Photo(ctx, jpeg.PhotoID)
	if err != nil || !linked.Private {
		t.Fatal("new durable association declassified its counterpart", linked, err)
	}
	p, _ = s.Photo(ctx, raw.PhotoID)
	if _, changed, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{p.ID, p.Revision}}, false); err != nil || len(changed) != 2 || changed[0].Private || changed[1].Private {
		t.Fatal("durable pair subset did not expand atomically", changed, err)
	}
	p, _ = s.Photo(ctx, raw.PhotoID)
	group, err := s.GroupPhotos(ctx, GroupInput{Photos: []ID{raw.PhotoID, jpeg.PhotoID}, Retained: raw.PhotoID, MetadataPhoto: raw.PhotoID, Preferred: *p.PreferredVersion, ExpectedCatalogRevision: currentClock(t, s), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	// Protecting the combined graph must invalidate undo rather than restoring
	// previously public version ownership from a pre-privacy snapshot.
	grouped, _ := s.Photo(ctx, raw.PhotoID)
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{grouped.ID, grouped.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UndoGroup(ctx, group.ID); !errors.Is(err, ErrConflict) {
		t.Fatal("stale grouping undo bypassed privacy change", err)
	}
	a := f.observe(t, "group-public.jpg", pairingExtraction("jpeg"), nil)
	b := f.observe(t, "group-secret.jpg", pairingExtraction("jpeg"), nil)
	secretPhoto, _ := s.Photo(ctx, b.PhotoID)
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{secretPhoto.ID, secretPhoto.Revision}}, true); err != nil {
		t.Fatal(err)
	}
	publicPhoto, _ := s.Photo(ctx, a.PhotoID)
	mixed, err := s.GroupPhotos(ctx, GroupInput{Photos: []ID{a.PhotoID, b.PhotoID}, Retained: a.PhotoID, MetadataPhoto: a.PhotoID, Preferred: *publicPhoto.PreferredVersion, ExpectedCatalogRevision: currentClock(t, s), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UndoGroup(ctx, mixed.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []ID{a.PhotoID, b.PhotoID} {
		restored, err := s.Photo(ctx, id)
		if err != nil || !restored.Private {
			t.Fatal("undo declassified a version from a private group", restored, err)
		}
	}
}
