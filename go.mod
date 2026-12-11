module github.com/tho/tscli

go 1.27.5

require (
	github.com/alecthomas/kong v1.17.0
	github.com/stretchr/testify v1.11.1
	golang.org/x/oauth2 v0.38.0
	golang.org/x/sync v0.25.0
	golang.org/x/term v0.48.0
	// TODO: pinned to main for the tailnets list totalCount decode fix (broken in
	// v2.12.0, fixed by https://github.com/tailscale/tailscale-client-go-v2/pull/117).
	// Switch back to the next tagged release once it is out.
	tailscale.com/client/tailscale/v2 v2.12.1-0.20261104170758-f9e92a86ee85
)

require (
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	github.com/tailscale/hujson v0.0.0-20261128205455-cb690bbf4833 // indirect
	golang.org/x/sys v0.50.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)
