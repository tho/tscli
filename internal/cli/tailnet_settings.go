package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"tailscale.com/client/tailscale/v2"
)

// TailnetSettingsCmd manages tailnet settings.
type TailnetSettingsCmd struct {
	Get    GetTailnetSettingsCmd    `cmd:"" default:"1" help:"Get tailnet settings."`
	Update UpdateTailnetSettingsCmd `cmd:"" help:"Update tailnet settings."`
}

// Help provides extended help for contextual --help output.
func (*TailnetSettingsCmd) Help() string {
	return "\"get\" returns the tailnet-wide settings, and \"update\" changes only the flags you pass and " +
		"preserves the rest. A boolean flag alone means true. Pass =false to turn a setting off, for " +
		"example --devices-approval-on=false.\n\n" +
		"Some settings interact with other groups: HTTPS requires MagicDNS (dns set-preferences), " +
		"network flow logging requires a Premium or Enterprise plan and feeds \"logging " +
		"get-network-flow-logs\", and external ACL management disables the admin console policy editor " +
		"so changes must go through \"policy-file\"."
}

// GetTailnetSettingsCmd retrieves the current tailnet settings.
type GetTailnetSettingsCmd struct{}

// Help provides extended help for contextual --help output.
func (*GetTailnetSettingsCmd) Help() string {
	return "Returns the tailnet-wide settings as one JSON object: external ACL management, device " +
		"approval, auto-updates, key duration, user approval and external-tailnet role, network flow " +
		"logging, route selection, posture identity collection, and HTTPS. MagicDNS lives in " +
		"\"dns preferences\". A setting the credential lacks the scope to read shows as false or empty."
}

// Run executes the get tailnet settings command.
func (*GetTailnetSettingsCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	settings, err := client.TailnetSettings().Get(ctx)
	if err != nil {
		return fmt.Errorf("get tailnet settings: %w", err)
	}

	return OutputJSON(w, settings)
}

// UpdateTailnetSettingsCmd updates the tailnet settings.
type UpdateTailnetSettingsCmd struct {
	Confirm

	ACLsExternallyManagedOn *bool   `help:"Enable or disable external ACL management." name:"acls-externally-managed-on"`
	ACLsExternalLink        *string `help:"URL of the external system that manages the policy file." name:"acls-external-link"`

	DevicesApprovalOn      *bool `help:"Enable or disable device approval requirement."`
	DevicesAutoUpdatesOn   *bool `help:"Enable or disable automatic device updates."`
	DevicesKeyDurationDays *int  `help:"Device key expiry in days (1-180)."`

	UsersApprovalOn                        *bool   `help:"Enable or disable user approval requirement."`
	UsersRoleAllowedToJoinExternalTailnets *string `enum:"none,admin,member" help:"Role allowed to join external tailnets (none, admin, or member)."`

	NetworkFlowLoggingOn        *bool   `help:"Enable or disable network flow logging."`
	RouteSelection              *string `enum:"active-passive-failover,regional-routing,regional-routing-failover,magicroute" help:"Subnet route selection algorithm (active-passive-failover, regional-routing, regional-routing-failover, or magicroute)."`
	PostureIdentityCollectionOn *bool   `help:"Enable or disable posture identity collection."`
	HTTPSEnabled                *bool   `help:"Enable or disable HTTPS." name:"https-enabled"`
}

// Help provides extended help for contextual --help output.
func (*UpdateTailnetSettingsCmd) Help() string {
	return "Updates one or more tailnet settings. " +
		"Only provided flags are changed and omitted settings are preserved. Passing no flag is an error. " +
		"Boolean flags toggle features on or off, and some settings interact (for example, HTTPS requires MagicDNS). " +
		"--route-selection picks the subnet route selection algorithm: active-passive-failover, regional-routing, " +
		"regional-routing-failover, or magicroute."
}

// Run executes the update tailnet settings command.
func (cmd *UpdateTailnetSettingsCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if cmd.isEmpty() {
		return errors.New("no tailnet settings specified: pass at least one setting flag")
	}

	if err := cmd.confirm(ctx, "Update tailnet settings?"); err != nil {
		return err
	}

	request := tailscale.UpdateTailnetSettingsRequest{
		ACLsExternallyManagedOn:     cmd.ACLsExternallyManagedOn,
		ACLsExternalLink:            cmd.ACLsExternalLink,
		DevicesApprovalOn:           cmd.DevicesApprovalOn,
		DevicesAutoUpdatesOn:        cmd.DevicesAutoUpdatesOn,
		DevicesKeyDurationDays:      cmd.DevicesKeyDurationDays,
		UsersApprovalOn:             cmd.UsersApprovalOn,
		NetworkFlowLoggingOn:        cmd.NetworkFlowLoggingOn,
		PostureIdentityCollectionOn: cmd.PostureIdentityCollectionOn,
		HTTPSEnabled:                cmd.HTTPSEnabled,
	}

	if cmd.UsersRoleAllowedToJoinExternalTailnets != nil {
		role := tailscale.RoleAllowedToJoinExternalTailnets(*cmd.UsersRoleAllowedToJoinExternalTailnets)
		request.UsersRoleAllowedToJoinExternalTailnets = &role
	}

	if cmd.RouteSelection != nil {
		selection := tailscale.RouteSelection(*cmd.RouteSelection)
		request.RouteSelection = &selection
	}

	if err := client.TailnetSettings().Update(ctx, request); err != nil {
		return fmt.Errorf("update tailnet settings: %w", err)
	}

	logger.InfoContext(ctx, "tailnet settings updated")

	return nil
}

// isEmpty reports whether no setting flag was passed.
func (cmd *UpdateTailnetSettingsCmd) isEmpty() bool {
	return cmd.ACLsExternallyManagedOn == nil &&
		cmd.ACLsExternalLink == nil &&
		cmd.DevicesApprovalOn == nil &&
		cmd.DevicesAutoUpdatesOn == nil &&
		cmd.DevicesKeyDurationDays == nil &&
		cmd.UsersApprovalOn == nil &&
		cmd.UsersRoleAllowedToJoinExternalTailnets == nil &&
		cmd.NetworkFlowLoggingOn == nil &&
		cmd.RouteSelection == nil &&
		cmd.PostureIdentityCollectionOn == nil &&
		cmd.HTTPSEnabled == nil
}
