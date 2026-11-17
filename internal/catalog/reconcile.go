package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

func (s *Store) IdentityCandidates(ctx context.Context, e Discovery) (result []ObservedFile, err error) {
	result = make([]ObservedFile, 0)
	device, inode, birth := identityParts(e.Signature)
	scope := device
	if e.Signature.VolumeUUID != "" {
		scope = e.Signature.VolumeUUID
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+observedColumns+observedJoin+" JOIN photos p ON p.id=v.photo_id WHERE p.deleted=0 AND (p.private=0 OR ?) AND (coalesce(json_extract(o.signature,'$.VolumeUUID'),o.device)=? OR o.device=?) AND (json_extract(o.signature,'$.VolumeUUID') IS NULL OR ?='' OR json_extract(o.signature,'$.VolumeUUID')=?) AND o.inode=? AND o.birth=? AND f.status!='retired' LIMIT 3", privateAccess(ctx), scope, device, e.Signature.VolumeUUID, e.Signature.VolumeUUID, inode, birth)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			f, err := scanObserved(rows)
			if err != nil {
				return err
			}
			result = append(result, f)
		}
		return rows.Err()
	})
	return
}
func (s *Store) HashCandidates(ctx context.Context, e Discovery) (result []ObservedFile, err error) {
	result = make([]ObservedFile, 0)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		// Bytes alone cannot identify a move between independently discovered roots.
		rows, err := db.QueryContext(ctx, "SELECT "+observedColumns+observedJoin+" JOIN photos p ON p.id=v.photo_id WHERE p.deleted=0 AND (p.private=0 OR ?) AND o.sha256=? AND f.status='missing' AND f.root_id=(SELECT root_id FROM scan_runs WHERE job_id=?) LIMIT 3", privateAccess(ctx), e.SHA256, e.JobID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			f, err := scanObserved(rows)
			if err != nil {
				return err
			}
			result = append(result, f)
		}
		return rows.Err()
	})
	return
}
func (s *Store) HashDiscoveryCount(ctx context.Context, run Scan, hash string) (count int, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT count(*) FROM scan_entries WHERE job_id=? AND epoch=? AND sha256=? AND kind='image'", run.JobID, run.Epoch, hash).Scan(&count)
	})
	return
}
func (s *Store) ReviewDiscovery(ctx context.Context, e Discovery, code string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE scan_entries SET state='review',error_code=?,revision=revision+1 WHERE id=? AND revision=?", code, e.ID, e.Revision))
	})
}
func putExtraction(ctx context.Context, tx *sql.Tx, file, photo, version, representation ID, hash string, x Extraction) error {
	if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND version_id=? AND representation_id=? AND source_kind='embedded' AND source_ref=?", photo, version, representation, "file:"+string(file)); err != nil {
		return err
	}
	var meta struct {
		Tags map[string]json.RawMessage `json:"tags"`
	}
	if len(x.Metadata) > 0 {
		if err := json.Unmarshal(x.Metadata, &meta); err != nil {
			return err
		}
	}
	insert := func(field string, value []byte, kind string) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,version_id,representation_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(?,?,?,?,?,?,?,?,1)`, photo, version, representation, field, string(value), kind, "file:"+string(file), hash)
		return err
	}
	for key, value := range meta.Tags {
		if len(key) > 250 || len(value) > 65536 {
			continue
		}
		if err := insert("exif."+key, value, "embedded"); err != nil {
			return err
		}
	}
	if date, ok := exifCaptureDate(meta.Tags); ok {
		data, err := json.Marshal(date)
		if err != nil {
			return err
		}
		if err := insert("capture_date", data, "embedded"); err != nil {
			return err
		}
	}
	if labels, ok := exifKeywords(meta.Tags); ok {
		data, err := json.Marshal(labels)
		if err != nil {
			return err
		}
		if err := insert("tags", data, "embedded"); err != nil {
			return err
		}
	}
	return nil
}

// CommitDiscovery allocates the entire graph, or changes the existing association,
// in the same transaction as the verified observation and discovery checkpoint.
func (s *Store) CommitDiscovery(ctx context.Context, e Discovery, target *ObservedFile, action string) (ID, error) {
	if e.State != "ready" && e.State != "review" {
		return "", ErrConflict
	}
	if !canonicalHash(e.SHA256) || e.Extraction.Width <= 0 || e.Extraction.Height <= 0 {
		return "", ErrInvariant
	}
	var result ID
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if target != nil {
			if err := requireFileAccess(ctx, tx, target.ID); err != nil {
				return err
			}
		}
		var runRoot ID
		var revision, grant int64
		var active bool
		var state string
		if err := tx.QueryRowContext(ctx, `SELECT s.root_id,s.root_revision,a.revision,a.active,j.state FROM scan_runs s JOIN authorized_roots a ON a.root_id=s.root_id JOIN jobs j ON j.id=s.job_id WHERE s.job_id=?`, e.JobID).Scan(&runRoot, &revision, &grant, &active, &state); err != nil {
			return err
		}
		if !active || revision != grant || state == "cancel_requested" || state == "cancelled" {
			return ErrConflict
		}
		var mutations int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM mutation_locks WHERE root_id=?", runRoot).Scan(&mutations); err != nil {
			return err
		}
		if mutations > 0 {
			return ErrBusy
		}
		key, err := rootPathKey(ctx, tx, runRoot, e.Path)
		if err != nil {
			return err
		}
		if err := requirePathAccess(ctx, tx, runRoot, e.Path); err != nil {
			return err
		}
		var photo, version, representation ID
		if target != nil {
			result = target.ID
			if err := changed(tx.ExecContext(ctx, "UPDATE file_instances SET root_id=?,relative_path=?,path_key=?,status='present',size_bytes=?,modified_ns=?,revision=revision+1 WHERE id=? AND revision=? AND status!='retired'", runRoot, e.Path, key, e.Signature.Size, e.Signature.Modified, target.ID, target.Revision)); err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx, "SELECT r.id,v.id,v.photo_id FROM representations r JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE r.id=? AND p.deleted=0", target.RepresentationID).Scan(&representation, &version, &photo); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE representations SET format=?,role=CASE WHEN ?='orf' THEN 'raw' ELSE 'original' END,width=?,height=?,revision=revision+1 WHERE id=?", e.Extraction.Format, e.Extraction.Format, e.Extraction.Width, e.Extraction.Height, representation); err != nil {
				return err
			}
		} else {
			if action == "new" {
				if _, err := tx.ExecContext(ctx, "UPDATE file_instances SET status='retired',revision=revision+1 WHERE root_id=? AND path_key=? AND status!='retired'", runRoot, key); err != nil {
					return err
				}
			}
			private, err := inheritedPrivacy(ctx, tx, e.SHA256)
			if err != nil {
				return err
			}
			if private && !privateAccess(ctx) {
				return ErrNotFound
			}
			photo, err = allocate(ctx, tx, "photos", "INSERT INTO photos(description,private) VALUES('',?)", private)
			if err != nil {
				return err
			}
			version, err = allocate(ctx, tx, "photo_versions", "INSERT INTO photo_versions(photo_id,number,title) VALUES(?,1,'Source original')", photo)
			if err != nil {
				return err
			}
			role := "original"
			if e.Extraction.Format == "orf" {
				role = "raw"
			}
			representation, err = allocate(ctx, tx, "representations", "INSERT INTO representations(version_id,role,format,width,height) VALUES(?,?,?,?,?)", version, role, e.Extraction.Format, e.Extraction.Width, e.Extraction.Height)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=? WHERE id=?", version, photo); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET preferred_representation_id=? WHERE id=?", representation, version); err != nil {
				return err
			}
			result, err = allocate(ctx, tx, "file_instances", "INSERT INTO file_instances(representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(?,?,?,?,'present',?,?)", representation, runRoot, e.Path, key, e.Signature.Size, e.Signature.Modified)
			if err != nil {
				return err
			}
		}
		signature, err := json.Marshal(e.Signature)
		if err != nil {
			return err
		}
		extraction, err := json.Marshal(e.Extraction)
		if err != nil {
			return err
		}
		device, inode, birth := identityParts(e.Signature)
		var previous, pipeline, previousExtraction string
		err = tx.QueryRowContext(ctx, "SELECT sha256,pipeline,extraction FROM file_observations WHERE file_id=?", result).Scan(&previous, &pipeline, &previousExtraction)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if previous != e.SHA256 || pipeline != ScanPipeline || previousExtraction != string(extraction) {
			if err := putExtraction(ctx, tx, result, photo, version, representation, e.SHA256+":"+ScanPipeline, e.Extraction); err != nil {
				return err
			}
			if target != nil {
				if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND deleted=0", photo)); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction) VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(file_id) DO UPDATE SET device=excluded.device,inode=excluded.inode,birth=excluded.birth,signature=excluded.signature,sha256=excluded.sha256,pipeline=excluded.pipeline,extraction=excluded.extraction`, result, device, inode, birth, string(signature), e.SHA256, ScanPipeline, string(extraction)); err != nil {
			return err
		}
		if _, err := putFilenameDate(ctx, tx, result, photo, version, representation, e.Path); err != nil {
			return err
		}
		next := "cataloged"
		if action == "unchanged" {
			next = "unchanged"
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE scan_entries SET state=?,file_id=?,error_code='',revision=revision+1 WHERE id=? AND revision=? AND state IN ('ready','review')", next, result, e.ID, e.Revision)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE scan_runs SET state='completed',revision=revision+1 WHERE job_id=? AND state='completed_with_errors' AND NOT EXISTS(SELECT 1 FROM scan_entries WHERE job_id=? AND epoch=scan_runs.epoch AND state IN('pending','ready','review','failed'))`, e.JobID, e.JobID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO scan_decisions(entry_id,action,file_id,evidence) VALUES(?,?,?,?)", e.ID, action, result, fmt.Sprintf("sha256=%s; birth=%s", e.SHA256, birth))
		return err
	})
	return result, err
}
