package daemon

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

func TestParseHeadline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, answer string
		want         api.ReviewHeadline
		ok           bool
	}{
		{
			name:   "plain",
			answer: "TITLE: Settings tabs wrap on small windows\nDESCRIPTION: Settings' tabs now wrap onto two rows instead of scrolling off at 800x600.",
			want:   api.ReviewHeadline{Title: "Settings tabs wrap on small windows", Description: "Settings' tabs now wrap onto two rows instead of scrolling off at 800x600."},
			ok:     true,
		},
		{
			name: "dressed in Markdown, with a trailing period, bullets and a second sentence",
			answer: "Here you go:\n\n**TITLE:** \"Faster `review` modal.\"\n**DESCRIPTION:** The review opens on a short title. It no longer rewrites itself on every push.\n" +
				"- Title made **once**\n* Agents can [replace it](https://x)\n- Lead can too\n- A fourth one\n",
			want: api.ReviewHeadline{Title: "Faster review modal", Description: "The review opens on a short title.",
				Bullets: []string{"Title made once", "Agents can replace it", "Lead can too"}},
			ok: true,
		},
		{
			name:   "description over two lines, no stop",
			answer: "Title: Dark mode\nDescription: The app follows\nthe system's theme",
			want:   api.ReviewHeadline{Title: "Dark mode", Description: "The app follows the system's theme."},
			ok:     true,
		},
		{
			name:   "a version number isn't a sentence's end",
			answer: "TITLE: Node 22\nDESCRIPTION: Agents run Node v22.1 now, e.g. for builds.",
			want:   api.ReviewHeadline{Title: "Node 22", Description: "Agents run Node v22.1 now, e.g. for builds."},
			ok:     true,
		},
		{name: "no description", answer: "TITLE: Something", ok: false},
		{name: "prose", answer: "I changed the settings page so tabs wrap.", ok: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseHeadline(tc.answer)
			if ok != tc.ok {
				t.Fatalf("parseHeadline() ok = %v, want %v (%+v)", ok, tc.ok, got)
			}
			if !ok {
				return
			}
			if got.Title != tc.want.Title || got.Description != tc.want.Description || strings.Join(got.Bullets, "|") != strings.Join(tc.want.Bullets, "|") {
				t.Errorf("parseHeadline() = %+v\nwant %+v", got, tc.want)
			}
		})
	}
	long, _ := parseHeadline("TITLE: " + strings.Repeat("word ", 40) + "\nDESCRIPTION: x.")
	if n := len([]rune(long.Title)); n > headlineTitleMax+1 || !strings.HasSuffix(long.Title, "…") {
		t.Errorf("a long title is %d runes (%q), want it cut at a word to about %d", n, long.Title, headlineTitleMax)
	}
}

func TestCheckHeadline(t *testing.T) {
	t.Parallel()
	h, err := checkHeadline(api.SetReviewHeadlineRequest{Title: " **Dark mode.** ", Description: "The app follows the system's theme.", Bullets: []string{"- Settings has a switch", " "}})
	if err != nil || h.Title != "Dark mode" || len(h.Bullets) != 1 || h.Bullets[0] != "Settings has a switch" {
		t.Errorf("checkHeadline() = %+v, %v", h, err)
	}
	for _, bad := range []api.SetReviewHeadlineRequest{
		{Description: "x."},
		{Title: "x"},
		{Title: strings.Repeat("x", headlineTitleMax+1), Description: "x."},
		{Title: "x", Description: "x.", Bullets: []string{"a", "b", "c", "d"}},
	} {
		if _, err := checkHeadline(bad); err == nil {
			t.Errorf("checkHeadline(%+v) took it", bad)
		}
	}
}

// headlineTest is a project with one finished agent, whose cheap model is a
// fake that answers with answer and keeps what it was asked.
type headlineTest struct {
	d      testDaemon
	a      state.Agent
	mu     sync.Mutex
	asked  []string
	models []string
	answer string
	fail   bool
}

func newHeadlineTest(t *testing.T) *headlineTest {
	t.Helper()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	a := addAgent(t, d, repo, "hello-stack", "agent-01", "Settings")
	commitIn(t, a)
	d.srv.captureEvent(ctx, a.Project, a.Name, "agent_created", map[string]any{"task": "Make the settings page's tabs wrap at 800x600"}, "")
	d.srv.record(ctx, finishedEvent(a, api.AgentChanges{Files: 1}, nil, "Wrapped the tabs. Checked at 800x600.", time.Now()))
	h := &headlineTest{d: d, a: a, answer: "TITLE: Settings tabs wrap\nDESCRIPTION: Settings' tabs wrap onto two rows on small windows."}
	d.srv.askHeadline = func(_ context.Context, via state.Agent, model, ask string) (string, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.asked, h.models = append(h.asked, ask), append(h.models, model)
		if h.fail {
			return "", errors.New("the model is out")
		}
		return h.answer, nil
	}
	return h
}

func (h *headlineTest) calls() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.asked)
}

func (h *headlineTest) headline(t *testing.T) *api.ReviewHeadline {
	t.Helper()
	list := readyToReview(t, h.d, "hello-stack")
	if len(list) != 1 {
		t.Fatalf("ready to review = %+v, want the one agent", list)
	}
	return list[0].Headline
}

// The cheap model is asked with the task, the summary and the diff, and its
// answer is what the review opens on.
func TestHeadlineIsMadeFromTaskSummaryAndDiff(t *testing.T) {
	t.Parallel()
	h := newHeadlineTest(t)
	h.d.srv.makeHeadline(context.Background(), h.a, h.a, "Wrapped the tabs. Checked at 800x600.", nil)
	if h.calls() != 1 {
		t.Fatalf("the model was asked %d times, want once", h.calls())
	}
	ask := h.asked[0]
	for _, want := range []string{"Make the settings page's tabs wrap at 800x600", "Wrapped the tabs. Checked at 800x600.", "settings.txt", "TITLE:", "DESCRIPTION:"} {
		if !strings.Contains(ask, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, ask)
		}
	}
	if h.models[0] != state.CheapModelFor("claude") {
		t.Errorf("asked on %q, want the tool's cheap model %q", h.models[0], state.CheapModelFor("claude"))
	}
	got := h.headline(t)
	if got == nil || got.Title != "Settings tabs wrap" || got.Description != "Settings' tabs wrap onto two rows on small windows." || got.Source != state.HeadlineModel {
		t.Errorf("the review's headline = %+v", got)
	}
}

// Once made, a headline stays: another finish (a push, a new summary)
// doesn't make it again.
func TestHeadlineIsNotMadeAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHeadlineTest(t)
	h.d.srv.makeHeadline(ctx, h.a, h.a, "first", nil)
	h.answer = "TITLE: Something else\nDESCRIPTION: Another sentence."
	h.d.srv.record(ctx, finishedEvent(h.a, api.AgentChanges{Files: 2}, nil, "Pushed a fix for the tests.", time.Now().Add(time.Minute)))
	h.d.srv.makeHeadline(ctx, h.a, h.a, "Pushed a fix for the tests.", nil)
	if h.calls() != 1 {
		t.Errorf("the model was asked %d times, want once", h.calls())
	}
	if got := h.headline(t); got == nil || got.Title != "Settings tabs wrap" {
		t.Errorf("after another finish the headline is %+v, want the first", got)
	}
	// And a review list read doesn't ask for one either.
	readyToReview(t, h.d, "hello-stack")
	time.Sleep(50 * time.Millisecond)
	if h.calls() != 1 {
		t.Errorf("reading the list asked the model again (%d calls)", h.calls())
	}
}

// A failed model call leaves no headline (the app shows the summary), and
// isn't retried at once; an open review without one gets one as the list is
// read.
func TestHeadlineFallsBackAndBackfills(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHeadlineTest(t)
	h.fail = true
	h.d.srv.makeHeadline(ctx, h.a, h.a, "x", nil)
	if got := h.headline(t); got != nil {
		t.Fatalf("a failed call made headline %+v", got)
	}
	h.d.srv.makeHeadline(ctx, h.a, h.a, "x", nil)
	if h.calls() != 1 {
		t.Errorf("a failed call was retried at once (%d calls)", h.calls())
	}

	// An open review from before headlines: none is being made, and the
	// list's read makes it, in the background.
	h.mu.Lock()
	h.fail = false
	h.mu.Unlock()
	h.d.srv.mu.Lock()
	delete(h.d.srv.headlining, h.a.Ref())
	h.d.srv.mu.Unlock()
	if got := h.headline(t); got != nil {
		t.Fatalf("headline = %+v before it was made", got)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if got := h.headline(t); got != nil {
			if got.Title != "Settings tabs wrap" {
				t.Errorf("backfilled headline = %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reading the list never made the open review's headline")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The agent replaces its headline when its work changed, and the lead can
// too; the model's never replaces one they set.
func TestHeadlineOverrides(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHeadlineTest(t)
	h.d.srv.makeHeadline(ctx, h.a, h.a, "x", nil)

	self := func(*http.Request) (state.Agent, error) { return h.a, nil }
	put := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPut, "/v1/self/headline", bytes.NewBufferString(body))
		w := httptest.NewRecorder()
		if err := h.d.srv.setHeadline(state.HeadlineAgent, self)(w, r); err != nil {
			writeError(w, err)
		}
		return w
	}
	if w := put(`{"title":"","description":"x"}`); w.Code < 400 {
		t.Errorf("a headline with no title was taken (%d)", w.Code)
	}
	if w := put(`{"title":"Settings tabs scroll","description":"Settings' tabs scroll sideways instead of wrapping.","bullets":["Arrows at both ends"]}`); w.Code != http.StatusOK {
		t.Fatalf("setting the headline: %d %s", w.Code, w.Body)
	}
	got := h.headline(t)
	if got == nil || got.Title != "Settings tabs scroll" || got.Source != state.HeadlineAgent || len(got.Bullets) != 1 {
		t.Errorf("after the agent set it, headline = %+v", got)
	}

	// The model doesn't replace it, even with the pending state cleared.
	h.d.srv.mu.Lock()
	delete(h.d.srv.headlining, h.a.Ref())
	h.d.srv.mu.Unlock()
	h.d.srv.makeHeadline(ctx, h.a, h.a, "x", nil)
	if got := h.headline(t); got.Title != "Settings tabs scroll" {
		t.Errorf("the model replaced the agent's headline: %+v", got)
	}

	// The lead (or the host's CLI), by the agent's path.
	if _, err := h.d.client.SetReviewHeadline(ctx, h.a.Ref(), api.SetReviewHeadlineRequest{Title: "Settings tabs wrap again", Description: "Back to wrapping."}); err != nil {
		t.Fatal(err)
	}
	if got := h.headline(t); got.Title != "Settings tabs wrap again" || got.Source != state.HeadlineLead || len(got.Bullets) != 0 {
		t.Errorf("after the lead set it, headline = %+v", got)
	}
}
