package driveprovider

import (
	"context"
	"net/http"
	"net/url"
	"slices"
)

const v2Base = "https://www.googleapis.com/drive/v2"

// GetETagV2 is a narrow official metadata-only read, not a proof that a v2 ETag
// is valid for v3 mutations. It cross-checks the v2 metadata against a v3 snapshot.
func (c *Client) GetETagV2(ctx context.Context, expected File) (string, error) {
	if supported(expected) != nil || expected.Version <= 0 {
		return "", &Error{Kind: Unsupported}
	}
	var body struct {
		ID, ETag, Title, MIMEType, MD5Checksum, HeadRevisionID, DriveID string
		Version                                                         int64 `json:"version,string"`
		FileSize                                                        int64 `json:"fileSize,string"`
		OwnedByMe                                                       bool
		Parents                                                         []struct{ ID string }
		Labels                                                          struct{ Trashed bool }
	}
	fields := "id,etag,title,mimeType,md5Checksum,headRevisionId,driveId,version,fileSize,ownedByMe,parents(id),labels(trashed)"
	header, err := c.json(ctx, http.MethodGet, v2Base+"/files/"+expected.ID+"?fields="+url.QueryEscape(fields)+"&supportsAllDrives=false&updateViewedDate=false", nil, "", &body)
	if err != nil {
		return "", err
	}
	parents := make([]string, len(body.Parents))
	for i, parent := range body.Parents {
		parents[i] = parent.ID
	}
	for _, field := range []struct {
		name  string
		equal bool
	}{
		{"id", body.ID == expected.ID}, {"version", body.Version == expected.Version}, {"name", body.Title == expected.Name},
		{"mime", body.MIMEType == expected.MIMEType}, {"md5", body.MD5Checksum == expected.MD5Checksum}, {"size", body.FileSize == expected.Size},
		{"head-revision", body.HeadRevisionID == expected.HeadRevisionID}, {"owner", body.OwnedByMe == expected.OwnedByMe},
		{"drive", body.DriveID == expected.DriveID}, {"trash", body.Labels.Trashed == expected.Trashed}, {"parents", slices.Equal(parents, expected.Parents)},
	} {
		if !field.equal {
			return "", &Error{Kind: Conflict, Operation: "v2-snapshot-" + field.name}
		}
	}
	if !validETag(body.ETag) || (header != "" && header != body.ETag) {
		return "", &Error{Kind: Unsupported}
	}
	return body.ETag, nil
}

// VerifyV2ConditionalMutations is an explicit live experiment on a generated
// disposable file. It proves actual v3 rejection of a bogus AND known-old v2
// ETag, plus acceptance of the current v2 ETag. It temporarily changes only that
// generated file's name and restores it using a newly read validator. A failure
// never enables v2 validators; the generated name might require manual cleanup.
// Success enables cross-checked v2 reads for this Client instance only.
func (c *Client) VerifyV2ConditionalMutations(ctx context.Context, id string) error {
	c.verifiedV2.Store(false)
	c.verifiedV2Upload.Store(false)
	f, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if !f.OwnedByMe || !f.Capabilities.CanEdit || f.Trashed || !validID(f.AppProperties[OperationKey]) || !validText(f.Name, 230) {
		return &Error{Kind: Unsupported}
	}
	tag, err := c.GetETagV2(ctx, f)
	if err != nil {
		return err
	}
	patch := func(name, etag string) error {
		var result File
		_, err := c.json(ctx, http.MethodPatch, apiBase+"/files/"+id+"?fields="+url.QueryEscape(fileFields),
			map[string]string{"name": name}, etag, &result)
		return err
	}
	probeName := f.Name + ".piclib-etag-probe"
	if err := patch(probeName, tag); err != nil {
		return operationError(err, "v2-validator-v3-current")
	}
	changed, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if changed.Name != probeName || changed.Version <= f.Version || changed.HeadRevisionID != f.HeadRevisionID ||
		changed.Size != f.Size || changed.MD5Checksum != f.MD5Checksum || !slices.Equal(changed.Parents, f.Parents) {
		return &Error{Kind: Integrity, Operation: "v2-cross-probe-changed-metadata"}
	}
	if err := patch(f.Name, tag); !isPreconditionFailure(err) {
		if err == nil {
			err = &Error{Kind: Unsupported}
		}
		return operationError(err, "v2-validator-v3-known-old")
	}
	current, err := c.GetETagV2(ctx, changed)
	if err != nil {
		return err
	}
	if current == tag {
		return &Error{Kind: Unsupported}
	}
	if err := patch(f.Name, current); err != nil {
		return err
	}
	if err := patch(f.Name, current); !isPreconditionFailure(err) {
		if err == nil {
			err = &Error{Kind: Unsupported}
		}
		return operationError(err, "v2-validator-v3-second-known-old")
	}
	restored, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if restored.Name != f.Name || restored.HeadRevisionID != f.HeadRevisionID || restored.Size != f.Size ||
		restored.MD5Checksum != f.MD5Checksum || !slices.Equal(restored.Parents, f.Parents) {
		return &Error{Kind: Integrity, Operation: "v2-cross-probe-restored-metadata"}
	}
	c.verifiedV2.Store(true)
	return nil
}

func isPreconditionFailure(err error) bool {
	classified, ok := err.(*Error)
	return ok && classified.Status == http.StatusPreconditionFailed
}
