package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

type settlingReader struct {
	file     driveprovider.File
	reads    int
	failKind driveprovider.ErrorKind
}

func (s *settlingReader) Get(context.Context, string) (driveprovider.File, error) {
	return s.file, nil
}

func (s *settlingReader) DownloadRevision(_ context.Context, expected driveprovider.File, _ int64) ([]byte, driveprovider.File, error) {
	s.reads++
	if expected.Version != s.file.Version {
		return nil, driveprovider.File{}, errors.New("snapshot was not refreshed")
	}
	if s.failKind != "" {
		return nil, driveprovider.File{}, &driveprovider.Error{Kind: s.failKind, Operation: "revision-after-version"}
	}
	if s.reads == 1 {
		s.file.Version++
		return nil, driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Conflict, Operation: "revision-after-version"}
	}
	return []byte("verified"), s.file, nil
}

func TestGeneratedReadRefreshesOnlyAfterWholeProofConflict(t *testing.T) {
	t.Parallel()
	reader := &settlingReader{file: driveprovider.File{ID: "generated", Version: 1}}
	var output bytes.Buffer
	data, verified, err := readGenerated(context.Background(), reader, reader.file.ID, 100, &output)
	if err != nil || string(data) != "verified" || verified.Version != 2 || reader.reads != 2 {
		t.Fatalf("generated-only settlement failed: %v", err)
	}
	if !strings.Contains(output.String(), "revision-after-version") {
		t.Fatal("safe exact-conflict diagnostic missing")
	}
}

func TestGeneratedReadDoesNotRetryAuthAndPreservesClassification(t *testing.T) {
	t.Parallel()
	reader := &settlingReader{file: driveprovider.File{ID: "generated"}, failKind: driveprovider.Auth}
	var output bytes.Buffer
	_, _, err := readGenerated(context.Background(), reader, reader.file.ID, 100, &output)
	var classified *driveprovider.Error
	if !errors.As(err, &classified) || classified.Kind != driveprovider.Auth || reader.reads != 1 || output.Len() != 0 {
		t.Fatal("non-conflict error retried or classification lost")
	}
}

func TestGeneratedReadSettlementHonorsCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reader := &settlingReader{file: driveprovider.File{ID: "generated"}, failKind: driveprovider.Conflict}
	var output bytes.Buffer
	if _, _, err := readGenerated(ctx, reader, reader.file.ID, 100, &output); err == nil || reader.reads != 1 {
		t.Fatal("cancelled settlement continued")
	}
}

func TestStepErrorSuppressesUnknownErrorDetails(t *testing.T) {
	t.Parallel()
	if strings.Contains(stepError("readback", errors.New("secret-canary")).Error(), "secret-canary") {
		t.Fatal("unknown error leaked")
	}
}

type freshTagScenario struct {
	fakeScenarioClient
	reads int
}

func (s *freshTagScenario) DownloadRevision(_ context.Context, expected driveprovider.File, _ int64) ([]byte, driveprovider.File, error) {
	s.reads++
	file := s.files[expected.ID]
	file.ETag = `"verified-current"`
	s.files[file.ID] = file
	return s.content[file.ID], file, nil
}

func TestFullScenarioUsesVerifiedReadbackValidator(t *testing.T) {
	t.Parallel()
	file := driveprovider.File{ID: "generated", Name: "generated.bin", MIMEType: "application/octet-stream", ETag: `"initial"`}
	client := &freshTagScenario{fakeScenarioClient: fakeScenarioClient{files: map[string]driveprovider.File{file.ID: file}, content: make(map[string][]byte)}}
	var output bytes.Buffer
	if err := fullScenario(context.Background(), client, driveprovider.File{ID: "generated-folder"}, file, "test-intent", &output); err != nil {
		t.Fatal(err)
	}
	if client.reads != 2 || !client.files["generated"].Trashed || !client.files["resumed-generated"].Trashed {
		t.Fatal("verified readback lifecycle incomplete")
	}
}
