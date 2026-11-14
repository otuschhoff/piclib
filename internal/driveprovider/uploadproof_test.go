package driveprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestConditionalUploadProofRejectsStalePendingCompletion(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		ignoreStale bool
	}{
		{"stale rejected and fresh accepted", false},
		{"ignored completion precondition", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := blob("generated-file", []byte("generated"))
			f.HeadRevisionID, f.ETag = "revision-1", ""
			sessions := make(map[string]map[string]any)
			next, puts := 0, 0
			c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				current := `"v` + strconv.FormatInt(f.Version, 10) + `"`
				if strings.HasPrefix(r.URL.Path, "/drive/v2/files/") {
					return v2MetadataReply(f, current), nil
				}
				if strings.Contains(r.URL.Path, "/revisions/") {
					return reply(200, "generated"), nil
				}
				if r.Method == http.MethodGet {
					return metadataReply(f), nil
				}
				if strings.HasPrefix(r.URL.Path, "/upload/drive/v3/files") && r.Method == http.MethodPatch {
					if r.Header.Get("If-Match") != current {
						return reply(412, `{}`), nil
					}
					next++
					var payload map[string]any
					json.NewDecoder(r.Body).Decode(&payload)
					key := strconv.Itoa(next)
					sessions[key] = payload
					response := reply(200, "")
					response.Header.Set("Location", uploadBase+"/files?upload_id="+key)
					return response, nil
				}
				if r.Method == http.MethodPut {
					puts++
					if r.Header.Get("If-Match") != current && !tt.ignoreStale {
						return reply(412, `{}`), nil
					}
					payload := sessions[r.URL.Query().Get("upload_id")]
					f.Name = payload["name"].(string)
					f.HeadRevisionID = "revision-2"
					f.Version++
					return metadataReply(f), nil
				}
				if r.Method == http.MethodPatch {
					if r.Header.Get("If-Match") != current {
						return reply(412, `{}`), nil
					}
					var payload map[string]any
					json.NewDecoder(r.Body).Decode(&payload)
					f.Name = payload["name"].(string)
					f.Version++
					return metadataReply(f), nil
				}
				t.Fatal("unexpected proof request")
				return nil, nil
			}))
			c.verifiedV2.Store(true)
			err := c.VerifyConditionalUpload(context.Background(), f.ID)
			if tt.ignoreStale {
				kindIs(t, err, Unsupported)
				if c.ConditionalUploadsVerified() {
					t.Fatal("ignored stale upload enabled overwrites")
				}
				return
			}
			if err != nil || !c.ConditionalUploadsVerified() || puts != 2 || f.Name != "generated.bin" {
				t.Fatalf("upload proof failed: %v", err)
			}
		})
	}
}

func TestV2MetadataProofAloneCannotOverwriteContent(t *testing.T) {
	t.Parallel()
	f := blob("generated-file", []byte("generated"))
	f.HeadRevisionID, f.ETag = "revision", ""
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet {
			t.Fatal("metadata-only proof allowed content write")
		}
		if strings.HasPrefix(r.URL.Path, "/drive/v2/") {
			return v2MetadataReply(f, `"tag"`), nil
		}
		return metadataReply(f), nil
	}))
	c.verifiedV2.Store(true)
	_, err := c.Upload(context.Background(), UploadRequest{
		ID: f.ID, Name: f.Name, MIMEType: f.MIMEType, Intent: "update-intent", ETag: `"tag"`, Update: true, Content: []byte("new"),
	})
	kindIs(t, err, Conflict)
}
