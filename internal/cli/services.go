package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/netip"

	"tailscale.com/client/tailscale/v2"
)

// ServicesCmd manages Tailscale Services (VIP services) within the tailnet.
type ServicesCmd struct {
	List   ListServicesCmd  `cmd:"" default:"1" help:"List services."`
	Get    GetServiceCmd    `cmd:"" help:"Get a service."`
	Set    SetServiceCmd    `cmd:"" help:"Create or replace a service."`
	Delete DeleteServiceCmd `cmd:"" help:"Delete a service."`
}

// Help provides extended help for contextual --help output.
func (*ServicesCmd) Help() string {
	return "Tailscale Services give a workload a stable virtual IP and DNS name that any approved device " +
		"can host. Services are addressed by name, in the form svc:<name>, which \"list\" returns for " +
		"each service.\n\n" +
		"\"set\" is a PUT that creates the service or replaces its whole definition, so pass every flag you " +
		"want to keep, because omitted fields are cleared. Which devices may advertise a service is " +
		"controlled by its tags together with the tailnet policy file (\"policy-file\")."
}

// ListServicesCmd lists all services.
type ListServicesCmd struct{}

// Help provides extended help for contextual --help output.
func (*ListServicesCmd) Help() string {
	return "Lists every service in the tailnet with its addresses, ports, tags, and comment."
}

// Run executes the list services command.
func (*ListServicesCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	services, err := client.Services().List(ctx)
	if err != nil {
		return fmt.Errorf("list services: %w", err)
	}

	return OutputJSON(w, services)
}

// GetServiceCmd retrieves a specific service by name.
type GetServiceCmd struct {
	Name string `arg:"" help:"Service name (svc:<name>)."`
}

// Help provides extended help for contextual --help output.
func (*GetServiceCmd) Help() string {
	return "Retrieves a single service by name, including its virtual IPs, ports, tags, and comment."
}

// Run executes the get service command.
func (cmd *GetServiceCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	service, err := client.Services().Get(ctx, cmd.Name)
	if err != nil {
		return fmt.Errorf("get service: %w", err)
	}

	return OutputJSON(w, service)
}

// SetServiceCmd creates a service or replaces an existing one.
type SetServiceCmd struct {
	Confirm

	DisplayName string            `help:"Human-readable name shown in the admin console (max 64 characters)."`
	Addrs       []string          `help:"Virtual IP addresses (comma-separated). On create, omit or pass one IPv4."`
	Comment     string            `help:"Optional note stored with the service."`
	Ports       []string          `help:"Ports to expose as tcp:<port>, for example tcp:443 (comma-separated, only tcp is supported)."`
	Tags        []string          `help:"ACL tags that grant devices permission to host the service (comma-separated, tag: prefix added when missing)."`
	Annotations map[string]string `help:"Annotations as key=value pairs (repeatable, or separated by semicolons). Omitted annotations are cleared."`

	Name string `arg:"" help:"Service name (svc:<name>)."`
}

// Help provides extended help for contextual --help output.
func (*SetServiceCmd) Help() string {
	return "Creates the named service, or fully replaces it if it already exists. This is not a merge: " +
		"any field not passed is reset, including annotations. Ports take the form tcp:<port>, for " +
		"example tcp:443. Only tcp is supported. Tags get the tag: prefix when it is missing " +
		"(and an upper-case TAG: is lowered).\n\n" +
		"This command cannot send serviceType or config. If \"get\" shows either field, replacing the " +
		"service may clear it.\n\n" +
		"On create, leave --addrs empty to let Tailscale allocate addresses, or pass a single IPv4. " +
		"On update, pass the existing IPv4 and IPv6 from \"get\". The IPv4 can change but the IPv6 cannot. " +
		"The name must not match any machine name in the tailnet."
}

// Run executes the set service command.
func (cmd *SetServiceCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	addrs := normalizeStringList(cmd.Addrs)
	if err := validateIPs("--addrs value", addrs); err != nil {
		return err
	}

	if err := cmd.confirm(ctx, fmt.Sprintf("Create or replace service %s?", cmd.Name)); err != nil {
		return err
	}

	service := tailscale.Service{
		Name:        cmd.Name,
		DisplayName: cmd.DisplayName,
		Addrs:       addrs,
		Comment:     cmd.Comment,
		Ports:       normalizeStringList(cmd.Ports),
		Tags:        normalizeTags(cmd.Tags),
		Annotations: cmd.Annotations,
	}

	if err := client.Services().CreateOrUpdate(ctx, service); err != nil {
		return fmt.Errorf("set service: %w", err)
	}

	logger.InfoContext(ctx, "service set",
		slog.String("name", cmd.Name),
	)

	return nil
}

// DeleteServiceCmd deletes a service by name.
type DeleteServiceCmd struct {
	Confirm

	Name string `arg:"" help:"Service name (svc:<name>)."`
}

// validateIPs checks that every value is an IP address without an IPv6 zone,
// so a typo fails before the confirmation prompt. what names the input in
// the error, for example "--addrs value".
func validateIPs(what string, values []string) error {
	for _, value := range values {
		ip, err := netip.ParseAddr(value)
		if err != nil {
			return fmt.Errorf("invalid %s: %w", what, err)
		}

		if ip.Zone() != "" {
			return fmt.Errorf("invalid %s %q: an IPv6 zone is not allowed", what, value)
		}
	}

	return nil
}

// Help provides extended help for contextual --help output.
func (*DeleteServiceCmd) Help() string {
	return "Permanently removes a service. Devices advertising it stop serving its virtual IP."
}

// Run executes the delete service command.
func (cmd *DeleteServiceCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Delete service %s?", cmd.Name)); err != nil {
		return err
	}

	if err := client.Services().Delete(ctx, cmd.Name); err != nil {
		return fmt.Errorf("delete service: %w", err)
	}

	logger.InfoContext(ctx, "service deleted",
		slog.String("name", cmd.Name),
	)

	return nil
}
