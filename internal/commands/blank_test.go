package commands

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/spf13/cobra"
)

// A blank filter must not return every row, nor a blank ID the whole
// collection: they fail before any request.
func TestBlankValuesAreRefused(t *testing.T) {
	for _, tt := range []struct {
		want string
		args []string
	}{
		{"--email", []string{"profiles", "list", "--email", ""}},
		{"--phone", []string{"profiles", "list", "--phone", " "}},
		{"argument 1", []string{"profiles", "get", ""}},
		{"argument 1", []string{"profiles", "get", " "}},
		{"argument 1", []string{"lists", "delete", "", "--yes"}},
		{"--profile-id", []string{"events", "list", "--profile-id", ""}},
		{"--metric-id", []string{"events", "list", "--profile-id", "P1", "--metric-id", ""}},
		{"--since", []string{"events", "list", "--since", ""}},
		{"--integration", []string{"metrics", "list", "--integration", ""}},
		{"--filter", []string{"metrics", "aggregates", "M1", "--start", "2024-06-01", "--end", "2024-06-02", "--filter", ""}},
		{"--status", []string{"flows", "list", "--status", ""}},
		{"--project", []string{"profiles", "list", "--project", ""}},
	} {
		_, _, got, err := runAPI(t, func(http.ResponseWriter, *http.Request) {}, tt.args...)
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) || apiErr.ExitCode() != 3 || !strings.Contains(err.Error(), tt.want+" is blank") || !strings.Contains(err.Error(), "shell variable") {
			t.Errorf("%q: err = %v", tt.args, err)
		}
		if len(got) != 0 {
			t.Errorf("%q: requests = %+v", tt.args, got)
		}
	}
}

func TestBlankValuesThatStayValid(t *testing.T) {
	if err := refuseBlank(&cobra.Command{Use: cobra.ShellCompRequestCmd}, []string{""}); err != nil {
		t.Errorf("shell completion: err = %v", err)
	}
	args := []string{"profiles", "list", "--jq", "", "--api-key", ""}
	if _, _, _, err := runAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[]}`)
	}, args...); err != nil {
		t.Errorf("%q: err = %v", args, err)
	}
}
