package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/storage"
)

func TestDriveRecordsRequireCurrentOwnerAndCAS(t *testing.T) {
	s, _ := testStore(t)
	p, err := s.PrincipalByName(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithAuthority(context.Background(), Authority{Principal: p, Capability: AdminLibrary, Action: "Drive test"})
	r := DriveRecord{Kind: "account", ID: "account", Data: json.RawMessage(`{"id":"account","connected":true,"epoch":1}`)}
	if _, err := s.SaveDriveRecord(context.Background(), r); !errors.Is(err, ErrForbidden) {
		t.Fatal("missing owner authority accepted")
	}
	rev, err := s.SaveDriveRecord(ctx, r)
	if err != nil || rev != 1 {
		t.Fatalf("save: %d %v", rev, err)
	}
	r.Revision = rev
	if _, err := s.SaveDriveRecord(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDriveRecord(ctx, r); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale CAS accepted: %v", err)
	}
	readOnly := WithAuthority(context.Background(), Authority{Principal: p, Capability: ReadLibrary})
	if _, err := s.DriveRecords(readOnly, "account"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only capability escalated to admin: %v", err)
	}
}
func TestDriveSnapshotIsDisabledAndEvidenceRetained(t *testing.T) {
	s, _ := testStore(t)
	p, err := s.PrincipalByName(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithAuthority(context.Background(), Authority{Principal: p, Capability: AdminLibrary})
	for _, r := range []DriveRecord{
		{Kind: "account", ID: "account", Data: json.RawMessage(`{"id":"account","connected":true,"epoch":1}`)},
		{Kind: "selection", ID: "selection", Data: json.RawMessage(`{"enabled":true,"state":"verified","baselines":{"file:1":{"Hash":"evidence"}}}`)},
		{Kind: "plan", ID: "plan", Data: json.RawMessage(`{"state":"transferring","Approved":{"confirmed":true}}`)},
	} {
		if _, err := s.SaveDriveRecord(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(t.TempDir(), "snapshot.sqlite")
	if err := s.Snapshot(ctx, target, nil); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, kind := range []string{"account", "selection", "plan"} {
		var data string
		if err := db.QueryRowContext(ctx, "SELECT data FROM drive_records WHERE kind=?", kind).Scan(&data); err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(data), &v); err != nil {
			t.Fatal(err)
		}
		if v["connected"] != false || v["enabled"] != false || v["state"] != "restored_requires_reconnect" {
			t.Fatalf("backup may reconnect %s: %s", kind, data)
		}
		if kind == "selection" && v["baselines"] == nil {
			t.Fatal("restore discarded prior baseline evidence")
		}
	}
	rows, err := s.DriveRecords(ctx, "account")
	if err != nil {
		t.Fatal(err)
	}
	var live map[string]any
	if err := json.Unmarshal(rows[0].Data, &live); err != nil {
		t.Fatal(err)
	}
	if live["connected"] != true {
		t.Fatal("backup modified live connection")
	}
}
