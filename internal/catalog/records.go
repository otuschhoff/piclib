package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type Photo struct {
	ID               ID
	Description      string
	PreferredVersion *ID
	Revision         int64
	Deleted          bool
	Private          bool
}

type Version struct {
	ID                      ID
	PhotoID                 ID
	Number                  int
	Title                   string
	PreferredRepresentation *ID
	Revision                int64
}

type Representation struct {
	ID        ID
	VersionID ID
	Role      string
	Format    string
	Width     int
	Height    int
	Revision  int64
}

type Root struct {
	ID            ID
	Path          string
	Kind          string
	CaseSensitive bool
	Normalization string
}

type FileInstance struct {
	ID               ID
	RepresentationID ID
	RootID           ID
	RelativePath     string
	Status           string
	SizeBytes        int64
	ModifiedNS       int64
	Revision         int64
}

func text(value string, limit int) bool {
	return utf8.ValidString(value) && len(value) <= limit && !strings.ContainsRune(value, 0)
}

var ErrIDExhausted = errors.New("catalog ID namespace is exhausted")

func allocate(ctx context.Context, tx *sql.Tx, table, statement string, args ...any) (ID, error) {
	var high int64
	if err := tx.QueryRowContext(ctx, "SELECT seq FROM sqlite_sequence WHERE name=?", table).Scan(&high); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if high == math.MaxInt64 {
		return "", fmt.Errorf("%w: %s", ErrIDExhausted, table)
	}
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return "", err
	}
	number, err := result.LastInsertId()
	if err != nil {
		return "", err
	}
	return EncodeID(number)
}

func changed(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrConflict
	}
	return nil
}

func optionalID(number sql.NullInt64) (*ID, error) {
	if !number.Valid {
		return nil, nil
	}
	id, err := EncodeID(number.Int64)
	return &id, err
}

func (s *Store) CreatePhoto(ctx context.Context, description string) (Photo, error) {
	if !text(description, 65536) {
		return Photo{}, fmt.Errorf("invalid photo description")
	}
	var photo Photo
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		photo.ID, err = allocate(ctx, tx, "photos", "INSERT INTO photos(description) VALUES(?)", description)
		return err
	})
	if err != nil {
		return Photo{}, err
	}
	photo.Description, photo.Revision = description, 1
	return photo, nil
}

func (s *Store) Photo(ctx context.Context, id ID) (Photo, error) {
	var photo Photo
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requirePhotoAccess(ctx, db, id); err != nil {
			return err
		}
		var preferred sql.NullInt64
		if err := db.QueryRowContext(ctx, "SELECT id,description,preferred_version_id,revision,deleted,private FROM photos WHERE id=?", id).
			Scan(&photo.ID, &photo.Description, &preferred, &photo.Revision, &photo.Deleted, &photo.Private); err != nil {
			return err
		}
		var err error
		photo.PreferredVersion, err = optionalID(preferred)
		return err
	})
	return photo, err
}

func (s *Store) UpdatePhoto(ctx context.Context, id ID, expected int64, description string) error {
	if expected <= 0 || !text(description, 65536) {
		return fmt.Errorf("invalid photo revision/description")
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, id); err != nil {
			return err
		}
		prior, _, err := readPhotoDescription(ctx, tx, id)
		if errors.Is(err, ErrNotFound) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", id, expected)); err != nil {
			return err
		}
		next := changeState{Text: description}
		if err := writePhotoDescription(ctx, tx, id, expected+1, next, description); err != nil {
			return err
		}
		return recordDescriptionChange(ctx, tx, id, expected+1, prior, next)
	})
}

func (s *Store) DeletePhoto(ctx context.Context, id ID, expected int64) error {
	if expected <= 0 {
		return fmt.Errorf("invalid photo revision")
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, id); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE photos SET deleted=1,revision=revision+1 WHERE id=? AND revision=? AND deleted=0", id, expected))
	})
}

func (s *Store) AddVersion(ctx context.Context, photo ID, expected int64, number int, title string) (Version, error) {
	if expected <= 0 || number <= 0 || number > math.MaxInt32 || !text(title, 65536) {
		return Version{}, fmt.Errorf("invalid version input")
	}
	var version Version
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, photo); err != nil {
			return err
		}
		var next int
		if err := tx.QueryRowContext(ctx, "SELECT next_version_number FROM photos WHERE id=?", photo).Scan(&next); err != nil {
			return err
		}
		if number < next {
			return fmt.Errorf("%w: version numbers are never reused; next is v%d", ErrInvariant, next)
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photos SET revision=revision+1 WHERE id=? AND revision=? AND deleted=0", photo, expected)); err != nil {
			return err
		}
		var err error
		version.ID, err = allocate(ctx, tx, "photo_versions", "INSERT INTO photo_versions(photo_id,number,title,position) VALUES(?,?,?,?)", photo, number, title, number)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=coalesce(preferred_version_id,?) WHERE id=?", version.ID, photo)
		return err
	})
	if err != nil {
		return Version{}, err
	}
	version.PhotoID, version.Number, version.Title, version.Revision = photo, number, title, 1
	return version, nil
}

func (s *Store) Version(ctx context.Context, id ID) (Version, error) {
	var version Version
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requireVersionAccess(ctx, db, id); err != nil {
			return err
		}
		var preferred sql.NullInt64
		if err := db.QueryRowContext(ctx, "SELECT id,photo_id,number,title,preferred_representation_id,revision FROM migration_visible_versions WHERE id=?", id).
			Scan(&version.ID, &version.PhotoID, &version.Number, &version.Title, &preferred, &version.Revision); err != nil {
			return err
		}
		var err error
		version.PreferredRepresentation, err = optionalID(preferred)
		return err
	})
	return version, err
}

func (s *Store) AddRepresentation(ctx context.Context, version ID, expected int64, input Representation) (Representation, error) {
	if expected <= 0 {
		return Representation{}, fmt.Errorf("invalid version revision")
	}
	var id ID
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireVersionAccess(ctx, tx, version); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE photo_versions SET revision=revision+1 WHERE id=? AND revision=? AND photo_id IN (SELECT id FROM photos WHERE deleted=0)", version, expected)); err != nil {
			return err
		}
		var err error
		id, err = allocate(ctx, tx, "representations", "INSERT INTO representations(version_id,role,format,width,height) VALUES(?,?,?,?,?)", version, input.Role, input.Format, input.Width, input.Height)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE photo_versions SET preferred_representation_id=coalesce(preferred_representation_id,?) WHERE id=?", id, version)
		return err
	})
	if err != nil {
		return Representation{}, err
	}
	return Representation{ID: id, VersionID: version, Role: input.Role, Format: input.Format, Width: input.Width, Height: input.Height, Revision: 1}, nil
}

func (s *Store) Representation(ctx context.Context, id ID) (Representation, error) {
	var representation Representation
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requireRepresentationAccess(ctx, db, id); err != nil {
			return err
		}
		return db.QueryRowContext(ctx, "SELECT id,version_id,role,format,width,height,revision FROM migration_visible_representations WHERE id=?", id).
			Scan(&representation.ID, &representation.VersionID, &representation.Role, &representation.Format, &representation.Width, &representation.Height, &representation.Revision)
	})
	return representation, err
}

func (s *Store) SetPreferredVersion(ctx context.Context, photo, version ID, expected int64) error {
	if expected <= 0 {
		return fmt.Errorf("invalid photo revision")
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requirePhotoAccess(ctx, tx, photo); err != nil {
			return err
		}
		if err := requireVersionAccess(ctx, tx, version); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE photos SET preferred_version_id=?,revision=revision+1 WHERE id=? AND revision=? AND deleted=0", version, photo, expected))
	})
}

func (s *Store) SetPreferredRepresentation(ctx context.Context, version, representation ID, expected int64) error {
	if expected <= 0 {
		return fmt.Errorf("invalid version revision")
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireVersionAccess(ctx, tx, version); err != nil {
			return err
		}
		if err := requireRepresentationAccess(ctx, tx, representation); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE photo_versions SET preferred_representation_id=?,revision=revision+1 WHERE id=? AND revision=? AND photo_id IN (SELECT id FROM photos WHERE deleted=0)", representation, version, expected))
	})
}

// AddRoot records an explicitly supplied filesystem comparison policy. Authorization,
// probing, and file operations are separate Phase 07 responsibilities.
func (s *Store) AddRoot(ctx context.Context, input Root) (Root, error) {
	if !filepath.IsAbs(input.Path) || filepath.Clean(input.Path) != input.Path || !text(input.Path, 32768) {
		return Root{}, fmt.Errorf("root path must be a canonical absolute path")
	}
	var id ID
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := checkDriveProtectedRoot(ctx, tx, input.Path); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO roots(path,kind,case_sensitive,normalization) VALUES(?,?,?,?)", input.Path, input.Kind, input.CaseSensitive, input.Normalization)
		if err != nil {
			return err
		}
		number, err := result.LastInsertId()
		if err != nil {
			return err
		}
		id, err = EncodeID(number)
		return err
	})
	if err != nil {
		return Root{}, err
	}
	input.ID = id
	return input, nil
}

func pathKey(relative string, sensitive bool, normalization string) (string, error) {
	if !text(relative, 32768) || relative == "" || relative == "." || strings.HasPrefix(relative, "/") ||
		strings.Contains(relative, `\`) || path.Clean(relative) != relative || relative == ".." || strings.HasPrefix(relative, "../") {
		return "", fmt.Errorf("file location must be a clean root-relative slash path")
	}
	key := relative
	if normalization == "NFC" {
		key = norm.NFC.String(key)
	} else if normalization != "none" {
		return "", fmt.Errorf("unknown root normalization policy %q", normalization)
	}
	if !sensitive {
		key = cases.Fold().String(key)
	}
	if normalization == "NFC" {
		key = norm.NFC.String(key)
	}
	return key, nil
}

func rootPathKey(ctx context.Context, tx *sql.Tx, root ID, relative string) (string, error) {
	var sensitive bool
	var normalization string
	if err := tx.QueryRowContext(ctx, "SELECT case_sensitive,normalization FROM roots WHERE id=?", root).Scan(&sensitive, &normalization); err != nil {
		return "", err
	}
	return pathKey(relative, sensitive, normalization)
}

func (s *Store) AddFile(ctx context.Context, representation ID, expected int64, input FileInstance) (FileInstance, error) {
	if expected <= 0 {
		return FileInstance{}, fmt.Errorf("invalid representation revision")
	}
	var id ID
	err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireRepresentationAccess(ctx, tx, representation); err != nil {
			return err
		}
		key, err := rootPathKey(ctx, tx, input.RootID, input.RelativePath)
		if err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE representations SET revision=revision+1 WHERE id=? AND revision=? AND version_id IN (SELECT v.id FROM photo_versions v JOIN photos p ON p.id=v.photo_id WHERE p.deleted=0)", representation, expected)); err != nil {
			return err
		}
		id, err = allocate(ctx, tx, "file_instances", `INSERT INTO file_instances(representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) VALUES(?,?,?,?,?,?,?)`,
			representation, input.RootID, input.RelativePath, key, input.Status, input.SizeBytes, input.ModifiedNS)
		return err
	})
	if err != nil {
		return FileInstance{}, err
	}
	input.ID, input.RepresentationID, input.Revision = id, representation, 1
	return input, nil
}

func (s *Store) File(ctx context.Context, id ID) (FileInstance, error) {
	var file FileInstance
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := requireFileAccess(ctx, db, id); err != nil {
			return err
		}
		return db.QueryRowContext(ctx, "SELECT id,representation_id,root_id,relative_path,status,size_bytes,modified_ns,revision FROM file_instances WHERE id=?", id).
			Scan(&file.ID, &file.RepresentationID, &file.RootID, &file.RelativePath, &file.Status, &file.SizeBytes, &file.ModifiedNS, &file.Revision)
	})
	return file, err
}

// UpdateFileLocation changes only catalog records; it never moves source bytes.
func (s *Store) UpdateFileLocation(ctx context.Context, file ID, expected int64, root ID, relative string) error {
	if expected <= 0 {
		return fmt.Errorf("invalid file revision")
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFileAccess(ctx, tx, file); err != nil {
			return err
		}
		key, err := rootPathKey(ctx, tx, root, relative)
		if err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE file_instances SET root_id=?,relative_path=?,path_key=?,revision=revision+1 WHERE id=? AND revision=? AND status!='retired'", root, relative, key, file, expected))
	})
}

func (s *Store) RetireFile(ctx context.Context, file ID, expected int64) error {
	if expected <= 0 {
		return fmt.Errorf("invalid file revision")
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFileAccess(ctx, tx, file); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE file_instances SET status='retired',revision=revision+1 WHERE id=? AND revision=? AND status!='retired'", file, expected))
	})
}
