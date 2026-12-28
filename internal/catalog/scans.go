package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/otuschhoff/piclib/internal/source"
)

const ScanKind = "scan-reference-v1"
const ScanPipeline = "go-exif-v3.0.1-libraw-go-v0.2.0-inprocess-v4-xmp-keywords"

type Extraction struct {
	Format   string          `json:"format"`
	Width    int             `json:"width"`
	Height   int             `json:"height"`
	Metadata json.RawMessage `json:"metadata"`
	Warnings []string        `json:"warnings"`
}
type Scan struct {
	CollectionID, CollectionPath                                              string
	JobID, RootID                                                             ID
	RootRevision                                                              int64
	ForceHash                                                                 bool
	ClassificationOnly                                                        bool
	RepairDeviceChanges                                                       bool
	Epoch                                                                     int64
	State                                                                     string
	InventoryComplete                                                         bool
	Error                                                                     string
	Revision                                                                  int64
	Discovered, Pending, Ready, Cataloged, Unchanged, Review, Failed, Ignored int64
}
type Discovery struct {
	ID, JobID         ID
	Path, Kind, State string
	Signature         source.Signature
	SHA256            string
	Extraction        Extraction
	Error             string
	FileID            *ID
	Revision          int64
	Attempts          int
}
type ObservedFile struct {
	FileInstance
	Orientation      int
	PhotoID          ID
	Signature        source.Signature
	SHA256, Pipeline string
	Extraction       Extraction
}

func (s *Store) CreateScan(ctx context.Context, root AuthorizedRoot, key string, force bool) (ID, error) {
	return s.createScan(ctx, root, key, force, CollectionScope{}, false, false)
}

func (s *Store) CreateDeviceRepairScan(ctx context.Context, root AuthorizedRoot, key string) (ID, error) {
	return s.createScan(ctx, root, key, true, CollectionScope{}, false, true)
}

func (s *Store) CreateCollectionScan(ctx context.Context, root AuthorizedRoot, key string, scope CollectionScope) (ID, error) {
	if scope.Type != "google_photos_takeout" || scope.State != "reviewed" || scope.RootID != root.ID || scope.RootRevision != root.Revision {
		return "", ErrConflict
	}
	return s.createScan(ctx, root, key, false, scope, false, false)
}

func (s *Store) CreateArchiveClassification(ctx context.Context, root AuthorizedRoot, key string) (ID, error) {
	return s.createScan(ctx, root, key, false, CollectionScope{}, true, false)
}

func (s *Store) createScan(ctx context.Context, root AuthorizedRoot, key string, force bool, scope CollectionScope, classificationOnly, repairDeviceChanges bool) (ID, error) {
	if len(key) < 8 || len(key) > 128 {
		return "", fmt.Errorf("%w: scan request key must be 8-128 characters (got %d)", ErrInvariant, len(key))
	}
	for _, b := range []byte(key) {
		if b < 33 || b > 126 {
			return "", fmt.Errorf("%w: scan request key must contain printable ASCII without whitespace", ErrInvariant)
		}
	}
	intentData := fmt.Sprintf("%s:%s:%d:%t", ScanKind, root.ID, root.Revision, force)
	if scope.ID != "" || classificationOnly {
		intentData += fmt.Sprintf(":%s:%t", scope.ID, classificationOnly)
	}
	if repairDeviceChanges {
		intentData += ":verified-device-repair"
	}
	intent := sha256.Sum256([]byte(intentData))
	var id ID
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if repairDeviceChanges {
			if err := accessAdmin(ctx, tx); err != nil {
				return err
			}
			if root.Source.VolumeUUID == "" {
				return fmt.Errorf("%w: verified device repair requires a trusted volume UUID", ErrInvariant)
			}
		}
		staged, err := archiveRoot(ctx, tx, root.ID)
		if err != nil {
			return err
		}
		if staged != classificationOnly {
			return ErrArchiveStage
		}
		if staged {
			if _, err := archivePrincipal(ctx, tx); err != nil {
				return err
			}
			if err := archiveGrantAccess(ctx, tx, root); err != nil {
				return err
			}
		}
		if scope.ID != "" {
			var valid bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM collection_scopes c JOIN authorized_roots a ON a.root_id=c.root_id WHERE c.id=? AND c.revision=? AND c.fingerprint=? AND c.relative_path=? AND c.state='reviewed' AND c.type='google_photos_takeout' AND c.root_id=? AND c.root_revision=? AND a.active=1 AND a.revision=c.root_revision)`, scope.ID, scope.Revision, scope.Fingerprint, scope.Path, root.ID, root.Revision).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				return ErrConflict
			}
		}
		if err := checkRootOverlap(ctx, tx, root.Source.Path, root.Source.CaseSensitive); err != nil {
			return err
		}
		var existing int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE request_key=?", key).Scan(&existing); err != nil {
			return err
		}
		if existing == 0 {
			var mutations int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM mutation_locks WHERE root_id=?", root.ID).Scan(&mutations); err != nil {
				return err
			}
			if mutations > 0 {
				return fmt.Errorf("%w: a pending or failed file operation holds locks on this folder; retry or resolve it under Recovery & purge", ErrBusy)
			}
			var active int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE root_id=? AND kind=? AND state IN ('queued','running','interrupted','cancel_requested')", root.ID, ScanKind).Scan(&active); err != nil {
				return err
			}
			if active > 0 {
				return fmt.Errorf("%w: a scan is already running for this folder", ErrBusy)
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE scan_runs SET state=(SELECT state FROM jobs WHERE id=job_id) WHERE state IN ('queued','inventory','processing','reconciling') AND job_id IN(SELECT id FROM jobs WHERE state IN ('completed','failed','cancelled','completed_with_errors'))"); err != nil {
			return err
		}
		id, err = createJob(ctx, tx, Job{Key: key, Intent: hex.EncodeToString(intent[:]), Kind: ScanKind, Pool: "metadata", RootID: root.ID, RootRevision: root.Revision}, []JobItem{{Path: "__inventory__"}})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO scan_runs(job_id,root_id,root_revision,force_hash,collection_id,collection_path,classification_only,repair_device_changes) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(job_id) DO NOTHING", id, root.ID, root.Revision, force, scope.ID, scope.Path, classificationOnly, repairDeviceChanges)
		return err
	})
	return id, err
}

const scanColumns = `job_id,root_id,root_revision,force_hash,epoch,state,inventory_complete,error_code,revision,collection_id,collection_path,classification_only,repair_device_changes,
(SELECT count(*) FROM scan_entries e WHERE e.job_id=s.job_id AND e.epoch=s.epoch),
(SELECT count(*) FROM scan_entries e WHERE e.job_id=s.job_id AND e.epoch=s.epoch AND e.state='pending'),
(SELECT count(*) FROM scan_entries e WHERE e.job_id=s.job_id AND e.epoch=s.epoch AND e.state='ready'),
(SELECT count(*) FROM scan_entries e WHERE e.job_id=s.job_id AND e.epoch=s.epoch AND e.state='cataloged'),
(SELECT count(*) FROM scan_entries e WHERE e.job_id=s.job_id AND e.epoch=s.epoch AND e.state='unchanged'),
(SELECT count(*) FROM scan_entries e WHERE e.job_id=s.job_id AND e.epoch=s.epoch AND e.state='review'),
(SELECT count(*) FROM scan_entries e WHERE e.job_id=s.job_id AND e.epoch=s.epoch AND e.state='failed'),
(SELECT count(*) FROM scan_entries e WHERE e.job_id=s.job_id AND e.epoch=s.epoch AND e.state='ignored')`

const privateDiscoveryFiles = ` FROM file_instances f
JOIN representations r ON r.id=f.representation_id
JOIN photo_versions v ON v.id=r.version_id
JOIN photos p ON p.id=v.photo_id
LEFT JOIN file_observations o ON o.file_id=f.id WHERE p.private=1`

// Uncorrelated membership sets avoid rescanning the file catalog for every entry.
// The numeric root prefix keeps path keys distinct across roots.
const visibleDiscovery = `(e.file_id IS NULL OR e.file_id NOT IN (SELECT f.id` + privateDiscoveryFiles + `))
AND ((SELECT root_id FROM scan_runs WHERE job_id=e.job_id)||':'||e.path_key)
NOT IN (SELECT f.root_id||':'||f.path_key` + privateDiscoveryFiles + `)
AND (e.sha256='' OR e.sha256 NOT IN (SELECT o.sha256` + privateDiscoveryFiles + ` AND o.sha256 IS NOT NULL))`

func scopedScanColumns(ctx context.Context) string {
	if privateAccess(ctx) {
		return scanColumns
	}
	columns := `job_id,root_id,root_revision,force_hash,epoch,state,inventory_complete,error_code,revision,collection_id,collection_path,classification_only,repair_device_changes`
	for _, state := range []string{"", "pending", "ready", "cataloged", "unchanged", "review", "failed", "ignored"} {
		columns += ",(SELECT count(*) FROM scan_entries e WHERE e.job_id=s.job_id AND e.epoch=s.epoch AND " + visibleDiscovery
		if state != "" {
			columns += " AND e.state='" + state + "'"
		}
		columns += ")"
	}
	return columns
}

func scanRun(row scanner) (r Scan, err error) {
	err = row.Scan(&r.JobID, &r.RootID, &r.RootRevision, &r.ForceHash, &r.Epoch, &r.State, &r.InventoryComplete, &r.Error, &r.Revision, &r.CollectionID, &r.CollectionPath, &r.ClassificationOnly, &r.RepairDeviceChanges, &r.Discovered, &r.Pending, &r.Ready, &r.Cataloged, &r.Unchanged, &r.Review, &r.Failed, &r.Ignored)
	return
}
func (s *Store) Scan(ctx context.Context, id ID) (r Scan, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		r, err = scanRun(db.QueryRowContext(ctx, "SELECT "+scopedScanColumns(ctx)+" FROM scan_runs s WHERE job_id=?", id))
		return err
	})
	return
}
func (s *Store) Scans(ctx context.Context) (result []Scan, err error) {
	result = make([]Scan, 0)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+scopedScanColumns(ctx)+" FROM scan_runs s ORDER BY job_id DESC LIMIT 50")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r, err := scanRun(rows)
			if err != nil {
				return err
			}
			result = append(result, r)
		}
		return rows.Err()
	})
	return
}
func (s *Store) BeginInventory(ctx context.Context, id ID) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx, "UPDATE scan_runs SET state='inventory',inventory_complete=0,epoch=epoch+1,error_code='',revision=revision+1 WHERE job_id=?", id)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM scan_absent WHERE job_id=?", id)
		return err
	})
}
func (s *Store) Discover(ctx context.Context, run Scan, entry source.Entry) (discovery Discovery, err error) {
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		key, err := rootPathKey(ctx, tx, run.RootID, entry.Path)
		if err != nil {
			return err
		}
		data, err := json.Marshal(entry.Signature)
		if err != nil {
			return err
		}
		state := "pending"
		if entry.Error != "" {
			state = "failed"
		}
		if entry.Kind != "image" && entry.Kind != "sidecar" {
			state = "ignored"
		}
		var collision bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM scan_entries WHERE job_id=? AND epoch=? AND path_key=? AND relative_path!=?)", run.JobID, run.Epoch, key, entry.Path).Scan(&collision); err != nil {
			return err
		}
		if collision {
			state = "failed"
			entry.Error = "path_comparison_collision"
			if _, err := tx.ExecContext(ctx, "UPDATE scan_entries SET state='failed',error_code='path_comparison_collision',revision=revision+1 WHERE job_id=? AND epoch=? AND path_key=?", run.JobID, run.Epoch, key); err != nil {
				return err
			}
		}
		discovery, err = scanDiscovery(tx.QueryRowContext(ctx, `INSERT INTO scan_entries(job_id,relative_path,path_key,epoch,kind,state,signature,error_code) VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(job_id,relative_path) DO UPDATE SET epoch=excluded.epoch,kind=excluded.kind,
state=CASE WHEN excluded.error_code='' AND scan_entries.signature=excluded.signature AND scan_entries.state IN ('ready','cataloged','unchanged') THEN scan_entries.state WHEN scan_entries.signature=excluded.signature AND scan_entries.attempts>=3 AND excluded.state='pending' THEN 'failed' ELSE excluded.state END,
attempts=CASE WHEN scan_entries.signature=excluded.signature THEN scan_entries.attempts ELSE 0 END,
signature=excluded.signature,error_code=CASE WHEN scan_entries.signature=excluded.signature AND scan_entries.attempts>=3 AND excluded.state='pending' THEN 'attempts_exhausted' ELSE excluded.error_code END,revision=scan_entries.revision+1 RETURNING `+discoveryColumns, run.JobID, entry.Path, key, run.Epoch, entry.Kind, state, string(data), entry.Error))
		return err
	})
	return
}
func (s *Store) ScanStage(ctx context.Context, id ID, state, code string, complete bool) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE scan_runs SET state=?,error_code=?,inventory_complete=?,revision=revision+1 WHERE job_id=?", state, code, complete, id))
	})
}

const discoveryColumns = "id,job_id,relative_path,kind,state,signature,sha256,extraction,error_code,file_id,revision,attempts"

func scanDiscovery(row scanner) (e Discovery, err error) {
	var sig, data string
	var file sql.NullInt64
	err = row.Scan(&e.ID, &e.JobID, &e.Path, &e.Kind, &e.State, &sig, &e.SHA256, &data, &e.Error, &file, &e.Revision, &e.Attempts)
	if err == nil {
		err = json.Unmarshal([]byte(sig), &e.Signature)
	}
	if err == nil {
		err = json.Unmarshal([]byte(data), &e.Extraction)
	}
	if err == nil {
		e.FileID, err = optionalID(file)
	}
	return
}
func (s *Store) Discoveries(ctx context.Context, id, after ID, state string) (result []Discovery, err error) {
	result = make([]Discovery, 0)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		query := "SELECT " + discoveryColumns + " FROM scan_entries e WHERE job_id=? AND epoch=(SELECT epoch FROM scan_runs WHERE job_id=?)"
		args := []any{id, id}
		if !privateAccess(ctx) {
			query += " AND " + visibleDiscovery
		}
		if after != "" {
			query += " AND id>?"
			args = append(args, after)
		}
		if state != "" {
			query += " AND state=?"
			args = append(args, state)
		}
		query += " ORDER BY id LIMIT 101"
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			e, err := scanDiscovery(rows)
			if err != nil {
				return err
			}
			result = append(result, e)
		}
		return rows.Err()
	})
	return
}
func (s *Store) Discovery(ctx context.Context, id ID) (e Discovery, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		query := "SELECT " + discoveryColumns + " FROM scan_entries e WHERE id=?"
		if !privateAccess(ctx) {
			query += " AND " + visibleDiscovery
		}
		e, err = scanDiscovery(db.QueryRowContext(ctx, query, id))
		if err == nil && e.FileID != nil {
			err = requireFileAccess(ctx, db, *e.FileID)
		}
		return err
	})
	return
}
func (s *Store) ProcessDiscovery(ctx context.Context, e Discovery, hash string, extraction Extraction, code string) error {
	data, err := json.Marshal(extraction)
	if err != nil {
		return err
	}
	if len(data) > 3<<20 {
		return ErrInvariant
	}
	state := "ready"
	if code != "" {
		state = "failed"
	}
	if e.Kind == "sidecar" && code == "" {
		state = "ignored"
		code = "sidecar_preserved_not_interpreted"
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE scan_entries SET state=?,sha256=?,extraction=?,error_code=?,revision=revision+1 WHERE id=? AND revision=?", state, hash, string(data), code, e.ID, e.Revision))
	})
}

const observedColumns = `f.id,f.representation_id,f.root_id,f.relative_path,f.status,f.size_bytes,f.modified_ns,f.revision,v.photo_id,o.signature,o.sha256,o.pipeline,o.extraction,` + orientationExpression

func scanObserved(row scanner) (f ObservedFile, err error) {
	var sig, data string
	err = row.Scan(&f.ID, &f.RepresentationID, &f.RootID, &f.RelativePath, &f.Status, &f.SizeBytes, &f.ModifiedNS, &f.Revision, &f.PhotoID, &sig, &f.SHA256, &f.Pipeline, &data, &f.Orientation)
	if err == nil {
		err = json.Unmarshal([]byte(sig), &f.Signature)
	}
	if err == nil {
		err = json.Unmarshal([]byte(data), &f.Extraction)
	}
	return
}

const observedJoin = " FROM file_instances f JOIN file_observations o ON o.file_id=f.id JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id"

func (s *Store) ObservedFile(ctx context.Context, id ID) (f ObservedFile, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requireFileAccess(ctx, db, id); err != nil {
			return err
		}
		var err error
		f, err = scanObserved(db.QueryRowContext(ctx, "SELECT "+observedColumns+observedJoin+" WHERE f.id=?", id))
		return err
	})
	return
}
func (s *Store) ObservedPath(ctx context.Context, root ID, path string) (f ObservedFile, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var sensitive bool
		var normalization string
		if err := db.QueryRowContext(ctx, "SELECT case_sensitive,normalization FROM roots WHERE id=?", root).Scan(&sensitive, &normalization); err != nil {
			return err
		}
		key, err := pathKey(path, sensitive, normalization)
		if err != nil {
			return err
		}
		f, err = scanObserved(db.QueryRowContext(ctx, "SELECT "+observedColumns+observedJoin+" WHERE f.root_id=? AND f.path_key=? AND f.status!='retired'", root, key))
		if err == nil {
			err = requirePhotoAccess(ctx, db, f.PhotoID)
		}
		return err
	})
	return
}
func (s *Store) UnseenFiles(ctx context.Context, run Scan, after ID) (result []ObservedFile, err error) {
	result = make([]ObservedFile, 0)
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		query := "SELECT " + observedColumns + observedJoin + ` WHERE f.root_id=? AND f.status!='retired' AND NOT EXISTS(SELECT 1 FROM scan_entries e WHERE e.job_id=? AND e.epoch=? AND e.path_key=f.path_key)`
		args := []any{run.RootID, run.JobID, run.Epoch}
		if !privateAccess(ctx) {
			query += " AND v.photo_id IN (SELECT id FROM photos WHERE private=0)"
		}
		if after != "" {
			query += " AND f.id>?"
			args = append(args, after)
		}
		query += " ORDER BY f.id LIMIT 100"
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			f, err := scanObserved(rows)
			if err != nil {
				return err
			}
			result = append(result, f)
		}
		return rows.Err()
	})
	return
}
func (s *Store) StageAbsent(ctx context.Context, run Scan, file ID) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFileAccess(ctx, tx, file); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO scan_absent(job_id,file_id) VALUES(?,?) ON CONFLICT DO NOTHING", run.JobID, file)
		return err
	})
}
func (s *Store) FinishInventory(ctx context.Context, run Scan, available func() error) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := inventoryAuthority(ctx, tx, run, available, false); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE scan_runs SET state='reconciling',inventory_complete=1,revision=revision+1 WHERE job_id=?", run.JobID))
	})
}

func inventoryAuthority(ctx context.Context, tx *sql.Tx, run Scan, available func() error, requireComplete bool) error {
	if err := available(); err != nil {
		return err
	}
	var active, complete bool
	var revision, epoch int64
	var jobState, scanState string
	if err := tx.QueryRowContext(ctx, `SELECT a.active,a.revision,j.state,s.epoch,s.inventory_complete,s.state
FROM scan_runs s JOIN authorized_roots a ON a.root_id=s.root_id JOIN jobs j ON j.id=s.job_id
WHERE s.job_id=? AND s.root_id=?`, run.JobID, run.RootID).Scan(&active, &revision, &jobState, &epoch, &complete, &scanState); err != nil {
		return err
	}
	if !active || revision != run.RootRevision || jobState != "running" || epoch != run.Epoch {
		return ErrConflict
	}
	if requireComplete && (!complete || scanState != "reconciling") {
		return ErrConflict
	}
	return nil
}

const scanMissingBatchSize = 100

// ReconcileAbsentBatch applies one bounded page only after inventory validation.
// Each page refreshes its affected projections before releasing the writer.
func (s *Store) ReconcileAbsentBatch(ctx context.Context, run Scan, after ID, available func() error) (next ID, err error) {
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := inventoryAuthority(ctx, tx, run, available, true); err != nil {
			return err
		}
		var cursor any = 0
		if after != "" {
			cursor = after
		}
		rows, err := tx.QueryContext(ctx, `SELECT a.file_id FROM scan_absent a JOIN file_instances f ON f.id=a.file_id JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE a.job_id=? AND a.file_id>? AND (p.private=0 OR ?) ORDER BY a.file_id LIMIT ?`, run.JobID, cursor, privateAccess(ctx), scanMissingBatchSize)
		if err != nil {
			return err
		}
		var last ID
		var count int
		for rows.Next() {
			if err := rows.Scan(&last); err != nil {
				rows.Close()
				return err
			}
			count++
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE file_instances SET status='missing',revision=revision+1
WHERE status='present' AND root_id=? AND id IN(
SELECT file_id FROM scan_absent WHERE job_id=? AND file_id>? AND file_id<=?) AND (? OR representation_id IN(SELECT r.id FROM representations r JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE p.private=0))`, run.RootID, run.JobID, cursor, last, privateAccess(ctx)); err != nil {
			return err
		}
		if count == scanMissingBatchSize {
			next = last
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return next, nil
}
func identityParts(sig source.Signature) (string, string, string) {
	return strconv.FormatUint(sig.Identity.Device, 10), strconv.FormatUint(sig.Identity.Inode, 10), strconv.FormatInt(sig.Birth, 10)
}
