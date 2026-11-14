# tscli

CLI for the [Tailscale API v2](https://tailscale.com/api).

## Installation

Download the latest release for your platform from the [GitHub releases](https://github.com/tho/tscli/releases) page.

The macOS binaries are not notarized, so macOS refuses to open one downloaded
with a browser. Download with `curl` instead (use `darwin_amd64` on an Intel
Mac):

```shell
curl -fsSLo tscli https://github.com/tho/tscli/releases/latest/download/tscli_darwin_arm64
chmod +x tscli
```

If you already downloaded it with a browser, remove the quarantine flag before
the first run:

```shell
xattr -d com.apple.quarantine ./tscli_darwin_arm64
```

Or install with Go:

```shell
go install github.com/tho/tscli/cmd/tscli@latest
```

## Authentication

Set one of the following:

```shell
# API key
export TSCLI_API_KEY="your-api-key"

# OAuth client credentials
export TSCLI_OAUTH_CLIENT_ID="your-client-id"
export TSCLI_OAUTH_CLIENT_SECRET="your-client-secret"

# Workload identity federation (OIDC)
export TSCLI_OAUTH_CLIENT_ID="your-client-id"
export TSCLI_IDENTITY_TOKEN="your-oidc-identity-token"
```

Commands act on the tailnet that owns the credential. To target an [API-only
tailnet](https://tailscale.com/docs/features/tailnets-api) created by that
tailnet, set its tailnet ID. Only an OAuth client secret with the `all` scope
can reach another tailnet:

```shell
export TSCLI_TAILNET="T1234CNTRL"
```

When several credentials are set, the API key wins, then the OAuth client
secret, then the identity token.

Each of these variables may instead hold a 1Password secret reference, read
with the [1Password CLI](https://developer.1password.com/docs/cli/) (`op`)
when a command that calls the API starts:

```shell
export TSCLI_OAUTH_CLIENT_ID="op://Personal/tscli/client-id"
export TSCLI_OAUTH_CLIENT_SECRET="op://Personal/tscli/client-secret"
```

## Usage

```shell
tscli --help                      # command groups and the environment variables
tscli devices --help              # how a group's subcommands fit together
tscli devices list | jq 'length'  # JSON on stdout, logs on stderr
tscli devices delete n123 --yes   # mutations prompt, --yes skips the prompt
```

## Agent skill

tscli is built to be driven by coding agents from its `--help` output. For
details that do not fit in help text (processing large JSON output, response
formats, how to interpret network flow logs), the binary ships a single skill:

```shell
tscli skill install                          # writes ~/.agents/skills/tscli/SKILL.md
tscli skill install --dir ~/.claude/skills   # or into another skills directory
tscli skill uninstall                        # removes it (takes the same --dir)
```

The same file lives in the repository at [skills/tscli/SKILL.md](skills/tscli/SKILL.md).

## Development

[AGENTS.md](AGENTS.md) covers the build gate and how to add a command.
[docs/architecture.md](docs/architecture.md) records the patterns the code
follows.

## Releasing

1. On an up-to-date `main`, run `make check`.
2. Tag and push: `git tag -a v0.1.0 -m v0.1.0 && git push origin v0.1.0`. The
   release workflow checks that the tag is on `main`, runs `make check`, and
   publishes the GitHub release with GoReleaser.
3. Download a release binary and check that `tscli --version` prints the tag.
