package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func fastRetries(t *testing.T) {
	orig := retryBase
	retryBase = time.Millisecond
	t.Cleanup(func() { retryBase = orig })
}

func TestRetryAfterCapped(t *testing.T) {
	if got := retryDelay(0, "3600"); got != MaxRetryAfter {
		t.Fatalf("Retry-After 3600 should cap at %s, got %s", MaxRetryAfter, got)
	}
	if got := retryDelay(0, "5"); got != 5*time.Second {
		t.Fatalf("Retry-After 5 should be honoured, got %s", got)
	}
}

func TestPost5xxNotRetried(t *testing.T) {
	fastRetries(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	c := New("k", srv.URL, "", false)
	if _, err := c.Post(context.Background(), "events", map[string]any{"a": 1}); err == nil {
		t.Fatal("expected error")
	}
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Fatalf("POST 502 must not be retried, got %d requests", n)
	}
}

func TestPostReadAnd5xxRetried(t *testing.T) {
	fastRetries(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	c := New("k", srv.URL, "", false)
	if _, err := c.PostRead(context.Background(), "metric-aggregates", map[string]any{}); err != nil {
		t.Fatalf("read-only POST should be retried: %v", err)
	}
	if n := atomic.LoadInt32(&hits); n != 2 {
		t.Fatalf("want 2 requests, got %d", n)
	}
}

func TestPost429Retried(t *testing.T) {
	fastRetries(t)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()
	c := New("k", srv.URL, "", false)
	if _, err := c.Post(context.Background(), "events", map[string]any{}); err != nil {
		t.Fatalf("429 should be retried for POST: %v", err)
	}
	if n := atomic.LoadInt32(&hits); n != 2 {
		t.Fatalf("want 2 requests, got %d", n)
	}
}

type failTransport struct{ calls int32 }

func (f *failTransport) RoundTrip(*http.Request) (*http.Response, error) {
	atomic.AddInt32(&f.calls, 1)
	return nil, errors.New("connection reset")
}

func TestNetworkErrorRetryByMethod(t *testing.T) {
	fastRetries(t)
	cases := []struct {
		name  string
		do    func(c *Client) error
		calls int32
	}{
		{"POST not retried", func(c *Client) error { _, err := c.Post(context.Background(), "events", map[string]any{}); return err }, 1},
		{"PATCH not retried", func(c *Client) error {
			_, err := c.Patch(context.Background(), "lists/1", map[string]any{})
			return err
		}, 1},
		{"read-only POST retried", func(c *Client) error {
			_, err := c.PostRead(context.Background(), "metric-aggregates", map[string]any{})
			return err
		}, int32(MaxRetries + 1)},
		{"GET retried", func(c *Client) error { _, err := c.Get(context.Background(), "lists", nil); return err }, int32(MaxRetries + 1)},
		{"DELETE retried", func(c *Client) error { return c.Delete(context.Background(), "lists/1") }, int32(MaxRetries + 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ft := &failTransport{}
			c := New("k", "http://example.invalid", "", false)
			c.http = &http.Client{Transport: ft}
			if err := tc.do(c); err == nil {
				t.Fatal("expected error")
			}
			if ft.calls != tc.calls {
				t.Fatalf("want %d attempts, got %d", tc.calls, ft.calls)
			}
		})
	}
}

func TestDryRunBlocksWritesOnly(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	var out bytes.Buffer
	c := New("k", srv.URL, "", false)
	c.SetDryRun(true, &out)
	ctx := context.Background()

	if _, err := c.Post(ctx, "events", map[string]any{"x": 1}); !errors.Is(err, ErrDryRun) {
		t.Fatalf("Post: want ErrDryRun, got %v", err)
	}
	if _, err := c.Patch(ctx, "lists/1", map[string]any{}); !errors.Is(err, ErrDryRun) {
		t.Fatalf("Patch: want ErrDryRun, got %v", err)
	}
	if err := c.Delete(ctx, "lists/1"); !errors.Is(err, ErrDryRun) {
		t.Fatalf("Delete: want ErrDryRun, got %v", err)
	}
	if len(methods) != 0 {
		t.Fatalf("writes reached the server: %v", methods)
	}
	if _, err := c.Get(ctx, "lists", nil); err != nil {
		t.Fatalf("Get must work under dry-run: %v", err)
	}
	if _, err := c.PostRead(ctx, "metric-aggregates", map[string]any{}); err != nil {
		t.Fatalf("PostRead must work under dry-run: %v", err)
	}
	if len(methods) != 2 {
		t.Fatalf("want 2 reads at the server, got %v", methods)
	}
	if !bytes.Contains(out.Bytes(), []byte("would POST")) || !bytes.Contains(out.Bytes(), []byte(`"x":1`)) {
		t.Fatalf("preview missing method/body: %q", out.String())
	}
}

func TestGetAllTruncatedAtMaxPages(t *testing.T) {
	var srv *httptest.Server
	var hits int32
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&hits, 1)
		fmt.Fprintf(w, `{"data":[{"id":"%d"}],"links":{"next":"%s/lists?p=%d"}}`, n, srv.URL, n+1)
	}))
	defer srv.Close()
	c := New("k", srv.URL, "", false)
	data, err := c.GetAll(context.Background(), "lists", nil, 0)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != "truncated" {
		t.Fatalf("want truncated APIError, got %v", err)
	}
	if n := atomic.LoadInt32(&hits); n != MaxPages {
		t.Fatalf("want %d pages, got %d", MaxPages, n)
	}
	if !bytes.Contains(data, []byte(`"id":"50"`)) {
		t.Fatalf("rows fetched so far must still be returned")
	}
}

func TestGetAllStopsAtLimitWithoutError(t *testing.T) {
	var srv *httptest.Server
	var hits int32
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&hits, 1)
		fmt.Fprintf(w, `{"data":[{"id":"%d"},{"id":"b%d"}],"links":{"next":"%s/lists?p=%d"}}`, n, n, srv.URL, n+1)
	}))
	defer srv.Close()
	c := New("k", srv.URL, "", false)
	if _, err := c.GetAll(context.Background(), "lists", nil, 3); err != nil {
		t.Fatalf("limit reached must not error: %v", err)
	}
	if n := atomic.LoadInt32(&hits); n != 2 {
		t.Fatalf("should stop after 2 pages, got %d", n)
	}
}
