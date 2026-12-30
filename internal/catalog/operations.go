package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/source"
)

const OperationKind = "verified-publication-v1"

type OperationFile struct {
	MigrationResource      string `json:",omitempty"`
	SourceRoot             *ID    `json:",omitempty"`
	SourceRevision         int64
	Source                 string
	OriginalName           string
	Signature              source.Signature
	SHA256                 string
	Destination            string
	Temporary              string
	Recovery               string
	UndoRecovery           string
	SourceFile             *ID `json:",omitempty"`
	SourceFileRevision     int64
	File                   *ID `json:",omitempty"`
	Representation         *ID `json:",omitempty"`
	Photo                  *ID `json:",omitempty"`
	Version                *ID `json:",omitempty"`
	TargetPhoto            *ID `json:",omitempty"`
	TargetVersion          *ID `json:",omitempty"`
	TargetVersionRevision  int64
	TargetRevision         int64
	VersionNumber          int
	Extraction             Extraction
	Description            string
	Upload                 string
	Sidecar                bool
	PublishedFileRevision  int64
	PublishedPhoto         *ID `json:",omitempty"`
	PublishedPhotoRevision int64
	Reuse                  bool `json:",omitempty"`
	ReuseFile              *ID  `json:",omitempty"`
}
type OperationPlan struct {
	Migration          string           `json:",omitempty"`
	MigrationChecks    []MigrationCheck `json:",omitempty"`
	Destination        AuthorizedRoot
	Files              []OperationFile
	RetireSources      bool
	AllowUnmanagedMove bool `json:",omitempty"`
	CatalogRevision    int64
	Warnings           []string
	Cleanup            *CleanupGuard      `json:",omitempty"`
	Metadata           *MetadataSyncGuard `json:",omitempty"`
}
type Operation struct {
	ID, RequestHash, Mode, State, Error, CreatedAt, UpdatedAt string
	JobState                                                  string
	Processed, Total                                          int64
	Job                                                       *ID `json:",omitempty"`
	Plan                                                      OperationPlan
}
type OperationEntry struct {
	Ordinal                               int
	State, Error                          string
	Temporary, Published, Recovered, Undo *source.Signature
	RecoveredAt, UndoAt                   int64
	PurgedAt                              int64
	PurgeMode, PurgeOperationID           string
	Replacement, UndoReplacement          source.ReplacementState
}

func (s *Store) SetWriteAuthority(ctx context.Context, root ID, revision int64, active bool) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var current int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM authorized_roots WHERE root_id=? AND active=1", root).Scan(&current); err != nil {
			return err
		}
		if current != revision {
			return ErrConflict
		}
		if active {
			if err := managedRoot(ctx, tx, root); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO write_authorities VALUES(?,?,?) ON CONFLICT(root_id) DO UPDATE SET root_revision=excluded.root_revision,active=excluded.active`, root, revision, active)
		return err
	})
}

func writeAuthority(ctx context.Context, tx *sql.Tx, id ID, revision int64) error {
	if err := managedRoot(ctx, tx, id); err != nil {
		return err
	}
	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM authorized_roots a JOIN write_authorities w ON w.root_id=a.root_id WHERE a.root_id=? AND a.active=1 AND w.active=1 AND a.revision=? AND w.root_revision=a.revision)`, id, revision).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return fmt.Errorf("%w: explicit current write approval required for root %s", ErrInvariant, id)
	}
	return nil
}

func scanOperation(row scanner) (out Operation, err error) {
	var job sql.NullInt64
	var plan string
	err = row.Scan(&out.ID, &out.RequestHash, &job, &out.Mode, &out.State, &plan, &out.Error, &out.CreatedAt, &out.UpdatedAt, &out.JobState, &out.Processed, &out.Total)
	if err == nil {
		out.Job, err = optionalID(job)
	}
	if err == nil {
		err = json.Unmarshal([]byte(plan), &out.Plan)
	}
	return
}

const operationColumns = `id,request_hash,job_id,mode,state,plan,error,created_at,updated_at,
coalesce((SELECT state FROM jobs WHERE id=operations.job_id),''),
(SELECT count(*) FROM operation_entries e WHERE e.operation_id=operations.id AND CASE WHEN operations.mode='undo' THEN e.state='undone' ELSE e.state IN ('cataloged','retiring','retired') END),
(SELECT count(*) FROM operation_entries e WHERE e.operation_id=operations.id)`

func (s *Store) Operation(ctx context.Context, id string) (out Operation, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := resourceAccess(ctx, db, "operation", id); err != nil {
			return err
		}
		out, err = scanOperation(db.QueryRowContext(ctx, "SELECT "+operationColumns+" FROM operations WHERE id=?", id))
		if err == nil {
			err = requireOperationAccess(ctx, db, out)
		}
		return err
	})
	return
}

func (s *Store) Operations(ctx context.Context) (out []Operation, err error) {
	out = []Operation{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		filter := ""
		args := []any{}
		if a, ok := ContextAuthority(ctx); ok && a.Principal.Role != "owner" {
			filter = " WHERE id IN (SELECT resource_id FROM resource_actors WHERE kind='operation' AND actor_id=?)"
			args = append(args, a.Principal.ID)
		}
		rows, err := db.QueryContext(ctx, "SELECT "+operationColumns+" FROM operations"+filter+" ORDER BY created_at DESC,id DESC LIMIT 50", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			op, err := scanOperation(rows)
			if err != nil {
				return err
			}
			if err := requireOperationAccess(ctx, db, op); err != nil {
				if errors.Is(err, ErrNotFound) {
					continue
				}
				return err
			}
			out = append(out, op)
		}
		return rows.Err()
	})
	return
}

func validateOperation(op Operation) error {
	if id, err := uuid.Parse(op.ID); err != nil || id.String() != op.ID || !canonicalHash(op.RequestHash) {
		return ErrInvariant
	}
	if op.Mode != "copy" && op.Mode != "move" {
		return ErrInvariant
	}
	if op.Plan.Metadata != nil {
		if err := validateMetadataOperation(op); err != nil {
			return err
		}
	}
	if len(op.Plan.Files) < 1 || len(op.Plan.Files) > 20000 {
		return ErrInvariant
	}
	if op.Plan.Cleanup != nil {
		g := op.Plan.Cleanup
		if op.Mode != "move" {
			return ErrInvariant
		}
		if len(g.Items) > 0 {
			if len(g.Items) != len(op.Plan.Files) {
				return ErrInvariant
			}
		} else if len(op.Plan.Files) != 1 {
			return ErrInvariant
		}
		retiredIDs := map[ID]bool{}
		for _, f := range op.Plan.Files {
			if f.SourceFile == nil {
				return ErrInvariant
			}
			if retiredIDs[*f.SourceFile] {
				return fmt.Errorf("%w: a cleanup cannot retire one file twice", ErrInvariant)
			}
			retiredIDs[*f.SourceFile] = true
		}
		for i, f := range op.Plan.Files {
			keeper, keeperRoot, ok := g.KeeperFor(i, op.Plan.Destination)
			if !ok {
				return ErrInvariant
			}
			if source.SameObject(keeper.Signature, f.Signature) {
				return fmt.Errorf("%w: hard-linked locations need an independent keeper", ErrConflict)
			}
			if keeper.ID == *f.SourceFile || retiredIDs[keeper.ID] {
				return fmt.Errorf("%w: keeper cannot be retired in the same cleanup batch", ErrInvariant)
			}
			if g.AllowDifferentHash {
				if g.ByteCompare || keeper.RootID != keeperRoot.ID || keeper.RelativePath != f.Destination {
					return ErrInvariant
				}
			} else if keeper.SHA256 != f.SHA256 || keeper.SizeBytes != f.Signature.Size ||
				keeper.RootID != keeperRoot.ID || keeper.RelativePath != f.Destination {
				return ErrInvariant
			}
		}
	}
	destinations := map[string]bool{}
	sources := map[string]bool{}
	recoveries := map[string]bool{}
	for _, f := range op.Plan.Files {
		if f.Reuse && (op.Mode != "copy" || !f.Sidecar && (f.SourceFile == nil || f.ReuseFile == nil)) {
			return ErrInvariant
		}
		if !canonicalHash(f.SHA256) || f.Signature.Size < 0 || f.Signature.Size > source.MaxBytes {
			return ErrInvariant
		}
		for _, p := range []string{f.Source, f.Destination, f.Temporary, f.Recovery, f.UndoRecovery} {
			if err := source.Relative(p); err != nil {
				return errors.Join(ErrInvariant, err)
			}
		}
		if path.Dir(f.Destination) != path.Dir(f.Temporary) || f.SourceRoot == nil && f.Upload == "" || op.Mode == "move" && f.SourceRoot == nil {
			return ErrInvariant
		}
		if op.Plan.Cleanup == nil {
			key, err := pathKey(f.Destination, false, "NFC")
			if err != nil {
				return err
			}
			if destinations[key] {
				return fmt.Errorf("%w: duplicate publication destination", ErrInvariant)
			}
			destinations[key] = true
		} else if f.SourceRoot != nil {
			rkey, err := pathKey(f.Recovery, false, "NFC")
			if err != nil {
				return err
			}
			rkey = string(*f.SourceRoot) + ":" + rkey
			if recoveries[rkey] {
				return fmt.Errorf("%w: duplicate cleanup recovery path", ErrInvariant)
			}
			recoveries[rkey] = true
		}
		if op.Mode == "move" && f.SourceRoot != nil {
			key, err := pathKey(f.Source, false, "NFC")
			if err != nil {
				return err
			}
			key = string(*f.SourceRoot) + ":" + key
			if sources[key] {
				return fmt.Errorf("%w: a move cannot retire one source twice", ErrInvariant)
			}
			sources[key] = true
		}
	}
	return nil
}

func (s *Store) CreateOperation(ctx context.Context, op Operation, expected int64) (Operation, error) {
	if err := validateOperation(op); err != nil {
		return Operation{}, err
	}
	op.Plan.RetireSources = op.Mode == "move"
	op.Plan.CatalogRevision = expected
	err := s.writeTimeout(ctx, 30*time.Second, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireOperationAccess(ctx, tx, op); err != nil {
			return err
		}
		if err := claimResource(ctx, tx, "operation", op.ID); err != nil {
			return err
		}
		var prior string
		err := tx.QueryRowContext(ctx, "SELECT request_hash FROM operations WHERE id=?", op.ID).Scan(&prior)
		if err == nil {
			if prior != op.RequestHash {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := checkClock(ctx, tx, expected); err != nil {
			return err
		}
		if op.Plan.Migration != "" {
			if op.Plan.Migration != op.ID || op.Mode != "copy" {
				return ErrInvariant
			}
			if err := approveMigration(ctx, tx, op.ID); err != nil {
				return err
			}
		}
		if err := operationDestinationAuthority(ctx, tx, op); err != nil {
			return err
		}
		if op.Plan.Cleanup != nil {
			if err := checkCleanup(ctx, tx, op); err != nil {
				return err
			}
		}
		if op.Plan.Metadata != nil {
			if err := checkMetadataOperation(ctx, tx, op); err != nil {
				return err
			}
		}
		encoded, err := json.Marshal(op.Plan)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO operations(id,request_hash,mode,plan) VALUES(?,?,?,?)", op.ID, op.RequestHash, op.Mode, string(encoded)); err != nil {
			return err
		}
		for i, f := range op.Plan.Files {
			if f.SourceRoot != nil {
				var revision int64
				if err := tx.QueryRowContext(ctx, "SELECT revision FROM authorized_roots WHERE root_id=? AND active=1", *f.SourceRoot).Scan(&revision); err != nil {
					return err
				}
				if revision != f.SourceRevision {
					return ErrConflict
				}
				if op.Mode == "move" && !op.Plan.AllowUnmanagedMove {
					if err := writeAuthority(ctx, tx, *f.SourceRoot, revision); err != nil {
						return err
					}
				}
			}
			locks := []struct {
				root ID
				name string
			}{{op.Plan.Destination.ID, f.Destination}}
			if f.SourceRoot != nil {
				locks = append(locks, struct {
					root ID
					name string
				}{*f.SourceRoot, f.Source})
			}
			for _, lock := range locks {
				if err := noActiveScan(ctx, tx, lock.root); err != nil {
					return err
				}
				key, err := pathKey(lock.name, false, "NFC")
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "INSERT INTO mutation_locks VALUES(?,?,?) ON CONFLICT(root_id,path_key) DO NOTHING", lock.root, key, op.ID); err != nil {
					return err
				}
				var owner string
				if err := tx.QueryRowContext(ctx, "SELECT operation_id FROM mutation_locks WHERE root_id=? AND path_key=?", lock.root, key).Scan(&owner); err != nil {
					return err
				}
				if owner != op.ID {
					return ErrBusy
				}
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO operation_entries(operation_id,ordinal) VALUES(?,?)", op.ID, i+1); err != nil {
				return err
			}
		}
		sum := sha256.Sum256(encoded)
		job, err := createJob(ctx, tx, Job{Key: "operation:" + op.ID, Intent: hex.EncodeToString(sum[:]), Kind: OperationKind, Pool: "io", RootID: op.Plan.Destination.ID, RootRevision: op.Plan.Destination.Revision}, []JobItem{{Path: op.ID}})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE operations SET job_id=? WHERE id=?", job, op.ID)
		return err
	})
	if err != nil {
		return Operation{}, err
	}
	return s.Operation(ctx, op.ID)
}

func (s *Store) OperationEntries(ctx context.Context, id string) (out []OperationEntry, err error) {
	out = []OperationEntry{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT ordinal,state,temporary,published,recovered,undo_signature,error,recovered_at,undo_at,purged_at,purge_mode,purge_operation_id,replacement_state,undo_replacement_state FROM operation_entries WHERE operation_id=? ORDER BY ordinal", id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e OperationEntry
			var temp, pub, rec, undo string
			var replacement, undoReplacement string
			if err := rows.Scan(&e.Ordinal, &e.State, &temp, &pub, &rec, &undo, &e.Error, &e.RecoveredAt, &e.UndoAt, &e.PurgedAt, &e.PurgeMode, &e.PurgeOperationID, &replacement, &undoReplacement); err != nil {
				return err
			}
			for _, x := range []struct {
				data string
				dst  **source.Signature
			}{{temp, &e.Temporary}, {pub, &e.Published}, {rec, &e.Recovered}, {undo, &e.Undo}} {
				if err := json.Unmarshal([]byte(x.data), x.dst); err != nil {
					return err
				}
			}
			if err := json.Unmarshal([]byte(replacement), &e.Replacement); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(undoReplacement), &e.UndoReplacement); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return
}

func (s *Store) HasActiveMutationLock(ctx context.Context) (active bool, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM mutation_locks) OR EXISTS(SELECT 1 FROM jobs WHERE state='running')").Scan(&active)
	})
	return
}

func (s *Store) CheckOperation(ctx context.Context, op Operation) error {
	return s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		if err := requireOperationAccess(ctx, db, op); err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		var jobState string
		if err := tx.QueryRowContext(ctx, "SELECT j.state FROM operations o JOIN jobs j ON j.id=o.job_id WHERE o.id=?", op.ID).Scan(&jobState); err != nil {
			return err
		}
		if jobState == "cancel_requested" || jobState == "cancelled" {
			return context.Canceled
		}
		if err := operationDestinationAuthority(ctx, tx, op); err != nil {
			return err
		}
		type rootCheckKey struct {
			root     ID
			revision int64
		}
		checkedSources := map[rootCheckKey]bool{}
		for _, f := range op.Plan.Files {
			if f.SourceRoot != nil {
				k := rootCheckKey{root: *f.SourceRoot, revision: f.SourceRevision}
				if checkedSources[k] {
					continue
				}
				checkedSources[k] = true
				var revision int64
				if err := tx.QueryRowContext(ctx, "SELECT revision FROM authorized_roots WHERE root_id=? AND active=1", *f.SourceRoot).Scan(&revision); err != nil {
					return err
				}
				if revision != f.SourceRevision {
					return ErrConflict
				}
				if (op.Mode == "move" || op.Mode == "undo" && op.Plan.RetireSources) && !op.Plan.AllowUnmanagedMove {
					if err := writeAuthority(ctx, tx, *f.SourceRoot, revision); err != nil {
						return err
					}
				}
			}
		}
		if op.Plan.Metadata != nil && op.Mode != "undo" {
			var state string
			if err := tx.QueryRowContext(ctx, "SELECT state FROM operation_entries WHERE operation_id=? AND ordinal=1", op.ID).Scan(&state); err != nil {
				return err
			}
			if state != "cataloged" {
				if err := checkMetadataOperation(ctx, tx, op); err != nil {
					return err
				}
			}
		}
		if op.Plan.Cleanup != nil && op.Mode != "undo" {
			if err := checkClock(ctx, tx, op.Plan.CatalogRevision); err != nil {
				return err
			}
			if err := checkCleanup(ctx, tx, op); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}

func (s *Store) OperationCheckpoint(ctx context.Context, id string, ordinal int, state string, sig source.Signature) error {
	column := ""
	switch state {
	case "temporary", "verified":
		column = "temporary"
	case "published":
		column = "published"
	case "retire_verified", "restored":
		column = "recovered"
	case "undo_saved":
		column = "undo_signature"
	case "backup_temporary", "backup_verified":
		column = "recovered"
	default:
		return ErrInvariant
	}
	if state == "retire_verified" {
		state = "retiring"
	}
	encoded, err := json.Marshal(sig)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		stamp := ""
		if state == "retiring" {
			stamp = ",recovered_at=CASE WHEN recovered_at=0 THEN unixepoch() ELSE recovered_at END"
		}
		if state == "undo_saved" {
			stamp = ",undo_at=CASE WHEN undo_at=0 THEN unixepoch() ELSE undo_at END"
		}
		return changed(tx.ExecContext(ctx, "UPDATE operation_entries SET state=?,error='',"+column+"=?"+stamp+" WHERE operation_id=? AND ordinal=?", state, string(encoded), id, ordinal))
	})
}

func (s *Store) OperationStatus(ctx context.Context, id, state, detail string) error {
	if !text(detail, 4096) {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx, "UPDATE operations SET state=?,error=?,updated_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE id=?", state, detail, id)); err != nil {
			return err
		}
		if state == "completed" || state == "undone" {
			_, err := tx.ExecContext(ctx, "DELETE FROM mutation_locks WHERE operation_id=? AND NOT EXISTS(SELECT 1 FROM migration_runs WHERE id=? AND state='approved')", id, id)
			return err
		}
		return nil
	})
}

// CommitPublication associates the verified inode and durable checkpoint in one
// transaction. Recovery may repeat it; an already cataloged item is idempotent.
func (s *Store) CommitPublication(ctx context.Context, op Operation, ordinal int, sig source.Signature) (ID, error) {
	var file ID
	err := s.writeTimeout(ctx, 30*time.Second, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireOperationAccess(ctx, tx, op); err != nil {
			return err
		}
		f := op.Plan.Files[ordinal-1]
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT state FROM operation_entries WHERE operation_id=? AND ordinal=?", op.ID, ordinal).Scan(&state); err != nil {
			return err
		}
		if f.File != nil {
			file = *f.File
		}
		if state == "cataloged" || state == "retired" || state == "restored" {
			return nil
		}
		if state != "published" {
			return ErrConflict
		}
		if err := writeAuthority(ctx, tx, op.Plan.Destination.ID, op.Plan.Destination.Revision); err != nil {
			return err
		}
		if !f.Sidecar {
			var rep, photo, version ID
			private, err := inheritedPrivacy(ctx, tx, f.SHA256)
			if err != nil {
				return err
			}
			if private && !privateAccess(ctx) {
				return ErrNotFound
			}
			if f.SourceFile != nil {
				var revision int64
				if err := tx.QueryRowContext(ctx, "SELECT f.revision,f.representation_id,v.photo_id,v.id FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE f.id=? AND f.status='present' AND p.deleted=0", *f.SourceFile).Scan(&revision, &rep, &photo, &version); err != nil {
					return err
				}
				if revision != f.SourceFileRevision {
					return ErrConflict
				}
			} else {
				if f.Representation == nil || f.Photo == nil || f.Version == nil || f.File == nil {
					return ErrInvariant
				}
				rep, photo, version = *f.Representation, *f.Photo, *f.Version
				if f.TargetVersion != nil {
					if f.TargetPhoto == nil {
						return ErrInvariant
					}
					if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND deleted=0 AND revision=?", *f.TargetPhoto, f.TargetRevision)); err != nil {
						return err
					}
					if err := changed(tx.ExecContext(ctx, "UPDATE photo_versions SET revision=revision+1 WHERE id=? AND photo_id=? AND revision=?", *f.TargetVersion, *f.TargetPhoto, f.TargetVersionRevision)); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET preferred_representation_id=NULL WHERE id=?", version); err != nil {
						return err
					}
					if err := changed(tx.ExecContext(ctx, "UPDATE representations SET version_id=?,revision=revision+1 WHERE id=? AND version_id=?", *f.TargetVersion, rep, version)); err != nil {
						return err
					}
					photo, version = *f.TargetPhoto, *f.TargetVersion
				} else if f.TargetPhoto != nil {
					if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND deleted=0 AND revision=? AND next_version_number=?", *f.TargetPhoto, f.TargetRevision, f.VersionNumber)); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=NULL WHERE id=?", photo); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET photo_id=?,number=?,position=?,revision=revision+1 WHERE id=?", *f.TargetPhoto, f.VersionNumber, f.VersionNumber, version); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "INSERT INTO photo_id_aliases VALUES(?,?)", photo, *f.TargetPhoto); err != nil {
						return err
					}
					photo = *f.TargetPhoto
				} else if op.Plan.Migration != "" {
					if err := migrationPublication(ctx, tx, op, f); err != nil {
						return err
					}
				} else {
					if err := changed(tx.ExecContext(ctx, "UPDATE photos SET deleted=0,revision=revision+1 WHERE id=? AND deleted=1", photo)); err != nil {
						return err
					}
				}
			}
			if private {
				var previous bool
				if err := tx.QueryRowContext(ctx, "SELECT private FROM photos WHERE id=?", photo).Scan(&previous); err != nil {
					return err
				}
				if !previous {
					if _, err := tx.ExecContext(ctx, "UPDATE photos SET private=1,revision=revision+1 WHERE id=?", photo); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE library_info SET privacy_revision=privacy_revision+1 WHERE singleton=1"); err != nil {
						return err
					}
				}
			}
			key, err := rootPathKey(ctx, tx, op.Plan.Destination.ID, f.Destination)
			if err != nil {
				return err
			}
			if f.File == nil {
				file, err = allocate(ctx, tx, "file_instances", "INSERT INTO file_instances(representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(?,?,?,?,'present',?,?)", rep, op.Plan.Destination.ID, f.Destination, key, sig.Size, sig.Modified)
			} else {
				status := "present"
				if op.Plan.Migration != "" {
					status = "retired"
				}
				_, err = tx.ExecContext(ctx, "UPDATE file_instances SET relative_path=?,path_key=?,status=?,size_bytes=?,modified_ns=?,revision=revision+1 WHERE id=? AND status='retired'", f.Destination, key, status, sig.Size, sig.Modified, file)
			}
			if err != nil {
				return err
			}
			data, err := json.Marshal(sig)
			if err != nil {
				return err
			}
			extraction, err := json.Marshal(f.Extraction)
			if err != nil {
				return err
			}
			device, inode, birth := identityParts(sig)
			if _, err := tx.ExecContext(ctx, `INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction) VALUES(?,?,?,?,?,?,?,?)`, file, device, inode, birth, string(data), f.SHA256, ScanPipeline, string(extraction)); err != nil {
				return err
			}
			if err := putExtraction(ctx, tx, file, photo, version, rep, f.SHA256+":"+ScanPipeline, f.Extraction); err != nil {
				return err
			}
			filename := f.Source
			if f.OriginalName != "" {
				filename = f.OriginalName
			}
			if _, err := putFilenameDate(ctx, tx, file, photo, version, rep, filename); err != nil {
				return err
			}
			// Persist the allocated destination ID for conditional undo.
			op.Plan.Files[ordinal-1].File = &file
			op.Plan.Files[ordinal-1].PublishedPhoto = &photo
			if err := tx.QueryRowContext(ctx, "SELECT revision FROM file_instances WHERE id=?", file).Scan(&op.Plan.Files[ordinal-1].PublishedFileRevision); err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx, "SELECT revision FROM photos WHERE id=?", photo).Scan(&op.Plan.Files[ordinal-1].PublishedPhotoRevision); err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&op.Plan.CatalogRevision); err != nil {
				return err
			}
			plan, err := json.Marshal(op.Plan)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE operations SET plan=? WHERE id=?", string(plan), op.ID); err != nil {
				return err
			}
		}
		return changed(tx.ExecContext(ctx, "UPDATE operation_entries SET state='cataloged' WHERE operation_id=? AND ordinal=?", op.ID, ordinal))
	})
	return file, err
}

func (s *Store) RetireOperationSource(ctx context.Context, op Operation, ordinal int) error {
	f := op.Plan.Files[ordinal-1]
	return s.writeTimeout(ctx, 30*time.Second, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireOperationAccess(ctx, tx, op); err != nil {
			return err
		}
		if op.Plan.Cleanup != nil {
			if err := checkClock(ctx, tx, op.Plan.CatalogRevision); err != nil {
				return err
			}
			if err := checkCleanup(ctx, tx, op); err != nil {
				return err
			}
		}
		if f.SourceFile != nil {
			if err := changed(tx.ExecContext(ctx, "UPDATE file_instances SET status='retired',revision=revision+1 WHERE id=? AND revision=? AND status='present'", *f.SourceFile, f.SourceFileRevision)); err != nil {
				return err
			}
		}
		if err := operationClock(ctx, tx, op.ID); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE operation_entries SET state='retired' WHERE operation_id=? AND ordinal=?", op.ID, ordinal))
	})
}

func (s *Store) ReserveImport(ctx context.Context, destination ID, description string, x Extraction, target *ID) (OperationFile, error) {
	var f OperationFile
	if !text(description, 65536) || x.Width <= 0 || x.Height <= 0 {
		return f, ErrInvariant
	}
	f.Extraction = x
	f.Description = description
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := allocate(ctx, tx, "photos", "INSERT INTO photos(description,deleted) VALUES(?,1)", description)
		if err != nil {
			return err
		}
		v, err := allocate(ctx, tx, "photo_versions", "INSERT INTO photo_versions(photo_id,number,title,position) VALUES(?,1,'Imported original',1)", p)
		if err != nil {
			return err
		}
		role := "original"
		if x.Format == "orf" {
			role = "raw"
		}
		r, err := allocate(ctx, tx, "representations", "INSERT INTO representations(version_id,role,format,width,height) VALUES(?,?,?,?,?)", v, role, x.Format, x.Width, x.Height)
		if err != nil {
			return err
		}
		id, err := allocate(ctx, tx, "file_instances", "INSERT INTO file_instances(representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(?,?,?,?,'retired',0,0)", r, destination, "Reserved/"+string(r), "Reserved/"+string(r))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=? WHERE id=?", v, p); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET preferred_representation_id=? WHERE id=?", r, v); err != nil {
			return err
		}
		f.Photo = &p
		f.Version = &v
		f.Representation = &r
		f.File = &id
		f.VersionNumber = 1
		if target != nil {
			var next int
			if err := tx.QueryRowContext(ctx, "SELECT revision,next_version_number FROM photos WHERE id=? AND deleted=0", *target).Scan(&f.TargetRevision, &next); err != nil {
				return err
			}
			if next > 2147483447 {
				return ErrInvariant
			}
			f.TargetPhoto = target
			f.VersionNumber = next
		}
		return nil
	})
	return f, err
}

func (s *Store) ExactFiles(ctx context.Context, hash string) (out []ObservedFile, err error) {
	if !canonicalHash(hash) {
		return nil, ErrInvariant
	}
	out = []ObservedFile{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+observedColumns+observedJoin+" JOIN photos p ON p.id=v.photo_id WHERE o.sha256=? AND p.deleted=0 AND f.status='present' AND (p.private=0 OR ?) ORDER BY f.id LIMIT 20", hash, privateAccess(ctx))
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

func (s *Store) OperationForJob(ctx context.Context, job ID) (Operation, error) {
	var id string
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, "SELECT id FROM operations WHERE job_id=?", job).Scan(&id)
	})
	if err != nil {
		return Operation{}, err
	}
	return s.Operation(ctx, id)
}

func OperationTemporary(destination, id string, ordinal int) string {
	return path.Join(path.Dir(destination), ".piclib-copy-"+id+"-"+strconv.Itoa(ordinal))
}

func (s *Store) QueueOperationUndo(ctx context.Context, id string) (Operation, error) {
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		op, err := scanOperation(tx.QueryRowContext(ctx, "SELECT "+operationColumns+" FROM operations WHERE id=?", id))
		if err != nil {
			return err
		}
		if op.Mode == "undo" {
			return nil
		}
		if op.Plan.Migration != "" {
			return fmt.Errorf("%w: migration annotations and shared mappings require migration-aware rollback; generic file undo is disabled", ErrInvariant)
		}
		var purgedCount int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM operation_entries WHERE operation_id=? AND purged_at>0", id).Scan(&purgedCount); err != nil {
			return err
		}
		if purgedCount > 0 {
			return fmt.Errorf("%w: recovery files already purged; undo is no longer available", ErrConflict)
		}
		if err := checkClock(ctx, tx, op.Plan.CatalogRevision); err != nil {
			return err
		}
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT state FROM jobs WHERE id=?", *op.Job).Scan(&state); err != nil {
			return err
		}
		if state == "queued" || state == "running" || state == "interrupted" || state == "cancel_requested" {
			return ErrBusy
		}
		if err := operationDestinationAuthority(ctx, tx, op); err != nil {
			return err
		}
		for _, f := range op.Plan.Files {
			locks := []struct {
				root ID
				name string
			}{{op.Plan.Destination.ID, f.Destination}}
			if f.SourceRoot != nil {
				locks = append(locks, struct {
					root ID
					name string
				}{*f.SourceRoot, f.Source})
				if op.Plan.RetireSources && !op.Plan.AllowUnmanagedMove {
					if err := writeAuthority(ctx, tx, *f.SourceRoot, f.SourceRevision); err != nil {
						return err
					}
				}
			}
			for _, lock := range locks {
				if err := noActiveScan(ctx, tx, lock.root); err != nil {
					return err
				}
				key, err := pathKey(lock.name, false, "NFC")
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "INSERT INTO mutation_locks VALUES(?,?,?) ON CONFLICT(root_id,path_key) DO NOTHING", lock.root, key, id); err != nil {
					return err
				}
				var owner string
				if err := tx.QueryRowContext(ctx, "SELECT operation_id FROM mutation_locks WHERE root_id=? AND path_key=?", lock.root, key).Scan(&owner); err != nil {
					return err
				}
				if owner != id {
					return ErrBusy
				}
			}
		}
		job, err := createJob(ctx, tx, Job{Key: "undo:" + id, Intent: op.RequestHash, Kind: OperationKind, Pool: "io", RootID: op.Plan.Destination.ID, RootRevision: op.Plan.Destination.Revision}, []JobItem{{Path: id}})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE operations SET mode='undo',state='undo_queued',job_id=?,error='' WHERE id=?", job, id)
		return err
	})
	if err != nil {
		return Operation{}, err
	}
	return s.Operation(ctx, id)
}

func checkUndoAssociation(ctx context.Context, tx *sql.Tx, f OperationFile) error {
	if f.Sidecar || f.PublishedFileRevision == 0 {
		return nil
	}
	if f.File == nil || f.PublishedPhoto == nil {
		return ErrInvariant
	}
	var revision, photoRevision int64
	if err := tx.QueryRowContext(ctx, "SELECT f.revision,p.revision FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE f.id=? AND f.status='present' AND p.id=?", *f.File, *f.PublishedPhoto).Scan(&revision, &photoRevision); err != nil {
		return err
	}
	if revision != f.PublishedFileRevision || photoRevision != f.PublishedPhotoRevision {
		return ErrConflict
	}
	return nil
}

func (s *Store) CheckOperationUndoFile(ctx context.Context, op Operation, f OperationFile) error {
	return s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		if err := requireOperationAccess(ctx, db, op); err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if err := checkClock(ctx, tx, op.Plan.CatalogRevision); err != nil {
			return err
		}
		if err := checkUndoAssociation(ctx, tx, f); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (s *Store) CommitOperationUndo(ctx context.Context, op Operation, ordinal int, restored *source.Signature) error {
	f := op.Plan.Files[ordinal-1]
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireOperationAccess(ctx, tx, op); err != nil {
			return err
		}
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT state FROM operation_entries WHERE operation_id=? AND ordinal=?", op.ID, ordinal).Scan(&state); err != nil {
			return err
		}
		if state == "undone" {
			return nil
		}
		if err := checkClock(ctx, tx, op.Plan.CatalogRevision); err != nil {
			return err
		}
		if err := checkUndoAssociation(ctx, tx, f); err != nil {
			return err
		}
		if restored != nil && f.SourceFile != nil {
			if err := changed(tx.ExecContext(ctx, "UPDATE file_instances SET status='present',revision=revision+1,size_bytes=?,modified_ns=? WHERE id=? AND ((status='retired' AND revision=?) OR (status='present' AND revision=?))", restored.Size, restored.Modified, *f.SourceFile, f.SourceFileRevision+1, f.SourceFileRevision)); err != nil {
				return err
			}
			encoded, err := json.Marshal(restored)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE file_observations SET signature=? WHERE file_id=?", string(encoded), *f.SourceFile); err != nil {
				return err
			}
		}
		if f.PublishedFileRevision > 0 && !f.Sidecar {
			if err := changed(tx.ExecContext(ctx, "UPDATE file_instances SET status='retired',revision=revision+1 WHERE id=? AND revision=?", *f.File, f.PublishedFileRevision)); err != nil {
				return err
			}
			if f.SourceFile == nil {
				if f.TargetVersion != nil {
					if f.TargetPhoto == nil {
						return ErrInvariant
					}
					if _, err := tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=?", *f.TargetPhoto); err != nil {
						return err
					}
				} else if f.TargetPhoto == nil {
					if _, err := tx.ExecContext(ctx, "UPDATE photos SET deleted=1,revision=revision+1 WHERE id=?", *f.Photo); err != nil {
						return err
					}
				} else {
					if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE photo_versions SET photo_id=?,number=1,position=1,revision=revision+1 WHERE id=?", *f.Photo, *f.Version); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET photo_id=? WHERE version_id=?", *f.Photo, *f.Version); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "DELETE FROM photo_id_aliases WHERE alias_id=? AND photo_id=?", *f.Photo, *f.TargetPhoto); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=?", *f.TargetPhoto); err != nil {
						return err
					}
				}
			}
		}
		if err := operationClock(ctx, tx, op.ID); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE operation_entries SET state='undone' WHERE operation_id=? AND ordinal=?", op.ID, ordinal))
	})
}
