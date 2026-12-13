package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/source"
)

func aiFixture(t *testing.T, s *Store) (Photo, Representation, AIAnalysis) {
	t.Helper()
	p, _, r, root, f := testGraph(t, s)
	ctx := context.Background()
	g, err := s.AuthorizeRoot(ctx, source.Root{Path: root.Path, CaseSensitive: root.CaseSensitive, Identity: source.Identity{Device: 1, Inode: 2}})
	if err != nil {
		t.Fatal(err)
	}
	sig := source.Signature{Identity: source.Identity{Device: 1, Inode: 3}, Birth: 4, Size: 1234, Modified: 5, Changed: 6, Mode: 0100600}
	data, _ := json.Marshal(sig)
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction)
			VALUES(?,'1','3','4',?,?,'synthetic-v1','{}')`, f.ID, string(data), strings.Repeat("a", 64))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return p, r, AIAnalysis{
		File: f.ID, SourceRevision: strings.Repeat("b", 64), Model: "synthetic-v1", Basis: "upright_full", Provenance: `{"orientation":1}`,
		ConfigRevision: 2, Root: g.ID, RootRevision: g.Revision, Signature: sig,
		Detections: []AIDetection{{ID: uuid.NewString(), Region: geometry.Rect{X: .1, Y: .2, W: .2, H: .3}, Confidence: .9, Embedding: []byte("opaque-test-ciphertext")}},
	}
}

func aiEnable(t *testing.T, s *Store, a *AIAnalysis, recognition bool) AIConfig {
	t.Helper()
	ctx := context.Background()
	c, err := s.AIConfiguration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c, err = s.ConfigureAI(ctx, c.Revision, true, recognition, a.Model)
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigRevision = c.Revision
	return c
}

func aiPage(t *testing.T, s *Store, model string, count int) []AIFace {
	t.Helper()
	f, more, err := s.AIFaces(context.Background(), model, "", 200)
	if err != nil || more || len(f) != count {
		t.Fatalf("AI page: count=%d want=%d more=%v err=%v", len(f), count, more, err)
	}
	return f
}

func aiCommit(t *testing.T, s *Store, a AIAnalysis) {
	t.Helper()
	if err := s.CommitAIAnalysis(context.Background(), a); err != nil {
		t.Fatal(err)
	}
}

func TestAIConfigurationOptInRevisionAndFencing(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	_, _, a := aiFixture(t, s)
	c, err := s.AIConfiguration(ctx)
	if err != nil || c != (AIConfig{Revision: 1}) {
		t.Fatal(c, err)
	}
	if err := s.CommitAIAnalysis(ctx, a); !errors.Is(err, ErrConflict) {
		t.Fatal("disabled commit", err)
	}
	for _, v := range []struct {
		e, r bool
		m    string
	}{{false, true, ""}, {true, false, ""}, {true, true, strings.Repeat("a", 257)}, {true, false, " "}} {
		if _, err := s.ConfigureAI(ctx, 1, v.e, v.r, v.m); !errors.Is(err, ErrInvariant) {
			t.Fatal("invalid configuration", err)
		}
	}
	c = aiEnable(t, s, &a, true)
	same, err := s.ConfigureAI(ctx, c.Revision, true, true, c.Model)
	if err != nil || same != c {
		t.Fatal("no-op", same, err)
	}
	if _, err := s.ConfigureAI(ctx, 1, false, false, ""); !errors.Is(err, ErrConflict) {
		t.Fatal("stale config", err)
	}
	jobID, err := s.CreateJob(ctx, Job{Key: "ai-synthetic-001", Intent: "synthetic", Kind: "face-analysis-v1", Pool: "inference", RootID: a.Root, RootRevision: a.RootRevision},
		[]JobItem{{Path: "2020/camera.JPG", Signature: a.Signature}, {Path: "2020/second.JPG", Signature: a.Signature}})
	if err != nil {
		t.Fatal(err)
	}
	_, item, err := s.ClaimJobItem(ctx, "face-analysis-v1", "inference")
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.ConfigureAI(ctx, c.Revision, true, false, c.Model)
	if err != nil || next.Revision != c.Revision+1 {
		t.Fatal(next, err)
	}
	job, err := s.Job(ctx, jobID)
	if err != nil || job.State != "cancelled" || job.Cancelled != 2 || job.Running != 0 {
		t.Fatal(job, err)
	}
	if err := s.JobProgress(ctx, item, 0); !errors.Is(err, ErrConflict) {
		t.Fatal("late job lease", err)
	}
	if err := s.CommitAIAnalysis(ctx, a); !errors.Is(err, ErrConflict) {
		t.Fatal("late config revision", err)
	}
	a.ConfigRevision = next.Revision
	if err := s.CommitAIAnalysis(ctx, a); !errors.Is(err, ErrConflict) {
		t.Fatal("recognition-off vector accepted", err)
	}
	a.Detections[0].Embedding = nil
	aiCommit(t, s, a)
	aiPage(t, s, a.Model, 1)
	next, err = s.ConfigureAI(ctx, next.Revision, false, false, next.Model)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CommitAIAnalysis(ctx, a); !errors.Is(err, ErrConflict) {
		t.Fatal("disable fence", err)
	}
	aiPage(t, s, a.Model, 1)
}

func TestAICommitIdempotentManualSurvivalModelAndSourceScopes(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	p, rep, a := aiFixture(t, s)
	c := aiEnable(t, s, &a, true)
	person := createTestPerson(t, s, "Consented synthetic")
	manual := FaceInput{Face: Face{Representation: rep.ID, File: a.File, SourceRevision: a.SourceRevision, Person: person.ID, State: "confirmed",
		Region: geometry.Rect{X: .5, Y: .5, W: .2, H: .2}, Basis: a.Basis, Provenance: "{}"}}
	if _, err := s.SaveFace(ctx, manual, "save"); err != nil {
		t.Fatal(err)
	}
	aiCommit(t, s, a)
	aiCommit(t, s, a)
	faces, err := s.Faces(ctx, p.ID)
	if err != nil || len(faces) != 2 {
		t.Fatal(faces, err)
	}
	var detected Face
	for _, f := range faces {
		if f.ID == a.Detections[0].ID {
			detected = f
			if f.State != "unknown" || f.Person != "" || !strings.Contains(f.Provenance, a.Model) {
				t.Fatal(f)
			}
		}
	}
	ai := aiPage(t, s, a.Model, 1)
	if !bytes.Equal(ai[0].Embedding, a.Detections[0].Embedding) || ai[0].File != a.File || ai[0].SourceRevision != a.SourceRevision {
		t.Fatal(ai)
	}
	detected.State, detected.Person = "confirmed", person.ID
	if _, err := s.SaveFace(ctx, FaceInput{Face: detected, Expected: detected.Revision}, "save"); err != nil {
		t.Fatal(err)
	}
	aiCommit(t, s, a)
	if got := aiPage(t, s, a.Model, 1); got[0].Person != person.ID || !bytes.Equal(got[0].Embedding, a.Detections[0].Embedding) {
		t.Fatal("retry overwrote manual assignment", got)
	}
	old := a
	a.Model = "synthetic-v2"
	c, err = s.ConfigureAI(ctx, c.Revision, true, true, a.Model)
	if err != nil {
		t.Fatal(err)
	}
	a.ConfigRevision, a.Detections = c.Revision, append([]AIDetection(nil), a.Detections...)
	a.Detections[0].ID = uuid.NewString()
	if err := s.CommitAIAnalysis(ctx, old); !errors.Is(err, ErrConflict) {
		t.Fatal("old model accepted", err)
	}
	aiCommit(t, s, a)
	aiPage(t, s, old.Model, 1)
	aiPage(t, s, a.Model, 1)
	aiPage(t, s, "unrelated-model", 0)
	stats, err := s.AIStats(ctx)
	if err != nil || stats != (AIStats{Analyses: 2, Faces: 2, Embeddings: 2}) {
		t.Fatal(stats, err)
	}
	faces, err = s.Faces(ctx, p.ID)
	if err != nil || len(faces) != 3 {
		t.Fatal("manual face lost during upgrade", faces, err)
	}
}

func TestAIStaleObservationsRootsAndOwnership(t *testing.T) {
	for _, change := range []string{"modified", "birth", "hash", "pipeline", "root-revision", "revoked", "missing", "deleted", "representation", "signature-order"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			s, _ := testStore(t)
			p, _, a := aiFixture(t, s)
			aiEnable(t, s, &a, true)
			aiCommit(t, s, a)
			err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
				var err error
				switch change {
				case "modified", "birth":
					sig := a.Signature
					if change == "modified" {
						sig.Modified++
					} else {
						sig.Birth = 0
					}
					data, _ := json.Marshal(sig)
					_, err = tx.ExecContext(ctx, "UPDATE file_observations SET signature=? WHERE file_id=?", string(data), a.File)
				case "root-revision":
					_, err = tx.ExecContext(ctx, "UPDATE authorized_roots SET revision=revision+1 WHERE root_id=?", a.Root)
				case "hash":
					_, err = tx.ExecContext(ctx, "UPDATE file_observations SET sha256=? WHERE file_id=?", strings.Repeat("e", 64), a.File)
				case "pipeline":
					_, err = tx.ExecContext(ctx, "UPDATE file_observations SET pipeline='synthetic-v2' WHERE file_id=?", a.File)
				case "revoked":
					_, err = tx.ExecContext(ctx, "UPDATE authorized_roots SET active=0,revision=revision+1 WHERE root_id=?", a.Root)
				case "missing":
					_, err = tx.ExecContext(ctx, "UPDATE file_instances SET status='missing' WHERE id=?", a.File)
				case "deleted":
					_, err = tx.ExecContext(ctx, "UPDATE photos SET deleted=1 WHERE id=?", p.ID)
				case "representation":
					_, err = tx.ExecContext(ctx, "UPDATE faces SET source_revision=? WHERE id=?", strings.Repeat("c", 64), a.Detections[0].ID)
				case "signature-order":
					_, err = tx.ExecContext(ctx, `UPDATE file_observations SET signature=json_object('Mode',json_extract(signature,'$.Mode'),
						'Changed',json_extract(signature,'$.Changed'),'Modified',json_extract(signature,'$.Modified'),
						'Size',json_extract(signature,'$.Size'),'Birth',json_extract(signature,'$.Birth'),
						'Identity',json(json_extract(signature,'$.Identity'))) WHERE file_id=?`, a.File)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if change == "signature-order" {
				aiPage(t, s, a.Model, 1)
				aiCommit(t, s, a)
				return
			}
			aiPage(t, s, a.Model, 0)
			if change != "representation" {
				if err := s.CommitAIAnalysis(ctx, a); !errors.Is(err, ErrConflict) {
					t.Fatal("stale retry accepted", err)
				}
			}
			if err := s.PurgeAIInactive(ctx); err != nil {
				t.Fatal(err)
			}
			stats, err := s.AIStats(ctx)
			if err != nil || stats.Embeddings != 0 || stats.Faces != 1 {
				t.Fatal(stats, err)
			}
		})
	}
}

func TestAIGeometryEditsEraseVectorsButAssignmentPreserves(t *testing.T) {
	for _, field := range []string{"x", "y", "w", "h", "basis"} {
		t.Run(field, func(t *testing.T) {
			ctx := context.Background()
			s, _ := testStore(t)
			p, _, a := aiFixture(t, s)
			aiEnable(t, s, &a, true)
			aiCommit(t, s, a)
			person := createTestPerson(t, s, "Synthetic gallery reference")
			faces, err := s.Faces(ctx, p.ID)
			if err != nil || len(faces) != 1 {
				t.Fatal(faces, err)
			}
			f := faces[0]
			f.Person, f.State = person.ID, "confirmed"
			if _, err := s.SaveFace(ctx, FaceInput{Face: f, Expected: f.Revision}, "save"); err != nil {
				t.Fatal(err)
			}
			if got := aiPage(t, s, a.Model, 1); !bytes.Equal(got[0].Embedding, a.Detections[0].Embedding) {
				t.Fatal("assignment erased gallery reference")
			}
			f.Revision++
			switch field {
			case "x":
				f.Region.X += .01
			case "y":
				f.Region.Y += .01
			case "w":
				f.Region.W += .01
			case "h":
				f.Region.H += .01
			case "basis":
				f.Basis = "representation_preview"
			}
			history, err := s.SaveFace(ctx, FaceInput{Face: f, Expected: f.Revision}, "save")
			if err != nil {
				t.Fatal(err)
			}
			if got := aiPage(t, s, a.Model, 1); len(got[0].Embedding) != 0 {
				t.Fatal("geometry edit retained obsolete vector")
			}
			if err := s.UndoPeople(ctx, history); err != nil {
				t.Fatal(err)
			}
			if got := aiPage(t, s, a.Model, 1); len(got[0].Embedding) != 0 {
				t.Fatal("undo resurrected erased vector")
			}
		})
	}
}

func TestAIInputValidationAndAtomicity(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	_, _, base := aiFixture(t, s)
	aiEnable(t, s, &base, true)
	for _, change := range []string{"id", "duplicate", "nan", "infinity", "confidence", "region", "embedding", "count", "basis", "provenance", "revision", "file", "signature"} {
		t.Run(change, func(t *testing.T) {
			a := base
			a.Detections = append([]AIDetection(nil), base.Detections...)
			want := ErrInvariant
			switch change {
			case "id":
				a.Detections[0].ID = "bad-id"
			case "duplicate":
				a.Detections = append(a.Detections, a.Detections[0])
			case "nan":
				a.Detections[0].Confidence = math.NaN()
			case "infinity":
				a.Detections[0].Confidence = math.Inf(1)
			case "confidence":
				a.Detections[0].Confidence = 1.01
			case "region":
				a.Detections[0].Region.X = math.NaN()
			case "embedding":
				a.Detections[0].Embedding = make([]byte, 4097)
			case "count":
				a.Detections = make([]AIDetection, 101)
			case "basis":
				a.Basis = "raw"
			case "provenance":
				a.Provenance = "{"
			case "revision":
				a.SourceRevision = "invalid"
			case "file":
				a.File = "01"
			case "signature":
				a.Signature = source.Signature{}
				want = ErrConflict
			}
			if err := s.CommitAIAnalysis(ctx, a); !errors.Is(err, want) {
				t.Fatalf("validation %s: %v", change, err)
			}
		})
	}
	stats, err := s.AIStats(ctx)
	if err != nil || stats != (AIStats{}) {
		t.Fatal(stats, err)
	}
	aiCommit(t, s, base)
	copy := base
	copy.SourceRevision = strings.Repeat("d", 64)
	if err := s.CommitAIAnalysis(ctx, copy); !errors.Is(err, ErrConflict) {
		t.Fatal("face ID collision must not overwrite native face", err)
	}
	stats, err = s.AIStats(ctx)
	if err != nil || stats.Analyses != 1 || stats.Faces != 1 {
		t.Fatal("collision leaked analysis", stats, err)
	}
}

func TestAIPaginationDeletionAndErasure(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	p, _, a := aiFixture(t, s)
	c := aiEnable(t, s, &a, true)
	for i := 0; i < 4; i++ {
		d := a.Detections[0]
		d.ID = uuid.NewString()
		a.Detections = append(a.Detections, d)
	}
	aiCommit(t, s, a)
	var all []AIFace
	after := ""
	for {
		page, more, err := s.AIFaces(ctx, a.Model, after, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range page {
			if f.ID <= after {
				t.Fatal("non-keyset order")
			}
			after = f.ID
		}
		all = append(all, page...)
		if !more {
			break
		}
	}
	if len(all) != 5 {
		t.Fatal("pagination", len(all))
	}
	for _, limit := range []int{0, 201} {
		if _, _, err := s.AIFaces(ctx, a.Model, "", limit); !errors.Is(err, ErrInvariant) {
			t.Fatal(err)
		}
	}
	person := createTestPerson(t, s, "Synthetic consent")
	faces, err := s.Faces(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range faces {
		switch i {
		case 0:
			f.Person, f.State = person.ID, "confirmed"
		case 1:
			f.State = "ignored"
		case 2:
			f.State = "not_face"
		}
		action := "save"
		if i == 3 {
			action = "delete"
		}
		if _, err := s.SaveFace(ctx, FaceInput{Face: f, Expected: f.Revision}, action); err != nil {
			t.Fatal(err)
		}
	}
	aiPage(t, s, a.Model, 2)
	person = currentTestPerson(t, s, person.ID)
	if _, err := s.SavePerson(ctx, person.ID, "", "delete", person.Revision); err != nil {
		t.Fatal(err)
	}
	if err := s.PurgeAIInactive(ctx); err != nil {
		t.Fatal(err)
	}
	stats, err := s.AIStats(ctx)
	if err != nil || stats.Embeddings != 1 {
		t.Fatal("deletion retained vector", stats, err)
	}
	if got, err := s.Photo(ctx, p.ID); err != nil || got.Deleted {
		t.Fatal("person deletion removed photo", got, err)
	}
	if _, err := s.EraseAI(ctx, c.Revision-1, "embeddings"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	c, err = s.EraseAI(ctx, c.Revision, "embeddings")
	if err != nil || c.Enabled || c.Recognition {
		t.Fatal(c, err)
	}
	stats, err = s.AIStats(ctx)
	if err != nil || stats.Faces != 5 || stats.Embeddings != 0 {
		t.Fatal(stats, err)
	}
	if err := s.CommitAIAnalysis(ctx, a); !errors.Is(err, ErrConflict) {
		t.Fatal("purge late write", err)
	}
	_, rep, manualAnalysis := aiFixture(t, s)
	manualPerson := createTestPerson(t, s, "Manual annotation")
	if _, err := s.SaveFace(ctx, FaceInput{Face: Face{
		File: manualAnalysis.File, Representation: rep.ID, SourceRevision: manualAnalysis.SourceRevision,
		Person: manualPerson.ID, State: "confirmed", Region: geometry.Rect{X: .2, Y: .2, W: .2, H: .2}, Basis: a.Basis, Provenance: "{}",
	}}, "save"); err != nil {
		t.Fatal(err)
	}
	c, err = s.EraseAI(ctx, c.Revision, "annotations")
	if err != nil {
		t.Fatal(err)
	}

	stats, err = s.AIStats(ctx)
	if err != nil || stats != (AIStats{}) {
		t.Fatal(stats, err)
	}
	for _, table := range []string{"faces", "people", "people_history"} {
		var count int
		if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != 0 {
			t.Fatal(table, count, err)
		}
	}
	if got, err := s.Photo(ctx, p.ID); err != nil || got.Deleted {
		t.Fatal(got, err)
	}
}

func TestAIExactFileScopeAndNoJSONBlobs(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	_, _, first := aiFixture(t, s)
	_, _, second := aiFixture(t, s)
	aiEnable(t, s, &first, true)
	second.ConfigRevision = first.ConfigRevision
	aiCommit(t, s, first)
	aiCommit(t, s, second)
	faces := aiPage(t, s, first.Model, 2)
	if faces[0].File == faces[1].File {
		t.Fatal("file-scoped analyses conflated", faces)
	}
	stats, err := s.AIStats(ctx)
	if err != nil || stats.Analyses != 2 || stats.Faces != 2 {
		t.Fatal(stats, err)
	}
	for _, value := range []any{first.Detections[0], faces[0]} {
		data, err := json.Marshal(value)
		if err != nil || bytes.Contains(data, []byte("Embedding")) || bytes.Contains(data, []byte("opaque")) {
			t.Fatal("blob exposed in JSON", string(data), err)
		}
	}
}

func TestAIFacesPageStateCursorAndBeyond200(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	var model string
	for batch := 0; batch < 3; batch++ {
		_, _, a := aiFixture(t, s)
		aiEnable(t, s, &a, true)
		model = a.Model
		d := a.Detections[0]
		a.Detections = nil
		for i := 0; i < 80; i++ {
			d.ID = uuid.NewString()
			a.Detections = append(a.Detections, d)
		}
		aiCommit(t, s, a)
	}
	person := createTestPerson(t, s, "Synthetic gallery")
	if err := s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE faces SET state='confirmed',person_id=? WHERE id IN (SELECT id FROM faces ORDER BY id LIMIT 15)", person.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, selection := range []struct {
		state string
		count int
	}{{"", 240}, {"unknown", 225}, {"confirmed", 15}} {
		after, count := "", 0
		for {
			page, more, err := s.AIFacesPage(ctx, model, selection.state, after, 200)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range page {
				if f.ID <= after || selection.state != "" && f.State != selection.state || len(f.Embedding) == 0 {
					t.Fatal("invalid state/cursor/gallery reference", f.ID, f.State)
				}
				after = f.ID
			}
			count += len(page)
			if !more {
				break
			}
		}
		if count != selection.count {
			t.Fatal("inaccessible faces", selection.state, count, selection.count)
		}
		legacy, legacyMore, err := s.AIFaces(ctx, model, selection.state, 200)
		explicit, explicitMore, pageErr := s.AIFacesPage(ctx, model, selection.state, "", 200)
		if err != nil || pageErr != nil || legacyMore != explicitMore || len(legacy) != len(explicit) ||
			len(legacy) > 0 && legacy[0].ID != explicit[0].ID {
			t.Fatal("legacy state delegation", err, pageErr)
		}
	}
	for _, cursor := range []string{"not-a-uuid", "AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA", strings.ReplaceAll(uuid.NewString(), "-", "")} {
		if _, _, err := s.AIFacesPage(ctx, model, "unknown", cursor, 200); !errors.Is(err, ErrInvariant) {
			t.Fatal("noncanonical cursor accepted", cursor, err)
		}
	}
	if _, _, err := s.AIFacesPage(ctx, model, "ignored", "", 200); !errors.Is(err, ErrInvariant) {
		t.Fatal("invalid state", err)
	}
}

func stableAIDetectionID(a AIAnalysis, d AIDetection) string {
	data, _ := json.Marshal(struct {
		Profile, FileID, SourceRevision, Basis string
		Region                                 geometry.Rect
	}{a.Model, string(a.File), a.SourceRevision, a.Basis, d.Region})
	return uuid.NewSHA1(uuid.NameSpaceOID, data).String()
}

func TestAIStableDetectionEpochRerunsPreserveNativeDecisions(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	photo, _, a := aiFixture(t, s)
	c := aiEnable(t, s, &a, false)
	a.Detections = nil
	for i := 0; i < 6; i++ {
		d := AIDetection{Region: geometry.Rect{X: .05 + float64(i)*.1, Y: .2, W: .05, H: .1}, Confidence: .9}
		d.ID = stableAIDetectionID(a, d)
		a.Detections = append(a.Detections, d)
	}
	aiCommit(t, s, a)
	person := createTestPerson(t, s, "Consented synthetic reference")
	faces, err := s.Faces(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range faces {
		action := "save"
		switch f.ID {
		case a.Detections[0].ID:
			f.State, f.Person = "confirmed", person.ID
		case a.Detections[1].ID:
			continue
		case a.Detections[2].ID:
			f.Region.W += .01
		case a.Detections[3].ID:
			f.State = "ignored"
		case a.Detections[4].ID:
			f.State = "not_face"
		case a.Detections[5].ID:
			action = "delete"
		}
		if _, err := s.SaveFace(ctx, FaceInput{Face: f, Expected: f.Revision}, action); err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.Faces(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	commitEpoch := func(recognition bool, expectedAnalyses, expectedEmbeddings int64) {
		t.Helper()
		c, err = s.ConfigureAI(ctx, c.Revision, true, recognition, a.Model)
		if err != nil {
			t.Fatal(err)
		}
		a.ConfigRevision = c.Revision
		for i := range a.Detections {
			a.Detections[i].Embedding = nil
			if recognition {
				a.Detections[i].Embedding = []byte("new-epoch-opaque-ciphertext")
			}
		}
		aiCommit(t, s, a)
		aiCommit(t, s, a)
		stats, err := s.AIStats(ctx)
		if err != nil || stats != (AIStats{Analyses: expectedAnalyses, Faces: 6, Embeddings: expectedEmbeddings}) {
			t.Fatal("epoch duplicated native detections or restored ineligible vectors", stats, err)
		}
		after, err := s.Faces(ctx, photo.ID)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatal("epoch overwrote native manual decisions", err)
		}
		page := aiPage(t, s, a.Model, 3)
		for _, f := range page {
			if f.ID == a.Detections[2].ID {
				if len(f.Embedding) != 0 {
					t.Fatal("edited region regained original-region embedding")
				}
			} else if recognition && !bytes.Equal(f.Embedding, []byte("new-epoch-opaque-ciphertext")) {
				t.Fatal("eligible gallery/reference embedding not refreshed")
			}
		}
	}
	commitEpoch(true, 2, 2)
	c, err = s.ConfigureAI(ctx, c.Revision, false, false, a.Model)
	if err != nil {
		t.Fatal(err)
	}
	commitEpoch(true, 3, 2)
	commitEpoch(false, 4, 0)
	commitEpoch(true, 5, 2)
	var deleted bool
	if err := s.db.QueryRow("SELECT deleted FROM faces WHERE id=?", a.Detections[5].ID).Scan(&deleted); err != nil || !deleted {
		t.Fatal("deleted face resurrected", err)
	}
}

func TestAIStableDetectionOwnershipConflicts(t *testing.T) {
	for _, change := range []string{"file", "source", "model", "region", "basis", "manual"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			s, _ := testStore(t)
			photo, rep, a := aiFixture(t, s)
			c := aiEnable(t, s, &a, true)
			a.Detections[0].ID = stableAIDetectionID(a, a.Detections[0])
			aiCommit(t, s, a)
			before, err := s.Faces(ctx, photo.ID)
			if err != nil {
				t.Fatal(err)
			}
			b := a
			b.Detections = append([]AIDetection(nil), a.Detections...)
			switch change {
			case "file":
				_, _, b = aiFixture(t, s)
				b.Detections[0].ID = a.Detections[0].ID
			case "source":
				b.SourceRevision = strings.Repeat("f", 64)
			case "model":
				b.Model = "synthetic-v2"
			case "region":
				b.Detections[0].Region.W += .01
			case "basis":
				b.Basis = "representation_preview"
			case "manual":
				if _, err := s.SaveFace(ctx, FaceInput{Face: Face{File: a.File, Representation: rep.ID,
					SourceRevision: a.SourceRevision, State: "unknown", Region: a.Detections[0].Region,
					Basis: a.Basis, Provenance: "{}"}}, "save"); err != nil {
					t.Fatal(err)
				}
				faces, err := s.Faces(ctx, photo.ID)
				if err != nil {
					t.Fatal(err)
				}
				before = faces
				for _, f := range faces {
					if f.ID != a.Detections[0].ID {
						b.Detections[0].ID = f.ID
					}
				}
			}
			// A real epoch change ensures this is not an exact completed-key retry.
			c, err = s.ConfigureAI(ctx, c.Revision, false, false, b.Model)
			if err != nil {
				t.Fatal(err)
			}
			c, err = s.ConfigureAI(ctx, c.Revision, true, true, b.Model)
			if err != nil {
				t.Fatal(err)
			}
			b.ConfigRevision = c.Revision
			if err := s.CommitAIAnalysis(ctx, b); !errors.Is(err, ErrConflict) {
				t.Fatal("immutable detection ownership collision accepted", change, err)
			}
			stats, err := s.AIStats(ctx)
			if err != nil || stats != (AIStats{Analyses: 1, Faces: 1, Embeddings: 1}) {
				t.Fatal("ownership conflict leaked partial analysis", stats, err)
			}
			after, err := s.Faces(ctx, photo.ID)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("ownership conflict changed native annotations", err)
			}
		})
	}
}

func TestAIDurableBackupAndReopen(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	_, _, a := aiFixture(t, s)
	c := aiEnable(t, s, &a, true)
	aiCommit(t, s, a)
	backup := filepath.Join(t.TempDir(), "backup")
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(ctx, filepath.Join(backup, "catalog.sqlite")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.AIConfiguration(ctx)
	if err != nil || got != c {
		t.Fatal(got, err)
	}
	aiPage(t, reopened, a.Model, 1)
	aiCommit(t, reopened, a)
	c, err = reopened.EraseAI(ctx, c.Revision, "annotations")
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	stats, err := reopened.AIStats(ctx)
	if err != nil || stats != (AIStats{}) {
		t.Fatal(stats, err)
	}
	got, err = reopened.AIConfiguration(ctx)
	if err != nil || got != c {
		t.Fatal(got, err)
	}
	restored, err := Open(ctx, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	aiPage(t, restored, a.Model, 1)
}
