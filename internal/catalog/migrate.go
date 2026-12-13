package catalog

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

const applicationID = 0x5049434c

var migrationNames = []string{"001_core.sql", "002_metadata.sql", "003_access.sql", "004_jobs.sql", "005_scans.sql", "006_pairing.sql", "007_edit_indexes.sql", "008_organization.sql", "009_operations.sql", "010_similarity.sql", "011_views_people.sql", "012_migrations.sql", "013_ai.sql", "014_metadata_sync.sql", "015_discovery.sql", "016_principals.sql", "017_remote_access.sql", "018_collections.sql", "019_takeout_archives.sql", "020_drive.sql", "021_statistics.sql", "022_statistics_auxiliary.sql", "023_statistics_similarity.sql", "024_tags.sql", "025_scan_settings.sql", "026_scan_worker_limit.sql", "027_stable_volume_identity.sql", "028_thumbnail_settings.sql", "029_durable_thumbnails.sql", "030_disk_thumbnails.sql", "031_photo_privacy.sql", "032_visitor_names.sql", "033_catalog_changes.sql", "034_catalog_change_stack.sql", "035_recovery_purge.sql", "036_similarity_clusters.sql", "037_clone_dedupe.sql"}

func checkIdentity(ctx context.Context, db *sql.DB) error {
	var application, version int
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&application); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if application == 0 && version == 0 {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
	}
	if application != applicationID || version < 1 || version > len(migrationNames) {
		return fmt.Errorf("unknown catalog identity/schema (application %x, version %d); refusing adoption or downgrade", application, version)
	}
	var uuid, zone string
	if err := db.QueryRowContext(ctx, "SELECT uuid,timezone FROM library_info WHERE singleton=1").Scan(&uuid, &zone); err != nil {
		return fmt.Errorf("missing library identity: %w", err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`).MatchString(uuid) {
		return fmt.Errorf("invalid library UUID")
	}
	if _, err := validateZone(zone); err != nil {
		return err
	}
	return nil
}

func migrate(ctx context.Context, db *sql.DB, names []string) error {
	if err := checkIdentity(ctx, db); err != nil {
		return err
	}
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(names) {
		return fmt.Errorf("catalog schema %d is newer than requested migration target", version)
	}
	for i := range version {
		data, err := migrationFiles.ReadFile("migrations/" + names[i])
		if err != nil {
			return err
		}
		var checksum string
		if err := db.QueryRowContext(ctx, "SELECT checksum FROM schema_migrations WHERE version=?", i+1).Scan(&checksum); err != nil {
			return fmt.Errorf("migration ledger %d: %w", i+1, err)
		}
		if checksum != fmt.Sprintf("%x", sha256.Sum256(data)) {
			return fmt.Errorf("migration %d checksum mismatch", i+1)
		}
	}
	if version > 0 {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&count); err != nil || count != version {
			return errors.Join(fmt.Errorf("migration ledger does not match schema version %d", version), err)
		}
	}
	for i := version; i < len(names); i++ {
		data, err := migrationFiles.ReadFile("migrations/" + names[i])
		if err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		err = applyMigration(ctx, tx, data, i+1)
		if err != nil {
			return errors.Join(fmt.Errorf("apply migration %d: %w", i+1, err), rollback(tx))
		}
		if err := tx.Commit(); err != nil {
			return errors.Join(err, rollback(tx))
		}
	}
	return nil
}

func applyMigration(ctx context.Context, tx *sql.Tx, data []byte, version int) error {
	if version == 1 {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY, checksum TEXT NOT NULL,
			applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
		) STRICT`); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, string(data)); err != nil {
		return err
	}
	if version == 1 {
		var bytes [16]byte
		rand.Read(bytes[:])
		bytes[6] = bytes[6]&0x0f | 0x40
		bytes[8] = bytes[8]&0x3f | 0x80
		uuid := fmt.Sprintf("%x-%x-%x-%x-%x", bytes[:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:])
		if _, err := tx.ExecContext(ctx, "INSERT INTO library_info(singleton,uuid) VALUES(1,?)", uuid); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations(version,checksum) VALUES(?,?)", version, fmt.Sprintf("%x", sha256.Sum256(data))); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "PRAGMA application_id="+strconv.Itoa(applicationID)+"; PRAGMA user_version="+strconv.Itoa(version))
	return err
}

func rollback(tx *sql.Tx) error {
	err := tx.Rollback()
	if errors.Is(err, sql.ErrTxDone) {
		return nil
	}
	return err
}
