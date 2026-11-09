package cli_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"

	"github.com/tho/tscli/internal/cli"
)

func TestListWebhooksCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.ListWebhooksCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success list": {
			cmd:          &cli.ListWebhooksCmd{},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.Webhook{"webhooks": {{EndpointID: "ep1"}}},
			wantPath:     "/api/v2/tailnet/example.com/webhooks",
		},
		"api error": {
			cmd:          &cli.ListWebhooksCmd{},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "list webhooks",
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

func TestGetWebhookCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.GetWebhookCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			cmd:          &cli.GetWebhookCmd{EndpointID: "ep1"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Webhook{EndpointID: "ep1"},
			wantPath:     "/api/v2/webhooks/ep1",
		},
		"api error": {
			cmd:          &cli.GetWebhookCmd{EndpointID: "ep1"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "get webhook",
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

func TestCreateWebhookCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd           *cli.CreateWebhookCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		wantWarning   string // unknown subscription name expected in a WARN log line
		checkBody     func(t *testing.T, body *tailscale.CreateWebhookRequest)
	}{
		"success": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "https://example.com/hook", Subscriptions: []string{"nodeCreated"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Webhook{EndpointID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/webhooks",
			checkBody: func(t *testing.T, body *tailscale.CreateWebhookRequest) {
				t.Helper()
				assert.Equal(t, "https://example.com/hook", body.EndpointURL)
				require.Len(t, body.Subscriptions, 1)
				assert.Equal(t, tailscale.WebhookSubscriptionType("nodeCreated"), body.Subscriptions[0])
			},
		},
		"explicit port 443 accepted": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "https://example.com:443/hook", Subscriptions: []string{"nodeCreated"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Webhook{EndpointID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/webhooks",
		},
		"explicit port 80 accepted": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "https://example.com:80/hook", Subscriptions: []string{"nodeCreated"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Webhook{EndpointID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/webhooks",
		},
		"port without a host rejected": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "https://:443/hook", Subscriptions: []string{"nodeCreated"},
			},
			wantErr:       "want an https:// URL with a host",
			wantNoRequest: true,
		},
		"http scheme rejected before confirmation": {
			cmd: &cli.CreateWebhookCmd{
				EndpointURL: "http://example.com/hook", Subscriptions: []string{"nodeCreated"},
			},
			wantErr:       "want an https:// URL",
			wantNoRequest: true,
		},
		"missing scheme rejected": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "example.com/hook", Subscriptions: []string{"nodeCreated"},
			},
			wantErr:       "want an https:// URL",
			wantNoRequest: true,
		},
		"other port rejected": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "https://example.com:8443/hook", Subscriptions: []string{"nodeCreated"},
			},
			wantErr:       "port must be 80 or 443",
			wantNoRequest: true,
		},
		"success with slack provider type": {
			cmd: &cli.CreateWebhookCmd{
				Yes:           true,
				EndpointURL:   "https://hooks.slack.com/services/x",
				ProviderType:  "slack",
				Subscriptions: []string{"nodeCreated,nodeDeleted"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Webhook{EndpointID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/webhooks",
			checkBody: func(t *testing.T, body *tailscale.CreateWebhookRequest) {
				t.Helper()
				assert.Equal(t, tailscale.WebhookProviderType("slack"), body.ProviderType)
				assert.Equal(t, []tailscale.WebhookSubscriptionType{"nodeCreated", "nodeDeleted"}, body.Subscriptions)
			},
		},
		"success with category subscription": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "https://x.com", Subscriptions: []string{"categoryTailnetManagement"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Webhook{EndpointID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/webhooks",
			checkBody: func(t *testing.T, body *tailscale.CreateWebhookRequest) {
				t.Helper()
				assert.Equal(t, []tailscale.WebhookSubscriptionType{"categoryTailnetManagement"}, body.Subscriptions)
			},
		},
		"unknown subscription is forwarded with a warning": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "https://x.com", Subscriptions: []string{"nodeCreated,nodeExploded"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Webhook{EndpointID: "new"},
			wantPath:     "/api/v2/tailnet/example.com/webhooks",
			wantWarning:  "nodeExploded",
			checkBody: func(t *testing.T, body *tailscale.CreateWebhookRequest) {
				t.Helper()
				assert.Equal(t, []tailscale.WebhookSubscriptionType{"nodeCreated", "nodeExploded"}, body.Subscriptions)
			},
		},
		"empty subscriptions are rejected": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "https://x.com", Subscriptions: []string{","},
			},
			wantErr:       "no subscriptions specified",
			wantNoRequest: true,
		},
		"empty subscriptions are reported before the prompt": {
			cmd: &cli.CreateWebhookCmd{
				EndpointURL: "https://x.com", Subscriptions: []string{","},
			},
			wantErr:       "no subscriptions specified",
			wantNoRequest: true,
		},
		"without --yes is refused non-interactively": {
			cmd: &cli.CreateWebhookCmd{
				Yes: false, EndpointURL: "https://x.com", Subscriptions: []string{"nodeCreated"},
			},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd: &cli.CreateWebhookCmd{
				Yes: true, EndpointURL: "https://x.com", Subscriptions: []string{"nodeDeleted"},
			},
			responseCode: http.StatusBadRequest,
			responseBody: map[string]any{"message": "invalid URL"},
			wantErr:      "create webhook",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			logger, logBuf := NewTestLogger()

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
				var sent tailscale.CreateWebhookRequest
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}

			warnings := warnLines(LogLines(logBuf))
			if tt.wantWarning == "" {
				assert.Empty(t, warnings, "known subscriptions must not warn")

				return
			}

			require.Len(t, warnings, 1, "exactly one warning, got: %q", logBuf.String())
			assert.Contains(t, warnings[0], `"subscription":"`+tt.wantWarning+`"`)
			assert.Contains(t, warnings[0], `"known":"`)
		})
	}
}

// warnLines keeps only the WARN-level lines of a JSON log capture, so a test
// can look past the Info success line a mutating command always emits.
func warnLines(lines []string) []string {
	var out []string

	for _, line := range lines {
		if strings.Contains(line, `"level":"WARN"`) {
			out = append(out, line)
		}
	}

	return out
}

func TestUpdateWebhookCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.UpdateWebhookCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"success": {
			cmd: &cli.UpdateWebhookCmd{
				Yes: true, EndpointID: "ep1", Subscriptions: []string{"nodeCreated", "nodeDeleted"},
			},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Webhook{EndpointID: "ep1"},
			wantPath:     "/api/v2/webhooks/ep1",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string][]tailscale.WebhookSubscriptionType
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, map[string][]tailscale.WebhookSubscriptionType{
					"subscriptions": {"nodeCreated", "nodeDeleted"},
				}, sent)
			},
		},
		"empty subscriptions are rejected": {
			cmd:           &cli.UpdateWebhookCmd{Yes: true, EndpointID: "ep1", Subscriptions: []string{","}},
			wantErr:       "no subscriptions specified",
			wantNoRequest: true,
		},
		"empty subscriptions are reported before the prompt": {
			cmd:           &cli.UpdateWebhookCmd{EndpointID: "ep1", Subscriptions: []string{","}},
			wantErr:       "no subscriptions specified",
			wantNoRequest: true,
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.UpdateWebhookCmd{Yes: false, EndpointID: "ep1", Subscriptions: []string{"nodeCreated"}},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.UpdateWebhookCmd{Yes: true, EndpointID: "ep1", Subscriptions: []string{"nodeCreated"}},
			responseCode: http.StatusConflict,
			responseBody: map[string]any{"message": "conflict"},
			wantErr:      "update webhook",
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
				tt.checkBody(t, server.Body.Bytes())
			}
		})
	}
}

func TestDeleteWebhookCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.DeleteWebhookCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"success": {
			cmd:          &cli.DeleteWebhookCmd{Yes: true, EndpointID: "ep1"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/webhooks/ep1",
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.DeleteWebhookCmd{Yes: false, EndpointID: "ep1"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.DeleteWebhookCmd{Yes: true, EndpointID: "ep1"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "delete webhook",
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

func TestTestWebhookCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.TestWebhookCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"success": {
			cmd:          &cli.TestWebhookCmd{Yes: true, EndpointID: "ep1"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/webhooks/ep1/test",
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.TestWebhookCmd{Yes: false, EndpointID: "ep1"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.TestWebhookCmd{Yes: true, EndpointID: "ep1"},
			responseCode: http.StatusServiceUnavailable,
			responseBody: map[string]any{"message": "unavailable"},
			wantErr:      "test webhook",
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
			assert.Equal(t, http.MethodPost, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)
		})
	}
}

func TestRotateWebhookSecretCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd            *cli.RotateWebhookSecretCmd
		responseCode   int
		responseBody   any
		wantErr        string
		wantNoRequest  bool
		wantPath       string
		wantEndpointID string
	}{
		"success": {
			cmd:            &cli.RotateWebhookSecretCmd{Yes: true, EndpointID: "ep1"},
			responseCode:   http.StatusOK,
			responseBody:   &tailscale.Webhook{EndpointID: "ep1"},
			wantPath:       "/api/v2/webhooks/ep1/rotate",
			wantEndpointID: "ep1",
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.RotateWebhookSecretCmd{Yes: false, EndpointID: "ep1"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.RotateWebhookSecretCmd{Yes: true, EndpointID: "ep1"},
			responseCode: http.StatusTooManyRequests,
			responseBody: map[string]any{"message": "rate limited"},
			wantErr:      "rotate webhook secret",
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

			if tt.wantEndpointID != "" {
				var got tailscale.Webhook
				require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
				assert.Equal(t, tt.wantEndpointID, got.EndpointID)
			}
		})
	}
}
