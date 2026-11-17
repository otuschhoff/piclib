package catalog

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/google/uuid"
)

func privacyContext(p Principal, capability Capability) context.Context {
	return WithAuthority(context.Background(), Authority{Principal: p, Capability: capability, Action: "privacy test"})
}

func TestPhotoPrivacyAtomicVariantsScopeAndPersistence(t *testing.T) {
	s, root := testStore(t)
	ctx := t.Context()
	fixture := newPairingFixture(t, s, "privacy")
	date := "2020-01-02T03:04:05Z"
	raw := fixture.observe(t, "a/pair.ORF", variantExtraction(t, "orf", date), nil)
	jpeg := fixture.observe(t, "b/pair.jpg", variantExtraction(t, "jpeg", date), nil)
	public := fixture.observe(t, "c/public.jpg", variantExtraction(t, "jpeg", date), nil)
	owner, err := s.PrincipalByName(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	editor := testPrincipal(t, s, "privacyeditor", "editor")
	viewer := testPrincipal(t, s, "privacyviewer", "viewer")
	ownerCtx := privacyContext(owner, AdminLibrary)
	comment, err := s.CreateComment(ctx, raw.PhotoID, 1, CommentInput{Source: "secret", Readable: "secret", Format: "plain", Author: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.Photo(ctx, raw.PhotoID)
	b, _ := s.Photo(ctx, jpeg.PhotoID)
	before, _ := s.Info(ctx)
	input := []PhotoPrivacyRevision{{a.ID, a.Revision}, {b.ID, b.Revision}}
	for _, p := range []Principal{editor, viewer} {
		if _, _, err := s.SetPhotoPrivacy(privacyContext(p, ReadLibrary), input, true); !errors.Is(err, ErrForbidden) {
			t.Fatalf("%s changed privacy: %v", p.Role, err)
		}
	}
	stale := append([]PhotoPrivacyRevision(nil), input...)
	stale[1].Revision++
	if _, _, err := s.SetPhotoPrivacy(ownerCtx, stale, true); !errors.Is(err, ErrConflict) {
		t.Fatal("stale batch accepted", err)
	}
	unchanged, _ := s.Photo(ctx, a.ID)
	if unchanged.Private || unchanged.Revision != a.Revision {
		t.Fatal("partial transaction escaped rollback", unchanged)
	}
	revision, updated, err := s.SetPhotoPrivacy(ownerCtx, input, true)
	if err != nil || len(updated) != 2 || !updated[0].Private || updated[0].Revision != a.Revision+1 {
		t.Fatalf("authoritative response: %d %+v %v", revision, updated, err)
	}
	after, _ := s.Info(ctx)
	clock, _ := s.CatalogRevision(ctx)
	if after.PrivacyRevision <= before.PrivacyRevision || revision != clock {
		t.Fatal("privacy/catalog invalidation", before, after, revision)
	}
	q := BrowseQuery{Sort: "name", Direction: "asc", Limit: 200, Coalesce: true}
	for _, principal := range []Principal{editor, viewer} {
		t.Run(principal.Role, func(t *testing.T) {
			scoped := privacyContext(principal, ReadLibrary)
			for _, coalesce := range []bool{false, true} {
				q.Coalesce = coalesce
				page, err := s.Browse(scoped, q)
				if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Photo != public.PhotoID || len(page.Items[0].Variants) != 0 {
					t.Fatalf("private identity leaked: %+v %v", page, err)
				}
				q.Search = "pair"
				page, err = s.Browse(scoped, q)
				if err != nil || page.Total != 0 || len(page.Items) != 0 {
					t.Fatal("search/count leaked private photos", page, err)
				}
				q.Search = ""
			}
			page, err := s.ListPhotos(scoped, "", 200, 0)
			if err != nil || len(page.Photos) != 1 || page.Photos[0].ID != public.PhotoID {
				t.Fatal("list scope", page, err)
			}
			for name, read := range map[string]func() error{
				"photo":         func() error { _, e := s.Photo(scoped, raw.PhotoID); return e },
				"file":          func() error { _, e := s.ObservedFile(scoped, raw.ID); return e },
				"files":         func() error { _, e := s.PhotoFiles(scoped, raw.PhotoID); return e },
				"metadata":      func() error { _, e := s.PhotoMetadata(scoped, raw.PhotoID); return e },
				"file metadata": func() error { _, e := s.FileMetadata(scoped, raw.ID); return e },
				"versions":      func() error { _, e := s.Versions(scoped, raw.PhotoID); return e },
				"comments":      func() error { _, e := s.Comments(scoped, raw.PhotoID); return e },
				"comment":       func() error { _, e := s.Comment(scoped, comment.ID); return e },
				"history":       func() error { _, e := s.CommentHistory(scoped, comment.ID, 0); return e },
				"faces":         func() error { _, e := s.Faces(scoped, raw.PhotoID); return e },
				"pairs":         func() error { _, e := s.PairsByPhoto(scoped, raw.PhotoID); return e },
				"planning":      func() error { _, e := s.PlanningSnapshot(scoped, []ID{raw.PhotoID}); return e },
			} {
				t.Run(name, func(t *testing.T) {
					if err := read(); !errors.Is(err, ErrNotFound) {
						t.Fatalf("private read returned %v", err)
					}
				})
			}
		})
	}
	editCtx := privacyContext(editor, EditLibrary)
	if err := s.EditMetadata(editCtx, a.ID, updated[0].Revision, MetadataEdit{Description: ptrString("leak")}); !errors.Is(err, ErrNotFound) {
		t.Fatal("editor changed private metadata", err)
	}
	if err := s.UpdatePhoto(editCtx, public.PhotoID, 1, "public edit still works"); err != nil {
		t.Fatal("privacy disabled unrelated editing", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	persisted, err := reopened.Photo(ctx, raw.PhotoID)
	if err != nil || !persisted.Private || persisted.Revision != updated[0].Revision {
		t.Fatal("privacy not persisted", persisted, err)
	}
	_, expanded, err := reopened.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{raw.PhotoID, persisted.Revision}}, false)
	if err != nil || len(expanded) != 2 || expanded[0].Private || expanded[1].Private {
		t.Fatal("direct-source request did not expand counterpart", expanded, err)
	}
}

func ptrString(s string) *string { return &s }

func TestPhotoPrivacyRevisionNoopAndQueuedEditorScope(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	editor := testPrincipal(t, s, "queuededitor", "editor")
	editCtx := privacyContext(editor, EditLibrary)
	p, _ := s.CreatePhoto(ctx, "was public")
	f := newPairingFixture(t, s, "privacy-queued")
	file := f.observe(t, "queued.jpg", pairingExtraction("jpeg"), nil)
	if _, err := s.db.ExecContext(ctx, "UPDATE jobs SET state='completed' WHERE id=?", f.run.JobID); err != nil {
		t.Fatal(err)
	}
	destination := managedTestRoot(t, s, f.root)
	if err := s.SetWriteAuthority(ctx, destination.ID, destination.Revision, true); err != nil {
		t.Fatal(err)
	}
	clock, _ := s.CatalogRevision(ctx)
	op := Operation{ID: uuid.NewString(), Mode: "copy", RequestHash: file.SHA256, Plan: OperationPlan{Destination: destination, Files: []OperationFile{{SourceFile: &file.ID, SourceRoot: &destination.ID, SourceRevision: destination.Revision, SourceFileRevision: file.Revision, Signature: file.Signature, SHA256: file.SHA256, Source: "queued.jpg", Destination: "copy.jpg", Temporary: "copy.partial", Recovery: "copy.recovery", UndoRecovery: "copy.undo", Extraction: file.Extraction}}}}
	created, err := s.CreateOperation(editCtx, op, clock)
	if err != nil {
		t.Fatal(err)
	}
	authority, found, err := s.JobAuthority(ctx, *created.Job)
	if err != nil || !found || authority.Principal.ID != editor.ID {
		t.Fatal("queued work lost its authenticated actor", authority, found, err)
	}
	jobCtx := WithAuthority(ctx, authority)
	privatePhoto, _ := s.Photo(ctx, file.PhotoID)
	_, updated, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{file.PhotoID, privatePhoto.Revision}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Operation(editCtx, op.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("queued plan exposed private source", err)
	}
	if err := s.CheckOperation(editCtx, op); !errors.Is(err, ErrNotFound) {
		t.Fatal("queued editor job lost privacy scope", err)
	}
	if err := s.CheckOperation(jobCtx, op); !errors.Is(err, ErrNotFound) {
		t.Fatal("reconstructed queued context bypassed privacy", err)
	}
	before, _ := s.Info(ctx)
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{file.PhotoID, updated[0].Revision}}, true); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Info(ctx)
	if after.PrivacyRevision != before.PrivacyRevision {
		t.Fatal("no-op changed visibility revision", before, after)
	}
	if _, _, err := s.SetPhotoPrivacy(ctx, []PhotoPrivacyRevision{{p.ID, p.Revision}}, false); err != nil {
		t.Fatal(err)
	}
	again, _ := s.Info(ctx)
	if again.PrivacyRevision != after.PrivacyRevision {
		t.Fatal("public no-op invalidated media", strconv.FormatInt(again.PrivacyRevision, 10))
	}
}
