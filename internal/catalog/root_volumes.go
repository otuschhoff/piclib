package catalog

import (
	"context"
	"database/sql"
	"log/slog"
	"strconv"

	"github.com/otuschhoff/piclib/internal/source"
)

func (s *Store) refreshRootVolumes(ctx context.Context) error {
	list, err := s.AuthorizedRoots(ctx)
	if err != nil {
		return err
	}
	for _, root := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !root.Active || root.Forgotten {
			continue
		}
		bound, err := root.Source.BindVolume()
		if err != nil {
			// Offline or changed roots remain unavailable; never adopt their current path.
			slog.Debug("retaining unavailable source binding", "root_id", root.ID, "code", source.Classify(err).Code)
			continue
		}
		if bound.Identity == root.Source.Identity && bound.VolumeUUID == root.Source.VolumeUUID {
			continue
		}
		if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
			return changed(tx.ExecContext(ctx, `UPDATE authorized_roots SET device=?,volume_uuid=?
WHERE root_id=? AND revision=? AND active=1 AND device=? AND inode=? AND volume_uuid=?`,
				strconv.FormatUint(bound.Identity.Device, 10), bound.VolumeUUID, root.ID, root.Revision,
				strconv.FormatUint(root.Source.Identity.Device, 10), strconv.FormatUint(root.Source.Identity.Inode, 10), root.Source.VolumeUUID))
		}); err != nil {
			return err
		}
	}
	return nil
}
