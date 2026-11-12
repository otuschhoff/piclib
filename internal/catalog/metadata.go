package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"unicode/utf8"
)

var ErrMetadataConflict = errors.New("competing metadata values need explicit review")

type Subject struct {
	Photo          ID
	Version        *ID
	Representation *ID
}

type Metadata struct {
	ID             int64
	Subject        Subject
	Field          string
	Value          json.RawMessage
	SourceKind     string
	SourceRef      string
	SourceRevision string
	Confidence     *float64
	Accepted       bool
	CreatedAt      string
}

type Selection struct {
	Value     *Metadata
	Conflicts []Metadata
}

func canonicalJSON(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data) > 65536 || !utf8.Valid(data) {
		return nil, fmt.Errorf("metadata value must contain at most 64 KiB of valid UTF-8 JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("metadata value must contain exactly one JSON value")
	}
	return json.Marshal(value)
}

func decodeDate(data []byte) (DateInput, error) {
	var input DateInput
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return DateInput{}, err
	}
	return input, nil
}

// PutMetadata preserves valid but unresolved DST times; EffectiveDate reports their
// ambiguity/nonexistence instead of discarding the original extraction.
func (s *Store) PutMetadata(ctx context.Context, expectedPhotoRevision int64, input Metadata) (int64, error) {
	if expectedPhotoRevision <= 0 || input.Field == "" || !text(input.Field, 256) ||
		input.SourceRef == "" || !text(input.SourceRef, 4096) ||
		input.SourceRevision == "" || !text(input.SourceRevision, 4096) ||
		(input.Confidence != nil && (math.IsNaN(*input.Confidence) || math.IsInf(*input.Confidence, 0))) {
		return 0, fmt.Errorf("invalid metadata provenance/revision")
	}
	value, err := canonicalJSON(input.Value)
	if err != nil {
		return 0, fmt.Errorf("invalid metadata JSON: %w", err)
	}
	var id int64
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if input.Field == "capture_date" {
			date, err := decodeDate(value)
			if err != nil {
				return err
			}
			var zone string
			if err := tx.QueryRowContext(ctx, "SELECT timezone FROM library_info WHERE singleton=1").Scan(&zone); err != nil {
				return err
			}
			if _, err := ResolveDate(date, zone); err != nil && !errors.Is(err, ErrAmbiguousTime) && !errors.Is(err, ErrNonexistentTime) {
				return err
			}
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", input.Subject.Photo, expectedPhotoRevision)); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO metadata_values(
			photo_id,version_id,representation_id,field,value_json,source_kind,source_ref,source_revision,confidence,accepted
		) VALUES(?,?,?,?,?,?,?,?,?,?)`, input.Subject.Photo, input.Subject.Version, input.Subject.Representation, input.Field,
			string(value), input.SourceKind, input.SourceRef, input.SourceRevision, input.Confidence, input.Accepted)
		if err != nil {
			return err
		}
		id, err = result.LastInsertId()
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// MetadataValues returns preserved extraction/edit history, not just effective values.
func (s *Store) MetadataValues(ctx context.Context, subject Subject, field string) ([]Metadata, error) {
	return s.metadataValues(ctx, subject, field, false)
}

func (s *Store) metadataValues(ctx context.Context, subject Subject, field string, current bool) ([]Metadata, error) {
	if field == "" || !text(field, 256) {
		return nil, fmt.Errorf("invalid metadata field")
	}
	var values []Metadata
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		query := `SELECT id,value_json,source_kind,source_ref,source_revision,confidence,accepted,created_at
			FROM metadata_values WHERE photo_id=? AND version_id IS ? AND representation_id IS ? AND field=? ORDER BY id DESC LIMIT 129`
		if current {
			query = `WITH current AS (
				SELECT *, row_number() OVER (PARTITION BY source_kind,source_ref ORDER BY id DESC) AS ordinal
				FROM metadata_values WHERE photo_id=? AND version_id IS ? AND representation_id IS ? AND field=? AND accepted=1
			) SELECT id,value_json,source_kind,source_ref,source_revision,confidence,accepted,created_at
			  FROM current WHERE ordinal=1 ORDER BY id DESC LIMIT 129`
		}
		rows, err := db.QueryContext(ctx, query,
			subject.Photo, subject.Version, subject.Representation, field)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			value := Metadata{Subject: subject, Field: field}
			var data string
			var confidence sql.NullFloat64
			if err := rows.Scan(&value.ID, &data, &value.SourceKind, &value.SourceRef, &value.SourceRevision, &confidence, &value.Accepted, &value.CreatedAt); err != nil {
				return err
			}
			value.Value = json.RawMessage(data)
			if confidence.Valid {
				number := confidence.Float64
				value.Confidence = &number
			}
			values = append(values, value)
			if len(values) > 128 {
				return fmt.Errorf("metadata result exceeds 128 values; narrower or paged queries are required")
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return values, nil
}

func (s *Store) EffectiveMetadata(ctx context.Context, subject Subject, field string) (Selection, error) {
	values, err := s.metadataValues(ctx, subject, field, true)
	if err != nil {
		return Selection{}, err
	}
	precedence := map[string]int{"user": 1, "sidecar": 2, "source_catalog": 3, "embedded": 4, "inferred": 5, "filesystem": 6}
	seen := make(map[[2]string]bool)
	rank := 7
	var candidates []Metadata
	for _, value := range values {
		key := [2]string{value.SourceKind, value.SourceRef}
		if seen[key] {
			continue
		}
		seen[key] = true
		if !value.Accepted {
			continue
		}
		priority, ok := precedence[value.SourceKind]
		if !ok {
			return Selection{}, fmt.Errorf("invalid stored metadata source %q", value.SourceKind)
		}
		if priority < rank {
			rank, candidates = priority, nil
		}
		if priority == rank {
			candidates = append(candidates, value)
		}
	}
	if len(candidates) == 0 {
		return Selection{}, ErrNotFound
	}
	for _, candidate := range candidates[1:] {
		if !bytes.Equal(candidate.Value, candidates[0].Value) {
			return Selection{Conflicts: candidates}, ErrMetadataConflict
		}
	}
	return Selection{Value: &candidates[0]}, nil
}

func (s *Store) EffectiveDate(ctx context.Context, subject Subject) (DateValue, error) {
	selection, err := s.EffectiveMetadata(ctx, subject, "capture_date")
	if err != nil {
		return DateValue{}, err
	}
	date, err := decodeDate(selection.Value.Value)
	if err != nil {
		return DateValue{}, err
	}
	info, err := s.Info(ctx)
	if err != nil {
		return DateValue{}, err
	}
	value, err := ResolveDate(date, info.Timezone)
	if err != nil {
		return DateValue{}, err
	}
	value.SourceKind, value.SourceRef, value.SourceRevision = selection.Value.SourceKind, selection.Value.SourceRef, selection.Value.SourceRevision
	value.PolicyRevision = info.Revision
	return value, nil
}

func (s *Store) SetTimezone(ctx context.Context, expected int64, zone string) error {
	if expected <= 0 {
		return fmt.Errorf("invalid library revision")
	}
	if _, err := validateZone(zone); err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE library_info SET timezone=?,revision=revision+1 WHERE singleton=1 AND revision=?", zone, expected))
	})
}
