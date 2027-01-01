// Package events finds which entries in a hub's event log are new since the last read.
//
// No state is kept between runs: the first read only sets the starting point.
package events

import (
	"slices"
	"sync"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/hub"
)

// Tracker remembers the last read of a hub's event log. Its zero value is ready
// to use. Update locks, but reads must still reach it in the order they were taken.
type Tracker struct {
	mu   sync.Mutex
	last []hub.Event // newest first, as the hub lists them; nil before the first
}

// Update takes a read of the log, newest first, and returns the events that
// weren't in the last read, oldest first. The first read that lists any
// events returns none.
//
// lost is true when the read doesn't overlap the last one at all, so events
// between the two may be missing; every event in the read is then returned.
func (t *Tracker) Update(log []hub.Event) (fresh []hub.Event, lost bool) {
	// An empty read changes nothing, so a hub that briefly lists nothing while
	// it starts doesn't make its whole log look new.
	if len(log) == 0 {
		return nil, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	last := t.last
	t.last = slices.Clone(log)
	if last == nil {
		return nil, false
	}

	n := newCount(log, last)
	if n == 0 {
		return nil, false
	}
	fresh = slices.Clone(log[:n])
	slices.Reverse(fresh)
	return fresh, n == len(log)
}

// newCount returns how many events sit above the point where last starts again
// in log: the hub adds events on top and drops the oldest. The smallest count
// wins, so repeated identical events aren't taken as new.
func newCount(log, last []hub.Event) int {
	for i := max(0, len(log)-len(last)); i < len(log); i++ {
		if slices.EqualFunc(log[i:], last[:len(log)-i], same) {
			return i
		}
	}
	return len(log)
}

func same(a, b hub.Event) bool {
	return a.Time.Equal(b.Time) && a.Priority == b.Priority && a.Message == b.Message
}
