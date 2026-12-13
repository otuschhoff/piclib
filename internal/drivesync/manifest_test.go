package drivesync

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func competingGeneration(t *testing.T, f *syncFixture, parent string) {
	t.Helper()
	raw := f.provider.data[parent]
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m.Version = 2
	m.ParentID = parent
	m.ParentHash = hash(raw)
	m.Generation++
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	f.provider.files[id] = driveprovider.File{ID: id, Name: manifestName(m.Generation, uuid.NewString()), Size: int64(len(data)), OwnedByMe: true, Parents: []string{"folder"}, HeadRevisionID: "revision-" + id, AppProperties: map[string]string{driveprovider.OperationKey: uuid.NewString()}}
	f.provider.data[id] = data
}

func TestImmutableManifestForkAfterPublicationNeverAdvancesBaseline(t *testing.T) {
	f := fixture(t, true)
	syncInitial(t, f)
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.service.provider = &immutableFake{fakeDrive: f.provider}
	p, err := f.service.Preview(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	p = f.approve(t, p, "verify")
	f.provider.onUpload = func() { competingGeneration(t, f, sel.ManifestID) }
	if err := f.service.Run(f.ctx, p.ID, nil); !errors.Is(err, ErrReview) {
		t.Fatalf("fork did not stop publish: %v", err)
	}
	after, err := f.service.selection(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.ManifestID != sel.ManifestID || after.Generation != sel.Generation {
		t.Fatal("fork advanced common baseline")
	}
	if _, err := f.service.Preview(f.ctx, sel.ID); !errors.Is(err, ErrReview) {
		t.Fatalf("fork silently chose a winner: %v", err)
	}
	saved, err := f.service.plan(f.ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Progress["@manifest"].RemoteID == "" || saved.Progress["@manifest"].ExpectedHash == "" {
		t.Fatal("published generation lost its durable intent")
	}
}

func TestImmutableManifestHashChainRejectsTamperAndMissingAncestor(t *testing.T) {
	for _, name := range []string{"parent-hash", "missing-parent"} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, true)
			syncInitial(t, f)
			first, err := f.service.selection(f.ctx, f.selection.ID)
			if err != nil {
				t.Fatal(err)
			}
			f.service.provider = &immutableFake{fakeDrive: f.provider}
			p, err := f.service.Preview(f.ctx, first.ID)
			if err != nil {
				t.Fatal(err)
			}
			p = f.approve(t, p, "verify")
			if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
				t.Fatal(err)
			}
			if name == "missing-parent" {
				delete(f.provider.files, first.ManifestID)
			} else {
				var m Manifest
				if err := json.Unmarshal(f.provider.data[first.ManifestID], &m); err != nil {
					t.Fatal(err)
				}
				m.Items[0].Metadata.Comments = []SyncComment{{ID: "c", Source: "Unapproved", Format: "plain", Author: "Attacker"}}
				raw, _ := json.Marshal(m)
				file := f.provider.files[first.ManifestID]
				file.Version++
				file.ETag = `"changed"`
				file.Size = int64(len(raw))
				f.provider.files[first.ManifestID] = file
				f.provider.data[first.ManifestID] = raw
			}
			if _, err := f.service.Preview(f.ctx, first.ID); !errors.Is(err, ErrReview) {
				t.Fatalf("broken chain accepted: %v", err)
			}
		})
	}
}
