package catalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/storage"
)

func accessTestVerifier(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }

func TestVisitorSessionAtomicCapacityIdentityAndPolicy(t *testing.T) {
	for _, age := range []int64{3600, remoteDefaultAge, remoteMaximumAge} {
		t.Run(fmt.Sprint(age), func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			policy, err := s.RemotePolicy(ctx)
			if err != nil {
				t.Fatal(err)
			}
			now := int64(1700000000)
			if _, err := s.SetRemotePolicy(ctx, policy.Revision, age, now); err != nil {
				t.Fatal(err)
			}
			create := func(index int) (RemoteSession, Principal, error) {
				return s.CreateVisitorSession(ctx, RemoteSession{Role: "viewer", Origin: "https://photos.example", Label: "Unverified visitor: owner"}, "owner", accessTestVerifier(fmt.Sprint(index)), now)
			}
			seen := map[ID]bool{}
			for i := 0; i < 32; i++ {
				device, p, err := create(i)
				if err != nil {
					t.Fatal(i, err)
				}
				if p.ID == "1" || p.Hash != "" || p.FriendlyName() != "owner" || p.Username == "owner" || p.Role != "viewer" || device.ExpiresAt != now+min(age, remoteDefaultAge) || seen[p.ID] {
					t.Fatal(device, p)
				}
				seen[p.ID] = true
			}
			before, err := s.Principals(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := create(32); !errors.Is(err, ErrBusy) {
				t.Fatal(err)
			}
			after, err := s.Principals(ctx)
			if err != nil || len(before) != len(after) {
				t.Fatal("failed ticket allocated an orphan principal", err)
			}
			for _, role := range []string{"owner", "unknown"} {
				if _, _, err := s.CreateVisitorSession(ctx, RemoteSession{Role: role, Origin: "https://photos.example"}, "Name", accessTestVerifier(role), now); !errors.Is(err, ErrInvariant) {
					t.Fatal(role, err)
				}
			}
		})
	}
}

func accessTestToken(t *testing.T, s *Store, p Principal, role, scope, name string, now int64) AccessToken {
	t.Helper()
	token, err := s.IssueAccessToken(context.Background(), p.ID, role, scope, name, accessTestVerifier(name), now+remoteMaximumAge, now)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func accessTestSession(t *testing.T, s *Store, p Principal, token AccessToken, name string, now int64) RemoteSession {
	t.Helper()
	r, err := s.CreateRemoteSession(context.Background(), RemoteSession{
		PrincipalID: p.ID, PrincipalRevision: p.Revision, Role: "viewer",
		TokenID: token.ID, TokenRevision: token.Revision, Origin: "https://photos.example", Label: name,
	}, accessTestVerifier(name), now)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRemoteSessionReadsDoNotEnterWriterQueue(t *testing.T) {
	for _, name := range []string{"writer_occupied", "queue_full"} {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			p := testPrincipal(t, s, "alice", "viewer")
			now := int64(1700000000)
			device := accessTestSession(t, s, p, AccessToken{}, "reader", now)
			s.writers <- struct{}{}
			release := func() { <-s.writers }
			defer func() { release() }()
			if name == "queue_full" {
				for i := 0; i < cap(s.queue); i++ {
					s.queue <- struct{}{}
					defer func() { <-s.queue }()
				}
			}
			ctx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			got, principal, err := s.RemoteSession(ctx, accessTestVerifier("reader"), device.Origin, now+59)
			if err != nil || got.ID != device.ID || principal.ID != p.ID {
				t.Fatal("read-only ticket validation depended on writer capacity", err)
			}
			if err := s.TouchRemoteSession(ctx, device.ID, now+59); err != nil {
				t.Fatal("recent activity unnecessarily entered writer queue", err)
			}
			if err := s.TouchRemoteSession(ctx, device.ID, now+60); !errors.Is(err, ErrBusy) || ctx.Err() != nil {
				t.Fatal("overdue activity must defer immediately when writer capacity is full", err, ctx.Err())
			}
			if _, _, err := s.RemoteSession(ctx, accessTestVerifier("reader"), device.Origin, device.ExpiresAt); !errors.Is(err, ErrForbidden) {
				t.Fatal("writer contention bypassed expiry", err)
			}
			if err := s.TouchRemoteSession(ctx, device.ID, device.ExpiresAt); !errors.Is(err, ErrForbidden) {
				t.Fatal("activity fast path bypassed expiry", err)
			}
			if _, _, err := s.RemoteSession(ctx, accessTestVerifier("reader"), "https://wrong.example", now); !errors.Is(err, ErrNotFound) {
				t.Fatal("writer contention bypassed origin binding", err)
			}
			if name == "writer_occupied" {
				release()
				release = func() {}
				if err := s.TouchRemoteSession(ctx, device.ID, now+61); err != nil {
					t.Fatal("activity did not recover when writer became available", err)
				}
				got, _, err := s.RemoteSession(ctx, accessTestVerifier("reader"), device.Origin, now+61)
				if err != nil || got.LastSeen != now+61 || got.ExpiresAt != device.ExpiresAt {
					t.Fatal("activity retry lost timestamp or slid ticket expiry", err)
				}
				if err := s.RevokeRemoteSession(ctx, device.ID); err != nil {
					t.Fatal(err)
				}
				if _, _, err := s.RemoteSession(ctx, accessTestVerifier("reader"), device.Origin, now+61); !errors.Is(err, ErrNotFound) {
					t.Fatal("read-only validation ignored revocation", err)
				}
			}
		})
	}
}

func TestRemotePolicyAbsoluteBoundariesAndCAS(t *testing.T) {
	for _, age := range []int64{3600, remoteDefaultAge, remoteMaximumAge} {
		t.Run(fmt.Sprint(age), func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			p := testPrincipal(t, s, "alice", "editor")
			policy, err := s.RemotePolicy(ctx)
			if err != nil || policy != (RemotePolicy{remoteDefaultAge, 1}) {
				t.Fatal(policy, err)
			}
			now := int64(1700000000)
			policy, err = s.SetRemotePolicy(ctx, policy.Revision, age, now)
			if err != nil || policy.MaxAgeSeconds != age || policy.Revision != 2 {
				t.Fatal(policy, err)
			}
			if _, err := s.SetRemotePolicy(ctx, 1, 3600, now); !errors.Is(err, ErrConflict) {
				t.Fatal("stale policy", err)
			}
			for _, invalid := range []int64{3599, remoteMaximumAge + 1} {
				if _, err := s.SetRemotePolicy(ctx, 2, invalid, now); !errors.Is(err, ErrInvariant) {
					t.Fatal("invalid bound", err)
				}
			}
			r := accessTestSession(t, s, p, AccessToken{}, "device", now)
			if r.CreatedAt != now || r.ExpiresAt != now+age || r.LastSeen != now {
				t.Fatal(r)
			}
			if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device"), r.Origin, now+age-1); err != nil {
				t.Fatal("premature expiry", err)
			}
			if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device"), r.Origin, now+age); !errors.Is(err, ErrForbidden) {
				t.Fatal("absolute boundary", err)
			}
			if err := s.TouchRemoteSession(ctx, r.ID, now+59); err != nil {
				t.Fatal(err)
			}
			list, err := s.RemoteSessions(ctx, now+59)
			if err != nil || len(list) != 1 || list[0].LastSeen != now {
				t.Fatal(list, err)
			}
			if err := s.TouchRemoteSession(ctx, r.ID, now+60); err != nil {
				t.Fatal(err)
			}
			list, err = s.RemoteSessions(ctx, now+60)
			if err != nil || len(list) != 1 || list[0].LastSeen != now+60 || list[0].ExpiresAt != r.ExpiresAt {
				t.Fatal(list, err)
			}
		})
	}
}

func TestRemotePolicyReductionNeverReextendsSessions(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	p := testPrincipal(t, s, "alice", "editor")
	now := int64(10000)
	r := accessTestSession(t, s, p, AccessToken{}, "device", now)
	if _, err := s.SetRemotePolicy(ctx, 1, 3600, now+120); err != nil {
		t.Fatal(err)
	}
	r, _, err := s.RemoteSession(ctx, accessTestVerifier("device"), r.Origin, now+3599)
	if err != nil || r.ExpiresAt != now+3600 {
		t.Fatal(r, err)
	}
	if _, err := s.SetRemotePolicy(ctx, 2, remoteMaximumAge, now+240); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device"), r.Origin, now+3600); !errors.Is(err, ErrForbidden) {
		t.Fatal("policy increase revived a capped session", err)
	}
}

func TestAccessTokenScopesCeilingsRotationAndRevocation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	p := testPrincipal(t, s, "alice", "editor")
	now := int64(10000)
	token := accessTestToken(t, s, p, "viewer", "enroll", "enrollment", now)
	if _, err := s.IssueAccessToken(ctx, p.ID, "owner", "enroll", "", accessTestVerifier("elevated"), now+100, now); !errors.Is(err, ErrForbidden) {
		t.Fatal("elevated token", err)
	}
	if _, _, err := s.ValidateAccessToken(ctx, accessTestVerifier("enrollment"), "api", now); !errors.Is(err, ErrForbidden) {
		t.Fatal("scope confusion", err)
	}
	_, effective, err := s.ValidateAccessToken(ctx, accessTestVerifier("enrollment"), "enroll", now)
	if err != nil || effective.Role != "viewer" {
		t.Fatal(effective, err)
	}
	r := accessTestSession(t, s, p, token, "device", now)
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device"), "https://wrong.example", now); !errors.Is(err, ErrNotFound) {
		t.Fatal("origin crossed", err)
	}
	if _, err := s.RotateAccessToken(ctx, token.ID, accessTestVerifier("replacement"), token.Revision+1, now+1); !errors.Is(err, ErrConflict) {
		t.Fatal("rotation CAS", err)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device"), r.Origin, now+1); err != nil {
		t.Fatal("failed rotation mutated sessions", err)
	}
	rotated, err := s.RotateAccessToken(ctx, token.ID, accessTestVerifier("replacement"), token.Revision, now+1)
	if err != nil || rotated.Revision != token.Revision+1 {
		t.Fatal(rotated, err)
	}
	if _, _, err := s.ValidateAccessToken(ctx, accessTestVerifier("enrollment"), "enroll", now+1); !errors.Is(err, ErrNotFound) {
		t.Fatal("old verifier", err)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device"), r.Origin, now+1); !errors.Is(err, ErrNotFound) {
		t.Fatal("rotated session survived", err)
	}
	r = accessTestSession(t, s, p, rotated, "new-device", now+1)
	if err := s.RevokeAccessToken(ctx, token.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeAccessToken(ctx, token.ID); err != nil {
		t.Fatal("idempotent revoke", err)
	}
	if _, _, err := s.ValidateAccessToken(ctx, accessTestVerifier("replacement"), "enroll", now+1); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("new-device"), r.Origin, now+1); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	api := accessTestToken(t, s, p, "editor", "api", "api-token", now)
	if _, _, err := s.ValidateAccessToken(ctx, accessTestVerifier("api-token"), "api", now+remoteMaximumAge-1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ValidateAccessToken(ctx, accessTestVerifier("api-token"), "api", now+remoteMaximumAge); !errors.Is(err, ErrForbidden) {
		t.Fatal("token expiry boundary", err)
	}
	_, err = s.CreateRemoteSession(ctx, RemoteSession{PrincipalID: p.ID, PrincipalRevision: p.Revision, Role: "viewer", Origin: r.Origin, TokenID: api.ID, TokenRevision: api.Revision}, accessTestVerifier("api-device"), now)
	if !errors.Is(err, ErrForbidden) {
		t.Fatal("api token enrolled", err)
	}
}

func TestRemoteCredentialsPrincipalChangesAndAdminFences(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		t.Run(fmt.Sprint(disabled), func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			p := testPrincipal(t, s, "alice", "editor")
			token := accessTestToken(t, s, p, "viewer", "enroll", "token", 10000)
			r := accessTestSession(t, s, p, token, "device", 10000)
			a := WithAuthority(ctx, Authority{Principal: p, Capability: ReadLibrary})
			if _, err := s.AccessTokens(a); !errors.Is(err, ErrForbidden) {
				t.Fatal("reader listed tokens", err)
			}
			if _, err := s.RemoteSessions(a, 10000); !errors.Is(err, ErrForbidden) {
				t.Fatal("reader listed devices", err)
			}
			if _, err := s.SetRemotePolicy(a, 1, 3600, 10000); !errors.Is(err, ErrForbidden) {
				t.Fatal("read authority changed policy", err)
			}
			if err := s.RevokeAccessToken(a, token.ID); !errors.Is(err, ErrForbidden) {
				t.Fatal("read authority revoked", err)
			}
			if _, _, err := s.RemoteKeys(a); !errors.Is(err, ErrForbidden) {
				t.Fatal("reader obtained signing keys", err)
			}
			p.Role, p.Disabled = "viewer", disabled
			if _, err := s.SavePrincipal(ctx, p, p.Revision); err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.ValidateAccessToken(ctx, accessTestVerifier("token"), "enroll", 10001); !errors.Is(err, ErrForbidden) {
				t.Fatal("principal change left token valid", err)
			}
			if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device"), r.Origin, 10001); !errors.Is(err, ErrForbidden) {
				t.Fatal("principal change left session valid", err)
			}
		})
	}
}

func TestRemoteSessionTokenExpiryAndDurableLimits(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	p := testPrincipal(t, s, "alice", "editor")
	now := int64(10000)
	token, err := s.IssueAccessToken(ctx, p.ID, "viewer", "enroll", "short", accessTestVerifier("short"), now+60, now)
	if err != nil {
		t.Fatal(err)
	}
	r := accessTestSession(t, s, p, token, "short-device", now)
	if r.ExpiresAt != now+60 {
		t.Fatal(r)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("short-device"), r.Origin, now+60); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	for i := range 3 {
		accessTestSession(t, s, p, AccessToken{}, fmt.Sprint("device", i), now)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.CreateRemoteSession(ctx, RemoteSession{PrincipalID: p.ID, PrincipalRevision: p.Revision, Role: "viewer", Origin: r.Origin}, accessTestVerifier("overflow"), now); !errors.Is(err, ErrBusy) {
		t.Fatal("restart bypassed principal bound", err)
	}
	accessTestSession(t, s, p, AccessToken{}, "expired-slot-reused", now+60)
	for i := range 7 {
		user := testPrincipal(t, s, fmt.Sprintf("user%d", i), "viewer")
		for j := range 4 {
			accessTestSession(t, s, user, AccessToken{}, fmt.Sprintf("device-%d-%d", i, j), now+60)
		}
	}
	user := testPrincipal(t, s, "overflow", "viewer")
	if _, err := s.CreateRemoteSession(ctx, RemoteSession{PrincipalID: user.ID, PrincipalRevision: user.Revision, Role: "viewer", Origin: r.Origin}, accessTestVerifier("global-overflow"), now+60); !errors.Is(err, ErrBusy) {
		t.Fatal("global bound", err)
	}
	if err := s.RevokeRemoteSessions(ctx, "https://different.example"); err != nil {
		t.Fatal(err)
	}
	if list, err := s.RemoteSessions(ctx, now+60); err != nil || len(list) != 32 {
		t.Fatal(len(list), err)
	}
	if err := s.RevokeRemoteSessions(ctx, r.Origin); err != nil {
		t.Fatal(err)
	}
	if list, err := s.RemoteSessions(ctx, now+60); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

func TestAccessTokenRetentionBoundAndValidation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	p := testPrincipal(t, s, "alice", "viewer")
	var first AccessToken
	for i := range 256 {
		token := accessTestToken(t, s, p, "viewer", "api", fmt.Sprint("token", i), 10000)
		if i == 0 {
			first = token
		}
	}
	if _, err := s.IssueAccessToken(ctx, p.ID, "viewer", "api", "overflow", accessTestVerifier("overflow"), 20000, 10000); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if err := s.RevokeAccessToken(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	accessTestToken(t, s, p, "viewer", "api", "replacement", 10000)
	if tokens, err := s.AccessTokens(ctx); err != nil || len(tokens) != 256 {
		t.Fatal(len(tokens), err)
	}
	for _, v := range []string{"raw-token", "", string(bytes.Repeat([]byte("g"), 64))} {
		if _, err := s.IssueAccessToken(ctx, p.ID, "viewer", "api", "", v, 20000, 10000); !errors.Is(err, ErrInvariant) {
			t.Fatal("accepted non-verifier", err)
		}
	}
}

func TestRemoteKeysRestartAndSnapshotsExcludeCredentials(t *testing.T) {
	s, root := testStore(t)
	ctx := context.Background()
	p := testPrincipal(t, s, "alice", "editor")
	token := accessTestToken(t, s, p, "viewer", "enroll", "enrollment-secret", 10000)
	r := accessTestSession(t, s, p, token, "device-secret", 10000)
	auth, enc, err := s.RemoteKeys(ctx)
	if err != nil || len(auth) != 32 || len(enc) != 32 || bytes.Equal(auth, enc) {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	auth2, enc2, err := s.RemoteKeys(ctx)
	if err != nil || !bytes.Equal(auth, auth2) || !bytes.Equal(enc, enc2) {
		t.Fatal("keys changed on restart", err)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device-secret"), r.Origin, 10001); err != nil {
		t.Fatal("session lost on restart", err)
	}
	for _, mode := range []string{"backup", "snapshot", "prepared-snapshot"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "snapshot.sqlite")
			if mode == "backup" {
				err = s.Backup(ctx, path)
			} else {
				err = s.Snapshot(ctx, path, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "prepared-snapshot" {
				if err := PrepareSnapshotDatabase(ctx, path, true); err != nil {
					t.Fatal(err)
				}
			}
			db, err := storage.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"remote_keys", "remote_sessions", "access_tokens"} {
				var count int
				if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
					t.Fatal(table, count, err)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range [][]byte{auth, enc, []byte(accessTestVerifier("enrollment-secret")), []byte(accessTestVerifier("device-secret"))} {
				if bytes.Contains(data, secret) {
					t.Fatal("secret remains in copied database pages")
				}
			}
		})
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device-secret"), r.Origin, 10001); err != nil {
		t.Fatal("snapshot mutated live sessions", err)
	}
	encoded, _ := json.Marshal(token)
	if bytes.Contains(encoded, []byte(accessTestVerifier("enrollment-secret"))) {
		t.Fatal("safe token metadata leaked verifier")
	}
	if err := s.PrepareRestoredSnapshot(ctx, HighWater{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device-secret"), r.Origin, 10001); !errors.Is(err, ErrNotFound) {
		t.Fatal("restore revived session", err)
	}
	auth2, _, err = s.RemoteKeys(ctx)
	if err != nil || bytes.Equal(auth, auth2) {
		t.Fatal("restore revived signing keys", err)
	}
}

func TestRemotePortablePristinePolicy(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	check := func() error {
		return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error { return portableFresh(ctx, tx) })
	}
	if err := check(); err != nil {
		t.Fatal("default policy dirties fresh import target", err)
	}
	if _, err := s.SetRemotePolicy(ctx, 1, 3600, 10000); err != nil {
		t.Fatal(err)
	}
	if err := check(); err == nil {
		t.Fatal("custom policy accepted as pristine")
	}
}

func TestRemotePortableExportAndImportExcludeCredentials(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	photo, _, _, _, _ := testGraph(t, s)
	p := testPrincipal(t, s, "alice", "editor")
	token := accessTestToken(t, s, p, "viewer", "enroll", "private-token-label", 10000)
	session := accessTestSession(t, s, p, token, "private-device-label", 10000)
	auth, encryption, err := s.RemoteKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := s.ExportPortable(ctx, portableOptions(photo.ID))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{
		token.ID, session.ID, "private-token-label", "private-device-label",
		accessTestVerifier("private-token-label"), accessTestVerifier("private-device-label"),
		fmt.Sprintf("%x", auth), fmt.Sprintf("%x", encryption),
	} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("credential state escaped portable export")
		}
	}
	dst, _ := testStore(t)
	if err := dst.ImportPortable(ctx, graph, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"remote_keys", "remote_sessions", "access_tokens"} {
		var count int
		if err := dst.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatal("import revived credential state", table, count, err)
		}
	}
}

func TestAccessRotationConflictRollsBackSessionInvalidation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	p := testPrincipal(t, s, "alice", "editor")
	token := accessTestToken(t, s, p, "viewer", "enroll", "first-token", 10000)
	accessTestToken(t, s, p, "viewer", "enroll", "other-token", 10000)
	session := accessTestSession(t, s, p, token, "device", 10000)
	if _, err := s.RotateAccessToken(ctx, token.ID, accessTestVerifier("other-token"), token.Revision, 10001); !errors.Is(err, ErrInvariant) {
		t.Fatal("duplicate verifier accepted", err)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("device"), session.Origin, 10001); err != nil {
		t.Fatal("failed rotation invalidated device", err)
	}
	if _, _, err := s.ValidateAccessToken(ctx, accessTestVerifier("first-token"), "enroll", 10001); err != nil {
		t.Fatal("failed rotation invalidated verifier", err)
	}
}

func TestRemoteSessionPrincipalRevisionChangesReleaseDeviceQuota(t *testing.T) {
	for _, change := range []string{"password", "role", "disable-reenable"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			p := testPrincipal(t, s, "alice", "editor")
			const now int64 = 10000
			for i := range 4 {
				accessTestSession(t, s, p, AccessToken{}, fmt.Sprintf("old-device-%d", i), now)
			}
			if _, err := s.CreateRemoteSession(ctx, RemoteSession{
				PrincipalID: p.ID, PrincipalRevision: p.Revision, Role: "viewer", Origin: "https://photos.example",
			}, accessTestVerifier("overflow"), now); !errors.Is(err, ErrBusy) {
				t.Fatal("fixture did not exhaust durable device quota", err)
			}
			switch change {
			case "password":
				p.Hash = accessTestVerifier("replacement-password")
			case "role":
				p.Role = "viewer"
			case "disable-reenable":
				p.Disabled = true
			}
			updated, err := s.SavePrincipal(ctx, p, p.Revision)
			if err != nil {
				t.Fatal(err)
			}
			if change == "disable-reenable" {
				updated.Disabled = false
				updated, err = s.SavePrincipal(ctx, updated, updated.Revision)
				if err != nil {
					t.Fatal(err)
				}
			}
			accessTestSession(t, s, updated, AccessToken{}, "fresh-device", now+1)
			var count int
			if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM remote_sessions WHERE principal_id=?", p.ID).Scan(&count); err != nil || count != 1 {
				t.Fatal("invalid principal sessions still consume durable quota", count, err)
			}
			if _, _, err := s.RemoteSession(ctx, accessTestVerifier("old-device-0"), "https://photos.example", now+1); !errors.Is(err, ErrNotFound) {
				t.Fatal("old session survived quota cleanup", err)
			}
		})
	}
}

func TestRemoteSessionInvalidRecordsReleaseGlobalQuota(t *testing.T) {
	for _, change := range []string{"principal-revision", "token-rotation", "token-revocation", "token-expiry"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			ctx := context.Background()
			const now int64 = 10000
			var first Principal
			var token AccessToken
			for i := range 8 {
				p := testPrincipal(t, s, fmt.Sprintf("user%d", i), "editor")
				var deviceToken AccessToken
				if i == 0 {
					first = p
					if change != "principal-revision" {
						var err error
						token, err = s.IssueAccessToken(ctx, p.ID, "viewer", "enroll", "short-token", accessTestVerifier("short-token"), now+60, now)
						if err != nil {
							t.Fatal(err)
						}
						deviceToken = token
					}
				}
				for j := range 4 {
					accessTestSession(t, s, p, deviceToken, fmt.Sprintf("device-%d-%d", i, j), now)
				}
			}
			newUser := testPrincipal(t, s, "new-user", "viewer")
			if _, err := s.CreateRemoteSession(ctx, RemoteSession{
				PrincipalID: newUser.ID, PrincipalRevision: newUser.Revision, Role: "viewer", Origin: "https://photos.example",
			}, accessTestVerifier("overflow"), now); !errors.Is(err, ErrBusy) {
				t.Fatal("fixture did not exhaust global quota", err)
			}
			switch change {
			case "principal-revision":
				first.Hash = accessTestVerifier("replacement-password")
				if _, err := s.SavePrincipal(ctx, first, first.Revision); err != nil {
					t.Fatal(err)
				}
			case "token-rotation":
				if _, err := s.RotateAccessToken(ctx, token.ID, accessTestVerifier("rotated-token"), token.Revision, now+1); err != nil {
					t.Fatal(err)
				}
			case "token-revocation":
				if err := s.RevokeAccessToken(ctx, token.ID); err != nil {
					t.Fatal(err)
				}
			}
			accessTestSession(t, s, newUser, AccessToken{}, "fresh-device", now+60)
			var count int
			if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM remote_sessions").Scan(&count); err != nil || count != 29 {
				t.Fatal("invalid sessions still consume global quota", count, err)
			}
		})
	}
}

func TestRemoteSessionTrustedContextCannotElevatePrincipalRole(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	for _, principalRole := range []string{"viewer", "editor"} {
		p := testPrincipal(t, s, "user-"+principalRole, principalRole)
		for _, sessionRole := range []string{"editor", "owner"} {
			if accessRoleRank(sessionRole) <= accessRoleRank(principalRole) {
				continue
			}
			if _, err := s.CreateRemoteSession(ctx, RemoteSession{
				PrincipalID: p.ID, PrincipalRevision: p.Revision, Role: sessionRole, Origin: "https://photos.example",
			}, accessTestVerifier(principalRole+"-"+sessionRole), 10000); !errors.Is(err, ErrForbidden) {
				t.Fatal("trusted context elevated principal role", principalRole, sessionRole, err)
			}
		}
	}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM remote_sessions").Scan(&count); err != nil || count != 0 {
		t.Fatal("rejected elevation persisted a session", count, err)
	}
}

func TestRemoteSessionViewerLogoutOnlyRevokesOwnSession(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	alice := testPrincipal(t, s, "alice", "viewer")
	bobby := testPrincipal(t, s, "bobby", "viewer")
	own := accessTestSession(t, s, alice, AccessToken{}, "alice-device", 10000)
	other := accessTestSession(t, s, bobby, AccessToken{}, "bobby-device", 10000)
	viewer := WithAuthority(ctx, Authority{Principal: alice, Capability: ReadLibrary, Action: "POST session/logout"})
	if err := s.RevokeRemoteSession(viewer, other.ID); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer revoked another principal's session", err)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("bobby-device"), other.Origin, 10001); err != nil {
		t.Fatal("denied revoke changed other session", err)
	}
	if _, err := s.RemoteSessions(viewer, 10001); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer listed sessions", err)
	}
	if err := s.RevokeRemoteSessions(viewer, ""); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer bulk-revoked sessions", err)
	}
	if _, err := s.AccessTokens(viewer); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer listed tokens", err)
	}
	if err := s.RevokeAccessToken(viewer, "unrelated-token"); !errors.Is(err, ErrForbidden) {
		t.Fatal("viewer revoked tokens", err)
	}
	if err := s.RevokeRemoteSession(viewer, own.ID); err != nil {
		t.Fatal("viewer could not log out own session", err)
	}
	if _, _, err := s.RemoteSession(ctx, accessTestVerifier("alice-device"), own.Origin, 10001); !errors.Is(err, ErrNotFound) {
		t.Fatal("logout left own session valid", err)
	}
	owner, err := s.PrincipalByName(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	ownerRead := WithAuthority(ctx, Authority{Principal: owner, Capability: ReadLibrary, Action: "POST sessions/revoke"})
	if err := s.RevokeRemoteSession(ownerRead, other.ID); err != nil {
		t.Fatal("owner could not revoke another principal's session", err)
	}
}

func TestRemoteSessionLogoutRejectsStaleAuthority(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	p := testPrincipal(t, s, "alice", "viewer")
	own := accessTestSession(t, s, p, AccessToken{}, "device", 10000)
	stale := WithAuthority(ctx, Authority{Principal: p, Capability: ReadLibrary, Action: "POST session/logout"})
	p.Hash = accessTestVerifier("replacement-password")
	if _, err := s.SavePrincipal(ctx, p, p.Revision); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeRemoteSession(stale, own.ID); !errors.Is(err, ErrForbidden) {
		t.Fatal("stale principal authority revoked session", err)
	}
	if err := s.RevokeRemoteSession(ctx, own.ID); err != nil {
		t.Fatal("trusted replacement could not revoke session", err)
	}
}
