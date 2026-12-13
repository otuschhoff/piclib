package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	htmlstd "html"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/otuschhoff/piclib/internal/annotations"
)

const descriptionMarkdownRevision = "description-markdown:"

// PhotoDescription holds the editable source and its rendered display forms.
type PhotoDescription struct {
	Source, HTML, Caption string
	Revision              int64
}

func descriptionActor(ctx context.Context) (Authority, error) {
	a, ok := ContextAuthority(ctx)
	if !ok || !a.Principal.Allows(EditDescription) {
		return Authority{}, ErrForbidden
	}
	a.Capability = EditDescription
	return a, nil
}

func renderDescription(state changeState) (markup, caption string, err error) {
	if !state.Markdown {
		if state.Text == "" {
			return "", "", nil
		}
		return "<pre>" + htmlstd.EscapeString(state.Text) + "</pre>", state.Text, nil
	}
	markup, caption, err = annotations.Render(state.Text, "markdown")
	if errors.Is(err, annotations.ErrInvalidInput) {
		return "", "", fmt.Errorf("%w: description must contain at most 64 KiB of valid UTF-8", ErrInvalidMetadata)
	}
	caption = strings.Join(strings.Fields(caption), " ")
	if len(caption) > 65536 {
		end := 65536
		for !utf8.RuneStart(caption[end]) {
			end--
		}
		caption = caption[:end]
	}
	return markup, caption, err
}

func descriptionResponse(state changeState, markup, caption string, revision int64) PhotoDescription {
	source := state.Text
	if !state.Markdown {
		source = legacyDescriptionSource(source)
	}
	return PhotoDescription{Source: source, HTML: markup, Caption: caption, Revision: revision}
}

// Escape punctuation so legacy text is not unintentionally interpreted as Markdown.
func legacyDescriptionSource(value string) string {
	var out strings.Builder
	const punctuation = `!"#$%&'()*+,-./:;<=>?@[\]^_` + "`" + `{|}~`
	for _, r := range value {
		if strings.ContainsRune(punctuation, r) {
			out.WriteByte('\\')
		}
		out.WriteRune(r)
	}
	return out.String()
}

func sameDescription(a, b changeState) bool {
	return a.Text == b.Text && (a.Markdown == b.Markdown || a.Text == "")
}

// Existing readers and FTS continue to use photos.description. The accepted
// photo-level override records the source and distinguishes Markdown from legacy text.
func readPhotoDescription(ctx context.Context, q principalQuery, photo ID) (changeState, int64, error) {
	var state changeState
	var caption string
	var revision int64
	var data, sourceRevision sql.NullString
	err := q.QueryRowContext(ctx, `SELECT p.description,p.revision,m.value_json,m.source_revision
		FROM photos p LEFT JOIN metadata_values m ON m.id=(
			SELECT id FROM metadata_values WHERE photo_id=p.id AND version_id IS NULL
			AND representation_id IS NULL AND field='description' AND source_kind='user'
			AND source_ref=? AND accepted=1 ORDER BY id DESC LIMIT 1)
		WHERE p.id=? AND p.deleted=0 AND (p.private=0 OR ?)`,
		overrideRef, photo, privateAccess(ctx),
	).Scan(&caption, &revision, &data, &sourceRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return state, 0, ErrNotFound
	}
	if err != nil {
		return state, 0, fmt.Errorf("read photo description: %w", err)
	}
	if strings.HasPrefix(sourceRevision.String, descriptionMarkdownRevision) {
		state.Markdown = true
		if err := json.Unmarshal([]byte(data.String), &state.Text); err != nil {
			return state, 0, fmt.Errorf("decode photo description: %w", err)
		}
		return state, revision, nil
	}
	return changeState{Text: caption}, revision, nil
}

func writePhotoDescription(ctx context.Context, tx *sql.Tx, photo ID, revision int64, state changeState, caption string) error {
	if _, err := tx.ExecContext(ctx, "UPDATE photos SET description=? WHERE id=?", caption, photo); err != nil {
		return fmt.Errorf("project photo description: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE metadata_values SET accepted=0
		WHERE photo_id=? AND version_id IS NULL AND representation_id IS NULL
		AND field='description' AND source_kind='user' AND source_ref=? AND accepted=1`, photo, overrideRef); err != nil {
		return fmt.Errorf("retire photo description override: %w", err)
	}
	data, err := json.Marshal(state.Text)
	if err != nil {
		return fmt.Errorf("encode photo description: %w", err)
	}
	ref := strconv.FormatInt(revision, 10)
	if state.Markdown {
		ref = descriptionMarkdownRevision + ref
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO metadata_values
		(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted)
		VALUES(?,'description',?,'user',?,?,1)`, photo, string(data), overrideRef, ref)
	if err != nil {
		return fmt.Errorf("save photo description override: %w", err)
	}
	return nil
}

func (s *Store) PhotoDescription(ctx context.Context, photo ID) (out PhotoDescription, err error) {
	if _, err := descriptionActor(ctx); err != nil {
		return out, err
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		current, revision, err := readPhotoDescription(ctx, db, photo)
		if err != nil {
			return err
		}
		markup, caption, err := renderDescription(current)
		if err != nil {
			return err
		}
		out = descriptionResponse(current, markup, caption, revision)
		return nil
	})
	return out, err
}

func (s *Store) SetPhotoDescription(ctx context.Context, photo ID, expected int64, source string) (out PhotoDescription, err error) {
	a, err := descriptionActor(ctx)
	if err != nil {
		return out, err
	}
	if expected <= 0 {
		return out, ErrInvariant
	}
	a.Action = "edit photo description"
	err = s.write(WithAuthority(ctx, a), func(ctx context.Context, tx *sql.Tx) error {
		current, revision, err := readPhotoDescription(ctx, tx, photo)
		if err != nil {
			return err
		}
		if expected != revision {
			return ErrConflict
		}
		if !current.Markdown && source == legacyDescriptionSource(current.Text) {
			markup, caption, err := renderDescription(current)
			out = descriptionResponse(current, markup, caption, revision)
			return err
		}
		next := changeState{Text: source, Markdown: true}
		markup, caption, err := renderDescription(next)
		if err != nil {
			return err
		}
		if !sameDescription(current, next) {
			revision++
			if err := changed(tx.ExecContext(ctx, `UPDATE photos SET revision=? WHERE id=? AND revision=?`,
				revision, photo, expected)); err != nil {
				return err
			}
			if err := writePhotoDescription(ctx, tx, photo, revision, next, caption); err != nil {
				return err
			}
			if err := recordDescriptionChange(ctx, tx, photo, revision, current, next); err != nil {
				return err
			}
		}
		out = descriptionResponse(next, markup, caption, revision)
		return nil
	})
	return out, err
}
