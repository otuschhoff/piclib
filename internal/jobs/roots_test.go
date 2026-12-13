package jobs

import (
	"context"
	"errors"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestStartupRevocationAndReauthorization(t *testing.T) {
	engine, store, root, path := fixture(t)
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := ConfigureRoots(ctx, store, engine.library, []string{string(root.ID)}, []string{path}); err != nil {
		t.Fatal(err)
	}
	current, err := store.AuthorizedRoot(ctx, root.ID)
	if err != nil || !current.Active || current.Revision != root.Revision+2 {
		t.Fatalf("reauthorization: %+v %v", current, err)
	}
	if err := ConfigureRoots(ctx, store, engine.library, []string{string(root.ID)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureRoots(ctx, store, engine.library, []string{string(root.ID)}, nil); err != nil {
		t.Fatalf("idempotent revoke: %v", err)
	}
	if err := ConfigureRoots(ctx, store, engine.library, []string{"INVALID"}, nil); err == nil {
		t.Fatal("invalid root accepted")
	}
	if err := ConfigureRoots(ctx, store, engine.library, []string{"zz"}, nil); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("unknown root: %v", err)
	}
}
