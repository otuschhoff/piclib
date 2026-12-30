// Package driveprovider implements a deliberately narrow Google Drive v3 adapter.
// Credentials stay in process memory; this package has no persistence or logging.
package driveprovider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type ErrorKind string

const (
	Auth        ErrorKind = "auth"
	Quota       ErrorKind = "quota"
	Conflict    ErrorKind = "conflict"
	NotFound    ErrorKind = "notfound"
	Incomplete  ErrorKind = "incomplete"
	Unsupported ErrorKind = "unsupported"
	Invalid     ErrorKind = "invalid"
	Transport   ErrorKind = "transport"
	Integrity   ErrorKind = "integrity"
)

// Error deliberately excludes request URLs, response bodies and underlying errors.
type Error struct {
	Kind       ErrorKind
	Status     int
	RetryAfter time.Duration
	Operation  string
}

func (e *Error) Error() string { return "google drive: " + string(e.Kind) }

func operationError(err error, operation string) error {
	var e *Error
	if errors.As(err, &e) {
		copy := *e
		copy.Operation = operation
		if e.Operation != "" {
			copy.Operation += "/" + e.Operation
		}
		return &copy
	}
	return &Error{Kind: Transport, Operation: operation}
}

const (
	requestTimeout = 30 * time.Second
	mediaTimeout   = 5 * time.Minute
	uploadTimeout  = 10 * time.Minute
	responseLimit  = 2 << 20
	apiBase        = "https://www.googleapis.com/drive/v3"
	uploadBase     = "https://www.googleapis.com/upload/drive/v3"
)

// secureClient accepts a dependency transport for tests, not alternate endpoints.
// Redirects, cookie jars and caller-supplied redirect policies are never inherited.
func secureClient(dependency *http.Client) *http.Client {
	var transport http.RoundTripper
	if dependency != nil && dependency.Transport != nil {
		transport = dependency.Transport
	} else if base, ok := http.DefaultTransport.(*http.Transport); ok {
		cloned := base.Clone()
		cloned.MaxIdleConns = 64
		cloned.MaxIdleConnsPerHost = 32
		cloned.IdleConnTimeout = 90 * time.Second
		transport = cloned
	} else {
		transport = http.DefaultTransport
	}
	return &http.Client{
		Transport: transport,
		Timeout:   mediaTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func boundedJSON(r io.Reader, dst any) error {
	b, err := io.ReadAll(io.LimitReader(r, responseLimit+1))
	if err != nil || len(b) > responseLimit {
		return &Error{Kind: Incomplete}
	}
	if json.Unmarshal(b, dst) != nil {
		return &Error{Kind: Incomplete}
	}
	return nil
}

func responseError(resp *http.Response) error {
	kind := Transport
	switch resp.StatusCode {
	case 401:
		kind = Auth
	case 403:
		kind = Auth
		// Read only enough to classify documented reasons. Never retain messages.
		var body struct {
			Error struct {
				Errors []struct{ Reason string }
			}
		}
		if boundedJSON(resp.Body, &body) == nil {
			for _, e := range body.Error.Errors {
				switch e.Reason {
				case "rateLimitExceeded", "userRateLimitExceeded", "dailyLimitExceeded", "storageQuotaExceeded":
					kind = Quota
				}
			}
		}
	case 404, 410:
		kind = NotFound
	case 409, 412:
		kind = Conflict
	case 429:
		kind = Quota
	}
	var retry time.Duration
	if seconds, err := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 64); err == nil && seconds > 0 {
		if seconds > 120 {
			seconds = 120
		}
		retry = time.Duration(seconds) * time.Second
	} else if date, err := http.ParseTime(resp.Header.Get("Retry-After")); err == nil {
		retry = time.Until(date)
		if retry < 0 {
			retry = 0
		}
		if retry > 2*time.Minute {
			retry = 2 * time.Minute
		}
	}
	return &Error{Kind: kind, Status: resp.StatusCode, RetryAfter: retry}
}

func request(ctx context.Context, client *http.Client, method, endpoint string, body io.Reader, headers http.Header) (*http.Response, context.CancelFunc, error) {
	timeout := requestTimeout
	if (method == http.MethodGet && strings.Contains(endpoint, "?alt=media")) ||
		(method == http.MethodPut && strings.HasPrefix(endpoint, uploadBase+"/")) {
		timeout = mediaTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		cancel()
		return nil, func() {}, &Error{Kind: Invalid}
	}
	req.Header = headers.Clone()
	if sized, ok := body.(interface{ ContentLength() int64 }); ok {
		req.ContentLength = sized.ContentLength()
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		return nil, func() {}, &Error{Kind: Transport}
	}
	return resp, cancel, nil
}
