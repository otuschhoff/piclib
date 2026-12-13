package catalog

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/source"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func testPrincipal(t *testing.T, s *Store, name, role string) Principal {
	t.Helper()
	p, err := s.SavePrincipal(context.Background(), Principal{Username: name, Role: role, Hash: strings.Repeat("x", 100)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func principalContext(p Principal) context.Context {
	return WithAuthority(context.Background(), Authority{Principal: p, Capability: EditLibrary, Action: "POST test"})
}

func TestPrincipalMigrationRolesAndRevocation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	owner, err := s.PrincipalByName(ctx, "owner")
	if err != nil || owner.ID != "1" || owner.Role != "owner" || owner.Disabled {
		t.Fatal(owner, err)
	}
	if err := s.SetOwnerHash(ctx, 1, strings.Repeat("z", 100)); err != nil {
		t.Fatal(err)
	}
	updated, err := s.PrincipalByName(ctx, "owner")
	if err != nil || updated.Hash != strings.Repeat("z", 100) || updated.Revision != owner.Revision+1 {
		t.Fatal(updated, err)
	}
	editor := testPrincipal(t, s, "alice", "editor")
	if _, err := s.CreatePhoto(principalContext(editor), "shared"); err != nil {
		t.Fatal(err)
	}
	editor.Role = "viewer"
	saved, err := s.SavePrincipal(ctx, editor, editor.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePhoto(principalContext(editor), "revoked"); !errors.Is(err, ErrForbidden) {
		t.Fatal("old role survived", err)
	}
	if _, err := s.CreatePhoto(principalContext(saved), "viewer"); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer edited", err)
	}
	if _, err := s.SavePrincipal(ctx, saved, editor.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("stale role overwrote new role", err)
	}
	updated.Role = "editor"
	if _, err := s.SavePrincipal(ctx, updated, updated.Revision); !errors.Is(err, ErrInvariant) {
		t.Fatal("owner changed", err)
	}
}

func TestConcurrentPrincipalCommentsKeepAttributionAndRejectStaleEdits(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	alice, bob := testPrincipal(t, s, "alice", "editor"), testPrincipal(t, s, "bobby", "editor")
	photo, err := s.CreatePhoto(ctx, "shared")
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var work sync.WaitGroup
	for _, p := range []Principal{alice, bob} {
		work.Add(1)
		go func() {
			defer work.Done()
			<-start
			_, err := s.CreateComment(principalContext(p), photo.ID, photo.Revision, CommentInput{Source: "draft", Readable: "draft", Format: "plain", Author: "forged owner"})
			results <- err
		}()
	}
	close(start)
	work.Wait()
	close(results)
	ok, conflicts := 0, 0
	for err := range results {
		if err == nil {
			ok++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatal(ok, conflicts)
	}
	comments, err := s.Comments(ctx, photo.ID)
	if err != nil || len(comments) != 1 {
		t.Fatal(comments, err)
	}
	c := comments[0]
	if c.Author != "alice" && c.Author != "bobby" {
		t.Fatal("forged author", c.Author)
	}
	if _, err := s.EditComment(principalContext(bob), c.ID, c.Revision, CommentInput{Source: "second", Readable: "second", Format: "plain", Author: "forged"}, "edit"); err != nil {
		t.Fatal(err)
	}
	history, err := s.CommentHistory(ctx, c.ID, 0)
	if err != nil || len(history) < 2 || history[0].Author != "bobby" {
		t.Fatal(history, err)
	}
	audit, err := s.ActorAudit(ctx)
	if err != nil || len(audit) != 2 {
		t.Fatal(audit, err)
	}
}

func TestPrincipalResourcesJobsAdmissionAndRoleFences(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	alice, bob := testPrincipal(t, s, "alice", "editor"), testPrincipal(t, s, "bobby", "editor")
	a, b := principalContext(alice), principalContext(bob)
	root, err := s.AuthorizeRoot(ctx, source.Root{Path: t.TempDir(), CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	input := Job{Key: "actor-key", Intent: "same", Kind: "verify", Pool: "io", RootID: root.ID, RootRevision: root.Revision}
	id, err := s.CreateJob(a, input, []JobItem{{Path: "fixture.jpg"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateJob(b, input, []JobItem{{Path: "fixture.jpg"}}); !errors.Is(err, ErrForbidden) {
		t.Fatal("cross-user idempotency reuse", err)
	}
	if _, err := s.JobByKey(b, input.Key); !errors.Is(err, ErrForbidden) {
		t.Fatal("cross-user fast-path replay", err)
	}
	for i := range 7 {
		input.Key = "actor-job-" + strconv.Itoa(i)
		if _, err := s.CreateJob(a, input, []JobItem{{Path: "fixture.jpg"}}); err != nil {
			t.Fatal(err)
		}
	}
	input.Key = "actor-overflow"
	if _, err := s.CreateJob(a, input, []JobItem{{Path: "fixture.jpg"}}); !errors.Is(err, ErrBusy) {
		t.Fatal("per-user job cap", err)
	}
	if _, err := s.CreateJob(b, input, []JobItem{{Path: "fixture.jpg"}}); err != nil {
		t.Fatal("one user's quota blocked another", err)
	}
	job, err := s.Job(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ControlJob(b, id, job.Revision, false); !errors.Is(err, ErrForbidden) {
		t.Fatal("controlled other actor's job", err)
	}
	authority, found, err := s.JobAuthority(ctx, id)
	if err != nil || !found || authority.Principal.ID != alice.ID {
		t.Fatal(authority, found, err)
	}
	var firstUpload string
	for range 4 {
		id := uuid.NewString()
		if firstUpload == "" {
			firstUpload = id
		}
		if err := s.CreateUpload(a, Upload{ID: id, Name: "fixture.jpg", Bytes: 1, SHA256: strings.Repeat("a", 64), Expires: time.Now().Add(time.Hour).Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateUpload(a, Upload{ID: uuid.NewString(), Name: "fixture.jpg", Bytes: 1, SHA256: strings.Repeat("a", 64), Expires: time.Now().Add(time.Hour).Unix()}); !errors.Is(err, ErrBusy) {
		t.Fatal("per-user upload cap", err)
	}
	if _, err := s.Upload(b, firstUpload); !errors.Is(err, ErrForbidden) {
		t.Fatal("cross-user upload", err)
	}
	if err := s.ExpireUpload(b, firstUpload); !errors.Is(err, ErrForbidden) {
		t.Fatal("expired another user's upload", err)
	}
	owner, err := s.PrincipalByName(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	admin := WithAuthority(ctx, Authority{Principal: owner, Capability: AdminLibrary, Action: "POST test"})
	if _, err := s.Upload(admin, firstUpload); !errors.Is(err, ErrForbidden) {
		t.Fatal("owner transplanted a staged upload", err)
	}
	clock, err := s.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	preview := ImportPreview{ID: uuid.NewString(), RequestHash: strings.Repeat("b", 64), Plan: OperationPlan{Destination: root}, Revision: clock, Expires: time.Now().Add(time.Hour).Unix()}
	if err := s.SaveImportPreview(a, preview); err != nil {
		t.Fatal(err)
	}
	for _, reader := range []context.Context{b, admin} {
		if _, err := s.ImportPreview(reader, preview.ID); !errors.Is(err, ErrForbidden) {
			t.Fatal("prepared preview crossed principal", err)
		}
	}
	alice.Disabled = true
	if _, err := s.SavePrincipal(ctx, alice, alice.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Photo(WithAuthority(ctx, authority), "1"); !errors.Is(err, ErrForbidden) {
		t.Fatal("job retained revoked actor", err)
	}
	job, err = s.Job(ctx, id)
	if err != nil || job.State != "cancelled" {
		t.Fatal(job, err)
	}
	if err := s.ControlJob(ctx, id, job.Revision, true); !errors.Is(err, ErrForbidden) {
		t.Fatal("owner resurrected revoked actor job", err)
	}
}
