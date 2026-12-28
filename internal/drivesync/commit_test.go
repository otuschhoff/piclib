package drivesync

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestBaselineAndVerifiedJournalCommitIsAtomic(t *testing.T) {
	f := fixture(t, true)
	syncInitial(t, f)
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	history, err := f.service.History(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := history[0]
	oldGeneration, oldRevision := sel.Generation, sel.revision
	sel.Generation++
	p.revision--
	if err := f.service.commitVerified(f.ctx, &sel, &p); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("stale journal accepted: %v", err)
	}
	after, err := f.service.selection(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Generation != oldGeneration || after.revision != oldRevision {
		t.Fatal("baseline advanced despite rolled-back journal")
	}
}

func TestPlanDocumentDeduplicatesMetadataAndPreservesSnapshot(t *testing.T) {
	tags := []SyncTag{{ID: "t1", Label: "vacation"}, {ID: "t2", Label: "mountains"}, {ID: "t3", Label: "summer"}}
	sharedMeta := Metadata{
		Comments: []SyncComment{{ID: "c1", Source: "Sunset over the Alpine valley with dramatic clouds", Format: "plain", Author: "Owner"}},
		Albums:   []SyncAlbum{{ID: "a1", Name: "Alps Trip", Description: "2024 summer hike"}},
		Tags:     &tags,
		Version:  &SyncVersion{Photo: "p1", Version: "v1", Title: "Original", Preferred: true, Representation: "r1", Role: "original", Position: 1, PreferredRepresentation: true},
	}
	sharedHash := digest(sharedMeta)
	divergedMeta := sharedMeta
	divergedMeta.Comments = []SyncComment{{ID: "c1", Source: "Remote edited comment", Format: "plain", Author: "Owner"}}
	divergedHash := digest(divergedMeta)

	const count = 200
	items := make([]Item, 0, count)
	manifestItems := make([]ManifestItem, 0, count)
	progress := make(map[string]Progress, count)
	for i := range count {
		key := fmt.Sprintf("local:%d", i+1)
		outCopy := sharedMeta
		inCopy := sharedMeta
		baseCopy := sharedMeta
		inHash := sharedHash
		if i == 0 {
			inCopy = divergedMeta
			inHash = divergedHash
		}
		id, err := catalog.EncodeID(int64(i + 1))
		if err != nil {
			t.Fatal(err)
		}
		b := Baseline{
			Key:          key,
			Path:         fmt.Sprintf("2024/2024-06/2024-06-01 - Sunset (%d).jpg", i+1),
			RemoteID:     fmt.Sprintf("rem-%d", i+1),
			Hash:         hash([]byte(key)),
			MetadataHash: sharedHash,
			RemoteName:   fmt.Sprintf("2024-06-01 - Sunset (%d).jpg", i+1),
			File:         id,
			Photo:        id,
			Version:      id,
			Bytes:        123456,
			Metadata:     &baseCopy,
		}
		items = append(items, Item{
			Key:                key,
			Path:               b.Path,
			Classification:     "in_sync",
			LocalHash:          b.Hash,
			RemoteHash:         b.Hash,
			RemoteID:           b.RemoteID,
			Choices:            []string{"verify"},
			Bytes:              b.Bytes,
			LocalMetadataHash:  sharedHash,
			RemoteMetadataHash: inHash,
			OutgoingMetadata:   &outCopy,
			IncomingMetadata:   &inCopy,
			Local:              &catalog.PlanningFile{Photo: id, Version: id, Representation: id, ID: id, Root: "1", Path: b.Path, SHA256: b.Hash, Signature: source.Signature{Size: b.Bytes}},
			Remote:             &driveprovider.File{ID: b.RemoteID, Name: b.RemoteName, Size: b.Bytes},
			LocalMetadata:      &outCopy,
			Metadata:           &inCopy,
			Baseline:           &b,
		})
		manifestItems = append(manifestItems, ManifestItem{Key: key, Path: b.Path, RemoteID: b.RemoteID, SHA256: b.Hash, Bytes: b.Bytes, Metadata: inCopy})
		resCopy := b
		metaCopy := sharedMeta
		resCopy.Metadata = &metaCopy
		progress[key] = Progress{State: "verified", Bytes: b.Bytes, RemoteID: b.RemoteID, Result: &resCopy, Metadata: &metaCopy}
	}

	orig := Plan{
		ID:                "plan-1",
		SelectionID:       "sel-1",
		State:             "transferring",
		Items:             items,
		Manifest:          &Manifest{Version: 2, Generation: 3, Items: manifestItems},
		ManifestID:        "manifest-id-3",
		ManifestETag:      "etag-3",
		ManifestHash:      hash([]byte("manifest-3")),
		Epoch:             2,
		SelectionRevision: 4,
		CatalogRevision:   99,
		Progress:          progress,
		Actor:             catalog.Principal{ID: "1", Role: "owner", Username: "owner"},
	}
	orig.Snapshot = planSnapshot(orig)

	doc := planDocument(&orig)
	if doc.Plan.Items != nil {
		t.Fatal("planDocument must not duplicate Plan.Items alongside Entries")
	}
	if doc.RemoteManifest != nil {
		t.Fatal("planDocument must omit RemoteManifest (re-hydrated from verified remote chain)")
	}
	compactBytes, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	// Compare against the previous uncompacted layout size.
	legacyEntries := make([]itemDisk, 0, len(orig.Items))
	for _, item := range orig.Items {
		legacyEntries = append(legacyEntries, itemDisk{Item: item, LocalFile: item.Local, RemoteFile: item.Remote, Incoming: item.Metadata, Outgoing: item.LocalMetadata, Common: item.Baseline})
	}
	legacyBytes, err := json.Marshal(planDisk{Plan: orig, Entries: legacyEntries, RemoteManifest: orig.Manifest, Checkpoints: orig.Progress, Principal: orig.Actor})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("plan JSON size: compact=%d legacy=%d (%.2fx smaller)", len(compactBytes), len(legacyBytes), float64(len(legacyBytes))/float64(len(compactBytes)))
	if len(compactBytes)*5 >= len(legacyBytes)*2 {
		t.Fatalf("expected >2.5x plan size reduction: compact=%d legacy=%d", len(compactBytes), len(legacyBytes))
	}

	decoded, err := decodePlanRecord(catalog.DriveRecord{Kind: "plan", ID: orig.ID, Revision: 1, Data: compactBytes})
	if err != nil {
		t.Fatal(err)
	}
	if got := planSnapshot(decoded); got != orig.Snapshot {
		t.Fatalf("planSnapshot changed after round-trip: got=%s want=%s", got, orig.Snapshot)
	}
	if decoded.Items[0].Metadata == nil || len(decoded.Items[0].Metadata.Comments) != 1 || decoded.Items[0].Metadata.Comments[0].Source != "Remote edited comment" {
		t.Fatalf("diverged incoming metadata lost: %+v", decoded.Items[0].Metadata)
	}
	wantComment := sharedMeta.Comments[0].Source
	if decoded.Items[1].Metadata == nil || decoded.Items[1].Metadata.Comments[0].Source != wantComment ||
		decoded.Items[1].Baseline == nil || decoded.Items[1].Baseline.Metadata == nil || decoded.Items[1].Baseline.Metadata.Comments[0].Source != wantComment {
		t.Fatalf("deduplicated item metadata not restored: %+v", decoded.Items[1])
	}
	cp := decoded.Progress["local:2"]
	if cp.Result == nil || cp.Result.Metadata == nil || cp.Result.Metadata.Comments[0].Source != wantComment ||
		cp.Metadata == nil || cp.Metadata.Comments[0].Source != wantComment {
		t.Fatalf("deduplicated checkpoint metadata not restored: %+v", cp)
	}
}

func TestListedUploadMatchesRequiresAllIntegrityChecks(t *testing.T) {
	wireHash := hash([]byte("payload"))
	base := driveprovider.File{
		ID:             "file-1",
		Name:           "photo.jpg",
		MIMEType:       "image/jpeg",
		Size:           1024,
		SHA256Checksum: wireHash,
		Parents:        []string{"folder-1"},
		OwnedByMe:      true,
		AppProperties:  map[string]string{driveprovider.OperationKey: "intent-1"},
	}
	if !listedUploadMatches(base, "file-1", "intent-1", "folder-1", "photo.jpg", 1024, wireHash) {
		t.Fatal("exact listed upload should match")
	}
	for name, mutate := range map[string]func(*driveprovider.File){
		"missing_sha256":  func(f *driveprovider.File) { f.SHA256Checksum = "" },
		"wrong_sha256":    func(f *driveprovider.File) { f.SHA256Checksum = hash([]byte("other")) },
		"wrong_intent":    func(f *driveprovider.File) { f.AppProperties = map[string]string{driveprovider.OperationKey: "other"} },
		"wrong_parent":    func(f *driveprovider.File) { f.Parents = []string{"folder-2"} },
		"wrong_size":      func(f *driveprovider.File) { f.Size = 1023 },
		"trashed":         func(f *driveprovider.File) { f.Trashed = true },
		"not_owned":       func(f *driveprovider.File) { f.OwnedByMe = false },
		"shared_drive":    func(f *driveprovider.File) { f.DriveID = "shared-1" },
		"wrong_mime_type": func(f *driveprovider.File) { f.MIMEType = "image/png" },
	} {
		candidate := base
		mutate(&candidate)
		if listedUploadMatches(candidate, "file-1", "intent-1", "folder-1", "photo.jpg", 1024, wireHash) {
			t.Fatalf("listedUploadMatches accepted %s", name)
		}
	}
}
