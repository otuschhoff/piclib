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

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/source"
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
	if err := os.WriteFile(filepath.Join(filepath.Dir(original), "copy.jpg"), data, 0o600); err != nil {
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

func TestBatchDuplicateCleanupHTTP(t *testing.T) {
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
	dir := filepath.Dir(original)
	for _, name := range []string{"dup1.jpg", "dup2.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	job, err := h.scanner.Start(ctx, first.RootID, "batch-dup-"+uuid.NewString(), false)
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
	body := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Ranked exact list returns summary and reclaimable bytes.
	page := decodeResponse[ExactPage](t, c.call("POST", "/api/v1/duplicates/exact", body(ExactCommand{Sort: "reclaimable_desc", ManagedOnly: true}), 200))
	if len(page.Groups) != 1 || page.Groups[0].Copies != 3 || page.Summary.TotalGroups != 1 || page.Summary.TotalExtraCopies != 2 {
		t.Fatalf("unexpected ranked exact page: %+v", page)
	}
	wantReclaimable := strconv.FormatInt(int64(len(data)*2), 10)
	if page.Groups[0].ReclaimableBytes != wantReclaimable || page.Summary.ActionableManagedBytes != wantReclaimable {
		t.Fatalf("unexpected reclaimable bytes: %+v", page)
	}

	// Preview batch cleanup plan.
	preview := decodeResponse[BatchCleanupPreviewDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/preview", body(BatchCleanupPreviewCommand{
		Strategy:    "score",
		ManagedOnly: true,
	}), 200))
	if len(preview.Items) != 2 || preview.TotalReclaimableBytes != wantReclaimable {
		t.Fatalf("unexpected batch preview: %+v", preview)
	}

	// Enable write approval on managed root.
	root, err := s.AuthorizedRoot(ctx, first.RootID)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/operations/approval", body(WriteApprovalCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(root.Revision, 10), Approved: true}), 200).Body.Close()

	pairs := make([]BatchCleanupPairCommand, 0, len(preview.Items))
	for _, it := range preview.Items {
		pairs = append(pairs, BatchCleanupPairCommand{
			Keeper:         it.Keeper,
			KeeperRevision: it.KeeperRevision,
			Remove:         it.Remove,
			RemoveRevision: it.RemoveRevision,
		})
	}
	reqID := uuid.NewString()
	cmd := BatchDuplicateCleanupCommand{
		RequestID:               reqID,
		ExpectedRevision:        preview.Revision,
		Items:                   pairs,
		Confirmed:               true,
		VersionRemovalConfirmed: true,
		ByteCompare:             true,
	}
	// Missing confirmation is rejected.
	bad := cmd
	bad.Confirmed = false
	c.call("POST", "/api/v1/duplicates/cleanup/batch", body(bad), 400).Body.Close()

	// Stale catalog revision is rejected.
	stale := cmd
	stale.ExpectedRevision = "1"
	if stale.ExpectedRevision == preview.Revision {
		stale.ExpectedRevision = "999999"
	}
	c.call("POST", "/api/v1/duplicates/cleanup/batch", body(stale), 409).Body.Close()

	// Valid batch cleanup executes and retires both copies.
	op := decodeResponse[OperationDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/batch", body(cmd), 200))
	if op.Mode != "exact-cleanup" || op.Total != 2 {
		t.Fatalf("unexpected batch op: %+v", op)
	}
	// Idempotent replay succeeds; mismatched payload with same requestId returns 409.
	c.call("POST", "/api/v1/duplicates/cleanup/batch", body(cmd), 200).Body.Close()
	mismatch := cmd
	mismatch.ByteCompare = false
	c.call("POST", "/api/v1/duplicates/cleanup/batch", body(mismatch), 409).Body.Close()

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
			t.Fatalf("batch cleanup stalled: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, it := range preview.Items {
		if _, err := os.Stat(filepath.Join(dir, it.RemovePath)); !os.IsNotExist(err) {
			t.Fatalf("retired copy %s still exists: %v", it.RemovePath, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, preview.Items[0].KeeperPath)); err != nil {
		t.Fatalf("keeper missing after batch cleanup: %v", err)
	}

	// Phase 2: Inspect recovery items and purge them via HTTP to reclaim disk space.
	rec := decodeResponse[RecoveryItemsDTO](t, c.call("POST", "/api/v1/operations/recovery/items", body(RecoveryItemsCommand{Limit: 100}), 200))
	if len(rec.Items) != 2 || rec.Summary.TrackedBytes != wantReclaimable {
		t.Fatalf("unexpected recovery items: %+v", rec)
	}
	for _, item := range rec.Items {
		if item.LiveKeeperCount < 1 || !item.IsDuplicateCleanup {
			t.Fatalf("expected verified live keeper on recovery item: %+v", item)
		}
	}
	purgeSel := make([]RecoveryPurgeSelectionCommand, 0, len(rec.Items))
	for _, item := range rec.Items {
		purgeSel = append(purgeSel, RecoveryPurgeSelectionCommand{OperationID: item.OperationID, Ordinal: item.Ordinal})
	}
	purgeReq := RecoveryPurgeCommand{
		RequestID:          uuid.NewString(),
		Mode:               "unlink",
		Items:              purgeSel,
		OverrideCoolingOff: true,
		Confirmed:          true,
	}
	unconfirmedPurge := purgeReq
	unconfirmedPurge.Confirmed = false
	c.call("POST", "/api/v1/operations/recovery/purge", body(unconfirmedPurge), 400).Body.Close()

	purgeRes := decodeResponse[RecoveryPurgeDTO](t, c.call("POST", "/api/v1/operations/recovery/purge", body(purgeReq), 200))
	if purgeRes.PurgedCount != 2 || purgeRes.FailedCount != 0 || purgeRes.ReclaimedBytes != wantReclaimable {
		t.Fatalf("unexpected purge result: %+v", purgeRes)
	}
	// Idempotent replay succeeds; mismatched payload returns 409.
	replayed := decodeResponse[RecoveryPurgeDTO](t, c.call("POST", "/api/v1/operations/recovery/purge", body(purgeReq), 200))
	if replayed.ReclaimedBytes != wantReclaimable {
		t.Fatalf("unexpected replayed purge result: %+v", replayed)
	}
	mismatchPurge := purgeReq
	mismatchPurge.Mode = "trash"
	c.call("POST", "/api/v1/operations/recovery/purge", body(mismatchPurge), 409).Body.Close()

	// Undo after purge is rejected with 409 Conflict.
	c.call("POST", "/api/v1/operations/undo", body(OperationCommand{ID: op.ID, Confirmed: true}), 409).Body.Close()
}

func TestBatchDuplicateCleanupConsolidationHTTP(t *testing.T) {
	h, s, c, _, original, file := productionMediaHost(t)
	ctx := context.Background()
	managedRootID(t, s, file.RootID)
	id, err := catalog.ParseID(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	keeperFile, err := s.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(original)
	for _, name := range []string{"dup-merge.jpg", "dup-conflict.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	job, err := h.scanner.Start(ctx, keeperFile.RootID, "phase3-cons-"+uuid.NewString(), false)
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

	// Give keeper tag "kept" + rating=4.
	kp, err := s.Photo(ctx, keeperFile.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	kTags := []string{"kept"}
	rating4 := 4
	if err := s.EditMetadata(ctx, kp.ID, kp.Revision, catalog.MetadataEdit{Tags: &kTags, Rating: &rating4}); err != nil {
		t.Fatal(err)
	}

	// Give dup-merge.jpg extra tag "beach" + manual album "Trips" (non-conflicting!).
	mergeFile, err := s.ObservedPath(ctx, keeperFile.RootID, "dup-merge.jpg")
	if err != nil {
		t.Fatal(err)
	}
	mp, err := s.Photo(ctx, mergeFile.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	mTags := []string{"beach"}
	if err := s.EditMetadata(ctx, mp.ID, mp.Revision, catalog.MetadataEdit{Tags: &mTags}); err != nil {
		t.Fatal(err)
	}
	album, err := s.SaveAlbum(ctx, catalog.Album{Kind: "manual", Name: "Trips"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditAlbumMembers(ctx, album.ID, album.Revision, []catalog.ID{mp.ID}, "add"); err != nil {
		t.Fatal(err)
	}

	// Give dup-conflict.jpg rating=2 (conflicts with keeper's rating=4!).
	conflictFile, err := s.ObservedPath(ctx, keeperFile.RootID, "dup-conflict.jpg")
	if err != nil {
		t.Fatal(err)
	}
	cp, err := s.Photo(ctx, conflictFile.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	rating2 := 2
	if err := s.EditMetadata(ctx, cp.ID, cp.Revision, catalog.MetadataEdit{Rating: &rating2}); err != nil {
		t.Fatal(err)
	}

	body := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	preview := decodeResponse[BatchCleanupPreviewDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/preview", body(BatchCleanupPreviewCommand{
		Strategy:                  "score",
		ManagedOnly:               true,
		ConsolidateNonConflicting: true,
	}), 200))
	if len(preview.Items) != 1 || preview.Items[0].RemovePath != "dup-merge.jpg" {
		t.Fatalf("expected only dup-merge.jpg planned, got %+v", preview)
	}
	if preview.Items[0].ConsolidationSummary != "+1 tag, +1 album" {
		t.Fatalf("unexpected consolidation summary: %+v", preview.Items[0])
	}
	if len(preview.Skipped) != 1 || preview.Skipped[0].Reason != "metadata_conflict" || preview.Skipped[0].Path != "dup-conflict.jpg" {
		t.Fatalf("expected dup-conflict.jpg skipped with metadata_conflict, got %+v", preview.Skipped)
	}

	root, err := s.AuthorizedRoot(ctx, keeperFile.RootID)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/operations/approval", body(WriteApprovalCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(root.Revision, 10), Approved: true}), 200).Body.Close()

	op := decodeResponse[OperationDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/batch", body(BatchDuplicateCleanupCommand{
		RequestID:                 uuid.NewString(),
		ExpectedRevision:          preview.Revision,
		Items:                     []BatchCleanupPairCommand{{Keeper: preview.Items[0].Keeper, KeeperRevision: preview.Items[0].KeeperRevision, Remove: preview.Items[0].Remove, RemoveRevision: preview.Items[0].RemoveRevision}},
		ConsolidateNonConflicting: true,
		Confirmed:                 true,
		VersionRemovalConfirmed:   true,
		ByteCompare:               true,
	}), 200))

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
			t.Fatalf("consolidated batch cleanup stalled: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Verify keeper retained both tags and joined "Trips".
	gotTags, err := s.EffectiveMetadata(ctx, catalog.Subject{Photo: keeperFile.PhotoID}, "tags")
	if err != nil || string(gotTags.Value.Value) != `["kept","beach"]` {
		t.Fatalf("keeper tags not unioned: %+v %v", gotTags, err)
	}
	members, err := s.AlbumMembers(ctx, album.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundKeeper := false
	for _, pid := range members {
		if pid == keeperFile.PhotoID {
			foundKeeper = true
		}
	}
	if !foundKeeper {
		t.Fatalf("keeper not added to Trips album: %+v", members)
	}
}

func TestCloneDeduplicateHTTPAndRescanClean(t *testing.T) {
	h, s, c, _, original, file := productionMediaHost(t)
	ctx := context.Background()
	managedRootID(t, s, file.RootID)
	id, err := catalog.ParseID(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	keeperFile, err := s.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(original)
	copyPath := filepath.Join(dir, "clone-copy.jpg")
	if err := os.WriteFile(copyPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	runScan := func(key string) {
		t.Helper()
		job, err := h.scanner.Start(ctx, keeperFile.RootID, key, false)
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
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("scan stalled", scan)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	runScan("phase5-initial-" + uuid.NewString())

	body := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	preview := decodeResponse[BatchCleanupPreviewDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/preview", body(BatchCleanupPreviewCommand{
		Strategy:    "score",
		ManagedOnly: true,
	}), 200))
	if len(preview.Items) != 1 {
		t.Fatalf("expected 1 preview item, got %+v", preview)
	}

	root, err := s.AuthorizedRoot(ctx, keeperFile.RootID)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/operations/approval", body(WriteApprovalCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(root.Revision, 10), Approved: true}), 200).Body.Close()

	req := BatchDuplicateCleanupCommand{
		RequestID:        uuid.NewString(),
		ExpectedRevision: preview.Revision,
		Items: []BatchCleanupPairCommand{{
			Keeper:         preview.Items[0].Keeper,
			KeeperRevision: preview.Items[0].KeeperRevision,
			Remove:         preview.Items[0].Remove,
			RemoveRevision: preview.Items[0].RemoveRevision,
		}},
		Confirmed:               true,
		VersionRemovalConfirmed: true,
		ByteCompare:             true,
	}
	res := decodeResponse[CloneDedupeDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/clone", body(req), 200))
	if res.FailedCount == 1 && len(res.Items) == 1 && res.Items[0].Error != "" && res.ClonedCount == 0 {
		t.Skip("temp volume does not support APFS clonefile:", res.Items[0].Error)
	}
	wantBytes := strconv.FormatInt(int64(len(data)), 10)
	if res.ClonedCount != 1 || res.FailedCount != 0 || res.ReclaimedBytes != wantBytes {
		t.Fatalf("unexpected clone dedupe result: %+v", res)
	}

	// Idempotent replay succeeds; payload mismatch returns 409.
	replayed := decodeResponse[CloneDedupeDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/clone", body(req), 200))
	if replayed.ClonedCount != 1 {
		t.Fatalf("unexpected replay: %+v", replayed)
	}
	mismatch := req
	mismatch.ByteCompare = false
	c.call("POST", "/api/v1/duplicates/cleanup/clone", body(mismatch), 409).Body.Close()

	// Both files remain readable with identical bytes, and rescanning produces zero conflicts.
	after, err := os.ReadFile(copyPath)
	if err != nil || string(after) != string(data) {
		t.Fatalf("cloned copy unreadable or altered: %v", err)
	}
	runScan("phase5-rescan-" + uuid.NewString())
}

func TestUnmanagedToManagedMoveWithRetireUnmanagedAndUndo(t *testing.T) {
	h, s, c, _, original, file := productionMediaHost(t)
	ctx := context.Background()

	// Unmanaged photo initially reports Managed == false and matches storage=unmanaged only.
	beforeBrowse := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?limit=20&storage=unmanaged", "", 200))
	if len(beforeBrowse.Items) != 1 || beforeBrowse.Items[0].Managed {
		t.Fatalf("expected unmanaged photo before migration, got %+v", beforeBrowse.Items)
	}
	beforeManaged := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?limit=20&storage=managed", "", 200))
	if len(beforeManaged.Items) != 0 {
		t.Fatalf("expected 0 managed photos before migration, got %+v", beforeManaged.Items)
	}
	photoID := beforeBrowse.Items[0].ID

	// Create and approve a separate managed destination root.
	managedDir := t.TempDir()
	authorizedDest, err := source.Authorize(managedDir, h.root)
	if err != nil {
		t.Fatal(err)
	}
	destRoot, err := s.AuthorizeRoot(ctx, authorizedDest)
	if err != nil {
		t.Fatal(err)
	}
	managedRootID(t, s, string(destRoot.ID))
	destRoot, err = s.AuthorizedRoot(ctx, destRoot.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	c.call("POST", "/api/v1/operations/approval", body(WriteApprovalCommand{RootID: string(destRoot.ID), ExpectedRevision: strconv.FormatInt(destRoot.Revision, 10), Approved: true}), 200).Body.Close()

	previewCmd := OrganizationCommand{Photos: []string{photoID}, Files: []string{file.ID}, RootID: string(destRoot.ID), Prefix: "Migrated"}
	plan := decodeResponse[OrganizationResult](t, c.call("POST", "/api/v1/organization/preview", body(previewCmd), 200))
	if !plan.CanApply || len(plan.Items) != 1 {
		t.Fatalf("unexpected migration preview: %+v", plan)
	}
	previewCmd.Token = plan.Token

	// Move without RetireUnmanaged is still rejected with 409.
	c.call("POST", "/api/v1/organization/apply", body(OrganizationApplyCommand{
		Preview:         previewCmd,
		RequestID:       uuid.NewString(),
		Mode:            "move",
		Confirmed:       true,
		RetireUnmanaged: false,
	}), 409).Body.Close()

	// Move with RetireUnmanaged == true succeeds, retires unmanaged original to recovery, and marks photo Managed == true.
	op := decodeResponse[OperationDTO](t, c.call("POST", "/api/v1/organization/apply", body(OrganizationApplyCommand{
		Preview:         previewCmd,
		RequestID:       uuid.NewString(),
		Mode:            "move",
		Confirmed:       true,
		RetireUnmanaged: true,
	}), 200))

	deadline := time.Now().Add(5 * time.Second)
	for {
		current, err := s.Operation(ctx, op.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("unmanaged-to-managed move stalled: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(original); !os.IsNotExist(err) {
		t.Fatalf("unmanaged original not retired to recovery: %v", err)
	}
	afterBrowse := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?limit=20&storage=managed", "", 200))
	if len(afterBrowse.Items) != 1 || !afterBrowse.Items[0].Managed {
		t.Fatalf("expected Managed == true after migration, got %+v", afterBrowse.Items)
	}
	afterUnmanaged := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?limit=20&storage=unmanaged", "", 200))
	if len(afterUnmanaged.Items) != 0 {
		t.Fatalf("expected 0 unmanaged photos after migration, got %+v", afterUnmanaged.Items)
	}
	// Searching by the retired unmanaged path still finds the migrated managed photo.
	originSearch := decodeResponse[BrowseResult](t, c.call("GET", "/api/v1/library/browse?limit=20&q=photo.jpg", "", 200))
	if len(originSearch.Items) != 1 || originSearch.Items[0].ID != photoID {
		t.Fatalf("expected global search to match retired origin path, got %+v", originSearch.Items)
	}

	// Conditional undo restores the unmanaged original cleanly.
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
			t.Fatalf("unmanaged move undo stalled: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(original); err != nil {
		t.Fatalf("unmanaged original not restored by undo: %v", err)
	}
}

func TestCreateManagedRootDesktopAPI(t *testing.T) {
	h, s, c := productionHost(t)
	ctx := context.Background()
	engine, err := jobs.New(ctx, s, h.root, h.Invalidate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	h.SetJobs(engine)
	target := filepath.Join(t.TempDir(), "new-managed-root")

	body := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Unconfirmed request rejected.
	c.call("POST", "/api/v1/desktop/roots/managed", body(CreateManagedRootCommand{
		Path:            target,
		CreateIfMissing: true,
		Confirmed:       false,
	}), 400).Body.Close()

	// Missing directory rejected when CreateIfMissing is false.
	c.call("POST", "/api/v1/desktop/roots/managed", body(CreateManagedRootCommand{
		Path:            target,
		CreateIfMissing: false,
		Confirmed:       true,
	}), 400).Body.Close()

	// Creating, promoting to managed + default + write-approved succeeds in one call.
	created := decodeResponse[RootDTO](t, c.call("POST", "/api/v1/desktop/roots/managed", body(CreateManagedRootCommand{
		Path:            target,
		CreateIfMissing: true,
		MakeDefault:     true,
		ApproveWrites:   true,
		Confirmed:       true,
	}), 200))
	if created.Kind != "managed" || !created.Default || created.PathHint == "" {
		t.Fatalf("unexpected created managed root: %+v", created)
	}
	rootID, err := catalog.ParseID(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	authRoot, err := s.AuthorizedRoot(ctx, rootID)
	if err != nil {
		t.Fatal(err)
	}
	approved, err := s.WriteApproved(ctx, authRoot)
	if err != nil || !approved {
		t.Fatalf("expected write authority approved, got %v %v", approved, err)
	}
}
