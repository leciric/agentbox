package daemon

import (
	"encoding/json"
	"sync"
	"time"

	"agentbox/internal/api"
)

// broker fans events out to subscribers. A subscriber that falls behind
// misses events rather than slowing the daemon down.
type broker struct {
	mu sync.Mutex
	// subs' values are whether that subscriber missed an event.
	subs map[chan api.Event]bool
	// observe, when set before the first publish, is shown every event as
	// it is published, before it is encoded: for what the daemon works out
	// from its own events (sessionstatus.go). It must return at once.
	observe func(typ string, data any)
}

func newBroker() *broker { return &broker{subs: map[chan api.Event]bool{}} }

func (b *broker) subscribe() (<-chan api.Event, func()) {
	ch := make(chan api.Event, 256)
	b.mu.Lock()
	b.subs[ch] = false
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

func (b *broker) publish(typ string, data any) {
	if b.observe != nil {
		b.observe(typ, data)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	ev := api.Event{Type: typ, Time: time.Now(), Data: raw}
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
			b.subs[ch] = true
		}
	}
}

// missed reports whether a subscriber fell behind and has read all it was
// kept since: what it shows is out of date, and nothing on its way says so.
func (b *broker) missed(events <-chan api.Event) bool {
	if len(events) > 0 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch, missed := range b.subs {
		if (<-chan api.Event)(ch) == events {
			return missed
		}
	}
	return false
}

func (b *broker) subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}
