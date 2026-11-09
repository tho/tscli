package cli_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"

	"github.com/tho/tscli/internal/cli"
)

func TestGetPolicyFileCmd_Run(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		responseCode int
		responseBody any
		wantErr      string
		wantPath     string
	}{
		"success": {
			responseCode: http.StatusOK,
			responseBody: &tailscale.ACL{},
			wantPath:     "/api/v2/tailnet/example.com/acl",
		},
		"api error": {
			responseCode: http.StatusForbidden,
			responseBody: map[string]any{"message": "forbidden"},
			wantErr:      "get policy file",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			var buf bytes.Buffer

			err := (&cli.GetPolicyFileCmd{}).Run(t.Context(), client, &buf)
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

func TestGetRawPolicyFileCmd_Run(t *testing.T) {
	t.Parallel()

	hujson := "// comment\n{\"acls\": [{\"action\": \"accept\", \"src\": [\"*\"], \"dst\": [\"*:*\"]},],}\n"

	tests := map[string]struct {
		responseCode int
		responseBody any
		responseETag string
		wantErr      string
		wantPath     string
		checkOutput  func(t *testing.T, out []byte)
	}{
		"success": {
			responseCode: http.StatusOK,
			responseBody: []byte(hujson),
			responseETag: `"v1"`,
			wantPath:     "/api/v2/tailnet/example.com/acl",
			checkOutput: func(t *testing.T, out []byte) {
				t.Helper()

				var got tailscale.RawACL
				require.NoError(t, json.Unmarshal(out, &got))
				// The SDK stores the Etag response header verbatim, quotes included.
				assert.Equal(t, `"v1"`, got.ETag)
				// Byte-for-byte: HuJSON with comments is not valid JSON, so JSONEq cannot parse it.
				assert.Equal(t, hujson, got.HuJSON) //nolint:testifylint // not JSON, see above
			},
		},
		"api error": {
			responseCode: http.StatusNotFound,
			responseBody: map[string]any{"message": "not found"},
			wantErr:      "get raw policy file",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, server := NewTestHarness(t)
			server.ResponseCode = tt.responseCode
			server.ResponseBody = tt.responseBody

			if tt.responseETag != "" {
				server.ResponseHeader.Set("ETag", tt.responseETag)
			}

			var buf bytes.Buffer

			err := (&cli.GetRawPolicyFileCmd{}).Run(t.Context(), client, &buf)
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

func TestSetPolicyFileCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	dir := t.TempDir()
	aclPath := filepath.Join(dir, "acl.json")
	acl := `{"acls":[{"action":"accept","users":["*"],"ports":["*:*"]}]}`
	require.NoError(t, os.WriteFile(aclPath, []byte(acl), 0o600))

	hujsonPath := filepath.Join(dir, "acl.hujson")
	hujson := "// comment\n{\"acls\": [{\"action\": \"accept\", \"src\": [\"*\"], \"dst\": [\"*:*\"]},],}\n"
	require.NoError(t, os.WriteFile(hujsonPath, []byte(hujson), 0o600))

	emptyPath := filepath.Join(dir, "empty.json")
	require.NoError(t, os.WriteFile(emptyPath, []byte(" \n\t\n"), 0o600))

	tests := map[string]struct {
		cmd           *cli.SetPolicyFileCmd
		responseCode  int
		wantErr       string
		wantNoRequest bool
		wantPath      string
		wantBody      string
		wantIfMatch   string
	}{
		"success json": {
			cmd:          &cli.SetPolicyFileCmd{Yes: true, File: aclPath},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/acl",
			wantBody:     acl,
		},
		"success hujson": {
			cmd:          &cli.SetPolicyFileCmd{Yes: true, File: hujsonPath},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/acl",
			wantBody:     hujson,
		},
		"etag is sent as a quoted If-Match header": {
			cmd:          &cli.SetPolicyFileCmd{Yes: true, File: aclPath, ETag: "abc123"},
			responseCode: http.StatusOK,
			wantPath:     "/api/v2/tailnet/example.com/acl",
			wantBody:     acl,
			wantIfMatch:  `"abc123"`,
		},
		"blank file is rejected without a request": {
			cmd:           &cli.SetPolicyFileCmd{Yes: true, File: emptyPath},
			wantErr:       "empty input from",
			wantNoRequest: true,
		},
		"empty stdin is rejected without a request": {
			cmd:           &cli.SetPolicyFileCmd{Yes: true},
			wantErr:       "empty input from stdin",
			wantNoRequest: true,
		},
		"--file - reads stdin": {
			cmd:           &cli.SetPolicyFileCmd{Yes: true, File: "-"},
			wantErr:       "empty input from stdin",
			wantNoRequest: true,
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.SetPolicyFileCmd{File: aclPath},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetPolicyFileCmd{Yes: true, File: aclPath},
			responseCode: http.StatusConflict,
			wantErr:      "set policy file",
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
			assert.Equal(t, "application/hujson", server.Header.Get("Content-Type"))
			assert.Equal(t, tt.wantBody, server.Body.String())

			if tt.wantIfMatch != "" {
				assert.Equal(t, tt.wantIfMatch, server.Header.Get("If-Match"))
			} else {
				assert.Empty(t, server.Header.Values("If-Match"), "If-Match must be absent without --etag")
			}
		})
	}
}

func TestSetAndGetPolicyFileCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	dir := t.TempDir()
	aclPath := filepath.Join(dir, "acl.json")
	acl := `{"acls":[{"action":"accept","users":["*"],"ports":["*:*"]}]}`
	require.NoError(t, os.WriteFile(aclPath, []byte(acl), 0o600))

	hujsonPath := filepath.Join(dir, "acl.hujson")
	hujson := "// comment\n{\"acls\": [{\"action\": \"accept\", \"src\": [\"*\"], \"dst\": [\"*:*\"]},],}\n"
	require.NoError(t, os.WriteFile(hujsonPath, []byte(hujson), 0o600))

	unknownKeyPath := filepath.Join(dir, "unknown.json")
	require.NoError(t, os.WriteFile(unknownKeyPath, []byte(`{"acls":[],"sshTests":[]}`), 0o600))

	tests := map[string]struct {
		cmd           *cli.SetAndGetPolicyFileCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		wantIfMatch   string
	}{
		"success": {
			cmd:          &cli.SetAndGetPolicyFileCmd{Yes: true, File: aclPath},
			responseCode: http.StatusOK,
			responseBody: &tailscale.ACL{},
			wantPath:     "/api/v2/tailnet/example.com/acl",
		},
		"etag is sent as a quoted If-Match header": {
			cmd:          &cli.SetAndGetPolicyFileCmd{Yes: true, File: aclPath, ETag: "abc123"},
			responseCode: http.StatusOK,
			responseBody: &tailscale.ACL{},
			wantPath:     "/api/v2/tailnet/example.com/acl",
			wantIfMatch:  `"abc123"`,
		},
		"hujson is rejected without a request": {
			cmd:           &cli.SetAndGetPolicyFileCmd{Yes: true, File: hujsonPath},
			wantErr:       "parse policy file as JSON",
			wantNoRequest: true,
		},
		"empty stdin is rejected without a request": {
			cmd:           &cli.SetAndGetPolicyFileCmd{Yes: true},
			wantErr:       "empty input from stdin",
			wantNoRequest: true,
		},
		"unknown top-level key is rejected without a request": {
			cmd:           &cli.SetAndGetPolicyFileCmd{Yes: true, File: unknownKeyPath},
			wantErr:       `unknown field "sshTests"`,
			wantNoRequest: true,
		},
		"missing --yes is refused without a request": {
			cmd:           &cli.SetAndGetPolicyFileCmd{File: aclPath},
			wantErr:       "pass --yes",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.SetAndGetPolicyFileCmd{Yes: true, File: aclPath},
			responseCode: http.StatusPreconditionFailed,
			responseBody: map[string]any{"message": "conflict"},
			wantErr:      "set and get policy file",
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

			if tt.wantIfMatch != "" {
				assert.Equal(t, tt.wantIfMatch, server.Header.Get("If-Match"))
			} else {
				assert.Empty(t, server.Header.Values("If-Match"), "If-Match must be absent without --etag")
			}
		})
	}
}

func TestValidatePolicyFileCmd_Run(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	dir := t.TempDir()
	aclPath := filepath.Join(dir, "acl.json")
	acl := `{"acls":[{"action":"accept","users":["*"],"ports":["*:*"]}]}`
	require.NoError(t, os.WriteFile(aclPath, []byte(acl), 0o600))

	hujsonPath := filepath.Join(dir, "acl.hujson")
	hujson := "// comment\n{\"acls\": [{\"action\": \"accept\", \"src\": [\"*\"], \"dst\": [\"*:*\"]},],}\n"
	require.NoError(t, os.WriteFile(hujsonPath, []byte(hujson), 0o600))

	tests := map[string]struct {
		cmd           *cli.ValidatePolicyFileCmd
		responseCode  int
		responseBody  any
		wantErr       string
		wantNoRequest bool
		wantPath      string
		wantBody      string
	}{
		"success json": {
			cmd:          &cli.ValidatePolicyFileCmd{File: aclPath},
			responseCode: http.StatusOK,
			responseBody: map[string]any{"message": ""},
			wantPath:     "/api/v2/tailnet/example.com/acl/validate",
			wantBody:     acl,
		},
		"success hujson": {
			cmd:          &cli.ValidatePolicyFileCmd{File: hujsonPath},
			responseCode: http.StatusOK,
			responseBody: map[string]any{"message": ""},
			wantPath:     "/api/v2/tailnet/example.com/acl/validate",
			wantBody:     hujson,
		},
		"empty stdin is rejected without a request": {
			cmd:           &cli.ValidatePolicyFileCmd{},
			wantErr:       "empty input from stdin",
			wantNoRequest: true,
		},
		"api error": {
			cmd:          &cli.ValidatePolicyFileCmd{File: aclPath},
			responseCode: http.StatusBadRequest,
			responseBody: map[string]any{"message": "invalid"},
			wantErr:      "validate policy file",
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
			assert.Equal(t, "application/hujson", server.Header.Get("Content-Type"))
			assert.Equal(t, tt.wantBody, server.Body.String())
		})
	}
}
