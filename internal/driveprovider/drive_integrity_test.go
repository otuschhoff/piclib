package driveprovider

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestUploadIntegrityReportsOnlyStaticFailedFence(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		change func(*File)
		want   string
	}{
		{"id", func(f *File) { f.ID = "different" }, "get-metadata-id"},
		{"ownership", func(f *File) { f.OwnedByMe = false }, "created-ownership"},
		{"intent", func(f *File) { f.AppProperties[OperationKey] = "secret-canary" }, "created-intent"},
		{"size", func(f *File) { f.Size++ }, "upload-size"},
		{"missing hash", func(f *File) { f.MD5Checksum = "" }, "upload-hash-missing"},
		{"wrong hash", func(f *File) { f.MD5Checksum = strings.Repeat("0", 32) }, "upload-hash"},
		{"name", func(f *File) { f.Name = "secret-canary" }, "upload-name"},
		{"mime", func(f *File) { f.MIMEType = "image/jpeg" }, "upload-mime"},
		{"trashed", func(f *File) { f.Trashed = true }, "upload-trashed"},
		{"parents", func(f *File) { f.Parents = []string{"secret-canary"} }, "upload-parents"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content := []byte("payload")
			file := blob("generated", content)
			tt.change(&file)
			client := testClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
				return metadataReply(file), nil
			}))
			_, err := client.verifyUpload(context.Background(), UploadRequest{
				ID: "generated", ParentID: "folder", Name: "generated.bin",
				MIMEType: "application/octet-stream", Intent: "create-intent", Content: content,
			})
			var classified *Error
			if !errors.As(err, &classified) || classified.Kind != Integrity || !strings.HasSuffix(classified.Operation, tt.want) {
				t.Fatalf("wrong integrity diagnostic: %v", err)
			}
			if strings.Contains(classified.Operation+err.Error(), "canary") {
				t.Fatal("remote metadata leaked through diagnostic")
			}
		})
	}
}
