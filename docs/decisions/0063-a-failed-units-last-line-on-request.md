# 0063. Add a failed unit's last journal line to its note only where the hub's file asks

- **Status:** accepted
- **Date:** 2026-12-30
- **Source:** issue #107; [host-sensors.md](../specs/host-sensors.md#failed-units)
- **Amends:** [0060](0060-a-measurement-may-carry-notes.md), which left the journal out

## Context

A failed unit's note is its name and its `Result`. `exit-code` says that a program gave up and
not why; the reason, such as `curl: (22) The requested URL returned error: 504`, is in the
journal of the node, so an operator still logs in to read it.

[0060](0060-a-measurement-may-carry-notes.md) left that line out for three reasons, and each
still holds. Journal text can carry tokens, addresses and paths, and a note is stored on the
hub and delivered to Telegram, a third party. The last line about a failed unit is systemd's
own `Failed with result`, which says nothing new. And reading it costs a call per unit.

## Decision

- **It is a parameter of the `systemd` sensor**, `journal_line`, off by default and set at any
  layer of the hub's file ([0044](0044-a-sensor-takes-its-parameters-from-the-hub.md)). What a
  node's programs write is known to whoever runs the node, so they decide, per class or node.
- **The line is the last one the unit's own processes wrote in the run that failed**, never the
  service manager's about the unit and never one from another run: a unit that fails without
  a word would otherwise be explained by the words of a run that succeeded. The run begins when
  its main process started or, without one, when the unit left its rest, which a restart moves
  to the end of a run. Times are compared on the monotonic clock: seconds of the wall clock
  would let the last words of the run before in. systemd is asked for the failed units again
  once their journals are read, and a unit started since has no line.
- **It joins the unit's note**, after the name and the `Result`, within the bounds of 0060. It
  is cut before they are.
- **It never costs what the note said without it.** A journal that fails or is slow leaves the
  count, the names and the results.
- **Nothing is redacted.** The monitor cannot tell a secret from a word, and a filter that
  catches some would be trusted to catch all.

## Consequences

- A sensor no longer does a fixed amount of work whatever failed: with the parameter on, it
  reads the journal once per named unit, at most 20 times a collection, and lists the failed
  units once more.
- Turning the parameter off takes back nothing already sent
  ([host-sensors.md](../specs/host-sensors.md#the-last-line-a-failed-unit-wrote)).
- A line often holds an address, and Telegram fetches the first one in a message to preview it.
  The channel asks it not to: reading an alert must not call what the alert names.
- A hub older than the parameter refuses a file that names it, as it does any unknown key, so
  the hub is upgraded before the file, and the key leaves the file before a hub is rolled back.
  An older agent ignores it and sends names and results.

## Alternatives

- **On by default** — rejected: an upgrade would send text nobody chose to share to a third
  party.
- **The unit's last journal line, whoever wrote it** — rejected: that is systemd's own.
- **The last line of the unit's processes in any run** — rejected: tried on a unit that wrote
  in one run and failed silently in the next, it returned the words of the first.
- **Finding the run by its invocation id**, instead of or beside the time it began — rejected: journald looks the id up when it reads a line, and a short-lived unit is gone by
  then. On a loaded machine 38 of 150 units that wrote a line and failed had none under their
  id, and all 150 had it since their start. Beside the time, the id caught nothing more: a line
  the journal receives late is one whose id it could not look up.
- **Quoting only what was written before systemd was asked** — rejected: the journal stamps a
  line when it receives it, so the bound could drop the failure's own last words and leave the
  line before them.
- **A note of its own for the line** — rejected: it would spend one of the 20 notes, and
  nothing in a list of notes ties one to the next.
- **Several lines, or the whole tail** — rejected: a note is 128 characters, and the place to
  read a log is the node.
