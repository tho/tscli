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

func TestGetContactsCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		responseCode int
		responseBody any
		wantErr      string
		wantContacts *tailscale.Contacts
	}{
		"success": {
			responseCode: http.StatusOK,
			responseBody: &tailscale.Contacts{
				Account:  tailscale.Contact{Email: "admin@example.com"},
				Support:  tailscale.Contact{Email: "support@example.com"},
				Security: tailscale.Contact{Email: "security@example.com"},
			},
			wantContacts: &tailscale.Contacts{
				Account:  tailscale.Contact{Email: "admin@example.com"},
				Support:  tailscale.Contact{Email: "support@example.com"},
				Security: tailscale.Contact{Email: "security@example.com"},
			},
		},
		"api error": {
			responseCode: http.StatusInternalServerError,
			responseBody: map[string]any{"message": "API error"},
			wantErr:      "get contacts",
		},
		"empty contacts": {
			responseCode: http.StatusOK,
			responseBody: &tailscale.Contacts{},
			wantContacts: &tailscale.Contacts{},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			cmd := &cli.GetContactsCmd{}
			err := cmd.Run(t.Context(), client, &buf)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)
			assert.Equal(t, "/api/v2/tailnet/example.com/contacts", server.Path)

			if tt.wantContacts != nil {
				var got tailscale.Contacts
				require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
				assert.Equal(t, tt.wantContacts.Account.Email, got.Account.Email)
				assert.Equal(t, tt.wantContacts.Support.Email, got.Support.Email)
				assert.Equal(t, tt.wantContacts.Security.Email, got.Security.Email)
			}
		})
	}
}

func TestUpdateContactsCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelError,
	}))

	tests := map[string]struct {
		cmd           *cli.UpdateContactsCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"success - account contact": {
			cmd:          &cli.UpdateContactsCmd{Yes: true, Type: "account", Email: "new@example.com"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/contacts/account",
		},
		"success - support contact": {
			cmd:          &cli.UpdateContactsCmd{Yes: true, Type: "support", Email: "help@example.com"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/contacts/support",
		},
		"success - security contact": {
			cmd:          &cli.UpdateContactsCmd{Yes: true, Type: "security", Email: "sec@example.com"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/contacts/security",
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.UpdateContactsCmd{Yes: false, Type: "account", Email: "new@example.com"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.UpdateContactsCmd{Yes: true, Type: "account", Email: "test@example.com"},
			responseCode: http.StatusForbidden,
			wantErr:      "update contact",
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

			// Verify the request body sent to the API.
			var sentRequest tailscale.UpdateContactRequest
			require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sentRequest))
			require.NotNil(t, sentRequest.Email)
			assert.Equal(t, tt.cmd.Email, *sentRequest.Email)
		})
	}
}
