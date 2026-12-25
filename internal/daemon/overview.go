package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
)

// GET /v1/overview: what the app asks every project for as it starts, in one
// request (api.OverviewItem). With 30 projects that was over 90 requests of 134,
// and 150 of 197 after the daemon restarted.
//
// It reads nothing itself. Each part is a request to its project's own route,
// made here and given to the handler the overview's own request came to, with
// that request's headers and context: whatever stands before the routes there,
// refusing some, or sending a project that is another computer's on to it, does
// so for each part as if it had been asked alone. So an overview can't say more
// than those routes, and a new way into the API says nothing at all: one has to
// offer it (offersOverview).

// overviewParts are the parts there are, and whether each is slow: git over
// every agent's worktree, a few projects of which are measured at a time, so
// the quick parts don't wait for the CPU behind them.
var overviewParts = []struct {
	name string
	slow bool
	// query is what the app asks the part's route with.
	query string
}{
	{name: api.OverviewLead},
	{name: api.OverviewSessions},
	{name: api.OverviewQuestions, query: "all=1"},
	{name: api.OverviewIcon},
	{name: api.OverviewFleet, slow: true},
}

const (
	// overviewMax is how many parts one overview may ask for.
	overviewMax = 4096
	// overviewWait is how long it waits with none of them answered: less than
	// the half minute after which the app gives a quiet request up. A slow
	// machine still at it isn't cut short.
	overviewWait = 20 * time.Second
	// How many parts are read at once, and how long one that doesn't end
	// keeps its place from the next.
	overviewQuick, overviewQuickPatience = 8, 250 * time.Millisecond
	overviewSlow, overviewSlowPatience   = 4, 2 * time.Second
)

type overviewKey struct{}

// offersOverview has h's callers served overviews, of what h itself answers
// them.
func offersOverview(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/overview" {
			r = r.WithContext(context.WithValue(r.Context(), overviewKey{}, h))
		}
		h.ServeHTTP(w, r)
	})
}

type overviewAsk struct {
	project, part, query string
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) error {
	h, ok := r.Context().Value(overviewKey{}).(http.Handler)
	_, peer := sharePeerFrom(r.Context())
	// A phone and a paired AgentBox are refused before they come here
	// (lanRefused, shareRouteIn), and here again: what they may read of a
	// project is decided on the request for it.
	if !ok || peer || fromPhone(r.Context()) {
		return writeJSON(w, http.StatusForbidden, api.Error{Error: "an overview isn't answered here: ask for each project on its own"})
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		return fmt.Errorf("streaming isn't supported on this connection")
	}
	query := r.URL.Query()
	var quick, slow []overviewAsk
	for _, part := range overviewParts {
		seen := map[string]bool{}
		for _, project := range query[part.name] {
			if seen[project] {
				continue
			}
			seen[project] = true
			ask := overviewAsk{project, part.name, part.query}
			if part.slow {
				slow = append(slow, ask)
			} else {
				quick = append(quick, ask)
			}
		}
		delete(query, part.name)
	}
	total := len(quick) + len(slow)
	switch {
	case len(query) > 0:
		return fmt.Errorf("an overview has no such part: %s", strings.Join(slices.Sorted(maps.Keys(query)), ", "))
	case total == 0:
		return fmt.Errorf("name what to read, like ?lead=<project>&fleet=<project>")
	case total > overviewMax:
		return fmt.Errorf("an overview is of at most %d parts, and this asks for %d", overviewMax, total)
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	quiet := time.NewTimer(s.overviewWait())
	defer quiet.Stop()
	// Room for all, so that a part that ends late has nobody to wait for.
	items := make(chan api.OverviewItem, total)
	read := func(ask overviewAsk) { items <- overviewItem(ctx, h, r, ask) }
	go inTurns(ctx, quick, overviewQuick, overviewQuickPatience, read)
	go inTurns(ctx, slow, overviewSlow, overviewSlowPatience, read)

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	out := json.NewEncoder(w)
	waiting := map[[2]string]bool{}
	for _, ask := range append(quick, slow...) {
		waiting[[2]string{ask.project, ask.part}] = true
	}
	send := func(it api.OverviewItem) error {
		delete(waiting, [2]string{it.Project, it.Part})
		return out.Encode(it)
	}
	for len(waiting) > 0 {
		select {
		case it := <-items:
			if err := send(it); err != nil {
				return nil // nobody reads it any more
			}
			// What is ready already goes with it.
			for more := true; more; {
				select {
				case it := <-items:
					_ = send(it)
				default:
					more = false
				}
			}
			flusher.Flush()
			quiet.Reset(s.overviewWait())
		case <-ctx.Done():
			return nil
		case <-quiet.C:
			for left := range waiting {
				_ = out.Encode(api.OverviewItem{Project: left[0], Part: left[1], Late: true})
			}
			flusher.Flush()
			return nil
		}
	}
	return nil
}

// overviewWait is overviewWait, or a test's.
func (s *Server) overviewWait() time.Duration {
	if s.overviewDeadline > 0 {
		return s.overviewDeadline
	}
	return overviewWait
}

// inTurns runs read for each of asks, in order and at most limit at a time.
// One still running after patience no longer counts: a project that hangs
// holds up nothing but itself.
func inTurns(ctx context.Context, asks []overviewAsk, limit int, patience time.Duration, read func(overviewAsk)) {
	places := make(chan struct{}, limit)
	for _, ask := range asks {
		select {
		case places <- struct{}{}:
		case <-ctx.Done():
			return
		}
		leave := sync.OnceFunc(func() { <-places })
		timer := time.AfterFunc(patience, leave)
		go func() {
			defer leave()
			defer timer.Stop()
			read(ask)
		}()
	}
}

// overviewItem is what h answers r's caller for one part.
func overviewItem(ctx context.Context, h http.Handler, r *http.Request, ask overviewAsk) (it api.OverviewItem) {
	it = api.OverviewItem{Project: ask.project, Part: ask.part}
	fail := func(status int, why string) {
		it.Status = status
		it.Body, _ = json.Marshal(api.Error{Error: why})
	}
	// A proxy to another computer panics to end a request whose answer broke
	// off (http.ErrAbortHandler), which net/http recovers from, but not here.
	defer func() {
		if p := recover(); p != nil {
			fail(http.StatusBadGateway, fmt.Sprintf("reading %s's %s broke off", ask.project, ask.part))
		}
	}()
	// A project's name is one segment of the path, as every route has it.
	if ask.project == "" || ask.project == "." || ask.project == ".." || strings.ContainsAny(ask.project, "/\\") {
		fail(http.StatusNotFound, fmt.Sprintf("no project %q", ask.project))
		return it
	}
	one := r.Clone(ctx)
	one.Method = http.MethodGet
	one.URL = &url.URL{Path: "/v1/projects/" + ask.project + "/" + ask.part, RawQuery: ask.query}
	one.RequestURI = one.URL.RequestURI()
	one.Body, one.ContentLength = http.NoBody, 0
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, one)
	it.Status = rec.Code
	body := rec.Body.Bytes()
	if !json.Valid(body) {
		body, _ = json.Marshal(api.Error{Error: strings.TrimSpace(string(body))})
	}
	it.Body = body
	return it
}
