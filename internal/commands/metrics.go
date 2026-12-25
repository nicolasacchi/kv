package commands

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/spf13/cobra"
)

var metricsCmd = &cobra.Command{
	Use:   "metrics",
	Short: "Manage metrics and query aggregates",
	Long: `List metrics, get details, and query metric aggregates.

Examples:
  kv metrics list
  kv metrics get <ID>
  kv metrics aggregates <ID> --measurements count --interval day --start 2024-01-01 --end 2024-01-31`,
}

var metricsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all metrics",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		params := url.Values{}
		integration, _ := cmd.Flags().GetString("integration")
		if integration != "" {
			params.Set("filter", filterEquals("integration.name", integration))
		}

		if noPaginateFlag {
			resp, err := c.Get(ctx, "metrics", params)
			if err != nil {
				return err
			}
			return printData("metrics.list", client.FlattenResponse(resp, rawFlag))
		}

		return printList("metrics.list", c, ctx, "metrics", params)
	},
}

var metricsGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Get metric details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		resp, err := c.Get(ctx, "metrics/"+args[0], nil)
		if err != nil {
			return err
		}
		return printData("metrics.get", client.FlattenResponse(resp, rawFlag))
	},
}

var (
	aggMeasurements string
	aggInterval     string
	aggStart        string
	aggEnd          string
	aggBy           string
	aggFilter       string
	aggTimezone     string
)

// aggregateMeasurements are the values the API accepts.
var aggregateMeasurements = []string{"count", "sum_value", "unique"}

var metricsAggregatesCmd = &cobra.Command{
	Use:   "aggregates <metric-id>",
	Short: "Query metric aggregates",
	Long: `Query and aggregate event data with filtering and grouping.

Measurements: count, sum_value, unique (for an average, divide sum_value by count)
Intervals: hour, day, week, month
Each output row carries "dates", the start of each interval: dates[i] belongs
to measurements.<name>[i]. With --by, every page of groups is read; --max-results
caps the number of groups. Every row repeats the dates: with many groups, --raw
is much smaller, as it prints them once (attributes.dates, attributes.data).

Group by: $flow, $message, $variation, $attributed_flow, $attributed_message,
$attributed_channel, "Campaign Name" and others. $message is the ID of a
campaign message or of a flow message.

Examples:
  kv metrics aggregates <ID> --measurements count,unique --interval day --start 2024-06-01 --end 2024-06-30
  kv metrics aggregates <ID> --measurements count --by '$flow' --interval week --start 2024-06-01 --end 2024-06-30`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if aggStart == "" || aggEnd == "" {
			return fmt.Errorf("--start and --end are required for metric aggregates")
		}

		measurements := []string{"count"}
		if aggMeasurements != "" {
			measurements, err = checkedList("measurements", aggMeasurements, aggregateMeasurements, " (for an average, divide sum_value by count)")
			if err != nil {
				return err
			}
		}

		interval := "day"
		if aggInterval != "" {
			interval = aggInterval
		}

		timezone := "UTC"
		if aggTimezone != "" {
			timezone = aggTimezone
		}

		attrs := map[string]any{
			"metric_id":    args[0],
			"measurements": measurements,
			"interval":     interval,
			"page_size":    500,
			"timezone":     timezone,
			"filter": []string{
				fmt.Sprintf("greater-or-equal(datetime,%s)", aggStart),
				fmt.Sprintf("less-than(datetime,%s)", aggEnd),
			},
		}

		if aggBy != "" {
			attrs["by"] = strings.Split(aggBy, ",")
		}

		if aggFilter != "" {
			// Append custom filter to existing date filters
			filters := attrs["filter"].([]string)
			filters = append(filters, aggFilter)
			attrs["filter"] = filters
		}

		body := jsonapiBody("metric-aggregate", attrs)
		if noPaginateFlag {
			resp, err := c.PostRead(ctx, "metric-aggregates", body)
			if err != nil {
				return err
			}
			if resp.Links != nil && resp.Links.Next != "" {
				fmt.Fprintln(os.Stderr, "note: first page only (--no-paginate); more groups exist")
			}
			return printAggregates(resp)
		}

		resp, more, err := c.AggregateAll(ctx, body, resolveMaxResults())
		if err != nil {
			if isTruncated(err) {
				if perr := printAggregates(resp); perr != nil {
					return perr
				}
			}
			return err
		}
		if more {
			noteCapped()
		}
		return printAggregates(resp)
	},
}

func printAggregates(resp *client.JSONAPIResponse) error {
	if rawFlag {
		return printData("metrics.aggregates", resp.Data)
	}
	return printData("metrics.aggregates", client.FlattenAggregates(resp))
}

func init() {
	metricsListCmd.Flags().String("integration", "", "Filter by integration name")

	metricsAggregatesCmd.Flags().StringVar(&aggMeasurements, "measurements", "count", "Comma-separated measurements (count, sum_value, unique)")
	metricsAggregatesCmd.Flags().StringVar(&aggInterval, "interval", "day", "Aggregation interval (hour, day, week, month)")
	metricsAggregatesCmd.Flags().StringVar(&aggStart, "start", "", "Date range start (ISO 8601, required)")
	metricsAggregatesCmd.Flags().StringVar(&aggEnd, "end", "", "Date range end (ISO 8601, required)")
	metricsAggregatesCmd.Flags().StringVar(&aggBy, "by", "", "Comma-separated grouping dimensions ($flow, $message, etc.)")
	metricsAggregatesCmd.Flags().StringVar(&aggFilter, "filter", "", "Additional filter expression")
	metricsAggregatesCmd.Flags().StringVar(&aggTimezone, "timezone", "UTC", "Timezone for aggregation")

	metricsCmd.AddCommand(metricsListCmd, metricsGetCmd, metricsAggregatesCmd)
	rootCmd.AddCommand(metricsCmd)
}
