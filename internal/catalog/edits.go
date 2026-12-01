package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const overrideRef = "piclib:override"

var ErrInvalidMetadata = errors.New("invalid metadata edit")

const currentMetadataQuery = `WITH current AS (SELECT *,row_number() OVER(PARTITION BY version_id,representation_id,source_kind,source_ref ORDER BY id DESC) AS ordinal FROM metadata_values WHERE photo_id=? AND field=? AND accepted=1 AND (version_id IS NULL OR version_id=?) AND (representation_id IS NULL OR representation_id=?)) SELECT id,value_json,source_kind,source_ref,source_revision,confidence,accepted,created_at,version_id,representation_id FROM current WHERE ordinal=1 ORDER BY id DESC LIMIT 129`

var editableFields = []string{"description", "capture_date", "tags", "rating", "location"}

type Location struct {
	Latitude         *float64 `json:"latitude,omitempty"`
	Longitude        *float64 `json:"longitude,omitempty"`
	Altitude         *float64 `json:"altitude,omitempty"`
	Country          string   `json:"country,omitempty"`
	City             string   `json:"city,omitempty"`
	Place            string   `json:"place,omitempty"`
	PlaceProvider    string   `json:"placeProvider,omitempty"`
	PlaceAttribution string   `json:"placeAttribution,omitempty"`
}

type MetadataEdit struct {
	ExpectedPolicyRevision int64
	Description            *string
	Date                   *DateInput
	Tags                   *[]string
	Rating                 *int
	Location               *Location
	Clear                  []string
}

func (input MetadataEdit) Validate(zone string) error { _, err := input.values(zone); return err }

func (input MetadataEdit) values(zone string) (map[string]json.RawMessage, error) {
	values := make(map[string]json.RawMessage)
	put := func(field string, value any) error {
		data, err := json.Marshal(value)
		values[field] = data
		return err
	}
	if input.Description != nil {
		if !text(*input.Description, 2048) {
			return nil, fmt.Errorf("description must be valid UTF-8 of at most 2048 bytes")
		}
		if err := put("description", *input.Description); err != nil {
			return nil, err
		}
	}
	if input.Date != nil {
		if len(input.Date.Original) > 512 {
			return nil, fmt.Errorf("edited original date text exceeds 512 bytes")
		}
		if _, err := ResolveDate(*input.Date, zone); err != nil {
			return nil, err
		}
		if err := put("capture_date", input.Date); err != nil {
			return nil, err
		}
	}
	if input.Tags != nil {
		tags := make([]string, 0, len(*input.Tags))
		seen := map[string]bool{}
		for _, tag := range *input.Tags {
			label, key, err := NormalizeTag(tag)
			if err != nil {
				return nil, err
			}
			if seen[key] {
				return nil, fmt.Errorf("duplicate tag %q", tag)
			}
			seen[key] = true
			tags = append(tags, label)
		}
		if err := put("tags", tags); err != nil {
			return nil, err
		}
	}
	if input.Rating != nil {
		if *input.Rating < 0 || *input.Rating > 5 {
			return nil, fmt.Errorf("rating must be 0-5")
		}
		if err := put("rating", *input.Rating); err != nil {
			return nil, err
		}
	}
	if input.Location != nil {
		l := *input.Location
		if err := l.validate(); err != nil {
			return nil, err
		}
		l.Country, l.City = strings.TrimSpace(l.Country), strings.TrimSpace(l.City)
		if err := put("location", l); err != nil {
			return nil, err
		}

	}
	seen := map[string]bool{}
	for _, field := range input.Clear {
		if !slices.Contains(editableFields[1:], field) || seen[field] || values[field] != nil {
			return nil, fmt.Errorf("invalid, duplicate or simultaneously edited reset field")
		}
		seen[field] = true
	}
	if len(values)+len(input.Clear) == 0 {
		return nil, fmt.Errorf("no metadata changes supplied")
	}
	return values, nil
}

func (l Location) validate() error {
	if !validPlaceLabels(l.Country, l.City, l.Place) {
		return fmt.Errorf("invalid country, city or place name")
	}
	if !text(l.PlaceProvider, 256) || !text(l.PlaceAttribution, 1024) {
		return fmt.Errorf("invalid place provider attribution")
	}
	if (l.Latitude == nil) != (l.Longitude == nil) {
		return fmt.Errorf("location requires both latitude and longitude, or neither")
	}
	if l.Latitude == nil {
		hasLabel := strings.TrimSpace(l.Country) != "" || strings.TrimSpace(l.City) != "" || strings.TrimSpace(l.Place) != ""
		if !hasLabel || l.Altitude != nil {
			return fmt.Errorf("location without coordinates requires a country, city or place name and no altitude")
		}
		return nil
	}
	if !inRange(*l.Latitude, -90, 90) || !inRange(*l.Longitude, -180, 180) ||
		(l.Altitude != nil && !inRange(*l.Altitude, -12000, 100000)) {
		return fmt.Errorf("invalid latitude, longitude or altitude")
	}
	return nil
}

func inRange(value, minValue, maxValue float64) bool {
	return value >= minValue && value <= maxValue
}

func (s *Store) EditMetadata(ctx context.Context, id ID, expected int64, input MetadataEdit) error {
	if input.Tags != nil || slices.Contains(input.Clear, "tags") {
		if err := requireTagEdit(ctx); err != nil {
			return err
		}
	}
	if _, err := id.Int64(); err != nil {
		return err
	}
	if expected <= 0 {
		return fmt.Errorf("invalid photo revision")
	}
	timeout := operationTimeout
	if input.Tags != nil || slices.Contains(input.Clear, "tags") {
		timeout = projectionMaintenanceTimeout
	}
	return s.writeTimeout(ctx, timeout, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, id); err != nil {
			return err
		}
		var zone string
		var policyRevision int64
		if err := tx.QueryRowContext(ctx, "SELECT timezone,revision FROM library_info WHERE singleton=1").Scan(&zone, &policyRevision); err != nil {
			return err
		}
		if input.ExpectedPolicyRevision > 0 && input.ExpectedPolicyRevision != policyRevision {
			return ErrConflict
		}
		values, err := input.values(zone)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidMetadata, err)
		}
		if value, supplied := values["tags"]; supplied {
			labels, err := tagStrings(value)
			if err != nil {
				return err
			}
			for _, label := range labels {
				_, key, err := NormalizeTag(label)
				if err != nil {
					return err
				}
				var deleted bool
				err = tx.QueryRowContext(ctx, "SELECT t.deleted FROM tags t JOIN tag_aliases a ON a.tag_id=t.id WHERE a.normalized=?", key).Scan(&deleted)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if deleted {
					return fmt.Errorf("%w: tag label is reserved by a deleted identity; restore it explicitly", ErrConflict)
				}
			}
		}
		tagChange := input.Tags != nil || slices.Contains(input.Clear, "tags")
		var tagBefore tagSnapshot
		var priorTags []ID
		if tagChange {
			tagBefore, err = captureTagState(ctx, tx, nil, []ID{id})
			if err != nil {
				return err
			}
			priorTags, err = tagPhotoIDs(ctx, tx, id)
			if err != nil {
				return err
			}
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", id, expected)); err != nil {
			return err
		}
		if input.Description != nil {
			var prior string
			if err := tx.QueryRowContext(ctx, "SELECT description FROM photos WHERE id=?", id).Scan(&prior); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE photos SET description=? WHERE id=?", *input.Description, id); err != nil {
				return err
			}
			if err := recordTitleChange(ctx, tx, id, "", expected+1, prior, *input.Description); err != nil {
				return err
			}
		}
		fields := append([]string{}, input.Clear...)
		for field := range values {
			fields = append(fields, field)
		}
		slices.Sort(fields)
		for _, field := range fields {
			if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND version_id IS NULL AND representation_id IS NULL AND field=? AND source_kind='user' AND source_ref=? AND accepted=1`, id, field, overrideRef); err != nil {
				return err
			}
			value, accepted := values[field], true
			if value == nil {
				value = json.RawMessage("null")
				accepted = false
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(?,?,?,'user',?,?,?)`, id, field, string(value), overrideRef, strconv.FormatInt(expected+1, 10), accepted); err != nil {
				return err
			}
		}
		if tagChange {
			action := "replace"
			if input.Tags == nil {
				action = "reset"
			}
			return recordMetadataTagHistory(ctx, tx, id, tagBefore, priorTags, action)
		}
		return nil
	})
}

type MetadataField struct {
	Name        string
	Selection   Selection
	History     []Metadata
	HistoryMore bool
	Date        *DateValue
	Issue       string
}
type MetadataView struct {
	Photo           Photo
	Library         Info
	CatalogRevision int64
	Fields          []MetadataField
}

func chooseMetadata(values []Metadata) (Selection, error) {
	for _, value := range values {
		if value.SourceKind == "user" && value.SourceRef == overrideRef && value.Subject.Version == nil && value.Subject.Representation == nil {
			return Selection{Value: &value}, nil
		}
	}
	precedence := map[string]int{"user": 1, "sidecar": 2, "source_catalog": 3, "embedded": 4, "inferred": 5, "filesystem": 6}
	rank := 7
	var candidates []Metadata
	for _, value := range values {
		priority, ok := precedence[value.SourceKind]
		if !ok {
			return Selection{}, fmt.Errorf("invalid stored metadata source")
		}
		if priority < rank {
			rank = priority
			candidates = nil
		}
		if priority == rank {
			candidates = append(candidates, value)
		}
	}
	if len(candidates) == 0 {
		return Selection{}, ErrNotFound
	}
	for _, value := range candidates[1:] {
		if string(value.Value) != string(candidates[0].Value) {
			return Selection{Conflicts: candidates}, ErrMetadataConflict
		}
	}
	return Selection{Value: &candidates[0]}, nil
}

func readMetadataRows(ctx context.Context, tx *sql.Tx, query string, id ID, field string, version, representation sql.NullInt64) ([]Metadata, error) {
	rows, err := tx.QueryContext(ctx, query, id, field, version, representation)
	if err != nil {
		return nil, err
	}
	var values []Metadata
	for rows.Next() {
		m := Metadata{Subject: Subject{Photo: id}, Field: field}
		var data string
		var v, r sql.NullInt64
		var confidence sql.NullFloat64
		if err := rows.Scan(&m.ID, &data, &m.SourceKind, &m.SourceRef, &m.SourceRevision, &confidence, &m.Accepted, &m.CreatedAt, &v, &r); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		m.Value = json.RawMessage(data)
		if confidence.Valid {
			m.Confidence = &confidence.Float64
		}
		if m.Subject.Version, err = optionalID(v); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		if m.Subject.Representation, err = optionalID(r); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		values = append(values, m)
	}
	return values, errors.Join(rows.Err(), rows.Close())
}

func metadataView(ctx context.Context, tx *sql.Tx, id ID) (view MetadataView, err error) {
	version, representation, err := metadataScope(ctx, tx, id)
	if err != nil {
		return view, err
	}
	return metadataViewWithScope(ctx, tx, id, version, representation)
}

func metadataViewWithScope(ctx context.Context, tx *sql.Tx, id ID, version, representation sql.NullInt64) (view MetadataView, err error) {
	if err = requirePhotoAccess(ctx, tx, id); err != nil {
		return
	}
	var preferred sql.NullInt64
	if err = tx.QueryRowContext(ctx, "SELECT id,description,preferred_version_id,revision,deleted,private FROM photos WHERE id=?", id).Scan(&view.Photo.ID, &view.Photo.Description, &preferred, &view.Photo.Revision, &view.Photo.Deleted, &view.Photo.Private); err != nil {
		return
	}
	if view.Photo.Deleted {
		return view, ErrNotFound
	}
	if view.Photo.PreferredVersion, err = optionalID(preferred); err != nil {
		return
	}
	if err = tx.QueryRowContext(ctx, "SELECT uuid,timezone,revision FROM library_info WHERE singleton=1").Scan(&view.Library.UUID, &view.Library.Timezone, &view.Library.Revision); err != nil {
		return
	}
	if err = tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&view.CatalogRevision); err != nil {
		return
	}
	for _, field := range editableFields {
		result := MetadataField{Name: field, History: make([]Metadata, 0)}
		read := func(query string) ([]Metadata, error) {
			return readMetadataRows(ctx, tx, query, id, field, version, representation)
		}
		values, err := read(currentMetadataQuery)
		if err != nil {
			return view, err
		}
		if len(values) > 128 {
			return view, fmt.Errorf("metadata field exceeds 128 current provenance sources")
		}
		selection, selectionErr := chooseMetadata(values)
		if selectionErr != nil && !errors.Is(selectionErr, ErrNotFound) && !errors.Is(selectionErr, ErrMetadataConflict) {
			return view, selectionErr
		}
		result.Selection = selection
		if field == "tags" && selection.Value != nil {
			labels, err := projectedTagLabels(ctx, tx, selection.Value.Value)
			if err == nil {
				value := *selection.Value
				value.Value, err = json.Marshal(labels)
				if err != nil {
					return view, err
				}
				result.Selection.Value = &value
			}
		}
		if errors.Is(selectionErr, ErrMetadataConflict) {
			result.Issue = ErrMetadataConflict.Error()
		}
		if field == "description" {
			data, _ := json.Marshal(view.Photo.Description)
			if selection.Value == nil || string(selection.Value.Value) != string(data) {
				result.Selection = Selection{Value: &Metadata{Subject: Subject{Photo: id}, Field: field, Value: data, SourceKind: "user", SourceRef: "catalog:description", SourceRevision: strconv.FormatInt(view.Photo.Revision, 10), Accepted: true}}
			}
			result.Issue = ""
		}
		history, err := read(`		SELECT id,value_json,source_kind,source_ref,source_revision,confidence,accepted,created_at,version_id,representation_id FROM metadata_values WHERE photo_id=? AND field=? AND (version_id IS NULL OR version_id=?) AND (representation_id IS NULL OR representation_id=?) ORDER BY id DESC LIMIT 21`)
		if err != nil {
			return view, err
		}
		result.HistoryMore = len(history) > 20
		if len(history) > 20 {
			history = history[:20]
		}
		result.History = history
		if field == "capture_date" && selection.Value != nil {
			date, err := decodeDate(selection.Value.Value)
			if err != nil {
				result.Issue = "Invalid stored capture date: " + err.Error()
				view.Fields = append(view.Fields, result)
				continue
			}
			resolved, dateErr := ResolveDate(date, view.Library.Timezone)
			if dateErr != nil {
				result.Issue = dateErr.Error()
			} else {
				resolved.SourceKind = selection.Value.SourceKind
				resolved.SourceRef = selection.Value.SourceRef
				resolved.SourceRevision = selection.Value.SourceRevision
				resolved.PolicyRevision = view.Library.Revision
				result.Date = &resolved
			}
		}
		view.Fields = append(view.Fields, result)
	}
	return view, nil
}

func (s *Store) PhotoMetadata(ctx context.Context, id ID) (view MetadataView, err error) {
	if _, err = id.Int64(); err != nil {
		return
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		view, err = metadataView(ctx, tx, id)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	return
}
