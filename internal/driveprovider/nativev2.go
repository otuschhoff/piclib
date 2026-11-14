package driveprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"time"
)

const MaxConditionalDocumentBytes = 2 << 20
const nativeV2UploadBase = "https://www.googleapis.com/upload/drive/v2/files"

// NewNativeV2 selects the live-verified official v2 conditional metadata and
// <=2 MiB single-request document-CAS routes. Reads, revision downloads and
// stable-ID creates remain v3. Large existing payloads must be staged, not
// overwritten through the unproven v3 resumable completion route.
func NewNativeV2(session *Session, dependency *http.Client) (*Client, error) {
	c, err := New(session, dependency)
	if err != nil {
		return nil, err
	}
	c.nativeV2.Store(true)
	c.nativeV2CAS.Store(true)
	return c, nil
}

func nativeV2Changes(changes map[string]any, intent string) map[string]any {
	result := map[string]any{"properties": []map[string]string{{"key": OperationKey, "value": intent, "visibility": "PRIVATE"}}}
	if name, ok := changes["name"]; ok {
		result["title"] = name
	}
	if trashed, ok := changes["trashed"]; ok {
		result["labels"] = map[string]any{"trashed": trashed}
	}
	return result
}

func (c *Client) NativeV2MetadataVerified() bool    { return c.nativeV2.Load() }
func (c *Client) NativeV2DocumentCASVerified() bool { return c.nativeV2CAS.Load() }

// VerifyNativeV2ConditionalMutations tests v2 validators on the ACTUAL v2 PATCH
// endpoint, independently of v2-to-v3 compatibility. Fresh generated data only.
func (c *Client) VerifyNativeV2ConditionalMutations(ctx context.Context, id string) error {
	c.nativeV2.Store(false)
	c.nativeV2CAS.Store(false)
	f, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if !f.OwnedByMe || !f.Capabilities.CanEdit || f.Trashed || !validID(f.AppProperties[OperationKey]) || !validText(f.Name, 230) {
		return &Error{Kind: Unsupported}
	}
	tag, err := c.GetETagV2(ctx, f)
	if err != nil {
		return operationError(err, "native-v2-initial-validator")
	}
	patch := func(name, tag string) error {
		var result struct{ ID string }
		_, err := c.json(ctx, http.MethodPatch, v2Base+"/files/"+id+"?fields=id", map[string]string{"title": name}, tag, &result)
		return err
	}
	if err := patch(f.Name+".piclib-native-v2-probe", tag); err != nil {
		return operationError(err, "native-v2-current-validator")
	}
	changed, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if changed.Name != f.Name+".piclib-native-v2-probe" || changed.Version <= f.Version || changed.HeadRevisionID != f.HeadRevisionID || changed.MD5Checksum != f.MD5Checksum {
		return &Error{Kind: Integrity, Operation: "native-v2-probe-changed-metadata"}
	}
	if err := patch(f.Name, tag); !isPreconditionFailure(err) {
		if err == nil {
			err = &Error{Kind: Unsupported}
		}
		return operationError(err, "native-v2-known-old-validator")
	}
	current, err := c.GetETagV2(ctx, changed)
	if err != nil {
		return err
	}
	if current == tag {
		return &Error{Kind: Unsupported}
	}
	if err := patch(f.Name, current); err != nil {
		return operationError(err, "native-v2-restore-current-validator")
	}
	if err := patch(f.Name, current); !isPreconditionFailure(err) {
		if err == nil {
			err = &Error{Kind: Unsupported}
		}
		return operationError(err, "native-v2-second-known-old-validator")
	}
	restored, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if restored.Name != f.Name || restored.HeadRevisionID != f.HeadRevisionID || restored.MD5Checksum != f.MD5Checksum {
		return &Error{Kind: Integrity, Operation: "native-v2-probe-restored-metadata"}
	}
	c.nativeV2.Store(true)
	return nil
}

type sizedBody struct {
	io.Reader
	length int64
}

func (b *sizedBody) ContentLength() int64 { return b.length }

// nativeV2DocumentCAS is a SINGLE conditional multipart PUT, not a resumable
// initiation/commit pair. Limited to 2 MiB manifests/metadata documents.
func (c *Client) nativeV2DocumentCAS(ctx context.Context, u UploadRequest) (File, error) {
	if len(u.Content) > MaxConditionalDocumentBytes || !validETag(u.ETag) {
		return File{}, &Error{Kind: Conflict}
	}
	meta := nativeV2Changes(map[string]any{"name": u.Name}, u.Intent)
	meta["mimeType"] = u.MIMEType
	metadata, _ := json.Marshal(meta)
	var prefix bytes.Buffer
	writer := multipart.NewWriter(&prefix)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Type", "application/json; charset=UTF-8")
	part, _ := writer.CreatePart(h)
	part.Write(metadata)
	h = make(textproto.MIMEHeader)
	h.Set("Content-Type", u.MIMEType)
	writer.CreatePart(h)
	closing := []byte("\r\n--" + writer.Boundary() + "--\r\n")
	body := &sizedBody{Reader: io.MultiReader(bytes.NewReader(prefix.Bytes()), bytes.NewReader(u.Content), bytes.NewReader(closing)), length: int64(prefix.Len() + len(u.Content) + len(closing))}
	if err := u.checkAuthority(); err != nil {
		return File{}, err
	}
	resp, cancel, err := c.do(ctx, http.MethodPut, nativeV2UploadBase+"/"+u.ID+"?uploadType=multipart&pinned=true&newRevision=true&fields=id",
		body, http.Header{"Content-Type": {"multipart/related; boundary=" + writer.Boundary()}, "If-Match": {u.ETag}})
	if err != nil {
		return File{}, operationError(err, "native-v2-document-cas")
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return File{}, operationError(responseError(resp), "native-v2-document-cas-response")
	}
	var result struct{ ID string }
	if err := boundedJSON(resp.Body, &result); err != nil {
		return File{}, err
	}
	return c.verifyUpload(ctx, u)
}

// VerifyNativeV2DocumentCAS proves known-old 412 and current acceptance
// against the native v2 multipart endpoint on a generated file. It leaves the
// exact same generated content and operation intent; only revisions advance.
func (c *Client) VerifyNativeV2DocumentCAS(ctx context.Context, id string) error {
	c.nativeV2CAS.Store(false)
	if !c.nativeV2.Load() {
		return &Error{Kind: Unsupported}
	}
	f, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if f.Size > MaxConditionalDocumentBytes || !validID(f.AppProperties[OperationKey]) {
		return &Error{Kind: Unsupported}
	}
	data, verified, err := c.probeReadRevision(ctx, f.ID, MaxConditionalDocumentBytes)
	if err != nil {
		return err
	}
	f = verified
	request := UploadRequest{ID: f.ID, Name: f.Name, MIMEType: f.MIMEType, Intent: f.AppProperties[OperationKey], ETag: f.ETag, Content: data, Update: true}
	old := request.ETag
	updated, err := c.nativeV2DocumentCAS(ctx, request)
	if err != nil {
		return operationError(err, "native-v2-document-current-validator")
	}
	if updated.Version <= f.Version || updated.ETag == old {
		return &Error{Kind: Unsupported}
	}
	if _, err := c.nativeV2DocumentCAS(ctx, request); !isPreconditionFailure(err) {
		if err == nil {
			err = &Error{Kind: Unsupported}
		}
		return operationError(err, "native-v2-document-known-old-validator")
	}
	fresh, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	request.ETag = fresh.ETag
	newest, err := c.nativeV2DocumentCAS(ctx, request)
	if err != nil {
		return operationError(err, "native-v2-document-second-current-validator")
	}
	if _, err := c.nativeV2DocumentCAS(ctx, request); !isPreconditionFailure(err) {
		if err == nil {
			err = &Error{Kind: Unsupported}
		}
		return operationError(err, "native-v2-document-second-known-old-validator")
	}
	if _, _, err := c.probeReadRevision(ctx, newest.ID, MaxConditionalDocumentBytes); err != nil {
		return err
	}

	c.nativeV2CAS.Store(true)
	return nil
}

// Probe-only settlement for freshly generated data. Never used by runtime
// DownloadRevision, which retains the caller's exact reviewed snapshot fence.
func (c *Client) probeReadRevision(ctx context.Context, id string, max int64) ([]byte, File, error) {
	for attempt := 0; attempt < 4; attempt++ {
		expected, err := c.Get(ctx, id)
		if err != nil {
			return nil, File{}, err
		}
		data, verified, err := c.DownloadRevision(ctx, expected, max)
		if err == nil {
			return data, verified, nil
		}
		classified, ok := err.(*Error)
		if !ok || classified.Kind != Conflict || attempt == 3 {
			return nil, File{}, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, File{}, &Error{Kind: Transport, Operation: "probe-read-cancelled"}
		}
	}
	return nil, File{}, &Error{Kind: Conflict, Operation: "probe-read-bound"}
}
