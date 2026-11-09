package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"tailscale.com/client/tailscale/v2"
)

// ContactsCmd manages contacts within the tailnet.
type ContactsCmd struct {
	Get    GetContactsCmd    `cmd:"" default:"1" help:"Get contacts."`
	Update UpdateContactsCmd `cmd:"" help:"Update a contact."`
}

// Help provides extended help for contextual --help output.
func (*ContactsCmd) Help() string {
	return "The tailnet has exactly three contacts, account, support, and security, " +
		"each holding an email address (plus fallbackEmail and needsVerification while a changed " +
		"address awaits verification). " +
		"\"get\" returns all three in one object, and \"update\" changes one of them."
}

// GetContactsCmd retrieves all contacts for the tailnet.
type GetContactsCmd struct{}

// Help provides extended help for contextual --help output.
func (*GetContactsCmd) Help() string {
	return "Returns all tailnet contact email addresses (account, support, and security contacts) as a single JSON object."
}

// Run executes the get contacts command.
func (*GetContactsCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	contacts, err := client.Contacts().Get(ctx)
	if err != nil {
		return fmt.Errorf("get contacts: %w", err)
	}

	return OutputJSON(w, contacts)
}

// UpdateContactsCmd updates a specific contact.
type UpdateContactsCmd struct {
	Confirm

	Type  string `arg:"" help:"Contact type (account, support, or security)." enum:"account,support,security"`
	Email string `arg:"" help:"Email address."`
}

// Help provides extended help for contextual --help output.
func (*UpdateContactsCmd) Help() string {
	return "Updates the email address for one contact type. " +
		"The type argument must be account, support, or security. " +
		"Only one contact can be updated per invocation. A changed address receives a verification email " +
		"and does not take effect until it is verified."
}

// Run executes the update contact command.
func (cmd *UpdateContactsCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Update %s contact?", cmd.Type)); err != nil {
		return err
	}

	contactType := tailscale.ContactType(cmd.Type)

	request := tailscale.UpdateContactRequest{
		Email: &cmd.Email,
	}

	if err := client.Contacts().Update(ctx, contactType, request); err != nil {
		return fmt.Errorf("update contact: %w", err)
	}

	logger.InfoContext(ctx, "contact updated",
		slog.String("contact_type", cmd.Type),
	)

	return nil
}
