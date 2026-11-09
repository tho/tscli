package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tailscale.com/client/tailscale/v2"
)

// TestTailnetOAuthTokenRequest checks that the token request carries the
// tailnet and that the issued token authenticates calls to that tailnet.
func TestTailnetOAuthTokenRequest(t *testing.T) {
	t.Parallel()

	var tokenForm url.Values

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v2/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		tokenForm = r.PostForm

		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"access_token": "child-token",
			"token_type":   "Bearer",
			"expires_in":   3600,
		}))
	})
	mux.HandleFunc("GET /api/v2/tailnet/TChild/devices", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer child-token" {
			http.Error(w, "wrong token", http.StatusUnauthorized)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{"devices":[]}`))
		assert.NoError(t, err)
	})

	svr := httptest.NewServer(mux)
	t.Cleanup(svr.Close)

	baseURL, err := url.Parse(svr.URL)
	require.NoError(t, err)

	client := &tailscale.Client{
		BaseURL: baseURL,
		Tailnet: "TChild",
		Auth:    &tailnetOAuth{clientID: "id", clientSecret: "secret", tailnet: "TChild"},
	}

	devices, err := client.Devices().List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, devices)
	assert.Equal(t, "TChild", tokenForm.Get("tailnet"))
	assert.Equal(t, "client_credentials", tokenForm.Get("grant_type"))
}
