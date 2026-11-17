package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
)

const orientationRef = "piclib:orientation"

// The representation scope keeps physical copies consistent without rotating
// other versions or the separately selectable RAW/JPEG representation.
const orientationExpression = `coalesce((SELECT m.value_json FROM metadata_values m
	WHERE m.photo_id=(SELECT photo_id FROM photo_versions WHERE id=r.version_id)
	AND m.version_id=r.version_id AND m.representation_id=r.id AND m.field='orientation'
	AND m.source_kind='user' AND m.source_ref='piclib:orientation' AND m.accepted=1
	ORDER BY m.id DESC LIMIT 1),'0')`

func (f ObservedFile) EffectiveOrientation() (int, error) {
	if f.Orientation > 0 && f.Orientation <= 8 {
		return f.Orientation, nil
	}
	if f.Orientation != 0 {
		return 0, fmt.Errorf("%w: invalid catalog orientation", ErrInvalidMetadata)
	}
	var value struct {
		Orientation   int    `json:"orientation"`
		MetadataError string `json:"metadataError"`
		Raw           *struct {
			SensorOrientation int `json:"sensorOrientation"`
		} `json:"raw"`
	}
	if len(f.Extraction.Metadata) != 0 {
		if err := json.Unmarshal(f.Extraction.Metadata, &value); err != nil {
			return 0, fmt.Errorf("%w: unreadable orientation metadata: %w", ErrInvalidMetadata, err)
		}
	}
	if value.MetadataError != "" {
		return 0, fmt.Errorf("%w: source orientation needs a successful metadata scan", ErrInvalidMetadata)
	}
	if f.Extraction.Format == "orf" && value.Raw != nil && value.Raw.SensorOrientation > 0 {
		value.Orientation = value.Raw.SensorOrientation
	}
	if value.Orientation == 0 && f.Extraction.Format != "orf" {
		return 1, nil
	}
	if value.Orientation < 1 || value.Orientation > 8 {
		return 0, fmt.Errorf("%w: source orientation is unknown", ErrInvalidMetadata)
	}
	return value.Orientation, nil
}

func extractionOrientation(extraction Extraction, orientation int) (Extraction, error) {
	var data map[string]json.RawMessage
	if err := json.Unmarshal(extraction.Metadata, &data); err != nil {
		return Extraction{}, err
	}
	if data == nil {
		data = make(map[string]json.RawMessage)
	}
	encoded := json.RawMessage(strconv.Itoa(orientation))
	data["orientation"] = encoded
	data["orientationAssumed"] = json.RawMessage("false")
	data["exifPresent"] = json.RawMessage("true")
	if raw := data["raw"]; len(raw) != 0 && string(raw) != "null" {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return Extraction{}, err
		}
		fields["sensorOrientation"], fields["orientation"] = encoded, encoded
		value, err := json.Marshal(fields)
		if err != nil {
			return Extraction{}, err
		}
		data["raw"] = value
	}
	var tags map[string]json.RawMessage
	if raw := data["tags"]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &tags); err != nil {
			return Extraction{}, err
		}
	}
	if tags == nil {
		tags = make(map[string]json.RawMessage)
	}
	tags["IFD0:Orientation"] = json.RawMessage("[" + strconv.Itoa(orientation) + "]")
	value, err := json.Marshal(tags)
	if err != nil {
		return Extraction{}, err
	}
	data["tags"] = value
	extraction.Metadata, err = json.Marshal(data)
	return extraction, err
}
func (s *Store) RotateFile(ctx context.Context, id ID, expected int64, sourceRevision string, clockwise bool) error {
	if expected < 1 || !canonicalHash(sourceRevision) {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFileAccess(ctx, tx, id); err != nil {
			return err
		}
		file, err := scanObserved(tx.QueryRowContext(ctx, "SELECT "+observedColumns+observedJoin+" WHERE f.id=? AND f.status IN ('present','offline')", id))
		if err != nil {
			return err
		}
		if ThumbnailSourceRevision(file) != sourceRevision {
			return ErrConflict
		}
		orientation, err := file.EffectiveOrientation()
		if err != nil {
			return err
		}
		next := [...]int{0, 6, 7, 8, 5, 2, 3, 4, 1}
		turns := 1
		if !clockwise {
			turns = 3
		}
		for range turns {
			orientation = next[orientation]
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", file.PhotoID, expected)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND representation_id=? AND field='orientation' AND source_kind='user' AND source_ref=? AND accepted=1`, file.PhotoID, file.RepresentationID, orientationRef); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,version_id,representation_id,field,value_json,source_kind,source_ref,source_revision,accepted)
			SELECT v.photo_id,v.id,r.id,'orientation',?,'user',?,?,1 FROM representations r JOIN photo_versions v ON v.id=r.version_id WHERE r.id=?`,
			strconv.Itoa(orientation), orientationRef, strconv.FormatInt(expected+1, 10), file.RepresentationID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE file_instances SET revision=revision+1 WHERE representation_id=? AND status!='retired'", file.RepresentationID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE ai_faces SET embedding=NULL WHERE analysis_id IN (
			SELECT id FROM ai_analyses WHERE representation_id=?)`, file.RepresentationID)
		return err
	})
}
