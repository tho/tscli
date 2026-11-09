package cli_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"

	"github.com/tho/tscli/internal/cli"
)

func TestGetDNSConfigurationCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			responseCode: http.StatusOK,
			responseBody: &tailscale.DNSConfiguration{},
			wantPath:     "/api/v2/tailnet/example.com/dns/configuration",
		},
		"api error": {
			responseCode: http.StatusInternalServerError,
			responseBody: map[string]any{"message": "server error"},
			wantErr:      "get DNS configuration",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			err := (&cli.GetDNSConfigurationCmd{}).Run(t.Context(), client, &buf)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)
		})
	}
}

func TestSetDNSConfigurationCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetDNSConfigurationCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"success": {
			cmd:          &cli.SetDNSConfigurationCmd{Yes: true, Config: `{}`},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/dns/configuration",
		},
		"invalid JSON": {
			cmd:           &cli.SetDNSConfigurationCmd{Config: `{invalid`},
			wantErr:       "parse DNS configuration:",
			wantNoRequest: true,
		},
		"unknown key rejected before confirmation": {
			cmd: &cli.SetDNSConfigurationCmd{
				Yes:    true,
				Config: `{"nameservers":[{"address":"1.1.1.1"}],"bogus":true}`,
			},
			wantErr:       `unknown field "bogus"`,
			wantNoRequest: true,
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.SetDNSConfigurationCmd{Config: `{}`},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetDNSConfigurationCmd{Yes: true, Config: `{}`},
			responseCode: http.StatusForbidden,
			wantErr:      "set DNS configuration",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode

			err := tt.cmd.Run(t.Context(), client, logger)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				if tt.wantNoRequest {
					assert.Empty(t, server.Requests)
				}

				return
			}

			require.NoError(t, err)

			if tt.wantPath != "" {
				assert.Equal(t, http.MethodPost, server.Method)
				assert.Equal(t, tt.wantPath, server.Path)
			}
		})
	}
}

func TestGetDNSNameserversCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			responseCode: http.StatusOK,
			responseBody: map[string][]string{"nameservers": {"8.8.8.8"}},
			wantPath:     "/api/v2/tailnet/example.com/dns/nameservers",
		},
		"api error": {
			responseCode: http.StatusGatewayTimeout,
			responseBody: map[string]any{"message": "timeout"},
			wantErr:      "get DNS nameservers",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			err := (&cli.GetDNSNameserversCmd{}).Run(t.Context(), client, &buf)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)
		})
	}
}

func TestSetDNSNameserversCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetDNSNameserversCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"success": {
			cmd:          &cli.SetDNSNameserversCmd{Yes: true, Nameservers: []string{"8.8.8.8", "8.8.4.4"}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/dns/nameservers",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string][]string
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, map[string][]string{"dns": {"8.8.8.8", "8.8.4.4"}}, sent)
			},
		},
		"IPv6 nameserver is accepted": {
			cmd:          &cli.SetDNSNameserversCmd{Yes: true, Nameservers: []string{"2a07:a8c0::ab:cd12"}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/dns/nameservers",
		},
		"invalid nameserver is rejected before the prompt": {
			cmd:           &cli.SetDNSNameserversCmd{Nameservers: []string{"8.8.8.8", "8.8.8"}},
			wantErr:       "invalid nameserver",
			wantNoRequest: true,
		},
		"nameserver with an IPv6 zone is rejected": {
			cmd:           &cli.SetDNSNameserversCmd{Yes: true, Nameservers: []string{"fe80::1%eth0"}},
			wantErr:       "an IPv6 zone is not allowed",
			wantNoRequest: true,
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.SetDNSNameserversCmd{Nameservers: []string{"8.8.8.8"}},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetDNSNameserversCmd{Yes: true, Nameservers: []string{"8.8.8.8"}},
			responseCode: http.StatusGatewayTimeout,
			wantErr:      "set DNS nameservers",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode

			err := tt.cmd.Run(t.Context(), client, logger)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				if tt.wantNoRequest {
					assert.Empty(t, server.Requests)
				}

				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodPost, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkBody != nil {
				tt.checkBody(t, server.Body.Bytes())
			}
		})
	}
}

func TestGetDNSPreferencesCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			responseCode: http.StatusOK,
			responseBody: &tailscale.DNSPreferences{MagicDNS: true},
			wantPath:     "/api/v2/tailnet/example.com/dns/preferences",
		},
		"api error": {
			responseCode: http.StatusUnauthorized,
			responseBody: map[string]any{"message": "unauthorized"},
			wantErr:      "get DNS preferences",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			err := (&cli.GetDNSPreferencesCmd{}).Run(t.Context(), client, &buf)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)
		})
	}
}

func TestSetDNSPreferencesCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	magicTrue := true

	tests := map[string]struct {
		cmd           *cli.SetDNSPreferencesCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"no options is an error without a request": {
			cmd:           &cli.SetDNSPreferencesCmd{Yes: true},
			wantErr:       "no DNS preferences specified",
			wantNoRequest: true,
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.SetDNSPreferencesCmd{MagicDNS: &magicTrue},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"success": {
			cmd:          &cli.SetDNSPreferencesCmd{Yes: true, MagicDNS: &magicTrue},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/dns/preferences",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string]any
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, map[string]any{"magicDNS": true}, sent)
			},
		},
		"api error": {
			cmd:          &cli.SetDNSPreferencesCmd{Yes: true, MagicDNS: &magicTrue},
			responseCode: http.StatusConflict,
			wantErr:      "set DNS preferences",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode

			err := tt.cmd.Run(t.Context(), client, logger)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				if tt.wantNoRequest {
					assert.Empty(t, server.Requests)
				}

				return
			}

			require.NoError(t, err)

			if tt.wantPath != "" {
				assert.Equal(t, http.MethodPost, server.Method)
				assert.Equal(t, tt.wantPath, server.Path)
			}

			if tt.checkBody != nil {
				tt.checkBody(t, server.Body.Bytes())
			}
		})
	}
}

func TestGetDNSSearchPathsCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			responseCode: http.StatusOK,
			responseBody: map[string][]string{"searchPaths": {"example.com", "corp.local"}},
			wantPath:     "/api/v2/tailnet/example.com/dns/searchpaths",
		},
		"api error": {
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "get DNS search paths",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			err := (&cli.GetDNSSearchPathsCmd{}).Run(t.Context(), client, &buf)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)
		})
	}
}

func TestSetDNSSearchPathsCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetDNSSearchPathsCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"success": {
			cmd:          &cli.SetDNSSearchPathsCmd{Yes: true, SearchPaths: []string{"example.com", "corp.example.com"}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/dns/searchpaths",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string][]string
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, map[string][]string{"searchPaths": {"example.com", "corp.example.com"}}, sent)
			},
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.SetDNSSearchPathsCmd{SearchPaths: []string{"example.com"}},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetDNSSearchPathsCmd{Yes: true, SearchPaths: []string{"x"}},
			responseCode: http.StatusBadRequest,
			wantErr:      "set DNS search paths",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode

			err := tt.cmd.Run(t.Context(), client, logger)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				if tt.wantNoRequest {
					assert.Empty(t, server.Requests)
				}

				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodPost, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkBody != nil {
				tt.checkBody(t, server.Body.Bytes())
			}
		})
	}
}

func TestGetSplitDNSCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			responseCode: http.StatusOK,
			responseBody: tailscale.SplitDNSResponse{},
			wantPath:     "/api/v2/tailnet/example.com/dns/split-dns",
		},
		"api error": {
			responseCode: http.StatusServiceUnavailable,
			responseBody: map[string]any{"message": "unavailable"},
			wantErr:      "get split DNS",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			err := (&cli.GetSplitDNSCmd{}).Run(t.Context(), client, &buf)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)
		})
	}
}

func TestSetSplitDNSCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetSplitDNSCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		wantMethod    string
		wantBody      string
	}{
		"success": {
			cmd:          &cli.SetSplitDNSCmd{Yes: true, Config: `{}`},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/dns/split-dns",
			wantMethod:   http.MethodPut,
			wantBody:     `{}`,
		},
		"sends the decoded map": {
			cmd: &cli.SetSplitDNSCmd{
				Yes:    true,
				Config: `{"corp.example.com": ["10.0.0.53", "10.0.0.54"]}`,
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/dns/split-dns",
			wantMethod:   http.MethodPut,
			wantBody:     `{"corp.example.com": ["10.0.0.53", "10.0.0.54"]}`,
		},
		"reads --file": {
			cmd: &cli.SetSplitDNSCmd{
				Yes:  true,
				File: writeTempFile(t, `{"corp.example.com": ["10.0.0.53"]}`),
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/dns/split-dns",
			wantMethod:   http.MethodPut,
			wantBody:     `{"corp.example.com": ["10.0.0.53"]}`,
		},
		"trailing data rejected before confirmation": {
			cmd:           &cli.SetSplitDNSCmd{Config: `{} {"corp.example.com": []}`},
			wantErr:       "unexpected data after the JSON document",
			wantNoRequest: true,
		},
		"null document rejected before confirmation": {
			cmd:           &cli.SetSplitDNSCmd{Config: `null`},
			wantErr:       "pass {} to clear",
			wantNoRequest: true,
		},
		"invalid JSON": {
			cmd:           &cli.SetSplitDNSCmd{Config: `{invalid`},
			wantErr:       "parse split DNS configuration:",
			wantNoRequest: true,
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.SetSplitDNSCmd{Config: `{}`},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetSplitDNSCmd{Yes: true, Config: `{}`},
			responseCode: http.StatusForbidden,
			wantErr:      "set split DNS",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode

			err := tt.cmd.Run(t.Context(), client, logger)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				if tt.wantNoRequest {
					assert.Empty(t, server.Requests)
				}

				return
			}

			require.NoError(t, err)

			if tt.wantPath != "" {
				method := http.MethodPost
				if tt.wantMethod != "" {
					method = tt.wantMethod
				}

				assert.Equal(t, method, server.Method)
				assert.Equal(t, tt.wantPath, server.Path)
			}

			if tt.wantBody != "" {
				assert.JSONEq(t, tt.wantBody, server.Body.String())
			}
		})
	}
}

func TestUpdateSplitDNSCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.UpdateSplitDNSCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		wantBody      string
	}{
		"success": {
			cmd:          &cli.UpdateSplitDNSCmd{Yes: true, Config: `{}`},
			responseCode: http.StatusOK,
			responseBody: tailscale.SplitDNSResponse{},
			wantPath:     "/api/v2/tailnet/example.com/dns/split-dns",
			wantBody:     `{}`,
		},
		"null value removes a domain": {
			cmd: &cli.UpdateSplitDNSCmd{
				Yes:    true,
				Config: `{"corp.example.com": null, "lab.example.com": ["10.1.0.53"]}`,
			},
			responseCode: http.StatusOK,
			responseBody: tailscale.SplitDNSResponse{},
			wantPath:     "/api/v2/tailnet/example.com/dns/split-dns",
			wantBody:     `{"corp.example.com": null, "lab.example.com": ["10.1.0.53"]}`,
		},
		"trailing data rejected before confirmation": {
			cmd:           &cli.UpdateSplitDNSCmd{Config: `{}}`},
			wantErr:       "unexpected data after the JSON document",
			wantNoRequest: true,
		},
		"null document rejected before confirmation": {
			cmd:           &cli.UpdateSplitDNSCmd{Config: `null`},
			wantErr:       "document is null",
			wantNoRequest: true,
		},
		"invalid JSON": {
			cmd:           &cli.UpdateSplitDNSCmd{Config: `{invalid`},
			wantErr:       "parse split DNS configuration:",
			wantNoRequest: true,
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.UpdateSplitDNSCmd{Config: `{}`},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.UpdateSplitDNSCmd{Yes: true, Config: `{}`},
			responseCode: http.StatusConflict,
			responseBody: map[string]any{"message": "conflict"},
			wantErr:      "update split DNS",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			err := tt.cmd.Run(t.Context(), client, logger, &buf)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				if tt.wantNoRequest {
					assert.Empty(t, server.Requests)
				}

				return
			}

			require.NoError(t, err)

			if tt.wantPath != "" {
				assert.Equal(t, http.MethodPatch, server.Method)
				assert.Equal(t, tt.wantPath, server.Path)
			}

			if tt.wantBody != "" {
				assert.JSONEq(t, tt.wantBody, server.Body.String())
			}
		})
	}
}
