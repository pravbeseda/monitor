// Package agent runs the sensors on a node and pushes their measurements to the hub
// (docs/specs/agent.md).
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/pravbeseda/monitor/internal/api"
	"github.com/pravbeseda/monitor/internal/sensor"
	"github.com/pravbeseda/monitor/internal/version"
)

const (
	// BufferLimit caps what an unreachable hub may cost in memory: days of readings on a
	// laptop that spends a week off the network.
	BufferLimit = 10_000

	// bootstrapTick is how often the agent asks until the hub tells it otherwise.
	bootstrapTick = 5 * time.Minute
)

// Client is the hub as the loop sees it.
type Client interface {
	Send(ctx context.Context, req api.Request) (api.Response, error)
}

// Options are the three local values a node holds, plus what the loop is built from.
type Options struct {
	Node    string
	Sensors []sensor.Sensor
	Client  Client
	Now     func() time.Time
}

// Agent is the tick loop. It holds the configuration the hub last delivered, when each
// sensor last collected, and whatever the hub has not accepted yet.
type Agent struct {
	node    string
	sensors []sensor.Sensor
	client  Client
	now     func() time.Time

	version   string
	config    configuration
	collected map[string]time.Time
	buffer    []api.Measurement
}

type configuration struct {
	baseTick    time.Duration
	filesystems []string
	skipMounts  []string
	sensors     map[string]sensorSetting
}

type sensorSetting struct {
	enabled     bool
	interval    time.Duration
	node        string
	sites       []api.Site
	journalLine bool
}

// New builds an agent that has no configuration yet: the first tick asks for one.
func New(opts Options) *Agent {
	return &Agent{
		node:      opts.Node,
		sensors:   opts.Sensors,
		client:    opts.Client,
		now:       opts.Now,
		config:    configuration{baseTick: bootstrapTick, sensors: map[string]sensorSetting{}},
		collected: map[string]time.Time{},
	}
}

// BaseTick is how long the loop waits between ticks.
func (a *Agent) BaseTick() time.Duration { return a.config.baseTick }

// Filesystems is the allow-list the disk sensor reads on every collection.
func (a *Agent) Filesystems() []string { return a.config.filesystems }

// SkipMounts are the mount-point prefixes the disk sensor leaves alone.
func (a *Agent) SkipMounts() []string { return a.config.skipMounts }

// Sites are the sites the hub last delivered in a sensor's entry.
func (a *Agent) Sites(sensor string) []api.Site { return a.config.sensors[sensor].sites }

// JournalLine is whether the hub last asked, in a sensor's entry, for the journal's last lines.
func (a *Agent) JournalLine(sensor string) bool { return a.config.sensors[sensor].journalLine }

// Run ticks until the context ends.
func (a *Agent) Run(ctx context.Context) error {
	for {
		if err := a.Tick(ctx); err != nil {
			slog.Error("tick failed", "error", err)
		}
		timer := time.NewTimer(a.BaseTick())
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Tick collects from every due sensor, posts what the hub has not accepted yet, and applies
// the configuration an answer carries.
func (a *Agent) Tick(ctx context.Context) error {
	now := a.now()
	a.buffer = append(a.buffer, a.collect(ctx, now)...)
	a.trimBuffer()
	dropOlderNotes(a.buffer)
	return a.deliver(ctx, now)
}

// deliver posts the buffer in as many requests as it takes, one when it is empty. It starts
// from the end, so that the hub does not judge a series by an old value between two requests
// (docs/specs/agent.md#delivering), and stops at a request worth repeating.
func (a *Agent) deliver(ctx context.Context, now time.Time) error {
	var failures []error
	for {
		req := a.request(now)
		resp, err := a.client.Send(ctx, req)
		if err != nil {
			failures = append(failures, fmt.Errorf("deliver to the hub: %w", err))
			if retryable(err) {
				break
			}
		} else if err := a.apply(resp); err != nil {
			failures = append(failures, err)
		}
		a.buffer = a.buffer[:len(a.buffer)-len(*req.Measurements)]
		if len(a.buffer) == 0 {
			a.buffer = nil
			break
		}
	}
	return errors.Join(failures...)
}

// request carries the end of the buffer: as much as the hub reads in one body, and at least
// one measurement, so that one too large for any request is refused alone.
func (a *Agent) request(now time.Time) api.Request {
	// An empty batch has to reach the hub as [] and not as null: a heartbeat carries no
	// measurements, but it does carry the field.
	part := []api.Measurement{}
	req := api.Request{
		Node:          a.node,
		AgentVersion:  version.Current,
		ConfigVersion: a.version,
		TS:            now.UTC().Format(time.RFC3339),
		Manifest:      a.manifest(),
		Measurements:  &part,
	}

	room := api.MaxBodyBytes - encodedSize(req)
	from := len(a.buffer)
	for from > 0 {
		room -= encodedSize(a.buffer[from-1])
		if room < 0 && from < len(a.buffer) {
			break
		}
		from--
		room-- // the comma before the next one
	}
	part = append(part, a.buffer[from:]...)
	return req
}

// encodedSize is what v takes in a request body. What cannot be encoded takes nothing here:
// sending it is what reports it.
func encodedSize(v any) int {
	encoded, _ := json.Marshal(v)
	return len(encoded)
}

// collect asks every enabled sensor whose interval has elapsed. A sensor that fails costs
// only its own reading.
func (a *Agent) collect(ctx context.Context, now time.Time) []api.Measurement {
	var out []api.Measurement
	for _, s := range a.sensors {
		setting, configured := a.config.sensors[s.Name()]
		if !configured || !setting.enabled {
			continue
		}
		if last, seen := a.collected[s.Name()]; seen {
			// By the wall clock, since the monotonic one stands still while the node sleeps;
			// a clock set back makes the sensor due instead of silent until it catches up.
			elapsed := now.Round(0).Sub(last)
			if elapsed >= 0 && elapsed < setting.interval {
				continue
			}
		}
		a.collected[s.Name()] = now

		measurements, err := a.collectOne(ctx, s)
		if err != nil {
			slog.Error("sensor failed", "sensor", s.Name(), "error", err)
		}
		name := s.Name()
		var node *string
		if setting.node != "" {
			node = &setting.node
		}
		for _, m := range measurements {
			value := m.Value
			out = append(out, api.Measurement{
				Metric: m.Metric,
				Labels: m.Labels,
				Value:  &value,
				TS:     m.TS.UTC().Format(time.RFC3339),
				Sensor: &name,
				Node:   node,
				Notes:  m.Notes,
			})
		}
	}
	return out
}

// dropOlderNotes clears the notes of every value in the batch but each series' newest: the
// hub keeps no other, and a batch kept for days would carry the same lines on every value
// (ADR 0060). Newest is by timestamp, as the hub judges it, and not by place in the batch: a
// clock set back while a batch is kept adds an older value after a newer one. Timestamps
// are RFC 3339 in UTC to the second, so they sort as strings; of two equal, the later kept.
func dropOlderNotes(batch []api.Measurement) {
	newest := map[string]int{}
	for i, m := range batch {
		key := seriesKey(m)
		if at, seen := newest[key]; !seen || m.TS >= batch[at].TS {
			newest[key] = i
		}
	}
	for i, m := range batch {
		if newest[seriesKey(m)] != i {
			batch[i].Notes = nil
		}
	}
}

// seriesKey tells one series from another inside a batch. json.Marshal sorts a map's keys,
// so equal labels always encode alike.
func seriesKey(m api.Measurement) string {
	labels, _ := json.Marshal(m.Labels)
	node := ""
	if m.Node != nil {
		node = *m.Node
	}
	return node + "\x00" + m.Metric + "\x00" + string(labels)
}

// collectOne gives one sensor half a tick to answer. A collection stuck in a system call
// keeps running — the kernel owns it — but the tick, and with it the heartbeat, does not
// wait for it.
func (a *Agent) collectOne(ctx context.Context, s sensor.Sensor) ([]sensor.Measurement, error) {
	budget := a.config.baseTick / 2
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	type answer struct {
		measurements []sensor.Measurement
		err          error
	}
	// Buffered, so an abandoned collection can finish and be garbage collected.
	done := make(chan answer, 1)
	go func() {
		measurements, err := s.Collect(ctx)
		done <- answer{measurements: measurements, err: err}
	}()

	select {
	case got := <-done:
		return got.measurements, got.err
	case <-ctx.Done():
		return nil, fmt.Errorf("no answer within %v: %w", budget, ctx.Err())
	}
}

// trimBuffer keeps the newest measurements: an old reading is the one worth losing.
func (a *Agent) trimBuffer() {
	if len(a.buffer) > BufferLimit {
		a.buffer = a.buffer[len(a.buffer)-BufferLimit:]
	}
}

func (a *Agent) manifest() []api.SensorStatus {
	manifest := make([]api.SensorStatus, 0, len(a.sensors))
	for _, s := range a.sensors {
		status := api.SensorStatus{Sensor: s.Name(), Applicable: s.Applicable()}
		if named, ok := s.(sensor.Named); ok {
			book := named.Names()
			status.Names, status.Families, status.Groups = declared(book.Metrics), declared(book.Families), declared(book.Groups)
		}
		if defaulted, ok := s.(sensor.Defaulted); ok {
			status.Thresholds = declared(wired(defaulted.Defaults()))
		}
		manifest = append(manifest, status)
	}
	return manifest
}

// declared is one map of a sensor's declarations as the wire carries it; a map of strings,
// or of finite defaults, always encodes, so the error is impossible.
func declared[V any](byID map[string]V) json.RawMessage {
	if len(byID) == 0 {
		return nil
	}
	encoded, _ := json.Marshal(byID)
	return encoded
}

// wired is a sensor's defaults as the wire carries them. One with a value JSON cannot hold
// is left out alone, as the hub would drop it (docs/specs/thresholds.md#defaults).
func wired(defaults map[string]sensor.Default) map[string]api.Default {
	out := make(map[string]api.Default, len(defaults))
	for metric, d := range defaults {
		if finite(d.Warning) && finite(d.Critical) {
			out[metric] = api.Default{Direction: string(d.Direction), Warning: d.Warning, Critical: d.Critical}
		}
	}
	return out
}

func finite(value *float64) bool {
	return value == nil || !math.IsNaN(*value) && !math.IsInf(*value, 0)
}

// apply replaces the configuration wholesale; one it cannot parse leaves the working one
// in place.
func (a *Agent) apply(resp api.Response) error {
	if resp.Config == nil || resp.ConfigVersion == "" || resp.ConfigVersion == a.version {
		return nil
	}
	parsed, err := parse(*resp.Config)
	if err != nil {
		return fmt.Errorf("configuration %s: %w", resp.ConfigVersion, err)
	}
	a.release(parsed)
	a.config = parsed
	a.version = resp.ConfigVersion
	return nil
}

// releaser is a sensor that holds something between collections — open files — and lets
// it go when the configuration stops running it, since it is no longer called to notice.
type releaser interface {
	Close()
}

func (a *Agent) release(next configuration) {
	for _, s := range a.sensors {
		held, ok := s.(releaser)
		if ok && a.config.sensors[s.Name()].enabled && !next.sensors[s.Name()].enabled {
			held.Close()
		}
	}
}

func parse(delivered api.AgentConfig) (configuration, error) {
	baseTick, err := time.ParseDuration(delivered.BaseTick)
	if err != nil {
		return configuration{}, fmt.Errorf("base_tick %q is not a duration", delivered.BaseTick)
	}
	out := configuration{
		baseTick:    baseTick,
		filesystems: delivered.Filesystems,
		skipMounts:  delivered.SkipMounts,
		sensors:     make(map[string]sensorSetting, len(delivered.Sensors)),
	}
	for name, s := range delivered.Sensors {
		interval, err := time.ParseDuration(s.Interval)
		if err != nil {
			return configuration{}, fmt.Errorf("sensor %s: interval %q is not a duration", name, s.Interval)
		}
		out.sensors[name] = sensorSetting{enabled: s.Enabled, interval: interval, node: s.Node, sites: s.Sites, journalLine: s.JournalLine}
	}
	return out, nil
}
