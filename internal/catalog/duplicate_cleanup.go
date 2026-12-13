package catalog

import (
	"context"
	"database/sql"
)

type CleanupItem struct {
	File ObservedFile
	Root AuthorizedRoot
}

type CleanupGuard struct {
	File               ObservedFile  `json:",omitempty"`
	Items              []CleanupItem `json:",omitempty"`
	ByteCompare        bool
	AllowDifferentHash bool `json:",omitempty"`
}

func (g *CleanupGuard) KeeperFor(index int, fallbackRoot AuthorizedRoot) (ObservedFile, AuthorizedRoot, bool) {
	if g == nil {
		return ObservedFile{}, AuthorizedRoot{}, false
	}
	if len(g.Items) > 0 {
		if index < 0 || index >= len(g.Items) {
			return ObservedFile{}, AuthorizedRoot{}, false
		}
		return g.Items[index].File, g.Items[index].Root, true
	}
	if index == 0 && g.File.ID != "" {
		return g.File, fallbackRoot, true
	}
	return ObservedFile{}, AuthorizedRoot{}, false
}

func (g *CleanupGuard) keepers(fallbackRoot AuthorizedRoot) []CleanupItem {
	if g == nil {
		return nil
	}
	if len(g.Items) > 0 {
		return g.Items
	}
	if g.File.ID != "" {
		return []CleanupItem{{File: g.File, Root: fallbackRoot}}
	}
	return nil
}

func operationDestinationAuthority(ctx context.Context, tx *sql.Tx, op Operation) error {
	if op.Plan.Cleanup == nil {
		return writeAuthority(ctx, tx, op.Plan.Destination.ID, op.Plan.Destination.Revision)
	}
	checked := map[ID]int64{}
	for _, item := range op.Plan.Cleanup.keepers(op.Plan.Destination) {
		if prev, ok := checked[item.Root.ID]; ok {
			if prev != item.Root.Revision {
				return ErrConflict
			}
			continue
		}
		var revision int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM authorized_roots WHERE root_id=? AND active=1", item.Root.ID).Scan(&revision); err != nil {
			return err
		}
		if revision != item.Root.Revision {
			return ErrConflict
		}
		checked[item.Root.ID] = revision
	}
	if len(checked) == 0 {
		return ErrInvariant
	}
	return nil
}

func checkCleanup(ctx context.Context, tx *sql.Tx, op Operation) error {
	g := op.Plan.Cleanup
	if g == nil {
		return ErrInvariant
	}
	items := g.keepers(op.Plan.Destination)
	if len(items) == 0 {
		return ErrInvariant
	}
	checked := map[ID]bool{}
	for _, item := range items {
		if checked[item.File.ID] {
			continue
		}
		checked[item.File.ID] = true
		var revision, size int64
		var hash string
		if err := tx.QueryRowContext(ctx, `SELECT f.revision,f.size_bytes,o.sha256 FROM file_instances f JOIN file_observations o ON o.file_id=f.id
			JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id
			WHERE f.id=? AND f.status='present' AND p.deleted=0`, item.File.ID).Scan(&revision, &size, &hash); err != nil {
			return err
		}
		if revision != item.File.Revision || size != item.File.SizeBytes || hash != item.File.SHA256 {
			return ErrConflict
		}
	}
	return nil
}
