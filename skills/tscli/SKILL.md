---
name: tscli
description: "Query and change a Tailscale tailnet with tscli: devices, ACL policy, DNS, keys, users, flow logs. Use whenever a task touches a tailnet's configuration, inventory, or traffic."
---

# tscli

tscli is a CLI for the Tailscale API v2. The CLI documents itself, and this
skill only adds what `--help` cannot carry.

## Discover commands with --help

```bash
tscli --help                       # authentication, command groups
tscli devices --help               # how the subcommands of a group fit together
tscli devices list --help          # one subcommand: arguments, flags, semantics
```

Read the group help before using a group for the first time. It explains
workflows (for example "list, then get by ID"), replace versus merge semantics,
and interactions with other groups.

## Conventions

- **Credentials** come from the environment variables listed in
  `tscli --help`. Refer to them by variable name only, and keep their values
  out of commands, logs, and replies.
- **Output** is JSON on stdout. Logs, confirmation prompts, and errors go to
  stderr.
- **Mutations take `--yes`.** Pass it only when the user intends the change.
- **List setters replace, they do not merge.** Commands such as
  `devices set-tags`, `devices set-subnet-routes`, `dns set-nameservers`, and
  `webhooks update` (subscriptions) replace the whole list: fetch the current
  value, then send the complete new list. `devices set-posture-attribute` sets
  one key and leaves the others. A command's `--help` says which it does.

## Credentials in 1Password

A `TSCLI_*` variable may hold a 1Password secret reference (`op://...`)
instead of a value. tscli reads it with the 1Password CLI (`op`) when a command
that calls the API starts, before any `--yes` check, so `--help` and `skill`
never touch 1Password.

- **Expect one authorization prompt per tscli run** that calls the API. The
  1Password app asks the human to approve it, so the command waits until they
  do. Commands that need no API client do not prompt.
- **Never run `op` yourself**, and never read, print, or export the resolved
  values. Pass the references through unchanged.
- **On a resolution error** (the message contains `resolve TSCLI_...`), show
  the error to the human and ask them to unlock 1Password or sign in
  (`op signin`), then rerun the command. Do not retry in a loop.

## Processing JSON output

Parse the output with `jq` for filters, projections, and counts, and with
`python3` for multi-pass analysis, so every record is examined.

```bash
tscli devices list | jq '[.[] | select(.os == "linux") | {name, nodeId, lastSeen}]'
```

### Large output: write to a file first

Agent harnesses truncate long tool output. Redirect potentially large results
to a file and query the file:

```bash
OUT=$(mktemp)
tscli devices list --all-fields > "$OUT" || exit 1
jq 'length' "$OUT"
```

Check tscli's exit status before reading the file: on failure the file is
empty or, for flow logs, a truncated array that `jq` cannot parse.

Likely to be large: `devices list` (especially with `--all-fields`),
`users list` on big tailnets, and `logging get-network-flow-logs` (always,
even for short windows). Single-object commands such as `devices get`,
`contacts get`, and `tailnet-settings get` are safe to pipe.

## Reference: device fields

`lastSeen` is `null` both while a device is connected to the control plane and
when it has never been online. Check `connectedToControl` to tell them apart.

### Posture attributes

`devices posture-attributes ID` returns an object with `attributes` and
`expiries` at the top level. `--posture-attributes` on `devices list` and
`devices get` nests the same object under `postureAttributes` in each device.
The `attributes` map holds key-value pairs from the Tailscale client and
configured posture integrations:

| Key prefix | Example keys | Value type | Source |
|---|---|---|---|
| `node:` | `node:os`, `node:osVersion`, `node:tsVersion`, `node:tsReleaseTrack`, `node:tsAutoUpdate`, `node:tsStateEncrypted` | string/bool | Client-reported OS and Tailscale metadata |
| `ip:` | `ip:country` | string | GeoIP location, ISO 3166-1 alpha-2 country code |
| `falcon:` | `falcon:ztaScore` | number | CrowdStrike Falcon Zero Trust Assessment score, 0-100 |
| `jamfPro:` | `jamfPro:firewallEnabled`, `jamfPro:fileVaultStatus`, `jamfPro:SIPEnabled`, `jamfPro:remoteManaged`, `jamfPro:supervised` | bool/string | Jamf Pro compliance signals |
| `custom:` | user-defined | string/number/bool | Set with `devices set-posture-attribute` |

```json
"postureAttributes": {
  "attributes": {
    "falcon:ztaScore": 90,
    "ip:country": "US",
    "jamfPro:firewallEnabled": true,
    "jamfPro:fileVaultStatus": "BOOT_ENCRYPTED",
    "node:os": "macos",
    "node:osVersion": "26.4.0",
    "node:tsVersion": "1.96.5",
    "node:tsReleaseTrack": "stable",
    "node:tsAutoUpdate": true,
    "node:tsStateEncrypted": true
  },
  "expiries": null
}
```

## Reference: network flow logs

`logging get-network-flow-logs` returns a JSON array of records. Each record
holds the traffic that one node (`nodeId`) saw during one collection window.

```bash
LOGFILE=$(mktemp)
tscli logging get-network-flow-logs --since 15m > "$LOGFILE" || exit 1
jq 'length' "$LOGFILE"
```

### Records and windows

- A window covers up to about five seconds. A busy node closes a window
  early when its record reaches 256 KiB, so one node can emit several records
  for the same seconds.
- A node emits records only for windows with traffic. A missing record means
  no traffic, a node that does not report (Tailscale before v1.34, or
  `--no-logs-no-support`), or a lost upload. It says nothing about whether a
  node is online. No records at all usually means flow logging is off
  (`networkFlowLoggingOn` in `tscli tailnet-settings get`).
- `--since` and `--until` select records by `logged`, and records arrive
  ordered by it. `logged` trails `end` by seconds, or longer when a node
  uploads late. To report on traffic between two times, query a wider range
  and filter on `start` and `end`. The newest minutes are incomplete, and
  rerunning a range can return more records.

### Record shape

```json
{
  "logged":          "<RFC3339>",      // when the log service received the record
  "nodeId":          "n123456CNTRL",   // reporting node, the nodeId in tscli devices list
  "start":           "<RFC3339>",      // start of window (node clock, may be skewed)
  "end":             "<RFC3339>",      // end of window (node clock)
  "virtualTraffic":  [ /* entry */ ],  // node to node
  "subnetTraffic":   [ /* entry */ ],  // to or from a host behind a subnet router
  "exitTraffic":     [ /* entry */ ],  // to or from the internet through an exit node
  "physicalTraffic": [ /* entry */ ]   // WireGuard packets per peer and path
}
```

Each entry:

```json
{
  "proto":   6,                 // IANA protocol number
  "src":     "100.64.0.1:4567", // IP:port, meaning depends on the array
  "dst":     "100.64.0.2:22",   // IP:port, meaning depends on the array
  "txPkts":  12,                // sent by the reporting node
  "txBytes": 1024,
  "rxPkts":  10,                // received by the reporting node
  "rxBytes": 8192
}
```

- Every empty or zero value is omitted: traffic arrays without entries,
  `proto`, `src`, `dst`, and each counter (a one-way flow has no `rxPkts`
  and `rxBytes`). Read with defaults: `.virtualTraffic[]?`, `(.txBytes // 0)`,
  and `(.src // "")` in jq, `.get("txBytes", 0)` in Python. Test presence with
  `has("src")`.
- Addresses are `IP:port`, with IPv6 in brackets
  (`[fd7a:115c:a1e0::1]:443`). The port is `0` for protocols without ports
  and where the rules below say so. Tailscale IPs lie in `100.64.0.0/10` and
  `fd7a:115c:a1e0::/48`, and a device usually has one of each, so match both
  of its `addresses`.
- `proto`: 1 ICMP, 6 TCP, 17 UDP, 58 ICMPv6, 99 TSMP (messages Tailscale
  itself exchanges between nodes, such as `tailscale ping --tsmp` and ACL
  rejection notices).

### Perspective and mirrors

Every entry is written from the reporting node's perspective: `tx` is what
that node sent, `rx` what it received. `src` and `dst` do not say who opened
the connection: a web server's entry for a client session reads
`src: 100.64.0.2:443, dst: 100.64.0.1:51234`. Tell the initiator by the ports,
a well-known or listening port on one side and an ephemeral port on the
other.

When both ends report, each connection appears twice: once from each end,
with `src` and `dst` swapped and `tx` and `rx` swapped. The other end's entry
is the **mirror**: the peer in `virtualTraffic`, the subnet router in
`subnetTraffic`, the exit node in `exitTraffic`. Adding both counts the
traffic twice, so:

1. Sum each node's entries per connection (`proto`, `src`, `dst`) across all
   of its records.
2. Count one end of each connection: the node you report on, or the client
   for subnet and exit traffic.
3. Use the mirror, with `tx` and `rx` swapped, only when that end's entries
   are missing.

Mirrors never match exactly. Windows and clocks differ between nodes, and a
node counts `rx` only for packets that pass its ACL filter and reach its
operating system. Traffic that Tailscale terminates in its own network stack
has `tx` but no `rx` at that node: Tailscale SSH, `tailscale serve`, Taildrop,
and nodes in userspace-networking mode (common for containers and tsnet
apps). The mirror carries both directions.

Flow logs do not mark denied connections. Traffic the receiver's ACL drops
leaves no entry at the receiver, but the sender still counts its attempt as
`tx` with no `rx`, and a rejected IPv4 TCP connection can add a small proto
99 entry at the receiver, addressed to the sender. An entry with `tx`, no
`rx`, and no mirror also fits a peer that is offline or does not report, so
treat it as a lead, not proof.

Only `nodeId` and `logged` come from the Tailscale service: it verifies
`nodeId` and sets `logged`. Everything else is reported by the node, and a
compromised node can forge it. Compare a node's entries with the mirrors its
peers logged: a mismatch between a trusted node (a production server) and a
less trusted one (a laptop) is a lead for investigation.

### Traffic arrays

**`virtualTraffic`**: traffic between two tailnet nodes. `src` is this node's
Tailscale IP and port, `dst` the peer's.

**`subnetTraffic`**: traffic between a tailnet node and a host inside an
advertised subnet route. The client and the subnet router each log it:

| Reporting node | `src` | `dst` |
|---|---|---|
| Client using the subnet router | Tailscale IP of this node | Host IP in the subnet range |
| Subnet router | Host IP in the subnet range | Tailscale IP of the client |

A client entry and a router entry are the same session when the client's
`src` equals the router's `dst` (same Tailscale IP and ephemeral port).
Entries with equal byte counts but different ports are separate sessions. To
find the router for a host IP, run `tscli devices list --all-fields` and pick
the device whose `enabledRoutes` contains it, ignoring `0.0.0.0/0` and `::/0`
(those mark exit nodes). Several routers can share a route for failover: the
one whose `nodeId` logged the mirror carried the traffic.

**`exitTraffic`**: traffic between a tailnet node and the internet through an
exit node. Entries are anonymized by default: `proto` is absent, ports are
`0`, every address that is not a tailnet node is absent, and each window
sums all of a client's exit traffic into one entry. The client and the exit
node each log it:

| Reporting node | `src` | `dst` | `tx` and `rx` |
|---|---|---|---|
| Client using the exit node | Tailscale IP of this node, port 0 | absent | to and from the internet |
| Exit node | absent | Tailscale IP of the client, port 0 | to and from the client |

With Destination Logging enabled, each connection keeps its own entry with
`proto`, ports, and the internet address, laid out like the subnet table. An
entry can also lack both `src` and `dst` (traffic where neither end is a
tailnet node).

**`physicalTraffic`**: WireGuard packets on the physical network, per peer
and path. `src` is the *remote* peer's Tailscale IP (its first address,
usually IPv4) with port `0`, `proto` is absent, and `dst` is where the
packets went:

- `127.3.3.40:<N>`: relayed through DERP region `N`.
- Any other `IP:port`: a direct path to the peer, or a peer relay forwarding
  to it.

Packet counts per peer roughly match this node's other entries with that
peer, but bytes are encrypted WireGuard messages: each packet grows by 32
bytes plus padding to a multiple of 16. Physical entries without matching
traffic in the other arrays are usually WireGuard handshakes and keepalives.
While a direct path is being confirmed, a packet can go both through DERP and
directly and counts on both. Use physical entries for paths and overhead, and
keep them out of traffic totals.

### Querying

- Everything a node reported: `select(.nodeId == $id)`. This includes the
  traffic it carried as a subnet router or exit node, which a `src` filter on
  its own IP misses.
- What its peers logged about it: entries whose `dst` IP is one of its
  addresses. These are mirrors: use them to fill gaps and cross-check, not to
  add.
- Compare IPs, not string prefixes: strip the port and brackets first.
- Resolve nodes and IPs with `tscli devices list`: match a record's `nodeId`
  to a device's `nodeId` (not `id`), and IPs to its `addresses`. Deleted
  devices, including ephemeral nodes that went offline, no longer resolve.
  Clients from v1.92 also send `srcNode` and `dstNodes` (name, addresses,
  user or tags of each node), but the client library tscli uses drops them.

```bash
# Per-connection totals for one node, summed across its records
jq --arg id "$NODE_ID" '
  [ .[] | select(.nodeId == $id) | .virtualTraffic[]?
    | {proto: (.proto // 0), src: (.src // ""), dst: (.dst // ""),
       tx: (.txBytes // 0), rx: (.rxBytes // 0)} ]
  | group_by([.proto, .src, .dst])
  | map(.[0] + {tx: (map(.tx) | add), rx: (map(.rx) | add)})
  | sort_by(-(.tx + .rx))' "$LOGFILE"

# Entries its peers logged about it, matched on IPv4 and IPv6
ADDRS=$(tscli devices get "$NODE_ID" | jq -c '.addresses')
jq --argjson addrs "$ADDRS" '
  def ip: sub(":[0-9]+$"; "") | ltrimstr("[") | rtrimstr("]");
  [ .[] | .virtualTraffic[]? | select((.dst // "" | ip) | IN($addrs[])) ]' "$LOGFILE"
```
