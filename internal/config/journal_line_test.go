package config_test

import (
	"strings"
	"testing"

	"github.com/pravbeseda/monitor/internal/config"
)

// server is a node that runs systemd, with room for its own sensors below it.
const server = `
nodes:
  server-b:
    class: server
    token_env: MONITOR_TOKEN_LAPTOP_A
`

func journalLine(value string) string { return "systemd: { journal_line: " + value + " }" }

// spec: hub-config.md#resolution — systemd's journal_line: off unless a layer sets it, the
// most specific layer winning, and no switch for the sensor itself.
func TestResolveLayersJournalLine(t *testing.T) {
	top := func(v string) string { return "\nsensors:\n  " + journalLine(v) + "\n" }
	class := func(v string) string { return "\nclasses:\n  server:\n    sensors:\n      " + journalLine(v) + "\n" }
	own := func(v string) string { return "    sensors:\n      " + journalLine(v) + "\n" }
	for name, c := range map[string]struct {
		body string
		want bool
	}{
		"no layer sets it":                {server, false},
		"the top level sets it":           {server + top("true"), true},
		"the class wins over the top":     {server + top("true") + class("false"), false},
		"the class sets it":               {server + class("true"), true},
		"the node wins over the class":    {server + own("false") + class("true"), false},
		"the node sets it, its class not": {server + own("true"), true},
	} {
		t.Run(name, func(t *testing.T) {
			got := node(t, load(t, c.body), "server-b").Agent.Sensors["systemd"]
			if !got.Enabled || got.JournalLine != c.want {
				t.Errorf("systemd = %+v, want it enabled with journal_line %v", got, c.want)
			}
		})
	}

	outside := node(t, load(t, minimal+"    sensors:\n      "+journalLine("true")+"\n"), "laptop-a").Agent.Sensors
	if got, delivered := outside["systemd"]; delivered {
		t.Errorf("journal_line alone delivered systemd outside the profile: %+v", got)
	}
}

// spec: hub-config.md#startup — journal_line that is neither true nor false, has no value,
// or stands in another sensor's entry is refused at every layer, naming the key and where.
func TestLoadRejectsAMisplacedOrUnreadableJournalLine(t *testing.T) {
	places := map[string]func(entry string) string{
		"": func(e string) string { return server + "\nsensors:\n  " + e + "\n" },
		"class cluster": func(e string) string {
			return server + "\nclasses:\n  cluster:\n    silence_after: 10m\n    sensors:\n      " + e + "\n"
		},
		"node server-b": func(e string) string { return server + "    sensors:\n      " + e + "\n" },
	}
	entries := map[string]string{
		journalLine("soon"):             "systemd",
		journalLine("1"):                "systemd",
		journalLine(`"true"`):           "systemd",
		journalLine("[true]"):           "systemd",
		journalLine("!!bool typo"):      "systemd",
		journalLine("!!bool 1"):         "systemd",
		journalLine(""):                 "systemd",
		"disk: { journal_line: true }":  "disk",
		"disk: { journal_line: false }": "disk",
	}
	for where, body := range places {
		for entry, sensor := range entries {
			t.Run(where+" "+entry, func(t *testing.T) {
				t.Setenv(tokenEnv, token)
				_, err := config.Load(write(t, body(entry)))
				if err == nil {
					t.Fatalf("Load accepted %s", entry)
				}
				for _, want := range []string{"journal_line", sensor, where} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error = %q, want it to name %q", err, want)
					}
				}
			})
		}
	}
}

// spec: hub-config.md#configuration-version — journal_line reaches the agent, so it changes
// the version of the nodes it reaches and of no other, and `false` is the same as not set.
func TestVersionChangesWithJournalLine(t *testing.T) {
	t.Setenv("MONITOR_TOKEN_SERVER_B", strings.Repeat("synthetic-b-", 3))
	both := minimal + "  server-b:\n    class: server\n    token_env: MONITOR_TOKEN_SERVER_B\n"
	before := load(t, both)
	on := load(t, both+"    sensors:\n      "+journalLine("true")+"\n")
	off := load(t, both+"    sensors:\n      "+journalLine("false")+"\n")

	if node(t, before, "server-b").Version == node(t, on, "server-b").Version {
		t.Errorf("server-b's version did not change with its journal_line")
	}
	if node(t, before, "laptop-a").Version != node(t, on, "laptop-a").Version {
		t.Errorf("laptop-a's version changed with server-b's journal_line")
	}
	if node(t, before, "server-b").Version != node(t, off, "server-b").Version {
		t.Errorf("journal_line: false changed the version of a node that had none")
	}
}

// spec: hub-config.md#configuration-version — a release that brings a parameter leaves the
// version of a node whose file does not set it. The literal is what hubs gave this file before
// journal_line; it names every delivered value, so no default can move it.
func TestAReleaseWithANewParameterKeepsTheVersion(t *testing.T) {
	cfg := load(t, `
base_tick: 5m
filesystems: [ext4]
skip_mounts: []
classes:
  server:
    profile: [disk, systemd]
    sensors:
      disk: { interval: 15m }
      systemd: { interval: 15m }
nodes:
  server-b:
    class: server
    token_env: MONITOR_TOKEN_LAPTOP_A
`)
	if got := node(t, cfg, "server-b").Version; got != "a4e4d096c540" {
		t.Errorf("version = %s, want a4e4d096c540", got)
	}
}
