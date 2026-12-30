package ingest_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pravbeseda/monitor/internal/agent"
	"github.com/pravbeseda/monitor/internal/api"
	"github.com/pravbeseda/monitor/internal/config"
	"github.com/pravbeseda/monitor/internal/ingest"
	"github.com/pravbeseda/monitor/internal/sensor"
)

// Two web servers and the sites node, every name synthetic (ADR 0007).
const sitesConfig = `
nodes:
  laptop-a:
    class: laptop
    token_env: MONITOR_TOKEN_LAPTOP_A
  server-b:
    class: server
    token_env: MONITOR_TOKEN_SERVER_B
  server-d:
    class: server
    token_env: MONITOR_TOKEN_SERVER_D
  cloud:
    class: service
    sensors:
      gdrive: { enabled: true }
  sites:
    class: sites
    sites:
      blog-a: { host: server-b, log: /var/log/nginx/blog-a.access.log }
      shop-c: { host: server-d, log: /var/log/nginx/shop-c.access.log }
`

var serverB = strings.Repeat("synthetic-b-", 3)

func newSitesHandler(t *testing.T) (http.Handler, *spy) {
	t.Helper()
	store := &spy{}
	return ingest.NewHandler(loadSites(t, sitesConfig), store, func() time.Time { return received }), store
}

func loadSites(t *testing.T, body string) *config.Config {
	t.Helper()
	t.Setenv("MONITOR_TOKEN_SERVER_B", serverB)
	t.Setenv("MONITOR_TOKEN_SERVER_D", strings.Repeat("synthetic-d-", 3))
	for _, name := range []string{"MONITOR_GDRIVE_CLIENT_ID", "MONITOR_GDRIVE_CLIENT_SECRET", "MONITOR_GDRIVE_REFRESH_TOKEN"} {
		t.Setenv(name, "synthetic")
	}
	return loadConfig(t, body)
}

// fromServerB posts server-b's report carrying the given measurements.
func fromServerB(t *testing.T, h http.Handler, measurements ...string) int {
	t.Helper()
	body := fmt.Sprintf(`{"node": "server-b", "agent_version": "0.1.0", "config_version": "",
		"ts": "2026-08-28T10:00:00Z", "manifest": [], "measurements": [%s]}`, strings.Join(measurements, ","))
	return post(t, h, "Bearer "+serverB, body).Code
}

func site(node, labels string) string {
	field := ""
	if node != "" {
		field = `"node": ` + node + `, `
	}
	return `{` + field + `"metric": "site.pageviews_24h", "labels": ` + labels + `, "sensor": "access_log", "value": 3}`
}

const load = `{"metric": "load.avg_1m", "labels": {}, "value": 0.5}`

// spec: site-traffic.md#ingest — a host's measurement of a site it serves is stored under
// the sites node, beside the host's own.
func TestAHostReportsForTheSitesNode(t *testing.T) {
	h, store := newSitesHandler(t)
	if code := fromServerB(t, h, site(`"sites"`, `{"site": "blog-a"}`), load); code != http.StatusOK {
		t.Fatalf("status %d, want 200", code)
	}
	saved := store.saved[0]
	if saved.Node != "server-b" || len(saved.Measurements) != 2 {
		t.Fatalf("saved %+v", saved)
	}
	if got := saved.Measurements[0].Node; got != "sites" {
		t.Errorf("the site's measurement belongs to %q, want sites", got)
	}
	if got := saved.Measurements[1].Node; got != "" {
		t.Errorf("the host's own measurement belongs to %q, want the host", got)
	}
}

// spec: site-traffic.md#ingest — a measurement the host may not report, of a site it does not
// serve or for another node, is dropped alone and logged, and the configuration is still
// delivered.
// spec: ingest.md#storage — a valid request stores all but such a measurement.
func TestAMeasurementTheHostMayNotReportIsDropped(t *testing.T) {
	for name, c := range map[string]struct{ node, labels, logged string }{
		"another host's site":          {`"sites"`, `{"site": "shop-c"}`, "site=shop-c"},
		"an unknown site":              {`"sites"`, `{"site": "news-e"}`, "site=news-e"},
		"no site label":                {`"sites"`, `{}`, "labelled=false"},
		"another agent's node":         {`"server-d"`, `{"site": "blog-a"}`, "for=server-d site=blog-a"},
		"a service node":               {`"cloud"`, `{"site": "blog-a"}`, "for=cloud site=blog-a"},
		"the sites node's former name": {`"old-sites"`, `{"site": "blog-a"}`, "for=old-sites site=blog-a"},
	} {
		t.Run(name, func(t *testing.T) {
			logged := captureLog(t)
			h, store := newSitesHandler(t)
			rec := post(t, h, "Bearer "+serverB, fmt.Sprintf(`{"node": "server-b", "config_version": "",
				"ts": "2026-08-28T10:00:00Z", "measurements": [%s, %s]}`, site(c.node, c.labels), load))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d, want 200", rec.Code)
			}
			if got := store.saved[0].Measurements; len(got) != 1 || got[0].Metric != "load.avg_1m" {
				t.Errorf("stored %+v, want the host's own reading alone", got)
			}
			if !strings.Contains(rec.Body.String(), `"config"`) {
				t.Errorf("body %s, want the configuration delivered", rec.Body)
			}
			if text := logged.String(); !strings.Contains(text, "node=server-b") || !strings.Contains(text, c.logged) {
				t.Errorf("logged %q, want it to name server-b and %s", text, c.logged)
			}
		})
	}
}

// direct is an agent's hub without the transport, over a file the test can change.
type direct struct {
	hub  *ingest.Handler
	node config.Node
}

func (d *direct) Send(ctx context.Context, req api.Request) (api.Response, error) {
	return d.hub.Accept(ctx, d.node, req)
}

// reads is a sensor that reports one measurement on every collection.
type reads struct {
	name        string
	measurement sensor.Measurement
}

func (r reads) Name() string     { return r.name }
func (r reads) Applicable() bool { return true }
func (r reads) Collect(context.Context) ([]sensor.Measurement, error) {
	return []sensor.Measurement{r.measurement}, nil
}

// spec: site-traffic.md#ingest — a host outlives any change to the sites node in the hub's
// file: its own readings go on being stored, and its next request follows the new file.
func TestAHostFollowsAChangedSitesNode(t *testing.T) {
	withoutSites, entry, _ := strings.Cut(sitesConfig, "  sites:\n")
	for name, c := range map[string]struct {
		file   string
		stored []string // the node of each measurement the request after the change stores
	}{
		"taken out": {withoutSites, []string{""}},
		"renamed":   {withoutSites + "  web:\n" + entry, []string{"", "web"}},
		"its name given to a service node": {
			withoutSites + "  sites:\n    class: service\n    sensors:\n      gdrive: { enabled: true }\n", []string{""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, now := &spy{}, received
			hub := &direct{}
			restart := func(file string) {
				cfg := loadSites(t, file)
				hub.hub = ingest.NewHandler(cfg, store, func() time.Time { return now })
				hub.node, _ = cfg.Node("server-b")
			}
			restart(sitesConfig)
			host := agent.New(agent.Options{Node: "server-b", Client: hub, Now: func() time.Time { return now },
				Sensors: []sensor.Sensor{
					reads{"load", sensor.Measurement{Metric: "load.avg_1m", Value: 0.5}},
					reads{"access_log", sensor.Measurement{Metric: "site.pageviews_24h", Labels: map[string]string{"site": "blog-a"}, Value: 3}},
				}})
			tick := func() []string {
				store.saved = nil
				if err := host.Tick(context.Background()); err != nil {
					t.Fatalf("Tick: %v", err)
				}
				now = now.Add(time.Hour)
				var nodes []string
				for _, m := range store.saved[0].Measurements {
					nodes = append(nodes, m.Node)
				}
				return nodes
			}

			tick() // asks for the configuration
			if got := tick(); !slices.Equal(got, []string{"", "sites"}) {
				t.Fatalf("before the change the nodes stored for are %q", got)
			}
			restart(c.file)
			if got := tick(); !slices.Equal(got, []string{""}) {
				t.Errorf("the request on the old configuration stores for %q, want the host's own reading alone", got)
			}
			if got := tick(); !slices.Equal(got, c.stored) {
				t.Errorf("the request after it stores for %q, want %q", got, c.stored)
			}
		})
	}
}

// spec: site-traffic.md#ingest — however many measurements a request loses and whatever they
// name, the log takes one short line for it.
func TestARequestsDroppedMeasurementsAreLoggedInOneLine(t *testing.T) {
	logged := captureLog(t)
	h, store := newSitesHandler(t)
	batch := slices.Repeat([]string{site(`"`+strings.Repeat("n", 10_000)+`"`, `{"site": "`+strings.Repeat("s", 10_000)+`"}`)}, 20)
	batch = append(batch, site(`"sites"`, `{"site": "shop-c"}`), site(`"old-sites"`, `{"site": "blog-a"}`))

	if code := fromServerB(t, h, batch...); code != http.StatusOK {
		t.Fatalf("status %d, want 200", code)
	}

	if got := store.saved[0].Measurements; len(got) != 0 {
		t.Errorf("stored %d measurements, want none of them", len(got))
	}
	warning := ""
	for line := range strings.Lines(logged.String()) {
		if strings.Contains(line, "level=WARN") {
			warning += line
		}
	}
	if strings.Count(warning, "\n") != 1 || len(warning) > 500 ||
		!strings.Contains(warning, "dropped=22 for=nnn") || !strings.Contains(warning, "site=sss") {
		t.Errorf("warned in %d bytes, want one short line counting 22 and naming the first: %.600q", len(warning), warning)
	}
}

// spec: site-traffic.md#ingest — naming the requesting node is as without the field.
func TestNamingItselfIsAsWithoutTheField(t *testing.T) {
	h, store := newSitesHandler(t)
	if code := fromServerB(t, h, site(`"server-b"`, `{"site": "blog-a"}`)); code != http.StatusOK {
		t.Fatalf("status %d, want 200", code)
	}
	if got := store.saved[0].Measurements[0].Node; got != "" {
		t.Errorf("stored under %q, want the requesting node", got)
	}
}

// spec: site-traffic.md#ingest — a node that is not a string, or is empty, is a bad request.
// spec: ingest.md#validation
func TestAMalformedNodeIsABadRequest(t *testing.T) {
	for _, node := range []string{`""`, `5`, `["sites"]`} {
		h, store := newSitesHandler(t)
		if code := fromServerB(t, h, site(node, `{"site": "blog-a"}`)); code != http.StatusBadRequest {
			t.Errorf("node %s: status %d, want 400", node, code)
		}
		if len(store.saved) != 0 {
			t.Errorf("node %s: something was stored", node)
		}
	}
}
