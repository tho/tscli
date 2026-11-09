package cli_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"

	"github.com/tho/tscli/internal/cli"
)

func TestListKeysCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd           *cli.ListKeysCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		wantQueryAll  string
	}{
		"success list": {
			cmd:          &cli.ListKeysCmd{},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.Key{"keys": {{ID: "k1"}}},
			wantPath:     "/api/v2/tailnet/example.com/keys",
			wantQueryAll: "",
		},
		"success list all key types": {
			cmd:          &cli.ListKeysCmd{All: true},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.Key{"keys": {{ID: "k1"}, {ID: "oauth1"}}},
			wantPath:     "/api/v2/tailnet/example.com/keys",
			wantQueryAll: "true",
		},
		"api error": {
			cmd:          &cli.ListKeysCmd{},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "list keys",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			err := tt.cmd.Run(t.Context(), client, &buf)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				if tt.wantNoRequest {
					assert.Empty(t, server.Requests)
				}

				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)
			assert.Equal(t, tt.wantQueryAll, server.Query.Get("all"))
		})
	}
}

func TestGetKeyCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.GetKeyCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			cmd:          &cli.GetKeyCmd{ID: "k1"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Key{ID: "k1"},
			wantPath:     "/api/v2/tailnet/example.com/keys/k1",
		},
		"api error": {
			cmd:          &cli.GetKeyCmd{ID: "k1"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "get key",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			err := tt.cmd.Run(t.Context(), client, &buf)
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

func TestCreateAuthKeyCmd_Run(t *testing.T) {
	t.Parallel()

	errLogger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.CreateAuthKeyCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body *tailscale.CreateKeyRequest)
		checkLog      func(t *testing.T, lines []string)
	}{
		"success": {
			cmd:          &cli.CreateAuthKeyCmd{Yes: true, Expiry: time.Hour},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Key{ID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/keys",
			checkLog: func(t *testing.T, lines []string) {
				t.Helper()
				require.Len(t, lines, 1, "exactly one success line")
				assert.Contains(t, lines[0], `"level":"INFO"`)
				assert.Contains(t, lines[0], `"msg":"auth key created"`)
				assert.Contains(t, lines[0], `"key_id":"new"`)
			},
		},
		"success full capabilities": {
			cmd: &cli.CreateAuthKeyCmd{
				Yes:           true,
				Description:   "ci runner",
				Expiry:        time.Hour,
				Reusable:      true,
				Ephemeral:     true,
				Preauthorized: true,
				Tags:          []string{"ci,web"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Key{ID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/keys",
			checkBody: func(t *testing.T, body *tailscale.CreateKeyRequest) {
				t.Helper()
				assert.Equal(t, "ci runner", body.Description)
				assert.Equal(t, int64(3600), body.ExpirySeconds)
				assert.True(t, body.Capabilities.Devices.Create.Reusable)
				assert.True(t, body.Capabilities.Devices.Create.Ephemeral)
				assert.True(t, body.Capabilities.Devices.Create.Preauthorized)
				assert.Equal(t, []string{"tag:ci", "tag:web"}, body.Capabilities.Devices.Create.Tags)
			},
		},
		"zero expiry is rejected": {
			cmd:           &cli.CreateAuthKeyCmd{Yes: true, Expiry: 0},
			wantErr:       "--expiry must be between",
			wantNoRequest: true,
		},
		"zero expiry is reported before the prompt": {
			cmd:           &cli.CreateAuthKeyCmd{Expiry: 0},
			wantErr:       "--expiry must be between",
			wantNoRequest: true,
		},
		"expiry over 90 days is rejected": {
			cmd:           &cli.CreateAuthKeyCmd{Yes: true, Expiry: 91 * 24 * time.Hour},
			wantErr:       "--expiry must be between",
			wantNoRequest: true,
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.CreateAuthKeyCmd{Yes: false, Expiry: time.Hour},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.CreateAuthKeyCmd{Yes: true, Expiry: time.Hour},
			responseCode: http.StatusBadRequest,
			responseBody: map[string]any{"message": "invalid"},
			wantErr:      "create auth key",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			logger, logBuf := errLogger, (*bytes.Buffer)(nil)
			if tt.checkLog != nil {
				logger, logBuf = NewTestLogger()
			}

			err := tt.cmd.Run(t.Context(), client, logger, &buf)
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
				var sent tailscale.CreateKeyRequest
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}

			if tt.checkLog != nil {
				tt.checkLog(t, LogLines(logBuf))
			}
		})
	}
}

func TestCreateAuthKeyCmd_DefaultExpiry(t *testing.T) {
	t.Parallel()

	// A local root keeps the parse free of the CLI's AfterApply bindings and
	// the net.IP type mappers the full tree needs.
	var root struct {
		CreateAuthKey cli.CreateAuthKeyCmd `cmd:""`
	}

	parser, err := kong.New(&root)
	require.NoError(t, err)

	_, err = parser.Parse([]string{"create-auth-key", "--description", "x"})
	require.NoError(t, err)

	assert.Equal(t, 24*time.Hour, root.CreateAuthKey.Expiry)
}

func TestCreateFederatedIdentityCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.CreateFederatedIdentityCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body *tailscale.CreateFederatedIdentityRequest)
	}{
		"success": {
			cmd: &cli.CreateFederatedIdentityCmd{
				Yes: true, Issuer: "https://idp.example.com", Subject: "sub1", Audience: "aud1",
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Key{ID: "federated"},
			wantPath:     "/api/v2/tailnet/example.com/keys",
		},
		"success with custom claim rules": {
			cmd: &cli.CreateFederatedIdentityCmd{
				Yes:              true,
				Issuer:           "https://idp.example.com",
				Subject:          "sub1",
				Audience:         "aud1",
				CustomClaimRules: `{"repository":"org/repo","ref":"refs/heads/main"}`,
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Key{ID: "federated"},
			wantPath:     "/api/v2/tailnet/example.com/keys",
			checkBody: func(t *testing.T, body *tailscale.CreateFederatedIdentityRequest) {
				t.Helper()
				assert.Equal(t, "https://idp.example.com", body.Issuer)
				assert.Equal(t, map[string]string{
					"repository": "org/repo",
					"ref":        "refs/heads/main",
				}, body.CustomClaimRules)
			},
		},
		"invalid custom claim rules are rejected": {
			cmd: &cli.CreateFederatedIdentityCmd{
				Yes: true, Issuer: "x", Subject: "y", Audience: "z", CustomClaimRules: "{invalid",
			},
			wantErr:       "parse custom claim rules",
			wantNoRequest: true,
		},
		"invalid custom claim rules are reported before the prompt": {
			cmd: &cli.CreateFederatedIdentityCmd{
				Issuer: "x", Subject: "y", Audience: "z", CustomClaimRules: "{invalid",
			},
			wantErr:       "parse custom claim rules",
			wantNoRequest: true,
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.CreateFederatedIdentityCmd{Yes: false, Issuer: "x", Subject: "y", Audience: "z"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.CreateFederatedIdentityCmd{Yes: true, Issuer: "x", Subject: "y", Audience: "z"},
			responseCode: http.StatusConflict,
			responseBody: map[string]any{"message": "duplicate"},
			wantErr:      "create federated identity",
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
			assert.Equal(t, http.MethodPost, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkBody != nil {
				var sent tailscale.CreateFederatedIdentityRequest
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}
		})
	}
}

func TestCreateOAuthClientCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.CreateOAuthClientCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body *tailscale.CreateOAuthClientRequest)
	}{
		"success": {
			cmd: &cli.CreateOAuthClientCmd{
				Yes:         true,
				Description: "test client",
				Scopes:      []string{"devices:core:read,policy_file"},
				Tags:        []string{"ci"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Key{ID: "oauth"},
			wantPath:     "/api/v2/tailnet/example.com/keys",
			checkBody: func(t *testing.T, body *tailscale.CreateOAuthClientRequest) {
				t.Helper()
				assert.Equal(t, "test client", body.Description)
				assert.Equal(t, []string{"devices:core:read", "policy_file"}, body.Scopes)
				assert.Equal(t, []string{"tag:ci"}, body.Tags)
			},
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.CreateOAuthClientCmd{Yes: false, Description: "test client"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.CreateOAuthClientCmd{Yes: true},
			responseCode: http.StatusBadRequest,
			responseBody: map[string]any{"message": "invalid"},
			wantErr:      "create OAuth client",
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
			assert.Equal(t, http.MethodPost, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkBody != nil {
				var sent tailscale.CreateOAuthClientRequest
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}
		})
	}
}

func TestDeleteKeyCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.DeleteKeyCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"success": {
			cmd:          &cli.DeleteKeyCmd{Yes: true, ID: "k1"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/keys/k1",
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.DeleteKeyCmd{Yes: false, ID: "k1"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.DeleteKeyCmd{Yes: true, ID: "k1"},
			responseCode: http.StatusNotFound,
			wantErr:      "delete key",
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
			assert.Equal(t, http.MethodDelete, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)
		})
	}
}

func TestSetFederatedIdentityCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetFederatedIdentityCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body *tailscale.SetFederatedIdentityRequest)
	}{
		"success": {
			cmd: &cli.SetFederatedIdentityCmd{
				Yes: true, ID: "k1", Issuer: "https://idp.example.com", Subject: "sub1", Audience: "aud1",
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Key{ID: "k1"},
			wantPath:     "/api/v2/tailnet/example.com/keys/k1",
		},
		"success with custom claim rules": {
			cmd: &cli.SetFederatedIdentityCmd{
				Yes:              true,
				ID:               "k1",
				Issuer:           "https://idp.example.com",
				Subject:          "sub1",
				Audience:         "aud1",
				CustomClaimRules: `{"repository":"org/repo"}`,
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Key{ID: "k1"},
			wantPath:     "/api/v2/tailnet/example.com/keys/k1",
			checkBody: func(t *testing.T, body *tailscale.SetFederatedIdentityRequest) {
				t.Helper()
				assert.Equal(t, "sub1", body.Subject)
				assert.Equal(t, map[string]string{"repository": "org/repo"}, body.CustomClaimRules)
			},
		},
		"invalid custom claim rules are rejected": {
			cmd:           &cli.SetFederatedIdentityCmd{Yes: true, ID: "k1", CustomClaimRules: "{invalid"},
			wantErr:       "parse custom claim rules",
			wantNoRequest: true,
		},
		"invalid custom claim rules are reported before the prompt": {
			cmd:           &cli.SetFederatedIdentityCmd{ID: "k1", CustomClaimRules: "{invalid"},
			wantErr:       "parse custom claim rules",
			wantNoRequest: true,
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.SetFederatedIdentityCmd{Yes: false, ID: "k1"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetFederatedIdentityCmd{Yes: true, ID: "k1"},
			responseCode: http.StatusBadRequest,
			responseBody: map[string]any{"message": "invalid"},
			wantErr:      "set federated identity",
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
			assert.Equal(t, http.MethodPut, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkBody != nil {
				var sent tailscale.SetFederatedIdentityRequest
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}
		})
	}
}

func TestSetOAuthClientCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetOAuthClientCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body *tailscale.SetOAuthClientRequest)
	}{
		"success": {
			cmd: &cli.SetOAuthClientCmd{
				Yes:         true,
				ID:          "k1",
				Description: "updated",
				Scopes:      []string{"devices:core:read,policy_file"},
				Tags:        []string{"ci"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Key{ID: "k1"},
			wantPath:     "/api/v2/tailnet/example.com/keys/k1",
			checkBody: func(t *testing.T, body *tailscale.SetOAuthClientRequest) {
				t.Helper()
				assert.Equal(t, "updated", body.Description)
				assert.Equal(t, []string{"devices:core:read", "policy_file"}, body.Scopes)
				assert.Equal(t, []string{"tag:ci"}, body.Tags)
			},
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.SetOAuthClientCmd{Yes: false, ID: "k1", Description: "updated"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetOAuthClientCmd{Yes: true, ID: "k1"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "set OAuth client",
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
			assert.Equal(t, http.MethodPut, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkBody != nil {
				var sent tailscale.SetOAuthClientRequest
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}
		})
	}
}
