//go:build ai

package faceai

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/imaging"
	jobqueue "github.com/otuschhoff/piclib/internal/jobs"
)

func consentedImage(t *testing.T) []byte {
	t.Helper()
	var data []byte
	var err error
	if path := os.Getenv("PICLIB_AI_TEST_IMAGE"); path != "" {
		data, err = os.ReadFile(path)
	} else {
		dir := os.Getenv("PICLIB_AI_TEST_FIXTURES")
		if dir == "" {
			t.Fatal("explicit consented research fixture cache required")
		}
		archive, e := zip.OpenReader(filepath.Join(dir, "neutral_front.zip"))
		if e != nil {
			t.Fatal(e)
		}
		defer archive.Close()
		for _, entry := range archive.File {
			if entry.Name != "neutral_front/001_03.jpg" {
				continue
			}
			file, e := entry.Open()
			if e != nil {
				t.Fatal(e)
			}
			data, err = io.ReadAll(io.LimitReader(file, 2<<20+1))
			err = errors.Join(err, file.Close())
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	if hex.EncodeToString(hash[:]) != "bccc0f2594c27555d370988cc186c8706f65c15e2b95e2bf7ace01df3702e709" {
		t.Fatal("consented research image checksum mismatch")
	}
	return data
}

func TestCPUInferenceWithConsentedFixture(t *testing.T) {
	dir := os.Getenv("PICLIB_AI_TEST_ASSETS")
	if dir == "" {
		t.Fatal("explicit verified assets and consented fixture required")
	}

	network, err := Open(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer network.Close()
	data := consentedImage(t)
	result, err := network.Analyze(context.Background(), Request{JPEG: data, Recognition: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Faces) != 1 || len(result.Faces[0].Embedding) != 128 {
		t.Fatal("consented front-face contract", len(result.Faces))
	}
	t.Logf("real CPU detection succeeded with normalized 128-dimensional embedding; image %dx%d", result.Width, result.Height)
}

func TestIsolatedProductionAnalysisWithConsentedFixture(t *testing.T) {
	ctx := context.Background()
	dir := os.Getenv("PICLIB_AI_TEST_ASSETS")
	binary := os.Getenv("PICLIB_TEST_BINARY")
	if dir == "" || binary == "" {
		t.Fatal("explicit assets, consented fixture and production binary required")
	}
	data := consentedImage(t)
	s, root, file := testService(t, data)
	if err := privateDir(s.Directory()); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, asset := range Assets(true) {
		if asset.Name != "runtime.tgz" {
			names[asset.Name] = true
		}
	}
	for name := range runtimeFiles {
		names[name] = true
	}
	for name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.Directory(), name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	tools, err := imaging.New()
	if err != nil {
		t.Fatal(err)
	}
	s.Scanner.RenderPreview = func(ctx context.Context, f *os.File) ([]byte, string, error) {
		p, err := tools.RenderFile(ctx, f, 1280, false)
		if err != nil {
			return nil, "", err
		}
		provenance, err := json.Marshal(p.Provenance)
		return p.JPEG, string(provenance), err
	}
	s.Runner = Process{Executable: binary, Directory: s.Directory()}
	engine, err := jobqueue.New(ctx, s.Store, s.Library, nil, s.Handler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	})
	config, err := s.Configure(ctx, 1, true, true)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Queue(ctx, uuid.NewString(), []catalog.ID{file.ID})
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	start := time.Now()
	engine.Notify()
	for {
		job, err := s.Store.Job(ctx, jobs[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if job.State == "completed" {
			break
		}
		if job.State == "failed" || job.State == "cancelled" || time.Since(start) > 15*time.Second {
			t.Fatal("durable inference job did not complete", job)
		}
		time.Sleep(10 * time.Millisecond)
	}
	stats, err := s.Store.AIStats(ctx)
	if err != nil || stats.Faces != 1 || stats.Embeddings != 1 {
		t.Fatal(stats, err)
	}
	review, err := s.Review(ctx, "")
	if err != nil || len(review.Faces) != 1 || review.Faces[0].Person != "" {
		t.Fatal("unknown must not be automatically named", review, err)
	}
	t.Logf("consented production preview -> isolated CPU inference -> encrypted native unknown face completed in %s", time.Since(start))
	if _, err := s.Erase(ctx, config.Revision, "embeddings"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(root.Source.Path, file.RelativePath))
	if err != nil || string(after) != string(data) {
		t.Fatal("original changed", err)
	}
	cancelCtx, cancel := context.WithTimeout(ctx, time.Millisecond)
	defer cancel()
	_, err = (Process{Executable: binary, Directory: dir}).Analyze(cancelCtx, Request{JPEG: data, Recognition: true})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("worker deadline not honored", err)
	}
}
