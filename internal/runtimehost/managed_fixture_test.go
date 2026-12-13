package runtimehost

import (
	"context"
	"github.com/otuschhoff/piclib/internal/catalog"
	"testing"
)

func managedTestRoot(t testing.TB, s *catalog.Store, root catalog.AuthorizedRoot) catalog.AuthorizedRoot {
	t.Helper()
	if err := s.ConfigureRoot(context.Background(), root.ID, root.Revision, "managed", false); err != nil {
		t.Fatal(err)
	}
	current, err := s.AuthorizedRoot(context.Background(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	return current
}

func managedRootID(t testing.TB, s *catalog.Store, text string) catalog.AuthorizedRoot {
	t.Helper()
	id, err := catalog.ParseID(text)
	if err != nil {
		t.Fatal(err)
	}
	root, err := s.AuthorizedRoot(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return managedTestRoot(t, s, root)
}
