package catalog

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestDiscoveryRootConfigurationBoundaries(t *testing.T) {
	ctx := context.Background()
	s, library := testStore(t)
	parent := filepath.Join(t.TempDir(), "photos")
	if err := os.MkdirAll(filepath.Join(parent, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := source.Authorize(parent, library)
	if err != nil {
		t.Fatal(err)
	}
	root, err := s.AuthorizeRoot(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.AuthorizeRoot(ctx, raw)
	if err != nil || again != root {
		t.Fatal("registration not idempotent", again, err)
	}
	nested, err := source.Authorize(filepath.Join(parent, "nested"), library)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthorizeRoot(ctx, nested); !errors.Is(err, ErrRootOverlap) {
		t.Fatal("overlap accepted", err)
	}
	if err := s.SetWriteAuthority(ctx, root.ID, root.Revision, true); !errors.Is(err, ErrUnmanaged) {
		t.Fatal("unmanaged consent accepted", err)
	}
	if err := s.ConfigureRoot(ctx, root.ID, root.Revision+1, "managed", true); !errors.Is(err, ErrConflict) {
		t.Fatal("stale role accepted", err)
	}
	if err := s.ConfigureRoot(ctx, root.ID, root.Revision, "managed", true); err != nil {
		t.Fatal(err)
	}
	root, err = s.AuthorizedRoot(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetWriteAuthority(ctx, root.ID, root.Revision, true); err != nil {
		t.Fatal(err)
	}
	summary, err := s.RootSummary(ctx, root.ID)
	if err != nil || !summary.Default {
		t.Fatal(summary, err)
	}
	if err := s.ConfigureRoot(ctx, root.ID, root.Revision, "reference", false); err != nil {
		t.Fatal(err)
	}
	root, err = s.AuthorizedRoot(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := s.WriteApproved(ctx, root)
	if err != nil || allowed {
		t.Fatal("write consent survived demotion", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	current, err := reopened.AuthorizedRoot(ctx, root.ID)
	if err != nil || current.Kind != "reference" || current.Revision != root.Revision {
		t.Fatal(current, err)
	}
}

func TestDiscoveryMigrationFencesLegacyReferenceWrites(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "catalog.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, migrationNames[:14]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO roots(id,path,kind,case_sensitive,normalization) VALUES(1,'/synthetic-reference','reference',1,'NFC');
	INSERT INTO authorized_roots(root_id,device,inode) VALUES(1,'1','2');
	INSERT INTO write_authorities VALUES(1,1,1);`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	root, err := s.AuthorizedRoot(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if root.Kind != "reference" || root.Revision != 2 {
		t.Fatal("legacy authority was silently retained", root)
	}
	allowed, err := s.WriteApproved(ctx, root)
	if err != nil || allowed {
		t.Fatal(allowed, err)
	}
}
