package cli_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"

	"github.com/tho/tscli/internal/cli"
)

func TestListPostureIntegrationsCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.ListPostureIntegrationsCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
		checkOutput  func(t *testing.T, out []byte)
	}{
		"success list": {
			cmd:          &cli.ListPostureIntegrationsCmd{},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.PostureIntegration{"integrations": {{ID: "pi1"}}},
			wantPath:     "/api/v2/tailnet/example.com/posture/integrations",
			checkOutput: func(t *testing.T, out []byte) {
				t.Helper()

				var got []tailscale.PostureIntegration
				require.NoError(t, json.Unmarshal(out, &got))
				require.Len(t, got, 1)
				assert.Equal(t, "pi1", got[0].ID)
			},
		},
		"api error": {
			cmd:          &cli.ListPostureIntegrationsCmd{},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "list posture integrations",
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

			if tt.checkOutput != nil {
				tt.checkOutput(t, buf.Bytes())
			}
		})
	}
}

func TestGetPostureIntegrationCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.GetPostureIntegrationCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			cmd:          &cli.GetPostureIntegrationCmd{ID: "pi1"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.PostureIntegration{ID: "pi1"},
			wantPath:     "/api/v2/posture/integrations/pi1",
		},
		"api error": {
			cmd:          &cli.GetPostureIntegrationCmd{ID: "pi1"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "get posture integration",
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

func TestCreatePostureIntegrationCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.CreatePostureIntegrationCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body *tailscale.CreatePostureIntegrationRequest)
	}{
		"success": {
			cmd:          &cli.CreatePostureIntegrationCmd{Yes: true, Provider: "kolide", CloudID: "c1", ClientID: "cl1"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.PostureIntegration{ID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/posture/integrations",
			checkBody: func(t *testing.T, body *tailscale.CreatePostureIntegrationRequest) {
				t.Helper()
				assert.Equal(t, tailscale.PostureIntegrationProvider("kolide"), body.Provider)
				assert.Equal(t, "c1", body.CloudID)
			},
		},
		"success fleet provider": {
			cmd: &cli.CreatePostureIntegrationCmd{
				Yes: true, Provider: "fleet", ClientSecretFile: kong.FileContentFlag("s3cr3t"),
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.PostureIntegration{ID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/posture/integrations",
			checkBody: func(t *testing.T, body *tailscale.CreatePostureIntegrationRequest) {
				t.Helper()
				assert.Equal(t, tailscale.PostureIntegrationProvider("fleet"), body.Provider)
				assert.Equal(t, "s3cr3t", body.ClientSecret)
			},
		},
		"client secret from file without trailing newline": {
			cmd: &cli.CreatePostureIntegrationCmd{
				Yes: true, Provider: "kolide", ClientSecretFile: kong.FileContentFlag("s3cr3t\n"),
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.PostureIntegration{ID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/posture/integrations",
			checkBody: func(t *testing.T, body *tailscale.CreatePostureIntegrationRequest) {
				t.Helper()
				assert.Equal(t, "s3cr3t", body.ClientSecret)
			},
		},
		"empty client secret file is rejected before the prompt": {
			cmd:           &cli.CreatePostureIntegrationCmd{Provider: "kolide", ClientSecretFile: kong.FileContentFlag("\n")},
			wantErr:       "--client-secret-file is empty",
			wantNoRequest: true,
		},
		"without --yes is refused non-interactively": {
			cmd: &cli.CreatePostureIntegrationCmd{
				Yes: false, Provider: "kolide", ClientSecretFile: kong.FileContentFlag("s"),
			},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.CreatePostureIntegrationCmd{Yes: true, Provider: "intune", TenantID: "t1"},
			responseCode: http.StatusConflict,
			responseBody: map[string]any{"message": "duplicate"},
			wantErr:      "create posture integration",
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
				var sent tailscale.CreatePostureIntegrationRequest
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}
		})
	}
}

func TestUpdatePostureIntegrationCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.UpdatePostureIntegrationCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body *tailscale.UpdatePostureIntegrationRequest)
	}{
		"success": {
			cmd:          &cli.UpdatePostureIntegrationCmd{Yes: true, ID: "pi1", CloudID: "c2"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.PostureIntegration{ID: "pi1"},
			wantPath:     "/api/v2/posture/integrations/pi1",
			checkBody: func(t *testing.T, body *tailscale.UpdatePostureIntegrationRequest) {
				t.Helper()
				assert.Equal(t, "c2", body.CloudID)
				assert.Nil(t, body.ClientSecret, "omitted secret must not be sent, so the API preserves it")
			},
		},
		"success with client secret": {
			cmd: &cli.UpdatePostureIntegrationCmd{
				Yes: true, ID: "pi1", ClientSecretFile: kong.FileContentFlag("s3cr3t"),
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.PostureIntegration{ID: "pi1"},
			wantPath:     "/api/v2/posture/integrations/pi1",
			checkBody: func(t *testing.T, body *tailscale.UpdatePostureIntegrationRequest) {
				t.Helper()
				require.NotNil(t, body.ClientSecret)
				assert.Equal(t, "s3cr3t", *body.ClientSecret)
			},
		},
		"client secret from file": {
			cmd: &cli.UpdatePostureIntegrationCmd{
				Yes: true, ID: "pi1", ClientSecretFile: kong.FileContentFlag("s3cr3t\r\n"),
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.PostureIntegration{ID: "pi1"},
			wantPath:     "/api/v2/posture/integrations/pi1",
			checkBody: func(t *testing.T, body *tailscale.UpdatePostureIntegrationRequest) {
				t.Helper()
				require.NotNil(t, body.ClientSecret)
				assert.Equal(t, "s3cr3t", *body.ClientSecret)
			},
		},
		"empty client secret file is rejected, not treated as omitted": {
			cmd:           &cli.UpdatePostureIntegrationCmd{Yes: true, ID: "pi1", ClientSecretFile: kong.FileContentFlag{}},
			wantErr:       "--client-secret-file is empty",
			wantNoRequest: true,
		},
		"no fields is rejected": {
			cmd:           &cli.UpdatePostureIntegrationCmd{Yes: true, ID: "pi1"},
			wantErr:       "no posture integration fields specified",
			wantNoRequest: true,
		},
		"no fields is reported before the prompt": {
			cmd:           &cli.UpdatePostureIntegrationCmd{ID: "pi1"},
			wantErr:       "no posture integration fields specified",
			wantNoRequest: true,
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.UpdatePostureIntegrationCmd{Yes: false, ID: "pi1", CloudID: "c2"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.UpdatePostureIntegrationCmd{Yes: true, ID: "pi1", CloudID: "c2"},
			responseCode: http.StatusConflict,
			responseBody: map[string]any{"message": "conflict"},
			wantErr:      "update posture integration",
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
			assert.Equal(t, http.MethodPatch, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkBody != nil {
				var sent tailscale.UpdatePostureIntegrationRequest
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}
		})
	}
}

func TestDeletePostureIntegrationCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.DeletePostureIntegrationCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"success": {
			cmd:          &cli.DeletePostureIntegrationCmd{Yes: true, ID: "pi1"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/posture/integrations/pi1",
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.DeletePostureIntegrationCmd{Yes: false, ID: "pi1"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.DeletePostureIntegrationCmd{Yes: true, ID: "pi1"},
			responseCode: http.StatusConflict,
			responseBody: map[string]any{"message": "in use"},
			wantErr:      "delete posture integration",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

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
