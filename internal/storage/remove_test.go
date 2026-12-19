package storage

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"
)

// keptEverywhere stores something of node in every table that names one.
func keptEverywhere(t *testing.T, db *SQLite, node string) {
	t.Helper()
	ctx := context.Background()
	failing := flagRef(node, "web", "copy")
	subject := Subject{Node: node, Metric: failing.Metric, Labels: failing.Labels}
	submit(t, db, declaring(node, map[string]Threshold{failing.Metric: failedDefault}, flag(failing, 1), free("/", 5e9)))
	configure(t, db, bytesRef(node, "/"), &Threshold{Direction: Below, Warning: value(10e9)}, true)
	if err := db.ApplyTransition(ctx, transition(subject, tickOne, "ok", "warning")); err != nil {
		t.Fatalf("ApplyTransition: %v", err)
	}
	if err := db.OpenAnomaly(ctx, started(subject, tickOne)); err != nil {
		t.Fatalf("OpenAnomaly: %v", err)
	}
}

// rowsOf counts node's rows in every table of the schema that has a node column, so a table
// a later migration adds is counted without anybody remembering to.
func rowsOf(t *testing.T, db *SQLite, node string) map[string]int {
	t.Helper()
	rows, err := db.db.Query(`
		SELECT m.name FROM sqlite_master AS m JOIN pragma_table_info(m.name) AS c
		WHERE m.type = 'table' AND c.name = 'node'`)
	if err != nil {
		t.Fatalf("read the schema: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatalf("read the schema: %v", err)
		}
		tables = append(tables, table)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the schema: %v", err)
	}
	out := map[string]int{}
	for _, table := range tables {
		var count int
		if err := db.db.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE node = ?`, table), node).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		out[table] = count
	}
	return out
}

func deleteNode(t *testing.T, db *SQLite, node string) bool {
	t.Helper()
	deleted, err := db.DeleteNode(context.Background(), node)
	if err != nil {
		t.Fatalf("DeleteNode: %v", err)
	}
	return deleted
}

// spec: node-removal.md#delete — everything stored for the node goes, whichever table holds
// it, and every other node is as it was.
func TestDeletingANodeLeavesNothingOfItAndEveryOtherNode(t *testing.T) {
	db := open(t)
	keptEverywhere(t, db, "server-c")
	keptEverywhere(t, db, "server-b")
	before := rowsOf(t, db, "server-b")
	for table, count := range rowsOf(t, db, "server-c") {
		if count == 0 {
			t.Fatalf("%s holds nothing of server-c, so this test would not see it left behind: store something in keptEverywhere", table)
		}
	}

	if !deleteNode(t, db, "server-c") {
		t.Fatal("DeleteNode said there was nothing to delete")
	}
	for table, count := range rowsOf(t, db, "server-c") {
		if count != 0 {
			t.Errorf("%s still holds %d rows of the deleted node", table, count)
		}
	}
	if after := rowsOf(t, db, "server-b"); !maps.Equal(after, before) {
		t.Errorf("server-b holds %v after the deletion, want %v", after, before)
	}
}

// spec: node-removal.md#delete — a node already deleted, or never stored, is nothing to delete.
func TestDeletingANodeTheHubDoesNotHold(t *testing.T) {
	db := open(t)
	keptEverywhere(t, db, "server-c")
	if deleteNode(t, db, "server-d") {
		t.Error("a node never stored was deleted")
	}
	deleteNode(t, db, "server-c")
	if deleteNode(t, db, "server-c") {
		t.Error("a node already deleted was deleted again")
	}
}

// spec: node-removal.md#delete — a deletion that cannot be completed deletes nothing, and
// works when asked again.
func TestAFailedDeletionDeletesNothing(t *testing.T) {
	for _, table := range slices.Sorted(maps.Keys(rowsOf(t, open(t), ""))) {
		t.Run(table, func(t *testing.T) {
			db := open(t)
			keptEverywhere(t, db, "server-c")
			before := rowsOf(t, db, "server-c")
			if _, err := db.db.Exec(`CREATE TRIGGER refuse BEFORE DELETE ON ` + table + ` BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
				t.Fatalf("create the trigger: %v", err)
			}
			if _, err := db.DeleteNode(context.Background(), "server-c"); err == nil {
				t.Fatal("DeleteNode succeeded over a refusing table")
			}
			if after := rowsOf(t, db, "server-c"); !maps.Equal(after, before) {
				t.Errorf("a failed deletion left %v, want %v", after, before)
			}
			if _, err := db.db.Exec(`DROP TRIGGER refuse`); err != nil {
				t.Fatalf("drop the trigger: %v", err)
			}
			if !deleteNode(t, db, "server-c") {
				t.Error("the deletion asked again found nothing")
			}
		})
	}
}

// spec: node-removal.md#effects — a save that reaches the store after its series was deleted
// is refused and leaves nothing behind, "Confirm" included.
func TestASaveForADeletedSeriesStoresNothing(t *testing.T) {
	ref := bytesRef("server-c", "/")
	th := &Threshold{Direction: Below, Warning: value(10e9)}
	for name, save := range map[string]func(*SQLite) error{
		"a save":    func(db *SQLite) error { return db.Configure(context.Background(), ref, th, true) },
		"a confirm": func(db *SQLite) error { return db.ConfigureEvery(context.Background(), ref, th, true) },
	} {
		t.Run(name, func(t *testing.T) {
			db := open(t)
			keptEverywhere(t, db, "server-c")
			keptEverywhere(t, db, "server-b")
			deleteNode(t, db, "server-c")
			before := thresholdOf(t, db, bytesRef("server-b", "/"))

			if err := save(db); !errors.Is(err, ErrNoSeries) {
				t.Fatalf("the save answered %v, want ErrNoSeries", err)
			}
			for table, count := range rowsOf(t, db, "server-c") {
				if count != 0 {
					t.Errorf("%s holds %d rows of the deleted node after a save", table, count)
				}
			}
			expectThreshold(t, db, bytesRef("server-b", "/"), before)
		})
	}
}

// spec: node-removal.md#effects — a node deleted and reporting again is a new one: its series
// are seeded anew, whatever was set before, its history is what its agent sends from then on,
// readings it had kept included, and no earlier change is told of it.
func TestADeletedNodeReportingAgainIsNew(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	keptEverywhere(t, db, "server-c")
	failing := flagRef("server-c", "web", "copy")
	configure(t, db, failing, nil, true)
	deleteNode(t, db, "server-c")

	kept := free("/", 6e9)
	kept.TS = collected.Add(-time.Hour)
	submit(t, db, declaring("server-c", map[string]Threshold{failing.Metric: failedDefault}, flag(failing, 0), kept))

	points := collect(t, db.Points(ctx, bytesRef("server-c", "/"), time.Time{}, tickTwo))
	if len(points) != 1 || points[0].Value != 6e9 || !points[0].TS.Equal(kept.TS) {
		t.Errorf("points = %+v, want the one sent after the deletion alone", points)
	}

	expectThreshold(t, db, failing, &failedDefault)
	expectThreshold(t, db, bytesRef("server-c", "/"), nil)
	if excluded(t, db, failing) || excluded(t, db, bytesRef("server-c", "/")) {
		t.Error("an exclusion set before the deletion is back")
	}
	events, err := db.EventsBetween(ctx, time.Time{}, tickTwo)
	if err != nil || len(events) != 0 {
		t.Errorf("EventsBetween = %+v, %v; want none", events, err)
	}
	anomalies, err := db.AnomaliesSince(ctx, time.Time{})
	if err != nil || len(anomalies) != 0 {
		t.Errorf("AnomaliesSince = %+v, %v; want none", anomalies, err)
	}
}
