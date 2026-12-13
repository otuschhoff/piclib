package catalog

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestDiscoveryRootOverlapUsesCatalogUnicodeComparison(t *testing.T) {
	for _, test := range []struct {
		name, first, alias string
		sensitive          bool
	}{
		{"normalization", "Caf\u00e9", "Cafe\u0301", true},
		{"full_fold", "Stra\u00dfe", "STRASSE", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			base := t.TempDir()
			root := source.Root{Path: filepath.Join(base, test.first), CaseSensitive: test.sensitive}
			if _, err := s.AuthorizeRoot(ctx, root); err != nil {
				t.Fatal(err)
			}
			root.Path = filepath.Join(base, test.alias)
			if _, err := s.AuthorizeRoot(ctx, root); !errors.Is(err, ErrRootOverlap) {
				t.Fatal("equivalent root registered twice", err)
			}
		})
	}
}

func TestDiscoveryStoredManagedSnapshotCannotOverrideCurrentRootKind(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	root, err := s.AuthorizeRoot(ctx, source.Root{Path: t.TempDir(), CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureRoot(ctx, root.ID, root.Revision, "managed", true); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.AuthorizedRoot(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetWriteAuthority(ctx, snapshot.ID, snapshot.Revision, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE roots SET kind='reference' WHERE id=?", root.ID); err != nil {
		t.Fatal(err)
	}
	if allowed, err := s.WriteApproved(ctx, snapshot); err != nil || allowed {
		t.Fatal("saved kind bypassed current policy", allowed, err)
	}
	if err := s.SetWriteAuthority(ctx, snapshot.ID, snapshot.Revision, true); !errors.Is(err, ErrUnmanaged) {
		t.Fatal("legacy consent bypassed current policy", err)
	}
}
