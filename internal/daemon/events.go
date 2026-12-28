package daemon

import (
	"crypto/rand"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
)

// broker fans events out to subscribers. A subscriber that falls behind
// misses events rather than slowing the daemon down.
//
// It numbers the events, and keeps the last ones, so that a client whose
// stream broke is given those it missed instead of reading everything again
// (resume).
type broker struct {
	mu   sync.Mutex
	subs map[chan api.Event]*subscriber
	// boot is this broker's own: another daemon's numbers mean nothing here.
	boot string
	seq  uint64 // the last event's
	// kept are the last events, with no number missing between two of them,
	// and keptBytes what their data takes.
	kept      []api.Event
	keptBytes int
	// observe, when set before the first publish, is shown every event as
	// it is published, before it is encoded: for what the daemon works out
	// from its own events (sessionstatus.go). It must return at once.
	observe func(typ string, data any)
}

type subscriber struct {
	missed bool // an event didn't fit
	// whole is for one that says how far it got when it comes back: from the
	// first event that doesn't fit it gets none, so that the last it has is
	// one it has everything before.
	whole bool
}

// How many of the last events are kept, and how much data. A chat being
// written is about ten events a second, most under 1 KB, so this is minutes of
// several at work, and hours of a quiet daemon.
const (
	keepEvents     = 8192
	keepEventBytes = 4 << 20
)

func newBroker() *broker {
	return &broker{subs: map[chan api.Event]*subscriber{}, boot: rand.Text()}
}

func (b *broker) subscribe() (<-chan api.Event, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.subscribeLocked(&subscriber{})
}

func (b *broker) subscribeLocked(sub *subscriber) (<-chan api.Event, func()) {
	ch := make(chan api.Event, 256)
	b.subs[ch] = sub
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

// resume subscribes a client that says the last event it saw, "" for none.
// With ok, since are the ones after it, and events goes on from there.
// Without, the client has to read everything again: that event is of another
// daemon's, or no longer kept. at is where events starts either way.
func (b *broker) resume(last string) (since []api.Event, events <-chan api.Event, at string, ok bool, unsubscribe func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	events, unsubscribe = b.subscribeLocked(&subscriber{whole: true})
	at = b.eventID(b.seq)
	boot, n, _ := strings.Cut(last, ".")
	seq, err := strconv.ParseUint(n, 10, 64)
	if err != nil || boot != b.boot || seq > b.seq {
		return nil, events, at, false, unsubscribe
	}
	// The oldest kept is seq-len+1: one further back has events after it that
	// are gone.
	missing := b.seq - seq
	if missing > uint64(len(b.kept)) {
		return nil, events, at, false, unsubscribe
	}
	since = append(since, b.kept[uint64(len(b.kept))-missing:]...)
	return since, events, at, true, unsubscribe
}

// eventID is what a client names event seq by.
func (b *broker) eventID(seq uint64) string { return b.boot + "." + strconv.FormatUint(seq, 10) }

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
	// The machines' use is a sample every two seconds, each in place of the
	// one before: it has no number, and nobody misses one.
	if typ != api.EventUsage {
		b.seq++
		ev.Seq = b.seq
		b.keep(ev)
	}
	for ch, sub := range b.subs {
		if sub.missed && sub.whole {
			continue
		}
		select {
		case ch <- ev:
		default:
			sub.missed = sub.missed || ev.Seq != 0
		}
	}
}

// keep adds ev to the kept events, and lets the oldest go for it.
func (b *broker) keep(ev api.Event) {
	b.kept = append(b.kept, ev)
	b.keptBytes += len(ev.Data)
	for len(b.kept) > keepEvents || b.keptBytes > keepEventBytes {
		b.keptBytes -= len(b.kept[0].Data)
		b.kept[0] = api.Event{} // its data, before the array moves on
		b.kept = b.kept[1:]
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
	for ch, sub := range b.subs {
		if (<-chan api.Event)(ch) == events {
			return sub.missed
		}
	}
	return false
}

func (b *broker) subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}
