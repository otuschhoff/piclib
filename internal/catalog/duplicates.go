package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type ExactGroup struct {
	SHA256        string
	Bytes, Copies int64
}

const exactGroupsQuery = `SELECT o.sha256,min(f.size_bytes),count(*)
	FROM file_observations o INDEXED BY observation_hash
	JOIN file_instances f ON f.id=o.file_id
	JOIN representations r ON r.id=f.representation_id
	JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id
	WHERE o.sha256>? AND f.status!='retired' AND p.deleted=0 AND (p.private=0 OR ?)
	GROUP BY o.sha256 HAVING count(*)>1 AND min(f.size_bytes)=max(f.size_bytes)
	ORDER BY o.sha256 LIMIT ?`

func (s *Store) ExactGroups(ctx context.Context, after string, limit int) (out []ExactGroup, err error) {
	if limit < 1 || limit > 50 || after != "" && !canonicalHash(after) {
		return nil, ErrInvariant
	}
	out = []ExactGroup{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, exactGroupsQuery, after, privateAccess(ctx), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var g ExactGroup
			if err := rows.Scan(&g.SHA256, &g.Bytes, &g.Copies); err != nil {
				return err
			}
			out = append(out, g)
		}
		return rows.Err()
	})
	return
}

type ExactMember struct {
	File          ObservedFile
	Version       ID
	Number        int
	Role          string
	Preferred     bool
	RawAvailable  bool
	MetadataCount int64
	Score         int64
	Reasons       []string
}

func (s *Store) ExactMembers(ctx context.Context, hash string, offset, limit int) (out []ExactMember, err error) {
	if !canonicalHash(hash) || offset < 0 || offset > 10000000 || limit < 1 || limit > 100 {
		return nil, ErrInvariant
	}
	out = []ExactMember{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT `+observedColumns+`,v.id,v.number,r.role,
			coalesce((p.preferred_version_id=v.id AND v.preferred_representation_id=r.id),0),
			EXISTS(SELECT 1 FROM representations rr JOIN photo_versions vv ON vv.id=rr.version_id JOIN file_instances rf ON rf.representation_id=rr.id WHERE vv.photo_id=p.id AND rr.role='raw' AND rf.status='present'),
			(SELECT count(DISTINCT field) FROM metadata_values m WHERE m.photo_id=p.id AND m.accepted=1),
			(CASE WHEN f.status='present' THEN 1000000 ELSE 0 END+
			 CASE WHEN coalesce(json_array_length(json_extract(o.extraction,'$.warnings')),0)>0 THEN -100000 ELSE 0 END+
			 CASE WHEN p.preferred_version_id=v.id AND v.preferred_representation_id=r.id THEN 10000 ELSE 0 END+
			 CASE WHEN EXISTS(SELECT 1 FROM representations rr JOIN photo_versions vv ON vv.id=rr.version_id JOIN file_instances rf ON rf.representation_id=rr.id WHERE vv.photo_id=p.id AND rr.role='raw' AND rf.status='present') THEN 1000 ELSE 0 END+
			 min((SELECT count(DISTINCT field) FROM metadata_values m WHERE m.photo_id=p.id AND m.accepted=1),999)) AS score
			`+observedJoin+` JOIN photos p ON p.id=v.photo_id
			WHERE o.sha256=? AND p.deleted=0 AND f.status!='retired' AND (p.private=0 OR ?)
			ORDER BY score DESC,f.id LIMIT ? OFFSET ?`, hash, privateAccess(ctx), limit, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m ExactMember
			var sig, data string
			f := &m.File
			if err := rows.Scan(&f.ID, &f.RepresentationID, &f.RootID, &f.RelativePath, &f.Status, &f.SizeBytes, &f.ModifiedNS, &f.Revision, &f.PhotoID, &sig, &f.SHA256, &f.Pipeline, &data, &f.Orientation, &m.Version, &m.Number, &m.Role, &m.Preferred, &m.RawAvailable, &m.MetadataCount, &m.Score); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(sig), &f.Signature); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(data), &f.Extraction); err != nil {
				return err
			}
			m.Reasons = []string{"Exact bytes have equal resolution; no visual score permits removal"}
			if f.Status == "present" {
				m.Reasons = append(m.Reasons, "Catalog reports file present; live bytes must still be verified")
			} else {
				m.Reasons = append(m.Reasons, "Unavailable file is not a cleanup keeper")
			}
			if m.Preferred {
				m.Reasons = append(m.Reasons, "User-preferred version and representation")
			}
			if m.RawAvailable {
				m.Reasons = append(m.Reasons, "Photo also has a catalog-present RAW file (live availability still needs verification)")
			}
			m.Reasons = append(m.Reasons, fmt.Sprintf("%d preserved accepted metadata fields (not proof of conflict-free completeness)", m.MetadataCount))
			if len(f.Extraction.Warnings) > 0 {
				m.Reasons = append(m.Reasons, "Extraction warnings: inspect before choosing")
			}
			out = append(out, m)
		}
		return rows.Err()
	})
	return
}

// MergeDuplicateMetadata copies explicitly selected values without erasing either
// photo's metadata history. The user override records the original value ID.
func (s *Store) MergeDuplicateMetadata(ctx context.Context, from, to ID, fromRevision, toRevision int64, ids []int64) error {
	if from == to || fromRevision <= 0 || toRevision <= 0 || len(ids) < 1 || len(ids) > 5 {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, from, to); err != nil {
			return err
		}
		var private bool
		if err := tx.QueryRowContext(ctx, "SELECT private FROM photos WHERE id=?", from).Scan(&private); err != nil {
			return err
		}
		if private {
			result, err := tx.ExecContext(ctx, "UPDATE photos SET private=1 WHERE id=? AND private=0", to)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count != 0 {
				if _, err := tx.ExecContext(ctx, "UPDATE library_info SET privacy_revision=privacy_revision+1 WHERE singleton=1"); err != nil {
					return err
				}
			}
		}
		var current int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM photos WHERE id=? AND deleted=0", from).Scan(&current); err != nil {
			return err
		}
		if current != fromRevision {
			return ErrConflict
		}
		var zone string
		if err := tx.QueryRowContext(ctx, "SELECT timezone FROM library_info WHERE singleton=1").Scan(&zone); err != nil {
			return err
		}
		seen := map[string]bool{}
		tagBefore, err := captureTagState(ctx, tx, nil, []ID{to})
		if err != nil {
			return err
		}
		priorTags, err := tagPhotoIDs(ctx, tx, to)
		if err != nil {
			return err
		}
		for _, id := range ids {
			var field, value, sourceRevision, sourceRef string
			if err := tx.QueryRowContext(ctx, `SELECT field,value_json,source_revision,source_ref
				FROM metadata_values WHERE id=? AND photo_id=? AND accepted=1`, id, from).
				Scan(&field, &value, &sourceRevision, &sourceRef); err != nil {
				return err
			}
			if value == "null" {
				return ErrInvalidMetadata
			}
			if seen[field] {
				return ErrInvariant
			}
			seen[field] = true
			var edit MetadataEdit
			switch field {
			case "description":
				var v string
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				markdown := sourceRef == overrideRef && strings.HasPrefix(sourceRevision, descriptionMarkdownRevision)
				if !markdown && !text(v, 2048) {
					return ErrInvalidMetadata
				}
				prior, revision, err := readPhotoDescription(ctx, tx, to)
				if err != nil {
					return err
				}
				if revision != toRevision {
					return ErrConflict
				}
				next := changeState{Text: v, Markdown: markdown}
				_, caption, err := renderDescription(next)
				if err != nil {
					return err
				}
				if err := writePhotoDescription(ctx, tx, to, revision+1, next, caption); err != nil {
					return err
				}
				if err := recordDescriptionChange(ctx, tx, to, revision+1, prior, next); err != nil {
					return err
				}
				continue
			case "tags":
				var v []string
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				edit.Tags = &v
			case "rating":
				var v int
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				edit.Rating = &v
			case "capture_date":
				var v DateInput
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				edit.Date = &v
			case "location":
				var v Location
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				edit.Location = &v
			default:
				return ErrInvariant
			}
			values, err := edit.values(zone)
			if err != nil {
				return errors.Join(ErrInvalidMetadata, err)
			}
			value = string(values[field])
			if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND version_id IS NULL AND representation_id IS NULL AND field=? AND source_kind='user' AND source_ref=? AND accepted=1`, to, field, overrideRef); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(?,?,?,'user',?,?,1)`, to, field, value, overrideRef, "duplicate-merge:"+string(from)+":"+strconv.FormatInt(id, 10)); err != nil {
				return err
			}
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", to, toRevision)); err != nil {
			return err
		}
		if seen["tags"] {
			return recordMetadataTagHistory(ctx, tx, to, tagBefore, priorTags, "replace")
		}
		return nil
	})
}
