# Spec: Host sensors

- **Status:** approved
- **Owns:** `internal/sensor/load`, `internal/sensor/memory`, `internal/sensor/uptime`,
  `internal/sensor/systemd` (agent): what each reads, and the metric ids it reports
- **Decisions:** [0003](../decisions/0003-sensors-are-modules.md),
  [0010](../decisions/0010-agent-configuration.md),
  [0033](../decisions/0033-a-subject-is-a-series.md),
  [0044](../decisions/0044-a-sensor-takes-its-parameters-from-the-hub.md),
  [0060](../decisions/0060-a-measurement-may-carry-notes.md),
  [0063](../decisions/0063-a-failed-units-last-line-on-request.md)

## Purpose

Four sensors that read the state of the machine itself, alongside the
[disk sensor](disk-sensor.md): how busy it is, how much memory it has left, how long since
it booted, and whether any service failed. Like every sensor, they decide nothing: the
series they produce have no level until someone sets one on the series' page
([thresholds.md](thresholds.md)).

What runs where, and how often, is the hub's configuration; the compiled-in profiles and
intervals that run them are [hub-config.md](hub-config.md)'s. One takes a parameter:
`systemd`'s [`journal_line`](#the-last-line-a-failed-unit-wrote).

## Measurements

No metric carries a label: each is one series per node. The unit is the one the id declares
([history.md](history.md#wire-format)).

| Sensor | Metric | Value |
|---|---|---|
| `load` | `load.avg_1m`, `load.avg_5m`, `load.avg_15m` | the system's load averages, as `uptime` prints them, rounded to two decimals |
| `memory` | `memory.available_pct` | the share of memory the system itself reports as available, rounded to two decimals |
| `memory` | `memory.available_bytes` | that share of the total memory the system reports, in whole bytes |
| `uptime` | `uptime.boot_seconds` | whole seconds from the boot time the system reports to the agent's clock, truncated |
| `systemd` | `systemd.failed_units` | the number of units the system manager holds in the `failed` state — what `systemctl --failed` lists — with a note per failed unit, at most 20 |

**Available memory is the system's own figure, never a formula of ours.** Free memory alone
reads near zero on any machine that has been up an hour, because both systems fill idle
memory with cache they give back on demand; what is available instead of free is a judgement,
and the operating system is the one that makes it:

| Platform | Share available | Total memory |
|---|---|---|
| Linux | `MemAvailable` ÷ `MemTotal`, from `/proc/meminfo` | `MemTotal` — what the kernel manages, a little under the installed memory |
| macOS | `kern.memorystatus_level`, the free percentage the kernel's memory-pressure decisions and `memory_pressure` use | `hw.memsize`, the installed memory |

On macOS the kernel answers a percentage only, so the byte figure is derived from it; on
Linux the percentage is derived from the bytes. Activity Monitor's "memory used" is not
used: it rests on app memory, which no public interface reports, and on a machine with a
full compressor it reads a fraction of what the kernel considers free.

**Failed units are a count, and the units are its notes.** A count is one series that a
threshold of `above 0` turns into an alert. One series per unit would leave every unit that
ever failed as a row of its own. Which units the count counts is carried as notes on its value
([0060](../decisions/0060-a-measurement-may-carry-notes.md)). Each note is a unit's name and,
in parentheses, the `Result` systemd gives it, both verbatim: `backup-a.service (exit-code)`.
A unit whose `Result` is absent or empty is named alone. The notes are ordered by unit name,
byte by byte, and are at most the 20 a measurement keeps ([ingest](ingest.md#notes)); a name
too long for a note's 128 characters is cut to fit and ends in `…`, its result kept. The
units are read only when the count is above zero, from systemd's list of failed units and
their `Result` and start times (`systemctl list-units --state=failed`, `systemctl show`). Only the
system manager is counted, never a user's `systemd --user` instance.

### The last line a failed unit wrote

`Result` says how a unit ended and not why. With `journal_line: true` in the `systemd` entry of
the hub's file, each named unit's note goes on with the last line its own processes wrote to
the journal in the run that failed ([0063](../decisions/0063-a-failed-units-last-line-on-request.md)):
`backup-a.service (exit-code): curl: (22) The requested URL returned error: 504`.

```yaml
nodes:
  server-b:
    class: server
    token_env: MONITOR_TOKEN_SERVER_B
    sensors:
      systemd: { journal_line: true }
```

**It is off unless the file says so**, and nothing is redacted: turn it on only where what the
units write, tokens and addresses included, may be stored on the hub and sent to its channels.
For a `user@` unit that is whatever any program of that user writes.
Turning it off stops new lines. The ones already sent stay: with the newest value until the
sensor next reports, and with an event for good.

The run that failed is the unit's last one. A `Result` of `resources` or `start-limit-hit` says
that systemd did not start it at all, so no run failed and the note has no line. What the
service manager logs about a unit, such as `Failed with result 'exit-code'`, is not the unit's;
that its program could not be executed is, since the unit's own process says so. The line is
shown as text: colour codes are taken out, and every run of white space, control, format and
line-separating characters becomes one space, since the hub would drop the whole note for one
of them ([ingest](ingest.md#notes)). The name and the `Result` keep their place in the note's 128
characters, and the line is cut to what they leave. Reading the journal takes at most half of
the time the collection has left, so a slow one costs lines and never the count.

## Behaviour

One row = one test. Anchors: `spec: host-sensors.md#<heading>`.

### Load

| Machine state | Collected |
|---|---|
| the system reports load averages of 0.5, 1.25 and 2.125 | `load.avg_1m` 0.5, `load.avg_5m` 1.25, `load.avg_15m` 2.13 |
| the load averages cannot be read | no measurements and an error the agent logs |

### Memory

| Machine state | Collected |
|---|---|
| Linux reporting `MemTotal` 8 000 000 kB and `MemAvailable` 2 000 000 kB | `memory.available_bytes` 2 048 000 000, `memory.available_pct` 25 |
| Linux without `MemAvailable` (a kernel older than 3.14) | no measurements and an error the agent logs: an estimate of our own would disagree with the system |
| macOS reporting a free level of 50 on 16 GiB installed | `memory.available_pct` 50, `memory.available_bytes` 8 589 934 592 |
| the figures cannot be read | no measurements and an error the agent logs |

### Uptime

| Machine state | Collected |
|---|---|
| booted 3 days, 2 hours and 0.9 s before the agent's clock | `uptime.boot_seconds` 266 400 |
| booted again since the last collection, 10 minutes before the agent's clock | `uptime.boot_seconds` 600: the value counts from the new boot |
| the boot time is later than the agent's clock — a clock set back | no measurements and an error the agent logs: a negative uptime is not a reading |
| the boot time cannot be read | no measurements and an error the agent logs |

### Failed units

| Machine state | Collected |
|---|---|
| no unit failed | `systemd.failed_units` 0 with no notes, so a threshold has something to leave its level on |
| three units failed | `systemd.failed_units` 3 |
| `b.service` failed with `Result` `exit-code` and `a.timer` with `Result` `resources` | notes `a.timer (resources)`, `b.service (exit-code)`: by name |
| `a.service` and `B.service` failed | `B.service` first: names are ordered byte by byte |
| a failed unit whose `Result` is absent or empty | its note is its name alone |
| the failed unit `-.mount`, the root mount, with `Result` `exit-code` | the note `-.mount (exit-code)` |
| systemd reports the units' `Result` in another order than it listed them | the same notes, by name |
| 25 units failed | `systemd.failed_units` 25 with the notes of the first 20 by name |
| a failed unit whose name with its `Result` passes 128 characters | its name cut so that the note is 128 characters, ending in `…`, then ` (exit-code)` |
| systemd counts one failed unit, then lists none | `systemd.failed_units` 1 with no notes, and no error |
| systemd counts failed units, then the list or the results fail or print what cannot be read | `systemd.failed_units` with no notes, and an error the agent logs: the count stands without them |
| systemd does not answer, for the count, the list or the results, before the collection is cancelled | no measurements and an error the agent logs |
| three units failed, and `journal_line` is not set, or is `false` | their notes are names and results, whatever the units wrote |
| the machine was not booted with systemd, and the sensor is enabled for it anyway | no measurements and no error: a sensor the configuration runs where it cannot apply stays quiet |

With `journal_line: true`, `a.service` having failed with `Result` `exit-code`:

| Machine state | Its note |
|---|---|
| the last line it wrote is `error 504`, and systemd's `Failed with result 'exit-code'` came after it | `a.service (exit-code): error 504` |
| its `Result` is absent or empty, and its last line is `error 504` | `a.service: error 504` |
| it wrote nothing in the run that failed, and `done` in the run before | `a.service (exit-code)` |
| it is started again after systemd gave its `Result`, while the journals are being read, whether it then runs or fails | `a.service (exit-code)`: what was read may be the new run's |
| its `ExecStartPre=` wrote `ready`, and its main process failed without a word | `a.service (exit-code)` |
| systemd restarted it until its start limit, and each time it wrote `error 504` and died two seconds later | `a.service (exit-code): error 504` |
| it wrote `done` in a run that succeeded, and its next start failed with `Result` `resources` or `start-limit-hit` | `a.service (resources)` or `a.service (start-limit-hit)` |
| systemd gives no time it started at | `a.service (exit-code)` |
| its last line is `error` in red, a tab, then `504` | `a.service (exit-code): error 504` |
| its last line is a progress bar drawn over itself, `10%`, `90%`, then `error 504` | `a.service (exit-code): error 504` |
| its last entry is blank, or colour codes alone, and `error 504` came before it | `a.service (exit-code): error 504` |
| its last entry is one text of several lines, the first `error 504` | `a.service (exit-code): error 504` |
| its last line is over 4 096 bytes, which `journalctl` leaves out | `a.service (exit-code)`: an earlier line would pass for the last |
| the note would pass 128 characters | the line cut so that the note is 128 characters, ending in `…` |
| its name and `Result` leave fewer than 10 of the note's 128 characters for the line | they are the note, without the line |
| 25 units failed | the first 20 by name, each with its line |
| systemd does not say in time whether the units were started again | `a.service (exit-code)`, and an error the agent logs |
| the journal cannot be read, or does not answer in time | `a.service (exit-code)`, and an error the agent logs: the count, the names and the results stand; units named before it keep their lines, and those after it have none |

### Applicability

| Machine | Manifest entry |
|---|---|
| any supported platform | `load`, `memory` and `uptime`, applicable |
| Linux booted with systemd — `/run/systemd/system` is a directory, as `sd_booted` tests | `systemd`, applicable |
| macOS, or Linux without systemd | `systemd`, not applicable |

## Invariants

- Collection is read-only and cheap: no process tree walked, nothing done per unit or per
  process. Naming the failed units costs a fixed number of reads, however many failed. The one
  exception is asked for: with `journal_line`, one read of the journal per named unit, at most
  20, and the list of failed units once more.
- No sensor holds state between collections; each reports what the system says now.
- A sensor that cannot read its value returns an error and no measurements, never a zero:
  a zero is a reading, and `0` failed units or `0` bytes available would be a false one.
- Every measurement names the sensor that produced it, so its series ages by that sensor's
  interval ([0033](../decisions/0033-a-subject-is-a-series.md)).
- No sensor needs cgo: the darwin halves read `sysctl`, so the one cgo file stays the disk
  sensor's ([0014](../decisions/0014-macos-available-space.md)).

## Edge cases

- **An agent too old to contain a sensor** is delivered it anyway and runs nothing for it;
  the node's series simply do not appear until the agent updates itself
  ([0028](../decisions/0028-agents-follow-a-target-the-hub-serves.md)).
- **A reboot** shows as a drop in `uptime.boot_seconds` between two points; an `uptime.boot_seconds below 1800`
  threshold turns it into an alert that clears itself once the machine has been up long
  enough.
- **Load averages are not comparable between machines**: 4 is idle on sixteen cores and
  saturation on one. That is why the value is set per series on its page rather than
  shipped as a default.
- **A laptop that sleeps** does not count sleep as load: the averages freeze, so the first
  reading after wake carries the load from before sleep. Its uptime keeps counting through
  sleep on both systems: uptime measures since boot, not since wake.
- **In a container** the sensors report what the container's `/proc` shows — host-wide
  unless something like lxcfs virtualises it — and a systemd inside a system container
  counts the container's units. The monitor does not correct for either.
- **A count that differs from its number of notes** means the list was cut at 20, that units
  failed or recovered between the count and the list, or — with an error logged — that the
  units could not be read. Each is what systemd said when it was asked, and the next
  collection reads both again.
- **A unit that fails while the count stays where it was** — one recovering as another fails
  — changes the notes and not the value, so it moves no level and sends no message: the
  threshold judges the count ([evaluation](evaluation.md#persistence-and-restart)). The page
  shows the new names at once.
- **A failed unit with no line under `journal_line`**, beyond the rows above, ended in ten blank
  entries, wrote where this journal does not reach — to a file, or to a journal namespace of
  its own — or was gone before the journal could tell whose the line was, as a process that
  fails at once now and then is. A timer runs no process, so it never has one.
- **The last line is not always the reason**: a program may report an error and then say
  goodbye, as `mount` does by pointing at `dmesg`, and journald drops what a unit writes past
  its rate limit. It is the last thing the journal holds from the unit, no more.
- **A unit restarted until its start limit whose `ExecStartPre=` is what fails** may have no
  line: systemd then gives no time for the last attempt but that of its end.
- **A unit restarted at once, with `RestartSec=0`, on a machine short of processor time** may
  show the last words of the run before when its last run said nothing: the journal received
  them after that run had begun. At systemd's own pause of 100 ms it was not seen.
- **The two platforms' memory percentages are not the same judgement**: each is its own
  system's answer, and a threshold set on one machine's series says nothing about another's.

## Out of scope

- Backups → Time Machine's are [timemachine-sensor.md](timemachine-sensor.md)'s; a job's
  are [backup-sensor.md](backup-sensor.md)'s.
- Per-process CPU or memory, swap, temperatures, network — later sensors, not these.
- Restarting a failed unit: the monitor observes, it does not operate.
- More of a unit's journal than its last line: a log is read on the node.
- Normalising load by core count: a derived series belongs to the semantic engine, not to a
  sensor.

## Open questions

None.
