package events

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/hub"
)

// ev returns an event n minutes after a fixed time; each n is a different event.
func ev(n int) hub.Event {
	return hub.Event{
		Time:     time.Date(2024, 1, 4, 11, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Minute),
		Priority: 6,
		Message:  fmt.Sprintf("Event %d.", n),
	}
}

// log returns the events for ns, in the order given; the hub lists newest first.
func log(ns ...int) []hub.Event {
	events := make([]hub.Event, len(ns))
	for i, n := range ns {
		events[i] = ev(n)
	}
	return events
}

func TestUpdate(t *testing.T) {
	a := ev(1)
	tests := []struct {
		name      string
		reads     [][]hub.Event // before the one checked
		read      []hub.Event
		wantFresh []hub.Event
		wantLost  bool
	}{
		{"first read", nil, log(3, 2, 1), nil, false},
		{"no change", [][]hub.Event{log(3, 2, 1)}, log(3, 2, 1), nil, false},
		{"log growing", [][]hub.Event{log(2, 1)}, log(4, 3, 2, 1), log(3, 4), false},
		{"log full, oldest dropped", [][]hub.Event{log(3, 2, 1)}, log(5, 4, 3), log(4, 5), false},
		{"every event replaced", [][]hub.Event{log(3, 2, 1)}, log(6, 5, 4), log(4, 5, 6), true},
		{"log cleared", [][]hub.Event{log(3, 2, 1)}, nil, nil, false},
		{"after a briefly empty log", [][]hub.Event{log(3, 2, 1), nil}, log(4, 3, 2), log(4), false},
		{"after a cleared log", [][]hub.Event{log(3, 2, 1), nil}, log(5, 4), log(4, 5), true},
		{"after an empty first read", [][]hub.Event{nil}, log(2, 1), nil, false},
		{"repeated event on top", [][]hub.Event{{a, a, ev(0)}}, []hub.Event{a, a, a, ev(0)}, []hub.Event{a}, false},
		{"same time, other text", [][]hub.Event{log(1)}, []hub.Event{{Time: a.Time, Priority: 6, Message: "Other."}}, []hub.Event{{Time: a.Time, Priority: 6, Message: "Other."}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tr Tracker
			for _, r := range tt.reads {
				tr.Update(r)
			}
			fresh, lost := tr.Update(tt.read)
			// nil, not just empty, when nothing is new.
			if (fresh == nil) != (tt.wantFresh == nil) || !slices.EqualFunc(fresh, tt.wantFresh, same) || lost != tt.wantLost {
				t.Errorf("got %v, lost %v; want %v, lost %v", fresh, lost, tt.wantFresh, tt.wantLost)
			}
		})
	}
}

func TestUpdateKeepsItsOwnCopy(t *testing.T) {
	var tr Tracker
	read := log(2, 1)
	tr.Update(read)
	read[0] = ev(9) // the caller reuses its slice
	if fresh, lost := tr.Update(log(3, 2, 1)); !slices.EqualFunc(fresh, log(3), same) || lost {
		t.Errorf("got %v, lost %v; want event 3 only", fresh, lost)
	}
}

func TestUpdateConcurrent(t *testing.T) {
	var tr Tracker
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { tr.Update(log(2, 1)) })
	}
	wg.Wait()
}
