package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/nicolasacchi/kv/internal/client"
)

// capture runs fn with os.Stdout/os.Stderr redirected and returns both.
func capture(t *testing.T, fn func()) (string, string) {
	t.Helper()
	oo, oe := os.Stdout, os.Stderr
	ro, wo, _ := os.Pipe()
	re, we, _ := os.Pipe()
	os.Stdout, os.Stderr = wo, we
	fn()
	os.Stdout, os.Stderr = oo, oe
	wo.Close()
	we.Close()
	so, _ := io.ReadAll(ro)
	se, _ := io.ReadAll(re)
	return string(so), string(se)
}

func resetListFlags(t *testing.T) {
	t.Helper()
	om, oj := maxResultsFlag, jsonFlag
	maxResultsFlag, jsonFlag = 0, true
	t.Cleanup(func() { maxResultsFlag, jsonFlag = om, oj })
}

func TestPrintListAgentCapNote(t *testing.T) {
	resetListFlags(t)
	t.Setenv("CLAUDECODE", "1")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rows []string
		for i := 0; i < 60; i++ {
			rows = append(rows, fmt.Sprintf(`{"id":"%d"}`, i))
		}
		fmt.Fprintf(w, `{"data":[%s],"links":{"next":"%s/lists?p=2"}}`, strings.Join(rows, ","), srv.URL)
	}))
	defer srv.Close()
	c := client.New("k", srv.URL, "", false)
	var err error
	_, se := capture(t, func() { err = printList("lists", c, context.Background(), "lists", nil) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(se, "output capped to 100 rows") || !strings.Contains(se, "--max-results") {
		t.Fatalf("want agent cap note on stderr, got %q", se)
	}
}

func TestPrintListTruncatedPrintsPartialArrayOnly(t *testing.T) {
	resetListFlags(t)
	t.Setenv("CLAUDECODE", "")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"data":[{"id":"a"}],"links":{"next":"%s/lists?p=2"}}`, srv.URL)
	}))
	defer srv.Close()
	c := client.New("k", srv.URL, "", false)
	var err error
	so, _ := capture(t, func() { err = printList("lists", c, context.Background(), "lists", nil) })
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != "truncated" {
		t.Fatalf("want truncated error, got %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(so), "[") || strings.Contains(so, `"error"`) {
		t.Fatalf("stdout must be the partial array only, got %q", so)
	}
}
