package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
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
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := driveOwner(ctx, tx); err != nil {
			return err
		}
		if root == "" {
			return nil
		}
		return writeAuthority(ctx, tx, root, revision)
	})
}

func (s *Store) DriveRecords(ctx context.Context, kind string) (out []DriveRecord, err error) {
	out = []DriveRecord{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := driveOwner(ctx, db); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT kind,id,revision,data FROM drive_records WHERE kind=? ORDER BY id LIMIT 201", kind)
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
	if (r.Kind != "account" && r.Kind != "selection" && r.Kind != "plan") || !text(r.ID, 128) || r.ID == "" || len(r.Data) > 4<<20 || !json.Valid(r.Data) {
		return 0, ErrInvariant
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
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
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := driveOwner(ctx, db); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, `SELECT p.id,v.id,r.id,f.id,v.number,p.description,f.relative_path,r.format,f.status,f.revision,coalesce(o.signature,'{}'),coalesce(o.sha256,'')
			FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id
			LEFT JOIN file_observations o ON o.file_id=f.id WHERE f.root_id=? AND f.status!='retired' AND p.deleted=0 ORDER BY f.id LIMIT 10001`, root)
		if err != nil {
			return err
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			n++
			if n > 10000 {
				return ErrBusy
			}
			f := PlanningFile{Root: root}
			var sig string
			if err := rows.Scan(&f.Photo, &f.Version, &f.Representation, &f.ID, &f.VersionNumber, &f.Description, &f.Path, &f.Format, &f.Status, &f.Revision, &sig, &f.SHA256); err != nil {
				return err
			}
			if prefix != "" && f.Path != prefix && !(len(f.Path) > len(prefix) && f.Path[:len(prefix)+1] == prefix+"/") {
				continue
			}
			if err := json.Unmarshal([]byte(sig), &f.Signature); err != nil {
				return err
			}
			out = append(out, f)
			if len(out) > 100 {
				return ErrBusy
			}
		}
		return rows.Err()
	})
	return
}
