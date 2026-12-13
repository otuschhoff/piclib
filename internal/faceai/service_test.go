package faceai

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/scanning"
)

type testRunner struct {
	run func(context.Context, Request) (Response, error)
}

func (r testRunner) Analyze(ctx context.Context, in Request) (Response, error) { return r.run(ctx, in) }
func testService(t *testing.T, photos ...[]byte) (*Service, catalog.AuthorizedRoot, catalog.ObservedFile) {
	t.Helper()
	ctx := context.Background()
	base := t.TempDir()
	state := filepath.Join(base, "state")
	store, err := catalog.Open(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	scanner := scanning.New(store, func(_ context.Context, f *os.File) (catalog.Extraction, error) {
		c, kind, err := image.DecodeConfig(f)
		return catalog.Extraction{Format: kind, Width: c.Width, Height: c.Height, Metadata: json.RawMessage(`{"tags":{}}`)}, err
	})
	scanner.RenderPreview = func(_ context.Context, f *os.File) ([]byte, string, error) {
		img, _, err := image.Decode(f)
		if err != nil {
			return nil, "", err
		}
		var data bytes.Buffer
		err = jpeg.Encode(&data, img, nil)
		provenance, e := json.Marshal(geometry.Preview{Width: img.Bounds().Dx(), Height: img.Bounds().Dy(), Orientation: 1, OrientationKnown: true, CropMappingKnown: true})
		if e != nil {
			return nil, "", e
		}
		return data.Bytes(), string(provenance), err
	}
	engine, err := jobs.New(ctx, store, state, nil, scanner.Handler())
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(base, "source")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := jpeg.Encode(&data, image.NewRGBA(image.Rect(0, 0, 12, 8)), nil); err != nil {
		t.Fatal(err)
	}
	photoBytes := data.Bytes()
	if len(photos) > 0 {
		photoBytes = photos[0]
	}
	if err := os.WriteFile(filepath.Join(directory, "photo.jpg"), photoBytes, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := engine.Authorize(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	scanner.Bind(engine)
	job, err := scanner.Start(ctx, root.ID, "face-test-scan", false)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, e := store.Job(ctx, job.ID)
		if e != nil {
			t.Fatal(e)
		}
		if j.State == "completed" {
			break
		}
		if j.State == "failed" || time.Now().After(deadline) {
			t.Fatal("scan failed", j)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := store.ObservedPath(ctx, root.ID, "photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	return &Service{Store: store, Scanner: scanner, Library: state}, root, file
}
func testItem(t *testing.T, s *Service, root catalog.AuthorizedRoot, file catalog.ObservedFile, revision int64) catalog.JobItem {
	t.Helper()
	ctx := context.Background()
	id, err := s.Store.CreateJob(ctx, catalog.Job{Key: "ai:" + strconv.FormatInt(revision, 10) + ":" + uuid.NewString() + ":" + string(root.ID), Intent: uuid.NewString(), Kind: JobKind, Pool: "inference", RootID: root.ID, RootRevision: root.Revision}, []catalog.JobItem{{Path: string(file.ID) + "/" + scanning.SourceRevision(file), Signature: file.Signature}})
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.Store.JobItems(ctx, id, 0, 200)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	return items[0]
}
func TestAnalysisEncryptionConfirmationErasureAndFences(t *testing.T) {
	s, root, file := testService(t)
	ctx := context.Background()
	config, err := s.Store.ConfigureAI(ctx, 1, true, true, Profile)
	if err != nil {
		t.Fatal(err)
	}
	vector := make([]float32, 128)
	vector[0] = 1
	s.Runner = testRunner{func(context.Context, Request) (Response, error) {
		return Response{Width: 12, Height: 8, Faces: []Detection{{Region: geometry.Rect{X: .1, Y: .1, W: .2, H: .3}, Confidence: .99, Embedding: vector}}}, nil
	}}
	item := testItem(t, s, root, file, config.Revision)
	before, err := os.ReadFile(filepath.Join(root.Source.Path, file.RelativePath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.analyze(ctx, root.Source, item); err != nil {
		t.Fatal(err)
	}
	faces, _, err := s.Store.AIFaces(ctx, Profile, "unknown", 200)
	if err != nil || len(faces) != 1 {
		t.Fatal(faces, err)
	}
	got, err := s.openVector(ctx, faces[0])
	if err != nil || got[0] != 1 {
		t.Fatal("encrypted vector roundtrip", err)
	}
	tampered := faces[0]
	tampered.ID = uuid.NewString()
	if _, err := s.openVector(ctx, tampered); err == nil {
		t.Fatal("ciphertext not bound to face identity")
	}
	tampered = faces[0]
	tampered.SourceRevision = "changed"
	if _, err := s.openVector(ctx, tampered); err == nil {
		t.Fatal("ciphertext not bound to source revision")
	}
	if _, err := s.analyze(ctx, root.Source, item); err != nil {
		t.Fatal("idempotent retry", err)
	}
	if _, err := s.Store.SavePerson(ctx, "", "Consented fixture identity", "create", 0); err != nil {
		t.Fatal(err)
	}
	people, _, err := s.Store.People(ctx, "")
	if err != nil || len(people) != 1 {
		t.Fatal(people, err)
	}
	history, err := s.Store.SaveFace(ctx, catalog.FaceInput{Face: catalog.Face{ID: faces[0].ID, File: file.ID, SourceRevision: faces[0].SourceRevision, Person: people[0].ID, State: "confirmed"}, Expected: faces[0].Revision}, "state")
	if err != nil || history == "" {
		t.Fatal("state-only confirmation failed", err)
	}
	gallery, _, err := s.Store.AIFaces(ctx, Profile, "confirmed", 200)
	if err != nil || len(gallery) != 1 || len(gallery[0].Embedding) == 0 {
		t.Fatal("confirmation lost encrypted gallery vector", gallery, err)
	}
	confirmedNative, err := s.Store.Faces(ctx, file.PhotoID)
	if err != nil || len(confirmedNative) != 1 || confirmedNative[0].Region != (geometry.Rect{X: .1, Y: .1, W: .2, H: .3}) {
		t.Fatal("confirmation changed region", err)
	}
	stats, err := s.Store.AIStats(ctx)
	if err != nil || stats.Faces != 1 || stats.Embeddings != 1 {
		t.Fatal(stats, err)
	}
	config, err = s.Erase(ctx, config.Revision, "embeddings")
	if err != nil {
		t.Fatal(err)
	}
	if config.Enabled || config.Recognition {
		t.Fatal("erasure left analysis enabled")
	}
	if _, err := os.Stat(filepath.Join(s.Library, "optional-ai", "embeddings.key")); !os.IsNotExist(err) {
		t.Fatal("key retained", err)
	}
	if _, err := s.analyze(ctx, root.Source, item); err == nil {
		t.Fatal("late old epoch accepted")
	}
	stats, err = s.Store.AIStats(ctx)
	if err != nil || stats.Embeddings != 0 {
		t.Fatal("erasure failed", stats, err)
	}
	native, err := s.Store.Faces(ctx, file.PhotoID)
	if err != nil || len(native) != 1 {
		t.Fatal("embedding erasure removed annotation", err)
	}
	if _, err := s.Erase(ctx, config.Revision, "annotations"); err != nil {
		t.Fatal(err)
	}
	native, err = s.Store.Faces(ctx, file.PhotoID)
	if err != nil || len(native) != 0 {
		t.Fatal("annotation erasure failed", err)
	}
	after, err := os.ReadFile(filepath.Join(root.Source.Path, file.RelativePath))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("AI changed original", err)
	}
}
func TestAnalysisRejectsLateSourceAndConfigurationChanges(t *testing.T) {
	for _, kind := range []string{"source", "configuration", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			s, root, file := testService(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			config, err := s.Store.ConfigureAI(ctx, 1, true, false, Profile)
			if err != nil {
				t.Fatal(err)
			}
			item := testItem(t, s, root, file, config.Revision)
			s.Runner = testRunner{func(context.Context, Request) (Response, error) {
				switch kind {
				case "source":
					if err := os.WriteFile(filepath.Join(root.Source.Path, file.RelativePath), []byte("changed"), 0600); err != nil {
						t.Fatal(err)
					}
				case "configuration":
					if _, err := s.Store.ConfigureAI(ctx, config.Revision, false, false, Profile); err != nil {
						t.Fatal(err)
					}
				case "cancel":
					cancel()
				}
				return Response{Width: 12, Height: 8, Faces: []Detection{}}, nil
			}}
			if _, err := s.analyze(ctx, root.Source, item); err == nil {
				t.Fatal("late mutation accepted")
			}
			stats, err := s.Store.AIStats(context.Background())
			if err != nil || stats.Analyses != 0 {
				t.Fatal("late result persisted", stats, err)
			}
		})
	}
}
func TestCompleteLinkClusteringNeverChainsOrGroupsSameImage(t *testing.T) {
	v := func(angle float64) []float32 {
		r := make([]float32, 128)
		r[0] = float32(math.Cos(angle))
		r[1] = float32(math.Sin(angle))
		return r
	}
	faces := []candidate{{face: catalog.AIFace{File: "1"}, vector: v(0)}, {face: catalog.AIFace{File: "2"}, vector: v(.8)}, {face: catalog.AIFace{File: "3"}, vector: v(1.6)}, {face: catalog.AIFace{File: "1"}, vector: v(0)}}
	clusters := clusterCandidates(faces)
	if len(clusters) != 3 || len(clusters[0]) != 2 || len(clusters[1]) != 1 || len(clusters[2]) != 1 {
		t.Fatal("unexpected complete-link groups", clusters)
	}
}
