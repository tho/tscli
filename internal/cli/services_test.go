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

func TestListServicesCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.ListServicesCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
		wantNames    []string
	}{
		"success list": {
			cmd:          &cli.ListServicesCmd{},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.Service{"vipServices": {{Name: "svc:web"}, {Name: "svc:db"}}},
			wantPath:     "/api/v2/tailnet/example.com/vip-services",
			wantNames:    []string{"svc:web", "svc:db"},
		},
		"api error": {
			cmd:          &cli.ListServicesCmd{},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "list services",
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

			if tt.wantNames != nil {
				var got []tailscale.Service
				require.NoError(t, json.Unmarshal(buf.Bytes(), &got))

				names := make([]string, 0, len(got))
				for _, s := range got {
					names = append(names, s.Name)
				}

				assert.Equal(t, tt.wantNames, names)
			}
		})
	}
}

func TestGetServiceCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.GetServiceCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			cmd:          &cli.GetServiceCmd{Name: "svc:web"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Service{Name: "svc:web", Addrs: []string{"100.100.1.1"}},
			wantPath:     "/api/v2/tailnet/example.com/vip-services/svc:web",
		},
		"api error": {
			cmd:          &cli.GetServiceCmd{Name: "svc:missing"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "get service",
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

			var got tailscale.Service
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "svc:web", got.Name)
		})
	}
}

func TestSetServiceCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetServiceCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body *tailscale.Service)
		checkRawBody  func(t *testing.T, body map[string]any)
	}{
		"success full definition": {
			cmd: &cli.SetServiceCmd{
				Yes:         true,
				Name:        "svc:web",
				DisplayName: "Web",
				Addrs:       []string{"100.100.1.1,fd7a::1"},
				Comment:     "frontend",
				Ports:       []string{"tcp:443", "tcp:80"},
				Tags:        []string{"tag:web"},
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/vip-services/svc:web",
			checkBody: func(t *testing.T, body *tailscale.Service) {
				t.Helper()
				assert.Equal(t, "svc:web", body.Name)
				assert.Equal(t, "Web", body.DisplayName)
				assert.Equal(t, []string{"100.100.1.1", "fd7a::1"}, body.Addrs)
				assert.Equal(t, "frontend", body.Comment)
				assert.Equal(t, []string{"tcp:443", "tcp:80"}, body.Ports)
				assert.Equal(t, []string{"tag:web"}, body.Tags)
			},
		},
		"invalid address rejected before confirmation": {
			cmd:           &cli.SetServiceCmd{Name: "svc:web", Addrs: []string{"100.100.1.1,not-an-ip"}},
			wantErr:       "invalid --addrs value",
			wantNoRequest: true,
		},
		"zoned address rejected": {
			cmd:           &cli.SetServiceCmd{Name: "svc:web", Addrs: []string{"fe80::1%eth0"}},
			wantErr:       "invalid --addrs value",
			wantNoRequest: true,
		},
		"success minimal": {
			cmd:          &cli.SetServiceCmd{Yes: true, Name: "svc:db", Tags: []string{"tag:db"}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/vip-services/svc:db",
			checkBody: func(t *testing.T, body *tailscale.Service) {
				t.Helper()
				assert.Equal(t, "svc:db", body.Name)
				assert.Empty(t, body.Addrs)
				assert.Equal(t, []string{"tag:db"}, body.Tags)
			},
			checkRawBody: func(t *testing.T, body map[string]any) {
				t.Helper()
				assert.NotContains(t, body, "annotations", "omitted annotations must not be sent")
			},
		},
		"success tags without prefix": {
			cmd:          &cli.SetServiceCmd{Yes: true, Name: "svc:web", Tags: []string{"web,ci"}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/vip-services/svc:web",
			checkBody: func(t *testing.T, body *tailscale.Service) {
				t.Helper()
				assert.Equal(t, []string{"tag:web", "tag:ci"}, body.Tags)
			},
		},
		"success with annotations": {
			cmd: &cli.SetServiceCmd{
				Yes:         true,
				Name:        "svc:web",
				Tags:        []string{"tag:web"},
				Annotations: map[string]string{"owner": "team-a"},
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/vip-services/svc:web",
			checkBody: func(t *testing.T, body *tailscale.Service) {
				t.Helper()
				assert.Equal(t, map[string]string{"owner": "team-a"}, body.Annotations)
			},
			checkRawBody: func(t *testing.T, body map[string]any) {
				t.Helper()
				assert.Equal(t, map[string]any{"owner": "team-a"}, body["annotations"])
			},
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.SetServiceCmd{Yes: false, Name: "svc:web", Tags: []string{"tag:web"}},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetServiceCmd{Yes: true, Name: "svc:bad"},
			responseCode: http.StatusBadRequest,
			responseBody: map[string]any{"message": "invalid service"},
			wantErr:      "set service",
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
			assert.Equal(t, http.MethodPut, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkBody != nil {
				var sent tailscale.Service
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, &sent)
			}

			if tt.checkRawBody != nil {
				var raw map[string]any
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &raw))
				tt.checkRawBody(t, raw)
			}
		})
	}
}

func TestDeleteServiceCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.DeleteServiceCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"success": {
			cmd:          &cli.DeleteServiceCmd{Yes: true, Name: "svc:web"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/vip-services/svc:web",
		},
		"without --yes is refused non-interactively": {
			cmd:           &cli.DeleteServiceCmd{Yes: false, Name: "svc:web"},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.DeleteServiceCmd{Yes: true, Name: "svc:web"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "delete service",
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
