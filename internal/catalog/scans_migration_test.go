package catalog

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestPhase07MigrationRetainsPendingJobsAndOwner(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "catalog.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, migrationNames[:4]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO photos(id,description) VALUES(37,'retained phase07 photo');
UPDATE owner_credentials SET password_hash='retained owner',revision=9;
INSERT INTO roots(id,path,kind,case_sensitive,normalization) VALUES(1,'/synthetic-reference','reference',1,'NFC');
INSERT INTO authorized_roots(root_id,device,inode) VALUES(1,'1','2');
INSERT INTO jobs(id,request_key,intent,kind,pool,root_id,root_revision,state,created_ns,updated_ns) VALUES(1,'retained-request','retained-intent','verify-sha256-v1','io',1,1,'queued',1,1);
INSERT INTO job_items(job_id,ordinal,relative_path,signature,state) VALUES(1,1,'retained.jpg','{}','pending');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	job, err := store.Job(ctx, "1")
	if err != nil || job.State != "queued" || job.Key != "retained-request" {
		t.Fatalf("job lost: %+v %v", job, err)
	}
	owner, err := store.Owner(ctx)
	if err != nil || owner.Revision != 9 || owner.Hash != "retained owner" {
		t.Fatalf("owner lost: %+v %v", owner, err)
	}
	principal, err := store.PrincipalByName(ctx, "owner")
	if err != nil || principal.ID != "1" || principal.Role != "owner" || principal.Disabled || principal.Hash != owner.Hash {
		t.Fatal("owner principal migration failed", principal.ID, principal.Role, err)
	}
	if job.ActorID != "" || job.ActorName != "" {
		t.Fatal("migration invented an author for historical work")
	}
	id, err := EncodeID(37)
	if err != nil {
		t.Fatal(err)
	}
	photo, err := store.Photo(ctx, id)
	if err != nil || photo.Description != "retained phase07 photo" {
		t.Fatalf("photo lost: %+v %v", photo, err)
	}
	info, err := store.Info(ctx)
	if err != nil || info.SchemaVersion != len(migrationNames) {
		t.Fatalf("migration not applied: %+v %v", info, err)
	}
}
