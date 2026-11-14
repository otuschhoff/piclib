package driveprovider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDownloadRevisionSnapshotAndHashProof(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		change  func(*File)
		content string
		status  int
		want    ErrorKind
	}{
		{"immutable success without etag", nil, "good", 200, ""},
		{"head changed", func(f *File) { f.HeadRevisionID = "other-revision" }, "good", 200, Conflict},
		{"version changed", func(f *File) { f.Version++ }, "good", 200, Conflict},
		{"metadata rename changed", func(f *File) { f.Name = "remote-change.bin" }, "good", 200, Conflict},
		{"parent changed", func(f *File) { f.Parents = []string{"other-folder"} }, "good", 200, Conflict},
		{"trash changed", func(f *File) { f.Trashed = true }, "good", 200, Conflict},
		{"app intent changed", func(f *File) { f.AppProperties = map[string]string{OperationKey: "other"} }, "good", 200, Conflict},
		{"wrong bytes", nil, "evil", 200, Integrity},
		{"overflow bytes", nil, "good-extra", 200, Integrity},
		{"expired revision", nil, "not returned", 404, NotFound},
		{"unpinned revision forbidden", nil, "not returned", 403, Auth},
	} {
		t.Run(tt.name, func(t *testing.T) {
			expected := blob("file", []byte("good"))
			expected.ETag, expected.HeadRevisionID = "", "immutable-revision"
			gets, media := 0, 0
			c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "/revisions/") {
					media++
					if r.URL.Path != "/drive/v3/files/file/revisions/immutable-revision" || r.URL.Query().Get("alt") != "media" || r.Header.Get("If-Match") != "" {
						t.Fatal("revision download not bound to immutable identity")
					}
					return reply(tt.status, tt.content), nil
				}
				gets++
				f := expected
				if gets == 2 && tt.change != nil {
					tt.change(&f)
				}
				return metadataReply(f), nil
			}))
			data, after, err := c.DownloadRevision(context.Background(), expected, 4)
			if tt.want == "" {
				if err != nil || string(data) != "good" || after.HeadRevisionID != "immutable-revision" || gets != 2 {
					t.Fatalf("immutable proof failed: %v", err)
				}
			} else {
				kindIs(t, err, tt.want)
				if data != nil {
					t.Fatal("unverified bytes returned")
				}
			}
			if media != 1 {
				t.Fatal("used unbound live-file fallback")
			}
		})
	}
}

func TestDownloadRevisionRejectsStaleSnapshotBeforeMedia(t *testing.T) {
	t.Parallel()
	expected := blob("file", []byte("good"))
	expected.HeadRevisionID = "revision"
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/revisions/") {
			t.Fatal("download started despite stale metadata")
		}
		changed := expected
		changed.Version++
		return metadataReply(changed), nil
	}))
	_, _, err := c.DownloadRevision(context.Background(), expected, 4)
	kindIs(t, err, Conflict)
}

func TestDownloadPrefersImmutableRevisionEvenWithETag(t *testing.T) {
	t.Parallel()
	f := blob("file", []byte("good"))
	f.HeadRevisionID = "immutable-head"
	revisions := 0
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("alt") == "media" {
			if !strings.HasSuffix(r.URL.Path, "/revisions/immutable-head") {
				t.Fatal("download used mutable live-file endpoint despite immutable head")
			}
			revisions++
			return reply(200, "good"), nil
		}
		return metadataReply(f), nil
	}))
	data, _, err := c.Download(context.Background(), f.ID, f.ETag, 4)
	if err != nil || string(data) != "good" || revisions != 1 {
		t.Fatalf("immutable preferred path failed: %v", err)
	}
}

func TestStageReplacementPreservesOriginalAndUsesNewStableID(t *testing.T) {
	t.Parallel()
	original := blob("original", []byte("old"))
	original.HeadRevisionID = "old-revision"
	newData := []byte("staged")
	newFile := blob("new-stable-id", newData)
	newFile.HeadRevisionID = "new-revision"
	newFile.Name = "staged.bin"
	newFile.AppProperties = map[string]string{OperationKey: "replacement-intent"}
	originalReads, puts := 0, 0
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/original"):
			originalReads++
			return metadataReply(original), nil
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/folder"):
			f := blob("folder", nil)
			f.MIMEType = FolderMIME
			return metadataReply(f), nil
		case r.Method == http.MethodPost:
			if r.URL.Query().Get("keepRevisionForever") != "true" {
				t.Fatal("new immutable revision not pinned at creation")
			}
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["id"] != "new-stable-id" {
				t.Fatal("staging reused original ID")
			}
			response := reply(200, "")
			response.Header.Set("Location", uploadBase+"/files?upload_id=private")
			return response, nil
		case r.Method == http.MethodPut:
			puts++
			data, _ := io.ReadAll(r.Body)
			if string(data) != "staged" {
				t.Fatal("staging bytes mismatch")
			}
			return reply(200, `{}`), nil
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/new-stable-id"):
			return metadataReply(newFile), nil
		default:
			t.Fatalf("unsafe staging request %s %s", r.Method, r.URL.Path)
			return nil, nil
		}
	}))
	staged, err := c.StageReplacement(context.Background(), original, UploadRequest{
		ID: "new-stable-id", ParentID: "folder", Name: "staged.bin", MIMEType: "application/octet-stream",
		Content: newData, Intent: "replacement-intent",
	})
	if err != nil || staged.ID == original.ID || originalReads != 2 || puts != 1 {
		t.Fatalf("stage proof failed: %v", err)
	}
	_, err = c.StageReplacement(context.Background(), original, UploadRequest{ID: original.ID, ParentID: "folder"})
	kindIs(t, err, Conflict)
}
