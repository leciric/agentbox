package daemon

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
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
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
	case <-time.After(5 * time.Second):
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
