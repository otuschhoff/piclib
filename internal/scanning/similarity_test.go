package scanning

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/draw"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/imaging"
	"github.com/otuschhoff/piclib/internal/similarity"
)

func similarityScene(shift byte) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 288, 192))
	for y := 0; y < 192; y++ {
		for x := 0; x < 288; x++ {
			c := color.NRGBA{uint8(20 + x*190/288), uint8(30 + y*180/192), uint8(80 + (x+y)*100/480), 255}
			if (x-90)*(x-90)+(y-90)*(y-90) < 38*38 {
				c = color.NRGBA{220, 30, 70, 255}
			}
			if x > 180 && x < 240 && y > 30 && y < 145 {
				c = color.NRGBA{35, 175, 65, 255}
			}
			c.R += shift
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func similarityJPEG(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func similarityRenderer(t *testing.T, s *Service) {
	t.Helper()
	tools, err := imaging.New()
	if err != nil {
		t.Fatal(err)
	}
	s.Render = func(ctx context.Context, file *os.File) ([]byte, string, error) {
		result, err := tools.RenderFile(ctx, file, 320, false)
		if err != nil {
			return nil, "", err
		}
		provenance, err := json.Marshal(result.Provenance)
		return result.JPEG, string(provenance), err
	}
}

func orientationSix(data []byte) []byte {
	exif := make([]byte, 32)
	copy(exif, "Exif\x00\x00II")
	binary.LittleEndian.PutUint16(exif[8:], 42)
	binary.LittleEndian.PutUint32(exif[10:], 8)
	binary.LittleEndian.PutUint16(exif[14:], 1)
	binary.LittleEndian.PutUint16(exif[16:], 0x112)
	binary.LittleEndian.PutUint16(exif[18:], 3)
	binary.LittleEndian.PutUint32(exif[20:], 1)
	binary.LittleEndian.PutUint16(exif[24:], 6)
	result := append([]byte{}, data[:2]...)
	result = append(result, 0xff, 0xe1, 0, byte(len(exif)+2))
	result = append(result, exif...)
	return append(result, data[2:]...)
}

func TestSimilarityAnalysisActualRenderTransformsAndPagination(t *testing.T) {
	s, store, _, root, path := setup(t)
	similarityRenderer(t, s)
	img := similarityScene(0)
	small := image.NewNRGBA(image.Rect(0, 0, 144, 96))
	draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
	rotated := image.NewNRGBA(image.Rect(0, 0, 192, 288))
	for y := 0; y < 192; y++ {
		for x := 0; x < 288; x++ {
			rotated.Set(y, 287-x, img.At(x, y))
		}
	}
	different := image.NewNRGBA(img.Bounds())
	for y := 0; y < 192; y++ {
		for x := 0; x < 288; x++ {
			different.SetNRGBA(x, y, color.NRGBA{15, 20, 245, 255})
		}
	}
	fixtures := map[string][]byte{
		"base.jpg":         similarityJPEG(t, img, 95),
		"resized.jpg":      similarityJPEG(t, small, 65),
		"oriented.jpg":     orientationSix(similarityJPEG(t, rotated, 95)),
		"burst.jpg":        similarityJPEG(t, similarityScene(20), 90),
		"quiet-burst.jpg":  similarityJPEG(t, similarityScene(1), 95),
		"recompressed.jpg": similarityJPEG(t, img, 65),
		"different.jpg":    similarityJPEG(t, different, 90),
	}
	for name, data := range fixtures {
		if err := os.WriteFile(filepath.Join(path, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := complete(t, s, root.ID, "similarity-transform-scan")
	if run.Cataloged != int64(len(fixtures)) {
		t.Fatalf("scan: %+v", run)
	}
	ctx := context.Background()
	var cursor catalog.ID
	total := 0
	for i := 0; i < 5; i++ {
		page, err := s.AnalyzeSimilarity(ctx, SimilarityAnalysisRequest{After: cursor, Limit: 2})
		if err != nil || len(page.Failures) != 0 {
			t.Fatalf("analysis: %+v %v", page, err)
		}
		if page.Attempted > 2 || page.Stored != page.Attempted {
			t.Fatalf("unbounded analysis: %+v", page)
		}
		total += page.Stored
		cursor = page.NextCursor
		if !page.HasMore {
			break
		}
	}
	if total != len(fixtures) {
		t.Fatalf("cursor lost eligible images: %d", total)
	}
	base, err := store.ObservedPath(ctx, root.ID, "base.jpg")
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := store.SimilarityCandidates(ctx, base.ID, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, candidate := range candidates.Candidates {
		kinds[candidate.File.RelativePath] = candidate.Match.Kind
	}
	if kinds["resized.jpg"] != "resized_recompressed" {
		t.Fatalf("resized JPEG not matched after actual render: %+v", candidates)
	}
	for _, name := range []string{"oriented.jpg", "recompressed.jpg", "quiet-burst.jpg"} {
		if kinds[name] != "similar" {
			t.Fatalf("same-size %s should remain ambiguous: %+v", name, candidates)
		}
	}
	for _, candidate := range candidates.Candidates {
		if candidate.File.RelativePath == "quiet-burst.jpg" {
			if !candidate.Match.NearIdentical() || candidate.Match.PixelDistance == 0 || !strings.Contains(strings.Join(candidate.Evidence, ","), "same_dimensions_recompression_or_burst") {
				t.Fatalf("near-identical measurable burst lost ambiguity: %+v", candidate)
			}
			t.Logf("quiet burst: hash=%d RGB=%g aspect=%g", candidate.Match.HashDistance, candidate.Match.PixelDistance, candidate.Match.AspectDistance)
		}
	}
	if kinds["burst.jpg"] != "similar" {
		t.Fatalf("burst promoted to copy: %+v", candidates)
	}
	if _, ok := kinds["different.jpg"]; ok {
		t.Fatalf("unrelated pixels suggested: %+v", candidates)
	}
	empty, err := s.AnalyzeSimilarity(ctx, SimilarityAnalysisRequest{Limit: 2})
	if err != nil || empty.Attempted != 0 || empty.HasMore || empty.Failures == nil {
		t.Fatalf("empty pass: %+v %v", empty, err)
	}
	encoded, err := json.Marshal(empty)
	if err != nil || !strings.Contains(string(encoded), `"failures":[]`) {
		t.Fatalf("non-null lowerCamel DTO arrays: %s %v", encoded, err)
	}
	// A rescan changing bytes must produce fresh evidence, not reuse cached pixels.
	if err := os.WriteFile(filepath.Join(path, "base.jpg"), similarityJPEG(t, different, 80), 0600); err != nil {
		t.Fatal(err)
	}
	complete(t, s, root.ID, "similarity-changed-scan")
	need, err := store.SimilaritySources(ctx, "", 10)
	foundBase := false
	for _, file := range need.Files {
		foundBase = foundBase || file.ID == base.ID
	}
	if err != nil || !foundBase {
		t.Fatalf("changed file not queued: %+v %v", need, err)
	}
	if _, err := store.SimilarityCandidates(ctx, base.ID, "", 10); !errors.Is(err, catalog.ErrConflict) {
		t.Fatalf("changed file used stale pixels: %v", err)
	}
	page, err := s.AnalyzeSimilarity(ctx, SimilarityAnalysisRequest{Limit: 10})
	if err != nil || page.Stored != len(need.Files) || len(page.Failures) != 0 {
		t.Fatalf("refresh: %+v %v", page, err)
	}
}

func TestSimilarityAnalysisReportsDecoderFailureAndContinues(t *testing.T) {
	s, store, _, root, path := setup(t)
	similarityRenderer(t, s)
	valid := similarityJPEG(t, similarityScene(0), 90)
	// SOF/config remains readable; actual raster decoding must fail.
	broken := valid[:len(valid)/2]
	if _, err := jpeg.DecodeConfig(bytes.NewReader(broken)); err != nil {
		t.Fatalf("fixture config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "a-broken.jpg"), broken, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "z-valid.jpg"), valid, 0600); err != nil {
		t.Fatal(err)
	}
	complete(t, s, root.ID, "similarity-decoder-failure")
	page, err := s.AnalyzeSimilarity(context.Background(), SimilarityAnalysisRequest{Limit: 1})
	if err != nil || page.Attempted != 1 || !page.HasMore || page.NextCursor == "" {
		t.Fatalf("first bounded page: %+v %v", page, err)
	}
	next, err := s.AnalyzeSimilarity(context.Background(), SimilarityAnalysisRequest{After: page.NextCursor, Limit: 1})
	if err != nil || next.Attempted != 1 || next.HasMore || len(next.Failures)+len(page.Failures) != 1 || page.Stored+next.Stored != 1 {
		t.Fatalf("progress after failure: %+v %v", next, err)
	}
	failures := append(page.Failures, next.Failures...)
	brokenFile, err := store.ObservedPath(context.Background(), root.ID, "a-broken.jpg")
	if err != nil || failures[0].FileID != brokenFile.ID || failures[0].Error == "" {
		t.Fatalf("explicit per-file decoder failure: %+v %v", failures, err)
	}
	retry, err := store.SimilaritySources(context.Background(), "", 10)
	if err != nil || len(retry.Files) != 1 {
		t.Fatalf("failed file not retryable: %+v %v", retry, err)
	}
}

func TestSimilarityAnalysisCancellationPreservesCursor(t *testing.T) {
	s, _, _, root, path := setup(t)
	if err := os.WriteFile(filepath.Join(path, "one.jpg"), similarityJPEG(t, similarityScene(0), 90), 0600); err != nil {
		t.Fatal(err)
	}
	complete(t, s, root.ID, "similarity-cancel-scan")
	s.Render = func(ctx context.Context, _ *os.File) ([]byte, string, error) { <-ctx.Done(); return nil, "", ctx.Err() }
	page, err := s.AnalyzeSimilarity(context.Background(), SimilarityAnalysisRequest{Limit: 2, Timeout: 15 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) || page.NextCursor != "" || !page.HasMore || page.Attempted != 0 {
		t.Fatalf("cancel lost cursor: %+v %v", page, err)
	}
	similarityRenderer(t, s)
	page, err = s.AnalyzeSimilarity(context.Background(), SimilarityAnalysisRequest{After: page.NextCursor, Limit: 2})
	if err != nil || page.Stored != 1 || page.HasMore {
		t.Fatalf("resume: %+v %v", page, err)
	}
	for _, limit := range []int{0, SimilarityAnalysisMaxPage + 1} {
		if _, err := s.AnalyzeSimilarity(context.Background(), SimilarityAnalysisRequest{Limit: limit}); !errors.Is(err, catalog.ErrInvariant) {
			t.Fatalf("invalid limit %d: %v", limit, err)
		}
	}
	for _, timeout := range []time.Duration{-1, 2 * time.Minute} {
		if _, err := s.AnalyzeSimilarity(context.Background(), SimilarityAnalysisRequest{Limit: 1, Timeout: timeout}); !errors.Is(err, catalog.ErrInvariant) {
			t.Fatalf("invalid timeout %s: %v", timeout, err)
		}
	}
}

func TestSimilarityProvenanceRejectsUnknownOrientation(t *testing.T) {
	if catalog.SimilarityRecipe != similarity.Recipe+":"+ThumbnailRecipe {
		t.Fatal("catalog similarity recipe no longer tracks the actual thumbnail pipeline")
	}
	for _, p := range []string{`{}`, `{"recipe":"raw-preview","format":"RAW","orientation":1,"orientationKnown":false}`, "not JSON"} {
		if err := similarityProvenance(p); err == nil {
			t.Fatalf("unknown orientation accepted: %s", p)
		}
	}

	for _, p := range []string{
		`{"recipe":"jpeg","format":"JPEG","orientation":1,"orientationBasis":"assumed identity (no EXIF orientation)"}`,
		`{"recipe":"jpeg","format":"JPEG","orientation":1,"orientationBasis":"assumed (invalid EXIF orientation)"}`,
		`{"recipe":"raw","format":"RAW","orientation":6,"orientationKnown":true}`,
		`{"recipe":"raw-preview","format":"RAW","orientation":1,"orientationKnown":false,"inputWidth":3200,"inputHeight":2400,"differentAspect":false,"raw":{"sensorOrientation":1,"activeWidth":4608,"activeHeight":3456}}`,
	} {
		if err := similarityProvenance(p); err != nil {
			t.Fatal(fmt.Errorf("valid provenance rejected: %w", err))
		}
	}
	// Rotated sensor orientation without verified preview orientation must remain rejected.
	if err := similarityProvenance(`{"recipe":"raw-preview","format":"RAW","orientation":1,"orientationKnown":false,"inputWidth":3200,"inputHeight":2400,"differentAspect":false,"raw":{"sensorOrientation":6,"activeWidth":4608,"activeHeight":3456}}`); err == nil {
		t.Fatal("rotated RAW sensor orientation accepted without verified preview orientation")
	}
}

func TestSimilarityAnalysisRejectsOfflineCacheAndChangedSource(t *testing.T) {
	s, store, _, root, path := setup(t)
	similarityRenderer(t, s)
	target := filepath.Join(path, "one.jpg")
	if err := os.WriteFile(target, similarityJPEG(t, similarityScene(0), 90), 0600); err != nil {
		t.Fatal(err)
	}
	complete(t, s, root.ID, "similarity-offline-cache")
	ctx := context.Background()
	file, err := store.ObservedPath(ctx, root.ID, "one.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Thumbnail(ctx, file.ID, SourceRevision(file)); err != nil {
		t.Fatal(err)
	}
	offline := path + ".offline"
	if err := os.Rename(path, offline); err != nil {
		t.Fatal(err)
	}
	page, err := s.AnalyzeSimilarity(ctx, SimilarityAnalysisRequest{Limit: 2})
	restore := os.Rename(offline, path)
	if restore != nil {
		t.Fatal(restore)
	}
	if err != nil || page.Stored != 0 || len(page.Failures) != 1 || !strings.Contains(page.Failures[0].Error, "offline") {
		t.Fatalf("cached offline pixels accepted: %+v %v", page, err)
	}
	if err := os.WriteFile(target, similarityJPEG(t, similarityScene(20), 70), 0600); err != nil {
		t.Fatal(err)
	}
	page, err = s.AnalyzeSimilarity(ctx, SimilarityAnalysisRequest{Limit: 2})
	if err != nil || page.Stored != 0 || len(page.Failures) != 1 || page.Failures[0].Error != "source_changed" {
		t.Fatalf("changed source accepted: %+v %v", page, err)
	}
	sources, err := store.SimilaritySources(ctx, "", 2)
	if err != nil || len(sources.Files) != 1 {
		t.Fatalf("failed source incorrectly has a descriptor: %+v %v", sources, err)
	}
}
