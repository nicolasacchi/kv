package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/nicolasacchi/kv/internal/config"
	"github.com/spf13/cobra"
)

var (
	campaignStatusFilter  string
	campaignChannelFilter string
)

// campaignOmnichannel reports whether the effective revision uses the
// omnichannel campaign model (>= 2026-10-15). ISO dates compare lexically.
func campaignOmnichannel() bool {
	rev := config.LoadRevision(revisionFlag, projectFlag)
	if rev == "" {
		rev = client.DefaultRevision
	}
	return rev >= "2026-10-15"
}

// normalizeCampaignStatus title-cases a legacy campaign status ("sent" ->
// "Sent"): the legacy filter is case-sensitive and rejects lowercase values
// with a 400 ("'sent' is not a valid choice for 'status'").
func normalizeCampaignStatus(s string) string {
	words := strings.Fields(strings.ToLower(s))
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

var campaignsCmd = &cobra.Command{
	Use:   "campaigns",
	Short: "Manage campaigns",
	Long: `List, get, create, and report on campaigns.

Examples:
  kv campaigns list --revision 2025-10-15 --status Sent
  kv campaigns get <ID>
  kv campaigns report <ID> --conversion-metric-id <METRIC_ID> --timeframe last_30_days`,
}

var campaignsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all campaigns",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		params := url.Values{}
		var filter string
		if campaignOmnichannel() {
			// Omnichannel model (2026-10-15): only archived/builder/created_at/
			// id/name/updated_at are filterable; status and channel are per
			// message/audience, so the legacy filters cannot be applied.
			if campaignStatusFilter != "" || campaignChannelFilter != "" {
				return fmt.Errorf("--status/--channel are not filterable on campaigns since revision 2026-10-15 (omnichannel); use --revision 2025-10-15 for the legacy filters")
			}
		} else {
			channel := campaignChannelFilter
			if channel == "" {
				channel = "email" // legacy revisions require a channel filter
			}
			filter = buildFilter(filterEquals("messages.channel", channel))
			if campaignStatusFilter != "" {
				filter = buildFilter(filter, filterEquals("status", normalizeCampaignStatus(campaignStatusFilter)))
			}
		}
		if filter != "" {
			params.Set("filter", filter)
		}

		if noPaginateFlag {
			resp, err := c.Get(ctx, "campaigns", params)
			if err != nil {
				return err
			}
			return printData("campaigns.list", client.FlattenResponse(resp, rawFlag))
		}

		return printList("campaigns.list", c, ctx, "campaigns", params)
	},
}

var campaignsGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Get campaign details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		resp, err := c.Get(ctx, "campaigns/"+args[0], nil)
		if err != nil {
			return err
		}
		return printData("campaigns.get", client.FlattenResponse(resp, rawFlag))
	},
}

var campaignsCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new campaign",
	Long: `Create a draft campaign with one audience and no message; add the messages in
the Klaviyo UI. Needs revision 2026-10-15 or later.

Klaviyo documents at least one audience as required, so kv always sends one.
--include and --exclude fill it with list or segment IDs, comma-separated;
without them the audience is empty.

Examples:
  kv campaigns create --name "Spring sale"
  kv campaigns create --name "Spring sale" --include <LIST_ID>,<SEGMENT_ID> --exclude <SEGMENT_ID>`,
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
		if !campaignOmnichannel() {
			return usageError("campaigns create needs revision 2026-10-15 or later: older revisions do not create a campaign without messages, which kv cannot send")
		}
		if cmd.Flags().Changed("channel") {
			return usageError("--channel is not supported: since revision 2026-10-15 a campaign has no channel, each message has its own")
		}

		// temporary_id is required: messages in the same request would refer to it.
		audience := map[string]any{"temporary_id": "audience-1"}
		for flag, field := range map[string]string{"include": "included", "exclude": "excluded"} {
			if !cmd.Flags().Changed(flag) {
				continue
			}
			value, _ := cmd.Flags().GetString(flag)
			ids := splitList(value)
			if len(ids) == 0 {
				return usageError("--%s is empty: give list or segment IDs, or leave it out", flag)
			}
			audience[field] = ids
		}

		body := jsonapiBody("campaign", map[string]any{
			"definition": map[string]any{"name": name},
			"audiences":  []map[string]any{audience},
		})
		resp, err := c.Post(ctx, "campaigns", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Campaign created.")
		return printData("campaigns.create", client.FlattenResponse(resp, rawFlag))
	},
}

var campaignsPutCmd = &cobra.Command{
	Use:   "put <file>",
	Short: "Update a campaign from a JSON file",
	Long: `Update a campaign from a JSON file, sent as it is.

With the default revision the changes go in attributes.definition:
  {"data": {"type": "campaign", "id": "<ID>",
            "attributes": {"definition": {"name": "New name"}}}}`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		fileData, err := os.ReadFile(args[0])
		if err != nil {
			return fmt.Errorf("read file: %w", err)
		}

		var body map[string]any
		if err := json.Unmarshal(fileData, &body); err != nil {
			return fmt.Errorf("invalid JSON: %w", err)
		}

		// Extract ID from the data object
		data, ok := body["data"].(map[string]any)
		if !ok {
			return fmt.Errorf("file must contain a JSON:API data object with an id field")
		}
		id, ok := data["id"].(string)
		if !ok || id == "" {
			return fmt.Errorf("data.id is required for update")
		}

		resp, err := c.Patch(ctx, "campaigns/"+id, body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Campaign updated.")
		return printData("campaigns.put", client.FlattenResponse(resp, rawFlag))
	},
}

var campaignsCloneCmd = &cobra.Command{
	Use:   "clone <id>",
	Short: "Clone a campaign",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		attrs := map[string]any{}
		if name, _ := cmd.Flags().GetString("name"); name != "" {
			if campaignOmnichannel() {
				attrs["name"] = name
			} else {
				attrs["new_name"] = name
			}
		}

		body := jsonapiBodyWithID("campaign", args[0], attrs)
		resp, err := c.Post(ctx, "campaign-clone", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Campaign cloned.")
		return printData("campaigns.clone", client.FlattenResponse(resp, rawFlag))
	},
}

var campaignsSendCmd = &cobra.Command{
	Use:   "send <id>",
	Short: "Send a campaign",
	Long: `Send a campaign immediately. WARNING: This sends real messages to recipients.

The API has no send time here: schedule a campaign in the Klaviyo UI.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		// First of all: a caller that asks for a later time must never get an
		// immediate send.
		if cmd.Flags().Changed("send-at") {
			return usageError("--send-at is not supported: this endpoint always sends immediately; schedule the campaign in the Klaviyo UI")
		}

		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		body := map[string]any{
			"data": map[string]any{
				"type": "campaign-send-job",
				"id":   args[0],
			},
		}

		if handled, err := gate(cmd, fmt.Sprintf("send campaign %s immediately (reaches real recipients)", args[0])); handled {
			return err
		}
		if !dryRunFlag {
			fmt.Fprintf(os.Stderr, "WARNING: Sending campaign %s immediately.\n", args[0])
		}
		resp, err := c.Post(ctx, "campaign-send-jobs", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Campaign send job created.")
		return printData("campaigns.send", client.FlattenResponse(resp, rawFlag))
	},
}

var campaignsDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a campaign",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if handled, err := gate(cmd, fmt.Sprintf("delete campaign %s", args[0])); handled {
			return err
		}
		err = c.Delete(ctx, "campaigns/"+args[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Campaign deleted.")
		return nil
	},
}

var (
	campaignReportTimeframe    string
	campaignReportStart        string
	campaignReportEnd          string
	campaignReportStats        string
	campaignReportConversionID string
)

var campaignsReportCmd = &cobra.Command{
	Use:   "report <id>",
	Short: "Get campaign performance report",
	Long: `Get campaign analytics values.

Requires --conversion-metric-id (the metric ID for conversions, e.g. Placed Order).
Use 'kv metrics list' to find metric IDs.

Available statistics:
  opens, opens_unique, open_rate, clicks, clicks_unique, click_rate,
  click_to_open_rate, recipients, delivered, delivery_rate, bounced,
  bounce_rate, unsubscribes, unsubscribe_rate, spam_complaints,
  conversion_rate, conversions, conversion_value, revenue_per_recipient`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if campaignReportConversionID == "" {
			return fmt.Errorf("--conversion-metric-id is required (use 'kv metrics list' to find IDs)")
		}

		tf, err := parseTimeframe(campaignReportTimeframe, campaignReportStart, campaignReportEnd)
		if err != nil {
			return err
		}

		stats := []string{"opens", "open_rate", "clicks", "click_rate", "recipients", "delivered", "unsubscribes"}
		if campaignReportStats != "" {
			stats = strings.Split(campaignReportStats, ",")
		}

		body := jsonapiBody("campaign-values-report", map[string]any{
			"statistics":           stats,
			"timeframe":            tf,
			"conversion_metric_id": campaignReportConversionID,
			"filter":               fmt.Sprintf("equals(campaign_id,\"%s\")", args[0]),
		})

		resp, err := c.PostRead(ctx, "campaign-values-reports", body)
		if err != nil {
			return err
		}
		return printData("campaigns.report", client.FlattenResponse(resp, rawFlag))
	},
}

func init() {
	campaignsListCmd.Flags().StringVar(&campaignStatusFilter, "status", "", "Filter by status (legacy revisions < 2026-10-15 only)")
	campaignsListCmd.Flags().StringVar(&campaignChannelFilter, "channel", "", "Filter by channel (legacy revisions < 2026-10-15 only)")

	campaignsCreateCmd.Flags().String("name", "", "Campaign name (required)")
	campaignsCreateCmd.Flags().String("include", "", "Comma-separated list or segment IDs that receive the campaign")
	campaignsCreateCmd.Flags().String("exclude", "", "Comma-separated list or segment IDs that do not receive it")
	// Kept only to refuse them with an explanation.
	campaignsCreateCmd.Flags().String("channel", "", "Not supported since revision 2026-10-15")
	_ = campaignsCreateCmd.Flags().MarkHidden("channel")

	campaignsReportCmd.Flags().StringVar(&campaignReportTimeframe, "timeframe", "", "Predefined timeframe (e.g. last_30_days)")
	campaignsReportCmd.Flags().StringVar(&campaignReportStart, "start", "", "Custom range start (ISO 8601)")
	campaignsReportCmd.Flags().StringVar(&campaignReportEnd, "end", "", "Custom range end (ISO 8601)")
	campaignsReportCmd.Flags().StringVar(&campaignReportStats, "stats", "", "Comma-separated statistics (default: common set)")
	campaignsReportCmd.Flags().StringVar(&campaignReportConversionID, "conversion-metric-id", "", "Conversion metric ID (required, e.g. Placed Order metric)")

	campaignsCloneCmd.Flags().String("name", "", "Name for the cloned campaign")
	campaignsSendCmd.Flags().String("send-at", "", "Not supported: the API sends immediately")
	_ = campaignsSendCmd.Flags().MarkHidden("send-at")

	campaignsCmd.AddCommand(campaignsListCmd, campaignsGetCmd, campaignsCreateCmd, campaignsPutCmd, campaignsCloneCmd, campaignsSendCmd, campaignsDeleteCmd, campaignsReportCmd)
	rootCmd.AddCommand(campaignsCmd)
}
