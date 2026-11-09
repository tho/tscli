package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"
)

// TestMain points [os.Stdin] at /dev/null so the confirmation prompt's terminal check is
// deterministically false: a mutating command without --yes must refuse to
// run instead of blocking on a prompt, regardless of how the tests are invoked.
// The file stays open for the life of the process, as stdin would.
func TestMain(m *testing.M) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		panic(err)
	}

	os.Stdin = devNull //nolint:reassign // the whole point: make stdin a non-terminal for every test

	m.Run()
}

// PathResponse holds a per-path override for the test server.
type PathResponse struct {
	Code int
	Body any
}

// TestRequest captures the details of a single HTTP request.
type TestRequest struct {
	Method string
	Path   string
	Query  url.Values
	Header http.Header
	Body   *bytes.Buffer
}

// TestServer is an HTTP handler that captures incoming requests and returns
// pre-configured responses. It mirrors the pattern used by the upstream
// tailscale.com/client/tailscale/v2 test suite.
type TestServer struct {
	t *testing.T

	// mu guards every field below. Commands such as "devices list
	// --posture-attributes" fan out concurrent requests, so ServeHTTP
	// runs on several goroutines at once.
	mu sync.Mutex

	// Captured from the most recent request (kept for backward compatibility).
	Method string
	Path   string
	Query  url.Values
	Body   *bytes.Buffer
	Header http.Header

	// Requests records every request received, in order.
	Requests []TestRequest

	// Configured by each test before calling the client.
	ResponseCode   int
	ResponseBody   any
	ResponseHeader http.Header

	// ResponsesByPath overrides ResponseCode/ResponseBody for matching paths.
	ResponsesByPath map[string]PathResponse
}

// ServeHTTP records the incoming request and writes the configured response.
func (ts *TestServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body := new(bytes.Buffer)
	_, err := io.Copy(body, r.Body)
	assert.NoError(ts.t, err)

	ts.mu.Lock()

	ts.Method = r.Method
	ts.Path = r.URL.Path
	ts.Query = r.URL.Query()
	ts.Header = r.Header
	ts.Body = body

	ts.Requests = append(ts.Requests, TestRequest{
		Method: r.Method,
		Path:   r.URL.Path,
		Query:  r.URL.Query(),
		Header: r.Header,
		Body:   body,
	})

	code := ts.ResponseCode

	respBody := ts.ResponseBody
	if pr, ok := ts.ResponsesByPath[r.URL.Path]; ok {
		code = pr.Code
		respBody = pr.Body
	}

	maps.Copy(w.Header(), ts.ResponseHeader)
	ts.mu.Unlock()

	if code == 0 {
		// A request the test did not configure a response for: name it instead
		// of letting WriteHeader(0) panic into an opaque EOF on the client side.
		ts.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)

		code = http.StatusInternalServerError
	}

	if respBody == nil && code >= http.StatusBadRequest {
		// Mirror the API's error envelope so the SDK returns an APIError rather
		// than a JSON decode error for an empty body.
		respBody = map[string]string{"message": http.StatusText(code)}
	}

	w.WriteHeader(code)

	if respBody != nil {
		switch body := respBody.(type) {
		case []byte:
			_, err := w.Write(body)
			assert.NoError(ts.t, err)
		default:
			assert.NoError(ts.t, json.NewEncoder(w).Encode(body))
		}
	}
}

// RequestPaths returns the path of every request received so far, in order.
func (ts *TestServer) RequestPaths() []string {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	paths := make([]string, 0, len(ts.Requests))
	for _, req := range ts.Requests {
		paths = append(paths, req.Path)
	}

	return paths
}

// NewTestLogger returns a logger that writes one JSON object per line at Info
// level and above into the returned buffer, so a test can assert on the
// success line a mutating command emits.
func NewTestLogger() (*slog.Logger, *bytes.Buffer) {
	buf := new(bytes.Buffer)
	logger := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))

	return logger, buf
}

// LogLines splits captured log output into its non-empty lines.
func LogLines(buf *bytes.Buffer) []string {
	out := strings.TrimRight(buf.String(), "\n")
	if out == "" {
		return nil
	}

	return strings.Split(out, "\n")
}

// NewTestHarness creates a test HTTP server and a real tailscale.Client pointed
// at it. The server is automatically closed when the test finishes.
func NewTestHarness(t *testing.T) (*tailscale.Client, *TestServer) {
	t.Helper()

	ts := &TestServer{
		t:              t,
		ResponseHeader: make(http.Header),
	}

	svr := httptest.NewServer(ts)
	t.Cleanup(svr.Close)

	baseURL, err := url.Parse(svr.URL)
	require.NoError(t, err)

	client := &tailscale.Client{
		BaseURL: baseURL,
		APIKey:  "test-key",
		Tailnet: "example.com",
		HTTP:    svr.Client(),
	}

	return client, ts
}

// writeTempFile writes content to a file under t.TempDir and returns its path,
// for rows that exercise a command's --file input.
func writeTempFile(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "input.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}
