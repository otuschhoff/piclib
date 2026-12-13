package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/importers/migration"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestMigrationExpiredReservationChangesDestinationWithoutRecycling(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	makeRoot := func(path string) AuthorizedRoot {
		r, err := s.AuthorizeRoot(ctx, source.Root{Path: path, CaseSensitive: true, Identity: source.Identity{Device: 1, Inode: uint64(len(path))}})
		if err != nil {
			t.Fatal(err)
		}
		r = managedTestRoot(t, s, r)
		if err := s.SetWriteAuthority(ctx, r.ID, r.Revision, true); err != nil {
			t.Fatal(err)
		}
		return r
	}
	src, first, second := makeRoot("/owned-source"), makeRoot("/owned-first"), makeRoot("/owned-second")
	hash := strings.Repeat("a", 64)
	m := migration.Manifest{Format: migration.Format, Library: uuid.NewString(), Application: "Owned catalog fixture", Schema: "normalized-v1", Snapshot: hash, Assets: []migration.Asset{{ID: "asset", Title: "Original", Versions: []migration.Version{{ID: "version", Resources: []migration.Resource{{ID: "resource", Kind: "media", Availability: "present", Root: string(src.ID), Path: "original.jpg", SHA256: hash, Format: "jpeg", Role: "original"}}}}}}}
	probes := []MigrationProbe{{Resource: "resource", File: OperationFile{SourceRoot: &src.ID, SourceRevision: src.Revision, Source: "original.jpg", SHA256: hash, Signature: source.Signature{Size: 3}, Extraction: Extraction{Format: "jpeg", Width: 3, Height: 2}}}}
	prepare := func(dest AuthorizedRoot) (MigrationRun, error) {
		return s.PrepareMigration(ctx, MigrationRun{ID: uuid.NewString(), Manifest: m, RequestHash: hash, Revision: currentClock(t, s), Expires: time.Now().Add(time.Minute).Unix(), Plan: OperationPlan{Destination: dest}}, probes, func(f OperationFile) (string, error) { return fmt.Sprintf("Migration/%s.jpg", *f.File), nil })
	}
	a, err := prepare(first)
	if err != nil {
		t.Fatal(err)
	}
	expire := func(id string) {
		if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "UPDATE migration_runs SET expires=0 WHERE id=?", id)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	expire(a.ID)
	b, err := prepare(second)
	if err != nil {
		t.Fatal(err)
	}
	if *a.Plan.Files[0].File != *b.Plan.Files[0].File || *a.Plan.Files[0].Photo != *b.Plan.Files[0].Photo {
		t.Fatal("expired reservation recycled IDs")
	}
	var root ID
	if err := s.db.QueryRow("SELECT root_id FROM file_instances WHERE id=?", *b.Plan.Files[0].File).Scan(&root); err != nil || root != second.ID {
		t.Fatal("reserved file retained stale destination", root, err)
	}
	expire(b.ID)
	probes[0].File.Extraction.Metadata = json.RawMessage(`{"opaque":"` + strings.Repeat("x", 8<<20) + `"}`)
	if _, err := prepare(second); !errors.Is(err, ErrInvariant) {
		t.Fatal("unbounded publication plan accepted", err)
	}
}

func TestMigrationResourceLookupIsBatchBoundedNotLibraryBounded(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	library := uuid.NewString()
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i<10000) INSERT INTO migration_objects(library,kind,source_id) SELECT ?,'resource','resource-'||i FROM n", library)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	objects, err := s.MigrationResourceObjects(ctx, library, []string{"resource-10000", "absent"})
	if err != nil || len(objects) != 1 || objects[0].Source != "resource-10000" {
		t.Fatal("batch lookup depends on total library size", objects, err)
	}
	if _, err := s.MigrationResourceObjects(ctx, library, make([]string, 201)); !errors.Is(err, ErrInvariant) {
		t.Fatal("resource batch bound not enforced", err)
	}
}

func TestMigrationDoesNotActivateAbandonedVersionsOrExceedNativeLimit(t *testing.T) {
	for _, scenario := range []string{"abandoned", "edition-limit", "regrouped"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			s, _ := testStore(t)
			dest, err := s.AuthorizeRoot(ctx, source.Root{Path: "/owned-managed", CaseSensitive: true, Identity: source.Identity{Device: 1, Inode: 3}})
			if err != nil {
				t.Fatal(err)
			}
			dest = managedTestRoot(t, s, dest)
			if err := s.SetWriteAuthority(ctx, dest.ID, dest.Revision, true); err != nil {
				t.Fatal(err)
			}
			hash := strings.Repeat("a", 64)
			m := migration.Manifest{Format: migration.Format, Library: uuid.NewString(), Application: "Owned catalog fixture", Schema: "normalized-v1", Snapshot: hash, Assets: []migration.Asset{{ID: "asset", Title: "Original", Versions: []migration.Version{{ID: "version", Title: "Retained"}, {ID: "abandoned", Title: "Unpublishedsecret"}}}}}
			if scenario == "edition-limit" {
				m.Assets[0].Versions = nil
				for i := 0; i < 200; i++ {
					m.Assets[0].Versions = append(m.Assets[0].Versions, migration.Version{ID: fmt.Sprintf("version-%d", i)})
				}
			}
			prepare := func() (MigrationRun, error) {
				return s.PrepareMigration(ctx, MigrationRun{ID: uuid.NewString(), RequestHash: hash, Manifest: m, Revision: currentClock(t, s), Expires: time.Now().Add(time.Minute).Unix(), Plan: OperationPlan{Destination: dest}}, nil, func(OperationFile) (string, error) { t.Fatal("unexpected file copy"); return "", ErrInvariant })
			}
			first, err := prepare()
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "abandoned" {
				if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
					_, err := tx.ExecContext(ctx, "UPDATE migration_runs SET expires=0 WHERE id=?", first.ID)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				m.Assets[0].Versions = m.Assets[0].Versions[:1]
				next, err := prepare()
				if err != nil {
					t.Fatal(err)
				}
				if err := s.ApplyMetadataMigration(ctx, next.ID); err != nil {
					t.Fatal(err)
				}
				objects, err := s.MigrationObjects(ctx, m.Library)
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range objects {
					if o.Kind == "asset" {
						view, err := s.Versions(ctx, *o.Photo)
						if err != nil || len(view.Editions) != 1 || view.Editions[0].Title != "Retained" {
							t.Fatal("omitted reservation became visible", view, err)
						}
					}
				}
			} else if scenario == "regrouped" {
				if err := s.ApplyMetadataMigration(ctx, first.ID); err != nil {
					t.Fatal(err)
				}
				objects, err := s.MigrationObjects(ctx, m.Library)
				if err != nil {
					t.Fatal(err)
				}
				var photo, version ID
				for _, o := range objects {
					if o.Kind == "asset" {
						photo = *o.Photo
					}
					if o.Kind == "version" && o.Source == "version" {
						version = *o.Version
					}
				}
				if _, err := s.DetachVersion(ctx, photo, version, currentClock(t, s)); err != nil {
					t.Fatal(err)
				}
				if _, err := prepare(); !errors.Is(err, ErrConflict) {
					t.Fatal("regrouped native version accepted by preview", err)
				}
			} else {
				if err := s.ApplyMetadataMigration(ctx, first.ID); err != nil {
					t.Fatal(err)
				}
				m.Assets[0].Versions = []migration.Version{{ID: "version-201"}}
				if _, err := prepare(); !errors.Is(err, ErrInvariant) {
					t.Fatal("migration exceeded native version action limit", err)
				}
			}
		})
	}
}
