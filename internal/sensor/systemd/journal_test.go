package systemd_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pravbeseda/monitor/internal/names"
	"github.com/pravbeseda/monitor/internal/note"
	"github.com/pravbeseda/monitor/internal/sensor/systemd"
)

// withLines collects from source with journal_line on and returns the count's notes.
func withLines(t *testing.T, source systemd.Source) ([]string, error) {
	t.Helper()
	got, err := systemd.New(source, on, time.Now).Collect(context.Background())
	if len(got) != 1 {
		t.Fatalf("Collect = %+v, %v; want the count", got, err)
	}
	return got[0].Notes, err
}

func failed(name, result string) systemd.Unit { return systemd.Unit{Name: name, Result: result} }

// spec: host-sensors.md#failed-units — with journal_line, a unit's note goes on with the last
// line the unit wrote; written lists a unit's entries, the newest first.
func TestCollectAddsTheLastLineAUnitWrote(t *testing.T) {
	for _, c := range []struct {
		name    string
		unit    systemd.Unit
		written []string
		want    string
	}{
		{"after the Result", failed("a.service", "exit-code"), []string{"error 504", "starting"}, "a.service (exit-code): error 504"},
		{"no Result", failed("a.service", ""), []string{"error 504"}, "a.service: error 504"},
		{"nothing written", failed("a.service", "exit-code"), nil, "a.service (exit-code)"},
		{"colours and a tab", failed("a.service", "exit-code"), []string{"\x1b[1;31merror\x1b[0m\t504\x1b(B\x1b[m"}, "a.service (exit-code): error 504"},
		{"a progress bar", failed("a.service", "exit-code"), []string{"10%\r90%\rerror 504\r"}, "a.service (exit-code): error 504"},
		{"colour codes alone at the end", failed("a.service", "exit-code"), []string{"\x1b[0m", "  ", "error 504"}, "a.service (exit-code): error 504"},
		{"one entry of several lines", failed("a.service", "exit-code"), []string{"\nerror 504\n  at line 7\n", "starting"}, "a.service (exit-code): error 504"},
		{"what a note may not hold", failed("a.service", "exit-code"), []string{"error\u202e\u2028 \x07504\xff"}, "a.service (exit-code): error 504\ufffd"},
	} {
		notes, err := withLines(t, fake{booted: true, failed: 1, units: []systemd.Unit{c.unit}, written: map[string][]string{c.unit.Name: c.written}})
		if err != nil || !slices.Equal(notes, []string{c.want}) {
			t.Errorf("%s: %q, %v; want %q", c.name, notes, err, c.want)
		}
		for _, text := range notes {
			if !names.ValidLine(text, note.MaxLength) {
				t.Errorf("%s: the hub would drop %q", c.name, text)
			}
		}
	}
}

// spec: host-sensors.md#failed-units — a start systemd refused is no run: the unit's journal,
// which holds the words of a run that succeeded, is not quoted.
func TestCollectQuotesNoRunThatDidNotFail(t *testing.T) {
	for _, result := range []string{"resources", "start-limit-hit"} {
		notes, err := withLines(t, fake{booted: true, failed: 1, units: []systemd.Unit{failed("a.service", result)},
			written: map[string][]string{"a.service": {"done"}}})
		if want := "a.service (" + result + ")"; err != nil || !slices.Equal(notes, []string{want}) {
			t.Errorf("%s: %q, %v; want %q", result, notes, err, want)
		}
	}
}

// spec: host-sensors.md#failed-units — the line is cut to what the name and the Result leave
// of a note's 128 characters, and left out where that is fewer than 10.
func TestCollectCutsTheLineAndNotTheName(t *testing.T) {
	const suffix = " (exit-code)"
	// named is a unit whose name and Result leave room characters for a line after ": ".
	named := func(room int) string {
		return strings.Repeat("x", note.MaxLength-room-len(": ")-len(suffix)-len(".service")) + ".service"
	}
	line := strings.Repeat("ы", 200)
	for _, c := range []struct {
		room int
		want string
	}{
		{50, ": " + strings.Repeat("ы", 49) + "…"},
		{10, ": " + strings.Repeat("ы", 9) + "…"},
		{9, ""},
		{0, ""},
	} {
		unit := named(c.room)
		notes, err := withLines(t, fake{booted: true, failed: 1, units: []systemd.Unit{failed(unit, "exit-code")}, written: map[string][]string{unit: {line}}})
		if want := unit + suffix + c.want; err != nil || !slices.Equal(notes, []string{want}) {
			t.Errorf("%d characters left: %q, %v; want %q", c.room, notes, err, want)
		}
	}
	fits := strings.Repeat("y", note.MaxLength-len("a.service (exit-code): "))
	notes, _ := withLines(t, fake{booted: true, failed: 1, units: []systemd.Unit{failed("a.service", "exit-code")}, written: map[string][]string{"a.service": {fits}}})
	if len(notes) != 1 || !strings.HasSuffix(notes[0], fits) || utf8.RuneCountInString(notes[0]) != note.MaxLength {
		t.Errorf("a line that just fits: %q, want it whole", notes)
	}
}

// spec: host-sensors.md#failed-units — 25 failed units: the first 20 by name have their
// lines, and no other unit's journal is read.
func TestCollectReadsTheJournalOfTheNamedUnitsOnly(t *testing.T) {
	var units []systemd.Unit
	written := map[string][]string{}
	for i := 25; i > 0; i-- {
		name := fmt.Sprintf("unit-%02d.service", i)
		units, written[name] = append(units, failed(name, "exit-code")), []string{fmt.Sprintf("error %d", i)}
	}
	var read []string
	notes, err := withLines(t, fake{booted: true, failed: 25, units: units, written: written, read: &read})
	if err != nil || len(notes) != note.MaxCount || notes[0] != "unit-01.service (exit-code): error 1" || notes[19] != "unit-20.service (exit-code): error 20" {
		t.Fatalf("notes = %q, %v; want the first 20 by name with their lines", notes, err)
	}
	if len(read) != note.MaxCount || read[19] != "unit-20.service" {
		t.Errorf("read the journal of %q, want the 20 named units", read)
	}
}

// spec: host-sensors.md#failed-units — without journal_line the notes are names and results,
// and no journal is read.
func TestCollectReadsNoJournalUnlessAsked(t *testing.T) {
	var read []string
	_, notes, err := notesOf(t, fake{booted: true, failed: 1, units: []systemd.Unit{failed("a.service", "exit-code")},
		written: map[string][]string{"a.service": {"secret"}}, read: &read})
	if err != nil || !slices.Equal(notes, []string{"a.service (exit-code)"}) || read != nil {
		t.Fatalf("notes = %q, %v, journals read %q; want the name and the Result alone", notes, err, read)
	}
}

// spec: host-sensors.md#failed-units — a journal that cannot be read costs its unit's line
// and the lines after it, never the count, the names or the results.
func TestCollectKeepsTheNotesWhenTheJournalCannotBeRead(t *testing.T) {
	broken := errors.New("exit status 1")
	notes, err := withLines(t, fake{booted: true, failed: 3,
		units:   []systemd.Unit{failed("c.service", "timeout"), failed("b.service", "exit-code"), failed("a.service", "exit-code")},
		written: map[string][]string{"a.service": {"error 504"}, "c.service": {"error 505"}},
		broken:  map[string]error{"b.service": broken}})
	want := []string{"a.service (exit-code): error 504", "b.service (exit-code)", "c.service (timeout)"}
	if !errors.Is(err, broken) || !slices.Equal(notes, want) {
		t.Fatalf("notes = %q, %v; want %q and the error", notes, err, want)
	}
}

// spec: host-sensors.md#failed-units — a journal that does not answer is given up while the
// collection still has time to answer.
func TestCollectGivesASlowJournalHalfTheTimeLeft(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	source := fake{booted: true, failed: 1, units: []systemd.Unit{failed("a.service", "exit-code")}, slow: true}
	got, err := systemd.New(source, on, time.Now).Collect(ctx)
	if ctx.Err() != nil {
		t.Fatalf("the journal took all the time the collection had")
	}
	if !errors.Is(err, context.DeadlineExceeded) || len(got) != 1 || got[0].Value != 1 || !slices.Equal(got[0].Notes, []string{"a.service (exit-code)"}) {
		t.Fatalf("got %+v, %v; want the count, the name and the Result beside the error", got, err)
	}
}

// spec: host-sensors.md#failed-units — systemd not saying whether the units were started again
// costs their lines, never the count, the names or the results.
func TestCollectDropsTheLinesItCannotVouchFor(t *testing.T) {
	broken := errors.New("exit status 1")
	notes, err := withLines(t, fake{booted: true, failed: 1, units: []systemd.Unit{failed("a.service", "exit-code")},
		written: map[string][]string{"a.service": {"error 504"}}, listed: new(int), relistErr: broken})
	if !errors.Is(err, broken) || !slices.Equal(notes, []string{"a.service (exit-code)"}) {
		t.Fatalf("notes = %q, %v; want the name and the Result beside the error", notes, err)
	}
}

// spec: host-sensors.md#failed-units — systemd not answering the second time is given up while
// the collection still has time to answer.
func TestCollectGivesUpAskingAgainInTime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	source := fake{booted: true, failed: 1, units: []systemd.Unit{failed("a.service", "exit-code")},
		written: map[string][]string{"a.service": {"error 504"}}, listed: new(int), relistSlow: true}
	got, err := systemd.New(source, on, time.Now).Collect(ctx)
	if ctx.Err() != nil {
		t.Fatalf("asking again took all the time the collection had")
	}
	if !errors.Is(err, context.DeadlineExceeded) || len(got) != 1 || !slices.Equal(got[0].Notes, []string{"a.service (exit-code)"}) {
		t.Fatalf("got %+v, %v; want the count, the name and the Result beside the error", got, err)
	}
}
