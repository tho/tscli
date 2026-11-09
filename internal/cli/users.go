package cli

import (
	"context"
	"fmt"
	"io"

	"tailscale.com/client/tailscale/v2"
)

// UsersCmd manages and queries users in the tailnet.
type UsersCmd struct {
	List ListUsersCmd `cmd:"" default:"1" help:"List users."`
	Get  GetUserCmd   `cmd:"" help:"Get a user."`
}

// Help provides extended help for contextual --help output.
func (*UsersCmd) Help() string {
	return "Read-only: tscli lists and inspects users but does not change roles, approve, suspend, " +
		"restore, or delete them: use the admin console or the API directly for those. " +
		"A \"member\" belongs to the tailnet, and a \"shared\" user comes from another tailnet and was " +
		"granted access through node sharing."
}

// ListUsersCmd lists users.
type ListUsersCmd struct {
	Type tailscale.UserType `enum:",member,shared,all" default:"" help:"Filter by user type (the API returns only members when omitted)."`
	Role tailscale.UserRole `enum:",owner,member,admin,it-admin,network-admin,billing-admin,auditor,all" default:"" help:"Filter by role."`
}

// Help provides extended help for contextual --help output.
func (*ListUsersCmd) Help() string {
	return "Lists users in the tailnet. Without --type the API returns only members. Pass --type shared " +
		"or --type all to include shared users. --role accepts owner, member, admin, it-admin, " +
		"network-admin, billing-admin, auditor, or all."
}

// Run executes the list users command.
func (cmd *ListUsersCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	var typeFilter *tailscale.UserType
	if cmd.Type != "" {
		typeFilter = &cmd.Type
	}

	var roleFilter *tailscale.UserRole
	if cmd.Role != "" {
		roleFilter = &cmd.Role
	}

	users, err := client.Users().List(ctx, typeFilter, roleFilter)
	if err != nil {
		return fmt.Errorf("list users: %w", err)
	}

	return OutputJSON(w, users)
}

// GetUserCmd gets a user by ID.
type GetUserCmd struct {
	ID string `arg:"" help:"User ID."`
}

// Help provides extended help for contextual --help output.
func (*GetUserCmd) Help() string {
	return "Retrieves a single user by ID, including their role, status, login name, and tailnet membership details."
}

// Run executes the get user command.
func (cmd *GetUserCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	user, err := client.Users().Get(ctx, cmd.ID)
	if err != nil {
		return fmt.Errorf("get user: %w", err)
	}

	return OutputJSON(w, user)
}
