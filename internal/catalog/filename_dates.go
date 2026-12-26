package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"regexp"
	"strings"
	"time"
)

var filenameDateRules = []struct {
	pattern   *regexp.Regexp
	layout    string
	precision string
}{
	{regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2}`), "2006-01-02", "day"},
	{regexp.MustCompile(`(?i)Photo on ([0-9]{1,2}-[0-9]{1,2}-[0-9]{2} at [0-9]{1,2}\.[0-9]{2})`), "1-2-06 at 15.04", "minute"},
	{regexp.MustCompile(`(?i)Photo on ([0-9]{2}\.[0-9]{2}\.[0-9]{2} at [0-9]{1,2}\.[0-9]{2})`), "02.01.06 at 15.04", "minute"},
	{regexp.MustCompile(`[0-9]{8}_[0-9]{6}`), "20060102_150405", "second"},
	{regexp.MustCompile(`(?i)IMG-([0-9]{8})-WA[0-9]+`), "20060102", "day"},
}

// filenameCaptureDate uses only the basename, never dates in ancestor directories.
// Conflicting matches are left unknown instead of guessing which date was intended.
func filenameCaptureDate(filename string) (DateInput, bool) {
	name := path.Base(filename)
	var result DateInput
	digit := func(b byte) bool { return b >= '0' && b <= '9' }
	for _, rule := range filenameDateRules {
		for _, match := range rule.pattern.FindAllStringSubmatchIndex(name, -1) {
			start, end := match[0], match[1]
			if start > 0 && digit(name[start-1]) || end < len(name) && digit(name[end]) {
				continue
			}
			value := name[start:end]
			if len(match) > 2 {
				value = name[match[2]:match[3]]
			}
			stamp, err := time.Parse(rule.layout, strings.ToLower(value))
			if err != nil || stamp.Year() < 1 {
				return DateInput{}, false
			}
			local := stamp.Format(dateLayouts[rule.precision].layout)
			if result.Local != "" && (result.Local != local || result.Precision != rule.precision) {
				return DateInput{}, false
			}
			result = DateInput{Original: value, Local: local, Precision: rule.precision}
		}
	}
	return result, result.Local != ""
}

func putFilenameDate(ctx context.Context, tx *sql.Tx, file, photo, version, representation ID, filename string) (bool, error) {
	date, ok := filenameCaptureDate(filename)
	if !ok {
		return false, nil
	}
	ref := "filename:file:" + string(file)
	var explicit bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM metadata_values WHERE photo_id=? AND field='capture_date' AND accepted=1
		AND (version_id IS NULL OR version_id=?) AND (representation_id IS NULL OR representation_id=?)
		AND source_kind IN ('user','sidecar','source_catalog','embedded'))`, photo, version, representation).Scan(&explicit); err != nil {
		return false, err
	}
	if explicit {
		return false, nil
	}
	// Older catalogs may retain an EXIF date in the extraction snapshot without
	// having projected it into capture_date yet.
	var snapshot string
	err := tx.QueryRowContext(ctx, "SELECT extraction FROM file_observations WHERE file_id=?", file).Scan(&snapshot)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if err == nil {
		var extraction Extraction
		if err := json.Unmarshal([]byte(snapshot), &extraction); err != nil {
			return false, err
		}
		var metadata struct {
			Tags map[string]json.RawMessage `json:"tags"`
		}
		if len(extraction.Metadata) > 0 {
			if err := json.Unmarshal(extraction.Metadata, &metadata); err != nil {
				return false, err
			}
		}
		if _, ok := exifCaptureDate(metadata.Tags); ok {
			return false, nil
		}
	}
	data, err := json.Marshal(date)
	if err != nil {
		return false, err
	}
	var prior string
	err = tx.QueryRowContext(ctx, `SELECT value_json FROM metadata_values WHERE photo_id=? AND version_id=?
		AND representation_id=? AND field='capture_date' AND source_kind='inferred' AND source_ref=? AND accepted=1
		ORDER BY id DESC LIMIT 1`, photo, version, representation, ref).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if prior == string(data) {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND version_id=?
		AND representation_id=? AND field='capture_date' AND source_kind='inferred' AND source_ref=? AND accepted=1`,
		photo, version, representation, ref); err != nil {
		return false, err
	}
	revision := fmt.Sprintf("filename-date:v1:%x", sha256.Sum256([]byte(filename)))
	if _, err := tx.ExecContext(ctx, `INSERT INTO metadata_values(
		photo_id,version_id,representation_id,field,value_json,source_kind,source_ref,source_revision,accepted)
		VALUES(?,?,?,'capture_date',?,'inferred',?,?,1)`, photo, version, representation, string(data), ref, revision); err != nil {
		return false, err
	}
	// Note: omit AND deleted=0 so reserved migration photos (which remain
	// deleted=1 until CompleteMigration finalizes the batch) can record
	// inferred filename dates without triggering ErrConflict.
	if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=?", photo)); err != nil {
		return false, err
	}
	return true, nil
}

// Reopening resumes safely after interruption. Existing inferred dates retain
// their original source filename, even after Piclib has organized the file.
func (s *Store) backfillFilenameDates(ctx context.Context) error {
	var after int64
	total := 0
	for {
		type candidate struct {
			id                                   int64
			file, photo, version, representation ID
			filename                             string
		}
		var page []candidate
		if err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
			rows, err := db.QueryContext(ctx, `SELECT f.id,f.id,v.photo_id,v.id,r.id,f.relative_path
				FROM file_instances f JOIN representations r ON r.id=f.representation_id
				JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id
				WHERE f.id>? AND f.status!='retired' AND p.deleted=0 ORDER BY f.id LIMIT 100`, after)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var item candidate
				if err := rows.Scan(&item.id, &item.file, &item.photo, &item.version, &item.representation, &item.filename); err != nil {
					return err
				}
				page = append(page, item)
			}
			return rows.Err()
		}); err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		after = page[len(page)-1].id
		if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
			for _, item := range page {
				if _, ok := filenameCaptureDate(item.filename); !ok {
					continue
				}
				var exists bool
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM metadata_values WHERE photo_id=?
					AND version_id=? AND representation_id=? AND field='capture_date' AND source_kind='inferred'
					AND source_ref=? AND accepted=1)`, item.photo, item.version, item.representation, "filename:file:"+string(item.file)).Scan(&exists); err != nil {
					return err
				}
				if exists {
					continue
				}
				added, err := putFilenameDate(ctx, tx, item.file, item.photo, item.version, item.representation, item.filename)
				if err != nil {
					return err
				}
				if added {
					total++
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if total > 0 {
		slog.Info("filename capture dates backfilled", "files_updated", total)
	}
	return nil
}
