package main

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

type fakeStagedClient struct {
	fakeScenarioClient
	next int
}

func (f *fakeStagedClient) GenerateID(context.Context) (string, error) {
	f.next++
	return "new-generated-" + strconv.Itoa(f.next), nil
}
func (f *fakeStagedClient) Get(_ context.Context, id string) (driveprovider.File, error) {
	return f.files[id], nil
}
func (f *fakeStagedClient) Rename(context.Context, string, string, string, string) (driveprovider.File, error) {
	return driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Conflict}
}
func (f *fakeStagedClient) Trash(context.Context, string, string, string) (driveprovider.File, error) {
	return driveprovider.File{}, &driveprovider.Error{Kind: driveprovider.Conflict}
}
func (f *fakeStagedClient) DownloadRevision(_ context.Context, expected driveprovider.File, _ int64) ([]byte, driveprovider.File, error) {
	return f.content[expected.ID], f.files[expected.ID], nil
}
func (f *fakeStagedClient) StageReplacement(ctx context.Context, _ driveprovider.File, r driveprovider.UploadRequest) (driveprovider.File, error) {
	return f.Upload(ctx, r)
}

func TestStagedScenarioPreservesOriginalAndDisclosesPublicationGate(t *testing.T) {
	t.Parallel()
	original := driveprovider.File{ID: "original", Name: "generated.bin", MIMEType: "application/octet-stream", Version: 1, HeadRevisionID: "revision-original"}
	client := &fakeStagedClient{fakeScenarioClient: fakeScenarioClient{files: map[string]driveprovider.File{original.ID: original}, content: make(map[string][]byte)}}
	var output bytes.Buffer
	if err := stagedScenario(context.Background(), client, driveprovider.File{ID: "generated-folder"}, original, "live-intent", &output); err != nil {
		t.Fatal(err)
	}
	if client.files["original"].Version != 1 || client.files["original"].Name != original.Name || len(client.files) != 3 {
		t.Fatal("original overwritten or stable IDs collapsed")
	}
	if !strings.Contains(output.String(), "STAGED-ONLY") || !strings.Contains(output.String(), "no overwrite/rename/trash or manifest publication claimed") || strings.Contains(output.String(), "private-capability") {
		t.Fatal("staging limitations hidden or capability leaked")
	}
}
