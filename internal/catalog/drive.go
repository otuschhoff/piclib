package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

const (
	MaxDriveFiles       = 50000
	MaxDriveRecordBytes = 128 << 20
)

// DriveRecord is bounded operational evidence, never provider credentials.
type DriveRecord struct {
	Kind, ID string
	Revision int64
	Data     json.RawMessage
}

func driveOwner(ctx context.Context, q principalQuery) error {
	a, ok := ContextAuthority(ctx)
	if !ok || a.Capability != AdminLibrary || !a.Principal.Allows(AdminLibrary) {
		return ErrForbidden
	}
	return checkAuthority(ctx, q)
}

func (s *Store) CheckDriveAuthority(ctx context.Context, root ID, revision int64) error {
	// Use a read-only transaction so high-frequency permit() checks across
	// parallel Drive upload workers never contend for SQLite's write lock.
	return s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { _ = rollback(tx) }()
		if err := driveOwner(ctx, tx); err != nil {
			return err
		}
		if root == "" {
			return nil
		}
		return writeAuthority(ctx, tx, root, revision)
	})
}

func (s *Store) DriveRecord(ctx context.Context, kind, id string) (out DriveRecord, err error) {
	err = s.readTimeout(ctx, 2*time.Minute, func(ctx context.Context, db *sql.DB) error {
		if err := driveOwner(ctx, db); err != nil {
			return err
		}
		var data string
		if err := db.QueryRowContext(ctx, "SELECT kind,id,revision,data FROM drive_records WHERE kind=? AND id=?", kind, id).Scan(&out.Kind, &out.ID, &out.Revision, &data); err != nil {
			return err
		}
		out.Data = json.RawMessage(data)
		return nil
	})
	return
}

func (s *Store) DriveRecords(ctx context.Context, kind string) (out []DriveRecord, err error) {
	out = []DriveRecord{}
	err = s.readTimeout(ctx, 2*time.Minute, func(ctx context.Context, db *sql.DB) error {
		if err := driveOwner(ctx, db); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT kind,id,revision,data FROM drive_records WHERE kind=? ORDER BY updated_ns ASC,id ASC LIMIT 201", kind)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r DriveRecord
			var data string
			if err := rows.Scan(&r.Kind, &r.ID, &r.Revision, &data); err != nil {
				return err
			}
			r.Data = json.RawMessage(data)
			out = append(out, r)
		}
		if len(out) > 200 {
			return ErrBusy
		}
		return rows.Err()
	})
	return
}

func (s *Store) SaveDriveRecord(ctx context.Context, r DriveRecord) (next int64, err error) {
	if r.Kind != "account" && r.Kind != "selection" && r.Kind != "plan" {
		return 0, fmt.Errorf("%w: invalid drive record kind %q", ErrInvariant, r.Kind)
	}
	if !text(r.ID, 128) || r.ID == "" {
		return 0, fmt.Errorf("%w: invalid drive %s record ID", ErrInvariant, r.Kind)
	}
	if len(r.Data) > MaxDriveRecordBytes {
		return 0, fmt.Errorf("%w: drive %s record exceeds %d MiB (%d bytes)", ErrInvariant, r.Kind, MaxDriveRecordBytes>>20, len(r.Data))
	}
	if !json.Valid(r.Data) {
		return 0, fmt.Errorf("%w: drive %s record is not valid JSON", ErrInvariant, r.Kind)
	}
	err = s.writeTimeout(ctx, 2*time.Minute, func(ctx context.Context, tx *sql.Tx) error {
		if err := driveOwner(ctx, tx); err != nil {
			return err
		}
		if r.Revision == 0 {
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM drive_records WHERE kind=?", r.Kind).Scan(&count); err != nil {
				return err
			}
			if count >= 200 {
				if r.Kind != "plan" {
					return ErrBusy
				}
				result, err := tx.ExecContext(ctx, `DELETE FROM drive_records WHERE kind='plan' AND id IN (
					SELECT id FROM drive_records WHERE kind='plan' AND
					(json_extract(data,'$.state') IN ('verified','superseded') OR
					 (json_extract(data,'$.state')='awaiting_review' AND json_type(data,'$.Approved') IN ('null')))
					ORDER BY updated_ns,id LIMIT 1)`)
				if err != nil {
					return err
				}
				n, err := result.RowsAffected()
				if err != nil {
					return err
				}
				if n != 1 {
					return ErrBusy
				}
			}
			if r.Kind == "plan" {
				// Prune old superseded/unapproved preview blobs (beyond the 5 most recent)
				// so large 7,000+ item plans don't bloat catalog.sqlite or stall WAL checkpoints.
				_, _ = tx.ExecContext(ctx, `DELETE FROM drive_records WHERE kind='plan' AND id NOT IN (
					SELECT id FROM drive_records WHERE kind='plan' ORDER BY updated_ns DESC,id DESC LIMIT 5
				) AND (json_extract(data,'$.state')='superseded' OR (json_extract(data,'$.state')='awaiting_review' AND json_type(data,'$.Approved') IN ('null')))`)
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO drive_records(kind,id,data,updated_ns) VALUES(?,?,?,?)", r.Kind, r.ID, string(r.Data), time.Now().UnixNano())
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE drive_records SET revision=revision+1,data=?,updated_ns=? WHERE kind=? AND id=? AND revision=?", string(r.Data), time.Now().UnixNano(), r.Kind, r.ID, r.Revision))
	})
	if err == nil {
		next = r.Revision + 1
	}
	return
}

// DriveFiles snapshots only cataloged, non-retired instances within this subtree.
func (s *Store) DriveFiles(ctx context.Context, root ID, prefix string) (out []PlanningFile, err error) {
	out = []PlanningFile{}
	err = s.readTimeout(ctx, 60*time.Second, func(ctx context.Context, db *sql.DB) error {
		if err := driveOwner(ctx, db); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, `SELECT p.id,v.id,r.id,f.id,v.number,p.private,p.description,f.relative_path,r.format,f.status,f.revision,coalesce(o.signature,'{}'),coalesce(o.sha256,'')
			FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id
			LEFT JOIN file_observations o ON o.file_id=f.id WHERE f.root_id=? AND f.status!='retired' AND p.deleted=0 ORDER BY f.id LIMIT 100001`, root)
		if err != nil {
			return err
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			n++
			if n > 100000 {
				return fmt.Errorf("%w: managed root exceeds 100000 files; choose a narrower subfolder", ErrInvariant)
			}
			f := PlanningFile{Root: root}
			var sig string
			if err := rows.Scan(&f.Photo, &f.Version, &f.Representation, &f.ID, &f.VersionNumber, &f.Private, &f.Description, &f.Path, &f.Format, &f.Status, &f.Revision, &sig, &f.SHA256); err != nil {
				return err
			}
			if prefix != "" && f.Path != prefix && !(len(f.Path) > len(prefix) && f.Path[:len(prefix)+1] == prefix+"/") {
				continue
			}
			if err := json.Unmarshal([]byte(sig), &f.Signature); err != nil {
				return err
			}
			out = append(out, f)
			if len(out) > MaxDriveFiles {
				return fmt.Errorf("%w: selected folder exceeds %d files for a single Drive selection; choose a narrower subfolder", ErrInvariant, MaxDriveFiles)
			}
		}
		return rows.Err()
	})
	return
}
