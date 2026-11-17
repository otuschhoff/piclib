package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"piclib/internal/similarity"
)

// Changing either the descriptor or render recipe invalidates prior evidence.
const SimilarityRecipe = similarity.Recipe + ":" + ThumbnailRecipe
const SimilarityMaxPage = 128

type SimilaritySourcePage struct {
	Files      []SimilaritySource `json:"files"`
	NextCursor ID                 `json:"nextCursor,omitempty"`
	HasMore    bool               `json:"hasMore"`
}

type SimilaritySource struct {
	ID             ID           `json:"id"`
	PhotoID        ID           `json:"photoId"`
	RelativePath   string       `json:"relativePath"`
	SourceRevision string       `json:"sourceRevision"`
	ObservedFile   ObservedFile `json:"-"`
}

type SimilarityDescriptor struct {
	FileID         ID     `json:"fileId"`
	SourceRevision string `json:"sourceRevision"`
	Recipe         string `json:"recipe"`
	Data           []byte `json:"-"`
	Provenance     string `json:"provenance"`
}

type SimilarityReview struct {
	FileA     ID     `json:"fileA"`
	FileB     ID     `json:"fileB"`
	RevisionA string `json:"revisionA"`
	RevisionB string `json:"revisionB"`
	Decision  string `json:"decision"`
	// State is unreviewed, accepted, rejected, or stale. Decision retains history.
	State     string `json:"state"`
	Revision  int64  `json:"revision"`
	UpdatedNS int64  `json:"updatedNs"`
}

type SimilarityReviewRequest struct {
	FileA            ID     `json:"fileA"`
	FileB            ID     `json:"fileB"`
	RevisionA        string `json:"revisionA"`
	RevisionB        string `json:"revisionB"`
	Decision         string `json:"decision"`
	ExpectedRevision int64  `json:"expectedRevision"`
}

// SimilarityFile deliberately excludes source inode/signature internals from
// the browser-facing candidate evidence.
type SimilarityFile struct {
	ID               ID     `json:"id"`
	PhotoID          ID     `json:"photoId"`
	VersionID        ID     `json:"versionId"`
	RepresentationID ID     `json:"representationId"`
	RootID           ID     `json:"rootId"`
	RelativePath     string `json:"relativePath"`
	Format           string `json:"format"`
	Role             string `json:"role"`
	Width            int    `json:"width"`
	Height           int    `json:"height"`
	Revision         int64  `json:"revision"`
	SizeBytes        int64  `json:"sizeBytes"`
	SHA256           string `json:"sha256"`
}

type SimilarityCandidate struct {
	File              SimilarityFile   `json:"file"`
	SourceRevision    string           `json:"sourceRevision"`
	CandidateRevision string           `json:"candidateRevision"`
	Match             similarity.Match `json:"match"`
	Evidence          []string         `json:"evidence"`
	Review            SimilarityReview `json:"review"`
}

// The cursor advances over the bounded ID-ordered retrieval pool, not score order.
// Empty pages may still have HasMore when retrieved files are stale or different.
type SimilarityCandidatePage struct {
	Candidates []SimilarityCandidate `json:"candidates"`
	NextCursor ID                    `json:"nextCursor,omitempty"`
	HasMore    bool                  `json:"hasMore"`
	Examined   int                   `json:"examined"`
	Reranked   int                   `json:"reranked"`
	Recipe     string                `json:"recipe"`
}

func SimilaritySourceRevision(f ObservedFile) string {
	data, _ := json.Marshal(struct {
		ID                     ID
		Revision               int64
		Signature              any
		Hash, Pipeline, Recipe string
	}{f.ID, f.Revision, f.Signature, f.SHA256, f.Pipeline, SimilarityRecipe})
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

const similarityLive = `f.status='present' AND p.deleted=0 AND a.active=1`

func similarityVisibility(ctx context.Context) string {
	if privateAccess(ctx) {
		return ""
	}
	return " AND p.private=0"
}

const similarityFresh = `d.recipe=? AND d.file_revision=f.revision AND d.source_hash=o.sha256 AND d.source_signature=o.signature AND d.source_pipeline=o.pipeline`
const similarityJoins = observedJoin + ` JOIN photos p ON p.id=v.photo_id JOIN authorized_roots a ON a.root_id=f.root_id`

func similarityPageArgs(after ID, limit int) (int64, error) {
	if limit < 1 || limit > SimilarityMaxPage {
		return 0, ErrInvariant
	}
	if after == "" {
		return 0, nil
	}
	n, err := after.Int64()
	if err != nil {
		return 0, ErrInvariant
	}
	return n, nil
}

// SimilaritySources returns eligible observed files without a current descriptor.
// Restart at an empty cursor to retry failures or detect changes to earlier IDs.
func (s *Store) SimilaritySources(ctx context.Context, after ID, limit int) (page SimilaritySourcePage, err error) {
	page.Files = make([]SimilaritySource, 0)
	page.NextCursor = after
	cursor, err := similarityPageArgs(after, limit)
	if err != nil {
		return page, err
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+observedColumns+similarityJoins+` WHERE f.id>? AND `+similarityLive+similarityVisibility(ctx)+` AND NOT EXISTS(SELECT 1 FROM similarity_descriptors d WHERE d.file_id=f.id AND `+similarityFresh+`) ORDER BY f.id LIMIT ?`, cursor, SimilarityRecipe, limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			f, err := scanObserved(rows)
			if err != nil {
				return err
			}
			if len(page.Files) == limit {
				page.HasMore = true
				break
			}
			page.Files = append(page.Files, SimilaritySource{ID: f.ID, PhotoID: f.PhotoID, RelativePath: f.RelativePath, SourceRevision: SimilaritySourceRevision(f), ObservedFile: f})
			page.NextCursor = f.ID
		}
		return rows.Err()
	})
	return
}

func (s *Store) PutSimilarityDescriptor(ctx context.Context, d SimilarityDescriptor) error {
	if d.Recipe != SimilarityRecipe || !canonicalHash(d.SourceRevision) || !json.Valid([]byte(d.Provenance)) || len(d.Provenance) > 64<<10 {
		return ErrInvariant
	}
	pixels, err := similarity.Decode(d.Data)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvariant, err)
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFileAccess(ctx, tx, d.FileID); err != nil {
			return err
		}
		f, err := scanObserved(tx.QueryRowContext(ctx, "SELECT "+observedColumns+similarityJoins+` WHERE f.id=? AND `+similarityLive, d.FileID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if SimilaritySourceRevision(f) != d.SourceRevision {
			return ErrConflict
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO similarity_descriptors(file_id,recipe,source_revision,file_revision,source_hash,source_signature,source_pipeline,descriptor,provenance,updated_ns)
SELECT f.id,?,?,f.revision,o.sha256,o.signature,o.pipeline,?,?,? FROM file_instances f JOIN file_observations o ON o.file_id=f.id WHERE f.id=?
ON CONFLICT(file_id) DO UPDATE SET recipe=excluded.recipe,source_revision=excluded.source_revision,file_revision=excluded.file_revision,source_hash=excluded.source_hash,source_signature=excluded.source_signature,source_pipeline=excluded.source_pipeline,descriptor=excluded.descriptor,provenance=excluded.provenance,updated_ns=excluded.updated_ns`,
			d.Recipe, d.SourceRevision, d.Data, string(d.Provenance), time.Now().UnixNano(), d.FileID)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM similarity_bands WHERE file_id=?`, d.FileID); err != nil {
			return err
		}
		for band, value := range pixels.Bands() {
			if _, err = tx.ExecContext(ctx, `INSERT INTO similarity_bands(recipe,band,value,file_id) VALUES(?,?,?,?)`, d.Recipe, band, int(value), d.FileID); err != nil {
				return err
			}
		}
		return nil
	})
}

type similarityRecord struct {
	file         ObservedFile
	pixels       similarity.Descriptor
	revision     string
	format, role string
	version      ID
}

func scanSimilarityRecord(row scanner) (r similarityRecord, err error) {
	var sig, data string
	var descriptor []byte
	f := &r.file
	err = row.Scan(&f.ID, &f.RepresentationID, &f.RootID, &f.RelativePath, &f.Status, &f.SizeBytes, &f.ModifiedNS, &f.Revision, &f.PhotoID, &sig, &f.SHA256, &f.Pipeline, &data, &f.Orientation, &r.revision, &descriptor, &r.format, &r.role, &r.version)
	if err == nil {
		err = json.Unmarshal([]byte(sig), &f.Signature)
	}
	if err == nil {
		err = json.Unmarshal([]byte(data), &f.Extraction)
	}
	if err == nil {
		r.pixels, err = similarity.Decode(descriptor)
	}
	return
}

const similarityRecordColumns = observedColumns + `,d.source_revision,d.descriptor,r.format,r.role,v.id`
const similarityRecordJoin = similarityJoins + ` JOIN similarity_descriptors d ON d.file_id=f.id`

func similarityCurrent(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id ID) (similarityRecord, error) {
	if err := requireFileAccess(ctx, q, id); err != nil {
		return similarityRecord{}, err
	}
	r, err := scanSimilarityRecord(q.QueryRowContext(ctx, "SELECT "+similarityRecordColumns+similarityRecordJoin+` WHERE f.id=? AND `+similarityLive+` AND `+similarityFresh, id, SimilarityRecipe))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrConflict
	}
	return r, err
}

// Each band performs an ordered index seek with its own LIMIT. Even a saturated
// hash bucket cannot trigger an unbounded sort/rerank or whole-library all pairs.
func similarityBandQuery(bands [8]byte, after int64, limit int) (string, []any) {
	return scopedSimilarityBandQuery(context.Background(), bands, after, limit)
}

func scopedSimilarityBandQuery(ctx context.Context, bands [8]byte, after int64, limit int) (string, []any) {
	parts := make([]string, 0, len(bands))
	args := make([]any, 0, len(bands)*5+1)
	for band, value := range bands {
		visibility := ""
		if !privateAccess(ctx) {
			visibility = ` AND file_id IN (SELECT f.id FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE p.private=0)`
		}
		parts = append(parts, `SELECT file_id FROM (SELECT file_id FROM similarity_bands WHERE recipe=? AND band=? AND value=? AND file_id>?`+visibility+` ORDER BY file_id LIMIT ?)`)
		args = append(args, SimilarityRecipe, band, int(value), after, limit)
	}
	args = append(args, limit)
	return `SELECT DISTINCT file_id FROM (` + strings.Join(parts, " UNION ALL ") + `) ORDER BY file_id LIMIT ?`, args
}

func (s *Store) SimilarityCandidates(ctx context.Context, file ID, after ID, limit int) (page SimilarityCandidatePage, err error) {
	page = SimilarityCandidatePage{Candidates: make([]SimilarityCandidate, 0), NextCursor: after, Recipe: SimilarityRecipe}
	cursor, err := similarityPageArgs(after, limit)
	if err != nil {
		return page, err
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		anchor, err := similarityCurrent(ctx, db, file)
		if err != nil {
			return err
		}
		query, args := scopedSimilarityBandQuery(ctx, anchor.pixels.Bands(), cursor, limit+1)
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		ids := make([]ID, 0, limit)
		for rows.Next() {
			var id ID
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			if len(ids) == limit {
				page.HasMore = true
				break
			}
			ids = append(ids, id)
			page.NextCursor = id
		}
		err = errors.Join(rows.Err(), rows.Close())
		if err != nil {
			return err
		}
		page.Examined = len(ids)
		if len(ids) == 0 {
			return nil
		}
		marks := make([]string, len(ids))
		args = make([]any, 0, len(ids)+1)
		for i, id := range ids {
			marks[i] = "?"
			args = append(args, id)
		}
		args = append(args, SimilarityRecipe)
		rows, err = db.QueryContext(ctx, "SELECT "+similarityRecordColumns+similarityRecordJoin+` WHERE f.id IN (`+strings.Join(marks, ",")+`) AND `+similarityLive+similarityVisibility(ctx)+` AND `+similarityFresh+` ORDER BY f.id`, args...)
		if err != nil {
			return err
		}
		records := make([]similarityRecord, 0, len(ids))
		for rows.Next() {
			record, err := scanSimilarityRecord(rows)
			if err != nil {
				rows.Close()
				return err
			}
			records = append(records, record)
		}
		if err = errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, record := range records {
			if err := ctx.Err(); err != nil {
				return err
			}
			if record.file.ID == file {
				continue
			}
			page.Reranked++
			match, evidence := classifySimilarity(anchor, record)
			if match.Kind == "different" {
				continue
			}
			review, err := similarityReview(ctx, db, file, record.file.ID, anchor.revision, record.revision)
			if err != nil {
				return err
			}
			file := SimilarityFile{ID: record.file.ID, PhotoID: record.file.PhotoID, VersionID: record.version,
				RepresentationID: record.file.RepresentationID, RootID: record.file.RootID,
				RelativePath: record.file.RelativePath, Format: record.format, Role: record.role,
				Width: record.file.Extraction.Width, Height: record.file.Extraction.Height,
				Revision: record.file.Revision, SizeBytes: record.file.SizeBytes, SHA256: record.file.SHA256}
			page.Candidates = append(page.Candidates, SimilarityCandidate{File: file, SourceRevision: anchor.revision, CandidateRevision: record.revision, Match: match, Evidence: evidence, Review: review})
		}
		sort.SliceStable(page.Candidates, func(i, j int) bool {
			return page.Candidates[i].Match.PixelDistance < page.Candidates[j].Match.PixelDistance
		})
		return nil
	})
	return
}

func classifySimilarity(a, b similarityRecord) (similarity.Match, []string) {
	m := similarity.Compare(a.pixels, b.pixels)
	evidence := []string{"pixel_similarity_not_identity"}
	if m.Kind == "different" {
		return m, evidence
	}
	sameHash := a.file.SHA256 != "" && a.file.SHA256 == b.file.SHA256
	rawJPEG := (a.format == "orf" && b.format == "jpeg") || (a.format == "jpeg" && b.format == "orf")
	ax, ay := max(a.file.Extraction.Width, a.file.Extraction.Height), min(a.file.Extraction.Width, a.file.Extraction.Height)
	bx, by := max(b.file.Extraction.Width, b.file.Extraction.Height), min(b.file.Extraction.Width, b.file.Extraction.Height)
	dimensionsKnown := ay > 0 && by > 0
	dimensionsDiffer := dimensionsKnown && (ax != bx || ay != by)
	captureDiffers := similarityCaptureTimesDiffer(a.file.Extraction, b.file.Extraction)
	if sameHash {
		evidence = append(evidence, "matching_sha256")
	}
	if m.NearIdentical() {
		evidence = append(evidence, "near_identical_pixels")
		// Pixel similarity cannot distinguish a recompression from a quiet burst.
		// A derivative suggestion additionally needs a real source-size change.
		m.Kind = "similar"
		if dimensionsDiffer && !captureDiffers && !rawJPEG && !sameHash {
			m.Kind = "resized_recompressed"
		}
		if dimensionsKnown && !dimensionsDiffer && !sameHash && !rawJPEG {
			evidence = append(evidence, "same_dimensions_recompression_or_burst")
		}
	}
	if captureDiffers {
		evidence = append(evidence, "different_embedded_capture_times")
		m.Kind = "similar"
	}
	if a.version == b.version {
		evidence = append(evidence, "same_version")
	} else if a.file.PhotoID == b.file.PhotoID {
		evidence = append(evidence, "same_photo_different_versions")
	}
	if rawJPEG {
		evidence = append(evidence, "raw_jpeg")
		m.Kind = "similar"
	}
	if a.role != b.role {
		evidence = append(evidence, "different_representation_roles")
	}
	if dimensionsDiffer {
		evidence = append(evidence, "different_source_dimensions")
	} else if dimensionsKnown {
		evidence = append(evidence, "same_source_dimensions")
	} else {
		evidence = append(evidence, "source_dimensions_unavailable")
	}
	return m, evidence
}

// Compare precision intervals, not timestamp strings: .123 and .1230 agree,
// while .123 and .124 are distinct captures. Never invent a missing UTC offset.
func similarityCaptureTimesDiffer(a, b Extraction) bool {
	type interval struct {
		start, end  time.Time
		offsetKnown bool
	}
	capture := func(x Extraction) (interval, bool) {
		var metadata struct {
			Tags map[string]json.RawMessage `json:"tags"`
		}
		if json.Unmarshal(x.Metadata, &metadata) != nil {
			return interval{}, false
		}
		input, ok := exifCaptureDate(metadata.Tags)
		if !ok {
			return interval{}, false
		}
		start, err := time.Parse("2006-01-02T15:04:05.999999999", input.Local)
		if err != nil {
			return interval{}, false
		}
		precision := time.Second
		if dot := strings.IndexByte(input.Local, '.'); dot >= 0 {
			for range len(input.Local) - dot - 1 {
				precision /= 10
			}
		}
		if input.OffsetMinutes != nil {
			start = start.Add(-time.Duration(*input.OffsetMinutes) * time.Minute)
		}
		return interval{start: start, end: start.Add(precision), offsetKnown: input.OffsetMinutes != nil}, true
	}
	ai, aok := capture(a)
	bi, bok := capture(b)
	if !aok || !bok || ai.offsetKnown != bi.offsetKnown {
		return false
	}
	return !ai.start.Before(bi.end) || !bi.start.Before(ai.end)
}

func similarityPair(a, b ID, ra, rb string) (ID, ID, string, string, error) {
	ai, err := a.Int64()
	if err != nil {
		return "", "", "", "", ErrInvariant
	}
	bi, err := b.Int64()
	if err != nil || ai == bi {
		return "", "", "", "", ErrInvariant
	}
	if ai > bi {
		return b, a, rb, ra, nil
	}
	return a, b, ra, rb, nil
}

func similarityReview(ctx context.Context, db *sql.DB, a, b ID, ra, rb string) (r SimilarityReview, err error) {
	a, b, ra, rb, err = similarityPair(a, b, ra, rb)
	if err != nil {
		return r, err
	}
	r = SimilarityReview{FileA: a, FileB: b, State: "unreviewed"}
	err = db.QueryRowContext(ctx, `SELECT revision_a,revision_b,decision,revision,updated_ns FROM similarity_reviews WHERE file_a=? AND file_b=? AND recipe=?`, a, b, SimilarityRecipe).Scan(&r.RevisionA, &r.RevisionB, &r.Decision, &r.Revision, &r.UpdatedNS)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	r.State = r.Decision
	if ra == "" || rb == "" || r.RevisionA != ra || r.RevisionB != rb {
		r.State = "stale"
	}
	return r, nil
}

// SimilarityReview reports stale decisions even before a changed file is analyzed.
func (s *Store) SimilarityReview(ctx context.Context, a, b ID) (review SimilarityReview, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		ar, ae := similarityCurrent(ctx, db, a)
		br, be := similarityCurrent(ctx, db, b)
		if ae != nil && !errors.Is(ae, ErrConflict) {
			return ae
		}
		if be != nil && !errors.Is(be, ErrConflict) {
			return be
		}
		var err error
		review, err = similarityReview(ctx, db, a, b, ar.revision, br.revision)
		return err
	})
	return
}

func (s *Store) SetSimilarityReview(ctx context.Context, request SimilarityReviewRequest) (review SimilarityReview, err error) {
	if (request.Decision != "accepted" && request.Decision != "rejected") || request.ExpectedRevision < 0 || !canonicalHash(request.RevisionA) || !canonicalHash(request.RevisionB) {
		return review, ErrInvariant
	}
	a, b, ra, rb, err := similarityPair(request.FileA, request.FileB, request.RevisionA, request.RevisionB)
	if err != nil {
		return review, err
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		ar, err := similarityCurrent(ctx, tx, a)
		if err != nil {
			return err
		}
		br, err := similarityCurrent(ctx, tx, b)
		if err != nil {
			return err
		}
		if ar.revision != ra || br.revision != rb {
			return ErrConflict
		}
		// Reviews can only acknowledge actual current suggestions.
		if similarity.Compare(ar.pixels, br.pixels).Kind == "different" {
			return ErrInvariant
		}
		now := time.Now().UnixNano()
		var revision int64
		err = tx.QueryRowContext(ctx, `SELECT revision FROM similarity_reviews WHERE file_a=? AND file_b=? AND recipe=?`, a, b, SimilarityRecipe).Scan(&revision)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if revision != request.ExpectedRevision {
			return ErrConflict
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO similarity_reviews(file_a,file_b,recipe,revision_a,revision_b,decision,updated_ns) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(file_a,file_b,recipe) DO UPDATE SET revision_a=excluded.revision_a,revision_b=excluded.revision_b,decision=excluded.decision,revision=similarity_reviews.revision+1,updated_ns=excluded.updated_ns`, a, b, SimilarityRecipe, ra, rb, request.Decision, now)
		review = SimilarityReview{FileA: a, FileB: b, RevisionA: ra, RevisionB: rb, Decision: request.Decision, State: request.Decision, Revision: revision + 1, UpdatedNS: now}
		return err
	})
	return
}
