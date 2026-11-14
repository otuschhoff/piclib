package driveprovider

import (
	"context"
	"maps"
	"net/http"
	"slices"
)

func sameSnapshot(a, b File) bool {
	return snapshotDifference(a, b) == ""
}
func snapshotDifference(a, b File) string {
	for _, field := range []struct {
		name  string
		equal bool
	}{
		{"id", a.ID == b.ID}, {"version", a.Version == b.Version}, {"head", a.HeadRevisionID == b.HeadRevisionID},
		{"name", a.Name == b.Name}, {"mime", a.MIMEType == b.MIMEType}, {"size", a.Size == b.Size},
		{"md5", a.MD5Checksum == b.MD5Checksum}, {"sha256", a.SHA256Checksum == b.SHA256Checksum},
		{"trash", a.Trashed == b.Trashed}, {"owner", a.OwnedByMe == b.OwnedByMe}, {"drive", a.DriveID == b.DriveID},
		{"capabilities", a.Capabilities == b.Capabilities}, {"parents", slices.Equal(a.Parents, b.Parents)},
		{"app-properties", maps.Equal(a.AppProperties, b.AppProperties)},
	} {
		if !field.equal {
			return field.name
		}
	}
	return ""
}

// DownloadRevision reads one immutable binary revision and binds it to the
// caller's exact metadata snapshot before and after transfer. No ETag is needed.
// Google may refuse revisions not marked keepForever; this method never mutates
// a revision to make it downloadable. Newly uploaded blobs are pinned at create.
func (c *Client) DownloadRevision(ctx context.Context, expected File, maxBytes int64) ([]byte, File, error) {
	if supported(expected) != nil || !validID(expected.HeadRevisionID) || expected.Version <= 0 ||
		expected.MIMEType == FolderMIME || expected.Trashed || !expected.Capabilities.CanDownload ||
		expected.Size < 0 || maxBytes < 0 || maxBytes > MaxContentBytes || expected.Size > maxBytes ||
		(expected.MD5Checksum == "" && expected.SHA256Checksum == "") {
		return nil, File{}, &Error{Kind: Unsupported}
	}
	release, err := c.acquireTransfer(ctx)
	if err != nil {
		return nil, File{}, err
	}
	defer release()
	before, err := c.Get(ctx, expected.ID)
	if err != nil {
		return nil, File{}, err
	}
	if !sameSnapshot(before, expected) {
		return nil, File{}, &Error{Kind: Conflict, Operation: "revision-before-" + snapshotDifference(before, expected)}
	}
	resp, cancel, err := c.do(ctx, http.MethodGet,
		apiBase+"/files/"+expected.ID+"/revisions/"+expected.HeadRevisionID+"?alt=media", nil, nil)
	if err != nil {
		return nil, File{}, err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, File{}, responseError(resp)
	}
	data, err := boundedContent(resp.Body, expected.Size, maxBytes)
	if err != nil {
		return nil, File{}, operationError(err, "revision-content")
	}
	if !matchesHashes(data, expected) {
		return nil, File{}, &Error{Kind: Integrity, Operation: "revision-hash"}
	}
	after, err := c.Get(ctx, expected.ID)
	if err != nil {
		return nil, File{}, err
	}
	if !sameSnapshot(before, after) {
		return nil, File{}, &Error{Kind: Conflict, Operation: "revision-after-" + snapshotDifference(before, after)}
	}
	return data, after, nil
}

// StageReplacement creates a NEW stable-ID object without changing the original.
// This does not publish a replacement, rename/trash the original, or implement
// manifest compare-and-swap. The sync core must durably map the new ID and detect
// publication forks before treating this staging result as an applied update.
func (c *Client) StageReplacement(ctx context.Context, original File, request UploadRequest) (File, error) {
	if supported(original) != nil || !original.OwnedByMe || original.Trashed || original.Version <= 0 ||
		request.Update || request.ETag != "" || request.ID == original.ID || len(original.Parents) != 1 ||
		request.ParentID != original.Parents[0] {
		return File{}, &Error{Kind: Conflict}
	}
	before, err := c.Get(ctx, original.ID)
	if err != nil {
		return File{}, err
	}
	if !sameSnapshot(before, original) {
		return File{}, &Error{Kind: Conflict, Operation: "stage-original-before"}
	}
	staged, err := c.Upload(ctx, request)
	if err != nil {
		return File{}, err
	}
	after, err := c.Get(ctx, original.ID)
	if err != nil {
		return File{}, err
	}
	if !sameSnapshot(before, after) {
		// The staged object may exist. Its stable ID remains available to the
		// caller for reconciliation; never delete it or publish over a conflict.
		return File{}, &Error{Kind: Conflict, Operation: "stage-original-after"}
	}
	return staged, nil
}
