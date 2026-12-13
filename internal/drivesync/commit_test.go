package drivesync

import (
	"errors"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestBaselineAndVerifiedJournalCommitIsAtomic(t *testing.T) {
	f := fixture(t, true)
	syncInitial(t, f)
	sel, err := f.service.selection(f.ctx, f.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	history, err := f.service.History(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := history[0]
	oldGeneration, oldRevision := sel.Generation, sel.revision
	sel.Generation++
	p.revision--
	if err := f.service.commitVerified(f.ctx, &sel, &p); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("stale journal accepted: %v", err)
	}
	after, err := f.service.selection(f.ctx, sel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Generation != oldGeneration || after.revision != oldRevision {
		t.Fatal("baseline advanced despite rolled-back journal")
	}
}
