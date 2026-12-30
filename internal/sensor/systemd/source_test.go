package systemd

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// spec: host-sensors.md#applicability — booted with systemd means the run directory is a
// directory, as sd_booted tests.
func TestBootedChecksTheRunDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	file := filepath.Join(root, "file")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{dir: true, file: false, filepath.Join(root, "missing"): false} {
		if got := (systemSource{runDir: path}).Booted(); got != want {
			t.Errorf("Booted with %s = %v, want %v", filepath.Base(path), got, want)
		}
	}
}

// spec: host-sensors.md#failed-units — the manager's own count, as systemctl prints it.
func TestParseFailedUnits(t *testing.T) {
	for text, want := range map[string]int{"0\n": 0, "3\n": 3} {
		if got, err := parse(text); err != nil || got != want {
			t.Errorf("parse(%q) = %v, %v; want %d", text, got, err, want)
		}
	}
	for _, text := range []string{"", "three\n", "-1\n"} {
		if _, err := parse(text); err == nil {
			t.Errorf("parse(%q) succeeded, want an error", text)
		}
	}
}

// spec: host-sensors.md#failed-units — the failed units as list-units prints them: the first
// field of each line, a marker before it skipped, the root mount's `-.mount` included.
func TestParseFailedList(t *testing.T) {
	text := "backup-a.service loaded failed failed Backup of site A\n" +
		"● b.timer loaded failed failed Hourly B\n" +
		"-.mount loaded failed failed Root Mount\n\n"
	got, err := parseList(text)
	if want := []string{"backup-a.service", "b.timer", "-.mount"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("parseList = %q, %v; want %q", got, err, want)
	}
	if got, err := parseList(""); err != nil || len(got) != 0 {
		t.Errorf("parseList of nothing = %q, %v; want none", got, err)
	}
	if _, err := parseList("UNIT LOAD ACTIVE SUB DESCRIPTION\n"); err == nil {
		t.Errorf("parseList read a line that names no unit")
	}
}

// spec: host-sensors.md#failed-units — the results as show prints them, whatever the order
// of the units or of their properties; an absent or empty Result is none.
func TestParseResults(t *testing.T) {
	text := "Result=timeout\nId=b.timer\n\nId=backup-a.service\nResult=exit-code\n\nId=c.target\n\nId=d.service\nResult=\n"
	got, err := parseShow(text)
	want := map[string]Unit{"b.timer": {Name: "b.timer", Result: "timeout"}, "backup-a.service": {Name: "backup-a.service", Result: "exit-code"},
		"c.target": {Name: "c.target"}, "d.service": {Name: "d.service"}}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("parseShow = %v, %v; want %v", got, err, want)
	}
	if _, err := parseShow("Id=a.service\nnonsense\n"); err == nil {
		t.Errorf("parseShow read a line that is not a property")
	}
}

// printing is a source whose systemctl answers list-units and show with the given text, and
// records what show was asked.
func printing(list, show string, showErr error, asked *[]string) systemSource {
	return systemSource{systemctl: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "list-units" {
			return []byte(list), nil
		}
		*asked = args
		return []byte(show), showErr
	}}
}

// spec: host-sensors.md#failed-units — each listed unit with its Result, whatever order show
// prints them in, the root mount `-.mount` passed as a name and not as an option.
func TestListFailedJoinsTheUnitsAndTheirResults(t *testing.T) {
	var asked []string
	source := printing("-.mount loaded failed failed Root Mount\nb.timer loaded failed failed B\n",
		"Id=b.timer\nResult=timeout\nInactiveExitTimestampMonotonic=0\n\n"+
			"ExecMainStartTimestampMonotonic=7000001\nResult=exit-code\nInactiveExitTimestampMonotonic=9000000\nId=-.mount\n", nil, &asked)
	got, err := source.ListFailed(context.Background())
	want := []Unit{{Name: "-.mount", Result: "exit-code", began: 7000001}, {Name: "b.timer", Result: "timeout"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("ListFailed = %+v, %v; want %+v", got, err, want)
	}
	if !slices.Equal(asked, []string{"show", "--property=Id,Result,InactiveExitTimestampMonotonic,ExecMainStartTimestampMonotonic", "--", "-.mount", "b.timer"}) {
		t.Errorf("show was asked %q, want each property a note is made from, and the names after --", asked)
	}
}

// spec: host-sensors.md#failed-units — none listed: nothing shown, no error; show failing is
// an error.
func TestListFailedWithNoneOrABrokenShow(t *testing.T) {
	var asked []string
	if got, err := printing("", "", nil, &asked).ListFailed(context.Background()); err != nil || got != nil || asked != nil {
		t.Errorf("none listed: %+v, %v, show asked %q; want nothing", got, err, asked)
	}
	broken := errors.New("exit status 1")
	if _, err := printing("a.service loaded failed failed A\n", "", broken, &asked).ListFailed(context.Background()); !errors.Is(err, broken) {
		t.Errorf("a failing show: %v, want its error", err)
	}
}

// spec: host-sensors.md#failed-units — a run began when its main process started, and when the
// unit left its rest only where it has no such process: after a restart that is the end of the
// run before, or of this one.
func TestARunBeganWhenItsMainProcessStarted(t *testing.T) {
	for text, want := range map[string]uint64{
		"InactiveExitTimestampMonotonic=5000\nExecMainStartTimestampMonotonic=5100\n": 5100,
		"ExecMainStartTimestampMonotonic=5100\nInactiveExitTimestampMonotonic=5000\n": 5100,
		"InactiveExitTimestampMonotonic=9000\nExecMainStartTimestampMonotonic=7000\n": 7000,
		"InactiveExitTimestampMonotonic=9000\nExecMainStartTimestampMonotonic=0\n":    9000,
		"InactiveExitTimestampMonotonic=9000\n":                                       9000,
		"InactiveExitTimestampMonotonic=0\n":                                          0,
		"Result=exit-code\n":                                                          0,
	} {
		got, err := parseShow("Id=a.service\n" + text)
		if err != nil || got["a.service"].began != want {
			t.Errorf("%q: began at %d, %v; want %d", text, got["a.service"].began, err, want)
		}
	}
	if got, err := parseShow("Id=a.service\nResult=timeout\nInactiveExitTimestampMonotonic=n/a\n"); err != nil || got["a.service"] != (Unit{Name: "a.service", Result: "timeout"}) {
		t.Errorf("a time that is not one: %+v, %v; want the name and the Result without it", got, err)
	}
}

// journal is a source whose journalctl prints text, and records what it was asked.
func journal(text string, err error, asked *[]string) systemSource {
	return systemSource{journalctl: func(_ context.Context, args ...string) ([]byte, error) {
		*asked = args
		return []byte(text), err
	}}
}

// spec: host-sensors.md#failed-units — what the unit wrote since its run began, the newest
// first: text or, where journalctl cannot print it as text, bytes. An earlier run's entries
// are left out, one a microsecond before it included, and an entry journalctl leaves out for
// its size hides those before it.
func TestWrittenReadsTheRunThatFailed(t *testing.T) {
	const newest = `{"__MONOTONIC_TIMESTAMP":"9000","MESSAGE":[27,91,48,109]}` + "\n"
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		{"text and bytes", newest + `{"MESSAGE":"error 504","__MONOTONIC_TIMESTAMP":"5000","_PID":"7"}` + "\n", []string{"\x1b[0m", "error 504"}},
		{"an earlier run", newest + `{"__MONOTONIC_TIMESTAMP":"4999","MESSAGE":"done"}` + "\n", []string{"\x1b[0m"}},
		{"too long to print", newest + `{"__MONOTONIC_TIMESTAMP":"8000","MESSAGE":null}` + "\n" + `{"__MONOTONIC_TIMESTAMP":"7000","MESSAGE":"before"}` + "\n", []string{"\x1b[0m"}},
		{"an entry with no text", `{"__MONOTONIC_TIMESTAMP":"8000"}` + "\n" + `{"__MONOTONIC_TIMESTAMP":"7000","MESSAGE":"before"}` + "\n", nil},
		{"nothing", "", nil},
	} {
		var asked []string
		got, err := journal(c.text, nil, &asked).Written(context.Background(), Unit{Name: "a@b.service", began: 5000})
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
		if !slices.Equal(asked, []string{"--quiet", "--no-pager", "--boot", "--reverse", "--lines=10", "--output=json", "--output-fields=MESSAGE", "_SYSTEMD_UNIT=a@b.service"}) {
			t.Errorf("%s: journalctl was asked %q, want this boot's newest entries of the unit's processes, as JSON", c.name, asked)
		}
	}
}

// spec: host-sensors.md#failed-units — no time the unit started at: no run to quote, and no
// journal read. A journal that fails, or prints what is not an entry, is an error.
func TestWrittenWithNoRunOrABrokenJournal(t *testing.T) {
	var asked []string
	if got, err := journal(`{"__MONOTONIC_TIMESTAMP":"1","MESSAGE":"done"}`, nil, &asked).Written(context.Background(), Unit{Name: "a.service"}); err != nil || got != nil || asked != nil {
		t.Errorf("no start: %q, %v, asked %q; want nothing", got, err, asked)
	}
	unit := Unit{Name: "a.service", began: 5000}
	broken := errors.New("exit status 1")
	if _, err := journal("", broken, &asked).Written(context.Background(), unit); !errors.Is(err, broken) {
		t.Errorf("a failing journalctl: %v, want its error", err)
	}
	for _, text := range []string{"-- No entries --\n", `{"__MONOTONIC_TIMESTAMP":"soon","MESSAGE":"x"}`} {
		if got, err := journal(text, nil, &asked).Written(context.Background(), unit); err == nil {
			t.Errorf("Written read %q as %q", text, got)
		}
	}
}

// spec: host-sensors.md#failed-units — a command that outlives its kill, as one stuck on a
// failing disk does, is left behind when its time is up, so it cannot cost the count. Here the
// shell dies and its child holds the output open.
func TestACommandIsLeftBehindWhenItsTimeIsUp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := command("sh")(ctx, "-c", "sleep 3 & wait")
	if took := time.Since(started); !errors.Is(err, context.DeadlineExceeded) || took > 2*time.Second {
		t.Errorf("answered %v after %v, want the deadline's error at once", err, took)
	}
	if out, err := command("echo")(context.Background(), "three"); err != nil || string(out) != "three\n" {
		t.Errorf("echo printed %q, %v", out, err)
	}
}

// spec: host-sensors.md#failed-units — a unit started again while the units were being read
// has no line, whether it failed again, which its new start shows, or runs: what was read may be
// the new run's. One left alone keeps its line.
func TestAUnitStartedAgainWhileReadHasNoLine(t *testing.T) {
	const before = "Id=a.service\nResult=exit-code\nExecMainStartTimestampMonotonic=5000\n\nId=b.service\nResult=exit-code\nExecMainStartTimestampMonotonic=6000\n"
	for name, c := range map[string]struct{ list, show, want string }{
		"left alone":   {"a.service x\nb.service x\n", before, "a.service (exit-code): words"},
		"failed again": {"a.service x\nb.service x\n", strings.Replace(before, "=5000", "=8000", 1), "a.service (exit-code)"},
		"running":      {"b.service x\n", "Id=b.service\nResult=exit-code\nExecMainStartTimestampMonotonic=6000\n", "a.service (exit-code)"},
	} {
		read := false
		source := systemSource{
			runDir: t.TempDir(),
			systemctl: func(_ context.Context, args ...string) ([]byte, error) {
				list, show := "a.service x\nb.service x\n", before
				if read {
					list, show = c.list, c.show
				}
				switch {
				case args[0] == "list-units":
					return []byte(list), nil
				case slices.Contains(args, "--property=NFailedUnits"):
					return []byte("2\n"), nil
				}
				return []byte(show), nil
			},
			journalctl: func(context.Context, ...string) ([]byte, error) {
				read = true
				return []byte(`{"__MONOTONIC_TIMESTAMP":"9000","MESSAGE":"words"}`), nil
			},
		}
		got, err := New(source, func() bool { return true }, time.Now).Collect(context.Background())
		if want := []string{c.want, "b.service (exit-code): words"}; err != nil || len(got) != 1 || !slices.Equal(got[0].Notes, want) {
			t.Errorf("%s: %+v, %v; want the notes %q", name, got, err, want)
		}
	}
}
