package faceai

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/geometry"
)

func TestBackupValidatesRetainedCiphertextsAndKey(t *testing.T) {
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
	if _, err := s.analyze(ctx, root.Source, item); err != nil {
		t.Fatal(err)
	}
	job, err := s.Store.Job(ctx, item.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.ControlJob(ctx, job.ID, job.Revision, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.ConfigureAI(ctx, config.Revision, false, false, Profile); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.sqlite")
	if err := s.WithBackupState(ctx, func() error {
		return s.Store.Snapshot(ctx, path, func(in catalog.SnapshotInventory) error {
			if in.Embeddings != 1 {
				t.Fatal("retained inactive vector not inventoried", in.Embeddings)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.PrepareSnapshotDatabase(ctx, path, true); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(filepath.Join(s.Library, "optional-ai", "embeddings.key"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	if err := ValidateBackupBiometrics(ctx, path, key); err != nil {
		t.Fatal("authentic retained ciphertext rejected", err)
	}
	for _, bad := range [][]byte{nil, make([]byte, 32), key[:31]} {
		if err := ValidateBackupBiometrics(ctx, path, bad); err == nil {
			t.Fatal("missing or wrong biometric key accepted")
		}
	}
	if err := catalog.PrepareSnapshotDatabase(ctx, path, false); err != nil {
		t.Fatal(err)
	}
	if err := ValidateBackupBiometrics(ctx, path, nil); err != nil {
		t.Fatal("redacted snapshot unexpectedly needs key", err)
	}
}
