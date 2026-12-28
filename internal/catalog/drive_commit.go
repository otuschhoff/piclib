package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// CommitDriveVerification advances the common baseline and its verified journal
// atomically, fenced by current owner, account epoch and managed-root authority.
func (s *Store) CommitDriveVerification(ctx context.Context, account string, epoch int64, root ID, rootRevision int64, selection, plan DriveRecord) error {
	if selection.Kind != "selection" || plan.Kind != "plan" || selection.Revision < 1 || plan.Revision < 1 {
		return fmt.Errorf("%w: drive verification requires positive selection and plan revisions (selection=%d, plan=%d)", ErrInvariant, selection.Revision, plan.Revision)
	}
	for _, r := range []DriveRecord{selection, plan} {
		if r.ID == "" {
			return fmt.Errorf("%w: drive verification %s record missing ID", ErrInvariant, r.Kind)
		}
		if len(r.Data) > MaxDriveRecordBytes {
			return fmt.Errorf("%w: drive verification %s record exceeds %d MiB (%d bytes)", ErrInvariant, r.Kind, MaxDriveRecordBytes>>20, len(r.Data))
		}
		if !json.Valid(r.Data) {
			return fmt.Errorf("%w: drive verification %s record is not valid JSON", ErrInvariant, r.Kind)
		}
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := driveOwner(ctx, tx); err != nil {
			return err
		}
		if err := writeAuthority(ctx, tx, root, rootRevision); err != nil {
			return err
		}
		var active bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM drive_records WHERE kind='account' AND id='account' AND json_extract(data,'$.connected')=1 AND json_extract(data,'$.id')=? AND json_extract(data,'$.epoch')=?)`, account, epoch).Scan(&active); err != nil {
			return err
		}
		if !active {
			return ErrConflict
		}
		for _, r := range []DriveRecord{selection, plan} {
			if err := changed(tx.ExecContext(ctx, "UPDATE drive_records SET revision=revision+1,data=?,updated_ns=? WHERE kind=? AND id=? AND revision=?", string(r.Data), time.Now().UnixNano(), r.Kind, r.ID, r.Revision)); err != nil {
				return err
			}
		}
		return nil
	})
}
