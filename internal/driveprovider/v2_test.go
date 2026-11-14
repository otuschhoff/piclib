package driveprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func v2MetadataReply(f File, tag string) *http.Response {
	parents := make([]map[string]string, len(f.Parents))
	for i, id := range f.Parents {
		parents[i] = map[string]string{"id": id}
	}
	body, _ := json.Marshal(map[string]any{
		"id": f.ID, "etag": tag, "title": f.Name, "mimeType": f.MIMEType, "md5Checksum": f.MD5Checksum,
		"headRevisionId": f.HeadRevisionID, "version": strconv.FormatInt(f.Version, 10), "fileSize": strconv.FormatInt(f.Size, 10),
		"ownedByMe": f.OwnedByMe, "driveId": f.DriveID, "parents": parents, "labels": map[string]bool{"trashed": f.Trashed},
	})
	return reply(200, string(body))
}

func TestV2ETagCompatibilityRequiresActualCurrentAndKnownOldRejection(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, mode string
		want       ErrorKind
	}{
		{"proven cross-version contract", "correct", ""},
		{"ignored header", "ignore-all", Unsupported},
		{"v2 tag incompatible with v3", "incompatible", Conflict},
		{"rejects bogus but ignores known-old", "ignore-known-old", Unsupported},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := blob("generated-file", []byte("generated"))
			f.ETag, f.HeadRevisionID = "", "immutable-head"
			patches := 0
			c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Path, "/drive/v2/files/") {
					if r.Method != http.MethodGet || r.URL.Host != "www.googleapis.com" {
						t.Fatal("v2 adapter escaped official read-only endpoint")
					}
					if r.URL.Query().Get("updateViewedDate") != "false" {
						t.Fatal("validator read did not explicitly disable viewed-date updates")
					}
					return v2MetadataReply(f, `"v`+strconv.FormatInt(f.Version, 10)+`"`), nil
				}
				if r.Method == http.MethodGet {
					return metadataReply(f), nil
				}
				patches++
				tag := `"v` + strconv.FormatInt(f.Version, 10) + `"`
				accept := r.Header.Get("If-Match") == tag
				if tt.mode == "ignore-all" {
					accept = true
				}
				if tt.mode == "incompatible" {
					accept = false
				}
				if tt.mode == "ignore-known-old" && patches == 2 {
					accept = true
				}
				if !accept {
					return reply(412, `{}`), nil
				}
				var update map[string]string
				json.NewDecoder(r.Body).Decode(&update)
				f.Name = update["name"]
				f.Version++
				return metadataReply(f), nil
			}))
			err := c.VerifyV2ConditionalMutations(context.Background(), f.ID)
			if tt.want != "" {
				kindIs(t, err, tt.want)
				if c.verifiedV2.Load() {
					t.Fatal("unproven v2 tag enabled mutations")
				}
				return
			}
			if err != nil || patches != 4 || !c.verifiedV2.Load() || f.Name != "generated.bin" {
				t.Fatalf("compatibility experiment failed: %v", err)
			}
			got, err := c.Get(context.Background(), f.ID)
			if err != nil || got.ETag != `"v3"` {
				t.Fatalf("proven v2 validator not exposed: %v", err)
			}
		})
	}
}

func TestGetETagV2MismatchedSnapshotFailsClosed(t *testing.T) {
	t.Parallel()
	expected := blob("file", []byte("generated"))
	expected.HeadRevisionID = "revision"
	c := testClient(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		actual := expected
		actual.Version++
		return v2MetadataReply(actual, `"tag"`), nil
	}))
	_, err := c.GetETagV2(context.Background(), expected)
	kindIs(t, err, Conflict)
	if c.verifiedV2.Load() {
		t.Fatal("metadata read alone enabled conditional writes")
	}
}
