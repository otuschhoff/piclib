package statistics

import (
	"context"
	"fmt"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestServiceAutomaticSQLMaintenanceRestartRetainsAuxiliary(t *testing.T) {
	store, service, _, observed, _ := maintenanceFixture(t)
	before, err := service.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := store.File(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateFileLocation(context.Background(), "1", file.Revision, "2", "restart-moved.jpg"); err != nil {
		t.Fatal(err)
	}
	for id := 1; id <= 4; id++ {
		photo, err := store.Photo(context.Background(), catalog.ID(fmt.Sprint(id)))
		if err != nil {
			t.Fatal(err)
		}
		date := fmt.Sprintf("204%d", id)
		if err := store.EditMetadata(context.Background(), photo.ID, photo.Revision, catalog.MetadataEdit{Date: &catalog.DateInput{Original: date, Local: date, Precision: "year"}}); err != nil {
			t.Fatal(err)
		}
	}
	restarted, err := New(Config{Store: store, DriveConfigured: true, ObserveAuxiliary: func(context.Context) ([]catalog.StatisticsAuxiliary, error) {
		observed.Add(1)
		return nil, fmt.Errorf("automatic restart must never observe a source")
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close() })
	out := maintenanceMatchesFullRebuild(t, store, restarted, observed)
	if out.Categories[1].Files != before.Categories[1].Files-1 || out.JobID == "" || out.Generation != before.Generation+1 {
		t.Fatal("durable SQL invalidation did not converge on restart", out.Categories[1], out.JobID)
	}
}
