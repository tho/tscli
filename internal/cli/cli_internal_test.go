package cli //nolint:testpackage // testing unexported parser wiring, auth setup, mappers, and helpers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"
)

// TestDefaultSubcommands pins the default:"1" wiring: a bare group name
// selects its read-only subcommand, and a word after the group that is not a
// subcommand is a usage error with a suggestion, never an ID passed to the
// default. Kong's default:"withargs" would take it as an ID, so a typo such as
// "devices lst" would fetch device "lst".
func TestDefaultSubcommands(t *testing.T) {
	clearCredentialEnv(t)
	t.Setenv("TSCLI_API_KEY", "x")

	tests := map[string]struct {
		args     []string
		wantPath string
		wantErr  string
	}{
		"bare devices":          {args: []string{"devices"}, wantPath: "devices list"},
		"bare keys":             {args: []string{"keys"}, wantPath: "keys list"},
		"bare posture":          {args: []string{"posture"}, wantPath: "posture list"},
		"bare services":         {args: []string{"services"}, wantPath: "services list"},
		"bare users":            {args: []string{"users"}, wantPath: "users list"},
		"bare webhooks":         {args: []string{"webhooks"}, wantPath: "webhooks list"},
		"bare policy-file":      {args: []string{"policy-file"}, wantPath: "policy-file get"},
		"bare dns":              {args: []string{"dns"}, wantPath: "dns configuration"},
		"bare contacts":         {args: []string{"contacts"}, wantPath: "contacts get"},
		"bare tailnet-settings": {args: []string{"tailnet-settings"}, wantPath: "tailnet-settings get"},
		"bare tailnets":         {args: []string{"tailnets"}, wantPath: "tailnets list"},
		"ID without list":       {args: []string{"devices", "n123"}, wantErr: "unexpected argument n123"},
		"typo of a subcommand":  {args: []string{"devices", "lst"}, wantErr: `did you mean one of "list", "get"?`},
	}
	for name, tt := range tests { //nolint:paralleltest // t.Setenv in the parent
		t.Run(name, func(t *testing.T) {
			kctx, err := newParser(t, &CLI{}).Parse(tt.args)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)

			selected := kctx.Selected()
			require.NotNil(t, selected)
			assert.Equal(t, tt.wantPath, selected.Path())
		})
	}
}

// roundTripperFunc adapts a function to [http.RoundTripper] so a test can
// inject a transport failure without a network.
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDebugTransport(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	t.Run("logs one line per request at debug level", func(t *testing.T) {
		t.Parallel()

		var buf bytes.Buffer

		tr := &debugTransport{logger: slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))}
		assert.Equal(t, http.StatusNoContent, doGet(t, tr, server.URL+"/x?token=secret"))

		lines := logLines(&buf)
		require.Len(t, lines, 1, "exactly one log line, got: %q", buf.String())

		line := lines[0]
		assert.Contains(t, line, `"level":"DEBUG"`)
		assert.Contains(t, line, `"msg":"api request"`)
		assert.Contains(t, line, `"method":"GET"`)
		assert.Contains(t, line, `"status":204`)
		assert.Contains(t, line, server.URL+"/x")
		assert.Contains(t, line, `"duration":`)
	})

	t.Run("silent at info level", func(t *testing.T) {
		t.Parallel()

		var buf bytes.Buffer

		tr := &debugTransport{logger: slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))}
		assert.Equal(t, http.StatusNoContent, doGet(t, tr, server.URL+"/x"))
		assert.Empty(t, buf.String(), "debug transport must not log above its level")
	})

	t.Run("transport error is logged and returned unchanged", func(t *testing.T) {
		t.Parallel()

		var buf bytes.Buffer

		boom := errors.New("connection refused")
		tr := &debugTransport{
			logger: slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
			next: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				return nil, boom
			}),
		}

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/y", http.NoBody)
		require.NoError(t, err)

		resp, err := tr.RoundTrip(req) //nolint:bodyclose // the fake transport returns no response
		require.ErrorIs(t, err, boom)
		assert.Equal(t, boom, err, "the error must be returned unwrapped")
		assert.Nil(t, resp)

		lines := logLines(&buf)
		require.Len(t, lines, 1, "exactly one log line, got: %q", buf.String())

		line := lines[0]
		assert.Contains(t, line, `"level":"DEBUG"`)
		assert.Contains(t, line, `"msg":"api request failed"`)
		assert.Contains(t, line, `"method":"GET"`)
		assert.Contains(t, line, `"error":"connection refused"`)
		assert.NotContains(t, line, `"status"`)
	})
}

// doGet issues one GET through tr and returns the status code, closing the
// body so the transport test only has to look at the log.
func doGet(t *testing.T, tr http.RoundTripper, rawURL string) int {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, rawURL, http.NoBody)
	require.NoError(t, err)

	resp, err := (&http.Client{Transport: tr}).Do(req)
	require.NoError(t, err)

	t.Cleanup(func() { assert.NoError(t, resp.Body.Close()) })

	return resp.StatusCode
}

// logLines splits captured log output into its non-empty lines.
func logLines(buf *bytes.Buffer) []string {
	return strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
}

func TestInitTailscaleClient(t *testing.T) {
	tests := map[string]struct {
		env      map[string]string
		secrets  map[string]string // what fake op prints for each reference
		wantRefs []string          // references op must read, in order
		wantErr  string
		check    func(t *testing.T, client *tailscale.Client)
	}{
		"API key from a 1Password reference": {
			env:      map[string]string{"TSCLI_API_KEY": "op://V/I/key"},
			secrets:  map[string]string{"op://V/I/key": "tskey-x"},
			wantRefs: []string{"op://V/I/key"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.Equal(t, "tskey-x", client.APIKey)
			},
		},
		"OAuth with a plain client ID and a referenced secret and tailnet": {
			env: map[string]string{ //nolint:gosec // test fixture
				"TSCLI_OAUTH_CLIENT_ID":     "id",
				"TSCLI_OAUTH_CLIENT_SECRET": "op://V/I/secret",
				"TSCLI_TAILNET":             "op://V/I/tailnet",
			},
			secrets: map[string]string{
				"op://V/I/secret":  "tskey-c",
				"op://V/I/tailnet": "TChild",
			},
			wantRefs: []string{"op://V/I/secret", "op://V/I/tailnet"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()

				want := &tailnetOAuth{clientID: "id", clientSecret: "tskey-c", tailnet: "TChild"}
				assert.Equal(t, want, client.Auth)
				assert.Equal(t, "TChild", client.Tailnet)
			},
		},
		"identity federation with a referenced client ID and token": {
			env: map[string]string{ //nolint:gosec // test fixture
				"TSCLI_OAUTH_CLIENT_ID": "op://V/I/id",
				"TSCLI_IDENTITY_TOKEN":  "op://V/I/jwt",
			},
			secrets: map[string]string{
				"op://V/I/id":  "id-x",
				"op://V/I/jwt": "jwt-x",
			},
			wantRefs: []string{"op://V/I/id", "op://V/I/jwt"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()

				fed, ok := client.Auth.(*tailscale.IdentityFederation)
				require.True(t, ok, "Auth is %T, want *tailscale.IdentityFederation", client.Auth)
				assert.Equal(t, "id-x", fed.ClientID)

				token, err := fed.IDTokenFunc()
				require.NoError(t, err)
				assert.Equal(t, "jwt-x", token)
			},
		},
		"OAuth with a referenced client ID": {
			env: map[string]string{
				"TSCLI_OAUTH_CLIENT_ID":     "op://V/I/id",
				"TSCLI_OAUTH_CLIENT_SECRET": "secret",
			},
			secrets:  map[string]string{"op://V/I/id": "id-x"},
			wantRefs: []string{"op://V/I/id"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()

				oauth, ok := client.Auth.(*tailscale.OAuth)
				require.True(t, ok, "Auth is %T, want *tailscale.OAuth", client.Auth)
				assert.Equal(t, "id-x", oauth.ClientID)
				assert.Equal(t, "secret", oauth.ClientSecret)
			},
		},
		"plain API key with a referenced tailnet": {
			env:      map[string]string{"TSCLI_API_KEY": "k", "TSCLI_TAILNET": "op://V/I/tailnet"},
			secrets:  map[string]string{"op://V/I/tailnet": "TChild"},
			wantRefs: []string{"op://V/I/tailnet"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.Equal(t, "k", client.APIKey)
				assert.Equal(t, "TChild", client.Tailnet)
			},
		},
		"references on a losing path are not resolved": {
			env: map[string]string{ //nolint:gosec // test fixture
				"TSCLI_API_KEY":             "k",
				"TSCLI_OAUTH_CLIENT_ID":     "op://V/I/id",
				"TSCLI_OAUTH_CLIENT_SECRET": "op://V/I/stale",
				"TSCLI_IDENTITY_TOKEN":      "op://V/I/jwt",
			},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.Equal(t, "k", client.APIKey)
			},
		},
		"incomplete OAuth with a reference fails before 1Password": {
			env:     map[string]string{"TSCLI_OAUTH_CLIENT_SECRET": "op://V/I/secret"}, //nolint:gosec // test fixture
			wantErr: "incomplete OAuth credentials (set: TSCLI_OAUTH_CLIENT_SECRET)",
		},
		"a failed reference fails the client": {
			env:      map[string]string{"TSCLI_API_KEY": "op://V/I/missing"},
			wantRefs: []string{"op://V/I/missing"},
			wantErr:  "resolve TSCLI_API_KEY from op://V/I/missing",
		},
		"API key only": {
			env: map[string]string{"TSCLI_API_KEY": "k"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.Equal(t, "k", client.APIKey)
				assert.Nil(t, client.Auth)
			},
		},
		"OAuth client ID and secret": {
			env: map[string]string{"TSCLI_OAUTH_CLIENT_ID": "id", "TSCLI_OAUTH_CLIENT_SECRET": "secret"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.Empty(t, client.APIKey)

				oauth, ok := client.Auth.(*tailscale.OAuth)
				require.True(t, ok, "Auth is %T, want *tailscale.OAuth", client.Auth)
				assert.Equal(t, "id", oauth.ClientID)
				assert.Equal(t, "secret", oauth.ClientSecret)
			},
		},
		"OAuth client ID and identity token": {
			env: map[string]string{"TSCLI_OAUTH_CLIENT_ID": "id", "TSCLI_IDENTITY_TOKEN": "jwt"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()

				fed, ok := client.Auth.(*tailscale.IdentityFederation)
				require.True(t, ok, "Auth is %T, want *tailscale.IdentityFederation", client.Auth)
				assert.Equal(t, "id", fed.ClientID)

				token, err := fed.IDTokenFunc()
				require.NoError(t, err)
				assert.Equal(t, "jwt", token)
			},
		},
		"API key wins over everything": {
			env: map[string]string{
				"TSCLI_API_KEY":             "k",
				"TSCLI_OAUTH_CLIENT_ID":     "id",
				"TSCLI_OAUTH_CLIENT_SECRET": "secret",
				"TSCLI_IDENTITY_TOKEN":      "jwt",
			},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.Equal(t, "k", client.APIKey)
				assert.Nil(t, client.Auth)
			},
		},
		"OAuth secret wins over identity token": {
			env: map[string]string{
				"TSCLI_OAUTH_CLIENT_ID":     "id",
				"TSCLI_OAUTH_CLIENT_SECRET": "secret",
				"TSCLI_IDENTITY_TOKEN":      "jwt",
			},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.IsType(t, &tailscale.OAuth{}, client.Auth)
			},
		},
		"OAuth with a tailnet requests a token for that tailnet": {
			env: map[string]string{
				"TSCLI_OAUTH_CLIENT_ID":     "id",
				"TSCLI_OAUTH_CLIENT_SECRET": "secret",
				"TSCLI_TAILNET":             "TChild",
			},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.Equal(t, &tailnetOAuth{clientID: "id", clientSecret: "secret", tailnet: "TChild"}, client.Auth)
				assert.Equal(t, "TChild", client.Tailnet)
			},
		},
		"client ID alone is incomplete": {
			env:     map[string]string{"TSCLI_OAUTH_CLIENT_ID": "id"},
			wantErr: "incomplete OAuth credentials (set: TSCLI_OAUTH_CLIENT_ID)",
		},
		"secret without a client ID is incomplete": {
			env:     map[string]string{"TSCLI_OAUTH_CLIENT_SECRET": "secret", "TSCLI_TAILNET": "TChild"},
			wantErr: "incomplete OAuth credentials (set: TSCLI_OAUTH_CLIENT_SECRET)",
		},
		"secret and identity token without a client ID are incomplete": {
			env:     map[string]string{"TSCLI_OAUTH_CLIENT_SECRET": "secret", "TSCLI_IDENTITY_TOKEN": "jwt"},
			wantErr: "(set: TSCLI_IDENTITY_TOKEN, TSCLI_OAUTH_CLIENT_SECRET)",
		},
		"no credentials": {
			env:     map[string]string{},
			wantErr: "no authentication credentials",
		},
		"tailnet is taken from the environment": {
			env: map[string]string{"TSCLI_API_KEY": "k", "TSCLI_TAILNET": "corp.example.com"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.Equal(t, "corp.example.com", client.Tailnet)
			},
		},
		"tailnet defaults to empty": {
			env: map[string]string{"TSCLI_API_KEY": "k"},
			check: func(t *testing.T, client *tailscale.Client) {
				t.Helper()
				assert.Empty(t, client.Tailnet)
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			clearCredentialEnv(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			refs := fakeOp(t, tt.secrets)

			client, err := initTailscaleClient(t.Context())
			assert.Equal(t, tt.wantRefs, refs())

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, client)

				return
			}

			require.NoError(t, err)
			require.NotNil(t, client)
			tt.check(t, client)
		})
	}
}

func TestAfterApplyTimeout(t *testing.T) {
	clearCredentialEnv(t)
	t.Setenv("TSCLI_API_KEY", "k")

	tests := map[string]struct {
		args        []string
		wantTimeout time.Duration
	}{
		"unset means no timeout": {args: []string{"devices", "list"}, wantTimeout: 0},
		"--timeout is applied":   {args: []string{"--timeout", "30s", "devices", "list"}, wantTimeout: 30 * time.Second},
		"flag after the command": {args: []string{"devices", "list", "--timeout", "2m"}, wantTimeout: 2 * time.Minute},
	}
	for name, tt := range tests { //nolint:paralleltest // t.Setenv in the parent
		t.Run(name, func(t *testing.T) {
			kctx, err := newParser(t, &CLI{}).Parse(tt.args)
			require.NoError(t, err)

			var got *tailscale.Client

			_, err = kctx.Call(func(c *tailscale.Client) { got = c })
			require.NoError(t, err)

			require.NotNil(t, got)
			require.NotNil(t, got.HTTP, "AfterApply must always install an HTTP client")
			assert.Equal(t, tt.wantTimeout, got.HTTP.Timeout)
			assert.Equal(t, "k", got.APIKey)

			require.IsType(t, &debugTransport{}, got.HTTP.Transport, "AfterApply must install the debug transport")

			tr, ok := got.HTTP.Transport.(*debugTransport)
			require.True(t, ok)
			assert.NotNil(t, tr.logger, "the debug transport must carry the bound logger")
		})
	}
}

// TestAfterApplyLogger checks that --debug and --log-format (and their
// environment variables) reach the logger that commands receive.
func TestAfterApplyLogger(t *testing.T) {
	tests := map[string]struct {
		args      []string
		env       map[string]string
		wantDebug bool
		wantJSON  bool
	}{
		"defaults are info and text": {
			args: []string{"devices", "list"},
		},
		"--debug enables debug": {
			args:      []string{"--debug", "devices", "list"},
			wantDebug: true,
		},
		"TSCLI_DEBUG enables debug": {
			args:      []string{"devices", "list"},
			env:       map[string]string{"TSCLI_DEBUG": "1"},
			wantDebug: true,
		},
		"--log-format json": {
			args:     []string{"--log-format", "json", "devices", "list"},
			wantJSON: true,
		},
		"TSCLI_LOG_FORMAT json": {
			args:     []string{"devices", "list"},
			env:      map[string]string{"TSCLI_LOG_FORMAT": "json"},
			wantJSON: true,
		},
		"debug and json together": {
			args:      []string{"-d", "--log-format", "json", "devices", "list"},
			wantDebug: true,
			wantJSON:  true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			clearCredentialEnv(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			kctx, err := newParser(t, &CLI{}).Parse(tt.args)
			require.NoError(t, err)

			var got *slog.Logger

			_, err = kctx.Call(func(l *slog.Logger) { got = l })
			require.NoError(t, err)
			require.NotNil(t, got)

			assert.Equal(t, tt.wantDebug, got.Enabled(t.Context(), slog.LevelDebug))
			assert.True(t, got.Enabled(t.Context(), slog.LevelInfo), "info must always be enabled")

			if tt.wantJSON {
				assert.IsType(t, &slog.JSONHandler{}, got.Handler())
			} else {
				assert.IsType(t, &slog.TextHandler{}, got.Handler())
			}
		})
	}
}

// TestParseErrorOutput pins the error contract: a usage error is one line
// on stderr with exit status 80, and nothing reaches stdout, which carries
// only JSON.
func TestParseErrorOutput(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		args       []string
		wantStderr string
	}{
		"unknown flag":     {args: []string{"devices", "list", "--bogus"}, wantStderr: "unknown flag --bogus\n"},
		"unknown command":  {args: []string{"devics"}, wantStderr: "did you mean \"devices\"?\n"},
		"missing argument": {args: []string{"devices", "delete"}, wantStderr: "expected \"<id>\"\n"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			code := -1
			parser, err := kong.New(&CLI{}, append(options(t.Context()),
				kong.Writers(&stdout, &stderr),
				kong.Exit(func(c int) { code = c }))...)
			require.NoError(t, err)

			_, err = parser.Parse(tt.args)
			parser.FatalIfErrorf(err)

			assert.Equal(t, 80, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), tt.wantStderr)
			assert.Equal(t, 1, strings.Count(stderr.String(), "\n"), "one line only")
		})
	}
}

// TestRunWithoutCredentials pins how a missing credential surfaces: parsing
// succeeds, and Run fails with errNoCredentials for commands that need a
// client, so the exit status is 1 rather than a usage error, while commands
// that need no client run fine.
func TestRunWithoutCredentials(t *testing.T) { //nolint:paralleltest // clearCredentialEnv calls t.Setenv
	clearCredentialEnv(t)

	tests := map[string]struct {
		args    []string
		wantErr bool
	}{
		"devices list needs credentials": {args: []string{"devices", "list"}, wantErr: true},
		"skill runs without them":        {args: []string{"skill"}, wantErr: false},
	}
	for name, tt := range tests { //nolint:paralleltest // clearCredentialEnv uses t.Setenv in the parent
		t.Run(name, func(t *testing.T) {
			kctx, err := newParser(t, &CLI{}).Parse(tt.args)
			require.NoError(t, err)

			var stdout bytes.Buffer
			kctx.BindTo(&stdout, (*io.Writer)(nil))

			err = kctx.Run()
			if tt.wantErr {
				require.ErrorIs(t, err, errNoCredentials)

				return
			}

			require.NoError(t, err)
			assert.NotEmpty(t, stdout.String(), "skill prints SKILL.md")
		})
	}
}

func TestMappers(t *testing.T) {
	clearCredentialEnv(t)
	t.Setenv("TSCLI_API_KEY", "k")

	secretFile := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(secretFile, []byte("s3cr3t\n"), 0o600))

	tests := map[string]struct {
		args    []string
		wantErr string
		check   func(t *testing.T, cli *CLI)
	}{
		"skill install defaults to ~/.agents/skills": {
			args: []string{"skill", "install"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()

				u, err := user.Current() // kong.ExpandPath reads the passwd home, not $HOME
				require.NoError(t, err)
				assert.Equal(t, filepath.Join(u.HomeDir, ".agents", "skills"), cli.Skill.Install.Dir)
			},
		},
		"skill uninstall defaults to ~/.agents/skills": {
			args: []string{"skill", "uninstall"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()

				u, err := user.Current() // kong.ExpandPath reads the passwd home, not $HOME
				require.NoError(t, err)
				assert.Equal(t, filepath.Join(u.HomeDir, ".agents", "skills"), cli.Skill.Uninstall.Dir)
			},
		},
		"skill install expands ~ in --dir": {
			args: []string{"skill", "install", "--dir", "~/.claude/skills"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()

				u, err := user.Current() // kong.ExpandPath reads the passwd home, not $HOME
				require.NoError(t, err)
				assert.Equal(t, filepath.Join(u.HomeDir, ".claude", "skills"), cli.Skill.Install.Dir)
			},
		},
		"IPv4 address is parsed": {
			args: []string{"devices", "set-ipv4-address", "n1", "100.64.0.1"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "n1", cli.Devices.SetIPv4Address.ID)
				assert.True(t, cli.Devices.SetIPv4Address.IPv4Address.Equal(net.ParseIP("100.64.0.1")))
			},
		},
		"invalid IP is rejected": {
			args:    []string{"devices", "set-ipv4-address", "n1", "not-an-ip"},
			wantErr: "invalid IP address",
		},
		"CIDR routes are parsed": {
			args: []string{"devices", "set-subnet-routes", "n1", "10.0.0.0/24", "10.1.0.0/16"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()

				routes := cli.Devices.SetSubnetRoutes.Routes
				require.Len(t, routes, 2)
				assert.Equal(t, "10.0.0.0/24", routes[0].String())
				assert.Equal(t, "10.1.0.0/16", routes[1].String())
			},
		},
		"empty route argument clears the list": {
			args: []string{"devices", "set-subnet-routes", "n1", ""},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()

				for _, route := range cli.Devices.SetSubnetRoutes.Routes {
					assert.Nil(t, route)
				}
			},
		},
		"omitted routes are rejected": {
			args:    []string{"devices", "set-subnet-routes", "n1"},
			wantErr: "<routes>",
		},
		"empty tag argument is accepted": {
			args: []string{"devices", "set-tags", "n1", ""},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Empty(t, normalizeTags(cli.Devices.SetTags.Tags))
			},
		},
		"omitted tags are rejected": {
			args:    []string{"devices", "set-tags", "n1"},
			wantErr: "<tags>",
		},
		"bare IP is not a CIDR": {
			args:    []string{"devices", "set-subnet-routes", "n1", "10.0.0.0"},
			wantErr: "parse CIDR",
		},
		"RFC3339 --expires-at is parsed": {
			args: []string{
				"devices", "set-posture-attribute", "--expires-at", "2030-01-01T00:00:00+02:00", "n1", "custom:env", "prod",
			},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()

				want := time.Date(2029, time.December, 31, 22, 0, 0, 0, time.UTC)
				assert.True(t, cli.Devices.SetPostureAttribute.ExpiresAt.Equal(want))
			},
		},
		"omitted --expires-at stays zero": {
			args: []string{"devices", "set-posture-attribute", "n1", "custom:env", "prod"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.True(t, cli.Devices.SetPostureAttribute.ExpiresAt.IsZero())
			},
		},
		"non-RFC3339 --expires-at is rejected": {
			args:    []string{"devices", "set-posture-attribute", "--expires-at", "tomorrow", "n1", "custom:env", "prod"},
			wantErr: "--expires-at",
		},
		"repeated --filter keeps commas inside each value": {
			args: []string{"devices", "list", "--filter", "tags=tag:a,tag:b", "--filter", "os=linux"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, []string{"tags=tag:a,tag:b", "os=linux"}, cli.Devices.List.Filter)
			},
		},
		"posture provider fleet is accepted": {
			args: []string{"posture", "create", "--provider", "fleet", "--client-secret-file", secretFile},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "fleet", cli.Posture.Create.Provider)
			},
		},
		"posture provider huntress is accepted": {
			args: []string{"posture", "create", "--provider", "huntress", "--client-secret-file", secretFile},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "huntress", cli.Posture.Create.Provider)
			},
		},
		"unknown posture provider is rejected": {
			args:    []string{"posture", "create", "--provider", "bogus", "--client-secret-file", secretFile},
			wantErr: "--provider",
		},
		"posture attribute type bool is accepted": {
			args: []string{"devices", "set-posture-attribute", "--type", "bool", "n1", "k", "true"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "bool", cli.Devices.SetPostureAttribute.Type)
			},
		},
		"posture attribute type defaults to auto": {
			args: []string{"devices", "set-posture-attribute", "n1", "k", "true"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "auto", cli.Devices.SetPostureAttribute.Type)
			},
		},
		"posture attribute type outside the enum is rejected": {
			args:    []string{"devices", "set-posture-attribute", "--type", "boolean", "n1", "k", "true"},
			wantErr: "--type",
		},
		"set-authorized without a status authorizes": {
			args: []string{"devices", "set-authorized", "n1"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "true", cli.Devices.SetAuthorized.Authorized)
			},
		},
		"set-authorized false de-authorizes": {
			args: []string{"devices", "set-authorized", "n1", "false"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "false", cli.Devices.SetAuthorized.Authorized)
			},
		},
		"set-authorized rejects other values": {
			args:    []string{"devices", "set-authorized", "n1", "no"},
			wantErr: "<authorized>",
		},
		"posture --client-secret-file reads the file": {
			args: []string{"posture", "create", "--provider", "kolide", "--client-secret-file", secretFile},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "s3cr3t\n", string(cli.Posture.Create.ClientSecretFile))
			},
		},
		"posture --client-secret-file missing file fails at parse": {
			args:    []string{"posture", "create", "--provider", "kolide", "--client-secret-file", secretFile + ".missing"},
			wantErr: "failed to open",
		},
		"keys create-oauth requires --scopes": {
			args:    []string{"keys", "create-oauth", "--description", "d"},
			wantErr: "missing flags: --scopes",
		},
		"keys create-federated-identity requires --scopes": {
			args: []string{
				"keys", "create-federated-identity", "--audience", "a", "--description", "d",
				"--issuer", "https://i", "--subject", "s",
			},
			wantErr: "missing flags: --scopes",
		},
		"keys set-oauth requires --scopes": {
			args:    []string{"keys", "set-oauth", "k1", "--description", "d"},
			wantErr: "missing flags: --scopes",
		},
		"keys set-federated-identity requires --scopes": {
			args: []string{
				"keys", "set-federated-identity", "k1", "--audience", "a", "--description", "d",
				"--issuer", "https://i", "--subject", "s",
			},
			wantErr: "missing flags: --scopes",
		},
		"split DNS --config and --file are exclusive": {
			args:    []string{"dns", "set-split-dns", "--config", "{}", "--file", "x.json"},
			wantErr: "can't be used together",
		},
		"DNS configuration --config and --file are exclusive": {
			args:    []string{"dns", "set-configuration", "--config", "{}", "--file", "x.json"},
			wantErr: "can't be used together",
		},
		"route selection value is accepted": {
			args: []string{"tailnet-settings", "update", "--route-selection", "regional-routing"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				require.NotNil(t, cli.TailnetSettings.Update.RouteSelection)
				assert.Equal(t, "regional-routing", *cli.TailnetSettings.Update.RouteSelection)
			},
		},
		"route selection outside the enum is rejected": {
			args:    []string{"tailnet-settings", "update", "--route-selection", "bogus"},
			wantErr: "--route-selection",
		},
		"omitted route selection stays nil": {
			args: []string{"tailnet-settings", "update", "--https-enabled"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Nil(t, cli.TailnetSettings.Update.RouteSelection)
			},
		},
		"external tailnet role outside the enum is rejected": {
			args:    []string{"tailnet-settings", "update", "--users-role-allowed-to-join-external-tailnets", "owner"},
			wantErr: "--users-role-allowed-to-join-external-tailnets",
		},
		"users list type and role are accepted": {
			args: []string{"users", "list", "--type", "shared", "--role", "it-admin"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, tailscale.UserTypeShared, cli.Users.List.Type)
				assert.Equal(t, tailscale.UserRoleITAdmin, cli.Users.List.Role)
			},
		},
		"users list type outside the enum is rejected": {
			args:    []string{"users", "list", "--type", "guest"},
			wantErr: "--type",
		},
		"users list role outside the enum is rejected": {
			args:    []string{"users", "list", "--role", "root"},
			wantErr: "--role",
		},
	}
	for name, tt := range tests { //nolint:paralleltest // t.Setenv in the parent
		t.Run(name, func(t *testing.T) {
			cli := &CLI{}

			_, err := newParser(t, cli).Parse(tt.args)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			tt.check(t, cli)
		})
	}
}

func TestReadConfirmation(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		input     string
		wantAbort bool
	}{
		"y confirms":                 {input: "y\n"},
		"yes confirms":               {input: "yes\n"},
		"uppercase YES confirms":     {input: "YES\n"},
		"surrounding space is fine":  {input: "  Y  \n"},
		"n aborts":                   {input: "n\n", wantAbort: true},
		"empty line aborts":          {input: "\n", wantAbort: true},
		"EOF without input aborts":   {input: "", wantAbort: true},
		"anything else aborts":       {input: "yep\n", wantAbort: true},
		"only the first line counts": {input: "n\ny\n", wantAbort: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer

			err := readConfirmation(t.Context(), strings.NewReader(tt.input), &out, "Proceed?")
			assert.Contains(t, out.String(), "Proceed? [y/N]: ", "the prompt must be written to out")

			if tt.wantAbort {
				require.ErrorIs(t, err, errAborted)

				return
			}

			require.NoError(t, err)
		})
	}

	t.Run("canceled context aborts without waiting for input", func(t *testing.T) {
		t.Parallel()

		// A pipe nobody writes to: the read would block forever, so only the
		// context can end the prompt. Closing the writer in Cleanup unblocks
		// the reader goroutine readConfirmation left behind.
		pr, pw := io.Pipe()

		t.Cleanup(func() { assert.NoError(t, pw.Close()) })

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		done := make(chan error, 1)

		go func() { done <- readConfirmation(ctx, pr, io.Discard, "Proceed?") }()

		select {
		case err := <-done:
			require.ErrorIs(t, err, errAborted)
		case <-time.After(5 * time.Second):
			t.Fatal("readConfirmation did not return after its context was canceled")
		}
	})
}

func TestDecodeStrict(t *testing.T) {
	t.Parallel()

	type doc struct {
		Name string `json:"name"`
	}

	tests := map[string]struct {
		input    string
		wantErr  string
		wantName string
	}{
		"valid document":       {input: `{"name":"x"}`, wantName: "x"},
		"surrounding space":    {input: " {\"name\":\"x\"}\n", wantName: "x"},
		"unknown field":        {input: `{"name":"x","bogus":1}`, wantErr: `unknown field "bogus"`},
		"trailing garbage":     {input: `{} x`, wantErr: "unexpected data"},
		"second document":      {input: `{}{}`, wantErr: "unexpected data"},
		"malformed":            {input: `{`, wantErr: "unexpected EOF"},
		"wrong top-level type": {input: `[]`, wantErr: "cannot unmarshal"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var got doc

			err := decodeStrict([]byte(tt.input), &got)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantName, got.Name)
		})
	}
}

func TestGetNetworkFlowLogsCmd_window(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.March, 4, 12, 0, 0, 0, time.UTC)

	tests := map[string]struct {
		cmd       GetNetworkFlowLogsCmd
		wantStart time.Time
		wantEnd   time.Time
		wantErr   string
	}{
		"since duration ends now": {
			cmd:       GetNetworkFlowLogsCmd{Since: TimeSpec{Ago: 24 * time.Hour}},
			wantStart: now.Add(-24 * time.Hour),
			wantEnd:   now,
		},
		"both durations": {
			cmd:       GetNetworkFlowLogsCmd{Since: TimeSpec{Ago: 24 * time.Hour}, Until: TimeSpec{Ago: time.Hour}},
			wantStart: now.Add(-24 * time.Hour),
			wantEnd:   now.Add(-time.Hour),
		},
		"explicit times are used verbatim": {
			cmd: GetNetworkFlowLogsCmd{
				Since: TimeSpec{At: now.Add(-3 * time.Hour)},
				Until: TimeSpec{At: now.Add(-2 * time.Hour)},
			},
			wantStart: now.Add(-3 * time.Hour),
			wantEnd:   now.Add(-2 * time.Hour),
		},
		"explicit since with duration until": {
			cmd:       GetNetworkFlowLogsCmd{Since: TimeSpec{At: now.Add(-3 * time.Hour)}, Until: TimeSpec{Ago: time.Hour}},
			wantStart: now.Add(-3 * time.Hour),
			wantEnd:   now.Add(-time.Hour),
		},
		"since equal to until": {
			cmd:     GetNetworkFlowLogsCmd{Since: TimeSpec{At: now}, Until: TimeSpec{At: now}},
			wantErr: "must be before",
		},
		"since after until": {
			cmd:     GetNetworkFlowLogsCmd{Since: TimeSpec{Ago: time.Hour}, Until: TimeSpec{Ago: 2 * time.Hour}},
			wantErr: "must be before",
		},
		"negative since duration": {
			cmd:     GetNetworkFlowLogsCmd{Since: TimeSpec{Ago: -time.Hour}},
			wantErr: "must not be negative",
		},
		"negative until duration": {
			cmd:     GetNetworkFlowLogsCmd{Since: TimeSpec{Ago: time.Hour}, Until: TimeSpec{Ago: -time.Minute}},
			wantErr: "must not be negative",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			start, end, err := tt.cmd.window(now)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.True(t, start.IsZero(), "start must be zero on error")
				assert.True(t, end.IsZero(), "end must be zero on error")

				return
			}

			require.NoError(t, err)
			assert.True(t, tt.wantStart.Equal(start), "start: want %s, got %s", tt.wantStart, start)
			assert.True(t, tt.wantEnd.Equal(end), "end: want %s, got %s", tt.wantEnd, end)
		})
	}
}

// TestLogFormatFlag pins the accepted --log-format values: text and json parse,
// anything else is rejected by Kong's enum check.
func TestLogFormatFlag(t *testing.T) { //nolint:paralleltest // clearCredentialEnv calls t.Setenv
	clearCredentialEnv(t)

	tests := map[string]struct {
		args    []string
		want    string
		wantErr bool
	}{
		"default is text": {args: []string{"skill"}, want: "text"},
		"json":            {args: []string{"--log-format=json", "skill"}, want: "json"},
		"unknown value":   {args: []string{"--log-format=yaml", "skill"}, wantErr: true},
	}
	for name, tt := range tests { //nolint:paralleltest // clearCredentialEnv uses t.Setenv in the parent
		t.Run(name, func(t *testing.T) {
			cli := &CLI{}

			_, err := newParser(t, cli).Parse(tt.args)
			if tt.wantErr {
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, cli.LogFormat)
		})
	}
}

// TestRenamedFlagParsing pins the flag names that Kong would otherwise derive
// differently (ETag, ProviderType) and the two forms --since/--until accept.
func TestRenamedFlagParsing(t *testing.T) {
	clearCredentialEnv(t)
	t.Setenv("TSCLI_API_KEY", "k")

	at := time.Date(2026, time.March, 4, 12, 0, 0, 0, time.UTC)

	tests := map[string]struct {
		args    []string
		check   func(t *testing.T, cli *CLI)
		wantErr string
	}{
		"etag": {
			args: []string{"policy-file", "set", "--etag", "abc"},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "abc", cli.PolicyFile.Set.ETag)
			},
		},
		"provider": {
			args: []string{
				"webhooks", "create", "--endpoint-url", "https://x",
				"--subscriptions", "nodeCreated", "--provider", "slack",
			},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, "slack", cli.Webhooks.Create.ProviderType)
			},
		},
		"since duration and until time": {
			args: []string{"logging", "get-network-flow-logs", "--since", "24h", "--until", at.Format(time.RFC3339)},
			check: func(t *testing.T, cli *CLI) {
				t.Helper()
				assert.Equal(t, TimeSpec{Ago: 24 * time.Hour}, cli.Logging.GetNetworkFlowLogs.Since)
				assert.True(t, at.Equal(cli.Logging.GetNetworkFlowLogs.Until.At))
			},
		},
		"since is required": {
			args:    []string{"logging", "get-network-flow-logs"},
			wantErr: "--since",
		},
		"since rejects other strings": {
			args:    []string{"logging", "get-network-flow-logs", "--since", "yesterday"},
			wantErr: "neither an RFC3339 time nor a duration",
		},
	}
	for name, tt := range tests { //nolint:paralleltest // clearCredentialEnv uses t.Setenv in the parent
		t.Run(name, func(t *testing.T) {
			cli := &CLI{}

			_, err := newParser(t, cli).Parse(tt.args)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			tt.check(t, cli)
		})
	}
}

// clearCredentialEnv blanks every environment variable initTailscaleClient
// reads so the process environment cannot leak into a test case.
func clearCredentialEnv(t *testing.T) {
	t.Helper()

	for _, name := range []string{
		"TSCLI_API_KEY",
		"TSCLI_OAUTH_CLIENT_ID",
		"TSCLI_OAUTH_CLIENT_SECRET",
		"TSCLI_IDENTITY_TOKEN",
		"TSCLI_TAILNET",
		// Kong env tags on the root flags would otherwise leak into parses.
		"TSCLI_TIMEOUT",
		"TSCLI_DEBUG",
		"TSCLI_LOG_FORMAT",
	} {
		// t.Setenv registers the restore; Unsetenv then removes the variable,
		// because Kong rejects an empty value for a bool env tag.
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
}

// newParser builds the real tscli parser around cli so tests can parse
// arguments and inspect the resulting bindings.
func newParser(t *testing.T, cli *CLI) *kong.Kong {
	t.Helper()

	k, err := kong.New(cli, options(t.Context())...)
	require.NoError(t, err)

	return k
}
