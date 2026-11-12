package runtimehost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"piclib/internal/catalog"
	"piclib/internal/imaging"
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
	if err := os.WriteFile(filepath.Join(filepath.Dir(original), "similar.jpg"), data, 0600); err != nil {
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
	if err := os.WriteFile(original, []byte("changed source"), 0600); err != nil {
		t.Fatal(err)
	}
	request.ExpectedRevision = "2"
	request.Decision = "accepted"
	c.call("POST", "/api/v1/duplicates/review", body(request), 409).Body.Close()
}
