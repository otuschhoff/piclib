package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/source"
)

const (
	ExactSortSHA256Asc      = "sha256_asc"
	ExactSortReclaimable    = "reclaimable_desc"
	ExactSortCopiesDesc     = "copies_desc"
	KeeperStrategyScore     = "score"
	KeeperStrategyRoot      = "prefer_root"
	KeeperStrategyPrefix    = "prefer_prefix"
	KeeperStrategyShortest  = "shortest_path"
	ConsolidationIdentical  = "identical"
	ConsolidationAuto       = "auto_consolidatable"
	ConsolidationConflict   = "has_conflicts"
	SkipReasonNoKeeper      = "no_keeper"
	SkipReasonUnavailable   = "unavailable"
	SkipReasonUnmanagedRoot = "unmanaged_root"
	SkipReasonSharedInode   = "shared_inode"
	SkipReasonWarnings      = "extraction_warnings"
	SkipReasonVersionMember = "version_member"
	SkipReasonMetaDiffers   = "metadata_differs"
	SkipReasonMetaConflict  = "metadata_conflict"

	maxExactGroupsPage  = 50
	maxExactMembersPage = 100
	defaultBatchGroups  = 200
	maxBatchGroups      = 500
	defaultBatchFiles   = 500
	maxBatchFiles       = 1000
	maxPlainDescription = 2048
	minDuplicateCopies  = 2
	rootKindManaged     = "managed"
	fileStatusPresent   = "present"
)

type ExactGroup struct {
	SHA256           string
	Bytes, Copies    int64
	ReclaimableBytes int64
	ManagedCopies    int64
	ActionableCopies int64
}

type ExactSummary struct {
	TotalGroups            int64
	TotalExtraCopies       int64
	TotalReclaimableBytes  int64
	ActionableManagedBytes int64
}

type ExactGroupQuery struct {
	After       string
	Offset      int
	Limit       int
	Sort        string
	ManagedOnly bool
	RootID      ID
	PathPrefix  string
	MinBytes    int64
}

const exactGroupsQuery = `SELECT o.sha256,min(f.size_bytes),count(*)
	FROM file_observations o INDEXED BY observation_hash
	JOIN file_instances f ON f.id=o.file_id
	JOIN authorized_roots a ON a.root_id=f.root_id
	JOIN representations r ON r.id=f.representation_id
	JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id
	WHERE o.sha256>? AND f.status!='retired' AND p.deleted=0 AND (p.private=0 OR ?)
	GROUP BY o.sha256 HAVING count(*)>1 AND min(f.size_bytes)=max(f.size_bytes)
	ORDER BY o.sha256 LIMIT ?`

func normalizeExactPrefix(prefix string) (string, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return "", nil
	}
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return "", nil
	}
	if err := source.Relative(prefix); err != nil {
		return "", ErrInvariant
	}
	return path.Clean(prefix), nil
}

func escapeLikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func buildExactGroupsCTE(q ExactGroupQuery, priv bool) (string, []any, error) {
	prefix, err := normalizeExactPrefix(q.PathPrefix)
	if err != nil {
		return "", nil, err
	}
	var args []any
	args = append(args, priv)
	having := []string{"count(*)>1", "min(f.size_bytes)=max(f.size_bytes)"}
	if q.ManagedOnly {
		having = append(having, "actionable_copies>0")
	}
	if q.RootID != "" {
		having = append(having, "sum(CASE WHEN f.root_id=? THEN 1 ELSE 0 END)>0")
		args = append(args, q.RootID)
	}
	if prefix != "" {
		having = append(having, "sum(CASE WHEN f.relative_path=? OR f.relative_path LIKE ? ESCAPE '\\' THEN 1 ELSE 0 END)>0")
		args = append(args, prefix, escapeLikePattern(prefix)+"/%")
	}
	if q.MinBytes > 0 {
		having = append(having, "min(f.size_bytes)>=?")
		args = append(args, q.MinBytes)
	}
	cte := `WITH exact_groups AS (
		SELECT o.sha256 AS sha256,
			min(f.size_bytes) AS bytes,
			count(*) AS copies,
			(count(*)-1)*min(f.size_bytes) AS reclaimable,
			sum(CASE WHEN f.status='present' AND coalesce(a.active,0)=1 AND rt.kind='managed' AND rt.forgotten=0 THEN 1 ELSE 0 END) AS managed_copies,
			CASE WHEN sum(CASE WHEN f.status='present' AND coalesce(a.active,0)=1 THEN 1 ELSE 0 END)>1
				THEN min(
					sum(CASE WHEN f.status='present' AND coalesce(a.active,0)=1 AND rt.kind='managed' AND rt.forgotten=0 THEN 1 ELSE 0 END),
					sum(CASE WHEN f.status='present' AND coalesce(a.active,0)=1 THEN 1 ELSE 0 END)-1
				)
				ELSE 0 END AS actionable_copies
		FROM file_observations o INDEXED BY observation_hash
		JOIN file_instances f ON f.id=o.file_id
		JOIN roots rt ON rt.id=f.root_id
		LEFT JOIN authorized_roots a ON a.root_id=f.root_id
		JOIN representations r ON r.id=f.representation_id
		JOIN photo_versions v ON v.id=r.version_id
		JOIN photos p ON p.id=v.photo_id
		WHERE f.status!='retired' AND p.deleted=0 AND (p.private=0 OR ?)
		GROUP BY o.sha256
		HAVING ` + strings.Join(having, " AND ") + `
	)`
	return cte, args, nil
}

func (s *Store) ExactGroupsPage(ctx context.Context, q ExactGroupQuery) ([]ExactGroup, ExactSummary, bool, error) {
	if q.Limit < 1 || q.Limit > maxExactGroupsPage || q.Offset < 0 || q.Offset > 10000000 || q.MinBytes < 0 {
		return nil, ExactSummary{}, false, ErrInvariant
	}
	if q.After != "" && !canonicalHash(q.After) {
		return nil, ExactSummary{}, false, ErrInvariant
	}
	switch q.Sort {
	case "", ExactSortSHA256Asc, ExactSortReclaimable, ExactSortCopiesDesc:
	default:
		return nil, ExactSummary{}, false, ErrInvariant
	}
	if q.After != "" && q.Sort != "" && q.Sort != ExactSortSHA256Asc {
		return nil, ExactSummary{}, false, ErrInvariant
	}
	cte, baseArgs, err := buildExactGroupsCTE(q, privateAccess(ctx))
	if err != nil {
		return nil, ExactSummary{}, false, err
	}
	out := []ExactGroup{}
	var summary ExactSummary
	more := false
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := db.QueryRowContext(ctx, cte+`
			SELECT count(*),
				coalesce(sum(copies-1),0),
				coalesce(sum(reclaimable),0),
				coalesce(sum(actionable_copies*bytes),0)
			FROM exact_groups`, baseArgs...).Scan(
			&summary.TotalGroups,
			&summary.TotalExtraCopies,
			&summary.TotalReclaimableBytes,
			&summary.ActionableManagedBytes,
		); err != nil {
			return err
		}
		pageArgs := append([]any{}, baseArgs...)
		where := ""
		if q.After != "" {
			where = " WHERE sha256>?"
			pageArgs = append(pageArgs, q.After)
		}
		orderBy := "ORDER BY sha256 ASC"
		switch q.Sort {
		case ExactSortReclaimable:
			orderBy = "ORDER BY reclaimable DESC, sha256 ASC"
		case ExactSortCopiesDesc:
			orderBy = "ORDER BY copies DESC, reclaimable DESC, sha256 ASC"
		}
		pageArgs = append(pageArgs, q.Limit+1, q.Offset)
		rows, err := db.QueryContext(ctx, cte+`
			SELECT sha256,bytes,copies,reclaimable,managed_copies,actionable_copies
			FROM exact_groups`+where+` `+orderBy+` LIMIT ? OFFSET ?`, pageArgs...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var g ExactGroup
			if err := rows.Scan(&g.SHA256, &g.Bytes, &g.Copies, &g.ReclaimableBytes, &g.ManagedCopies, &g.ActionableCopies); err != nil {
				return errors.Join(err, rows.Close())
			}
			if len(out) == q.Limit {
				more = true
				break
			}
			out = append(out, g)
		}
		return errors.Join(rows.Err(), rows.Close())
	})
	return out, summary, more, err
}

func (s *Store) ExactGroups(ctx context.Context, after string, limit int) ([]ExactGroup, error) {
	out, _, _, err := s.ExactGroupsPage(ctx, ExactGroupQuery{After: after, Limit: limit, Sort: ExactSortSHA256Asc})
	return out, err
}

type ExactMember struct {
	File          ObservedFile
	Version       ID
	Number        int
	Role          string
	CaptureDate   string
	Description   string
	TagCount      int
	AlbumCount    int
	CommentCount  int
	HasLocation   bool
	Preferred     bool
	RawAvailable  bool
	MetadataCount int64
	Score         int64
	Reasons       []string
}

func (s *Store) ExactMembers(ctx context.Context, hash string, offset, limit int) (out []ExactMember, err error) {
	if !canonicalHash(hash) || offset < 0 || offset > 10000000 || limit < 1 || limit > 100 {
		return nil, ErrInvariant
	}
	out = []ExactMember{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT `+observedColumns+`,v.id,v.number,r.role,coalesce(pv.date_key,''),
			p.description,
			(SELECT count(*) FROM photo_tags pt JOIN tags t ON t.id=pt.tag_id WHERE pt.photo_id=p.id AND t.deleted=0),
			(SELECT count(*) FROM album_photos ap JOIN albums al ON al.id=ap.album_id WHERE ap.photo_id=p.id AND al.deleted=0 AND al.kind='manual'),
			(SELECT count(*) FROM comments cm WHERE cm.photo_id=p.id AND cm.deleted=0),
			coalesce(pv.location_state='located',0),
			coalesce((p.preferred_version_id=v.id AND v.preferred_representation_id=r.id),0),
			EXISTS(SELECT 1 FROM representations rr JOIN photo_versions vv ON vv.id=rr.version_id JOIN file_instances rf ON rf.representation_id=rr.id WHERE vv.photo_id=p.id AND rr.role='raw' AND rf.status='present'),
			(SELECT count(DISTINCT field) FROM metadata_values m WHERE m.photo_id=p.id AND m.accepted=1),
			(CASE WHEN f.status='present' THEN 1000000 ELSE 0 END+
			 CASE WHEN coalesce(json_array_length(json_extract(o.extraction,'$.warnings')),0)>0 THEN -100000 ELSE 0 END+
			 CASE WHEN p.preferred_version_id=v.id AND v.preferred_representation_id=r.id THEN 10000 ELSE 0 END+
			 CASE WHEN EXISTS(SELECT 1 FROM representations rr JOIN photo_versions vv ON vv.id=rr.version_id JOIN file_instances rf ON rf.representation_id=rr.id WHERE vv.photo_id=p.id AND rr.role='raw' AND rf.status='present') THEN 1000 ELSE 0 END+
			 CASE WHEN trim(p.description)!='' AND lower(trim(p.description)) NOT IN ('(no name)','(noname)','no name','noname','unnamed','untitled','photo') THEN 500 ELSE 0 END+
			 min((SELECT count(DISTINCT field) FROM metadata_values m WHERE m.photo_id=p.id AND m.accepted=1),999)) AS score
			`+observedJoin+` JOIN photos p ON p.id=v.photo_id LEFT JOIN photo_views pv ON pv.photo_id=p.id
			WHERE o.sha256=? AND p.deleted=0 AND f.status!='retired' AND (p.private=0 OR ?)
			ORDER BY score DESC,p.id ASC,f.id ASC LIMIT ? OFFSET ?`, hash, privateAccess(ctx), limit, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m ExactMember
			var sig, data string
			f := &m.File
			if err := rows.Scan(&f.ID, &f.RepresentationID, &f.RootID, &f.RelativePath, &f.Status, &f.SizeBytes, &f.ModifiedNS, &f.Revision, &f.PhotoID, &sig, &f.SHA256, &f.Pipeline, &data, &f.Orientation, &m.Version, &m.Number, &m.Role, &m.CaptureDate, &m.Description, &m.TagCount, &m.AlbumCount, &m.CommentCount, &m.HasLocation, &m.Preferred, &m.RawAvailable, &m.MetadataCount, &m.Score); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(sig), &f.Signature); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(data), &f.Extraction); err != nil {
				return err
			}
			// Award name quality bonus from filename when explicit description is absent/placeholder:
			// Tier 2 (human title) = +500, Tier 1 (original/camera stem like P9040387) = +250, Tier 0 (unnamed) = 0.
			sqlHadDescBonus := strings.TrimSpace(m.Description) != "" && !dupPlaceholderExact[strings.ToLower(strings.TrimSpace(m.Description))] && strings.ToLower(strings.TrimSpace(m.Description)) != "photo"
			nameTier, _ := PhotoNameTier(m.Description, f.RelativePath)
			if !sqlHadDescBonus {
				if nameTier == 2 {
					m.Score += 500
				} else if nameTier == 1 {
					m.Score += 250
				}
			}
			m.Reasons = []string{"Exact bytes have equal resolution; no visual score permits removal"}
			if f.Status == "present" {
				m.Reasons = append(m.Reasons, "Catalog reports file present; live bytes must still be verified")
			} else {
				m.Reasons = append(m.Reasons, "Unavailable file is not a cleanup keeper")
			}
			if m.Preferred {
				m.Reasons = append(m.Reasons, "User-preferred version and representation")
			}
			if m.RawAvailable {
				m.Reasons = append(m.Reasons, "Photo also has a catalog-present RAW file (live availability still needs verification)")
			}
			if nameTier == 2 {
				m.Reasons = append(m.Reasons, "Has meaningful title")
			} else if nameTier == 1 {
				m.Reasons = append(m.Reasons, "Has original filename (preferred over unnamed)")
			}
			m.Reasons = append(m.Reasons, fmt.Sprintf("%d preserved accepted metadata fields (not proof of conflict-free completeness)", m.MetadataCount))
			if len(f.Extraction.Warnings) > 0 {
				m.Reasons = append(m.Reasons, "Extraction warnings: inspect before choosing")
			}
			out = append(out, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Score != out[j].Score {
				return out[i].Score > out[j].Score
			}
			if cmp := compareCatalogID(out[i].File.PhotoID, out[j].File.PhotoID); cmp != 0 {
				return cmp < 0
			}
			return compareCatalogID(out[i].File.ID, out[j].File.ID) < 0
		})
		return nil
	})
	return
}

// MergeDuplicateMetadata copies explicitly selected values without erasing either
// photo's metadata history. The user override records the original value ID.
func (s *Store) MergeDuplicateMetadata(ctx context.Context, from, to ID, fromRevision, toRevision int64, ids []int64) error {
	if from == to || fromRevision <= 0 || toRevision <= 0 || len(ids) < 1 || len(ids) > 5 {
		return ErrInvariant
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, from, to); err != nil {
			return err
		}
		var private bool
		if err := tx.QueryRowContext(ctx, "SELECT private FROM photos WHERE id=?", from).Scan(&private); err != nil {
			return err
		}
		if private {
			result, err := tx.ExecContext(ctx, "UPDATE photos SET private=1 WHERE id=? AND private=0", to)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if count != 0 {
				if _, err := tx.ExecContext(ctx, "UPDATE library_info SET privacy_revision=privacy_revision+1 WHERE singleton=1"); err != nil {
					return err
				}
			}
		}
		var current int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM photos WHERE id=? AND deleted=0", from).Scan(&current); err != nil {
			return err
		}
		if current != fromRevision {
			return ErrConflict
		}
		var zone string
		if err := tx.QueryRowContext(ctx, "SELECT timezone FROM library_info WHERE singleton=1").Scan(&zone); err != nil {
			return err
		}
		seen := map[string]bool{}
		tagBefore, err := captureTagState(ctx, tx, nil, []ID{to})
		if err != nil {
			return err
		}
		priorTags, err := tagPhotoIDs(ctx, tx, to)
		if err != nil {
			return err
		}
		for _, id := range ids {
			var field, value, sourceRevision, sourceRef string
			if err := tx.QueryRowContext(ctx, `SELECT field,value_json,source_revision,source_ref
				FROM metadata_values WHERE id=? AND photo_id=? AND accepted=1`, id, from).
				Scan(&field, &value, &sourceRevision, &sourceRef); err != nil {
				return err
			}
			if value == "null" {
				return ErrInvalidMetadata
			}
			if seen[field] {
				return ErrInvariant
			}
			seen[field] = true
			var edit MetadataEdit
			switch field {
			case "description":
				var v string
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				markdown := sourceRef == overrideRef && strings.HasPrefix(sourceRevision, descriptionMarkdownRevision)
				if !markdown && !text(v, 2048) {
					return ErrInvalidMetadata
				}
				prior, revision, err := readPhotoDescription(ctx, tx, to)
				if err != nil {
					return err
				}
				if revision != toRevision {
					return ErrConflict
				}
				next := changeState{Text: v, Markdown: markdown}
				_, caption, err := renderDescription(next)
				if err != nil {
					return err
				}
				if err := writePhotoDescription(ctx, tx, to, revision+1, next, caption); err != nil {
					return err
				}
				if err := recordDescriptionChange(ctx, tx, to, revision+1, prior, next); err != nil {
					return err
				}
				continue
			case "tags":
				var v []string
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				edit.Tags = &v
			case "rating":
				var v int
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				edit.Rating = &v
			case "capture_date":
				var v DateInput
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				edit.Date = &v
			case "location":
				var v Location
				if err := json.Unmarshal([]byte(value), &v); err != nil {
					return errors.Join(ErrInvalidMetadata, err)
				}
				edit.Location = &v
			default:
				return ErrInvariant
			}
			values, err := edit.values(zone)
			if err != nil {
				return errors.Join(ErrInvalidMetadata, err)
			}
			value = string(values[field])
			if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND version_id IS NULL AND representation_id IS NULL AND field=? AND source_kind='user' AND source_ref=? AND accepted=1`, to, field, overrideRef); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(?,?,?,'user',?,?,1)`, to, field, value, overrideRef, "duplicate-merge:"+string(from)+":"+strconv.FormatInt(id, 10)); err != nil {
				return err
			}
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", to, toRevision)); err != nil {
			return err
		}
		if seen["tags"] {
			return recordMetadataTagHistory(ctx, tx, to, tagBefore, priorTags, "replace")
		}
		return nil
	})
}

type BatchCleanupRule struct {
	Strategy                  string
	PreferredRootID           ID
	PreferredPrefix           string
	AllowVersionRemoval       bool
	ConsolidateNonConflicting bool
	Hashes                    []string
	Query                     ExactGroupQuery
	MaxGroups                 int
	MaxFiles                  int
}

type BatchCleanupItem struct {
	SHA256               string
	Bytes                int64
	Keeper               ExactMember
	Remove               ExactMember
	ConsolidationSummary string
}

type DuplicateConsolidationAnalysis struct {
	Status                   string
	MissingFields            []string
	ResolvedDescription      string
	PreferEarlierCaptureDate bool
	AddedTags                []string
	AddedAlbums              []ID
	AddedComments            int
	Conflicts                []string
	Summary                  string
}

// IsPlausibleCaptureTime reports whether t is a plausible photo capture timestamp
// rather than an epoch/corrupt placeholder (<= 1970, FAT/ZIP 1980-01-01 00:00:00,
// or more than 24h in the future).
func IsPlausibleCaptureTime(t, now time.Time) bool {
	if t.IsZero() {
		return false
	}
	u := t.UTC()
	if u.Year() <= 1970 {
		return false
	}
	if u.Year() == 1980 && u.Month() == time.January && u.Day() == 1 && u.Hour() == 0 && u.Minute() == 0 && u.Second() == 0 {
		return false
	}
	if !now.IsZero() && u.After(now.UTC().Add(24*time.Hour)) {
		return false
	}
	return true
}

func parseStoredCaptureTime(rawJSON string) (time.Time, bool) {
	if strings.TrimSpace(rawJSON) == "" {
		return time.Time{}, false
	}
	var dv DateValue
	if err := json.Unmarshal([]byte(rawJSON), &dv); err != nil || dv.Precision == "unknown" {
		return time.Time{}, false
	}
	if dv.UTC != nil && strings.TrimSpace(*dv.UTC) != "" {
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*dv.UTC)); err == nil {
			return t.UTC(), true
		}
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(*dv.UTC)); err == nil {
			return t.UTC(), true
		}
	}
	if def, ok := dateLayouts[dv.Precision]; ok && strings.TrimSpace(dv.Local) != "" {
		if t, err := time.Parse(def.layout, strings.TrimSpace(dv.Local)); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

var (
	dupPlaceholderExact = map[string]bool{
		"": true, "(no name)": true, "(noname)": true, "no name": true, "noname": true,
		"unnamed": true, "untitled": true, "undated": true,
	}
	dupCameraStemRe    = regexp.MustCompile(`(?i)^(?:img|pxl|dsc|dscn|dscf|mvimg|vid|mov|cimg|sam|wa|p\d{6,}|screenshot|bildschirmfoto|whatsapp\s*image|signal|burst|pano|hdr|raw)(?:[\s\-_.]*\d[\d\s\-_.]*(?:wa\d+|hdr|mp|burst\d*|cover)?)+(?:\s*\(\d+\))?$`)
	dupDateOnlyRe      = regexp.MustCompile(`^(?:19|20)\d{2}[\s\-_.:T]*(?:\d{2}[\s\-_.:T]*){1,6}(?:\(\d+\))?$`)
	dupHexOnlyRe       = regexp.MustCompile(`(?i)^[0-9a-f]{16,}$|^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	dupTrailingTokenRe = regexp.MustCompile(`(?i)(?:\s*-\s*v\d+)?\s*\([a-z0-9]{1,8}\)\s*$`)
	dupTrailingExtRe   = regexp.MustCompile(`(?i)\.(?:jpe?g|png|tiff?|orf|heic|webp|gif)$`)
	dupLeadingDateRe   = regexp.MustCompile(`^(?:(?:19|20)\d{2}[-_.]\d{2}[-_.]\d{2})(?:\s*[-_T ]\s*\d{2}[-_.:]\d{2}(?:[-_.:]\d{2})?)?\s*[-_ ]+\s*`)
	dupLeadingUndated  = regexp.MustCompile(`(?i)^undated\s*[-_]+\s*`)
)

// IsUnnamedPhotoName reports whether s is literally empty or an unnamed
// placeholder like "(no name)", "(noname)", "untitled", or "undated".
func IsUnnamedPhotoName(s string) bool {
	trimmed := strings.TrimSpace(s)
	trimmed = strings.TrimSpace(dupTrailingExtRe.ReplaceAllString(trimmed, ""))
	return dupPlaceholderExact[strings.ToLower(trimmed)]
}

// IsPlaceholderPhotoName reports whether s is empty, "(no name)"/"(noname)",
// a bare camera/device filename stem (IMG_1234, PXL_..., DSC...), a pure
// date/timestamp, or a raw hex/UUID token rather than a human-chosen title.
func IsPlaceholderPhotoName(s string) bool {
	trimmed := strings.TrimSpace(s)
	trimmed = strings.TrimSpace(dupTrailingExtRe.ReplaceAllString(trimmed, ""))
	if dupPlaceholderExact[strings.ToLower(trimmed)] {
		return true
	}
	return dupCameraStemRe.MatchString(trimmed) || dupDateOnlyRe.MatchString(trimmed) || dupHexOnlyRe.MatchString(trimmed)
}

func cleanCandidateStemFromPath(relPath string) string {
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/"))
	if base == "" || base == "." || base == "/" {
		return ""
	}
	if ext := path.Ext(base); ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	candidate := strings.TrimSpace(base)
	for range 3 {
		next := strings.TrimSpace(dupTrailingTokenRe.ReplaceAllString(candidate, ""))
		next = strings.TrimSpace(dupTrailingExtRe.ReplaceAllString(next, ""))
		if next == candidate {
			break
		}
		candidate = next
	}
	candidate = strings.TrimSpace(dupLeadingDateRe.ReplaceAllString(candidate, ""))
	candidate = strings.TrimSpace(dupLeadingUndated.ReplaceAllString(candidate, ""))
	return strings.Trim(candidate, " \t-_.,")
}

// ExtractOriginalStemFromPath extracts any non-empty original stem from a path
// (including camera stems like "P9040387" or "IMG_1234"), returning "" only
// when the stem is literally unnamed (e.g. "(no name)" or empty).
func ExtractOriginalStemFromPath(relPath string) string {
	candidate := cleanCandidateStemFromPath(relPath)
	if IsUnnamedPhotoName(candidate) {
		return ""
	}
	return candidate
}

// ExtractMeaningfulNameFromPath extracts a human-chosen title from a managed or
// ordinary relative photo path (e.g. "2021-08-01 - 10-52-40 - Beach Sunset - v1 (abc).jpg"
// -> "Beach Sunset"), returning "" if only dates, camera stems, or "(no name)" remain.
func ExtractMeaningfulNameFromPath(relPath string) string {
	candidate := cleanCandidateStemFromPath(relPath)
	if IsPlaceholderPhotoName(candidate) {
		return ""
	}
	return candidate
}

// PhotoNameTier classifies a photo's best available name into 3 tiers:
// 2 = human-chosen title, 1 = original/camera filename stem (e.g. P9040387),
// 0 = literally unnamed ("(no name)" / empty).
func PhotoNameTier(description, relPath string) (int, string) {
	desc := strings.TrimSpace(description)
	if !IsPlaceholderPhotoName(desc) {
		return 2, desc
	}
	if title := ExtractMeaningfulNameFromPath(relPath); title != "" {
		return 2, title
	}
	if !IsUnnamedPhotoName(desc) {
		return 1, desc
	}
	if stem := ExtractOriginalStemFromPath(relPath); stem != "" {
		return 1, stem
	}
	return 0, ""
}

func compareCatalogID(a, b ID) int {
	ai, aErr := a.Int64()
	bi, bErr := b.Int64()
	if aErr == nil && bErr == nil {
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
		return 0
	}
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(string(a), string(b))
}

type BatchCleanupSkip struct {
	SHA256 string
	File   ExactMember
	Reason string
	Detail string
}

type BatchCleanupPreview struct {
	CatalogRevision       int64
	Items                 []BatchCleanupItem
	Skipped               []BatchCleanupSkip
	TotalGroupsExamined   int
	TotalReclaimableBytes int64
	Truncated             bool
}

type photoFingerprint struct {
	description  string
	explicitName string
	pathName     string
	originalStem string
	fields       map[string]string
	fieldIDs     map[string]int64
	fieldMeta    map[string][2]string // [source_ref, source_revision]
	tags         map[ID]bool
	tagNames     []string
	tagKeys      map[string]bool
	albums       map[ID]bool
	comments     int
}

type fingerprintQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readPhotoFingerprint(ctx context.Context, db fingerprintQueryer, id ID) (photoFingerprint, error) {
	fp := photoFingerprint{
		fields:    map[string]string{},
		fieldIDs:  map[string]int64{},
		fieldMeta: map[string][2]string{},
		tags:      map[ID]bool{},
		tagKeys:   map[string]bool{},
		albums:    map[ID]bool{},
	}
	if err := db.QueryRowContext(ctx, "SELECT description FROM photos WHERE id=? AND deleted=0", id).Scan(&fp.description); err != nil {
		return fp, err
	}
	rows, err := db.QueryContext(ctx, "SELECT id,field,value_json,source_ref,source_revision FROM metadata_values WHERE photo_id=? AND accepted=1 ORDER BY id ASC", id)
	if err != nil {
		return fp, err
	}
	for rows.Next() {
		var mid int64
		var field, val, sref, srev string
		if err := rows.Scan(&mid, &field, &val, &sref, &srev); err != nil {
			return fp, errors.Join(err, rows.Close())
		}
		if val != "" && val != "null" && val != "[]" && val != `""` {
			fp.fields[field] = val
			fp.fieldIDs[field] = mid
			fp.fieldMeta[field] = [2]string{sref, srev}
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fp, err
	}
	if rawTags, ok := fp.fields["tags"]; ok {
		var list []string
		if err := json.Unmarshal([]byte(rawTags), &list); err == nil {
			for _, t := range list {
				trimmed := strings.TrimSpace(t)
				key := strings.ToLower(trimmed)
				if trimmed != "" && !fp.tagKeys[key] {
					fp.tagKeys[key] = true
					fp.tagNames = append(fp.tagNames, trimmed)
				}
			}
		}
	}
	rows, err = db.QueryContext(ctx, "SELECT pt.tag_id,t.label FROM photo_tags pt JOIN tags t ON t.id=pt.tag_id WHERE pt.photo_id=? AND t.deleted=0 ORDER BY t.label ASC", id)
	if err != nil {
		return fp, err
	}
	for rows.Next() {
		var tid ID
		var label string
		if err := rows.Scan(&tid, &label); err != nil {
			return fp, errors.Join(err, rows.Close())
		}
		fp.tags[tid] = true
		trimmed := strings.TrimSpace(label)
		key := strings.ToLower(trimmed)
		if trimmed != "" && !fp.tagKeys[key] {
			fp.tagKeys[key] = true
			fp.tagNames = append(fp.tagNames, trimmed)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fp, err
	}
	rows, err = db.QueryContext(ctx, "SELECT album_id FROM album_photos WHERE photo_id=? ORDER BY album_id ASC", id)
	if err != nil {
		return fp, err
	}
	for rows.Next() {
		var aid ID
		if err := rows.Scan(&aid); err != nil {
			return fp, errors.Join(err, rows.Close())
		}
		fp.albums[aid] = true
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fp, err
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM comments WHERE photo_id=? AND deleted=0", id).Scan(&fp.comments); err != nil {
		return fp, err
	}
	if !IsPlaceholderPhotoName(fp.description) {
		fp.explicitName = strings.TrimSpace(fp.description)
	} else {
		if !IsUnnamedPhotoName(fp.description) {
			fp.originalStem = strings.TrimSpace(fp.description)
		}
		prows, err := db.QueryContext(ctx, `SELECT f.relative_path FROM file_instances f
			JOIN representations r ON r.id=f.representation_id
			JOIN photo_versions v ON v.id=r.version_id
			WHERE v.photo_id=? AND f.status!='retired'
			ORDER BY (f.status='present') DESC, f.id ASC LIMIT 8`, id)
		if err != nil {
			return fp, err
		}
		for prows.Next() {
			var rel string
			if err := prows.Scan(&rel); err != nil {
				return fp, errors.Join(err, prows.Close())
			}
			if fp.pathName == "" {
				if name := ExtractMeaningfulNameFromPath(rel); name != "" {
					fp.pathName = name
				}
			}
			if fp.originalStem == "" {
				if stem := ExtractOriginalStemFromPath(rel); stem != "" {
					fp.originalStem = stem
				}
			}
			if fp.pathName != "" && fp.originalStem != "" {
				break
			}
		}
		if err := errors.Join(prows.Err(), prows.Close()); err != nil {
			return fp, err
		}
	}
	return fp, nil
}

func analyzePhotoConsolidation(src, dst photoFingerprint) DuplicateConsolidationAnalysis {
	var out DuplicateConsolidationAnalysis
	if src.comments > 0 {
		out.Conflicts = append(out.Conflicts, "comments")
		out.AddedComments = src.comments
	}
	// 3-tier name precedence:
	// Tier 2 (explicit): non-placeholder catalog description.
	// Tier 2 (path): meaningful human filename title when neither has an explicit title.
	// Tier 1 (original stem): camera/original filename stem (e.g. P9040387, IMG_1234)
	// over a literally unnamed "(no name)" keeper.
	switch {
	case src.explicitName != "" && dst.explicitName == "":
		out.MissingFields = append(out.MissingFields, "description")
		out.ResolvedDescription = src.explicitName
	case src.explicitName != "" && dst.explicitName != "":
		if !strings.EqualFold(src.explicitName, dst.explicitName) {
			out.Conflicts = append(out.Conflicts, "description")
		}
	case src.explicitName == "" && dst.explicitName == "" && src.pathName != "" && dst.pathName == "":
		out.MissingFields = append(out.MissingFields, "description")
		out.ResolvedDescription = src.pathName
	case src.explicitName == "" && dst.explicitName == "" && src.pathName == "" && dst.pathName == "" && src.originalStem != "" && dst.originalStem == "":
		out.MissingFields = append(out.MissingFields, "description")
		out.ResolvedDescription = src.originalStem
	}
	now := time.Now().UTC()
	for _, field := range []string{"rating", "capture_date", "location"} {
		sv := src.fields[field]
		dv := dst.fields[field]
		if field == "rating" {
			if sv == "0" {
				sv = ""
			}
			if dv == "0" {
				dv = ""
			}
		}
		if sv == "" {
			continue
		}
		if field == "capture_date" {
			st, sok := parseStoredCaptureTime(sv)
			dt, dok := parseStoredCaptureTime(dv)
			sPlausible := sok && IsPlausibleCaptureTime(st, now)
			dPlausible := dok && IsPlausibleCaptureTime(dt, now)
			if dv == "" {
				if sPlausible || !sok {
					out.MissingFields = append(out.MissingFields, field)
				}
				continue
			}
			if sv == dv {
				continue
			}
			// Replace an implausible keeper date (e.g. 1970) with a plausible source date.
			if sPlausible && !dPlausible {
				out.MissingFields = append(out.MissingFields, field)
				continue
			}
			// Never overwrite a plausible keeper date with an implausible source date (e.g. 1970).
			if !sPlausible && dPlausible {
				continue
			}
			out.Conflicts = append(out.Conflicts, field)
			if sPlausible && dPlausible && st.Before(dt) {
				out.PreferEarlierCaptureDate = true
			}
			continue
		}
		if dv == "" {
			out.MissingFields = append(out.MissingFields, field)
		} else if sv != dv {
			out.Conflicts = append(out.Conflicts, field)
		}
	}
	for _, t := range src.tagNames {
		if !dst.tagKeys[strings.ToLower(t)] {
			out.AddedTags = append(out.AddedTags, t)
		}
	}
	for aid := range src.albums {
		if !dst.albums[aid] {
			out.AddedAlbums = append(out.AddedAlbums, aid)
		}
	}
	slices.Sort(out.AddedAlbums)

	if len(out.Conflicts) > 0 {
		out.Status = ConsolidationConflict
		out.Summary = formatConsolidationSummary(out.AddedTags, out.AddedAlbums, out.MissingFields, out.ResolvedDescription, out.AddedComments)
		return out
	}
	if len(out.MissingFields) == 0 && len(out.AddedTags) == 0 && len(out.AddedAlbums) == 0 {
		out.Status = ConsolidationIdentical
		return out
	}
	out.Status = ConsolidationAuto
	out.Summary = formatConsolidationSummary(out.AddedTags, out.AddedAlbums, out.MissingFields, out.ResolvedDescription, 0)
	return out
}

func formatConsolidationSummary(tags []string, albums []ID, missing []string, resolvedName string, comments int) string {
	var parts []string
	for _, f := range missing {
		if f == "description" && resolvedName != "" {
			parts = append(parts, fmt.Sprintf("+name %q", resolvedName))
		} else {
			parts = append(parts, "+"+f)
		}
	}
	if len(tags) == 1 {
		parts = append(parts, "+1 tag")
	} else if len(tags) > 1 {
		parts = append(parts, fmt.Sprintf("+%d tags", len(tags)))
	}
	if len(albums) == 1 {
		parts = append(parts, "+1 album")
	} else if len(albums) > 1 {
		parts = append(parts, fmt.Sprintf("+%d albums", len(albums)))
	}
	if comments == 1 {
		parts = append(parts, "+1 comment")
	} else if comments > 1 {
		parts = append(parts, fmt.Sprintf("+%d comments", comments))
	}
	return strings.Join(parts, ", ")
}

func (s *Store) AnalyzeDuplicateMetadata(ctx context.Context, from, to ID) (DuplicateConsolidationAnalysis, error) {
	if from == to {
		return DuplicateConsolidationAnalysis{Status: ConsolidationIdentical}, nil
	}
	var out DuplicateConsolidationAnalysis
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		src, err := readPhotoFingerprint(ctx, db, from)
		if err != nil {
			return err
		}
		dst, err := readPhotoFingerprint(ctx, db, to)
		if err != nil {
			return err
		}
		out = analyzePhotoConsolidation(src, dst)
		return nil
	})
	return out, err
}

func propagatePhotoPrivacy(ctx context.Context, tx *sql.Tx, fromPrivate bool, to ID) (bool, error) {
	if !fromPrivate {
		return false, nil
	}
	result, err := tx.ExecContext(ctx, "UPDATE photos SET private=1 WHERE id=? AND private=0", to)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE library_info SET privacy_revision=privacy_revision+1 WHERE singleton=1"); err != nil {
		return false, err
	}
	return true, nil
}

func applyScalarMetadataOverride(ctx context.Context, tx *sql.Tx, from, to ID, field, raw, sourceRef, sourceRev, auditRev, zone string) error {
	if field == "description" {
		markdown := sourceRef == overrideRef && strings.HasPrefix(sourceRev, descriptionMarkdownRevision)
		if !markdown && !text(raw, maxPlainDescription) {
			return ErrInvalidMetadata
		}
		prior, rev, err := readPhotoDescription(ctx, tx, to)
		if err != nil {
			return err
		}
		next := changeState{Text: raw, Markdown: markdown}
		_, caption, err := renderDescription(next)
		if err != nil {
			return err
		}
		if err := writePhotoDescription(ctx, tx, to, rev+1, next, caption); err != nil {
			return err
		}
		return recordDescriptionChange(ctx, tx, to, rev+1, prior, next)
	}
	var edit MetadataEdit
	switch field {
	case "rating":
		var v int
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return errors.Join(ErrInvalidMetadata, err)
		}
		edit.Rating = &v
	case "capture_date":
		var v DateInput
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return errors.Join(ErrInvalidMetadata, err)
		}
		edit.Date = &v
	case "location":
		var v Location
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return errors.Join(ErrInvalidMetadata, err)
		}
		edit.Location = &v
	default:
		return ErrInvariant
	}
	values, err := edit.values(zone)
	if err != nil {
		return errors.Join(ErrInvalidMetadata, err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND version_id IS NULL AND representation_id IS NULL AND field=? AND source_kind='user' AND source_ref=? AND accepted=1`, to, field, overrideRef); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(?,?,?,'user',?,?,1)`, to, field, string(values[field]), overrideRef, auditRev)
	return err
}

func applyTagUnion(ctx context.Context, tx *sql.Tx, from, to ID, existing, added []string, zone string) error {
	union := append(append([]string{}, existing...), added...)
	edit := MetadataEdit{Tags: &union}
	values, err := edit.values(zone)
	if err != nil {
		return errors.Join(ErrInvalidMetadata, err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND version_id IS NULL AND representation_id IS NULL AND field='tags' AND source_kind='user' AND source_ref=? AND accepted=1`, to, overrideRef); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(?,'tags',?,'user',?,?,1)`, to, string(values["tags"]), overrideRef, "duplicate-consolidate:"+string(from)+":tags")
	return err
}

func applyAlbumUnion(ctx context.Context, tx *sql.Tx, to ID, albums []ID) error {
	for _, aid := range albums {
		var nextPos int
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(position),0)+1 FROM album_photos WHERE album_id=?", aid).Scan(&nextPos); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO album_photos(album_id,photo_id,position) VALUES(?,?,?) ON CONFLICT(album_id,photo_id) DO NOTHING", aid, to, nextPos); err != nil {
			return err
		}
	}
	return nil
}

func applyCommentUnion(ctx context.Context, tx *sql.Tx, from, to ID) (int, error) {
	existing := map[string]bool{}
	erows, err := tx.QueryContext(ctx, "SELECT author,source FROM comments WHERE photo_id=? AND deleted=0", to)
	if err != nil {
		return 0, err
	}
	for erows.Next() {
		var author, src string
		if err := erows.Scan(&author, &src); err != nil {
			return 0, errors.Join(err, erows.Close())
		}
		existing[author+"\x00"+strings.TrimSpace(src)] = true
	}
	if err := errors.Join(erows.Err(), erows.Close()); err != nil {
		return 0, err
	}
	type commentRow struct {
		originID ID
		source   string
		readable string
		format   string
		author   string
		created  string
	}
	srows, err := tx.QueryContext(ctx, "SELECT origin_photo_id,source,readable,format,author,created_at FROM comments WHERE photo_id=? AND deleted=0 ORDER BY created_at ASC, id ASC", from)
	if err != nil {
		return 0, err
	}
	var toCopy []commentRow
	for srows.Next() {
		var row commentRow
		if err := srows.Scan(&row.originID, &row.source, &row.readable, &row.format, &row.author, &row.created); err != nil {
			return 0, errors.Join(err, srows.Close())
		}
		key := row.author + "\x00" + strings.TrimSpace(row.source)
		if !existing[key] {
			existing[key] = true
			toCopy = append(toCopy, row)
		}
	}
	if err := errors.Join(srows.Err(), srows.Close()); err != nil {
		return 0, err
	}
	for _, c := range toCopy {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO comments(id,photo_id,origin_photo_id,version_id,source,readable,format,author,revision,deleted,created_at,updated_at) VALUES(?,?,?,NULL,?,?,?,?,1,0,?,?)",
			uuid.NewString(), to, c.originID, c.source, c.readable, c.format, c.author, c.created, c.created,
		); err != nil {
			return 0, err
		}
	}
	return len(toCopy), nil
}

// ConsolidateDuplicatePhoto copies non-conflicting tags, album memberships, and
// missing scalar metadata (including replacing placeholder names like "(no name)"
// with a proper name) from `from` onto `to` in a single atomic transaction.
// It returns ErrConflict if any scalar field conflicts or `from` has comments.
func (s *Store) ConsolidateDuplicatePhoto(ctx context.Context, from, to ID, fromRevision, toRevision int64) (DuplicateConsolidationAnalysis, error) {
	return s.consolidateDuplicatePhoto(ctx, from, to, fromRevision, toRevision, false)
}

// ConsolidateDuplicatePhotoSmart performs a best-effort non-destructive metadata
// merge for explicitly human-reviewed duplicate retirements: it always retains
// proper names over placeholders, unions tags, albums, and comments, copies any
// missing scalar metadata (capture_date, location, rating), and propagates
// privacy while preserving the keeper's values for any truly conflicting fields.
func (s *Store) ConsolidateDuplicatePhotoSmart(ctx context.Context, from, to ID, fromRevision, toRevision int64) (DuplicateConsolidationAnalysis, error) {
	return s.consolidateDuplicatePhoto(ctx, from, to, fromRevision, toRevision, true)
}

func (s *Store) consolidateDuplicatePhoto(ctx context.Context, from, to ID, fromRevision, toRevision int64, smart bool) (DuplicateConsolidationAnalysis, error) {
	if from == to {
		return DuplicateConsolidationAnalysis{Status: ConsolidationIdentical}, nil
	}
	if fromRevision <= 0 || toRevision <= 0 {
		return DuplicateConsolidationAnalysis{}, ErrInvariant
	}
	var out DuplicateConsolidationAnalysis
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, from, to); err != nil {
			return err
		}
		var curFrom, curTo int64
		var fromPrivate bool
		if err := tx.QueryRowContext(ctx, "SELECT revision,private FROM photos WHERE id=? AND deleted=0", from).Scan(&curFrom, &fromPrivate); err != nil {
			return err
		}
		if curFrom != fromRevision {
			return ErrConflict
		}
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM photos WHERE id=? AND deleted=0", to).Scan(&curTo); err != nil {
			return err
		}
		if curTo != toRevision {
			return ErrConflict
		}
		src, err := readPhotoFingerprint(ctx, tx, from)
		if err != nil {
			return err
		}
		dst, err := readPhotoFingerprint(ctx, tx, to)
		if err != nil {
			return err
		}
		out = analyzePhotoConsolidation(src, dst)
		if !smart && out.Status == ConsolidationConflict {
			return fmt.Errorf("%w: conflicting duplicate metadata (%s)", ErrConflict, strings.Join(out.Conflicts, ", "))
		}
		privacyChanged, err := propagatePhotoPrivacy(ctx, tx, fromPrivate, to)
		if err != nil {
			return err
		}
		hasWork := len(out.MissingFields) > 0 || (smart && out.PreferEarlierCaptureDate) || len(out.AddedTags) > 0 || len(out.AddedAlbums) > 0 || (smart && out.AddedComments > 0)
		if !hasWork && !privacyChanged {
			return nil
		}
		var zone string
		if err := tx.QueryRowContext(ctx, "SELECT timezone FROM library_info WHERE singleton=1").Scan(&zone); err != nil {
			return err
		}
		var tagBefore tagSnapshot
		var priorTags []ID
		if len(out.AddedTags) > 0 {
			tagBefore, err = captureTagState(ctx, tx, nil, []ID{to})
			if err != nil {
				return err
			}
			priorTags, err = tagPhotoIDs(ctx, tx, to)
			if err != nil {
				return err
			}
		}
		fieldsToApply := append([]string{}, out.MissingFields...)
		if smart && out.PreferEarlierCaptureDate && !slices.Contains(fieldsToApply, "capture_date") {
			fieldsToApply = append(fieldsToApply, "capture_date")
		}
		for _, field := range fieldsToApply {
			raw := src.fields[field]
			if field == "description" {
				raw = out.ResolvedDescription
				if raw == "" {
					raw = src.description
				}
			}
			meta := src.fieldMeta[field]
			auditRev := "duplicate-consolidate:" + string(from) + ":" + strconv.FormatInt(src.fieldIDs[field], 10)
			if err := applyScalarMetadataOverride(ctx, tx, from, to, field, raw, meta[0], meta[1], auditRev, zone); err != nil {
				return err
			}
		}
		if len(out.AddedTags) > 0 {
			if err := applyTagUnion(ctx, tx, from, to, dst.tagNames, out.AddedTags, zone); err != nil {
				return err
			}
		}
		if err := applyAlbumUnion(ctx, tx, to, out.AddedAlbums); err != nil {
			return err
		}
		copiedComments := 0
		if smart && out.AddedComments > 0 {
			copiedComments, err = applyCommentUnion(ctx, tx, from, to)
			if err != nil {
				return err
			}
			out.AddedComments = copiedComments
		}
		if hasWork || copiedComments > 0 {
			if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", to, toRevision)); err != nil {
				return err
			}
		}
		if len(out.AddedTags) > 0 {
			return recordMetadataTagHistory(ctx, tx, to, tagBefore, priorTags, "replace")
		}
		return nil
	})
	return out, err
}

// metadataSubsetOf reports whether retiring source would lose no metadata,
// tags, album memberships, or comments relative to keeper.
func (src photoFingerprint) metadataSubsetOf(keeper photoFingerprint) bool {
	if src.comments > 0 {
		return false
	}
	if src.description != "" && src.description != keeper.description {
		return false
	}
	for k, v := range src.fields {
		if keeper.fields[k] != v {
			return false
		}
	}
	for tid := range src.tags {
		if !keeper.tags[tid] {
			return false
		}
	}
	for aid := range src.albums {
		if !keeper.albums[aid] {
			return false
		}
	}
	return true
}

func hasRelativePrefix(rel, prefix string) bool {
	if prefix == "" {
		return false
	}
	return rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

func validateBatchRule(rule *BatchCleanupRule) (string, error) {
	if rule.Strategy == "" {
		rule.Strategy = KeeperStrategyScore
	}
	switch rule.Strategy {
	case KeeperStrategyScore, KeeperStrategyRoot, KeeperStrategyPrefix, KeeperStrategyShortest:
	default:
		return "", ErrInvariant
	}
	if rule.Strategy == KeeperStrategyRoot && rule.PreferredRootID == "" {
		return "", ErrInvariant
	}
	preferredPrefix, err := normalizeExactPrefix(rule.PreferredPrefix)
	if err != nil {
		return "", err
	}
	if rule.Strategy == KeeperStrategyPrefix && preferredPrefix == "" {
		return "", ErrInvariant
	}
	if rule.MaxGroups == 0 {
		rule.MaxGroups = defaultBatchGroups
	}
	if rule.MaxGroups < 1 || rule.MaxGroups > maxBatchGroups {
		return "", ErrInvariant
	}
	if rule.MaxFiles == 0 {
		rule.MaxFiles = defaultBatchFiles
	}
	if rule.MaxFiles < 1 || rule.MaxFiles > maxBatchFiles {
		return "", ErrInvariant
	}
	for _, h := range rule.Hashes {
		if !canonicalHash(h) {
			return "", ErrInvariant
		}
	}
	if len(rule.Hashes) > rule.MaxGroups {
		return "", ErrInvariant
	}
	return preferredPrefix, nil
}

func selectBatchKeeper(members []ExactMember, rootByID map[ID]AuthorizedRoot, rule BatchCleanupRule, preferredPrefix string) (ExactMember, bool) {
	var eligible []ExactMember
	for _, m := range members {
		r, ok := rootByID[m.File.RootID]
		if m.File.Status == fileStatusPresent && ok && r.Active && len(m.File.Extraction.Warnings) == 0 {
			eligible = append(eligible, m)
		}
	}
	if len(eligible) == 0 {
		return ExactMember{}, false
	}
	sort.SliceStable(eligible, func(i, j int) bool {
		a, b := eligible[i], eligible[j]
		switch rule.Strategy {
		case KeeperStrategyRoot:
			am, bm := a.File.RootID == rule.PreferredRootID, b.File.RootID == rule.PreferredRootID
			if am != bm {
				return am
			}
		case KeeperStrategyPrefix:
			am, bm := hasRelativePrefix(a.File.RelativePath, preferredPrefix), hasRelativePrefix(b.File.RelativePath, preferredPrefix)
			if am != bm {
				return am
			}
		case KeeperStrategyShortest:
			if len(a.File.RelativePath) != len(b.File.RelativePath) {
				return len(a.File.RelativePath) < len(b.File.RelativePath)
			}
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if cmp := compareCatalogID(a.File.PhotoID, b.File.PhotoID); cmp != 0 {
			return cmp < 0
		}
		return compareCatalogID(a.File.ID, b.File.ID) < 0
	})
	return eligible[0], true
}

func evaluateBatchCandidate(
	hash string,
	keeper, m ExactMember,
	keeperFP, srcFP photoFingerprint,
	srcVerCount int,
	rootByID map[ID]AuthorizedRoot,
	rule BatchCleanupRule,
) (*BatchCleanupItem, *BatchCleanupSkip) {
	r, ok := rootByID[m.File.RootID]
	if m.File.Status != fileStatusPresent || !ok || !r.Active {
		return nil, &BatchCleanupSkip{SHA256: hash, File: m, Reason: SkipReasonUnavailable, Detail: "File or authorized root is currently unavailable"}
	}
	if r.Kind != rootKindManaged {
		return nil, &BatchCleanupSkip{SHA256: hash, File: m, Reason: SkipReasonUnmanagedRoot, Detail: "Unmanaged copies are read-only and cannot be retired"}
	}
	if source.SameObject(keeper.File.Signature, m.File.Signature) {
		return nil, &BatchCleanupSkip{SHA256: hash, File: m, Reason: SkipReasonSharedInode, Detail: "Shares a physical inode (hard link) with the chosen keeper"}
	}
	if len(m.File.Extraction.Warnings) > 0 {
		return nil, &BatchCleanupSkip{SHA256: hash, File: m, Reason: SkipReasonWarnings, Detail: "Copy has extraction warnings and requires manual inspection"}
	}
	if !rule.AllowVersionRemoval && (m.Number > 1 || srcVerCount > 1) {
		return nil, &BatchCleanupSkip{SHA256: hash, File: m, Reason: SkipReasonVersionMember, Detail: "Copy belongs to a multi-version photo; opt in to version removal to include"}
	}
	consolidationSummary := ""
	if m.File.PhotoID != keeper.File.PhotoID {
		if rule.ConsolidateNonConflicting {
			analysis := analyzePhotoConsolidation(srcFP, keeperFP)
			if analysis.Status == ConsolidationConflict {
				return nil, &BatchCleanupSkip{
					SHA256: hash,
					File:   m,
					Reason: SkipReasonMetaConflict,
					Detail: fmt.Sprintf("Conflicting metadata (%s) requires manual review before retiring", strings.Join(analysis.Conflicts, ", ")),
				}
			}
			consolidationSummary = analysis.Summary
		} else if !srcFP.metadataSubsetOf(keeperFP) {
			return nil, &BatchCleanupSkip{SHA256: hash, File: m, Reason: SkipReasonMetaDiffers, Detail: "Copy has metadata, tags, albums, or comments not present on the keeper"}
		}
	}
	return &BatchCleanupItem{
		SHA256:               hash,
		Bytes:                m.File.SizeBytes,
		Keeper:               keeper,
		Remove:               m,
		ConsolidationSummary: consolidationSummary,
	}, nil
}

func (s *Store) PreviewBatchExactCleanup(ctx context.Context, rule BatchCleanupRule) (BatchCleanupPreview, error) {
	preferredPrefix, err := validateBatchRule(&rule)
	if err != nil {
		return BatchCleanupPreview{}, err
	}
	out := BatchCleanupPreview{
		Items:   []BatchCleanupItem{},
		Skipped: []BatchCleanupSkip{},
	}
	roots, err := s.AuthorizedRoots(ctx)
	if err != nil {
		return out, err
	}
	rootByID := make(map[ID]AuthorizedRoot, len(roots))
	for _, r := range roots {
		rootByID[r.ID] = r
	}

	var hashes []string
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := db.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&out.CatalogRevision); err != nil {
			return err
		}
		if len(rule.Hashes) > 0 {
			seen := map[string]bool{}
			for _, h := range rule.Hashes {
				if !seen[h] {
					seen[h] = true
					hashes = append(hashes, h)
				}
			}
			return nil
		}
		q := rule.Query
		if q.Sort == "" {
			q.Sort = ExactSortReclaimable
		}
		cte, baseArgs, err := buildExactGroupsCTE(q, privateAccess(ctx))
		if err != nil {
			return err
		}
		orderBy := "ORDER BY reclaimable DESC, sha256 ASC"
		switch q.Sort {
		case ExactSortCopiesDesc:
			orderBy = "ORDER BY copies DESC, reclaimable DESC, sha256 ASC"
		case ExactSortSHA256Asc:
			orderBy = "ORDER BY sha256 ASC"
		}
		args := append(append([]any{}, baseArgs...), rule.MaxGroups+1)
		rows, err := db.QueryContext(ctx, cte+" SELECT sha256 FROM exact_groups "+orderBy+" LIMIT ?", args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var h string
			if err := rows.Scan(&h); err != nil {
				return errors.Join(err, rows.Close())
			}
			if len(hashes) == rule.MaxGroups {
				out.Truncated = true
				break
			}
			hashes = append(hashes, h)
		}
		return errors.Join(rows.Err(), rows.Close())
	})
	if err != nil {
		return out, err
	}

	fpCache := map[ID]photoFingerprint{}
	verCountCache := map[ID]int{}
	loadPhotoInfo := func(db *sql.DB, pid ID) (photoFingerprint, int, error) {
		fp, ok := fpCache[pid]
		if !ok {
			var e error
			fp, e = readPhotoFingerprint(ctx, db, pid)
			if e != nil {
				return fp, 0, e
			}
			fpCache[pid] = fp
		}
		vc, ok := verCountCache[pid]
		if !ok {
			if e := db.QueryRowContext(ctx, "SELECT count(*) FROM photo_versions WHERE photo_id=?", pid).Scan(&vc); e != nil {
				return fp, 0, e
			}
			verCountCache[pid] = vc
		}
		return fp, vc, nil
	}

	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		for _, hash := range hashes {
			if len(out.Items) >= rule.MaxFiles {
				out.Truncated = true
				break
			}
			members, err := s.ExactMembers(ctx, hash, 0, maxExactMembersPage)
			if err != nil {
				return err
			}
			if len(members) < minDuplicateCopies {
				continue
			}
			out.TotalGroupsExamined++

			keeper, ok := selectBatchKeeper(members, rootByID, rule, preferredPrefix)
			if !ok {
				for _, m := range members {
					out.Skipped = append(out.Skipped, BatchCleanupSkip{
						SHA256: hash,
						File:   m,
						Reason: SkipReasonNoKeeper,
						Detail: "No present, active, warning-free keeper is available in this group",
					})
				}
				continue
			}
			keeperFP, _, err := loadPhotoInfo(db, keeper.File.PhotoID)
			if err != nil {
				return err
			}
			for _, m := range members {
				if m.File.ID == keeper.File.ID {
					continue
				}
				srcFP, srcVerCount, err := loadPhotoInfo(db, m.File.PhotoID)
				if err != nil {
					return err
				}
				item, skip := evaluateBatchCandidate(hash, keeper, m, keeperFP, srcFP, srcVerCount, rootByID, rule)
				if skip != nil {
					out.Skipped = append(out.Skipped, *skip)
					continue
				}
				if len(out.Items) >= rule.MaxFiles {
					out.Truncated = true
					break
				}
				out.Items = append(out.Items, *item)
				out.TotalReclaimableBytes += item.Bytes
			}
		}
		return nil
	})
	return out, err
}
