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

	"github.com/otuschhoff/piclib/internal/similarity"
)

// Changing either the descriptor or render recipe invalidates prior evidence.
const (
	SimilarityRecipe  = similarity.Recipe + ":" + ThumbnailRecipe
	SimilarityMaxPage = 128
)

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

const (
	similarityFresh = `d.recipe=? AND d.file_revision=f.revision AND d.source_hash=o.sha256 AND d.source_signature=o.signature AND d.source_pipeline=o.pipeline`
	similarityJoins = observedJoin + ` JOIN photos p ON p.id=v.photo_id JOIN authorized_roots a ON a.root_id=f.root_id`
)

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

func putSimilarityDescriptorTx(ctx context.Context, tx *sql.Tx, d SimilarityDescriptor, pixels similarity.Descriptor, now int64) error {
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
		d.Recipe, d.SourceRevision, d.Data, string(d.Provenance), now, d.FileID)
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
	if _, err = tx.ExecContext(ctx, `DELETE FROM similarity_bands_near WHERE file_id=?`, d.FileID); err != nil {
		return err
	}
	for band, value := range pixels.BandsNear() {
		if _, err = tx.ExecContext(ctx, `INSERT INTO similarity_bands_near(recipe,band,value,file_id) VALUES(?,?,?,?)`, d.Recipe, band, int(value), d.FileID); err != nil {
			return err
		}
	}
	return nil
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
		return putSimilarityDescriptorTx(ctx, tx, d, pixels, time.Now().UnixNano())
	})
}

// PutSimilarityDescriptors persists a batch of verified similarity descriptors
// in one write transaction, recording per-item conflicts/validation errors
// without discarding valid siblings in the same batch.
func (s *Store) PutSimilarityDescriptors(ctx context.Context, items []SimilarityDescriptor) ([]error, error) {
	errs := make([]error, len(items))
	if len(items) == 0 {
		return errs, nil
	}
	decoded := make([]similarity.Descriptor, len(items))
	valid := make([]bool, len(items))
	anyValid := false
	for i, d := range items {
		if d.Recipe != SimilarityRecipe || !canonicalHash(d.SourceRevision) || !json.Valid([]byte(d.Provenance)) || len(d.Provenance) > 64<<10 {
			errs[i] = ErrInvariant
			continue
		}
		pixels, err := similarity.Decode(d.Data)
		if err != nil {
			errs[i] = fmt.Errorf("%w: %v", ErrInvariant, err)
			continue
		}
		decoded[i] = pixels
		valid[i] = true
		anyValid = true
	}
	if !anyValid {
		return errs, nil
	}
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UnixNano()
		for i, d := range items {
			if !valid[i] {
				continue
			}
			if perr := putSimilarityDescriptorTx(ctx, tx, d, decoded[i], now); perr != nil {
				if errors.Is(perr, ErrConflict) || errors.Is(perr, ErrNotFound) || errors.Is(perr, ErrInvariant) {
					errs[i] = perr
					continue
				}
				return perr
			}
		}
		return nil
	})
	return errs, err
}

// SimilarityPendingCount returns the number of live, authorized files that do
// not yet have a fresh similarity descriptor for the active recipe.
func (s *Store) SimilarityPendingCount(ctx context.Context) (int, error) {
	var pending int
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT count(*)"+similarityJoins+` WHERE `+similarityLive+similarityVisibility(ctx)+` AND NOT EXISTS(SELECT 1 FROM similarity_descriptors d WHERE d.file_id=f.id AND `+similarityFresh+`)`, SimilarityRecipe).Scan(&pending)
	})
	return pending, err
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

const (
	similarityRecordColumns = observedColumns + `,d.source_revision,d.descriptor,r.format,r.role,v.id`
	similarityRecordJoin    = similarityJoins + ` JOIN similarity_descriptors d ON d.file_id=f.id`
)

func similarityCurrent(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id ID,
) (similarityRecord, error) {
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
			file := SimilarityFile{
				ID: record.file.ID, PhotoID: record.file.PhotoID, VersionID: record.version,
				RepresentationID: record.file.RepresentationID, RootID: record.file.RootID,
				RelativePath: record.file.RelativePath, Format: record.format, Role: record.role,
				Width: record.file.Extraction.Width, Height: record.file.Extraction.Height,
				Revision: record.file.Revision, SizeBytes: record.file.SizeBytes, SHA256: record.file.SHA256,
			}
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

const (
	nearBandKeyShift          = 16
	minClusterMembers         = 2
	maxSimilarityClusterLimit = 50
	clusterKindResized        = "resized_recompressed"
	clusterKindNearIdentical  = "near_identical"
)

type SimilarityClusterMember struct {
	File           ObservedFile
	Version        ID
	Number         int
	Format         string
	Role           string
	PixelArea      int64
	IsHighestRes   bool
	RootKind       string
	Revision       string
	CaptureDate    string
	Description    string
	TagCount       int
	AlbumCount     int
	CommentCount   int
	HasLocation    bool
	HasDescription bool
	HashDistance   int
	PixelDistance  float64
	AspectDistance float64
	MatchPercent   int
}

type SimilarityCluster struct {
	ClusterID        int64
	Kind             string
	MemberCount      int
	MaxPixels        int64
	ReclaimableBytes int64
	Members          []SimilarityClusterMember
}

type SimilarityClusterQuery struct {
	Offset              int
	Limit               int
	Kind                string
	ManagedOnly         bool
	MinReclaimableBytes int64
	PathPrefix          string
}

type SimilarityClusterSummary struct {
	TotalClusters             int
	ResizedClusters           int
	NearIdenticalClusters     int
	TotalReclaimableBytes     int64
	ActionableManagedClusters int
	ActionableManagedBytes    int64
}

type similarityPairKey struct{ a, b ID }

type disjointSet struct{ parent []int }

func newDisjointSet(n int) *disjointSet {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return &disjointSet{parent: p}
}

func (d *disjointSet) find(x int) int {
	for d.parent[x] != x {
		d.parent[x] = d.parent[d.parent[x]]
		x = d.parent[x]
	}
	return x
}

func (d *disjointSet) union(a, b int) {
	ra, rb := d.find(a), d.find(b)
	if ra == rb {
		return
	}
	if ra < rb {
		d.parent[rb] = ra
	} else {
		d.parent[ra] = rb
	}
}

func loadFreshSimilarityRecords(ctx context.Context, tx *sql.Tx) ([]similarityRecord, map[ID]int, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+similarityRecordColumns+similarityRecordJoin+
		" WHERE "+similarityLive+" AND "+similarityFresh+" ORDER BY f.id", SimilarityRecipe)
	if err != nil {
		return nil, nil, err
	}
	var records []similarityRecord
	index := map[ID]int{}
	for rows.Next() {
		rec, e := scanSimilarityRecord(rows)
		if e != nil {
			return nil, nil, errors.Join(e, rows.Close())
		}
		index[rec.file.ID] = len(records)
		records = append(records, rec)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, nil, err
	}
	return records, index, nil
}

func loadRejectedSimilarityPairs(ctx context.Context, tx *sql.Tx, records []similarityRecord, index map[ID]int) (map[similarityPairKey]bool, error) {
	rejected := map[similarityPairKey]bool{}
	rows, err := tx.QueryContext(ctx, "SELECT file_a,file_b,revision_a,revision_b FROM similarity_reviews WHERE recipe=? AND decision='rejected'", SimilarityRecipe)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a, b ID
		var ra, rb string
		if err := rows.Scan(&a, &b, &ra, &rb); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		ai, aok := index[a]
		bi, bok := index[b]
		if aok && bok && records[ai].revision == ra && records[bi].revision == rb {
			rejected[similarityPairKey{a, b}] = true
		}
	}
	return rejected, errors.Join(rows.Err(), rows.Close())
}

func isClusterableNearMatch(a, b similarityRecord, match similarity.Match) bool {
	if match.Kind == clusterKindResized {
		return true
	}
	if match.Kind == "different" || !match.NearIdentical() {
		return false
	}
	if similarityCaptureTimesDiffer(a.file.Extraction, b.file.Extraction) {
		return false
	}
	rawJPEG := (a.format == "orf" && b.format == "jpeg") || (a.format == "jpeg" && b.format == "orf")
	return !rawJPEG
}

func clusterNearDuplicates(records []similarityRecord, rejected map[similarityPairKey]bool) (map[int][]int, []bool) {
	buckets := map[uint32]map[string][]int{}
	for i, rec := range records {
		for band, val := range rec.pixels.BandsNear() {
			key := uint32(band)<<nearBandKeyShift | uint32(val)
			if buckets[key] == nil {
				buckets[key] = map[string][]int{}
			}
			buckets[key][rec.file.SHA256] = append(buckets[key][rec.file.SHA256], i)
		}
	}
	ds := newDisjointSet(len(records))
	resizedEdge := make([]bool, len(records))
	seenStamp := make([]int, len(records))
	for ai, a := range records {
		stamp := ai + 1
		for band, val := range a.pixels.BandsNear() {
			key := uint32(band)<<nearBandKeyShift | uint32(val)
			for hash, list := range buckets[key] {
				if hash == a.file.SHA256 {
					continue
				}
				for _, bi := range list {
					if bi <= ai || seenStamp[bi] == stamp {
						continue
					}
					seenStamp[bi] = stamp
					b := records[bi]
					if rejected[similarityPairKey{a.file.ID, b.file.ID}] {
						continue
					}
					match, _ := classifySimilarity(a, b)
					if !isClusterableNearMatch(a, b, match) {
						continue
					}
					ds.union(ai, bi)
					if match.Kind == clusterKindResized {
						resizedEdge[ai] = true
						resizedEdge[bi] = true
					}
				}
			}
		}
	}
	components := map[int][]int{}
	for i := range records {
		r := ds.find(i)
		components[r] = append(components[r], i)
	}
	return components, resizedEdge
}

func persistSimilarityCluster(ctx context.Context, tx *sql.Tx, records []similarityRecord, comp []int, resizedEdge []bool, now int64) error {
	best := 0
	var bestArea, bestBytes int64
	hasResized := false
	for idx, ri := range comp {
		if resizedEdge[ri] {
			hasResized = true
		}
		rec := records[ri]
		area := int64(rec.file.Extraction.Width) * int64(rec.file.Extraction.Height)
		if idx == 0 || area > bestArea || (area == bestArea && rec.file.SizeBytes > bestBytes) {
			best = idx
			bestArea = area
			bestBytes = rec.file.SizeBytes
		}
	}
	var reclaimable int64
	for idx, ri := range comp {
		if idx != best {
			reclaimable += records[ri].file.SizeBytes
		}
	}
	kind := clusterKindNearIdentical
	if hasResized {
		kind = clusterKindResized
	}
	res, err := tx.ExecContext(ctx,
		"INSERT INTO similarity_clusters(recipe,kind,member_count,max_pixels,reclaimable_bytes,updated_ns) VALUES(?,?,?,?,?,?)",
		SimilarityRecipe, kind, len(comp), bestArea, reclaimable, now)
	if err != nil {
		return err
	}
	cid, err := res.LastInsertId()
	if err != nil {
		return err
	}
	for idx, ri := range comp {
		rec := records[ri]
		area := int64(rec.file.Extraction.Width) * int64(rec.file.Extraction.Height)
		hi := 0
		if idx == best {
			hi = 1
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO similarity_cluster_members(cluster_id,file_id,pixel_area,size_bytes,is_highest_res) VALUES(?,?,?,?,?)",
			cid, rec.file.ID, area, rec.file.SizeBytes, hi); err != nil {
			return err
		}
	}
	return nil
}

// RebuildSimilarityClusters uses 5 disjoint 13/12-bit bands (BandsNear) to
// materialize connected components of near-identical and resized/recompressed
// non-exact duplicates ranked by reclaimable bytes.
func (s *Store) RebuildSimilarityClusters(ctx context.Context) (int, error) {
	count := 0
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		records, index, err := loadFreshSimilarityRecords(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM similarity_clusters WHERE recipe=?", SimilarityRecipe); err != nil {
			return err
		}
		if len(records) < minClusterMembers {
			return nil
		}
		rejected, err := loadRejectedSimilarityPairs(ctx, tx, records, index)
		if err != nil {
			return err
		}
		components, resizedEdge := clusterNearDuplicates(records, rejected)
		now := time.Now().UnixNano()
		for _, comp := range components {
			if len(comp) < minClusterMembers {
				continue
			}
			if err := persistSimilarityCluster(ctx, tx, records, comp, resizedEdge, now); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	return count, err
}

const similarityClusterMembersQuery = `SELECT ` + observedColumns + `,v.id,v.number,r.format,r.role,m.pixel_area,m.is_highest_res,rt.kind,coalesce(d.source_revision,''),
	coalesce(pv.date_key,''),
	p.description,
	(SELECT count(*) FROM photo_tags pt JOIN tags t ON t.id=pt.tag_id WHERE pt.photo_id=p.id AND t.deleted=0),
	(SELECT count(*) FROM album_photos ap JOIN albums al ON al.id=ap.album_id WHERE ap.photo_id=p.id AND al.deleted=0 AND al.kind='manual'),
	(SELECT count(*) FROM comments cm WHERE cm.photo_id=p.id AND cm.deleted=0),
	coalesce(pv.location_state='located',0),
	trim(p.description)!='',
	coalesce(d.descriptor, X'')
FROM similarity_cluster_members m
JOIN file_instances f ON f.id=m.file_id
JOIN file_observations o ON o.file_id=f.id
JOIN roots rt ON rt.id=f.root_id
JOIN authorized_roots a ON a.root_id=f.root_id
JOIN representations r ON r.id=f.representation_id
JOIN photo_versions v ON v.id=r.version_id
JOIN photos p ON p.id=v.photo_id
LEFT JOIN photo_views pv ON pv.photo_id=p.id
LEFT JOIN similarity_descriptors d ON d.file_id=f.id AND d.recipe=?
WHERE m.cluster_id=? AND ` + similarityLive + ` AND (p.private=0 OR ?)
ORDER BY m.is_highest_res DESC, m.pixel_area DESC, f.size_bytes DESC, f.id ASC`

func loadClusterMembers(ctx context.Context, db *sql.DB, clusterID int64) ([]SimilarityClusterMember, error) {
	mrows, err := db.QueryContext(ctx, similarityClusterMembersQuery, SimilarityRecipe, clusterID, privateAccess(ctx))
	if err != nil {
		return nil, err
	}
	var members []SimilarityClusterMember
	var descs []similarity.Descriptor
	var hasDesc []bool
	for mrows.Next() {
		var mem SimilarityClusterMember
		var sig, data string
		var rawDesc []byte
		f := &mem.File
		if err := mrows.Scan(&f.ID, &f.RepresentationID, &f.RootID, &f.RelativePath, &f.Status, &f.SizeBytes, &f.ModifiedNS, &f.Revision, &f.PhotoID, &sig, &f.SHA256, &f.Pipeline, &data, &f.Orientation, &mem.Version, &mem.Number, &mem.Format, &mem.Role, &mem.PixelArea, &mem.IsHighestRes, &mem.RootKind, &mem.Revision, &mem.CaptureDate, &mem.Description, &mem.TagCount, &mem.AlbumCount, &mem.CommentCount, &mem.HasLocation, &mem.HasDescription, &rawDesc); err != nil {
			return nil, errors.Join(err, mrows.Close())
		}
		if err := json.Unmarshal([]byte(sig), &f.Signature); err != nil {
			return nil, errors.Join(err, mrows.Close())
		}
		if err := json.Unmarshal([]byte(data), &f.Extraction); err != nil {
			return nil, errors.Join(err, mrows.Close())
		}
		var desc similarity.Descriptor
		ok := false
		if len(rawDesc) == similarity.EncodedSize {
			if decoded, derr := similarity.Decode(rawDesc); derr == nil {
				desc = decoded
				ok = true
			}
		}
		descs = append(descs, desc)
		hasDesc = append(hasDesc, ok)
		members = append(members, mem)
	}
	if err := errors.Join(mrows.Err(), mrows.Close()); err != nil {
		return nil, err
	}
	if len(members) > 0 && hasDesc[0] {
		members[0].MatchPercent = 100
		for i := 1; i < len(members); i++ {
			if !hasDesc[i] {
				continue
			}
			m := similarity.Compare(descs[0], descs[i])
			members[i].HashDistance = m.HashDistance
			members[i].PixelDistance = m.PixelDistance
			members[i].AspectDistance = m.AspectDistance
			members[i].MatchPercent = m.ConfidencePercent()
		}
	}
	return members, nil
}

const similarityVisibleMemberJoin = `JOIN file_instances f ON f.id=m.file_id
	JOIN file_observations o ON o.file_id=f.id
	JOIN roots rt ON rt.id=f.root_id
	JOIN authorized_roots a ON a.root_id=f.root_id
	JOIN representations r ON r.id=f.representation_id
	JOIN photo_versions v ON v.id=r.version_id
	JOIN photos p ON p.id=v.photo_id`

func (s *Store) SimilarityClusters(ctx context.Context, offset, limit int) ([]SimilarityCluster, int, bool, error) {
	out, summary, more, err := s.SimilarityClustersPage(ctx, SimilarityClusterQuery{Offset: offset, Limit: limit})
	return out, summary.TotalClusters, more, err
}

// SimilarityClustersPage returns ranked near-duplicate clusters filtered by
// kind, managed-root actionability, minimum reclaimable bytes, and path prefix,
// along with summary aggregates scoped to the caller's privacy visibility.
func (s *Store) SimilarityClustersPage(ctx context.Context, q SimilarityClusterQuery) ([]SimilarityCluster, SimilarityClusterSummary, bool, error) {
	if q.Offset < 0 || q.Offset > 10000000 || q.Limit < 1 || q.Limit > maxSimilarityClusterLimit || q.MinReclaimableBytes < 0 {
		return nil, SimilarityClusterSummary{}, false, ErrInvariant
	}
	if q.Kind != "" && q.Kind != clusterKindResized && q.Kind != clusterKindNearIdentical {
		return nil, SimilarityClusterSummary{}, false, ErrInvariant
	}
	prefix, err := normalizeExactPrefix(q.PathPrefix)
	if err != nil {
		return nil, SimilarityClusterSummary{}, false, err
	}
	out := []SimilarityCluster{}
	var summary SimilarityClusterSummary
	more := false
	priv := privateAccess(ctx)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		// Visibility predicate ensures non-owners never observe private clusters
		// or stale clusters whose members were already retired.
		visibleCTE := `WITH visible_clusters AS (
			SELECT c.cluster_id, c.kind, c.member_count, c.max_pixels, c.reclaimable_bytes,
				EXISTS(
					SELECT 1 FROM similarity_cluster_members m ` + similarityVisibleMemberJoin + `
					WHERE m.cluster_id=c.cluster_id AND ` + similarityLive + ` AND (p.private=0 OR ?) AND rt.kind='managed'
				) AS has_managed
			FROM similarity_clusters c
			WHERE c.recipe=?
			  AND (SELECT count(*) FROM similarity_cluster_members m ` + similarityVisibleMemberJoin + `
				   WHERE m.cluster_id=c.cluster_id AND ` + similarityLive + ` AND (p.private=0 OR ?)) >= 2
		)`
		baseArgs := []any{priv, SimilarityRecipe, priv}
		where := []string{"1=1"}
		filterArgs := []any{}
		if q.Kind != "" {
			where = append(where, "vc.kind=?")
			filterArgs = append(filterArgs, q.Kind)
		}
		if q.ManagedOnly {
			where = append(where, "vc.has_managed=1")
		}
		if q.MinReclaimableBytes > 0 {
			where = append(where, "vc.reclaimable_bytes>=?")
			filterArgs = append(filterArgs, q.MinReclaimableBytes)
		}
		if prefix != "" {
			where = append(where, `EXISTS(
				SELECT 1 FROM similarity_cluster_members m `+similarityVisibleMemberJoin+`
				WHERE m.cluster_id=vc.cluster_id AND `+similarityLive+` AND (p.private=0 OR ?)
				  AND (lower(f.relative_path)=lower(?) OR lower(f.relative_path) LIKE lower(?) ESCAPE '\')
			)`)
			filterArgs = append(filterArgs, priv, prefix, escapeLikePattern(prefix)+"/%")
		}
		whereSQL := strings.Join(where, " AND ")
		allArgs := append(append([]any{}, baseArgs...), filterArgs...)

		summarySQL := visibleCTE + ` SELECT
			count(*),
			coalesce(sum(CASE WHEN vc.kind='resized_recompressed' THEN 1 ELSE 0 END),0),
			coalesce(sum(CASE WHEN vc.kind='near_identical' THEN 1 ELSE 0 END),0),
			coalesce(sum(vc.reclaimable_bytes),0),
			coalesce(sum(CASE WHEN vc.has_managed=1 THEN 1 ELSE 0 END),0),
			coalesce(sum(CASE WHEN vc.has_managed=1 THEN vc.reclaimable_bytes ELSE 0 END),0)
			FROM visible_clusters vc WHERE ` + whereSQL
		if err := db.QueryRowContext(ctx, summarySQL, allArgs...).Scan(
			&summary.TotalClusters,
			&summary.ResizedClusters,
			&summary.NearIdenticalClusters,
			&summary.TotalReclaimableBytes,
			&summary.ActionableManagedClusters,
			&summary.ActionableManagedBytes,
		); err != nil {
			return err
		}

		pageArgs := append(append([]any{}, allArgs...), q.Limit+1, q.Offset)
		rows, err := db.QueryContext(ctx, visibleCTE+
			" SELECT vc.cluster_id,vc.kind,vc.member_count,vc.max_pixels,vc.reclaimable_bytes FROM visible_clusters vc WHERE "+whereSQL+
			" ORDER BY vc.reclaimable_bytes DESC, vc.cluster_id ASC LIMIT ? OFFSET ?",
			pageArgs...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var c SimilarityCluster
			if err := rows.Scan(&c.ClusterID, &c.Kind, &c.MemberCount, &c.MaxPixels, &c.ReclaimableBytes); err != nil {
				return errors.Join(err, rows.Close())
			}
			if len(out) == q.Limit {
				more = true
				break
			}
			out = append(out, c)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for i := range out {
			members, err := loadClusterMembers(ctx, db, out[i].ClusterID)
			if err != nil {
				return err
			}
			out[i].Members = members
			out[i].MemberCount = len(members)
		}
		return nil
	})
	return out, summary, more, err
}
