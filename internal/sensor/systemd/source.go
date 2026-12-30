package systemd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// lastEntries is how far back to look for an entry that shows anything.
// shortcut: a unit that ends in ten blank entries gets no line, read further back if one does.
const lastEntries = "10"

// systemSource asks the running system manager through systemctl, and the journal through
// journalctl.
type systemSource struct {
	runDir string
	// clock is the monotonic clock in microseconds, which systemd and the journal stamp with.
	clock func() uint64
	// Each runs the command it is named for with its arguments and returns what it printed.
	systemctl, journalctl func(ctx context.Context, args ...string) ([]byte, error)
}

// System returns the system manager of the machine the agent runs on.
func System() Source {
	return systemSource{runDir: "/run/systemd/system", clock: monotonic, systemctl: command("systemctl"), journalctl: command("journalctl")}
}

func monotonic() uint64 {
	var now unix.Timespec
	// It fails only for a clock the kernel does not have.
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &now)
	return uint64(now.Nano()) / 1000
}

// command runs name, and leaves it behind when its time is up: one stuck on a failing disk
// does not die when killed, and waiting for it would cost the whole collection.
func command(name string) func(ctx context.Context, args ...string) ([]byte, error) {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		var out []byte
		done := make(chan error, 1)
		go func() {
			printed, err := exec.CommandContext(ctx, name, args...).Output()
			out = printed
			done <- err
		}()
		select {
		case err := <-done:
			return out, err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s systemSource) Booted() bool {
	info, err := os.Stat(s.runDir)
	return err == nil && info.IsDir()
}

// FailedUnits reads the manager's own NFailedUnits property: one read, no unit listing.
func (s systemSource) FailedUnits(ctx context.Context) (int, error) {
	out, err := s.systemctl(ctx, "show", "--property=NFailedUnits", "--value")
	if err != nil {
		return 0, fmt.Errorf("systemctl show: %w", err)
	}
	return parse(string(out))
}

// ListFailed lists the failed units, then reads every one's properties in a single call: two
// reads however many failed. `--plain`, `--no-legend` and `--full` keep the list to one unit per
// line with its name in full, and `--` lets a name such as `-.mount` through as a name.
func (s systemSource) ListFailed(ctx context.Context) ([]Unit, error) {
	out, err := s.systemctl(ctx, "list-units", "--state=failed", "--plain", "--no-legend", "--full", "--no-pager")
	if err != nil {
		return nil, fmt.Errorf("systemctl list-units: %w", err)
	}
	names, err := parseList(string(out))
	if err != nil || len(names) == 0 {
		return nil, err
	}
	seen := s.clock()
	out, err = s.systemctl(ctx, append([]string{"show", "--property=Id,Result,InactiveExitTimestampMonotonic,ExecMainStartTimestampMonotonic", "--"}, names...)...)
	if err != nil {
		return nil, fmt.Errorf("systemctl show: %w", err)
	}
	shown, err := parseShow(string(out))
	if err != nil {
		return nil, err
	}
	units := make([]Unit, len(names))
	for i, name := range names {
		units[i] = shown[name]
		units[i].Name, units[i].seen = name, seen
	}
	return units, nil
}

// Written reads the newest entries of this boot that the unit's processes wrote. They are
// asked for backwards, since `--lines` counts from the start of a bounded range on some
// versions of journalctl, and compared with the start of the run on the monotonic clock: a
// bound given to journalctl is in seconds of a wall clock that may have been set since.
func (s systemSource) Written(ctx context.Context, unit Unit) ([]string, error) {
	if unit.began == 0 {
		return nil, nil
	}
	out, err := s.journalctl(ctx, "--quiet", "--no-pager", "--boot", "--reverse", "--lines="+lastEntries,
		"--output=json", "--output-fields=MESSAGE", "_SYSTEMD_UNIT="+unit.Name)
	if err != nil {
		return nil, fmt.Errorf("journalctl: %w", err)
	}
	return parseEntries(out, unit)
}

// parseEntries reads the messages of the entries the unit's failed run wrote, as journalctl
// prints them: a JSON object each, the newest first. Those written after the unit was seen
// failed may be of a run that began since. One without a message ends them, as journalctl
// leaves out one over 4 096 bytes, and what came before it is not the last thing written.
func parseEntries(out []byte, unit Unit) ([]string, error) {
	var messages []string
	for entries := json.NewDecoder(bytes.NewReader(out)); ; {
		var entry struct {
			At      uint64          `json:"__MONOTONIC_TIMESTAMP,string"`
			Message json.RawMessage `json:"MESSAGE"`
		}
		if err := entries.Decode(&entry); errors.Is(err, io.EOF) {
			return messages, nil
		} else if err != nil {
			return nil, fmt.Errorf("journalctl printed no entry: %w", err)
		}
		if entry.At > unit.seen {
			continue
		}
		text, printed := message(entry.Message)
		if entry.At < unit.began || !printed {
			return messages, nil
		}
		messages = append(messages, text)
	}
}

// message reads a journal field as journalctl writes it in JSON: a string, or the numbers of
// its bytes when it holds something unprintable, a colour code included.
func message(raw json.RawMessage) (string, bool) {
	var text *string
	if json.Unmarshal(raw, &text) == nil && text != nil {
		return *text, true
	}
	var codes []uint16
	if json.Unmarshal(raw, &codes) != nil || codes == nil {
		return "", false
	}
	octets := make([]byte, len(codes))
	for i, code := range codes {
		octets[i] = byte(code)
	}
	return string(octets), true
}

// parse reads NFailedUnits as systemctl show --value prints it: "3".
func parse(text string) (int, error) {
	failed, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || failed < 0 {
		return 0, fmt.Errorf("NFailedUnits %q is not a count", text)
	}
	return failed, nil
}

// parseList reads the unit names list-units prints, one to a line before its load, active
// and sub states. A bullet before the name, which systemctl prints on a terminal, is skipped.
func parseList(text string) ([]string, error) {
	var names []string
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && (fields[0] == "●" || fields[0] == "*") {
			fields = fields[1:]
		}
		if len(fields) == 0 {
			continue
		}
		// Every unit name ends in its type: `.service`, `.timer`, `.mount`.
		if !strings.Contains(fields[0], ".") {
			return nil, fmt.Errorf("list-units line %q names no unit", line)
		}
		names = append(names, fields[0])
	}
	return names, nil
}

// parseShow reads each unit's properties as show prints them, by unit name: a block of
// `key=value` lines per unit, blocks parted by a blank line, in no promised order. A run began
// when its main process started or, without one, when the unit left its rest (ADR 0063); zero,
// or what is no number, is a time not given.
func parseShow(text string) (map[string]Unit, error) {
	units := map[string]Unit{}
	for _, block := range strings.Split(text, "\n\n") {
		var unit Unit
		var mainStarted, leftRest uint64
		for _, line := range strings.Split(strings.TrimSpace(block), "\n") {
			if line == "" {
				continue
			}
			key, value, found := strings.Cut(line, "=")
			if !found {
				return nil, fmt.Errorf("show line %q is not a property", line)
			}
			switch key {
			case "Id":
				unit.Name = value
			case "Result":
				unit.Result = value
			case "ExecMainStartTimestampMonotonic":
				mainStarted, _ = strconv.ParseUint(value, 10, 64)
			case "InactiveExitTimestampMonotonic":
				leftRest, _ = strconv.ParseUint(value, 10, 64)
			}
		}
		unit.began = cmp.Or(mainStarted, leftRest)
		if unit.Name != "" {
			units[unit.Name] = unit
		}
	}
	return units, nil
}
