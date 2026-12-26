package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/importers/takeoutarchive"
	"github.com/otuschhoff/piclib/internal/source"
)

const (
	ArchiveMaxParts                 = 16
	ArchiveMaxPartBytes       int64 = 64 << 20
	ArchiveMaxInputBytes      int64 = 128 << 20
	ArchiveMaxExpanded        int64 = 512 << 20
	ArchiveDiskHeadroom       int64 = 128 << 20
	ArchiveGlobalSessions           = 4
	ArchiveOwnerSessions            = 2
	LocalArchiveMaxParts            = 64
	LocalArchiveMaxCompressed       = 256 << 30
	LocalArchiveMaxExpanded         = 512 << 30
)

// LocalArchiveLimits apply to desktop-local multi-part Takeout ZIP extraction
// from an already-authorized directory on disk (never HTTP uploads).
func LocalArchiveLimits() takeoutarchive.Limits {
	l := takeoutarchive.DefaultLimits()
	l.MaxParts, l.MaxEntries = LocalArchiveMaxParts, 200_000
	l.MaxDirectories, l.MaxDepth = 100_000, 32
	l.MaxFileBytes, l.MaxExpandedBytes = 2<<30, uint64(LocalArchiveMaxExpanded)
	l.MaxCompressedBytes, l.MaxMetadataBytes = LocalArchiveMaxCompressed, 256<<20
	return l
}

var ErrArchiveStage = errors.New("private archive staging requires an explicit owner managed-import action")

// ArchiveLimits are deliberately fixed for HTTP ingestion. Active and failed
// records reserve their entire input+expanded allowance until explicit discard:
// at most 2.5 GiB of payload globally and 1.25 GiB per owner, regardless of
// partial writes. An additional 128 MiB per stage is reserved for filesystem
// metadata/headroom; directory count is bounded separately.
func ArchiveLimits() takeoutarchive.Limits {
	l := takeoutarchive.DefaultLimits()
	l.MaxParts, l.MaxEntries = ArchiveMaxParts, 10_000
	l.MaxDirectories, l.MaxDepth = 4096, 16
	l.MaxFileBytes, l.MaxExpandedBytes = 128<<20, uint64(ArchiveMaxExpanded)
	l.MaxCompressedBytes, l.MaxMetadataBytes = ArchiveMaxInputBytes, 8<<20
	return l
}

type ArchiveStage struct {
	Root  source.Root
	Stamp source.DirectoryStamp
	Parts source.DirectoryStamp
}

type ArchivePart struct {
	Number    int
	State     string
	Bytes     int64
	Signature *source.Signature
	SHA256    string
}

type Archive struct {
	ID, State, Error     string
	PrincipalID          ID
	PrincipalRevision    int64
	ExpectedParts        int
	Revision             int64
	CreatedNS, UpdatedNS int64
	Stage                *ArchiveStage
	Expanded             *source.DirectoryStamp
	RootID               ID
	Evidence             *takeoutarchive.Report
	Parts                []ArchivePart
}

func archivePrincipal(ctx context.Context, q principalQuery) (Principal, error) {
	a, ok := ContextAuthority(ctx)
	if !ok || !a.Principal.Allows(AdminLibrary) {
		return Principal{}, ErrForbidden
	}
	if err := accessAdmin(ctx, q); err != nil {
		return Principal{}, err
	}
	return a.Principal, nil
}

const archiveColumns = "id,state,error,principal_id,principal_revision,expected_parts,revision,created_ns,updated_ns,stage,expanded,root_id,evidence"

func scanArchive(row scanner) (a Archive, err error) {
	var stage, expanded, evidence string
	var root sql.NullInt64
	err = row.Scan(&a.ID, &a.State, &a.Error, &a.PrincipalID, &a.PrincipalRevision, &a.ExpectedParts,
		&a.Revision, &a.CreatedNS, &a.UpdatedNS, &stage, &expanded, &root, &evidence)
	if err != nil {
		return a, err
	}
	if root.Valid {
		a.RootID, err = EncodeID(root.Int64)
	}
	if err == nil {
		err = json.Unmarshal([]byte(stage), &a.Stage)
	}
	if err == nil {
		err = json.Unmarshal([]byte(expanded), &a.Expanded)
	}
	if err == nil {
		err = json.Unmarshal([]byte(evidence), &a.Evidence)
	}
	a.Parts = []ArchivePart{}
	return a, err
}

func archiveOwned(ctx context.Context, q principalQuery, id string) (Archive, error) {
	p, err := archivePrincipal(ctx, q)
	if err != nil {
		return Archive{}, err
	}
	a, err := scanArchive(q.QueryRowContext(ctx, "SELECT "+archiveColumns+" FROM archive_sessions WHERE id=? AND principal_id=?", id, p.ID))
	return a, err
}

func archiveLibrary(ctx context.Context, q principalQuery) (string, error) {
	var database string
	if err := q.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&database); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(filepath.Dir(database))
}

func (s *Store) Archive(ctx context.Context, id string) (a Archive, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		a, err = archiveOwned(ctx, db, id)
		if err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT number,state,bytes,signature,sha256 FROM archive_parts WHERE archive_id=? ORDER BY number", id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var part ArchivePart
			var sig string
			if err := rows.Scan(&part.Number, &part.State, &part.Bytes, &sig, &part.SHA256); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(sig), &part.Signature); err != nil {
				return err
			}
			a.Parts = append(a.Parts, part)
		}
		return rows.Err()
	})
	return
}

func (s *Store) Archives(ctx context.Context) (out []Archive, err error) {
	out = []Archive{}
	var ids []string
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		p, err := archivePrincipal(ctx, db)
		if err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT id FROM archive_sessions WHERE principal_id=? ORDER BY created_ns,id LIMIT 256", p.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		a, err := s.Archive(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (s *Store) CreateArchive(ctx context.Context, id string, expected int) error {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id || expected < 1 || expected > ArchiveMaxParts {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := archivePrincipal(ctx, tx)
		if err != nil {
			return err
		}
		var count, owner, retained int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE state!='discarded'),
			count(*) FILTER(WHERE state!='discarded' AND principal_id=?),count(*) FROM archive_sessions`, p.ID).Scan(&count, &owner, &retained); err != nil {
			return err
		}
		if count >= ArchiveGlobalSessions || owner >= ArchiveOwnerSessions || retained >= 256 {
			return ErrBusy
		}
		now := time.Now().UnixNano()
		_, err = tx.ExecContext(ctx, `INSERT INTO archive_sessions(id,principal_id,principal_revision,expected_parts,state,created_ns,updated_ns)
			VALUES(?,?,?,?,'initializing',?,?)`, id, p.ID, p.Revision, expected, now, now)
		return err
	})
}

func archiveTransition(ctx context.Context, tx *sql.Tx, a Archive, next, code string) error {
	actor, ok := ContextAuthority(ctx)
	if !ok {
		return ErrForbidden
	}
	return changed(tx.ExecContext(ctx, `UPDATE archive_sessions SET state=?,error=?,principal_revision=?,revision=revision+1,updated_ns=?
		WHERE id=? AND principal_id=? AND revision=?`, next, code, actor.Principal.Revision, time.Now().UnixNano(), a.ID, a.PrincipalID, a.Revision))
}

func (s *Store) AttachArchiveStage(ctx context.Context, id string, stage ArchiveStage) error {
	if !filepath.IsAbs(stage.Root.Path) || filepath.Base(stage.Root.Path) != id ||
		stage.Root.Identity != stage.Stamp.Identity || stage.Stamp.Mode&0077 != 0 ||
		stage.Parts.Identity.Inode == 0 || stage.Parts.Identity.Device != stage.Root.Identity.Device || stage.Parts.Mode&0077 != 0 {
		return ErrInvariant
	}
	data, err := json.Marshal(stage)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State != "initializing" || a.Stage != nil {
			return ErrConflict
		}
		library, err := archiveLibrary(ctx, tx)
		if err != nil {
			return err
		}
		if stage.Root.Path != filepath.Join(library, "staging", "archives", id) {
			return ErrInvariant
		}
		if _, err := tx.ExecContext(ctx, "UPDATE archive_sessions SET stage=? WHERE id=?", string(data), id); err != nil {
			return err
		}
		return archiveTransition(ctx, tx, a, "incomplete", "missing_parts")
	})
}

// RecoverArchives is called only while the host's exclusive import lock is held.
// In-flight work from a previous process/request is never silently resumed.
func (s *Store) RecoverArchives(ctx context.Context) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := archivePrincipal(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE archive_sessions SET state='failed',error='interrupted',
			principal_revision=?,revision=revision+1,updated_ns=? WHERE principal_id=? AND state IN ('initializing','uploading','extracting')`, p.Revision, time.Now().UnixNano(), p.ID)
		return err
	})
}

func (s *Store) BeginArchiveUpload(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State != "incomplete" || a.Stage == nil {
			return ErrConflict
		}
		return archiveTransition(ctx, tx, a, "uploading", "")
	})
}

func (s *Store) ReserveArchivePart(ctx context.Context, id string, number int) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State != "uploading" || number < 1 || number > a.ExpectedParts {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO archive_parts(archive_id,number,state) VALUES(?,?,'creating')", id, number); err != nil {
			return err
		}
		return archiveTransition(ctx, tx, a, "uploading", "")
	})
}

func (s *Store) OwnArchivePart(ctx context.Context, id string, number int, sig source.Signature) error {
	if sig.Size != 0 {
		return ErrInvariant
	}
	data, err := json.Marshal(sig)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State != "uploading" {
			return ErrConflict
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE archive_parts SET signature=?,state='writing' WHERE archive_id=? AND number=? AND state='creating' AND signature='null'", string(data), id, number)); err != nil {
			return err
		}
		return archiveTransition(ctx, tx, a, "uploading", "")
	})
}

func (s *Store) CompleteArchivePart(ctx context.Context, id string, number int, sig source.Signature, hash string) error {
	if sig.Size <= 0 || sig.Size > ArchiveMaxPartBytes || !canonicalHash(hash) {
		return ErrInvariant
	}
	data, err := json.Marshal(sig)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State != "uploading" {
			return ErrConflict
		}
		var previous string
		if err := tx.QueryRowContext(ctx, "SELECT signature FROM archive_parts WHERE archive_id=? AND number=? AND state='writing'", id, number).Scan(&previous); err != nil {
			return err
		}
		var owned source.Signature
		if err := json.Unmarshal([]byte(previous), &owned); err != nil {
			return err
		}
		if !source.SameObject(owned, sig) {
			return ErrConflict
		}
		var total int64
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(sum(bytes),0) FROM archive_parts WHERE archive_id=?", id).Scan(&total); err != nil {
			return err
		}
		if sig.Size > ArchiveMaxInputBytes-total {
			return ErrBusy
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE archive_parts SET signature=?,bytes=?,sha256=?,state='complete' WHERE archive_id=? AND number=? AND state='writing'", string(data), sig.Size, hash, id, number)); err != nil {
			return err
		}
		return archiveTransition(ctx, tx, a, "uploading", "")
	})
}

func (s *Store) FinishArchiveUpload(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State != "uploading" {
			return ErrConflict
		}
		var complete, count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FILTER(WHERE state='complete'),count(*) FROM archive_parts WHERE archive_id=?", id).Scan(&complete, &count); err != nil {
			return err
		}
		if complete != count {
			return ErrConflict
		}
		next, code := "incomplete", "missing_parts"
		if complete == a.ExpectedParts {
			next, code = "uploaded", ""
		}
		return archiveTransition(ctx, tx, a, next, code)
	})
}

func (s *Store) BeginArchiveExtraction(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State != "uploaded" || a.Stage == nil || a.Expanded != nil {
			return ErrConflict
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM archive_parts WHERE archive_id=? AND state='complete' AND signature!='null'", id).Scan(&count); err != nil {
			return err
		}
		if count != a.ExpectedParts {
			return ErrConflict
		}
		return archiveTransition(ctx, tx, a, "extracting", "")
	})
}

func (s *Store) OwnArchiveExpanded(ctx context.Context, id string, stamp source.DirectoryStamp) error {
	data, err := json.Marshal(stamp)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State != "extracting" || a.Expanded != nil || stamp.Mode&0077 != 0 {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, "UPDATE archive_sessions SET expanded=? WHERE id=?", string(data), id); err != nil {
			return err
		}
		return archiveTransition(ctx, tx, a, "extracting", "")
	})
}

// CompleteArchive atomically publishes both the source grant and ready evidence.
// It uses the same transaction-scoped authorizer as Store.AuthorizeRoot.
func (s *Store) CompleteArchive(ctx context.Context, id string, root source.Root, evidence takeoutarchive.Report) (grant AuthorizedRoot, err error) {
	if !evidence.Complete || !canonicalHash(evidence.ManifestSHA256) || evidence.ExpandedBytes > uint64(ArchiveMaxExpanded) {
		return grant, ErrInvariant
	}
	data, err := json.Marshal(evidence)
	if err != nil {
		return grant, err
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State != "extracting" || a.Stage == nil || a.Expanded == nil ||
			root.Path != filepath.Join(a.Stage.Root.Path, "expanded") || root.Identity != a.Expanded.Identity ||
			evidence.ExpectedParts != a.ExpectedParts || len(evidence.Parts) != a.ExpectedParts {
			return ErrConflict
		}
		library, err := archiveLibrary(ctx, tx)
		if err != nil {
			return err
		}
		if a.Stage.Root.Path != filepath.Join(library, "staging", "archives", id) {
			return ErrArchiveStage
		}
		rows, err := tx.QueryContext(ctx, "SELECT number,bytes,sha256 FROM archive_parts WHERE archive_id=? AND state='complete' ORDER BY number", id)
		if err != nil {
			return err
		}
		index := 0
		for rows.Next() {
			var number int
			var size int64
			var hash string
			if err := rows.Scan(&number, &size, &hash); err != nil {
				rows.Close()
				return err
			}
			if index >= len(evidence.Parts) || number != index+1 ||
				evidence.Parts[index].Number != number || evidence.Parts[index].Size != size || evidence.Parts[index].SHA256 != hash {
				rows.Close()
				return ErrConflict
			}
			index++
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if index != a.ExpectedParts {
			return ErrConflict
		}
		if err := authorizeRoot(ctx, tx, root, &grant); err != nil {
			return err
		}
		if grant.Kind != "reference" {
			return ErrArchiveStage
		}
		if _, err := tx.ExecContext(ctx, "UPDATE archive_sessions SET root_id=?,evidence=? WHERE id=?", grant.ID, string(data), id); err != nil {
			return err
		}
		return archiveTransition(ctx, tx, a, "ready", "")
	})
	return
}

// CreateAndCompleteLocalArchive atomically registers a private staging session
// extracted directly from owner-authorized local Takeout ZIPs on disk.
func (s *Store) CreateAndCompleteLocalArchive(ctx context.Context, id string, expectedParts int, stage ArchiveStage, expanded source.DirectoryStamp, root source.Root, evidence takeoutarchive.Report) (grant AuthorizedRoot, err error) {
	if expectedParts < 1 || expectedParts > LocalArchiveMaxParts || !evidence.Complete ||
		!canonicalHash(evidence.ManifestSHA256) || evidence.ExpandedBytes > uint64(LocalArchiveMaxExpanded) ||
		stage.Stamp.Mode&0077 != 0 || expanded.Mode&0077 != 0 {
		return grant, ErrInvariant
	}
	stored := evidence
	if len(stored.Entries) > 500 {
		stored.Entries = stored.Entries[:500]
	}
	stageData, err := json.Marshal(stage)
	if err != nil {
		return grant, err
	}
	expandedData, err := json.Marshal(expanded)
	if err != nil {
		return grant, err
	}
	evidenceData, err := json.Marshal(stored)
	if err != nil {
		return grant, err
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := archivePrincipal(ctx, tx)
		if err != nil {
			return err
		}
		library, err := archiveLibrary(ctx, tx)
		if err != nil {
			return err
		}
		if stage.Root.Path != filepath.Join(library, "staging", "archives", id) ||
			root.Path != filepath.Join(stage.Root.Path, "expanded") || root.Identity != expanded.Identity {
			return ErrArchiveStage
		}
		if err := authorizeRoot(ctx, tx, root, &grant); err != nil {
			return err
		}
		if grant.Kind != "reference" {
			return ErrArchiveStage
		}
		now := time.Now().UnixNano()
		storedExpected := expectedParts
		if storedExpected > ArchiveMaxParts {
			storedExpected = ArchiveMaxParts
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO archive_sessions(id,principal_id,principal_revision,expected_parts,state,revision,stage,expanded,root_id,evidence,created_ns,updated_ns)
			VALUES(?,?,?,?,'ready',1,?,?,?,?,?,?)`,
			id, p.ID, p.Revision, storedExpected, string(stageData), string(expandedData), grant.ID, string(evidenceData), now, now)
		if err != nil {
			return err
		}
		// Note: archive_parts is for HTTP multipart uploads (capped at 64 MiB/part
		// by schema CHECK); local multi-GB Takeout ZIP parts are recorded in evidence.
		return nil
	})
	return grant, err
}

// ImportedArchiveParts returns a size -> sha256 -> RFC3339 timestamp index of
// all ZIP parts from completed (ready or discarded) Takeout archive sessions
// owned by the current principal.
func (s *Store) ImportedArchiveParts(ctx context.Context) (bySize map[int64]map[string]string, err error) {
	bySize = map[int64]map[string]string{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		p, err := archivePrincipal(ctx, db)
		if err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT evidence,updated_ns FROM archive_sessions WHERE principal_id=? AND state IN ('ready','discarded') AND evidence!='null'", p.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var raw string
			var updatedNS int64
			if err := rows.Scan(&raw, &updatedNS); err != nil {
				return err
			}
			var report takeoutarchive.Report
			if json.Unmarshal([]byte(raw), &report) != nil || !report.Complete {
				continue
			}
			ts := time.Unix(0, updatedNS).UTC().Format(time.RFC3339)
			for _, part := range report.Parts {
				if part.Size <= 0 || part.SHA256 == "" {
					continue
				}
				if bySize[part.Size] == nil {
					bySize[part.Size] = map[string]string{}
				}
				if prev := bySize[part.Size][part.SHA256]; prev == "" || ts > prev {
					bySize[part.Size][part.SHA256] = ts
				}
			}
		}
		return rows.Err()
	})
	return bySize, err
}

func (s *Store) FailArchive(ctx context.Context, id, code string) error {
	switch code {
	case "upload_failed", "unsafe_archive", "extraction_limit", "unsupported_archive", "interrupted", "staging_identity_changed", "disk_budget", "extraction_failed", "discard_failed":
	default:
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State == "discarding" {
			return archiveTransition(ctx, tx, a, "discarding", code)
		}
		if a.State == "ready" || a.State == "discarded" {
			return ErrConflict
		}
		return archiveTransition(ctx, tx, a, "failed", code)
	})
}

// ArchiveRoot remains true after discard, so a staging root can never be adopted
// as a managed destination or permanent reference source.
func (s *Store) ArchiveRoot(ctx context.Context, root ID) (staged bool, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		staged, err = archiveRoot(ctx, db, root)
		return err
	})
	return
}

func archiveRoot(ctx context.Context, q principalQuery, root ID) (bool, error) {
	var staged bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM archive_sessions WHERE root_id=?)", root).Scan(&staged)
	// Older-schema migration fixtures do not yet have archive records.
	if err != nil && strings.Contains(err.Error(), "no such table: archive_sessions") {
		var version int
		if checkErr := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); checkErr != nil {
			return false, checkErr
		}
		if version < 19 {
			return false, nil
		}
	}
	return staged, err
}

func archiveGrantAccess(ctx context.Context, q principalQuery, root AuthorizedRoot) error {
	staged, err := archiveRoot(ctx, q, root.ID)
	if err != nil || !staged {
		return err
	}
	var archiveID string
	if err := q.QueryRowContext(ctx, "SELECT id FROM archive_sessions WHERE root_id=?", root.ID).Scan(&archiveID); err != nil {
		return err
	}
	library, err := archiveLibrary(ctx, q)
	if err != nil {
		return err
	}
	// A restored/copied catalog cannot adopt another library's private stage,
	// including when a trusted background worker has no HTTP authority context.
	if root.Source.Path != filepath.Join(library, "staging", "archives", archiveID, "expanded") {
		return ErrArchiveStage
	}
	if _, ok := ContextAuthority(ctx); !ok {
		return nil
	}
	p, err := archivePrincipal(ctx, q)
	if err != nil {
		return err
	}
	var allowed bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM archive_sessions WHERE root_id=? AND principal_id=? AND state='ready')", root.ID, p.ID).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}

// ArchiveReadyRoot is for the parent's explicit owner classification/managed
// migration action, not ordinary scanning or reference-mode adoption.
func (s *Store) ArchiveReadyRoot(ctx context.Context, id string) (AuthorizedRoot, error) {
	a, err := s.Archive(ctx, id)
	if err != nil {
		return AuthorizedRoot{}, err
	}
	if a.State != "ready" || a.RootID == "" || a.Expanded == nil || a.Evidence == nil || !a.Evidence.Complete {
		return AuthorizedRoot{}, ErrConflict
	}
	grant, err := s.AuthorizedRoot(ctx, a.RootID)
	if err == nil && (!grant.Active || grant.Source.Identity != a.Expanded.Identity) {
		err = ErrConflict
	}
	if err == nil {
		stamp, stampErr := grant.Source.ArchiveStamp()
		if stampErr != nil || !source.SameDirectory(stamp, *a.Expanded) {
			err = errors.Join(ErrConflict, stampErr)
		}
	}
	return grant, err
}

func (s *Store) BeginArchiveDiscard(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State == "discarded" || a.State == "discarding" {
			return nil
		}
		if a.RootID != "" {
			if err := rootIdle(ctx, tx, a.RootID); err != nil {
				return err
			}
			var busy bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
				SELECT 1 FROM operations o,json_each(o.plan,'$.Files') f
				WHERE json_extract(f.value,'$.SourceRoot')=? AND o.state NOT IN ('completed','undone'))`, string(a.RootID)).Scan(&busy); err != nil {
				return err
			}
			if busy {
				return ErrBusy
			}
			if _, err := tx.ExecContext(ctx, "UPDATE authorized_roots SET active=0,revision=revision+1 WHERE root_id=?", a.RootID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE write_authorities SET active=0 WHERE root_id=?", a.RootID); err != nil {
				return err
			}
		}
		return archiveTransition(ctx, tx, a, "discarding", "")
	})
}

func (s *Store) FinishArchiveDiscard(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		a, err := archiveOwned(ctx, tx, id)
		if err != nil {
			return err
		}
		if a.State == "discarded" {
			return nil
		}
		if a.State != "discarding" {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, "UPDATE archive_sessions SET evidence='null' WHERE id=?", id); err != nil {
			return err
		}
		return archiveTransition(ctx, tx, a, "discarded", "")
	})
}
