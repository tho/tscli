package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/alecthomas/kong"
	"tailscale.com/client/tailscale/v2"
)

// PostureCmd manages device posture integrations within the tailnet.
type PostureCmd struct {
	List   ListPostureIntegrationsCmd  `cmd:"" default:"1" help:"List posture integrations."`
	Get    GetPostureIntegrationCmd    `cmd:"" help:"Get a posture integration."`
	Create CreatePostureIntegrationCmd `cmd:"" help:"Create a posture integration."`
	Update UpdatePostureIntegrationCmd `cmd:"" help:"Update a posture integration."`
	Delete DeletePostureIntegrationCmd `cmd:"" help:"Delete a posture integration."`
}

// Help provides extended help for contextual --help output.
func (*PostureCmd) Help() string {
	return "Posture integrations connect endpoint security providers (CrowdStrike Falcon, Fleet, Huntress, " +
		"Intune, Jamf Pro, Kandji, Kolide, SentinelOne) so their device signals can be used in policy rules " +
		"and show up as device posture attributes (see \"devices posture-attributes\"). " +
		"Integrations are addressed by the id from \"list\". Credentials are never returned."
}

// ListPostureIntegrationsCmd lists all posture integrations.
type ListPostureIntegrationsCmd struct{}

// Help provides extended help for contextual --help output.
func (*ListPostureIntegrationsCmd) Help() string {
	return "Lists all device posture integrations configured for the tailnet."
}

// Run executes the list posture integrations command.
func (*ListPostureIntegrationsCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	integrations, err := client.DevicePosture().ListIntegrations(ctx)
	if err != nil {
		return fmt.Errorf("list posture integrations: %w", err)
	}

	return OutputJSON(w, integrations)
}

// GetPostureIntegrationCmd retrieves a specific posture integration by ID.
type GetPostureIntegrationCmd struct {
	ID string `arg:"" help:"Integration ID."`
}

// Help provides extended help for contextual --help output.
func (*GetPostureIntegrationCmd) Help() string {
	return "Retrieves a single posture integration by ID, including provider type and configuration. " +
		"Credentials are not returned."
}

// Run executes the get posture integration command.
func (cmd *GetPostureIntegrationCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	integration, err := client.DevicePosture().GetIntegration(ctx, cmd.ID)
	if err != nil {
		return fmt.Errorf("get posture integration: %w", err)
	}

	return OutputJSON(w, integration)
}

// CreatePostureIntegrationCmd creates a new posture integration.
type CreatePostureIntegrationCmd struct {
	Confirm

	Provider         string               `help:"Provider type (falcon, fleet, huntress, intune, jamfpro, kandji, kolide, or sentinelone)." enum:"falcon,fleet,huntress,intune,jamfpro,kandji,kolide,sentinelone" required:"true"`
	CloudID          string               `help:"Provider cloud: Falcon region, Intune global or us-gov, or your Jamf Pro, Kandji, or SentinelOne domain."`
	ClientID         string               `help:"OAuth client ID for the posture provider."`
	TenantID         string               `help:"Azure AD tenant ID (Intune only)."`
	ClientSecretFile kong.FileContentFlag `help:"File holding the provider's OAuth client secret (/dev/stdin to pipe it)."`
}

// Help provides extended help for contextual --help output.
func (*CreatePostureIntegrationCmd) Help() string {
	return "Creates a new device posture integration. Only one integration per provider is allowed " +
		"(a duplicate returns 409). Required credentials depend on --provider. " +
		"For falcon: --cloud-id (us-1, us-2, eu-1, or us-gov), --client-id, and --client-secret-file. " +
		"For intune: --cloud-id (global or us-gov), --tenant-id, --client-id, and --client-secret-file. " +
		"For jamfpro: --cloud-id (your domain, for example example.jamfcloud.com), --client-id, and " +
		"--client-secret-file. " +
		"For kandji and sentinelone: --cloud-id (your domain, for example example.sentinelone.net) and " +
		"--client-secret-file. " +
		"For kolide: only --client-secret-file. For fleet and huntress, consult the provider's Tailscale " +
		"integration guide for which of these to pass. The secret is read from a file so it stays out of " +
		"shell history and ps, for example --client-secret-file <(pass show falcon)."
}

// Run executes the create posture integration command.
func (cmd *CreatePostureIntegrationCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	secret, err := clientSecret(cmd.ClientSecretFile)
	if err != nil {
		return err
	}

	if ferr := cmd.confirm(ctx, "Create posture integration?"); ferr != nil {
		return ferr
	}

	request := tailscale.CreatePostureIntegrationRequest{
		Provider:     tailscale.PostureIntegrationProvider(cmd.Provider),
		CloudID:      cmd.CloudID,
		ClientID:     cmd.ClientID,
		TenantID:     cmd.TenantID,
		ClientSecret: secret,
	}

	integration, err := client.DevicePosture().CreateIntegration(ctx, request)
	if err != nil {
		return fmt.Errorf("create posture integration: %w", err)
	}

	logger.InfoContext(ctx, "posture integration created",
		slog.String("integration_id", integration.ID),
	)

	return OutputJSON(w, integration)
}

// UpdatePostureIntegrationCmd updates an existing posture integration.
type UpdatePostureIntegrationCmd struct {
	Confirm

	CloudID          string               `help:"Provider cloud: Falcon region, Intune global or us-gov, or your Jamf Pro, Kandji, or SentinelOne domain."`
	ClientID         string               `help:"OAuth client ID for the posture provider."`
	TenantID         string               `help:"Azure AD tenant ID (Intune only)."`
	ClientSecretFile kong.FileContentFlag `help:"File holding the new client secret (/dev/stdin to pipe it). The secret is kept if omitted."`

	ID string `arg:"" help:"Integration ID."`
}

// Help provides extended help for contextual --help output.
func (*UpdatePostureIntegrationCmd) Help() string {
	return "Updates an existing posture integration's credentials. " +
		"Only provided fields are updated, and the client secret is preserved if omitted. " +
		"At least one of --cloud-id, --client-id, --tenant-id, or --client-secret-file is required."
}

// Run executes the update posture integration command.
func (cmd *UpdatePostureIntegrationCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	secret, err := clientSecret(cmd.ClientSecretFile)
	if err != nil {
		return err
	}

	if cmd.CloudID == "" && cmd.ClientID == "" && cmd.TenantID == "" && secret == "" {
		return errors.New("no posture integration fields specified: " +
			"pass at least one of --cloud-id, --client-id, --tenant-id, or --client-secret-file")
	}

	if ferr := cmd.confirm(ctx, fmt.Sprintf("Update posture integration %s?", cmd.ID)); ferr != nil {
		return ferr
	}

	request := tailscale.UpdatePostureIntegrationRequest{
		CloudID:  cmd.CloudID,
		ClientID: cmd.ClientID,
		TenantID: cmd.TenantID,
	}

	if secret != "" {
		request.ClientSecret = &secret
	}

	integration, err := client.DevicePosture().UpdateIntegration(ctx, cmd.ID, request)
	if err != nil {
		return fmt.Errorf("update posture integration: %w", err)
	}

	logger.InfoContext(ctx, "posture integration updated",
		slog.String("integration_id", cmd.ID),
	)

	return OutputJSON(w, integration)
}

// DeletePostureIntegrationCmd deletes a posture integration by ID.
type DeletePostureIntegrationCmd struct {
	Confirm

	ID string `arg:"" help:"Integration ID."`
}

// clientSecret returns the contents of --client-secret-file without its
// trailing newline, or "" when the flag is omitted. An empty file is an error,
// so a broken secret source is not mistaken for an omitted secret.
func clientSecret(file kong.FileContentFlag) (string, error) {
	if file == nil {
		return "", nil
	}

	secret := strings.TrimRight(string(file), "\r\n")
	if secret == "" {
		return "", errors.New("--client-secret-file is empty")
	}

	return secret, nil
}

// Help provides extended help for contextual --help output.
func (*DeletePostureIntegrationCmd) Help() string {
	return "Permanently removes a posture integration."
}

// Run executes the delete posture integration command.
func (cmd *DeletePostureIntegrationCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Delete posture integration %s?", cmd.ID)); err != nil {
		return err
	}

	if err := client.DevicePosture().DeleteIntegration(ctx, cmd.ID); err != nil {
		return fmt.Errorf("delete posture integration: %w", err)
	}

	logger.InfoContext(ctx, "posture integration deleted",
		slog.String("integration_id", cmd.ID),
	)

	return nil
}
