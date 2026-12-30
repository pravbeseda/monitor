package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pravbeseda/monitor/internal/evaluate"
)

// versionLength keeps the version short enough to read in a log line and long enough that
// two configurations do not collide.
const versionLength = 12

// resolve applies the layers of ADR 0010 — product default → node class → node — and
// returns the flat configuration for one node.
func resolve(f file, name string, entry fileNode) (Node, error) {
	builtin, custom, known := classLayers(f, entry.Class)
	if !known {
		return Node{}, fmt.Errorf("node %s: unknown class %q", name, entry.Class)
	}

	service := entry.Class == ServiceClass
	var secret string
	if why, tokenless := reservedFor[entry.Class]; tokenless {
		if entry.TokenEnv != "" {
			return Node{}, fmt.Errorf("node %s: a token_env would let an agent speak for it, and %s", name, why)
		}
	} else {
		var err error
		if secret, err = token(entry.TokenEnv); err != nil {
			return Node{}, fmt.Errorf("node %s: %w", name, err)
		}
	}

	baseTick, err := duration("base_tick", last(defaultBaseTick, f.BaseTick, custom.BaseTick, entry.BaseTick))
	if err != nil {
		return Node{}, fmt.Errorf("node %s: %w", name, err)
	}
	silenceAfter, err := duration("silence_after", last(builtin.SilenceAfter, custom.SilenceAfter))
	if err != nil {
		return Node{}, fmt.Errorf("class %s: %w", entry.Class, err)
	}

	filesystems := lastList(defaultFilesystems, f.Filesystems, custom.Filesystems, entry.Filesystems)
	if len(filesystems) == 0 {
		return Node{}, fmt.Errorf("node %s: filesystems is empty, so no volume would be collected", name)
	}

	skipMounts := lastList(defaultSkipMounts, f.SkipMounts, custom.SkipMounts, entry.SkipMounts)

	profile := lastList(builtin.Profile, custom.Profile)
	// The sites node's own tick carries nothing: its sensor runs on its hosts, whose ticks
	// deliverSites holds the interval to.
	sensorTick := baseTick
	if entry.Class == SitesClass {
		sensorTick = 0
	}
	sensors, err := resolveSensors(profile, sensorTick,
		[]map[string]fileSensor{defaultSensors, builtin.Sensors},
		[]map[string]fileSensor{forHost(entry.Class, f.Sensors), custom.Sensors, entry.Sensors})
	if err != nil {
		return Node{}, fmt.Errorf("node %s: %w", name, err)
	}
	if err := checkHost(fmt.Sprintf("node %s: ", name), service, sensors); err != nil {
		return Node{}, err
	}

	agent := Agent{BaseTick: baseTick, Filesystems: filesystems, SkipMounts: skipMounts, Sensors: sensors}
	version, err := version(agent)
	if err != nil {
		return Node{}, fmt.Errorf("node %s: %w", name, err)
	}

	// A sensor delivered as disabled collects nothing, so its series freeze: an interval
	// the agent never honours would only say they are fresh when they are not.
	intervals := make(map[string]time.Duration, len(sensors))
	for sensor, settings := range sensors {
		if settings.Enabled {
			intervals[sensor] = settings.Interval
		}
	}

	node := Node{
		Name:         name,
		Class:        entry.Class,
		Token:        secret,
		SilenceAfter: silenceAfter,
		AgentTarget:  last(f.AgentTarget.Value, custom.AgentTarget.Value, entry.AgentTarget.Value),
		Agent:        agent,
		Version:      version,
		target: evaluate.Target{
			Node:         name,
			SilenceAfter: silenceAfter,
			Intervals:    intervals,
		},
	}
	if service {
		if err := checkServiceNode(name, node); err != nil {
			return Node{}, err
		}
	}
	return node, nil
}

// classLayers returns the compiled-in class and the file's class of the same name. They
// are separate layers: the file's top-level sensor defaults sit between them.
func classLayers(f file, name string) (builtin, custom fileClass, known bool) {
	builtin, inCode := defaultClasses[name]
	custom, inFile := f.Classes[name]
	return builtin, custom, inCode || inFile
}

// resolveSensors is sensorSettings plus the one check that needs a final base tick: a
// sensor cannot collect faster than the tick that carries it. Only a fully resolved node
// has that tick, since every layer above may lower it. An interval the file wrote below it
// is refused; a compiled-in one is raised to it, so a release bringing a sensor cannot stop
// a hub that upgrades itself from starting.
func resolveSensors(profile []string, baseTick time.Duration, compiled, written []map[string]fileSensor) (map[string]Sensor, error) {
	sensors, err := sensorSettings(profile, slices.Concat(compiled, written)...)
	if err != nil {
		return nil, err
	}
	for _, name := range sorted(sensors) {
		settings := sensors[name]
		if settings.Interval >= baseTick {
			continue
		}
		if intervalWritten(written, name) {
			return nil, fmt.Errorf("sensor %s: interval %v is below the base tick %v",
				name, settings.Interval, baseTick)
		}
		settings.Interval = baseTick
		sensors[name] = settings
	}
	return sensors, nil
}

func intervalWritten(layers []map[string]fileSensor, sensor string) bool {
	for _, layer := range layers {
		if layer[sensor].Interval != "" {
			return true
		}
	}
	return false
}

// sensorSettings flattens the sensor layers, lowest first. A sensor is delivered when its
// class profile contains it or when some layer names it explicitly.
func sensorSettings(profile []string, layers ...map[string]fileSensor) (map[string]Sensor, error) {
	intervals := map[string]string{}
	enabled := map[string]bool{}
	journalLine := map[string]bool{}
	for _, layer := range layers {
		for _, sensor := range sorted(layer) {
			if layer[sensor].Interval != "" {
				intervals[sensor] = layer[sensor].Interval
			}
			if on := layer[sensor].Enabled; on != nil {
				enabled[sensor] = *on
			}
			// validateJournalLine let nothing but true and false through.
			if written := layer[sensor].JournalLine; written.Kind != 0 {
				journalLine[sensor] = strings.EqualFold(written.Value, "true")
			}
		}
	}

	delivered := map[string]bool{}
	for _, sensor := range profile {
		delivered[sensor] = true
	}
	for sensor := range enabled {
		delivered[sensor] = true
	}

	out := make(map[string]Sensor, len(delivered))
	for _, sensor := range sorted(delivered) {
		interval, err := duration(fmt.Sprintf("sensor %s: interval", sensor), intervals[sensor])
		if err != nil {
			return nil, err
		}
		on, set := enabled[sensor]
		out[sensor] = Sensor{Enabled: !set || on, Interval: interval, JournalLine: journalLine[sensor]}
	}
	return out, nil
}

// version is the SHA-256 of the delivered configuration, so it changes exactly when what
// the agent receives changes and needs nothing stored between restarts.
func version(a Agent) (string, error) {
	type sensorJSON struct {
		Enabled  bool   `json:"enabled"`
		Interval string `json:"interval"`
		// Empty for every sensor without parameters, so a release that adds them leaves
		// those configurations' versions as they were.
		Node        string `json:"node,omitempty"`
		Sites       []Site `json:"sites,omitempty"`
		JournalLine bool   `json:"journal_line,omitempty"`
	}
	payload := struct {
		BaseTick    string                `json:"base_tick"`
		Filesystems []string              `json:"filesystems"`
		SkipMounts  []string              `json:"skip_mounts"`
		Sensors     map[string]sensorJSON `json:"sensors"`
	}{
		BaseTick:    a.BaseTick.String(),
		Filesystems: a.Filesystems,
		SkipMounts:  a.SkipMounts,
		Sensors:     make(map[string]sensorJSON, len(a.Sensors)),
	}
	for name, sensor := range a.Sensors {
		payload.Sensors[name] = sensorJSON{
			Enabled: sensor.Enabled, Interval: sensor.Interval.String(), Node: sensor.Node, Sites: sensor.Sites,
			JournalLine: sensor.JournalLine,
		}
	}

	// json.Marshal sorts map keys, so the same configuration always hashes the same.
	canonical, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode configuration: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])[:versionLength], nil
}

func duration(key, value string) (time.Duration, error) {
	if value == "" {
		return 0, fmt.Errorf("%s is set at no layer", key)
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s: %q is not a duration", key, value)
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("%s: %q is not a positive duration", key, value)
	}
	return parsed, nil
}

// last returns the value of the most specific layer that sets one.
func last(layers ...string) string {
	var value string
	for _, layer := range layers {
		if layer != "" {
			value = layer
		}
	}
	return value
}

// lastList returns the list of the most specific layer that sets one; an empty list is a
// value, not an omission, so that it can be caught as a mistake.
func lastList(layers ...[]string) []string {
	var value []string
	for _, layer := range layers {
		if layer != nil {
			value = layer
		}
	}
	return value
}
