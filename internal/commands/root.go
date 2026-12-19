package commands

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"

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
)

var rootCmd = &cobra.Command{
	Use:   "kv",
	Short: "Klaviyo CLI — agentic-first command line tool for the Klaviyo API",
	Long: `kv is a CLI that covers the full Klaviyo API surface. Designed for
agentic tools like Claude Code and automation scripts.

Usage examples:
  kv campaigns list --json
  kv profiles get <ID>
  kv metrics aggregates <ID> --measurements count --interval day
  kv campaigns report <ID> --timeframe last_30_days`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

func SetVersion(v string) {
	version = v
	rootCmd.Version = v
}

func Execute() error {
	return rootCmd.Execute()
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

func isJSONMode() bool {
	return output.IsJSON(jsonFlag, jqFlag)
}

// printList fetches every page of a list endpoint (stopping at the resolved
// result cap) and prints it. If pagination was cut short by the page cap the
// rows fetched so far are still printed, then the truncation error is returned
// so the exit code is non-zero.
func printList(command string, c *client.Client, ctx context.Context, path string, params url.Values) error {
	limit := cliout.ResolveLimit(maxResultsFlag)
	data, more, err := c.GetAllMore(ctx, path, params, limit)
	if err == nil && more && maxResultsFlag == 0 {
		// Implicit agent cap (CLAUDECODE): say so, as clicore's own note can no
		// longer fire once the cap is applied at fetch time.
		fmt.Fprintf(os.Stderr, "note: output capped to %d rows (CLAUDECODE); more exist, pass --max-results N\n", limit)
	}
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Kind == "truncated" {
			if perr := printData(command, client.FlattenRaw(data, rawFlag)); perr != nil {
				return perr
			}
		}
		return err
	}
	return printData(command, client.FlattenRaw(data, rawFlag))
}

func printData(command string, data []byte) error {
	// Agent-mode row cap: --max-results defaults to 0 (unlimited), so under
	// CLAUDECODE an unbounded list caps to AgentRowCap; an explicit --max-results
	// always wins. Shape preserved (stays an array).
	data = cliout.CapAgentArrayFlag(data, maxResultsFlag, "max-results")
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
	rootCmd.PersistentFlags().IntVar(&maxResultsFlag, "max-results", 0, "Maximum results to return (0 = no cap, up to 50 pages; CLAUDECODE callers default to 100)")
	rootCmd.PersistentFlags().BoolVar(&noPaginateFlag, "no-paginate", false, "Return first page only, don't auto-paginate")
}
