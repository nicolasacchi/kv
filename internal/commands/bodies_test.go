package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/nicolasacchi/clicore/redact"
	"github.com/nicolasacchi/kv/internal/client"
)

// schema is the part of an OpenAPI schema that testdata/klaviyo_schemas.json keeps.
type schema struct {
	Type       string
	Nullable   bool
	Enum       []any
	Required   []string
	Properties map[string]*schema
	Items      *schema
	OneOf      []*schema
}

// check returns the differences between v and the schema. A property that the
// schema does not have is a difference: Klaviyo refuses it.
func (s *schema) check(at string, v any) []string {
	if len(s.OneOf) > 0 {
		var all []string
		for _, one := range s.OneOf {
			d := one.check(at, v)
			if len(d) == 0 {
				return nil
			}
			all = append(all, d...)
		}
		return all
	}
	if v == nil {
		if s.Nullable {
			return nil
		}
		return []string{at + ": null"}
	}
	if len(s.Enum) > 0 && !slices.Contains(s.Enum, v) {
		return []string{fmt.Sprintf("%s: %v is not one of %v", at, v, s.Enum)}
	}
	var out []string
	got := ""
	switch t := v.(type) {
	case string:
		got = "string"
	case bool:
		got = "boolean"
	case float64:
		got = "number"
		if s.Type == "integer" && t == float64(int64(t)) {
			got = "integer"
		}
	case []any:
		got = "array"
		if s.Items != nil {
			for i, e := range t {
				out = append(out, s.Items.check(fmt.Sprintf("%s[%d]", at, i), e)...)
			}
		}
	case map[string]any:
		got = "object"
		for _, r := range s.Required {
			if _, ok := t[r]; !ok {
				out = append(out, at+"."+r+": missing")
			}
		}
		for k, e := range t {
			if s.Properties == nil {
				break // free-form object
			}
			if p := s.Properties[k]; p != nil {
				out = append(out, p.check(at+"."+k, e)...)
			} else {
				out = append(out, at+"."+k+": unknown field")
			}
		}
	}
	if got != s.Type {
		out = append(out, fmt.Sprintf("%s: %s, want %s", at, got, s.Type))
	}
	return out
}

func loadSchemas(t *testing.T) map[string]*schema {
	t.Helper()
	raw, err := os.ReadFile("testdata/klaviyo_schemas.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Revision   string
		Operations map[string]*schema
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if file.Revision != client.DefaultRevision {
		t.Fatalf("the schemas are for revision %s, kv sends %s: run testdata/extract_schemas.py", file.Revision, client.DefaultRevision)
	}
	return file.Operations
}

// checkRequest compares a request with the schema of its endpoint.
func checkRequest(t *testing.T, schemas map[string]*schema, method, path, body string) {
	t.Helper()
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) > 1 {
		parts[1] = "{id}"
	}
	op := method + " " + strings.Join(parts, "/")
	s, ok := schemas[op]
	switch {
	case !ok:
		t.Errorf("Klaviyo has no endpoint %s", op)
	case s == nil && body != "":
		t.Errorf("%s takes no body, got %s", op, body)
	case s != nil:
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatalf("%s: %v: %q", op, err, body)
		}
		for _, d := range s.check("body", v) {
			t.Errorf("%s: %s", op, d)
		}
	}
}

// noBodyCheck are the commands that send no body.
var noBodyCheck = regexp.MustCompile(`^kv (config .*|version|privacy status|.* (list|get|members))$`)

const jsonDefinition = `{"condition_groups":[{"conditions":[]}]}`

// writeCase is a command line that sends a request with a body to check. want,
// when given, is the exact body.
type writeCase struct {
	cmd  string // "kv ..." path, without arguments
	args []string
	want string
}

func writeCases(t *testing.T) []writeCase {
	dir := t.TempDir()
	file := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	html := file("t.html", "<p>Hi</p>")
	campaign := file("campaign.json", `{"data":{"type":"campaign","id":"C1","attributes":{"definition":{"name":"New"}}}}`)
	item := file("item.json", `{"data":{"type":"catalog-item","attributes":{"external_id":"I1","title":"T","description":"D","url":"https://example.com/i1"}}}`)
	itemUp := file("item-up.json", `{"data":{"type":"catalog-item","id":"I1","attributes":{"title":"T"}}}`)
	variant := file("variant.json", `{"data":{"type":"catalog-variant","attributes":{"external_id":"V1","title":"T","description":"D","sku":"S","inventory_quantity":1,"price":2,"url":"https://example.com/v1"},"relationships":{"item":{"data":{"type":"catalog-item","id":"I1"}}}}}`)
	variantUp := file("variant-up.json", `{"data":{"type":"catalog-variant","id":"V1","attributes":{"price":3.5}}}`)
	events := file("events.json", `{"data":{"type":"event-bulk-create-job","attributes":{"events-bulk-create":{"data":[{"type":"event-bulk-create","attributes":{"profile":{"data":{"type":"profile","attributes":{"email":"jane@example.com"}}},"events":{"data":[{"type":"event","attributes":{"properties":{},"metric":{"data":{"type":"metric","attributes":{"name":"M"}}}}}]}}}]}}}}`)

	cases := []writeCase{
		{"campaigns create", []string{"--name", "N"}, `{"data":{"attributes":{"audiences":[{"temporary_id":"audience-1"}],"definition":{"name":"N"}},"type":"campaign"}}`},
		{"campaigns create", []string{"--name", "N", "--include", "L1, S1", "--exclude", "S2"}, `{"data":{"attributes":{"audiences":[{"excluded":["S2"],"included":["L1","S1"],"temporary_id":"audience-1"}],"definition":{"name":"N"}},"type":"campaign"}}`},
		{"campaigns put", []string{campaign}, ""},
		{"campaigns clone", []string{"C1"}, `{"data":{"attributes":{},"id":"C1","type":"campaign"}}`},
		{"campaigns clone", []string{"C1", "--name", "N"}, `{"data":{"attributes":{"name":"N"},"id":"C1","type":"campaign"}}`},
		{"campaigns send", []string{"C1"}, `{"data":{"id":"C1","type":"campaign-send-job"}}`},
		{"campaigns delete", []string{"C1"}, ""},
		{"campaigns report", []string{"C1", "--conversion-metric-id", "M1"}, ""},
		{"campaigns report", []string{"C1", "--conversion-metric-id", "M1", "--start", "2024-06-01T00:00:00Z", "--end", "2024-06-02T00:00:00Z", "--stats", "opens,conversions"}, ""},
		{"flows update", []string{"F1", "--status", "draft"}, ""},
		{"flows delete", []string{"F1"}, ""},
		{"flows report", []string{"F1", "--conversion-metric-id", "M1", "--timeframe", "last_7_days"}, ""},
		{"segments create", []string{"--name", "N", "--definition", jsonDefinition}, `{"data":{"attributes":{"definition":` + jsonDefinition + `,"name":"N"},"type":"segment"}}`},
		{"segments update", []string{"S1", "--name", "N"}, ""},
		{"segments update", []string{"S1", "--definition", jsonDefinition}, ""},
		{"segments delete", []string{"S1"}, ""},
		{"segments report", []string{"S1"}, `{"data":{"attributes":{"filter":"equals(segment_id,\"S1\")","statistics":["members_added","members_removed","net_members_changed","total_members"],"timeframe":{"key":"last_30_days"}},"type":"segment-values-report"}}`},
		{"segments report", []string{"S1", "--stats", "total_members, members_added", "--conversion-metric-id", "M1", "--timeframe", "last_7_days"}, `{"data":{"attributes":{"filter":"equals(segment_id,\"S1\")","statistics":["total_members","members_added"],"timeframe":{"key":"last_7_days"}},"type":"segment-values-report"}}`},
		{"metrics aggregates", []string{"M1", "--start", "2024-06-01", "--end", "2024-06-02", "--measurements", "count,sum_value,unique", "--by", "$flow,$message", "--interval", "hour"}, ""},
		{"events create", []string{"--metric-name", "M", "--profile-email", "jane@example.com", "--properties", `{"a":1}`}, ""},
		{"events bulk-create", []string{"--payload", events}, ""},
		{"profiles create", []string{"--email", "jane@example.com", "--first-name", "J", "--last-name", "D", "--phone", "+15005550006", "--properties", `{"a":1}`}, ""},
		{"profiles update", []string{"P1", "--first-name", "J", "--last-name", "D", "--phone", "+15005550006", "--properties", `{"a":1}`}, ""},
		{"profiles suppress", []string{"jane@example.com"}, `{"data":{"attributes":{"profiles":{"data":[{"attributes":{"email":"jane@example.com"},"type":"profile"}]}},"type":"profile-suppression-bulk-create-job"}}`},
		{"profiles suppress", []string{"P1"}, `{"data":{"attributes":{"profiles":{"data":[{"attributes":{"email":"p1@example.com"},"type":"profile"}]}},"type":"profile-suppression-bulk-create-job"}}`},
		{"profiles merge", []string{"--source", "P1", "--destination", "P2"}, `{"data":{"id":"P2","relationships":{"profiles":{"data":[{"id":"P1","type":"profile"}]}},"type":"profile-merge"}}`},
		{"lists create", []string{"--name", "N"}, ""},
		{"lists update", []string{"L1", "--name", "N"}, ""},
		{"lists delete", []string{"L1"}, ""},
		{"lists add-member", []string{"L1", "--profile", "P1"}, ""},
		{"lists remove-member", []string{"L1", "--profile", "P1"}, ""},
		{"catalog items create", []string{"--payload", item}, ""},
		{"catalog items update", []string{"--payload", itemUp}, ""},
		{"catalog items delete", []string{"I1"}, ""},
		{"catalog variants create", []string{"--payload", variant}, ""},
		{"catalog variants update", []string{"--payload", variantUp}, ""},
		{"catalog variants delete", []string{"V1"}, ""},
		{"tags create", []string{"--name", "N", "--group-id", "G1"}, ""},
		{"tags update", []string{"T1", "--name", "N"}, ""},
		{"tags delete", []string{"T1"}, ""},
		{"templates create", []string{"--name", "N", "--html", "<p>"}, `{"data":{"attributes":{"editor_type":"CODE","html":"\u003cp\u003e","name":"N"},"type":"template"}}`},
		{"templates create", []string{"--name", "N", "--html", "@" + html, "--editor-type", "USER_DRAGGABLE"}, ""},
		{"templates update", []string{"T1", "--name", "N", "--html", "@" + html}, ""},
		{"templates clone", []string{"T1"}, `{"data":{"attributes":{},"id":"T1","type":"template"}}`},
		{"templates clone", []string{"T1", "--name", "N"}, `{"data":{"attributes":{"name":"N"},"id":"T1","type":"template"}}`},
		{"templates delete", []string{"T1"}, ""},
		{"templates render", []string{"T1"}, `{"data":{"attributes":{"context":{}},"id":"T1","type":"template"}}`},
		{"templates render", []string{"T1", "--context", "null"}, `{"data":{"attributes":{"context":{}},"id":"T1","type":"template"}}`},
		{"templates render", []string{"T1", "--context", `{"a":1}`}, `{"data":{"attributes":{"context":{"a":1}},"id":"T1","type":"template"}}`},
		{"webhooks create", []string{"--name", "N", "--url", "https://example.com/hook", "--secret", "s3cr3t\"x", "--events", "event:klaviyo.sent_sms, event:klaviyo.opened_email"}, `{"data":{"attributes":{"endpoint_url":"https://example.com/hook","name":"N","secret_key":"s3cr3t\"x"},"relationships":{"webhook-topics":{"data":[{"id":"event:klaviyo.sent_sms","type":"webhook-topic"},{"id":"event:klaviyo.opened_email","type":"webhook-topic"}]}},"type":"webhook"}}`},
		{"webhooks update", []string{"W1", "--events", "event:klaviyo.sent_sms"}, `{"data":{"attributes":{},"id":"W1","relationships":{"webhook-topics":{"data":[{"id":"event:klaviyo.sent_sms","type":"webhook-topic"}]}},"type":"webhook"}}`},
		{"webhooks update", []string{"W1", "--name", "N", "--url", "https://example.com/hook", "--secret", "s3cr3t"}, `{"data":{"attributes":{"endpoint_url":"https://example.com/hook","name":"N","secret_key":"s3cr3t"},"id":"W1","type":"webhook"}}`},
		{"webhooks delete", []string{"W1"}, ""},
		{"privacy request-deletion", []string{"--email", "jane@example.com"}, ""},
		{"privacy request-deletion", []string{"--phone", "+15005550006"}, ""},
		{"coupons create", []string{"--external-id", "X", "--description", "D"}, ""},
		{"coupons update", []string{"X", "--description", "D"}, ""},
		{"coupons delete", []string{"X"}, ""},
		{"coupons codes create", []string{"X", "--unique-code", "U", "--expires-at", "2024-06-01T00:00:00Z"}, ""},
		{"coupons codes update", []string{"X-U", "--status", "USED", "--expires-at", "2024-06-01T00:00:00Z"}, ""},
		{"coupons codes delete", []string{"X-U"}, ""},
		{"images upload", []string{"--url", "https://example.com/i.jpg", "--name", "N"}, ""},
		{"images update", []string{"I1", "--name", "N"}, ""},
	}
	for _, r := range []string{"campaign", "flow", "list", "segment"} {
		flags := []string{"T1", "--resource-type", r, "--resource-id", "R1"}
		cases = append(cases, writeCase{"tags assign", flags, ""}, writeCase{"tags remove", flags, ""})
	}
	return cases
}

var dryRunRequest = regexp.MustCompile(`(?m)^--dry-run: would ([A-Z]+) http://[^/]+(/\S+), no changes made\n?(.*)`)

// Every command that sends a body is run against a fake server, and the body is
// compared with Klaviyo's schema: what --dry-run prints and what is really sent.
func TestRequestBodiesMatchTheSchema(t *testing.T) {
	schemas := loadSchemas(t)
	cases := writeCases(t)

	covered := map[string]bool{}
	for _, tc := range cases {
		covered["kv "+tc.cmd] = true
	}
	var leaves []*cobra.Command
	leafCommands(rootCmd, &leaves)
	for _, l := range leaves {
		if path := l.CommandPath(); !covered[path] && !noBodyCheck.MatchString(path) {
			t.Errorf("%s has no case here", path)
		}
	}

	server := func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			fmt.Fprint(w, `{"data":{"type":"profile","id":"P1","attributes":{"email":"p1@example.com"}}}`)
		case r.URL.Path == "/metric-aggregates":
			fmt.Fprint(w, aggregatePage(0, 1, "null"))
		case readOnlyPosts[r.URL.Path]:
			fmt.Fprint(w, `{"data":{"type":"x","id":"x","attributes":{}}}`)
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}
	for _, tc := range cases {
		t.Run(tc.cmd+" "+strings.Join(tc.args, " "), func(t *testing.T) {
			args := append(strings.Fields(tc.cmd), tc.args...)
			_, _, got, err := runAPI(t, server, append(slices.Clone(args), "--yes")...)
			if err != nil || len(got) == 0 {
				t.Fatalf("err = %v, %d requests", err, len(got))
			}
			sent := got[len(got)-1]
			checkRequest(t, schemas, sent.method, sent.path, sent.body)
			if tc.want != "" && sent.body != tc.want {
				t.Errorf("body\n got %s\nwant %s", sent.body, tc.want)
			}
			if readOnlyPosts[sent.path] {
				return // --dry-run sends it: it changes nothing
			}

			var out bytes.Buffer
			rootCmd.SetOut(&out)
			defer rootCmd.SetOut(nil)
			_, _, got, err = runAPI(t, server, append(slices.Clone(args), "--dry-run")...)
			if !errors.Is(err, client.ErrDryRun) {
				t.Fatalf("--dry-run: err = %v", err)
			}
			for _, r := range got {
				if r.method != http.MethodGet {
					t.Fatalf("--dry-run sent %s %s", r.method, r.path)
				}
			}
			m := dryRunRequest.FindStringSubmatch(out.String())
			if m == nil {
				t.Fatalf("--dry-run did not print the request: %s", out.String())
			}
			checkRequest(t, schemas, m[1], m[2], m[3])
			masked := regexp.MustCompile(`"secret_key":"([^"\\]|\\.)*"`).ReplaceAllString(sent.body, `"secret_key":"`+redact.Marker+`"`)
			if m[1] != sent.method || m[2] != sent.path || m[3] != redact.Body([]byte(masked)) {
				t.Errorf("--dry-run printed %s, sent %+v", m[0], sent)
			}
			if strings.Contains(out.String(), "s3cr3t") {
				t.Errorf("the secret is in the output: %s", out.String())
			}
		})
	}
}

func TestSecretKeyIsMaskedInVerboseOutput(t *testing.T) {
	refuse := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"data":{"attributes":{"secret_key": "s3cr3t"}}}`)
	}
	_, se, _, _ := runAPI(t, refuse, "webhooks", "update", "W1", "--secret", "s3cr3t", "--verbose")
	if strings.Contains(se, "s3cr3t") || strings.Count(se, redact.Marker) != 2 {
		t.Errorf("stderr = %s", se)
	}
}

// Arguments that the API cannot accept are refused, with exit code 3 and before
// any write, also with --yes.
func TestRefusedArguments(t *testing.T) {
	noEmail := func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":{"type":"profile","id":"P1","attributes":{"email":null}}}`)
	}
	aggregates := "metrics aggregates M1 --start 2024-06-01 --end 2024-06-02 --measurements "
	for _, tt := range []struct {
		args, want string
		requests   int
	}{
		{"campaigns send C1 --send-at 2030-01-01T00:00:00Z", "always sends immediately", 0},
		{"campaigns send C1 --send-at=", "always sends immediately", 0},
		{"campaigns create --name N --channel sms", "--channel is not supported", 0},
		{"campaigns create --name N --revision 2025-10-15", "needs revision 2026-10-15", 0},
		{"campaigns create --name N --include ,", "--include is empty", 0},
		{"campaigns create --name N --include L1 --exclude=", "--exclude is empty", 0},
		{"segments create --name N", "--definition is required", 0},
		{"segments create --name N --definition {}", "condition_groups", 0},
		{"segments update S1 --definition null", "condition_groups", 0},
		{"segments report S1 --stats opens", `"opens" is not valid for --stats; valid values: members_added`, 0},
		{"segments report S1 --stats ,", "--stats is empty", 0},
		{aggregates + "count,average_value", "divide sum_value by count", 0},
		{aggregates + "min_value", "valid values: count, sum_value, unique", 0},
		{"profiles suppress P1", "has no e-mail address", 1},
		{"profiles merge --source P1 --destination P1", "same profile", 0},
		{"privacy status R1", "no status endpoint", 0},
		{"privacy request-deletion --email jane@example.com --phone +15005550006", "either --email or --phone", 0},
		{"templates create --name N", "--html is required", 0},
		{"templates create --name N --html x --editor-type DRAG_AND_DROP", "needs a definition", 0},
		{"templates create --name N --html x --editor-type OTHER", "use CODE or USER_DRAGGABLE", 0},
		{"tags assign T1 --resource-type template --resource-id R1", "valid values: campaign, flow, list, segment", 0},
		{"tags remove T1 --resource-type template --resource-id R1", "valid values: campaign, flow, list, segment", 0},
		{"webhooks create --url https://example.com --events e --secret s", "--name is required", 0},
		{"webhooks create --url https://example.com --events e --name N", "--secret is required", 0},
		{"webhooks update W1 --events ,", "no topic", 0},
	} {
		for _, flag := range []string{"--yes", "--dry-run"} {
			_, _, got, err := runAPI(t, noEmail, append(strings.Fields(tt.args), flag)...)
			var apiErr *client.APIError
			if !errors.As(err, &apiErr) || apiErr.ExitCode() != 3 || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%s %s: err = %v", tt.args, flag, err)
			}
			if len(got) != tt.requests || (len(got) > 0 && got[0].method != http.MethodGet) {
				t.Errorf("%s %s: requests = %+v", tt.args, flag, got)
			}
		}
	}
}

// Without --yes a gated verb sends nothing, not even the read of the address.
func TestSuppressAsksBeforeReading(t *testing.T) {
	_, _, got, err := runAPI(t, func(http.ResponseWriter, *http.Request) {}, "profiles", "suppress", "P1")
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.ExitCode() != 6 || len(got) != 0 {
		t.Errorf("err = %v, requests = %+v", err, got)
	}
}

// The clone endpoint had another name for the name before the omnichannel revision.
func TestCampaignCloneLegacyName(t *testing.T) {
	accepted := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) }
	_, _, got, err := runAPI(t, accepted, "campaigns", "clone", "C1", "--name", "N", "--revision", "2025-10-15")
	if want := `{"data":{"attributes":{"new_name":"N"},"id":"C1","type":"campaign"}}`; err != nil || got[0].body != want {
		t.Errorf("err = %v, requests = %+v", err, got)
	}
}

func TestSegmentReportSaysThatTheConversionMetricIsIgnored(t *testing.T) {
	handler := func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":{"type":"segment-values-report","id":"x","attributes":{"results":[]}}}`)
	}
	var errb bytes.Buffer
	rootCmd.SetErr(&errb)
	rootCmd.SetOut(&errb)
	defer rootCmd.SetErr(nil)
	defer rootCmd.SetOut(nil)
	if _, _, _, err := runAPI(t, handler, "segments", "report", "S1", "--conversion-metric-id", "M1"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errb.String(), "segment reports have no conversion metric") {
		t.Errorf("output = %q", errb.String())
	}
}

func TestMaxResultsZeroMeansNoCap(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			fmt.Fprint(w, aggregatePage(0, 130, "null"))
			return
		}
		fmt.Fprintf(w, `{"data":[%s{"type":"tag","id":"x"}]}`, strings.Repeat(`{"type":"tag","id":"x"},`, 129))
	}
	list := []string{"tags", "list"}
	aggregates := []string{"metrics", "aggregates", "M1", "--start", "2024-06-01", "--end", "2024-06-03", "--by", "$message"}
	for _, tt := range []struct {
		agent string
		cap   []string
		rows  int
		note  string
	}{
		{"1", nil, 100, "(CLAUDECODE)"},
		{"1", []string{"--max-results", "0"}, 130, ""},
		{"1", []string{"--max-results", "120"}, 120, "(--max-results)"},
		{"", nil, 130, ""},
		{"", []string{"--max-results", "0"}, 130, ""},
	} {
		t.Setenv("CLAUDECODE", tt.agent)
		for _, args := range [][]string{list, append(slices.Clone(list), "--no-paginate"), aggregates} {
			so, se, _, err := runAPI(t, handler, append(slices.Clone(args), tt.cap...)...)
			var rows []any
			if err != nil || json.Unmarshal([]byte(so), &rows) != nil {
				t.Fatalf("%v %v: err = %v", args, tt.cap, err)
			}
			if len(rows) != tt.rows || (se == "") != (tt.note == "") {
				t.Errorf("agent=%q %v %v: %d rows, want %d; stderr = %q", tt.agent, args, tt.cap, len(rows), tt.rows, se)
			}
			if !slices.Contains(args, "--no-paginate") && !strings.Contains(se, tt.note) {
				t.Errorf("agent=%q %v %v: stderr = %q", tt.agent, args, tt.cap, se)
			}
		}
	}
}
