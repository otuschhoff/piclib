package catalog

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/otuschhoff/piclib/internal/source"
)

func (s *Store) MetadataReplacementCheckpoint(ctx context.Context, id string, undo bool, checkpoint source.ReplacementCheckpoint) error {
	switch checkpoint.Stage {
	case source.ReplacementBackupTemporary, source.ReplacementBackupVerified, source.ReplacementTemporary, source.ReplacementVerified, source.ReplacementPublished:
	default:
		return ErrInvariant
	}
	data, err := json.Marshal(checkpoint.State)
	if err != nil {
		return err
	}
	column := "replacement_state"
	state := checkpoint.Stage
	if undo {
		column = "undo_replacement_state"
		state = "undo_" + state
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx, "UPDATE operation_entries SET "+column+"=?,state=?,error='' WHERE operation_id=? AND ordinal=1", string(data), state, id)); err != nil {
			return err
		}
		if undo {
			return nil
		}
		temporary, err := json.Marshal(checkpoint.State.New)
		if err != nil {
			return err
		}
		recovery, err := json.Marshal(checkpoint.State.Recovery)
		if err != nil {
			return err
		}
		published, err := json.Marshal(checkpoint.State.Published)
		if err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE operation_entries SET temporary=?,recovered=?,published=? WHERE operation_id=? AND ordinal=1", string(temporary), string(recovery), string(published), id))
	})
}
