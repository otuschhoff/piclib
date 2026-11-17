package catalog

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Statistics metrics describe recorded payload instances, not allocated disk
// blocks or remote quota. All count and byte values use exact integer arithmetic.
type StatisticsMetrics struct {
	Photos, Files, Bytes, UnknownSizes, Missing, Offline int64
	UniqueBytes, DuplicateGroups, RedundantBytes         int64
}
type StatisticsCategory struct {
	ID, Label string
	StatisticsMetrics
}
type StatisticsYear struct {
	Year       string
	Categories []StatisticsCategory
}
type StatisticsAuxiliary struct {
	ID, Label, State, UpdatedAt, Note string
	Files, Bytes                      int64
	CatalogRevision, EvidenceRevision int64
}
type StatisticsDrive struct {
	Configured, Connected                 bool
	EnabledSelections, DisabledSelections int64
	LastVerifiedAt                        string
}
type StatisticsSnapshot struct {
	Ready, Stale, Rebuilding                     bool
	Generation, CatalogRevision, CurrentRevision int64
	SyncRevision, CurrentSyncRevision            int64
	UpdatedAt, JobID, Error                      string
	Notes                                        []string
	Categories                                   []StatisticsCategory
	Years                                        []StatisticsYear
	Auxiliary                                    []StatisticsAuxiliary
	Drive                                        StatisticsDrive
}
type StatisticsRecord struct {
	PhotoID, FileID                              ID
	Title, Year, Kind, Status, Hash, Reason      string
	Bytes                                        int64
	UnknownSize, Redundant                       bool
	UniqueBytes, DuplicateGroups, RedundantBytes int64
}
type StatisticsRecordsQuery struct {
	Category, Year, Cursor string
	Generation             int64
	Limit                  int
}
type StatisticsRecordsPage struct {
	Generation int64
	Records    []StatisticsRecord
	NextCursor string
}
type statisticsFile struct {
	StatisticsRecord
	root, version, representation ID
	path                          string
	categories, uniqueCategories  int64
	duplicateKeeper               bool
}

var statisticsCategories = []struct{ id, label string }{
	{"tracked", "All tracked"}, {"managed", "Managed"}, {"unmanaged", "Unmanaged"},
	{"exact_duplicates", "Exact duplicates"}, {"drive_selected", "Drive selected"},
	{"drive_verified", "Drive verified in sync"}, {"drive_pending", "Drive pending"},
	{"drive_conflicted", "Drive conflicted"}, {"drive_failed", "Drive failed"},
	{"similar_candidates", "Similar candidates"}, {"low_resolution_candidates", "Low-resolution candidates"},
}

func statisticsCategoryBit(id string) int64 {
	for i, c := range statisticsCategories {
		if c.id == id {
			return 1 << i
		}
	}
	return 0
}
func emptyStatistics() StatisticsSnapshot {
	return StatisticsSnapshot{Notes: []string{}, Categories: []StatisticsCategory{}, Years: []StatisticsYear{}, Auxiliary: []StatisticsAuxiliary{}}
}

// Statistics reads the published snapshot, or derives a current public-only
// view for restricted readers. Reads never schedule background work.
func (s *Store) Statistics(ctx context.Context) (out StatisticsSnapshot, err error) {
	out = emptyStatistics()
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var data sql.NullString
		var state string
		if err := db.QueryRowContext(ctx, `SELECT snap.data,c.revision,sc.revision,b.job_id,b.state,b.error
			FROM catalog_clock c CROSS JOIN statistics_clock sc CROSS JOIN statistics_rebuild b
			LEFT JOIN statistics_snapshot snap ON snap.singleton=1
			WHERE c.singleton=1 AND sc.singleton=1 AND b.singleton=1`).
			Scan(&data, &out.CurrentRevision, &out.CurrentSyncRevision, &out.JobID, &state, &out.Error); err != nil {
			return err
		}
		current, sync, job, failure := out.CurrentRevision, out.CurrentSyncRevision, out.JobID, out.Error
		if data.Valid {
			if err := json.Unmarshal([]byte(data.String), &out); err != nil {
				return err
			}
		}
		out.CurrentRevision, out.CurrentSyncRevision, out.JobID, out.Error = current, sync, job, failure
		out.Rebuilding = state == "queued" || state == "running"
		out.Stale = !out.Ready || out.Rebuilding || out.Error != "" || out.CatalogRevision != current || out.SyncRevision != sync
		var hidden bool
		if !privateAccess(ctx) && out.Ready {
			if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM photos WHERE private=1)").Scan(&hidden); err != nil {
				return err
			}
		}
		if hidden {
			tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
			if err != nil {
				return err
			}
			defer tx.Rollback()
			scoped, _, err := buildStatistics(ctx, tx, out.Drive.Configured, nil)
			if err != nil {
				return err
			}
			scoped.Generation = out.Generation
			scoped.Auxiliary = []StatisticsAuxiliary{}
			scoped.Notes = append(scoped.Notes, "Owner-only auxiliary storage measurements are excluded from this public-photo view.")
			out = scoped
			return tx.Commit()
		}
		return nil
	})
	return
}

// RebuildStatistics computes the complete catalog projection in one read
// transaction, then publishes records and totals together if its revisions
// still match. No filesystem or provider operations occur here.
func (s *Store) RebuildStatistics(ctx context.Context, configured bool, auxiliary []StatisticsAuxiliary, jobID ...string) error {
	if err := statisticsOwner(ctx); err != nil {
		return err
	}
	if len(jobID) > 1 {
		return ErrInvariant
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var snapshot StatisticsSnapshot
	var files []statisticsFile
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err == nil {
		err = checkAuthority(ctx, tx)
		if err == nil {
			snapshot, files, err = buildStatistics(ctx, tx, configured, auxiliary)
		}
		err = errors.Join(err, rollback(tx))
	}
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	return s.writeTimeout(ctx, 2*time.Minute, func(ctx context.Context, tx *sql.Tx) error {
		var catalogRevision, syncRevision int64
		if err := tx.QueryRowContext(ctx, "SELECT c.revision,sc.revision FROM catalog_clock c CROSS JOIN statistics_clock sc").Scan(&catalogRevision, &syncRevision); err != nil {
			return err
		}
		if snapshot.CatalogRevision != catalogRevision || snapshot.SyncRevision != syncRevision {
			return ErrConflict
		}
		if err := tx.QueryRowContext(ctx, "SELECT coalesce((SELECT generation FROM statistics_snapshot WHERE singleton=1),0)+1").Scan(&snapshot.Generation); err != nil {
			return err
		}
		data, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM statistics_files"); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, "INSERT INTO statistics_files VALUES(?,?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := range files {
			f := &files[i]
			data, err := json.Marshal(f.StatisticsRecord)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, f.FileID, f.PhotoID, f.Year, f.categories, f.uniqueCategories, f.duplicateKeeper, string(data)); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO statistics_snapshot VALUES(1,?,?,?,?)
			ON CONFLICT(singleton) DO UPDATE SET generation=excluded.generation,catalog_revision=excluded.catalog_revision,sync_revision=excluded.sync_revision,data=excluded.data`,
			snapshot.Generation, snapshot.CatalogRevision, snapshot.SyncRevision, string(data))
		if err == nil && len(jobID) == 1 {
			err = changed(tx.ExecContext(ctx, "UPDATE statistics_rebuild SET state='completed',error='' WHERE singleton=1 AND job_id=? AND state='running'", jobID[0]))
		}
		return err
	})
}

func buildStatistics(ctx context.Context, tx *sql.Tx, configured bool, auxiliary []StatisticsAuxiliary) (out StatisticsSnapshot, files []statisticsFile, err error) {
	out = emptyStatistics()
	out.Ready = true
	out.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err = tx.QueryRowContext(ctx, "SELECT c.revision,sc.revision FROM catalog_clock c CROSS JOIN statistics_clock sc").Scan(&out.CatalogRevision, &out.SyncRevision); err != nil {
		return
	}
	out.CurrentRevision, out.CurrentSyncRevision = out.CatalogRevision, out.SyncRevision
	for _, a := range auxiliary {
		if a.CatalogRevision != 0 && (a.CatalogRevision != out.CatalogRevision || a.EvidenceRevision != out.SyncRevision) {
			err = ErrConflict
			return
		}
	}
	out.Notes = []string{
		"Bytes are recorded file sizes in bytes (B), not allocated space. Missing/offline sizes and hashes are last observed, not freshly verified. This catalog requires known nonnegative sizes; zero-byte files are known empty files.",
		"Years follow timeline effective capture date, UTC conversion and precision. Invalid, conflicting and unresolved dates share Unknown. Year-only dates retain their known year; assumed UTC is not a measured timezone.",
		"Category rows overlap; do not sum them. Managed and unmanaged partition file instances, not photos.",
		"Unique bytes count each fully hashed, size-consistent blob once per category, assigned to its lowest numeric file ID's year. Unhashed files are excluded, not assumed unique.",
		"Exact duplicate keeper is the lowest numeric active file ID. Group counts belong to the keeper's year; potential redundant bytes belong to each nonkeeper's year. This estimate is not deletion approval or guaranteed reclaimable space.",
		"Drive counts deduplicate file IDs across enabled, consented selections. All matching destinations must have a successful payload and approved metadata baseline; failed/conflicted/pending takes precedence over verified. Remote state is last observed, never a quota or connectivity probe.",
		"Similar candidates are distinct current, non-byte-identical file participants retrieved by the existing descriptor/band recipe and pixel matcher. Current rejected pairs are excluded; stale reviews require fresh review. Low-resolution candidates are the smaller source-pixel-area endpoints of resized/recompressed suggestions. Unanalyzed files are excluded, not assumed dissimilar. Their bytes are recorded payload bytes, never estimated savings or deletion approval.",
		"Sync revision is a local durable statistics-evidence revision covering Drive records, hash/cache observations and auxiliary artifact journals, not a Google provider revision.",
		"Auxiliary observations are separate from photo payload, may be incomplete, and are refreshed only by an explicit owner rebuild. They are not an atomic filesystem snapshot.",
	}
	rows, e := tx.QueryContext(ctx, `SELECT f.id,p.id,p.description,f.root_id,v.id,r.id,roots.kind,f.relative_path,f.status,f.size_bytes,
		CASE WHEN json_extract(o.signature,'$.Size')=f.size_bytes AND json_extract(o.signature,'$.Modified')=f.modified_ns THEN o.sha256 ELSE '' END,
		coalesce(pv.date_bucket,'unknown'),coalesce(pv.date_state,'unknown')
		FROM file_instances f JOIN roots ON roots.id=f.root_id
		JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id
		JOIN photos p ON p.id=v.photo_id LEFT JOIN file_observations o ON o.file_id=f.id
		LEFT JOIN photo_views pv ON pv.photo_id=p.id
		WHERE f.status!='retired' AND p.deleted=0 AND (p.private=0 OR ?) ORDER BY f.id`, privateAccess(ctx))
	if e != nil {
		err = e
		return
	}
	var totalBytes int64
	for rows.Next() {
		var f statisticsFile
		var bucket, state string
		if e = rows.Scan(&f.FileID, &f.PhotoID, &f.Title, &f.root, &f.version, &f.representation, &f.Kind, &f.path, &f.Status, &f.Bytes, &f.Hash, &bucket, &state); e != nil {
			break
		}
		if strings.TrimSpace(f.Title) == "" {
			f.Title = path.Base(f.path)
		}
		if f.Bytes > math.MaxInt64-totalBytes {
			e = ErrInvariant
			break
		}
		totalBytes += f.Bytes
		f.Year = "Unknown"
		if (state == "utc" || state == "assumed_utc" || state == "partial") && len(bucket) >= 4 {
			if _, e := strconv.Atoi(bucket[:4]); e == nil {
				f.Year = bucket[:4]
			}
		}
		f.categories = statisticsCategoryBit("tracked")
		if f.Kind == "managed" {
			f.categories |= statisticsCategoryBit("managed")
		} else {
			f.categories |= statisticsCategoryBit("unmanaged")
		}
		files = append(files, f)
	}
	if err = errors.Join(e, rows.Err(), rows.Close()); err != nil {
		return
	}
	if out.Drive, err = statisticsDrive(ctx, tx, files, configured); err != nil {
		return
	}
	if err = statisticsSimilarity(ctx, tx, files, statisticsSimilarityBudget); err != nil {
		return
	}
	groups := map[string][]int{}
	for i := range files {
		if files[i].Hash != "" {
			groups[files[i].Hash] = append(groups[files[i].Hash], i)
		}
	}
	for _, indexes := range groups {
		size := files[indexes[0]].Bytes
		consistent := true
		for _, i := range indexes {
			if files[i].Bytes != size {
				consistent = false
				break
			}
		}
		if !consistent {
			continue
		}
		if len(indexes) > 1 {
			for j, i := range indexes {
				files[i].categories |= statisticsCategoryBit("exact_duplicates")
				files[i].Redundant = j > 0
				files[i].duplicateKeeper = j == 0
			}
		}
		var seen int64
		for _, i := range indexes {
			files[i].uniqueCategories = files[i].categories &^ seen
			seen |= files[i].categories
		}
	}
	type accumulator struct {
		metrics StatisticsMetrics
		photos  map[ID]bool
	}
	all := make([]accumulator, len(statisticsCategories))
	years := map[string][]accumulator{}
	add := func(a *accumulator, f statisticsFile, bit int64) {
		if a.photos == nil {
			a.photos = map[ID]bool{}
		}
		if !a.photos[f.PhotoID] {
			a.photos[f.PhotoID] = true
			a.metrics.Photos++
		}
		a.metrics.Files++
		a.metrics.Bytes += f.Bytes
		if f.UnknownSize {
			a.metrics.UnknownSizes++
		}
		if f.Status == "missing" {
			a.metrics.Missing++
		}
		if f.Status == "offline" {
			a.metrics.Offline++
		}
		if f.uniqueCategories&bit != 0 {
			a.metrics.UniqueBytes += f.Bytes
		}
		if bit == statisticsCategoryBit("exact_duplicates") {
			if f.duplicateKeeper {
				a.metrics.DuplicateGroups++
			}
			if f.Redundant {
				a.metrics.RedundantBytes += f.Bytes
			}
		}
	}
	for _, f := range files {
		if years[f.Year] == nil {
			years[f.Year] = make([]accumulator, len(statisticsCategories))
		}
		for i := range statisticsCategories {
			bit := int64(1) << i
			if f.categories&bit != 0 {
				add(&all[i], f, bit)
				add(&years[f.Year][i], f, bit)
			}
		}
	}
	for i, c := range statisticsCategories {
		out.Categories = append(out.Categories, StatisticsCategory{c.id, c.label, all[i].metrics})
	}
	keys := make([]string, 0, len(years))
	for year := range years {
		keys = append(keys, year)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == "Unknown" {
			return false
		}
		if keys[j] == "Unknown" {
			return true
		}
		return keys[i] > keys[j]
	})
	for _, year := range keys {
		y := StatisticsYear{Year: year, Categories: []StatisticsCategory{}}
		for i, c := range statisticsCategories {
			y.Categories = append(y.Categories, StatisticsCategory{c.id, c.label, years[year][i].metrics})
		}
		out.Years = append(out.Years, y)
	}
	out.Auxiliary = append(out.Auxiliary, auxiliary...)
	var cache StatisticsAuxiliary
	cache.ID, cache.Label, cache.State, cache.UpdatedAt = "thumbnail_cache", "Disk thumbnail and preview cache", "observed", out.UpdatedAt
	if err = tx.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(bytes),0) FROM thumbnail_cache").Scan(&cache.Files, &cache.Bytes); err != nil {
		return
	}
	out.Auxiliary = append(out.Auxiliary, cache)
	return
}

type statisticsCursor struct {
	Generation     int64
	Category, Year string
	After          int64
}

func (s *Store) StatisticsRecords(ctx context.Context, q StatisticsRecordsQuery) (out StatisticsRecordsPage, err error) {
	out.Records = []StatisticsRecord{}
	bit := statisticsCategoryBit(q.Category)
	if bit == 0 || q.Generation < 1 || q.Limit < 1 || q.Limit > 200 || len(q.Year) > 16 || len(q.Cursor) > 1024 {
		return out, ErrInvariant
	}
	if q.Year != "" && q.Year != "Unknown" {
		year, e := strconv.Atoi(q.Year)
		if e != nil || len(q.Year) != 4 || year < 1 || year > 9999 || fmt.Sprintf("%04d", year) != q.Year {
			return out, ErrInvariant
		}
	}
	var cursor statisticsCursor
	if q.Cursor != "" {
		data, e := base64.RawURLEncoding.DecodeString(q.Cursor)
		if e != nil || json.Unmarshal(data, &cursor) != nil || cursor.After < 1 {
			return out, ErrInvariant
		}
		if cursor.Generation != q.Generation || cursor.Category != q.Category || cursor.Year != q.Year {
			return out, ErrConflict
		}
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if e != nil {
			return e
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		var revision, sync, current, currentSync int64
		if e := tx.QueryRowContext(ctx, `SELECT snap.generation,snap.catalog_revision,snap.sync_revision,c.revision,sc.revision FROM statistics_snapshot snap CROSS JOIN catalog_clock c CROSS JOIN statistics_clock sc WHERE snap.singleton=1`).Scan(&out.Generation, &revision, &sync, &current, &currentSync); e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				return ErrConflict
			}
			return e
		}
		if out.Generation != q.Generation || revision != current || sync != currentSync {
			return ErrConflict
		}
		var hidden bool
		if !privateAccess(ctx) {
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM photos WHERE private=1)").Scan(&hidden); err != nil {
				return err
			}
		}
		if hidden {
			var configured bool
			if err := tx.QueryRowContext(ctx, "SELECT coalesce(json_extract(data,'$.Drive.Configured'),0) FROM statistics_snapshot WHERE singleton=1").Scan(&configured); err != nil {
				return err
			}
			_, files, err := buildStatistics(ctx, tx, configured, nil)
			if err != nil {
				return err
			}
			var last int64
			for _, file := range files {
				id, err := file.FileID.Int64()
				if err != nil {
					return err
				}
				if id <= cursor.After || file.categories&bit == 0 || q.Year != "" && file.Year != q.Year {
					continue
				}
				if len(out.Records) == q.Limit {
					data, _ := json.Marshal(statisticsCursor{q.Generation, q.Category, q.Year, last})
					out.NextCursor = base64.RawURLEncoding.EncodeToString(data)
					break
				}
				f := file.StatisticsRecord
				if file.uniqueCategories&bit != 0 {
					f.UniqueBytes = f.Bytes
				}
				if q.Category == "exact_duplicates" {
					if file.duplicateKeeper {
						f.DuplicateGroups = 1
					}
					if f.Redundant {
						f.RedundantBytes = f.Bytes
					}
				}
				out.Records = append(out.Records, f)
				last = id
			}
			return tx.Commit()
		}
		query := "SELECT stats.file_id,stats.unique_categories,stats.duplicate_keeper,stats.data,files.relative_path FROM statistics_files stats JOIN file_instances files ON files.id=stats.file_id WHERE stats.file_id>? AND stats.categories&?!=0"
		if !privateAccess(ctx) {
			query += " AND stats.photo_id IN (SELECT id FROM photos WHERE private=0 AND deleted=0)"
		}
		args := []any{cursor.After, bit}
		if q.Year != "" {
			query += " AND year=?"
			args = append(args, q.Year)
		}
		query += " ORDER BY file_id LIMIT ?"
		args = append(args, q.Limit+1)
		rows, e := tx.QueryContext(ctx, query, args...)
		if e != nil {
			return e
		}
		var last int64
		for rows.Next() {
			var id, unique int64
			var keeper bool
			var data, relativePath string
			var f StatisticsRecord
			if e = rows.Scan(&id, &unique, &keeper, &data, &relativePath); e != nil {
				break
			}
			if len(out.Records) == q.Limit {
				data, _ := json.Marshal(statisticsCursor{q.Generation, q.Category, q.Year, last})
				out.NextCursor = base64.RawURLEncoding.EncodeToString(data)
				break
			}
			if e = json.Unmarshal([]byte(data), &f); e != nil {
				break
			}
			// Older published generations may predate filename fallback. The
			// revision fence above keeps this catalog-only lookup coherent.
			if strings.TrimSpace(f.Title) == "" {
				f.Title = path.Base(relativePath)
			}
			switch q.Category {
			case "similar_candidates":
				f.Redundant = false
				f.Reason = "Current pixel-similarity evidence, not byte identity or deletion approval"
			case "low_resolution_candidates":
				f.Redundant = false
				f.Reason = "Smaller source pixel area in a resized/recompressed suggestion; not guaranteed redundant storage"
			}
			if unique&bit != 0 {
				f.UniqueBytes = f.Bytes
			}
			if q.Category == "exact_duplicates" {
				if keeper {
					f.DuplicateGroups = 1
				}
				if f.Redundant {
					f.RedundantBytes = f.Bytes
				}
			}
			out.Records = append(out.Records, f)
			last = id
		}
		if e = errors.Join(e, rows.Err(), rows.Close()); e != nil {
			return e
		}
		return tx.Commit()
	})
	return
}

func statisticsOwner(ctx context.Context) error {
	if a, ok := ContextAuthority(ctx); ok && (a.Capability != AdminLibrary || !a.Principal.Allows(AdminLibrary)) {
		return ErrForbidden
	}
	return nil
}

// QueueStatisticsRebuild admits one durable library-local job. It intentionally
// has no source-root foreign key: empty and disconnected libraries work too.
func (s *Store) QueueStatisticsRebuild(ctx context.Context) (job string, err error) {
	if err = statisticsOwner(ctx); err != nil {
		return
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var state string
		var generation int64
		if err := tx.QueryRowContext(ctx, "SELECT generation,job_id,state FROM statistics_rebuild WHERE singleton=1").Scan(&generation, &job, &state); err != nil {
			return err
		}
		if state == "queued" || state == "running" {
			return nil
		}
		generation++
		job = fmt.Sprintf("statistics-%d", generation)
		var actor, revision any
		if a, ok := ContextAuthority(ctx); ok {
			actor, revision = a.Principal.ID, a.Principal.Revision
		}
		_, err := tx.ExecContext(ctx, "UPDATE statistics_rebuild SET generation=?,job_id=?,state='queued',actor_id=?,actor_revision=?,error='' WHERE singleton=1", generation, job, actor, revision)
		noteChange(ctx, ChangeStatistics)
		return err
	})
	return
}

// ClaimStatisticsRebuild resumes a queued/running job after process restart and
// revalidates the submitting owner's durable principal revision.
func (s *Store) ClaimStatisticsRebuild(ctx context.Context) (job string, actor *Authority, err error) {
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var id, revision sql.NullInt64
		err := tx.QueryRowContext(ctx, "SELECT job_id,actor_id,actor_revision FROM statistics_rebuild WHERE singleton=1 AND state IN ('queued','running')").Scan(&job, &id, &revision)
		if err != nil {
			return err
		}
		if id.Valid {
			p, err := scanPrincipal(tx.QueryRowContext(ctx, "SELECT "+principalColumns+" FROM principals WHERE id=?", id.Int64))
			if err != nil {
				return err
			}
			if p.Revision != revision.Int64 || !p.Allows(AdminLibrary) {
				_, err := tx.ExecContext(ctx, "UPDATE statistics_rebuild SET state='failed',error='Submitting owner authorization changed' WHERE singleton=1")
				job = ""
				return err
			}
			actor = &Authority{Principal: p, Capability: AdminLibrary, Action: "statistics.rebuild"}
		}
		_, err = tx.ExecContext(ctx, "UPDATE statistics_rebuild SET state='running',error='' WHERE singleton=1")
		return err
	})
	return
}

func (s *Store) FinishStatisticsRebuild(ctx context.Context, job, failure string) error {
	state := "completed"
	if failure != "" {
		state = "failed"
	}
	if strings.ContainsAny(failure, "\r\n") || len(failure) > 256 {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return changed(tx.ExecContext(ctx, "UPDATE statistics_rebuild SET state=?,error=? WHERE singleton=1 AND job_id=? AND state='running'", state, failure, job))
	})
}
