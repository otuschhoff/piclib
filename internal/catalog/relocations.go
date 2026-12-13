package catalog

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/otuschhoff/piclib/internal/source"
)

// Keep each ready entry outside the indexed identity lookup. Reversing these
// joins rescans the ready inventory for every cataloged file.
// The uniqueness UNION keeps both UUID and legacy-device branches as index seeks.
const strongIdentityCandidates = `SELECT f.id,e.id FROM scan_entries e CROSS JOIN file_observations o
ON (coalesce(json_extract(o.signature,'$.VolumeUUID'),o.device)=coalesce(json_extract(e.signature,'$.VolumeUUID'),CAST(json_extract(e.signature,'$.Identity.Device') AS TEXT)) OR o.device=CAST(json_extract(e.signature,'$.Identity.Device') AS TEXT))
AND (json_extract(o.signature,'$.VolumeUUID') IS NULL OR json_extract(e.signature,'$.VolumeUUID') IS NULL OR json_extract(o.signature,'$.VolumeUUID')=json_extract(e.signature,'$.VolumeUUID'))
AND o.inode=CAST(json_extract(e.signature,'$.Identity.Inode') AS TEXT)
AND o.birth=CAST(json_extract(e.signature,'$.Birth') AS TEXT)
CROSS JOIN file_instances f ON f.id=o.file_id
CROSS JOIN representations r ON r.id=f.representation_id
CROSS JOIN photo_versions v ON v.id=r.version_id CROSS JOIN photos p ON p.id=v.photo_id
WHERE e.job_id=? AND e.epoch=? AND e.state='ready' AND e.kind='image'
AND p.deleted=0 AND o.birth!='0' AND f.root_id=? AND f.status!='retired' AND f.relative_path!=e.relative_path
AND (SELECT count(*) FROM file_observations other JOIN file_instances fi ON fi.id=other.file_id WHERE (coalesce(json_extract(other.signature,'$.VolumeUUID'),other.device)=coalesce(json_extract(o.signature,'$.VolumeUUID'),o.device) OR other.device=o.device) AND (json_extract(other.signature,'$.VolumeUUID') IS NULL OR json_extract(o.signature,'$.VolumeUUID') IS NULL OR json_extract(other.signature,'$.VolumeUUID')=json_extract(o.signature,'$.VolumeUUID')) AND other.inode=o.inode AND other.birth=o.birth AND fi.status!='retired')=1
AND (SELECT count(*) FROM (
SELECT other.id FROM scan_entries other
WHERE other.job_id=e.job_id AND other.epoch=e.epoch
AND coalesce(json_extract(other.signature,'$.VolumeUUID'),CAST(json_extract(other.signature,'$.Identity.Device') AS TEXT))=coalesce(json_extract(e.signature,'$.VolumeUUID'),CAST(json_extract(e.signature,'$.Identity.Device') AS TEXT))
AND json_extract(other.signature,'$.Identity.Inode')=json_extract(e.signature,'$.Identity.Inode') AND json_extract(other.signature,'$.Birth')=json_extract(e.signature,'$.Birth')
UNION
SELECT other.id FROM scan_entries other
WHERE other.job_id=e.job_id AND other.epoch=e.epoch
AND json_extract(other.signature,'$.Identity.Device')=json_extract(e.signature,'$.Identity.Device')
AND json_extract(other.signature,'$.Identity.Inode')=json_extract(e.signature,'$.Identity.Inode') AND json_extract(other.signature,'$.Birth')=json_extract(e.signature,'$.Birth')
AND (json_extract(other.signature,'$.VolumeUUID') IS NULL OR json_extract(e.signature,'$.VolumeUUID') IS NULL)
))=1`

func (s *Store) RelocateStrongIdentities(ctx context.Context, run Scan, verify func(string, source.Signature) error) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE scan_moves(file_id INTEGER PRIMARY KEY,entry_id INTEGER UNIQUE)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO scan_moves(file_id,entry_id) "+strongIdentityCandidates, run.JobID, run.Epoch, run.RootID); err != nil {
			return err
		}
		for {
			result, err := tx.ExecContext(ctx, `DELETE FROM scan_moves WHERE EXISTS(
SELECT 1 FROM scan_entries e JOIN file_instances occupant ON occupant.root_id=? AND occupant.path_key=e.path_key AND occupant.status!='retired'
WHERE e.id=scan_moves.entry_id AND occupant.id!=scan_moves.file_id AND occupant.id NOT IN(SELECT file_id FROM scan_moves))`, run.RootID)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count == 0 {
				break
			}
		}
		var active bool
		var revision int64
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT a.active,a.revision,j.state FROM authorized_roots a JOIN jobs j ON j.root_id=a.root_id WHERE j.id=?", run.JobID).Scan(&active, &revision, &state); err != nil {
			return err
		}
		if !active || revision != run.RootRevision || state != "running" {
			return ErrConflict
		}
		rows, err := tx.QueryContext(ctx, "SELECT e.relative_path,e.signature FROM scan_entries e JOIN scan_moves m ON m.entry_id=e.id")
		if err != nil {
			return err
		}
		for rows.Next() {
			var path, encoded string
			if err := rows.Scan(&path, &encoded); err != nil {
				rows.Close()
				return err
			}
			var signature source.Signature
			if err := json.Unmarshal([]byte(encoded), &signature); err != nil {
				rows.Close()
				return err
			}
			if err := ctx.Err(); err != nil {
				rows.Close()
				return err
			}
			if err := verify(path, signature); err != nil {
				rows.Close()
				return err
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE file_instances SET path_key='@piclib-relocation-'||id||char(0) WHERE id IN(SELECT file_id FROM scan_moves);
UPDATE file_instances SET relative_path=(SELECT e.relative_path FROM scan_entries e JOIN scan_moves m ON m.entry_id=e.id WHERE m.file_id=file_instances.id),
path_key=(SELECT e.path_key FROM scan_entries e JOIN scan_moves m ON m.entry_id=e.id WHERE m.file_id=file_instances.id),
status='present',revision=revision+1 WHERE id IN(SELECT file_id FROM scan_moves);
INSERT INTO scan_decisions(entry_id,action,file_id,evidence) SELECT entry_id,'identity_relocation',file_id,'same volume/inode/birth; verified inventory' FROM scan_moves;
DROP TABLE scan_moves;`); err != nil {
			return err
		}
		return nil
	})
}
