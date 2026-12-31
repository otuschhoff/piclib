package driveprovider

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // Google Drive API uses MD5 as a payload integrity checksum, not a security primitive.
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const (
	MaxContentBytes  = 128 << 20
	UploadChunkBytes = 8 << 20
	FolderMIME       = "application/vnd.google-apps.folder"
	OperationKey     = "piclibOperation"
	fileFields       = "id,name,mimeType,size,md5Checksum,sha256Checksum,version,headRevisionId,parents,trashed,ownedByMe,driveId,appProperties,capabilities(canDownload,canEdit,canTrash)"
)

type Capabilities struct {
	CanDownload bool `json:"canDownload"`
	CanEdit     bool `json:"canEdit"`
	CanTrash    bool `json:"canTrash"`
}

type File struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	MIMEType       string            `json:"mimeType"`
	Size           int64             `json:"size,string"`
	MD5Checksum    string            `json:"md5Checksum"`
	SHA256Checksum string            `json:"sha256Checksum"`
	Version        int64             `json:"version,string"`
	HeadRevisionID string            `json:"headRevisionId"`
	Parents        []string          `json:"parents"`
	Trashed        bool              `json:"trashed"`
	OwnedByMe      bool              `json:"ownedByMe"`
	DriveID        string            `json:"driveId"`
	AppProperties  map[string]string `json:"appProperties"`
	Capabilities   Capabilities      `json:"capabilities"`
	ETag           string            `json:"etag"`
	ETagSource     string            `json:"etagSource,omitempty"`
}

type Identity struct {
	PermissionID string `json:"permissionId"`
	Email        string `json:"emailAddress"`
	DisplayName  string `json:"displayName"`
}

type Page struct {
	Files         []File `json:"files"`
	NextPageToken string `json:"nextPageToken"`
}

type Client struct {
	session          *Session
	http             *http.Client
	verifiedV2       atomic.Bool
	verifiedV2Upload atomic.Bool
	nativeV2         atomic.Bool
	nativeV2CAS      atomic.Bool
	transfers        chan struct{}
	limiter          *uploadLimiter
	cacheMu          sync.Mutex
	idPool           []string
	ownedFolders     map[string]time.Time
}

func New(session *Session, dependency *http.Client) (*Client, error) {
	if session == nil {
		return nil, &Error{Kind: Auth}
	}
	return &Client{session: session, http: secureClient(dependency), transfers: make(chan struct{}, 1), limiter: newUploadLimiter()}, nil
}

func (c *Client) SetTransferConcurrency(n int) {
	if n < 1 {
		n = 1
	}
	if n > 16 {
		n = 16
	}
	c.transfers = make(chan struct{}, n)
}

// SetUploadRateLimit sets the aggregate upload throughput cap in bytes per
// second shared across all concurrent uploads. Zero disables throttling.
func (c *Client) SetUploadRateLimit(bytesPerSec int64) {
	if c.limiter != nil {
		c.limiter.SetRate(bytesPerSec)
	}
}

func (c *Client) acquireTransfer(ctx context.Context) (func(), error) {
	select {
	case c.transfers <- struct{}{}:
		return func() { <-c.transfers }, nil
	case <-ctx.Done():
		return nil, &Error{Kind: Transport}
	}
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

func validID(s string) bool { return identifier.MatchString(s) }

func validText(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validETag(s string) bool {
	if len(s) < 3 || len(s) > 512 || s[0] != '"' || s[len(s)-1] != '"' {
		return false
	}
	for _, b := range []byte(s[1 : len(s)-1]) {
		if b < 0x21 || b > 0x7e || b == '"' {
			return false
		}
	}
	return true
}

func supported(f File) error {
	if !validID(f.ID) || f.DriveID != "" || (strings.HasPrefix(f.MIMEType, "application/vnd.google-apps.") && f.MIMEType != FolderMIME) {
		return &Error{Kind: Unsupported}
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, endpoint string, body io.Reader, headers http.Header) (*http.Response, context.CancelFunc, error) {
	auth, err := c.session.authorization(ctx)
	if err != nil {
		return nil, func() {}, err
	}
	if headers == nil {
		headers = make(http.Header)
	}
	var seeker io.ReadSeeker
	var startOffset int64
	replayable := body == nil
	if body != nil {
		if rs, ok := body.(io.ReadSeeker); ok {
			if pos, seekErr := rs.Seek(0, io.SeekCurrent); seekErr == nil {
				seeker, startOffset, replayable = rs, pos, true
			}
		}
	}
	maxAttempts := 1
	if method == http.MethodGet && replayable {
		maxAttempts = 5
	}
	refreshedAuth := false
	for attempt := 0; ; attempt++ {
		if attempt > 0 && seeker != nil {
			if _, seekErr := seeker.Seek(startOffset, io.SeekStart); seekErr != nil {
				return nil, func() {}, &Error{Kind: Incomplete}
			}
		}
		reqHeaders := headers.Clone()
		reqHeaders.Set("Authorization", auth)
		resp, cancel, reqErr := request(ctx, c.http, method, endpoint, body, reqHeaders)
		if reqErr == nil && resp.StatusCode == http.StatusUnauthorized && replayable && !refreshedAuth && c.session.hasRefresh() {
			resp.Body.Close()
			cancel()
			newAuth, refreshErr := c.session.forceRefresh(ctx, auth)
			if refreshErr != nil {
				return nil, func() {}, refreshErr
			}
			auth = newAuth
			refreshedAuth = true
			if seeker != nil {
				if _, seekErr := seeker.Seek(startOffset, io.SeekStart); seekErr != nil {
					return nil, func() {}, &Error{Kind: Incomplete}
				}
			}
			attempt--
			continue
		}
		if attempt+1 < maxAttempts {
			retryable := false
			delay := time.Duration(1<<attempt) * 400 * time.Millisecond
			if delay > 5*time.Second {
				delay = 5 * time.Second
			}
			if reqErr != nil {
				var pe *Error
				retryable = errors.As(reqErr, &pe) && pe.Kind == Transport && ctx.Err() == nil
			} else if resp.StatusCode >= 500 && resp.StatusCode <= 504 || resp.StatusCode == http.StatusTooManyRequests {
				if parsed, ok := responseError(resp).(*Error); ok && parsed.RetryAfter > 0 && parsed.RetryAfter <= 10*time.Second {
					delay = parsed.RetryAfter
				}
				resp.Body.Close()
				cancel()
				retryable = true
			} else if resp.StatusCode == http.StatusForbidden {
				// Peek bounded body to distinguish rate-limit 403s (Quota) from real Auth 403s.
				raw, readErr := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
				resp.Body.Close()
				resp.Body = io.NopCloser(bytes.NewReader(raw))
				if readErr == nil {
					probe := *resp
					probe.Body = io.NopCloser(bytes.NewReader(raw))
					if parsed, ok := responseError(&probe).(*Error); ok && parsed.Kind == Quota {
						if parsed.RetryAfter > 0 && parsed.RetryAfter <= 10*time.Second {
							delay = parsed.RetryAfter
						}
						cancel()
						retryable = true
					}
				}
			}
			if retryable {
				select {
				case <-ctx.Done():
					return nil, func() {}, &Error{Kind: Transport}
				case <-time.After(delay):
				}
				continue
			}
		}
		return resp, cancel, reqErr
	}
}

func (c *Client) json(ctx context.Context, method, endpoint string, payload any, etag string, dst any) (string, error) {
	headers := make(http.Header)
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return "", &Error{Kind: Invalid}
		}
		body = bytes.NewReader(b)
		headers.Set("Content-Type", "application/json")
	}
	if etag != "" {
		headers.Set("If-Match", etag)
	}
	resp, cancel, err := c.do(ctx, method, endpoint, body, headers)
	if err != nil {
		return "", err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", responseError(resp)
	}
	if err := boundedJSON(resp.Body, dst); err != nil {
		return "", err
	}
	return resp.Header.Get("ETag"), nil
}

func (c *Client) Identity(ctx context.Context) (Identity, error) {
	var body struct {
		User Identity `json:"user"`
	}
	_, err := c.json(ctx, http.MethodGet, apiBase+"/about?fields=user(permissionId,emailAddress,displayName)", nil, "", &body)
	if err != nil {
		return Identity{}, err
	}
	if !validID(body.User.PermissionID) || !validText(body.User.Email, 320) || !validText(body.User.DisplayName, 512) {
		return Identity{}, &Error{Kind: Incomplete}
	}
	return body.User, nil
}

func (c *Client) GenerateID(ctx context.Context) (string, error) {
	c.cacheMu.Lock()
	if n := len(c.idPool); n > 0 {
		id := c.idPool[n-1]
		c.idPool = c.idPool[:n-1]
		c.cacheMu.Unlock()
		return id, nil
	}
	c.cacheMu.Unlock()
	var body struct {
		IDs []string `json:"ids"`
	}
	_, err := c.json(ctx, http.MethodGet, apiBase+"/files/generateIds?count=100&space=drive&type=files", nil, "", &body)
	if err != nil {
		return "", err
	}
	if len(body.IDs) == 0 || len(body.IDs) > 100 {
		return "", &Error{Kind: Incomplete}
	}
	for _, id := range body.IDs {
		if !validID(id) {
			return "", &Error{Kind: Incomplete}
		}
	}
	if len(body.IDs) > 1 {
		c.cacheMu.Lock()
		c.idPool = append(c.idPool, body.IDs[1:]...)
		c.cacheMu.Unlock()
	}
	return body.IDs[0], nil
}

func (c *Client) Get(ctx context.Context, id string) (File, error) {
	if !validID(id) {
		return File{}, &Error{Kind: Invalid}
	}
	for attempt := 0; attempt < 4; attempt++ {
		f, err := c.getV3Snapshot(ctx, id)
		if err != nil {
			return File{}, err
		}
		if (f.ETag != "" && !c.nativeV2.Load()) || (!c.verifiedV2.Load() && !c.nativeV2.Load()) {
			return f, nil
		}
		f.ETag, err = c.GetETagV2(ctx, f)
		if err == nil {
			f.ETagSource = "v2"
			if c.nativeV2.Load() {
				f.ETagSource = "v2-native"
			}
			return f, nil
		}
		var classified *Error
		if !errors.As(err, &classified) || classified.Kind != Conflict || attempt == 3 {
			return File{}, operationError(err, "get-v2-validator")
		}
		// Read-only bounded retries let v2/v3 views settle after a write. Every
		// caller still compares its original snapshot/ETag before any mutation.
		timer := time.NewTimer(time.Duration(attempt+1) * 100 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return File{}, &Error{Kind: Transport, Operation: "validator-read-cancelled"}
		}
	}
	return File{}, &Error{Kind: Conflict, Operation: "validator-read-bound"}
}

func (c *Client) getV3Snapshot(ctx context.Context, id string) (File, error) {
	var f File
	etag, err := c.json(ctx, http.MethodGet, apiBase+"/files/"+id+"?fields="+url.QueryEscape(fileFields), nil, "", &f)
	if err != nil {
		return File{}, operationError(err, "get-metadata")
	}
	f.ETag = etag
	if etag != "" {
		f.ETagSource = "v3"
	}
	if f.ID != id {
		return File{}, &Error{Kind: Integrity, Operation: "get-metadata-id"}
	}
	return f, supported(f)
}

// List returns no partial results when Google reports incompleteSearch.
// Only My Drive, application-visible, untrashed children are in scope.
func (c *Client) List(ctx context.Context, parentID, pageToken string) (Page, error) {
	if !validID(parentID) || len(pageToken) > 8192 {
		return Page{}, &Error{Kind: Invalid}
	}
	q := url.Values{
		"q":      {"'" + parentID + "' in parents and trashed = false"},
		"spaces": {"drive"}, "corpora": {"user"}, "pageSize": {"100"},
		"includeItemsFromAllDrives": {"false"}, "supportsAllDrives": {"false"},
		"fields": {"nextPageToken,incompleteSearch,files(" + fileFields + ")"},
	}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	var body struct {
		Page
		IncompleteSearch bool `json:"incompleteSearch"`
	}
	_, err := c.json(ctx, http.MethodGet, apiBase+"/files?"+q.Encode(), nil, "", &body)
	if err != nil {
		return Page{}, err
	}
	if body.IncompleteSearch || len(body.Files) > 100 || len(body.NextPageToken) > 8192 {
		return Page{}, &Error{Kind: Incomplete}
	}
	for _, f := range body.Files {
		if err := supported(f); err != nil {
			return Page{}, err
		}
	}
	return body.Page, nil
}

// ListAll is bounded to 100 pages/10,000 files, fails closed on token cycles,
// duplicate IDs and incompleteSearch, and never returns a partial inventory.
func (c *Client) ListAll(ctx context.Context, parentID string) ([]File, error) {
	var files []File
	token := ""
	tokens, ids := make(map[string]bool), make(map[string]bool)
	for range 100 {
		page, err := c.List(ctx, parentID, token)
		if err != nil {
			return nil, err
		}
		for _, f := range page.Files {
			if ids[f.ID] {
				return nil, &Error{Kind: Incomplete}
			}
			ids[f.ID] = true
			files = append(files, f)
		}
		token = page.NextPageToken
		if token == "" {
			return files, nil
		}
		if tokens[token] {
			return nil, &Error{Kind: Incomplete}
		}
		tokens[token] = true
	}
	return nil, &Error{Kind: Incomplete}
}

func metadata(id, name, mimeType, parentID, intent string) map[string]any {
	m := map[string]any{"name": name, "mimeType": mimeType, "appProperties": map[string]string{OperationKey: intent}}
	if id != "" {
		m["id"] = id
	}
	if parentID != "" {
		m["parents"] = []string{parentID}
	}
	return m
}

func (c *Client) CreateFolder(ctx context.Context, id, name, parentID, intent string) (File, error) {
	if !validID(id) || !validText(name, 255) || !validID(intent) || (parentID != "" && !validID(parentID)) {
		return File{}, &Error{Kind: Invalid}
	}
	if parentID != "" {
		if err := c.ownedFolder(ctx, parentID); err != nil {
			return File{}, err
		}
	}
	var created File
	_, err := c.json(ctx, http.MethodPost, apiBase+"/files?fields="+url.QueryEscape(fileFields),
		metadata(id, name, FolderMIME, parentID, intent), "", &created)
	if err != nil {
		return File{}, operationError(err, "folder-create")
	}
	f, err := c.verifyCreated(ctx, id, intent)
	if err != nil {
		return File{}, operationError(err, "folder-readback")
	}
	if f.MIMEType != FolderMIME || f.Name != name || f.Trashed || (parentID != "" && (len(f.Parents) != 1 || f.Parents[0] != parentID)) {
		return File{}, &Error{Kind: Integrity, Operation: "folder-created-metadata"}
	}
	return f, nil
}

func (c *Client) ownedFolder(ctx context.Context, id string) error {
	now := time.Now()
	c.cacheMu.Lock()
	if exp, ok := c.ownedFolders[id]; ok && now.Before(exp) {
		c.cacheMu.Unlock()
		return nil
	}
	c.cacheMu.Unlock()
	f, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if f.MIMEType != FolderMIME || !f.OwnedByMe || f.Trashed || !f.Capabilities.CanEdit {
		return &Error{Kind: Unsupported}
	}
	c.cacheMu.Lock()
	if c.ownedFolders == nil {
		c.ownedFolders = map[string]time.Time{}
	}
	c.ownedFolders[id] = now.Add(60 * time.Second)
	c.cacheMu.Unlock()
	return nil
}

func (c *Client) verifyCreated(ctx context.Context, id, intent string) (File, error) {
	f, err := c.Get(ctx, id)
	if err != nil {
		return File{}, operationError(err, "intent-readback")
	}
	if !f.OwnedByMe {
		return File{}, &Error{Kind: Integrity, Operation: "created-ownership"}
	}
	if f.AppProperties[OperationKey] != intent {
		return File{}, &Error{Kind: Integrity, Operation: "created-intent"}
	}
	return f, nil
}

func (c *Client) conditionalTarget(ctx context.Context, id, etag string) (File, error) {
	if !validETag(etag) {
		return File{}, &Error{Kind: Conflict}
	}
	f, err := c.Get(ctx, id)
	if err != nil {
		return File{}, operationError(err, "conditional-preflight")
	}
	if !validETag(f.ETag) || f.ETag != etag {
		return File{}, &Error{Kind: Conflict, Operation: "conditional-preflight-etag-changed"}
	}
	if !f.OwnedByMe || !f.Capabilities.CanEdit || f.Trashed {
		return File{}, &Error{Kind: Unsupported}
	}
	return f, nil
}

func (c *Client) patch(ctx context.Context, id, etag, intent string, changes map[string]any) (File, error) {
	if !validID(intent) {
		return File{}, &Error{Kind: Invalid}
	}
	target, err := c.conditionalTarget(ctx, id, etag)
	if err != nil {
		return File{}, err
	}
	changes["appProperties"] = map[string]string{OperationKey: intent}
	var f File
	if target.ETagSource == "v2-native" {
		var result struct{ ID string }
		_, err = c.json(ctx, http.MethodPatch, v2Base+"/files/"+id+"?fields=id", nativeV2Changes(changes, intent), etag, &result)
	} else {
		_, err = c.json(ctx, http.MethodPatch, apiBase+"/files/"+id+"?fields="+url.QueryEscape(fileFields), changes, etag, &f)
	}
	if err != nil {
		return File{}, err
	}
	f, err = c.verifyCreated(ctx, id, intent)
	if err != nil {
		return File{}, err
	}
	if name, ok := changes["name"].(string); ok && f.Name != name {
		return File{}, &Error{Kind: Integrity, Operation: "patch-name"}
	}
	if trashed, ok := changes["trashed"].(bool); ok && f.Trashed != trashed {
		return File{}, &Error{Kind: Integrity, Operation: "patch-trashed"}
	}
	return f, nil
}

func (c *Client) Rename(ctx context.Context, id, etag, name, intent string) (File, error) {
	if !validText(name, 255) {
		return File{}, &Error{Kind: Invalid}
	}
	return c.patch(ctx, id, etag, intent, map[string]any{"name": name})
}

// VerifyConditionalMutations sends a same-name PATCH with an intentionally stale
// ETag. Use only on freshly generated disposable application-owned test data.
// Only an actual HTTP 412 proves rejection; local preflight is not evidence.
func (c *Client) VerifyConditionalMutations(ctx context.Context, id string) error {
	f, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if !f.OwnedByMe || !f.Capabilities.CanEdit || f.Trashed || !validETag(f.ETag) || !validID(f.AppProperties[OperationKey]) {
		return &Error{Kind: Unsupported}
	}
	if (f.ETagSource == "v2-native" && c.nativeV2.Load()) || (f.ETagSource == "v2" && c.verifiedV2.Load()) {
		return nil
	}
	stale := `"piclib-live-precondition-probe-not-current"`
	if stale == f.ETag {
		stale = `"piclib-live-precondition-probe-also-not-current"`
	}
	var result File
	if f.ETagSource == "v2-native" {
		_, err = c.json(ctx, http.MethodPatch, v2Base+"/files/"+id+"?fields=id", map[string]string{"title": f.Name}, stale, &result)
	} else {
		_, err = c.json(ctx, http.MethodPatch, apiBase+"/files/"+id+"?fields="+url.QueryEscape(fileFields), map[string]string{"name": f.Name}, stale, &result)
	}
	var classified *Error
	if errors.As(err, &classified) && classified.Status == http.StatusPreconditionFailed {
		return nil
	}
	if err != nil {
		return err
	}
	return &Error{Kind: Unsupported}
}

func (c *Client) Trash(ctx context.Context, id, etag, intent string) (File, error) {
	c.cacheMu.Lock()
	delete(c.ownedFolders, id)
	c.cacheMu.Unlock()
	f, err := c.conditionalTarget(ctx, id, etag)
	if err != nil {
		return File{}, err
	}
	if !f.Capabilities.CanTrash {
		return File{}, &Error{Kind: Unsupported}
	}
	return c.patch(ctx, id, etag, intent, map[string]any{"trashed": true})
}

// Download verifies a bounded in-memory payload before returning any bytes.
// No ETag means no conditional download: it fails closed.
func (c *Client) Download(ctx context.Context, id, etag string, maxBytes int64) ([]byte, File, error) {
	if (etag != "" && !validETag(etag)) || maxBytes < 0 || maxBytes > MaxContentBytes {
		return nil, File{}, &Error{Kind: Unsupported}
	}
	f, err := c.Get(ctx, id)
	if err != nil {
		return nil, File{}, err
	}
	if etag == "" {
		return c.DownloadRevision(ctx, f, maxBytes)
	}
	if f.ETag != etag {
		return nil, File{}, &Error{Kind: Conflict}
	}
	if validID(f.HeadRevisionID) {
		return c.DownloadRevision(ctx, f, maxBytes)
	}
	release, err := c.acquireTransfer(ctx)
	if err != nil {
		return nil, File{}, err
	}
	defer release()
	if f.MIMEType == FolderMIME || !f.Capabilities.CanDownload || f.Trashed || f.Size < 0 || f.Size > maxBytes || (f.MD5Checksum == "" && f.SHA256Checksum == "") {
		return nil, File{}, &Error{Kind: Unsupported}
	}
	resp, cancel, err := c.do(ctx, http.MethodGet, apiBase+"/files/"+id+"?alt=media", nil, http.Header{"If-Match": {etag}})
	if err != nil {
		return nil, File{}, err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, File{}, responseError(resp)
	}
	if responseETag := resp.Header.Get("ETag"); responseETag != "" && responseETag != etag {
		return nil, File{}, &Error{Kind: Conflict}
	}
	data, err := boundedContent(resp.Body, f.Size, maxBytes)
	if err != nil {
		return nil, File{}, operationError(err, "download-content")
	}
	if !matchesHashes(data, f) {
		return nil, File{}, &Error{Kind: Integrity, Operation: "download-hash"}
	}
	// Detect changes even when a server ignored If-Match.
	after, err := c.Get(ctx, id)
	if err != nil {
		return nil, File{}, err
	}
	if after.ETag != etag || after.Version != f.Version || after.Size != f.Size || after.MD5Checksum != f.MD5Checksum || after.SHA256Checksum != f.SHA256Checksum {
		return nil, File{}, &Error{Kind: Conflict}
	}
	return data, after, nil
}

func matchesHashes(data []byte, f File) bool {
	if f.MD5Checksum != "" {
		sum := md5.Sum(data) //nolint:gosec // Google Drive API uses MD5 as a payload integrity checksum.
		if !strings.EqualFold(hex.EncodeToString(sum[:]), f.MD5Checksum) {
			return false
		}
	}
	if f.SHA256Checksum != "" {
		sum := sha256.Sum256(data)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), f.SHA256Checksum) {
			return false
		}
	}
	return true
}

type UploadRequest struct {
	ID, ParentID, Name, MIMEType, Intent, ETag string
	Content                                    []byte
	Update                                     bool
	// ChunkBytes optionally sends one bounded chunk, then returns Incomplete on
	// HTTP 308. Nonfinal chunks must be a multiple of Google's 256 KiB quantum.
	ChunkBytes int
	// SessionURL is a resumable capability, not a DTO/log field. If persisted,
	// it needs the same protected external store as OAuth credentials.
	SessionURL string `json:"-"`
	// PersistSession must commit the capability before any payload is sent.
	PersistSession func(string) error `json:"-"`
	// BeforeChunk rechecks caller authority before each upload request. It runs
	// inside transfer admission and must not invoke another provider transfer.
	BeforeChunk func() error `json:"-"`
}

func (UploadRequest) String() string     { return "drive upload request [content and capability redacted]" }
func (u UploadRequest) GoString() string { return u.String() }

func (u UploadRequest) checkAuthority() error {
	if u.BeforeChunk != nil && u.BeforeChunk() != nil {
		return &Error{Kind: Conflict, Operation: "upload-authority"}
	}
	return nil
}

// Upload initiates or resumes a session with a pre-generated stable ID and intent.
// A failed/ambiguous upload is never automatically re-created: reconcile Get(ID)
// and its appProperties/hash first. Each payload is bounded to 128 MiB.
func (c *Client) Upload(ctx context.Context, u UploadRequest) (File, error) {
	ctx, cancelUpload := context.WithTimeout(ctx, uploadTimeout)
	defer cancelUpload()
	if !validID(u.ID) || !validID(u.Intent) || !validText(u.Name, 255) || !validText(u.MIMEType, 127) ||
		strings.HasPrefix(u.MIMEType, "application/vnd.google-apps.") || len(u.Content) > MaxContentBytes {
		return File{}, &Error{Kind: Invalid}
	}
	if u.ChunkBytes < 0 || u.ChunkBytes > MaxContentBytes || u.ChunkBytes%(256<<10) != 0 {
		return File{}, &Error{Kind: Invalid}
	}
	release, err := c.acquireTransfer(ctx)
	if err != nil {
		return File{}, err
	}
	defer release()
	if err := u.checkAuthority(); err != nil {
		return File{}, err
	}
	method, endpoint := http.MethodPost, uploadBase+"/files"
	m := metadata(u.ID, u.Name, u.MIMEType, u.ParentID, u.Intent)
	if u.Update {
		f, err := c.conditionalTarget(ctx, u.ID, u.ETag)
		if err != nil {
			return File{}, err
		}
		if f.MIMEType == FolderMIME {
			return File{}, &Error{Kind: Unsupported}
		}
		if f.ETagSource == "v2" && !c.verifiedV2Upload.Load() {
			return File{}, &Error{Kind: Conflict}
		}
		if f.ETagSource == "v2-native" {
			if !c.nativeV2CAS.Load() || len(u.Content) > MaxConditionalDocumentBytes || u.SessionURL != "" {
				return File{}, &Error{Kind: Conflict, Operation: "native-v2-document-cas-not-proven-or-too-large"}
			}
			return c.nativeV2DocumentCAS(ctx, u)
		}
		method, endpoint = http.MethodPatch, endpoint+"/"+u.ID
		delete(m, "id")
		delete(m, "parents")
	} else {
		if !validID(u.ParentID) {
			return File{}, &Error{Kind: Invalid}
		}
		if err := c.ownedFolder(ctx, u.ParentID); err != nil {
			return File{}, err
		}
	}
	size := strconv.Itoa(len(u.Content))
	location := u.SessionURL
	offset := 0
	if location == "" {
		b, _ := json.Marshal(m)
		headers := http.Header{
			"Content-Type": {"application/json"}, "X-Upload-Content-Type": {u.MIMEType},
			"X-Upload-Content-Length": {size},
		}
		if u.Update {
			headers.Set("If-Match", u.ETag)
		}
		if err := u.checkAuthority(); err != nil {
			return File{}, err
		}
		resp, cancel, err := c.do(ctx, method, endpoint+"?uploadType=resumable&keepRevisionForever=true&fields="+url.QueryEscape(fileFields), bytes.NewReader(b), headers)
		if err != nil {
			return File{}, operationError(err, "upload-start")
		}
		location = resp.Header.Get("Location")
		if resp.StatusCode != http.StatusOK {
			err = responseError(resp)
		}
		resp.Body.Close()
		cancel()
		if err != nil {
			return File{}, operationError(err, "upload-start-response")
		}
		if !validUploadURL(location) {
			return File{}, &Error{Kind: Unsupported}
		}
		if u.PersistSession != nil && u.PersistSession(location) != nil {
			return File{}, &Error{Kind: Incomplete}
		}
	} else {
		if !validUploadURL(location) {
			return File{}, &Error{Kind: Unsupported}
		}
		if err := u.checkAuthority(); err != nil {
			return File{}, err
		}
		resp, cancel, err := c.do(ctx, http.MethodPut, location, nil, http.Header{"Content-Range": {"bytes */" + size}})
		if err != nil {
			return File{}, operationError(err, "upload-status")
		}
		if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
			resp.Body.Close()
			cancel()
			return c.verifyUpload(ctx, u)
		}
		if resp.StatusCode != 308 {
			err = responseError(resp)
		} else if received := resp.Header.Get("Range"); received != "" {
			n, parseErr := strconv.Atoi(strings.TrimPrefix(received, "bytes=0-"))
			if parseErr != nil || !strings.HasPrefix(received, "bytes=0-") || n < 0 || n >= len(u.Content)-1 {
				err = &Error{Kind: Incomplete}
			} else {
				offset = n + 1
			}
		}
		resp.Body.Close()
		cancel()
		if err != nil {
			return File{}, operationError(err, "upload-status-response")
		}
	}
	chunk := c.limiter.effectiveChunkSize(UploadChunkBytes)
	if u.ChunkBytes > 0 {
		chunk = u.ChunkBytes
	}
	chunkRetries := 0
	for {
		if u.ChunkBytes == 0 {
			chunk = c.limiter.effectiveChunkSize(UploadChunkBytes)
		}
		end := min(len(u.Content), offset+chunk)
		headers := http.Header{"Content-Type": {u.MIMEType}, "Content-Range": {"bytes " + strconv.Itoa(offset) + "-" + strconv.Itoa(end-1) + "/" + size}}
		if len(u.Content) == 0 {
			headers.Set("Content-Range", "bytes */0")
		}
		if u.Update {
			headers.Set("If-Match", u.ETag)
		}
		if err := u.checkAuthority(); err != nil {
			return File{}, err
		}
		var chunkBody io.Reader = bytes.NewReader(u.Content[offset:end])
		if c.limiter != nil && c.limiter.Rate() > 0 {
			chunkBody = newLimitedReadSeeker(ctx, u.Content[offset:end], c.limiter)
		}
		resp, cancel, err := c.do(ctx, http.MethodPut, location, chunkBody, headers)
		if err != nil {
			opErr := operationError(err, "upload-chunk")
			if nextOffset, completed, retryErr := c.recoverResumableChunk(ctx, u, location, size, opErr, &chunkRetries); retryErr == nil {
				if completed {
					return c.verifyUpload(ctx, u)
				}
				offset = nextOffset
				continue
			}
			return File{}, opErr
		}
		if resp.StatusCode == 308 {
			acknowledged := resp.Header.Get("Range")
			resp.Body.Close()
			cancel()
			if u.ChunkBytes > 0 || end == len(u.Content) || acknowledged != "bytes=0-"+strconv.Itoa(end-1) {
				return File{}, &Error{Kind: Incomplete, Status: 308}
			}
			offset = end
			chunkRetries = 0
			continue
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
			err = responseError(resp)
			resp.Body.Close()
			cancel()
			opErr := operationError(err, "upload-chunk-response")
			if nextOffset, completed, retryErr := c.recoverResumableChunk(ctx, u, location, size, opErr, &chunkRetries); retryErr == nil {
				if completed {
					return c.verifyUpload(ctx, u)
				}
				offset = nextOffset
				continue
			}
			return File{}, opErr
		}
		var result File
		err = boundedJSON(resp.Body, &result)
		resp.Body.Close()
		cancel()
		if err != nil {
			return File{}, err
		}
		return c.verifyUpload(ctx, u)
	}
}

// recoverResumableChunk handles transient transport/5xx/429 failures mid-upload
// by querying Google Drive's resumable status endpoint (Content-Range: bytes */size)
// so already-committed chunks do not need to be re-uploaded from byte 0.
func (c *Client) recoverResumableChunk(ctx context.Context, u UploadRequest, location, size string, err error, retries *int) (int, bool, error) {
	if u.ChunkBytes > 0 || *retries >= 4 || ctx.Err() != nil {
		return 0, false, err
	}
	var pe *Error
	if !errors.As(err, &pe) {
		return 0, false, err
	}
	transient := pe.Kind == Transport || pe.Kind == Quota || (pe.Status >= 500 && pe.Status <= 504)
	if !transient {
		return 0, false, err
	}
	delay := time.Duration(1<<*retries) * time.Second
	if pe.RetryAfter > delay && pe.RetryAfter <= 15*time.Second {
		delay = pe.RetryAfter
	}
	*retries++
	timer := time.NewTimer(delay)
	select {
	case <-timer.C:
	case <-ctx.Done():
		timer.Stop()
		return 0, false, err
	}
	if authErr := u.checkAuthority(); authErr != nil {
		return 0, false, authErr
	}
	resp, cancel, probeErr := c.do(ctx, http.MethodPut, location, nil, http.Header{"Content-Range": {"bytes */" + size}})
	if probeErr != nil {
		return 0, false, err
	}
	defer cancel()
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		return len(u.Content), true, nil
	}
	if resp.StatusCode != 308 {
		return 0, false, err
	}
	received := resp.Header.Get("Range")
	if received == "" {
		return 0, false, nil
	}
	n, parseErr := strconv.Atoi(strings.TrimPrefix(received, "bytes=0-"))
	if parseErr != nil || !strings.HasPrefix(received, "bytes=0-") || n < 0 || n >= len(u.Content)-1 {
		return 0, false, err
	}
	return n + 1, false, nil
}

func (c *Client) verifyUpload(ctx context.Context, u UploadRequest) (File, error) {
	f, err := c.verifyCreated(ctx, u.ID, u.Intent)
	if err != nil {
		return File{}, err
	}
	switch {
	case f.Size != int64(len(u.Content)):
		return File{}, &Error{Kind: Integrity, Operation: "upload-size"}
	case f.MD5Checksum == "" && f.SHA256Checksum == "":
		return File{}, &Error{Kind: Integrity, Operation: "upload-hash-missing"}
	case !matchesHashes(u.Content, f):
		return File{}, &Error{Kind: Integrity, Operation: "upload-hash"}
	case f.Name != u.Name:
		return File{}, &Error{Kind: Integrity, Operation: "upload-name"}
	case f.MIMEType != u.MIMEType:
		return File{}, &Error{Kind: Integrity, Operation: "upload-mime"}
	case f.Trashed:
		return File{}, &Error{Kind: Integrity, Operation: "upload-trashed"}
	case !u.Update && (len(f.Parents) != 1 || f.Parents[0] != u.ParentID):
		return File{}, &Error{Kind: Integrity, Operation: "upload-parents"}
	}
	return f, nil
}

func validUploadURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == "www.googleapis.com" && u.User == nil && u.Fragment == "" &&
		(u.Path == "/upload/drive/v3/files" || strings.HasPrefix(u.Path, "/upload/drive/v3/files/")) &&
		u.Query().Get("upload_id") != ""
}
