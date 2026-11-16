package catalog

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestScanSettingsMigrationPreservesSelectionAndRevision(t *testing.T) {
	for _, test := range []struct {
		name     string
		workers  int
		revision int64
	}{
		{"default", 4, 1},
		{"configured", 16, 7},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			state := filepath.Join(t.TempDir(), "state")
			if err := os.Mkdir(state, 0700); err != nil {
				t.Fatal(err)
			}
			filename := filepath.Join(state, "catalog.sqlite")
			db, err := sql.Open("sqlite", filename)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			if err := migrate(ctx, db, migrationNames[:25]); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, "UPDATE scan_settings SET workers=?,revision=?", test.workers, test.revision); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filename, 0600); err != nil {
				t.Fatal(err)
			}
			s, err := Open(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			settings, err := s.ScanSettings(ctx)
			if err != nil || settings != (ScanSettings{test.workers, test.revision}) {
				t.Fatal("migration changed existing settings", settings, err)
			}
			thumbnails, err := s.ThumbnailSettings(ctx)
			if err != nil || thumbnails != (ThumbnailSettings{64, 16, 1}) {
				t.Fatal("upgrade did not initialize independent thumbnail settings", thumbnails, err)
			}
			settings, err = s.SetScanSettings(ctx, test.revision, 128)
			if err != nil || settings.Workers != 128 || settings.Revision != test.revision+1 {
				t.Fatal("upgraded catalog rejected 128 workers", settings, err)
			}
			for _, invalid := range []int{0, 129} {
				if _, err := s.db.ExecContext(ctx, "UPDATE scan_settings SET workers=?", invalid); err == nil {
					t.Fatal("database accepted invalid worker count", invalid)
				}
			}
		})
	}
}

func TestScanSettingsBoundsRevisionAuthorityAndPersistence(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	settings, err := s.ScanSettings(ctx)
	if err != nil || settings != (ScanSettings{DefaultScanWorkers, 1}) {
		t.Fatal(settings, err)
	}

	for _, test := range []struct {
		name    string
		workers int
	}{
		{"zero", 0}, {"negative", -1}, {"too-many", MaxScanWorkers + 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := s.SetScanSettings(ctx, settings.Revision, test.workers); !errors.Is(err, ErrInvariant) {
				t.Fatal("invalid limit accepted", err)
			}
		})
	}
	for _, role := range []string{"editor", "viewer"} {
		t.Run(role, func(t *testing.T) {
			principal := testPrincipal(t, s, "worker-"+role, role)
			if _, err := s.SetScanSettings(principalContext(principal), settings.Revision, 2); !errors.Is(err, ErrForbidden) {
				t.Fatal("non-owner changed worker limits", err)
			}
		})
	}
	settings, err = s.SetScanSettings(ctx, settings.Revision, MaxScanWorkers)
	if err != nil || settings.Workers != MaxScanWorkers || settings.Revision != 2 {
		t.Fatal(settings, err)
	}
	if _, err := s.SetScanSettings(ctx, 1, 1); !errors.Is(err, ErrConflict) {
		t.Fatal("stale setting accepted", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	retained, err := reopened.ScanSettings(ctx)
	if err != nil || retained != settings {
		t.Fatal("worker settings lost on reopen", retained, err)
	}
	if _, err := reopened.SetScanSettings(ctx, retained.Revision, 1); err != nil {
		t.Fatal("minimum rejected", err)
	}
}

func TestScanSettingsPortablePristinePolicy(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	check := func() error {
		return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error { return portableFresh(ctx, tx) })
	}
	if err := check(); err != nil {
		t.Fatal("default scan settings dirty fresh portable target", err)
	}
	if _, err := s.SetScanSettings(ctx, 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := check(); err == nil {
		t.Fatal("configured target accepted as pristine")
	}
}
