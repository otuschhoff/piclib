package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func TestRunRequiresExplicitOptIn(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"no flags", nil},
		{"no confirmation", []string{"--live", "--oauth-config", "nonexistent"}},
		{"no live", []string{"--confirm-create-disposable-folder", "--oauth-config", "nonexistent"}},
		{"no config", []string{"--live", "--confirm-create-disposable-folder"}},
		{"unexpected argument", []string{"--live", "--confirm-create-disposable-folder", "--oauth-config", "nonexistent", "extra"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := run(context.Background(), tt.args, &out, &errOut)
			if err == nil || !strings.Contains(err.Error(), "requires") || out.Len() != 0 {
				t.Fatalf("missing opt-in accepted: %v", err)
			}
		})
	}
}

type fakeScenarioClient struct {
	files      map[string]driveprovider.File
	content    map[string][]byte
	probeError error
	uploads    int
}

func (f *fakeScenarioClient) Get(_ context.Context, id string) (driveprovider.File, error) {
	return f.files[id], nil
}
func (f *fakeScenarioClient) DownloadRevision(_ context.Context, expected driveprovider.File, _ int64) ([]byte, driveprovider.File, error) {
	return f.content[expected.ID], f.files[expected.ID], nil
}

func (f *fakeScenarioClient) VerifyConditionalMutations(context.Context, string) error {
	return f.probeError
}

func (f *fakeScenarioClient) GenerateID(context.Context) (string, error) {
	return "resumed-generated", nil
}

func (f *fakeScenarioClient) Upload(_ context.Context, request driveprovider.UploadRequest) (driveprovider.File, error) {
	f.uploads++
	if request.ChunkBytes != 0 {
		request.PersistSession("private-capability-never-output")
		return driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Incomplete, Status: 308}
	}
	if request.ID == "resumed-generated" && request.SessionURL != "private-capability-never-output" {
		return driveprovider.File{}, errors.New("missing private capability")
	}
	file := driveprovider.File{ID: request.ID, Name: request.Name, MIMEType: request.MIMEType, ETag: `"updated"`}
	f.files[file.ID], f.content[file.ID] = file, request.Content
	return file, nil
}

func (f *fakeScenarioClient) Download(_ context.Context, id, _ string, _ int64) ([]byte, driveprovider.File, error) {
	return f.content[id], f.files[id], nil
}

func (f *fakeScenarioClient) Rename(_ context.Context, id, etag, name, _ string) (driveprovider.File, error) {
	file := f.files[id]
	if file.ETag != etag {
		return driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Conflict}
	}
	file.Name, file.ETag = name, `"renamed"`
	f.files[id] = file
	return file, nil
}

func (f *fakeScenarioClient) Trash(_ context.Context, id, etag, _ string) (driveprovider.File, error) {
	file := f.files[id]
	if file.ETag != etag {
		return driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Conflict}
	}
	file.Trashed = true
	f.files[id] = file
	return file, nil
}

func (f *fakeScenarioClient) ListAll(context.Context, string) ([]driveprovider.File, error) {
	files := []driveprovider.File{}
	for _, file := range f.files {
		if !file.Trashed {
			files = append(files, file)
		}
	}
	return files, nil
}

func TestFullScenarioGeneratedDataOnly(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name       string
		probeError error
	}{
		{"supported", nil},
		{"provider ignores conditions", &driveprovider.Error{Kind: driveprovider.Unsupported}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := driveprovider.File{ID: "generated", Name: "generated.bin", MIMEType: "application/octet-stream", ETag: `"initial"`}
			client := &fakeScenarioClient{files: map[string]driveprovider.File{file.ID: file}, content: make(map[string][]byte), probeError: tt.probeError}
			var output bytes.Buffer
			err := fullScenario(context.Background(), client, driveprovider.File{ID: "generated-folder"}, file, "test-intent", &output)
			if tt.probeError != nil {
				if err == nil || client.uploads != 0 || output.Len() != 0 {
					t.Fatal("failed condition probe did not block mutations")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if client.uploads != 3 || len(client.files) != 2 || !client.files["generated"].Trashed || !client.files["resumed-generated"].Trashed {
				t.Fatal("full lifecycle not completed")
			}
			if strings.Contains(output.String(), "private-capability") || !strings.Contains(output.String(), "interruption") {
				t.Fatal("unsafe or incomplete scenario report")
			}
		})
	}
}
