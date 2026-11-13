package catalog

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotBiometricRedactionRemovesFreelistBytes(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	_, _, analysis := aiFixture(t, store)
	marker := bytes.Repeat([]byte("UNIQUE-PRIVATE-BIOMETRIC-CIPHERTEXT-"), 64)
	analysis.Detections[0].Embedding = marker
	aiEnable(t, store, &analysis, true)
	aiCommit(t, store, analysis)
	for _, biometrics := range []bool{false, true} {
		directory := filepath.Join(t.TempDir(), "snapshot")
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(directory, "catalog.sqlite")
		if err := store.Snapshot(ctx, target, nil); err != nil {
			t.Fatal(err)
		}
		if err := PrepareSnapshotDatabase(ctx, target, biometrics); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, marker) != biometrics {
			t.Fatalf("physical backup redaction differs from consent: %v", biometrics)
		}
		restored, err := Open(ctx, filepath.Dir(target))
		if err != nil {
			t.Fatal(err)
		}
		stats, err := restored.AIStats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		expected := int64(0)
		if biometrics {
			expected = 1
		}
		if stats.Embeddings != expected {
			t.Fatal("embedding inventory", stats)
		}
		config, err := restored.AIConfiguration(ctx)
		if err != nil || config.Enabled || config.Recognition {
			t.Fatal("snapshot auto-enabled AI", config, err)
		}
		if err := restored.Close(); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := store.AIStats(ctx)
	if err != nil || stats.Embeddings != 1 {
		t.Fatal("snapshot redacted source catalog", stats, err)
	}
}
