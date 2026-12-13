package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestDiscoveryPrivacyIdentityPathHashAndRootScope(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	f := newPairingFixture(t, s, "private-discoveries")
	other := newPairingFixture(t, s, "other-discoveries")
	secret := f.observe(t, "secret.jpg", pairingExtraction("jpeg"), nil)
	unobserved := f.observe(t, "unobserved.jpg", pairingExtraction("jpeg"), nil)
	public := f.observe(t, "public.jpg", pairingExtraction("jpeg"), nil)
	x := pairingExtraction("jpeg")
	x.Metadata = json.RawMessage(`{}`)
	otherPublic := other.observe(t, "secret.jpg", x, nil)
	for _, file := range []ObservedFile{secret, unobserved} {
		p, err := s.Photo(ctx, file.PhotoID)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{p.ID, p.Revision}}, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM file_observations WHERE file_id=?", unobserved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE file_instances SET status='retired' WHERE id=?", unobserved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE scan_entries SET file_id=NULL,sha256='' WHERE file_id=?", secret.ID); err != nil {
		t.Fatal(err)
	}
	visible := map[ID]bool{}
	rows, err := s.Discoveries(ctx, f.run.JobID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range rows {
		visible[entry.ID] = entry.FileID != nil && *entry.FileID == public.ID
	}
	rows, err = s.Discoveries(ctx, other.run.JobID, "", "")
	if err != nil || len(rows) != 1 || rows[0].FileID == nil || *rows[0].FileID != otherPublic.ID {
		t.Fatal("invalid cross-root fixture", err)
	}
	visible[rows[0].ID] = true
	var hashOnly ID
	for _, item := range []struct {
		path, hash string
		fixture    pairingFixture
		file       *ID
		visible    bool
	}{
		{"linked-only.jpg", "", f, &secret.ID, false},
		{"unknown.jpg", "", f, nil, true},
		{"known-public.jpg", public.SHA256, f, nil, true},
		{"hash-only.jpg", secret.SHA256, other, nil, false},
	} {
		entry, err := s.Discover(ctx, item.fixture.run, source.Entry{Path: item.path, Kind: "image"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE scan_entries SET file_id=?,sha256=? WHERE id=?", item.file, item.hash, entry.ID); err != nil {
			t.Fatal(err)
		}
		visible[entry.ID] = item.visible
		if item.path == "hash-only.jpg" {
			hashOnly = entry.ID
		}
	}
	for _, role := range []string{"editor", "viewer"} {
		t.Run(role, func(t *testing.T) {
			p := testPrincipal(t, s, "discoveries"+role, role)
			read := privacyContext(p, ReadLibrary)
			for id, allowed := range visible {
				_, err := s.Discovery(read, id)
				if allowed && err != nil || !allowed && !errors.Is(err, ErrNotFound) {
					t.Fatalf("entry %s visible=%t error=%v", id, allowed, err)
				}
			}
			scans, err := s.Scans(read)
			if err != nil || len(scans) != 2 {
				t.Fatal("restricted scan listing", err)
			}
			for _, scan := range scans {
				expected := int64(3)
				if scan.JobID == other.run.JobID {
					expected = 1
				}
				single, err := s.Scan(read, scan.JobID)
				if err != nil || scan.Discovered != expected || single.Discovered != expected {
					t.Fatal("private discovery count leaked", scan.Discovered, single.Discovered, expected, err)
				}
				entries, err := s.Discoveries(read, scan.JobID, "", "")
				if err != nil || int64(len(entries)) != expected {
					t.Fatal("private discovery page leaked", len(entries), expected, err)
				}
			}
		})
	}
	p, err := s.Photo(ctx, secret.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{p.ID, p.Revision}}, false); err != nil {
		t.Fatal(err)
	}
	viewer, err := s.PrincipalByName(ctx, "discoveriesviewer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Discovery(privacyContext(viewer, ReadLibrary), hashOnly); err != nil {
		t.Fatal("privacy membership did not refresh after classification changed", err)
	}
}

func TestRestrictedScansLargeInventory(t *testing.T) {
	s, _ := testStore(t)
	f := newPairingFixture(t, s, "large-private-inventory")
	viewer := testPrincipal(t, s, "inventoryviewer", "viewer")
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10000)
INSERT INTO photos(description) SELECT 'Synthetic scan fixture' FROM n;
INSERT INTO photo_versions(id,photo_id,number,title) SELECT id,id,1,'Original' FROM photos;
INSERT INTO representations(id,version_id,role,format,width,height) SELECT id,id,'original','jpeg',40,30 FROM photos;
INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns)
SELECT p.id,p.id,a.root_id,printf('photo-%06d.jpg',p.id),printf('photo-%06d.jpg',p.id),'present',100,1
FROM photos p CROSS JOIN authorized_roots a;
INSERT INTO scan_entries(job_id,relative_path,path_key,epoch,kind,state,signature,file_id)
SELECT s.job_id,f.relative_path,f.path_key,s.epoch,'image','cataloged','{}',f.id
FROM scan_runs s JOIN file_instances f ON f.root_id=s.root_id;
UPDATE photos SET private=1 WHERE id<=10;`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(privacyContext(viewer, ReadLibrary), 2*time.Second)
	defer cancel()
	start := time.Now()
	scans, err := s.Scans(ctx)
	if err != nil || len(scans) != 1 {
		t.Fatalf("restricted inventory must load within two seconds: scans=%d elapsed=%s error=%v", len(scans), time.Since(start), err)
	}
	if scans[0].JobID != f.run.JobID || scans[0].Discovered != 9990 || scans[0].Cataloged != 9990 {
		t.Fatal("restricted scan counts include private files", scans[0])
	}
	t.Logf("10,000-entry restricted activity query completed in %s", time.Since(start))
}
