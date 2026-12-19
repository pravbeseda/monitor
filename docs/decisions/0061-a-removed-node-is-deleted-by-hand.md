# 0061. Delete a removed node's history only when a reader asks

- **Status:** accepted
- **Date:** 2026-12-19
- **Source:** [node-removal.md](../specs/node-removal.md); a decommissioned server that
  stayed under "All series" after the file had dropped it
- **Amends:** [0031](0031-a-table-of-series.md) — a series keeps its row until its node is
  deleted, not for ever; [0052](0052-a-sensor-declares-default-thresholds-seeded-once.md) —
  a series is seeded once until its node is deleted

## Context

Taking a node out of the hub's file stops it being judged and refuses its agent, and nothing
more: its measurements, thresholds and events stay, and "All series" lists it for ever,
every value marked as holding no fresh data. The only way to be rid of it was to open the
database by hand on the hub's host.

The hub has never deleted a measurement. Retention keeps every raw point
([poc.md](../poc.md)), because a long series is what makes a trend, and a deleted point is
not coming back. [0031](0031-a-table-of-series.md) noted that the first thing to delete
measurements has to delete the series row with them.

## Decision

- **A node is deleted by a reader, on a page of its own**, linked from the node's line on
  `/debug`, which says what will go and that it cannot be undone.
- **Only a node the configuration does not name can be deleted.** The file stays the one
  place that says which nodes exist; the page removes what is left of one that does not.
- **Everything stored under the node's name goes in one transaction**: the node, its series
  and measurements, thresholds, exclusions, seeding marks, levels, events and anomalies.
  Names and group labels stay, since they belong to metrics.
- **A settings save checks its series inside its own transaction**, so one that waited for a
  deletion is refused instead of leaving a threshold with no node.
- **Retention is unchanged**: nothing is deleted by age or by itself.

## Consequences

- Every table with a `node` column has to be in the deletion. A test reads the schema and
  fails when a migration adds one that is not.
- The hub has a second page that accepts a `POST` from a browser, guarded as the settings
  are, by the request's own origin ([0032](0032-thresholds-are-set-in-the-interface.md)).
  That stops another site, not a script, which can send any origin it likes: the proxy has
  to keep `POST /forget` to the person's credential
  ([nginx-requirements](../nginx-requirements.md)).
- A deletion holds the database's only write lock until it is done. A report that waits
  longer than the hub does is refused and sent again; a tick caught by it is skipped, and a
  message sent but not yet recorded as sent may go out twice.
- A node deleted and named in the file again starts from nothing, its sensors' default
  thresholds seeded anew.
- The database file keeps its size; the freed space is reused. Shrinking it would rewrite
  the whole file under a lock to save space the next months take back.

## Alternatives

- **Delete when the file drops the node.** Rejected: the file is edited by hand or generated
  by provisioning, so a misspelt name or a host skipped in one run would destroy months of
  history with nobody asked.
- **Hide a removed node and keep its data.** Rejected: the history of a machine that no
  longer exists would be kept with no page showing it, and a hidden node still needs a way
  to be listed and brought back.
- **A command on the hub's host.** Rejected: it needs a shell on that host and a second
  process writing the database, for something the page the reader is already on can do.
- **Delete by age.** Not decided here: it answers another question, which
  [0034](0034-a-series-without-a-sensor-still-ages.md) and [poc.md](../poc.md) leave open.
