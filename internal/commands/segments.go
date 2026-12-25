package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/spf13/cobra"
)

var segmentsCmd = &cobra.Command{
	Use:   "segments",
	Short: "Manage segments",
	Long: `List, get, and report on segments.

Examples:
  kv segments list
  kv segments get <ID>
  kv segments report <ID> --timeframe last_30_days`,
}

var segmentsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all segments",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if noPaginateFlag {
			resp, err := c.Get(ctx, "segments", nil)
			if err != nil {
				return err
			}
			return printData("segments.list", flattenList("segments.list", resp.Data))
		}

		return printList("segments.list", c, ctx, "segments", nil)
	},
}

var segmentsGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Get segment details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		resp, err := c.Get(ctx, "segments/"+args[0], nil)
		if err != nil {
			return err
		}
		return printData("segments.get", client.FlattenResponse(resp, rawFlag))
	},
}

// parseDefinition reads the --definition flag of create and update.
func parseDefinition(s string) (map[string]any, error) {
	var def map[string]any
	if err := json.Unmarshal([]byte(s), &def); err != nil {
		return nil, fmt.Errorf("invalid --definition JSON: %w", err)
	}
	if _, ok := def["condition_groups"].([]any); !ok {
		return nil, usageError("--definition must be an object with a condition_groups array")
	}
	return def, nil
}

var segmentsCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new segment",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		name, _ := cmd.Flags().GetString("name")
		if name == "" {
			return fmt.Errorf("--name is required")
		}

		definitionJSON, _ := cmd.Flags().GetString("definition")
		if definitionJSON == "" {
			return usageError("--definition is required: the API does not create a segment without one ('kv segments get <ID>' shows the definition of an existing segment)")
		}
		def, err := parseDefinition(definitionJSON)
		if err != nil {
			return err
		}

		body := jsonapiBody("segment", map[string]any{"name": name, "definition": def})
		resp, err := c.Post(ctx, "segments", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Segment created.")
		return printData("segments.create", client.FlattenResponse(resp, rawFlag))
	},
}

var segmentsUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Update a segment",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		name, _ := cmd.Flags().GetString("name")
		definitionJSON, _ := cmd.Flags().GetString("definition")

		attrs := map[string]any{}
		if name != "" {
			attrs["name"] = name
		}
		if definitionJSON != "" {
			def, err := parseDefinition(definitionJSON)
			if err != nil {
				return err
			}
			attrs["definition"] = def
		}

		if len(attrs) == 0 {
			return fmt.Errorf("at least one attribute to update is required (--name, --definition)")
		}

		body := jsonapiBodyWithID("segment", args[0], attrs)
		resp, err := c.Patch(ctx, "segments/"+args[0], body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Segment updated.")
		return printData("segments.update", client.FlattenResponse(resp, rawFlag))
	},
}

var segmentsDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a segment",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if handled, err := gate(cmd, fmt.Sprintf("delete segment %s", args[0])); handled {
			return err
		}
		err = c.Delete(ctx, "segments/"+args[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Segment deleted.")
		return nil
	},
}

var (
	segmentReportTimeframe string
	segmentReportStart     string
	segmentReportEnd       string
	segmentReportStats     string
)

// segmentStatistics are the values the API accepts, all sent by default.
var segmentStatistics = []string{"members_added", "members_removed", "net_members_changed", "total_members"}

var segmentsReportCmd = &cobra.Command{
	Use:   "report <id>",
	Short: "Get segment membership report",
	Long: `Get segment analytics values.

Statistics: members_added, members_removed, net_members_changed, total_members
(all of them by default). For opens, clicks and conversions use the campaigns or
flows report.

Klaviyo allows few of these calls: 1 per second, 2 per minute, 225 per day.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		tf, err := parseTimeframe(segmentReportTimeframe, segmentReportStart, segmentReportEnd)
		if err != nil {
			return err
		}

		stats := segmentStatistics
		if segmentReportStats != "" {
			stats, err = checkedList("stats", segmentReportStats, segmentStatistics, "")
			if err != nil {
				return err
			}
		}

		body := jsonapiBody("segment-values-report", map[string]any{
			"statistics": stats,
			"timeframe":  tf,
			"filter":     fmt.Sprintf("equals(segment_id,\"%s\")", args[0]),
		})

		resp, err := c.PostRead(ctx, "segment-values-reports", body)
		if err != nil {
			return err
		}
		return printData("segments.report", client.FlattenResponse(resp, rawFlag))
	},
}

func init() {
	addFullFlag(segmentsListCmd, "segments.list")

	segmentsReportCmd.Flags().StringVar(&segmentReportTimeframe, "timeframe", "", "Predefined timeframe")
	segmentsReportCmd.Flags().StringVar(&segmentReportStart, "start", "", "Custom range start (ISO 8601)")
	segmentsReportCmd.Flags().StringVar(&segmentReportEnd, "end", "", "Custom range end (ISO 8601)")
	segmentsReportCmd.Flags().StringVar(&segmentReportStats, "stats", "", "Comma-separated statistics (default: all four)")
	segmentsReportCmd.Flags().String("conversion-metric-id", "", "Deprecated, ignored")
	_ = segmentsReportCmd.Flags().MarkDeprecated("conversion-metric-id", "it is ignored: segment reports have no conversion metric")

	segmentsCreateCmd.Flags().String("name", "", "Segment name (required)")
	segmentsCreateCmd.Flags().String("definition", "", "Segment definition as JSON string, with condition_groups (required)")

	segmentsUpdateCmd.Flags().String("name", "", "New segment name")
	segmentsUpdateCmd.Flags().String("definition", "", "New segment definition as JSON string")

	segmentsCmd.AddCommand(segmentsListCmd, segmentsGetCmd, segmentsCreateCmd, segmentsUpdateCmd, segmentsDeleteCmd, segmentsReportCmd)
	rootCmd.AddCommand(segmentsCmd)
}
