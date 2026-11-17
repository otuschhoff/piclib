package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

// PairMember identifies one unchanged photo graph and its scan-observed file.
type PairMember struct {
	FileID, PhotoID, RootID ID
	FileRevision            int64
	RelativePath            string
}

// RawJPEGPair is a durable association, not a merged photo or a grouping.
type RawJPEGPair struct {
	ID        ID
	Raw, JPEG PairMember
	Source    string
	Revision  int64
}

const pairColumns = `p.id,p.source,p.revision,
raw.id,raw.photo_id,raw.root_id,raw.revision,raw.relative_path,
jpeg.id,jpeg.photo_id,jpeg.root_id,jpeg.revision,jpeg.relative_path`
const pairJoin = ` FROM raw_jpeg_pairs p
JOIN pairing_eligible_files raw ON raw.id=p.raw_file_id AND raw.format='orf'
JOIN pairing_eligible_files jpeg ON jpeg.id=p.jpeg_file_id AND jpeg.format='jpeg'
WHERE p.active=1`

func scanPair(row scanner) (p RawJPEGPair, err error) {
	err = row.Scan(&p.ID, &p.Source, &p.Revision,
		&p.Raw.FileID, &p.Raw.PhotoID, &p.Raw.RootID, &p.Raw.FileRevision, &p.Raw.RelativePath,
		&p.JPEG.FileID, &p.JPEG.PhotoID, &p.JPEG.RootID, &p.JPEG.FileRevision, &p.JPEG.RelativePath)
	return
}

// PairsByPhoto returns valid active links involving any file of this photo.
func (s *Store) PairsByPhoto(ctx context.Context, photo ID) ([]RawJPEGPair, error) {
	return s.pairs(ctx, " AND (raw.photo_id=? OR jpeg.photo_id=?)", photo, true)
}

// PairsByFile returns at most one valid active link for the file.
func (s *Store) PairsByFile(ctx context.Context, file ID) ([]RawJPEGPair, error) {
	return s.pairs(ctx, " AND (raw.id=? OR jpeg.id=?)", file, false)
}

func (s *Store) pairs(ctx context.Context, filter string, id ID, photo bool) (result []RawJPEGPair, err error) {
	result = make([]RawJPEGPair, 0)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if photo {
			if err := requirePhotoAccess(ctx, db, id); err != nil {
				return err
			}
		} else if err := requireFileAccess(ctx, db, id); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT "+pairColumns+pairJoin+filter+" AND (? OR (raw.photo_id IN (SELECT id FROM photos WHERE private=0) AND jpeg.photo_id IN (SELECT id FROM photos WHERE private=0))) ORDER BY p.id", id, id, privateAccess(ctx))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			p, err := scanPair(rows)
			if err != nil {
				return err
			}
			result = append(result, p)
		}
		return rows.Err()
	})
	return
}

// Pair explicitly links ORF and JPEG file IDs at their expected file revisions.
// Both must be observed, authorized, nonretired files of different live photos.
// Unlike automatic pairing, manual pairing permits different roots and metadata.
func (s *Store) Pair(ctx context.Context, rawID, jpegID ID, expectedRawFileRevision, expectedJPEGFileRevision int64) (RawJPEGPair, error) {
	if expectedRawFileRevision <= 0 || expectedJPEGFileRevision <= 0 {
		return RawJPEGPair{}, ErrInvariant
	}
	var result RawJPEGPair
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		result, err = createPair(ctx, tx, rawID, jpegID, expectedRawFileRevision, expectedJPEGFileRevision, "manual")
		return err
	})
	if err != nil {
		return RawJPEGPair{}, err
	}
	return result, nil
}

func createPair(ctx context.Context, tx *sql.Tx, rawID, jpegID ID, rawRevision, jpegRevision int64, source string) (RawJPEGPair, error) {
	if err := requireFileAccess(ctx, tx, rawID); err != nil {
		return RawJPEGPair{}, err
	}
	if err := requireFileAccess(ctx, tx, jpegID); err != nil {
		return RawJPEGPair{}, err
	}
	var valid bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
SELECT 1 FROM pairing_eligible_files raw JOIN pairing_eligible_files jpeg ON raw.photo_id!=jpeg.photo_id
WHERE raw.id=? AND jpeg.id=? AND raw.revision=? AND jpeg.revision=? AND raw.format='orf' AND jpeg.format='jpeg'
AND NOT EXISTS(SELECT 1 FROM raw_jpeg_pairs WHERE active=1 AND
(raw_file_id IN (raw.id,jpeg.id) OR jpeg_file_id IN (raw.id,jpeg.id))))`,
		rawID, jpegID, rawRevision, jpegRevision).Scan(&valid); err != nil {
		return RawJPEGPair{}, err
	}
	if !valid {
		return RawJPEGPair{}, ErrConflict
	}
	id, err := allocate(ctx, tx, "raw_jpeg_pairs", "INSERT INTO raw_jpeg_pairs(raw_file_id,jpeg_file_id,source) VALUES(?,?,?)", rawID, jpegID, source)
	if err != nil {
		return RawJPEGPair{}, err
	}
	pair, err := scanPair(tx.QueryRowContext(ctx, "SELECT "+pairColumns+pairJoin+" AND p.id=?", id))
	if err != nil {
		return pair, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE photos SET private=1,revision=revision+1 WHERE id IN (?,?) AND private=0 AND EXISTS(SELECT 1 FROM photos WHERE id IN (?,?) AND private=1)`, pair.Raw.PhotoID, pair.JPEG.PhotoID, pair.Raw.PhotoID, pair.JPEG.PhotoID)
	if err != nil {
		return pair, err
	}
	count, err := result.RowsAffected()
	if err == nil && count > 0 {
		_, err = tx.ExecContext(ctx, "UPDATE library_info SET privacy_revision=privacy_revision+?", count)
	}
	return pair, err
}

// Unpair ends a link using its pair revision, retaining history and all graphs.
// Explicit unpair history prevents automatic reassociation of these same files.
func (s *Store) Unpair(ctx context.Context, pairID ID, expectedRevision int64) error {
	if expectedRevision <= 0 {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var raw, jpeg ID
		if err := tx.QueryRowContext(ctx, "SELECT raw_file_id,jpeg_file_id FROM raw_jpeg_pairs WHERE id=?", pairID).Scan(&raw, &jpeg); err != nil {
			return err
		}
		if err := requireFileAccess(ctx, tx, raw); err != nil {
			return err
		}
		if err := requireFileAccess(ctx, tx, jpeg); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, `UPDATE raw_jpeg_pairs SET active=0,ended_reason='unpaired',revision=revision+1
WHERE id=? AND revision=? AND active=1`, pairID, expectedRevision))
	})
}

// AutoPairBatchSize bounds raw candidates and returned associations per batch.
const AutoPairBatchSize = 100

// ErrPairingPaginationRequired means AutoPair made no changes; use batches.
var ErrPairingPaginationRequired = errors.New("automatic pairing requires AutoPairBatch pagination")

// AutoPair handles roots with at most AutoPairBatchSize present ORF candidates.
// Larger roots return ErrPairingPaginationRequired without creating any pairs.
// Use AutoPairBatch to process larger roots without truncating results.
func (s *Store) AutoPair(ctx context.Context, rootID ID) ([]RawJPEGPair, error) {
	pairs, _, err := s.autoPairBatch(ctx, rootID, "", true)
	return pairs, err
}

// AutoPairBatch examines at most AutoPairBatchSize raw files, ordered by file ID.
// Start with after=""; continue with next until next="". Even an empty pair list
// may have a next cursor. Each batch is independently atomic and grant-checked.
// Concurrently changed files below the cursor are considered on the next sweep.
func (s *Store) AutoPairBatch(ctx context.Context, rootID, after ID) ([]RawJPEGPair, ID, error) {
	return s.autoPairBatch(ctx, rootID, after, false)
}

type pairingTag struct {
	key   string
	limit int
}

var pairingTags = []pairingTag{
	{"IFD0:Make", 256}, {"IFD0:Model", 256},
	{"IFD0/Exif:DateTimeOriginal", 32},
	{"IFD0/Exif:SubSecTimeOriginal", 9},
	{"IFD0/Exif:OffsetTimeOriginal", 6},
}

// Project only bounded evidence scalars, never the full observation/extraction.
// Empty SQL strings denote absent tags; JSON null marks malformed/oversize tags.
var pairingProjection = func() string {
	query := "f.id,f.photo_id,f.root_id,f.revision,f.relative_path,f.width,f.height,f.format"
	for _, tag := range pairingTags {
		p := `'$.metadata.tags."` + tag.key + `"'`
		query += fmt.Sprintf(`,CASE WHEN json_type(f.extraction,%[1]s) IS NULL THEN ''
WHEN json_type(f.extraction,%[1]s)='text' AND length(CAST(json_extract(f.extraction,%[1]s) AS BLOB))<=%[2]d
THEN json_quote(json_extract(f.extraction,%[1]s)) ELSE 'null' END`, p, tag.limit)
	}
	return query
}()

func pairingRawPageQuery() string {
	return "SELECT " + pairingProjection + ` FROM pairing_candidates f
WHERE f.root_id=? AND f.id>? AND f.format='orf' AND lower(substr(f.relative_path,-4))='.orf'
ORDER BY f.id LIMIT 101`
}

func pairingSiblingQuery() string {
	return "SELECT " + pairingProjection + ` FROM pairing_candidates f
WHERE f.root_id=? AND f.stem=? ORDER BY f.id LIMIT 3`
}

func scanPairingCandidate(row scanner) (member PairMember, x Extraction, err error) {
	var values [5]string
	err = row.Scan(&member.FileID, &member.PhotoID, &member.RootID, &member.FileRevision, &member.RelativePath,
		&x.Width, &x.Height, &x.Format, &values[0], &values[1], &values[2], &values[3], &values[4])
	if err != nil {
		return
	}
	tags := make(map[string]json.RawMessage)
	for i, value := range values {
		if value != "" {
			tags[pairingTags[i].key] = json.RawMessage(value)
		}
	}
	x.Metadata, err = json.Marshal(map[string]any{"tags": tags})
	return
}

func (s *Store) autoPairBatch(ctx context.Context, rootID, after ID, singlePage bool) (result []RawJPEGPair, next ID, err error) {
	result = make([]RawJPEGPair, 0)
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT active FROM authorized_roots WHERE root_id=?", rootID).Scan(&active); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if !active {
			return ErrConflict
		}
		var cursor any = 0
		if after != "" {
			cursor = after
		}
		rows, err := tx.QueryContext(ctx, pairingRawPageQuery(), rootID, cursor)
		if err != nil {
			return err
		}
		type candidate struct {
			member PairMember
			x      Extraction
		}
		page := make([]candidate, 0, AutoPairBatchSize+1)
		for rows.Next() {
			member, x, err := scanPairingCandidate(rows)
			if err != nil {
				return errors.Join(err, rows.Close())
			}
			page = append(page, candidate{member, x})
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if len(page) > AutoPairBatchSize {
			if singlePage {
				return ErrPairingPaginationRequired
			}
			page = page[:AutoPairBatchSize]
			next = page[len(page)-1].member.FileID
		}
		for _, c := range page {
			raw := c.member
			stem := raw.RelativePath[:len(raw.RelativePath)-4] // ORF extension.
			rows, err := tx.QueryContext(ctx, pairingSiblingQuery(), rootID, stem)
			if err != nil {
				return err
			}
			siblings := make([]candidate, 0, 3)
			for rows.Next() {
				member, x, err := scanPairingCandidate(rows)
				if err != nil {
					return errors.Join(err, rows.Close())
				}
				siblings = append(siblings, candidate{member, x})
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				return err
			}
			if len(siblings) != 2 {
				continue
			}
			var other candidate
			for _, sibling := range siblings {
				if sibling.member.FileID != raw.FileID {
					other = sibling
				}
			}
			jpeg := other.member
			ext := strings.ToLower(jpeg.RelativePath)
			if jpeg.FileID == "" || other.x.Format != "jpeg" || (!strings.HasSuffix(ext, ".jpg") && !strings.HasSuffix(ext, ".jpeg")) ||
				!pairEvidence(c.x, other.x) {
				continue
			}
			if raw.PhotoID == jpeg.PhotoID {
				continue
			}
			var blocked bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM raw_jpeg_pairs WHERE
(active=1 AND (raw_file_id IN (?,?) OR jpeg_file_id IN (?,?))) OR
(ended_reason='unpaired' AND raw_file_id=? AND jpeg_file_id=?))`,
				raw.FileID, jpeg.FileID, raw.FileID, jpeg.FileID, raw.FileID, jpeg.FileID).Scan(&blocked); err != nil {
				return err
			}
			if blocked {
				continue
			}
			p, err := createPair(ctx, tx, raw.FileID, jpeg.FileID, raw.FileRevision, jpeg.FileRevision, "automatic")
			if err != nil {
				return err
			}
			result = append(result, p)
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return
}

func pairEvidence(raw, jpeg Extraction) bool {
	tags := func(x Extraction) map[string]json.RawMessage {
		var m struct {
			Tags map[string]json.RawMessage `json:"tags"`
		}
		_ = json.Unmarshal(x.Metadata, &m)
		return m.Tags
	}
	a, b := tags(raw), tags(jpeg)
	value := func(m map[string]json.RawMessage, key string) string {
		var s string
		if json.Unmarshal(m[key], &s) != nil {
			return ""
		}
		return strings.TrimRight(s, "\x00 ")
	}
	for _, key := range []string{"IFD0:Make", "IFD0:Model", "IFD0/Exif:DateTimeOriginal"} {
		if v := value(a, key); strings.TrimSpace(v) == "" || v != value(b, key) {
			return false
		}
	}
	if _, ok := exifCaptureDate(a); !ok {
		return false
	}
	if _, ok := exifCaptureDate(b); !ok {
		return false
	}
	evidence := false
	for _, key := range []string{"IFD0/Exif:SubSecTimeOriginal", "IFD0/Exif:OffsetTimeOriginal"} {
		for _, tags := range []map[string]json.RawMessage{a, b} {
			if data, exists := tags[key]; exists {
				var v string
				if len(data) == 0 || data[0] != '"' || json.Unmarshal(data, &v) != nil {
					return false
				}
			}
		}
		av, bv := value(a, key), value(b, key)
		if av != bv {
			return false
		}
		evidence = evidence || av != ""
	}
	if !evidence || raw.Width <= 0 || raw.Height <= 0 || jpeg.Width <= 0 || jpeg.Height <= 0 {
		return false
	}
	longShort := func(x Extraction) (float64, float64) {
		return math.Max(float64(x.Width), float64(x.Height)), math.Min(float64(x.Width), float64(x.Height))
	}
	rw, rh := longShort(raw)
	jw, jh := longShort(jpeg)
	// Allow sensor-border differences, but not a different crop/aspect or upsize.
	return jw <= rw*1.01 && jh <= rh*1.01 && math.Abs((rw/rh)/(jw/jh)-1) <= 0.005
}
