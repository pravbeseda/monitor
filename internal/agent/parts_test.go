package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pravbeseda/monitor/internal/agent"
	"github.com/pravbeseda/monitor/internal/api"
	"github.com/pravbeseda/monitor/internal/config"
	"github.com/pravbeseda/monitor/internal/ingest"
	"github.com/pravbeseda/monitor/internal/sensor"
	"github.com/pravbeseda/monitor/internal/storage"
)

const bodyCap = 1 << 20 // docs/specs/ingest.md#validation

// pile is count measurements of about half a kilobyte each, numbered in the order they were
// collected: 5000 of them take three requests.
func pile(count int) []sensor.Measurement {
	out := make([]sensor.Measurement, count)
	for i := range out {
		out[i] = reading("disk.free_bytes", float64(i))
		out[i].Labels = map[string]string{"mount": "/" + strings.Repeat("a", 400)}
	}
	return out
}

// agentHolding is an agent whose next tick collects batch, once.
func agentHolding(t *testing.T, h *hub, batch []sensor.Measurement) (*agent.Agent, *clock) {
	t.Helper()
	c := &clock{at: start}
	answers := h.answers
	h.answers = []answer{{response: configure("v1", "5m", map[string]api.SensorConfig{"disk": {Enabled: true, Interval: "5m"}})}}
	a := newAgent(t, h, c, &once{stub{name: "disk", measurements: batch}})
	if err := a.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	h.requests, h.answers = nil, answers
	c.advance(5 * time.Minute)
	return a, c
}

// once is a stub that has something to say on its first collection only.
type once struct{ stub }

func (o *once) Collect(ctx context.Context) ([]sensor.Measurement, error) {
	defer func() { o.measurements = nil }()
	return o.stub.Collect(ctx)
}

func values(requests ...api.Request) []float64 {
	var out []float64
	for _, req := range requests {
		for _, m := range measurements(req) {
			out = append(out, *m.Value)
		}
	}
	return out
}

// wantRun fails unless got is every number from first up to, but not including, end.
func wantRun(t *testing.T, what string, got []float64, first, end int) {
	t.Helper()
	if len(got) != end-first {
		t.Fatalf("%s: %d measurements, want %d", what, len(got), end-first)
	}
	for i, value := range got {
		if value != float64(first+i) {
			t.Fatalf("%s: measurement %d is number %v, want %d", what, i, value, first+i)
		}
	}
}

func size(t *testing.T, req api.Request) int {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return len(body)
}

// spec: agent.md#delivering — a batch too large for one request arrives whole in one tick, in
// as few requests as hold it, those collected last first.
func TestABatchTooLargeForOneRequestIsPostedInParts(t *testing.T) {
	h := &hub{}
	a, _ := agentHolding(t, h, pile(5000))

	if err := a.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if len(h.requests) != 3 {
		t.Fatalf("requests = %d, want the batch in 3 parts", len(h.requests))
	}
	end := 5000
	for i, req := range h.requests {
		got := values(req)
		wantRun(t, "part", got, end-len(got), end)
		end -= len(got)

		if n := size(t, req); n > bodyCap {
			t.Errorf("part %d is %d bytes, over the hub's %d", i+1, n, bodyCap)
		}
		if last := i == len(h.requests)-1; !last {
			fuller := append(measurements(req), measurements(req)[0])
			req.Measurements = &fuller
			if n := size(t, req); n <= bodyCap {
				t.Errorf("part %d had room for one more measurement: %d bytes with it", i+1, n)
			}
		}
	}
	if end != 0 {
		t.Errorf("%d measurements were never posted", end)
	}

	h.requests = nil
	if err := a.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(h.requests) != 1 || len(values(h.last())) != 0 {
		t.Errorf("the next tick posted %d requests, want one empty: everything was accepted", len(h.requests))
	}
}

// spec: agent.md#delivering — a part the hub could not take ends the tick's posting; it and
// the parts behind it wait for the next tick, and an accepted one is not sent again.
func TestAPartTheHubCouldNotTakeWaitsWithTheRest(t *testing.T) {
	tests := map[string]error{
		"the hub is down":       api.StatusError{Status: http.StatusInternalServerError},
		"the hub is busy":       api.StatusError{Status: http.StatusTooManyRequests},
		"the network is absent": errors.New("dial tcp: no route to host"),
	}

	for name, failure := range tests {
		t.Run(name, func(t *testing.T) {
			h := &hub{answers: []answer{{}, {err: failure}, {}}}
			a, c := agentHolding(t, h, pile(5000))

			if err := a.Tick(context.Background()); err == nil {
				t.Fatal("Tick reported success while a part was not taken")
			}
			if len(h.requests) != 2 {
				t.Fatalf("requests = %d, want none after the part that failed", len(h.requests))
			}
			unsent := 5000 - len(values(h.requests[0]))

			h.requests = nil
			c.advance(5 * time.Minute)
			if err := a.Tick(context.Background()); err != nil {
				t.Fatalf("Tick: %v", err)
			}
			if len(h.requests) != 2 {
				t.Fatalf("requests = %d, want the rest in 2 parts", len(h.requests))
			}
			wantRun(t, "the rest", values(h.requests[1], h.requests[0]), 0, unsent)
		})
	}
}

// spec: agent.md#delivering — a part the hub refuses is lost alone.
func TestARefusedPartIsDroppedAlone(t *testing.T) {
	h := &hub{answers: []answer{{err: api.StatusError{Status: http.StatusBadRequest}}, {}}}
	a, c := agentHolding(t, h, pile(5000))

	if err := a.Tick(context.Background()); err == nil {
		t.Error("Tick reported success while a part was refused")
	}
	if len(h.requests) != 3 {
		t.Fatalf("requests = %d, want the parts after the refused one posted too", len(h.requests))
	}
	wantRun(t, "after the refusal", values(h.requests[2], h.requests[1]), 0, 5000-len(values(h.requests[0])))

	h.requests = nil
	c.advance(5 * time.Minute)
	if err := a.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := values(h.requests...); len(got) != 0 {
		t.Errorf("the next tick posted %d measurements, want the refused part dropped", len(got))
	}
}

// spec: agent.md#delivering — a refused part is logged even when a later one fails too: its
// measurements are gone for good.
func TestEveryPartThatFailedIsReported(t *testing.T) {
	h := &hub{answers: []answer{
		{err: api.StatusError{Status: http.StatusBadRequest}},
		{err: api.StatusError{Status: http.StatusInternalServerError}},
	}}
	a, _ := agentHolding(t, h, pile(5000))

	err := a.Tick(context.Background())
	for _, status := range []string{"400", "500"} {
		if err == nil || !strings.Contains(err.Error(), status) {
			t.Errorf("Tick = %v, want it to report the %s", err, status)
		}
	}
}

// spec: agent.md#delivering — a measurement no request can hold costs only itself.
func TestAMeasurementTooLargeForARequestIsDroppedAlone(t *testing.T) {
	batch := []sensor.Measurement{reading("a", 0), reading("b", 1), reading("c", 2)}
	batch[1].Labels = map[string]string{"mount": strings.Repeat("a", bodyCap)}
	h := &hub{answers: []answer{{}, {err: api.StatusError{Status: http.StatusRequestEntityTooLarge}}, {}}}
	a, _ := agentHolding(t, h, batch)

	if err := a.Tick(context.Background()); err == nil {
		t.Error("Tick reported success while a measurement was refused")
	}

	if len(h.requests) != 3 {
		t.Fatalf("requests = %d, want the large measurement in one of its own", len(h.requests))
	}
	for i, want := range []int{2, 1, 0} {
		wantRun(t, "request", values(h.requests[i]), want, want+1)
	}
}

// spec: agent.md#applying-configuration — a configuration that arrives between two parts is
// delivered once.
func TestPartsAfterAConfigurationNameItsVersion(t *testing.T) {
	h := &hub{answers: []answer{{response: configure("v2", "10m", nil)}, {}}}
	a, _ := agentHolding(t, h, pile(5000))

	if err := a.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if len(h.requests) != 3 {
		t.Fatalf("requests = %d, want 3 parts", len(h.requests))
	}
	for i, want := range []string{"v1", "v2", "v2"} {
		if got := h.requests[i].ConfigVersion; got != want {
			t.Errorf("part %d names configuration %q, want %q", i+1, got, want)
		}
	}
}

// spec: agent.md#applying-configuration — a configuration the agent cannot parse costs no
// measurement.
func TestABrokenConfigurationDoesNotStopTheParts(t *testing.T) {
	h := &hub{answers: []answer{{response: configure("v2", "soon", nil)}}}
	a, _ := agentHolding(t, h, pile(5000))

	if err := a.Tick(context.Background()); err == nil {
		t.Error("Tick reported success with a configuration it could not parse")
	}
	if len(h.requests) != 3 {
		t.Errorf("requests = %d, want all 3 parts posted", len(h.requests))
	}
}

// spec: agent.md#delivering — a full buffer of disk readings reaches a real hub whole.
func TestAFullBufferReachesTheHub(t *testing.T) {
	token := strings.Repeat("synthetic-", 4)
	t.Setenv("MONITOR_TOKEN_LAPTOP_A", token)
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	body := "nodes:\n  laptop-a:\n    class: laptop\n    token_env: MONITOR_TOKEN_LAPTOP_A\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(file)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	store, err := storage.OpenSQLite(filepath.Join(dir, "monitor.db"))
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	defer func() { _ = store.Close() }()
	c := &clock{at: start}
	server := httptest.NewServer(ingest.NewHandler(cfg, store, c.now))
	defer server.Close()

	labels := map[string]string{"mount": "/", "fs": "apfs", "removable": "false"}
	batch := make([]sensor.Measurement, agent.BufferLimit)
	for i := range batch {
		batch[i] = sensor.Measurement{Metric: "disk.free_bytes", Labels: labels, Value: 123456789012,
			TS: start.Add(time.Duration(i-len(batch)) * time.Second)}
	}
	a := agent.New(agent.Options{
		Node:    "laptop-a",
		Sensors: []sensor.Sensor{&once{stub{name: "disk", measurements: batch}}},
		Client:  agent.NewHTTPClient(server.URL, token, time.Minute),
		Now:     c.now,
	})
	for range 2 { // the first asks for the configuration
		if err := a.Tick(context.Background()); err != nil {
			t.Fatalf("Tick: %v", err)
		}
	}

	stored := 0
	ref := storage.SeriesRef{Node: "laptop-a", Metric: "disk.free_bytes", Labels: labels}
	for _, err := range store.Points(context.Background(), ref, start.Add(-24*time.Hour), start) {
		if err != nil {
			t.Fatalf("read points: %v", err)
		}
		stored++
	}
	if stored != agent.BufferLimit {
		t.Errorf("the hub stored %d measurements, want all %d", stored, agent.BufferLimit)
	}
}
