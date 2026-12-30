// Package api is the hub's wire format: the ingest contract the agent writes and the hub
// reads (docs/specs/ingest.md), and the pieces every /api/v1 endpoint shares.
package api

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/pravbeseda/monitor/internal/names"
)

// MetricID is the shape of every metric id on the wire: ingest refuses one that does not
// match, and a query cannot name one no request could have stored.
var MetricID = regexp.MustCompile(`^[a-z0-9_.]+$`)

// TimeLayout is how the API writes an instant: RFC 3339 in UTC, to the millisecond. It is
// the wire's own contract, free to differ from the resolution storage keeps.
const TimeLayout = "2006-01-02T15:04:05.000Z"

// MaxBodyBytes is the largest request body ingest reads: 1 MiB. The agent splits a batch
// that would not fit.
const MaxBodyBytes = 1 << 20

// The wire format of docs/specs/ingest.md. Unknown fields are ignored, so an older hub
// accepts a newer agent's request.

// Request is what an agent posts on every tick.
type Request struct {
	Node          string         `json:"node"`
	AgentVersion  string         `json:"agent_version"`
	ConfigVersion string         `json:"config_version"`
	TS            string         `json:"ts"`
	Manifest      []SensorStatus `json:"manifest"`
	// A pointer tells an absent list from an empty one: empty is valid, absent is not.
	Measurements *[]Measurement `json:"measurements"`
}

// SensorStatus is one line of the manifest: a sensor the build contains, what it says its
// metrics and their families are called (docs/specs/metric-names.md), and the thresholds it
// declares by default (docs/specs/thresholds.md#defaults).
type SensorStatus struct {
	Sensor     string `json:"sensor"`
	Applicable bool   `json:"applicable"`
	// Names and Families map an id to its name per locale. They stay raw until ingest reads
	// them, so that a malformed one is dropped alone instead of refusing the request.
	Names    json.RawMessage `json:"names,omitempty"`
	Families json.RawMessage `json:"families,omitempty"`
	// Groups maps a family to the label it is grouped by, raw for the same reason.
	Groups json.RawMessage `json:"groups,omitempty"`
	// Thresholds maps a metric to its default threshold, raw for the same reason.
	Thresholds json.RawMessage `json:"thresholds,omitempty"`
}

// Default is a threshold a sensor declares for a metric it produces: a direction, below or
// above, and up to two values in the series' own unit (docs/specs/thresholds.md#model).
type Default struct {
	Direction string   `json:"direction"`
	Warning   *float64 `json:"warning,omitempty"`
	Critical  *float64 `json:"critical,omitempty"`
}

// Declared is what Names and Families hold: an id, then its name by locale.
type Declared map[string]names.Text

// Measurement is one reading on the wire.
type Measurement struct {
	Metric string            `json:"metric"`
	Labels map[string]string `json:"labels"`
	Value  *float64          `json:"value"`
	TS     string            `json:"ts"`
	// Sensor names what produced this reading, and is what staleness is measured
	// against (docs/specs/evaluation.md#freezing). It is absent from an agent too old to
	// send it, which leaves that series aged by the longest interval among the sensors its
	// node runs rather than by its own (ADR 0034); a pointer tells that silence apart from
	// an empty name, which is refused.
	Sensor *string `json:"sensor,omitempty"`
	// Node names the node the reading belongs to when it is not the request's: the sites
	// node, for a site the requesting node hosts (ADR 0045). A pointer tells it absent from
	// empty, which is refused.
	Node *string `json:"node,omitempty"`
	// Notes are short lines about this one value (ADR 0060).
	Notes Notes `json:"notes,omitempty"`
}

// Notes are a measurement's notes on the wire. A field that is not a list of strings reads
// as none rather than as an error: a note never costs the value it came with
// (docs/specs/ingest.md#notes).
type Notes []string

// UnmarshalJSON reads a list of strings, and anything else as no notes.
func (n *Notes) UnmarshalJSON(data []byte) error {
	var list []string
	if json.Unmarshal(data, &list) != nil {
		list = nil
	}
	*n = list
	return nil
}

// Response carries the configuration only when the agent's version differs from the
// hub's; otherwise both fields are omitted and the body is {}.
type Response struct {
	ConfigVersion string       `json:"config_version,omitempty"`
	Config        *AgentConfig `json:"config,omitempty"`
}

// AgentConfig is the flat configuration the agent applies as it arrives.
type AgentConfig struct {
	BaseTick    string                  `json:"base_tick"`
	Filesystems []string                `json:"filesystems"`
	SkipMounts  []string                `json:"skip_mounts"`
	Sensors     map[string]SensorConfig `json:"sensors"`
}

// SensorConfig is one sensor's slot in that configuration. Beside when it runs, it may
// carry the sensor's own parameters (ADR 0044).
type SensorConfig struct {
	Enabled  bool   `json:"enabled"`
	Interval string `json:"interval"`
	// Node is the node the sensor's measurements belong to, when not the agent's own.
	Node string `json:"node,omitempty"`
	// Sites are access_log's: the sites this node serves (docs/specs/site-traffic.md).
	Sites []Site `json:"sites,omitempty"`
	// JournalLine is systemd's: quote the last line a failed unit wrote (ADR 0063).
	JournalLine bool `json:"journal_line,omitempty"`
}

// Site is one site a host serves: the name its series carry and the path of its log.
type Site struct {
	Name string `json:"name"`
	Log  string `json:"log"`
}

// ErrorBody is what every refused request answers with.
type ErrorBody struct {
	Error string `json:"error"`
}

// StatusError is a hub answer that was not 200: its status, and the message its ErrorBody
// carried.
type StatusError struct {
	Status  int
	Message string
}

func (e StatusError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("the hub answered %d", e.Status)
	}
	return fmt.Sprintf("the hub answered %d: %s", e.Status, e.Message)
}

// FormatDuration writes what an operator would write: 5m rather than 5m0s.
func FormatDuration(d time.Duration) string {
	text := d.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}
