package commands

import (
	"context"
	"fmt"
	"os"

	"github.com/nicolasacchi/kv/internal/client"
	"github.com/spf13/cobra"
)

var privacyCmd = &cobra.Command{
	Use:   "privacy",
	Short: "GDPR data privacy operations",
	Long: `Request profile deletions.

Klaviyo has no endpoint for the status of a deletion request. To check the
result, look for the profile: kv profiles list --email <address>.

Examples:
  kv privacy request-deletion --email user@example.com --yes`,
}

var privacyRequestDeletionCmd = &cobra.Command{
	Use:   "request-deletion",
	Short: "Request profile deletion (GDPR)",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		c, err := getClient(cmd)
		if err != nil {
			return err
		}

		email, _ := cmd.Flags().GetString("email")
		phone, _ := cmd.Flags().GetString("phone")

		if email == "" && phone == "" {
			return fmt.Errorf("either --email or --phone is required")
		}

		if email != "" && phone != "" {
			return usageError("use either --email or --phone: the API refuses a deletion request with more than one identifier")
		}

		profile := map[string]any{}
		if email != "" {
			profile["email"] = email
		}
		if phone != "" {
			profile["phone_number"] = phone
		}

		body := map[string]any{
			"data": map[string]any{
				"type": "data-privacy-deletion-job",
				"attributes": map[string]any{
					"profile": map[string]any{
						"data": map[string]any{
							"type":       "profile",
							"attributes": profile,
						},
					},
				},
			},
		}

		if handled, err := gate(cmd, "submit a GDPR deletion request for the targeted profile"); handled {
			return err
		}
		resp, err := c.Post(ctx, "data-privacy-deletion-jobs", body)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Deletion request submitted.")
		return printData("privacy.request-deletion", client.FlattenResponse(resp, rawFlag))
	},
}

// privacyStatusCmd stays, hidden, for the scripts that still call it.
var privacyStatusCmd = &cobra.Command{
	Use:    "status <request-id>",
	Short:  "Not available: Klaviyo has no status endpoint",
	Hidden: true,
	RunE: func(_ *cobra.Command, _ []string) error {
		return usageError("Klaviyo has no status endpoint for deletion requests; look for the profile with: kv profiles list --email <address>")
	},
}

func init() {
	privacyRequestDeletionCmd.Flags().String("email", "", "Email address for deletion request (or --phone)")
	privacyRequestDeletionCmd.Flags().String("phone", "", "Phone number for deletion request (or --email)")

	privacyCmd.AddCommand(privacyRequestDeletionCmd, privacyStatusCmd)
	rootCmd.AddCommand(privacyCmd)
}
