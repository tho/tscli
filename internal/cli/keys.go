package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"time"

	"tailscale.com/client/tailscale/v2"
)

// KeysCmd manages auth keys and API access tokens within the tailnet.
type KeysCmd struct {
	CreateAuthKey           CreateAuthKeyCmd           `cmd:"" help:"Create an auth key."`
	CreateFederatedIdentity CreateFederatedIdentityCmd `cmd:"" help:"Create a federated identity." name:"create-federated-identity"`
	CreateOAuth             CreateOAuthClientCmd       `cmd:"" help:"Create an OAuth client." name:"create-oauth"`
	Delete                  DeleteKeyCmd               `cmd:"" help:"Delete a key."`
	Get                     GetKeyCmd                  `cmd:"" help:"Get a key."`
	List                    ListKeysCmd                `cmd:"" default:"1" help:"List keys."`
	SetFederatedIdentity    SetFederatedIdentityCmd    `cmd:"" help:"Update a federated identity." name:"set-federated-identity"`
	SetOAuthClient          SetOAuthClientCmd          `cmd:"" help:"Update an OAuth client." name:"set-oauth"`
}

// Help provides extended help for contextual --help output.
func (*KeysCmd) Help() string {
	return "Several kinds of key share this group. Auth keys (create-auth-key) register devices. Ephemeral " +
		"keys remove their devices on disconnect, and tags on the key are inherited by every device " +
		"registered with it. OAuth clients (create-oauth) give machine-to-machine API access. Federated " +
		"identities (create-federated-identity) grant API access to OIDC workloads. API access tokens " +
		"(keyType api) also appear in list, get, and delete, but are created in the admin console.\n\n" +
		"Scopes are comma-separated and named after API resources. The bare name grants read and write " +
		"and :read restricts to reads (for example devices:core:read). The scope all grants everything and all:read " +
		"reads everything. Names: account_settings, api_access_tokens, auth_keys, device_invites, devices:core, " +
		"devices:posture_attributes, devices:routes, dns, feature_settings, federated_keys, log_streaming, " +
		"logs:configuration:read (read-only, no write form), logs:network, networking_settings, oauth_apps, " +
		"oauth_keys, policy_file, services, tailnets, users, webhooks.\n\n" +
		"Auth key values and OAuth client secrets appear only once, in the create response, and cannot " +
		"be retrieved later. What \"list\" returns without --all depends on the calling credential."
}

// ListKeysCmd lists keys.
type ListKeysCmd struct {
	All bool `help:"Include all key types."`
}

// Help provides extended help for contextual --help output.
func (*ListKeysCmd) Help() string {
	return "Lists keys in the tailnet. Without --all the result depends on the caller: a user API token " +
		"lists that user's keys, an OAuth client lists OAuth clients, and a federated identity lists " +
		"federated identities. --all lists every auth key, API access token, OAuth client, and federated identity."
}

// Run executes the list keys command.
func (cmd *ListKeysCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	keys, err := client.Keys().List(ctx, cmd.All)
	if err != nil {
		return fmt.Errorf("list keys: %w", err)
	}

	return OutputJSON(w, keys)
}

// GetKeyCmd gets a key by ID.
type GetKeyCmd struct {
	ID string `arg:"" help:"Key ID."`
}

// Help provides extended help for contextual --help output.
func (*GetKeyCmd) Help() string {
	return "Retrieves a single key by ID. " +
		"Works with auth keys, API access tokens, OAuth clients, and federated identity credentials. " +
		"Revoked or expired keys return invalid: true."
}

// Run executes the get key command.
func (cmd *GetKeyCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	key, err := client.Keys().Get(ctx, cmd.ID)
	if err != nil {
		return fmt.Errorf("get key: %w", err)
	}

	return OutputJSON(w, key)
}

// CreateAuthKeyCmd creates an auth key.
type CreateAuthKeyCmd struct {
	Confirm

	Description   string        `help:"Key description (max 50 letters, digits, hyphens, or spaces)." required:"true"`
	Reusable      bool          `help:"Allow multiple uses."`
	Ephemeral     bool          `help:"Nodes removed on disconnect."`
	Preauthorized bool          `help:"Skip authorization."`
	Tags          []string      `help:"Device tags (comma-separated)."`
	Expiry        time.Duration `help:"Key expiry duration, at least 1s and at most 90 days. Kept short so unused keys do not linger." default:"24h"`
}

// Help provides extended help for contextual --help output.
func (*CreateAuthKeyCmd) Help() string {
	return "Creates a reusable or single-use auth key for device registration. " +
		"The key value appears only once in the response. " +
		"Ephemeral keys remove devices from the tailnet when they disconnect. " +
		"Tags on the key apply to every device that registers with it."
}

// Run executes the create auth key command.
func (cmd *CreateAuthKeyCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	if cmd.Expiry < time.Second || cmd.Expiry > maxAuthKeyExpiry {
		// Zero would make the API fall back to its own 90 day default.
		return fmt.Errorf("--expiry must be between 1s and 90 days, got %s", cmd.Expiry)
	}

	if err := cmd.confirm(ctx, "Create auth key?"); err != nil {
		return err
	}

	request := tailscale.CreateKeyRequest{
		Description:   cmd.Description,
		ExpirySeconds: int64(cmd.Expiry.Seconds()),
	}

	request.Capabilities.Devices.Create.Reusable = cmd.Reusable
	request.Capabilities.Devices.Create.Ephemeral = cmd.Ephemeral
	request.Capabilities.Devices.Create.Preauthorized = cmd.Preauthorized
	request.Capabilities.Devices.Create.Tags = normalizeTags(cmd.Tags)

	key, err := client.Keys().CreateAuthKey(ctx, request)
	if err != nil {
		return fmt.Errorf("create auth key: %w", err)
	}

	logger.InfoContext(ctx, "auth key created",
		slog.String("key_id", key.ID),
	)

	return OutputJSON(w, key)
}

// CreateOAuthClientCmd creates an OAuth client.
type CreateOAuthClientCmd struct {
	Confirm

	Description string   `help:"Client description (max 50 letters, digits, hyphens, or spaces)." required:"true"`
	Scopes      []string `help:"OAuth scopes (comma-separated, at least one)." required:"true"`
	Tags        []string `help:"Tags the client's auth keys may carry (comma-separated)."`
}

// Help provides extended help for contextual --help output.
func (*CreateOAuthClientCmd) Help() string {
	return "Creates an OAuth client for machine-to-machine API access. " +
		"The client secret appears only once in the response. " +
		"Scopes control API permissions (for example \"devices:core:read\" or \"policy_file\"). " +
		"See \"keys --help\" for the list. At least one is required. " +
		"Auth keys the client creates must carry these tags or tags they own, and tags are required " +
		"when scopes include devices:core or auth_keys."
}

// Run executes the create OAuth client command.
func (cmd *CreateOAuthClientCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	if err := cmd.confirm(ctx, "Create OAuth client?"); err != nil {
		return err
	}

	request := tailscale.CreateOAuthClientRequest{
		Description: cmd.Description,
		Scopes:      normalizeScopes(cmd.Scopes),
		Tags:        normalizeTags(cmd.Tags),
	}

	key, err := client.Keys().CreateOAuthClient(ctx, request)
	if err != nil {
		return fmt.Errorf("create OAuth client: %w", err)
	}

	logger.InfoContext(ctx, "OAuth client created",
		slog.String("key_id", key.ID),
	)

	return OutputJSON(w, key)
}

// CreateFederatedIdentityCmd creates a federated identity.
type CreateFederatedIdentityCmd struct {
	Confirm

	Audience         string   `help:"OIDC audience claim (aud) that the token must contain." required:"true"`
	Description      string   `help:"Description for the credential (max 50 letters, digits, hyphens, or spaces)." required:"true"`
	Issuer           string   `help:"OIDC issuer (iss): a public https:// URL that signed the token." required:"true"`
	Subject          string   `help:"Pattern matched against the token's sub claim (* matches any characters)." required:"true"`
	CustomClaimRules string   `help:"JSON object mapping claim names to patterns (* wildcard)."`
	Scopes           []string `help:"OAuth scopes (comma-separated, at least one)." required:"true"`
	Tags             []string `help:"Tags the credential's auth keys may carry (comma-separated)."`
}

// Help provides extended help for contextual --help output.
func (*CreateFederatedIdentityCmd) Help() string {
	return "Creates a federated identity credential for OIDC-based workload identity. " +
		"Requires audience, issuer, and subject to match the OIDC token claims, and at least one scope. " +
		"Tags are required when scopes include devices:core or auth_keys. " +
		"Custom claim rules can restrict token acceptance beyond the standard claims."
}

// Run executes the create federated identity command.
func (cmd *CreateFederatedIdentityCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	request := tailscale.CreateFederatedIdentityRequest{
		Audience:    cmd.Audience,
		Description: cmd.Description,
		Issuer:      cmd.Issuer,
		Subject:     cmd.Subject,
		Scopes:      normalizeScopes(cmd.Scopes),
		Tags:        normalizeTags(cmd.Tags),
	}
	if cmd.CustomClaimRules != "" {
		if err := json.Unmarshal([]byte(cmd.CustomClaimRules), &request.CustomClaimRules); err != nil {
			return fmt.Errorf("parse custom claim rules: %w", err)
		}
	}

	if err := cmd.confirm(ctx, "Create federated identity?"); err != nil {
		return err
	}

	key, err := client.Keys().CreateFederatedIdentity(ctx, request)
	if err != nil {
		return fmt.Errorf("create federated identity: %w", err)
	}

	logger.InfoContext(ctx, "federated identity created",
		slog.String("key_id", key.ID),
	)

	return OutputJSON(w, key)
}

// DeleteKeyCmd deletes a key by ID.
type DeleteKeyCmd struct {
	Confirm

	ID string `arg:"" help:"Key ID."`
}

// Help provides extended help for contextual --help output.
func (*DeleteKeyCmd) Help() string {
	return "Permanently deletes (revokes) an auth key, API access token, OAuth client, or federated identity."
}

// Run executes the delete key command.
func (cmd *DeleteKeyCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Delete key %s?", cmd.ID)); err != nil {
		return err
	}

	if err := client.Keys().Delete(ctx, cmd.ID); err != nil {
		return fmt.Errorf("delete key: %w", err)
	}

	logger.InfoContext(ctx, "key deleted",
		slog.String("key_id", cmd.ID),
	)

	return nil
}

// SetFederatedIdentityCmd sets (updates) a federated identity.
type SetFederatedIdentityCmd struct {
	Confirm

	Audience         string   `help:"OIDC audience claim (aud) that the token must contain." required:"true"`
	Description      string   `help:"Description for the credential (max 50 letters, digits, hyphens, or spaces)." required:"true"`
	Issuer           string   `help:"OIDC issuer (iss): a public https:// URL that signed the token." required:"true"`
	Subject          string   `help:"Pattern matched against the token's sub claim (* matches any characters)." required:"true"`
	CustomClaimRules string   `help:"JSON object mapping claim names to patterns (* wildcard)."`
	Scopes           []string `help:"OAuth scopes (comma-separated, at least one)." required:"true"`
	Tags             []string `help:"Tags (comma-separated)."`

	ID string `arg:"" help:"Federated identity key ID."`
}

// Help provides extended help for contextual --help output.
func (*SetFederatedIdentityCmd) Help() string {
	return "Updates all fields of a federated identity credential. " +
		"All required fields must be provided even if unchanged. This is a full replacement, not a partial update. " +
		"Omitting --tags clears them, so pass the current values from \"get\"."
}

// Run executes the set federated identity command.
func (cmd *SetFederatedIdentityCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	request := tailscale.SetFederatedIdentityRequest{
		Audience:    cmd.Audience,
		Description: cmd.Description,
		Issuer:      cmd.Issuer,
		Subject:     cmd.Subject,
		Scopes:      normalizeScopes(cmd.Scopes),
		Tags:        normalizeTags(cmd.Tags),
	}
	if cmd.CustomClaimRules != "" {
		if err := json.Unmarshal([]byte(cmd.CustomClaimRules), &request.CustomClaimRules); err != nil {
			return fmt.Errorf("parse custom claim rules: %w", err)
		}
	}

	if err := cmd.confirm(ctx, fmt.Sprintf("Update federated identity %s?", cmd.ID)); err != nil {
		return err
	}

	key, err := client.Keys().SetFederatedIdentity(ctx, cmd.ID, request)
	if err != nil {
		return fmt.Errorf("set federated identity: %w", err)
	}

	logger.InfoContext(ctx, "federated identity updated",
		slog.String("key_id", cmd.ID),
	)

	return OutputJSON(w, key)
}

// SetOAuthClientCmd sets (updates) an OAuth client.
type SetOAuthClientCmd struct {
	Confirm

	Description string   `help:"Client description (max 50 letters, digits, hyphens, or spaces)." required:"true"`
	Scopes      []string `help:"OAuth scopes (comma-separated, at least one)." required:"true"`
	Tags        []string `help:"Tags (comma-separated)."`

	ID string `arg:"" help:"OAuth client key ID."`
}

// Help provides extended help for contextual --help output.
func (*SetOAuthClientCmd) Help() string {
	return "Updates all fields of an OAuth client. " +
		"All required fields must be provided even if unchanged. This is a full replacement, not a partial update. " +
		"Omitting --tags clears them, so pass the current values from \"get\"."
}

// Run executes the set OAuth client command.
func (cmd *SetOAuthClientCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Update OAuth client %s?", cmd.ID)); err != nil {
		return err
	}

	request := tailscale.SetOAuthClientRequest{
		Description: cmd.Description,
		Scopes:      normalizeScopes(cmd.Scopes),
		Tags:        normalizeTags(cmd.Tags),
	}

	key, err := client.Keys().SetOAuthClient(ctx, cmd.ID, request)
	if err != nil {
		return fmt.Errorf("set OAuth client: %w", err)
	}

	logger.InfoContext(ctx, "OAuth client updated",
		slog.String("key_id", cmd.ID),
	)

	return OutputJSON(w, key)
}

// maxAuthKeyExpiry is the longest lifetime the API accepts for an auth key.
const maxAuthKeyExpiry = 90 * 24 * time.Hour
