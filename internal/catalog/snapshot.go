package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/otuschhoff/piclib/internal/source"
	"github.com/otuschhoff/piclib/internal/storage"
)

type SnapshotUpload struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Bytes     int64            `json:"bytes"`
	SHA256    string           `json:"sha256"`
	Signature source.Signature `json:"signature"`
}
type SnapshotInventory struct {
	Info       Info             `json:"info"`
	HighWater  HighWater        `json:"highWater"`
	Uploads    []SnapshotUpload `json:"uploads"`
	Embeddings int64            `json:"embeddings"`
	Warnings   []string         `json:"warnings"`
}

// Snapshot holds the catalog writer gate through the companion-file callback.
// The caller must separately freeze upload writes and biometric key rotation.
// The callback must not call catalog methods.
func (s *Store) Snapshot(ctx context.Context, destination string, companions func(SnapshotInventory) error) (result error) {
	if !privateAccess(ctx) {
		return ErrForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	select {
	case s.queue <- struct{}{}:
		defer func() { <-s.queue }()
	default:
		return ErrBusy
	}
	select {
	case s.writers <- struct{}{}:
		defer func() { <-s.writers }()
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	if err := checkAuthority(ctx, s.db); err != nil {
		return err
	}
	var active int
	if err := s.db.QueryRowContext(ctx, `SELECT
	(SELECT count(*) FROM jobs WHERE state IN ('queued','running','cancel_requested','interrupted'))+
	(SELECT count(*) FROM upload_sessions WHERE state='receiving')`).Scan(&active); err != nil {
		return err
	}
	if active != 0 {
		return fmt.Errorf("%w: settle or cancel jobs and receiving uploads before snapshot", ErrConflict)
	}
	inventory := SnapshotInventory{Uploads: []SnapshotUpload{}, Warnings: []string{
		"Originals and external recovery files are not included. Back them up separately.",
		"Rebuildable thumbnail and preview cache files are excluded; they regenerate from available originals.",
		"Root read/write permissions and automatic jobs are disabled on restore until fresh approval.",
		"Older backups cannot reveal IDs published later; supply any newer retained high-water manifest before allocating new IDs.",
	}}
	var unsettled int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM operations WHERE state NOT IN ('completed','undone')").Scan(&unsettled); err != nil {
		return err
	}
	if unsettled > 0 {
		inventory.Warnings = append(inventory.Warnings, fmt.Sprintf("Contains %d unsettled recovery journals. Their external originals/temporary/recovery files require separate backup; restore retains a needs-review fence, never automatic execution.", unsettled))
	}
	if err := s.db.QueryRowContext(ctx, "SELECT uuid,timezone,revision,privacy_revision FROM library_info").Scan(&inventory.Info.UUID, &inventory.Info.Timezone, &inventory.Info.Revision, &inventory.Info.PrivacyRevision); err != nil {
		return err
	}
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&inventory.Info.SchemaVersion); err != nil {
		return err
	}
	for _, counter := range []struct {
		name  string
		value *int64
	}{
		{"photos", &inventory.HighWater.Photos}, {"photo_versions", &inventory.HighWater.Versions},
		{"representations", &inventory.HighWater.Representations}, {"file_instances", &inventory.HighWater.FileInstances},
		{"tags", &inventory.HighWater.Tags}, {"tag_history", &inventory.HighWater.TagHistory},
	} {
		if err := s.db.QueryRowContext(ctx, "SELECT max(coalesce((SELECT seq FROM sqlite_sequence WHERE name=?),0),coalesce(max(id),0)) FROM "+counter.name, counter.name).Scan(counter.value); err != nil {
			return err
		}
	}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM ai_faces WHERE embedding IS NOT NULL").Scan(&inventory.Embeddings); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,name,bytes,sha256,signature FROM upload_sessions WHERE state='complete' ORDER BY id")
	if err != nil {
		return err
	}
	for rows.Next() {
		var upload SnapshotUpload
		var encoded string
		if err := rows.Scan(&upload.ID, &upload.Name, &upload.Bytes, &upload.SHA256, &encoded); err != nil {
			return errors.Join(err, rows.Close())
		}
		if err := json.Unmarshal([]byte(encoded), &upload.Signature); err != nil {
			return errors.Join(err, rows.Close())
		}
		inventory.Uploads = append(inventory.Uploads, upload)
		if len(inventory.Uploads) > 1000 {
			return errors.Join(fmt.Errorf("snapshot upload inventory exceeds 1000 files; expire unused staging first"), rows.Close())
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if err := storage.Backup(ctx, s.db, destination); err != nil {
		return err
	}
	if err := scrubRemoteSnapshot(ctx, destination); err != nil {
		return err
	}
	if companions != nil {
		return companions(inventory)
	}
	return nil
}

// BackupSQLite creates an atomic online SQLite snapshot via VACUUM INTO (safe
// to run even while background Drive sync jobs are active), then scrubs
// ephemeral auth tokens and rebuildable cache/plan tables from the temporary
// copy so the backup stays lean and free of active session credentials.
func (s *Store) BackupSQLite(ctx context.Context, destination string) (result error) {
	if !filepath.IsAbs(destination) {
		return ErrInvariant
	}
	if err := s.readTimeout(ctx, 3*time.Minute, func(ctx context.Context, db *sql.DB) error {
		if err := driveOwner(ctx, db); err != nil {
			return err
		}
		_, err := db.ExecContext(ctx, "VACUUM INTO ?", destination)
		return err
	}); err != nil {
		_ = os.Remove(destination)
		return err
	}
	if err := PrepareSnapshotDatabase(ctx, destination, false); err != nil {
		_ = os.Remove(destination)
		return err
	}
	db, err := storage.Open(destination)
	if err != nil {
		_ = os.Remove(destination)
		return err
	}
	defer func() {
		result = errors.Join(result, db.Close())
		if result != nil {
			_ = os.Remove(destination)
		}
	}()
	for _, query := range []string{
		"DELETE FROM drive_records WHERE kind='plan'",
		"DELETE FROM map_cache",
		"VACUUM",
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	var busy, log, checkpointed int
	if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &checkpointed); err != nil {
		return err
	}
	return nil
}

func PrepareSnapshotDatabase(ctx context.Context, path string, biometrics bool) (result error) {
	db, err := storage.Open(path)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, db.Close()) }()
	if err := scrubRemoteCredentials(ctx, db); err != nil {
		return err
	}
	if err := scrubThumbnailSnapshot(ctx, db); err != nil {
		return err
	}
	if !biometrics {
		if _, err := db.ExecContext(ctx, "PRAGMA secure_delete=ON"); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, "UPDATE ai_faces SET embedding=NULL"); err != nil {
			return err
		}
	}
	if _, err := db.ExecContext(ctx, "UPDATE ai_config SET enabled=0,recognition=0,revision=revision+1"); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM"); err != nil {
		return err
	}
	var busy, log, checkpointed int
	if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &checkpointed); err != nil {
		return err
	}
	if busy != 0 || log != 0 {
		return fmt.Errorf("snapshot WAL checkpoint incomplete")
	}
	return nil
}

func (s *Store) PrepareRestoredSnapshot(ctx context.Context, water HighWater) error {
	if err := s.writeTimeout(ctx, projectionMaintenanceTimeout, func(ctx context.Context, tx *sql.Tx) error {
		for _, query := range []string{
			"DELETE FROM remote_sessions",
			"DELETE FROM access_tokens",
			"DELETE FROM remote_keys",
			"DELETE FROM statistics_files",
			"DELETE FROM statistics_snapshot",
			"UPDATE statistics_rebuild SET generation=0,job_id='',state='idle',actor_id=NULL,actor_revision=NULL,error=''",
			"UPDATE drive_records SET data=json_set(data,'$.enabled',json('false'),'$.connected',json('false'),'$.state','restored_requires_reconnect'),revision=revision+1",
			"UPDATE authorized_roots SET active=0,revision=revision+1",
			"UPDATE write_authorities SET active=0",
			"UPDATE principals SET disabled=1,revision=revision+1 WHERE id!=1",
			"UPDATE ai_config SET enabled=0,recognition=0,revision=revision+1",
			"UPDATE jobs SET state='cancelled',revision=revision+1 WHERE state IN ('queued','running','cancel_requested','interrupted')",
			"UPDATE job_items SET state='cancelled',lease='',sha256='',error_code='restored_requires_approval',retryable=0 WHERE state IN ('pending','running')",
			"DELETE FROM import_previews",
			"UPDATE operations SET state='needs_review',error='Restored checkpoint: original paths, root identities, recovery files and grants require fresh verification' WHERE state NOT IN ('completed','undone')",
			"UPDATE file_instances SET status='offline',revision=revision+1 WHERE status='present'",
		} {
			if _, err := tx.ExecContext(ctx, query); err != nil {
				return err
			}

		}
		return nil
	}); err != nil {
		return err
	}
	return s.ReconcileCounters(ctx, water)
}

// Sanitize only the copied database, including freed pages and its WAL.
func scrubRemoteSnapshot(ctx context.Context, path string) (result error) {
	db, err := storage.Open(path)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, db.Close()) }()
	if err := scrubRemoteCredentials(ctx, db); err != nil {
		return err
	}
	if err := scrubThumbnailSnapshot(ctx, db); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM"); err != nil {
		return err
	}
	var busy, log, checkpointed int
	if err := db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &checkpointed); err != nil {
		return err
	}
	if busy != 0 || log != 0 {
		return fmt.Errorf("credential scrub WAL checkpoint incomplete")
	}
	return nil
}

func scrubThumbnailSnapshot(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `DELETE FROM thumbnail_cache;
		DELETE FROM thumbnail_cache_legacy;
		DELETE FROM thumbnail_cache_deletions;`)
	return err
}

func scrubRemoteCredentials(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, "PRAGMA secure_delete=ON; DELETE FROM remote_sessions; DELETE FROM access_tokens; DELETE FROM remote_keys"); err != nil {
		return err
	}
	var statistics bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='statistics_snapshot' AND type='table')").Scan(&statistics); err != nil {
		return err
	}
	if statistics {
		if _, err := db.ExecContext(ctx, `DELETE FROM statistics_files; DELETE FROM statistics_snapshot;
			UPDATE statistics_rebuild SET generation=0,job_id='',state='idle',actor_id=NULL,actor_revision=NULL,error=''`); err != nil {
			return err
		}
	}
	var drive bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='drive_records' AND type='table')").Scan(&drive); err != nil {
		return err
	}
	if !drive {
		return nil
	}
	_, err := db.ExecContext(ctx, "UPDATE drive_records SET data=json_set(data,'$.enabled',json('false'),'$.connected',json('false'),'$.state','restored_requires_reconnect'),revision=revision+1")
	return err
}
