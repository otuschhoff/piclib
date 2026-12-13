package operations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/importers/migration"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestMigrationCrashWorker(t *testing.T) {
	root := os.Getenv("PICLIB_MIGRATION_CRASH_ROOT")
	if root == "" {
		return
	}
	ctx := context.Background()
	store, err := catalog.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	op, err := store.Operation(ctx, os.Getenv("PICLIB_MIGRATION_CRASH_RUN"))
	if err != nil {
		t.Fatal(err)
	}
	e := Engine{Store: store, Library: root, Fault: func(stage string, _ int) error {
		if stage == os.Getenv("PICLIB_MIGRATION_CRASH_POINT") {
			os.Exit(83)
		}
		return nil
	}}
	if _, err := e.Handler().Run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, func(int64) error { return nil }); err != nil {
		t.Fatal(err)
	}
	t.Fatal("crash point not reached")
}
func TestMigrationAbruptDeathRecoversSourceMappingsAndReport(t *testing.T) {
	for _, stage := range []string{"temporary", "published", "cataloged", "migration_before_finalize"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			engine, fixture, original := operationFixture(t, "copy")
			if _, err := engine.Handler().Run(ctx, source.Root{}, catalog.JobItem{JobID: *fixture.Job}, func(int64) error { return nil }); err != nil {
				t.Fatal(err)
			}
			file := fixture.Plan.Files[0]
			file.File = nil
			file.Photo = nil
			file.Version = nil
			file.Representation = nil
			library := filepath.Join(filepath.Dir(filepath.Dir(original)), "state")
			manifest := migration.Manifest{Format: migration.Format, Library: uuid.NewString(), Application: "Owned abrupt-death fixture", Schema: "normalized-engine-v1", Snapshot: strings.Repeat("a", 64), Assets: []migration.Asset{{ID: "asset", Title: "Crash-safe source", Versions: []migration.Version{{ID: "version", Title: "Source original", Resources: []migration.Resource{{ID: "resource", Kind: "media", Availability: "present", Root: string(*file.SourceRoot), Path: file.Source, SHA256: file.SHA256, Format: "jpeg", Role: "original"}}}}}}}
			revision, err := engine.Store.CatalogRevision(ctx)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := engine.Store.PrepareMigration(ctx, catalog.MigrationRun{ID: uuid.NewString(), RequestHash: fixture.RequestHash, Manifest: manifest, Plan: catalog.OperationPlan{Destination: fixture.Plan.Destination}, Revision: revision, Expires: time.Now().Add(time.Minute).Unix()}, []catalog.MigrationProbe{{Resource: "resource", File: file}}, func(f catalog.OperationFile) (string, error) {
				return fmt.Sprintf("Migration/fixture-%s.jpg", *f.File), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			op, err := engine.Store.CreateOperation(ctx, catalog.Operation{ID: prepared.ID, RequestHash: prepared.RequestHash, Mode: "copy", Plan: prepared.Plan}, prepared.Revision)
			if err != nil {
				t.Fatal(err)
			}
			if err := engine.Store.Close(); err != nil {
				t.Fatal(err)
			}
			command := exec.Command(os.Args[0], "-test.run=^TestMigrationCrashWorker$")
			command.Env = append(os.Environ(), "PICLIB_MIGRATION_CRASH_ROOT="+library, "PICLIB_MIGRATION_CRASH_RUN="+op.ID, "PICLIB_MIGRATION_CRASH_POINT="+stage)
			output, err := command.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 83 {
				t.Fatalf("expected abrupt exit at %s: %v %s", stage, err, output)
			}
			store, err := catalog.Open(ctx, library)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			resumed := Engine{Store: store, Library: library}
			if _, err := resumed.Handler().Run(ctx, source.Root{}, catalog.JobItem{JobID: *op.Job}, func(int64) error { return nil }); err != nil {
				t.Fatal(err)
			}
			run, err := store.MigrationRun(ctx, op.ID)
			if err != nil || run.State != "completed" {
				t.Fatal("crash recovery did not finalize once", run.State, err)
			}
			report, err := store.MigrationReport(ctx, op.ID)
			if err != nil || !strings.Contains(report, file.SHA256) {
				t.Fatal("recovered report missing verified content", err)
			}
			objects, err := store.MigrationObjects(ctx, manifest.Library)
			if err != nil || len(objects) != 3 {
				t.Fatal("crash recovery duplicated source objects", objects, err)
			}
			result, err := (&source.Verifier{}).Verify(ctx, fixture.Plan.Destination.Source, prepared.Plan.Files[0].Destination, mustInspect(t, fixture.Plan.Destination.Source, prepared.Plan.Files[0].Destination), nil)
			if err != nil || result.SHA256 != file.SHA256 {
				t.Fatal("recovered published bytes differ", err)
			}
			if _, err := os.Stat(original); err != nil {
				t.Fatal("original lost", err)
			}
		})
	}
}
func mustInspect(t *testing.T, root source.Root, path string) source.Signature {
	t.Helper()
	sig, err := root.Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	return sig
}
