package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/otuschhoff/piclib/internal/source"
	"time"
)

type ImportPreview struct {
	ID, RequestHash   string
	Plan              OperationPlan
	Revision, Expires int64
}

func (s *Store) ImportDate(ctx context.Context, x Extraction, filename string) (DateValue, error) {
	var meta struct {
		Tags map[string]json.RawMessage `json:"tags"`
	}
	if err := json.Unmarshal(x.Metadata, &meta); err != nil {
		return DateValue{}, err
	}
	input, ok := exifCaptureDate(meta.Tags)
	kind := "embedded"
	if !ok {
		input, ok = filenameCaptureDate(filename)
		kind = "inferred"
	}
	if !ok {
		input = DateInput{Precision: "unknown"}
		kind = ""
	}
	info, err := s.Info(ctx)
	if err != nil {
		return DateValue{}, err
	}
	date, err := ResolveDate(input, info.Timezone)
	date.SourceKind = kind
	return date, err
}
func (s *Store) ImportPreview(ctx context.Context, id string) (out ImportPreview, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := resourceAccess(ctx, db, "preview", id); err != nil {
			return err
		}
		var plan string
		if err := db.QueryRowContext(ctx, "SELECT id,request_hash,plan,catalog_revision,expires FROM import_previews WHERE id=?", id).Scan(&out.ID, &out.RequestHash, &plan, &out.Revision, &out.Expires); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(plan), &out.Plan); err != nil {
			return err
		}
		return requireOperationAccess(ctx, db, Operation{Plan: out.Plan})
	})
	return
}
func (s *Store) SaveImportPreview(ctx context.Context, p ImportPreview) error {
	data, err := json.Marshal(p.Plan)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireOperationAccess(ctx, tx, Operation{Plan: p.Plan}); err != nil {
			return err
		}
		if err := claimResource(ctx, tx, "preview", p.ID); err != nil {
			return err
		}
		if err := checkClock(ctx, tx, p.Revision); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO import_previews VALUES(?,?,?,?,?)", p.ID, p.RequestHash, string(data), p.Revision, p.Expires)
		return err
	})
}

type Upload struct {
	ID, Name, SHA256, State string
	Bytes, Offset, Expires  int64
	Signature               *source.Signature
}

const uploadColumns = "id,name,sha256,state,bytes,offset,expires,signature"

func scanUpload(row scanner) (out Upload, err error) {
	var sig string
	err = row.Scan(&out.ID, &out.Name, &out.SHA256, &out.State, &out.Bytes, &out.Offset, &out.Expires, &sig)
	if err == nil {
		err = json.Unmarshal([]byte(sig), &out.Signature)
	}
	return
}
func (s *Store) Upload(ctx context.Context, id string) (out Upload, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := resourceAccess(ctx, db, "upload", id); err != nil {
			return err
		}
		out, err = scanUpload(db.QueryRowContext(ctx, "SELECT "+uploadColumns+" FROM upload_sessions WHERE id=?", id))
		return err
	})
	return
}
func (s *Store) CreateUpload(ctx context.Context, u Upload) error {
	if u.Bytes < 1 || u.Bytes > source.MaxBytes || !canonicalHash(u.SHA256) {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if a, ok := ContextAuthority(ctx); ok {
			var count, bytes int64
			if err := tx.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(u.bytes),0) FROM upload_sessions u JOIN resource_actors a ON a.kind='upload' AND a.resource_id=u.id WHERE a.actor_id=? AND u.state!='expired'", a.Principal.ID).Scan(&count, &bytes); err != nil {
				return err
			}
			if count >= 4 || bytes+u.Bytes > 8<<30 {
				return ErrBusy
			}
		}
		if err := claimResource(ctx, tx, "upload", u.ID); err != nil {
			return err
		}
		var bytes, count int64
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(sum(bytes),0),count(*) FROM upload_sessions WHERE state!='expired'").Scan(&bytes, &count); err != nil {
			return err
		}
		if bytes+u.Bytes > 16<<30 || count >= 16 {
			return ErrBusy
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO upload_sessions(id,name,bytes,sha256,expires) VALUES(?,?,?,?,?)", u.ID, u.Name, u.Bytes, u.SHA256, u.Expires)
		return err
	})
}
func (s *Store) AdvanceUpload(ctx context.Context, u Upload, next int64, sig source.Signature) error {
	if next < u.Offset || next > u.Bytes {
		return ErrInvariant
	}
	encoded, err := json.Marshal(sig)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := resourceAccess(ctx, tx, "upload", u.ID); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE upload_sessions SET offset=?,signature=? WHERE id=? AND offset=? AND state='receiving' AND expires>?", next, string(encoded), u.ID, u.Offset, time.Now().Unix()))
	})
}
func (s *Store) CompleteUpload(ctx context.Context, u Upload, hash string) error {
	if !canonicalHash(hash) || u.Offset != u.Bytes {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := resourceAccess(ctx, tx, "upload", u.ID); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE upload_sessions SET sha256=?,state='complete' WHERE id=? AND offset=bytes AND state='receiving' AND expires>?", hash, u.ID, time.Now().Unix()))
	})
}
func (s *Store) UploadReleasable(ctx context.Context, id string) error {
	return s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM operations o,json_each(o.plan,'$.Files') f WHERE json_extract(f.value,'$.Upload')=? AND o.state NOT IN ('completed','undone')`, id).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return ErrBusy
		}
		return nil
	})
}
func (s *Store) ExpireUpload(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := resourceAccess(ctx, tx, "upload", id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE upload_sessions SET state='expired' WHERE id=?", id)
		return err
	})
}
