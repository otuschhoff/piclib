package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// NormalizeTag preserves NFC display spelling and uses NFC Unicode case folding
// for identity. The 256-byte bound applies after normalization, not rune count.
func NormalizeTag(input string) (label, normalized string, err error) {
	if !utf8.ValidString(input) || strings.ContainsFunc(input, unicode.IsControl) {
		return "", "", fmt.Errorf("%w: tag labels require valid UTF-8 without controls", ErrInvalidMetadata)
	}
	label = norm.NFC.String(strings.TrimSpace(input))
	normalized = norm.NFC.String(cases.Fold().String(label))
	if normalized == "" || len(normalized) > 256 || len(label) > 256 {
		return "", "", fmt.Errorf("%w: normalized tag labels require 1-256 UTF-8 bytes", ErrInvalidMetadata)
	}
	return label, normalized, nil
}

type Tag struct {
	ID                 ID
	Label, Normalized  string
	Revision, Assigned int64
	Deleted            bool
	MergedInto         string
}
type TagPage struct {
	Tags       []Tag
	NextCursor string
	Revision   int64
}
type TagPhotoRevision struct {
	Photo    ID
	Revision int64
}
type TagMembership struct {
	Tag
	Total int64
}
type TagSelection struct {
	Tags       []TagMembership
	Photos     []TagPhotoRevision
	NextCursor string
	Revision   int64
	Conflicts  []TagOutcome
}
type TagPhotoInput struct {
	Photo            ID
	ExpectedRevision int64
}
type TagOutcome struct {
	Photo           ID
	Status, Message string
	Revision        int64
}
type TagMutation struct {
	ID, HistoryID    ID
	Tag              Tag
	Outcomes         []TagOutcome
	Completed, Total int64
}
type TagMergePreview struct {
	Source, Target Tag
	Photos, Shared int64
	Revision       int64
}
type TagHistory struct {
	ID, TagID                ID
	Action, Actor, CreatedAt string
	Restored                 bool
	Outcomes                 []TagOutcome
}
type TagHistoryPage struct {
	History    []TagHistory
	NextCursor string
	Revision   int64
}

const tagColumns = `t.id,t.label,t.normalized,t.revision,(SELECT count(*) FROM photo_tags pt JOIN photos p ON p.id=pt.photo_id WHERE pt.tag_id=t.id AND p.deleted=0),t.deleted,t.merged_into`

func visibleTagColumns(ctx context.Context) string {
	if privateAccess(ctx) {
		return tagColumns
	}
	return `t.id,t.label,t.normalized,t.revision,(SELECT count(*) FROM photo_tags pt JOIN photos p ON p.id=pt.photo_id WHERE pt.tag_id=t.id AND p.deleted=0 AND p.private=0),t.deleted,t.merged_into`
}

func visibleTagWhere(ctx context.Context) string {
	if privateAccess(ctx) {
		return ""
	}
	return ` AND (NOT EXISTS(SELECT 1 FROM photo_tags pt WHERE pt.tag_id=t.id) OR EXISTS(SELECT 1 FROM photo_tags pt JOIN photos p ON p.id=pt.photo_id WHERE pt.tag_id=t.id AND p.private=0 AND p.deleted=0))`
}

func scanTag(row scanner) (t Tag, err error) {
	var merged sql.NullInt64
	err = row.Scan(&t.ID, &t.Label, &t.Normalized, &t.Revision, &t.Assigned, &t.Deleted, &merged)
	if err == nil && merged.Valid {
		id, e := EncodeID(merged.Int64)
		err = e
		t.MergedInto = string(id)
	}
	return
}
func tagAt(ctx context.Context, tx *sql.Tx, id ID) (Tag, error) {
	return scanTag(tx.QueryRowContext(ctx, "SELECT "+visibleTagColumns(ctx)+" FROM tags t WHERE t.id=?"+visibleTagWhere(ctx), id))
}

func requireTagEdit(ctx context.Context) error {
	if a, ok := ContextAuthority(ctx); ok && !a.Principal.Allows(EditLibrary) {
		return ErrForbidden
	}
	return nil
}

// ensureTag never changes source metadata or display spelling on a collision.
// Aliases intentionally retain their stable identity after rename/delete.
func ensureTag(ctx context.Context, tx *sql.Tx, input string) (ID, error) {
	label, key, err := NormalizeTag(input)
	if err != nil {
		return "", err
	}
	var id ID
	err = tx.QueryRowContext(ctx, "SELECT tag_id FROM tag_aliases WHERE normalized=?", key).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	id, err = allocate(ctx, tx, "tags", "INSERT INTO tags(label,normalized) VALUES(?,?)", label, key)
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO tag_aliases(normalized,tag_id) VALUES(?,?)", key, id)
	return id, err
}

func tagStrings(value []byte) ([]string, error) {
	var labels []string
	if err := json.Unmarshal(value, &labels); err != nil || labels == nil {
		return nil, errors.Join(ErrInvalidMetadata, err)
	}

	out := make([]string, 0, len(labels))
	seen := map[string]bool{}
	for _, label := range labels {
		display, key, err := NormalizeTag(label)
		if err != nil {
			return nil, err
		}
		if !seen[key] {
			out = append(out, display)
			seen[key] = true
		}
	}
	return out, nil
}

func projectedTagLabels(ctx context.Context, tx *sql.Tx, value []byte) ([]string, error) {
	labels, err := tagStrings(value)
	if err != nil {
		return nil, err
	}
	out := []string{}
	seen := map[ID]bool{}
	for _, label := range labels {
		_, key, err := NormalizeTag(label)
		if err != nil {
			return nil, err
		}
		t, err := scanTag(tx.QueryRowContext(ctx, "SELECT "+tagColumns+" FROM tags t JOIN tag_aliases a ON a.tag_id=t.id WHERE a.normalized=?", key))
		if errors.Is(err, sql.ErrNoRows) {
			out = append(out, label)
			continue
		}
		if err != nil {
			return nil, err
		}
		if !t.Deleted && !seen[t.ID] {
			out = append(out, t.Label)
			seen[t.ID] = true
		}
	}
	return out, nil
}

// refreshTagProjection indexes accepted authority in the chosen native scope.
// All original values, including invalid and conflicting values, stay intact.
func refreshTagProjection(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT photo_id FROM view_dirty ORDER BY photo_id")
	if err != nil {
		return err
	}
	var photos []ID
	for rows.Next() {
		var id ID
		if err := rows.Scan(&id); err != nil {
			return errors.Join(err, rows.Close())
		}
		photos = append(photos, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, photo := range photos {
		// Historical and nonpreferred labels also receive identities. Their scope
		// is not flattened into assignments or promoted over explicit overrides.
		rows, err := tx.QueryContext(ctx, "SELECT value_json FROM metadata_values WHERE photo_id=? AND field='tags' ORDER BY id", photo)
		if err != nil {
			return err
		}
		var values []string
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				return errors.Join(err, rows.Close())
			}
			values = append(values, value)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, value := range values {
			labels, err := tagStrings([]byte(value))
			if err != nil {
				continue
			}
			for _, label := range labels {
				if _, err := ensureTag(ctx, tx, label); err != nil {
					return err
				}
			}
		}
		var deleted bool
		err = tx.QueryRowContext(ctx, "SELECT deleted FROM photos WHERE id=?", photo).Scan(&deleted)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		desired := map[ID]int64{}
		if !deleted {
			v, r, err := metadataScope(ctx, tx, photo)
			if err != nil {
				return err
			}
			current, err := readMetadataRows(ctx, tx, currentMetadataQuery, photo, "tags", v, r)
			if err != nil {
				return err
			}
			selection, err := chooseMetadata(current)
			if err == nil && len(current) <= 128 {
				labels, err := tagStrings(selection.Value.Value)
				if err == nil {
					for _, label := range labels {
						id, err := ensureTag(ctx, tx, label)
						if err != nil {
							return err
						}
						t, err := tagAt(ctx, tx, id)
						if err != nil {
							return err
						}
						if !t.Deleted {
							desired[id] = selection.Value.ID
						}
					}
				}
			} else if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrMetadataConflict) {
				return err
			}
		}
		rows, err = tx.QueryContext(ctx, "SELECT tag_id FROM photo_tags WHERE photo_id=?", photo)
		if err != nil {
			return err
		}
		var prior []ID
		for rows.Next() {
			var id ID
			if err := rows.Scan(&id); err != nil {
				return errors.Join(err, rows.Close())
			}
			prior = append(prior, id)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, id := range prior {
			if _, ok := desired[id]; !ok {
				if _, err := tx.ExecContext(ctx, "DELETE FROM photo_tags WHERE photo_id=? AND tag_id=?", photo, id); err != nil {
					return err
				}
			}
		}
		for id, metadata := range desired {
			if _, err := tx.ExecContext(ctx, `INSERT INTO photo_tags(photo_id,tag_id,metadata_id) VALUES(?,?,?) ON CONFLICT(photo_id,tag_id) DO UPDATE SET metadata_id=excluded.metadata_id WHERE metadata_id!=excluded.metadata_id`, photo, id, metadata); err != nil {
				return err
			}
		}
	}
	return nil
}

func refreshTagViews(ctx context.Context, tx *sql.Tx) error {
	if err := refreshTagProjection(ctx, tx); err != nil {
		return err
	}
	return refreshPhotoViews(ctx, tx)
}

func tagCursor(cursor string, limit int) (after, revision int64, err error) {
	if limit < 1 || limit > 100 {
		return 0, 0, fmt.Errorf("%w: tag page limit requires 1-100", ErrInvariant)
	}
	if cursor == "" {
		return
	}
	parts := strings.Split(cursor, ":")
	if len(parts) != 2 {
		return 0, 0, ErrStaleCursor
	}
	after, err = ID(parts[0]).Int64()
	if err != nil || after < 1 {
		return 0, 0, ErrStaleCursor
	}
	revision, err = strconv.ParseInt(parts[1], 10, 64)
	if err != nil || revision < 1 {
		return 0, 0, ErrStaleCursor
	}
	return
}
func makeTagCursor(id ID, revision int64) string {
	return string(id) + ":" + strconv.FormatInt(revision, 10)
}

func (s *Store) Tags(ctx context.Context, search, cursor string, limit int, includeDeleted bool) (out TagPage, err error) {
	return s.SortedTags(ctx, search, cursor, limit, includeDeleted, "")
}

func (s *Store) SortedTags(ctx context.Context, search, cursor string, limit int, includeDeleted bool, order string) (out TagPage, err error) {
	if order != "" && order != "name" && order != "count" {
		return out, fmt.Errorf("%w: invalid label sort order", ErrInvariant)
	}
	if order != "" && cursor != "" {
		raw, ok := strings.CutPrefix(cursor, order+":")
		if !ok || raw == "" {
			return out, ErrStaleCursor
		}
		cursor = raw
	}
	after, expected, err := tagCursor(cursor, limit)
	if err != nil {
		return out, err
	}
	key := ""
	if search != "" {
		_, key, err = NormalizeTag(search)
		if err != nil {
			return out, err
		}
	}
	out.Tags = []Tag{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&out.Revision); err != nil {
			return err
		}
		if expected != 0 && expected != out.Revision {
			return ErrStaleCursor
		}
		query := "SELECT " + visibleTagColumns(ctx) + " FROM tags t WHERE t.id>? AND (? OR t.deleted=0) AND (?='' OR instr(t.normalized,?)>0 OR EXISTS(SELECT 1 FROM tag_aliases a WHERE a.tag_id=t.id AND instr(a.normalized,?)>0))" + visibleTagWhere(ctx)
		args := []any{after, includeDeleted, key, key, key}
		var anchor Tag
		var compare func(Tag, Tag) int
		if order == "" {
			query += " ORDER BY t.id LIMIT ?"
			args = append(args, limit+1)
		} else {
			args[0] = 0
			if after != 0 {
				anchor, err = tagAt(ctx, tx, ID(strings.SplitN(cursor, ":", 2)[0]))
				if errors.Is(err, sql.ErrNoRows) {
					return ErrStaleCursor
				}
				if err != nil {
					return fmt.Errorf("read label cursor anchor: %w", err)
				}
			}
			names := collate.New(language.Und, collate.Numeric)
			compare = func(a, b Tag) int {
				if order == "count" && a.Assigned != b.Assigned {
					return cmp.Compare(b.Assigned, a.Assigned)
				}
				if n := names.CompareString(a.Normalized, b.Normalized); n != 0 {
					return n
				}
				return cmp.Compare(a.ID, b.ID)
			}
		}
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanTag(rows)
			if err != nil {
				return err
			}
			if compare == nil {
				out.Tags = append(out.Tags, t)
				continue
			}
			if after != 0 && compare(t, anchor) <= 0 {
				continue
			}
			// Retain only the next page and one lookahead row.
			at, _ := slices.BinarySearchFunc(out.Tags, t, compare)
			if at <= limit {
				if len(out.Tags) > limit {
					out.Tags = out.Tags[:limit]
				}
				out.Tags = slices.Insert(out.Tags, at, t)
			}
		}
		if len(out.Tags) > limit {
			out.Tags = out.Tags[:limit]
			out.NextCursor = makeTagCursor(out.Tags[limit-1].ID, out.Revision)
			if order != "" {
				out.NextCursor = order + ":" + out.NextCursor
			}
		}
		return rows.Err()
	})
	return
}

func (s *Store) TagSelection(ctx context.Context, photos []ID, cursor string, limit int, selectedTags ...[]ID) (out TagSelection, err error) {
	if len(photos) < 1 || len(photos) > 100 {
		return out, ErrInvariant
	}
	after, expected, err := tagCursor(cursor, limit)
	if err != nil {
		return out, err
	}
	seen := map[ID]bool{}
	for _, id := range photos {
		if _, err := id.Int64(); err != nil {
			return out, err
		}
		if seen[id] {
			return out, ErrInvariant
		}
		seen[id] = true
	}
	out.Tags = []TagMembership{}
	out.Photos = []TagPhotoRevision{}
	out.Conflicts = []TagOutcome{}
	var tagIDs []ID
	if len(selectedTags) > 0 {
		tagIDs = selectedTags[0]
	}
	if len(tagIDs) > 100 {
		return out, ErrInvariant
	}
	seenTags := map[ID]bool{}
	for _, id := range tagIDs {
		if _, err := id.Int64(); err != nil {
			return out, err
		}
		if seenTags[id] {
			return out, ErrInvariant
		}
		seenTags[id] = true
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&out.Revision); err != nil {
			return err
		}
		if expected != 0 && expected != out.Revision {
			return ErrStaleCursor
		}
		placeholders := []string{}
		args := []any{}
		resolved := map[ID]bool{}
		for _, id := range photos {
			var revision int64
			var canonical ID
			err := tx.QueryRowContext(ctx, `SELECT id,revision FROM photos WHERE id=coalesce((SELECT photo_id FROM photo_id_aliases WHERE alias_id=?),?) AND deleted=0 AND (private=0 OR ?)`, id, id, privateAccess(ctx)).Scan(&canonical, &revision)
			if errors.Is(err, sql.ErrNoRows) {
				out.Conflicts = append(out.Conflicts, TagOutcome{Photo: id, Status: "not_found", Message: "Photo is unavailable"})
				continue
			}
			if err != nil {
				return err
			}
			if canonical != id {
				out.Conflicts = append(out.Conflicts, TagOutcome{Photo: id, Status: "conflict", Revision: revision, Message: "Photo is an alias; use canonical photo " + string(canonical)})
			}
			if resolved[canonical] {
				continue
			}
			resolved[canonical] = true
			out.Photos = append(out.Photos, TagPhotoRevision{canonical, revision})
			placeholders = append(placeholders, "?")
			args = append(args, canonical)
		}
		if len(out.Photos) == 0 {
			return nil
		}
		if len(tagIDs) > 0 {
			for _, id := range tagIDs {
				t, err := tagAt(ctx, tx, id)
				if err != nil {
					return err
				}
				if t.Deleted {
					return ErrConflict
				}
				if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM photo_tags WHERE tag_id=? AND photo_id IN ("+strings.Join(placeholders, ",")+")", append([]any{id}, args...)...).Scan(&t.Assigned); err != nil {
					return err
				}
				out.Tags = append(out.Tags, TagMembership{t, int64(len(out.Photos))})
			}
			return nil
		}
		args = append(args, after, limit+1)
		rows, err := tx.QueryContext(ctx, `SELECT t.id,t.label,t.normalized,t.revision,count(*),t.deleted,t.merged_into FROM photo_tags pt JOIN tags t ON t.id=pt.tag_id WHERE pt.photo_id IN (`+strings.Join(placeholders, ",")+`) AND t.id>? AND t.deleted=0 GROUP BY t.id ORDER BY t.id LIMIT ?`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanTag(rows)
			if err != nil {
				return err
			}
			out.Tags = append(out.Tags, TagMembership{t, int64(len(out.Photos))})
		}

		if len(out.Tags) > limit {
			out.Tags = out.Tags[:limit]
			out.NextCursor = makeTagCursor(out.Tags[limit-1].ID, out.Revision)
		}
		return rows.Err()
	})
	return
}

func (s *Store) Tag(ctx context.Context, id ID) (out Tag, err error) {
	if _, err = id.Int64(); err != nil {
		return
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		out, err = scanTag(db.QueryRowContext(ctx, "SELECT "+visibleTagColumns(ctx)+" FROM tags t WHERE t.id=?"+visibleTagWhere(ctx), id))
		return err
	})
	return
}

func (s *Store) CreateTag(ctx context.Context, label string) (out Tag, err error) {
	if err = requireTagEdit(ctx); err != nil {
		return
	}
	if _, _, err = NormalizeTag(label); err != nil {
		return
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, key, err := NormalizeTag(label)
		if err != nil {
			return err
		}
		var existed bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tag_aliases WHERE normalized=?)", key).Scan(&existed); err != nil {
			return err
		}
		if existed {
			return fmt.Errorf("%w: normalized label already has a stable tag identity; choose it explicitly", ErrConflict)
		}
		id, err := ensureTag(ctx, tx, label)
		if err != nil {
			return err
		}
		out, err = tagAt(ctx, tx, id)
		if err != nil {
			return err
		}
		if out.Deleted {
			return fmt.Errorf("%w: label is reserved by deleted/merged tag; restore or explicitly merge", ErrConflict)
		}
		if !existed {
			before := out
			before.Deleted = true
			if _, err := recordTagHistory(ctx, tx, id, "create", tagSnapshot{Tags: []Tag{before}, Aliases: []tagAlias{{Normalized: out.Normalized, Tag: id}}, Photos: []tagPhotoState{}}, tagSnapshot{Tags: []Tag{out}, Aliases: []tagAlias{{Normalized: out.Normalized, Tag: id}}, Photos: []tagPhotoState{}}, []TagOutcome{}); err != nil {
				return err
			}
		}
		return nil
	})
	return
}

type tagAlias struct {
	Normalized string
	Tag        ID
}
type tagPhotoState struct {
	Photo    ID
	Accepted []int64
	Revision int64
}
type tagSnapshot struct {
	Tags    []Tag
	Aliases []tagAlias
	Photos  []tagPhotoState
}

func captureTagState(ctx context.Context, tx *sql.Tx, ids []ID, photos []ID) (out tagSnapshot, err error) {
	out.Tags = []Tag{}
	out.Aliases = []tagAlias{}
	out.Photos = []tagPhotoState{}
	for _, id := range ids {
		t, err := tagAt(ctx, tx, id)
		if err != nil {
			return out, err
		}
		out.Tags = append(out.Tags, t)
		rows, err := tx.QueryContext(ctx, "SELECT normalized,tag_id FROM tag_aliases WHERE tag_id=? ORDER BY normalized", id)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var a tagAlias
			if err := rows.Scan(&a.Normalized, &a.Tag); err != nil {
				return out, errors.Join(err, rows.Close())
			}
			out.Aliases = append(out.Aliases, a)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return out, err
		}
	}
	for _, photo := range photos {
		if err := requirePhotoAccess(ctx, tx, photo); err != nil {
			return out, err
		}
		p := tagPhotoState{Photo: photo, Accepted: []int64{}}
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM photos WHERE id=?", photo).Scan(&p.Revision); err != nil {
			return out, err
		}
		rows, err := tx.QueryContext(ctx, "SELECT id FROM metadata_values WHERE photo_id=? AND field='tags' AND version_id IS NULL AND representation_id IS NULL AND source_kind='user' AND source_ref=? AND accepted=1 ORDER BY id", photo, overrideRef)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return out, errors.Join(err, rows.Close())
			}
			p.Accepted = append(p.Accepted, id)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return out, err
		}
		out.Photos = append(out.Photos, p)
	}
	return out, nil
}
func tagActor(ctx context.Context) string {
	if a, ok := ContextAuthority(ctx); ok {
		return string(a.Principal.ID)
	}
	return "local"
}
func recordTagHistory(ctx context.Context, tx *sql.Tx, id ID, action string, before, after tagSnapshot, outcomes []TagOutcome) (ID, error) {
	b, err := json.Marshal(before)
	if err != nil {
		return "", err
	}

	a, err := json.Marshal(after)
	if err != nil {
		return "", err
	}
	o, err := json.Marshal(outcomes)
	if err != nil {
		return "", err
	}
	history, err := allocate(ctx, tx, "tag_history", "INSERT INTO tag_history(tag_id,action,actor,before_json,after_json,outcomes) VALUES(?,?,?,?,?,?)", id, action, tagActor(ctx), string(b), string(a), string(o))
	if err != nil {
		return "", err
	}
	ids := []ID{id}
	for _, snapshot := range []tagSnapshot{before, after} {
		for _, tag := range snapshot.Tags {
			if !slices.Contains(ids, tag.ID) {
				ids = append(ids, tag.ID)
			}
		}
	}
	for _, tag := range ids {
		if _, err := tx.ExecContext(ctx, "INSERT INTO tag_history_tags(history_id,tag_id) VALUES(?,?)", history, tag); err != nil {
			return "", err
		}
	}
	return history, nil
}

func tagPhotoIDs(ctx context.Context, tx *sql.Tx, photo ID) ([]ID, error) {
	rows, err := tx.QueryContext(ctx, "SELECT tag_id FROM photo_tags WHERE photo_id=? ORDER BY tag_id", photo)
	if err != nil {
		return nil, err
	}
	out := []ID{}
	for rows.Next() {
		var id ID
		if err := rows.Scan(&id); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		out = append(out, id)
	}
	return out, errors.Join(rows.Err(), rows.Close())
}

func recordMetadataTagHistory(ctx context.Context, tx *sql.Tx, photo ID, before tagSnapshot, prior []ID, action string) error {
	// Settle the shared dirty queue now; the writer must not rebuild thousands
	// of already indexed keyword identities again after recording this event.
	if err := refreshTagViews(ctx, tx); err != nil {
		return err
	}
	current, err := tagPhotoIDs(ctx, tx, photo)
	if err != nil {
		return err
	}
	for _, id := range current {
		if !slices.Contains(prior, id) {
			prior = append(prior, id)
		}
	}
	after, err := captureTagState(ctx, tx, prior, []ID{photo})
	if err != nil {
		return err
	}
	if len(prior) > 0 {
		if _, err := recordTagHistory(ctx, tx, prior[0], action, before, after, []TagOutcome{}); err != nil {
			return err
		}
	}
	return nil
}

func effectiveTagLabels(ctx context.Context, tx *sql.Tx, photo ID) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT t.label FROM photo_tags pt JOIN tags t ON t.id=pt.tag_id WHERE pt.photo_id=? AND t.deleted=0 ORDER BY t.id", photo)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		out = append(out, label)
	}
	return out, errors.Join(rows.Err(), rows.Close())
}
func putTagOverride(ctx context.Context, tx *sql.Tx, photo ID, revision int64, labels []string) error {
	data, err := json.Marshal(labels)
	if err != nil {
		return err
	}
	if len(data) > 65536 {
		return fmt.Errorf("%w: one metadata update exceeds 64 KiB", ErrInvalidMetadata)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND field='tags' AND version_id IS NULL AND representation_id IS NULL AND source_kind='user' AND source_ref=? AND accepted=1", photo, overrideRef); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted) VALUES(?,'tags',?,'user',?,?,1)`, photo, string(data), overrideRef, strconv.FormatInt(revision, 10))
	return err
}

func (s *Store) MutateTags(ctx context.Context, id ID, expected int64, action string, photos []TagPhotoInput) (out TagMutation, err error) {
	out.Outcomes = []TagOutcome{}
	out.Total = int64(len(photos))
	if err = requireTagEdit(ctx); err != nil {
		return
	}
	if _, err = id.Int64(); err != nil {
		return
	}
	if expected < 1 || (action != "add" && action != "remove") || len(photos) < 1 || len(photos) > 100 {
		return out, ErrInvariant
	}
	seen := map[ID]bool{}
	for _, p := range photos {
		if _, err := p.Photo.Int64(); err != nil {
			return out, err
		}
		if p.ExpectedRevision < 1 || seen[p.Photo] {
			return out, ErrInvariant
		}
		seen[p.Photo] = true
	}
	err = s.writeTimeout(ctx, projectionMaintenanceTimeout, func(ctx context.Context, tx *sql.Tx) error {
		t, err := tagAt(ctx, tx, id)
		if err != nil {
			return err
		}
		if t.Revision != expected || t.Deleted {
			return ErrConflict
		}
		changedPhotos := []ID{}
		before := tagSnapshot{Tags: []Tag{t}, Aliases: []tagAlias{}, Photos: []tagPhotoState{}}
		for _, p := range photos {
			o := TagOutcome{Photo: p.Photo}
			if err := requirePhotoAccess(ctx, tx, p.Photo); err != nil {
				if errors.Is(err, ErrNotFound) {
					out.Outcomes = append(out.Outcomes, TagOutcome{Photo: p.Photo, Status: "not_found", Message: "Photo is unavailable"})
					continue
				}
				return err
			}
			var canonical ID
			err := tx.QueryRowContext(ctx, "SELECT photo_id FROM photo_id_aliases WHERE alias_id=?", p.Photo).Scan(&canonical)
			if err == nil {
				o.Status = "conflict"
				o.Message = "Photo is an alias; refresh canonical photo " + string(canonical)
				if err := tx.QueryRowContext(ctx, "SELECT revision FROM photos WHERE id=? AND deleted=0", canonical).Scan(&o.Revision); err != nil {
					return err
				}
				out.Outcomes = append(out.Outcomes, o)
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			var deleted bool
			err = tx.QueryRowContext(ctx, "SELECT revision,deleted FROM photos WHERE id=?", p.Photo).Scan(&o.Revision, &deleted)
			if errors.Is(err, sql.ErrNoRows) || deleted {
				o.Status = "not_found"
				o.Message = "Photo is unavailable"
				out.Outcomes = append(out.Outcomes, o)
				continue
			}
			if err != nil {
				return err
			}
			if o.Revision != p.ExpectedRevision {
				o.Status = "conflict"
				o.Message = "Photo revision changed; refresh explicit selection"
				out.Outcomes = append(out.Outcomes, o)
				continue
			}
			var assigned bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM photo_tags WHERE photo_id=? AND tag_id=?)", p.Photo, id).Scan(&assigned); err != nil {
				return err
			}
			if assigned == (action == "add") {
				o.Status = "unchanged"
				out.Completed++
				out.Outcomes = append(out.Outcomes, o)
				continue
			}
			// A conflicting scoped keyword authority must be reviewed before a
			// patch can preserve its unrelated labels.
			v, r, err := metadataScope(ctx, tx, p.Photo)
			if err != nil {
				return err
			}
			values, err := readMetadataRows(ctx, tx, currentMetadataQuery, p.Photo, "tags", v, r)
			if err != nil {
				return err
			}
			selection, issue := chooseMetadata(values)
			if issue != nil && !errors.Is(issue, ErrNotFound) || issue == nil && selection.Value != nil && func() bool { _, err := tagStrings(selection.Value.Value); return err != nil }() {
				o.Status = "conflict"
				o.Message = "Scoped keywords require metadata review"
				out.Outcomes = append(out.Outcomes, o)
				continue
			}
			snap, err := captureTagState(ctx, tx, nil, []ID{p.Photo})
			if err != nil {
				return err
			}
			before.Photos = append(before.Photos, snap.Photos...)
			labels, err := effectiveTagLabels(ctx, tx, p.Photo)
			if err != nil {
				return err
			}
			if action == "add" {
				labels = append(labels, t.Label)
			} else {
				labels = slices.DeleteFunc(labels, func(label string) bool { return label == t.Label })
			}
			if err := putTagOverride(ctx, tx, p.Photo, o.Revision+1, labels); err != nil {
				return err
			}
			if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", p.Photo, o.Revision)); err != nil {
				return err
			}
			o.Revision++
			o.Status = "applied"
			out.Completed++
			changedPhotos = append(changedPhotos, p.Photo)
			out.Outcomes = append(out.Outcomes, o)
		}
		if err := refreshTagViews(ctx, tx); err != nil {
			return err
		}
		after, err := captureTagState(ctx, tx, []ID{id}, changedPhotos)
		if err != nil {
			return err
		}
		out.HistoryID, err = recordTagHistory(ctx, tx, id, action, before, after, out.Outcomes)
		if err != nil {
			return err
		}
		out.ID = out.HistoryID
		out.Tag, err = tagAt(ctx, tx, id)
		if err != nil {
			return err
		}
		history := changePayload{TagKey: out.Tag.Normalized}
		for i, photo := range after.Photos {
			history.Items = append(history.Items, changeItem{Photo: photo.Photo, Revision: photo.Revision,
				Before: changeState{Overrides: before.Photos[i].Accepted, Assigned: action == "remove"},
				After:  changeState{Overrides: photo.Accepted, Assigned: action == "add"}})
		}
		summary := "Applied label " + out.Tag.Label
		if action == "remove" {
			summary = "Removed label " + out.Tag.Label
		}
		return recordCatalogChange(ctx, tx, "label", id, summary, history)
	})
	return
}

func affectedTagPhotos(ctx context.Context, tx *sql.Tx, ids []ID) ([]ID, error) {
	out := []ID{}
	seen := map[ID]bool{}
	for _, id := range ids {
		rows, err := tx.QueryContext(ctx, "SELECT photo_id FROM photo_tags WHERE tag_id=? ORDER BY photo_id", id)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p ID
			if err := rows.Scan(&p); err != nil {
				return nil, errors.Join(err, rows.Close())
			}
			if !seen[p] {
				out = append(out, p)
				seen[p] = true
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
	}
	slices.Sort(out)
	if err := requirePhotoAccess(ctx, tx, out...); err != nil {
		return nil, err
	}
	return out, nil
}
func touchTagPhotos(ctx context.Context, tx *sql.Tx, photos []ID) error {
	for _, p := range photos {
		if _, err := tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=?", p); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO view_dirty VALUES(?)", p); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) PreviewTagMerge(ctx context.Context, id, target ID, expected, targetExpected int64) (out TagMergePreview, err error) {
	if id == target || expected < 1 || targetExpected < 1 {
		return out, ErrInvariant
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		out.Source, err = tagAt(ctx, tx, id)
		if err != nil {
			return err
		}
		out.Target, err = tagAt(ctx, tx, target)
		if err != nil {
			return err
		}
		if out.Source.Deleted || out.Target.Deleted || out.Source.Revision != expected || out.Target.Revision != targetExpected {
			return ErrConflict
		}
		photos, err := affectedTagPhotos(ctx, tx, []ID{id, target})
		if err != nil {
			return err
		}
		out.Photos = int64(len(photos))
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM photo_tags a JOIN photo_tags b ON a.photo_id=b.photo_id WHERE a.tag_id=? AND b.tag_id=?", id, target).Scan(&out.Shared); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&out.Revision)
	})
	return
}

func (s *Store) ManageTag(ctx context.Context, id ID, expected int64, action, label string, target ID, targetExpected int64) (out TagMutation, err error) {
	out.Outcomes = []TagOutcome{}
	if err = requireTagEdit(ctx); err != nil {
		return
	}
	if _, err = id.Int64(); err != nil {
		return
	}
	if expected < 1 || (action != "rename" && action != "delete" && action != "merge") {
		return out, ErrInvariant
	}
	if action == "merge" && (id == target || targetExpected < 1) {
		return out, ErrInvariant
	}
	var display, key string
	if action == "rename" {
		display, key, err = NormalizeTag(label)
		if err != nil {
			return
		}
	}
	err = s.writeTimeout(ctx, projectionMaintenanceTimeout, func(ctx context.Context, tx *sql.Tx) error {
		t, err := tagAt(ctx, tx, id)
		if err != nil {
			return err
		}
		if t.Deleted || t.Revision != expected {
			return ErrConflict
		}
		ids := []ID{id}
		if action == "merge" {
			targetTag, err := tagAt(ctx, tx, target)
			if err != nil {
				return err
			}
			if targetTag.Deleted || targetTag.Revision != targetExpected {
				return ErrConflict
			}
			ids = append(ids, target)
		}
		if action == "rename" {
			var collision ID
			err := tx.QueryRowContext(ctx, "SELECT tag_id FROM tag_aliases WHERE normalized=?", key).Scan(&collision)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && collision != id {
				return fmt.Errorf("%w: label belongs to another tag; use explicit merge preview", ErrConflict)
			}
		}
		photos, err := affectedTagPhotos(ctx, tx, ids)
		if err != nil {
			return err
		}
		before, err := captureTagState(ctx, tx, ids, photos)
		if err != nil {
			return err
		}
		switch action {
		case "rename":
			if _, err := tx.ExecContext(ctx, "UPDATE tags SET label=?,normalized=?,revision=revision+1 WHERE id=?", display, key, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO tag_aliases(normalized,tag_id) VALUES(?,?)", key, id); err != nil {
				return err
			}
		case "delete":
			if _, err := tx.ExecContext(ctx, "UPDATE tags SET deleted=1,revision=revision+1 WHERE id=?", id); err != nil {
				return err
			}
		case "merge":
			if _, err := tx.ExecContext(ctx, "UPDATE tag_aliases SET tag_id=? WHERE tag_id=?", target, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE tags SET deleted=1,merged_into=?,revision=revision+1 WHERE id=?", target, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE tags SET revision=revision+1 WHERE id=?", target); err != nil {
				return err
			}
		}
		if err := touchTagPhotos(ctx, tx, photos); err != nil {
			return err
		}
		if err := refreshTagViews(ctx, tx); err != nil {
			return err
		}
		after, err := captureTagState(ctx, tx, ids, photos)
		if err != nil {
			return err
		}
		out.HistoryID, err = recordTagHistory(ctx, tx, id, action, before, after, []TagOutcome{})
		if err != nil {
			return err
		}
		out.ID = out.HistoryID
		out.Total = int64(len(photos))
		out.Completed = out.Total
		out.Tag, err = tagAt(ctx, tx, id)
		return err
	})
	return
}

func (s *Store) TagHistory(ctx context.Context, id ID, cursor string, limit int) (out TagHistoryPage, err error) {
	after, expected, err := tagCursor(cursor, limit)
	if err != nil {
		return out, err
	}
	out.History = []TagHistory{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		if _, err := tagAt(ctx, tx, id); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&out.Revision); err != nil {
			return err
		}
		if expected != 0 && expected != out.Revision {
			return ErrStaleCursor
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,tag_id,action,actor,created_at,restored,outcomes FROM tag_history WHERE id IN (SELECT history_id FROM tag_history_tags WHERE tag_id=?) AND id>? AND (? OR json_array_length(outcomes)=0 OR EXISTS(SELECT 1 FROM json_each(outcomes) o JOIN photos p ON p.id=json_extract(o.value,'$.Photo') WHERE p.private=0)) ORDER BY id LIMIT ?`, id, after, privateAccess(ctx), limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h TagHistory
			var outcomes string
			if err := rows.Scan(&h.ID, &h.TagID, &h.Action, &h.Actor, &h.CreatedAt, &h.Restored, &outcomes); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(outcomes), &h.Outcomes); err != nil {
				return err
			}
			visible := make([]TagOutcome, 0, len(h.Outcomes))
			for _, o := range h.Outcomes {
				if err := requirePhotoAccess(ctx, tx, o.Photo); err != nil {
					if errors.Is(err, ErrNotFound) {
						continue
					}
					return err
				}
				visible = append(visible, o)
			}
			h.Outcomes = visible
			out.History = append(out.History, h)
		}
		if len(out.History) > limit {
			out.History = out.History[:limit]
			out.NextCursor = makeTagCursor(out.History[limit-1].ID, out.Revision)
		}
		return rows.Err()
	})
	return
}

func (s *Store) RestoreTagHistory(ctx context.Context, id, history ID, expected int64) (out TagMutation, err error) {
	out.Outcomes = []TagOutcome{}
	if err = requireTagEdit(ctx); err != nil {
		return
	}
	if expected < 1 {
		return out, ErrInvariant
	}
	err = s.writeTimeout(ctx, projectionMaintenanceTimeout, func(ctx context.Context, tx *sql.Tx) error {
		t, err := tagAt(ctx, tx, id)
		if err != nil {
			return err
		}
		if t.Revision != expected {
			return ErrConflict
		}
		var b, a, action string
		var restored bool
		if err := tx.QueryRowContext(ctx, "SELECT before_json,after_json,action,restored FROM tag_history WHERE id=? AND id IN (SELECT history_id FROM tag_history_tags WHERE tag_id=?)", history, id).Scan(&b, &a, &action, &restored); err != nil {
			return err
		}
		if restored {
			return ErrConflict
		}
		var before, after tagSnapshot
		if err := json.Unmarshal([]byte(b), &before); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(a), &after); err != nil {
			return err
		}
		if action == "restore" {
			return ErrInvariant
		}
		for _, p := range after.Photos {
			if err := requirePhotoAccess(ctx, tx, p.Photo); err != nil {
				return err
			}
			var revision int64
			var deleted bool
			if err := tx.QueryRowContext(ctx, "SELECT revision,deleted FROM photos WHERE id=?", p.Photo).Scan(&revision, &deleted); err != nil {
				return err
			}
			if revision != p.Revision || deleted {
				return fmt.Errorf("%w: affected photo changed; recovery must be reviewed", ErrConflict)
			}
		}
		management := action == "rename" || action == "merge" || action == "delete" || action == "create"
		ids := []ID{id}
		photos := []ID{}
		for _, p := range after.Photos {
			photos = append(photos, p.Photo)
		}
		if management {
			ids = []ID{}
			for _, prior := range after.Tags {
				current, err := tagAt(ctx, tx, prior.ID)
				if err != nil {
					return err
				}
				if current.Revision != prior.Revision {
					return ErrConflict
				}
				ids = append(ids, prior.ID)
			}
		}
		recoveryBefore, err := captureTagState(ctx, tx, ids, photos)
		if err != nil {
			return err
		}
		if management {
			for _, prior := range before.Tags {
				if _, err := tx.ExecContext(ctx, "DELETE FROM tag_aliases WHERE tag_id=?", prior.ID); err != nil {
					return err
				}
				// Vacate active keys before restoring both sides of a merge.
				if _, err := tx.ExecContext(ctx, "UPDATE tags SET deleted=1 WHERE id=?", prior.ID); err != nil {
					return err
				}
			}
			for _, prior := range before.Tags {
				var merged *ID
				if prior.MergedInto != "" {
					id := ID(prior.MergedInto)
					merged = &id
				}
				if _, err := tx.ExecContext(ctx, "UPDATE tags SET label=?,normalized=?,deleted=?,merged_into=?,revision=revision+1 WHERE id=?", prior.Label, prior.Normalized, prior.Deleted, merged, prior.ID); err != nil {
					return err
				}
			}
			for _, alias := range before.Aliases {
				if _, err := tx.ExecContext(ctx, "INSERT INTO tag_aliases(normalized,tag_id) VALUES(?,?)", alias.Normalized, alias.Tag); err != nil {
					return errors.Join(ErrConflict, err)
				}
			}
		} else {
			for _, p := range before.Photos {
				if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET accepted=0 WHERE photo_id=? AND field='tags' AND version_id IS NULL AND representation_id IS NULL AND source_kind='user' AND source_ref=? AND accepted=1", p.Photo, overrideRef); err != nil {
					return err
				}
				for _, metadata := range p.Accepted {
					if _, err := tx.ExecContext(ctx, "UPDATE metadata_values SET accepted=1 WHERE id=? AND photo_id=?", metadata, p.Photo); err != nil {
						return err
					}
				}
			}
		}
		if err := touchTagPhotos(ctx, tx, photos); err != nil {
			return err
		}
		if err := refreshTagViews(ctx, tx); err != nil {
			return err
		}
		recoveryAfter, err := captureTagState(ctx, tx, ids, photos)
		if err != nil {
			return err
		}
		out.HistoryID, err = recordTagHistory(ctx, tx, id, "restore", recoveryBefore, recoveryAfter, []TagOutcome{})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE tag_history SET restored=1 WHERE id=?", history); err != nil {
			return err
		}
		out.ID = out.HistoryID
		out.Total = int64(len(photos))
		out.Completed = out.Total
		for _, p := range recoveryAfter.Photos {
			out.Outcomes = append(out.Outcomes, TagOutcome{Photo: p.Photo, Revision: p.Revision, Status: "applied"})
		}
		out.Tag, err = tagAt(ctx, tx, id)
		return err
	})
	return
}
