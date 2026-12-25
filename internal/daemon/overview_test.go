package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/hubapi"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

var overviewNames = []string{api.OverviewLead, api.OverviewSessions, api.OverviewQuestions, api.OverviewIcon, api.OverviewFleet}

// overviewOf is the query for every part of projects.
func overviewOf(projects ...string) string {
	q := url.Values{}
	for _, part := range overviewNames {
		q[part] = projects
	}
	return "/v1/overview?" + q.Encode()
}

func ownRoute(it api.OverviewItem) string {
	path := "/v1/projects/" + url.PathEscape(it.Project) + "/" + it.Part
	if it.Part == api.OverviewQuestions {
		path += "?all=1"
	}
	return path
}

// overviewLines reads an overview's answer, by project and part.
func overviewLines(t *testing.T, body string) map[string]api.OverviewItem {
	t.Helper()
	out := map[string]api.OverviewItem{}
	for line := range strings.Lines(body) {
		var it api.OverviewItem
		if err := json.Unmarshal([]byte(line), &it); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		key := it.Project + " " + it.Part
		if _, twice := out[key]; twice {
			t.Errorf("%s is answered twice", key)
		}
		out[key] = it
	}
	return out
}

// sameAsAlone checks that get's caller is told no more, and no less, by an
// overview of projects than by each part's own route.
func sameAsAlone(t *testing.T, get func(path string) (int, string), projects ...string) map[string]api.OverviewItem {
	t.Helper()
	code, body := get(overviewOf(projects...))
	if code != http.StatusOK {
		t.Fatalf("the overview = %d %s", code, body)
	}
	items := overviewLines(t, body)
	if len(items) != len(overviewNames)*len(projects) {
		t.Errorf("%d parts of %d projects were answered", len(items), len(projects))
	}
	for key, it := range items {
		code, body := get(ownRoute(it))
		var alone, together any
		_ = json.Unmarshal([]byte(body), &alone)
		_ = json.Unmarshal(it.Body, &together)
		a, _ := json.Marshal(alone)
		b, _ := json.Marshal(together)
		if it.Late || it.Status != code || string(a) != string(b) {
			t.Errorf("%s in the overview = %d %s\nalone = %d %s", key, it.Status, b, code, a)
		}
	}
	return items
}

func through(t *testing.T, h http.Handler) func(string) (int, string) {
	return func(path string) (int, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec.Code, rec.Body.String()
	}
}

func overOverview(t *testing.T, d testDaemon) func(string) (int, string) {
	return func(path string) (int, string) {
		return newPhone(t, "http://agentbox", d.client.HTTPClient().Transport).do("GET", path, "")
	}
}

func TestOverviewIsWhatEachRouteAnswers(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	addProjects(t, d, "web", "api")
	if err := d.srv.store.AddQuestion(t.Context(), state.Question{ID: "q1", Project: "web", Agent: "agent-1", Text: "Which port?", Status: state.QuestionEscalated, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	get := overOverview(t, d)
	items := sameAsAlone(t, get, "web", "api", "nope", state.HomeProject)
	if got := string(items["web questions"].Body); !strings.Contains(got, "Which port?") {
		t.Errorf("web's questions = %s", got)
	}
	if it := items["nope fleet"]; it.Status != http.StatusNotFound {
		t.Errorf("a project there isn't = %+v", it)
	}
	// A name can't lead anywhere else.
	_, body := get("/v1/overview?lead=" + url.QueryEscape("web/../../settings") + "&lead=..&lead=" + url.QueryEscape("web/secrets?x="))
	for key, it := range overviewLines(t, body) {
		if it.Status != http.StatusNotFound {
			t.Errorf("%s = %d %s", key, it.Status, it.Body)
		}
	}
	for _, path := range []string{"/v1/overview", "/v1/overview?secrets=web", "/v1/overview?lead=web&terminal=web"} {
		if code, body := get(path); code != http.StatusBadRequest {
			t.Errorf("GET %s = %d %s", path, code, body)
		}
	}
}

// A hub's user reaches this machine through remoteHandler: the overview is
// what the routes there answer them, refusals too.
func TestOverviewThroughTheHub(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	addProjects(t, d, "web", "api")
	sameAsAlone(t, through(t, d.srv.hubHandler()), "web", "api", "nope")
	// Another machine of the account is no user: its lead reaches one
	// project's lead routes, and no overview.
	r := httptest.NewRequest("GET", overviewOf("web"), nil)
	r.Header.Set(hubapi.HeaderPeer, "env-1")
	rec := httptest.NewRecorder()
	d.srv.hubHandler().ServeHTTP(rec, r)
	if rec.Code < 400 {
		t.Errorf("another machine's overview = %d %s", rec.Code, rec.Body)
	}
	// What a way in refuses alone, it refuses in an overview.
	some := offersOverview(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/projects/api/") {
			_ = writeJSON(w, http.StatusForbidden, api.Error{Error: "not yours"})
			return
		}
		d.srv.routes().ServeHTTP(w, r)
	}))
	items := sameAsAlone(t, through(t, some), "web", "api")
	if it := items["api fleet"]; it.Status != http.StatusForbidden {
		t.Errorf("a refused project = %+v", it)
	}
}

func TestOverviewFromAnotherComputerOfTheAccount(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	addProjects(t, d, "web")
	window := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { d.srv.connectPeerServeEnv(w, r, r.URL.Path) })
	sameAsAlone(t, through(t, window), "web", "nope")
	// Showing its agents in a project there reaches no overview.
	agents := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { d.srv.connectPeerServeAPI(w, r, r.URL.Path, false) })
	if code, body := through(t, agents)(overviewOf("web")); code != http.StatusForbidden {
		t.Errorf("through /lan/peer/api/ = %d %s", code, body)
	}
}

func TestPhoneReadsNoOverview(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	addProjects(t, d, "web")
	d.srv.lan.mu.Lock()
	d.srv.lan.own = true
	d.srv.lan.addresses = func() []string { return []string{"127.0.0.1"} }
	d.srv.lan.mu.Unlock()
	port, on := freePort(t), true
	if _, err := d.client.UpdateLAN(t.Context(), api.UpdateLANRequest{Enabled: &on, Port: &port}); err != nil {
		t.Fatal(err)
	}
	pairing, err := d.client.PairLAN(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	phone := newPhone(t, "http://127.0.0.1:"+strconv.Itoa(port), nil)
	if code, body := phone.do("POST", "/lan/pair", `{"secret":"`+secretOf(t, pairing)+`","name":"Pixel"}`, "Origin", "http://127.0.0.1:"+strconv.Itoa(port)); code >= 300 {
		t.Fatalf("pairing = %d %s", code, body)
	}
	st, _ := d.client.LAN(t.Context())
	all := []string{}
	for scope := range lanScopeVerb {
		all = append(all, scope)
	}
	if _, err := d.client.UpdateLANPhone(t.Context(), st.Phones[0].ID, api.UpdateLANPhoneRequest{Scopes: all}); err != nil {
		t.Fatal(err)
	}
	// Whatever it may do.
	if code, _ := phone.do("GET", "/api/v1/projects/web/lead", ""); code != http.StatusOK {
		t.Errorf("a phone's own read = %d", code)
	}
	if code, body := phone.do("GET", "/api"+overviewOf("web"), ""); code != http.StatusForbidden {
		t.Errorf("a phone's overview = %d %s", code, body)
	}
	// Nor would one that got as far as the route.
	for name, ctx := range map[string]context.Context{
		"a phone's":             context.WithValue(t.Context(), lanPhoneKey{}, "p1"),
		"a paired AgentBox's":   context.WithValue(t.Context(), sharePeerKey{}, state.SharePeer{ID: "s1"}),
		"one from a new way in": t.Context(),
	} {
		var h http.Handler = d.srv.routes()
		if ctx != t.Context() {
			h = offersOverview(h)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", overviewOf("web"), nil).WithContext(ctx))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s overview = %d %s", name, rec.Code, rec.Body)
		}
	}
}

// A paired AgentBox reads no overview of this one, and its own app's overview
// has what this one shares with it, and refuses the rest, as each route does.
func TestShareReadsNoMoreInAnOverview(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	owner, peer := startTestDaemon(t, t.TempDir(), fakeIncus), startTestDaemon(t, t.TempDir(), fakeIncus)
	owner.srv.peering.running = func(context.Context, []string) int { return 0 }
	owner.srv.lan.mu.Lock()
	owner.srv.lan.own = true
	owner.srv.lan.addresses = func() []string { return []string{"127.0.0.1"} }
	owner.srv.lan.mu.Unlock()
	addProjects(t, owner, "shared", "private")
	addProjects(t, peer, "mine")
	port, on := freePort(t), true
	if _, err := owner.client.UpdateLAN(ctx, api.UpdateLANRequest{Enabled: &on, Port: &port}); err != nil {
		t.Fatal(err)
	}
	pairing, err := owner.client.PairShare(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := peer.client.AddShareRemote(ctx, pairing.Link)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := owner.client.Share(ctx)
	if _, err := owner.client.UpdateSharePeer(ctx, st.Peers[0].ID, api.UpdateSharePeerRequest{Projects: &[]string{"shared"}}); err != nil {
		t.Fatal(err)
	}
	shared := remote.ID + "~shared"
	waitFor(t, "the shared project on the peer", func() bool { return slices.Equal(remoteNames(t, peer), []string{shared}) })

	c := peer.srv.remoteConn(remote.ID)
	for _, projects := range [][]string{{"shared"}, {"private"}, {"shared", "private"}} {
		resp, err := c.request(ctx, http.DefaultClient, http.MethodGet, overviewOf(projects...), nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("a paired AgentBox's overview of %v = %d", projects, resp.StatusCode)
		}
	}
	// Nor does its stream go on from an event of this daemon's: it would be
	// given the projects it wasn't.
	_, _, at, _, stop := owner.srv.events.resume("")
	stop()
	owner.srv.events.publish(api.EventSchedule, api.ScheduleChange{Project: "private"})
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(sctx, http.MethodGet, c.base()+"/v1/events?resume=1", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Last-Event-ID", at)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.Header.Get(api.EventsResumed) != "" {
		t.Errorf("a paired AgentBox's stream = %d, resumed %q", resp.StatusCode, resp.Header.Get(api.EventsResumed))
	}
	owner.srv.events.publish(api.EventSchedule, api.ScheduleChange{Project: "shared"})
	for lines := bufio.NewScanner(resp.Body); lines.Scan(); {
		line := lines.Text()
		if strings.HasPrefix(line, "id:") || strings.Contains(line, "private") {
			t.Errorf("a paired AgentBox was sent %q", line)
		}
		if strings.Contains(line, `"project":"shared"`) && strings.Contains(line, api.EventSchedule) {
			break
		}
	}

	private := remote.ID + "~private"
	items := sameAsAlone(t, overOverview(t, peer), "mine", shared, private)
	if it := items[shared+" lead"]; it.Status != http.StatusOK {
		t.Errorf("the shared project = %d %s", it.Status, it.Body)
	}
	for _, part := range overviewNames {
		if it := items[private+" "+part]; it.Status < 400 {
			t.Errorf("the project that isn't shared, %s = %d %s", part, it.Status, it.Body)
		}
	}
}

// overviewServer answers overviews of h.
func overviewServer(t *testing.T, s *Server, h http.HandlerFunc) *httptest.Server {
	srv := httptest.NewServer(offersOverview(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/overview" {
			if err := s.overview(w, r); err != nil {
				writeError(w, err)
			}
			return
		}
		h(w, r)
	})))
	t.Cleanup(srv.Close)
	return srv
}

// One project that hangs, breaks or panics is its own trouble: the others are
// answered at once, and it is said not to be.
func TestOverviewWaitsForNoProject(t *testing.T) {
	t.Parallel()
	s := &Server{overviewDeadline: 3 * overviewSlowPatience}
	var hung atomic.Int32
	srv := overviewServer(t, s, func(w http.ResponseWriter, r *http.Request) {
		switch project := strings.Split(r.URL.Path, "/")[3]; {
		case strings.HasPrefix(project, "stuck"):
			hung.Add(1)
			<-r.Context().Done()
			hung.Add(-1)
			w.WriteHeader(http.StatusInternalServerError)
		case project == "broken":
			_ = writeJSON(w, http.StatusBadGateway, api.Error{Error: "can't be reached"})
		case project == "cut":
			panic(http.ErrAbortHandler)
		case project == "odd":
			http.Error(w, "404 page not found", http.StatusNotFound)
		default:
			_ = writeJSON(w, http.StatusOK, map[string]string{"project": project})
		}
	})
	// More that hang than are read at once, first in line.
	var projects []string
	for i := range overviewSlow + 1 {
		projects = append(projects, fmt.Sprintf("stuck%d", i))
	}
	projects = append(projects, "broken", "cut", "odd")
	for i := range 20 {
		projects = append(projects, fmt.Sprintf("p%d", i))
	}
	started := time.Now()
	resp, err := http.Get(srv.URL + overviewOf(projects...))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	status, late := map[string]int{}, 0
	var last time.Duration
	for lines := bufio.NewScanner(resp.Body); lines.Scan(); {
		var it api.OverviewItem
		if err := json.Unmarshal(lines.Bytes(), &it); err != nil {
			t.Fatal(err)
		}
		if it.Late {
			late++
			if !strings.HasPrefix(it.Project, "stuck") || it.Status != 0 || it.Body != nil {
				t.Errorf("late: %+v", it)
			}
			continue
		}
		last = time.Since(started)
		status[it.Project]++
		want := map[string]int{"broken": 502, "cut": 502, "odd": 404}[it.Project]
		if want == 0 {
			want = 200
		}
		if it.Status != want || want != 200 && !strings.Contains(string(it.Body), `"error"`) {
			t.Errorf("%s's %s = %d %s, want %d", it.Project, it.Part, it.Status, it.Body, want)
		}
	}
	if len(status) != 23 || late != len(overviewNames)*(overviewSlow+1) {
		t.Errorf("%d projects answered and %d parts late", len(status), late)
	}
	if last >= s.overviewDeadline {
		t.Errorf("the last ready part came after %s", last)
	}
	waitFor(t, "the stuck reads to be called off", func() bool { return hung.Load() == 0 })
}

// A slow machine takes longer in all than a quiet overview is given: nothing
// is late while answers come.
func TestOverviewWaitsWhileAnswersCome(t *testing.T) {
	t.Parallel()
	srv := overviewServer(t, &Server{overviewDeadline: time.Second}, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/fleet") {
			time.Sleep(250 * time.Millisecond)
		}
		_ = writeJSON(w, http.StatusOK, struct{}{})
	})
	var projects []string
	for i := range 6 * overviewSlow {
		projects = append(projects, fmt.Sprintf("p%d", i))
	}
	started := time.Now()
	_, body := newPhone(t, srv.URL, nil).do("GET", overviewOf(projects...), "")
	for key, it := range overviewLines(t, body) {
		if it.Late {
			t.Errorf("%s was late", key)
		}
	}
	if took := time.Since(started); took < time.Second {
		t.Errorf("it took %s: too fast to tell", took)
	}
}

func TestOverviewReadsAFewAtOnce(t *testing.T) {
	t.Parallel()
	var now, most atomic.Int32
	srv := overviewServer(t, &Server{}, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/fleet") {
			n := now.Add(1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			time.Sleep(5 * time.Millisecond)
			now.Add(-1)
		}
		_ = writeJSON(w, http.StatusOK, struct{}{})
	})
	var projects []string
	for i := range 40 {
		projects = append(projects, fmt.Sprintf("p%d", i))
	}
	if items := func() int {
		code, body := newPhone(t, srv.URL, nil).do("GET", overviewOf(projects...), "")
		if code != http.StatusOK {
			t.Fatal(code, body)
		}
		return len(overviewLines(t, body))
	}(); items != 40*len(overviewNames) {
		t.Errorf("%d parts", items)
	}
	if most.Load() > overviewSlow {
		t.Errorf("%d fleets were read at once", most.Load())
	}
}
