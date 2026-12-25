package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nicolasacchi/clicore/redact"
)

const (
	DefaultBaseURL  = "https://a.klaviyo.com/api"
	DefaultRevision = "2026-10-15"
	MaxRetries      = 3
	MaxPages        = 50
	Timeout         = 30 * time.Second
	// MaxRetryAfter caps how long a Retry-After header can make us wait.
	MaxRetryAfter = 60 * time.Second
	ContentType   = "application/vnd.api+json"
)

type Client struct {
	http       *http.Client
	apiKey     string
	baseURL    string
	revision   string
	verbose    bool
	maxRetries int
	dryRun     bool
	dryOut     io.Writer
}

// ErrDryRun is returned instead of sending a state-changing request when
// dry-run mode is on. The preview has already been printed; callers should
// treat it as a successful (exit 0) outcome.
var ErrDryRun = errors.New("dry-run: no changes made")

// SetDryRun turns dry-run mode on or off. While on, every state-changing
// request is printed to out (os.Stdout when nil) and NOT sent; reads still run.
func (c *Client) SetDryRun(on bool, out io.Writer) {
	c.dryRun = on
	if out == nil {
		out = os.Stdout
	}
	c.dryOut = out
}

// JSONAPIResponse represents a Klaviyo JSON:API response.
type JSONAPIResponse struct {
	Data     json.RawMessage `json:"data"`
	Included json.RawMessage `json:"included,omitempty"`
	Links    *Links          `json:"links,omitempty"`
	Errors   []ErrorEntry    `json:"errors,omitempty"`
}

type Links struct {
	Self string `json:"self,omitempty"`
	Next string `json:"next,omitempty"`
	Prev string `json:"prev,omitempty"`
}

type ErrorEntry struct {
	ID     string `json:"id"`
	Status any    `json:"status"`
	Code   string `json:"code"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

func New(apiKey, baseURL, revision string, verbose bool) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if revision == "" {
		revision = DefaultRevision
	}
	return &Client{
		http:       &http.Client{Timeout: Timeout},
		apiKey:     apiKey,
		baseURL:    strings.TrimRight(baseURL, "/"),
		revision:   revision,
		verbose:    verbose,
		maxRetries: MaxRetries,
	}
}

// Get performs a single-page GET request.
func (c *Client) Get(ctx context.Context, path string, params url.Values) (*JSONAPIResponse, error) {
	u := c.buildURL(path, params)
	return c.doRequest(ctx, http.MethodGet, u, nil, false)
}

// GetAll performs an auto-paginating GET, following links.next.
// maxResults of 0 means unlimited (up to MaxPages pages). When MaxPages is hit
// while more pages exist and maxResults is not satisfied, the rows fetched so
// far are returned together with a "truncated" APIError and a stderr warning.
func (c *Client) GetAll(ctx context.Context, path string, params url.Values, maxResults int) (json.RawMessage, error) {
	data, _, err := c.GetAllMore(ctx, path, params, maxResults)
	return data, err
}

// GetAllMore is GetAll that also reports whether more rows exist beyond the
// returned ones because pagination stopped on the maxResults cap.
func (c *Client) GetAllMore(ctx context.Context, path string, params url.Values, maxResults int) (json.RawMessage, bool, error) {
	u := c.buildURL(path, params)

	var allItems []json.RawMessage

	for page := 0; page < MaxPages; page++ {
		resp, err := c.doRequest(ctx, http.MethodGet, u, nil, false)
		if err != nil {
			if len(allItems) > 0 {
				return mergeItems(allItems), false, err
			}
			return nil, false, err
		}

		// Parse data — could be array or single object
		var items []json.RawMessage
		if err := json.Unmarshal(resp.Data, &items); err != nil {
			// Single object, return as-is
			return resp.Data, false, nil
		}
		allItems = append(allItems, items...)

		// Check max results cap
		if maxResults > 0 && len(allItems) >= maxResults {
			more := len(allItems) > maxResults || (resp.Links != nil && resp.Links.Next != "")
			allItems = allItems[:maxResults]
			return mergeItems(allItems), more, nil
		}

		// Check for next page
		if resp.Links == nil || resp.Links.Next == "" {
			break
		}
		if page == MaxPages-1 {
			return mergeItems(allItems), true, truncatedError(len(allItems))
		}
		u = resp.Links.Next
	}

	return mergeItems(allItems), false, nil
}

// Post performs a POST request with a JSON body.
func (c *Client) Post(ctx context.Context, path string, body any) (*JSONAPIResponse, error) {
	u := c.buildURL(path, nil)
	return c.doJSON(ctx, http.MethodPost, u, body, false)
}

// PostRead performs a POST that only reads (report / aggregate / render
// endpoints). It is exempt from dry-run and safe to retry on network errors
// and 5xx.
func (c *Client) PostRead(ctx context.Context, path string, body any) (*JSONAPIResponse, error) {
	u := c.buildURL(path, nil)
	return c.doJSON(ctx, http.MethodPost, u, body, true)
}

// Patch performs a PATCH request with a JSON body.
func (c *Client) Patch(ctx context.Context, path string, body any) (*JSONAPIResponse, error) {
	u := c.buildURL(path, nil)
	return c.doJSON(ctx, http.MethodPatch, u, body, false)
}

// AggregateAll posts a metric-aggregates query and follows links.next, which
// takes the same body again. It returns the first response with the rows of
// every page in data.attributes.data, and whether more rows exist beyond
// maxResults (0 = no cap). When MaxPages is hit, the rows fetched so far come
// with a "truncated" APIError, as in GetAllMore.
func (c *Client) AggregateAll(ctx context.Context, body any, maxResults int) (*JSONAPIResponse, bool, error) {
	u := c.buildURL("metric-aggregates", nil)
	var first *JSONAPIResponse
	var rows []json.RawMessage
	for page := 1; ; page++ {
		resp, err := c.doJSON(ctx, http.MethodPost, u, body, true)
		if err != nil {
			return nil, false, err
		}
		items, err := aggregateRows(resp.Data)
		if err != nil {
			return nil, false, err
		}
		rows = append(rows, items...)
		if first == nil {
			first = resp
		}
		next := ""
		if resp.Links != nil {
			next = resp.Links.Next
		}
		if maxResults > 0 && len(rows) >= maxResults {
			more := len(rows) > maxResults || next != ""
			merged, err := withAggregateRows(first, rows[:maxResults])
			return merged, more, err
		}
		if next == "" {
			merged, err := withAggregateRows(first, rows)
			return merged, false, err
		}
		if page == MaxPages {
			merged, err := withAggregateRows(first, rows)
			if err != nil {
				return nil, false, err
			}
			return merged, true, truncatedError(len(rows))
		}
		u = next
	}
}

func truncatedError(rows int) *APIError {
	return &APIError{
		Kind:   "truncated",
		Detail: fmt.Sprintf("stopped after %d pages (%d rows); more exist", MaxPages, rows),
		Hint:   "narrow the query with filters; --max-results does not raise the page cap",
	}
}

// Delete performs a DELETE request.
func (c *Client) Delete(ctx context.Context, path string) error {
	u := c.buildURL(path, nil)
	_, err := c.doRequest(ctx, http.MethodDelete, u, nil, false)
	return err
}

// DeleteWithBody performs a DELETE request with a JSON body. The relationship
// endpoints need it: the body names the resources to unlink.
func (c *Client) DeleteWithBody(ctx context.Context, path string, body any) error {
	_, err := c.doJSON(ctx, http.MethodDelete, c.buildURL(path, nil), body, false)
	return err
}

func (c *Client) buildURL(path string, params url.Values) string {
	// If path is already a full URL (pagination links), use directly
	if strings.HasPrefix(path, "http") {
		return path
	}
	u := c.baseURL + "/" + strings.TrimLeft(path, "/")
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	return u
}

func (c *Client) doJSON(ctx context.Context, method, rawURL string, body any, readOnly bool) (*JSONAPIResponse, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		return nil, fmt.Errorf("encode request body: %w", err)
	}
	return c.doRequest(ctx, method, rawURL, &buf, readOnly)
}

// isWrite reports whether a request changes server state. Explicit read-only
// POSTs (readOnly) are not writes.
func isWrite(method string, readOnly bool) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return !readOnly
}

// canRetryUnsafe reports whether transport errors and 5xx may be retried:
// only idempotent methods and explicitly read-only POSTs. (429 is always
// retryable: the server did not process the request.)
func canRetryUnsafe(method string, readOnly bool) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions:
		return true
	}
	return readOnly
}

func (c *Client) doRequest(ctx context.Context, method, rawURL string, body io.Reader, readOnly bool) (*JSONAPIResponse, error) {
	// Read body into buffer if present, so we can retry
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = io.ReadAll(body)
		if err != nil {
			return nil, fmt.Errorf("read request body: %w", err)
		}
	}

	// Dry-run chokepoint: every state-changing request passes through here.
	if c.dryRun && isWrite(method, readOnly) {
		out := c.dryOut
		if out == nil {
			out = os.Stdout
		}
		_, _ = fmt.Fprintf(out, "--dry-run: would %s %s, no changes made\n", method, redact.URL(rawURL))
		if len(bodyBytes) > 0 {
			_, _ = fmt.Fprintf(out, "%s\n", redactBody(bodyBytes))
		}
		return nil, ErrDryRun
	}

	if c.verbose {
		fmt.Fprintf(os.Stderr, "> %s %s\n", method, redact.URL(rawURL))
		if len(bodyBytes) > 0 {
			fmt.Fprintf(os.Stderr, "> Body: %s\n", redactBody(bodyBytes))
		}
	}

	start := time.Now()
	resp, err := c.doWithRetry(ctx, method, rawURL, bodyBytes, readOnly)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	elapsed := time.Since(start)

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if c.verbose {
		fmt.Fprintf(os.Stderr, "< %d %s (%s, %s)\n", resp.StatusCode, http.StatusText(resp.StatusCode), elapsed.Round(time.Millisecond), humanBytes(len(respBody)))
	}

	// Handle error responses
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if c.verbose {
			fmt.Fprintf(os.Stderr, "< Body: %s\n", redactBody(respBody))
		}
		return nil, c.parseError(respBody, resp.StatusCode)
	}

	// Klaviyo answers an accepted write with no body: 204, or 202 for events
	// and bulk jobs. A read that comes back empty is still an error.
	if resp.StatusCode == http.StatusNoContent ||
		(isWrite(method, readOnly) && len(bytes.TrimSpace(respBody)) == 0) {
		return &JSONAPIResponse{}, nil
	}

	var apiResp JSONAPIResponse
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		return nil, fmt.Errorf("unexpected response format: %w", err)
	}
	return &apiResp, nil
}

// secretKeyRe finds the signing secret of a webhook, a key that the shared
// redact package does not know.
var secretKeyRe = regexp.MustCompile(`"secret_key"\s*:\s*"(?:[^"\\]|\\.)*"`)

// redactBody is redact.Body that also masks secret_key.
func redactBody(b []byte) string {
	return redact.Body(secretKeyRe.ReplaceAll(b, []byte(`"secret_key":"`+redact.Marker+`"`)))
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Klaviyo-API-Key "+c.apiKey)
	req.Header.Set("Revision", c.revision)
	req.Header.Set("Accept", ContentType)
	if req.Body != nil {
		req.Header.Set("Content-Type", ContentType)
	}
}

func (c *Client) doWithRetry(ctx context.Context, method, rawURL string, bodyBytes []byte, readOnly bool) (*http.Response, error) {
	var lastErr error
	safe := canRetryUnsafe(method, readOnly)
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		var bodyReader io.Reader
		if len(bodyBytes) > 0 {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		c.setHeaders(req)

		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("request failed: %w", err)
			if !safe || attempt == c.maxRetries {
				return nil, lastErr
			}
			delay := retryDelay(attempt, "")
			if c.verbose {
				fmt.Fprintf(os.Stderr, "! request error, retrying in %s (attempt %d/%d)\n", delay, attempt+1, c.maxRetries)
			}
			select {
			case <-time.After(delay):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		// Retry on 429 (any method) and on 5xx (idempotent / read-only only).
		if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && safe) {
			_ = resp.Body.Close()
			if attempt == c.maxRetries {
				return nil, &APIError{
					StatusCode: resp.StatusCode,
					Title:      http.StatusText(resp.StatusCode),
					Detail:     fmt.Sprintf("failed after %d retries", c.maxRetries),
				}
			}
			delay := retryDelay(attempt, resp.Header.Get("Retry-After"))
			if c.verbose {
				fmt.Fprintf(os.Stderr, "! %d %s, retrying in %s (attempt %d/%d)\n",
					resp.StatusCode, http.StatusText(resp.StatusCode), delay, attempt+1, c.maxRetries)
			}
			select {
			case <-time.After(delay):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		return resp, nil
	}
	return nil, lastErr
}

func (c *Client) parseError(body []byte, statusCode int) *APIError {
	apiErr := &APIError{StatusCode: statusCode}

	// Try Klaviyo's JSON:API error format
	var errResp struct {
		Errors []ErrorEntry `json:"errors"`
	}
	if json.Unmarshal(body, &errResp) == nil && len(errResp.Errors) > 0 {
		e := errResp.Errors[0]
		apiErr.Code = e.Code
		apiErr.Title = e.Title
		apiErr.Detail = e.Detail
	}

	if apiErr.Detail == "" && apiErr.Title == "" {
		switch statusCode {
		case 401:
			apiErr.Detail = "authentication failed — check KLAVIYO_API_KEY env var or --api-key flag"
		case 403:
			apiErr.Detail = "forbidden — your API key may not have access to this resource"
		case 404:
			apiErr.Detail = "resource not found"
		default:
			apiErr.Detail = http.StatusText(statusCode)
		}
	}

	apiErr.Hint = hintForError(statusCode)
	return apiErr
}

// retryBase is the exponential-backoff unit (a var so tests can shrink it).
var retryBase = time.Second

func retryDelay(attempt int, retryAfter string) time.Duration {
	if retryAfter != "" {
		if seconds, err := strconv.Atoi(retryAfter); err == nil && seconds > 0 {
			d := time.Duration(seconds) * time.Second
			if d > MaxRetryAfter {
				d = MaxRetryAfter
			}
			return d
		}
	}
	base := time.Duration(math.Pow(2, float64(attempt))) * retryBase
	jitter := time.Duration(rand.IntN(500)) * time.Millisecond
	return base + jitter
}

func hintForError(statusCode int) string {
	switch statusCode {
	case 401:
		return "check your API key: --api-key flag, KLAVIYO_API_KEY env, or 'kv config list'"
	case 403:
		return "your API key may lack the required scopes for this endpoint"
	case 429:
		return "rate limited — reduce request frequency or wait a moment"
	}
	return ""
}

func humanBytes(b int) string {
	if b < 1024 {
		return fmt.Sprintf("%dB", b)
	}
	kb := float64(b) / 1024
	if kb < 1024 {
		return fmt.Sprintf("%.1fKB", kb)
	}
	return fmt.Sprintf("%.1fMB", kb/1024)
}

func mergeItems(items []json.RawMessage) json.RawMessage {
	if len(items) == 0 {
		return json.RawMessage("[]")
	}
	result := []byte("[")
	for i, item := range items {
		if i > 0 {
			result = append(result, ',')
		}
		result = append(result, item...)
	}
	result = append(result, ']')
	return json.RawMessage(result)
}
