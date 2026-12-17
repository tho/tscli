# tscli Architecture

tscli is a thin, uniform wrapper around `tailscale.com/client/tailscale/v2`.
Every subcommand maps to one library call, and the library owns URLs, auth
headers, and response decoding. This document records the patterns the code
follows so that new commands fit in without re-deriving them. Day-to-day
rules (help text, prose style, build, commit, and release rules) live in
`AGENTS.md`.

## Command tree

Kong builds the command tree from struct nesting. `internal/cli/cli.go`
declares the root `CLI` struct. Each field tagged `cmd:""` is a group, and
each group struct (`internal/cli/<group>.go`) lists its subcommands the same
way. There is no registration code.

```
CLI
├── global flags: --debug, --log-format, --timeout, --version
├── devices, dns, keys, ... (one <Group>Cmd struct each)
│   └── list, get, set-*, delete, ... (one <Verb><Resource>Cmd struct each)
└── skill (no API access)
    └── show, install, uninstall
```

Default subcommands: `default:"1"` on each group's read-only subcommand
makes a bare group name run it (`tscli devices` runs `devices list`,
`tscli policy-file` runs `policy-file get`, `tscli dns` runs
`dns configuration`).

## Dependency injection

Four values are bound into the Kong context. `options` binds
`context.Context` with `kong.BindFor`, and `CLI.AfterApply` binds the other
three (the client through `BindSingletonProvider`):

| Value | Source | Purpose |
|---|---|---|
| `context.Context` | `cmd/tscli/main.go`, canceled on SIGINT/SIGTERM | passed to every library call |
| `*tailscale.Client` | env vars, see below | the only way to reach the API |
| `io.Writer` | `os.Stdout` | JSON output |
| `*slog.Logger` | `os.Stderr`, text or JSON | logs and success lines |

A `Run` method declares only what it uses, and the signature encodes the
command class:

| Signature | Class |
|---|---|
| `Run(ctx, client, w)` | read-only, writes JSON |
| `Run(ctx, client, w, logger)` | read-only, writes JSON and logs warnings (`devices list`, for devices left out of `--posture-attributes`) |
| `Run(ctx, client, logger)` | mutation with no response body, logs one success line (also the two `validate` commands, which report success the same way) |
| `Run(ctx, client, logger, w)` | mutation that returns a body: logs one success line, then writes JSON |
| `Run(w)` | no API access (`skill show`) |
| `Run(ctx, logger)` | local file change, no API access (`skill install` and `skill uninstall`, no `--yes`) |

Kong calls the client provider only when the selected `Run` method declares
`*tailscale.Client`, so `tscli skill` and `--help` work without any
environment. A missing credential surfaces as a `Run` error (exit 1), not a
parse error.

## Authentication and client

`initTailscaleClient` reads environment variables only, in fixed priority:
`TSCLI_API_KEY`, then `TSCLI_OAUTH_CLIENT_ID` with
`TSCLI_OAUTH_CLIENT_SECRET`, then `TSCLI_OAUTH_CLIENT_ID` with
`TSCLI_IDENTITY_TOKEN` (OIDC workload identity). No config files. The HTTP
client timeout comes from `--timeout` and is unset by default. The client
provider always sets `client.HTTP` so the library does not fall back to its own
1 minute timeout. `TSCLI_TAILNET` sets `client.Tailnet` and, with an OAuth
client secret, the token request's `tailnet` parameter (`tailnetOAuth`). When
it is empty, the library's default, the credential's own tailnet, applies.

## Flags versus arguments

- Positional arguments identify the resource and carry the primary value:
  `devices set-name ID NAME`, `devices set-tags ID TAGS...`,
  `contacts update TYPE EMAIL`, `logging get-logstream LOGTYPE`.
- Flags carry everything optional, modal, or multi-field: `--yes`,
  `--all-fields`, `--filter`, `--etag`, and every create/update request field.
- String lists accept commas, whitespace, or repetition interchangeably, and
  `normalizeStringList` flattens them. Kong itself splits flag values on
  commas. `--filter` opts out with `sep:"none"` because its values may
  contain a comma. Kong never splits positional arguments, so a typed
  positional list such as `set-subnet-routes ROUTES...` is space-separated.
  Map flags split on `;`, not commas (`services --annotations`).
- A replace-style positional list stays required, and a single `''` clears
  it. A forgotten argument under `--yes` must fail, not wipe the list.
- Kong derives flag names from field names, so acronyms need `name:""`
  (`ETag` would become `--e-tag`).
- `list` takes no positional argument, and `get ID` fetches one resource.
  Kong accepts `default:"1"` only on a command without positional arguments,
  so keeping `list` argument-free is what lets a bare group name list.
- Tri-state settings use pointer flags (`*bool`, `*string`, `*int`) so
  "not passed" is distinct from "false". A command whose only flags are
  pointers returns an error without an API call when none is passed, so the
  exit code says that nothing happened.
- `enum:""` tags validate closed sets. An empty entry means "no filter".
- Durations are `time.Duration` flags (`keys create-auth-key --expiry 24h`)
  and converted for the API. `devices set-posture-attribute --expires-at` is
  the exception: it is a `time.Time` flag, which Kong parses as RFC3339.
  `logging get-network-flow-logs --since` and `--until` take either form
  (`TimeSpec`), like `docker logs --since`.

## Input

Only commands that take a JSON document read stdin. Two helpers:

- `readFileOrStdin(path)`: reads `--file` if given, else stdin (also for
  `--file -`). Refuses with an error when stdin is a terminal. Used by
  `policy-file set`, `set-and-get`, `validate`, and `logging set-logstream`
  (which has no `--config`, because its document holds secrets).
- `readConfigInput(config, path)`: inline `--config` JSON first, else
  `readFileOrStdin`. `--config` and `--file` are `xor`. Used by the `dns`
  JSON setters.

Documents are unmarshaled into the library's request type before the
confirmation prompt, so a malformed input fails before the user is asked.
Request types that are written back as a full replacement (`policy-file
set-and-get`, `dns set-configuration`, `logging set-logstream`) decode with
`decodeStrict`, which rejects keys the type does not model instead of
silently dropping them from the live configuration. A strict setter must
still accept its getter's output (`set-logstream` drops the `logType` that
`get-logstream` prints), so test the round trip. `policy-file set` and
`validate` are the exception: they forward the bytes verbatim as HuJSON and
let the server validate. Flag values that need parsing (`--custom-claim-rules`)
are parsed before the prompt for the same reason.

## Output

- stdout receives JSON only, through `OutputJSON` (two-space indent). Pure
  mutations write nothing to stdout. `logging get-network-flow-logs` is the
  one exception in mechanism, not shape: `jsonArrayWriter` streams the array
  element by element in the same layout, so a multi-gigabyte response is never
  held in memory.
- stderr receives `slog` output (text, or JSON with `--log-format=json`, at
  debug level with `--debug`), confirmation prompts, and errors.
- Every library error is wrapped once with a verb phrase, for example
  `fmt.Errorf("delete device: %w", err)`, and Kong prints it and exits 1.
  Parse errors are one `tscli: error:` line on stderr with exit 80. There
  is no usage dump, because Kong's `UsageOnError` writes it to stdout.

## Mutations

Every mutating command embeds `Confirm` (Kong flattens its `Yes` field into
`--yes`) and calls `cmd.confirm` before the API call, after any input has
been decoded. Unless `--yes` is set, `confirm` prompts on stderr and reads
y/N from stdin. When stdin is not a terminal, `confirm` fails with "pass
--yes to confirm in non-interactive mode" instead of hanging. After success the
command logs one `Info` line carrying the resource identifier.

Mutations mirror the API: `set-*` replaces the whole value, `update-*`
merges. The subcommand `Help()` states which applies.

## Validation and normalization

Validation is deliberately thin: the API is the source of truth. tscli
checks only what it needs to build a request:

- Kong tags: `required`, `enum`, `xor`, `default`.
- Custom `kong.TypeMapper`s for `net.IP` and `*net.IPNet` reject bad
  addresses and CIDRs at parse time.
- Local parsing where the API needs a typed value: `--filter key=value`,
  JSON `--custom-claim-rules`, and posture attribute values. Under
  `--type auto` a value is coerced to int, then bool, then string, and
  `--type string|number|bool` forces one representation.

Normalization applied on the way to the API:

- `normalizeTags` adds the `tag:` prefix when missing and lowercases an
  uppercase prefix. Posture attribute keys get `custom:` the same way.
- `normalizeSubscriptions` splits webhook event types and warns about names
  outside `webhookEventTypes` but still sends them, so a server-side addition
  is usable before tscli learns it.
- `--filter` pairs are grouped per key into `tailscale.WithFilter`, and
  `--all-fields` maps to the library's all-fields variants.

## Composite commands

A few commands make more than one library call and merge the results:

- `devices list --posture-attributes` fetches attributes per device through
  an `errgroup` capped at ten concurrent requests and emits a
  `TailscaleDevice` wrapper (embedded `tailscale.Device` plus
  `postureAttributes`).
- `logging get-network-flow-logs` drains the library's streaming callback
  into one JSON array.

## Documentation

The Help text rules in `AGENTS.md` define the three documentation tiers
(`help:""` tag, `Help()` method, `skills/tscli/SKILL.md`) and what goes in
each.

## Reference material

`docs/tailscale-openapi.yaml` is the Tailscale API v2 OpenAPI document,
checked in so command help, enums, and OAuth scope names can be verified
offline against the API contract. Refresh it from the OpenAPI document that
Tailscale publishes with its API reference when the client library is bumped,
and reconcile any enum or scope list the help text repeats. The closed sets
tscli carries by hand are the posture provider `enum` tag in `posture.go`
(the SDK's `PostureIntegrationProvider*` constants), the two spec-only webhook
event names in `webhooks.go`, and the OAuth scope names in `keys.go`.

## Testing and lint

Tests use `NewTestHarness`, a capturing `httptest` server behind a real
`tailscale.Client`, and assert method, path, query, body, and decoded stdout
in table-driven, parallel subtests. `.golangci.yml` enables every linter and
uses `depguard` to forbid `log`, `flag`, `os/exec`, and any `tailscale.com/`
import other than the API client, which enforces the stdout/stderr split and
the no-shell-out rule mechanically. The one exclusion is `onepassword.go`,
which runs `op read` to resolve `op://` credential references.
