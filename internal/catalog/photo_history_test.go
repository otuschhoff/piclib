package catalog

import (
	"errors"
	"strconv"
	"testing"
)

func TestPhotoChangeHistoryAndSelectiveRestore(t *testing.T) {
	s, _ := testStore(t)
	a := principalContext(testPrincipal(t, s, "history-alice", "editor"))
	b := principalContext(testPrincipal(t, s, "history-bob", "editor"))
	p, err := s.CreatePhoto(a, "Initial")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePhoto(a, p.ID, p.Revision, "Alice's edit"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePhoto(b, p.ID, p.Revision+1, "Bob's edit"); err != nil {
		t.Fatal(err)
	}
	history, err := s.PhotoChangeHistory(a, p.ID, 0)
	if err != nil || len(history.Events) != 2 {
		t.Fatalf("history: %+v %v", history, err)
	}
	first := history.Events[0]
	if first.Actor != "history-bob" || first.Before != "Alice's edit" || first.After != "Bob's edit" || !first.CanRestore {
		t.Fatalf("latest event: %+v", first)
	}
	id, err := strconv.ParseInt(first.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestorePhotoHistoryText(a, p.ID, id, p.Revision+1, "before"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale restore: %v", err)
	}
	if out, err := s.RestorePhotoHistoryText(a, p.ID, id, p.Revision+2, "before"); err != nil || out.Changed != 1 {
		t.Fatalf("restore: %+v %v", out, err)
	}
	history, err = s.PhotoChangeHistory(b, p.ID, 0)
	if err != nil || len(history.Events) != 3 || history.Events[0].Actor != "history-alice" || history.Events[0].After != "Alice's edit" {
		t.Fatalf("restored history: %+v %v", history, err)
	}
	older, err := s.PhotoChangeHistory(a, p.ID, id)
	if err != nil || len(older.Events) != 1 {
		t.Fatalf("older history: %+v %v", older, err)
	}
	viewer := testPrincipal(t, s, "history-viewer", "viewer")
	read := WithAuthority(t.Context(), Authority{Principal: viewer, Capability: ReadLibrary})
	view, err := s.PhotoChangeHistory(read, p.ID, 0)
	if err != nil || len(view.Events) != 3 || !view.Events[0].CanRestore {
		t.Fatalf("viewer history: %+v %v", view, err)
	}
	if out, err := s.RestorePhotoHistoryText(read, p.ID, id, p.Revision+3, "after"); err != nil || out.Changed != 1 {
		t.Fatalf("viewer restore: %v", err)
	}
	if _, _, err := s.SetPhotoPrivacy(t.Context(), []PhotoPrivacyRevision{{ID: p.ID, Revision: p.Revision + 4}}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PhotoChangeHistory(read, p.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private history: %v", err)
	}
}
