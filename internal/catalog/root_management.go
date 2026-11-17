package catalog

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var ErrUnmanaged = errors.New("unmanaged discovery is read-only; import into a managed directory first")
var ErrRootOverlap = errors.New("directories overlap; reconcile existing root registrations")

func checkRootOverlap(ctx context.Context, tx *sql.Tx, name string, sensitive bool) error {
	if err := checkDriveProtectedRoot(ctx, tx, name); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT path,case_sensitive FROM roots WHERE path!=? AND forgotten=0", name)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var other string
		var otherSensitive bool
		if err := rows.Scan(&other, &otherSensitive); err != nil {
			return err
		}
		a, b := norm.NFC.String(name), norm.NFC.String(other)
		if !sensitive || !otherSensitive {
			a, b = norm.NFC.String(cases.Fold().String(a)), norm.NFC.String(cases.Fold().String(b))
		}
		if a == b || strings.HasPrefix(a, b+string(filepath.Separator)) || strings.HasPrefix(b, a+string(filepath.Separator)) || a == string(filepath.Separator) || b == string(filepath.Separator) {
			return errors.Join(ErrInvariant, ErrRootOverlap)
		}
	}
	return rows.Err()
}

func (s *Store) ActiveScanJob(ctx context.Context, root ID) (out Job, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		out, err = scanJob(db.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM jobs j WHERE j.root_id=? AND j.kind=? AND j.state IN ('queued','running','interrupted') ORDER BY j.id DESC LIMIT 1", root, ScanKind))
		return err
	})
	return
}

func managedRoot(ctx context.Context, tx *sql.Tx, id ID) error {
	var managed bool
	var name string
	var sensitive bool
	if err := tx.QueryRowContext(ctx, "SELECT kind='managed' AND forgotten=0,path,case_sensitive FROM roots WHERE id=?", id).Scan(&managed, &name, &sensitive); err != nil {
		return err
	}
	if !managed {
		return errors.Join(ErrInvariant, ErrUnmanaged)
	}
	return checkRootOverlap(ctx, tx, name, sensitive)
}

func (s *Store) ConfigureRoot(ctx context.Context, id ID, revision int64, kind string, makeDefault bool) error {
	if kind != "managed" && kind != "reference" || makeDefault && kind != "managed" {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var current int64
		var oldKind, name string
		var sensitive bool
		if err := tx.QueryRowContext(ctx, "SELECT a.revision,r.kind,r.path,r.case_sensitive FROM roots r JOIN authorized_roots a ON a.root_id=r.id WHERE r.id=? AND a.active=1 AND r.forgotten=0", id).Scan(&current, &oldKind, &name, &sensitive); err != nil {
			return err
		}
		if current != revision {
			return ErrConflict
		}
		if err := checkDriveProtectedRoot(ctx, tx, name); err != nil {
			return err
		}
		if kind == "managed" {
			staged, err := archiveRoot(ctx, tx, id)
			if err != nil {
				return err
			}
			if staged {
				return ErrArchiveStage
			}
			if err := checkRootOverlap(ctx, tx, name, sensitive); err != nil {
				return err
			}
		}
		if oldKind != kind {
			if err := rootIdle(ctx, tx, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE roots SET kind=? WHERE id=?", kind, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE authorized_roots SET revision=revision+1 WHERE root_id=?", id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE write_authorities SET active=0 WHERE root_id=?", id); err != nil {
				return err
			}
		}
		if makeDefault {
			if _, err := tx.ExecContext(ctx, "UPDATE root_preferences SET managed_root=? WHERE singleton=1", id); err != nil {
				return err
			}
		} else if kind == "reference" {
			if _, err := tx.ExecContext(ctx, "UPDATE root_preferences SET managed_root=NULL WHERE managed_root=?", id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE catalog_clock SET revision=revision+1 WHERE singleton=1")
		return err
	})
}

func rootIdle(ctx context.Context, tx *sql.Tx, id ID) error {
	var busy bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mutation_locks WHERE root_id=?)
		OR EXISTS(SELECT 1 FROM jobs WHERE root_id=? AND state IN ('queued','running','interrupted','cancel_requested'))`, id, id).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrBusy
	}
	return nil
}

type RootSummary struct {
	Photos, Files, Bytes, Missing  int64
	LastScan, ScanState, ScanError string
	Default                        bool
}

func (s *Store) RootSummary(ctx context.Context, id ID) (out RootSummary, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := db.QueryRowContext(ctx, `SELECT count(DISTINCT v.photo_id),count(*),coalesce(sum(f.size_bytes),0),coalesce(sum(f.status!='present'),0)
			FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id
			JOIN photos p ON p.id=v.photo_id WHERE f.root_id=? AND f.status!='retired' AND p.deleted=0 AND (p.private=0 OR ?)`, id, privateAccess(ctx)).Scan(&out.Photos, &out.Files, &out.Bytes, &out.Missing); err != nil {
			return err
		}

		if err := db.QueryRowContext(ctx, `SELECT coalesce((SELECT strftime('%Y-%m-%dT%H:%M:%SZ',j.updated_ns/1000000000,'unixepoch') FROM jobs j JOIN scan_runs s ON s.job_id=j.id WHERE j.root_id=? AND s.state='completed' AND j.state='completed' ORDER BY j.id DESC LIMIT 1),''),
			coalesce((SELECT CASE WHEN j.state IN ('cancelled','failed','completed_with_errors') THEN j.state ELSE s.state END FROM scan_runs s JOIN jobs j ON j.id=s.job_id WHERE s.root_id=? ORDER BY s.job_id DESC LIMIT 1),''),
			coalesce((SELECT error_code FROM scan_runs WHERE root_id=? ORDER BY job_id DESC LIMIT 1),''),
			EXISTS(SELECT 1 FROM root_preferences WHERE managed_root=?)`, id, id, id, id).Scan(&out.LastScan, &out.ScanState, &out.ScanError, &out.Default); err != nil {
			return err
		}
		return nil
	})
	return
}

// ForgetDiscovery retires catalog instances, retaining annotations and recovery history.
func (s *Store) ForgetDiscovery(ctx context.Context, id ID, revision int64) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var valid bool
		if err := tx.QueryRowContext(ctx, "SELECT r.kind='reference' AND a.active=0 AND a.revision=? FROM roots r JOIN authorized_roots a ON a.root_id=r.id WHERE r.id=?", revision, id).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return ErrConflict
		}
		if err := rootIdle(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE file_instances SET status='retired',revision=revision+1 WHERE root_id=? AND status!='retired'", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE roots SET forgotten=1 WHERE id=?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE authorized_roots SET revision=revision+1 WHERE root_id=?", id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE catalog_clock SET revision=revision+1 WHERE singleton=1")
		return err
	})
}
