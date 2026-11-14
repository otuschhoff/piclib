package driveprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestNativeV2MetadataAndAtomicDocumentCASRoutes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name                      string
		ignoreMetadata, ignoreCAS bool
	}{
		{"real stale rejected", false, false},
		{"ignored metadata tag", true, false},
		{"ignored document tag", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := []byte("generated document")
			f := blob("generated-file", data)
			f.HeadRevisionID, f.ETag = "revision-1", ""
			writes := 0
			c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				tag := `"v` + strconv.FormatInt(f.Version, 10) + `"`
				if r.Method == http.MethodGet {
					if strings.HasPrefix(r.URL.Path, "/drive/v2/files/") {
						return v2MetadataReply(f, tag), nil
					}
					if strings.Contains(r.URL.Path, "/revisions/") {
						return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data))}, nil
					}
					return metadataReply(f), nil
				}
				var update map[string]any
				if strings.HasPrefix(r.URL.Path, "/upload/drive/v2/files/") {
					if r.Method != http.MethodPut {
						t.Fatal("native v2 upload requires documented PUT, not PATCH")
					}
					if r.Header.Get("If-Match") != tag && !tt.ignoreCAS {
						return reply(412, `{}`), nil
					}
					_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
					if err != nil {
						t.Fatal(err)
					}
					reader := multipart.NewReader(r.Body, params["boundary"])
					metadata, err := reader.NextPart()
					if err != nil {
						t.Fatal(err)
					}
					if json.NewDecoder(metadata).Decode(&update) != nil {
						t.Fatal("invalid atomic metadata part")
					}
					payload, err := reader.NextPart()
					if err != nil {
						t.Fatal(err)
					}
					next, err := io.ReadAll(payload)
					if err != nil {
						t.Fatal(err)
					}
					if r.ContentLength <= int64(len(next)) {
						t.Fatal("atomic multipart content length not set")
					}
					data = next
					old := f
					f = blob(old.ID, data)
					f.Name, f.Version = old.Name, old.Version
					f.AppProperties = old.AppProperties
					f.HeadRevisionID = "revision-" + strconv.FormatInt(old.Version+1, 10)
				} else {
					if r.Method != http.MethodPatch || !strings.HasPrefix(r.URL.Path, "/drive/v2/files/") {
						t.Fatal("conditional metadata escaped native v2 route")
					}
					if r.Header.Get("If-Match") != tag && !tt.ignoreMetadata {
						return reply(412, `{}`), nil
					}
					json.NewDecoder(r.Body).Decode(&update)
				}
				if name, ok := update["title"].(string); ok {
					f.Name = name
				}
				if labels, ok := update["labels"].(map[string]any); ok {
					f.Trashed = labels["trashed"].(bool)
				}
				if properties, ok := update["properties"].([]any); ok {
					property := properties[0].(map[string]any)
					if property["visibility"] != "PRIVATE" {
						t.Fatal("operation intent became public property")
					}
					f.AppProperties = map[string]string{OperationKey: property["value"].(string)}
				}
				f.Version++
				writes++
				return reply(200, `{"id":"generated-file"}`), nil
			}))
			ctx := context.Background()
			err := c.VerifyNativeV2ConditionalMutations(ctx, f.ID)
			if tt.ignoreMetadata {
				kindIs(t, err, Unsupported)
				if c.NativeV2MetadataVerified() {
					t.Fatal("ignored stale metadata validator enabled writes")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			err = c.VerifyNativeV2DocumentCAS(ctx, f.ID)
			if tt.ignoreCAS {
				kindIs(t, err, Unsupported)
				if c.NativeV2DocumentCASVerified() {
					t.Fatal("ignored stale multipart validator enabled CAS")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.Get(ctx, f.ID)
			if err != nil || got.ETagSource != "v2-native" {
				t.Fatalf("native validator unavailable: %v", err)
			}
			got, err = c.Upload(ctx, UploadRequest{ID: f.ID, Name: f.Name, MIMEType: f.MIMEType, Content: []byte("new manifest"), Intent: "manifest-operation", ETag: got.ETag, Update: true})
			if err != nil || got.AppProperties[OperationKey] != "manifest-operation" {
				t.Fatalf("native document publication failed: %v", err)
			}
			got, err = c.Rename(ctx, f.ID, got.ETag, "renamed.bin", "rename-operation")
			if err != nil || got.Name != "renamed.bin" {
				t.Fatalf("native rename failed: %v", err)
			}
			got, err = c.Trash(ctx, f.ID, got.ETag, "trash-operation")
			if err != nil || !got.Trashed || writes < 6 {
				t.Fatalf("native reviewed trash failed: %v", err)
			}
		})
	}
}

func TestBoundedV2SnapshotSettlementNeverAcceptsWrongExpectedFence(t *testing.T) {
	t.Parallel()
	f := blob("file", []byte("data"))
	f.ETag = ""
	v2Reads := 0
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/drive/v2/") {
			v2Reads++
			view := f
			if v2Reads == 1 {
				view.Version++
			}
			return v2MetadataReply(view, `"current"`), nil
		}
		return metadataReply(f), nil
	}))
	c.nativeV2.Store(true)
	file, err := c.Get(context.Background(), f.ID)
	if err != nil || v2Reads != 2 || file.Version != f.Version {
		t.Fatalf("bounded read settlement failed: %v", err)
	}
	_, err = c.Rename(context.Background(), f.ID, `"old"`, "must-not-write", "intent")
	kindIs(t, err, Conflict)
}
