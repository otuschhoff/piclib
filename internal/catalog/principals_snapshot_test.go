package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoredSnapshotDisablesNamedUsersAndPreservesAttribution(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	user := testPrincipal(t, store, "alice", "editor")
	if _, err := store.CreatePhoto(principalContext(user), "Attributed before backup"); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := store.Backup(ctx, filepath.Join(root, "catalog.sqlite")); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if err := restored.PrepareRestoredSnapshot(ctx, HighWater{}); err != nil {
		t.Fatal(err)
	}
	saved, err := restored.PrincipalByName(ctx, "alice")
	if err != nil || !saved.Disabled || saved.ID != user.ID || saved.Revision != user.Revision+1 || saved.Hash != user.Hash {
		t.Fatal("restore changed identity or retained active user authority", saved.Username, saved.Disabled, saved.ID, err)
	}
	if _, err := restored.CreatePhoto(principalContext(user), "Revoked after restore"); !errors.Is(err, ErrForbidden) {
		t.Fatal("pre-restore actor retained authority", err)
	}
	owner, err := restored.PrincipalByName(ctx, "owner")
	if err != nil || owner.Disabled || owner.Role != "owner" {
		t.Fatal(owner.Username, owner.Disabled, err)
	}
	audit, err := restored.ActorAudit(ctx)
	if err != nil || len(audit) != 1 || audit[0].PrincipalID != user.ID || audit[0].Username != user.Username {
		t.Fatal("restore lost original attribution", audit, err)
	}
}
