# Spec: Ingest

- **Status:** approved
- **Owns:** `internal/ingest` (hub), the `/api/v1/ingest` contract both binaries implement,
  and `/api/v1/agent/target`, which the agent's installer reads
- **Decisions:** [0002](../decisions/0002-push-not-pull.md),
  [0007](../decisions/0007-public-repository.md),
  [0010](../decisions/0010-agent-configuration.md),
  [0022](../decisions/0022-updates-are-pulled.md),
  [0028](../decisions/0028-agents-follow-a-target-the-hub-serves.md),
  [0033](../decisions/0033-a-subject-is-a-series.md),
  [0034](../decisions/0034-a-series-without-a-sensor-still-ages.md),
  [0045](../decisions/0045-sites-are-a-node-their-hosts-report-for.md),
  [0060](../decisions/0060-a-measurement-may-carry-notes.md),
  [0062](../decisions/0062-a-measurement-a-node-may-not-report-is-dropped-alone.md)

## Purpose

The ingest endpoint receives measurements from agents, stores them, and delivers the
agent's configuration in the response. It is the only channel between a running agent and
the hub, and the hub reports the service nodes it collects itself through the same checks,
in process ([services.md](services.md)). It validates shape, not meaning: whether a value crosses a threshold is the
evaluation engine's business, not ingest's.

Beside it, under `/api/v1/agent/`, the hub answers what a node asks without a running agent:
the version its updater should install ([0022](../decisions/0022-updates-are-pulled.md),
[0028](../decisions/0028-agents-follow-a-target-the-hub-serves.md)). Both authenticate the
same way, and nothing else on the hub accepts a node's token. Everything under that prefix is
authenticated before it is routed, so a path added there later cannot be reached without a
token by forgetting to wrap it.

## Wire format

### Request

```json
POST /api/v1/ingest
Authorization: Bearer <per-node token>

{
  "node": "laptop-a",
  "agent_version": "0.1.0",
  "config_version": "7",
  "ts": "2026-08-28T10:00:00Z",
  "manifest": [
    { "sensor": "disk", "applicable": true },
    { "sensor": "battery", "applicable": false }
  ],
  "measurements": [
    { "metric": "disk.free_bytes", "labels": {"mount": "/", "fs": "apfs", "removable": "false"},
      "sensor": "disk", "value": 123456789 },
    { "metric": "disk.free_pct",   "labels": {"mount": "/", "fs": "apfs", "removable": "false"},
      "sensor": "disk", "value": 34.2, "ts": "2026-08-28T09:55:00Z" },
    { "metric": "systemd.failed_units", "labels": {}, "sensor": "systemd", "value": 1,
      "notes": ["backup-a.service (exit-code)"] }
  ]
}
```

- `node` — must match the node the token belongs to.
- `agent_version` — the version the agent binary reports; the hub keeps the one from the
  node's latest request and shows it on its page.
- `config_version` — the configuration the agent currently holds; empty string on first
  run. Opaque to the agent: it compares for equality, never for order.
- `ts` — request time by the agent's clock, RFC 3339 UTC.
- `manifest` — the sensors this agent build contains and whether each is applicable on
  this machine ([0010](../decisions/0010-agent-configuration.md)). Sent on every request;
  it is a kilobyte or two and statelessness beats saving them. An entry may carry the
  names of the sensor's metrics and their families and the label each family is grouped
  by, which the hub keeps ([metric-names.md](metric-names.md#ingest)), and default
  thresholds for its metrics, which seed a series once and are not kept
  ([thresholds.md](thresholds.md#defaults)); a name, a group label or a default the hub
  cannot use is dropped on its own, never the request.
- `measurements` — may be empty: the base tick is a valid request even when no sensor
  had anything new. A measurement's optional `ts` is its collection time, for sensors
  that collect above the base tick; absent, the request `ts` applies.
- a measurement's `sensor` — optional — names the sensor that produced it. The hub keeps
  that name on the series, and it is what staleness is measured against: three times the
  interval the node resolves for that sensor ([evaluation](evaluation.md#freezing)). A
  measurement that carries none is stored and charted like any other, and its series ages
  by the longest interval among the sensors its node runs
  ([evaluation](evaluation.md#freezing)).
- a measurement's `node` — optional — names the node it belongs to; absent, it is the
  request's. Another node is accepted only as the sites node, for a site the requesting node
  hosts; a measurement for any other is dropped ([site-traffic.md](site-traffic.md#ingest)).
  The sites node is seen when one of its measurements is stored, never by the request itself.
- a measurement's `notes` — optional — are short lines about that one value, such as the
  units a failed-unit count counts. The hub keeps them with the series' newest value only,
  and a newer value replaces them, notes or none
  ([0060](../decisions/0060-a-measurement-may-carry-notes.md)). A note is 1 to 128
  characters — Unicode code points — not made of white space alone, and holds no control,
  format or line-separating character (Unicode Cc, Cf, Zl, Zp); it is kept verbatim, its
  spaces included. Notes the hub cannot use are dropped first, then the first 20 of the rest
  are kept. A note never costs its measurement: what the hub cannot use is dropped and the
  measurement stored without it, since the value is what a threshold works on
  ([notes](#notes)).
- `metric` ids match `[a-z0-9_.]+`, and a `sensor` name matches the same pattern; `value`
  is a finite JSON number; `labels` is a flat string-to-string map.
- Unknown JSON fields are ignored, so an older hub accepts a newer agent's request.

### Response

```json
200 OK
{
  "config_version": "8",
  "config": {
    "base_tick": "5m",
    "filesystems": ["apfs", "ext4", "xfs", "btrfs", "zfs", "ntfs"],
    "skip_mounts": ["/System/Volumes/", "/Library/Developer/CoreSimulator/"],
    "sensors": {
      "disk": { "enabled": true, "interval": "15m" }
    }
  }
}
```

- `config` and `config_version` are present only when the agent's `config_version`
  differs from the hub's; otherwise the body is `{}`.
- The config is the **flat, resolved** result of the layering
  (sensor default → node class → node → sensor): the hub resolves layers, the agent
  applies what it receives and never merges anything.
- A sensor's entry may carry parameters of its own, and `node`, the node its measurements
  belong to ([0044](../decisions/0044-a-sensor-takes-its-parameters-from-the-hub.md),
  [site-traffic.md](site-traffic.md#the-file)): `sites` for `access_log`, `journal_line` for
  `systemd` ([host-sensors.md](host-sensors.md#the-last-line-a-failed-unit-wrote)). One that is
  not set is absent.
- The config carries only what the agent acts on: tick, sensor selection, intervals and
  parameters, filesystem allow-list, and the mount prefixes to skip. Thresholds are not in it — they
  are stored on the hub, entered on its page or seeded from the defaults the manifest
  declares ([0032](../decisions/0032-thresholds-are-set-in-the-interface.md),
  [0052](../decisions/0052-a-sensor-declares-default-thresholds-seeded-once.md)), and the agent acts on none of them.
- Errors: `{ "error": "<english message>" }` with the status codes below.

## Behaviour

One row = one test. Anchors: `spec: ingest.md#<heading>`.

### Authentication

| Request | Response | Side effect |
|---|---|---|
| no `Authorization` header | 401 | nothing stored |
| token unknown to the hub | 401 | nothing stored |
| valid token, `node` ≠ token's node | 403 | nothing stored |
| valid token, matching `node` | proceeds to validation | — |

### Validation

| Request | Response | Side effect |
|---|---|---|
| body is not valid JSON | 400 | nothing stored |
| `node`, `ts` or `measurements` missing | 400 | nothing stored |
| `ts` or a measurement `ts` not RFC 3339 | 400 | nothing stored |
| a measurement missing `metric` or `value`, or `value` not a finite number | 400 | nothing stored |
| `metric` id not matching `[a-z0-9_.]+` | 400 | nothing stored |
| a measurement `sensor` that is not a string, or a string not matching `[a-z0-9_.]+` | 400 | nothing stored |
| a measurement `node` that is not a string, or is empty | 400 | nothing stored |
| body larger than 1 MiB | 413 | nothing stored |
| one invalid measurement in a batch | 400 | **whole request** rejected, nothing stored |

### Storage

| Request | Response | Side effect |
|---|---|---|
| valid request | 200 | all measurements stored but those the node may not report: another node's, unless it is the sites node's for a site the node hosts ([site-traffic.md](site-traffic.md#ingest)); node's last-seen set to hub receipt time; node's agent version replaced by the request's |
| valid request, `measurements` empty | 200 | no measurements stored; the node updated as for any valid request |
| a service node's report in process, `measurements` empty | — | no measurements stored and last-seen left alone, unless the hub has no record of the node yet: then it is recorded as an empty request would be; its agent version, configuration version and manifest are updated either way ([services.md](services.md#the-file-and-the-environment)) |
| measurement with a metric id the hub has never seen | 200 | stored; it is listed and charted like any other series, and has no level until a threshold is set for it or seeded from its sensor's default ([thresholds](thresholds.md#defaults)) |
| measurement carrying `sensor` | 200 | stored, and its series keeps that sensor name, which is what staleness is measured against ([evaluation](evaluation.md#freezing)) |
| a series reported again with a different `sensor` | 200 | stored; the series keeps the newest value's sensor |
| measurement with no `sensor` | 200 | stored and charted as any other; its series is aged by the longest interval among the sensors its node runs ([evaluation](evaluation.md#freezing)) |
| `sensor` naming a sensor the node does not run, or one its `manifest` does not list | 200 | stored: ingest checks the name's shape, never its meaning |
| measurement identical to a stored one (same node, metric, labels, ts to the millisecond) | 200 | duplicate silently skipped |
| `manifest` differs from the stored one | 200 | stored manifest replaced |

### Notes

| Request | Response | Side effect |
|---|---|---|
| a measurement with notes `b.service (exit-code)`, `a.service (timeout)` | 200 | stored; the series' newest value carries those two notes, in that order |
| the series' next value, newer, with no notes | 200 | stored; the series carries no notes: notes never outlive their value |
| a value older than the series' newest, with notes | 200 | stored; the series keeps the newest value's notes |
| a measurement identical to a stored one but for its notes | 200 | skipped as a duplicate; the notes stored first stay |
| the hub restarts | — | the series' newest value still carries its notes |
| `notes` `null` or `[]` | 200 | stored with no notes |
| `notes` that is not a list of strings — `["a.service", 1]` among them | 200 | the measurement stored with no notes |
| a note that is empty or white space alone, or holds a control, format or line-separating character | 200 | that note dropped, the others kept in their order |
| a note of 128 Cyrillic letters (256 bytes), and one of 129 | 200 | the first kept, the second dropped: a character is a code point |
| a note with a space before and after its text | 200 | kept as it came, spaces included |
| two identical notes | 200 | both kept, in their order: the hub never reads what a note says |
| 21 notes | 200 | the first 20 kept |
| 21 notes, the second blank | 200 | the first and the third to the twenty-first kept: unusable notes are dropped before the first 20 are taken |

### Configuration delivery

| Request | Response | Side effect |
|---|---|---|
| `config_version` equals the hub's for this node | 200, body `{}` | — |
| `config_version` differs | 200 with `config` + `config_version` | one log line naming the node, the version it held and the version delivered |
| `config_version` empty or missing (first run) | 200 with `config` + `config_version` | the same log line, with an empty version held |
| node has no node-specific config on the hub | 200, config resolved from sensor defaults and node class | the same log line whenever that config is delivered |

### Limits

| Request | Response | Side effect |
|---|---|---|
| more than 60 requests per minute from one node | 429 | nothing stored |

### The agent's target

```
GET /api/v1/agent/target
Authorization: Bearer <per-node token>

200 OK
Content-Type: text/plain; charset=utf-8

latest
```

The body is the grammar of the hub host's `hub.target`: exactly `latest` or one
`MAJOR.MINOR.PATCH`, and one newline. The hub passes `latest` through unresolved; the
installer resolves it ([installer.md](installer.md#answering-a-follow-run-for-the-agent)).

| Request | Response |
|---|---|
| no `Authorization` header, or a token unknown to the hub, on any path under `/api/v1/agent/`, served or not | 401, a JSON error as ingest's, no `WWW-Authenticate` header — that header is how the installer tells the proxy's refusal from the hub's — and no target |
| a valid token, a path under `/api/v1/agent/` the hub does not serve | 404 |
| a valid token, its node resolving `agent_target` to `latest` | 200, body `latest` and a newline |
| a valid token, its node resolving it to a version | 200, body that version and a newline |
| a valid token, no layer naming one for its node | 204, empty body: the hub names no target |
| a query string, `?node=` another node's name included | ignored: the answer is the token's node's alone |
| a valid token, a method other than `GET` or `HEAD` | 405 |
| any 200 or 204 | `Cache-Control: no-store`: a cached target is a rollback that never arrives |
| any request | nothing is stored: the node's last-seen, agent version and manifest are unchanged, and the request does not count toward ingest's limit |

## Invariants

- Nothing is stored unless the response is 200: a request is atomic. A 200 leaves out only the
  measurements the requesting node may not report, which are dropped so that a host using an
  old configuration still receives its new one ([site-traffic.md](site-traffic.md#ingest)).
- Every 200 from `/api/v1/ingest` advances the node's last-seen, measurements or not —
  arrival of an agent's request is what "the agent is alive" means. A node's updater asking
  for its target says nothing about its agent, and advances nothing. A service node, which
  no agent runs, is seen only when it stores a measurement, and when the hub first records
  it ([services.md](services.md)).
- Re-sending an identical batch (agent retry) changes nothing: ingest is idempotent
  over (node, metric, labels, ts), with `ts` taken to the millisecond.
- A response contains only the requesting node's configuration or target, never another
  node's ([0007](../decisions/0007-public-repository.md)).
- The agent's clock never sets last-seen; silence detection runs on hub receipt time.

## Edge cases

- **Malformed and from the wrong node at once**: shape is checked before ownership, so
  such a request answers 400 rather than 403. The 403 row describes a request that is
  otherwise valid.
- **Sub-millisecond timestamps**: storage keeps `ts` to the millisecond, so two readings
  of one series inside the same millisecond are one reading. Nothing collects that often —
  the finest interval the hub configures is a minute — and a fixed-width timestamp is what
  keeps the stored series sortable and readable.
- **Clock skew**: measurement `ts` is stored as sent; the hub separately records receipt
  time. A skewed agent clock corrupts history placement, never silence detection.
- **Config changed while the agent was offline**: the next request carries the old
  version and the response delivers the new config — within one base tick of the agent
  returning ([0010](../decisions/0010-agent-configuration.md)).
- **A batch over the body cap**: the agent posts it in parts, those collected last first
  ([agent.md](agent.md#delivering)). Each part is a request like any other, stored or refused
  on its own, and counts toward the rate limit.
- **Hub restart**: all state that ingest depends on (tokens, config versions, manifests,
  last-seen) is in storage or the config file, never only in memory.
- **Newer agent, older hub**: unknown request fields are ignored; the agent must likewise
  ignore unknown response fields.
- **A hub older than the target endpoint** answers it `404`, which the installer reports as a
  failed run rather than as "no target": the hub is upgraded first
  ([0022](../decisions/0022-updates-are-pulled.md), point 5), so a `404` is a hub nobody
  upgraded.
- **The target endpoint is a contract with installers newer than the hub.** A node's run asks
  the newest release's installer first, and the hub may be pinned below it, so a later
  installer meets an older hub. The path and its answer therefore change only by adding a path
  beside them under the same prefix.
- **The target endpoint is not rate limited by the hub.** A node asks once an hour, a wrong
  token is refused before anything is resolved, and the proxy limits every source address
  ([nginx-requirements.md](../nginx-requirements.md)).

## Out of scope

- Threshold evaluation, health states, hysteresis → [evaluation](evaluation.md).
- Silence detection beyond recording last-seen → [evaluation](evaluation.md#node-silence).
- Agent-side scheduling, retry and buffering policy → agent spec.
- How sensors collect and label measurements (removable flag, mount discovery) → disk
  sensor spec.
- Editing the configuration → stage 3, [0010](../decisions/0010-agent-configuration.md).

## Open questions

None.
