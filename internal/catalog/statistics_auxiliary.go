package catalog

import (
	"context"
	"database/sql"
	"errors"
	"path"
	"strconv"
	"strings"
)

type StatisticsAuxiliaryPath struct {
	Category, Path string
}
type StatisticsAuxiliaryRoot struct {
	Root                AuthorizedRoot
	Offline, Incomplete bool
	Paths               []StatisticsAuxiliaryPath
}

// StatisticsAuxiliaryInventory supplies only current managed read grants and
// bounded, catalog-derived artifact paths to an explicit owner rebuild. It
// never opens roots, guesses backup destinations, or grants new authority.
func (s *Store) StatisticsAuxiliaryInventory(ctx context.Context) (out []StatisticsAuxiliaryRoot, err error) {
	if err = statisticsOwner(ctx); err != nil {
		return
	}
	out = []StatisticsAuxiliaryRoot{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if e != nil {
			return e
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		rows, e := tx.QueryContext(ctx, `SELECT r.id,r.path,r.case_sensitive,a.device,a.inode,a.revision,
			EXISTS(SELECT 1 FROM file_instances f WHERE f.root_id=r.id AND f.status='offline') AND
			NOT EXISTS(SELECT 1 FROM file_instances f WHERE f.root_id=r.id AND f.status='present')
			FROM roots r JOIN authorized_roots a ON a.root_id=r.id WHERE r.kind='managed' AND r.forgotten=0 AND a.active=1 ORDER BY r.id LIMIT 101`)
		if e != nil {
			return e
		}
		for rows.Next() {
			var r StatisticsAuxiliaryRoot
			var device, inode string
			r.Root.Kind, r.Root.Active = "managed", true
			r.Paths = []StatisticsAuxiliaryPath{}
			if e = rows.Scan(&r.Root.ID, &r.Root.Source.Path, &r.Root.Source.CaseSensitive, &device, &inode, &r.Root.Revision, &r.Offline); e != nil {
				break
			}
			r.Root.Source.Identity.Device, e = strconv.ParseUint(device, 10, 64)
			if e != nil {
				break
			}
			r.Root.Source.Identity.Inode, e = strconv.ParseUint(inode, 10, 64)
			if e != nil {
				break
			}
			out = append(out, r)
		}
		if e = errors.Join(e, rows.Err(), rows.Close()); e != nil {
			return e
		}
		if len(out) > 100 {
			return ErrBusy
		}
		remaining := 10000
		for i := range out {
			r := &out[i]
			if r.Offline {
				continue
			}
			seen := map[string]bool{}
			add := func(category, name string) {
				if name == "" || seen[name] {
					return
				}
				if remaining == 0 {
					r.Incomplete = true
					return
				}
				seen[name] = true
				remaining--
				r.Paths = append(r.Paths, StatisticsAuxiliaryPath{category, name})
			}
			rows, e := tx.QueryContext(ctx, `SELECT f.relative_path FROM file_instances f JOIN representations rep ON rep.id=f.representation_id
				JOIN photo_versions v ON v.id=rep.version_id JOIN photos p ON p.id=v.photo_id
				WHERE f.root_id=? AND f.status='present' AND p.deleted=0 ORDER BY f.id LIMIT 10001`, r.Root.ID)
			if e != nil {
				return e
			}
			for rows.Next() {
				var name string
				if e = rows.Scan(&name); e != nil {
					break
				}
				add("sidecars", name+".xmp")
				add("sidecars", strings.TrimSuffix(name, path.Ext(name))+".xmp")
			}
			if e = errors.Join(e, rows.Err(), rows.Close()); e != nil {
				return e
			}
			rows, e = tx.QueryContext(ctx, `SELECT b.target FROM metadata_sync_baselines b JOIN file_instances f ON f.id=b.file_id WHERE f.root_id=? AND lower(b.target) LIKE '%.xmp' ORDER BY b.target LIMIT 10001`, r.Root.ID)
			if e != nil {
				return e
			}
			for rows.Next() {
				var name string
				if e = rows.Scan(&name); e != nil {
					break
				}
				add("sidecars", name)
			}
			if e = errors.Join(e, rows.Err(), rows.Close()); e != nil {
				return e
			}
			rows, e = tx.QueryContext(ctx, `SELECT
				coalesce(json_extract(f.value,'$.SourceRoot'),json_extract(o.plan,'$.Destination.ID')),
				json_extract(o.plan,'$.Destination.ID'),
				coalesce(json_extract(f.value,'$.Recovery'),''),
				coalesce(json_extract(f.value,'$.UndoRecovery'),''),
				coalesce(json_extract(f.value,'$.Temporary'),'')
				FROM operations o,json_each(o.plan,'$.Files') f
				WHERE json_extract(o.plan,'$.Destination.ID')=? OR json_extract(f.value,'$.SourceRoot')=? LIMIT 10001`, string(r.Root.ID), string(r.Root.ID))
			if e != nil {
				return e
			}
			for rows.Next() {
				var src, dest, recovery, undo, temporary string
				if e = rows.Scan(&src, &dest, &recovery, &undo, &temporary); e != nil {
					break
				}
				if src == string(r.Root.ID) {
					add("recovery", recovery)
				}
				if dest == string(r.Root.ID) {
					add("recovery", undo)
					add("staging", temporary)
				}
			}
			if e = errors.Join(e, rows.Err(), rows.Close()); e != nil {
				return e
			}
		}
		return tx.Commit()
	})
	return
}
