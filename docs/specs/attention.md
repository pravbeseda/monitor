# Spec: Attention

- **Status:** approved
- **Owns:** the list of what needs attention now, in `internal/hub` — which items it holds,
  in what order, with which links, and the headline above them. The timeline shows it under
  "Now" ([timeline](timeline.md#now)), and the page around it is the timeline's. What a
  level, a staleness or an anomaly *is* stays with [evaluation](evaluation.md),
  [state](state.md) and [anomaly](anomaly.md); every user-facing string comes from
  `internal/i18n`; the zone comes from [web](web.md).
- **Decisions:** [0001](../decisions/0001-semantic-core-and-skins.md),
  [0002](../decisions/0002-push-not-pull.md),
  [0008](../decisions/0008-english-repo-bilingual-ui.md),
  [0036](../decisions/0036-an-anomaly-is-a-value-outside-its-weeks-band.md),
  [0041](../decisions/0041-mission-control-folds-into-the-timeline.md)

## Purpose

The list answers the first two questions of the [concept](../concept.md): is everything
fine, and if not, where to look. It is empty while all is well, and what needs attention
surfaces on it by itself, most urgent first. Everything else — every series and its value —
is a click or two away on `/debug`, and its threshold one more, from its row, its cell or its chart.

It began as a skin of its own, mission control, and was folded into the timeline when the
timeline turned out to show all of it
([0041](../decisions/0041-mission-control-folds-into-the-timeline.md)). It reads the state
the [State API](state.md) answers and judges nothing.

## Model

Only nodes the configuration names take part: a node it no longer names, and its series,
are left to `/debug`.

**An item** is one thing that needs attention, of four kinds:

| Kind | Taken from the state |
|---|---|
| a silent node | a node whose silence subject is `critical` |
| a level | a series at `warning` or `critical` that is not stale |
| an anomaly | a series with an anomaly rank ([anomaly](anomaly.md#model)) that is not a level item |
| no fresh data | a watched series that is stale on a node some of whose other series are not, and that does not carry `removable: "true"` |

A node whose every series is stale gets no item until its silence subject turns `critical`:
the state cannot tell a laptop asleep from an agent whose sensors all fail, and the first
is the everyday case.

A series is one item even when it qualifies twice: a series at `critical` that also ranks
is shown once, as a level, with its usual value beside it. A node whose series are all stale
is quiet, not broken: a laptop asleep inside its `silence_after` is the expected state of
[0002](../decisions/0002-push-not-pull.md), and once past it the node's silence is the one
item. An unwatched series that stopped arriving is not an item — nothing was asked of it —
and neither is a removable volume that was unplugged, as `/debug` hides one too
([history](history.md#page)).

**A series item names its series** the way a notification does
([evaluation](evaluation.md#messages)): the node, then the series' name
([metric names](metric-names.md#naming)), `fs` and `removable` left out. It carries the newest
value, and, by kind: a level item its level's word and since when it holds, plus the usual
value when the series also ranks; an anomaly item its usual value — the norm; a no-fresh-data
item the time of its newest value, and no level.

**The order** is by how urgent an item is, not by node:

1. silent nodes and series at `critical`, by node;
2. series at `warning`, by node;
3. anomaly items by rank — the five highest-ranked, and then, when more anomaly items
   remain, one line saying how many more;
4. watched series with no fresh data, by node.

Inside a node, series come ordered by what their labels name in a
[message](evaluation.md#messages) — never by their metric's name, which depends on the
reader's language — then by their labels and by metric, as `/debug` orders the rows of a matrix: a
volume's series together ([history](history.md#page)).

**The headline** states how things stand, above the items, in the reader's language. The
first line that applies is the one shown:

| State | Headline |
|---|---|
| no node has reported | "No node has reported yet" |
| the state's `level` is `critical` or `warning` | that level's word, marked as that level |
| `level` is `null`, or nothing is watched | "Nothing is judged yet" |
| there are items | "Nothing past a threshold" |
| otherwise | "All is well" |

Below the headline, whenever the state counts nothing watched and lists any node — one the
configuration no longer names included — the notice
`/debug` shows for the same case: nothing here is judged by a threshold, and where to set
one ([state](state.md#page)).

## Behaviour

One row = one test. Anchors: `spec: attention.md#<heading>`. Words quoted below are
the English catalogue's; every one of them has its Russian.

### Items {#items}

| State | What the reader sees |
|---|---|
| every watched series `ok`, no anomaly, no node silent | no item |
| `server-b`'s silence subject `critical` | an item naming `server-b` as silent, with the time it was last seen, linking to that node on `/debug` ([table](history.md#table)) |
| the same node's series, stale because of the silence | no item of their own |
| a laptop asleep inside its `silence_after`, every series stale | no item |
| a node still reporting whose every series is stale — its sensors all failing | no item; `/debug` marks each series |
| a volume at `critical` | an item naming the node, the metric and the mount point, with the newest value, the level's word and since when it holds |
| `systemd.failed_units` at `critical` with 2 and the notes `a.service (exit-code)`, `b.service (timeout)` | its value then the notes as a message writes them: "2: a.service (exit-code), b.service (timeout)" ([0060](../decisions/0060-a-measurement-may-carry-notes.md)) |
| a value with a note of 100 characters with no space, on a narrow screen | broken inside its item; the page grows no wider |
| a series at `critical` that also ranks | one item, the level's, with the usual value beside it |
| a watched series at `ok` that ranks | an anomaly item with the newest value and the usual value, in the unit of the series |
| an unwatched series that ranks, labelled `{queue: payments}` | an anomaly item naming it `queue=payments` |
| a series at `warning` whose value is stale, its node reporting other series | a no-fresh-data item with the time of its newest value and no level word |
| a watched series whose sensor the configuration switched off, on a node still reporting | a no-fresh-data item, for as long as the threshold is kept |
| an unwatched series whose values stopped arriving | no item |
| a watched removable volume, unplugged | no item |
| a watched series whose stored threshold this build cannot read, fresh and not ranking | no item: it has no level ([state](state.md#listing)) |
| a node the configuration no longer names, its series watched and stale | no item for it or its series |
| a level item | a link to the history page of that series, carrying the node, the metric, every label and the language |
| an anomaly item or a no-fresh-data item | a link to that history page and one to the page that sets what the series is judged by ([thresholds](thresholds.md)), where it can be excluded from anomalies or rid of its threshold |

### Order {#order}

| State | Order of the items |
|---|---|
| `server-c` silent, a `warning` on `server-a`, a `critical` on `server-b` | `server-b`'s critical, `server-c`'s silence, then `server-a`'s warning |
| a node silent and one of its series `critical` from before it fell silent | the silence only: the series is stale |
| two volumes of one node at `critical`, both series of each | `/a`'s two series, then `/b`'s two |
| two volumes of one node at `critical`, `/b` on `ext4` and `/a` on `zfs` | `/a` first: by what the labels name, not by the filesystem |
| anomalies ranked 1, 2 and 3 on three nodes | in rank order, whatever their nodes |
| five series ranking | all five, and no line after them |
| six series ranking | ranks 1 to 5, then "more unusual series: 1", linking to the unusual series on `/debug` ([table](history.md#table)) |
| seven series ranking, ranks 1 and 2 at `critical` | ranks 1 and 2 as level items; ranks 3 to 7 as anomaly items; no line |
| a `warning` and an anomaly on the same node | the warning first |
| a series with no fresh data and an anomaly elsewhere | the anomaly first |

### The headline {#headline}

| State | Headline |
|---|---|
| an empty hub | "No node has reported yet" |
| one series `critical` | "critical", marked as critical |
| one series `warning`, nothing critical | "warning", marked as warning |
| nothing watched, one node silent | "critical", and the nothing-judged notice below it |
| nothing watched, every node reporting, one anomaly | "Nothing is judged yet", the nothing-judged notice, and the anomaly |
| nothing watched, every node reporting, no item | "Nothing is judged yet" and the nothing-judged notice: a hub that judges nothing must not read as well |
| every node configured-out | "Nothing is judged yet" and the nothing-judged notice |
| the only node reported for the first time, before the next tick | "Nothing is judged yet" |
| everything `ok` and one anomaly | "Nothing past a threshold", and the anomaly below it |
| everything `ok` and a watched series with no fresh data | "Nothing past a threshold", and that item below it |
| everything `ok`, nothing else | "All is well" |

### Values {#values}

| State | What the reader sees |
|---|---|
| any value and any usual value | formatted in the unit its metric id declares, as `/debug` formats it |
| any time in an item | in the reader's zone ([web](web.md#zone)) |
| the reader's language Russian | the headline, the notice and every word of the items in Russian |

## Invariants

- The list shows nothing the [State API](state.md) would not return at the same
  instant: no level, staleness, value or anomaly of its own.
- A series appears at most once.
- Every item has a reason in the state; with no reason, the list holds none.
- Every series that ranks is in the list or marked on `/debug`, which the line after the
  fifth anomaly links to.

## Edge cases

- **A hub that watches nothing** still ranks anomalies: the notice says nothing is judged
  by a threshold, and the list still shows what is unusual.
- **A fresh hub** has no norms for about two days ([anomaly](anomaly.md#norm-period)), so
  in its first days only levels, silence and stale series reach the list.
- **A sensor switched off in the configuration** leaves its watched series stale for good,
  and a no-fresh-data item with it. The item links to the thresholds page: removing the
  threshold is how the reader says the series is no longer wanted.
- **A laptop's uptime** ranks for about a day after each weekend asleep
  ([anomaly](anomaly.md#edge-cases)) until the reader excludes it, from the item's own link
  to its thresholds page ([thresholds](thresholds.md#saving)).
- **A node that has just fallen silent** has its series stale at once, while its silence
  subject turns `critical` only on the next evaluation tick: for up to a minute the list
  shows neither ([evaluation](evaluation.md#the-tick)).
- **Many anomalies at once** — a hub back from a long outage whose nodes all changed — are
  capped at five in the list; the rest are marked on `/debug`.
- **Both series of one volume** can rank together, a byte count and a percentage moving as
  one; they are two items, side by side, because each is a series of its own
  ([0033](../decisions/0033-a-subject-is-a-series.md)).

## Out of scope

- **Health 0–100, trend and forecast** — not built; the headline is the state's level.
- **Notifying an anomaly** — [0036](../decisions/0036-an-anomaly-is-a-value-outside-its-weeks-band.md).
- **Dismissing or acknowledging an item** — the list shows the state; an item leaves when
  its reason does.
- **A count of unwatched series in the list** — every hub has some, so it would never
  leave; `/debug` counts them per node, and anomalies judge them meanwhile.

## Open questions

None.
