# Spec: Agent

- **Status:** approved
- **Owns:** `cmd/agent` and `internal/agent`: the tick loop, sensor scheduling, delivery
  and configuration application
- **Decisions:** [0002](../decisions/0002-push-not-pull.md),
  [0003](../decisions/0003-sensors-are-modules.md),
  [0007](../decisions/0007-public-repository.md),
  [0010](../decisions/0010-agent-configuration.md),
  [0020](../decisions/0020-agent-reads-its-environment-file.md),
  [0060](../decisions/0060-a-measurement-may-carry-notes.md)

## Purpose

The agent is the only thing running on a node. It ticks, asks each sensor whose interval
has elapsed for measurements, posts them to the hub, and applies whatever configuration
the response carries. The hub runs the same loop for each service node it collects itself,
asking for its configuration on the first tick and collecting on the second, which follows
at once, and reporting in process
([services.md](services.md)). It decides nothing about meaning: no thresholds, no alerts, no
history.

It holds three local values and no more — the hub URL, its node name, and its token — so
that a node is configured once and never edited again
([0010](../decisions/0010-agent-configuration.md)).

## Local configuration

| Value | Source | Default |
|---|---|---|
| hub URL | `--hub`, or `MONITOR_HUB` in the file `--env-file` names | none: a deployment setting |
| node name | `--node`, or `MONITOR_NODE` in that file | none: it must match the name the hub's token belongs to |
| token | `MONITOR_TOKEN`, or that key in that file | none: a secret never lives in a file in the tree |
| bootstrap tick | compiled in | 5m, until the first configuration arrives |

`--version` is answered before any of this is required, so a downloaded binary can be asked
which version it is ([release.md](release.md#the-version-a-binary-reports)).

Anything given explicitly wins over the file: a flag over its key, and `MONITOR_TOKEN` in
the process environment over the file's token. The file is `KEY=VALUE` data the agent reads
and never executes ([0020](../decisions/0020-agent-reads-its-environment-file.md)): a value
may be wrapped in matching quotes to show where it ends, and is taken literally otherwise.
Blank lines and lines opening with `#` are skipped, whitespace around a key and its value is
trimmed, a line ends wherever any system ends one, and the last of two assignments to one key
wins. An unreadable file names the path; a line that is not `KEY=VALUE`, or whose quote is
never closed, names its number and no part of its text; and a key the agent does not know is
ignored.

## Behaviour

One row = one test. Anchors: `spec: agent.md#<heading>`.

### Ticking

| State | Event | Behaviour |
|---|---|---|
| started, no configuration yet | first tick | posts an empty batch with an empty `config_version` and the manifest |
| a sensor whose interval has elapsed | tick | it collects, and its measurements ride this tick's request |
| a sensor whose interval has not elapsed | tick | it is not called |
| a sensor disabled by the configuration | tick | it is not called, whatever its interval |
| no sensor is due | tick | a request with an empty batch — the heartbeat of [0002](../decisions/0002-push-not-pull.md) |
| a sensor returns an error | tick | the error is logged, the other sensors still post |
| a sensor returns measurements and an error — one of the things it reads failed | tick | the error is logged and the measurements post |
| a sensor whose configuration entry names a `node` | tick | each of its measurements posts with that `node` ([site-traffic.md](site-traffic.md#the-file)) |
| a sensor returns a measurement with notes | tick | it posts with those notes, in their order; one with none posts no `notes` |
| a batch kept from earlier ticks holds older values of a series that now reports again | tick | only the series' newest value posts its notes: the hub keeps no other ([0060](../decisions/0060-a-measurement-may-carry-notes.md)) |
| a clock set back while a batch is kept, so a value older than one kept is added after it | tick | the newest by its timestamp posts its notes, as the hub judges newest; the one added last posts none |
| a sensor that does not answer within half the base tick | tick | its collection is abandoned and logged; the tick goes on without it |
| a sensor's interval changes | next tick | it is measured from the sensor's last collection, not from the change |
| the node slept through all or part of a sensor's interval | the first tick that starts once the interval has passed by the clock | it collects: the time asleep counts toward the interval |
| the clock was set forward past a sensor's interval | tick | it collects once early, then keeps its interval |
| the clock was set back to before a sensor's last collection | tick | it collects, rather than staying silent until the clock catches up |

Sensor intervals are measured by the wall clock, because the monotonic clock stands still
while the node sleeps. A clock set back by less than the time since a sensor's last
collection delays that sensor by at most the size of the jump, and by less than one interval.

### Delivering

What the hub did not accept is kept in memory and resent with the next tick, capped at
10 000 measurements — days of disk readings, and a bounded appetite on a laptop that
spends a week off the network. Measurements carry their collection time, so a late batch
lands in the right place in history.

The hub refuses a request body over 1 MiB ([ingest.md](ingest.md#validation)), and a full
buffer of disk readings is about 1.5 MB. A batch that does not fit in one request is posted in
parts, one after another in the same tick, those collected last first. The hub judges a series
by its newest value, and this order puts that value in the first part that carries the series,
so an evaluation between two parts does not take an older reading for the present one. Two
cases escape it: a clock set back while the batch was kept, and a part the hub refused, whose
readings it never gets.

| State | Hub answer | Behaviour |
|---|---|---|
| a batch was sent | 200 | the batch is dropped: it is stored |
| a batch was sent | 4xx | logged and dropped — a rejected shape will not become valid by waiting |
| a batch was sent | 429 | kept, and retried on the next tick |
| a batch was sent | 5xx, timeout or no network | kept, and retried on the next tick |
| a batch too large for one request was collected or kept | 200 to every part | every measurement arrives in the same tick, in as few requests as hold it, none over 1 MiB, those collected last first |
| a batch is being posted in parts | 429, 5xx, timeout or no network for one part | no further part is posted this tick; that part and the unposted ones are kept and retried on the next tick, the accepted ones are not sent again |
| a batch is being posted in parts | another 4xx for one part | that part alone is logged and dropped; the parts after it are still posted this tick |
| a batch holds a measurement too large for a request of its own | 413 to that one | it is posted alone and dropped alone; those collected before and after it arrive in the same tick |
| a batch is being kept | the buffer is full (10 000 measurements) | the oldest are dropped first |
| the agent restarts | — | the buffer is lost: it lives in memory only |

### Applying configuration

| State | Response | Behaviour |
|---|---|---|
| any | body `{}` | the configuration in use is kept |
| any | `config` with a different `config_version` | it replaces the current one wholesale and takes effect from the next tick |
| any | a response field the agent does not know | ignored |
| any | a configuration it cannot parse | the working one is kept and the failure logged |
| a batch is being posted in parts | `config` in the answer to one part | the parts after it name the new `config_version`, so it is delivered once |
| a batch is being posted in parts | a configuration it cannot parse in the answer to one part | the parts after it are posted all the same |
| the configuration changes the base tick | applied | the new tick starts after the current one ends |
| the configuration disables the only sensor | applied | the agent keeps ticking: the heartbeat is the point |
| the configuration no longer enables a sensor that holds something between collections — open logs | applied | the sensor releases it, since nothing calls it any more to notice ([site-traffic.md](site-traffic.md#rotation)) |

## Invariants

- The agent merges nothing: the hub sends a resolved configuration and the agent replaces
  what it holds ([0010](../decisions/0010-agent-configuration.md)).
- Every tick sends a request, whether or not any sensor had something to say, and more than
  one only when its measurements do not fit in one.
- A sensor never blocks the tick: each collection is given half the base tick, and what
  has not answered by then is left behind. A collection stuck in a system call keeps
  running until the kernel answers it, but nothing waits for it.
- The token is never logged, and never leaves the `Authorization` header.
- Measurements carry the collection time, so a delayed batch keeps its own history.

## Edge cases

- **The hub is unreachable for hours**: measurements accumulate up to the buffer cap,
  the oldest going first; the node's silence is the hub's business to detect
  ([evaluation](evaluation.md#node-silence)).
- **A laptop sleeps and wakes**: the first tick may start up to one base tick after waking,
  because the wait between ticks does not count the time asleep; a tick the sleep caught
  midway finishes first, on the time it started with. From there, the sleep row of
  [Ticking](#ticking) holds.
- **The hub answers 403** (the node does not match the token): logged as a configuration
  error, and the agent keeps ticking — the operator fixes the hub, not the node.

## Out of scope

- What the hub does with the measurements → [ingest](ingest.md).
- Where the configuration comes from and how it is resolved → [hub-config](hub-config.md).
- How a sensor reads its values → [disk-sensor](disk-sensor.md), [host-sensors](host-sensors.md).
- Install, service units and updates → stage 3.

## Open questions

None.
