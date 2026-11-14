// Package cli provides the Tailscale CLI and command implementations.
package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/alecthomas/kong"
	"golang.org/x/term"
	"tailscale.com/client/tailscale/v2"
)

const (
	applicationName = "tscli"
	description     = "CLI for the Tailscale API v2."
)

// Environment variables that hold credentials. Each may be an op:// reference.
//
//nolint:gosec // variable names, not credentials
const (
	envAPIKey            = "TSCLI_API_KEY"
	envOAuthClientID     = "TSCLI_OAUTH_CLIENT_ID"
	envOAuthClientSecret = "TSCLI_OAUTH_CLIENT_SECRET"
	envIdentityToken     = "TSCLI_IDENTITY_TOKEN"
	envTailnet           = "TSCLI_TAILNET"
)

var (
	errAborted       = errors.New("aborted")
	errNoCredentials = errors.New("no authentication credentials, set one of:\n" +
		"\n" +
		"  TSCLI_API_KEY                                        API key\n" +
		"  TSCLI_OAUTH_CLIENT_ID + TSCLI_OAUTH_CLIENT_SECRET    OAuth client\n" +
		"  TSCLI_OAUTH_CLIENT_ID + TSCLI_IDENTITY_TOKEN         Workload identity (OIDC)")
)

// CLI is the root command structure for the Tailscale CLI.
type CLI struct {
	Debug     bool             `help:"Log one line per API request (method, URL, status, duration) to stderr. The OAuth token exchange is not logged." short:"d" env:"TSCLI_DEBUG"`
	LogFormat string           `help:"Log format on stderr: text or json." enum:"text,json" default:"text" env:"TSCLI_LOG_FORMAT"`
	Timeout   time.Duration    `help:"HTTP request timeout, covering the whole exchange including reading the response body. The OAuth token exchange is not bounded by it. Unset means no timeout." env:"TSCLI_TIMEOUT"`
	Version   kong.VersionFlag `help:"Display version."`

	Contacts        ContactsCmd        `cmd:"" help:"Manage tailnet contacts."`
	Devices         DevicesCmd         `cmd:"" help:"Manage devices."`
	DNS             DNSCmd             `cmd:"" help:"Manage DNS configuration." name:"dns"`
	Keys            KeysCmd            `cmd:"" help:"Manage auth keys and access tokens."`
	Logging         LoggingCmd         `cmd:"" help:"Manage logging configuration."`
	PolicyFile      PolicyFileCmd      `cmd:"" help:"Manage the policy file (ACL)." name:"policy-file"`
	Posture         PostureCmd         `cmd:"" help:"Manage posture integrations."`
	Services        ServicesCmd        `cmd:"" help:"Manage Tailscale Services."`
	TailnetSettings TailnetSettingsCmd `cmd:"" help:"Manage tailnet settings." name:"tailnet-settings"`
	Tailnets        TailnetsCmd        `cmd:"" help:"Manage organization tailnets."`
	Users           UsersCmd           `cmd:"" help:"Manage and query users."`
	Webhooks        WebhooksCmd        `cmd:"" help:"Manage webhooks."`

	Skill SkillCmd `cmd:"" help:"Print or install the agent skill (SKILL.md)."`
}

// Help provides the root detail for "tscli --help". Kong renders it with go/doc
// formatting: blank lines separate paragraphs, indented lines are preformatted,
// and "  - " lines are list items.
func (*CLI) Help() string {
	return `Authentication (one required):

	TSCLI_API_KEY                                        API key
	TSCLI_OAUTH_CLIENT_ID + TSCLI_OAUTH_CLIENT_SECRET    OAuth client
	TSCLI_OAUTH_CLIENT_ID + TSCLI_IDENTITY_TOKEN         Workload identity (OIDC)

If several are set, TSCLI_API_KEY wins, then the OAuth client secret, then the
identity token.

These variables and TSCLI_TAILNET may each hold a 1Password secret reference
(op://vault/item/field), read with the 1Password CLI (op) when a command that
calls the API starts, before any --yes check.

Tailnet (optional):

	TSCLI_TAILNET    Tailnet ID. Defaults to the credential's own tailnet.
	                 A legacy tailnet name works only with TSCLI_API_KEY.

With an OAuth client secret, TSCLI_TAILNET is sent to the token endpoint, which
requires the all scope, so leave it unset for the client's own tailnet. Only an
OAuth client secret reaches another tailnet (an API-only tailnet that its own
tailnet created).`
}

// Run parses the CLI and runs the selected command.
func Run(ctx context.Context) {
	cli := CLI{}

	parser := kong.Must(&cli, options(ctx)...)

	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"--help"} // bare "tscli" asks for help, not an error
	}

	kctx, err := parser.Parse(args)
	parser.FatalIfErrorf(err)

	err = kctx.Run()
	kctx.FatalIfErrorf(err)
}

// options returns the Kong options used to build the tscli parser.
func options(ctx context.Context) []kong.Option {
	return []kong.Option{
		kong.Name(applicationName),
		kong.Description(description),
		kong.ConfigureHelp(kong.HelpOptions{
			Compact:             true,
			NoExpandSubcommands: true,
			WrapUpperBound:      80,
		}),
		kong.BindFor[context.Context](ctx),
		kong.TypeMapper(reflect.TypeFor[net.IP](), ipMapper()),
		kong.TypeMapper(reflect.TypeFor[*net.IPNet](), ipNetMapper()),
		kong.Vars{
			"version": Version(),
		},
	}
}

func ipMapper() kong.MapperFunc {
	return func(ctx *kong.DecodeContext, target reflect.Value) error {
		var ipStr string
		if err := ctx.Scan.PopValueInto("IP", &ipStr); err != nil {
			return fmt.Errorf("pop value into IP: %w", err)
		}

		ip := net.ParseIP(ipStr)
		if ip == nil {
			return fmt.Errorf("invalid IP address: %q", ipStr)
		}

		target.Set(reflect.ValueOf(ip))

		return nil
	}
}

func ipNetMapper() kong.MapperFunc {
	return func(ctx *kong.DecodeContext, target reflect.Value) error {
		var ipNetStr string
		if err := ctx.Scan.PopValueInto("IPNet", &ipNetStr); err != nil {
			return fmt.Errorf("pop value into IPNet: %w", err)
		}

		// An empty argument ('') leaves the element nil so a command can
		// clear its route list explicitly; callers skip nil entries.
		if strings.TrimSpace(ipNetStr) == "" {
			return nil
		}

		_, ipNet, err := net.ParseCIDR(ipNetStr)
		if err != nil {
			return fmt.Errorf("parse CIDR: %w", err)
		}

		target.Set(reflect.ValueOf(ipNet))

		return nil
	}
}

// AfterApply runs after Kong has parsed flags. It binds the logger and writer,
// and a provider for the client: Kong calls the provider only when the selected
// Run method declares *tailscale.Client, so commands without one (skill) never
// read credentials.
func (cli *CLI) AfterApply(kctx *kong.Context) error {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if cli.Debug {
		opts.Level = slog.LevelDebug
	}

	handler := slog.Handler(slog.NewTextHandler(os.Stderr, opts))
	if cli.LogFormat == "json" {
		handler = slog.NewJSONHandler(os.Stderr, opts)
	}

	logger := slog.New(handler)
	kctx.Bind(logger)

	kctx.BindTo(os.Stdout, (*io.Writer)(nil))

	err := kctx.BindSingletonProvider(func(ctx context.Context) (*tailscale.Client, error) {
		client, err := initTailscaleClient(ctx)
		if err != nil {
			return nil, err
		}

		// Always set HTTP: the library installs its own 1 minute timeout when it is
		// nil, so a zero --timeout only means "no timeout" if we set the client here.
		client.HTTP = &http.Client{
			Timeout:   cli.Timeout,
			Transport: &debugTransport{logger: logger},
		}

		return client, nil
	})
	if err != nil {
		return fmt.Errorf("bind client provider: %w", err)
	}

	return nil
}

type credentialVar struct {
	name  string
	value *string
}

func initTailscaleClient(ctx context.Context) (*tailscale.Client, error) {
	apiKey := os.Getenv(envAPIKey)
	tailnet := os.Getenv(envTailnet)
	oauthClientID := os.Getenv(envOAuthClientID)
	oauthClientSecret := os.Getenv(envOAuthClientSecret)
	identityToken := os.Getenv(envIdentityToken)

	var used []credentialVar

	switch {
	case apiKey != "":
		used = []credentialVar{{envAPIKey, &apiKey}}
	case oauthClientID != "" && oauthClientSecret != "":
		used = []credentialVar{{envOAuthClientID, &oauthClientID}, {envOAuthClientSecret, &oauthClientSecret}}
	case oauthClientID != "" && identityToken != "":
		used = []credentialVar{{envOAuthClientID, &oauthClientID}, {envIdentityToken, &identityToken}}
	case oauthClientID != "" || oauthClientSecret != "" || identityToken != "":
		return nil, incompleteOAuthError(oauthClientID, oauthClientSecret, identityToken)
	default:
		return nil, errNoCredentials
	}

	for _, c := range append(used, credentialVar{envTailnet, &tailnet}) {
		value, err := resolveCredential(ctx, c.name, *c.value)
		if err != nil {
			return nil, err
		}

		*c.value = value
	}

	client := &tailscale.Client{}

	switch {
	case apiKey != "":
		client.APIKey = apiKey
	case oauthClientSecret != "" && tailnet != "":
		client.Auth = &tailnetOAuth{
			clientID:     oauthClientID,
			clientSecret: oauthClientSecret,
			tailnet:      tailnet,
		}
	case oauthClientSecret != "":
		client.Auth = &tailscale.OAuth{
			ClientID:     oauthClientID,
			ClientSecret: oauthClientSecret,
		}
	case identityToken != "":
		client.Auth = &tailscale.IdentityFederation{
			ClientID:    oauthClientID,
			IDTokenFunc: func() (string, error) { return identityToken, nil },
		}
	}

	// Empty means the library's "-" default: the credential's own tailnet.
	client.Tailnet = tailnet

	return client, nil
}

// incompleteOAuthError names the OAuth variables that are set, so a missing
// half of the pair is not reported as "no authentication credentials".
func incompleteOAuthError(clientID, clientSecret, identityToken string) error {
	var set []string

	for name, value := range map[string]string{
		envOAuthClientID:     clientID,
		envOAuthClientSecret: clientSecret,
		envIdentityToken:     identityToken,
	} {
		if value != "" {
			set = append(set, name)
		}
	}

	slices.Sort(set)

	return fmt.Errorf("incomplete OAuth credentials (set: %s): "+
		"pair TSCLI_OAUTH_CLIENT_ID with TSCLI_OAUTH_CLIENT_SECRET or TSCLI_IDENTITY_TOKEN",
		strings.Join(set, ", "))
}

// debugTransport logs one line per API request at Debug level, so --debug
// shows which calls a command made. Request bodies and headers are never
// logged, because they carry credentials and policy content.
type debugTransport struct {
	logger *slog.Logger
	next   http.RoundTripper
}

// RoundTrip implements [http.RoundTripper].
func (t *debugTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	next := t.next
	if next == nil {
		next = http.DefaultTransport
	}

	start := time.Now()

	resp, err := next.RoundTrip(req)
	if err != nil {
		t.logger.DebugContext(req.Context(), "api request failed",
			slog.String("method", req.Method),
			slog.String("url", req.URL.Redacted()),
			slog.Duration("duration", time.Since(start)),
			slog.String("error", err.Error()),
		)

		return resp, err //nolint:wrapcheck // transport errors must reach the SDK unwrapped
	}

	t.logger.DebugContext(req.Context(), "api request",
		slog.String("method", req.Method),
		slog.String("url", req.URL.Redacted()),
		slog.Int("status", resp.StatusCode),
		slog.Duration("duration", time.Since(start)),
	)

	return resp, nil
}

// Confirm is embedded in every mutating command. Kong flattens it, so each
// such command offers --yes.
type Confirm struct {
	Yes bool `help:"Skip the confirmation prompt (required when stdin is not a terminal)." short:"y"`
}

// confirm asks the user to confirm a mutation unless --yes was passed. It
// refuses when stdin is not a terminal, so non-interactive callers must pass
// --yes.
func (c Confirm) confirm(ctx context.Context, prompt string) error {
	if c.Yes {
		return nil
	}

	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("pass --yes to confirm in non-interactive mode")
	}

	return readConfirmation(ctx, os.Stdin, os.Stderr, prompt)
}

// readConfirmation writes the prompt to out and reads one line from in. Only
// "y" or "yes" (any case) confirms; anything else, EOF, or a canceled ctx aborts.
func readConfirmation(ctx context.Context, in io.Reader, out io.Writer, prompt string) error {
	if _, err := fmt.Fprintf(out, "%s [y/N]: ", prompt); err != nil {
		return fmt.Errorf("write prompt: %w", err)
	}

	type reply struct {
		answer string
		ok     bool
	}

	// Read on a goroutine so Ctrl-C (which cancels ctx via signal.NotifyContext)
	// aborts the prompt instead of being swallowed until Enter is pressed.
	replies := make(chan reply, 1)

	go func() {
		scanner := bufio.NewScanner(in)
		ok := scanner.Scan()

		replies <- reply{answer: scanner.Text(), ok: ok}
	}()

	select {
	case <-ctx.Done():
		if _, err := fmt.Fprintln(out); err != nil {
			return errors.Join(errAborted, err)
		}

		return errAborted
	case r := <-replies:
		if !r.ok {
			return errAborted
		}

		answer := strings.TrimSpace(strings.ToLower(r.answer))
		if answer != "y" && answer != "yes" {
			return errAborted
		}

		return nil
	}
}

// Version returns the CLI version from build info or "devel".
func Version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}

	if info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}

	for _, kv := range info.Settings {
		if kv.Key == "vcs.revision" {
			return kv.Value
		}
	}

	return "devel"
}

// OutputJSON encodes value as indented JSON to w.
func OutputJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")

	if err := enc.Encode(value); err != nil {
		return fmt.Errorf("JSON encode: %w", err)
	}

	return nil
}

func normalizeScopes(scopes []string) []string {
	return normalizeStringList(scopes)
}

func normalizeTags(tags []string) []string {
	parts := normalizeStringList(tags)
	parts = normalizePrefix(parts, "tag:")

	return parts
}

func normalizeStringList(items []string) []string {
	result := make([]string, 0, len(items))
	for _, item := range items {
		parts := strings.FieldsFunc(item, func(r rune) bool {
			return r == ',' || unicode.IsSpace(r)
		})
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part != "" {
				result = append(result, part)
			}
		}
	}

	return result
}

func normalizePrefix(items []string, prefix string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		s := strings.TrimSpace(item)
		if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
			s = prefix + s[len(prefix):] // canonicalize the prefix case
		} else {
			s = prefix + s
		}

		out = append(out, s)
	}

	return out
}

// readConfigInput returns config bytes from either the inline string or file/stdin.
func readConfigInput(config, filePath string) ([]byte, error) {
	if config != "" {
		return []byte(config), nil
	}

	return readFileOrStdin(filePath)
}

// decodeStrict unmarshals JSON into v and rejects keys that v does not model.
// The request types are sent as full replacements, so a silently dropped key
// would be removed from the live configuration.
func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	if err := dec.Decode(v); err != nil {
		return err //nolint:wrapcheck // callers wrap with the document name
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON document")
	}

	return nil
}
