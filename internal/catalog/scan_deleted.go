package catalog

import (
	"context"
	"database/sql"
)

func (s *Store) DeletedDiscovery(ctx context.Context, e Discovery) (deleted bool, err error) {
	device, inode, birth := identityParts(e.Signature)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM file_observations o JOIN file_instances f ON f.id=o.file_id JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE p.deleted=1 AND (o.sha256=? OR (?!='0' AND o.device=? AND o.inode=? AND o.birth=?)))`, e.SHA256, birth, device, inode, birth).Scan(&deleted)
	})
	return
}
