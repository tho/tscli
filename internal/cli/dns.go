package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"tailscale.com/client/tailscale/v2"
)

// DNSCmd manages DNS configuration for the tailnet.
type DNSCmd struct {
	Configuration    GetDNSConfigurationCmd `cmd:"" default:"1" help:"Get DNS configuration."`
	SetConfiguration SetDNSConfigurationCmd `cmd:"" help:"Set DNS configuration." name:"set-configuration"`
	Nameservers      GetDNSNameserversCmd   `cmd:"" help:"Get DNS nameservers."`
	SetNameservers   SetDNSNameserversCmd   `cmd:"" help:"Set DNS nameservers." name:"set-nameservers"`
	Preferences      GetDNSPreferencesCmd   `cmd:"" help:"Get DNS preferences."`
	SetPreferences   SetDNSPreferencesCmd   `cmd:"" help:"Set DNS preferences." name:"set-preferences"`
	SearchPaths      GetDNSSearchPathsCmd   `cmd:"" help:"Get DNS search paths." name:"search-paths"`
	SetSearchPaths   SetDNSSearchPathsCmd   `cmd:"" help:"Set DNS search paths." name:"set-search-paths"`
	SplitDNS         GetSplitDNSCmd         `cmd:"" help:"Get split DNS configuration." name:"split-dns"`
	SetSplitDNS      SetSplitDNSCmd         `cmd:"" help:"Set split DNS configuration." name:"set-split-dns"`
	UpdateSplitDNS   UpdateSplitDNSCmd      `cmd:"" help:"Update split DNS configuration." name:"update-split-dns"`
}

// Help provides extended help for contextual --help output.
func (*DNSCmd) Help() string {
	return "Subcommands come in get/set pairs. Every set-* subcommand fully replaces the target " +
		"configuration. Only update-split-dns merges into the existing split DNS map.\n\n" +
		"Configuration JSON is passed with --config, --file, or on stdin. Split DNS JSON maps domain " +
		"names to nameserver lists, for example {\"corp.example.com\": [\"10.0.0.53\", \"10.0.0.54\"]}.\n\n" +
		"MagicDNS must be enabled for *.ts.net names to resolve and for HTTPS certificates " +
		"(tailnet-settings update --https-enabled). Toggle it with set-preferences --magic-dns or --magic-dns=false."
}

// GetDNSConfigurationCmd retrieves the DNS configuration.
type GetDNSConfigurationCmd struct{}

// Help provides extended help for contextual --help output.
func (*GetDNSConfigurationCmd) Help() string {
	return "Returns the full DNS configuration for the tailnet as a single JSON object, " +
		"including nameservers, split DNS routes, search paths, and preferences (magicDNS, overrideLocalDNS)."
}

// Run executes the get DNS configuration command.
func (*GetDNSConfigurationCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	config, err := client.DNS().Configuration(ctx)
	if err != nil {
		return fmt.Errorf("get DNS configuration: %w", err)
	}

	return OutputJSON(w, config)
}

// SetDNSConfigurationCmd sets the DNS configuration.
type SetDNSConfigurationCmd struct {
	Confirm

	Config string `help:"Configuration as JSON (or use --file/stdin)." xor:"input"`
	File   string `help:"Read configuration from file (or stdin if omitted or -)." short:"f" xor:"input"`
}

// Help provides extended help for contextual --help output.
func (*SetDNSConfigurationCmd) Help() string {
	return "Replaces the entire DNS configuration. " +
		"Provide JSON with --config or via --file or stdin. " +
		"This is a full replacement, not a merge, so a key the tool does not recognize is rejected " +
		"rather than silently dropped. Unlike the other subcommands, nameservers and splitDNS values are " +
		"objects such as {\"address\": \"10.0.0.53\", \"useWithExitNode\": false}, not strings. " +
		"preferences.magicDNS and preferences.overrideLocalDNS default to false, so omitting preferences " +
		"disables MagicDNS, so start from the output of \"configuration\"."
}

// Run executes the set DNS configuration command.
func (cmd *SetDNSConfigurationCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	data, err := readConfigInput(cmd.Config, cmd.File)
	if err != nil {
		return fmt.Errorf("read DNS configuration: %w", err)
	}

	var config tailscale.DNSConfiguration
	if err := decodeStrict(data, &config); err != nil {
		return fmt.Errorf("parse DNS configuration: %w", err)
	}

	if err := cmd.confirm(ctx, "Set DNS configuration?"); err != nil {
		return err
	}

	if err := client.DNS().SetConfiguration(ctx, config); err != nil {
		return fmt.Errorf("set DNS configuration: %w", err)
	}

	logger.InfoContext(ctx, "DNS configuration updated")

	return nil
}

// GetDNSNameserversCmd retrieves the DNS nameservers.
type GetDNSNameserversCmd struct{}

// Help provides extended help for contextual --help output.
func (*GetDNSNameserversCmd) Help() string {
	return "Returns the list of DNS nameservers configured for the tailnet."
}

// Run executes the get DNS nameservers command.
func (*GetDNSNameserversCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	nameservers, err := client.DNS().Nameservers(ctx)
	if err != nil {
		return fmt.Errorf("get DNS nameservers: %w", err)
	}

	return OutputJSON(w, nameservers)
}

// SetDNSNameserversCmd sets the DNS nameservers.
type SetDNSNameserversCmd struct {
	Confirm

	Nameservers []string `arg:"" help:"Nameservers (comma or space-separated)."`
}

// Help provides extended help for contextual --help output.
func (*SetDNSNameserversCmd) Help() string {
	return "Replaces all DNS nameservers for the tailnet. " +
		"Pass nameserver IP addresses as positional arguments, comma or space-separated. " +
		"Removing all nameservers disables MagicDNS."
}

// Run executes the set DNS nameservers command.
func (cmd *SetDNSNameserversCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	nameservers := normalizeStringList(cmd.Nameservers)
	if err := validateIPs("nameserver", nameservers); err != nil {
		return err
	}

	if err := cmd.confirm(ctx, "Set DNS nameservers?"); err != nil {
		return err
	}

	if err := client.DNS().SetNameservers(ctx, nameservers); err != nil {
		return fmt.Errorf("set DNS nameservers: %w", err)
	}

	logger.InfoContext(ctx, "DNS nameservers updated",
		slog.Any("nameservers", nameservers),
	)

	return nil
}

// GetDNSPreferencesCmd retrieves the DNS preferences.
type GetDNSPreferencesCmd struct{}

// Help provides extended help for contextual --help output.
func (*GetDNSPreferencesCmd) Help() string {
	return "Returns DNS preference settings, currently only MagicDNS status."
}

// Run executes the get DNS preferences command.
func (*GetDNSPreferencesCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	preferences, err := client.DNS().Preferences(ctx)
	if err != nil {
		return fmt.Errorf("get DNS preferences: %w", err)
	}

	return OutputJSON(w, preferences)
}

// SetDNSPreferencesCmd sets the DNS preferences.
type SetDNSPreferencesCmd struct {
	Confirm

	MagicDNS *bool `help:"Enable MagicDNS (pass =false to disable it)."`
}

// Help provides extended help for contextual --help output.
func (*SetDNSPreferencesCmd) Help() string {
	return "Updates DNS preferences. Only MagicDNS can be changed today. " +
		"You must pass --magic-dns (or --magic-dns=false): without it the command fails. " +
		"Enabling MagicDNS fails unless at least one nameserver is set."
}

// Run executes the set DNS preferences command.
func (cmd *SetDNSPreferencesCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if cmd.MagicDNS == nil {
		return errors.New("no DNS preferences specified: pass --magic-dns or --magic-dns=false")
	}

	if err := cmd.confirm(ctx, "Set DNS preferences?"); err != nil {
		return err
	}

	preferences := tailscale.DNSPreferences{
		MagicDNS: *cmd.MagicDNS,
	}

	if err := client.DNS().SetPreferences(ctx, preferences); err != nil {
		return fmt.Errorf("set DNS preferences: %w", err)
	}

	logger.InfoContext(ctx, "DNS preferences updated",
		slog.Bool("magic_dns", *cmd.MagicDNS),
	)

	return nil
}

// GetDNSSearchPathsCmd retrieves the DNS search paths.
type GetDNSSearchPathsCmd struct{}

// Help provides extended help for contextual --help output.
func (*GetDNSSearchPathsCmd) Help() string {
	return "Returns the list of DNS search paths (domain suffixes) configured for the tailnet."
}

// Run executes the get DNS search paths command.
func (*GetDNSSearchPathsCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	searchPaths, err := client.DNS().SearchPaths(ctx)
	if err != nil {
		return fmt.Errorf("get DNS search paths: %w", err)
	}

	return OutputJSON(w, searchPaths)
}

// SetDNSSearchPathsCmd sets the DNS search paths.
type SetDNSSearchPathsCmd struct {
	Confirm

	SearchPaths []string `arg:"" help:"Search paths (comma or space-separated)."`
}

// Help provides extended help for contextual --help output.
func (*SetDNSSearchPathsCmd) Help() string {
	return "Replaces all DNS search paths for the tailnet. " +
		"Pass domain names as positional arguments, comma or space-separated."
}

// Run executes the set DNS search paths command.
func (cmd *SetDNSSearchPathsCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	searchPaths := normalizeStringList(cmd.SearchPaths)

	if err := cmd.confirm(ctx, "Set DNS search paths?"); err != nil {
		return err
	}

	if err := client.DNS().SetSearchPaths(ctx, searchPaths); err != nil {
		return fmt.Errorf("set DNS search paths: %w", err)
	}

	logger.InfoContext(ctx, "DNS search paths updated",
		slog.Any("search_paths", searchPaths),
	)

	return nil
}

// GetSplitDNSCmd retrieves the split DNS configuration.
type GetSplitDNSCmd struct{}

// Help provides extended help for contextual --help output.
func (*GetSplitDNSCmd) Help() string {
	return "Returns the split DNS configuration as a map of domain names to nameserver lists."
}

// Run executes the get split DNS command.
func (*GetSplitDNSCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	splitDNS, err := client.DNS().SplitDNS(ctx)
	if err != nil {
		return fmt.Errorf("get split DNS: %w", err)
	}

	return OutputJSON(w, splitDNS)
}

// SetSplitDNSCmd sets the split DNS configuration.
type SetSplitDNSCmd struct {
	Confirm

	Config string `help:"Configuration as JSON ({domain: [nameservers]}) (or use --file/stdin)." xor:"input"`
	File   string `help:"Read configuration from file (or stdin if omitted or -)." short:"f" xor:"input"`
}

// Help provides extended help for contextual --help output.
func (*SetSplitDNSCmd) Help() string {
	return "Replaces the entire split DNS configuration. " +
		"Provide JSON mapping domains to nameserver arrays with --config or via --file or stdin. " +
		"This is a full replacement: pass {} to clear every split DNS entry."
}

// Run executes the set split DNS command.
func (cmd *SetSplitDNSCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	data, err := readConfigInput(cmd.Config, cmd.File)
	if err != nil {
		return fmt.Errorf("read split DNS configuration: %w", err)
	}

	var request tailscale.SplitDNSRequest
	if err := decodeStrict(data, &request); err != nil {
		return fmt.Errorf("parse split DNS configuration: %w", err)
	}

	if request == nil {
		return errors.New("parse split DNS configuration: document is null, pass {} to clear every entry")
	}

	if ferr := cmd.confirm(ctx, "Set split DNS configuration?"); ferr != nil {
		return ferr
	}

	if err := client.DNS().SetSplitDNS(ctx, request); err != nil {
		return fmt.Errorf("set split DNS: %w", err)
	}

	logger.InfoContext(ctx, "split DNS configuration updated")

	return nil
}

// UpdateSplitDNSCmd updates the split DNS configuration.
type UpdateSplitDNSCmd struct {
	Confirm

	Config string `help:"Configuration as JSON ({domain: [nameservers]}) (or use --file/stdin)." xor:"input"`
	File   string `help:"Read configuration from file (or stdin if omitted or -)." short:"f" xor:"input"`
}

// Help provides extended help for contextual --help output.
func (*UpdateSplitDNSCmd) Help() string {
	return "Merges the provided split DNS map into the existing split DNS configuration. " +
		"Listed domains are added or updated, and others are preserved. " +
		"Set a domain to null (for example {\"corp.example.com\": null}) to remove it. " +
		"Returns the merged result."
}

// Run executes the update split DNS command.
func (cmd *UpdateSplitDNSCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger, w io.Writer) error {
	data, err := readConfigInput(cmd.Config, cmd.File)
	if err != nil {
		return fmt.Errorf("read split DNS configuration: %w", err)
	}

	var request tailscale.SplitDNSRequest
	if err = decodeStrict(data, &request); err != nil {
		return fmt.Errorf("parse split DNS configuration: %w", err)
	}

	if request == nil {
		return errors.New("parse split DNS configuration: document is null, pass an object of domains to update")
	}

	if ferr := cmd.confirm(ctx, "Update split DNS configuration?"); ferr != nil {
		return ferr
	}

	response, err := client.DNS().UpdateSplitDNS(ctx, request)
	if err != nil {
		return fmt.Errorf("update split DNS: %w", err)
	}

	logger.InfoContext(ctx, "split DNS configuration updated")

	return OutputJSON(w, response)
}
