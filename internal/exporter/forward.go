package exporter

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/events"
	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/hub"
	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/syslog"
)

// Sender sends syslog messages; *syslog.Sender is one.
type Sender interface {
	Send(ctx context.Context, msgs []syslog.Message) error
}

const (
	// Far more than the hub's log holds, so only a long outage of the log server fills it.
	maxQueue = 1000
	// How long each attempt to send may take.
	sendTimeout = 10 * time.Second
)

// forwarder sends the hub's new events from a queue, so a scrape never waits on the log server.
type forwarder struct {
	sender  Sender
	loc     *time.Location
	tracker events.Tracker
	// Read and written only inside the hub slot.
	started     bool
	lastSkipped int
	lastSkipErr string

	mu      sync.Mutex
	queue   []syslog.Message
	kick    chan struct{}
	quit    chan struct{}      // closed to end run after any send in progress
	stop    context.CancelFunc // cancels ctx, cutting short any send in progress
	ctx     context.Context
	stopped chan struct{}

	sent, sendErrors, dropped, overlapLost atomic.Uint64
	skipped                                atomic.Int64 // in the last read
}

func newForwarder(sender Sender, loc *time.Location) *forwarder {
	ctx, stop := context.WithCancel(context.Background())
	f := &forwarder{
		sender:  sender,
		loc:     loc,
		kick:    make(chan struct{}, 1),
		quit:    make(chan struct{}),
		stop:    stop,
		ctx:     ctx,
		stopped: make(chan struct{}),
	}
	go f.run()
	return f
}

// read queues the events in s that are new since the last read. Call it inside
// the hub slot, so reads reach the tracker in the order they were taken.
func (f *forwarder) read(s hub.Status) {
	// Kick even with nothing new, so a failed send is retried after each scrape.
	defer f.kickSender()
	log, skipped, err := s.Events(f.loc)
	f.skipped.Store(int64(skipped))
	var skipErr string
	if err != nil {
		skipErr = err.Error()
	}
	// Logged on a change only, as an odd entry stays in the log for every scrape until
	// it ages out. Its row number in the error moves as events are added, logging it again.
	if skipped != f.lastSkipped || skipErr != f.lastSkipErr {
		f.lastSkipped, f.lastSkipErr = skipped, skipErr
		if skipped > 0 {
			slog.Warn("event log entries skipped, as they're in an unexpected form", "skipped", skipped, "first", err)
		}
	}
	fresh, lost := f.tracker.Update(log)
	if !f.started && len(log) > 0 {
		f.started = true
		slog.Info("event log starting point; earlier events aren't sent", "skipped", len(log), "newest", log[0].Time)
	}
	if lost {
		f.overlapLost.Add(1)
		slog.Warn("event log doesn't overlap the last read; events between them may be missing", "sending", len(fresh))
	}
	msgs := make([]syslog.Message, len(fresh))
	for i, e := range fresh {
		// DOCSIS priorities run 1 to 8, syslog severities 0 to 7, in the same order.
		msgs[i] = syslog.Message{Time: e.Time, Severity: syslog.Severity(e.Priority - 1), Text: e.Message}
	}
	f.enqueue(msgs)
}

// enqueue adds msgs after any unsent ones.
func (f *forwarder) enqueue(msgs []syslog.Message) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue = append(f.queue, msgs...)
	f.trim()
}

// requeue puts batch back ahead of anything queued while it was being sent.
func (f *forwarder) requeue(batch []syslog.Message) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue = append(batch, f.queue...)
	f.trim()
}

// trim drops the oldest messages beyond maxQueue; call it with mu held.
func (f *forwarder) trim() {
	if over := len(f.queue) - maxQueue; over > 0 {
		f.dropped.Add(uint64(over))
		slog.Warn("event queue full; oldest events dropped", "dropped", over)
		f.queue = f.queue[over:]
	}
}

func (f *forwarder) kickSender() {
	select {
	case f.kick <- struct{}{}:
	default: // already due
	}
}

func (f *forwarder) run() {
	defer close(f.stopped)
	for {
		select {
		case <-f.kick:
			ctx, cancel := context.WithTimeout(f.ctx, sendTimeout)
			// Not when cut short by close, which tries once more and logs how that went.
			if n, err := f.flush(ctx); err != nil && f.ctx.Err() == nil {
				slog.Warn("sending events failed; retrying after the next scrape", "events", n, "error", err)
			}
			cancel()
		case <-f.quit:
			return
		}
	}
}

// flush sends the queue and returns how many it tried; on failure, they're put
// back ahead of anything queued meanwhile.
func (f *forwarder) flush(ctx context.Context) (int, error) {
	f.mu.Lock()
	batch := f.queue
	f.queue = nil
	f.mu.Unlock()
	if len(batch) == 0 {
		return 0, nil
	}
	if err := f.sender.Send(ctx, batch); err != nil {
		f.sendErrors.Add(1)
		f.requeue(batch)
		return len(batch), err
	}
	f.sent.Add(uint64(len(batch)))
	return len(batch), nil
}

// close stops sending after each scrape, letting a send in progress finish until
// ctx is done. It then tries once more, as the next start skips events already in the hub's log.
func (f *forwarder) close(ctx context.Context) {
	defer f.stop()
	cut := context.AfterFunc(ctx, f.stop)
	close(f.quit)
	<-f.stopped
	cut()
	if n, err := f.flush(ctx); err != nil {
		slog.Warn("sending events failed on shutdown; they're lost", "events", n, "error", err)
	}
}
