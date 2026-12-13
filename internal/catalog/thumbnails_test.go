package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
)

func TestThumbnailCacheParallelWritesAndHitsRespectCatalogBackpressure(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	var work sync.WaitGroup
	for index := range 128 {
		work.Go(func() {
			if err := s.CacheThumbnail(ctx, fmt.Sprintf("%064x", index+1), []byte("controlled JPEG"), `{}`); err != nil {
				t.Errorf("parallel publication failed: %v", err)
			}
		})
	}
	work.Wait()
	key := fmt.Sprintf("%064x", 129)
	if err := s.CacheThumbnail(ctx, key, []byte("cached JPEG"), `{}`); err != nil {
		t.Fatal(err)
	}
	for range 128 {
		work.Go(func() {
			data, _, err := s.CachedThumbnail(ctx, key)
			if err != nil || string(data) != "cached JPEG" {
				t.Errorf("parallel cache hit failed: %q %v", data, err)
			}
		})
	}
	work.Wait()
	var retained int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM thumbnail_cache").Scan(&retained); err != nil || retained != 64 {
		t.Fatal("parallel rendering changed cache byte/count bounds", retained, err)
	}
	for range cap(s.thumbnailWrites) {
		s.thumbnailWrites <- struct{}{}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err := s.CacheThumbnail(canceled, key, []byte("canceled JPEG"), `{}`)
	for range cap(s.thumbnailWrites) {
		<-s.thumbnailWrites
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal("cache backpressure ignored cancellation", err)
	}
	if err := s.CacheThumbnail(ctx, key, []byte("recovered JPEG"), `{}`); err != nil {
		t.Fatal("cancellation leaked cache admission", err)
	}
}

func thumbnailObservation(t *testing.T, s *Store, file FileInstance) ObservedFile {
	t.Helper()
	signature, err := json.Marshal(source.Signature{Identity: source.Identity{Device: 1, Inode: 2}, Size: file.SizeBytes, Mode: 0100600})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.write(t.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction)
						VALUES(?,'1','2','0',?,?,?,'{}')`, file.ID, string(signature), fmt.Sprintf("%064x", 1), ScanPipeline)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	observed, err := s.ObservedFile(t.Context(), file.ID)
	if err != nil {
		t.Fatal(err)
	}
	return observed
}

func TestThumbnailCandidatesAdvanceCachedPagesAndFindOldRecipes(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	_, _, representation, root, first := testGraph(t, s)
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO authorized_roots(root_id,device,inode) VALUES(?,'1','2')", root.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var tail ObservedFile
	for i := range 258 {
		file := first
		if i != 0 {
			rep, err := s.Representation(ctx, representation.ID)
			if err != nil {
				t.Fatal(err)
			}
			file, err = s.AddFile(ctx, rep.ID, rep.Revision, FileInstance{
				RootID: root.ID, RelativePath: fmt.Sprintf("candidate-%03d.jpg", i), Status: "present", SizeBytes: 1234,
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		observed := thumbnailObservation(t, s, file)
		revision := ThumbnailSourceRevision(observed)
		if i == 257 {
			tail = observed
			continue
		}
		key := ThumbnailCacheKey(file.ID, revision, ThumbnailDerivative)
		if err := s.CacheFileThumbnail(ctx, observed, revision, ThumbnailDerivative, key, []byte("cached JPEG"), `{}`); err != nil {
			t.Fatal(err)
		}
		if i == 256 {
			if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, "UPDATE thumbnail_cache_files SET source_revision=? WHERE file_id=?", fmt.Sprintf("%064x", 123), file.ID)
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	files, next, err := s.ThumbnailCandidates(ctx, "")
	if err != nil || len(files) != 0 || next == "" {
		t.Fatal("fully cached page lost its continuation", len(files), next, err)
	}
	files, next, err = s.ThumbnailCandidates(ctx, next)
	if err != nil || len(files) != 2 || next != tail.ID || files[1].Revision != ThumbnailSourceRevision(tail) {
		t.Fatal("old recipe or uncached tail was skipped", files, next, err)
	}
	files, next, err = s.ThumbnailCandidates(ctx, next)
	if err != nil || len(files) != 0 || next != "" {
		t.Fatal("pagination did not terminate", files, next, err)
	}
	if err := s.RevokeRoot(ctx, root.ID, 1); err != nil {
		t.Fatal(err)
	}
	files, next, err = s.ThumbnailCandidates(ctx, "")
	if err != nil || len(files) != 0 || next != "" {
		t.Fatal("revoked source was offered for background reading", files, next, err)
	}
}

func TestThumbnailBackgroundBusy(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	_, _, _, root, _ := testGraph(t, s)
	if busy, err := s.ThumbnailBackgroundBusy(ctx); err != nil || busy {
		t.Fatal("empty catalog was busy", busy, err)
	}
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO authorized_roots(root_id,device,inode) VALUES(?,'1','2')", root.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO jobs(request_key,intent,kind,pool,root_id,root_revision,state,created_ns,updated_ns)
			VALUES('warming-busy','fixture','fixture','metadata',?,1,'queued',1,1)`, root.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		state string
		busy  bool
	}{{"queued", false}, {"running", true}, {"cancel_requested", true}, {"completed", false}} {
		t.Run(tc.state, func(t *testing.T) {
			if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, "UPDATE jobs SET state=? WHERE request_key='warming-busy'", tc.state)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if busy, err := s.ThumbnailBackgroundBusy(ctx); err != nil || busy != tc.busy {
				t.Fatal("incorrect job pressure", busy, err)
			}
		})
	}
}

func TestFileThumbnailsPersistBeyondPreviewLimitAndReopen(t *testing.T) {
	s, library := testStore(t)
	ctx := t.Context()
	_, _, r, root, first := testGraph(t, s)
	files := []ObservedFile{thumbnailObservation(t, s, first)}
	for i := 1; i < 70; i++ {
		rep, err := s.Representation(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		file, err := s.AddFile(ctx, r.ID, rep.Revision, FileInstance{RootID: root.ID, RelativePath: fmt.Sprintf("%03d.jpg", i), Status: "present", SizeBytes: 1234})
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, thumbnailObservation(t, s, file))
	}
	for _, file := range files {
		revision := ThumbnailSourceRevision(file)
		for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
			if err := s.CacheFileThumbnail(ctx, file, revision, kind, ThumbnailCacheKey(file.ID, revision, kind), []byte("durable JPEG"), `{}`); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name string
		want int
	}{{ThumbnailDerivative, 70}, {PreviewDerivative, 64}} {
		t.Run(tc.name, func(t *testing.T) {
			var count int
			if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM thumbnail_cache_files WHERE kind=?", tc.name).Scan(&count); err != nil || count != tc.want {
				t.Fatal("wrong derivative retention", count, err)
			}
			dir := "thumbnails"
			if tc.name == PreviewDerivative {
				dir = "previews"
			}
			payloads, err := filepath.Glob(filepath.Join(library, "cache", dir, "*", "*.jpg"))
			if err != nil || len(payloads) != tc.want {
				t.Fatal("disk payload retention differs from catalog index", len(payloads), err)
			}
		})
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, library)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, file := range files {
		revision := ThumbnailSourceRevision(file)
		data, _, err := reopened.CachedFileThumbnail(ctx, file, revision, ThumbnailDerivative, ThumbnailCacheKey(file.ID, revision, ThumbnailDerivative))
		if err != nil || string(data) != "durable JPEG" {
			t.Fatal("thumbnail evicted or lost across restart", file.ID, err)
		}
	}
}

func TestFileThumbnailCleanupAndPublicationFences(t *testing.T) {
	for _, tc := range []struct{ name, mutation string }{
		{"missing", "UPDATE file_instances SET status='missing',revision=revision+1 WHERE id=?"},
		{"retired", "UPDATE file_instances SET status='retired',revision=revision+1 WHERE id=?"},
		{"source changed", "UPDATE file_observations SET sha256=printf('%064x',2) WHERE file_id=?"},
		{"observation removed", "DELETE FROM file_observations WHERE file_id=?"},
		{"photo deleted", "UPDATE photos SET deleted=1 WHERE id=?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, library := testStore(t)
			ctx := t.Context()
			p, _, _, _, file := testGraph(t, s)
			observed := thumbnailObservation(t, s, file)
			revision := ThumbnailSourceRevision(observed)
			for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
				if err := s.CacheFileThumbnail(ctx, observed, revision, kind, ThumbnailCacheKey(file.ID, revision, kind), []byte("cached JPEG"), `{}`); err != nil {
					t.Fatal(err)
				}
			}
			id := file.ID
			if tc.name == "photo deleted" {
				id = p.ID
			}
			if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, tc.mutation, id)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"thumbnail_cache", "thumbnail_cache_files"} {
				var count int
				if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
					t.Fatal("orphaned derivative retained", table, count, err)
				}
			}
			for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
				key := ThumbnailCacheKey(file.ID, revision, kind)
				if _, err := os.Lstat(thumbnailFilename(t, library, key, kind)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("invalidated payload still exists on disk", kind, err)
				}
			}
			if err := s.CacheFileThumbnail(ctx, observed, revision, ThumbnailDerivative, ThumbnailCacheKey(file.ID, revision, ThumbnailDerivative), []byte("late render"), `{}`); err == nil {
				t.Fatal("in-flight render resurrected removed derivative")
			}
		})
	}
}

func TestLegacyThumbnailOwnershipRetainsOfflineSourcesAndPurgesOrphans(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	_, _, _, _, file := testGraph(t, s)
	observed := thumbnailObservation(t, s, file)
	revision := ThumbnailSourceRevision(observed)
	key := ThumbnailCacheKey(file.ID, revision, ThumbnailDerivative)
	if err := s.CacheThumbnail(ctx, key, []byte("legacy JPEG"), `{}`); err != nil {
		t.Fatal(err)
	}
	if err := s.CacheThumbnail(ctx, fmt.Sprintf("%064x", 999), []byte("orphan JPEG"), `{}`); err != nil {
		t.Fatal(err)
	}
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE file_instances SET status='offline' WHERE id=?", file.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.migrateThumbnailCache(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.migrateThumbnailCache(ctx); err != nil {
		t.Fatal("ownership upgrade not idempotent", err)
	}
	data, _, err := s.CachedThumbnail(ctx, key)
	if err != nil || string(data) != "legacy JPEG" {
		t.Fatal("offline legacy thumbnail discarded", err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM thumbnail_cache_files WHERE file_id=?", file.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("legacy thumbnail not associated", count, err)
	}
	if _, _, err := s.CachedThumbnail(ctx, fmt.Sprintf("%064x", 999)); !errors.Is(err, ErrNotFound) {
		t.Fatal("unowned legacy thumbnail retained", err)
	}
}

func TestThumbnailCleanupForOldRevisionPreservesNewDerivative(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	_, _, _, _, file := testGraph(t, s)
	observed := thumbnailObservation(t, s, file)
	oldRevision := ThumbnailSourceRevision(observed)
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE file_observations SET sha256=printf('%064x',2) WHERE file_id=?", file.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	current, err := s.ObservedFile(ctx, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	revision := ThumbnailSourceRevision(current)
	key := ThumbnailCacheKey(file.ID, revision, ThumbnailDerivative)
	if err := s.CacheFileThumbnail(ctx, current, revision, ThumbnailDerivative, key, []byte("new JPEG"), `{}`); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFileThumbnails(ctx, file.ID, oldRevision); err != nil {
		t.Fatal(err)
	}
	if data, _, err := s.CachedThumbnail(ctx, key); err != nil || string(data) != "new JPEG" {
		t.Fatal("stale request deleted a newer thumbnail", err)
	}
}

func TestLegacyThumbnailOwnershipPreservesEncodedFileIDsAcrossReopen(t *testing.T) {
	for _, tc := range []struct {
		name   string
		number int64
	}{
		{"single digit", 1},
		{"alphabetic token", 10},
		{"numeric-looking base32 token", 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, library := testStore(t)
			ctx := t.Context()
			_, _, representation, root, first := testGraph(t, s)
			id := first.ID
			if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
				for number := int64(2); number <= tc.number; number++ {
					var err error
					name := fmt.Sprintf("legacy-%d.jpg", number)
					id, err = allocate(ctx, tx, "file_instances", `INSERT INTO file_instances(
						representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns)
						VALUES(?,?,?,?,'offline',1234,0)`, representation.ID, root.ID, name, name)
					if err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			file, err := s.File(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			observed := thumbnailObservation(t, s, file)
			revision := ThumbnailSourceRevision(observed)
			for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
				key := ThumbnailCacheKey(id, revision, kind)
				if err := s.CacheThumbnail(ctx, key, []byte("legacy JPEG"), `{}`); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				reopened, err := Open(ctx, library)
				if err != nil {
					t.Fatal("legacy thumbnail ownership blocked startup", err)
				}
				t.Cleanup(func() {
					if err := reopened.Close(); err != nil {
						t.Error(err)
					}
				})
				for _, kind := range []string{ThumbnailDerivative, PreviewDerivative} {
					key := ThumbnailCacheKey(id, revision, kind)
					var owner ID
					if err := reopened.db.QueryRowContext(ctx, "SELECT file_id FROM thumbnail_cache_files WHERE cache_key=?", key).Scan(&owner); err != nil || owner != id {
						t.Fatalf("cache linked to wrong file: got %q, want %q: %v", owner, id, err)
					}
					data, _, err := reopened.CachedFileThumbnail(ctx, observed, revision, kind, key)
					if err != nil || string(data) != "legacy JPEG" {
						t.Fatal("legacy derivative lost on startup", kind, err)
					}
				}
				if err := reopened.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
