package statistics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/statistics/testfixture"
	"github.com/otuschhoff/piclib/internal/storage"
)

func maintenanceFixture(t *testing.T) (*catalog.Store, *Service, context.Context, *atomic.Int64, *atomic.Int64) {
	t.Helper()
	ctx := context.Background()
	library := filepath.Join(t.TempDir(), "library")
	s, err := catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(filepath.Join(library, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	err = testfixture.Populate(ctx, db, 4)
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	s, err = catalog.Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	owner, err := s.PrincipalByName(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	authority := catalog.WithAuthority(ctx, catalog.Authority{Principal: owner, Capability: catalog.AdminLibrary, Action: "statistics maintenance fixture"})
	observed, changed := &atomic.Int64{}, &atomic.Int64{}
	service, err := New(Config{Store: s, DriveConfigured: true,
		ObserveAuxiliary: func(context.Context) ([]catalog.StatisticsAuxiliary, error) {
			observed.Add(1)
			return []catalog.StatisticsAuxiliary{{ID: "sidecars", State: "observed", Files: 1, Bytes: 19, UpdatedAt: "2026-11-14T00:00:00Z"}}, nil
		},
		Changed: func() { changed.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	if _, err := service.Rebuild(authority); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, service, func(out catalog.StatisticsSnapshot) bool { return out.Ready && !out.Stale && !out.Rebuilding })
	return s, service, authority, observed, changed
}
func maintenanceMatchesFullRebuild(t *testing.T, store *catalog.Store, service *Service, observed *atomic.Int64) catalog.StatisticsSnapshot {
	t.Helper()
	out := waitSnapshot(t, service, func(out catalog.StatisticsSnapshot) bool {
		return out.Ready && !out.Stale && !out.Rebuilding && out.CatalogRevision == out.CurrentRevision && out.SyncRevision == out.CurrentSyncRevision
	})
	if observed.Load() != 1 {
		t.Fatal("SQL maintenance invoked the filesystem observer", observed.Load())
	}
	found := false
	for _, a := range out.Auxiliary {
		if a.ID == "sidecars" {
			found = true
			if a.Bytes != 19 || a.Files != 1 || a.UpdatedAt != "2026-11-14T00:00:00Z" {
				t.Fatal("last-observed auxiliary totals were replaced", a)
			}
		}
	}
	if !found {
		t.Fatal("last-observed auxiliary totals lost")
	}
	type contributorKey struct{ category, year string }
	contributors := map[contributorKey][]catalog.StatisticsRecord{}
	years := []string{""}
	for _, year := range out.Years {
		years = append(years, year.Year)
	}
	for _, category := range out.Categories {
		for _, year := range years {
			page, err := store.StatisticsRecords(context.Background(), catalog.StatisticsRecordsQuery{Category: category.ID, Year: year, Generation: out.Generation, Limit: 200})
			if err != nil || page.NextCursor != "" {
				t.Fatal("automatic contributor read failed", err, page.NextCursor)
			}
			contributors[contributorKey{category.ID, year}] = page.Records
		}
	}
	if err := store.RebuildStatistics(context.Background(), true, []catalog.StatisticsAuxiliary{{ID: "sidecars", State: "observed", Files: 1, Bytes: 19, UpdatedAt: "2026-11-14T00:00:00Z"}}); err != nil {
		t.Fatal(err)
	}
	full, err := store.Statistics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Categories, full.Categories) || !reflect.DeepEqual(out.Years, full.Years) {
		t.Fatal("automatic SQL maintenance differs from independent clean full rebuild", out.Categories, full.Categories)
	}
	for key, records := range contributors {
		page, err := store.StatisticsRecords(context.Background(), catalog.StatisticsRecordsQuery{Category: key.category, Year: key.year, Generation: full.Generation, Limit: 200})
		if err != nil || !reflect.DeepEqual(records, page.Records) {
			t.Fatal("automatic exact contributors differ from clean full rebuild", key, err, records, page.Records)
		}
	}
	return out
}
func TestServiceAutomaticSQLMaintenanceDateGroupImportMoveUndo(t *testing.T) {
	store, service, _, observed, changed := maintenanceFixture(t)
	ctx := context.Background()
	photo, err := store.Photo(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EditMetadata(ctx, "1", photo.Revision, catalog.MetadataEdit{Date: &catalog.DateInput{Original: "2030", Local: "2030", Precision: "year"}}); err != nil {
		t.Fatal(err)
	}
	maintenanceMatchesFullRebuild(t, store, service, observed)
	clock, err := store.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	group, err := store.GroupPhotos(ctx, catalog.GroupInput{Photos: []catalog.ID{"1", "2"}, Retained: "1", Preferred: "1", MetadataPhoto: "1", ExpectedCatalogRevision: clock, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	grouped := maintenanceMatchesFullRebuild(t, store, service, observed)
	if grouped.Categories[0].Photos != 3 {
		t.Fatal("grouped logical photo count did not converge", grouped.Categories[0])
	}
	if _, err := store.UndoGroup(ctx, group.ID); err != nil {
		t.Fatal(err)
	}
	maintenanceMatchesFullRebuild(t, store, service, observed)
	rep, err := store.Representation(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	imported, err := store.AddFile(ctx, "1", rep.Revision, catalog.FileInstance{RootID: "2", RelativePath: "cataloged-import.jpg", Status: "present", SizeBytes: 123, ModifiedNS: 1})
	if err != nil {
		t.Fatal(err)
	}
	added := maintenanceMatchesFullRebuild(t, store, service, observed)
	if added.Categories[0].Files != 7 {
		t.Fatal("cataloged import count did not converge", added.Categories[0])
	}
	file, err := store.File(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateFileLocation(ctx, "1", file.Revision, "2", "moved.jpg"); err != nil {
		t.Fatal(err)
	}
	maintenanceMatchesFullRebuild(t, store, service, observed)
	file, err = store.File(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateFileLocation(ctx, "1", file.Revision, "1", "photos/000001.jpg"); err != nil {
		t.Fatal(err)
	}
	maintenanceMatchesFullRebuild(t, store, service, observed)
	if err := store.RetireFile(ctx, imported.ID, imported.Revision); err != nil {
		t.Fatal(err)
	}
	maintenanceMatchesFullRebuild(t, store, service, observed)
	if changed.Load() < 7 {
		t.Fatal("Host invalidation callback did not follow automatic publications", changed.Load())
	}
	// Stable domain clocks and public readers must not cause generation churn.
	stable, err := service.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 10 {
		if _, err := service.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(1200 * time.Millisecond)
	after, err := service.Snapshot(ctx)
	if err != nil || after.Generation != stable.Generation || observed.Load() != 1 {
		t.Fatal("self-invalidating/publication/read rebuild loop", stable.Generation, after.Generation, observed.Load(), err)
	}
}
func TestServiceAutomaticSQLMaintenanceDriveFailedConflictedResumed(t *testing.T) {
	store, service, owner, observed, _ := maintenanceFixture(t)
	save := func(kind, id string, data interface{}) {
		t.Helper()
		wire, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := store.DriveRecords(owner, kind)
		if err != nil {
			t.Fatal(err)
		}
		var revision int64
		for _, r := range rows {
			if r.ID == id {
				revision = r.Revision
			}
		}
		if _, err := store.SaveDriveRecord(owner, catalog.DriveRecord{Kind: kind, ID: id, Revision: revision, Data: wire}); err != nil {
			t.Fatal(err)
		}
	}
	sum := sha256.Sum256([]byte("{}"))
	save("account", "account", map[string]bool{"connected": true})
	save("selection", "selection", map[string]interface{}{"id": "selection", "rootId": "1", "enabled": true, "originalMetadataConsent": true, "rootRevision": 1, "verifiedAt": "2026-11-14T00:00:00Z", "baselines": map[string]interface{}{"one": map[string]interface{}{"File": "1", "Path": "photos/000001.jpg", "Hash": fmt.Sprintf("%064x", 1), "MetadataHash": hex.EncodeToString(sum[:])}}})
	maintenanceMatchesFullRebuild(t, store, service, observed)
	plan := map[string]interface{}{"selectionId": "selection", "state": "failed", "error": "temporary reconciliation failure", "Entries": []interface{}{map[string]interface{}{"path": "photos/000001.jpg", "classification": "local_added", "localFile": map[string]string{"ID": "1"}}}}
	for _, state := range []string{"failed", "conflicted", "queued", "verified"} {
		t.Run(state, func(t *testing.T) {
			plan["state"] = state
			if state != "failed" {
				delete(plan, "error")
			}
			save("plan", "plan", plan)
			out := maintenanceMatchesFullRebuild(t, store, service, observed)
			want := "drive_" + state
			if state == "queued" {
				want = "drive_pending"
			}
			found := false
			for _, c := range out.Categories {
				if c.ID == want && c.Files > 0 {
					found = true
				}
			}
			if !found {
				t.Fatal("durable sync state did not converge", state, out.Categories)
			}
		})
	}
}
