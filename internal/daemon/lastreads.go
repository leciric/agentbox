package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"agentbox/internal/connect"
	"agentbox/internal/forge"
	"agentbox/internal/skills"
	"agentbox/internal/state"
)

// Last reads: the last successful read of what lives elsewhere (GitHub, the
// Connect service, a paired AgentBox), in memory and in state.db, so what was
// on screen yesterday still is with no network, or after a restart without
// one. Every such read goes through here. readLast has the ones asked for
// whole: a pull request and its files, issues, computers and organization
// skills. The two that keep their own memory use token, put and load: the pull
// request list (pulls.go) and what a paired AgentBox shares (shareremote.go).
//
// What it answers is for showing. It says when it was read and whether that
// still stands (Stale), and nothing that merges, retires, retargets or tells
// an agent something may act on it: those ask the source.
//
// A copy goes when the source says this account may no longer read it (a 401,
// 403 or 404), and with whoever it belongs to (state.LastReadKey).

const (
	// lastRetry is how long a source that failed is left alone while there is
	// a copy to show meanwhile.
	lastRetry = 30 * time.Second
	// lastOld is how old a copy may be, its refresh still on its way, before
	// it's said to be stale: any younger is what a poll normally shows.
	lastOld = 2 * time.Minute
	// lastColdWait is how long a read with no copy waits for the source. The
	// read goes on, so what comes later is there for the next ask.
	lastColdWait = 5 * time.Second
	// lastReadTimeout bounds one read of a source.
	lastReadTimeout = 60 * time.Second
)

// lastKind is one kind of read: how many of each owner's are kept on disk,
// and how many of everyone's in memory.
type lastKind struct {
	name       string
	keep, held int
}

var (
	lastPulls     = lastKind{"pulls", 1, 0}
	lastPull      = lastKind{"pull", 16, 16}
	lastPullFiles = lastKind{"pull-files", 16, 16}
	lastIssues    = lastKind{"issues", 1, 256}
	lastMachines  = lastKind{"machines", 1, 1}
	lastRemote    = lastKind{"remote", 1, 0}
	lastOrgSkills = lastKind{"org-skills", 1, 64}
)

// oldAfter is lastOld for a source asked again only every so often: a copy
// isn't stale for being as old as AgentBox itself lets it get.
func oldAfter(every time.Duration) time.Duration {
	return max(lastOld, every+lastOld-pullsTTL)
}

type lastReads struct {
	store *state.Store
	// base is the context reads run under: the daemon's, not the request's.
	base func() context.Context
	logf func(string, ...any)
	now  func() time.Time
	cold time.Duration
	// behind tracks what reads a source behind an answer, which writes the
	// table when it ends: the daemon waits for it before it closes the store.
	behind sync.WaitGroup

	// disk is held over each change of the table and of what entries say of
	// it, so a read that ends as its copy is dropped isn't put back.
	disk    sync.Mutex
	mu      sync.Mutex
	entries map[state.LastReadKey]*lastEntry
	// epoch counts what was dropped: see since.
	epoch int
}

func newLastReads(store *state.Store, base func() context.Context, logf func(string, ...any)) *lastReads {
	return &lastReads{store: store, base: base, logf: logf, now: time.Now, cold: lastColdWait, entries: map[state.LastReadKey]*lastEntry{}, epoch: 1}
}

// since is taken before the account a read is made with is looked up. Anything
// dropped after it, as when that account is changed, and the read isn't kept:
// it may be what the account before could see.
func (l *lastReads) since() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.epoch
}

// lastEntry is one read as memory has it. A forgotten one is out of the map,
// and whatever still ends into it is dropped.
type lastEntry struct {
	load     sync.Once
	val      any
	has      bool
	at       time.Time
	restored bool      // from disk: the source hasn't answered this daemon yet
	failedAt time.Time // when the last read failed; zero when it didn't
	err      error
	flight   *lastFlight
	used     time.Time
	saved    [sha256.Size]byte // what the table holds, so the same isn't written again
}

type lastFlight struct {
	done   chan struct{}
	val    any
	at     time.Time
	err    error
	served bool // someone was given the copy meanwhile, and is told when this ends
}

// lastAsk is one ask of a source.
type lastAsk[T any] struct {
	kind       lastKind
	owner, key string
	read       func(ctx context.Context) (T, error)
	// ttl is how long a read stands before the next ask reads again.
	ttl func(T) time.Duration
	// moved, when set, says something read since the copy, which was read at
	// the time given, already shows it is behind. It must not say so of a copy
	// newer than what it goes by: each read would then ask for another.
	moved func(T, time.Time) bool
	// since is lastReads.since from before the read's account was looked up;
	// 0 when it is looked up by read itself.
	since int
	// force reads again whatever the copy's age.
	force bool
	// wait is how long to wait for the source though there is a copy: only
	// for who asks once and can't be told later (a lead).
	wait time.Duration
	// movedWait is wait for a copy moved says is behind.
	movedWait time.Duration
	// changed runs after a read that ended behind an answer, when asking
	// again would answer differently.
	changed func()
}

// lastRead is what readLast answers: a value, when it was read, and whether
// that is known or likely to be behind. Err is why it couldn't be read again.
type lastRead[T any] struct {
	Value T
	At    time.Time
	Stale bool
	Err   error
}

// readLast answers with the copy it has at once, reading the source again
// behind it when that is due, or with none waits for the source a moment.
func readLast[T any](ctx context.Context, l *lastReads, a lastAsk[T]) (lastRead[T], error) {
	k := state.LastReadKey{Kind: a.kind.name, Owner: a.owner, Key: a.key}
	e := l.entry(k, a.kind.held)
	if a.since != 0 && a.since != l.since() {
		// With an account that may have been changed: its own, never kept.
		e = &lastEntry{}
		e.load.Do(func() {})
	}
	e.load.Do(func() {
		var v T
		at, ok := l.load(ctx, k, &v)
		if !ok {
			return
		}
		l.mu.Lock()
		if l.entries[k] == e { // or it was dropped once loaded
			e.val, e.at, e.has, e.restored = v, at, true, true
		}
		l.mu.Unlock()
	})

	l.mu.Lock()
	now := l.now()
	e.used = now
	moved := false
	if e.has {
		v := e.val.(T)
		moved = a.moved != nil && a.moved(v, e.at)
		if !a.force && !moved && !e.restored && e.failedAt.IsZero() && now.Sub(e.at) < a.ttl(v) {
			defer l.mu.Unlock()
			return lastRead[T]{Value: v, At: e.at}, nil
		}
	}
	// What the copy is worth if the source doesn't answer in time.
	have := func() lastRead[T] {
		return lastRead[T]{Value: e.val.(T), At: e.at, Err: e.err,
			Stale: moved || e.restored || !e.failedAt.IsZero() || now.Sub(e.at) >= oldAfter(a.ttl(e.val.(T)))}
	}
	if e.flight == nil && (!e.has || a.force || now.Sub(e.failedAt) >= lastRetry) {
		e.flight = &lastFlight{done: make(chan struct{})}
		f := e.flight
		l.behind.Go(func() { runLast(l, k, e, f, a) })
	}
	f, copied := e.flight, e.has
	if moved {
		a.wait = max(a.wait, a.movedWait)
	}
	if copied && (a.wait == 0 || f == nil) {
		if f != nil {
			f.served = true
		}
		defer l.mu.Unlock()
		return have(), nil
	}
	l.mu.Unlock()

	wait := l.cold
	if copied {
		wait = min(wait, a.wait)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	var late error
	select {
	case <-f.done:
	case <-ctx.Done():
		late = ctx.Err()
	case <-timer.C:
		late = fmt.Errorf("no answer after %s: is this computer online?", wait)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-f.done: // if only just, past the wait
		if f.err == nil {
			return lastRead[T]{Value: f.val.(T), At: f.at}, nil
		}
		if !copied || lastRevoked(f.err) {
			return lastRead[T]{}, f.err
		}
	default:
		f.served = true
		if !copied {
			return lastRead[T]{}, late
		}
	}
	return have(), nil
}

// peekLast is the copy memory has of a read, when the source answered this
// daemon with it since after: one only restored from disk doesn't count. It
// reads nothing.
func peekLast[T any](l *lastReads, kind lastKind, owner, key string, after time.Time) (T, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.entries[state.LastReadKey{Kind: kind.name, Owner: owner, Key: key}]; e != nil && e.has && !e.restored && e.at.After(after) {
		v, ok := e.val.(T)
		return v, ok
	}
	var none T
	return none, false
}

// runLast reads the source into e.
func runLast[T any](l *lastReads, k state.LastReadKey, e *lastEntry, f *lastFlight, a lastAsk[T]) {
	ctx, cancel := context.WithTimeout(l.base(), lastReadTimeout)
	defer cancel()
	v, err := a.read(ctx)

	l.disk.Lock()
	l.mu.Lock()
	f.val, f.at, f.err = v, l.now(), err
	current := l.entries[k] == e
	e.flight = nil
	news := true
	switch {
	case err == nil:
		e.val, e.at, e.has, e.restored, e.failedAt, e.err = v, f.at, true, false, time.Time{}, nil
	case lastRevoked(err):
		if current {
			delete(l.entries, k)
		}
	default:
		news = e.failedAt.IsZero()
		e.failedAt, e.err = f.at, err
	}
	l.mu.Unlock()
	if current && err == nil {
		l.save(k, e, v, f.at, a.kind.keep)
	} else if current && lastRevoked(err) {
		l.check(l.store.ForgetLastRead(l.base(), k.Kind, k.Key, k.Owner))
	}
	l.disk.Unlock()
	// Whoever stopped waiting until now is told; from here they have it.
	l.mu.Lock()
	served := f.served || a.force
	close(f.done)
	l.mu.Unlock()
	if current && served && news && a.changed != nil {
		a.changed()
	}
}

// lastRevoked says err is the source answering that this account may not read
// it (any more), rather than not answering: what was read before goes.
func lastRevoked(err error) bool {
	if errors.Is(err, forge.ErrNoAccess) || errors.Is(err, forge.ErrBadToken) || errors.Is(err, connect.ErrUnlinked) {
		return true
	}
	code := 0
	var service *connect.Error
	var owner remoteStatus
	var org *skills.OrgStatusError
	switch {
	case errors.As(err, &service):
		code = service.Status
	case errors.As(err, new(remoteRefusal)) && errors.As(err, &owner):
		code = owner.code
	case errors.As(err, &org):
		code = org.Code
	}
	return code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusNotFound
}

// entry is k's entry, made when there is none. Past held entries of its kind
// (0: no limit), those not used longest are let go of; the table keeps them.
func (l *lastReads) entry(k state.LastReadKey, held int) *lastEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.entries[k]; e != nil {
		return e
	}
	for held > 0 {
		var oldest state.LastReadKey
		n := 0
		var used time.Time
		for o, e := range l.entries {
			if o.Kind != k.Kind {
				continue
			}
			n++
			if e.flight == nil && !e.used.IsZero() && (used.IsZero() || e.used.Before(used)) {
				oldest, used = o, e.used
			}
		}
		if n < held || used.IsZero() {
			break
		}
		delete(l.entries, oldest)
	}
	e := &lastEntry{}
	l.entries[k] = e
	return e
}

// token is taken before a read that put keeps: with what it is about
// forgotten in between, or anything since since, put keeps nothing.
func (l *lastReads) token(kind lastKind, owner, key string, since int) *lastEntry {
	if l == nil {
		return nil
	}
	e := l.entry(state.LastReadKey{Kind: kind.name, Owner: owner, Key: key}, kind.held)
	if since != l.since() {
		return &lastEntry{}
	}
	return e
}

// put keeps v on disk, for who keeps it in memory itself.
func (l *lastReads) put(kind lastKind, owner, key string, token *lastEntry, v any, at time.Time) {
	if l == nil {
		return
	}
	k := state.LastReadKey{Kind: kind.name, Owner: owner, Key: key}
	l.disk.Lock()
	defer l.disk.Unlock()
	l.mu.Lock()
	current := l.entries[k] == token
	l.mu.Unlock()
	if current {
		l.save(k, token, v, at, kind.keep)
	}
}

// save writes v to the table, or only when it was read if v is what the table
// has. The caller holds disk.
func (l *lastReads) save(k state.LastReadKey, e *lastEntry, v any, at time.Time, keep int) {
	data, err := json.Marshal(v)
	if err != nil {
		l.check(err)
		return
	}
	sum := sha256.Sum256(data)
	if sum == e.saved {
		// Not kept any more when the others needed its room: written again.
		if kept, err := l.store.TouchLastRead(l.base(), k, at); err != nil || kept {
			l.check(err)
			return
		}
	}
	if err := l.store.SaveLastRead(l.base(), k, at, data, keep); err != nil {
		l.check(err)
		return
	}
	e.saved = sum
}

// load reads the table's copy into v. Not while something is dropped, which
// takes it out of memory first: it would be put back there.
func (l *lastReads) load(ctx context.Context, k state.LastReadKey, v any) (time.Time, bool) {
	if l == nil {
		return time.Time{}, false
	}
	l.disk.Lock()
	defer l.disk.Unlock()
	data, at, err := l.store.LastRead(context.WithoutCancel(ctx), k)
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			l.check(err)
		}
		return time.Time{}, false
	}
	return at, json.Unmarshal(data, v) == nil
}

func (l *lastReads) check(err error) {
	if err != nil && l.base().Err() == nil {
		l.logf("keeping what was last read: %v", err)
	}
}

// forget drops everything of an owner's (or of every project's or Claude
// account's, as state.ForgetLastReads), and what reads on their way find.
func (l *lastReads) forget(owner string) {
	if l == nil {
		return
	}
	l.drop(func(k state.LastReadKey) bool {
		return k.Owner == owner || strings.HasSuffix(owner, "/") && strings.HasPrefix(k.Owner, owner)
	}, func(ctx context.Context) error { return l.store.ForgetLastReads(ctx, owner) })
}

// forgetKey drops one read, whoever's.
func (l *lastReads) forgetKey(kind lastKind, key string) {
	l.drop(func(k state.LastReadKey) bool { return k.Kind == kind.name && k.Key == key },
		func(ctx context.Context) error { return l.store.ForgetLastRead(ctx, kind.name, key, "") })
}

func (l *lastReads) drop(gone func(state.LastReadKey) bool, table func(context.Context) error) {
	l.disk.Lock()
	defer l.disk.Unlock()
	l.mu.Lock()
	for k := range l.entries {
		if gone(k) {
			delete(l.entries, k)
		}
	}
	l.epoch++
	l.mu.Unlock()
	l.check(table(l.base()))
}

// forgetForgeReads drops everything read from GitHub or GitLab, in memory and
// on disk: an account was added, removed or changed, and what the old one
// could see says nothing about what the new one can.
func (s *Server) forgetForgeReads() {
	s.last.forget(state.LastReadProjects)
	s.pulls.reset()
}

// forgetProjectReads drops what was read for a project that was removed, and
// what is still being read for it. The table's copies went with its row.
func (s *Server) forgetProjectReads(project string) {
	s.pulls.forget(project) // first: a read that starts now keeps nothing for it
	s.last.forget(state.LastReadProject(project))
}

// readSince is lastReads.since for a read of p's with the account p says, p
// loaded before. When its account was changed since, that read isn't kept.
func (s *Server) readSince(p state.Project) int {
	since := s.last.since()
	if now, err := s.store.Project(s.background(), p.Name); err != nil || now.GitHubAccount != p.GitHubAccount {
		return -1
	}
	return since
}
