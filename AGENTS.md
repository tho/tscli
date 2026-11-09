# AGENTS.md: tscli Developer Guide

tscli is a CLI for the Tailscale API v2, built with Kong for argument parsing.
Agents learn it from `--help` alone. A single embedded skill (`tscli skill`)
carries the reference material that does not fit in help text.

## Build

`make check` (lint, test, vulncheck) is the gate: run it before pushing. CI and
both release paths (the tag-triggered release workflow and `make release`) run
it too. What the `Makefile` does not show:

- `make build` is a goreleaser snapshot build. It needs `goreleaser`, fails on
  an untidy `go.mod` (its `before` hook runs `go mod tidy -diff`), and puts the
  binary under `dist/` at a platform-dependent path.
- `make vulncheck` needs network access to fetch govulncheck and its database.
- `make lint-fix` applies autofixes, including the function order the
  `callorder` plugin asks for. Let it do all reordering.

Releasing a version: follow the Releasing section of README.md.

## Layout

One module, one binary. `cmd/tscli` holds only `main.go` (signal handling,
then a call into `internal/cli`), and `.goreleaser.yaml` builds it. Logic
lives in `internal/cli`, the tscli command tree.

## Design decisions

- **Kong DI**. `Run` methods declare the dependencies they use (context,
  client, writer, logger) and Kong injects them. Bindings live in `AfterApply`
  in `internal/cli/cli.go`. The client is a provider, so credentials load only
  for commands that declare it.
- **No config files**. Auth is environment-variable only. The variables are
  listed in `tscli --help`.
- **JSON to stdout, logs to stderr**. Commands that return a response body write
  JSON with `OutputJSON(w, value)`, where `w` is the bound `io.Writer`. Logs
  use the bound `*slog.Logger`. Pure-mutation commands (set/delete with no
  response body) accept only `logger`.
- **`--yes` for mutations**. Every mutating command embeds `Confirm`, which
  Kong flattens into a `--yes`/`-y` flag, and calls `cmd.confirm(ctx, ...)`
  before touching the API. `confirm` returns at once when `--yes` is set.
  `help_test.go` enforces the flag.
- **Defaults over configuration**. In `.goreleaser.yaml`, workflows, and Kong
  options, set only what changes behavior and follow the upstream examples.
  Solve only problems that have occurred: caching, guards, and workarounds wait
  for a real failure.

## How to add a command

Read `docs/architecture.md` first: it holds the patterns new commands reuse
(Run signatures per command class, input helpers, normalization, test harness).

1. Create `internal/cli/<group>.go` following an existing group:
   `type <Group>Cmd struct` with subcommand fields tagged `` `cmd:""` ``, a
   `Run` signature matching the command class, and `Help()` on the group struct
   and every subcommand struct per [Help System](#help-system).
2. Add the group to the `CLI` struct in `internal/cli/cli.go`.
3. Add a test file alongside: table-driven `map[string]struct{...}` with
   `t.Parallel()`, `NewTestHarness(t)` for a real client against a capturing
   `httptest` server, `require` for errors, `bytes.Buffer` to capture JSON.
   These tests build the struct and call `Run`, bypassing Kong: give each
   mutation a row without `Yes` that expects `pass --yes` and no request, and
   cover new struct-tag behavior (`sep`, `enum`, mappers) with a parse test in
   `cli_internal_test.go`.
4. If the output needs interpretation rules or a response-format reference,
   add a section to `skills/tscli/SKILL.md`.

Done when `make test` and `make lint` pass and `tscli <group> --help` reads as a
workflow rather than a list of subcommands.

## Prose

Every sentence an agent or user reads (help text, `Help()` bodies, SKILL.md,
README, this file) uses plain punctuation: a period, comma, colon, or
parentheses.

## Help System

Agents run `tscli --help`, `tscli <group> --help`, and
`tscli <group> <subcommand> --help` and act on what they read. Every visible
command has a `help:""` tag and a `Help()` method (`help_test.go` enforces
both), and each piece of content has one home:

| Content type | Where it goes |
|---|---|
| 3-7 word command summary | `help:""` tag on the subcommand field |
| Flag purpose, useful on its own | `help:""` tag on the flag field |
| How a group's subcommands fit together: the ID to pass around and where to find it, workflows ("raw, edit, validate, set"), replace versus merge semantics, cross-group interactions | `Help()` on the group struct, 2-4 short paragraphs |
| Behavioral detail (replace versus merge, defaults), format expectations (CIDR, comma-separated), constraints (mutually exclusive flags), short enum lists needed to call the command | `Help()` on the subcommand struct, 1-3 sentences |
| Response schemas, output-processing guidance (jq, large output to a file), interpretation rules (flow log traffic arrays, deduplication) | `skills/tscli/SKILL.md` |

Flag help is a phrase, not a bare noun: `help:"Optional note stored with the
posture attribute."`, not `help:"Comment."`. Kong already shows a flag's
default (`--timeout=1m`), so only positional arguments state theirs.

Back every behavioral claim in help text with `docs/tailscale-openapi.yaml` or
the client library, and check it against the upstream Tailscale docs
(https://tailscale.com/kb and https://tailscale.com/api). For network flow
logs, trust the KB and the client library over the OpenAPI spec: its
`ConnectionCounts` schema and example are wrong (`proto` is a number on the
wire, not a string enum).

`Help()` populates Kong's `node.Detail`, formatted like a Go doc comment:
`"\n\n"` separates paragraphs and text wraps to the terminal width, capped at
80 columns.

`skills/tscli/SKILL.md` is handwritten and embedded with `go:embed`. Edit it
directly, as there is no generation step. It holds only what `--help` cannot
carry and tells the agent to run `--help` for everything else.
