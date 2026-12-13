package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"piclib/internal/source"
)

const RecoveryCoolingOffSeconds = 2592000 // 30 days

type RecoverySummary struct {
	TrackedBytes, EligibleBytes, PurgedBytes, StagingReservedBytes, StagingCommittedBytes int64
}

type RecoveryItem struct {
	OperationID        string
	Ordinal            int
	OperationMode      string
	IsDuplicateCleanup bool
	RootID             ID
	RecoveryPath       string
	OriginalPath       string
	SHA256             string
	SizeBytes          int64
	RecoveredAt        int64
	AgeDays            int64
	Eligible30d        bool
	LiveKeeperCount    int
	RecoveredSignature source.Signature
}

func (s *Store) RecoverySummary(ctx context.Context) (out RecoverySummary, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := db.QueryRowContext(ctx, `SELECT
			coalesce(sum(CASE WHEN purged_at=0 THEN (CASE WHEN state IN ('retired','retiring') THEN coalesce(json_extract(recovered,'$.Size'),0) ELSE 0 END+coalesce(json_extract(undo_signature,'$.Size'),0)) ELSE 0 END),0),
			coalesce(sum(CASE WHEN purged_at=0 THEN (CASE WHEN state IN ('retired','retiring') AND recovered_at>0 AND recovered_at<=unixepoch()-2592000 THEN coalesce(json_extract(recovered,'$.Size'),0) ELSE 0 END+
				CASE WHEN undo_at>0 AND undo_at<=unixepoch()-2592000 THEN coalesce(json_extract(undo_signature,'$.Size'),0) ELSE 0 END) ELSE 0 END),0),
			coalesce(sum(CASE WHEN purged_at>0 THEN coalesce(json_extract(recovered,'$.Size'),0)+coalesce(json_extract(undo_signature,'$.Size'),0) ELSE 0 END),0)
			FROM operation_entries`).Scan(&out.TrackedBytes, &out.EligibleBytes, &out.PurgedBytes); err != nil {
			return err
		}
		return db.QueryRowContext(ctx, "SELECT coalesce(sum(bytes),0),coalesce(sum(offset),0) FROM upload_sessions WHERE state!='expired'").Scan(&out.StagingReservedBytes, &out.StagingCommittedBytes)
	})
	return
}

func scanRecoveryItemRow(ctx context.Context, db *sql.DB, opID string, ordinal int, mode, planJSON, recJSON string, recoveredAt, now int64) (RecoveryItem, bool, error) {
	var plan OperationPlan
	if err := json.Unmarshal([]byte(planJSON), &plan); err != nil {
		return RecoveryItem{}, false, err
	}
	if ordinal < 1 || ordinal > len(plan.Files) {
		return RecoveryItem{}, false, nil
	}
	var sig *source.Signature
	if err := json.Unmarshal([]byte(recJSON), &sig); err != nil || sig == nil {
		return RecoveryItem{}, false, err
	}
	f := plan.Files[ordinal-1]
	if f.SourceRoot == nil {
		return RecoveryItem{}, false, nil
	}
	var liveCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM file_instances f
		JOIN file_observations o ON o.file_id=f.id
		JOIN authorized_roots a ON a.root_id=f.root_id
		JOIN representations r ON r.id=f.representation_id
		JOIN photo_versions v ON v.id=r.version_id
		JOIN photos p ON p.id=v.photo_id
		WHERE o.sha256=? AND f.status='present' AND a.active=1 AND p.deleted=0`, f.SHA256).Scan(&liveCount); err != nil {
		return RecoveryItem{}, false, err
	}
	age := int64(0)
	if recoveredAt > 0 && now > recoveredAt {
		age = (now - recoveredAt) / 86400
	}
	eligible := recoveredAt > 0 && recoveredAt <= now-RecoveryCoolingOffSeconds
	opMode := mode
	if plan.Cleanup != nil {
		opMode = "exact-cleanup"
	}
	return RecoveryItem{
		OperationID:        opID,
		Ordinal:            ordinal,
		OperationMode:      opMode,
		IsDuplicateCleanup: plan.Cleanup != nil,
		RootID:             *f.SourceRoot,
		RecoveryPath:       f.Recovery,
		OriginalPath:       f.Source,
		SHA256:             f.SHA256,
		SizeBytes:          sig.Size,
		RecoveredAt:        recoveredAt,
		AgeDays:            age,
		Eligible30d:        eligible,
		LiveKeeperCount:    liveCount,
		RecoveredSignature: *sig,
	}, true, nil
}

func (s *Store) RecoveryItems(ctx context.Context, eligibleOnly bool, limit int) (out []RecoveryItem, err error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		return nil, ErrInvariant
	}
	out = []RecoveryItem{}
	now := time.Now().Unix()
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		where := "WHERE e.state IN ('retired','retiring') AND e.purged_at=0 AND e.recovered!='null'"
		args := []any{}
		if eligibleOnly {
			where += " AND e.recovered_at>0 AND e.recovered_at<=?"
			args = append(args, now-RecoveryCoolingOffSeconds)
		}
		args = append(args, limit)
		rows, err := db.QueryContext(ctx, `SELECT e.operation_id,e.ordinal,o.mode,o.plan,e.recovered,e.recovered_at
			FROM operation_entries e JOIN operations o ON o.id=e.operation_id
			`+where+` ORDER BY coalesce(json_extract(e.recovered,'$.Size'),0) DESC, e.recovered_at ASC, e.operation_id ASC, e.ordinal ASC LIMIT ?`, args...)
		if err != nil {
			return err
		}
		type rawRow struct {
			opID, mode, plan, rec string
			ordinal               int
			recoveredAt           int64
		}
		var raw []rawRow
		for rows.Next() {
			var r rawRow
			if err := rows.Scan(&r.opID, &r.ordinal, &r.mode, &r.plan, &r.rec, &r.recoveredAt); err != nil {
				rows.Close()
				return err
			}
			raw = append(raw, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, r := range raw {
			item, ok, err := scanRecoveryItemRow(ctx, db, r.opID, r.ordinal, r.mode, r.plan, r.rec, r.recoveredAt, now)
			if err != nil {
				return err
			}
			if ok {
				out = append(out, item)
			}
		}
		return nil
	})
	return
}

func (s *Store) RecoveryItem(ctx context.Context, opID string, ordinal int) (out RecoveryItem, err error) {
	if ordinal < 1 {
		return out, ErrInvariant
	}
	now := time.Now().Unix()
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var mode, plan, rec, state string
		var recoveredAt, purgedAt int64
		if err := db.QueryRowContext(ctx, `SELECT o.mode,o.plan,e.recovered,e.recovered_at,e.state,e.purged_at
			FROM operation_entries e JOIN operations o ON o.id=e.operation_id
			WHERE e.operation_id=? AND e.ordinal=?`, opID, ordinal).Scan(&mode, &plan, &rec, &recoveredAt, &state, &purgedAt); err != nil {
			return err
		}
		if purgedAt > 0 {
			return fmt.Errorf("%w: recovery item already purged", ErrConflict)
		}
		if (state != "retired" && state != "retiring") || rec == "null" {
			return fmt.Errorf("%w: operation entry has no retained recovery file", ErrConflict)
		}
		item, ok, err := scanRecoveryItemRow(ctx, db, opID, ordinal, mode, plan, rec, recoveredAt, now)
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvariant
		}
		out = item
		return nil
	})
	return
}

func (s *Store) LiveKeepersForHash(ctx context.Context, hash string) (out []ObservedFile, err error) {
	if !canonicalHash(hash) {
		return nil, ErrInvariant
	}
	out = []ObservedFile{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+observedColumns+observedJoin+" JOIN photos p ON p.id=v.photo_id JOIN authorized_roots a ON a.root_id=f.root_id WHERE o.sha256=? AND p.deleted=0 AND f.status='present' AND a.active=1 ORDER BY f.id LIMIT 20", hash)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			f, err := scanObserved(rows)
			if err != nil {
				return err
			}
			out = append(out, f)
		}
		return rows.Err()
	})
	return
}

func (s *Store) CheckRootWriteAuthority(ctx context.Context, rootID ID) (out AuthorizedRoot, err error) {
	out, err = s.AuthorizedRoot(ctx, rootID)
	if err != nil {
		return out, err
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		return writeAuthority(ctx, tx, out.ID, out.Revision)
	})
	return out, err
}

func (s *Store) MarkRecoveryPurged(ctx context.Context, opID string, ordinal int, purgeID, mode string, purgedAt int64) error {
	if mode != "trash" && mode != "unlink" || purgedAt <= 0 {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx,
			"UPDATE operation_entries SET purged_at=?,purge_mode=?,purge_operation_id=? WHERE operation_id=? AND ordinal=? AND purged_at=0 AND state IN ('retired','retiring')",
			purgedAt, mode, purgeID, opID, ordinal))
	})
}

func (s *Store) RecoveryPurgeRecord(ctx context.Context, id string) (requestHash, resultJSON string, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT request_hash,result_json FROM recovery_purges WHERE id=?", id).Scan(&requestHash, &resultJSON)
	})
	return
}

func (s *Store) SaveRecoveryPurge(ctx context.Context, id, requestHash, mode string, reclaimedBytes int64, purgedCount, failedCount int, resultJSON string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO recovery_purges(id,request_hash,mode,reclaimed_bytes,purged_count,failed_count,result_json) VALUES(?,?,?,?,?,?,?)",
			id, requestHash, mode, reclaimedBytes, purgedCount, failedCount, resultJSON)
		return err
	})
}

func (s *Store) UpdateClonedFileSignature(ctx context.Context, fileID ID, expectedRevision int64, sig source.Signature) error {
	sigJSON, err := json.Marshal(sig)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx,
			"UPDATE file_instances SET size_bytes=?,modified_ns=?,revision=revision+1 WHERE id=? AND revision=? AND status='present'",
			sig.Size, sig.Modified, fileID, expectedRevision)); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx,
			"UPDATE file_observations SET device=?,inode=?,birth=?,signature=? WHERE file_id=?",
			fmt.Sprintf("%d", sig.Identity.Device), fmt.Sprintf("%d", sig.Identity.Inode), fmt.Sprintf("%d", sig.Birth), string(sigJSON), fileID)); err != nil {
			return err
		}
		return nil
	})
}

func (s *Store) CloneDedupeRecord(ctx context.Context, id string) (requestHash, resultJSON string, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT request_hash,result_json FROM clone_dedupes WHERE id=?", id).Scan(&requestHash, &resultJSON)
	})
	return
}

func (s *Store) SaveCloneDedupe(ctx context.Context, id, requestHash string, reclaimedBytes int64, clonedCount, failedCount int, resultJSON string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO clone_dedupes(id,request_hash,reclaimed_bytes,cloned_count,failed_count,result_json) VALUES(?,?,?,?,?,?)",
			id, requestHash, reclaimedBytes, clonedCount, failedCount, resultJSON)
		return err
	})
}

func (s *Store) OperationEntryFailure(ctx context.Context, id string, ordinal int, detail string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE operation_entries SET error=? WHERE operation_id=? AND ordinal=?", detail, id, ordinal)
		return err
	})
}
