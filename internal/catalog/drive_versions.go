package catalog

import (
	"context"
	"database/sql"
	"fmt"
)

// ReserveDriveRepresentation retains the normal recoverable native import
// journal while binding publication to a current, already existing edition.
func (s *Store) ReserveDriveRepresentation(ctx context.Context, root ID, description string, x Extraction, photo, version ID) (OperationFile, error) {
	if err := s.CheckDriveAuthority(ctx, "", 0); err != nil {
		return OperationFile{}, err
	}
	f, err := s.ReserveImport(ctx, root, description, x, &photo)
	if err != nil {
		return f, err
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT revision,number FROM photo_versions WHERE id=? AND photo_id=?", version, photo).Scan(&f.TargetVersionRevision, &f.VersionNumber)
	})
	f.TargetVersion = &version
	return f, err
}

func (s *Store) DriveRepresentationRole(ctx context.Context, file ID, expected int64, role string, position int, preferred bool) error {
	if !validDriveRole(role, position) {
		return fmt.Errorf("%w: invalid drive representation role %q or position %d", ErrInvariant, role, position)
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := driveOwner(ctx, tx); err != nil {
			return err
		}
		if err := checkClock(ctx, tx, expected); err != nil {
			return err
		}
		return driveRepresentationRole(ctx, tx, file, role, position, preferred)
	})
}

func validDriveRole(role string, position int) bool {
	return (role == "original" || role == "raw" || role == "rendered" || role == "preview") && position >= 0 && position <= 2147483447
}

func driveRepresentationRole(ctx context.Context, tx *sql.Tx, file ID, role string, position int, preferred bool) error {
	var rep, version, photo, root ID
	var revision int64
	if err := tx.QueryRowContext(ctx, `SELECT r.id,v.id,v.photo_id,f.root_id,a.revision FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN authorized_roots a ON a.root_id=f.root_id WHERE f.id=? AND f.status='present'`, file).Scan(&rep, &version, &photo, &root, &revision); err != nil {
		return err
	}
	if err := writeAuthority(ctx, tx, root, revision); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE representations SET role=?,revision=revision+1 WHERE id=?", role, rep); err != nil {
		return err
	}
	if position > 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET position=?,revision=revision+1 WHERE id=?", position, version); err != nil {
			return err
		}
	}
	if preferred {
		if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET preferred_representation_id=?,revision=revision+1 WHERE id=?", rep, version); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=?", photo)
	return err
}
