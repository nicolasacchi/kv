package commands

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nicolasacchi/kv/internal/config"
)

// An unknown --project must stop every command, also with a key in the
// environment: the request would go to another account.
func TestUnknownProjectStopsTheCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KLAVIYO_API_KEY", "env-key")
	if err := config.AddProject("main", "pk_example", ""); err != nil {
		t.Fatal(err)
	}
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	apiBaseURL = srv.URL
	t.Cleanup(func() {
		apiBaseURL = ""
		resetFlags(rootCmd)
	})
	for _, args := range [][]string{
		{"lists", "list"},
		{"profiles", "create", "--email", "user@example.com", "--yes"},
		{"config", "current"},
	} {
		resetFlags(rootCmd)
		_, err := runKV(t, append([]string{"--project", "typo"}, args...)...)
		if err == nil || !strings.Contains(err.Error(), `"typo" not found`) {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	if requests != 0 {
		t.Errorf("%d requests sent", requests)
	}
}
