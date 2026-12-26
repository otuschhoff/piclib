package catalog

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/otuschhoff/piclib/internal/source"
)

type AuthorizedRoot struct {
	ID        ID `json:",omitempty"`
	Source    source.Root
	Revision  int64
	Active    bool
	Kind      string
	Forgotten bool
}

func (s *Store) AuthorizeRoot(ctx context.Context, root source.Root) (AuthorizedRoot, error) {
	var result AuthorizedRoot
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return authorizeRoot(ctx, tx, root, &result)
	})
	return result, err
}

func authorizeRoot(ctx context.Context, tx *sql.Tx, root source.Root, result *AuthorizedRoot) error {
	if !filepath.IsAbs(root.Path) || filepath.Clean(root.Path) != root.Path {
		return ErrInvariant
	}
	if err := checkRootOverlap(ctx, tx, root.Path, root.CaseSensitive); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO roots(path,kind,case_sensitive,normalization) VALUES(?,'reference',?,'NFC') ON CONFLICT(path) DO NOTHING", root.Path, root.CaseSensitive); err != nil {
		return err
	}
	var caseSensitive bool
	var normalization string
	if err := tx.QueryRowContext(ctx, "SELECT id,case_sensitive,normalization,kind,forgotten FROM roots WHERE path=?", root.Path).Scan(&result.ID, &caseSensitive, &normalization, &result.Kind, &result.Forgotten); err != nil {
		return err
	}
	if caseSensitive != root.CaseSensitive || normalization != "NFC" {
		return ErrConflict
	}
	var device, inode, volume string
	err := tx.QueryRowContext(ctx, "SELECT device,inode,volume_uuid,revision,active FROM authorized_roots WHERE root_id=?", result.ID).Scan(&device, &inode, &volume, &result.Revision, &result.Active)
	if err == nil && result.Active {
		if device != strconv.FormatUint(root.Identity.Device, 10) || inode != strconv.FormatUint(root.Identity.Inode, 10) || volume != "" && volume != root.VolumeUUID {
			return ErrConflict
		}
		result.Source = root
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO authorized_roots(root_id,device,inode,volume_uuid) VALUES(?,?,?,?)
			ON CONFLICT(root_id) DO UPDATE SET device=excluded.device,inode=excluded.inode,volume_uuid=excluded.volume_uuid,active=1,revision=authorized_roots.revision+1`, result.ID, strconv.FormatUint(root.Identity.Device, 10), strconv.FormatUint(root.Identity.Inode, 10), root.VolumeUUID)
	if err != nil {
		return err
	}
	result.Source = root
	result.Active = true
	result.Forgotten = false
	if _, err := tx.ExecContext(ctx, "UPDATE roots SET forgotten=0 WHERE id=?", result.ID); err != nil {
		return err
	}
	result.Revision++
	return nil
}

func roots(ctx context.Context, db *sql.DB) ([]AuthorizedRoot, error) {
	rows, err := db.QueryContext(ctx, "SELECT r.id,r.path,a.device,a.inode,a.revision,a.active,r.case_sensitive,r.kind,r.forgotten,a.volume_uuid FROM roots r JOIN authorized_roots a ON a.root_id=r.id ORDER BY r.id")
	if err != nil {
		return nil, err
	}
	result := make([]AuthorizedRoot, 0)
	for rows.Next() {
		var root AuthorizedRoot
		var device, inode string
		if err := rows.Scan(&root.ID, &root.Source.Path, &device, &inode, &root.Revision, &root.Active, &root.Source.CaseSensitive, &root.Kind, &root.Forgotten, &root.Source.VolumeUUID); err != nil {
			return nil, errors.Join(err, rows.Close())
		}

		root.Source.Identity.Device, err = strconv.ParseUint(device, 10, 64)
		if err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		root.Source.Identity.Inode, err = strconv.ParseUint(inode, 10, 64)
		if err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		result = append(result, root)
	}
	return result, errors.Join(rows.Err(), rows.Close())
}
func (s *Store) AuthorizedRoots(ctx context.Context) (result []AuthorizedRoot, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error { var err error; result, err = roots(ctx, db); return err })
	return
}
func (s *Store) AuthorizedRoot(ctx context.Context, id ID) (AuthorizedRoot, error) {
	list, err := s.AuthorizedRoots(ctx)
	if err != nil {
		return AuthorizedRoot{}, err
	}
	for _, root := range list {
		if root.ID == id {
			if err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
				return archiveGrantAccess(ctx, db, root)
			}); err != nil {
				return AuthorizedRoot{}, err
			}
			return root, nil
		}
	}
	return AuthorizedRoot{}, ErrNotFound
}
func (s *Store) RevokeRoot(ctx context.Context, id ID, revision int64) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx, "UPDATE authorized_roots SET active=0,revision=revision+1 WHERE root_id=? AND revision=? AND active=1", id, revision)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE jobs SET state='cancel_requested',revision=revision+1 WHERE root_id=? AND state IN ('queued','running','interrupted')", id); err != nil {
			return err
		}
		return settleAll(ctx, tx)
	})
}

type Job struct {
	ActorID                                      ID
	ActorName                                    string
	ID                                           ID
	Key, Intent, Kind, Pool                      string
	RootID                                       ID
	RootRevision                                 int64
	State                                        string
	Revision                                     int64
	CreatedNS, UpdatedNS                         int64
	Total, Completed, Failed, Cancelled, Running int
}
type JobItem struct {
	JobID         ID
	Ordinal       int
	Path          string
	Signature     source.Signature
	State         string
	Attempts      int
	RetryNS       int64
	Lease         string
	Bytes         int64
	SHA256, Error string
	Retryable     bool
}

const jobIdentityColumns = `j.id,j.request_key,j.intent,j.kind,j.pool,j.root_id,j.root_revision,j.state,j.revision,j.created_ns,j.updated_ns,`
const jobActorColumns = `(SELECT actor_id FROM job_actors WHERE job_id=j.id),
	coalesce((SELECT p.username FROM job_actors a JOIN principals p ON p.id=a.actor_id WHERE a.job_id=j.id),'')`
const jobColumns = jobIdentityColumns + `
	(SELECT count(*) FROM job_items WHERE job_id=j.id),
	(SELECT count(*) FROM job_items WHERE job_id=j.id AND state='completed'),
	(SELECT count(*) FROM job_items WHERE job_id=j.id AND state='failed'),
	(SELECT count(*) FROM job_items WHERE job_id=j.id AND state='cancelled'),
	(SELECT count(*) FROM job_items WHERE job_id=j.id AND state='running'),` + jobActorColumns

const publicJobItem = `NOT EXISTS(SELECT 1 FROM jobs pj JOIN file_instances pf ON pf.root_id=pj.root_id AND pf.relative_path=job_items.relative_path JOIN representations pr ON pr.id=pf.representation_id JOIN photo_versions pv ON pv.id=pr.version_id JOIN photos pp ON pp.id=pv.photo_id WHERE pj.id=job_items.job_id AND pp.private=1)`

func scopedJobColumns(ctx context.Context) string {
	if privateAccess(ctx) {
		return jobColumns
	}
	columns := jobIdentityColumns
	for _, state := range []string{"", "completed", "failed", "cancelled", "running"} {
		columns += "(SELECT count(*) FROM job_items WHERE job_id=j.id AND " + publicJobItem
		if state != "" {
			columns += " AND state='" + state + "'"
		}
		columns += "),"
	}
	return columns + jobActorColumns
}

type scanner interface{ Scan(...any) error }

func scanJob(row scanner) (job Job, err error) {
	var actor sql.NullInt64
	err = row.Scan(&job.ID, &job.Key, &job.Intent, &job.Kind, &job.Pool, &job.RootID, &job.RootRevision, &job.State, &job.Revision, &job.CreatedNS, &job.UpdatedNS, &job.Total, &job.Completed, &job.Failed, &job.Cancelled, &job.Running, &actor, &job.ActorName)
	if err == nil && actor.Valid {
		job.ActorID, err = EncodeID(actor.Int64)
	}
	return
}
func (s *Store) Job(ctx context.Context, id ID) (job Job, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requireJobPrivacy(ctx, db, id); err != nil {
			return err
		}
		var err error
		job, err = scanJob(db.QueryRowContext(ctx, "SELECT "+scopedJobColumns(ctx)+" FROM jobs j WHERE j.id=?", id))
		return err
	})
	return
}
func (s *Store) JobByKey(ctx context.Context, key string) (job Job, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		job, err = scanJob(db.QueryRowContext(ctx, "SELECT "+scopedJobColumns(ctx)+" FROM jobs j WHERE j.request_key=?", key))
		if err == nil {
			err = jobRequestAccess(ctx, db, job.ID)
		}
		if err == nil {
			err = requireJobPrivacy(ctx, db, job.ID)
		}
		return err
	})
	return
}
func (s *Store) Jobs(ctx context.Context, before ID, limit int) (result []Job, err error) {
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("invalid job page limit")
	}
	result = make([]Job, 0)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		for len(result) < limit {
			query := "SELECT " + scopedJobColumns(ctx) + " FROM jobs j"
			var args []any
			if before != "" {
				query += " WHERE j.id<?"
				args = append(args, before)
			}
			query += " ORDER BY j.id DESC LIMIT ?"
			args = append(args, limit)
			rows, err := db.QueryContext(ctx, query, args...)
			if err != nil {
				return err
			}
			var page []Job
			for rows.Next() {
				job, err := scanJob(rows)
				if err != nil {
					return errors.Join(err, rows.Close())
				}
				page = append(page, job)
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				return err
			}
			for _, job := range page {
				if err := requireJobPrivacy(ctx, db, job.ID); err != nil {
					if errors.Is(err, ErrNotFound) {
						continue
					}
					return err
				}
				result = append(result, job)
				if len(result) == limit {
					return nil
				}
			}
			if len(page) < limit {
				break
			}
			before = page[len(page)-1].ID
		}
		return nil
	})
	return
}
func (s *Store) CreateJob(ctx context.Context, job Job, items []JobItem) (ID, error) {
	if len(items) < 1 || len(items) > 200 || !text(job.Key, 128) || len(job.Key) < 8 || !text(job.Intent, 128) || !text(job.Kind, 64) {
		return "", fmt.Errorf("invalid job request")
	}
	var id ID
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		id, err = createJob(ctx, tx, job, items)
		return err
	})
	return id, err
}

func createJob(ctx context.Context, tx *sql.Tx, job Job, items []JobItem) (ID, error) {
	for _, item := range items {
		if err := requirePathAccess(ctx, tx, job.RootID, item.Path); err != nil {
			return "", err
		}
	}
	var id ID
	err := func() error {
		var intent string
		err := tx.QueryRowContext(ctx, "SELECT id,intent FROM jobs WHERE request_key=?", job.Key).Scan(&id, &intent)
		if err == nil {
			if err := jobRequestAccess(ctx, tx, id); err != nil {
				return err
			}
			if intent != job.Intent {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var active bool
		var rev int64
		if err := tx.QueryRowContext(ctx, "SELECT active,revision FROM authorized_roots WHERE root_id=?", job.RootID).Scan(&active, &rev); err != nil {
			return err
		}
		if !active || rev != job.RootRevision {
			return ErrConflict
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE state IN ('queued','running','cancel_requested','interrupted')").Scan(&count); err != nil {
			return err
		}
		if count >= 64 {
			return ErrBusy
		}
		if a, ok := ContextAuthority(ctx); ok {
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs j JOIN job_actors a ON a.job_id=j.id WHERE a.actor_id=? AND j.state IN ('queued','running','cancel_requested','interrupted')", a.Principal.ID).Scan(&count); err != nil {
				return err
			}
			if count >= 8 {
				return ErrBusy
			}
		}
		now := time.Now().UnixNano()
		id, err = allocate(ctx, tx, "jobs", "INSERT INTO jobs(request_key,intent,kind,pool,root_id,root_revision,state,created_ns,updated_ns) VALUES(?,?,?,?,?,?,'queued',?,?)", job.Key, job.Intent, job.Kind, job.Pool, job.RootID, job.RootRevision, now, now)
		if err != nil {
			return err
		}
		if a, ok := ContextAuthority(ctx); ok {
			if _, err := tx.ExecContext(ctx, "INSERT INTO job_actors VALUES(?,?,?,?,?)", id, a.Principal.ID, a.Principal.Revision, string(a.Capability), a.Action); err != nil {
				return err
			}
			if err := claimResource(ctx, tx, "job", string(id)); err != nil {
				return err
			}
		}
		for i, item := range items {
			if err := source.Relative(item.Path); err != nil {
				return err
			}
			data, err := json.Marshal(item.Signature)
			if err != nil {
				return err
			}
			state := "pending"
			if item.Error != "" {
				state = "failed"
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO job_items(job_id,ordinal,relative_path,signature,state,error_code,retryable) VALUES(?,?,?,?,?,?,?)", id, i+1, item.Path, string(data), state, item.Error, item.Retryable); err != nil {
				return err
			}
		}
		noteChange(ctx, ChangeJobs)
		return settle(ctx, tx, id)
	}()
	return id, err
}

const itemColumns = "job_id,ordinal,relative_path,signature,state,attempts,retry_ns,lease,bytes_done,sha256,error_code,retryable"

func scanItem(row scanner) (item JobItem, err error) {
	var signature string
	err = row.Scan(&item.JobID, &item.Ordinal, &item.Path, &signature, &item.State, &item.Attempts, &item.RetryNS, &item.Lease, &item.Bytes, &item.SHA256, &item.Error, &item.Retryable)
	if err == nil {
		err = json.Unmarshal([]byte(signature), &item.Signature)
	}
	return
}
func (s *Store) JobItems(ctx context.Context, id ID, after, limit int) (result []JobItem, err error) {
	if after < 0 || limit < 1 || limit > 200 {
		return nil, fmt.Errorf("invalid item page")
	}
	result = make([]JobItem, 0)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requireJobPrivacy(ctx, db, id); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT "+itemColumns+` FROM job_items WHERE job_id=? AND ordinal>? AND (? OR `+publicJobItem+`) ORDER BY ordinal LIMIT ?`, id, after, privateAccess(ctx), limit)
		if err != nil {
			return err
		}
		for rows.Next() {
			item, err := scanItem(rows)
			if err != nil {
				return errors.Join(err, rows.Close())
			}
			result = append(result, item)
		}
		return errors.Join(rows.Err(), rows.Close())
	})
	return
}

func settle(ctx context.Context, tx *sql.Tx, id ID) error {
	if _, err := tx.ExecContext(ctx, `UPDATE job_items SET state='cancelled',error_code='cancelled',lease=''
		WHERE job_id=? AND state='pending' AND (SELECT state FROM jobs WHERE id=?)='cancel_requested'`, id, id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE jobs SET state=CASE
		WHEN state='cancel_requested' THEN 'cancelled'
		WHEN NOT EXISTS(SELECT 1 FROM job_items WHERE job_id=jobs.id AND state!='completed') THEN 'completed'
		WHEN EXISTS(SELECT 1 FROM job_items WHERE job_id=jobs.id AND state='completed') THEN 'completed_with_errors'
		ELSE 'failed' END,revision=revision+1,updated_ns=?
		WHERE id=? AND NOT EXISTS(SELECT 1 FROM job_items WHERE job_id=jobs.id AND state IN ('pending','running'))`, time.Now().UnixNano(), id)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count > 0 {
		noteChange(ctx, ChangeJobs|ChangeThumbnailIdle)
	}
	_, err = tx.ExecContext(ctx, `UPDATE scan_runs SET state=(SELECT state FROM jobs WHERE id=?),error_code=coalesce((SELECT error_code FROM job_items WHERE job_id=? AND error_code!='' ORDER BY ordinal LIMIT 1),''),revision=revision+1
WHERE job_id=? AND state IN('queued','inventory','processing','reconciling','interrupted') AND (SELECT state FROM jobs WHERE id=?) IN('failed','cancelled')`, id, id, id, id)
	return err
}
func settleAll(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM jobs WHERE state IN ('queued','running','cancel_requested','interrupted')")
	if err != nil {
		return err
	}
	var ids []ID
	for rows.Next() {
		var id ID
		if err := rows.Scan(&id); err != nil {
			return errors.Join(err, rows.Close())
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		if err := settle(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) RecoverJobs(ctx context.Context) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE job_items SET state=CASE WHEN (SELECT state FROM jobs WHERE id=job_id)='cancel_requested' THEN 'cancelled' ELSE 'pending' END,
			lease='',bytes_done=0,sha256='',attempts=max(0,attempts-1),error_code='interrupted' WHERE state='running'`)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil {
			return err
		} else if count > 0 {
			noteChange(ctx, ChangeJobs|ChangeThumbnailIdle)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE jobs SET state='interrupted',revision=revision+1,updated_ns=? WHERE state='running'", time.Now().UnixNano()); err != nil {
			return err
		}
		return settleAll(ctx, tx)
	})
}
func (s *Store) ClaimJobItem(ctx context.Context, kind, pool string) (job Job, item JobItem, err error) {
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var jobID ID
		var ordinal int
		err := tx.QueryRowContext(ctx, `SELECT j.id,i.ordinal FROM jobs j JOIN job_items i ON i.job_id=j.id JOIN authorized_roots r ON r.root_id=j.root_id
			LEFT JOIN job_actors a ON a.job_id=j.id
			WHERE j.kind=? AND j.pool=? AND j.state IN ('queued','running','interrupted') AND i.state='pending' AND i.retry_ns<=?
			AND (a.actor_id IS NULL OR NOT EXISTS(
				SELECT 1 FROM job_items active JOIN jobs work ON work.id=active.job_id JOIN job_actors other ON other.job_id=work.id
				WHERE other.actor_id=a.actor_id AND work.pool=j.pool AND active.state='running'
				AND ((work.kind='drive-sync-v1')=(j.kind='drive-sync-v1'))))
			ORDER BY coalesce((SELECT last_ns FROM principal_worker_claims WHERE actor_id=a.actor_id AND pool=j.pool),0),j.id,i.ordinal LIMIT 1`, kind, pool, time.Now().UnixNano()).Scan(&jobID, &ordinal)
		if err != nil {
			return err
		}
		var data [16]byte
		rand.Read(data[:])
		lease := hex.EncodeToString(data[:])
		if _, err := tx.ExecContext(ctx, "UPDATE job_items SET state='running',attempts=attempts+1,lease=?,error_code='',bytes_done=0 WHERE job_id=? AND ordinal=?", lease, jobID, ordinal); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE jobs SET state='running',revision=revision+1,updated_ns=? WHERE id=?", time.Now().UnixNano(), jobID); err != nil {
			return err
		}
		job, err = scanJob(tx.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM jobs j WHERE j.id=?", jobID))
		if err != nil {
			return err
		}
		if job.ActorID != "" {
			if _, err := tx.ExecContext(ctx, "INSERT INTO principal_worker_claims VALUES(?,?,?) ON CONFLICT(actor_id,pool) DO UPDATE SET last_ns=excluded.last_ns", job.ActorID, pool, time.Now().UnixNano()); err != nil {
				return err
			}
		}
		item, err = scanItem(tx.QueryRowContext(ctx, "SELECT "+itemColumns+" FROM job_items WHERE job_id=? AND ordinal=?", jobID, ordinal))
		return err
	})
	return
}
func (s *Store) JobProgress(ctx context.Context, item JobItem, bytes int64) error {
	if bytes < 0 || bytes > item.Signature.Size {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE job_items SET bytes_done=? WHERE job_id=? AND ordinal=? AND state='running' AND lease=? AND bytes_done<=?", bytes, item.JobID, item.Ordinal, item.Lease, bytes))
	})
}
func (s *Store) FinishJobItem(ctx context.Context, item JobItem, result source.Result, failure *source.Failure, interrupted bool) error {
	return s.writeTimeout(ctx, 30*time.Second, func(ctx context.Context, tx *sql.Tx) error {
		noteChange(ctx, ChangeJobs|ChangeThumbnailIdle)
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT state FROM jobs WHERE id=?", item.JobID).Scan(&state); err != nil {
			return err
		}
		next, code, retryable, retryNS := "completed", "", false, int64(0)
		if state == "cancel_requested" {
			next, code = "cancelled", "cancelled"
			result = source.Result{}
		}
		if failure != nil && next != "cancelled" {
			next, code, retryable = "failed", failure.Code, failure.Retryable
			result = source.Result{}
			if retryable && item.Attempts < 3 {
				next = "pending"
				retryNS = time.Now().Add(time.Duration(1<<item.Attempts) * time.Second).UnixNano()
			}
		}
		if interrupted && next != "cancelled" {
			next, code = "pending", "interrupted"
			retryNS = 0
			result = source.Result{}
		}
		if next == "completed" {
			digest, err := hex.DecodeString(result.SHA256)
			if err != nil || len(digest) != 32 || hex.EncodeToString(digest) != result.SHA256 || result.Bytes != item.Signature.Size {
				return ErrInvariant
			}
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE job_items SET state=?,lease='',bytes_done=?,sha256=?,error_code=?,retryable=?,retry_ns=?,attempts=attempts-? WHERE job_id=? AND ordinal=? AND lease=? AND state='running'", next, result.Bytes, result.SHA256, code, retryable, retryNS, interrupted, item.JobID, item.Ordinal, item.Lease)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE jobs SET state=CASE WHEN ? THEN 'interrupted' ELSE state END,revision=revision+1,updated_ns=? WHERE id=?", interrupted && next != "cancelled", time.Now().UnixNano(), item.JobID); err != nil {
			return err
		}
		return settle(ctx, tx, item.JobID)
	})
}
func (s *Store) ControlJob(ctx context.Context, id ID, revision int64, retry bool) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		noteChange(ctx, ChangeJobs|ChangeThumbnailIdle)
		if err := resourceAccess(ctx, tx, "job", string(id)); err != nil {
			return err
		}

		if retry {
			var stale bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM job_actors a JOIN principals p ON p.id=a.actor_id WHERE a.job_id=? AND (p.disabled=1 OR p.revision!=a.principal_revision))`, id).Scan(&stale); err != nil {
				return err
			}
			if stale {
				return ErrForbidden
			}
		}
		if retry {
			var active int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE state IN ('queued','running','cancel_requested','interrupted')").Scan(&active); err != nil {
				return err
			}
			if active >= 64 {
				return ErrBusy
			}
			if err := changed(tx.ExecContext(ctx, "UPDATE jobs SET state='queued',revision=revision+1,updated_ns=? WHERE id=? AND revision=? AND state IN ('cancelled','failed','completed_with_errors') AND EXISTS(SELECT 1 FROM authorized_roots WHERE root_id=jobs.root_id AND active=1 AND revision=jobs.root_revision)", time.Now().UnixNano(), id, revision)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "UPDATE job_items SET state='pending',attempts=0,retry_ns=0,lease='',bytes_done=0,sha256='',error_code='' WHERE job_id=? AND state IN ('failed','cancelled')", id)
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE jobs SET state='cancel_requested',revision=revision+1,updated_ns=? WHERE id=? AND revision=? AND state IN ('queued','running','interrupted')", time.Now().UnixNano(), id, revision)); err != nil {
			return err
		}
		return settle(ctx, tx, id)
	})
}

// NextJobRetry returns the next durable retry deadline, excluding items blocked
// behind another running item belonging to the same principal and pool.
func (s *Store) NextJobRetry(ctx context.Context, kind, pool string) (deadline time.Time, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var ns sql.NullInt64
		err := db.QueryRowContext(ctx, `SELECT min(i.retry_ns) FROM jobs j JOIN job_items i ON i.job_id=j.id
			LEFT JOIN job_actors a ON a.job_id=j.id
			WHERE j.kind=? AND j.pool=? AND j.state IN ('queued','running','interrupted') AND i.state='pending' AND i.retry_ns>0
			AND (a.actor_id IS NULL OR NOT EXISTS(
				SELECT 1 FROM job_items active JOIN jobs work ON work.id=active.job_id JOIN job_actors other ON other.job_id=work.id
				WHERE other.actor_id=a.actor_id AND work.pool=j.pool AND active.state='running'
				AND ((work.kind='drive-sync-v1')=(j.kind='drive-sync-v1'))))`,
			kind, pool).Scan(&ns)
		if ns.Valid {
			deadline = time.Unix(0, ns.Int64)
		}
		return err
	})
	return
}
