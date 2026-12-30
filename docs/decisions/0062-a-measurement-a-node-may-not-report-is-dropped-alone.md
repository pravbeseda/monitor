# 0062. Drop a measurement a node may not report, and keep the rest of its request

- **Status:** accepted
- **Date:** 2026-12-30
- **Source:** [site traffic spec](../specs/site-traffic.md#ingest); issue #116, a sites node
  taken out of the file, whose hosts lost every measurement until their agents restarted
- **Amends:** [0045](0045-sites-are-a-node-their-hosts-report-for.md) — a measurement naming
  another node no longer refuses the whole request

## Context

A host reports for the sites node under the name the hub gave it with its configuration. When
that node is taken out of the hub's file, or renamed, the host still uses the old name in its
next request, and [0045](0045-sites-are-a-node-their-hosts-report-for.md) refused such a
request whole. The new configuration rides on a 200, so the host never learned of the change:
every request carrying a site was refused and dropped, its own load, memory and disk with it.

0045 already weighed this for a site that moves away, and drops that measurement alone for
exactly this reason.

## Decision

- **A measurement naming a node its sender may not report for is dropped alone and logged**,
  whether the file names that node or not. The rest of the request is stored and answered 200,
  with the configuration when the sender's is old. The sender may report for itself, and for
  the sites node where the site is one it hosts.
- **A request whose own `node` is not the token's is still refused whole.** That is what
  catches a token on the wrong machine.
- **The log carries one line a request**, with the number dropped and the node and site of the
  first. A host back from days offline would otherwise write a line for every reading it kept,
  and since the sender picks the names, one leaked token could bury the log.

## Consequences

- A host stops collecting for a sites node that is gone from the tick after its first accepted
  request. The site readings it still holds under the old name are dropped, after a rename too.
- An attempt to report for somebody else's node no longer shows as a 403 where the agent runs;
  it shows in the hub's log, where a refusal left no trace. Nothing is stored under that name
  either way.

## Alternatives

- **Drop only what names no node of the file, and refuse the rest as before** — rejected: the
  sites node's old name given to another node brings the endless refusal back, and a client
  could learn which nodes exist from which names are refused.
- **Remember the names the sites node has had** — rejected: state to keep and to forget again,
  for a difference only a hand-written client would see.
- **Deliver the configuration with a 403 too** — rejected: agents already installed read none
  from a refusal, and the request's measurements would be lost all the same.
