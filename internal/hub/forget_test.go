package hub_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pravbeseda/monitor/internal/hub"
	"github.com/pravbeseda/monitor/internal/i18n"
	"github.com/pravbeseda/monitor/internal/storage"
)

const forgetAddress = "/forget?node=server-c"

// removedSettings is the form of the one series server-c is judged by.
const removedSettings = "/thresholds?label.mount=%2F&metric=disk.free_bytes&node=server-c"

func nowSeen() time.Time { return lastSeen }

// reports stores one report of node: free space on / and a load, the load named by server-c
// alone.
func reports(t *testing.T, db *storage.SQLite, node string) {
	t.Helper()
	in := storage.Ingest{
		Node: node, AgentVersion: "0.1.0", ReceivedAt: lastSeen,
		Measurements: []storage.Measurement{
			{Metric: "disk.free_bytes", Sensor: "disk", Labels: map[string]string{"mount": "/"}, Value: 40e9, TS: lastSeen},
			{Metric: "load.avg_5m", Sensor: "load", Value: 2.5, TS: lastSeen},
		},
	}
	if node == "server-c" {
		in.Names = []storage.Name{{Kind: storage.MetricName, Key: "load.avg_5m", Locale: i18n.English, Text: "Busy for five minutes"}}
	}
	if err := db.SaveIngest(context.Background(), in); err != nil {
		t.Fatalf("SaveIngest: %v", err)
	}
}

// withRemoved is a hub holding server-b, which its file names, and server-c, which it does
// not; server-c's volume is judged.
func withRemoved(t *testing.T) *storage.SQLite {
	t.Helper()
	db, err := storage.OpenSQLite(filepath.Join(t.TempDir(), "monitor.db"))
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reports(t, db, "server-b")
	reports(t, db, "server-c")
	ref := storage.SeriesRef{Node: "server-c", Metric: "disk.free_bytes", Labels: map[string]string{"mount": "/"}}
	warning := 10e9
	if err := db.Configure(context.Background(), ref, &storage.Threshold{Direction: storage.Below, Warning: &warning}, false); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	return db
}

func ask(t *testing.T, store hub.Store, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	routesWith(t, store, nowSeen).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

// send posts form from the hub's own page, unless origin names another site or "none".
func send(t *testing.T, store hub.Store, target, origin string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	switch origin {
	case "":
		req.Header.Set("Origin", "http://"+req.Host)
	case "none":
	default:
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	routesWith(t, store, nowSeen).ServeHTTP(rec, req)
	return rec
}

// nodesListed is every node the state API lists.
func nodesListed(t *testing.T, store hub.Store) string {
	t.Helper()
	var answer struct {
		Nodes []struct{ Node string }
	}
	if err := json.Unmarshal(ask(t, store, "/api/v1/state").Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the state: %v", err)
	}
	var nodes []string
	for _, one := range answer.Nodes {
		nodes = append(nodes, one.Node)
	}
	return strings.Join(nodes, " ")
}

func expectNothingDeleted(t *testing.T, store hub.Store) {
	t.Helper()
	if got := nodesListed(t, store); got != "server-b server-c" {
		t.Errorf("the hub holds %q, want both nodes", got)
	}
}

// spec: node-removal.md#offer — a node the file no longer names says so on its line, with a
// link to the page that deletes it, in the reader's language; a configured node does not
// (state.md#page).
func TestDebugOffersToDeleteARemovedNode(t *testing.T) {
	db := withRemoved(t)
	for target, want := range map[string][]string{
		"/debug?node=server-c":         {"not in the configuration", `href="/forget?node=server-c"`},
		"/debug?show=all":              {"not in the configuration", `href="/forget?node=server-c"`},
		"/debug?node=server-c&lang=ru": {"нет в конфигурации", `href="/forget?lang=ru&amp;node=server-c"`},
	} {
		containsAll(t, target, ask(t, db, target).Body.String(), want...)
	}
	if body := ask(t, db, "/debug?node=server-b").Body.String(); strings.Contains(body, "/forget") || strings.Contains(body, "not in the configuration") {
		t.Errorf("a configured node is offered for deletion: %s", body)
	}
}

// spec: node-removal.md#offer — silence is not removal.
func TestDebugDoesNotOfferToDeleteASilentNode(t *testing.T) {
	rec := httptest.NewRecorder()
	routesWith(t, withRemoved(t), func() time.Time { return lastSeen.AddDate(0, 1, 0) }).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug?node=server-b", nil))
	if body := rec.Body.String(); strings.Contains(body, "/forget") {
		t.Errorf("a silent node is offered for deletion: %s", body)
	}
}

// spec: node-removal.md#page — what will go, that it cannot be undone, a button and a way
// back; reading it deletes nothing, and the page is never refreshed (web.md#live).
func TestForgetPageSaysWhatWillGo(t *testing.T) {
	db := withRemoved(t)
	rec := ask(t, db, forgetAddress)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	containsAll(t, "page", body, "server-c", "Last seen: 2026-08-28 10:05", "Series: 2",
		"its measurements, the settings of its series, its levels and the record of its changes", "cannot be undone",
		`<form method="post" action="/forget?node=server-c">`, "Delete for good", `href="/debug?node=server-c"`)
	if strings.Contains(body, `<meta name="monitor-live"`) {
		t.Error("the page refreshes itself")
	}
	// spec: web.md#skins — the tabs, none marked.
	if tabs := tabsOf(t, body); len(tabs) != 3 || openTab(tabs) != "" {
		t.Errorf("tabs = %+v, want three, none open", tabs)
	}
	// Another site cannot show the page in a frame and lure a click onto the button.
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, want DENY", got)
	}
	expectNothingDeleted(t, db)

	containsAll(t, "page in Russian", ask(t, db, forgetAddress+"&lang=ru").Body.String(), "Удаление узла: server-c", "Последний отчёт: ", "Серий: 2",
		"Будет удалено всё", "отменить нельзя", "Отмена",
		`action="/forget?lang=ru&amp;node=server-c"`, "Удалить навсегда", `href="/debug?lang=ru&amp;node=server-c"`)
}

// spec: node-removal.md#page — a node with no series stored can still be deleted.
func TestForgetPageOfANodeWithNoSeries(t *testing.T) {
	db := withRemoved(t)
	if err := db.SaveIngest(context.Background(), storage.Ingest{Node: "server-d", ReceivedAt: lastSeen}); err != nil {
		t.Fatalf("SaveIngest: %v", err)
	}
	containsAll(t, "page", ask(t, db, "/forget?node=server-d").Body.String(), "server-d", "Series: 0", "Delete for good")
}

// spec: node-removal.md#page, node-removal.md#delete — what the page refuses to show it
// refuses to delete, with the same answer.
func TestForgetRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		status       int
	}{
		{"a configured node", "/forget?node=server-b", http.StatusConflict},
		{"a node never stored", "/forget?node=server-x", http.StatusNotFound},
		{"a configured node never stored", "/forget?node=laptop-a", http.StatusNotFound},
		{"no node", "/forget", http.StatusBadRequest},
		{"an empty node", "/forget?node=", http.StatusBadRequest},
		{"two nodes", "/forget?node=server-c&node=server-b", http.StatusBadRequest},
		{"another parameter", forgetAddress + "&metric=disk.free_bytes", http.StatusBadRequest},
		{"a broken query", forgetAddress + "&lang=%zz", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := withRemoved(t)
			read := ask(t, db, tc.target)
			if read.Code != tc.status || strings.Contains(read.Body.String(), "<form") {
				t.Errorf("GET = %d: %s, want %d and no button", read.Code, read.Body, tc.status)
			}
			if sent := send(t, db, tc.target, "", nil); sent.Code != tc.status {
				t.Errorf("POST = %d: %s, want %d", sent.Code, sent.Body, tc.status)
			}
			expectNothingDeleted(t, db)
		})
	}
	for lang, want := range map[string]string{"en": "take it out of the file and restart the hub", "ru": "уберите его из файла и перезапустите хаб"} {
		containsAll(t, "the refusal of a configured node", ask(t, withRemoved(t), "/forget?node=server-b&lang="+lang).Body.String(), want)
	}
}

// spec: node-removal.md#page — a method other than GET or POST.
func TestForgetTakesNoOtherMethod(t *testing.T) {
	db := withRemoved(t)
	rec := httptest.NewRecorder()
	routesWith(t, db, nowSeen).ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, forgetAddress, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE = %d, want 405", rec.Code)
	}
	expectNothingDeleted(t, db)
}

// spec: node-removal.md#page, node-removal.md#delete — the stored state cannot be read.
func TestForgetOverAStoreThatCannotBeRead(t *testing.T) {
	store := stored{err: errors.New("database is locked")}
	if rec := ask(t, store, forgetAddress); rec.Code != http.StatusInternalServerError {
		t.Errorf("GET = %d, want 500", rec.Code)
	}
	if rec := send(t, store, forgetAddress, "", nil); rec.Code != http.StatusInternalServerError {
		t.Errorf("POST = %d, want 500", rec.Code)
	}
}

// spec: node-removal.md#delete — the button deletes the node and leads to /debug, which no
// longer lists it; pressed again elsewhere, there is nothing to delete.
func TestForgetDeletesTheNode(t *testing.T) {
	for target, want := range map[string]string{forgetAddress: "/debug", forgetAddress + "&lang=ru": "/debug?lang=ru"} {
		db := withRemoved(t)
		rec := send(t, db, target, "", nil)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Fatalf("POST = %d to %q: %s, want 303 to %q", rec.Code, rec.Header().Get("Location"), rec.Body, want)
		}
		if got := nodesListed(t, db); got != "server-b" {
			t.Errorf("the hub holds %q, want server-b alone", got)
		}
		if body := ask(t, db, want).Body.String(); strings.Contains(body, "server-c") {
			t.Errorf("/debug still names the deleted node: %s", body)
		}
		if again := send(t, db, target, "", nil); again.Code != http.StatusNotFound {
			t.Errorf("the button pressed again = %d, want 404", again.Code)
		}
	}
}

// unread fails the test when the hub reads anything of it.
type unread struct {
	stored
	t *testing.T
}

func (u unread) Snapshot(context.Context, []string) (storage.Snapshot, error) {
	u.t.Error("the hub read its state")
	return storage.Snapshot{}, nil
}

// spec: node-removal.md#delete — a post from another site, or naming none, is refused before
// anything is read, whatever node it names.
func TestForgetRefusesAnotherOrigin(t *testing.T) {
	for _, origin := range []string{"https://elsewhere.example", "null", "none"} {
		db := withRemoved(t)
		if rec := send(t, db, forgetAddress, origin, nil); rec.Code != http.StatusForbidden {
			t.Errorf("origin %s = %d, want 403", origin, rec.Code)
		}
		expectNothingDeleted(t, db)
		if rec := send(t, unread{t: t}, "/forget?node=server-x", origin, nil); rec.Code != http.StatusForbidden {
			t.Errorf("origin %s, unknown node = %d, want 403", origin, rec.Code)
		}
	}
}

// failingOnce cannot complete its first deletion.
type failingOnce struct {
	*storage.SQLite
	failed *bool
}

func (f failingOnce) DeleteNode(ctx context.Context, node string) (bool, error) {
	if !*f.failed {
		*f.failed = true
		return false, errors.New("disk I/O error")
	}
	return f.SQLite.DeleteNode(ctx, node)
}

// spec: node-removal.md#delete — a deletion that cannot be completed is a 500, and the button
// works when pressed again.
func TestForgetSaysWhenItCannotDelete(t *testing.T) {
	store := failingOnce{SQLite: withRemoved(t), failed: new(bool)}
	if rec := send(t, store, forgetAddress, "", nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("POST = %d, want 500", rec.Code)
	}
	expectNothingDeleted(t, store)
	if rec := send(t, store, forgetAddress, "", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("the button pressed again = %d, want 303", rec.Code)
	}
}

// leaving is a reader who goes away as soon as the hub reads its state for them.
type leaving struct {
	*storage.SQLite
	leave context.CancelFunc
}

func (l leaving) Snapshot(ctx context.Context, owed []string) (storage.Snapshot, error) {
	l.leave()
	return l.SQLite.Snapshot(ctx, owed)
}

// spec: node-removal.md#delete — the reader leaving before the answer does not stop it.
func TestForgetFinishesWithoutTheReader(t *testing.T) {
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	store := leaving{SQLite: withRemoved(t), leave: leave}
	req := httptest.NewRequest(http.MethodPost, forgetAddress, nil).WithContext(ctx)
	req.Header.Set("Origin", "http://"+req.Host)
	routesWith(t, store, nowSeen).ServeHTTP(httptest.NewRecorder(), req)
	if got := nodesListed(t, store); got != "server-b" {
		t.Errorf("the hub holds %q, want server-b alone", got)
	}
}

// spec: node-removal.md#effects — an agent still running is refused, and the node stays gone.
func TestTheAgentOfADeletedNodeDoesNotBringItBack(t *testing.T) {
	db := withRemoved(t)
	send(t, db, forgetAddress, "", nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest",
		strings.NewReader(`{"node":"server-c","ts":"2026-08-28T10:05:00Z","measurements":[]}`))
	req.Header.Set("Authorization", "Bearer "+strings.Repeat("server-c-", 4))
	rec := httptest.NewRecorder()
	routesWith(t, db, nowSeen).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("the agent's report = %d, want 401", rec.Code)
	}
	if got := nodesListed(t, db); got != "server-b" {
		t.Errorf("the hub holds %q, want server-b alone", got)
	}
}

// spec: node-removal.md#effects, thresholds.md#form — no endpoint and no page shows anything
// of a deleted node.
func TestNothingShowsADeletedNode(t *testing.T) {
	db := withRemoved(t)
	var before, after struct{ Watched, Unwatched int }
	decode := func(into any) {
		t.Helper()
		if err := json.Unmarshal(ask(t, db, "/api/v1/state").Body.Bytes(), into); err != nil {
			t.Fatalf("decode the state: %v", err)
		}
	}
	decode(&before)
	send(t, db, forgetAddress, "", nil)
	decode(&after)
	if after.Watched != before.Watched-1 || after.Unwatched != before.Unwatched {
		t.Errorf("watched, unwatched = %+v after %+v, want one watched fewer", after, before)
	}
	for _, target := range []string{
		"/api/v1/state", "/api/v1/series?metric=disk.free_bytes", "/api/v1/history?metric=disk.free_bytes",
	} {
		rec := ask(t, db, target)
		if body := rec.Body.String(); rec.Code != http.StatusOK || strings.Contains(body, "server-c") || !strings.Contains(body, "server-b") {
			t.Errorf("%s = %d: %s, want server-b alone", target, rec.Code, body)
		}
	}
	if rec := ask(t, db, "/history?node=server-c&metric=load.avg_5m"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "No data for this window") {
		t.Errorf("/history = %d: %s, want no data", rec.Code, rec.Body)
	}
	if rec := ask(t, db, removedSettings); rec.Code != http.StatusNotFound {
		t.Errorf("the settings of a deleted series = %d, want 404", rec.Code)
	}
}

// deletedMeanwhile loses server-c between the hub finding the series and storing the save.
type deletedMeanwhile struct{ *storage.SQLite }

func (d deletedMeanwhile) Configure(ctx context.Context, ref storage.SeriesRef, th *storage.Threshold, exclude bool) error {
	if _, err := d.DeleteNode(ctx, ref.Node); err != nil {
		return err
	}
	return d.SQLite.Configure(ctx, ref, th, exclude)
}

func (d deletedMeanwhile) ConfigureEvery(ctx context.Context, own storage.SeriesRef, th *storage.Threshold, exclude bool) error {
	if _, err := d.DeleteNode(ctx, own.Node); err != nil {
		return err
	}
	return d.SQLite.ConfigureEvery(ctx, own, th, exclude)
}

// spec: node-removal.md#effects, thresholds.md#saving — a save from a form of a deleted
// series, left open or sent while the deletion runs, is a 404 and stores nothing.
func TestASaveForADeletedSeriesIsNotFound(t *testing.T) {
	form := url.Values{"direction": {"below"}, "warning": {"20GB"}, "critical": {""}, "anomalies": {"exclude"}}
	confirm := url.Values{"apply": {"confirm"}}
	for key, value := range form {
		confirm[key] = value
	}
	for name, one := range map[string]url.Values{"save": form, "confirm": confirm} {
		t.Run(name, func(t *testing.T) {
			left := withRemoved(t)
			send(t, left, forgetAddress, "", nil)
			if rec := send(t, left, removedSettings, "", one); rec.Code != http.StatusNotFound {
				t.Errorf("a form left open = %d, want 404", rec.Code)
			}
			racing := deletedMeanwhile{withRemoved(t)}
			if rec := send(t, racing, removedSettings, "", one); rec.Code != http.StatusNotFound {
				t.Errorf("a save during the deletion = %d, want 404", rec.Code)
			}
		})
	}
}

var everySeries = regexp.MustCompile(`<li class="every-series">([^<]*)</li>`)

// spec: node-removal.md#effects, thresholds.md#all — "Apply to every series" reaches nothing of a deleted node,
// and a name only it declared stays with the metric.
func TestTheOtherNodesKeepTheirSettingsAndNames(t *testing.T) {
	db := withRemoved(t)
	send(t, db, forgetAddress, "", nil)

	form := url.Values{"direction": {"below"}, "warning": {"20GB"}, "critical": {""}, "anomalies": {"show"}, "apply": {"every"}}
	body := send(t, db, strings.Replace(removedSettings, "server-c", "server-b", 1), "", form).Body.String()
	if got := everySeries.FindAllStringSubmatch(body, -1); len(got) != 1 || !strings.Contains(got[0][1], "server-b") {
		t.Errorf("the list to confirm = %v, want server-b's series alone", got)
	}
	if body := ask(t, db, "/debug?node=server-b").Body.String(); !strings.Contains(body, "Busy for five minutes") {
		t.Errorf("server-b's series lost the name server-c declared: %s", body)
	}
}
