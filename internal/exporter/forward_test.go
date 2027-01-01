package exporter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/syslog"
)

// fakeSender records each batch it's given, and fails while fail is set.
type fakeSender struct {
	fail  atomic.Bool
	sends chan []syslog.Message
}

func newFakeSender() *fakeSender {
	return &fakeSender{sends: make(chan []syslog.Message, 10)}
}

func (s *fakeSender) Send(ctx context.Context, msgs []syslog.Message) error {
	s.sends <- slices.Clone(msgs)
	if s.fail.Load() {
		return errors.New("log server down")
	}
	return nil
}

func (s *fakeSender) next(t *testing.T) []syslog.Message {
	t.Helper()
	select {
	case msgs := <-s.sends:
		return msgs
	case <-time.After(5 * time.Second):
		t.Fatal("nothing sent")
		return nil
	}
}

// withEvents returns the fixture with rows added on top of its event log and
// as many of the oldest dropped, as the hub does.
func withEvents(t *testing.T, rows ...[]string) []byte {
	t.Helper()
	return edited(t, func(f []any) {
		var log [][]string
		if err := json.Unmarshal([]byte(f[22].(string)), &log); err != nil {
			t.Fatal(err)
		}
		log = append(slices.Clone(rows), log[:len(log)-len(rows)]...)
		table, _ := json.Marshal(log)
		f[22] = string(table)
	})
}

// switchableHub serves whatever body was last stored.
func switchableHub(t *testing.T, body []byte) (*atomic.Pointer[[]byte], string) {
	var current atomic.Pointer[[]byte]
	current.Store(&body)
	hub := fakeHub(t, func(w http.ResponseWriter, r *http.Request) { w.Write(*current.Load()) })
	return &current, hub.URL
}

func forwarding(t *testing.T, hubURL string, sender Sender) *Exporter {
	t.Helper()
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	e := New(hubURL, time.Second)
	e.ForwardEvents(sender, london)
	t.Cleanup(func() { e.Close(context.Background()) })
	return e
}

func scrape(t *testing.T, e *Exporter) {
	t.Helper()
	if rec := get(t, e, "/hub"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
}

// eventually waits for /metrics to show line, as sending happens in the background.
func eventually(t *testing.T, e *Exporter, line string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		metrics := get(t, e, "/metrics").Body.String()
		if strings.Contains(metrics, line+"\n") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("/metrics lacks %q:\n%s", line, metrics)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

var (
	winterEvent = []string{"Thu Jan  4 12:00:00 2024\n", "3", "Winter event."}
	summerEvent = []string{"Mon Jul  1 12:00:00 2024\n", "6", "Summer event."}
)

func TestEventsForwarded(t *testing.T) {
	body, hubURL := switchableHub(t, fixture(t))
	sender := newFakeSender()
	e := forwarding(t, hubURL, sender)

	scrape(t, e) // the starting point: nothing sent
	next := withEvents(t, summerEvent, winterEvent)
	body.Store(&next)
	scrape(t, e)

	got := sender.next(t)
	want := []syslog.Message{
		{Time: time.Date(2024, 1, 4, 12, 0, 0, 0, time.UTC), Severity: 2, Text: "Winter event."},
		// Read in the hub's zone: 12:00 BST.
		{Time: time.Date(2024, 7, 1, 11, 0, 0, 0, time.UTC), Severity: 5, Text: "Summer event."},
	}
	if !slices.EqualFunc(got, want, func(a, b syslog.Message) bool {
		return a.Time.Equal(b.Time) && a.Severity == b.Severity && a.Text == b.Text
	}) {
		t.Errorf("sent %v, want %v", got, want)
	}
	eventually(t, e, "vmhub_events_sent_total 2")

	scrape(t, e) // unchanged, so nothing more
	select {
	case msgs := <-sender.sends:
		t.Errorf("sent %v again", msgs)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestEventsRetriedAfterFailedSend(t *testing.T) {
	body, hubURL := switchableHub(t, fixture(t))
	sender := newFakeSender()
	sender.fail.Store(true)
	e := forwarding(t, hubURL, sender)

	scrape(t, e)
	next := withEvents(t, winterEvent)
	body.Store(&next)
	scrape(t, e)
	sender.next(t)
	eventually(t, e, "vmhub_events_send_errors_total 1")

	sender.fail.Store(false)
	scrape(t, e) // nothing new, but the queued event is retried
	if got := sender.next(t); len(got) != 1 || got[0].Text != "Winter event." {
		t.Errorf("retried %v, want the winter event", got)
	}
	eventually(t, e, "vmhub_events_sent_total 1")
}

func TestEventsSentOnClose(t *testing.T) {
	body, hubURL := switchableHub(t, fixture(t))
	sender := newFakeSender()
	sender.fail.Store(true)
	e := New(hubURL, time.Second)
	e.ForwardEvents(sender, time.UTC)

	scrape(t, e)
	next := withEvents(t, winterEvent)
	body.Store(&next)
	scrape(t, e)
	sender.next(t)
	eventually(t, e, "vmhub_events_send_errors_total 1")

	sender.fail.Store(false)
	e.Close(context.Background())
	if got := sender.next(t); len(got) != 1 {
		t.Errorf("sent %v on close, want the winter event", got)
	}
	eventually(t, e, "vmhub_events_sent_total 1")
}

func TestEventsOddEntryIsSkippedAlone(t *testing.T) {
	body, hubURL := switchableHub(t, fixture(t))
	sender := newFakeSender()
	e := forwarding(t, hubURL, sender)

	scrape(t, e)
	next := withEvents(t, winterEvent, []string{"Time Not Established\n", "3", "No time yet."})
	body.Store(&next)
	scrape(t, e)
	if got := sender.next(t); len(got) != 1 || got[0].Text != "Winter event." {
		t.Errorf("sent %v, want the winter event", got)
	}
	eventually(t, e, "vmhub_events_read_errors_total 1")
	if !strings.Contains(get(t, e, "/metrics").Body.String(), `vmhub_scrape_errors_total{reason="value"} 0`) {
		t.Error("an odd event entry failed the scrape")
	}
}

// blockingSender never finishes a send until its context is done.
type blockingSender struct{ started chan struct{} }

func (s blockingSender) Send(ctx context.Context, msgs []syslog.Message) error {
	s.started <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

func TestCloseCutsShortASendInProgress(t *testing.T) {
	body, hubURL := switchableHub(t, fixture(t))
	sender := blockingSender{started: make(chan struct{}, 2)}
	e := New(hubURL, time.Second)
	e.ForwardEvents(sender, time.UTC)

	scrape(t, e)
	next := withEvents(t, winterEvent)
	body.Store(&next)
	scrape(t, e)
	<-sender.started

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	e.Close(ctx)
	// The send in progress ends at once, and the last try within ctx; not sendTimeout later.
	if took := time.Since(start); took > time.Second {
		t.Errorf("Close took %v", took)
	}
}

func TestRequeueKeepsOrder(t *testing.T) {
	var f forwarder
	f.enqueue([]syslog.Message{{Text: "queued during the send"}})
	f.requeue([]syslog.Message{{Text: "failed to send"}})
	if len(f.queue) != 2 || f.queue[0].Text != "failed to send" {
		t.Errorf("queue = %v, want the failed batch first", f.queue)
	}
}

func TestEventsQueueDropsOldest(t *testing.T) {
	var f forwarder
	msgs := make([]syslog.Message, maxQueue+1)
	for i := range msgs {
		msgs[i] = syslog.Message{Text: fmt.Sprint(i)}
	}
	f.enqueue(msgs)
	if len(f.queue) != maxQueue || f.queue[0].Text != "1" || f.dropped.Load() != 1 {
		t.Errorf("queue has %d, first %q, dropped %d; want %d, first \"1\", dropped 1",
			len(f.queue), f.queue[0].Text, f.dropped.Load(), maxQueue)
	}
}

func TestMetricsWithEvents(t *testing.T) {
	e := forwarding(t, "http://192.0.2.1", newFakeSender())
	metrics := get(t, e, "/metrics").Body.String()
	for _, name := range []string{"sent", "send_errors", "dropped", "overlap_lost", "read_errors"} {
		if line := "vmhub_events_" + name + "_total 0\n"; !strings.Contains(metrics, line) {
			t.Errorf("/metrics lacks %q", line)
		}
	}
}
