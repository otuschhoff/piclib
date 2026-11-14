package driveprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestUploadAuthorityRevocationStopsNextRequest(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		resume      bool
		denyInitial bool
	}{
		{name: "revoked after first payload chunk"},
		{name: "revoked after resumed status probe", resume: true},
		{name: "denied before any HTTP", denyInitial: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			revoked := tt.denyInitial
			requests, writes, probes := 0, 0, 0
			client := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if revoked {
					t.Fatal("HTTP request issued after authority denial")
				}
				if r.Method == http.MethodGet {
					folder := blob("folder", nil)
					folder.MIMEType = FolderMIME
					return metadataReply(folder), nil
				}
				if r.Method == http.MethodPost {
					response := reply(200, "{}")
					response.Header.Set("Location", uploadBase+"/files?upload_id=authority-capability")
					return response, nil
				}
				if r.Method != http.MethodPut {
					t.Fatalf("unexpected method %s", r.Method)
				}
				if strings.HasPrefix(r.Header.Get("Content-Range"), "bytes */") {
					probes++
				} else {
					writes++
					content, err := io.ReadAll(r.Body)
					if err != nil || len(content) != UploadChunkBytes {
						t.Fatal("unexpected chunk payload")
					}
				}
				revoked = true
				response := reply(308, "")
				response.Header.Set("Range", fmt.Sprintf("bytes=0-%d", UploadChunkBytes-1))
				return response, nil
			}))
			request := UploadRequest{
				ID: "generated", ParentID: "folder", Name: "generated.bin",
				MIMEType: "application/octet-stream", Intent: "create-intent",
				Content: make([]byte, 2*UploadChunkBytes),
				BeforeChunk: func() error {
					if revoked {
						return errors.New("private-authority-canary")
					}
					return nil
				},
			}
			if tt.resume {
				request.SessionURL = uploadBase + "/files?upload_id=authority-capability"
			}
			_, err := client.Upload(context.Background(), request)
			var classified *Error
			if !errors.As(err, &classified) || classified.Kind != Conflict || classified.Operation != "upload-authority" || strings.Contains(err.Error(), "canary") {
				t.Fatalf("authority denial not safely returned: %v", err)
			}
			switch {
			case tt.denyInitial && requests != 0:
				t.Fatal("initial denial did not stop all HTTP")
			case tt.resume && (writes != 0 || probes != 1):
				t.Fatal("resumed suffix transmitted after status-probe revocation")
			case !tt.denyInitial && !tt.resume && writes != 1:
				t.Fatal("next chunk was not stopped")
			}
			encoded, err := json.Marshal(request)
			if err != nil || strings.Contains(string(encoded), "BeforeChunk") || strings.Contains(fmt.Sprintf("%+v %#v", request, request), "canary") {
				t.Fatal("callback exposed in serialization or formatting")
			}
		})
	}
}

func TestNativeV2DocumentAuthorityDenialPreventsPayload(t *testing.T) {
	t.Parallel()
	client := testClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("multipart PUT sent after authority denial")
		return nil, errors.New("unreachable")
	}))
	_, err := client.nativeV2DocumentCAS(context.Background(), UploadRequest{
		ID: "generated", ETag: `"current"`, Content: []byte("private-payload"),
		BeforeChunk: func() error { return errors.New("private-authority-canary") },
	})
	var classified *Error
	if !errors.As(err, &classified) || classified.Kind != Conflict || classified.Operation != "upload-authority" {
		t.Fatalf("multipart authority denial lost: %v", err)
	}
}
