package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/spf13/cobra"
)

var templatesCmd = &cobra.Command{
	Use:   "templates",
	Short: "Manage templates",
	Long: `List, get, and render templates.

Examples:
  kv templates list
  kv templates get <ID>
  kv templates render <ID>`,
}

var templatesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all templates",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if noPaginateFlag {
			resp, err := c.Get(ctx, "templates", nil)
			if err != nil {
				return err
			}
			return printData("templates.list", flattenList("templates.list", resp.Data))
		}

		return printList("templates.list", c, ctx, "templates", nil)
	},
}

var templatesGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Get template details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		resp, err := c.Get(ctx, "templates/"+args[0], nil)
		if err != nil {
			return err
		}
		return printData("templates.get", client.FlattenResponse(resp, rawFlag))
	},
}

var templatesRenderCmd = &cobra.Command{
	Use:   "render <id>",
	Short: "Render a template with optional context",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		// The API requires the context even when there is nothing to send.
		ctxData := map[string]any{}
		contextJSON, _ := cmd.Flags().GetString("context")
		if contextJSON != "" {
			if err := json.Unmarshal([]byte(contextJSON), &ctxData); err != nil {
				return fmt.Errorf("invalid --context JSON: %w", err)
			}
			if ctxData == nil { // --context null
				ctxData = map[string]any{}
			}
		}

		body := jsonapiBodyWithID("template", args[0], map[string]any{"context": ctxData})
		resp, err := c.PostRead(ctx, "template-render", body)
		if err != nil {
			return err
		}
		return printData("templates.render", client.FlattenResponse(resp, rawFlag))
	},
}

var templatesCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new template",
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

		editorType, _ := cmd.Flags().GetString("editor-type")
		switch editorType {
		case "CODE", "USER_DRAGGABLE":
		case "SYSTEM_DRAGGABLE", "DRAG_AND_DROP":
			return usageError("--editor-type %s is not supported: a drag-and-drop template needs a definition, not HTML; use CODE or USER_DRAGGABLE", editorType)
		default:
			return usageError("%q is not valid for --editor-type; use CODE or USER_DRAGGABLE", editorType)
		}

		html, _ := cmd.Flags().GetString("html")
		if html == "" {
			return usageError("--html is required: the API does not create a %s template without HTML", editorType)
		}
		if strings.HasPrefix(html, "@") {
			fileData, err := os.ReadFile(html[1:])
			if err != nil {
				return fmt.Errorf("read html file: %w", err)
			}
			html = string(fileData)
		}

		body := jsonapiBody("template", map[string]any{
			"name":        name,
			"editor_type": editorType,
			"html":        html,
		})
		resp, err := c.Post(ctx, "templates", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Template created.")
		return printData("templates.create", client.FlattenResponse(resp, rawFlag))
	},
}

var templatesUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Update a template",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		name, _ := cmd.Flags().GetString("name")
		html, _ := cmd.Flags().GetString("html")

		attrs := map[string]any{}
		if name != "" {
			attrs["name"] = name
		}
		if html != "" {
			if strings.HasPrefix(html, "@") {
				fileData, err := os.ReadFile(html[1:])
				if err != nil {
					return fmt.Errorf("read html file: %w", err)
				}
				html = string(fileData)
			}
			attrs["html"] = html
		}

		if len(attrs) == 0 {
			return fmt.Errorf("at least one attribute to update is required (--name, --html)")
		}

		body := jsonapiBodyWithID("template", args[0], attrs)
		resp, err := c.Patch(ctx, "templates/"+args[0], body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Template updated.")
		return printData("templates.update", client.FlattenResponse(resp, rawFlag))
	},
}

var templatesCloneCmd = &cobra.Command{
	Use:   "clone <id>",
	Short: "Clone a template",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		attrs := map[string]any{}
		name, _ := cmd.Flags().GetString("name")
		if name != "" {
			attrs["name"] = name
		}

		body := jsonapiBodyWithID("template", args[0], attrs)
		resp, err := c.Post(ctx, "template-clone", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Template cloned.")
		return printData("templates.clone", client.FlattenResponse(resp, rawFlag))
	},
}

var templatesDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a template",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		if handled, err := gate(cmd, fmt.Sprintf("delete template %s", args[0])); handled {
			return err
		}
		err = c.Delete(ctx, "templates/"+args[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Template deleted.")
		return nil
	},
}

func init() {
	addFullFlag(templatesListCmd, "templates.list")

	templatesCreateCmd.Flags().String("name", "", "Template name (required)")
	templatesCreateCmd.Flags().String("html", "", "HTML content or @filepath to read from file (required)")
	templatesCreateCmd.Flags().String("editor-type", "CODE", "Editor type (CODE or USER_DRAGGABLE)")

	templatesUpdateCmd.Flags().String("name", "", "New template name")
	templatesUpdateCmd.Flags().String("html", "", "New HTML content or @filepath to read from file")

	templatesCloneCmd.Flags().String("name", "", "Name for the cloned template")

	templatesRenderCmd.Flags().String("context", "", "Render context as JSON string (default {})")

	templatesCmd.AddCommand(templatesListCmd, templatesGetCmd, templatesCreateCmd, templatesUpdateCmd, templatesCloneCmd, templatesDeleteCmd, templatesRenderCmd)
	rootCmd.AddCommand(templatesCmd)
}
