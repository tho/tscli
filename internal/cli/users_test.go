package cli_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"

	"github.com/tho/tscli/internal/cli"
)

func TestListUsersCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd           *cli.ListUsersCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		wantUser      *tailscale.User
		checkQuery    func(t *testing.T, q url.Values)
	}{
		"success list": {
			cmd:          &cli.ListUsersCmd{},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.User{"users": {{ID: "u1", LoginName: "alice"}}},
			wantPath:     "/api/v2/tailnet/example.com/users",
			wantUser:     &tailscale.User{ID: "u1", LoginName: "alice"},
			checkQuery: func(t *testing.T, q url.Values) {
				t.Helper()
				assert.NotContains(t, q, "type")
				assert.NotContains(t, q, "role")
			},
		},
		"list with type and role filters": {
			cmd:          &cli.ListUsersCmd{Type: tailscale.UserTypeShared, Role: tailscale.UserRoleAdmin},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.User{"users": {}},
			wantPath:     "/api/v2/tailnet/example.com/users",
			checkQuery: func(t *testing.T, q url.Values) {
				t.Helper()
				assert.Equal(t, "shared", q.Get("type"))
				assert.Equal(t, "admin", q.Get("role"))
			},
		},
		"api error": {
			cmd:          &cli.ListUsersCmd{},
			responseCode: http.StatusUnauthorized,
			responseBody: map[string]any{"message": "unauthorized"},
			wantErr:      "list users",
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

			if tt.checkQuery != nil {
				tt.checkQuery(t, server.Query)
			}

			if tt.wantUser != nil {
				var got []tailscale.User
				require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
				require.Len(t, got, 1)
				assert.Equal(t, tt.wantUser.ID, got[0].ID)
				assert.Equal(t, tt.wantUser.LoginName, got[0].LoginName)
			}
		})
	}
}

func TestGetUserCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.GetUserCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			cmd:          &cli.GetUserCmd{ID: "u1"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.User{ID: "u1", LoginName: "alice"},
			wantPath:     "/api/v2/users/u1",
		},
		"api error": {
			cmd:          &cli.GetUserCmd{ID: "u1"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "get user",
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
