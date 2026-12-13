package catalog

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

type RemotePolicy struct{ MaxAgeSeconds, Revision int64 }

type AccessToken struct {
	ID                             string
	PrincipalID                    ID
	PrincipalRevision              int64
	Username, Role, Scope, Label   string
	CreatedAt, ExpiresAt, Revision int64
	Revoked                        bool
}

type RemoteSession struct {
	ID                                            string
	PrincipalID                                   ID
	PrincipalRevision                             int64
	Username, Role, TokenID, Origin, Label        string
	TokenRevision, CreatedAt, ExpiresAt, LastSeen int64
}

const (
	remoteDefaultAge int64 = 30 * 24 * 3600
	remoteMaximumAge int64 = 90 * 24 * 3600
)

func accessAdmin(ctx context.Context, q principalQuery) error {
	a, ok := ContextAuthority(ctx)
	if !ok {
		return nil
	}
	p, err := scanPrincipal(q.QueryRowContext(ctx, "SELECT "+principalColumns+" FROM principals WHERE id=?", a.Principal.ID))
	if err != nil {
		return err
	}
	if p.Revision != a.Principal.Revision || !p.Allows(AdminLibrary) || !a.Principal.Allows(AdminLibrary) {
		return ErrForbidden
	}
	return nil
}

func accessRoleRank(role string) int {
	switch role {
	case "viewer":
		return 1
	case "editor":
		return 2
	case "owner":
		return 3
	}
	return 0
}

func accessText(s string, max int, empty bool) bool {
	if !utf8.ValidString(s) || len(s) > max || !empty && strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func accessVerifier(v string) bool {
	if len(v) != 64 || strings.ToLower(v) != v {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}

func accessNow(now int64) bool { return now >= 0 && now <= math.MaxInt64-remoteMaximumAge }

func accessID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func readRemotePolicy(ctx context.Context, q principalQuery) (p RemotePolicy, err error) {
	err = q.QueryRowContext(ctx, "SELECT max_age_seconds,revision FROM remote_policy WHERE singleton=1").Scan(&p.MaxAgeSeconds, &p.Revision)
	return
}

func (s *Store) RemotePolicy(ctx context.Context) (p RemotePolicy, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := accessAdmin(ctx, db); err != nil {
			return err
		}
		p, err = readRemotePolicy(ctx, db)
		return err
	})
	return
}

func (s *Store) SetRemotePolicy(ctx context.Context, expected, maxAge, now int64) (p RemotePolicy, err error) {
	if expected < 1 || maxAge < 3600 || maxAge > remoteMaximumAge || !accessNow(now) {
		return p, ErrInvariant
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := accessAdmin(ctx, tx); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "UPDATE remote_policy SET max_age_seconds=?,revision=revision+1 WHERE singleton=1 AND revision=?", maxAge, expected)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE remote_sessions SET expires_at=min(expires_at,created_at+?)", maxAge); err != nil {
			return err
		}
		p, err = readRemotePolicy(ctx, tx)
		return err
	})
	return
}

const accessTokenColumns = "t.id,t.principal_id,t.principal_revision,p.username,t.role,t.scope,t.label,t.created_at,t.expires_at,t.revision,t.revoked"

type accessScanner interface{ Scan(...any) error }

func scanAccessToken(row accessScanner) (t AccessToken, err error) {
	err = row.Scan(&t.ID, &t.PrincipalID, &t.PrincipalRevision, &t.Username, &t.Role, &t.Scope, &t.Label, &t.CreatedAt, &t.ExpiresAt, &t.Revision, &t.Revoked)
	return
}

func (s *Store) IssueAccessToken(ctx context.Context, principalID ID, role, scope, label, verifier string, expiresAt, now int64) (out AccessToken, err error) {
	if !accessVerifier(verifier) || !accessText(label, 256, true) || !accessNow(now) || expiresAt <= now || accessRoleRank(role) == 0 || scope != "enroll" && scope != "api" {
		return out, ErrInvariant
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := accessAdmin(ctx, tx); err != nil {
			return err
		}
		p, err := scanPrincipal(tx.QueryRowContext(ctx, "SELECT "+principalColumns+" FROM principals WHERE id=?", principalID))
		if err != nil {
			return err
		}
		if p.Disabled || accessRoleRank(role) > accessRoleRank(p.Role) {
			return ErrForbidden
		}
		// Revoked records are retained for owner inspection until the explicit bound needs space.
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM access_tokens").Scan(&count); err != nil {
			return err
		}
		if count >= 256 {
			if _, err := tx.ExecContext(ctx, "DELETE FROM remote_sessions WHERE token_id IN (SELECT id FROM access_tokens WHERE revoked=1)"); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM access_tokens WHERE id IN (SELECT id FROM access_tokens WHERE revoked=1 ORDER BY created_at,id LIMIT ?)", count-255); err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM access_tokens").Scan(&count); err != nil {
				return err
			}
			if count >= 256 {
				return ErrBusy
			}
		}
		id, err := accessID()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO access_tokens(id,principal_id,principal_revision,role,scope,label,verifier,created_at,expires_at) VALUES(?,?,?,?,?,?,?,?,?)`, id, p.ID, p.Revision, role, scope, label, verifier, now, expiresAt); err != nil {
			return err
		}
		out, err = scanAccessToken(tx.QueryRowContext(ctx, "SELECT "+accessTokenColumns+" FROM access_tokens t JOIN principals p ON p.id=t.principal_id WHERE t.id=?", id))
		return err
	})
	return
}

func validAccessPrincipal(ctx context.Context, q principalQuery, id ID, revision int64, role string) (p Principal, err error) {
	p, err = scanPrincipal(q.QueryRowContext(ctx, "SELECT "+principalColumns+" FROM principals WHERE id=?", id))
	if err != nil {
		return
	}
	if p.Disabled || p.Revision != revision || accessRoleRank(role) == 0 || accessRoleRank(role) > accessRoleRank(p.Role) {
		return Principal{}, ErrForbidden
	}
	p.Role = role
	return
}

func validateAccessToken(ctx context.Context, q principalQuery, value, scope string, now int64, byID bool) (t AccessToken, p Principal, err error) {
	column := "verifier"
	if byID {
		column = "id"
	}
	t, err = scanAccessToken(q.QueryRowContext(ctx, "SELECT "+accessTokenColumns+" FROM access_tokens t JOIN principals p ON p.id=t.principal_id WHERE t."+column+"=?", value))
	if err != nil {
		return
	}
	if t.Revoked || t.Scope != scope || now < t.CreatedAt || now >= t.ExpiresAt {
		return AccessToken{}, Principal{}, ErrForbidden
	}
	p, err = validAccessPrincipal(ctx, q, t.PrincipalID, t.PrincipalRevision, t.Role)
	return
}

func (s *Store) ValidateAccessToken(ctx context.Context, verifier, scope string, now int64) (t AccessToken, p Principal, err error) {
	if !accessVerifier(verifier) || !accessNow(now) || scope != "enroll" && scope != "api" {
		return t, p, ErrInvariant
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		t, p, err = validateAccessToken(ctx, tx, verifier, scope, now, false)
		return err
	})
	return
}

func (s *Store) RotateAccessToken(ctx context.Context, id, verifier string, expected, now int64) (out AccessToken, err error) {
	if !accessVerifier(verifier) || expected < 1 || !accessNow(now) {
		return out, ErrInvariant
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := accessAdmin(ctx, tx); err != nil {
			return err
		}
		t, err := scanAccessToken(tx.QueryRowContext(ctx, "SELECT "+accessTokenColumns+" FROM access_tokens t JOIN principals p ON p.id=t.principal_id WHERE t.id=?", id))
		if err != nil {
			return err
		}
		if t.Revision != expected {
			return ErrConflict
		}
		if t.Revoked || now < t.CreatedAt || now >= t.ExpiresAt {
			return ErrForbidden
		}
		if _, err := validAccessPrincipal(ctx, tx, t.PrincipalID, t.PrincipalRevision, t.Role); err != nil {
			return err
		}
		var previous string
		if err := tx.QueryRowContext(ctx, "SELECT verifier FROM access_tokens WHERE id=?", id).Scan(&previous); err != nil {
			return err
		}
		if verifier == previous {
			return ErrInvariant
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM remote_sessions WHERE token_id=?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE access_tokens SET verifier=?,revision=revision+1 WHERE id=?", verifier, id); err != nil {
			return err
		}
		out, err = scanAccessToken(tx.QueryRowContext(ctx, "SELECT "+accessTokenColumns+" FROM access_tokens t JOIN principals p ON p.id=t.principal_id WHERE t.id=?", id))
		return err
	})
	return
}

func (s *Store) RevokeAccessToken(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := accessAdmin(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM remote_sessions WHERE token_id=?", id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE access_tokens SET revoked=1,revision=revision+1 WHERE id=? AND revoked=0", id)
		return err
	})
}

func (s *Store) AccessTokens(ctx context.Context) (out []AccessToken, err error) {
	out = []AccessToken{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := accessAdmin(ctx, db); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT "+accessTokenColumns+" FROM access_tokens t JOIN principals p ON p.id=t.principal_id ORDER BY t.created_at,t.id")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanAccessToken(rows)
			if err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return
}

const remoteSessionColumns = "s.id,s.principal_id,s.principal_revision,p.username,s.role,coalesce(s.token_id,''),s.origin,s.label,s.token_revision,s.created_at,s.expires_at,s.last_seen"

func scanRemoteSession(row accessScanner) (s RemoteSession, err error) {
	err = row.Scan(&s.ID, &s.PrincipalID, &s.PrincipalRevision, &s.Username, &s.Role, &s.TokenID, &s.Origin, &s.Label, &s.TokenRevision, &s.CreatedAt, &s.ExpiresAt, &s.LastSeen)
	return
}

func validateRemoteSession(ctx context.Context, q principalQuery, r RemoteSession, now int64) (RemoteSession, Principal, error) {
	p, err := validAccessPrincipal(ctx, q, r.PrincipalID, r.PrincipalRevision, r.Role)
	if err != nil {
		return RemoteSession{}, Principal{}, err
	}
	policy, err := readRemotePolicy(ctx, q)
	if err != nil {
		return RemoteSession{}, Principal{}, err
	}
	r.ExpiresAt = min(r.ExpiresAt, r.CreatedAt+policy.MaxAgeSeconds)
	if r.TokenID != "" {
		t, _, err := validateAccessToken(ctx, q, r.TokenID, "enroll", now, true)
		if err != nil {
			return RemoteSession{}, Principal{}, err
		}
		if t.Revision != r.TokenRevision || t.PrincipalID != r.PrincipalID || accessRoleRank(r.Role) > accessRoleRank(t.Role) {
			return RemoteSession{}, Principal{}, ErrForbidden
		}
		r.ExpiresAt = min(r.ExpiresAt, t.ExpiresAt)
	}
	if now < r.CreatedAt || now >= r.ExpiresAt {
		return RemoteSession{}, Principal{}, ErrForbidden
	}
	r.Username = p.Username
	return r, p, nil
}

func (s *Store) CreateRemoteSession(ctx context.Context, r RemoteSession, verifier string, now int64) (out RemoteSession, err error) {
	return s.createRemoteSession(ctx, r, verifier, now, "")
}

// CreateVisitorSession creates a distinct passwordless principal and its ticket atomically.
func (s *Store) CreateVisitorSession(ctx context.Context, r RemoteSession, name, verifier string, now int64) (out RemoteSession, p Principal, err error) {
	if !accessText(name, 128, false) {
		return out, p, ErrInvariant
	}
	out, err = s.createRemoteSession(ctx, r, verifier, now, name)
	if err == nil {
		p = Principal{ID: out.PrincipalID, Username: out.Username, Role: out.Role, Revision: out.PrincipalRevision, DisplayName: name}
	}
	return
}

func (s *Store) createRemoteSession(ctx context.Context, r RemoteSession, verifier string, now int64, visitorName string) (out RemoteSession, err error) {
	if visitorName != "" {
		if !accessText(visitorName, 128, false) || (r.Role != "viewer" && r.Role != "editor") || r.TokenID != "" {
			return out, ErrInvariant
		}
		r.PrincipalRevision = 1
	}
	if !accessVerifier(verifier) || !accessNow(now) || !accessText(r.Origin, 512, false) || !accessText(r.Label, 256, true) || r.PrincipalRevision < 1 || accessRoleRank(r.Role) == 0 || r.ExpiresAt < 0 || r.TokenID == "" && r.TokenRevision != 0 {
		return out, ErrInvariant
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if visitorName != "" {
			if err := accessAdmin(ctx, tx); err != nil {
				return err
			}
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM principals").Scan(&count); err != nil {
				return err
			}
			if count >= 256 {
				return ErrBusy
			}
			id, err := accessID()
			if err != nil {
				return err
			}
			result, err := tx.ExecContext(ctx, "INSERT INTO principals(username,role,password_hash) VALUES(?,?,'')", "visitor-"+id, r.Role)
			if err != nil {
				return err
			}
			number, err := result.LastInsertId()
			if err != nil {
				return err
			}
			r.PrincipalID, err = EncodeID(number)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO visitor_names(principal_id,display_name) VALUES(?,?)", r.PrincipalID, visitorName); err != nil {
				return err
			}
			r.ExpiresAt = now + remoteDefaultAge
		}
		r.CreatedAt, r.LastSeen = now, now
		policy, err := readRemotePolicy(ctx, tx)
		if err != nil {
			return err
		}
		if r.ExpiresAt == 0 {
			r.ExpiresAt = now + policy.MaxAgeSeconds
		}
		r, _, err = validateRemoteSession(ctx, tx, r, now)
		if err != nil {
			return err
		}
		// Expired or principal/token-invalid records must not consume durable device slots.
		if _, err := tx.ExecContext(ctx, `DELETE FROM remote_sessions WHERE expires_at<=? OR created_at+(SELECT max_age_seconds FROM remote_policy WHERE singleton=1)<=?
OR EXISTS(SELECT 1 FROM principals p WHERE p.id=remote_sessions.principal_id AND (p.disabled=1 OR p.revision!=remote_sessions.principal_revision))
OR (token_id IS NOT NULL AND EXISTS(SELECT 1 FROM access_tokens t WHERE t.id=remote_sessions.token_id AND (t.revoked=1 OR t.revision!=remote_sessions.token_revision OR t.expires_at<=?)))`, now, now, now); err != nil {
			return err
		}
		var total, owned int
		if err := tx.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(principal_id=?),0) FROM remote_sessions", r.PrincipalID).Scan(&total, &owned); err != nil {
			return err
		}
		if total >= 32 || owned >= 4 {
			return ErrBusy
		}
		r.ID, err = accessID()
		if err != nil {
			return err
		}
		var token any
		if r.TokenID != "" {
			token = r.TokenID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO remote_sessions(id,principal_id,principal_revision,role,token_id,token_revision,origin,label,verifier,created_at,expires_at,last_seen) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, r.ID, r.PrincipalID, r.PrincipalRevision, r.Role, token, r.TokenRevision, r.Origin, r.Label, verifier, r.CreatedAt, r.ExpiresAt, r.LastSeen); err != nil {
			return err
		}
		out = r
		return nil
	})
	return
}

func (s *Store) RemoteSession(ctx context.Context, verifier, origin string, now int64) (r RemoteSession, p Principal, err error) {
	if !accessVerifier(verifier) || !accessNow(now) || !accessText(origin, 512, false) {
		return r, p, ErrInvariant
	}
	return s.remoteSession(ctx, now, "s.verifier=? AND s.origin=?", verifier, origin)
}

func (s *Store) remoteSession(ctx context.Context, now int64, where string, args ...any) (r RemoteSession, p Principal, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) (result error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, rollback(tx)) }()
		r, err = scanRemoteSession(tx.QueryRowContext(ctx, "SELECT "+remoteSessionColumns+" FROM remote_sessions s JOIN principals p ON p.id=s.principal_id WHERE "+where, args...))
		if err != nil {
			return err
		}
		r, p, err = validateRemoteSession(ctx, tx, r, now)
		return err
	})
	return
}

func (s *Store) RemoteSessions(ctx context.Context, now int64) (out []RemoteSession, err error) {
	out = []RemoteSession{}
	if !accessNow(now) {
		return out, ErrInvariant
	}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		if err := accessAdmin(ctx, db); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, "SELECT "+remoteSessionColumns+" FROM remote_sessions s JOIN principals p ON p.id=s.principal_id ORDER BY s.created_at,s.id")
		if err != nil {
			return err
		}
		var records []RemoteSession
		for rows.Next() {
			r, err := scanRemoteSession(rows)
			if err != nil {
				rows.Close()
				return err
			}
			records = append(records, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, r := range records {
			r, _, err = validateRemoteSession(ctx, db, r, now)
			if errors.Is(err, ErrForbidden) {
				continue
			}
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return nil
	})
	return
}

func (s *Store) RevokeRemoteSession(ctx context.Context, id string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if a, ok := ContextAuthority(ctx); ok {
			var principalID ID
			if err := tx.QueryRowContext(ctx, "SELECT principal_id FROM remote_sessions WHERE id=?", id).Scan(&principalID); err != nil {
				return err
			}
			if principalID != a.Principal.ID {
				if err := accessAdmin(ctx, tx); err != nil {
					return err
				}
			}
		}
		return changed(tx.ExecContext(ctx, "DELETE FROM remote_sessions WHERE id=?", id))
	})
}

func (s *Store) RevokeRemoteSessions(ctx context.Context, origin string) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := accessAdmin(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM remote_sessions WHERE ?='' OR origin=?", origin, origin)
		return err
	})
}

func (s *Store) TouchRemoteSession(ctx context.Context, id string, now int64) error {
	if !accessNow(now) {
		return ErrInvariant
	}
	r, _, err := s.remoteSession(ctx, now, "s.id=?", id)
	if err != nil {
		return err
	}
	if now-r.LastSeen < 60 {
		return nil
	}
	// Activity timestamps must not queue behind work needed to serve the library.
	return s.tryWrite(ctx, func(ctx context.Context, tx *sql.Tx) error {
		r, err := scanRemoteSession(tx.QueryRowContext(ctx, "SELECT "+remoteSessionColumns+" FROM remote_sessions s JOIN principals p ON p.id=s.principal_id WHERE s.id=?", id))
		if err != nil {
			return err
		}
		if _, _, err := validateRemoteSession(ctx, tx, r, now); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE remote_sessions SET last_seen=? WHERE id=? AND last_seen<=?", now, id, now-60)
		return err
	})
}

func (s *Store) RemoteKeys(ctx context.Context) (auth, encryption []byte, err error) {
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := accessAdmin(ctx, tx); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM remote_keys)").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			keys := make([]byte, 64)
			if _, err := rand.Read(keys); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO remote_keys VALUES(1,?,?)", keys[:32], keys[32:]); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, "SELECT authentication,encryption FROM remote_keys WHERE singleton=1").Scan(&auth, &encryption)
	})
	return
}
