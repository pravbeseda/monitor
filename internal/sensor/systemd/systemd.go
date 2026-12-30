// Package systemd reports how many units the system manager holds as failed, and names them
// (docs/specs/host-sensors.md).
package systemd

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pravbeseda/monitor/internal/names"
	"github.com/pravbeseda/monitor/internal/note"
	"github.com/pravbeseda/monitor/internal/sensor"
)

// Name is the sensor id the configuration and the manifest use.
const Name = "systemd"

const metricFailedUnits = "systemd.failed_units"

// minLine is the least room a note must have left for a unit's line to be worth showing.
const minLine = 10

// Source is what the sensor asks of the system manager.
type Source interface {
	// Booted reports whether systemd booted this machine.
	Booted() bool
	FailedUnits(ctx context.Context) (int, error)
	// ListFailed lists the failed units with the Result of each.
	ListFailed(ctx context.Context) ([]Unit, error)
	// Written is what the unit's own processes last wrote to the journal in the run that
	// failed, the newest entry first.
	Written(ctx context.Context, unit Unit) ([]string, error)
}

// Unit is one failed unit: its name, and its Result as systemd gives it, empty when it gives
// none.
type Unit struct {
	Name, Result string
	// began is when its last run did, in microseconds of the monotonic clock; zero when
	// systemd gives no time.
	began uint64
}

// Sensor reports the failed-unit count.
type Sensor struct {
	source Source
	// journalLine is whether a unit's note goes on with the last line it wrote (ADR 0063).
	journalLine func() bool
	now         func() time.Time
}

var _ sensor.Sensor = (*Sensor)(nil)

// New builds the sensor over the system manager, the configuration's journal_line, read at
// each collection, and the agent's clock.
func New(source Source, journalLine func() bool, now func() time.Time) *Sensor {
	return &Sensor{source: source, journalLine: journalLine, now: now}
}

// Name is the sensor id the configuration and the manifest use.
func (s *Sensor) Name() string { return Name }

// Names are what this sensor calls its metrics (docs/specs/metric-names.md).
func (s *Sensor) Names() names.Book { return sensor.Catalogued(metricFailedUnits) }

// Applicable is true where systemd booted the machine.
func (s *Sensor) Applicable() bool { return s.source.Booted() }

// Collect returns the count with a note per failed unit, or an error and nothing. Units that
// cannot be named leave the count standing without notes, beside the error; the collection
// running out of time costs the count too, as the agent drops a late one anyway. A journal
// that cannot be read costs lines only. Enabled
// where systemd does not run, it returns nothing and no error: the configuration, not the
// machine, is what is off.
func (s *Sensor) Collect(ctx context.Context) ([]sensor.Measurement, error) {
	if !s.source.Booted() {
		return nil, nil
	}
	failed, err := s.source.FailedUnits(ctx)
	if err != nil {
		return nil, fmt.Errorf("count failed units: %w", err)
	}
	count := sensor.Measurement{Metric: metricFailedUnits, Value: float64(failed), TS: s.now()}
	if failed == 0 {
		return []sensor.Measurement{count}, nil
	}
	units, err := s.source.ListFailed(ctx)
	if err != nil {
		err = fmt.Errorf("name failed units: %w", err)
		if ctx.Err() != nil {
			return nil, err
		}
		return []sensor.Measurement{count}, err
	}
	// As many as a measurement keeps, by name, byte by byte.
	slices.SortFunc(units, func(a, b Unit) int { return strings.Compare(a.Name, b.Name) })
	units = units[:min(len(units), note.MaxCount)]
	var lines map[string]string
	if s.journalLine() {
		lines, err = s.lastLines(ctx, units)
	}
	for _, unit := range units {
		count.Notes = append(count.Notes, noteOf(unit, lines[unit.Name]))
	}
	return []sensor.Measurement{count}, err
}

// lastLines are the last lines the units wrote in the runs that failed, by unit name. A unit
// started again meanwhile has none, since what was read may be the new run's words. The
// journal gets half of the time the collection has left, and asking systemd again half of the
// rest, so that neither ever costs the count.
func (s *Sensor) lastLines(ctx context.Context, units []Unit) (map[string]string, error) {
	lines, err := s.readLines(ctx, units)
	if len(lines) == 0 {
		return nil, err
	}
	bounded, cancel := halfOf(ctx)
	defer cancel()
	still, listErr := s.source.ListFailed(bounded)
	if listErr != nil {
		return nil, errors.Join(err, fmt.Errorf("name failed units again: %w", listErr))
	}
	for _, unit := range units {
		if !slices.Contains(still, unit) {
			delete(lines, unit.Name)
		}
	}
	return lines, err
}

// readLines reads the units' journals, and stops at the first that cannot be read, as what
// fails one fails the rest.
func (s *Sensor) readLines(ctx context.Context, units []Unit) (map[string]string, error) {
	ctx, cancel := halfOf(ctx)
	defer cancel()
	lines := map[string]string{}
	for _, unit := range units {
		// systemd refused to start it, so the last run it had is one that did not fail.
		if unit.Result == "resources" || unit.Result == "start-limit-hit" {
			continue
		}
		written, err := s.source.Written(ctx, unit)
		if err != nil {
			return lines, fmt.Errorf("read the journal of %s: %w", unit.Name, err)
		}
		if line := lastLine(written); line != "" {
			lines[unit.Name] = line
		}
	}
	return lines, nil
}

// halfOf bounds ctx to half of the time it has left.
func halfOf(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, bounded := ctx.Deadline()
	if !bounded {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, time.Until(deadline)/2)
}

// escapes are a terminal's escape sequences: colours, cursor moves, character sets.
var escapes = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|[ -/]*[0-~])`)

// lastLine is the newest entry that shows anything, as one line: its first line that does,
// and of one drawn over itself, as a progress bar is, what was drawn last.
func lastLine(written []string) string {
	for _, entry := range written {
		for _, line := range strings.Split(escapes.ReplaceAllString(entry, ""), "\n") {
			for _, drawn := range slices.Backward(strings.Split(line, "\r")) {
				if text := names.OneLine(drawn); text != "" {
					return text
				}
			}
		}
	}
	return ""
}

// noteOf is a unit's name, in parentheses its result, and the line it wrote, no longer than a
// note may be: the line is cut first, then the name
// (docs/specs/host-sensors.md#the-last-line-a-failed-unit-wrote).
func noteOf(unit Unit, line string) string {
	suffix := ""
	if unit.Result != "" {
		suffix = " (" + unit.Result + ")"
	}
	text := cut(unit.Name, note.MaxLength-utf8.RuneCountInString(suffix)) + suffix
	room := note.MaxLength - utf8.RuneCountInString(text) - len(": ")
	if line == "" || room < minLine {
		return text
	}
	return text + ": " + cut(line, room)
}

// cut is text in at most limit characters, a cut marked by an ellipsis.
func cut(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:max(limit-1, 0)]) + "…"
}
