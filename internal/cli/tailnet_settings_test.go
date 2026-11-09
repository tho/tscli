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

func TestGetTailnetSettingsCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			responseCode: http.StatusOK,
			responseBody: &tailscale.TailnetSettings{},
			wantPath:     "/api/v2/tailnet/example.com/settings",
		},
		"api error": {
			responseCode: http.StatusUnauthorized,
			responseBody: map[string]any{"message": "unauthorized"},
			wantErr:      "get tailnet settings",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			cmd := &cli.GetTailnetSettingsCmd{}
			err := cmd.Run(t.Context(), client, &buf)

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

func TestUpdateTailnetSettingsCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.UpdateTailnetSettingsCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body *tailscale.UpdateTailnetSettingsRequest)
	}{
		"success": {
			cmd:          &cli.UpdateTailnetSettingsCmd{Yes: true, HTTPSEnabled: new(true)},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/settings",
			checkBody: func(t *testing.T, body *tailscale.UpdateTailnetSettingsRequest) {
				t.Helper()
				require.NotNil(t, body.HTTPSEnabled)
				assert.True(t, *body.HTTPSEnabled)
			},
		},
		"success with role allowed to join external tailnets": {
			cmd:          &cli.UpdateTailnetSettingsCmd{Yes: true, UsersRoleAllowedToJoinExternalTailnets: new("member")},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/settings",
			checkBody: func(t *testing.T, body *tailscale.UpdateTailnetSettingsRequest) {
				t.Helper()
				require.NotNil(t, body.UsersRoleAllowedToJoinExternalTailnets)
				assert.Equal(t, tailscale.RoleAllowedToJoinExternalTailnets("member"), *body.UsersRoleAllowedToJoinExternalTailnets)
			},
		},
		"success with route selection": {
			cmd:          &cli.UpdateTailnetSettingsCmd{Yes: true, RouteSelection: new("magicroute")},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/settings",
			checkBody: func(t *testing.T, body *tailscale.UpdateTailnetSettingsRequest) {
				t.Helper()
				require.NotNil(t, body.RouteSelection)
				assert.Equal(t, tailscale.RouteSelection("magicroute"), *body.RouteSelection)
			},
		},
		"api error": {
			cmd:          &cli.UpdateTailnetSettingsCmd{Yes: true, DevicesKeyDurationDays: new(30)},
			responseCode: http.StatusBadRequest,
			wantErr:      "update tailnet settings",
		},
		"no flags is an error without a request": {
			cmd:           &cli.UpdateTailnetSettingsCmd{Yes: true},
			wantErr:       "no tailnet settings specified",
			wantNoRequest: true,
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.UpdateTailnetSettingsCmd{HTTPSEnabled: new(true)},
			wantErr:       "pass --yes",
			wantNoRequest: true,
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
			assert.Equal(t, http.MethodPatch, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkBody != nil {
				var sent tailscale.UpdateTailnetSettingsRequest
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}
		})
	}
}
