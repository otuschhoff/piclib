package catalog

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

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
