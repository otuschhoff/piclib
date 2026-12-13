package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/geometry"
)

type Person struct {
	ID       string
	Name     string
	Revision int64
	Deleted  bool
	Count    int64
}
type Face struct {
	ID                            string
	Representation, File          ID
	SourceRevision, Person, State string
	Region                        geometry.Rect
	Basis, Provenance             string
	Revision                      int64
	Deleted                       bool
}
type FaceInput struct {
	Face
	Expected      int64
	ExpectedClock int64
}
type PeopleSnapshot struct {
	People                      []Person
	Faces                       []Face
	CreatedPeople, CreatedFaces []string
}
type PeopleChange struct {
	ID, Action string
	Undone     bool
}

const faceColumns = "f.id,f.representation_id,f.file_id,f.source_revision,coalesce(f.person_id,''),f.state,f.x,f.y,f.w,f.h,f.basis,f.provenance,f.revision,f.deleted"

func scanFace(row scanner) (f Face, err error) {
	err = row.Scan(&f.ID, &f.Representation, &f.File, &f.SourceRevision, &f.Person, &f.State, &f.Region.X, &f.Region.Y, &f.Region.W, &f.Region.H, &f.Basis, &f.Provenance, &f.Revision, &f.Deleted)
	return
}
func readFaces(ctx context.Context, tx *sql.Tx, where string, args ...any) (out []Face, err error) {
	out = []Face{}
	rows, err := tx.QueryContext(ctx, "SELECT "+faceColumns+" FROM faces f "+where+" ORDER BY f.id LIMIT 1001", args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		f, err := scanFace(rows)
		if err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		out = append(out, f)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	if len(out) > 1000 {
		return nil, fmt.Errorf("%w: operation exceeds 1000 face regions; narrow the selection", ErrInvariant)
	}
	for _, f := range out {
		if err := requireFileAccess(ctx, tx, f.File); err != nil {
			return nil, err
		}
	}
	return out, nil
}
func readPerson(ctx context.Context, tx *sql.Tx, id string) (p Person, err error) {
	if !privateAccess(ctx) {
		var hidden bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM faces f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE f.person_id=? AND p.private=1 AND f.deleted=0)`, id).Scan(&hidden); err != nil {
			return
		}
		if hidden {
			return p, ErrNotFound
		}
	}
	err = tx.QueryRowContext(ctx, "SELECT id,name,revision,deleted FROM people WHERE id=?", id).Scan(&p.ID, &p.Name, &p.Revision, &p.Deleted)
	return
}
func savePeopleHistory(ctx context.Context, tx *sql.Tx, action string, before PeopleSnapshot) (string, error) {
	data, err := json.Marshal(before)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	_, err = tx.ExecContext(ctx, "INSERT INTO people_history(id,action,before_json,after_clock) SELECT ?,?,?,revision FROM catalog_clock", id, action, string(data))
	return id, err
}
func (s *Store) People(ctx context.Context, after string, queries ...string) (out []Person, more bool, err error) {
	if after != "" {
		id, err := uuid.Parse(after)
		if err != nil || id.String() != after {
			return nil, false, fmt.Errorf("%w: invalid people cursor", ErrInvariant)
		}
	}
	if len(queries) > 1 {
		return nil, false, fmt.Errorf("%w: only one people query is allowed", ErrInvariant)
	}
	query := ""
	if len(queries) == 1 {
		if !text(queries[0], 256) || strings.ContainsFunc(queries[0], unicode.IsControl) {
			return nil, false, fmt.Errorf("%w: people query requires at most 256 UTF-8 bytes without controls", ErrInvariant)
		}
		query = strings.TrimSpace(queries[0])
	}
	out = []Person{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `WITH visible AS (SELECT f.person_id,count(*) AS n FROM faces f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos ph ON ph.id=v.photo_id WHERE f.deleted=0 AND ph.deleted=0 AND (ph.private=0 OR ?) GROUP BY f.person_id)
SELECT p.id,p.name,p.revision,p.deleted,coalesce(visible.n,0) FROM people p LEFT JOIN visible ON visible.person_id=p.id WHERE p.deleted=0 AND p.id>? AND (? OR visible.n>0 OR NOT EXISTS(SELECT 1 FROM faces f WHERE f.person_id=p.id)) AND instr(lower(p.name),lower(?))>0 ORDER BY p.id LIMIT 101`, privateAccess(ctx), after, privateAccess(ctx), query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p Person
			if err := rows.Scan(&p.ID, &p.Name, &p.Revision, &p.Deleted, &p.Count); err != nil {
				return err
			}
			out = append(out, p)
		}
		more = len(out) > 100
		if more {
			out = out[:100]
		}
		return rows.Err()
	})
	return
}
func (s *Store) Faces(ctx context.Context, photo ID) (out []Face, err error) {
	out = []Face{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		if err := requirePhotoAccess(ctx, db, photo); err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		out, err = readFaces(ctx, tx, "JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE p.id=? AND p.deleted=0 AND f.deleted=0", photo)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	return
}
func (s *Store) SavePerson(ctx context.Context, id, name, action string, expected int64) (history string, err error) {
	name = strings.TrimSpace(name)
	if action != "delete" && (!text(name, 128) || name == "") {
		return "", fmt.Errorf("%w: person name must contain 1-128 UTF-8 bytes", ErrInvariant)
	}
	if action != "create" && action != "rename" && action != "delete" {
		return "", fmt.Errorf("%w: invalid person action", ErrInvariant)
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		before := PeopleSnapshot{}
		if action == "create" {
			if id != "" || expected != 0 {
				return fmt.Errorf("%w: new person must not have an existing identity", ErrInvariant)
			}
			id = uuid.NewString()
			before.CreatedPeople = []string{id}
			if _, err := tx.ExecContext(ctx, "INSERT INTO people(id,name) VALUES(?,?)", id, name); err != nil {
				return err
			}
		} else {
			p, err := readPerson(ctx, tx, id)
			if err != nil {
				return err
			}
			if p.Revision != expected || p.Deleted {
				return ErrConflict
			}
			before.People = []Person{p}
			if action == "delete" {
				before.Faces, err = readFaces(ctx, tx, "WHERE f.person_id=? AND f.deleted=0", id)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE faces SET person_id=NULL,state='unknown',revision=revision+1 WHERE person_id=? AND deleted=0", id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE people SET deleted=1,revision=revision+1 WHERE id=?", id); err != nil {
					return err
				}
			} else {
				if _, err := tx.ExecContext(ctx, "UPDATE people SET name=?,revision=revision+1 WHERE id=?", name, id); err != nil {
					return err
				}
			}
		}
		var err error
		history, err = savePeopleHistory(ctx, tx, action, before)
		return err
	})
	return
}
func (s *Store) SaveFace(ctx context.Context, in FaceInput, action string) (history string, err error) {
	if action != "save" && action != "delete" && action != "state" {
		return "", fmt.Errorf("%w: invalid face action", ErrInvariant)
	}
	if action != "delete" && ((in.State == "confirmed") != (in.Person != "") || (in.State != "confirmed" && in.State != "unknown" && in.State != "ignored" && in.State != "not_face")) {
		return "", fmt.Errorf("%w: invalid face state/person", ErrInvariant)
	}
	if action == "save" {
		if err := in.Region.Validate(); err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvariant, err)
		}
		if in.Basis != "upright_full" && in.Basis != "representation_preview" {
			return "", fmt.Errorf("%w: invalid region basis", ErrInvariant)
		}
		if !json.Valid([]byte(in.Provenance)) || len(in.Provenance) > 65536 || !canonicalHash(in.SourceRevision) {
			return "", fmt.Errorf("%w: invalid transform provenance", ErrInvariant)
		}
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		before := PeopleSnapshot{}
		if in.ExpectedClock > 0 {
			if err := checkClock(ctx, tx, in.ExpectedClock); err != nil {
				return err
			}
		}
		if in.ID != "" {
			old, err := scanFace(tx.QueryRowContext(ctx, "SELECT "+faceColumns+" FROM faces f WHERE f.id=?", in.ID))
			if err != nil {
				return err
			}
			if err := requireFileAccess(ctx, tx, old.File); err != nil {
				return err
			}
			if old.Deleted || old.Revision != in.Expected {
				return ErrConflict
			}
			if action == "state" {
				if in.File != "" && (in.File != old.File || in.SourceRevision != old.SourceRevision) {
					return ErrConflict
				}
				in.File, in.Representation, in.SourceRevision = old.File, old.Representation, old.SourceRevision
				in.Region, in.Basis, in.Provenance = old.Region, old.Basis, old.Provenance
			}
			if action == "save" && old.Representation != in.Representation {
				return fmt.Errorf("%w: region cannot change representation", ErrInvariant)
			}
			before.Faces = []Face{old}
		} else if action != "save" || in.Expected != 0 {
			return fmt.Errorf("%w: invalid new region", ErrInvariant)
		}
		if in.File != "" {
			if err := requireFileAccess(ctx, tx, in.File); err != nil {
				return err
			}
		}
		if action == "delete" {
			if _, err := tx.ExecContext(ctx, "UPDATE faces SET deleted=1,revision=revision+1 WHERE id=?", in.ID); err != nil {
				return err
			}
		} else {
			var representation ID
			var deleted bool
			if err := tx.QueryRowContext(ctx, `SELECT f.representation_id,p.deleted FROM file_instances f JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE f.id=? AND f.status!='retired'`, in.File).Scan(&representation, &deleted); err != nil {
				return err
			}
			if deleted || representation != in.Representation {
				return ErrConflict
			}
			var person any
			if in.Person != "" {
				p, err := readPerson(ctx, tx, in.Person)
				if err != nil {
					return err
				}
				if p.Deleted {
					return ErrConflict
				}
				person = in.Person
			}
			if in.ID == "" {
				in.ID = uuid.NewString()
				before.CreatedFaces = []string{in.ID}
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO faces(id,representation_id,file_id,source_revision,person_id,state,x,y,w,h,basis,provenance) VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET file_id=excluded.file_id,source_revision=excluded.source_revision,person_id=excluded.person_id,state=excluded.state,x=excluded.x,y=excluded.y,w=excluded.w,h=excluded.h,basis=excluded.basis,provenance=excluded.provenance,revision=faces.revision+1`, in.ID, in.Representation, in.File, in.SourceRevision, person, in.State, in.Region.X, in.Region.Y, in.Region.W, in.Region.H, in.Basis, in.Provenance)
			if err != nil {
				return err
			}
		}
		var err error
		history, err = savePeopleHistory(ctx, tx, "face-"+action, before)
		return err
	})
	return
}

func (s *Store) MergeSplitPeople(ctx context.Context, action, from, to, name string, expectedFrom, expectedTo int64, faces []string) (history string, err error) {
	if action != "merge" && action != "split" {
		return "", fmt.Errorf("%w: invalid identity action", ErrInvariant)
	}
	if action == "split" && (len(faces) == 0 || len(faces) > 1000 || strings.TrimSpace(name) == "" || !text(name, 128)) {
		return "", fmt.Errorf("%w: split requires a name and 1-1000 selected face regions", ErrInvariant)
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := readPerson(ctx, tx, from)
		if err != nil {
			return err
		}
		if p.Deleted || p.Revision != expectedFrom {
			return ErrConflict
		}
		before := PeopleSnapshot{People: []Person{p}}
		all, err := readFaces(ctx, tx, "WHERE f.person_id=? AND f.deleted=0", from)
		if err != nil {
			return err
		}
		if action == "merge" {
			if from == to {
				return fmt.Errorf("%w: choose distinct identities", ErrInvariant)
			}
			target, err := readPerson(ctx, tx, to)
			if err != nil {
				return err
			}
			if target.Deleted || target.Revision != expectedTo {
				return ErrConflict
			}
			before.People = append(before.People, target)
			before.Faces = all
			if _, err := tx.ExecContext(ctx, "UPDATE people SET deleted=1,revision=revision+1 WHERE id=?", from); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE people SET revision=revision+1 WHERE id=?", to); err != nil {
				return err
			}
		} else {
			selected := map[string]bool{}
			for _, id := range faces {
				if selected[id] {
					return fmt.Errorf("%w: duplicate face selection", ErrInvariant)
				}
				selected[id] = true
			}
			for _, f := range all {
				if selected[f.ID] {
					before.Faces = append(before.Faces, f)
				}
			}
			if len(before.Faces) != len(faces) {
				return ErrConflict
			}
			to = uuid.NewString()
			before.CreatedPeople = []string{to}
			if _, err := tx.ExecContext(ctx, "INSERT INTO people(id,name) VALUES(?,?)", to, strings.TrimSpace(name)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE people SET revision=revision+1 WHERE id=?", from); err != nil {
				return err
			}
		}
		for _, f := range before.Faces {
			if _, err := tx.ExecContext(ctx, "UPDATE faces SET person_id=?,revision=revision+1 WHERE id=?", to, f.ID); err != nil {
				return err
			}
		}
		history, err = savePeopleHistory(ctx, tx, action, before)
		return err
	})
	return
}

func (s *Store) UndoPeople(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var data string
		var clock, current int64
		var undone bool
		if err := tx.QueryRowContext(ctx, "SELECT before_json,after_clock,undone FROM people_history WHERE id=?", id).Scan(&data, &clock, &undone); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM catalog_clock").Scan(&current); err != nil {
			return err
		}
		if undone || clock != current {
			return ErrConflict
		}
		var before PeopleSnapshot
		if err := json.Unmarshal([]byte(data), &before); err != nil {
			return err
		}
		for _, p := range before.People {
			if _, err := readPerson(ctx, tx, p.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE people SET name=?,deleted=?,revision=revision+1 WHERE id=?", p.Name, p.Deleted, p.ID); err != nil {
				return err
			}
		}
		for _, f := range before.Faces {
			if err := requireFileAccess(ctx, tx, f.File); err != nil {
				return err
			}
			var person any
			if f.Person != "" {
				person = f.Person
			}
			if _, err := tx.ExecContext(ctx, `UPDATE faces SET person_id=?,state=?,x=?,y=?,w=?,h=?,file_id=?,source_revision=?,basis=?,provenance=?,deleted=?,revision=revision+1 WHERE id=?`, person, f.State, f.Region.X, f.Region.Y, f.Region.W, f.Region.H, f.File, f.SourceRevision, f.Basis, f.Provenance, f.Deleted, f.ID); err != nil {
				return err
			}
		}
		for _, id := range before.CreatedFaces {
			if _, err := tx.ExecContext(ctx, "UPDATE faces SET deleted=1,revision=revision+1 WHERE id=?", id); err != nil {
				return err
			}
		}
		for _, id := range before.CreatedPeople {
			if _, err := tx.ExecContext(ctx, "UPDATE people SET deleted=1,revision=revision+1 WHERE id=?", id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE people_history SET undone=1 WHERE id=?", id)
		return err
	})
}
func (s *Store) PeopleHistory(ctx context.Context) (out []PeopleChange, err error) {
	out = []PeopleChange{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT id,action,undone FROM people_history ORDER BY rowid DESC LIMIT 50")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h PeopleChange
			if err := rows.Scan(&h.ID, &h.Action, &h.Undone); err != nil {
				return err
			}
			out = append(out, h)
		}
		return rows.Err()
	})
	return
}
