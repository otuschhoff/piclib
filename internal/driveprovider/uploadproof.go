package driveprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

func (c *Client) ConditionalUploadsVerified() bool { return c.verifiedV2Upload.Load() }

// VerifyConditionalUpload is an explicit generated-data-only live experiment.
// It tests a pending resumable upload against a real intervening metadata
// change: the stale completion MUST return 412. A fresh completion must then
// succeed. Same-name/content restoration is bounded and hash verified. A failed
// experiment can leave generated names/sessions/revisions; it never enables
// v2-validated overwrites. Metadata-PATCH proof alone is not upload proof.
func (c *Client) VerifyConditionalUpload(ctx context.Context, id string) error {
	c.verifiedV2Upload.Store(false)
	if !c.verifiedV2.Load() {
		return &Error{Kind: Unsupported}
	}
	original, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if original.ETagSource != "v2" || !validText(original.Name, 230) || !validID(original.AppProperties[OperationKey]) {
		return &Error{Kind: Unsupported}
	}
	data, _, err := c.DownloadRevision(ctx, original, MaxContentBytes)
	if err != nil {
		return err
	}
	start := func(f File) (string, error) {
		payload, _ := json.Marshal(metadata("", original.Name, original.MIMEType, "", original.AppProperties[OperationKey]))
		resp, cancel, err := c.do(ctx, http.MethodPatch, uploadBase+"/files/"+id+"?uploadType=resumable&keepRevisionForever=true&fields="+url.QueryEscape(fileFields),
			bytes.NewReader(payload), http.Header{"Content-Type": {"application/json"}, "If-Match": {f.ETag}, "X-Upload-Content-Type": {original.MIMEType}, "X-Upload-Content-Length": {strconv.Itoa(len(data))}})
		if err != nil {
			return "", err
		}
		defer cancel()
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return "", responseError(resp)
		}
		location := resp.Header.Get("Location")
		if !validUploadURL(location) {
			return "", &Error{Kind: Unsupported}
		}
		return location, nil
	}
	finish := func(location, tag string) error {
		contentRange := "bytes 0-" + strconv.Itoa(len(data)-1) + "/" + strconv.Itoa(len(data))
		if len(data) == 0 {
			contentRange = "bytes */0"
		}
		resp, cancel, err := c.do(ctx, http.MethodPut, location, bytes.NewReader(data), http.Header{
			"Content-Type": {original.MIMEType}, "Content-Range": {contentRange}, "If-Match": {tag},
		})
		if err != nil {
			return err
		}
		defer cancel()
		defer resp.Body.Close()
		if resp.StatusCode != 200 && resp.StatusCode != 201 {
			return responseError(resp)
		}
		var result File
		return boundedJSON(resp.Body, &result)
	}
	location, err := start(original)
	if err != nil {
		return err
	}
	changed, err := c.Rename(ctx, id, original.ETag, original.Name+".piclib-upload-probe", original.AppProperties[OperationKey])
	if err != nil {
		return err
	}
	if !isPreconditionFailure(finish(location, original.ETag)) {
		return &Error{Kind: Unsupported}
	}
	restored, err := c.Rename(ctx, id, changed.ETag, original.Name, original.AppProperties[OperationKey])
	if err != nil {
		return err
	}
	location, err = start(restored)
	if err != nil {
		return err
	}
	if err := finish(location, restored.ETag); err != nil {
		return err
	}
	after, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if after.Name != original.Name || after.Size != original.Size || after.MD5Checksum != original.MD5Checksum ||
		after.SHA256Checksum != original.SHA256Checksum || after.Trashed || after.AppProperties[OperationKey] != original.AppProperties[OperationKey] {
		return &Error{Kind: Integrity, Operation: "upload-proof-restored-metadata"}
	}
	if _, _, err := c.DownloadRevision(ctx, after, MaxContentBytes); err != nil {
		return err
	}
	c.verifiedV2Upload.Store(true)
	return nil
}
