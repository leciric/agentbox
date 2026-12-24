package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"agentbox/internal/state"
)

// The Media views must show something within 100 ms of the click, an
// agent's, a project's and every project's alike, opened for the first time
// or again. What the daemon owns of that is two answers: the first page and
// the counts on the filters, which the views ask for together.

// mediaOpenBudget is the most either answer may take at mediaBudgetItems
// items. They take a few ms on a laptop; the budget leaves room for a slow CI
// runner and fails when one of them goes back to reading every item, as the
// counts did (45 ms at 30,000 items, 76 ms at 50,000).
const (
	mediaOpenBudget  = 25 * time.Millisecond
	mediaBudgetItems = 30_000
	mediaMaxRuns     = 60
)

// seedMediaAtScale fills a daemon with what a busy installation holds:
// screenshots, recordings, notes and logs across many agents, 500 of them
// unseen (all the notification history keeps), some kept past their project,
// and a past agent whose 300 items are the oldest of all.
func seedMediaAtScale(t *testing.T, d testDaemon, agents, items int) (project, busy, old string) {
	t.Helper()
	ctx := context.Background()
	a := addTestAgent(t, d)
	names := []string{a.Name}
	for i := 1; i <= agents; i++ {
		b := a
		b.Name = fmt.Sprintf("agent-%03d", i+1)
		b.Title = fmt.Sprintf("Make page %d faster", i)
		b.Instance = "ab-hello-stack-" + b.Name
		if err := d.srv.store.AddAgent(ctx, b); err != nil {
			t.Fatal(err)
		}
		names = append(names, b.Name)
	}
	old, names = names[len(names)-1], names[:len(names)-1]
	base := time.Now().Add(-30 * 24 * time.Hour)
	kinds := []string{"screenshot", "screenshot", "screenshot", "screenshot", "screenshot", "recording", "recording", "recording", "note", "log"}
	for i := range items {
		kind := kinds[i%len(kinds)]
		agent := names[(i/7)%len(names)]
		if i < 300 {
			agent = old
		}
		m := state.Media{
			ID: fmt.Sprintf("m%07d", i), Project: a.Project, Agent: agent, Kind: kind,
			Name: fmt.Sprintf("%s of step %d", kind, i), File: fmt.Sprintf("m%07d/shot.png", i), Mime: "image/png", Size: 180_000 + int64(i%97)*1000,
			SHA256: fmt.Sprintf("%064x", i), Source: "agent", Meta: `{"width":1920,"height":1080,"url":"http://localhost:5173/settings"}`,
			CreatedAt: base.Add(time.Duration(i) * 200 * time.Millisecond),
		}
		switch kind {
		case "recording":
			m.File, m.Mime, m.Meta = fmt.Sprintf("m%07d/recording.mp4", i), "video/mp4", `{"duration":42.5,"width":1920,"height":1080}`
		case "note":
			m.File, m.Mime, m.Text = "", "text/plain", "The settings page now loads in one request."
		}
		if i%25 == 0 && i >= 300 {
			m.Project = "gone-project" // kept past its project, left out of GET /v1/media
		}
		if err := d.srv.store.AddMedia(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 500 {
		if err := d.srv.store.AddNotification(ctx, state.Notification{ID: fmt.Sprintf("n%04d", i), Project: a.Project, Agent: names[i%len(names)],
			Kind: "media", MediaID: fmt.Sprintf("m%07d", items-1-i*3), CreatedAt: time.Now(), Data: []byte("{}")}); err != nil {
			t.Fatal(err)
		}
	}
	return a.Project, names[len(names)/2], old
}

// mediaTiming is how long one request took, the fastest of several, and how
// big its answer was. The fastest, not the median: the tests beside this one
// only ever add time, and a query that reads every item is slow every time.
type mediaTiming struct {
	name    string
	open    bool // what opening a view asks for, which the budget is for
	fastest time.Duration
	bytes   int
}

func timeMediaRequests(t *testing.T, d testDaemon, project, busy, old string, runs int) []mediaTiming {
	t.Helper()
	ctx := context.Background()
	type request struct {
		name string
		open bool
		path string
		q    url.Values
		fn   func(string, url.Values) (any, error)
	}
	list := func(path string, q url.Values) (any, error) { return d.client.MediaPage(ctx, path, q) }
	counts := func(path string, q url.Values) (any, error) { return d.client.MediaCounts(ctx, path, q) }
	page := url.Values{"limit": {"40"}}
	projectPath := "/v1/projects/" + project + "/media"
	busyPath := "/v1/agents/" + project + "/" + busy + "/media"
	oldPath := "/v1/agents/" + project + "/" + old + "/media"
	reqs := []request{
		{"project page", true, projectPath, page, list},
		{"project counts", true, projectPath, url.Values{}, counts},
		{"agent page", true, busyPath, page, list},
		{"agent counts", true, busyPath, url.Values{}, counts},
		{"past agent page", true, oldPath, page, list},
		{"past agent counts", true, oldPath, url.Values{}, counts},
		{"all page", true, "/v1/media", url.Values{"limit": {"40"}, "kind": {"screenshot,recording"}}, list},
		{"all counts", true, "/v1/media", url.Values{"kind": {"screenshot,recording"}}, counts},
		{"agent recordings", false, busyPath, url.Values{"limit": {"40"}, "only": {"recording"}}, list},
		{"unseen page", false, projectPath, url.Values{"limit": {"40"}, "unseen": {"1"}}, list},
		{"unseen counts", false, projectPath, url.Values{"unseen": {"1"}}, counts},
		{"search page", false, projectPath, url.Values{"limit": {"40"}, "q": {"settings 1234"}}, list},
		{"search counts", false, projectPath, url.Values{"q": {"settings 1234"}}, counts},
	}
	var out []mediaTiming
	for _, r := range reqs {
		var times []time.Duration
		var size int
		// One over the budget is tried again, up to mediaMaxRuns: on a busy
		// machine a quiet moment comes, while a slow query never gets faster.
		for n := 0; n < runs || r.open && n < mediaMaxRuns && slices.Min(times) > mediaOpenBudget; n++ {
			start := time.Now()
			v, err := r.fn(r.path, r.q)
			times = append(times, time.Since(start))
			if err != nil {
				t.Fatalf("%s: %v", r.name, err)
			}
			b, _ := json.Marshal(v)
			size = len(b)
		}
		out = append(out, mediaTiming{r.name, r.open, slices.Min(times), size})
	}
	return out
}

// Opening a Media view at mediaBudgetItems items takes the daemon less than
// mediaOpenBudget per answer. AGENTBOX_MEDIA_ITEMS sets another size, and -v
// shows every request's time and size, the filters' too.
func TestMediaListWithinBudget(t *testing.T) {
	t.Parallel()
	items := mediaBudgetItems
	if n, err := strconv.Atoi(os.Getenv("AGENTBOX_MEDIA_ITEMS")); err == nil && n > 300 {
		items = n
	}
	d := startTestDaemon(t, t.TempDir(), oneAgentIncus)
	project, busy, old := seedMediaAtScale(t, d, 60, items)
	t.Logf("%d items, fastest of 9 or more", items)
	for _, m := range timeMediaRequests(t, d, project, busy, old, 9) {
		t.Logf("%-18s %8.2f ms %7d bytes", m.name, float64(m.fastest.Microseconds())/1000, m.bytes)
		if m.open && items == mediaBudgetItems && m.fastest > mediaOpenBudget {
			t.Errorf("%s took %v at %d items, over the %v budget for opening a Media view", m.name, m.fastest, items, mediaOpenBudget)
		}
	}
}
