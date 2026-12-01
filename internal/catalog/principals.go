package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

type Capability string

const (
	ReadLibrary     Capability = "read"
	EditLibrary     Capability = "edit"
	AdminLibrary    Capability = "admin"
	EditDescription Capability = "edit-description"
)

var ErrForbidden = errors.New("principal is disabled, changed or lacks the required capability")

type Principal struct {
	ID                   ID
	Username, Role, Hash string
	Disabled             bool
	Revision             int64
	DisplayName          string
}

func (p Principal) FriendlyName() string {
	if p.DisplayName != "" {
		return p.DisplayName
	}
	return p.Username
}

type ActorAudit struct {
	ID                         int64
	PrincipalID                ID
	Username, Action           string
	CatalogRevision, CreatedNS int64
}

func (s *Store) ActorAudit(ctx context.Context) (out []ActorAudit, err error) {
	out = []ActorAudit{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT a.id,a.actor_id,p.username,a.action,a.catalog_revision,a.created_ns FROM actor_audit a JOIN principals p ON p.id=a.actor_id ORDER BY a.id DESC LIMIT 1000")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item ActorAudit
			if err := rows.Scan(&item.ID, &item.PrincipalID, &item.Username, &item.Action, &item.CatalogRevision, &item.CreatedNS); err != nil {
				return err
			}
			out = append(out, item)
		}
		return rows.Err()
	})
	return
}

func (p Principal) Allows(capability Capability) bool {
	if p.Disabled {
		return false
	}
	switch capability {
	case ReadLibrary, EditDescription:
		return p.Role == "owner" || p.Role == "editor" || p.Role == "viewer"
	case EditLibrary:
		return p.Role == "owner" || p.Role == "editor"
	case AdminLibrary:
		return p.Role == "owner"
	default:
		return false
	}
}

type Authority struct {
	Principal  Principal
	Capability Capability
	Action     string
}
type authorityKey struct{}

func WithAuthority(ctx context.Context, a Authority) context.Context {
	return context.WithValue(ctx, authorityKey{}, a)
}
func ContextAuthority(ctx context.Context) (Authority, bool) {
	a, ok := ctx.Value(authorityKey{}).(Authority)
	return a, ok
}

type principalQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

const principalColumns = "id,username,role,disabled,revision,password_hash,coalesce((SELECT display_name FROM visitor_names WHERE principal_id=principals.id),'')"

func scanPrincipal(row *sql.Row) (p Principal, err error) {
	err = row.Scan(&p.ID, &p.Username, &p.Role, &p.Disabled, &p.Revision, &p.Hash, &p.DisplayName)
	return
}
func checkAuthority(ctx context.Context, q principalQuery) error {
	a, ok := ContextAuthority(ctx)
	if !ok {
		return nil
	}
	p, err := scanPrincipal(q.QueryRowContext(ctx, "SELECT "+principalColumns+" FROM principals WHERE id=?", a.Principal.ID))
	if err != nil {
		return err
	}
	if p.Revision != a.Principal.Revision || !p.Allows(a.Capability) || !a.Principal.Allows(a.Capability) {
		return ErrForbidden
	}
	return nil
}
func (s *Store) Principal(ctx context.Context, id ID) (p Principal, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		p, err = scanPrincipal(db.QueryRowContext(ctx, "SELECT "+principalColumns+" FROM principals WHERE id=?", id))
		return err
	})
	return
}
func (s *Store) PrincipalByName(ctx context.Context, name string) (p Principal, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		p, err = scanPrincipal(db.QueryRowContext(ctx, "SELECT "+principalColumns+" FROM principals WHERE username=?", name))
		return err
	})
	return
}
func (s *Store) Principals(ctx context.Context) (out []Principal, err error) {
	out = []Principal{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SELECT "+principalColumns+" FROM principals ORDER BY id")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p Principal
			if err := rows.Scan(&p.ID, &p.Username, &p.Role, &p.Disabled, &p.Revision, &p.Hash, &p.DisplayName); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return
}

var principalName = regexp.MustCompile(`^[a-z][a-z0-9._-]{2,63}$`)

func (s *Store) SavePrincipal(ctx context.Context, p Principal, expected int64) (out Principal, err error) {
	if !principalName.MatchString(p.Username) || (p.Role != "editor" && p.Role != "viewer") || p.ID == "1" || p.Username == "owner" || len(p.Hash) > 256 || p.Hash != "" && len(p.Hash) < 64 {
		return out, ErrInvariant
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if a, ok := ContextAuthority(ctx); ok && !a.Principal.Allows(AdminLibrary) {
			return ErrForbidden
		}
		if p.ID == "" {
			if expected != 0 || p.Hash == "" {
				return ErrInvariant
			}
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM principals").Scan(&count); err != nil {
				return err
			}
			if count >= 256 {
				return ErrBusy
			}
			result, err := tx.ExecContext(ctx, "INSERT INTO principals(username,role,disabled,password_hash) VALUES(?,?,?,?)", p.Username, p.Role, p.Disabled, p.Hash)
			if err != nil {
				return err
			}
			number, err := result.LastInsertId()
			if err != nil {
				return err
			}
			p.ID, err = EncodeID(number)
			if err != nil {
				return err
			}
		} else {
			if expected < 1 {
				return ErrInvariant
			}
			if err := changed(tx.ExecContext(ctx, `UPDATE principals SET role=?,disabled=?,password_hash=CASE WHEN ?='' THEN password_hash ELSE ? END,revision=revision+1 WHERE id=? AND username=? AND revision=?`, p.Role, p.Disabled, p.Hash, p.Hash, p.ID, p.Username, expected)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE jobs SET state='cancel_requested',revision=revision+1 WHERE id IN (SELECT job_id FROM job_actors WHERE actor_id=?) AND state IN ('queued','running','interrupted')`, p.ID); err != nil {
				return err
			}
			if err := settleAll(ctx, tx); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	return s.Principal(ctx, p.ID)
}

func claimResource(ctx context.Context, tx *sql.Tx, kind, id string) error {
	a, ok := ContextAuthority(ctx)
	if !ok {
		return nil
	}
	var actor ID
	err := tx.QueryRowContext(ctx, "SELECT actor_id FROM resource_actors WHERE kind=? AND resource_id=?", kind, id).Scan(&actor)
	if err == nil {
		if actor != a.Principal.ID {
			return ErrForbidden
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO resource_actors VALUES(?,?,?)", kind, id, a.Principal.ID)
	return err
}

func resourceAccess(ctx context.Context, q principalQuery, kind, id string) error {
	a, ok := ContextAuthority(ctx)
	if !ok || a.Principal.Role == "owner" && (kind == "operation" || kind == "job") {
		return nil
	}
	if kind == "operation" || kind == "job" || kind == "preview" {
		statement := "SELECT plan FROM operations WHERE id=?"
		if kind == "job" {
			statement = "SELECT plan FROM operations WHERE job_id=?"
		} else if kind == "preview" {
			statement = "SELECT plan FROM import_previews WHERE id=?"
		}
		var data string
		err := q.QueryRowContext(ctx, statement, id).Scan(&data)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			var plan OperationPlan
			if err := json.Unmarshal([]byte(data), &plan); err != nil {
				return err
			}
			if err := requireOperationAccess(ctx, q, Operation{Plan: plan}); err != nil {
				return err
			}
		}
	}
	var actor ID
	err := q.QueryRowContext(ctx, "SELECT actor_id FROM resource_actors WHERE kind=? AND resource_id=?", kind, id).Scan(&actor)
	if err == nil {
		if actor != a.Principal.ID {
			return ErrForbidden
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	table := map[string]string{"operation": "operations", "preview": "import_previews", "upload": "upload_sessions", "job": "jobs"}[kind]
	if table == "" {
		return ErrInvariant
	}
	var exists bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE id=?)", id).Scan(&exists); err != nil {
		return err
	}
	if exists && a.Principal.Role != "owner" {
		return ErrForbidden
	}
	return nil
}
func jobRequestAccess(ctx context.Context, q principalQuery, id ID) error {
	a, ok := ContextAuthority(ctx)
	if !ok {
		return nil
	}
	var actor ID
	err := q.QueryRowContext(ctx, "SELECT actor_id FROM job_actors WHERE job_id=?", id).Scan(&actor)
	if errors.Is(err, sql.ErrNoRows) {
		if a.Principal.Role == "owner" {
			return nil
		}
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if actor != a.Principal.ID {
		return ErrForbidden
	}
	return nil
}
func (s *Store) ResourceRequestAccess(ctx context.Context, kind, id string) error {
	return s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		a, ok := ContextAuthority(ctx)
		if !ok {
			return nil
		}
		var actor ID
		err := db.QueryRowContext(ctx, "SELECT actor_id FROM resource_actors WHERE kind=? AND resource_id=?", kind, id).Scan(&actor)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && actor != a.Principal.ID {
			return ErrForbidden
		}
		return resourceAccess(ctx, db, kind, id)
	})
}

func (s *Store) JobAuthority(ctx context.Context, id ID) (a Authority, found bool, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var principal ID
		var revision int64
		err := db.QueryRowContext(ctx, "SELECT actor_id,principal_revision,capability,action FROM job_actors WHERE job_id=?", id).Scan(&principal, &revision, &a.Capability, &a.Action)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		a.Principal, err = scanPrincipal(db.QueryRowContext(ctx, "SELECT "+principalColumns+" FROM principals WHERE id=?", principal))
		if err != nil {
			return err
		}
		a.Principal.Revision = revision
		found = true
		return nil
	})
	return
}

func auditAuthority(ctx context.Context, tx *sql.Tx) error {
	a, ok := ContextAuthority(ctx)
	if !ok {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO actor_audit(actor_id,action,catalog_revision,created_ns) SELECT ?,?,revision,? FROM catalog_clock WHERE singleton=1", a.Principal.ID, a.Action, time.Now().UnixNano())
	return err
}
