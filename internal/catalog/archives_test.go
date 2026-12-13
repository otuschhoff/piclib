package catalog

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/source"
)

func archiveCatalog(t *testing.T) (*Store, context.Context) {
	t.Helper()
	name := filepath.Join(".", ".archive-catalog-"+uuid.NewString())
	root, err := filepath.Abs(name)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Close()
		os.RemoveAll(root)
	})
	p, err := s.Principal(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	return s, WithAuthority(context.Background(), Authority{Principal: p, Capability: AdminLibrary, Action: "archive test"})
}

func TestArchiveCatalogOwnerAndGlobalReservations(t *testing.T) {
	s, ctx := archiveCatalog(t)
	if err := s.CreateArchive(context.Background(), uuid.NewString(), 1); !errors.Is(err, ErrForbidden) {
		t.Fatal("ambient catalog access admitted archive creation", err)
	}
	for _, expected := range []int{0, -1, ArchiveMaxParts + 1} {
		if err := s.CreateArchive(ctx, uuid.NewString(), expected); !errors.Is(err, ErrInvariant) {
			t.Fatal("invalid declaration accepted", expected, err)
		}
	}
	id := uuid.NewString()
	if err := s.CreateArchive(ctx, id, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginArchiveExtraction(ctx, id); !errors.Is(err, ErrConflict) {
		t.Fatal("unjournaled/incomplete archive extracted", err)
	}
	if err := s.CreateArchive(ctx, uuid.NewString(), 1); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateArchive(ctx, uuid.NewString(), 1); !errors.Is(err, ErrBusy) {
		t.Fatal("owner reservation limit not enforced", err)
	}
	editor, err := s.SavePrincipal(ctx, Principal{Username: "other", Role: "editor", Hash: strings.Repeat("x", 100)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	forged := editor
	forged.Role = "owner"
	forgedCtx := WithAuthority(context.Background(), Authority{Principal: forged, Capability: AdminLibrary})
	if _, err := s.Archive(forgedCtx, id); !errors.Is(err, ErrForbidden) {
		t.Fatal("forged owner role accessed archive", err)
	}
	// Legacy/future principal-bound rows also consume global quota. No single
	// principal can bypass it by leaving partial or failed bytes behind.
	if err := s.write(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		for range 2 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO archive_sessions
				(id,principal_id,principal_revision,expected_parts,state,created_ns,updated_ns)
				VALUES(?,?,1,1,'failed',0,0)`, uuid.NewString(), editor.ID); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE archive_sessions SET state='discarded' WHERE id=?", id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO archive_sessions
			(id,principal_id,principal_revision,expected_parts,state,created_ns,updated_ns)
			VALUES(?,?,1,1,'failed',0,0)`, uuid.NewString(), editor.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateArchive(ctx, uuid.NewString(), 1); !errors.Is(err, ErrBusy) {
		t.Fatal("global reservation limit not enforced", err)
	}
}

func TestArchiveCatalogRefusesForeignStagePath(t *testing.T) {
	s, ctx := archiveCatalog(t)
	id := uuid.NewString()
	if err := s.CreateArchive(ctx, id, 1); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(".", ".archive-foreign-"+uuid.NewString())
	if err := os.MkdirAll(filepath.Join(outside, id, "parts"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(outside) })
	absolute, err := filepath.Abs(filepath.Join(outside, id))
	if err != nil {
		t.Fatal(err)
	}
	root, err := source.PrivateRoot(absolute)
	if err != nil {
		t.Fatal(err)
	}
	stamp, err := root.ArchiveStamp()
	if err != nil {
		t.Fatal(err)
	}
	_, parts, opened, err := root.ArchiveDirectory("parts", false)
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	if err := s.AttachArchiveStage(ctx, id, ArchiveStage{Root: root, Stamp: stamp, Parts: parts}); !errors.Is(err, ErrInvariant) {
		t.Fatal("foreign private directory was adopted", err)
	}
	a, err := s.Archive(ctx, id)
	if err != nil || a.Stage != nil || a.State != "initializing" {
		t.Fatal("foreign stage journal was mutated", a, err)
	}
}
