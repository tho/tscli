# AGENTS.md: tscli Developer Guide

## tscli

CLI for the Tailscale API v2, a thin wrapper around `tailscale.com/client/tailscale/v2`, with Kong for argument parsing. Agents learn it from `--help` alone, and one embedded skill (`tscli skill`) carries what help text cannot. `docs/architecture.md` records the patterns the code follows.

## Policy

- Commits and pushes straight to `main` are allowed.
- Write Conventional Commits: subject at most 72 characters (aim for 50), imperative, no trailing period, then a blank line and a body wrapped at 72 that says why. Use `docs:` and `test:` only for changes users do not see, because `.goreleaser.yaml` drops them from the release changelog.
- Never edit `docs/tailscale-openapi.yaml` by hand. Replace it only with the copy Tailscale publishes, then reconcile the hand-carried lists named in the Reference material section of `docs/architecture.md`.
- To release a version, follow the Releasing section of README.md.

## Where things are

- `cmd/tscli/main.go` holds only signal handling and a call into `internal/cli`. Put all logic in `internal/cli`, one file per command group.
- Kong bindings (context, client, writer, logger) live in `AfterApply` in `internal/cli/cli.go`.
- Before adding or changing a command, read `docs/architecture.md`: Run signatures per command class, input helpers, normalization, test harness.
- `skills/tscli/SKILL.md` is handwritten and embedded with `go:embed`. Edit it directly, there is no generation step.

## Running and verifying

- Run `make check` (lint, test, vulncheck) before pushing. CI and both release paths (the tag-triggered workflow and `make release`) run it too.
- Lint with `make lint`, never plain `golangci-lint run`, which fails with `plugin "callorder" not found`: only the `./custom-gcl` binary that `make lint` builds has the plugin.
- Use `make lint-fix` for autofixes, including the function order `callorder` asks for. Let it do all reordering.
- `make build` is a goreleaser snapshot build: it needs `goreleaser`, fails on an untidy `go.mod` (the `go mod tidy -diff` hook), and puts the binary under `dist/` at a platform-dependent path.
- `make vulncheck` needs network access to fetch govulncheck and its database.
- Command tests build the struct and call `Run`, bypassing Kong. Give each mutation a row without `Yes` that expects `pass --yes` and no request, and cover new struct-tag behavior (`sep`, `enum`, mappers) with a parse test in `cli_internal_test.go`.
- A command change is done when `make test` and `make lint` pass and `tscli <group> --help` reads as a workflow rather than a list of subcommands.

## Conventions that differ from defaults

- Declare dependencies as `Run` parameters (context, client, writer, logger) and let Kong inject them. The client is a provider, so credentials load only for commands that declare it.
- Read auth from environment variables only, never config files. The variables are listed in `tscli --help`.
- Write response bodies as JSON to stdout with `OutputJSON(w, value)` on the bound `io.Writer`, and logs to stderr through the bound `*slog.Logger`. Mutations with no response body take only `logger`.
- Every mutating command embeds `Confirm`, which Kong flattens into `--yes`/`-y`, and calls `cmd.confirm(ctx, ...)` before touching the API. `help_test.go` enforces the flag.
- In `.goreleaser.yaml`, workflows, and Kong options, set only what changes behavior and follow the upstream examples. Solve only problems that have occurred: caching, guards, and workarounds wait for a real failure.

### Help text

- Agents run `tscli --help`, `tscli <group> --help`, and `tscli <group> <subcommand> --help` and act on what they read. Every visible command needs a `help:""` tag and a `Help()` method (`help_test.go` enforces both).
- Give each piece of content one home:
  - `help:""` on a subcommand field: a 3-7 word summary.
  - `help:""` on a flag: its purpose as a phrase, not a bare noun (`help:"Optional note stored with the posture attribute."`, not `help:"Comment."`). Kong already shows a flag's default, so only positional arguments state theirs.
  - `Help()` on a group struct, 2-4 short paragraphs: how the subcommands fit together, the ID to pass around and where to find it, workflows ("raw, edit, validate, set"), replace versus merge, cross-group interactions.
  - `Help()` on a subcommand struct, 1-3 sentences: behavioral detail (replace versus merge, defaults), format expectations (CIDR, comma-separated), constraints (mutually exclusive flags), short enum lists needed to call it.
  - `skills/tscli/SKILL.md`: response schemas, output processing (jq, large output to a file), interpretation rules (flow log traffic arrays, deduplication). It holds only what `--help` cannot carry and sends the agent to `--help` for the rest.
- `Help()` populates Kong's `node.Detail`: format it like a Go doc comment, with `"\n\n"` between paragraphs. Kong wraps it to the terminal width, capped at 80 columns.
- Back every behavioral claim in help text with `docs/tailscale-openapi.yaml` or the client library (https://pkg.go.dev/tailscale.com/client/tailscale/v2), and check it against https://tailscale.com/docs and https://tailscale.com/api.
- Use plain punctuation (a period, comma, colon, or parentheses) in every sentence an agent or user reads: help text, `Help()` bodies, SKILL.md, README, this file. `help_test.go` checks only help text.

## Known pitfalls

- For network flow logs, trust the Tailscale docs and the client library over `docs/tailscale-openapi.yaml`: its `ConnectionCounts` schema and example are wrong (`proto` is a number on the wire, not a string enum).
