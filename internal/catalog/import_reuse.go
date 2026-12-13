package catalog

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/otuschhoff/piclib/internal/source"
)

func (s *Store) CommitReuse(ctx context.Context, op Operation, ordinal int, sig source.Signature) error {
	if ordinal < 1 || ordinal > len(op.Plan.Files) {
		return ErrInvariant
	}
	f := op.Plan.Files[ordinal-1]
	if !f.Reuse || op.Mode != "copy" {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireOperationAccess(ctx, tx, op); err != nil {
			return err
		}
		if err := writeAuthority(ctx, tx, op.Plan.Destination.ID, op.Plan.Destination.Revision); err != nil {
			return err
		}
		if !f.Sidecar {
			if f.ReuseFile == nil || f.SourceFile == nil {
				return ErrInvariant
			}
			var targetSignature, hash string
			var revision int64
			if err := tx.QueryRowContext(ctx, `SELECT o.signature,o.sha256,origin.revision FROM file_instances target
				JOIN file_observations o ON o.file_id=target.id JOIN file_instances origin ON origin.representation_id=target.representation_id
				JOIN representations r ON r.id=origin.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id
				WHERE target.id=? AND origin.id=? AND target.root_id=? AND target.relative_path=? AND target.status='present'
				AND origin.status='present' AND p.deleted=0`, *f.ReuseFile, *f.SourceFile, op.Plan.Destination.ID, f.Destination).Scan(&targetSignature, &hash, &revision); err != nil {
				return err
			}
			var expected source.Signature
			if err := json.Unmarshal([]byte(targetSignature), &expected); err != nil {
				return err
			}
			if revision != f.SourceFileRevision || hash != f.SHA256 || !source.Matches(sig, expected) {
				return ErrConflict
			}
		}
		encoded, err := json.Marshal(sig)
		if err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE operation_entries SET state='cataloged',published=?,error='' WHERE operation_id=? AND ordinal=?", string(encoded), op.ID, ordinal)); err != nil {
			return err
		}
		return operationClock(ctx, tx, op.ID)
	})
}
