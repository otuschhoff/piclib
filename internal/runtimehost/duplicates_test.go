package runtimehost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"piclib/internal/catalog"
)

func TestDuplicateReviewMergeCleanupAndRestoreAPI(t *testing.T) {
	h, s, c, _, original, file := productionMediaHost(t)
	ctx := context.Background()
	managedRootID(t, s, file.RootID)
	id, err := catalog.ParseID(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(original), "copy.jpg"), data, 0600); err != nil {
		t.Fatal(err)
	}
	job, err := h.scanner.Start(ctx, first.RootID, "phase13-"+uuid.NewString(), false)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		scan, err := s.Scan(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if scan.State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("scan stalled", scan)
		}
		time.Sleep(10 * time.Millisecond)
	}
	copy, err := s.ObservedPath(ctx, first.RootID, "copy.jpg")
	if err != nil {
		t.Fatal(err)
	}
	photo, err := s.Photo(ctx, copy.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	rating := 5
	if err := s.EditMetadata(ctx, photo.ID, photo.Revision, catalog.MetadataEdit{Rating: &rating}); err != nil {
		t.Fatal(err)
	}
	body := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	clientFor(t, h.browser.url).call("POST", "/api/v1/duplicates/exact", body(ExactCommand{}), 401).Body.Close()
	for _, bad := range []ExactCommand{{SHA256: "not-a-hash"}, {Offset: -1}, {After: "bad"}, {SHA256: first.SHA256, Offset: 10000001}} {
		c.call("POST", "/api/v1/duplicates/exact", body(bad), 400).Body.Close()
	}
	list := decodeResponse[ExactPage](t, c.call("POST", "/api/v1/duplicates/exact", body(ExactCommand{}), 200))
	if len(list.Groups) != 1 || list.Groups[0].Copies != 2 {
		t.Fatal(list)
	}
	members := decodeResponse[ExactPage](t, c.call("POST", "/api/v1/duplicates/exact", body(ExactCommand{SHA256: first.SHA256, ExpectedRevision: list.Revision}), 200))
	if len(members.Members) != 2 || members.Members[0].VersionID == "" {
		t.Fatal(members)
	}
	comparison := decodeResponse[DuplicateComparison](t, c.call("POST", "/api/v1/duplicates/compare", body(DuplicateCompareCommand{string(copy.ID), string(first.ID)}), 200))
	var value string
	for _, f := range comparison.Source.Fields {
		if f.Name == "rating" {
			for _, m := range f.History {
				if m.Accepted {
					value = m.ID
					break
				}
			}
		}
	}
	if value == "" {
		t.Fatal("no mergeable rating")
	}
	merge := DuplicateMergeCommand{Source: comparison.Source.PhotoID, Target: comparison.Target.PhotoID, SourceRevision: comparison.Source.Revision, TargetRevision: comparison.Target.Revision, Values: []string{value}, Confirmed: true}
	c.call("POST", "/api/v1/duplicates/merge", body(merge), 200).Body.Close()
	c.call("POST", "/api/v1/duplicates/merge", body(merge), 409).Body.Close()
	view, err := s.PhotoMetadata(ctx, first.PhotoID)
	if err != nil || metadataDTO(view).Rating == nil || *metadataDTO(view).Rating != 5 {
		t.Fatal("metadata not merged", view, err)
	}
	c.call("POST", "/api/v1/duplicates/exact", body(ExactCommand{ExpectedRevision: list.Revision}), 409).Body.Close()
	root, err := s.AuthorizedRoot(ctx, first.RootID)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/operations/approval", body(WriteApprovalCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(root.Revision, 10), Approved: true}), 200).Body.Close()
	rev, err := s.CatalogRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	command := DuplicateCleanupCommand{RequestID: uuid.NewString(), Keeper: string(first.ID), Remove: string(copy.ID), KeeperRevision: members.Members[0].SourceRevision, RemoveRevision: members.Members[1].SourceRevision, ExpectedRevision: strconv.FormatInt(rev, 10), Confirmed: true, VersionRemovalConfirmed: true, ByteCompare: true}
	for _, m := range members.Members {
		if m.FileID == command.Keeper {
			command.KeeperRevision = m.SourceRevision
		}
		if m.FileID == command.Remove {
			command.RemoveRevision = m.SourceRevision
		}
	}
	unconfirmed := command
	unconfirmed.VersionRemovalConfirmed = false
	c.call("POST", "/api/v1/duplicates/cleanup", body(unconfirmed), 400).Body.Close()
	// Photo metadata revisions change independently of the source file tokens.
	op := decodeResponse[OperationDTO](t, c.call("POST", "/api/v1/duplicates/cleanup", body(command), 200))
	if op.Mode != "exact-cleanup" {
		t.Fatal(op)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		current, err := s.Operation(ctx, op.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cleanup failed", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.call("POST", "/api/v1/duplicates/cleanup", body(command), 200).Body.Close()
	if _, err := os.Stat(filepath.Join(filepath.Dir(original), "copy.jpg")); !os.IsNotExist(err) {
		t.Fatal("copy not retired", err)
	}
	c.call("POST", "/api/v1/operations/undo", body(OperationCommand{ID: op.ID, Confirmed: true}), 200).Body.Close()
	deadline = time.Now().Add(5 * time.Second)
	for {
		current, err := s.Operation(ctx, op.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == "undone" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("undo failed", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	after, err := os.ReadFile(original)
	if err != nil || string(after) != string(data) {
		t.Fatal("keeper changed", err)
	}
	after, err = os.ReadFile(filepath.Join(filepath.Dir(original), "copy.jpg"))
	if err != nil || string(after) != string(data) {
		t.Fatal("undo lost copy", err)
	}
}
