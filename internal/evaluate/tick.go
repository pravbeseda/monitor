package evaluate

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pravbeseda/monitor/internal/names"
	"github.com/pravbeseda/monitor/internal/storage"
)

// sendTimeout is how long a channel is given to answer. A notifier that does not return
// cannot hold evaluation open: the send is abandoned, counted as a failure, and the event
// is delivered again on a later tick.
var sendTimeout = 10 * time.Second

// Evaluator runs the hub's evaluation pass. Nothing else adds to the event log
// (ADR 0015), and only the deletion of a removed node takes from it (ADR 0061): silence,
// levels, the daily repeat and the digest are one pass on one clock, never a step inside an
// ingest request.
type Evaluator struct {
	store    Store
	notifier Notifier
	norms    NormReader
	now      func() time.Time
	// targets is the configuration as evaluation reads it, resolved once at startup: the
	// file is never re-read while the hub runs.
	targets  []Target
	schedule Schedule
	// started is where the digest window begins on a database that has never digested,
	// and where the hub's latest outage ends.
	started time.Time
	// running keeps two passes from overlapping. A tick that would start while the
	// previous one is still going gives way rather than queueing behind it.
	running atomic.Bool
}

// Options is what the hub hands the evaluator at startup. Everything here is resolved
// once: the configuration file is never re-read while the hub runs.
type Options struct {
	Store    Store
	Notifier Notifier
	// Norms is what anomalies are judged against (ADR 0042).
	Norms   NormReader
	Targets []Target
	Digest  Schedule
	// Started is when this hub started, which is where the digest window begins on a
	// database that has never digested — history is never replayed — and where the hub's
	// latest outage ends: the hub's own downtime is no node's silence.
	Started time.Time
	// Now is the clock the pass reads. A tick is idempotent at a fixed instant.
	Now func() time.Time
}

// New builds the evaluator the hub ticks.
func New(o Options) *Evaluator {
	return &Evaluator{
		store:    o.Store,
		notifier: o.Notifier,
		norms:    o.Norms,
		now:      o.Now,
		targets:  o.Targets,
		schedule: o.Digest,
		started:  o.Started,
	}
}

// Tick runs one pass against one consistent view of the data, taken at the instant it
// evaluates for: a measurement that arrives while a tick is running belongs to the next
// tick, never to half of this one.
func (e *Evaluator) Tick(ctx context.Context) error {
	if !e.running.CompareAndSwap(false, true) {
		slog.Warn("evaluation tick skipped: the previous pass is still running")
		return nil
	}
	defer e.running.Store(false)

	// The hub is up whether or not the rest of the pass succeeds
	// (docs/specs/evaluation.md#node-silence).
	if err := e.store.SetLastTickAt(ctx, e.now()); err != nil {
		return err
	}

	// The window is opened before anything is recorded: a pass that stops halfway must
	// not leave an event behind with no digest window reaching back over it.
	since, err := e.openDigestWindow(ctx)
	if err != nil {
		return err
	}

	snapshot, err := e.store.Snapshot(ctx, instantLevels())
	if err != nil {
		return err
	}
	now := e.now()
	newest := make(map[string]storage.Transition, len(snapshot.Newest))
	for _, event := range snapshot.Newest {
		if key, err := event.Key(); err == nil {
			newest[key] = event
		}
	}

	subjects := Subjects(e.targets, snapshot, now)
	watch := e.counted(subjects, snapshot)
	if err := e.forget(ctx, subjects, snapshot); err != nil {
		return err
	}
	for _, subject := range subjects {
		// A hub asked to stop evaluates no further subject; what it already recorded
		// stays recorded, and the next start picks the rest up.
		if err := ctx.Err(); err != nil {
			return err
		}
		key, err := subject.Key()
		if err != nil {
			slog.Error("identify a subject", "node", subject.Node, "metric", subject.Metric, "error", err)
			continue
		}
		// Stale values judge nothing, so a frozen subject writes no state and no event —
		// but a message recorded from fresh values and never delivered is still owed,
		// because delivery is driven by the record and not by the data behind it.
		if !subject.Frozen {
			change, err := e.record(ctx, subject, now)
			if err != nil {
				return err
			}
			// Only a change a channel could owe a message for replaces what the snapshot
			// carried: a quieter one must not hide an instant event that never got out.
			if change != nil && instant(*change) {
				newest[key] = *change
			}
		}
		event, recorded := newest[key]
		e.deliver(ctx, subject, event, recorded, now, snapshot.Names)
	}
	// The digest runs after the levels, so a warning this pass recorded is in the window it
	// closes; anomalies come last, so nothing they fail on costs a level or a message.
	if err := e.digest(ctx, subjects, watch, since, now, snapshot.Names); err != nil {
		return err
	}
	return e.anomalies(ctx, snapshot, now)
}

// Begin records the outage that ended at this start — the span from the last instant the
// hub recorded it was up. The hub calls it once, before it serves or runs: afterwards the
// mark is past the start, and a second call records nothing.
func (e *Evaluator) Begin(ctx context.Context) error {
	last, recorded, err := e.store.LastTickAt(ctx)
	if err != nil {
		return err
	}
	if recorded && last.Before(e.started) {
		return e.store.RecordOutage(ctx, storage.Outage{From: last, To: e.started})
	}
	return nil
}

// named is the set of nodes the configuration file lists, which is what a tick acts on
// at all: a node it does not name is neither judged nor forgotten.
func (e *Evaluator) named() map[string]struct{} {
	out := make(map[string]struct{}, len(e.targets))
	for _, target := range e.targets {
		out[target.Node] = struct{}{}
	}
	return out
}

// counted says how much of what the nodes report is judged at all. A node's silence is
// judged without a threshold, so it counts as neither.
func (e *Evaluator) counted(subjects []Subject, snap storage.Snapshot) watching {
	named := e.named()
	out := watching{}
	for _, node := range snap.Nodes {
		if _, ours := named[node.Node]; !ours {
			continue
		}
		out.reporting = true
		out.unwatched += len(node.Values)
	}
	for _, subject := range subjects {
		if subject.Metric == SilenceMetric {
			continue
		}
		out.watched++
		out.unwatched--
	}
	return out
}

// forget drops the level of a subject nothing watches any more. Clearing a threshold
// withdraws the question rather than answering it, so no event is written and no recovery
// is announced (docs/specs/evaluation.md#configuration-changes). A node the file no longer
// names is left alone: its levels are not evaluated, and not forgotten either.
func (e *Evaluator) forget(ctx context.Context, subjects []Subject, snap storage.Snapshot) error {
	judged := make(map[string]struct{}, len(subjects))
	for _, subject := range subjects {
		if key, err := subject.Key(); err == nil {
			judged[key] = struct{}{}
		}
	}
	listed := e.named()
	for _, state := range snap.States {
		if _, ours := listed[state.Node]; !ours {
			continue
		}
		key, err := state.Key()
		if err != nil {
			continue
		}
		if _, still := judged[key]; still {
			continue
		}
		if err := e.store.DeleteState(ctx, state.Subject); err != nil {
			return err
		}
	}
	return nil
}

// deliver sends what the subject is owed, if anything, and records the delivery only once
// the channel has taken it: a failure leaves last_notified_at where it was, so the next
// tick tries again. Failure is per message, so one subject never costs the others theirs.
func (e *Evaluator) deliver(ctx context.Context, subject Subject, newest storage.Transition, recorded bool, now time.Time, book names.Book) {
	message, owed := due(subject, newest, recorded, now)
	if !owed {
		return
	}
	message.Name = book.Metrics[message.Metric]
	if err := e.send(ctx, func(ctx context.Context) error {
		return e.notifier.Notify(ctx, message)
	}); err != nil {
		slog.Error("deliver a notification",
			"node", subject.Node, "metric", subject.Metric, "error", err)
		return
	}
	if err := e.store.RecordNotified(ctx, subject.Subject, now); err != nil {
		slog.Error("record a delivery",
			"node", subject.Node, "metric", subject.Metric, "error", err)
	}
}

// send hands one delivery to the channel and gives up on it after sendTimeout. The
// abandoned call keeps its buffered slot, so a channel that answers late does not block a
// goroutine for good. Every delivery goes through here, the digest included: one stuck
// send would otherwise hold the pass open and every tick after it would be skipped.
func (e *Evaluator) send(ctx context.Context, deliver func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	answered := make(chan error, 1)
	go func() { answered <- deliver(ctx) }()
	select {
	case err := <-answered:
		return err
	case <-ctx.Done():
		return fmt.Errorf("the channel did not answer within %v: %w", sendTimeout, ctx.Err())
	}
}

// record writes what the pass made of one subject. A change is a level and an event
// together. A subject that has not moved is written only when no readable level was stored
// for it, so a first evaluation at ok appears without an event, an unreadable level is
// replaced, and `since` survives every tick that follows.
func (e *Evaluator) record(ctx context.Context, subject Subject, now time.Time) (*storage.Transition, error) {
	if !subject.Changed() {
		if subject.Restored {
			return nil, nil
		}
		return nil, e.store.SaveState(ctx, storage.State{
			Subject:   subject.Subject,
			Level:     subject.Level.String(),
			Direction: string(subject.Direction),
			Since:     subject.Since,
		})
	}
	change := storage.Transition{
		Subject:   subject.Subject,
		At:        now,
		From:      subject.Previous.String(),
		To:        subject.Level.String(),
		Direction: string(subject.Direction),
		FromSince: subject.Since,
		Readings:  subject.Readings,
		Notes:     subject.Notes,
	}
	if err := e.store.ApplyTransition(ctx, change); err != nil {
		return nil, err
	}
	return &change, nil
}

// Interval is how often evaluation runs (ADR 0015). No configuration key changes it: the
// pass is cheap, and a slower one would only delay every alert by the difference.
const Interval = time.Minute

// Run evaluates every `every` until ctx is cancelled. A pass that fails is logged and the
// next one starts from the same snapshot, so nothing is retried by hand.
func (e *Evaluator) Run(ctx context.Context, every time.Duration) {
	var beating sync.WaitGroup
	beating.Go(func() { e.beat(ctx, every) })
	defer beating.Wait()

	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.Tick(ctx); err != nil && ctx.Err() == nil {
				slog.Error("evaluation pass", "error", err)
			}
		}
	}
}

// beat records that the hub is up on the same schedule as the passes but apart from them,
// so a pass held up by a channel that does not answer does not leave the mark behind: a hub
// stopped in the middle of it was up, not down (docs/specs/evaluation.md#node-silence).
func (e *Evaluator) beat(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.store.SetLastTickAt(ctx, e.now()); err != nil && ctx.Err() == nil {
				slog.Error("record that the hub is up", "error", err)
			}
		}
	}
}
