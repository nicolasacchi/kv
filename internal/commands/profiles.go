package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/spf13/cobra"
)

var profilesCmd = &cobra.Command{
	Use:   "profiles",
	Short: "Manage profiles",
	Long: `List, get, create, update, and suppress profiles.

Examples:
  kv profiles list --email user@example.com
  kv profiles get <ID>
  kv profiles create --email user@example.com --first-name Jane
  kv profiles suppress <ID> --yes`,
}

var profilesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List profiles",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		params := url.Values{}
		email, _ := cmd.Flags().GetString("email")
		phone, _ := cmd.Flags().GetString("phone")

		filter := buildFilter(
			filterEquals("email", email),
			filterEquals("phone_number", phone),
		)
		if filter != "" {
			params.Set("filter", filter)
		}

		if noPaginateFlag {
			resp, err := c.Get(ctx, "profiles", params)
			if err != nil {
				return err
			}
			return printData("profiles.list", client.FlattenResponse(resp, rawFlag))
		}

		return printList("profiles.list", c, ctx, "profiles", params)
	},
}

var profilesGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Get profile details",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		resp, err := c.Get(ctx, "profiles/"+args[0], nil)
		if err != nil {
			return err
		}
		return printData("profiles.get", client.FlattenResponse(resp, rawFlag))
	},
}

var profilesCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new profile",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		email, _ := cmd.Flags().GetString("email")
		firstName, _ := cmd.Flags().GetString("first-name")
		lastName, _ := cmd.Flags().GetString("last-name")
		phone, _ := cmd.Flags().GetString("phone")
		propertiesJSON, _ := cmd.Flags().GetString("properties")

		if email == "" {
			return fmt.Errorf("--email is required")
		}

		attrs := map[string]any{
			"email": email,
		}
		if firstName != "" {
			attrs["first_name"] = firstName
		}
		if lastName != "" {
			attrs["last_name"] = lastName
		}
		if phone != "" {
			attrs["phone_number"] = phone
		}
		if propertiesJSON != "" {
			var props map[string]any
			if err := json.Unmarshal([]byte(propertiesJSON), &props); err != nil {
				return fmt.Errorf("invalid --properties JSON: %w", err)
			}
			attrs["properties"] = props
		}

		body := jsonapiBody("profile", attrs)
		resp, err := c.Post(ctx, "profiles", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Profile created.")
		return printData("profiles.create", client.FlattenResponse(resp, rawFlag))
	},
}

var profilesUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Update profile attributes",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		firstName, _ := cmd.Flags().GetString("first-name")
		lastName, _ := cmd.Flags().GetString("last-name")
		phone, _ := cmd.Flags().GetString("phone")
		propertiesJSON, _ := cmd.Flags().GetString("properties")

		attrs := map[string]any{}
		if firstName != "" {
			attrs["first_name"] = firstName
		}
		if lastName != "" {
			attrs["last_name"] = lastName
		}
		if phone != "" {
			attrs["phone_number"] = phone
		}
		if propertiesJSON != "" {
			var props map[string]any
			if err := json.Unmarshal([]byte(propertiesJSON), &props); err != nil {
				return fmt.Errorf("invalid --properties JSON: %w", err)
			}
			attrs["properties"] = props
		}

		if len(attrs) == 0 {
			return fmt.Errorf("at least one attribute to update is required")
		}

		body := jsonapiBodyWithID("profile", args[0], attrs)
		resp, err := c.Patch(ctx, "profiles/"+args[0], body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Profile updated.")
		return printData("profiles.update", client.FlattenResponse(resp, rawFlag))
	},
}

var profilesSuppressCmd = &cobra.Command{
	Use:   "suppress <id|email>",
	Short: "Suppress a profile from email marketing",
	Long: `Suppress a profile from email marketing.

The API suppresses e-mail addresses, not profile IDs: with an ID, kv first reads
the address of the profile (also with --dry-run) and fails if there is none.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		email, action := args[0], "suppress the profile with the given e-mail address"
		isID := !strings.Contains(args[0], "@")
		if isID {
			action = fmt.Sprintf("suppress profile %s", args[0])
		}
		if handled, err := gate(cmd, action); handled {
			return err
		}
		if isID {
			if email, err = profileEmail(ctx, c, args[0]); err != nil {
				return err
			}
		}

		body := jsonapiBody("profile-suppression-bulk-create-job", map[string]any{
			"profiles": map[string]any{
				"data": []map[string]any{
					{"type": "profile", "attributes": map[string]any{"email": email}},
				},
			},
		})
		resp, err := c.Post(ctx, "profile-suppression-bulk-create-jobs", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Profile suppressed.")
		return printData("profiles.suppress", client.FlattenResponse(resp, rawFlag))
	},
}

// profileEmail reads the e-mail address of a profile.
func profileEmail(ctx context.Context, c *client.Client, id string) (string, error) {
	resp, err := c.Get(ctx, "profiles/"+url.PathEscape(id), nil)
	if err != nil {
		return "", err
	}
	var p struct {
		Attributes struct {
			Email string `json:"email"`
		} `json:"attributes"`
	}
	if err := json.Unmarshal(resp.Data, &p); err != nil {
		return "", fmt.Errorf("unexpected response format: %w", err)
	}
	if p.Attributes.Email == "" {
		return "", usageError("profile %s has no e-mail address: the API can only suppress an address", id)
	}
	return p.Attributes.Email, nil
}

var profilesMergeCmd = &cobra.Command{
	Use:   "merge",
	Short: "Merge two profiles",
	Long: `Merge the source profile into the destination profile.

WARNING: the source profile is deleted. This operation cannot be undone.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		source, _ := cmd.Flags().GetString("source")
		destination, _ := cmd.Flags().GetString("destination")
		if source == "" || destination == "" {
			return fmt.Errorf("both --source and --destination profile IDs are required")
		}

		if source == destination {
			return usageError("--source and --destination are the same profile")
		}

		body := map[string]any{
			"data": map[string]any{
				"type": "profile-merge",
				"id":   destination,
				"relationships": map[string]any{
					"profiles": map[string]any{
						"data": []map[string]any{
							{"type": "profile", "id": source},
						},
					},
				},
			},
		}

		if handled, err := gate(cmd, fmt.Sprintf("merge profile %s into %s (cannot be undone)", source, destination)); handled {
			return err
		}
		if !dryRunFlag {
			fmt.Fprintf(os.Stderr, "WARNING: Merging profile %s into %s. This cannot be undone.\n", source, destination)
		}
		resp, err := c.Post(ctx, "profile-merge", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Profiles merged.")
		return printData("profiles.merge", client.FlattenResponse(resp, rawFlag))
	},
}

func init() {
	profilesListCmd.Flags().String("email", "", "Filter by email")
	profilesListCmd.Flags().String("phone", "", "Filter by phone number")

	profilesCreateCmd.Flags().String("email", "", "Email address (required)")
	profilesCreateCmd.Flags().String("first-name", "", "First name")
	profilesCreateCmd.Flags().String("last-name", "", "Last name")
	profilesCreateCmd.Flags().String("phone", "", "Phone number")
	profilesCreateCmd.Flags().String("properties", "", "Custom properties as JSON string")

	profilesUpdateCmd.Flags().String("first-name", "", "First name")
	profilesUpdateCmd.Flags().String("last-name", "", "Last name")
	profilesUpdateCmd.Flags().String("phone", "", "Phone number")
	profilesUpdateCmd.Flags().String("properties", "", "Custom properties as JSON string")

	profilesMergeCmd.Flags().String("source", "", "Source profile ID to merge from, deleted by the merge (required)")
	profilesMergeCmd.Flags().String("destination", "", "Destination profile ID to merge into (required)")

	profilesCmd.AddCommand(profilesListCmd, profilesGetCmd, profilesCreateCmd, profilesUpdateCmd, profilesSuppressCmd, profilesMergeCmd)
	rootCmd.AddCommand(profilesCmd)
}
