package cli_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"

	"github.com/tho/tscli/internal/cli"
)

const noYesErr = "pass --yes"

func TestListDevicesCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd             *cli.ListDevicesCmd
		responseCode    int
		responseBody    any
		responsesByPath map[string]PathResponse
		wantErr         string
		wantNoRequest   bool
		wantPath        string
		wantPaths       []string
		checkQuery      func(t *testing.T, q url.Values)
		checkOutput     func(t *testing.T, out []byte)
		wantLogs        []string
	}{
		"success list": {
			cmd:          &cli.ListDevicesCmd{},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.Device{"devices": {{Name: "d1", NodeID: "n1"}}},
			wantPath:     "/api/v2/tailnet/example.com/devices",
			checkQuery: func(t *testing.T, q url.Values) {
				t.Helper()
				assert.Empty(t, q.Get("fields"))
			},
		},
		"list with all fields": {
			cmd:          &cli.ListDevicesCmd{AllFields: true},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.Device{"devices": {{Name: "d1", NodeID: "n1"}}},
			wantPath:     "/api/v2/tailnet/example.com/devices",
			checkQuery: func(t *testing.T, q url.Values) {
				t.Helper()
				assert.Equal(t, "all", q.Get("fields"))
			},
		},
		"list with filters groups repeated keys": {
			cmd:          &cli.ListDevicesCmd{Filter: []string{"os=linux", "os=windows", "hostname=web-1"}},
			responseCode: http.StatusOK,
			responseBody: map[string][]tailscale.Device{"devices": {}},
			wantPath:     "/api/v2/tailnet/example.com/devices",
			checkQuery: func(t *testing.T, q url.Values) {
				t.Helper()
				assert.Equal(t, []string{"linux", "windows"}, q["os"])
				assert.Equal(t, "web-1", q.Get("hostname"))
			},
		},
		"filter without equals sign": {
			cmd:           &cli.ListDevicesCmd{Filter: []string{"os"}},
			wantErr:       "invalid filter",
			wantNoRequest: true,
		},
		"filter with empty key": {
			cmd:           &cli.ListDevicesCmd{Filter: []string{"=linux"}},
			wantErr:       "invalid filter",
			wantNoRequest: true,
		},
		"filter with empty value": {
			cmd:           &cli.ListDevicesCmd{Filter: []string{"os="}},
			wantErr:       "non-empty value",
			wantNoRequest: true,
		},
		"missing devices key prints an empty array": {
			cmd:          &cli.ListDevicesCmd{},
			responseCode: http.StatusOK,
			responseBody: map[string]any{},
			wantPath:     "/api/v2/tailnet/example.com/devices",
			checkOutput: func(t *testing.T, out []byte) {
				t.Helper()
				assert.JSONEq(t, `[]`, string(out))
			},
		},
		"list with posture attributes": {
			cmd: &cli.ListDevicesCmd{PostureAttributes: true},
			responsesByPath: map[string]PathResponse{
				"/api/v2/tailnet/example.com/devices": {
					Code: http.StatusOK,
					Body: map[string][]tailscale.Device{"devices": {
						{Name: "d1", NodeID: "n1"},
						{Name: "d2", NodeID: "n2"},
					}},
				},
				"/api/v2/device/n1/attributes": {
					Code: http.StatusOK,
					Body: &tailscale.DevicePostureAttributes{Attributes: map[string]any{"custom:os": "linux"}},
				},
				"/api/v2/device/n2/attributes": {
					Code: http.StatusOK,
					Body: &tailscale.DevicePostureAttributes{Attributes: map[string]any{"custom:os": "windows"}},
				},
			},
			wantPaths: []string{
				"/api/v2/tailnet/example.com/devices",
				"/api/v2/device/n1/attributes",
				"/api/v2/device/n2/attributes",
			},
			checkOutput: func(t *testing.T, out []byte) {
				t.Helper()

				var got []cli.TailscaleDevice
				require.NoError(t, json.Unmarshal(out, &got))
				require.Len(t, got, 2)

				assert.Equal(t, "n1", got[0].NodeID)
				require.NotNil(t, got[0].PostureAttributes)
				assert.Equal(t, "linux", got[0].PostureAttributes.Attributes["custom:os"])

				assert.Equal(t, "n2", got[1].NodeID)
				require.NotNil(t, got[1].PostureAttributes)
				assert.Equal(t, "windows", got[1].PostureAttributes.Attributes["custom:os"])
			},
		},
		"device deleted before its posture fetch is left out": {
			cmd: &cli.ListDevicesCmd{PostureAttributes: true},
			responsesByPath: map[string]PathResponse{
				"/api/v2/tailnet/example.com/devices": {
					Code: http.StatusOK,
					Body: map[string][]tailscale.Device{"devices": {
						{Name: "d1", NodeID: "n1"},
						{Name: "gone", NodeID: "n2"},
					}},
				},
				"/api/v2/device/n1/attributes": {
					Code: http.StatusOK,
					Body: &tailscale.DevicePostureAttributes{Attributes: map[string]any{"custom:os": "linux"}},
				},
				"/api/v2/device/n2/attributes": {
					Code: http.StatusNotFound,
					Body: map[string]any{"message": "not found"},
				},
			},
			checkOutput: func(t *testing.T, out []byte) {
				t.Helper()

				var got []cli.TailscaleDevice
				require.NoError(t, json.Unmarshal(out, &got))
				require.Len(t, got, 1)
				assert.Equal(t, "n1", got[0].NodeID)
				require.NotNil(t, got[0].PostureAttributes)
			},
			wantLogs: []string{"level=WARN", "device not found when fetching posture attributes", "nodeId=n2", "name=gone"},
		},
		"list posture attributes api error": {
			cmd: &cli.ListDevicesCmd{PostureAttributes: true},
			responsesByPath: map[string]PathResponse{
				"/api/v2/tailnet/example.com/devices": {
					Code: http.StatusOK,
					Body: map[string][]tailscale.Device{"devices": {{Name: "d1", NodeID: "n1"}}},
				},
				"/api/v2/device/n1/attributes": {
					Code: http.StatusForbidden,
					Body: map[string]any{"message": "forbidden"},
				},
			},
			wantErr: "get posture attributes for device n1",
		},
		"api error": {
			cmd:          &cli.ListDevicesCmd{},
			responseCode: http.StatusUnauthorized,
			responseBody: map[string]any{"message": "unauthorized"},
			wantErr:      "list devices",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody
			server.ResponsesByPath = tt.responsesByPath

			var buf bytes.Buffer

			var logs bytes.Buffer

			err := tt.cmd.Run(t.Context(), client, &buf, slog.New(slog.NewTextHandler(&logs, nil)))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				if tt.wantNoRequest {
					assert.Empty(t, server.Requests)
				}

				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)

			if tt.wantPath != "" {
				assert.Equal(t, tt.wantPath, server.Path)
			}

			if tt.wantPaths != nil {
				assert.ElementsMatch(t, tt.wantPaths, server.RequestPaths())
			}

			if tt.checkQuery != nil {
				tt.checkQuery(t, server.Query)
			}

			if tt.checkOutput != nil {
				tt.checkOutput(t, buf.Bytes())
			}

			assertContainsAll(t, logs.String(), tt.wantLogs)
		})
	}
}

// assertContainsAll checks that s contains every string in wants.
func assertContainsAll(t *testing.T, s string, wants []string) {
	t.Helper()

	for _, want := range wants {
		assert.Contains(t, s, want)
	}
}

func TestGetDeviceCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd             *cli.GetDeviceCmd
		responseCode    int
		responseBody    any
		responsesByPath map[string]PathResponse
		wantErr         string
		wantPath        string
		checkQuery      func(t *testing.T, q url.Values)
		checkOutput     func(t *testing.T, out []byte)
	}{
		"success": {
			cmd:          &cli.GetDeviceCmd{ID: "n1"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Device{Name: "mydevice", NodeID: "n1"},
			wantPath:     "/api/v2/device/n1",
			checkQuery: func(t *testing.T, q url.Values) {
				t.Helper()
				assert.Empty(t, q.Get("fields"))
			},
		},
		"success with all fields": {
			cmd:          &cli.GetDeviceCmd{ID: "n1", AllFields: true},
			responseCode: http.StatusOK,
			responseBody: &tailscale.Device{Name: "mydevice", NodeID: "n1"},
			wantPath:     "/api/v2/device/n1",
			checkQuery: func(t *testing.T, q url.Values) {
				t.Helper()
				assert.Equal(t, "all", q.Get("fields"))
			},
		},
		"success with posture attributes": {
			cmd: &cli.GetDeviceCmd{ID: "n1", PostureAttributes: true},
			responsesByPath: map[string]PathResponse{
				"/api/v2/device/n1": {
					Code: http.StatusOK,
					Body: &tailscale.Device{Name: "mydevice", NodeID: "n1"},
				},
				"/api/v2/device/n1/attributes": {
					Code: http.StatusOK,
					Body: &tailscale.DevicePostureAttributes{Attributes: map[string]any{"custom:os": "linux"}},
				},
			},
			wantPath: "/api/v2/device/n1/attributes",
			checkOutput: func(t *testing.T, out []byte) {
				t.Helper()

				var got cli.TailscaleDevice
				require.NoError(t, json.Unmarshal(out, &got))
				assert.Equal(t, "n1", got.NodeID)
				require.NotNil(t, got.PostureAttributes)
				assert.Equal(t, "linux", got.PostureAttributes.Attributes["custom:os"])
			},
		},
		"posture attributes api error": {
			cmd: &cli.GetDeviceCmd{ID: "n1", PostureAttributes: true},
			responsesByPath: map[string]PathResponse{
				"/api/v2/device/n1": {
					Code: http.StatusOK,
					Body: &tailscale.Device{Name: "mydevice", NodeID: "n1"},
				},
				"/api/v2/device/n1/attributes": {
					Code: http.StatusForbidden,
					Body: map[string]any{"message": "forbidden"},
				},
			},
			wantErr: "get device posture attributes",
		},
		"api error": {
			cmd:          &cli.GetDeviceCmd{ID: "n1"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "get device",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody
			server.ResponsesByPath = tt.responsesByPath

			var buf bytes.Buffer

			err := tt.cmd.Run(t.Context(), client, &buf)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, http.MethodGet, server.Method)
			assert.Equal(t, tt.wantPath, server.Path)

			if tt.checkQuery != nil {
				tt.checkQuery(t, server.Query)
			}

			if tt.checkOutput != nil {
				tt.checkOutput(t, buf.Bytes())
			}
		})
	}
}

// TestListDevicesCmd_PostureFanOutCap checks that --posture-attributes fetches
// attributes concurrently but never with more than postureFetchConcurrency
// (10) requests in flight, and that every device still gets its attributes.
func TestListDevicesCmd_PostureFanOutCap(t *testing.T) {
	t.Parallel()

	const (
		deviceCount    = 25
		concurrencyCap = 10
	)

	devices := make([]tailscale.Device, 0, deviceCount)
	for i := range deviceCount {
		devices = append(devices, tailscale.Device{Name: "d" + strconv.Itoa(i), NodeID: "n" + strconv.Itoa(i)})
	}

	var inFlight, peak atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/tailnet/example.com/devices" {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string][]tailscale.Device{"devices": devices}))

			return
		}

		id, ok := postureAttributesDeviceID(r.URL.Path)
		if !ok {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)

			return
		}

		recordPeak(&peak, inFlight.Add(1))
		time.Sleep(20 * time.Millisecond)
		inFlight.Add(-1)

		assert.NoError(t, json.NewEncoder(w).Encode(&tailscale.DevicePostureAttributes{
			Attributes: map[string]any{"custom:id": id},
		}))
	}))
	t.Cleanup(srv.Close)

	baseURL, err := url.Parse(srv.URL)
	require.NoError(t, err)

	client := &tailscale.Client{
		BaseURL: baseURL,
		APIKey:  "test-key",
		Tailnet: "example.com",
		HTTP:    srv.Client(),
	}

	var buf bytes.Buffer

	cmd := &cli.ListDevicesCmd{PostureAttributes: true}
	require.NoError(t, cmd.Run(t.Context(), client, &buf, slog.New(slog.DiscardHandler)))

	var got []cli.TailscaleDevice
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	require.Len(t, got, deviceCount)

	for i, device := range got {
		wantID := "n" + strconv.Itoa(i)
		assert.Equal(t, wantID, device.NodeID, "output must keep the API's device order")
		require.NotNil(t, device.PostureAttributes, "device %s has no posture attributes", wantID)
		assert.Equal(t, wantID, device.PostureAttributes.Attributes["custom:id"])
	}

	assert.LessOrEqual(t, peak.Load(), int32(concurrencyCap), "fan-out exceeded postureFetchConcurrency")
	assert.GreaterOrEqual(t, peak.Load(), int32(2), "posture attributes were fetched serially")
}

// postureAttributesDeviceID extracts <id> from /api/v2/device/<id>/attributes.
func postureAttributesDeviceID(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/api/v2/device/")
	if !ok {
		return "", false
	}

	id, ok := strings.CutSuffix(rest, "/attributes")
	if !ok || id == "" {
		return "", false
	}

	return id, true
}

// recordPeak raises peak to n if n is the highest value seen so far.
func recordPeak(peak *atomic.Int32, n int32) {
	for {
		old := peak.Load()
		if n <= old || peak.CompareAndSwap(old, n) {
			return
		}
	}
}

func TestDeleteDeviceCmd_Run(t *testing.T) {
	t.Parallel()

	errLogger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.DeleteDeviceCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkLog      func(t *testing.T, lines []string)
	}{
		"success": {
			cmd:          &cli.DeleteDeviceCmd{Yes: true, ID: "n1"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1",
			checkLog: func(t *testing.T, lines []string) {
				t.Helper()
				require.Len(t, lines, 1, "exactly one success line")
				assert.Contains(t, lines[0], `"level":"INFO"`)
				assert.Contains(t, lines[0], `"msg":"device deleted"`)
				assert.Contains(t, lines[0], `"device_id":"n1"`)
			},
		},
		"missing --yes refuses without a request": {
			cmd:           &cli.DeleteDeviceCmd{ID: "n1"},
			wantErr:       noYesErr,
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.DeleteDeviceCmd{Yes: true, ID: "n1"},
			responseCode: http.StatusForbidden,
			wantErr:      "delete device",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode

			logger, logBuf := errLogger, (*bytes.Buffer)(nil)
			if tt.checkLog != nil {
				logger, logBuf = NewTestLogger()
			}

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

			if tt.checkLog != nil {
				tt.checkLog(t, LogLines(logBuf))
			}
		})
	}
}

func TestSetDeviceNameCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetDeviceNameCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"success": {
			cmd:          &cli.SetDeviceNameCmd{Yes: true, ID: "n1", Name: "newname"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/name",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string]string
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, map[string]string{"name": "newname"}, sent)
			},
		},
		"missing --yes refuses without a request": {
			cmd:           &cli.SetDeviceNameCmd{ID: "n1", Name: "newname"},
			wantErr:       noYesErr,
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetDeviceNameCmd{Yes: true, ID: "n1", Name: "x"},
			responseCode: http.StatusBadRequest,
			wantErr:      "set device name",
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

func TestSetDeviceIPv4AddressCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ip := net.ParseIP("192.168.1.10")

	tests := map[string]struct {
		cmd           *cli.SetDeviceIPv4AddressCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"success": {
			cmd:          &cli.SetDeviceIPv4AddressCmd{Yes: true, ID: "n1", IPv4Address: ip},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/ip",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string]string
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, "192.168.1.10", sent["ipv4"])
			},
		},
		"missing --yes refuses without a request": {
			cmd:           &cli.SetDeviceIPv4AddressCmd{ID: "n1", IPv4Address: ip},
			wantErr:       noYesErr,
			wantNoRequest: true,
		},
		"ipv6 address rejected": {
			cmd:           &cli.SetDeviceIPv4AddressCmd{Yes: true, ID: "n1", IPv4Address: net.ParseIP("::1")},
			wantErr:       "not an IPv4 address",
			wantNoRequest: true,
		},
		"ipv6 address is reported before the prompt": {
			cmd:           &cli.SetDeviceIPv4AddressCmd{ID: "n1", IPv4Address: net.ParseIP("::1")},
			wantErr:       "not an IPv4 address",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetDeviceIPv4AddressCmd{Yes: true, ID: "n1", IPv4Address: ip},
			responseCode: http.StatusConflict,
			wantErr:      "set device IPv4 address",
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

func TestSetDeviceKeyCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetDeviceKeyCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"no options is an error": {
			cmd:           &cli.SetDeviceKeyCmd{Yes: true, ID: "n1"},
			wantErr:       "no device key properties specified",
			wantNoRequest: true,
		},
		"missing --yes refuses without a request": {
			cmd:           &cli.SetDeviceKeyCmd{ID: "n1", KeyExpiryDisabled: new(true)},
			wantErr:       noYesErr,
			wantNoRequest: true,
		},
		"success": {
			cmd:          &cli.SetDeviceKeyCmd{Yes: true, ID: "n1", KeyExpiryDisabled: new(true)},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/key",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent tailscale.DeviceKey
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.True(t, sent.KeyExpiryDisabled)
			},
		},
		"success re-enable expiry": {
			cmd:          &cli.SetDeviceKeyCmd{Yes: true, ID: "n1", KeyExpiryDisabled: new(false)},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/key",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent tailscale.DeviceKey
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.False(t, sent.KeyExpiryDisabled)
			},
		},
		"api error": {
			cmd:          &cli.SetDeviceKeyCmd{Yes: true, ID: "n1", KeyExpiryDisabled: new(true)},
			responseCode: http.StatusInternalServerError,
			wantErr:      "set device key",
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

func TestSetDeviceAuthorizedCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetDeviceAuthorizedCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"success true": {
			cmd:          &cli.SetDeviceAuthorizedCmd{Yes: true, ID: "n1", Authorized: "true"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/authorized",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string]bool
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.True(t, sent["authorized"])
			},
		},
		"success false": {
			cmd:          &cli.SetDeviceAuthorizedCmd{Yes: true, ID: "n1", Authorized: "false"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/authorized",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string]bool
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.False(t, sent["authorized"])
			},
		},
		"missing --yes refuses without a request": {
			cmd:           &cli.SetDeviceAuthorizedCmd{ID: "n1", Authorized: "true"},
			wantErr:       noYesErr,
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetDeviceAuthorizedCmd{Yes: true, ID: "n1", Authorized: "true"},
			responseCode: http.StatusForbidden,
			wantErr:      "set device authorized",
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

func TestSetDeviceTagsCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetDeviceTagsCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		wantTags      []string
	}{
		"success": {
			cmd:          &cli.SetDeviceTagsCmd{Yes: true, ID: "n1", Tags: []string{"tag:server"}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/tags",
			wantTags:     []string{"tag:server"},
		},
		"comma-separated tags get the prefix": {
			cmd:          &cli.SetDeviceTagsCmd{Yes: true, ID: "n1", Tags: []string{"server,web"}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/tags",
			wantTags:     []string{"tag:server", "tag:web"},
		},
		"empty argument removes all tags": {
			cmd:          &cli.SetDeviceTagsCmd{Yes: true, ID: "n1", Tags: []string{""}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/tags",
			wantTags:     []string{},
		},
		"prefix case is canonicalized": {
			cmd:          &cli.SetDeviceTagsCmd{Yes: true, ID: "n1", Tags: []string{"Tag:ci"}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/tags",
			wantTags:     []string{"tag:ci"},
		},
		"missing --yes refuses without a request": {
			cmd:           &cli.SetDeviceTagsCmd{ID: "n1", Tags: []string{"tag:server"}},
			wantErr:       noYesErr,
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetDeviceTagsCmd{Yes: true, ID: "n1", Tags: []string{"x"}},
			responseCode: http.StatusBadRequest,
			wantErr:      "set device tags",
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

			var sent map[string][]string
			require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
			assert.Equal(t, tt.wantTags, sent["tags"])
		})
	}
}

func TestDeviceSubnetRoutesCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.DeviceSubnetRoutesCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			cmd:          &cli.DeviceSubnetRoutesCmd{ID: "n1"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.DeviceRoutes{},
			wantPath:     "/api/v2/device/n1/routes",
		},
		"api error": {
			cmd:          &cli.DeviceSubnetRoutesCmd{ID: "n1"},
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "get device subnet routes",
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

func TestSetDeviceSubnetRoutesCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	_, cidr, err := net.ParseCIDR("10.0.0.0/24")
	require.NoError(t, err)

	tests := map[string]struct {
		cmd           *cli.SetDeviceSubnetRoutesCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body []byte)
	}{
		"success": {
			cmd:          &cli.SetDeviceSubnetRoutesCmd{Yes: true, ID: "n1", Routes: []*net.IPNet{cidr}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/routes",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()

				var sent map[string][]string
				require.NoError(t, json.Unmarshal(body, &sent))
				assert.Equal(t, []string{"10.0.0.0/24"}, sent["routes"])
			},
		},
		"empty argument disables all routes": {
			cmd:          &cli.SetDeviceSubnetRoutesCmd{Yes: true, ID: "n1", Routes: []*net.IPNet{nil}},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/routes",
			checkBody: func(t *testing.T, body []byte) {
				t.Helper()
				assert.JSONEq(t, `{"routes":[]}`, string(body))
			},
		},
		"missing --yes refuses without a request": {
			cmd:           &cli.SetDeviceSubnetRoutesCmd{ID: "n1", Routes: []*net.IPNet{cidr}},
			wantErr:       noYesErr,
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetDeviceSubnetRoutesCmd{Yes: true, ID: "n1", Routes: []*net.IPNet{cidr}},
			responseCode: http.StatusConflict,
			wantErr:      "set device subnet routes",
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

// postureAttributeBody mirrors the JSON the SDK sends for a posture attribute
// so tests can assert on the wire types (number versus string, expiry instant).
type postureAttributeBody struct {
	Value   any       `json:"value"`
	Expiry  time.Time `json:"expiry"`
	Comment string    `json:"comment"`
}

func TestDevicePostureAttributesCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd          *cli.DevicePostureAttributesCmd
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
		checkOutput  func(t *testing.T, out []byte)
	}{
		"success": {
			cmd:          &cli.DevicePostureAttributesCmd{ID: "n1"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.DevicePostureAttributes{Attributes: map[string]any{"custom:os": "linux"}},
			wantPath:     "/api/v2/device/n1/attributes",
			checkOutput: func(t *testing.T, out []byte) {
				t.Helper()

				var got tailscale.DevicePostureAttributes
				require.NoError(t, json.Unmarshal(out, &got))
				assert.Equal(t, "linux", got.Attributes["custom:os"])
			},
		},
		"api error": {
			cmd:          &cli.DevicePostureAttributesCmd{ID: "n1"},
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "get device posture attributes",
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

func TestSetDevicePostureAttributeCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.SetDevicePostureAttributeCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		checkBody     func(t *testing.T, body postureAttributeBody)
	}{
		"success with string value": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				Yes: true, ID: "n1", AttributeKey: "custom:env", Value: "prod", Type: "auto",
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/attributes/custom:env",
			checkBody: func(t *testing.T, body postureAttributeBody) {
				t.Helper()
				assert.Equal(t, "prod", body.Value)
			},
		},
		"comment is sent in the body": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				Yes: true, ID: "n1", AttributeKey: "custom:env", Value: "prod", Type: "auto",
				Comment: "set by deploy pipeline",
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/attributes/custom:env",
			checkBody: func(t *testing.T, body postureAttributeBody) {
				t.Helper()
				assert.Equal(t, "set by deploy pipeline", body.Comment)
			},
		},
		"key without prefix gets custom prefix": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				Yes: true, ID: "n1", AttributeKey: "env", Value: "prod", Type: "auto",
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/attributes/custom:env",
		},
		"auto type sends integer as number": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				Yes: true, ID: "n1", AttributeKey: "custom:count", Value: "42", Type: "auto",
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/attributes/custom:count",
			checkBody: func(t *testing.T, body postureAttributeBody) {
				t.Helper()
				assert.InDelta(t, float64(42), body.Value, 0)
			},
		},
		"string type keeps digits as text": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				Yes: true, ID: "n1", AttributeKey: "custom:agent", Value: "007", Type: "string",
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/attributes/custom:agent",
			checkBody: func(t *testing.T, body postureAttributeBody) {
				t.Helper()
				assert.Equal(t, "007", body.Value)
			},
		},
		"expiry is sent as the parsed instant": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				Yes: true, ID: "n1", AttributeKey: "custom:env", Value: "prod", Type: "auto",
				ExpiresAt: time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC),
			},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/attributes/custom:env",
			checkBody: func(t *testing.T, body postureAttributeBody) {
				t.Helper()
				assert.True(t, body.Expiry.Equal(time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC)),
					"expiry %s", body.Expiry)
			},
		},
		"number type rejects non-numeric value": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				Yes: true, ID: "n1", AttributeKey: "custom:count", Value: "abc", Type: "number",
			},
			wantErr:       "invalid number",
			wantNoRequest: true,
		},
		"invalid number is reported before the prompt": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				ID: "n1", AttributeKey: "custom:count", Value: "abc", Type: "number",
			},
			wantErr:       "invalid number",
			wantNoRequest: true,
		},
		"missing --yes refuses without a request": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				ID: "n1", AttributeKey: "custom:env", Value: "prod", Type: "auto",
			},
			wantErr:       noYesErr,
			wantNoRequest: true,
		},
		"api error": {
			cmd: &cli.SetDevicePostureAttributeCmd{
				Yes: true, ID: "n1", AttributeKey: "custom:k", Value: "v", Type: "auto",
			},
			responseCode: http.StatusBadRequest,
			wantErr:      "set device posture attribute",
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
				var sent postureAttributeBody
				require.NoError(t, json.Unmarshal(server.Body.Bytes(), &sent))
				tt.checkBody(t, sent)
			}
		})
	}
}

func TestDeleteDevicePostureAttributeCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	tests := map[string]struct {
		cmd           *cli.DeleteDevicePostureAttributeCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
	}{
		"success": {
			cmd:          &cli.DeleteDevicePostureAttributeCmd{Yes: true, ID: "n1", AttributeKey: "custom:key"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/attributes/custom:key",
		},
		"key without prefix gets custom prefix": {
			cmd:          &cli.DeleteDevicePostureAttributeCmd{Yes: true, ID: "n1", AttributeKey: "key"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/device/n1/attributes/custom:key",
		},
		"missing --yes refuses without a request": {
			cmd:           &cli.DeleteDevicePostureAttributeCmd{ID: "n1", AttributeKey: "custom:key"},
			wantErr:       noYesErr,
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.DeleteDevicePostureAttributeCmd{Yes: true, ID: "n1", AttributeKey: "custom:x"},
			responseCode: http.StatusNotFound,
			wantErr:      "delete device posture attribute",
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
