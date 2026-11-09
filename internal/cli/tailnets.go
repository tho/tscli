package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"tailscale.com/client/tailscale/v2"
)

// TailnetsCmd manages the tailnets of an organization.
type TailnetsCmd struct {
	List   ListTailnetsCmd  `cmd:"" default:"1" help:"List organization tailnets."`
	Create CreateTailnetCmd `cmd:"" help:"Create an API-only tailnet."`
	Delete DeleteTailnetCmd `cmd:"" help:"Delete a tailnet by ID."`
}

// Help provides extended help for contextual --help output.
func (*TailnetsCmd) Help() string {
	return "Organization-level tailnet management. \"list\" and \"create\" operate on the organization " +
		"that owns the credential, not on a single tailnet, and need the tailnets:read (list) or tailnets " +
		"(create) scope. \"delete\" removes the tailnet whose ID you pass, along with all of its users, " +
		"devices, and configuration.\n\n" +
		"\"create\" makes an API-only tailnet and returns an OAuth client scoped to it. The client secret " +
		"is shown only once, so store it immediately. Export that id and secret as TSCLI_OAUTH_CLIENT_ID " +
		"and TSCLI_OAUTH_CLIENT_SECRET, and unset TSCLI_API_KEY (it takes precedence), to manage the new " +
		"tailnet with the other command groups."
}

// ListTailnetsCmd lists every tailnet in the organization.
type ListTailnetsCmd struct{}

// Help provides extended help for contextual --help output.
func (*ListTailnetsCmd) Help() string {
	return "Lists every tailnet in the organization with its id, display name, organization id, and creation time."
}

// Run executes the list tailnets command.
func (*ListTailnetsCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	tailnets, err := client.Tailnets().List(ctx)
	if err != nil {
		return fmt.Errorf("list tailnets: %w", err)
	}

	return OutputJSON(w, tailnets)
}

// CreateTailnetCmd creates a new API-only tailnet.
type CreateTailnetCmd struct {
	Confirm

	DisplayName string `help:"Human-readable name for the new tailnet." required:"true"`
}

// Help provides extended help for contextual --help output.
func (*CreateTailnetCmd) Help() string {
	return "Creates an API-only tailnet in the organization. The response includes an OAuth client " +
		"(id and secret) with the all scope on the new tailnet. The secret is returned only on creation. " +
		"Display names may contain letters, numbers, spaces, apostrophes, and hyphens and must be unique " +
		"in the organization, which holds at most 10 tailnets including the original."
}

// Run executes the create tailnet command.
func (cmd *CreateTailnetCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Create tailnet %q?", cmd.DisplayName)); err != nil {
		return err
	}

	tailnet, err := client.Tailnets().Create(ctx, tailscale.CreateTailnetRequest{DisplayName: cmd.DisplayName})
	if err != nil {
		return fmt.Errorf("create tailnet: %w", err)
	}

	logger.InfoContext(ctx, "tailnet created",
		slog.String("tailnet_id", tailnet.ID),
	)

	return OutputJSON(w, tailnet)
}

// DeleteTailnetCmd deletes the tailnet named by its ID argument.
type DeleteTailnetCmd struct {
	Confirm

	TailnetID string `arg:"" help:"ID of the tailnet to delete (from \"tailnets list\" or \"create\")." name:"tailnet-id"`
}

// Help provides extended help for contextual --help output.
func (*DeleteTailnetCmd) Help() string {
	return "Permanently deletes the tailnet with the given ID, including every user, device, and setting " +
		"in it. Requires the all scope. Authenticate with the OAuth client returned by \"create\", or set " +
		"TSCLI_TAILNET to the same ID to use a client from the creating tailnet. The ID must match " +
		"TSCLI_TAILNET when it is set, and the API rejects a credential for a different tailnet. This " +
		"cannot be undone."
}

// Run executes the delete tailnet command.
func (cmd *DeleteTailnetCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if client.Tailnet != "" && client.Tailnet != cmd.TailnetID {
		return fmt.Errorf("tailnet %s does not match TSCLI_TAILNET %s", cmd.TailnetID, client.Tailnet)
	}

	// The library builds /api/v2/tailnet/<Tailnet>, so naming the ID instead of
	// the "-" default lets the API refuse a credential for another tailnet.
	client.Tailnet = cmd.TailnetID

	if err := cmd.confirm(ctx, fmt.Sprintf("Delete tailnet %s and everything in it?", cmd.TailnetID)); err != nil {
		return err
	}

	if err := client.Tailnets().Delete(ctx); err != nil {
		return fmt.Errorf("delete tailnet: %w", err)
	}

	logger.InfoContext(ctx, "tailnet deleted", slog.String("tailnet", cmd.TailnetID))

	return nil
}
