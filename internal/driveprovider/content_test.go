package driveprovider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestBoundedContentExactAllocationAndOverflow(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, content string
		size          int64
		ok            bool
	}{
		{"exact", "abc", 3, true},
		{"empty", "", 0, true},
		{"truncated", "ab", 3, false},
		{"overflow", "abcd", 3, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := boundedContent(strings.NewReader(tt.content), tt.size, 3)
			if (err == nil) != tt.ok {
				t.Fatalf("bounded read = %v", err)
			}
			if tt.ok && (len(data) != int(tt.size) || cap(data) != len(data)) {
				t.Fatal("payload exposed growable capacity")
			}
			if !tt.ok && data != nil {
				t.Fatal("failed proof returned bytes")
			}
		})
	}
}

func TestOrdinaryRAWSize40MiBChunkedUploadAndImmutableDownload(t *testing.T) {
	const rawBytes = 40 << 20
	if MaxContentBytes < 128<<20 {
		t.Fatal("provider cap excludes ordinary RAW files")
	}
	content := bytes.Repeat([]byte{0x4f, 0x52, 0x46, 0x00}, rawBytes/4)
	f := blob("generated-orf-size", content)
	f.Name, f.HeadRevisionID, f.ETag = "generated-size.ORF", "immutable-raw-head", ""
	f.AppProperties = map[string]string{OperationKey: "raw-size-intent"}
	sha := sha256.Sum256(content)
	f.SHA256Checksum = hex.EncodeToString(sha[:])
	chunks, acknowledged := 0, 0
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/folder"):
			folder := blob("folder", nil)
			folder.MIMEType = FolderMIME
			return metadataReply(folder), nil
		case r.Method == http.MethodPost:
			if r.Header.Get("X-Upload-Content-Length") != strconv.Itoa(rawBytes) {
				t.Fatal("RAW length truncated")
			}
			response := reply(200, "")
			response.Header.Set("Location", uploadBase+"/files?upload_id=raw-size-capability")
			return response, nil
		case r.Method == http.MethodPut:
			chunks++
			n, err := io.Copy(io.Discard, r.Body)
			if err != nil || n > UploadChunkBytes || r.ContentLength != n {
				t.Fatal("upload did not stream bounded zero-copy chunks")
			}
			start := acknowledged
			acknowledged += int(n)
			expectedRange := "bytes " + strconv.Itoa(start) + "-" + strconv.Itoa(acknowledged-1) + "/" + strconv.Itoa(rawBytes)
			if r.Header.Get("Content-Range") != expectedRange {
				t.Fatal("RAW chunk range mismatch")
			}
			if acknowledged < rawBytes {
				response := reply(308, "")
				response.Header.Set("Range", "bytes=0-"+strconv.Itoa(acknowledged-1))
				return response, nil
			}
			return reply(200, `{}`), nil
		case strings.HasSuffix(r.URL.Path, "/revisions/immutable-raw-head"):
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(content))}, nil
		default:
			return metadataReply(f), nil
		}
	}))
	uploaded, err := c.Upload(context.Background(), UploadRequest{
		ID: f.ID, ParentID: "folder", Name: f.Name, MIMEType: f.MIMEType, Intent: "raw-size-intent", Content: content,
	})
	if err != nil || chunks != rawBytes/UploadChunkBytes || uploaded.Size != rawBytes {
		t.Fatalf("ordinary RAW-size upload failed: %v", err)
	}
	downloaded, metadata, err := c.Download(context.Background(), f.ID, "", MaxContentBytes)
	if err != nil || metadata.Size != rawBytes || !bytes.Equal(downloaded, content) {
		t.Fatalf("ordinary RAW-size download failed: %v", err)
	}
	if cap(downloaded) != rawBytes {
		t.Fatal("download retains excess growable capacity")
	}
}

func TestTransferAdmissionWaitHonorsCancellation(t *testing.T) {
	t.Parallel()
	c := testClient(t, http.DefaultTransport)
	release, err := c.acquireTransfer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.acquireTransfer(ctx)
	kindIs(t, err, Transport)
	release()
	release, err = c.acquireTransfer(context.Background())
	if err != nil {
		t.Fatal("transfer admission leaked")
	}
	release()
}

func TestResumableUploadRecoversTransientChunkFailure(t *testing.T) {
	t.Parallel()
	total := 2 * UploadChunkBytes
	content := bytes.Repeat([]byte{0xab}, total)
	f := blob("resumable-recover-id", content)
	f.Name = "photo.jpg"
	f.AppProperties = map[string]string{OperationKey: "recover-intent"}
	sha := sha256.Sum256(content)
	f.SHA256Checksum = hex.EncodeToString(sha[:])

	acknowledged := 0
	failedOnce := false
	statusProbes := 0
	postCalls := 0
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/folder"):
			folder := blob("folder", nil)
			folder.MIMEType = FolderMIME
			return metadataReply(folder), nil
		case r.Method == http.MethodPost:
			postCalls++
			response := reply(200, "")
			response.Header.Set("Location", uploadBase+"/files?upload_id=recover-cap")
			return response, nil
		case r.Method == http.MethodPut:
			cr := r.Header.Get("Content-Range")
			if cr == "bytes */"+strconv.Itoa(total) {
				statusProbes++
				response := reply(308, "")
				response.Header.Set("Range", "bytes=0-"+strconv.Itoa(acknowledged-1))
				return response, nil
			}
			if acknowledged == UploadChunkBytes && !failedOnce {
				failedOnce = true
				return reply(503, `{"error":{"code":503}}`), nil
			}
			n, err := io.Copy(io.Discard, r.Body)
			if err != nil {
				return nil, err
			}
			acknowledged += int(n)
			if acknowledged < total {
				response := reply(308, "")
				response.Header.Set("Range", "bytes=0-"+strconv.Itoa(acknowledged-1))
				return response, nil
			}
			return reply(200, `{}`), nil
		default:
			return metadataReply(f), nil
		}
	}))
	uploaded, err := c.Upload(context.Background(), UploadRequest{
		ID: f.ID, ParentID: "folder", Name: f.Name, MIMEType: f.MIMEType, Intent: "recover-intent", Content: content,
	})
	if err != nil {
		t.Fatalf("expected transient chunk failure to recover, got: %v", err)
	}
	if uploaded.Size != int64(total) || postCalls != 1 || statusProbes != 1 {
		t.Fatalf("unexpected recovery stats: size=%d postCalls=%d statusProbes=%d", uploaded.Size, postCalls, statusProbes)
	}
}

func TestGenerateIDBatchesAndReusesPool(t *testing.T) {
	t.Parallel()
	calls := 0
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/drive/v3/files/generateIds" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		return reply(200, `{"ids":["id-a","id-b","id-c"]}`), nil
	}))
	got := map[string]bool{}
	for range 3 {
		id, err := c.GenerateID(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got[id] = true
	}
	if calls != 1 || len(got) != 3 {
		t.Fatalf("expected 1 batched generateIds call for 3 unique IDs, got calls=%d unique=%d", calls, len(got))
	}
}
