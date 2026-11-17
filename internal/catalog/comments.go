package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/google/uuid"
	"strings"
)

type Comment struct {
	ID                               string
	Photo, Origin                    ID
	Version                          *ID
	Source, Readable, Format, Author string
	Revision                         int64
	Deleted                          bool
	CreatedAt, UpdatedAt             string
}
type CommentRevision struct {
	Revision                          int64
	Photo                             ID
	Version                           *ID
	Source, Format, Author, UpdatedAt string
	Deleted                           bool
}
type CommentInput struct {
	Version                          *ID
	Source, Readable, Format, Author string
}

func (v CommentInput) Validate() error {
	if !text(v.Source, 65536) || strings.TrimSpace(v.Source) == "" || !text(v.Readable, 262144) || !text(v.Author, 128) || strings.TrimSpace(v.Author) == "" || (v.Format != "plain" && v.Format != "markdown") {
		return fmt.Errorf("%w: invalid comment: nonempty source <=64 KiB, author <=128 bytes, plain or markdown required", ErrInvariant)
	}
	if v.Version != nil {
		_, err := v.Version.Int64()
		return err
	}
	return nil
}

const commentColumns = "id,photo_id,origin_photo_id,version_id,source,readable,format,author,revision,deleted,created_at,updated_at"

func scanComment(row scanner) (c Comment, err error) {
	var version sql.NullInt64
	err = row.Scan(&c.ID, &c.Photo, &c.Origin, &version, &c.Source, &c.Readable, &c.Format, &c.Author, &c.Revision, &c.Deleted, &c.CreatedAt, &c.UpdatedAt)
	if err == nil {
		c.Version, err = optionalID(version)
	}
	return
}
func (s *Store) Comments(ctx context.Context, photo ID) (out []Comment, err error) {
	out = []Comment{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requirePhotoAccess(ctx, db, photo); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT "+commentColumns+" FROM comments WHERE photo_id=? ORDER BY created_at,id LIMIT 501", photo)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			c, err := scanComment(rows)
			if err != nil {
				return err
			}
			out = append(out, c)
		}
		if len(out) > 500 {
			return fmt.Errorf("%w: photo exceeds the 500-comment display/export limit", ErrInvariant)
		}
		return rows.Err()
	})
	return
}
func (s *Store) Comment(ctx context.Context, id string) (out Comment, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		out, err = scanComment(db.QueryRowContext(ctx, "SELECT "+commentColumns+" FROM comments WHERE id=?", id))
		if err == nil {
			err = requirePhotoAccess(ctx, db, out.Photo, out.Origin)
		}
		return err
	})
	return
}
func (s *Store) CreateComment(ctx context.Context, photo ID, expected int64, input CommentInput) (out Comment, err error) {
	if a, ok := ContextAuthority(ctx); ok {
		input.Author = a.Principal.FriendlyName()
	}
	if err = input.Validate(); err != nil {
		return
	}
	id := uuid.NewString()
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, photo); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", photo, expected)); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM comments WHERE photo_id=?", photo).Scan(&count); err != nil {
			return err
		}
		if count >= 500 {
			return fmt.Errorf("%w: photo comment limit is 500, including recoverable deletions", ErrInvariant)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO comments(id,photo_id,origin_photo_id,version_id,source,readable,format,author) VALUES(?,?,?,?,?,?,?,?)", id, photo, photo, input.Version, input.Source, input.Readable, input.Format, input.Author); err != nil {
			return err
		}
		var err error
		out, err = scanComment(tx.QueryRowContext(ctx, "SELECT "+commentColumns+" FROM comments WHERE id=?", id))
		return err
	})
	return
}

// EditComment never changes scope. A deleted comment must be explicitly restored.
func (s *Store) EditComment(ctx context.Context, id string, expected int64, input CommentInput, action string) (out Comment, err error) {
	if a, ok := ContextAuthority(ctx); ok {
		input.Author = a.Principal.FriendlyName()
	}
	if action != "edit" && action != "delete" && action != "restore" {
		return out, fmt.Errorf("%w: invalid comment action", ErrInvariant)
	}
	if action == "edit" {
		if err = input.Validate(); err != nil {
			return
		}
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		c, err := scanComment(tx.QueryRowContext(ctx, "SELECT "+commentColumns+" FROM comments WHERE id=?", id))
		if err != nil {
			return err
		}
		if err := requirePhotoAccess(ctx, tx, c.Photo, c.Origin); err != nil {
			return err
		}
		if c.Revision != expected {
			return ErrConflict
		}
		if (action == "restore") != c.Deleted {
			return ErrConflict
		}
		if action == "edit" {
			c.Source, c.Readable, c.Format = input.Source, input.Readable, input.Format
		}
		deleted := action == "delete"
		if a, ok := ContextAuthority(ctx); ok {
			c.Author = a.Principal.FriendlyName()
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND deleted=0", c.Photo)); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE comments SET source=?,readable=?,format=?,author=?,deleted=?,revision=revision+1,updated_at=strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE id=? AND revision=?", c.Source, c.Readable, c.Format, c.Author, deleted, id, expected)); err != nil {
			return err
		}
		out, err = scanComment(tx.QueryRowContext(ctx, "SELECT "+commentColumns+" FROM comments WHERE id=?", id))
		return err
	})
	return
}
func (s *Store) CommentHistory(ctx context.Context, id string, before int64) (out []CommentRevision, err error) {
	if before < 0 {
		return nil, fmt.Errorf("%w: invalid history revision", ErrInvariant)
	}
	out = []CommentRevision{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var photo, origin ID
		if err := db.QueryRowContext(ctx, "SELECT photo_id,origin_photo_id FROM comments WHERE id=?", id).Scan(&photo, &origin); err != nil {
			return err
		}
		if err := requirePhotoAccess(ctx, db, photo, origin); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, `SELECT revision,photo_id,version_id,source,format,author,deleted,updated_at FROM comment_revisions WHERE comment_id=? AND (?=0 OR revision<?) ORDER BY revision DESC LIMIT 100`, id, before, before)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c CommentRevision
			var version sql.NullInt64
			if err := rows.Scan(&c.Revision, &c.Photo, &version, &c.Source, &c.Format, &c.Author, &c.Deleted, &c.UpdatedAt); err != nil {
				return err
			}
			c.Version, err = optionalID(version)
			if err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return
}

func checkClock(ctx context.Context, tx *sql.Tx, expected int64) error {
	var revision int64
	if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&revision); err != nil {
		return err
	}
	if expected <= 0 || revision != expected {
		return ErrConflict
	}
	return nil
}
func (s *Store) ResolvePhotoID(ctx context.Context, id ID) (ID, error) {
	if _, err := id.Int64(); err != nil {
		return "", err
	}
	var out ID
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requirePhotoAccess(ctx, db, id); err != nil {
			return err
		}
		return db.QueryRowContext(ctx, `SELECT p.id FROM photos p WHERE p.id=coalesce((SELECT photo_id FROM photo_id_aliases WHERE alias_id=?),?) AND p.deleted=0 AND (p.private=0 OR ?)`, id, id, privateAccess(ctx)).Scan(&out)
	})
	return out, err
}
