package cli

import (
	"context"
	"net/http"
	"net/url"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
	"tailscale.com/client/tailscale/v2"
)

var _ tailscale.Auth = (*tailnetOAuth)(nil)

// tailnetOAuth is tailscale.OAuth plus the token request's "tailnet"
// parameter, which the library does not send. Without it the token is issued
// for the client's own tailnet, so a client cannot reach an API-only tailnet
// its tailnet created. Remove it once the library supports the parameter.
type tailnetOAuth struct {
	clientID     string
	clientSecret string
	tailnet      string
}

// HTTPClient implements tailscale.Auth, mirroring tailscale.OAuth.HTTPClient.
func (o *tailnetOAuth) HTTPClient(orig *http.Client, baseURL string) *http.Client {
	cfg := clientcredentials.Config{
		ClientID:       o.clientID,
		ClientSecret:   o.clientSecret,
		TokenURL:       baseURL + "/api/v2/oauth/token",
		EndpointParams: url.Values{"tailnet": {o.tailnet}},
	}

	// context.Background, as in the library: the source refreshes the token
	// after the command's context may be gone.
	source := oauth2.ReuseTokenSource(nil, cfg.TokenSource(context.Background()))

	return &http.Client{
		Transport:     &oauth2.Transport{Base: orig.Transport, Source: source},
		CheckRedirect: orig.CheckRedirect,
		Jar:           orig.Jar,
		Timeout:       orig.Timeout,
	}
}
