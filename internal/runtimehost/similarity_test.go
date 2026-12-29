package runtimehost

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/imaging"
)

func TestSimilarityAnalysisCandidatesReviewAndStaleAPI(t *testing.T) {
	h, s, c, _, original, file := productionMediaHost(t)
	tools, err := imaging.New()
	if err != nil {
		t.Fatal(err)
	}
	h.scanner.Render = func(ctx context.Context, file *os.File) ([]byte, string, error) {
		p, err := tools.RenderFile(ctx, file, 320, false)
		if err != nil {
			return nil, "", err
		}
		data, err := json.Marshal(p.Provenance)
		return p.JPEG, string(data), err
	}
	ctx := context.Background()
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
	if err := os.WriteFile(filepath.Join(filepath.Dir(original), "similar.jpg"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	job, err := h.scanner.Start(ctx, first.RootID, "similarity-"+uuid.NewString(), false)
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
	c.call("POST", "/api/v1/duplicates/analyze", body(SimilarityAnalysisCommand{Limit: 9}), 400).Body.Close()
	h.similarityMu.Lock()
	c.call("POST", "/api/v1/duplicates/analyze", body(SimilarityAnalysisCommand{Limit: 1}), 409).Body.Close()
	h.similarityMu.Unlock()
	cursor := ""
	stored := 0
	for i := 0; i < 4; i++ {
		page := decodeResponse[SimilarityAnalysisDTO](t, c.call("POST", "/api/v1/duplicates/analyze", body(SimilarityAnalysisCommand{After: cursor, Limit: 1}), 200))
		if len(page.Failures) > 0 {
			t.Fatal(page)
		}
		stored += page.Stored
		cursor = page.NextCursor
		if !page.More {
			break
		}
	}
	if stored != 2 {
		t.Fatal("analysis lost eligible files", stored)
	}
	p := decodeResponse[SimilarityCandidatesDTO](t, c.call("POST", "/api/v1/duplicates/candidates", body(SimilarityCandidatesCommand{FileID: string(first.ID), Limit: 6}), 200))
	if len(p.Candidates) != 1 || p.MediaRevision == "" || p.Examined > 6 || p.Reranked > 6 {
		t.Fatal(p)
	}
	candidate := p.Candidates[0]
	if candidate.MediaRevision == "" || candidate.ReviewState != "unreviewed" || candidate.ReviewRevision != "0" {
		t.Fatal(candidate)
	}
	request := SimilarityReviewCommand{FileA: string(first.ID), FileB: candidate.FileID, RevisionA: candidate.SourceRevision, RevisionB: candidate.CandidateRevision, Decision: "accepted", ExpectedRevision: "0"}
	bad := request
	bad.Decision = "delete"
	c.call("POST", "/api/v1/duplicates/review", body(bad), 400).Body.Close()
	bad = request
	bad.RevisionA = "stale"
	c.call("POST", "/api/v1/duplicates/review", body(bad), 400).Body.Close()
	review := decodeResponse[SimilarityReviewDTO](t, c.call("POST", "/api/v1/duplicates/review", body(request), 200))
	if review.State != "accepted" || review.Revision != "1" {
		t.Fatal(review)
	}
	c.call("POST", "/api/v1/duplicates/review", body(request), 409).Body.Close()
	p = decodeResponse[SimilarityCandidatesDTO](t, c.call("POST", "/api/v1/duplicates/candidates", body(SimilarityCandidatesCommand{FileID: string(first.ID), Limit: 6}), 200))
	if p.Candidates[0].ReviewState != "accepted" {
		t.Fatal("accepted decision lost", p)
	}
	request.ExpectedRevision = "1"
	request.Decision = "rejected"
	c.call("POST", "/api/v1/duplicates/review", body(request), 200).Body.Close()
	if err := os.WriteFile(original, []byte("changed source"), 0o600); err != nil {
		t.Fatal(err)
	}
	request.ExpectedRevision = "2"
	request.Decision = "accepted"
	c.call("POST", "/api/v1/duplicates/review", body(request), 409).Body.Close()
}

func makeGradientJPEG(t *testing.T, w, h, q int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{uint8(20 + x*190/w), uint8(30 + y*180/h), uint8(80 + (x+y)*100/(w+h)), 255}
			if x*3 > w && x*3 < w*2 && y*3 > h && y*3 < h*2 {
				c = color.NRGBA{210, 45, 70, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSimilarityBackgroundJobClustersAndLowResRetirement(t *testing.T) {
	h, s, c, _, original, file := productionMediaHost(t)
	tools, err := imaging.New()
	if err != nil {
		t.Fatal(err)
	}
	h.scanner.Render = func(ctx context.Context, file *os.File) ([]byte, string, error) {
		p, err := tools.RenderFile(ctx, file, 320, false)
		if err != nil {
			return nil, "", err
		}
		data, err := json.Marshal(p.Provenance)
		return p.JPEG, string(data), err
	}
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
	dir := filepath.Dir(original)
	highRes := makeGradientJPEG(t, 400, 300, 92)
	lowRes := makeGradientJPEG(t, 160, 120, 72)
	if err := os.WriteFile(filepath.Join(dir, "highres.jpg"), highRes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lowres.jpg"), lowRes, 0o600); err != nil {
		t.Fatal(err)
	}
	job, err := h.scanner.Start(ctx, first.RootID, "phase4-sim-"+uuid.NewString(), false)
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

	// Start background similarity scan and wait for completion.
	started := decodeResponse[SimilarityJobDTO](t, c.call("POST", "/api/v1/duplicates/analyze/job", body(SimilarityJobCommand{Action: "start"}), 200))
	if !started.Running && started.State != "completed" {
		t.Fatalf("unexpected background job start state: %+v", started)
	}
	deadline = time.Now().Add(10 * time.Second)
	var finalJob SimilarityJobDTO
	for {
		finalJob = decodeResponse[SimilarityJobDTO](t, c.call("POST", "/api/v1/duplicates/analyze/job", body(SimilarityJobCommand{Action: "status"}), 200))
		if !finalJob.Running && finalJob.State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background similarity job did not complete: %+v", finalJob)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if finalJob.Clusters < 1 || finalJob.Stored < 2 {
		t.Fatalf("expected >=1 near-duplicate cluster, got %+v", finalJob)
	}

	// Fetch ranked clusters and verify highres.jpg is highest-res keeper and lowres.jpg is lower-res.
	clusters := decodeResponse[SimilarityClustersDTO](t, c.call("POST", "/api/v1/duplicates/clusters", body(SimilarityClustersCommand{Limit: 10}), 200))
	if len(clusters.Clusters) < 1 {
		t.Fatalf("expected ranked clusters, got %+v", clusters)
	}
	var keeper, lower SimilarityClusterMemberDTO
	for _, cl := range clusters.Clusters {
		if cl.Kind != "resized_recompressed" {
			continue
		}
		for _, m := range cl.Members {
			if m.Path == "highres.jpg" && m.IsHighestRes {
				keeper = m
			}
			if m.Path == "lowres.jpg" && !m.IsHighestRes {
				lower = m
			}
		}
	}
	if keeper.FileID == "" || lower.FileID == "" {
		t.Fatalf("expected highres.jpg (highest) + lowres.jpg (lower) in resized_recompressed cluster: %+v", clusters.Clusters)
	}

	// Enable write approval and retire lowres.jpg to root-local recovery via cleanup/similar.
	root, err := s.AuthorizedRoot(ctx, first.RootID)
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/api/v1/operations/approval", body(WriteApprovalCommand{RootID: string(root.ID), ExpectedRevision: strconv.FormatInt(root.Revision, 10), Approved: true}), 200).Body.Close()

	op := decodeResponse[OperationDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/similar", body(SimilarCleanupCommand{
		RequestID:               uuid.NewString(),
		Keeper:                  keeper.FileID,
		Remove:                  lower.FileID,
		KeeperRevision:          keeper.SourceRevision,
		RemoveRevision:          lower.SourceRevision,
		ExpectedRevision:        clusters.Revision,
		Confirmed:               true,
		VersionRemovalConfirmed: true,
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
			t.Fatalf("near-duplicate cleanup stalled: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dir, "lowres.jpg")); !os.IsNotExist(err) {
		t.Fatalf("lowres.jpg not retired to recovery: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "highres.jpg")); err != nil {
		t.Fatalf("highres.jpg keeper missing: %v", err)
	}

	// Undo restores lowres.jpg with identical bytes.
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
			t.Fatalf("near-duplicate undo stalled: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	restored, err := os.ReadFile(filepath.Join(dir, "lowres.jpg"))
	if err != nil || string(restored) != string(lowRes) {
		t.Fatalf("undo did not restore lowres.jpg bytes: %v", err)
	}

	// Undo bumped lowres.jpg's file revision, staling its prior similarity descriptor;
	// re-run analysis so the refreshed descriptor re-enters the cluster rebuild.
	c.call("POST", "/api/v1/duplicates/analyze", body(SimilarityAnalysisCommand{Limit: 8}), 200).Body.Close()

	// Rebuild clusters and exercise filtered cluster queries + staged batch near-duplicate
	// cleanup with non-conflicting metadata consolidation, idempotency, conflict fencing, and undo.
	filtered := decodeResponse[SimilarityClustersDTO](t, c.call("POST", "/api/v1/duplicates/clusters", body(SimilarityClustersCommand{
		Limit:       10,
		Rebuild:     true,
		Kind:        "resized_recompressed",
		ManagedOnly: true,
		MinBytes:    "1",
	}), 200))
	if filtered.Summary.TotalClusters < 1 || filtered.Summary.ResizedClusters < 1 || filtered.Summary.ActionableManagedClusters < 1 || len(filtered.Clusters) < 1 {
		t.Fatalf("expected filtered summary and clusters: %+v", filtered)
	}
	c.call("POST", "/api/v1/duplicates/clusters", body(SimilarityClustersCommand{Limit: 10, Kind: "invalid"}), 400).Body.Close()
	c.call("POST", "/api/v1/duplicates/clusters", body(SimilarityClustersCommand{Limit: 10, MinBytes: "-5"}), 400).Body.Close()

	// Add a tag to lowres.jpg so batch consolidation copies it to highres.jpg before retirement.
	lowerObs, err := s.ObservedFile(ctx, catalog.ID(lower.FileID))
	if err != nil {
		t.Fatal(err)
	}
	keeperObs, err := s.ObservedFile(ctx, catalog.ID(keeper.FileID))
	if err != nil {
		t.Fatal(err)
	}
	lowerPhoto, err := s.Photo(ctx, lowerObs.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	tags := []string{"kept-via-similar-batch"}
	if err := s.EditMetadata(ctx, lowerPhoto.ID, lowerPhoto.Revision, catalog.MetadataEdit{Tags: &tags}); err != nil {
		t.Fatal(err)
	}

	// Refresh clusters after metadata edit so revision and member TagCount reflect the edit.
	filtered = decodeResponse[SimilarityClustersDTO](t, c.call("POST", "/api/v1/duplicates/clusters", body(SimilarityClustersCommand{
		Limit:       10,
		Kind:        "resized_recompressed",
		ManagedOnly: true,
	}), 200))
	var batchKeeper, batchLower SimilarityClusterMemberDTO
	for _, m := range filtered.Clusters[0].Members {
		if m.Path == "highres.jpg" {
			batchKeeper = m
		}
		if m.Path == "lowres.jpg" {
			batchLower = m
		}
	}
	if batchLower.TagCount != 1 {
		t.Fatalf("expected lowres.jpg TagCount=1 in enriched cluster DTO, got %+v", batchLower)
	}

	// Reject unconfirmed or overlapping keeper/remove pairs.
	c.call("POST", "/api/v1/duplicates/cleanup/similar/batch", body(BatchDuplicateCleanupCommand{
		RequestID:        uuid.NewString(),
		ExpectedRevision: filtered.Revision,
		Confirmed:        false,
		Items:            []BatchCleanupPairCommand{{Keeper: batchKeeper.FileID, Remove: batchLower.FileID, KeeperRevision: batchKeeper.SourceRevision, RemoveRevision: batchLower.SourceRevision}},
	}), 400).Body.Close()
	c.call("POST", "/api/v1/duplicates/cleanup/similar/batch", body(BatchDuplicateCleanupCommand{
		RequestID:               uuid.NewString(),
		ExpectedRevision:        filtered.Revision,
		Confirmed:               true,
		VersionRemovalConfirmed: true,
		Items: []BatchCleanupPairCommand{
			{Keeper: batchKeeper.FileID, Remove: batchLower.FileID, KeeperRevision: batchKeeper.SourceRevision, RemoveRevision: batchLower.SourceRevision},
			{Keeper: batchLower.FileID, Remove: batchKeeper.FileID, KeeperRevision: batchLower.SourceRevision, RemoveRevision: batchKeeper.SourceRevision},
		},
	}), 400).Body.Close()

	batchReqID := uuid.NewString()
	batchCmd := BatchDuplicateCleanupCommand{
		RequestID:                 batchReqID,
		ExpectedRevision:          filtered.Revision,
		Confirmed:                 true,
		VersionRemovalConfirmed:   true,
		ConsolidateNonConflicting: true,
		Items: []BatchCleanupPairCommand{{
			Keeper:         batchKeeper.FileID,
			Remove:         batchLower.FileID,
			KeeperRevision: batchKeeper.SourceRevision,
			RemoveRevision: batchLower.SourceRevision,
		}},
	}
	batchOp := decodeResponse[OperationDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/similar/batch", body(batchCmd), 200))
	// Idempotent replay with identical payload returns the same operation.
	replayOp := decodeResponse[OperationDTO](t, c.call("POST", "/api/v1/duplicates/cleanup/similar/batch", body(batchCmd), 200))
	if replayOp.ID != batchOp.ID {
		t.Fatalf("idempotent replay created different operation: %s vs %s", replayOp.ID, batchOp.ID)
	}
	// Reusing RequestID with a different payload must return 409 Conflict.
	mutatedCmd := batchCmd
	mutatedCmd.ConsolidateNonConflicting = false
	c.call("POST", "/api/v1/duplicates/cleanup/similar/batch", body(mutatedCmd), 409).Body.Close()

	deadline = time.Now().Add(5 * time.Second)
	for {
		current, err := s.Operation(ctx, batchOp.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("similar batch cleanup stalled: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dir, "lowres.jpg")); !os.IsNotExist(err) {
		t.Fatalf("lowres.jpg not retired by batch cleanup: %v", err)
	}
	// Verify tag from lowres.jpg was consolidated onto keeper highres.jpg.
	keeperMeta, err := s.PhotoMetadata(ctx, keeperObs.PhotoID)
	if err != nil {
		t.Fatal(err)
	}
	foundTag := false
	for _, f := range keeperMeta.Fields {
		if f.Name == "tags" && f.Selection.Value != nil && strings.Contains(string(f.Selection.Value.Value), "kept-via-similar-batch") {
			foundTag = true
		}
	}
	if !foundTag {
		t.Fatalf("expected non-conflicting tag consolidated onto keeper: %+v", keeperMeta.Fields)
	}

	// Undo batch operation restores lowres.jpg.
	c.call("POST", "/api/v1/operations/undo", body(OperationCommand{ID: batchOp.ID, Confirmed: true}), 200).Body.Close()
	deadline = time.Now().Add(5 * time.Second)
	for {
		current, err := s.Operation(ctx, batchOp.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == "undone" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("similar batch undo stalled: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dir, "lowres.jpg")); err != nil {
		t.Fatalf("lowres.jpg not restored by batch undo: %v", err)
	}
}
