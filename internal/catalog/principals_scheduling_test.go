package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestPrincipalWorkersAreBoundedAndScheduledBetweenActors(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	alice, bob := testPrincipal(t, store, "alice", "editor"), testPrincipal(t, store, "bobby", "editor")
	root, err := store.AuthorizeRoot(ctx, source.Root{Path: t.TempDir(), CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	add := func(p Principal, key string) {
		t.Helper()
		_, err := store.CreateJob(principalContext(p), Job{Key: key, Intent: "same", Kind: "verify", Pool: "io", RootID: root.ID, RootRevision: root.Revision}, []JobItem{{Path: "one.jpg"}, {Path: "two.jpg"}, {Path: "three.jpg"}})
		if err != nil {
			t.Fatal(err)
		}
	}
	claim := func(expected Principal) JobItem {
		t.Helper()
		job, item, err := store.ClaimJobItem(ctx, "verify", "io")
		if err != nil || job.ActorID != expected.ID {
			t.Fatal("unexpected actor scheduling", job.ActorID, expected.ID, err)
		}
		return item
	}
	finish := func(item JobItem) {
		t.Helper()
		if err := store.FinishJobItem(ctx, item, source.Result{SHA256: strings.Repeat("a", 64)}, nil, false); err != nil {
			t.Fatal(err)
		}
	}
	add(alice, "alice-first")
	first := claim(alice)
	if _, _, err := store.ClaimJobItem(ctx, "verify", "io"); !errors.Is(err, ErrNotFound) {
		t.Fatal("one principal occupied both pool workers", err)
	}
	add(bob, "bobby-second")
	second := claim(bob)
	finish(first)
	finish(second)
	third := claim(alice)
	finish(third)
	fourth := claim(bob)
	finish(fourth)
}
