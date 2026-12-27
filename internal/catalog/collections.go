package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/source"
)

type CollectionScope struct {
	Staged                                                              bool
	ID, Namespace, Path, Type, Classifier, Evidence, Fingerprint, State string
	RootID, ScanJob                                                     ID
	RootRevision, Revision                                              int64
}

const collectionColumns = "id,namespace,relative_path,type,classifier,evidence,fingerprint,state,root_id,scan_job,root_revision,revision,EXISTS(SELECT 1 FROM archive_sessions WHERE archive_sessions.root_id=collection_scopes.root_id)"

func scanCollection(row scanner) (out CollectionScope, err error) {
	err = row.Scan(&out.ID, &out.Namespace, &out.Path, &out.Type, &out.Classifier, &out.Evidence, &out.Fingerprint, &out.State, &out.RootID, &out.ScanJob, &out.RootRevision, &out.Revision, &out.Staged)
	return
}

func (s *Store) Collection(ctx context.Context, id string) (out CollectionScope, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		out, err = scanCollection(db.QueryRowContext(ctx, "SELECT "+collectionColumns+" FROM collection_scopes WHERE id=?", id))
		return err
	})
	return
}

func (s *Store) Collections(ctx context.Context) (out []CollectionScope, err error) {
	out = []CollectionScope{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT c.id,c.namespace,c.relative_path,c.type,c.classifier,c.evidence,c.fingerprint,c.state,c.root_id,c.scan_job,c.root_revision,c.revision,
			EXISTS(SELECT 1 FROM archive_sessions WHERE archive_sessions.root_id=c.root_id)
			FROM collection_scopes c JOIN roots r ON r.id=c.root_id JOIN authorized_roots a ON a.root_id=c.root_id
			WHERE r.forgotten=0 AND a.active=1 ORDER BY c.root_id,c.relative_path LIMIT 1001`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			value, err := scanCollection(rows)
			if err != nil {
				return err
			}
			out = append(out, value)
		}
		if len(out) > 1000 {
			return fmt.Errorf("%w: collection listing exceeds 1000 boundaries; narrow authorized sources", ErrInvariant)
		}
		return rows.Err()
	})
	return
}

func (s *Store) ObserveCollection(ctx context.Context, run Scan, input source.Collection) error {
	if input.Classifier != source.CollectionClassifier || !canonicalHash(input.Fingerprint) || len(input.Evidence) > 64<<10 {
		return ErrInvariant
	}
	switch input.Type {
	case "ordinary", "photos", "iphoto", "aperture", "apple", "google_photos_takeout", "google_photos_takeout_zip", "ambiguous":
	default:
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var active bool
		if err := tx.QueryRowContext(ctx, "SELECT active=1 AND revision=? FROM authorized_roots WHERE root_id=?", run.RootRevision, run.RootID).Scan(&active); err != nil {
			return err
		}
		if !active {
			return ErrConflict
		}
		key := "."
		if input.Path != "" {
			var err error
			key, err = rootPathKey(ctx, tx, run.RootID, input.Path)
			if err != nil {
				return err
			}
		}
		var collision, overQuota bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM collection_scopes WHERE root_id=? AND path_key=? AND relative_path!=?), (SELECT count(*) FROM collection_scopes)>=1000 AND NOT EXISTS(SELECT 1 FROM collection_scopes WHERE root_id=? AND path_key=?)", run.RootID, key, input.Path, run.RootID, key).Scan(&collision, &overQuota); err != nil {
			return err
		}
		if collision || overQuota {
			return fmt.Errorf("%w: collection comparison collision or 1000-boundary quota exceeded", ErrInvariant)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE collection_scopes SET preview_snapshot='',preview_manifest='',preview_report='',preview_checks='[]',preview_selection='[]',preview_mode='' WHERE root_id=? AND path_key=? AND (fingerprint!=? OR root_revision!=? OR type!=? OR state='missing')`, run.RootID, key, input.Fingerprint, run.RootRevision, input.Type); err != nil {
			return err
		}
		var library string
		if err := tx.QueryRowContext(ctx, "SELECT uuid FROM library_info").Scan(&library); err != nil {
			return err
		}
		namespace := uuid.NewSHA1(uuid.NameSpaceOID, []byte(library+"\n"+string(run.RootID)+"\n"+key+"\n"+input.Type)).String()
		state := "unsupported"
		switch input.Type {
		case "ordinary":
			state = "ordinary"
		case "ambiguous":
			state = "ambiguous"
		case "google_photos_takeout", "google_photos_takeout_zip":
			state = "review_required"
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO collection_scopes(id,root_id,relative_path,path_key,type,namespace,classifier,evidence,fingerprint,root_revision,scan_job,scan_epoch,state) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(root_id,path_key) DO UPDATE SET relative_path=excluded.relative_path,type=excluded.type,namespace=excluded.namespace,classifier=excluded.classifier,evidence=excluded.evidence,fingerprint=excluded.fingerprint,root_revision=excluded.root_revision,scan_job=excluded.scan_job,scan_epoch=excluded.scan_epoch,state=CASE WHEN collection_scopes.state='reviewed' AND collection_scopes.reviewed_fingerprint=excluded.fingerprint AND collection_scopes.root_revision=excluded.root_revision AND collection_scopes.type=excluded.type THEN 'reviewed' ELSE excluded.state END,revision=collection_scopes.revision+1`, uuid.NewString(), run.RootID, input.Path, key, input.Type, namespace, input.Classifier, input.Evidence, input.Fingerprint, run.RootRevision, run.JobID, run.Epoch, state)
		return err
	})
}

func (s *Store) FinishCollectionInventory(ctx context.Context, run Scan) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE collection_scopes SET state='missing',reviewed_fingerprint='',revision=revision+1 WHERE root_id=? AND (scan_job!=? OR scan_epoch!=?) AND state!='missing'", run.RootID, run.JobID, run.Epoch)
		return err
	})
}

func (s *Store) ReviewCollection(ctx context.Context, id, fingerprint string, expected int64) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, `UPDATE collection_scopes SET state='reviewed',reviewed_fingerprint=fingerprint,revision=revision+1 WHERE id=? AND fingerprint=? AND revision=? AND type='google_photos_takeout' AND state IN ('review_required','reviewed') AND EXISTS(SELECT 1 FROM authorized_roots a WHERE a.root_id=collection_scopes.root_id AND a.active=1 AND a.revision=collection_scopes.root_revision)`, id, fingerprint, expected))
	})
}

func WithinCollection(name, prefix string) bool {
	return prefix == "" || name == prefix || strings.HasPrefix(name, prefix+"/")
}

type CollectionPreview struct {
	Snapshot, Manifest, Report, Mode string
	Checks                           []MigrationCheck
	Selection                        []string
}

func (s *Store) SaveCollectionPreview(ctx context.Context, scope CollectionScope, preview CollectionPreview) error {
	if !canonicalHash(preview.Snapshot) || preview.Mode != "reference" && preview.Mode != "managed" || len(preview.Manifest) > 768<<10 || len(preview.Report) > 2<<20 || !json.Valid([]byte(preview.Manifest)) || !json.Valid([]byte(preview.Report)) || len(preview.Checks) > 400 {
		return ErrInvariant
	}
	data, err := json.Marshal(preview.Checks)
	if err != nil {
		return err
	}
	selection, err := json.Marshal(preview.Selection)
	if err != nil || len(preview.Selection) > 100 {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, `UPDATE collection_scopes SET preview_snapshot=?,preview_manifest=?,preview_report=?,preview_checks=?,preview_selection=?,preview_mode=?,revision=revision+1 WHERE id=? AND revision=? AND fingerprint=? AND state='reviewed' AND EXISTS(SELECT 1 FROM authorized_roots a WHERE a.root_id=collection_scopes.root_id AND a.active=1 AND a.revision=collection_scopes.root_revision)`, preview.Snapshot, preview.Manifest, preview.Report, string(data), string(selection), preview.Mode, scope.ID, scope.Revision, scope.Fingerprint))
	})
}

func (s *Store) CollectionPreview(ctx context.Context, id string) (out CollectionPreview, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var data, selection string
		if err := db.QueryRowContext(ctx, `SELECT preview_snapshot,preview_manifest,preview_report,preview_checks,preview_selection,preview_mode FROM collection_scopes WHERE id=? AND state='reviewed' AND preview_snapshot!=''`, id).Scan(&out.Snapshot, &out.Manifest, &out.Report, &data, &selection, &out.Mode); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(selection), &out.Selection); err != nil {
			return err
		}
		return json.Unmarshal([]byte(data), &out.Checks)
	})
	return
}
