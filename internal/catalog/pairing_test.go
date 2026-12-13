package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/otuschhoff/piclib/internal/source"
)

type pairingFixture struct {
	store *Store
	root  AuthorizedRoot
	run   Scan
}

func newPairingFixture(t *testing.T, store *Store, name string) pairingFixture {
	t.Helper()
	ctx := context.Background()
	root, err := store.AuthorizeRoot(ctx, source.Root{Path: "/synthetic-pairing-" + name, CaseSensitive: true, Identity: source.Identity{Device: 1, Inode: 2}})
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.CreateScan(ctx, root, "pairing-scan-"+name, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BeginInventory(ctx, id); err != nil {
		t.Fatal(err)
	}
	run, err := store.Scan(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return pairingFixture{store, root, run}
}

func pairingExtraction(format string) Extraction {
	return Extraction{Format: format, Width: 4000, Height: 3000, Metadata: json.RawMessage(`{"tags":{
"IFD0:Make":"OLYMPUS","IFD0:Model":"E-M1",
"IFD0/Exif:DateTimeOriginal":"2020:01:02 03:04:05",
"IFD0/Exif:SubSecTimeOriginal":"123","IFD0/Exif:OffsetTimeOriginal":"+01:00"}}`)}
}

func (f pairingFixture) observe(t *testing.T, path string, x Extraction, target *ObservedFile) ObservedFile {
	t.Helper()
	ctx := context.Background()
	if _, err := f.store.Discover(ctx, f.run, source.Entry{Path: path, Kind: "image", Signature: source.Signature{Size: 123, Modified: 456, Birth: 789}}); err != nil {
		t.Fatal(err)
	}
	e, err := scanDiscovery(f.store.db.QueryRowContext(ctx,
		"SELECT "+discoveryColumns+" FROM scan_entries WHERE job_id=? AND relative_path=?", f.run.JobID, path))
	if err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", path, x.Metadata, e.Revision))))
	if err := f.store.ProcessDiscovery(ctx, e, hash, x, ""); err != nil {
		t.Fatal(err)
	}
	e, err = f.store.Discovery(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	action := "new"
	if target != nil {
		action = "refresh"
	}
	id, err := f.store.CommitDiscovery(ctx, e, target, action)
	if err != nil {
		t.Fatal(err)
	}
	file, err := f.store.ObservedFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestPairingManualCASPreservesGraphsAndAnnotations(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	a, b := newPairingFixture(t, store, "manual-a"), newPairingFixture(t, store, "manual-b")
	raw := a.observe(t, "raw.ORF", pairingExtraction("orf"), nil)
	jpeg := b.observe(t, "different.JPG", Extraction{Format: "jpeg", Width: 100, Height: 50}, nil)
	if pairs, err := store.AutoPair(ctx, a.root.ID); err != nil || len(pairs) != 0 {
		t.Fatalf("cross-root auto pairing: %+v %v", pairs, err)
	}
	if err := store.UpdatePhoto(ctx, raw.PhotoID, 1, "raw annotation"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutMetadata(ctx, 1, Metadata{Subject: Subject{Photo: jpeg.PhotoID}, Field: "rating", Value: json.RawMessage(`5`), SourceKind: "user", SourceRef: "owner", SourceRevision: "1", Accepted: true}); err != nil {
		t.Fatal(err)
	}
	rawPhoto, _ := store.Photo(ctx, raw.PhotoID)
	jpegPhoto, _ := store.Photo(ctx, jpeg.PhotoID)
	for _, args := range []struct {
		raw, jpeg ID
		r, j      int64
	}{{raw.ID, jpeg.ID, raw.Revision + 1, jpeg.Revision}, {jpeg.ID, raw.ID, jpeg.Revision, raw.Revision}, {raw.ID, raw.ID, raw.Revision, raw.Revision}} {
		if _, err := store.Pair(ctx, args.raw, args.jpeg, args.r, args.j); !errors.Is(err, ErrConflict) {
			t.Fatalf("invalid pair accepted: %v", err)
		}
	}
	pair, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision)
	if err != nil || pair.Source != "manual" || pair.Raw.PhotoID != raw.PhotoID || pair.JPEG.PhotoID != jpeg.PhotoID {
		t.Fatalf("manual pair: %+v %v", pair, err)
	}
	if _, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate pair: %v", err)
	}
	for _, photo := range []Photo{rawPhoto, jpegPhoto} {
		actual, _ := store.Photo(ctx, photo.ID)
		if actual.Revision != photo.Revision || actual.Description != photo.Description || *actual.PreferredVersion != *photo.PreferredVersion {
			t.Fatalf("graph changed: before %+v after %+v", photo, actual)
		}
		pairs, err := store.PairsByPhoto(ctx, photo.ID)
		if err != nil || len(pairs) != 1 || pairs[0].ID != pair.ID {
			t.Fatalf("photo pair lookup: %+v %v", pairs, err)
		}
	}
	selected, err := store.EffectiveMetadata(ctx, Subject{Photo: jpeg.PhotoID}, "rating")
	if err != nil || string(selected.Value.Value) != "5" {
		t.Fatalf("annotation changed: %+v %v", selected, err)
	}
	if err := store.Unpair(ctx, pair.ID, pair.Revision+1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale unpair: %v", err)
	}
	if err := store.Unpair(ctx, pair.ID, pair.Revision); err != nil {
		t.Fatal(err)
	}
	if err := store.Unpair(ctx, pair.ID, pair.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("repeated unpair: %v", err)
	}
	pairs, err := store.PairsByFile(ctx, raw.ID)
	if err != nil || len(pairs) != 0 {
		t.Fatalf("ended pair visible: %+v %v", pairs, err)
	}
	if _, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision); err != nil {
		t.Fatalf("explicit repair disallowed: %v", err)
	}
}

func TestPairingAutomaticStrictEvidenceAndAmbiguity(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		edit func(*Extraction)
		path string
		dup  bool
		want int
	}{
		{name: "strong", want: 1},
		{name: "no-camera", edit: func(x *Extraction) { x.Metadata = json.RawMessage(`{"tags":{}}`) }},
		{name: "name-and-date-only", edit: func(x *Extraction) {
			x.Metadata = json.RawMessage(`{"tags":{"IFD0:Make":"OLYMPUS","IFD0:Model":"E-M1","IFD0/Exif:DateTimeOriginal":"2020:01:02 03:04:05"}}`)
		}},
		{name: "other-model", edit: func(x *Extraction) {
			x.Metadata = json.RawMessage(`{"tags":{"IFD0:Make":"OLYMPUS","IFD0:Model":"E-M5","IFD0/Exif:DateTimeOriginal":"2020:01:02 03:04:05","IFD0/Exif:SubSecTimeOriginal":"123","IFD0/Exif:OffsetTimeOriginal":"+01:00"}}`)
		}},
		{name: "aspect-crop", edit: func(x *Extraction) { x.Height = 2250 }},
		{name: "upsized", edit: func(x *Extraction) { x.Width, x.Height = 8000, 6000 }},
		{name: "scaled", edit: func(x *Extraction) { x.Width, x.Height = 2000, 1500 }, want: 1},
		{name: "rotated", edit: func(x *Extraction) { x.Width, x.Height = 3000, 4000 }, want: 1},
		{name: "other-parent", path: "other/camera.JPG"},
		{name: "other-case-stem", path: "folder/Camera.JPG"},
		{name: "ambiguous-jpeg", dup: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, _ := testStore(t)
			f := newPairingFixture(t, store, tc.name)
			raw := f.observe(t, "folder/camera.ORF", pairingExtraction("orf"), nil)
			x := pairingExtraction("jpeg")
			if tc.edit != nil {
				tc.edit(&x)
			}
			name := tc.path
			if name == "" {
				name = "folder/camera.JPG"
			}
			f.observe(t, name, x, nil)
			if tc.dup {
				f.observe(t, "folder/camera.jpeg", x, nil)
			}
			pairs, err := store.AutoPair(ctx, f.root.ID)
			if err != nil || len(pairs) != tc.want {
				t.Fatalf("automatic pairs: %+v %v, want %d", pairs, err, tc.want)
			}
			if tc.want == 1 {
				if pairs[0].Source != "automatic" {
					t.Fatal("automatic provenance lost")
				}
				if next, err := store.AutoPair(ctx, f.root.ID); err != nil || len(next) != 0 {
					t.Fatalf("non-idempotent auto pairing: %+v %v", next, err)
				}
				if err := store.Unpair(ctx, pairs[0].ID, pairs[0].Revision); err != nil {
					t.Fatal(err)
				}
				if next, err := store.AutoPair(ctx, f.root.ID); err != nil || len(next) != 0 {
					t.Fatalf("manual unpair ignored: %+v %v", next, err)
				}
				found, _ := store.PairsByFile(ctx, raw.ID)
				if len(found) != 0 {
					t.Fatal("unpaired file still associated")
				}
			}
		})
	}
}

func TestPairingInvalidationAndReplacement(t *testing.T) {
	ctx := context.Background()
	for _, action := range []string{"deleted", "retired", "revoked", "replaced", "content", "unsupported"} {
		t.Run(action, func(t *testing.T) {
			store, _ := testStore(t)
			f := newPairingFixture(t, store, action)
			raw := f.observe(t, "camera.ORF", pairingExtraction("orf"), nil)
			jpeg := f.observe(t, "camera.JPG", pairingExtraction("jpeg"), nil)
			p, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "deleted":
				err = store.DeletePhoto(ctx, raw.PhotoID, 1)
			case "retired":
				err = store.RetireFile(ctx, raw.ID, raw.Revision)
			case "revoked":
				err = store.RevokeRoot(ctx, f.root.ID, f.root.Revision)
			case "replaced":
				f.observe(t, "camera.ORF", pairingExtraction("orf"), nil)
			case "content":
				f.observe(t, "camera.ORF", pairingExtraction("orf"), &raw)
			case "unsupported":
				x := pairingExtraction("png")
				f.observe(t, "camera.ORF", x, &raw)
			}
			if err != nil {
				t.Fatal(err)
			}
			found, err := store.PairsByFile(ctx, jpeg.ID)
			if err != nil || len(found) != 0 {
				t.Fatalf("invalid pair visible: %+v %v", found, err)
			}
			if err := store.Unpair(ctx, p.ID, p.Revision); !errors.Is(err, ErrConflict) {
				t.Fatalf("invalidation did not advance CAS: %v", err)
			}
			if _, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision); !errors.Is(err, ErrConflict) {
				t.Fatalf("invalid or stale members accepted: %v", err)
			}
		})
	}
}

func TestPairingConcurrentUniquenessAndAtomicCAS(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	f := newPairingFixture(t, store, "concurrent")
	raw := f.observe(t, "camera.ORF", pairingExtraction("orf"), nil)
	a := f.observe(t, "a.JPG", pairingExtraction("jpeg"), nil)
	b := f.observe(t, "b.JPG", pairingExtraction("jpeg"), nil)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, jpeg := range []ObservedFile{a, b} {
		wg.Add(1)
		go func(jpeg ObservedFile) {
			defer wg.Done()
			_, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision)
			errs <- err
		}(jpeg)
	}
	wg.Wait()
	close(errs)
	success, conflict := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrConflict):
			conflict++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("uniqueness: successes=%d conflicts=%d", success, conflict)
	}
	var count int
	if err := store.db.QueryRow("SELECT count(*) FROM raw_jpeg_pairs").Scan(&count); err != nil || count != 1 {
		t.Fatalf("failed transaction left history: %d %v", count, err)
	}
}

func TestPairingEvidenceRequiresPreciseEmbeddedMetadata(t *testing.T) {
	tests := []struct {
		name string
		tags map[string]any
		want bool
	}{
		{name: "both-without-precision", tags: map[string]any{}},
		{name: "subsecond-only", tags: map[string]any{"SubSecTimeOriginal": "123"}, want: true},
		{name: "offset-only", tags: map[string]any{"OffsetTimeOriginal": "+01:00"}, want: true},
		{name: "malformed-offset", tags: map[string]any{"SubSecTimeOriginal": "123", "OffsetTimeOriginal": "+99:00"}},
		{name: "malformed-fraction", tags: map[string]any{"SubSecTimeOriginal": "12x", "OffsetTimeOriginal": "+01:00"}},
		{name: "nonstring-fraction", tags: map[string]any{"SubSecTimeOriginal": 123, "OffsetTimeOriginal": "+01:00"}},
		{name: "null-fraction", tags: map[string]any{"SubSecTimeOriginal": nil, "OffsetTimeOriginal": "+01:00"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tags := map[string]any{
				"IFD0:Make": "OLYMPUS", "IFD0:Model": "E-M1",
				"IFD0/Exif:DateTimeOriginal": "2020:01:02 03:04:05",
			}
			for key, value := range tc.tags {
				tags["IFD0/Exif:"+key] = value
			}
			data, err := json.Marshal(map[string]any{"tags": tags})
			if err != nil {
				t.Fatal(err)
			}
			raw, jpeg := pairingExtraction("orf"), pairingExtraction("jpeg")
			raw.Metadata, jpeg.Metadata = data, data
			if got := pairEvidence(raw, jpeg); got != tc.want {
				t.Fatalf("pairEvidence=%t, want %t", got, tc.want)
			}
		})
	}
}

func TestPairingDatabaseGuardsAndNonObservedFiles(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	f := newPairingFixture(t, store, "database-guards")
	raw := f.observe(t, "camera.ORF", pairingExtraction("orf"), nil)
	jpeg := f.observe(t, "camera.JPG", pairingExtraction("jpeg"), nil)
	_, _, _, _, unobserved := testGraph(t, store)
	if _, err := store.Pair(ctx, raw.ID, unobserved.ID, raw.Revision, unobserved.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("nonobserved/ungranted member accepted: %v", err)
	}
	if _, err := store.db.Exec(`INSERT INTO raw_jpeg_pairs(raw_file_id,jpeg_file_id,source) VALUES(?,?,'manual')`, jpeg.ID, raw.ID); err == nil {
		t.Fatal("database accepted reversed formats")
	}
	pair, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`INSERT INTO raw_jpeg_pairs(raw_file_id,jpeg_file_id,source) VALUES(?,?,'manual')`, raw.ID, jpeg.ID); err == nil {
		t.Fatal("database accepted duplicate membership")
	}
	if err := store.Unpair(ctx, pair.ID, pair.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE raw_jpeg_pairs SET active=1,ended_reason='' WHERE id=?`, pair.ID); err == nil {
		t.Fatal("database resurrected ended pair")
	}
	if err := store.RevokeRoot(ctx, f.root.ID, f.root.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AutoPair(ctx, f.root.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("auto pairing revoked root: %v", err)
	}
	if _, err := store.db.Exec(`INSERT INTO raw_jpeg_pairs(raw_file_id,jpeg_file_id,source) VALUES(?,?,'manual')`, raw.ID, jpeg.ID); err == nil {
		t.Fatal("database accepted revoked members")
	}
}

func TestPairingBatchBoundsAndContinuation(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	f := newPairingFixture(t, store, "batch")
	for i := 0; i < AutoPairBatchSize+5; i++ {
		name := fmt.Sprintf("folder/camera-%03d", i)
		f.observe(t, name+".ORF", pairingExtraction("orf"), nil)
		if i >= AutoPairBatchSize {
			f.observe(t, name+".JPG", pairingExtraction("jpeg"), nil)
		}
	}
	if pairs, err := store.AutoPair(ctx, f.root.ID); !errors.Is(err, ErrPairingPaginationRequired) || pairs != nil {
		t.Fatalf("wrapper silently truncated: %d %v", len(pairs), err)
	}
	var count int
	if err := store.db.QueryRow("SELECT count(*) FROM raw_jpeg_pairs").Scan(&count); err != nil || count != 0 {
		t.Fatalf("wrapper mutated before refusing pagination: %d %v", count, err)
	}
	first, next, err := store.AutoPairBatch(ctx, f.root.ID, "")
	if err != nil || len(first) != 0 || next == "" {
		t.Fatalf("empty first page lost continuation: %d %s %v", len(first), next, err)
	}
	last, end, err := store.AutoPairBatch(ctx, f.root.ID, next)
	if err != nil || len(last) != 5 || end != "" {
		t.Fatalf("later candidates truncated: %d %s %v", len(last), end, err)
	}
	for _, pair := range last {
		rawNumber, _ := pair.Raw.FileID.Value()
		cursorNumber, _ := next.Value()
		if rawNumber.(int64) <= cursorNumber.(int64) {
			t.Fatalf("cursor repeated a file: %+v", pair)
		}
	}
}

func TestPairingCandidateProjectionAndIndexedQueries(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	f := newPairingFixture(t, store, "projection")
	x := pairingExtraction("orf")
	var data map[string]any
	if err := json.Unmarshal(x.Metadata, &data); err != nil {
		t.Fatal(err)
	}
	data["unrelated-large-metadata"] = strings.Repeat("x", 256<<10)
	x.Metadata, _ = json.Marshal(data)
	raw := f.observe(t, "folder/camera.ORF", x, nil)
	// A second ORF spelling makes the stem ambiguous even across batch boundaries.
	f.observe(t, "folder/camera.orf", x, nil)
	f.observe(t, "folder/camera.JPG", pairingExtraction("jpeg"), nil)
	rows, err := store.db.QueryContext(ctx, pairingRawPageQuery(), f.root.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		_, projected, err := scanPairingCandidate(rows)
		if err != nil || len(projected.Metadata) > 1024 || strings.Contains(string(projected.Metadata), "unrelated") {
			t.Fatalf("unbounded metadata projected: %d %v", len(projected.Metadata), err)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	pairs, next, err := store.AutoPairBatch(ctx, f.root.ID, "")
	if err != nil || len(pairs) != 0 || next != "" {
		t.Fatalf("multiple ORFs not rejected: %+v %s %v", pairs, next, err)
	}
	for _, query := range []struct {
		sql   string
		args  []any
		index string
	}{
		{pairingRawPageQuery(), []any{f.root.ID, raw.ID}, "file_instances_root_status"},
		{pairingSiblingQuery(), []any{f.root.ID, "folder/camera"}, "pairing_present_stem"},
	} {
		rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query.sql, query.args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan strings.Builder
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan.WriteString(detail + "\n")
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(plan.String(), query.index) || strings.Contains(plan.String(), "USE TEMP B-TREE") {
			t.Fatalf("query lacks bounded indexed traversal (%s):\n%s", query.index, plan.String())
		}
	}
}

func TestPairingClockTracksLinksAndSourceGrants(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	f := newPairingFixture(t, store, "clock")
	raw := f.observe(t, "camera.ORF", pairingExtraction("orf"), nil)
	jpeg := f.observe(t, "camera.JPG", pairingExtraction("jpeg"), nil)
	clock := func() int64 {
		t.Helper()
		var revision int64
		if err := store.db.QueryRow("SELECT revision FROM catalog_clock WHERE singleton=1").Scan(&revision); err != nil {
			t.Fatal(err)
		}
		return revision
	}
	previous := clock()
	advanced := func(label string) {
		t.Helper()
		current := clock()
		if current <= previous {
			t.Fatalf("%s did not advance browse clock: %d -> %d", label, previous, current)
		}
		previous = current
	}
	pair, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision)
	if err != nil {
		t.Fatal(err)
	}
	advanced("pair insertion")
	if err := store.Unpair(ctx, pair.ID, pair.Revision); err != nil {
		t.Fatal(err)
	}
	advanced("unpair")
	if _, err := store.db.Exec("DELETE FROM raw_jpeg_pairs WHERE id=?", pair.ID); err != nil {
		t.Fatal(err)
	}
	advanced("pair deletion")
	if _, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision); err != nil {
		t.Fatal(err)
	}
	advanced("re-pair")
	if _, err := store.db.Exec("UPDATE file_observations SET sha256=? WHERE file_id=?", strings.Repeat("a", 64), raw.ID); err != nil {
		t.Fatal(err)
	}
	advanced("observation-only invalidation")
	if err := store.RevokeRoot(ctx, f.root.ID, f.root.Revision); err != nil {
		t.Fatal(err)
	}
	advanced("grant revocation without active pairs")
	if _, err := store.AuthorizeRoot(ctx, f.root.Source); err != nil {
		t.Fatal(err)
	}
	advanced("grant reauthorization")
	pairs, err := store.PairsByFile(ctx, jpeg.ID)
	if err != nil || len(pairs) != 0 {
		t.Fatalf("grant reauthorization resurrected pair: %+v %v", pairs, err)
	}
}
func TestPairingMigrationAndRestart(t *testing.T) {
	ctx := context.Background()
	state := filepath.Join(t.TempDir(), "pairing-state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(state, "catalog.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, migrationNames[:5]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO photos(id,description) VALUES(37,'phase08 annotation');
UPDATE owner_credentials SET password_hash='preserved-owner',revision=9`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dbPath, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	info, err := store.Info(ctx)
	if err != nil || info.SchemaVersion != len(migrationNames) {
		t.Fatalf("pairing migration: %+v %v", info, err)
	}
	id, _ := EncodeID(37)
	photo, err := store.Photo(ctx, id)
	if err != nil || photo.Description != "phase08 annotation" {
		t.Fatalf("migration changed existing photo: %+v %v", photo, err)
	}
	owner, err := store.Owner(ctx)
	if err != nil || owner.Revision != 9 || owner.Hash != "preserved-owner" {
		t.Fatalf("migration changed owner: %+v %v", owner, err)
	}
	f := newPairingFixture(t, store, "restart")
	raw := f.observe(t, "camera.ORF", pairingExtraction("orf"), nil)
	jpeg := f.observe(t, "camera.JPG", pairingExtraction("jpeg"), nil)
	pair, err := store.Pair(ctx, raw.ID, jpeg.ID, raw.Revision, jpeg.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	found, err := reopened.PairsByFile(ctx, raw.ID)
	if err != nil || len(found) != 1 || found[0] != pair {
		t.Fatalf("pair lost across restart: %+v %v", found, err)
	}
	if err := reopened.Unpair(ctx, pair.ID, pair.Revision); err != nil {
		t.Fatal(err)
	}
}
