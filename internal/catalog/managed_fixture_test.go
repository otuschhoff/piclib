package catalog

import (
	"context"
	"testing"
)

func managedTestRoot(t testing.TB, s *Store, root AuthorizedRoot) AuthorizedRoot {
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
