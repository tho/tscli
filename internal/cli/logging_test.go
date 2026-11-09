package cli_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"

	"github.com/tho/tscli/internal/cli"
)

func TestGetLogstreamConfigurationCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.GetLogstreamConfigurationCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			cmd:          &cli.GetLogstreamConfigurationCmd{LogType: "configuration"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.LogstreamConfiguration{},
			wantPath:     "/api/v2/tailnet/example.com/logging/configuration/stream",
		},
		"network log type selects the network stream path": {
			cmd:          &cli.GetLogstreamConfigurationCmd{LogType: "network"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.LogstreamConfiguration{},
			wantPath:     "/api/v2/tailnet/example.com/logging/network/stream",
		},
		"api error": {
			cmd:          &cli.GetLogstreamConfigurationCmd{LogType: "network"},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "get logstream configuration",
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

func TestSetLogstreamConfigurationCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	splunkConfig := `{"destinationType":"splunk","url":"https://splunk.example.com","token":"tok","uploadPeriodMinutes":5}`

	tests := map[string]struct {
		cmd           *cli.SetLogstreamConfigurationCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"success": {
			cmd: &cli.SetLogstreamConfigurationCmd{
				Yes: true, LogType: "configuration", File: writeTempFile(t, splunkConfig),
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/logging/configuration/stream",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent tailscale.SetLogstreamConfigurationRequest
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, tailscale.SetLogstreamConfigurationRequest{
					DestinationType:     tailscale.LogstreamSplunkEndpoint,
					URL:                 "https://splunk.example.com",
					Token:               "tok",
					UploadPeriodMinutes: 5,
				}, sent)
			},
		},
		"network log type selects the network stream path": {
			cmd:          &cli.SetLogstreamConfigurationCmd{Yes: true, LogType: "network", File: writeTempFile(t, `{}`)},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/logging/network/stream",
		},
		"get-logstream output round-trips: logType is accepted and dropped": {
			cmd: &cli.SetLogstreamConfigurationCmd{
				Yes:     true,
				LogType: "network",
				File:    writeTempFile(t, `{"logType":"network","destinationType":"splunk","url":"https://x","token":"t"}`),
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/logging/network/stream",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string]any
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.NotContains(t, sent, "logType", "logType must not reach the API")
				assert.Equal(t, "splunk", sent["destinationType"])
				assert.Equal(t, "https://x", sent["url"])
				assert.Equal(t, "t", sent["token"])
			},
		},
		"invalid JSON": {
			cmd:           &cli.SetLogstreamConfigurationCmd{LogType: "configuration", File: writeTempFile(t, `{invalid`)},
			wantErr:       "parse logstream configuration:",
			wantNoRequest: true,
		},
		"unknown key rejected before confirmation": {
			cmd: &cli.SetLogstreamConfigurationCmd{
				Yes:     true,
				LogType: "configuration",
				File:    writeTempFile(t, `{"destinationType":"splunk","bogus":true}`),
			},
			wantErr:       `unknown field "bogus"`,
			wantNoRequest: true,
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.SetLogstreamConfigurationCmd{LogType: "configuration", File: writeTempFile(t, `{}`)},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetLogstreamConfigurationCmd{Yes: true, LogType: "network", File: writeTempFile(t, `{}`)},
			responseCode: http.StatusConflict,
			wantErr:      "set logstream configuration",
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
				assert.Equal(t, http.MethodPut, server.Method)
				assert.Equal(t, tt.wantPath, server.Path)
			}

			if tt.checkBody != nil {
				tt.checkBody(t, server.Body.Bytes())
			}
		})
	}
}

func TestDeleteLogstreamConfigurationCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.DeleteLogstreamConfigurationCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"success": {
			cmd:          &cli.DeleteLogstreamConfigurationCmd{Yes: true, LogType: "configuration"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/logging/configuration/stream",
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.DeleteLogstreamConfigurationCmd{LogType: "configuration"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.DeleteLogstreamConfigurationCmd{Yes: true, LogType: "network"},
			responseCode: http.StatusNotFound,
			wantErr:      "delete logstream configuration",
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

func TestCreateAWSExternalIDCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.CreateAWSExternalIDCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"success": {
			cmd:          &cli.CreateAWSExternalIDCmd{Yes: true},
			responseCode: http.StatusOK,
			responseBody: &tailscale.AWSExternalID{},
			wantPath:     "/api/v2/tailnet/example.com/aws-external-id",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string]any
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, map[string]any{"reusable": false}, sent)
			},
		},
		"reusable": {
			cmd:          &cli.CreateAWSExternalIDCmd{Yes: true, Reusable: true},
			responseCode: http.StatusOK,
			responseBody: &tailscale.AWSExternalID{},
			wantPath:     "/api/v2/tailnet/example.com/aws-external-id",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string]any
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, map[string]any{"reusable": true}, sent)
			},
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.CreateAWSExternalIDCmd{},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.CreateAWSExternalIDCmd{Yes: true},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "create or get AWS external ID",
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
				tt.checkBody(t, server.Body.Bytes())
			}
		})
	}
}

func TestValidateAWSTrustPolicyCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd          *cli.ValidateAWSTrustPolicyCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
		checkBody    func(t *testing.T, body []byte)
	}{
		"success": {
			cmd:          &cli.ValidateAWSTrustPolicyCmd{ExternalID: "ext1", RoleARN: "arn:aws:iam::123:role/x"},
			responseCode: http.StatusOK,
			responseBody: nil,
			wantPath:     "/api/v2/tailnet/example.com/aws-external-id/ext1/validate-aws-trust-policy",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string]string
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, map[string]string{"roleArn": "arn:aws:iam::123:role/x"}, sent)
			},
		},
		"api error": {
			cmd:          &cli.ValidateAWSTrustPolicyCmd{ExternalID: "x", RoleARN: "y"},
			responseCode: http.StatusBadRequest,
			responseBody: map[string]any{"message": "invalid"},
			wantErr:      "validate AWS trust policy",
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

func TestGetNetworkFlowLogsCmd_Run(t *testing.T) {
	t.Parallel()

	start := time.Now().Add(-24 * time.Hour)

	// The SDK streams the "logs" array of a {"logs": [...]} envelope and calls
	// the handler once per element, so the response is fed in that shape.
	records := []tailscale.NetworkFlowLog{
		{NodeID: "n1", Start: start, End: start.Add(5 * time.Second)},
		{NodeID: "n2", Start: start, End: start.Add(5 * time.Second)},
	}
	twoRecords := map[string]any{"logs": records}

	tests := map[string]struct {
		cmd           *cli.GetNetworkFlowLogsCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkQuery    func(t *testing.T, q url.Values)
		checkOutput   func(t *testing.T, out string)
	}{
		"zero records writes an empty array": {
			cmd:          &cli.GetNetworkFlowLogsCmd{Since: cli.TimeSpec{At: start}},
			responseCode: http.StatusOK,
			responseBody: map[string]any{"logs": []tailscale.NetworkFlowLog{}},
			wantPath:     "/api/v2/tailnet/example.com/logging/network",
			checkOutput: func(t *testing.T, out string) {
				t.Helper()
				assert.Equal(t, "[]\n", out)
			},
		},
		"records are streamed as one JSON array": {
			cmd:          &cli.GetNetworkFlowLogsCmd{Since: cli.TimeSpec{At: start}},
			responseCode: http.StatusOK,
			responseBody: twoRecords,
			wantPath:     "/api/v2/tailnet/example.com/logging/network",
			checkOutput: func(t *testing.T, out string) {
				t.Helper()

				var logs []tailscale.NetworkFlowLog
				require.NoError(t, json.Unmarshal([]byte(out), &logs))
				require.Len(t, logs, 2)
				assert.Equal(t, "n1", logs[0].NodeID)
				assert.Equal(t, "n2", logs[1].NodeID)

				// Streaming must be byte-for-byte what a single MarshalIndent
				// of the whole slice would have produced.
				want, err := json.MarshalIndent(records, "", "  ")
				require.NoError(t, err)
				assert.Equal(t, string(want)+"\n", out)
			},
		},
		"since duration resolves against now": {
			cmd:          &cli.GetNetworkFlowLogsCmd{Since: cli.TimeSpec{Ago: 24 * time.Hour}},
			responseCode: http.StatusOK,
			responseBody: map[string]any{"logs": []tailscale.NetworkFlowLog{}},
			wantPath:     "/api/v2/tailnet/example.com/logging/network",
			checkQuery: func(t *testing.T, q url.Values) {
				t.Helper()

				gotStart, err := time.Parse(time.RFC3339, q.Get("start"))
				require.NoError(t, err)
				assert.WithinDuration(t, time.Now().Add(-24*time.Hour), gotStart, 5*time.Second)

				gotEnd, err := time.Parse(time.RFC3339, q.Get("end"))
				require.NoError(t, err)
				assert.WithinDuration(t, time.Now(), gotEnd, 5*time.Second)
			},
		},
		"end before start is rejected without a request": {
			cmd: &cli.GetNetworkFlowLogsCmd{
				Since: cli.TimeSpec{At: start},
				Until: cli.TimeSpec{At: start.Add(-time.Hour)},
			},
			wantErr:       "must be before",
			wantNoRequest: true,
		},
		"negative since duration is rejected without a request": {
			cmd:           &cli.GetNetworkFlowLogsCmd{Since: cli.TimeSpec{Ago: -time.Hour}},
			wantErr:       "must not be negative",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.GetNetworkFlowLogsCmd{Since: cli.TimeSpec{At: start}},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "get network flow logs",
			checkOutput: func(t *testing.T, out string) {
				t.Helper()
				assert.Empty(t, out, "nothing is written when no record arrived")
			},
		},
		"stream fails after the first record": {
			cmd:          &cli.GetNetworkFlowLogsCmd{Since: cli.TimeSpec{At: start}},
			responseCode: http.StatusOK,
			// One complete record, then a truncated second one: the SDK decodes
			// the first, calls the handler, and fails on the second.
			responseBody: []byte(`{"logs":[{"nodeId":"n1"},{"nodeId":`),
			wantErr:      "get network flow logs",
			checkOutput: func(t *testing.T, out string) {
				t.Helper()

				assert.True(t, strings.HasPrefix(out, "[\n  "), "partial output must start the array: %q", out)
				assert.Contains(t, out, `"nodeId": "n1"`, "the record that arrived must be flushed")
				assert.False(t, strings.HasSuffix(out, "]\n"), "a failed stream must not close the array: %q", out)

				var logs []tailscale.NetworkFlowLog

				require.Error(t, json.Unmarshal([]byte(out), &logs), "truncated output must not parse as JSON")
			},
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

				if tt.checkOutput != nil {
					tt.checkOutput(t, buf.String())
				}

				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkQuery != nil {
				tt.checkQuery(t, server.Query)
			}

			if tt.checkOutput != nil {
				tt.checkOutput(t, buf.String())
			}
		})
	}
}
