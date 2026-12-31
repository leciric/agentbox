package daemon

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/api"
)

// A quiet event stream says it's still there: as a comment, which a browser's
// EventSource never shows the page, or with ?ping=1 as a "ping" event, which
// the phone's web app watches to tell a stream that died from a quiet one.
func TestEventStreamKeepalive(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	d.srv.keepalive = 20 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = d.srv.eventStream(w, r) }))
	defer srv.Close()

	beat := func(query string) string {
		ctx, cancel := context.WithTimeout(context.Background(), patience)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/events"+query, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		lines := bufio.NewScanner(res.Body)
		for lines.Scan() {
			line := lines.Text()
			if line == ": keepalive" || strings.HasPrefix(line, "event: ping") {
				return line
			}
		}
		t.Fatalf("the stream%s ended with no keepalive: %v", query, lines.Err())
		return ""
	}
	if got := beat(""); got != ": keepalive" {
		t.Errorf("keepalive = %q, want a comment", got)
	}
	if got := beat("?ping=1"); got != "event: ping" {
		t.Errorf("keepalive with ?ping=1 = %q, want a ping event", got)
	}
}

// slowWriter is a client that stops reading after the stream's first bytes,
// until resume is closed.
type slowWriter struct {
	*httptest.ResponseRecorder
	stuck, resume chan struct{}
	once          sync.Once
}

func (w *slowWriter) Write(b []byte) (int, error) {
	if strings.HasPrefix(string(b), "event: usage") {
		w.once.Do(func() { close(w.stuck); <-w.resume })
	}
	return w.ResponseRecorder.Write(b)
}

// A client that fell behind missed events for good, and nothing told it: what
// it showed stayed wrong until something else read it again. Its stream ends
// once it has read what was kept, as the app reads everything on reconnecting.
func TestEventStreamThatMissedEventsEnds(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	stream := func(ctx context.Context, publish int) (*slowWriter, chan struct{}) {
		w := &slowWriter{ResponseRecorder: httptest.NewRecorder(), stuck: make(chan struct{}), resume: make(chan struct{})}
		ended := make(chan struct{})
		before := d.srv.events.subscribers()
		go func() {
			defer close(ended)
			_ = d.srv.eventStream(w, httptest.NewRequest("GET", "/v1/events", nil).WithContext(ctx))
		}()
		for d.srv.events.subscribers() == before {
			time.Sleep(time.Millisecond)
		}
		d.srv.events.publish(api.EventUsage, api.Usage{})
		<-w.stuck
		for range publish {
			d.srv.events.publish(api.EventSettings, nil)
		}
		close(w.resume)
		return w, ended
	}
	w, ended := stream(t.Context(), 400)
	select {
	case <-ended:
	case <-time.After(patience):
		t.Fatal("the stream went on, missing events")
	}
	if n := strings.Count(w.Body.String(), "event: "+api.EventSettings+"\n"); n < 200 {
		t.Errorf("the client got %d of the events kept for it", n)
	}
	// One that kept up in time goes on.
	ctx, cancel := context.WithCancel(t.Context())
	_, ended = stream(ctx, 100)
	select {
	case <-ended:
		t.Error("the stream ended with nothing missed")
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	<-ended
}

// resumeStream follows the event stream as the app does: it says the last id
// it saw, and calls each with every event until it says to stop.
func resumeStream(t *testing.T, url, last string, each func(id, typ string) bool) (resumed bool, at string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", url+"/v1/events?resume=1", nil)
	if last != "" {
		req.Header.Set("Last-Event-ID", last)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	resumed = res.Header.Get(api.EventsResumed) == "1"
	at = last
	id := ""
	for lines := bufio.NewScanner(res.Body); lines.Scan(); {
		line := lines.Text()
		if v, ok := strings.CutPrefix(line, "id: "); ok {
			id, at = v, v
			if each == nil {
				return resumed, at
			}
		} else if v, ok := strings.CutPrefix(line, "event: "); ok && !each(id, v) {
			return resumed, at
		} else if line == "" {
			id = ""
		}
	}
	t.Fatal("the stream ended")
	return
}

// A stream that broke goes on from the last event the client saw, and one the
// daemon can't go on with says so by not saying it did.
func TestEventStreamResumes(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = d.srv.eventStream(w, r) }))
	defer srv.Close()
	resumed, at := resumeStream(t, srv.URL, "", nil)
	if resumed || at == "" {
		t.Fatalf("a first stream: resumed %v, at %q", resumed, at)
	}
	// Nobody is connected as these happen.
	for i := range 300 { // more than a stream holds
		d.srv.events.publish(api.EventSchedule, api.ScheduleChange{Project: strconv.Itoa(i)})
		d.srv.events.publish(api.EventUsage, api.Usage{})
	}
	var got int
	resumed, at = resumeStream(t, srv.URL, at, func(id, typ string) bool {
		if typ == api.EventUsage {
			t.Error("an old sample of the machines' use came again")
		}
		if typ == api.EventSchedule {
			got++
			if id == "" {
				t.Error("an event with no id")
			}
		}
		return got < 300
	})
	if !resumed || got != 300 {
		t.Errorf("resumed %v with %d events, want all 300", resumed, got)
	}
	// Up to date: it goes on with what comes next.
	d.srv.events.publish(api.EventTodo, api.TodoChange{Project: "web"})
	// The daemon publishes its own as it starts (Connect, the profiles),
	// whenever that is: only an old one coming again is wrong.
	next := false
	resumed, _ = resumeStream(t, srv.URL, at, func(_, typ string) bool {
		if typ == api.EventSchedule {
			t.Error("an event seen already came again")
		}
		next = typ == api.EventTodo
		return !next
	})
	if !resumed || !next {
		t.Errorf("resumed %v, with what came next %v", resumed, next)
	}
	// Of a daemon before this one, of none, or from the future.
	boot, _, _ := strings.Cut(at, ".")
	for _, last := range []string{"another." + strings.TrimPrefix(at, boot+"."), "nonsense", boot + ".x", boot + ".99999999", boot + ".-1"} {
		if resumed, _ := resumeStream(t, srv.URL, last, nil); resumed {
			t.Errorf("resumed from %q", last)
		}
	}
	// A client from before this says and hears nothing of it.
	res, err := http.Get(srv.URL + "/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	d.srv.events.publish(api.EventTodo, api.TodoChange{Project: "web"})
	for lines := bufio.NewScanner(res.Body); lines.Scan(); {
		if line := lines.Text(); strings.HasPrefix(line, "id:") {
			t.Errorf("an older app was sent %q", line)
		} else if strings.HasPrefix(line, "event: "+api.EventTodo) {
			break
		}
	}
}

// The agents' states have no id, so a stream says where it is only after them:
// one that broke among them starts over, or it would never get the rest.
func TestEventStreamSaysWhereItIsAfterTheStates(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	repo := d.fixtureRepo(t, "hello-stack")
	if _, err := d.client.AddProject(t.Context(), api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	addAgent(t, d, repo, "hello-stack", "agent-01", "One")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	rec := httptest.NewRecorder()
	_ = d.srv.eventStream(rec, httptest.NewRequest("GET", "/v1/events?resume=1", nil).WithContext(ctx))
	body := rec.Body.String()
	state, id := strings.Index(body, "event: "+api.EventAgent+"\n"), strings.Index(body, "id: ")
	if state < 0 || id < state {
		t.Errorf("the agent's state is at %d and the stream's place at %d: %q", state, id, body)
	}
}

// A phone is told less than the app, and gets nothing kept for the app.
func TestPhonesEventStreamDoesNotResume(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	_, _, at, _, stop := d.srv.events.resume("")
	stop()
	d.srv.events.publish(api.EventSchedule, api.ScheduleChange{Project: "web"})
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), lanPhoneKey{}, "p1"), 300*time.Millisecond)
	defer cancel()
	r := httptest.NewRequest("GET", "/v1/events?resume=1", nil).WithContext(ctx)
	r.Header.Set("Last-Event-ID", at)
	rec := httptest.NewRecorder()
	_ = d.srv.eventStream(rec, r)
	if rec.Header().Get(api.EventsResumed) != "" || strings.Contains(rec.Body.String(), "id:") || strings.Contains(rec.Body.String(), api.EventSchedule) {
		t.Errorf("a phone's stream: %v %q", rec.Header(), rec.Body)
	}
}

func TestBrokerKeepsWhatItCanAndSkipsNothing(t *testing.T) {
	t.Parallel()
	b := newBroker()
	at := func(n uint64) string { return b.eventID(n) }
	seqs := func(events []api.Event) (first, last uint64) {
		for i, ev := range events {
			if i > 0 && ev.Seq != events[i-1].Seq+1 {
				t.Fatalf("event %d follows %d", ev.Seq, events[i-1].Seq)
			}
		}
		return events[0].Seq, events[len(events)-1].Seq
	}
	for range keepEvents + 10 {
		b.publish(api.EventSettings, nil)
	}
	since, _, _, ok, stop := b.resume(at(10))
	stop()
	if first, last := seqs(since); !ok || first != 11 || last != keepEvents+10 {
		t.Errorf("from the oldest kept: %v, %d to %d", ok, first, last)
	}
	if _, _, _, ok, stop := b.resume(at(9)); ok {
		t.Error("resumed past an event that is gone")
	} else {
		stop()
	}
	// Large ones: bounded by what they take, too.
	big := strings.Repeat("x", 1<<20)
	for range 20 {
		b.publish(api.EventSettings, big)
	}
	if b.keptBytes > keepEventBytes || len(b.kept) > 4 {
		t.Errorf("%d events of %d bytes are kept", len(b.kept), b.keptBytes)
	}

	// One that falls behind has every event up to its last, and none after a
	// gap: it comes back for the rest.
	b = newBroker()
	_, events, start, _, stop := b.resume("")
	defer stop()
	for i := range 400 {
		b.publish(api.EventSettings, i)
		if i == 300 {
			<-events // room again, after some were lost
		}
	}
	got := []api.Event{{Seq: 1}}
	for !b.missed(events) {
		got = append(got, <-events)
	}
	_, last := seqs(got)
	since, _, _, ok, stop2 := b.resume(b.eventID(last))
	defer stop2()
	if first, end := seqs(since); start != b.eventID(0) || !ok || first != last+1 || end != 400 {
		t.Errorf("after %d it is given %d to %d (%v)", last, first, end, ok)
	}
}
