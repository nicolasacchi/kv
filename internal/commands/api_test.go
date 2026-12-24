package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/nicolasacchi/kv/internal/client"
)

type sentRequest struct {
	method, path, contentType, body string
}

// runAPI runs a kv command line against handler and returns stdout, stderr, the
// requests received and the error.
func runAPI(t *testing.T, handler http.HandlerFunc, args ...string) (string, string, []sentRequest, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KLAVIYO_API_KEY", "pk_example")
	var got []sentRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, sentRequest{r.Method, r.URL.RequestURI(), r.Header.Get("Content-Type"), strings.TrimSpace(string(b))})
		handler(w, r)
	}))
	defer srv.Close()
	orig := apiBaseURL
	apiBaseURL = srv.URL
	defer func() { apiBaseURL = orig }()

	var leaves []*cobra.Command
	leafCommands(rootCmd, &leaves)
	defer func() {
		for _, l := range leaves {
			resetFlags(l)
		}
	}()
	rootCmd.SetArgs(args)
	var err error
	so, se := capture(t, func() { err = rootCmd.Execute() })
	return so, se, got, err
}

func aggregatePage(from, n int, next string) string {
	var rows []string
	for i := from; i < from+n; i++ {
		rows = append(rows, fmt.Sprintf(`{"dimensions":["g%d"],"measurements":{"count":[1,%d]}}`, i, i))
	}
	return fmt.Sprintf(`{"data":{"type":"metric-aggregate","id":"a1","attributes":{"dates":["2024-06-01T00:00:00+00:00","2024-06-02T00:00:00+00:00"],"data":[%s]}},"links":{"next":%s}}`,
		strings.Join(rows, ","), next)
}

func TestMetricsAggregatesDatesAndPages(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page_cursor") == "" {
			fmt.Fprint(w, aggregatePage(0, 3, fmt.Sprintf(`"http://%s/metric-aggregates?page_cursor=c2"`, r.Host)))
			return
		}
		fmt.Fprint(w, aggregatePage(3, 2, "null"))
	}
	base := []string{"metrics", "aggregates", "M1", "--start", "2024-06-01", "--end", "2024-06-03", "--by", "$message"}
	tests := []struct {
		name     string
		agent    string
		args     []string
		rows     int
		requests int
		note     string
	}{
		{"every page", "", nil, 5, 2, ""},
		{"every page, agent", "1", nil, 5, 2, ""},
		{"cap inside a page", "", []string{"--max-results", "4"}, 4, 2, "output capped to 4 rows"},
		{"cap at a page end", "", []string{"--max-results", "3"}, 3, 1, "output capped to 3 rows"},
		{"cap not reached", "", []string{"--max-results", "9"}, 5, 2, ""},
		{"first page only", "", []string{"--no-paginate"}, 3, 1, "first page only"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CLAUDECODE", tt.agent)
			so, se, got, err := runAPI(t, handler, append(slices.Clone(base), tt.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			var rows []struct {
				Dimensions   []string
				Dates        []string
				Measurements map[string][]float64
			}
			if err := json.Unmarshal([]byte(so), &rows); err != nil {
				t.Fatalf("%v: %s", err, so)
			}
			if len(rows) != tt.rows || len(got) != tt.requests {
				t.Fatalf("rows=%d requests=%d, want %d and %d", len(rows), len(got), tt.rows, tt.requests)
			}
			for i, r := range rows {
				if len(r.Dates) != 2 || r.Dates[1] != "2024-06-02T00:00:00+00:00" || r.Dimensions[0] != fmt.Sprintf("g%d", i) || r.Measurements["count"][1] != float64(i) {
					t.Errorf("row %d = %+v", i, r)
				}
			}
			for _, r := range got {
				if r.method != http.MethodPost || r.body != got[0].body {
					t.Errorf("every page must be a POST of the same body, got %+v", r)
				}
			}
			if (tt.note == "" && se != "") || !strings.Contains(se, tt.note) {
				t.Errorf("stderr = %q, want %q", se, tt.note)
			}
		})
	}

	t.Run("raw keeps the resource and has every row", func(t *testing.T) {
		t.Setenv("CLAUDECODE", "")
		so, _, _, err := runAPI(t, handler, append(slices.Clone(base), "--raw")...)
		if err != nil {
			t.Fatal(err)
		}
		var res struct {
			ID         string
			Attributes struct{ Dates, Data []any }
		}
		if err := json.Unmarshal([]byte(so), &res); err != nil {
			t.Fatal(err)
		}
		if res.ID != "a1" || len(res.Attributes.Dates) != 2 || len(res.Attributes.Data) != 5 {
			t.Errorf("raw = %+v", res)
		}
	})

	t.Run("page cap", func(t *testing.T) {
		t.Setenv("CLAUDECODE", "")
		endless := func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, aggregatePage(0, 1, fmt.Sprintf(`"http://%s/metric-aggregates?page_cursor=x"`, r.Host)))
		}
		so, _, got, err := runAPI(t, endless, base...)
		if !isTruncated(err) || len(got) != client.MaxPages {
			t.Fatalf("err=%v requests=%d", err, len(got))
		}
		var rows []any
		if json.Unmarshal([]byte(so), &rows) != nil || len(rows) != client.MaxPages {
			t.Errorf("the rows read must still be printed, got %d", len(rows))
		}
	})
}

func TestListNotesAnExplicitCap(t *testing.T) {
	handler := func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[{"type":"tag","id":"1"},{"type":"tag","id":"2"},{"type":"tag","id":"3"}]}`)
	}
	t.Setenv("CLAUDECODE", "1")
	so, se, _, err := runAPI(t, handler, "tags", "list", "--max-results", "2")
	if err != nil || strings.Count(so, `"id"`) != 2 {
		t.Fatalf("err=%v stdout=%s", err, so)
	}
	if !strings.Contains(se, "capped to 2 rows (--max-results)") || strings.Contains(se, "CLAUDECODE") {
		t.Errorf("stderr = %q", se)
	}
	if _, se, _, _ = runAPI(t, handler, "tags", "list", "--max-results", "3"); se != "" {
		t.Errorf("nothing was left out, stderr = %q", se)
	}
}

func TestListsLeaveOutBulkyFields(t *testing.T) {
	const templates = `{"data":[{"type":"template","id":"T1","attributes":{"name":"Welcome","html":"<p>","text":"p","amp":null}}]}`
	const segments = `{"data":[{"type":"segment","id":"S1","attributes":{"name":"Buyers","definition":{"condition_groups":[]}}}]}`
	tests := []struct {
		cmd, body string
		bulky     []string
	}{
		{"templates", templates, []string{"html", "text", "amp"}},
		{"segments", segments, []string{"definition"}},
	}
	for _, tt := range tests {
		handler := func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, tt.body) }
		for _, extra := range [][]string{nil, {"--no-paginate"}, {"--full"}, {"--raw"}} {
			so, se, _, err := runAPI(t, handler, append([]string{tt.cmd, "list"}, extra...)...)
			if err != nil || !strings.Contains(so, `"name"`) {
				t.Fatalf("%s %v: %v %s", tt.cmd, extra, err, so)
			}
			keep := slices.Contains(extra, "--full") || slices.Contains(extra, "--raw")
			for _, f := range tt.bulky {
				if strings.Contains(so, `"`+f+`"`) != keep {
					t.Errorf("%s list %v: field %s kept=%v, want %v", tt.cmd, extra, f, !keep, keep)
				}
			}
			if strings.Contains(se, strings.Join(tt.bulky, ", ")+"; pass --full") == keep {
				t.Errorf("%s list %v: stderr = %q", tt.cmd, extra, se)
			}
		}
		// A single resource keeps everything.
		one := func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, strings.NewReplacer("[{\"type\"", "{\"type\"", "}}]}", "}}}").Replace(tt.body))
		}
		if so, _, _, err := runAPI(t, one, tt.cmd, "get", "X"); err != nil || !strings.Contains(so, `"`+tt.bulky[0]+`"`) {
			t.Errorf("%s get: %v %s", tt.cmd, err, so)
		}
	}
}

func TestAcceptedWritesWithNoBody(t *testing.T) {
	payload := filepath.Join(t.TempDir(), "events.json")
	if err := os.WriteFile(payload, []byte(`{"data":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	accepted := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) }
	for _, args := range [][]string{
		{"events", "create", "--metric-name", "Demo", "--profile-email", "jane@example.com"},
		{"events", "bulk-create", "--payload", payload},
		{"privacy", "request-deletion", "--email", "jane@example.com", "--yes"},
	} {
		so, _, got, err := runAPI(t, accepted, args...)
		if err != nil || strings.TrimSpace(so) != "null" || len(got) != 1 {
			t.Errorf("%v: err=%v stdout=%q requests=%d", args, err, so, len(got))
		}
	}
	// A read must not take an empty answer for data.
	empty := func(w http.ResponseWriter, _ *http.Request) {}
	if _, _, _, err := runAPI(t, empty, "tags", "list"); err == nil {
		t.Error("an empty 200 to a read must be an error")
	}
}

func TestRelationshipBodies(t *testing.T) {
	noContent := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	tests := []struct {
		args               []string
		method, path, body string
	}{
		{[]string{"lists", "add-member", "L1", "--profile", "P1"}, "POST", "/lists/L1/relationships/profiles", `{"data":[{"id":"P1","type":"profile"}]}`},
		{[]string{"lists", "remove-member", "L1", "--profile", "P1", "--yes"}, "DELETE", "/lists/L1/relationships/profiles", `{"data":[{"id":"P1","type":"profile"}]}`},
		{[]string{"tags", "assign", "T1", "--resource-type", "campaign", "--resource-id", "C1"}, "POST", "/tags/T1/relationships/campaigns", `{"data":[{"id":"C1","type":"campaign"}]}`},
		{[]string{"tags", "remove", "T1", "--resource-type", "campaign", "--resource-id", "C1", "--yes"}, "DELETE", "/tags/T1/relationships/campaigns", `{"data":[{"id":"C1","type":"campaign"}]}`},
	}
	for _, tt := range tests {
		_, _, got, err := runAPI(t, noContent, tt.args...)
		want := sentRequest{tt.method, tt.path, client.ContentType, tt.body}
		if err != nil || len(got) != 1 || got[0] != want {
			t.Errorf("%v: err=%v\n got %+v\nwant %+v", tt.args, err, got, want)
		}
	}
	_, _, got, err := runAPI(t, noContent, "tags", "remove", "T1", "--resource-type", "campaign", "--resource-id", "C1")
	if err == nil || !strings.Contains(err.Error(), "campaign C1") || len(got) != 0 {
		t.Errorf("the refusal must name the resource: %v", err)
	}
}

func TestConfigKeepsAnUnreadableFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KLAVIYO_API_KEY", "")
	t.Setenv("KV_API_KEY", "")
	file := filepath.Join(home, ".config", "kv", "config.toml")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	const broken = "default_project = \"old\n[projects.old]\napi_key = \"pk_example\"\n"
	if err := os.WriteFile(file, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"config", "add", "new", "--api-key", "pk_example2"},
		{"config", "add", "new", "--api-key", "pk_example2", "--dry-run"},
		{"config", "remove", "old"},
		{"config", "use", "old"},
		{"config", "list"},
		{"config", "current"},
		{"tags", "list"},
	} {
		_, err := runKV(t, args...)
		if err == nil || !strings.Contains(err.Error(), file) {
			t.Errorf("%v: want an error that names the file, got %v", args, err)
		}
		if b, _ := os.ReadFile(file); string(b) != broken {
			t.Fatalf("%v changed the file: %s", args, b)
		}
	}
}
