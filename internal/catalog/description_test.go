package catalog

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestPhotoDescriptionProjectionHistoryAndUndo(t *testing.T) {
	store, _ := testStore(t)
	viewer := testPrincipal(t, store, "caption-viewer", "viewer")
	view := WithAuthority(t.Context(), Authority{Principal: viewer, Capability: ReadLibrary})
	editor := principalContext(testPrincipal(t, store, "caption-editor", "editor"))
	const legacy = "oldcaption *literally* <trail>"
	photo, err := store.CreatePhoto(editor, legacy)
	if err != nil {
		t.Fatal(err)
	}
	read := func() PhotoDescription {
		t.Helper()
		out, err := store.PhotoDescription(view, photo.ID)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	checkSearch := func(query string, count int) {
		t.Helper()
		result, err := store.Browse(view, BrowseQuery{Search: query, Sort: "name", Direction: "asc", Limit: 5})
		if err != nil || result.Total != count {
			t.Fatalf("search %q = %+v, %v; want %d", query, result, err, count)
		}
	}
	first := read()
	if !strings.Contains(first.Source, `\*literally\*`) ||
		!strings.Contains(first.HTML, `*literally* &lt;trail&gt;`) {
		t.Fatalf("legacy text was interpreted as Markdown: %+v", first)
	}
	if same, err := store.SetPhotoDescription(view, photo.ID, first.Revision, first.Source); err != nil || same != first {
		t.Fatalf("unchanged legacy source was altered: %+v %v", same, err)
	}
	const source = "# Newcaption\n\n**Wildlife** [ref](https://onlylinktarget.example)"
	next, err := store.SetPhotoDescription(view, photo.ID, first.Revision, source)
	if err != nil || next.Source != source || !strings.Contains(next.HTML, "<strong>Wildlife</strong>") ||
		next.Revision != first.Revision+1 {
		t.Fatalf("Markdown edit = %+v, %v", next, err)
	}
	caption := livePhoto(t, store, photo.ID).Description
	if caption != "Newcaption Wildlife ref" {
		t.Fatalf("caption = %q", caption)
	}
	checkSearch("oldcaption", 0)
	checkSearch("wildlife", 1)
	checkSearch("onlylinktarget", 0)
	if _, err := store.SetPhotoDescription(view, photo.ID, first.Revision, "old revision"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	history, err := store.PhotoChangeHistory(view, photo.ID, 0)
	if err != nil || len(history.Events) != 1 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	event := history.Events[0]
	if event.Actor != viewer.Username || event.Before != legacy || event.After != source || !event.CanRestore {
		t.Fatalf("wrong history event: %+v", event)
	}
	id, err := strconv.ParseInt(event.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RestorePhotoHistoryText(view, photo.ID, id, first.Revision, "before"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale restore: %v", err)
	}
	if _, err := store.RestorePhotoHistoryText(view, photo.ID, id, next.Revision, "before"); err != nil {
		t.Fatal(err)
	}
	if restored := read(); restored.Source != first.Source || restored.HTML != first.HTML {
		t.Fatalf("legacy text not restored: %+v", restored)
	}
	checkSearch("oldcaption", 1)
	checkSearch("wildlife", 0)
	if _, err := store.RestorePhotoHistoryText(view, photo.ID, id, next.Revision+1, "after"); err != nil {
		t.Fatal(err)
	}
	if restored := read(); restored.Source != next.Source || restored.HTML != next.HTML {
		t.Fatalf("Markdown source not restored: %+v", restored)
	}
	legacyEdit := "replaced via metadata"
	if err := store.EditMetadata(editor, photo.ID, read().Revision, MetadataEdit{Description: &legacyEdit}); err != nil {
		t.Fatal(err)
	}
	stack, err := store.ChangeStack(editor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.StepChangeStack(editor, stack.Version, "undo"); err != nil {
		t.Fatal(err)
	}
	if undone := read(); undone.Source != next.Source || undone.HTML != next.HTML {
		t.Fatalf("undo did not restore Markdown: %+v", undone)
	}
}
