package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"

	"tailscale.com/client/tailscale/v2"
)

// WebhooksCmd manages webhooks within the tailnet.
type WebhooksCmd struct {
	List         ListWebhooksCmd        `cmd:"" default:"1" help:"List webhooks."`
	Get          GetWebhookCmd          `cmd:"" help:"Get a webhook."`
	Create       CreateWebhookCmd       `cmd:"" help:"Create a webhook."`
	Update       UpdateWebhookCmd       `cmd:"" help:"Update a webhook."`
	Delete       DeleteWebhookCmd       `cmd:"" help:"Delete a webhook."`
	Test         TestWebhookCmd         `cmd:"" help:"Test a webhook."`
	RotateSecret RotateWebhookSecretCmd `cmd:"" help:"Rotate webhook secret." name:"rotate-secret"`
}

// Help provides extended help for contextual --help output.
func (*WebhooksCmd) Help() string {
	return "Webhooks deliver tailnet events to an HTTPS endpoint, addressed by the endpointId from " +
		"\"list\". The signing secret is returned only by \"create\" and rotate-secret, so store it " +
		"immediately. The endpoint URL and provider type are fixed after creation: \"update\" only " +
		"replaces the subscription list, so delete and re-create to change the URL."
}

// ListWebhooksCmd lists all webhooks.
type ListWebhooksCmd struct{}

// Help provides extended help for contextual --help output.
func (*ListWebhooksCmd) Help() string {
	return "Lists all webhook endpoints configured for the tailnet."
}

// Run executes the list webhooks command.
func (*ListWebhooksCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	webhooks, err := client.Webhooks().List(ctx)
	if err != nil {
		return fmt.Errorf("list webhooks: %w", err)
	}

	return OutputJSON(w, webhooks)
}

// GetWebhookCmd retrieves a specific webhook by endpoint ID.
type GetWebhookCmd struct {
	EndpointID string `arg:"" help:"Endpoint ID."`
}

// Help provides extended help for contextual --help output.
func (*GetWebhookCmd) Help() string {
	return "Retrieves a single webhook endpoint by ID, including its URL, subscriptions, and provider type. " +
		"The secret is not returned, so use rotate-secret if it was lost."
}

// Run executes the get webhook command.
func (cmd *GetWebhookCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	webhook, err := client.Webhooks().Get(ctx, cmd.EndpointID)
	if err != nil {
		return fmt.Errorf("get webhook: %w", err)
	}

	return OutputJSON(w, webhook)
}

// CreateWebhookCmd creates a new webhook.
type CreateWebhookCmd struct {
	Confirm

	EndpointURL   string   `help:"HTTPS URL that receives events (port 80 or 443)." required:"true"`
	ProviderType  string   `name:"provider" help:"Provider type (slack, mattermost, googlechat, discord, or empty for generic)." enum:",slack,mattermost,googlechat,discord" default:""`
	Subscriptions []string `help:"Subscriptions (e.g. nodeCreated,nodeDeleted)." required:"true"`
}

// Help provides extended help for contextual --help output.
func (*CreateWebhookCmd) Help() string {
	return "Creates a new webhook endpoint. The response includes the webhook secret, which is shown " +
		"only once. Set --provider for slack, mattermost, googlechat, or discord payloads, and omit it " +
		"for a generic HTTP webhook.\n\n" +
		"Subscriptions are comma-separated event types: " + webhookEventTypeList() + ". " +
		"The two category* values subscribe to every event in their group, including events added later. " +
		"A name not in this list is sent anyway with a warning, so newer server event types still work."
}

// Run executes the create webhook command.
func (cmd *CreateWebhookCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	if err := validateWebhookURL(cmd.EndpointURL); err != nil {
		return err
	}

	subscriptions, err := normalizeSubscriptions(ctx, logger, cmd.Subscriptions)
	if err != nil {
		return err
	}

	if ferr := cmd.confirm(ctx, "Create webhook?"); ferr != nil {
		return ferr
	}

	request := tailscale.CreateWebhookRequest{
		EndpointURL:   cmd.EndpointURL,
		ProviderType:  tailscale.WebhookProviderType(cmd.ProviderType),
		Subscriptions: subscriptions,
	}

	webhook, err := client.Webhooks().Create(ctx, request)
	if err != nil {
		return fmt.Errorf("create webhook: %w", err)
	}

	logger.InfoContext(ctx, "webhook created",
		slog.String("endpoint_id", webhook.EndpointID),
	)

	return OutputJSON(w, webhook)
}

// validateWebhookURL applies the endpoint rule from the webhooks KB (HTTPS on
// port 80 or 443) before the prompt, so a typo fails locally.
func validateWebhookURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid --endpoint-url: %w", err)
	}

	if u.Scheme != "https" || u.Hostname() == "" {
		return fmt.Errorf("invalid --endpoint-url %q: want an https:// URL with a host", raw)
	}

	if port := u.Port(); port != "" && port != "80" && port != "443" {
		return fmt.Errorf("invalid --endpoint-url %q: port must be 80 or 443", raw)
	}

	return nil
}

// UpdateWebhookCmd updates an existing webhook's subscriptions.
type UpdateWebhookCmd struct {
	Confirm

	Subscriptions []string `help:"Subscriptions (comma-separated)." required:"true"`

	EndpointID string `arg:"" help:"Endpoint ID."`
}

// Help provides extended help for contextual --help output.
func (*UpdateWebhookCmd) Help() string {
	return "Replaces the subscription list for an existing webhook. " +
		"This is a full replacement, not additive. " +
		"The endpoint URL and provider type cannot be changed after creation.\n\n" +
		"Known event types: " + webhookEventTypeList() + ". Unknown names are sent with a warning."
}

// Run executes the update webhook command.
func (cmd *UpdateWebhookCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	subscriptions, err := normalizeSubscriptions(ctx, logger, cmd.Subscriptions)
	if err != nil {
		return err
	}

	if ferr := cmd.confirm(ctx, fmt.Sprintf("Update webhook %s?", cmd.EndpointID)); ferr != nil {
		return ferr
	}

	webhook, err := client.Webhooks().Update(ctx, cmd.EndpointID, subscriptions)
	if err != nil {
		return fmt.Errorf("update webhook: %w", err)
	}

	logger.InfoContext(ctx, "webhook updated",
		slog.String("endpoint_id", cmd.EndpointID),
	)

	return OutputJSON(w, webhook)
}

func normalizeSubscriptions(ctx context.Context, logger *slog.Logger, subscriptions []string) ([]tailscale.WebhookSubscriptionType, error) {
	parts := normalizeStringList(subscriptions)
	if len(parts) == 0 {
		return nil, errors.New("no subscriptions specified")
	}

	known := make(map[tailscale.WebhookSubscriptionType]bool, len(webhookEventTypes()))
	for _, t := range webhookEventTypes() {
		known[t] = true
	}

	result := make([]tailscale.WebhookSubscriptionType, 0, len(parts))

	for _, s := range parts {
		t := tailscale.WebhookSubscriptionType(s)
		if !known[t] {
			logger.WarnContext(ctx, "unknown webhook event type, sending it anyway",
				slog.String("subscription", s),
				slog.String("known", webhookEventTypeList()),
			)
		}

		result = append(result, t)
	}

	return result, nil
}

// webhookEventTypeList renders webhookEventTypes for help text.
func webhookEventTypeList() string {
	names := make([]string, 0, len(webhookEventTypes()))
	for _, t := range webhookEventTypes() {
		names = append(names, string(t))
	}

	return strings.Join(names, ", ")
}

// webhookEventTypes lists the subscription event types tscli knows: the SDK's
// constants plus two that only docs/tailscale-openapi.yaml defines. Unknown
// names are forwarded with a warning, so a newer server event type still
// works before this list is updated.
func webhookEventTypes() []tailscale.WebhookSubscriptionType {
	return []tailscale.WebhookSubscriptionType{
		tailscale.WebhookCategoryTailnetManagement,
		tailscale.WebhookNodeCreated,
		tailscale.WebhookNodeNeedsApproval,
		tailscale.WebhookNodeApproved,
		tailscale.WebhookNodeKeyExpiringInOneDay,
		tailscale.WebhookNodeKeyExpired,
		tailscale.WebhookNodeDeleted,
		"nodeSigned",
		"nodeNeedsSignature",
		tailscale.WebhookPolicyUpdate,
		tailscale.WebhookUserCreated,
		tailscale.WebhookUserNeedsApproval,
		tailscale.WebhookUserDeleted,
		tailscale.WebhookUserApproved,
		tailscale.WebhookUserSuspended,
		tailscale.WebhookUserRestored,
		tailscale.WebhookUserRoleUpdated,
		tailscale.WebhookCategoryDeviceMisconfigurations,
		tailscale.WebhookSubnetIPForwardingNotEnabled,
		tailscale.WebhookExitNodeIPForwardingNotEnabled,
	}
}

// DeleteWebhookCmd deletes a webhook by endpoint ID.
type DeleteWebhookCmd struct {
	Confirm

	EndpointID string `arg:"" help:"Endpoint ID."`
}

// Help provides extended help for contextual --help output.
func (*DeleteWebhookCmd) Help() string {
	return "Permanently removes a webhook endpoint."
}

// Run executes the delete webhook command.
func (cmd *DeleteWebhookCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Delete webhook %s?", cmd.EndpointID)); err != nil {
		return err
	}

	if err := client.Webhooks().Delete(ctx, cmd.EndpointID); err != nil {
		return fmt.Errorf("delete webhook: %w", err)
	}

	logger.InfoContext(ctx, "webhook deleted",
		slog.String("endpoint_id", cmd.EndpointID),
	)

	return nil
}

// TestWebhookCmd queues a test event for a webhook.
type TestWebhookCmd struct {
	Confirm

	EndpointID string `arg:"" help:"Endpoint ID."`
}

// Help provides extended help for contextual --help output.
func (*TestWebhookCmd) Help() string {
	return "Queues a test event delivery to the webhook endpoint. " +
		"The test event (type test) is sent asynchronously, usually within a few seconds, so check the " +
		"endpoint to verify receipt."
}

// Run executes the test webhook command.
func (cmd *TestWebhookCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Send test event to webhook %s?", cmd.EndpointID)); err != nil {
		return err
	}

	if err := client.Webhooks().Test(ctx, cmd.EndpointID); err != nil {
		return fmt.Errorf("test webhook: %w", err)
	}

	logger.InfoContext(ctx, "webhook test queued",
		slog.String("endpoint_id", cmd.EndpointID),
	)

	return nil
}

// RotateWebhookSecretCmd rotates the secret for a webhook.
type RotateWebhookSecretCmd struct {
	Confirm

	EndpointID string `arg:"" help:"Endpoint ID."`
}

// Help provides extended help for contextual --help output.
func (*RotateWebhookSecretCmd) Help() string {
	return "Generates a new secret for the webhook endpoint. " +
		"The new secret is returned in the response and shown only once. Update the endpoint to verify " +
		"signatures with it."
}

// Run executes the rotate webhook secret command.
func (cmd *RotateWebhookSecretCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Rotate secret for webhook %s?", cmd.EndpointID)); err != nil {
		return err
	}

	webhook, err := client.Webhooks().RotateSecret(ctx, cmd.EndpointID)
	if err != nil {
		return fmt.Errorf("rotate webhook secret: %w", err)
	}

	logger.InfoContext(ctx, "webhook secret rotated",
		slog.String("endpoint_id", cmd.EndpointID),
	)

	return OutputJSON(w, webhook)
}
