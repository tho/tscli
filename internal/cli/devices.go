package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	"tailscale.com/client/tailscale/v2"
)

// DevicesCmd manages and configures devices in the tailnet.
type DevicesCmd struct {
	List                   ListDevicesCmd                  `cmd:"" default:"1" help:"List devices."`
	Get                    GetDeviceCmd                    `cmd:"" help:"Get a device."`
	Delete                 DeleteDeviceCmd                 `cmd:"" help:"Delete a device."`
	SetName                SetDeviceNameCmd                `cmd:"" help:"Set device name."`
	SetIPv4Address         SetDeviceIPv4AddressCmd         `cmd:"" help:"Set device IPv4 address." name:"set-ipv4-address"`
	SetKey                 SetDeviceKeyCmd                 `cmd:"" help:"Set device key properties."`
	SetAuthorized          SetDeviceAuthorizedCmd          `cmd:"" help:"Set device authorization status."`
	SetTags                SetDeviceTagsCmd                `cmd:"" help:"Set device tags."`
	SubnetRoutes           DeviceSubnetRoutesCmd           `cmd:"" help:"Get device subnet routes."`
	SetSubnetRoutes        SetDeviceSubnetRoutesCmd        `cmd:"" help:"Set device subnet routes."`
	PostureAttributes      DevicePostureAttributesCmd      `cmd:"" help:"Get device posture attributes."`
	SetPostureAttribute    SetDevicePostureAttributeCmd    `cmd:"" help:"Set device posture attribute."`
	DeletePostureAttribute DeleteDevicePostureAttributeCmd `cmd:"" help:"Delete device posture attribute."`
}

// Help provides extended help for contextual --help output.
func (*DevicesCmd) Help() string {
	return "Devices are addressed by ID: the nodeId (for example n123456CNTRL) or the legacy numeric id " +
		"from \"list\" output. Use \"list\", optionally with --filter, to find a device, " +
		"then pass its ID to get, set-*, or delete.\n\n" +
		"The API returns a default subset of fields. Pass --all-fields to \"list\" or \"get\" to also " +
		"include enabledRoutes, advertisedRoutes, clientConnectivity, multipleConnections, sshEnabled, " +
		"postureIdentity, postureStatus, and distro. Pass --posture-attributes to include posture data.\n\n" +
		"Every set-* subcommand replaces the target value entirely. None of them merge. " +
		"Tags use the tag: prefix (added automatically when missing) and routes are CIDR prefixes " +
		"such as 10.0.0.0/24."
}

// TailscaleDevice extends tailscale.Device with data from supplementary API calls.
type TailscaleDevice struct {
	tailscale.Device

	PostureAttributes *tailscale.DevicePostureAttributes `json:"postureAttributes,omitempty"`
}

// ListDevicesCmd lists devices.
type ListDevicesCmd struct {
	AllFields         bool     `help:"Include all fields (API fields=all)."`
	PostureAttributes bool     `help:"Include posture attributes for each device."`
	Filter            []string `help:"Filter by attribute (key=value, repeatable)." sep:"none"`
}

// Help provides extended help for contextual --help output.
func (*ListDevicesCmd) Help() string {
	return "Lists every device in the tailnet. Use get for a single device. " +
		"The API returns a default field subset. Use --all-fields to also include enabledRoutes, " +
		"advertisedRoutes, clientConnectivity, multipleConnections, sshEnabled, postureIdentity, postureStatus, " +
		"and distro.\n\n" +
		"Use repeatable --filter key=value pairs with any top-level device property that has a " +
		"simple or list value (e.g. os, hostname, user, tags, authorized, isEphemeral, isExternal). " +
		"Nested objects such as clientConnectivity cannot be filtered. Values must be non-empty and match exactly, " +
		"tag values need the tag: prefix, and all filters are combined with AND (repeating tags=... " +
		"requires the device to carry every listed tag).\n\n" +
		"--posture-attributes makes one extra request per device, 10 at a time. A device deleted before " +
		"its attributes are fetched is left out with a warning, and any other fetch error fails the command."
}

// Run executes the list devices command.
func (cmd *ListDevicesCmd) Run(
	ctx context.Context, client *tailscale.Client, w io.Writer, logger *slog.Logger,
) error {
	var opts []tailscale.ListDevicesOptions
	if cmd.AllFields {
		opts = append(opts, tailscale.WithFields(tailscale.IncludeFieldsAll))
	}

	filterOpts, err := parseFilterFlags(cmd.Filter)
	if err != nil {
		return err
	}

	opts = append(opts, filterOpts...)

	devices, err := client.Devices().List(ctx, opts...)
	if err != nil {
		return fmt.Errorf("list devices: %w", err)
	}

	if !cmd.PostureAttributes {
		if devices == nil {
			devices = []tailscale.Device{} // print [] rather than null for a tailnet with no devices
		}

		return OutputJSON(w, devices)
	}

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(postureFetchConcurrency)

	// A nil entry marks a device deleted between the list and its posture
	// fetch (ephemeral nodes): it is left out rather than shown without attributes.
	fetched := make([]*TailscaleDevice, len(devices))
	for i := range devices {
		g.Go(func() error {
			attrs, err := client.Devices().GetPostureAttributes(gctx, devices[i].NodeID)
			if tailscale.IsNotFound(err) {
				return nil
			}

			if err != nil {
				return fmt.Errorf("get posture attributes for device %s: %w", devices[i].NodeID, err)
			}

			fetched[i] = &TailscaleDevice{Device: devices[i], PostureAttributes: attrs}

			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return fmt.Errorf("fetch posture attributes: %w", err)
	}

	result := make([]TailscaleDevice, 0, len(devices))

	for i, device := range fetched {
		if device == nil {
			logger.WarnContext(ctx, "device not found when fetching posture attributes, leaving it out",
				slog.String("nodeId", devices[i].NodeID),
				slog.String("name", devices[i].Name),
			)

			continue
		}

		result = append(result, *device)
	}

	return OutputJSON(w, result)
}

// parseFilterFlags parses repeatable key=value filter flags into SDK options.
func parseFilterFlags(filters []string) ([]tailscale.ListDevicesOptions, error) {
	if len(filters) == 0 {
		return nil, nil
	}

	grouped := make(map[string][]string, len(filters))
	for _, f := range filters {
		key, value, ok := strings.Cut(f, "=")
		if !ok || key == "" || value == "" {
			return nil, fmt.Errorf("invalid filter %q: expected key=value with a non-empty value", f)
		}

		grouped[key] = append(grouped[key], value)
	}

	opts := make([]tailscale.ListDevicesOptions, 0, len(grouped))
	for key, values := range grouped {
		opts = append(opts, tailscale.WithFilter(key, values))
	}

	return opts, nil
}

// GetDeviceCmd gets a device by ID.
type GetDeviceCmd struct {
	AllFields         bool `help:"Include all fields (API fields=all)."`
	PostureAttributes bool `help:"Include posture attributes."`

	ID string `arg:"" help:"Device ID."`
}

// Help provides extended help for contextual --help output.
func (*GetDeviceCmd) Help() string {
	return "Fetches a single device by ID (the nodeId or the legacy numeric id). " +
		"The default response omits some fields. Use --all-fields for the complete API payload. " +
		"Pass --posture-attributes to include posture data in the same JSON object."
}

// Run executes the get device command.
func (cmd *GetDeviceCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	var (
		device *tailscale.Device
		err    error
	)
	if cmd.AllFields {
		device, err = client.Devices().GetWithAllFields(ctx, cmd.ID)
	} else {
		device, err = client.Devices().Get(ctx, cmd.ID)
	}

	if err != nil {
		return fmt.Errorf("get device: %w", err)
	}

	if !cmd.PostureAttributes {
		return OutputJSON(w, device)
	}

	attrs, err := client.Devices().GetPostureAttributes(ctx, cmd.ID)
	if err != nil {
		return fmt.Errorf("get device posture attributes: %w", err)
	}

	return OutputJSON(w, TailscaleDevice{
		Device:            *device,
		PostureAttributes: attrs,
	})
}

// DeleteDeviceCmd deletes a device.
type DeleteDeviceCmd struct {
	Confirm

	ID string `arg:"" help:"Device ID."`
}

// Help provides extended help for contextual --help output.
func (*DeleteDeviceCmd) Help() string {
	return "Permanently removes the device from the tailnet. " +
		"Devices shared into the tailnet from elsewhere (isExternal true) cannot be deleted."
}

// Run executes the delete device command.
func (cmd *DeleteDeviceCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Delete device %s?", cmd.ID)); err != nil {
		return err
	}

	if err := client.Devices().Delete(ctx, cmd.ID); err != nil {
		return fmt.Errorf("delete device: %w", err)
	}

	logger.InfoContext(ctx, "device deleted",
		slog.String("device_id", cmd.ID),
	)

	return nil
}

// SetDeviceNameCmd sets a device name.
type SetDeviceNameCmd struct {
	Confirm

	ID   string `arg:"" help:"Device ID."`
	Name string `arg:"" help:"Device name."`
}

// Help provides extended help for contextual --help output.
func (*SetDeviceNameCmd) Help() string {
	return "Renames the device. The device name is its MagicDNS name, so existing MagicDNS URLs using the " +
		"old name stop working immediately. Pass a base name (dev-server) or the full name " +
		"(dev-server.example.ts.net). An empty name resets it to one generated from the OS hostname."
}

// Run executes the set device name command.
func (cmd *SetDeviceNameCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if err := cmd.confirm(ctx, fmt.Sprintf("Set name for device %s?", cmd.ID)); err != nil {
		return err
	}

	if err := client.Devices().SetName(ctx, cmd.ID, cmd.Name); err != nil {
		return fmt.Errorf("set device name: %w", err)
	}

	logger.InfoContext(ctx, "device name updated",
		slog.String("device_id", cmd.ID),
		slog.String("name", cmd.Name),
	)

	return nil
}

// SetDeviceIPv4AddressCmd sets a device IPv4 address.
type SetDeviceIPv4AddressCmd struct {
	Confirm

	ID          string `arg:"" help:"Device ID."`
	IPv4Address net.IP `arg:"" help:"IPv4 address." name:"ipv4-address"`
}

// Help provides extended help for contextual --help output.
func (*SetDeviceIPv4AddressCmd) Help() string {
	return "Assigns the device's Tailscale IPv4 address. " +
		"The address must fall within the tailnet's IP pool (typically the 100.x.y.z range) and must not be " +
		"reserved or already assigned to another device. Changing it breaks existing connections to the device."
}

// Run executes the set device IPv4 address command.
func (cmd *SetDeviceIPv4AddressCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if cmd.IPv4Address.To4() == nil {
		return fmt.Errorf("not an IPv4 address: %q", cmd.IPv4Address.String())
	}

	ipStr := cmd.IPv4Address.String()

	if err := cmd.confirm(ctx, fmt.Sprintf("Set IPv4 address for device %s?", cmd.ID)); err != nil {
		return err
	}

	if err := client.Devices().SetIPv4Address(ctx, cmd.ID, ipStr); err != nil {
		return fmt.Errorf("set device IPv4 address: %w", err)
	}

	logger.InfoContext(ctx, "device IPv4 address updated",
		slog.String("device_id", cmd.ID),
		slog.String("ipv4_address", ipStr),
	)

	return nil
}

// SetDeviceKeyCmd sets device key properties.
type SetDeviceKeyCmd struct {
	Confirm

	KeyExpiryDisabled *bool `help:"Disable key expiry for the device (pass =false to re-enable it)."`

	ID string `arg:"" help:"Device ID."`
}

// Help provides extended help for contextual --help output.
func (*SetDeviceKeyCmd) Help() string {
	return "Controls whether the device's node key can expire. " +
		"Disabling expiry keeps the original expiry time, and re-enabling it restores that time, so a key " +
		"that has since expired forces the device to re-authenticate."
}

// Run executes the set device key command.
func (cmd *SetDeviceKeyCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	if cmd.KeyExpiryDisabled == nil {
		return errors.New("no device key properties specified: pass --key-expiry-disabled or --key-expiry-disabled=false")
	}

	if err := cmd.confirm(ctx, fmt.Sprintf("Set key properties for device %s?", cmd.ID)); err != nil {
		return err
	}

	key := tailscale.DeviceKey{
		KeyExpiryDisabled: *cmd.KeyExpiryDisabled,
	}

	if err := client.Devices().SetKey(ctx, cmd.ID, key); err != nil {
		return fmt.Errorf("set device key: %w", err)
	}

	logger.InfoContext(ctx, "device key updated",
		slog.String("device_id", cmd.ID),
		slog.Bool("key_expiry_disabled", *cmd.KeyExpiryDisabled),
	)

	return nil
}

// SetDeviceAuthorizedCmd sets device authorization status.
type SetDeviceAuthorizedCmd struct {
	Confirm

	ID string `arg:"" help:"Device ID."`
	// A string enum, not a bool: Kong's bool mapper never consumes a positional
	// value, so "set-authorized <id> false" would be an unexpected argument.
	Authorized string `arg:"" optional:"" default:"true" enum:"true,false" help:"Authorization status, true or false (default: ${default})."`
}

// Help provides extended help for contextual --help output.
func (*SetDeviceAuthorizedCmd) Help() string {
	return "Authorizes or de-authorizes the device when tailnet device approval is enabled. " +
		"Pass false to de-authorize. If the argument is omitted, the device is authorized (true)."
}

// Run executes the set device authorized command.
func (cmd *SetDeviceAuthorizedCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	authorized := cmd.Authorized != "false"

	if err := cmd.confirm(ctx, fmt.Sprintf("Set authorized=%v for device %s?", authorized, cmd.ID)); err != nil {
		return err
	}

	if err := client.Devices().SetAuthorized(ctx, cmd.ID, authorized); err != nil {
		return fmt.Errorf("set device authorized: %w", err)
	}

	logger.InfoContext(ctx, "device authorization status updated",
		slog.String("device_id", cmd.ID),
		slog.Bool("authorized", authorized),
	)

	return nil
}

// SetDeviceTagsCmd sets device tags.
type SetDeviceTagsCmd struct {
	Confirm

	ID   string   `arg:"" help:"Device ID."`
	Tags []string `arg:"" help:"Device tags (comma-separated or space-separated). '' removes all tags."`
}

// Help provides extended help for contextual --help output.
func (*SetDeviceTagsCmd) Help() string {
	return "Replaces all ACL tags on the device. It is not additive. " +
		"Tags use the tag: prefix (added automatically if missing). " +
		"Pass comma-separated or space-separated tag names, or a single empty argument ('') to remove " +
		"every tag. Omitting the argument is an error."
}

// Run executes the set device tags command.
func (cmd *SetDeviceTagsCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	tags := normalizeTags(cmd.Tags)

	prompt := fmt.Sprintf("Set tags for device %s?", cmd.ID)
	if len(tags) == 0 {
		prompt = fmt.Sprintf("Remove all tags from device %s?", cmd.ID)
	}

	if err := cmd.confirm(ctx, prompt); err != nil {
		return err
	}

	if err := client.Devices().SetTags(ctx, cmd.ID, tags); err != nil {
		return fmt.Errorf("set device tags: %w", err)
	}

	logger.InfoContext(ctx, "device tags updated",
		slog.String("device_id", cmd.ID),
		slog.Any("tags", tags),
	)

	return nil
}

// DeviceSubnetRoutesCmd gets device subnet routes.
type DeviceSubnetRoutesCmd struct {
	ID string `arg:"" help:"Device ID."`
}

// Help provides extended help for contextual --help output.
func (*DeviceSubnetRoutesCmd) Help() string {
	return "Shows subnet routes for the device: advertisedRoutes is what the device offers to route " +
		"and enabledRoutes is what an admin has approved."
}

// Run executes the get device subnet routes command.
func (cmd *DeviceSubnetRoutesCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	routes, err := client.Devices().SubnetRoutes(ctx, cmd.ID)
	if err != nil {
		return fmt.Errorf("get device subnet routes: %w", err)
	}

	return OutputJSON(w, routes)
}

// SetDeviceSubnetRoutesCmd sets device subnet routes.
type SetDeviceSubnetRoutesCmd struct {
	Confirm

	ID     string       `arg:"" help:"Device ID."`
	Routes []*net.IPNet `arg:"" help:"Subnet routes in CIDR notation ('' disables all routes)."`
}

// Help provides extended help for contextual --help output.
func (*SetDeviceSubnetRoutesCmd) Help() string {
	return "Sets which subnet routes are enabled for the device. A route carries traffic only when the device " +
		"also advertises it. Pass routes in CIDR notation (for example 10.0.0.0/24, or 0.0.0.0/0 and ::/0 " +
		"for an exit node). Host bits are masked off. " +
		"The list you provide replaces the previous enabled routes entirely. Pass a single empty argument " +
		"('') to disable every route, which also stops the device acting as an exit node or subnet router."
}

// Run executes the set device subnet routes command.
func (cmd *SetDeviceSubnetRoutesCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	routes := make([]string, 0, len(cmd.Routes))
	for _, route := range cmd.Routes {
		if route == nil { // an empty argument ('') maps to nil
			continue
		}

		routes = append(routes, route.String())
	}

	prompt := fmt.Sprintf("Set subnet routes for device %s?", cmd.ID)
	if len(routes) == 0 {
		prompt = fmt.Sprintf("Disable all subnet routes for device %s?", cmd.ID)
	}

	if err := cmd.confirm(ctx, prompt); err != nil {
		return err
	}

	if err := client.Devices().SetSubnetRoutes(ctx, cmd.ID, routes); err != nil {
		return fmt.Errorf("set device subnet routes: %w", err)
	}

	logger.InfoContext(ctx, "device subnet routes updated",
		slog.String("device_id", cmd.ID),
		slog.Any("routes", routes),
	)

	return nil
}

// DevicePostureAttributesCmd gets device posture attributes.
type DevicePostureAttributesCmd struct {
	ID string `arg:"" help:"Device ID."`
}

// Help provides extended help for contextual --help output.
func (*DevicePostureAttributesCmd) Help() string {
	return "Returns the device's posture attributes as key-value pairs usable in policy rules. " +
		"Keys are prefixed by their source: node: for client-reported OS and Tailscale metadata, " +
		"ip: for GeoIP location, custom: for attributes set with set-posture-attribute, " +
		"and a provider prefix such as falcon: or jamfPro: for posture integrations. " +
		"Run \"tscli skill show\" for the key reference."
}

// Run executes the get device posture attributes command.
func (cmd *DevicePostureAttributesCmd) Run(ctx context.Context, client *tailscale.Client, w io.Writer) error {
	attributes, err := client.Devices().GetPostureAttributes(ctx, cmd.ID)
	if err != nil {
		return fmt.Errorf("get device posture attributes: %w", err)
	}

	return OutputJSON(w, attributes)
}

// SetDevicePostureAttributeCmd sets a device posture attribute.
type SetDevicePostureAttributeCmd struct {
	Confirm

	Comment   string    `help:"Optional reason for setting the attribute, recorded in the audit log (max 200 characters)."`
	ExpiresAt time.Time `help:"Optional RFC3339 time after which Tailscale removes the attribute (within a few minutes)."`
	Type      string    `help:"Value type: auto detects integer and boolean, or force string, number (integer), or bool." enum:"auto,string,number,bool" default:"auto"`

	ID           string `arg:"" help:"Device ID."`
	AttributeKey string `arg:"" help:"Posture attribute key."`
	Value        string `arg:"" help:"Value (string, number, or boolean, see --type)."`
}

// Help provides extended help for contextual --help output.
func (*SetDevicePostureAttributeCmd) Help() string {
	return "Sets a custom posture attribute on the device. " +
		"The key is prefixed with custom: if that prefix is missing. Keys are at most 128 characters " +
		"(letters, numbers, underscores, and colons), and string values are at most 50 characters " +
		"(letters, numbers, underscores, and periods).\n\n" +
		"With --type auto (the default) a value that parses as a base-10 integer within the JSON-safe " +
		"range (up to 2^53-1 in magnitude) is stored as a number, true/false (also t, f, TRUE, True, and so on) as a " +
		"boolean, and anything else as a string. The API only accepts integer numbers, so there are no " +
		"decimals. Pass --type string to keep digits or booleans as text, --type number to require an " +
		"integer (1 and 0 count as integers under auto), or --type bool to require a boolean (then 1 and 0 " +
		"count as booleans). --expires-at is parsed before the confirmation prompt."
}

// Run executes the set device posture attribute command.
func (cmd *SetDevicePostureAttributeCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	attributeKey := normalizePrefix([]string{cmd.AttributeKey}, "custom:")[0]

	value, err := parsePostureAttributeValue(cmd.Value, cmd.Type)
	if err != nil {
		return err
	}

	request := tailscale.DevicePostureAttributeRequest{
		Value:   value,
		Comment: cmd.Comment,
	}

	if !cmd.ExpiresAt.IsZero() {
		request.Expiry.Time = cmd.ExpiresAt
	}

	prompt := fmt.Sprintf("Set posture attribute %s for device %s?", attributeKey, cmd.ID)
	if err := cmd.confirm(ctx, prompt); err != nil {
		return err
	}

	if err := client.Devices().SetPostureAttribute(ctx, cmd.ID, attributeKey, request); err != nil {
		return fmt.Errorf("set device posture attribute: %w", err)
	}

	logger.InfoContext(ctx, "device posture attribute updated",
		slog.String("device_id", cmd.ID),
		slog.String("attribute_key", attributeKey),
	)

	return nil
}

// parsePostureAttributeValue converts a CLI string into a string, number, or boolean
// so that DevicePostureAttributeRequest.Value matches the API's expected types.
// typ is one of auto, string, number, or bool (the --type flag).
func parsePostureAttributeValue(s, typ string) (any, error) {
	switch typ {
	case "string":
		return s, nil
	case "number":
		i, ok := parseSafeInteger(s)
		if !ok {
			return nil, fmt.Errorf("invalid number %q: the API accepts integers up to %d in magnitude", s, maxSafePostureNumber)
		}

		return i, nil
	case "bool":
		b, err := strconv.ParseBool(s)
		if err != nil {
			return nil, fmt.Errorf("invalid boolean %q", s)
		}

		return b, nil
	default: // auto
		if i, ok := parseSafeInteger(s); ok {
			return i, nil
		}

		if b, err := strconv.ParseBool(s); err == nil {
			return b, nil
		}

		return s, nil
	}
}

// parseSafeInteger parses a base-10 integer within the JSON-safe range.
func parseSafeInteger(s string) (int64, bool) {
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil || i > maxSafePostureNumber || i < -maxSafePostureNumber {
		return 0, false
	}

	return i, true
}

// DeleteDevicePostureAttributeCmd deletes a device posture attribute.
type DeleteDevicePostureAttributeCmd struct {
	Confirm

	ID           string `arg:"" help:"Device ID."`
	AttributeKey string `arg:"" help:"Posture attribute key."`
}

// Help provides extended help for contextual --help output.
func (*DeleteDevicePostureAttributeCmd) Help() string {
	return "Removes a custom posture attribute from the device. " +
		"The key is prefixed with custom: if that prefix is missing."
}

// Run executes the delete device posture attribute command.
func (cmd *DeleteDevicePostureAttributeCmd) Run(ctx context.Context, client *tailscale.Client, logger *slog.Logger) error {
	attributeKey := normalizePrefix([]string{cmd.AttributeKey}, "custom:")[0]

	prompt := fmt.Sprintf("Delete posture attribute %s from device %s?", attributeKey, cmd.ID)
	if err := cmd.confirm(ctx, prompt); err != nil {
		return err
	}

	if err := client.Devices().DeletePostureAttribute(ctx, cmd.ID, attributeKey); err != nil {
		return fmt.Errorf("delete device posture attribute: %w", err)
	}

	logger.InfoContext(ctx, "device posture attribute deleted",
		slog.String("device_id", cmd.ID),
		slog.String("attribute_key", attributeKey),
	)

	return nil
}

const postureFetchConcurrency = 10

// maxSafePostureNumber is the largest integer the API accepts as a posture
// attribute number: a JSON-safe integer, 2^53-1 (docs/tailscale-openapi.yaml).
const maxSafePostureNumber = 1<<53 - 1
