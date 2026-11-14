package driveprovider

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, transport http.RoundTripper) *Client {
	t.Helper()
	o, err := NewOAuth(testConfig(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(&Session{oauth: o, access: "memory-only-access", expires: time.Now().Add(time.Hour)}, &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func blob(id string, data []byte) File {
	sum := md5.Sum(data)
	return File{
		ID: id, Name: "generated.bin", MIMEType: "application/octet-stream", Size: int64(len(data)),
		MD5Checksum: hex.EncodeToString(sum[:]), Version: 1, OwnedByMe: true,
		Parents: []string{"folder"}, ETag: `"v1"`, Capabilities: Capabilities{CanDownload: true, CanEdit: true, CanTrash: true},
		AppProperties: map[string]string{OperationKey: "create-intent"},
	}
}

func metadataReply(f File) *http.Response {
	b, _ := json.Marshal(f)
	r := reply(200, string(b))
	if f.ETag != "" {
		r.Header.Set("ETag", f.ETag)
	}
	return r
}

func TestClientDisposableLifecycleHTTP(t *testing.T) {
	t.Parallel()
	files := make(map[string]File)
	contents := make(map[string][]byte)
	var pending map[string]any
	var pendingID string
	nextID := 0
	patches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer memory-only-access" {
			t.Error("authorization missing")
		}
		write := func(f File) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", f.ETag)
			json.NewEncoder(w).Encode(f)
		}
		switch {
		case r.URL.Path == "/drive/v3/about":
			fmt.Fprint(w, `{"user":{"permissionId":"permission123","emailAddress":"person@example.com","displayName":"Test Person"}}`)
		case r.URL.Path == "/drive/v3/files/generateIds":
			nextID++
			fmt.Fprintf(w, `{"ids":["generated%d"]}`, nextID)
		case r.URL.Path == "/drive/v3/files" && r.Method == http.MethodPost:
			var m map[string]any
			json.NewDecoder(r.Body).Decode(&m)
			id := m["id"].(string)
			f := File{ID: id, Name: m["name"].(string), MIMEType: FolderMIME, OwnedByMe: true, Version: 1, ETag: `"v1"`,
				Capabilities: Capabilities{CanEdit: true, CanTrash: true}, AppProperties: map[string]string{OperationKey: m["appProperties"].(map[string]any)[OperationKey].(string)}}
			files[id] = f
			write(f)
		case r.URL.Path == "/drive/v3/files" && r.Method == http.MethodGet:
			if r.URL.Query().Get("corpora") != "user" || r.URL.Query().Get("includeItemsFromAllDrives") != "false" {
				t.Error("shared-drive listing not disabled")
			}
			children := []File{}
			for _, f := range files {
				if len(f.Parents) != 0 && !f.Trashed {
					children = append(children, f)
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"files": children, "incompleteSearch": false})
		case strings.HasPrefix(r.URL.Path, "/upload/drive/v3/files"):
			if r.Method == http.MethodPost || r.Method == http.MethodPatch {
				json.NewDecoder(r.Body).Decode(&pending)
				if r.Method == http.MethodPatch {
					pendingID = strings.TrimPrefix(r.URL.Path, "/upload/drive/v3/files/")
					if r.Header.Get("If-Match") != files[pendingID].ETag {
						w.WriteHeader(412)
						return
					}
				} else {
					pendingID = pending["id"].(string)
				}
				w.Header().Set("Location", uploadBase+"/files?uploadType=resumable&upload_id=private-capability")
				w.WriteHeader(200)
				return
			}
			if r.Method != http.MethodPut || r.URL.Query().Get("upload_id") != "private-capability" {
				t.Error("invalid resumable request")
			}
			data, _ := io.ReadAll(r.Body)
			contents[pendingID] = data
			f := blob(pendingID, data)
			f.Name, f.MIMEType = pending["name"].(string), pending["mimeType"].(string)
			if previous, ok := files[pendingID]; ok {
				f.Version = previous.Version + 1
				f.ETag = fmt.Sprintf(`"v%d"`, f.Version)
				f.Parents = previous.Parents
			} else {
				parent := pending["parents"].([]any)[0].(string)
				f.Parents = []string{parent}
			}
			f.AppProperties = map[string]string{OperationKey: pending["appProperties"].(map[string]any)[OperationKey].(string)}
			files[pendingID] = f
			write(f)
		case strings.HasPrefix(r.URL.Path, "/drive/v3/files/"):
			id := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
			f, ok := files[id]
			if !ok {
				w.WriteHeader(404)
				return
			}
			if r.URL.Query().Get("alt") == "media" {
				if r.Header.Get("If-Match") != f.ETag {
					w.WriteHeader(412)
					return
				}
				w.Header().Set("ETag", f.ETag)
				w.Write(contents[id])
				return
			}
			if r.Method == http.MethodPatch {
				patches++
				if r.Header.Get("If-Match") != f.ETag {
					w.WriteHeader(412)
					return
				}
				var m map[string]any
				json.NewDecoder(r.Body).Decode(&m)
				if name, ok := m["name"].(string); ok {
					f.Name = name
				}
				if trashed, ok := m["trashed"].(bool); ok {
					f.Trashed = trashed
				}
				f.AppProperties = map[string]string{OperationKey: m["appProperties"].(map[string]any)[OperationKey].(string)}
				f.Version++
				f.ETag = fmt.Sprintf(`"v%d"`, f.Version)
				files[id] = f
			}
			write(f)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	baseTransport := server.Client().Transport
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "www.googleapis.com" {
			t.Fatal("production endpoint escaped allowlist")
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("unbounded Drive request")
		}
		clone := r.Clone(r.Context())
		clone.URL.Scheme, clone.URL.Host = target.Scheme, target.Host
		return baseTransport.RoundTrip(clone)
	}))
	ctx := context.Background()
	identity, err := c.Identity(ctx)
	if err != nil || identity.PermissionID != "permission123" {
		t.Fatalf("identity: %v", err)
	}
	id, err := c.GenerateID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := c.CreateFolder(ctx, id, "Piclib disposable", "", "folder-intent")
	if err != nil || folder.MIMEType != FolderMIME {
		t.Fatalf("folder create: %v", err)
	}
	fileID, _ := c.GenerateID(ctx)
	content := []byte("only generated data")
	persisted := false
	file, err := c.Upload(ctx, UploadRequest{
		ID: fileID, ParentID: folder.ID, Name: "generated.bin", MIMEType: "application/octet-stream",
		Content: content, Intent: "create-intent", PersistSession: func(location string) error {
			persisted = validUploadURL(location)
			return nil
		},
	})
	if err != nil || !persisted {
		t.Fatalf("resumable create: %v", err)
	}
	listed, err := c.ListAll(ctx, folder.ID)
	if err != nil || len(listed) != 1 || listed[0].ID != file.ID {
		t.Fatalf("listing: %v", err)
	}
	data, _, err := c.Download(ctx, file.ID, file.ETag, int64(len(content)))
	if err != nil || !bytes.Equal(data, content) {
		t.Fatalf("download: %v", err)
	}
	content = []byte("updated generated data")
	file, err = c.Upload(ctx, UploadRequest{
		ID: file.ID, ParentID: folder.ID, Name: file.Name, MIMEType: file.MIMEType,
		Content: content, Intent: "update-intent", Update: true, ETag: file.ETag,
	})
	if err != nil || file.Version != 2 {
		t.Fatalf("conditional update: %v", err)
	}
	stale := file.ETag
	file, err = c.Rename(ctx, file.ID, file.ETag, "renamed.bin", "rename-intent")
	if err != nil || file.Name != "renamed.bin" {
		t.Fatalf("rename: %v", err)
	}
	_, err = c.Rename(ctx, file.ID, stale, "stale.bin", "stale-intent")
	kindIs(t, err, Conflict)
	file, err = c.Trash(ctx, file.ID, file.ETag, "trash-intent")
	if err != nil || !file.Trashed || patches != 2 {
		t.Fatalf("conditional trash/stale protection: %v", err)
	}
}

func TestClientListAllFailsClosed(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		body func(int) string
		kind ErrorKind
	}{
		{"incomplete", func(int) string { return `{"incompleteSearch":true,"files":[{"id":"a"}]}` }, Incomplete},
		{"duplicate ID", func(int) string { return `{"nextPageToken":"next","files":[{"id":"a","mimeType":"image/jpeg"}]}` }, Incomplete},
		{"token cycle", func(int) string { return `{"nextPageToken":"next","files":[]}` }, Incomplete},
		{"shared drive", func(int) string { return `{"files":[{"id":"a","driveId":"shared"}]}` }, Unsupported},
		{"shortcut", func(int) string { return `{"files":[{"id":"a","mimeType":"application/vnd.google-apps.shortcut"}]}` }, Unsupported},
		{"native doc", func(int) string { return `{"files":[{"id":"a","mimeType":"application/vnd.google-apps.document"}]}` }, Unsupported},
		{"malformed", func(int) string { return `raw private provider response` }, Incomplete},
		{"page bound", func(n int) string { return `{"files":[],"nextPageToken":"page` + strconv.Itoa(n) + `"}` }, Incomplete},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls == 2 && r.URL.Query().Get("pageToken") != "next" && tt.name != "page bound" {
					t.Error("page token not propagated")
				}
				return reply(200, tt.body(calls)), nil
			}))
			files, err := c.ListAll(context.Background(), "parent")
			kindIs(t, err, tt.kind)
			if files != nil || calls > 100 {
				t.Fatal("partial or unbounded inventory")
			}
		})
	}
	t.Run("success", func(t *testing.T) {
		calls := 0
		c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return reply(200, `{"nextPageToken":"next","files":[{"id":"a","mimeType":"image/jpeg"}]}`), nil
			}
			if r.URL.Query().Get("pageToken") != "next" {
				t.Fatal("missing pagination")
			}
			return reply(200, `{"files":[{"id":"b","mimeType":"image/jpeg"}]}`), nil
		}))
		files, err := c.ListAll(context.Background(), "parent")
		if err != nil || len(files) != 2 || calls != 2 {
			t.Fatalf("complete listing failed: %v", err)
		}
	})
}

func TestClientDownloadIntegrityAndConditions(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		mutate  func(*File)
		content string
		status  int
		kind    ErrorKind
	}{
		{"hash mismatch", func(*File) {}, "bad", 200, Integrity},
		{"oversize", func(*File) {}, "good-too-long", 200, Integrity},
		{"missing etag", func(f *File) { f.ETag = "" }, "good", 200, Conflict},
		{"missing hash", func(f *File) { f.MD5Checksum = "" }, "good", 200, Unsupported},
		{"too big", func(f *File) { f.Size = MaxContentBytes + 1 }, "good", 200, Unsupported},
		{"remote conflict", func(*File) {}, "good", 412, Conflict},
		{"remote not found", func(*File) {}, "good", 404, NotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := blob("file", []byte("good"))
			tt.mutate(&f)
			c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("alt") == "media" {
					if r.Header.Get("If-Match") != `"v1"` {
						t.Error("download missing If-Match")
					}
					return reply(tt.status, tt.content), nil
				}
				return metadataReply(f), nil
			}))
			b, _, err := c.Download(context.Background(), "file", `"v1"`, 100)
			kindIs(t, err, tt.kind)
			if b != nil {
				t.Fatal("returned unverified bytes")
			}
		})
	}
	t.Run("ignored conditional detected by readback", func(t *testing.T) {
		f := blob("file", []byte("good"))
		gets := 0
		c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("alt") == "media" {
				return reply(200, "good"), nil
			}
			gets++
			if gets == 2 {
				f.Version++
			}
			return metadataReply(f), nil
		}))
		_, _, err := c.Download(context.Background(), "file", `"v1"`, 100)
		kindIs(t, err, Conflict)
	})
}

func TestClientConditionalMutationAndErrorSafety(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		status int
		body   string
		kind   ErrorKind
	}{
		{"precondition failed", 412, "token-secret", Conflict},
		{"conflict", 409, "token-secret", Conflict},
		{"auth", 401, "token-secret", Auth},
		{"permission", 403, `{"error":{"message":"token-secret"}}`, Auth},
		{"quota reason", 403, `{"error":{"errors":[{"reason":"rateLimitExceeded"}],"message":"token-secret"}}`, Quota},
		{"quota status", 429, "token-secret", Quota},
		{"missing", 404, "token-secret", NotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			patches := 0
			c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					return metadataReply(blob("file", nil)), nil
				}
				patches++
				if r.Header.Get("If-Match") != `"v1"` {
					t.Error("mutation missing If-Match")
				}
				response := reply(tt.status, tt.body)
				response.Header.Set("Retry-After", "9999999999")
				return response, nil
			}))
			_, err := c.Rename(context.Background(), "file", `"v1"`, "renamed", "intent")
			kindIs(t, err, tt.kind)
			if strings.Contains(err.Error(), "token-secret") || err.(*Error).RetryAfter != 2*time.Minute || patches != 1 {
				t.Fatal("unsafe error/retry handling")
			}
		})
	}
	t.Run("missing precondition makes no requests", func(t *testing.T) {
		c := testClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("unconditional mutation attempted")
			return nil, nil
		}))
		_, err := c.Trash(context.Background(), "file", "", "intent")
		kindIs(t, err, Conflict)
	})
}

func TestStrongETagValidation(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, value string
		ok          bool
	}{
		{"strong", `"opaque-token"`, true},
		{"empty", "", false},
		{"weak", `W/"token"`, false},
		{"wildcard", "*", false},
		{"multiple", `"one","two"`, false},
		{"header injection", "\"a\r\nInjected: true\"", false},
		{"unquoted", "version-1", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if validETag(tt.value) != tt.ok {
				t.Fatal("incorrect ETag validation")
			}
		})
	}
}

func TestClientVerifyConditionalMutationsUsesActualProvider412(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		status int
		want   ErrorKind
	}{
		{"actual rejection", 412, ""},
		{"ignored header", 200, Unsupported},
		{"permission error is not proof", 403, Auth},
		{"generic conflict is not proof", 409, Conflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			patches := 0
			c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					return metadataReply(blob("file", nil)), nil
				}
				patches++
				if r.Method != http.MethodPatch || !validETag(r.Header.Get("If-Match")) || r.Header.Get("If-Match") == `"v1"` {
					t.Fatal("did not send deliberately stale provider precondition")
				}
				var payload map[string]string
				json.NewDecoder(r.Body).Decode(&payload)
				if payload["name"] != "generated.bin" || len(payload) != 1 {
					t.Fatal("probe changed generated data")
				}
				return reply(tt.status, `{}`), nil
			}))
			err := c.VerifyConditionalMutations(context.Background(), "file")
			if tt.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				kindIs(t, err, tt.want)
			}
			if patches != 1 {
				t.Fatal("local preflight was mistaken for provider proof")
			}
		})
	}
}

func TestClientUploadPartialChunkCheckpoint(t *testing.T) {
	t.Parallel()
	persisted, puts := false, 0
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			f := blob("folder", nil)
			f.MIMEType = FolderMIME
			return metadataReply(f), nil
		}
		if r.Method == http.MethodPost {
			response := reply(200, "")
			response.Header.Set("Location", uploadBase+"/files?upload_id=private-capability")
			return response, nil
		}
		puts++
		if !persisted {
			t.Fatal("payload sent before resumable capability checkpoint")
		}
		data, _ := io.ReadAll(r.Body)
		if len(data) != 256<<10 || r.Header.Get("Content-Range") != "bytes 0-262143/524288" {
			t.Fatal("incorrect bounded partial chunk")
		}
		return reply(308, ""), nil
	}))
	_, err := c.Upload(context.Background(), UploadRequest{
		ID: "file", ParentID: "folder", Name: "generated.bin", MIMEType: "application/octet-stream",
		Content: make([]byte, 512<<10), Intent: "partial-intent", ChunkBytes: 256 << 10,
		PersistSession: func(location string) error { persisted = validUploadURL(location); return nil },
	})
	kindIs(t, err, Incomplete)
	if err.(*Error).Status != 308 || puts != 1 {
		t.Fatal("partial upload not stopped at expected checkpoint")
	}
}

func TestClientResumableOffsetAndSessionAllowlist(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, location string
	}{
		{"unofficial host", "https://evil.example/upload/drive/v3/files?upload_id=secret"},
		{"wrong path", "https://www.googleapis.com/other?upload_id=secret"},
		{"plaintext", "http://www.googleapis.com/upload/drive/v3/files?upload_id=secret"},
		{"userinfo", "https://secret@www.googleapis.com/upload/drive/v3/files?upload_id=secret"},
		{"custom port", "https://www.googleapis.com:443/upload/drive/v3/files?upload_id=secret"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if validUploadURL(tt.location) {
				t.Fatal("unsafe resumable capability accepted")
			}
		})
	}
	content := []byte("generated")
	putCalls := 0
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			f := blob("folder", nil)
			f.MIMEType = FolderMIME
			if strings.Contains(r.URL.Path, "/file") && !strings.HasSuffix(r.URL.Path, "/folder") {
				f = blob("file", content)
				f.Parents = []string{"folder"}
			}
			return metadataReply(f), nil
		}
		putCalls++
		if putCalls == 1 {
			if r.Header.Get("Content-Range") != "bytes */9" {
				t.Error("missing resumable status probe")
			}
			resp := reply(308, "")
			resp.Header.Set("Range", "bytes=0-2")
			return resp, nil
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != "erated" || r.Header.Get("Content-Range") != "bytes 3-8/9" {
			t.Error("incorrect resumed offset/payload")
		}
		return reply(200, `{}`), nil
	}))
	f, err := c.Upload(context.Background(), UploadRequest{
		ID: "file", ParentID: "folder", Name: "generated.bin", MIMEType: "application/octet-stream",
		Intent: "create-intent", Content: content, SessionURL: uploadBase + "/files?upload_id=capability",
	})
	if err != nil || f.ID != "file" || putCalls != 2 {
		t.Fatalf("resume failed: %v", err)
	}
}

func TestClientTransportAndResponseBounds(t *testing.T) {
	t.Parallel()
	t.Run("transport error redacted", func(t *testing.T) {
		c := testClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("private upload URL and token-secret")
		}))
		_, err := c.Get(context.Background(), "file")
		kindIs(t, err, Transport)
		if strings.Contains(err.Error(), "token-secret") {
			t.Fatal("transport error leaked")
		}
	})
	t.Run("response bounded", func(t *testing.T) {
		c := testClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
			return reply(200, strings.Repeat("x", responseLimit+1)), nil
		}))
		_, err := c.Get(context.Background(), "file")
		kindIs(t, err, Incomplete)
	})
	t.Run("no credential redirects", func(t *testing.T) {
		calls := 0
		c := testClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			resp := reply(302, "")
			resp.Header.Set("Location", "https://evil.example/steal")
			return resp, nil
		}))
		_, err := c.Get(context.Background(), "file")
		kindIs(t, err, Transport)
		if calls != 1 {
			t.Fatal("followed redirect")
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := c.Get(ctx, "file")
		kindIs(t, err, Transport)
	})
}
