package catalog

import (
	"context"
	"database/sql"
)

type CleanupGuard struct {
	File        ObservedFile
	ByteCompare bool
}

func operationDestinationAuthority(ctx context.Context, tx *sql.Tx, op Operation) error {
	if op.Plan.Cleanup == nil {
		return writeAuthority(ctx, tx, op.Plan.Destination.ID, op.Plan.Destination.Revision)
	}
	var revision int64
	if err := tx.QueryRowContext(ctx, "SELECT revision FROM authorized_roots WHERE root_id=? AND active=1", op.Plan.Destination.ID).Scan(&revision); err != nil {
		return err
	}
	if revision != op.Plan.Destination.Revision {
		return ErrConflict
	}
	return nil
}

func checkCleanup(ctx context.Context, tx *sql.Tx, op Operation) error {
	g := op.Plan.Cleanup
	if g == nil {
		return ErrInvariant
	}
	var revision, size int64
	var hash string
	if err := tx.QueryRowContext(ctx, `SELECT f.revision,f.size_bytes,o.sha256 FROM file_instances f JOIN file_observations o ON o.file_id=f.id
		JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id
		WHERE f.id=? AND f.status='present' AND p.deleted=0`, g.File.ID).Scan(&revision, &size, &hash); err != nil {
		return err
	}
	if revision != g.File.Revision || size != g.File.SizeBytes || hash != g.File.SHA256 {
		return ErrConflict
	}
	return nil
}
