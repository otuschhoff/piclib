package catalog

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestThumbnailSettingsBoundsRevisionAuthorityAndPersistence(t *testing.T) {
	s, path := testStore(t)
	ctx := t.Context()
	settings, err := s.ThumbnailSettings(ctx)
	if err != nil || settings != (ThumbnailSettings{64, 16, 1}) {
		t.Fatal(settings, err)
	}
	for _, test := range []struct {
		name            string
		fetch, generate int
	}{
		{"zero-fetch", 0, 16}, {"negative-fetch", -1, 16}, {"excess-fetch", 129, 16},
		{"zero-generate", 64, 0}, {"negative-generate", 64, -1}, {"excess-generate", 64, 129},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := s.SetThumbnailSettings(ctx, 1, test.fetch, test.generate); !errors.Is(err, ErrInvariant) {
				t.Fatal("invalid concurrency accepted", err)
			}
		})
	}
	for _, role := range []string{"editor", "viewer"} {
		t.Run(role, func(t *testing.T) {
			principal := testPrincipal(t, s, "thumbnail-"+role, role)
			if _, err := s.SetThumbnailSettings(principalContext(principal), 1, 1, 1); !errors.Is(err, ErrForbidden) {
				t.Fatal("non-owner changed concurrency", err)
			}
		})
	}
	settings, err = s.SetThumbnailSettings(ctx, 1, 128, 128)
	if err != nil || settings != (ThumbnailSettings{128, 128, 2}) {
		t.Fatal(settings, err)
	}
	if _, err := s.SetThumbnailSettings(ctx, 1, 1, 1); !errors.Is(err, ErrConflict) {
		t.Fatal("stale revision accepted", err)
	}
	for _, column := range []string{"fetch_workers", "generate_workers"} {
		for _, invalid := range []int{0, 129} {
			if _, err := s.db.ExecContext(ctx, "UPDATE thumbnail_settings SET "+column+"=?", invalid); err == nil {
				t.Fatal("database accepted invalid count", column, invalid)
			}
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	retained, err := reopened.ThumbnailSettings(ctx)
	if err != nil || retained != settings {
		t.Fatal("settings lost on reopen", retained, err)
	}
	if _, err := reopened.SetThumbnailSettings(ctx, retained.Revision, 1, 1); err != nil {
		t.Fatal("minimum rejected", err)
	}
}

func TestThumbnailSettingsPortablePristinePolicy(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	check := func() error {
		return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error { return portableFresh(ctx, tx) })
	}
	if err := check(); err != nil {
		t.Fatal("default thumbnail settings dirty fresh portable target", err)
	}
	if _, err := s.SetThumbnailSettings(ctx, 1, 32, 8); err != nil {
		t.Fatal(err)
	}
	if err := check(); err == nil {
		t.Fatal("configured target accepted as pristine")
	}
}
