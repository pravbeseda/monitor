# Spec: Web presentation

- **Status:** approved
- **Owns:** what every hub HTML page shares — how it learns the time zone the reader is in,
  how it says which zone it used, how an open page keeps itself current, and the shell that
  carries all three: `internal/hub/shell.go`,
  `internal/hub/templates/shell.html` and the printer's zone in `internal/i18n`. Formatting
  itself stays with `internal/i18n`; what a page *contains* stays with that page's own spec
  ([history.md](history.md) for `/history` and for the values on `/debug`, [state.md](state.md)
  for the levels on `/debug`, [timeline.md](timeline.md) for `/timeline`,
  [overview.md](overview.md) for `/overview` and `/item`, [thresholds.md](thresholds.md) for
  `/thresholds`, [node-removal.md](node-removal.md) for `/forget`); the reader's language
  is settled by [0008](../decisions/0008-english-repo-bilingual-ui.md) and needs nothing
  here. The JSON API is not a reader: nothing here touches it. A *hub page* below is
  any HTML page the hub serves outside `/public/`: the public pages share only the icon
  ([public](#public)); their content is the files in `public/`, served by
  `internal/hub/public.go`.
- **Decisions:** [0005](../decisions/0005-poc-stack.md),
  [0008](../decisions/0008-english-repo-bilingual-ui.md),
  [0018](../decisions/0018-history-through-the-api.md),
  [0023](../decisions/0023-proxy-holds-the-web-perimeter.md),
  [0026](../decisions/0026-reader-time-zone-from-the-browser.md),
  [0029](../decisions/0029-pages-refresh-by-fetching-their-own-address.md),
  [0037](../decisions/0037-skins-are-tabs-and-the-root-opens-the-last-one.md),
  [0040](../decisions/0040-the-hub-serves-its-public-pages-open.md),
  [0041](../decisions/0041-mission-control-folds-into-the-timeline.md),
  [0046](../decisions/0046-an-overview-of-items-rendered-by-the-hub.md),
  [0059](../decisions/0059-all-series-is-two-panes-and-settings-a-dialog.md)

## Purpose

A timestamp means nothing until it is read in the zone the reader lives in: "collected at
07:05" is a different fact in UTC and in the reader's evening. The hub stores UTC and
answers UTC on the API, so the zone is a property of the *reader*, not of the data — and
the only party that knows it is the browser.

This spec owns that translation — how the browser's zone reaches the hub, what a page does
before it has it, and what happens when it is wrong or refused — and keeping an open page
current. It owns no page's content and no number's format.

A panel is also left open. A page that shows what was true when it was opened, and says
nothing about it, is wrong the same quiet way a page in the wrong zone is: it looks right.
So an open page keeps itself current, and says so when it cannot.

## Behaviour

### The reader's zone {#zone}

| Request | What the reader sees |
|---|---|
| a first visit, from a browser in `Europe/Moscow` | the page arrives a second time on its own, and from then on every time on it is Moscow, marked `MSK` |
| a later visit from that browser, while it still holds what it stored | the same, and no second arrival |
| a first visit carrying a query — a chart window, a language | that same query after the second arrival; nothing the reader asked for is lost, and no extra step appears in the browser's history |
| a first visit with scripting turned off | every time in UTC, marked `UTC` |
| a visit with scripting turned off, from a browser that has been here before | the zone that browser reported last time |
| a browser reporting a zone no zone database carries — stale, invented, implausible, or naming the hub host's own clock rather than the reader's | every time in UTC, marked `UTC`, as a page and not an error |
| a browser that will not store what the page asks it to remember | every time in UTC, arriving once and not again |
| the reader's browser moves to another zone | the next page shows the new zone |
| a chart | its time axis read in the reader's zone, and that zone named once on the chart |
| `GET /api/v1/history` or `/api/v1/series`, from the same browser | RFC 3339 UTC, unchanged ([history.md](history.md)) |
| a Telegram alert or a digest of the same event | unchanged; a notification is not a page |

The zone is stated, not assumed: a reader who moved and a reader who did not must be able to
tell which of them they are.

### The shell {#shell}

| Request | What the reader sees |
|---|---|
| any hub page | `Cache-Control: no-store`, and `Vary: Cookie, Accept-Language` — the answer depends on who is asking and is never a stored copy |
| the same address opened again after the browser has learned its zone | the reader's zone, never the earlier answer served again |
| a refusal or a failure rendered as a page | the same zone handling as any other page: a first visit that fails still leaves the reader in their own zone afterwards |
| any hub page, in a browser tab | the monitor's own icon, a green pulse line on the dark page colour, carried inside the page so it costs no request of its own |

### Skins and their tabs {#skins}

A skin is a page that shows the whole hub its own way
([0037](../decisions/0037-skins-are-tabs-and-the-root-opens-the-last-one.md)): the timeline
at `/timeline`, the overview at `/overview` ([overview](overview.md)) and the table of every
series at `/debug`, in that order, their tabs reading "Timeline", "Overview" and "All
series" ("Лента", "Обзор", "Все серии"). Mission control, once at `/board`, is part of the
timeline now ([0041](../decisions/0041-mission-control-folds-into-the-timeline.md)).

The choice is the tab the reader last clicked, stored by the page in the browser the way the
zone is ([zone](#zone)); the hub only reads it.

| Request | What the reader sees |
|---|---|
| any hub page | a row of three tabs at the top, "Timeline", "Overview" then "All series" ("Лента", "Обзор", "Все серии"), each linking to its address with the page's language |
| a skin's own address | that skin, its tab marked as the open one |
| `/history`, `/thresholds`, `/forget` or an item's page `/item` | the tabs, none marked |
| `/` from a browser that never clicked a tab | a redirect to `/timeline` |
| a click on the table's tab, then `/` | a redirect to `/debug` |
| a click on the table's tab, then `/?lang=ru` | a redirect to `/debug?lang=ru` |
| a click on the table's tab, then the timeline's, then `/` | a redirect to `/timeline`: the last tab clicked wins |
| a click on the overview's tab, then `/` | a redirect to `/overview` |
| no tab clicked, then the link to `/debug` from a silent node's item under "Now", then `/` | a redirect to `/timeline`: only a tab is a choice |
| `/timeline` opened from a bookmark after a click on the table's tab, then `/` | a redirect to `/debug` |
| open pages keeping themselves current or reloading after an upgrade ([live](#live)) | the remembered skin unchanged, however many are open |
| a remembered skin this hub no longer has — `board`, remembered before [0041](../decisions/0041-mission-control-folds-into-the-timeline.md) | a redirect to `/timeline` |
| scripting turned off, or a browser that stores nothing | `/` redirects to `/timeline` every time |
| `/board` | `404 Not Found`, as any address the hub does not serve |
| a click on a tab | on any hub page, a script that stores that tab's skin for a year and for the whole site, as a secure cookie over HTTPS, as the zone is stored |
| the redirect, `GET` or `HEAD` | `302 Found`, `Cache-Control: no-store` and `Vary: Cookie`: the answer depends on who asks, and a cache never keeps it |

### Keeping an open page current {#live}

| While the page is open and in front | What the reader sees |
|---|---|
| a node reports a new value | the new value within 30 seconds, without the page reloading, at the same distance from the top of the page |
| nothing changes | nothing moves: no flicker, and the scroll position, a text selection and the focus stay as they are |
| a series stops arriving and nothing is reported at all | its stale mark, or its row leaving, within 30 seconds of when a fresh load would first show it |
| a chart | follows the hub's present as a fresh load would, since its window ends there; how often that visibly moves it depends on the window's length |
| the tab is in the background | nothing is fetched; brought back to the front, the page shows the current state as soon as the hub answers |
| a page brought back by the back or forward button | the same: current as soon as the hub answers |
| the hub or the proxy does not answer within 15 seconds, answers with a failure, or answers with something that is not a hub page | the page as it was, under a notice in the reader's language that it is not being refreshed; the notice leaves with the first refresh that succeeds |
| the hub cannot read its data | the same notice over the page as it was, on the timeline, on `/debug` and on a chart alike: the last good rendering outlives a failure |
| the proxy stops accepting the reader's credentials | the browser asks for them, as a reload would; refused, the page stays under the notice and is not refreshed again until the reader reloads it |
| the hub answers with a refusal of the page's query | that refusal, as a fresh load of the address would show it |
| the address carries a query — a chart window, a language | the refreshed page is what reloading that address would show: the same window, the same language |
| the browser has moved to another zone, or dropped what it stored | the next refresh in the browser's current zone |
| the hub was upgraded, or the page's language changed | the page reloads once, whole, in the new rendering |
| the reader uses the back button afterwards | the page they came from; refreshing added nothing to the browser's history |
| a page whose content is a form — `/thresholds` | never refreshed: nothing on it changes on its own, and a refresh would replace what the reader typed or the refusal they are reading ([thresholds.md](thresholds.md#form)) |
| the page that asks before deleting a node — `/forget` | never refreshed ([node-removal.md](node-removal.md#page)) |
| text typed into the search on `/debug` and not applied | the page left as it is, focus or none, until the reader applies or clears it; then the current state |
| a [dialog](#dialog) open over the page | the page behind it kept current, the dialog and what is typed in it untouched |
| the hub was upgraded while a dialog or its notice is up | the reload waits for both to go |
| scripting is turned off | the page as it was drawn, never refreshed; reloading it by hand still works |

### The settings dialog {#dialog}

A link to a series' settings opens them over the page the reader is on, from any hub page
([0059](../decisions/0059-all-series-is-two-panes-and-settings-a-dialog.md)). The dialog is
[the settings page](thresholds.md) itself, so what it accepts and refuses is that page's.

| With scripting on | What the reader sees |
|---|---|
| a click on a link to a series' settings | that page's form in a dialog over the current page, which is dimmed; the address does not change; the first field holds the focus |
| the same with a modifier key held, or the middle button | the settings page in a new tab, as any link |
| a click on another settings link while one is loading | the last one clicked opens; never two dialogs |
| a dialog closed and the same link clicked again | the form as now stored, nothing typed before kept |
| the settings answering with something that is not the form, or not within two minutes, the time a credential prompt may stay up | the browser goes to the settings page, which says what is wrong |
| opening the settings when the proxy no longer accepts the reader's credentials | the browser asks for them; given, the dialog opens; refused, no dialog and the page as it was |
| a save the form accepts | the dialog closes, a notice says it was saved and leaves after five seconds or when dismissed, and the page behind is fetched at once, whatever a refresh already under way brings: what the series is judged by is shown straight away, its level from the next check, and a series a filter no longer matches leaves the page |
| the dialog closes | the focus on the link to the same series; where that link has left the page, on the page itself |
| a save the form refuses | the dialog stays, naming what is wrong, with what was typed |
| "Apply to every series of this metric" | the list in the same dialog, "Confirm" as on the page; no second dialog |
| "Confirm" | as a save the form accepts |
| a save answered by anything but the form or the form saying it was saved, a save not answered within 15 seconds, or a credential prompt cancelled | the dialog stays, with what was typed and a line saying it was not saved |
| "Save" or "Confirm" pressed again, a field edited, or the dialog asked to close, while a save is unanswered | nothing until the answer: one save, of what was on the screen |
| Escape, the close button, "Cancel" or a click outside, every field as it was opened | the dialog closes and the page is as it was |
| any of those with a field changed, a direction or the switch among them, or after a refused save or the list | the dialog stays and asks: close without saving, or go back to the form |
| Escape while the dialog asks | back to the form, what was typed kept |
| a press inside the dialog released outside it | not a click outside |
| the reader leaving the page while the settings are loading | the page they chose, not the settings |
| a modifier key held on "History of this series" | that page in a new tab, the dialog as it was |
| "History of this series" with every field as it was opened | the browser goes to that page |
| "History of this series" with a field changed | the dialog stays and asks; closing without saving goes on to that page |
| the page in Russian | the form, its close button, the question on closing, the "not saved" line and the notice all in Russian, the line with no answer from the hub needed |

| With scripting off | What the reader sees |
|---|---|
| a click on a link to a series' settings | [the settings page](thresholds.md), which saves and says so on its own |

### The public pages {#public}

An OAuth consent screen links to a homepage, a privacy policy and terms of service, and
Google reads them without a credential. They describe the tool, not an installation, so they
are the same on every hub and carry nothing it measures or is configured with
([0040](../decisions/0040-the-hub-serves-its-public-pages-open.md)).

| Request | What the reader sees |
|---|---|
| `GET /public/` | the homepage: what Monitor is, that it is private and self-hosted, what it asks of a Google account, and links to the privacy policy and the terms |
| `GET /public/privacy.html`, `GET /public/terms.html` | the privacy policy, the terms of service |
| `GET /public/style.css` | the stylesheet the three pages share |
| any of the four | `200`, `text/html; charset=utf-8` or `text/css; charset=utf-8`, and `Cache-Control: no-cache`: a browser asks again each time, so an edit shows on the next load after an upgrade |
| `GET /public` | a redirect to `/public/`, so the pages' relative links resolve |
| `GET /public/index.html` | a redirect to `/public/`: the homepage has one address |
| a path under `/public` that is not in clean form — a doubled slash, a `.` or `..` segment, a trailing slash after a file | a redirect to its clean form, which is served as that path would be: one that leaves `/public/` is an ordinary hub path |
| any other clean path under `/public/` | `404 Not Found`, never a listing of what is there |
| `HEAD` on any of them | what `GET` answers, without the body |
| any other method under `/public` | `405 Method Not Allowed`, naming `GET` and `HEAD` as allowed |
| any of them, whatever `Cookie`, `Accept-Language` or query the request carries | the same bytes, in English, with no `Set-Cookie`, and none of the shell but the icon: no tabs, no zone, no refresh |
| any of the pages, in a browser tab | the monitor's own icon, carried inside the page as on a hub page, so a reader without the proxy's credential is never asked for one |

Which redirect status each answers with is not part of the contract: a browser and Google's
crawler follow them all.

What the script does in a browser — the timing, the swap, the scroll, the notice — is
checked by hand in one; the hub's side of it, what every page carries for the script, is
tested.

## Invariants

- Every page says which zone its times are in, and no two times on one page are in
  different zones.
- A zone changes how an instant is written, never which instant it is: no value moves, none
  is dropped, and none is invented.
- Two pages loaded a moment apart in one browser show one instant identically.
- A page is written in the reader's zone or in UTC, never in a third one — in particular
  never in the hub host's.
- No zone a browser reports makes the hub open anything outside its zone database, fail a
  request, or answer twice as slowly.
- Learning the zone costs a page at most one extra arrival, and a browser that stores
  nothing still gets a page.
- A refreshed page shows what reloading its address at that moment would, never a mix of
  two renderings.
- A page in front that is not being kept current says so within a minute: with no notice on
  it, it is at most a minute behind the hub — counted from when it came to the front — or
  has its scripting turned off, or holds a search the reader has not applied, or waits to
  reload for a dialog or a notice the reader has in front of them.
- Whether an answer counts is settled before what it looks like: a failure, a refused
  credential, a redirect or an answer that is not a hub page puts the notice up, whatever
  it carries; only a hub page that succeeded or refused the query is shown, reloading the
  page whole when it comes from another version of the hub or in another language.

## Edge cases

- **A zone name the hub will not accept** — longer than 64 bytes, carrying anything outside
  `A-Za-z0-9_+-` and `/`, opening with a `/`, or naming no region (no `/` in it) — is UTC.
  The last of those is the one that matters: the flat names a zone database also answers to
  include one meaning "this machine's own clock", which would render the hub host's zone and
  satisfy nobody. A browser already in UTC reports a flat name too and is refused by the
  same rule, which costs it nothing: what a refusal renders in is the zone it asked for.
- **A zone with no abbreviation** — most of the world outside the Americas and Europe — is
  marked by its offset, `+07`, which is what its readers recognise anyway.
- **A day boundary inside a chart's window** falls where the reader's zone puts it, so the
  same points read from two zones can label a tick with different days. Which day a tick is
  labelled with follows the reader; where the ticks sit does not change.
- **A window crossing a daylight-saving change** labels hours the way that zone's clocks do,
  repeating or skipping one. No point moves and no point is dropped. The zone a chart names
  is the one its window ends in, so half such an axis is captioned by the other half's name —
  an hour's worth of imprecision in a caption, against a second caption on every chart.
- **A browser that drops what it stored** — Safari caps a cookie written by a script at
  seven days — is a first visit again, and converges the same way. Nothing accumulates.
- **A page reached by the back button** is fetched again wherever a page that may not be
  stored is also not restored, and shows the current zone; where it is restored instead, it
  is the rendering it was left with, refreshed as soon as the hub answers. Which of
  the two a reader gets is their browser's to decide, and neither is wrong.
- **A page that gets shorter on a refresh** — a row left, a node went — keeps the scroll
  position where it still exists and ends at the new bottom otherwise.
- **A refresh that changes something** replaces the page's content, so a text selection
  inside it is lost then, and the focus unless it was on the search field or a link still there. Only a change
  costs that; an unchanged refresh
  touches nothing. A chart on a short window changes on nearly every refresh, so a
  selection on it rarely lasts longer than a period.
- **A slow answer** puts the notice up after 15 seconds and is still waited for; when it
  arrives, it is shown and the notice leaves. One still missing after two minutes is given
  up on, so a connection that died does not stop the page refreshing once the hub is back;
  a credential prompt nobody answers is dismissed then too, and asked again on the next
  refresh. A refresh never starts while the previous one
  is in flight, so a hub under load gets one request per open page, never a queue of them.
- **Leaving the page** while a refresh is in flight is not a failure: the notice does not go
  up on the way out, nor on a page the browser restores later.
- **A page open at `/board` across the upgrade that folded mission control into the
  timeline** fetches an address nothing answers, so it says it is not refreshed; a reload
  shows the address is gone, and `/` leads to the timeline.
- **A storage failure on a skin** is plain text rather than a page, as it was before any
  of this, so it carries no shell and leaves the reader's zone unlearnt until the hub answers
  again. It is not cached either way.
- **Two readers in different zones** are two browsers. Nothing is shared between them, and
  neither sees the other's zone.

## Out of scope

- How a number, a byte size or a date is *written* in each language, and how the language is
  chosen — [0008](../decisions/0008-english-repo-bilingual-ui.md) and `internal/i18n`.
- What a page contains and which queries it accepts — that page's own spec.
- The zone a digest is sent in: a property of the installation, configured
  ([evaluation.md](evaluation.md)), not of whoever opens the panel.
- Delivering a change to the page the instant it arrives —
  [0029](../decisions/0029-pages-refresh-by-fetching-their-own-address.md) says why a
  30-second fetch is enough for now.
- A Russian version of the public pages —
  [0040](../decisions/0040-the-hub-serves-its-public-pages-open.md) says why.
- Whether a page may be opened at all, and any policy the proxy sets in front of it —
  [0023](../decisions/0023-proxy-holds-the-web-perimeter.md) and
  [nginx-requirements.md](../nginx-requirements.md).

## Open questions

None.
