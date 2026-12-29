package incus

import (
	"context"
	"sync"
	"time"
)

// listTTL is how long a listing of Incus' instances is reused. The daemon
// asked for it ~2.7 times a second (Manager.List, the usage loops, and every
// Instance lookup in CLI mode), each one a full listing that took 2 s under
// contention; one answer a second is as fresh as anything it shows moves.
const listTTL = time.Second

// listCache shares listings between callers: callers that arrive while one
// is being fetched wait for it instead of starting their own, and an answer
// is reused for listTTL. Whatever changes an instance (Start, Delete,
// SetConfig...) calls invalidateListings, so what the daemon did itself shows
// at once. Clients are zero-valued copies, so the cache is per process, one
// entry per binary (Bin is "" for the API).
var listCache = struct {
	sync.Mutex
	gen     uint64
	entries map[listKey]*listEntry
}{entries: map[listKey]*listEntry{}}

type listKey struct {
	bin  string
	fast bool
}

type listEntry struct {
	val    any
	at     time.Time
	flight *listFlight
}

type listFlight struct {
	done chan struct{}
	val  any
	err  error
}

// invalidateListings drops every stored listing, and keeps the fetches in
// flight from being stored: they may have read Incus before the change.
func invalidateListings() {
	listCache.Lock()
	defer listCache.Unlock()
	listCache.gen++
	for _, e := range listCache.entries {
		e.val = nil
		e.flight = nil // later callers start a fresh fetch
	}
}

// cachedListing returns the listing for key, from the cache, from a fetch
// already in flight, or from fetch. A caller's ctx only ends its own wait:
// the fetch is shared, so it isn't cancelled with one caller.
func cachedListing(ctx context.Context, key listKey, fetch func(context.Context) (any, error)) (any, error) {
	if ctx.Value(freshKey{}) != nil {
		invalidateListings()
	}
	listCache.Lock()
	e := listCache.entries[key]
	if e == nil {
		e = &listEntry{}
		listCache.entries[key] = e
	}
	if e.val != nil && time.Since(e.at) < listTTL {
		v := e.val
		listCache.Unlock()
		return v, nil
	}
	f := e.flight
	if f == nil {
		f = &listFlight{done: make(chan struct{})}
		e.flight = f
		gen := listCache.gen
		go func() {
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			f.val, f.err = fetch(fctx)
			listCache.Lock()
			if f.err == nil && listCache.gen == gen && e.flight == f {
				e.val, e.at = f.val, time.Now()
			}
			if e.flight == f {
				e.flight = nil
			}
			listCache.Unlock()
			close(f.done)
		}()
	}
	listCache.Unlock()
	select {
	case <-f.done:
		return f.val, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// storedListing is the listing kept for key, if it is still good to give.
func storedListing(ctx context.Context, key listKey) (any, bool) {
	if ctx.Value(freshKey{}) != nil {
		return nil, false
	}
	listCache.Lock()
	defer listCache.Unlock()
	e := listCache.entries[key]
	if e == nil || e.val == nil || time.Since(e.at) >= listTTL {
		return nil, false
	}
	return e.val, true
}

// mutates reports whether the incus arguments change something an instance
// listing shows (state, config, devices, existence), as opposed to reading.
func mutates(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "list", "exec", "console", "file", "runuser", "sh", "version", "info":
		return false
	case "query":
		for _, a := range args[1:] {
			if a == "-X" {
				return true
			}
		}
		return false
	case "config":
		return len(args) > 1 && args[1] != "show" && args[1] != "get"
	}
	return true
}

// ProbeInstances lists the instances without the cache: for what asks whether
// Incus answers now, which a listing from a second ago can't say.
func (c Client) ProbeInstances(ctx context.Context) ([]Instance, error) {
	invalidateListings()
	return c.Instances(ctx)
}

type freshKey struct{}

// Fresh marks ctx so listings made with it skip the cache: for what measures
// change between two listings (CPU use), which needs each one to be new.
func Fresh(ctx context.Context) context.Context { return context.WithValue(ctx, freshKey{}, true) }

type lightKey struct{}

// Light marks ctx so Instances made with it has only each instance's name,
// status and when it was last started: Incus gathers no state for it, which is
// most of what a listing costs. For what asks only what runs.
func Light(ctx context.Context) context.Context { return context.WithValue(ctx, lightKey{}, true) }
