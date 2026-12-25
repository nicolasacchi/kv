package commands

import (
	"context"
	"fmt"
	"os"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/spf13/cobra"
)

var webhooksCmd = &cobra.Command{
	Use:   "webhooks",
	Short: "Manage webhooks",
	Long: `List, get, create, and delete webhooks.

Examples:
  kv webhooks list
  kv webhooks get <ID>
  kv webhooks create --name "SMS events" --url https://example.com/hook --secret <KEY> --events event:klaviyo.sent_sms
  kv webhooks delete <ID> --yes`,
}

var webhooksListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all webhooks",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if noPaginateFlag {
			resp, err := c.Get(ctx, "webhooks", nil)
			if err != nil {
				return err
			}
			return printData("webhooks.list", client.FlattenResponse(resp, rawFlag))
		}

		return printList("webhooks.list", c, ctx, "webhooks", nil)
	},
}

var webhooksGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Get webhook details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		resp, err := c.Get(ctx, "webhooks/"+args[0], nil)
		if err != nil {
			return err
		}
		return printData("webhooks.get", client.FlattenResponse(resp, rawFlag))
	},
}

// webhookTopics is the relationships object that subscribes a webhook to topics.
func webhookTopics(topics []string) map[string]any {
	refs := make([]map[string]any, len(topics))
	for i, t := range topics {
		refs[i] = map[string]any{"type": "webhook-topic", "id": t}
	}
	return map[string]any{"webhook-topics": map[string]any{"data": refs}}
}

var webhooksCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new webhook",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		urlFlag, _ := cmd.Flags().GetString("url")
		eventsFlag, _ := cmd.Flags().GetString("events")
		secretFlag, _ := cmd.Flags().GetString("secret")

		if urlFlag == "" {
			return fmt.Errorf("--url is required")
		}
		topics := splitList(eventsFlag)
		if len(topics) == 0 {
			return fmt.Errorf("--events is required")
		}
		nameFlag, _ := cmd.Flags().GetString("name")
		if nameFlag == "" {
			return usageError("--name is required")
		}
		if secretFlag == "" {
			return usageError("--secret is required: Klaviyo signs every webhook request with it")
		}

		body := jsonapiBody("webhook", map[string]any{
			"name":         nameFlag,
			"endpoint_url": urlFlag,
			"secret_key":   secretFlag,
		})
		body["data"].(map[string]any)["relationships"] = webhookTopics(topics)
		resp, err := c.Post(ctx, "webhooks", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Webhook created.")
		return printData("webhooks.create", client.FlattenResponse(resp, rawFlag))
	},
}

var webhooksUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Update a webhook",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		urlFlag, _ := cmd.Flags().GetString("url")
		eventsFlag, _ := cmd.Flags().GetString("events")
		secretFlag, _ := cmd.Flags().GetString("secret")

		attrs := map[string]any{}
		if urlFlag != "" {
			attrs["endpoint_url"] = urlFlag
		}
		if nameFlag, _ := cmd.Flags().GetString("name"); nameFlag != "" {
			attrs["name"] = nameFlag
		}
		if secretFlag != "" {
			attrs["secret_key"] = secretFlag
		}
		topics := splitList(eventsFlag)
		if eventsFlag != "" && len(topics) == 0 {
			return usageError("--events has no topic")
		}

		if len(attrs) == 0 && len(topics) == 0 {
			return fmt.Errorf("at least one attribute to update is required (--name, --url, --events, --secret)")
		}

		body := jsonapiBodyWithID("webhook", args[0], attrs)
		if len(topics) > 0 {
			body["data"].(map[string]any)["relationships"] = webhookTopics(topics)
		}
		resp, err := c.Patch(ctx, "webhooks/"+args[0], body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Webhook updated.")
		return printData("webhooks.update", client.FlattenResponse(resp, rawFlag))
	},
}

var webhooksDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a webhook",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if handled, err := gate(cmd, fmt.Sprintf("delete webhook %s", args[0])); handled {
			return err
		}
		err = c.Delete(ctx, "webhooks/"+args[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Webhook deleted.")
		return nil
	},
}

func init() {
	webhooksCreateCmd.Flags().String("name", "", "Webhook name (required)")
	webhooksCreateCmd.Flags().String("url", "", "Webhook endpoint URL, https (required)")
	webhooksCreateCmd.Flags().String("events", "", "Comma-separated topic IDs, e.g. event:klaviyo.sent_sms (required)")
	webhooksCreateCmd.Flags().String("secret", "", "Webhook signing secret (required)")

	webhooksUpdateCmd.Flags().String("name", "", "New webhook name")
	webhooksUpdateCmd.Flags().String("url", "", "New webhook endpoint URL")
	webhooksUpdateCmd.Flags().String("events", "", "New comma-separated topic IDs, e.g. event:klaviyo.sent_sms")
	webhooksUpdateCmd.Flags().String("secret", "", "New webhook signing secret")

	webhooksCmd.AddCommand(webhooksListCmd, webhooksGetCmd, webhooksCreateCmd, webhooksUpdateCmd, webhooksDeleteCmd)
	rootCmd.AddCommand(webhooksCmd)
}
