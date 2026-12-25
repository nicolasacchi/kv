package commands

import (
	"context"
	"fmt"
	"os"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/spf13/cobra"
)

var tagsCmd = &cobra.Command{
	Use:   "tags",
	Short: "Manage tags",
	Long: `List, get, create, assign, and remove tags.

Examples:
  kv tags list
  kv tags get <ID>
  kv tags create --name "Sale"
  kv tags assign <TAG_ID> --resource-type campaign --resource-id <ID>`,
}

var tagsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all tags",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if noPaginateFlag {
			resp, err := c.Get(ctx, "tags", nil)
			if err != nil {
				return err
			}
			return printData("tags.list", client.FlattenResponse(resp, rawFlag))
		}

		return printList("tags.list", c, ctx, "tags", nil)
	},
}

var tagsGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Get tag details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		resp, err := c.Get(ctx, "tags/"+args[0], nil)
		if err != nil {
			return err
		}
		return printData("tags.get", client.FlattenResponse(resp, rawFlag))
	},
}

var tagsCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new tag",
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

		attrs := map[string]any{"name": name}

		groupID, _ := cmd.Flags().GetString("group-id")
		body := jsonapiBody("tag", attrs)
		if groupID != "" {
			bodyData := body["data"].(map[string]any)
			bodyData["relationships"] = map[string]any{
				"tag-group": jsonapiRelationship("tag-group", groupID),
			}
		}

		resp, err := c.Post(ctx, "tags", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Tag created.")
		return printData("tags.create", client.FlattenResponse(resp, rawFlag))
	},
}

// checkTagResource refuses the resource types that cannot have a tag: the type
// is also a part of the request path.
func checkTagResource(resourceType string) error {
	switch resourceType {
	case "campaign", "flow", "list", "segment":
		return nil
	}
	return usageError("%q is not valid for --resource-type; valid values: campaign, flow, list, segment", resourceType)
}

var tagsAssignCmd = &cobra.Command{
	Use:   "assign <tag-id>",
	Short: "Assign a tag to a resource",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		resourceType, _ := cmd.Flags().GetString("resource-type")
		resourceID, _ := cmd.Flags().GetString("resource-id")
		if resourceType == "" || resourceID == "" {
			return fmt.Errorf("--resource-type and --resource-id are required")
		}
		if err := checkTagResource(resourceType); err != nil {
			return err
		}

		path := fmt.Sprintf("tags/%s/relationships/%ss", args[0], resourceType)
		_, err = c.Post(ctx, path, resourceRefs(resourceType, resourceID))
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Tag assigned.")
		return nil
	},
}

var tagsUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Update a tag",
	Args:  cobra.ExactArgs(1),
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

		body := jsonapiBodyWithID("tag", args[0], map[string]any{
			"name": name,
		})

		resp, err := c.Patch(ctx, "tags/"+args[0], body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Tag updated.")
		return printData("tags.update", client.FlattenResponse(resp, rawFlag))
	},
}

var tagsDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a tag",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if handled, err := gate(cmd, fmt.Sprintf("delete tag %s", args[0])); handled {
			return err
		}
		err = c.Delete(ctx, "tags/"+args[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Tag deleted.")
		return nil
	},
}

var tagsRemoveCmd = &cobra.Command{
	Use:   "remove <tag-id>",
	Short: "Remove a tag from a resource",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		resourceType, _ := cmd.Flags().GetString("resource-type")
		resourceID, _ := cmd.Flags().GetString("resource-id")
		if resourceType == "" || resourceID == "" {
			return fmt.Errorf("--resource-type and --resource-id are required")
		}
		if err := checkTagResource(resourceType); err != nil {
			return err
		}

		path := fmt.Sprintf("tags/%s/relationships/%ss", args[0], resourceType)
		if handled, err := gate(cmd, fmt.Sprintf("remove tag %s from %s %s", args[0], resourceType, resourceID)); handled {
			return err
		}
		err = c.DeleteWithBody(ctx, path, resourceRefs(resourceType, resourceID))
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Tag removed.")
		return nil
	},
}

func init() {
	tagsCreateCmd.Flags().String("name", "", "Tag name (required)")
	tagsCreateCmd.Flags().String("group-id", "", "Tag group ID")

	tagsAssignCmd.Flags().String("resource-type", "", "Resource type (campaign, flow, list, segment)")
	tagsAssignCmd.Flags().String("resource-id", "", "Resource ID")

	tagsRemoveCmd.Flags().String("resource-type", "", "Resource type (campaign, flow, list, segment)")
	tagsRemoveCmd.Flags().String("resource-id", "", "Resource ID")

	tagsUpdateCmd.Flags().String("name", "", "New tag name (required)")

	tagsCmd.AddCommand(tagsListCmd, tagsGetCmd, tagsCreateCmd, tagsUpdateCmd, tagsDeleteCmd, tagsAssignCmd, tagsRemoveCmd)
	rootCmd.AddCommand(tagsCmd)
}
