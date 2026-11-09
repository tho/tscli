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

func TestListTailnetsCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.ListTailnetsCmd
		responseCode int
		responseBody any
		wantErr      string
		wantIDs      []string
	}{
		"success": {
			cmd:          &cli.ListTailnetsCmd{},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.Tailnet{"tailnets": {{ID: "t1"}, {ID: "t2"}}},
			wantIDs:      []string{"t1", "t2"},
		},
		"numeric totalCount decodes": {
			// The API sends totalCount as a number. Client v2.12.0 failed to
			// decode it ("cannot unmarshal number into Go struct field .totalCount").
			cmd:          &cli.ListTailnetsCmd{},
			responseCode: http.StatusOK,
			responseBody: []byte(`{"tailnets":[{"id":"t1"}],"totalCount":1}`),
			wantIDs:      []string{"t1"},
		},
		"api error": {
			cmd:          &cli.ListTailnetsCmd{},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "list tailnets",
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
			assert.Equal(t, "/api/v2/organizations/-/tailnets", server.Path)

			var got []tailscale.Tailnet
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))

			ids := make([]string, 0, len(got))
			for _, tn := range got {
				ids = append(ids, tn.ID)
			}

			assert.Equal(t, tt.wantIDs, ids)
		})
	}
}

func TestCreateTailnetCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.CreateTailnetCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
	}{
		"success": {
			cmd:          &cli.CreateTailnetCmd{Yes: true, DisplayName: "staging"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Tailnet{
				ID:          "t-new",
				DisplayName: "staging",
				OAuthClient: &tailscale.TailnetOAuthClient{ID: "k1", Secret: "tskey-client-secret"}, //nolint:gosec // test fixture
			},
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.CreateTailnetCmd{Yes: false, DisplayName: "staging"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.CreateTailnetCmd{Yes: true, DisplayName: "staging"},
			responseCode: http.StatusBadRequest,
			responseBody: map[string]any{"message": "invalid"},
			wantErr:      "create tailnet",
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
			assert.Equal(t, "/api/v2/organizations/-/tailnets", server.Path)

			var sent tailscale.CreateTailnetRequest
			require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
			assert.Equal(t, "staging", sent.DisplayName)

			var got tailscale.Tailnet
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "t-new", got.ID)
			require.NotNil(t, got.OAuthClient)
			assert.Equal(t, "k1", got.OAuthClient.ID)
			assert.NotEmpty(t, got.OAuthClient.Secret)
		})
	}
}

func TestDeleteTailnetCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.DeleteTailnetCmd
		envTailnet    string
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"TSCLI_TAILNET unset sends the ID instead of the default": {
			cmd:          &cli.DeleteTailnetCmd{Yes: true, TailnetID: "TChild"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/TChild",
		},
		"ID matching TSCLI_TAILNET": {
			cmd:          &cli.DeleteTailnetCmd{Yes: true, TailnetID: "TChild"},
			envTailnet:   "TChild",
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/TChild",
		},
		"ID not matching TSCLI_TAILNET is refused": {
			cmd:           &cli.DeleteTailnetCmd{Yes: true, TailnetID: "TChild"},
			envTailnet:    "TParent",
			wantErr:       "does not match TSCLI_TAILNET TParent",
			wantNoRequest: true,
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.DeleteTailnetCmd{TailnetID: "TChild"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.DeleteTailnetCmd{Yes: true, TailnetID: "TChild"},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "delete tailnet",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			client.Tailnet = tt.envTailnet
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
