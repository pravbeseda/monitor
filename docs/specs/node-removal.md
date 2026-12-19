# Spec: Node removal

- **Status:** approved
- **Owns:** deleting a node the configuration no longer names, with everything the hub stored
  for it: the page `/forget` in `internal/hub`, the line on `/debug` that leads to it, and
  the deletion itself in `internal/storage`. Which nodes are configured stays with
  [hub-config.md](hub-config.md); what a removed node looks like until it is deleted stays
  with [state.md](state.md#listing) and [history.md](history.md#page); the shell every page
  shares stays with [web.md](web.md).
- **Decisions:** [0008](../decisions/0008-english-repo-bilingual-ui.md),
  [0023](../decisions/0023-proxy-holds-the-web-perimeter.md),
  [0061](../decisions/0061-a-removed-node-is-deleted-by-hand.md)

## Purpose

A node leaves in two steps. Taking it out of the file stops the hub judging it and refuses
its agent; its history stays, and "All series" goes on listing it. This page is the second
step: a reader who is done with the history deletes it, once, for one node.

It is not retention: nothing here deletes by age, and nothing is deleted without a reader
asking ([0061](../decisions/0061-a-removed-node-is-deleted-by-hand.md)).

## Model

**A removed node** is one the hub has stored and its configuration does not name
(`configured: false` in the [state](state.md#listing)). Only a removed node can be deleted.

**What is deleted** is everything the hub keeps for that node: that it ever reported, every
measurement, every threshold and exclusion set on its series, its levels, its changes, and
the record of when it was unusual. What its sensors called their metrics and families, and
the label they group a family by, is kept: it belongs to the metric, whichever node reports
it ([metric names](metric-names.md#ingest)).

## Behaviour

One row = one test. Anchors: `spec: node-removal.md#<heading>`. Below, the file names
`laptop-a` and `server-b`; `server-c` reported once and is no longer in the file.

### Where it is offered {#offer}

| On `/debug` | What the reader sees |
|---|---|
| `server-c`'s line, wherever the page draws it ([history](history.md#table)) | that the configuration no longer names it, and a link to its `/forget` page |
| `server-b`'s line | neither |
| the line of a configured node silent for a month | neither: silence is not removal |
| `/debug?lang=ru` | both in Russian, the language kept on the link |

### The page {#page}

| Request | What the reader sees |
|---|---|
| `GET /forget?node=server-c` | the node's name, its last report, how many series it has, what will be deleted, that it cannot be undone, a button that deletes and a link back to `/debug`; nothing deleted |
| `server-c` with no series stored | the same, with zero series |
| `GET /forget?node=server-b` | `409`: the configuration names this node, so it is taken out of the file and the hub restarted first; no button |
| a node the hub holds nothing of — never stored, or deleted — named by the file or not | `404` |
| no `node`, an empty one, two of them, or a parameter other than `node` and `lang` | `400` |
| a method other than `GET` or `POST` | `405` |
| the stored state cannot be read | `500` |
| the page left open | never refreshed: a removed node reports nothing, so nothing on it changes by itself |
| the page inside another site's frame | not shown: a click on the button is one made on this page |
| the page in Russian | every word from the Russian catalogue, the language kept by the button and the link |

### Deleting {#delete}

| Request | Result |
|---|---|
| the button on `server-c`'s page | `server-c` deleted; the reader is sent to `/debug`, the language kept, which no longer lists it |
| the page after that, reloaded | nothing more deleted: the answer to the button is a redirect |
| a post [the page](#page) would answer `400`, `404`, `409` or `500` — `server-b`, or a node already deleted in another tab | the same answer; nothing deleted |
| a post whose `Origin` is another site, or that carries none | `403` before anything is read, whatever node it names; nothing deleted |
| the deletion cannot be completed | `500`; nothing deleted, and the button works when pressed again |
| the reader leaving before the answer | the deletion finishes |
| any deletion | every other node as it was: its measurements, thresholds, exclusions, levels, changes and anomalies |

### Afterwards {#effects}

| After `server-c` is deleted | Result |
|---|---|
| `GET /api/v1/state` | neither the node nor any subject of it; `watched` no longer counts its series, `unwatched` never did |
| `GET /api/v1/series`, `GET /api/v1/history`, `/history` | nothing of it selected |
| the settings page of one of its series | `404` ([thresholds](thresholds.md#form)) |
| a save from a settings form of one of its series, left open or sent while the deletion runs | `404`; nothing stored |
| "Apply to every series of this metric" on another node's series | its series not listed and not changed |
| a metric `server-b` reports too, its name declared by `server-c` alone | `server-b`'s series keeps that name |
| its agent still running | refused as it was since the file dropped it; the node does not come back |
| `server-c` named in the file again and reporting | a new node: its history is what its agent sends from then on, readings it had kept included, and the timeline lists no earlier change or anomaly of it |
| the series it reports then | no threshold but a sensor's default, seeded as into any new series ([thresholds](thresholds.md#defaults)), whatever was set before |

## Invariants

- A node the configuration names is never deleted, whatever is asked.
- A deletion is whole or it did not happen, the hub stopping during it included: no request
  that begins after it sees anything of the node, and the state never shows part of one.
- Nothing but a post from this page deletes a node, a measurement or a recorded change.

## Edge cases

- **The hub reads its file when it starts**, so a node taken out of the file is a removed
  node from the next start, and no node changes sides while the hub runs.
- **A name misspelt in the file** makes the real node a removed one. Its history is safe
  until a reader deletes it, which is why removal from the file deletes nothing.
- **The sites node and a service node** are nodes like any other: out of the file, either can
  be deleted. One site out of several is not a node and cannot be.
- **The database file does not shrink.** The space is reused by what is stored next.
- **A deleted node is in the backups** taken before it was deleted
  ([hub-backup-requirements.md](../hub-backup-requirements.md)) until those expire.
- **Other nodes reporting during a long deletion** wait for it; one that waits too long is
  refused and sends the same readings again ([agent](agent.md)), so none is lost.

## Out of scope

- Deleting one series, one site or one volume → later; a vanished series leaves the page by
  itself when it is removable ([history](history.md#page)).
- Deleting by age → retention keeps every raw point ([poc.md](../poc.md)).
- Renaming a node, or joining a removed node's history to another's.
- Who may open the page → [0023](../decisions/0023-proxy-holds-the-web-perimeter.md).

## Open questions

None.
