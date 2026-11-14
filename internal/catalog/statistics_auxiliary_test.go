package catalog

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestStatisticsAuxiliaryInventoryOwnerCurrentRootsAndKnownPaths(t *testing.T) {
	s := statisticsFixture(t)
	if err := s.write(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO operations(id,request_hash,mode,state,plan) VALUES(
			'10000000-0000-4000-8000-000000000001','fixture','copy','completed',
			'{"Destination":{"ID":"1"},"Files":[{"SourceRoot":"1","Recovery":".piclib-recovery/old.jpg","UndoRecovery":".piclib-recovery/undo.jpg","Temporary":"pending.tmp"}]}');
			INSERT INTO metadata_sync_baselines VALUES(1,'custom-approved.xmp',printf('%064d',1),'{}','fixture');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p, err := s.PrincipalByName(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	owner := WithAuthority(context.Background(), Authority{Principal: p, Capability: AdminLibrary})
	inventory, err := s.StatisticsAuxiliaryInventory(owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory) != 1 || inventory[0].Root.ID != "1" || inventory[0].Offline || inventory[0].Incomplete {
		t.Fatal(inventory)
	}
	paths := map[string]string{}
	for _, p := range inventory[0].Paths {
		paths[p.Path] = p.Category
	}
	for name, category := range map[string]string{"a.jpg.xmp": "sidecars", "a.xmp": "sidecars", "c.jpg.xmp": "sidecars", "custom-approved.xmp": "sidecars", ".piclib-recovery/old.jpg": "recovery", ".piclib-recovery/undo.jpg": "recovery", "pending.tmp": "staging"} {
		if paths[name] != category {
			t.Fatal(name, paths)
		}
	}
	if _, ok := paths["e.jpg.xmp"]; ok {
		t.Fatal("offline file artifact was traversable", paths)
	}
	viewer := testPrincipal(t, s, "auxviewer", "viewer")
	if _, err := s.StatisticsAuxiliaryInventory(WithAuthority(context.Background(), Authority{Principal: viewer, Capability: ReadLibrary})); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE file_instances SET status='offline' WHERE root_id=1 AND status='present'"); err != nil {
		t.Fatal(err)
	}
	inventory, err = s.StatisticsAuxiliaryInventory(owner)
	if err != nil || len(inventory) != 1 || !inventory[0].Offline || len(inventory[0].Paths) != 0 {
		t.Fatal("disconnected managed root produced artifact paths", inventory, err)
	}
}
func TestStatisticsAuxiliaryObservationEpochMustMatchPublication(t *testing.T) {
	s := statisticsFixture(t)
	initial := requireStatisticsReconcile(t, s)
	aux := []StatisticsAuxiliary{{ID: "sidecars", State: "observed", Files: 1, Bytes: 19, CatalogRevision: initial.CatalogRevision, EvidenceRevision: initial.SyncRevision}}
	if _, err := s.CreatePhoto(context.Background(), "Epoch changed after auxiliary observation"); err != nil {
		t.Fatal(err)
	}
	if err := s.RebuildStatistics(context.Background(), false, aux); !errors.Is(err, ErrConflict) {
		t.Fatal("stale source bindings published", err)
	}
	out, err := s.Statistics(context.Background())
	if err != nil || !out.Ready || out.Generation != initial.Generation || !out.Stale {
		t.Fatal(out, err)
	}
}
