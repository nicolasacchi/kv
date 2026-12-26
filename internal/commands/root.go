package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/nicolasacchi/clicore/cobrahelp"
	cliout "github.com/nicolasacchi/clicore/output"
	"github.com/nicolasacchi/kv/internal/client"
	"github.com/nicolasacchi/kv/internal/config"
	"github.com/nicolasacchi/kv/internal/output"
	"github.com/spf13/cobra"
)

var (
	version        = "dev"
	apiKeyFlag     string
	projectFlag    string
	revisionFlag   string
	jsonFlag       bool
	jqFlag         string
	rawFlag        bool
	verboseFlag    bool
	maxResultsFlag int
	noPaginateFlag bool
	fullFlag       bool
)

var rootCmd = &cobra.Command{
	Use:   "kv",
	Short: "Klaviyo CLI — agentic-first command line tool for the Klaviyo API",
	Long: `kv is a CLI that covers the full Klaviyo API surface. Designed for
agentic tools like Claude Code and automation scripts.

Usage examples:
  kv campaigns list --json
  kv profiles get <ID>
  kv metrics aggregates <ID> --measurements count --interval day --start 2024-06-01 --end 2024-06-30
  kv campaigns report <ID> --conversion-metric-id <METRIC_ID> --timeframe last_30_days`,
	SilenceUsage:      true,
	SilenceErrors:     true,
	PersistentPreRunE: refuseBlank,
}

func SetVersion(v string) {
	version = v
	rootCmd.Version = v
}

func Execute() error {
	return cobrahelp.Execute(rootCmd)
}

// apiBaseURL overrides the Klaviyo base URL (tests only; empty = production).
var apiBaseURL string

func getClient(cmd *cobra.Command) (*client.Client, error) {
	apiKey, err := config.LoadAPIKey(apiKeyFlag, projectFlag)
	if err != nil {
		return nil, err
	}
	revision := config.LoadRevision(revisionFlag, projectFlag)
	c := client.New(apiKey, apiBaseURL, revision, verboseFlag)
	if dryRunFlag {
		c.SetDryRun(true, cmd.OutOrStdout())
	}
	return c, nil
}

// unlimitedResults reports an explicit --max-results 0: no cap, for agents too.
func unlimitedResults() bool {
	return maxResultsFlag == 0 && rootCmd.PersistentFlags().Changed("max-results")
}

// resolveMaxResults returns the row cap: the flag when it is given (0 = no cap),
// else the CLAUDECODE default.
func resolveMaxResults() int {
	if unlimitedResults() {
		return 0
	}
	return cliout.ResolveLimit(maxResultsFlag)
}

func isJSONMode() bool {
	return output.IsJSON(jsonFlag, jqFlag)
}

// printList fetches every page of a list endpoint (stopping at the resolved
// result cap) and prints it. If pagination was cut short by the page cap the
// rows fetched so far are still printed, then the truncation error is returned
// so the exit code is non-zero.
func printList(command string, c *client.Client, ctx context.Context, path string, params url.Values) error {
	limit := resolveMaxResults()
	data, more, err := c.GetAllMore(ctx, path, params, limit)
	if err == nil && more {
		noteCapped()
	}
	if err != nil {
		if isTruncated(err) {
			if perr := printData(command, flattenList(command, data)); perr != nil {
				return perr
			}
		}
		return err
	}
	return printData(command, flattenList(command, data))
}

// noteCapped says on stderr that the cap applied at fetch time left rows out;
// clicore's own note cannot fire then, as it only sees the rows fetched.
func noteCapped() {
	limit := resolveMaxResults()
	if maxResultsFlag > 0 {
		fmt.Fprintf(os.Stderr, "note: output capped to %d rows (--max-results); more exist, raise it to get them\n", limit)
		return
	}
	fmt.Fprintf(os.Stderr, "note: output capped to %d rows (CLAUDECODE); more exist, pass --max-results N (0: no cap)\n", limit)
}

func isTruncated(err error) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.Kind == "truncated"
}

// bulkyFields are left out of these lists unless --full or --raw is given: they
// hold whole documents, and one list would print megabytes. The "get" commands
// keep them.
var bulkyFields = map[string][]string{
	"templates.list": {"html", "text", "amp"},
	"segments.list":  {"definition"},
}

// flattenList flattens the rows of a list endpoint and leaves out the bulky
// fields of the command, naming on stderr the ones that were there.
func flattenList(command string, data json.RawMessage) json.RawMessage {
	flat := client.FlattenRaw(data, rawFlag)
	fields := bulkyFields[command]
	var rows []map[string]json.RawMessage
	if rawFlag || fullFlag || len(fields) == 0 || json.Unmarshal(flat, &rows) != nil {
		return flat
	}
	var omitted []string
	for _, f := range fields {
		found := false
		for _, row := range rows {
			if _, ok := row[f]; ok {
				found = true
				delete(row, f)
			}
		}
		if found {
			omitted = append(omitted, f)
		}
	}
	if len(omitted) == 0 {
		return flat
	}
	short, err := json.Marshal(rows)
	if err != nil {
		return flat
	}
	if isJSONMode() {
		fmt.Fprintf(os.Stderr, "note: fields left out of the list: %s; pass --full to keep them\n", strings.Join(omitted, ", "))
	}
	return short
}

// addFullFlag registers --full on a list command that leaves out bulky fields.
func addFullFlag(cmd *cobra.Command, command string) {
	cmd.Flags().BoolVar(&fullFlag, "full", false, "Keep the large fields in the list ("+strings.Join(bulkyFields[command], ", ")+")")
}

func printData(command string, data []byte) error {
	// Agent-mode row cap: with --max-results unset, a list under CLAUDECODE is
	// capped to AgentRowCap; an explicit value always wins, 0 (no cap) included.
	// Shape preserved (stays an array).
	if !unlimitedResults() {
		data = cliout.CapAgentArrayFlag(data, maxResultsFlag, "max-results")
	}
	return output.PrintData(command, data, isJSONMode(), jqFlag, rawFlag)
}

func init() {
	rootCmd.PersistentFlags().StringVar(&apiKeyFlag, "api-key", "", "Klaviyo API key (overrides KLAVIYO_API_KEY env var)")
	rootCmd.PersistentFlags().StringVar(&projectFlag, "project", "", "Use a named project from config file")
	rootCmd.PersistentFlags().StringVar(&revisionFlag, "revision", "", "API revision header (default: "+client.DefaultRevision+")")
	rootCmd.PersistentFlags().BoolVar(&jsonFlag, "json", false, "Force JSON output (auto-enabled when stdout is not a TTY)")
	rootCmd.PersistentFlags().StringVar(&jqFlag, "jq", "", "Apply gjson path filter to JSON output")
	rootCmd.PersistentFlags().BoolVar(&rawFlag, "raw", false, "Output raw JSON:API response without flattening")
	rootCmd.PersistentFlags().BoolVar(&verboseFlag, "verbose", false, "Print request/response details to stderr")
	rootCmd.PersistentFlags().IntVar(&maxResultsFlag, "max-results", 0, "Maximum results to return (0: no cap, up to 50 pages; unset: 100 under CLAUDECODE, else no cap)")
	rootCmd.PersistentFlags().BoolVar(&noPaginateFlag, "no-paginate", false, "Return first page only, don't auto-paginate")
}
