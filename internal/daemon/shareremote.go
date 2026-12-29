package daemon

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"

	"github.com/coder/websocket"
)

// The other side of sharing (sharepeers.go): this AgentBox paired with an
// owner, and shows the projects the owner shares as its own, so the app opens
// their chats, sends prompts and watches their agents as it does a local
// project's.
//
// A remote project's name here is "<remote>~<project>": no project's slug has
// a "~" (naming.ProjectSlug). The socket's API (shareProxy) sends a request
// for such a project to its owner's share gateway, with the name its owner
// knows and the token the pairing gave, and names the project as it is known
// here in what comes back. GET /v1/projects and GET /v1/agents have the
// remote projects' added, and each remote's event stream is published here,
// renamed the same way (remoteEvents).

// remoteSep is between a remote's id and its project's name.
const remoteSep = state.RemoteProjectSep

type shareRemotes struct {
	mu    sync.Mutex
	conns map[string]*remoteConn // by the remote's id
	// client is what reaches the owners; a field for tests.
	client *http.Client
	// quick says a host is a Cloudflare quick tunnel's, whose address
	// changes (shareaddress.go); nil is trycloudflare.com's. A field for
	// tests.
	quick func(host string) bool
}

func newShareRemotes() *shareRemotes {
	return &shareRemotes{conns: map[string]*remoteConn{}, client: &http.Client{}}
}

// remoteConn is a remote as this daemon runs it.
type remoteConn struct {
	r      state.ShareRemote
	token  string
	cancel context.CancelFunc
	parent context.Context // what runRemote ran it in, which a move runs the new one in
	srv    *Server         // whose name its requests say (sharename.go); nil in tests

	mu       sync.Mutex
	projects []json.RawMessage // its shared projects, renamed, the last time it answered
	agents   []json.RawMessage
	listedAt time.Time
	// readAt is when those were read, kept on disk with them (lastreads.go),
	// and stale that the owner hasn't answered since: it's away, or hasn't
	// answered this daemon yet.
	readAt time.Time
	stale  bool
	err    string
	// A remote that didn't answer is asked again only after retryAt, each
	// failure in a row waiting longer (backoff), and by one list at a time
	// (listing): the others are served what it last shared meanwhile.
	retryAt time.Time
	backoff time.Duration
	listing bool
	// dropped counts dropRemoteLists: a list begun before one isn't shown.
	dropped int
	// machineUp says this computer is connected to it to take agents
	// (remoteMachine), and machineErr why not; runOn is what remoteRunOn
	// found for each project, a moment ago.
	machineUp  bool
	machineErr string
	runOn      map[string]runOnHit
	// away says its events can't reach it now, so what is written in its
	// projects is kept for it (shareoutbox.go) rather than tried; outbox
	// wakes what sends that (remoteOutbox), and sending is the kept write
	// on its way this moment, which can't be taken back.
	away    bool
	outbox  chan struct{}
	sending int64
	// gone says the owner's address changed, as the user is told
	// (findRemoteAgain), and findAt when to look for the owner again, which
	// waits findWait longer each time it isn't found.
	gone     string
	findAt   time.Time
	findWait time.Duration
}

// remoteRetry is how long a remote that didn't answer is left alone, at first
// and at most.
const (
	remoteRetryFirst = 5 * time.Second
	remoteRetryMax   = time.Minute
)

// sayName tells the owner what this AgentBox is called now.
func (c *remoteConn) sayName(ctx context.Context, h http.Header) {
	if c.srv != nil {
		c.srv.setShareName(ctx, h)
	}
}

func (c *remoteConn) base() string { return strings.TrimRight(c.r.URL, "/") + "/share/api" }

// requestAt is a request to the owner's own path, outside its API.
func (c *remoteConn) requestAt(ctx context.Context, client *http.Client, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.r.URL, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	return client.Do(req)
}

func (c *remoteConn) request(ctx context.Context, client *http.Client, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	c.sayName(req.Context(), req.Header)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return client.Do(req)
}

// remoteOf splits a project's name here into its remote and its name there.
func remoteOf(name string) (id, project string, ok bool) {
	id, project, ok = strings.Cut(name, remoteSep)
	return id, project, ok && id != "" && project != ""
}

func (s *Server) remoteConn(id string) *remoteConn {
	rs := s.peering.remotes
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.conns[id]
}

// startShareRemotes runs every remote this AgentBox paired with.
func (s *Server) startShareRemotes(ctx context.Context) {
	remotes, err := s.store.ShareRemotes(ctx)
	if err != nil {
		s.logf("share: %v", err)
		return
	}
	for _, r := range remotes {
		s.runRemote(ctx, r)
	}
}

func (s *Server) runRemote(ctx context.Context, r state.ShareRemote) {
	s.runRemoteFrom(ctx, r, nil)
}

// runRemoteFrom is runRemote for a remote that moved from was, whose projects
// and agents show until the owner lists them again at its new address
// (moveRemote): the same, but the app has nothing to show meanwhile without.
func (s *Server) runRemoteFrom(ctx context.Context, r state.ShareRemote, was *remoteConn) {
	token, err := s.secrets().Open(r.Token)
	if err != nil {
		s.logf("share: %s's token can't be read: %v", r.Name, err)
		return
	}
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	c := &remoteConn{r: r, token: token, cancel: cancel, parent: parent, srv: s, outbox: make(chan struct{}, 1)}
	if was != nil {
		was.mu.Lock()
		c.projects, c.agents, c.readAt, c.stale = was.projects, was.agents, was.readAt, true
		was.mu.Unlock()
	} else {
		var kept keptRemote
		if at, ok := s.last.load(ctx, state.LastReadKey{Kind: lastRemote.name, Owner: state.LastReadRemote(r.ID)}, &kept); ok {
			c.projects, c.agents, c.readAt, c.stale = kept.Projects, kept.Agents, at, true
		}
	}
	rs := s.peering.remotes
	rs.mu.Lock()
	if old := rs.conns[r.ID]; old != nil {
		old.cancel()
	}
	rs.conns[r.ID] = c
	rs.mu.Unlock()
	go s.remoteEvents(ctx, c)
	go s.remoteMachine(ctx, c)
	go s.remoteOutbox(ctx, c)
}

func (s *Server) shareRemoteInfo(r state.ShareRemote) api.ShareRemote {
	out := api.ShareRemote{ID: r.ID, Name: r.Name, URL: r.URL, Paired: r.Created, LeadProjects: r.LeadProjects}
	if out.LeadProjects == nil {
		out.LeadProjects = []string{}
	}
	if c := s.remoteConn(r.ID); c != nil {
		c.mu.Lock()
		out.Projects, out.Error = len(c.projects), cmp.Or(c.gone, c.err)
		out.Machine, out.MachineError = c.machineUp, c.machineErr
		out.Access = ownerAccess(c.projects)
		c.mu.Unlock()
	}
	return out
}

// shareLink is what a pairing link holds: the owner's address and the
// secret.
func shareLink(link string) (base, secret string, err error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", errors.New("that isn't a pairing link: copy the whole link from Settings → Other AgentBoxes on the other AgentBox")
	}
	frag, _ := url.ParseQuery(u.Fragment)
	if secret = frag.Get("share"); secret == "" {
		return "", "", errors.New("that link has no pairing code in it: make a new one in Settings → Other AgentBoxes on the other AgentBox, under Pair another AgentBox")
	}
	u.Fragment, u.RawQuery = "", ""
	return strings.TrimRight(u.String(), "/"), secret, nil
}

func (s *Server) addShareRemote(w http.ResponseWriter, r *http.Request) error {
	var req api.AddShareRemoteRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	base, secret, err := shareLink(req.Link)
	if err != nil {
		return err
	}
	ctx := r.Context()
	// Where the owner tells this machine its new address, and the pairings
	// this machine has already, in case the link is from one of their owners
	// at a new address (shareaddress.go).
	urls, _ := s.shareURLs(ctx)
	body, _ := json.Marshal(api.SharePairRequest{Secret: secret, Name: s.shareName(ctx), URLs: urls, Again: s.shareAgain(secret)})
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	preq, err := http.NewRequestWithContext(pctx, http.MethodPost, base+"/share/pair", bytes.NewReader(body))
	if err != nil {
		return err
	}
	preq.Header.Set("Content-Type", "application/json")
	resp, err := s.peering.remotes.client.Do(preq)
	if err != nil {
		return fmt.Errorf("the other AgentBox can't be reached at %s: %w", base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		var e api.Error
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("the other AgentBox answered %s", resp.Status)
	}
	var out api.SharePairResponse
	if err := json.Unmarshal(raw, &out); err != nil || (out.Token == "" && out.Peer == "") {
		return errors.New("the other AgentBox answered with no token: is it AgentBox?")
	}
	if out.Token == "" {
		rem, err := s.pairedAgain(ctx, base, secret, out)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, s.shareRemoteInfo(rem))
	}
	sealed, err := s.secrets().Seal(out.Token)
	if err != nil {
		return err
	}
	id := make([]byte, 3)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	rem := state.ShareRemote{ID: "r" + hex.EncodeToString(id), Name: strings.TrimSpace(out.Owner), URL: base, Token: sealed, Created: time.Now()}
	if rem.Name == "" {
		rem.Name = "AgentBox"
	}
	if err := s.store.AddShareRemote(ctx, rem); err != nil {
		return err
	}
	s.logf("share: paired with %s at %s", rem.Name, base)
	s.runRemote(s.runCtx, rem)
	s.publishShare(ctx)
	s.events.publish(api.EventProject, struct{}{})
	return writeJSON(w, http.StatusOK, s.shareRemoteInfo(rem))
}

func (s *Server) removeShareRemote(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if err := s.store.RemoveShareRemote(r.Context(), id); err != nil {
		return err
	}
	rs := s.peering.remotes
	rs.mu.Lock()
	if c := rs.conns[id]; c != nil {
		c.cancel()
		delete(rs.conns, id)
	}
	rs.mu.Unlock()
	s.last.forget(state.LastReadRemote(id))
	s.forgetRemoteHere(id)
	_ = s.store.ForgetPairedLeadOps(r.Context(), id, time.Now().Add(-30*24*time.Hour))
	s.publishShare(r.Context())
	s.events.publish(api.EventProject, struct{}{})
	s.publishOutbox(r.Context()) // what waited for it went with it
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// remoteEvents publishes a remote's event stream here, with its projects
// renamed, connecting again after a pause whenever it ends.
func (s *Server) remoteEvents(ctx context.Context, c *remoteConn) {
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		err := s.remoteEventsOnce(ctx, c)
		// Who is in its projects is told again when it is back.
		s.forgetRemoteHere(c.r.ID)
		if ctx.Err() != nil {
			return
		}
		if s.findRemoteAgain(ctx, c, err) {
			return // at its new address, on a connection of its own
		}
		c.mu.Lock()
		changed := c.err != errText(err)
		c.err = errText(err)
		if lastRevoked(err) {
			s.dropRemoteLists(c)
		}
		// Unless it answered itself (it unpaired this AgentBox, say), what
		// is written in its projects waits for it.
		c.away = !errors.As(err, new(remoteRefusal))
		c.mu.Unlock()
		if changed {
			s.publishShare(ctx)
			s.events.publish(api.EventProject, struct{}{})
		}
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, 30*time.Second)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Server) remoteEventsOnce(ctx context.Context, c *remoteConn) error {
	next, done, err := s.openRemoteEvents(ctx, c)
	if err != nil {
		return err
	}
	defer done()
	c.mu.Lock()
	hadErr := c.err != ""
	c.err = ""
	c.listedAt = time.Time{} // list again: what it shares may have changed while it was away
	c.retryAt, c.backoff = time.Time{}, 0
	c.away = false
	hadErr = hadErr || c.gone != ""
	c.gone, c.findAt, c.findWait = "", time.Time{}, 0
	c.mu.Unlock()
	c.kickOutbox() // what was kept for it goes now
	if hadErr {
		s.publishShare(ctx)
	}
	// Reached: it is told where this machine is, if it wasn't yet, and
	// which projects here its leads may message.
	s.peering.addrs.soon("remote/" + c.r.ID)
	go s.sendLeadProjects(ctx, c)
	s.events.publish(api.EventProject, struct{}{})
	for {
		ev, err := next()
		if errors.Is(err, io.EOF) {
			return eventsStopped{errors.New(c.r.Name + "'s events stopped")}
		}
		if err != nil {
			return eventsStopped{fmt.Errorf("%s's events stopped: %w", c.r.Name, err)}
		}
		if ev.Type == api.EventProject {
			c.mu.Lock()
			c.listedAt = time.Time{}
			c.mu.Unlock()
		}
		data := fromRemote(ev.Data, c)
		switch ev.Type {
		case api.EventHere:
			s.remoteHere(c.r.ID, data)
		case shareNameEventType:
			s.remoteRenamed(ctx, c, ev.Data)
			continue
		case shareNoticeEvent:
			// A notification for this AgentBox's user (sharenotices.go).
			s.remoteNoticeIn(ctx, data)
			continue
		case shareLeadEvent:
			// One of its leads writing to one of this machine's, as it
			// named them (pairedleads.go).
			s.leadDownFromOwner(ctx, c, ev.Data)
			continue
		case api.EventNotification:
			// The owner's user's, from an owner from before it kept them:
			// only a media item's unseen mark is this AgentBox's too.
			if !shareNoticeFor(ev.Type, data, "") {
				continue
			}
		case api.EventQuestion:
			s.remoteQuestionMoved(ctx, data)
		}
		s.events.publish(ev.Type, json.RawMessage(data))
	}
}

// eventsStopped is a remote's event stream ending after it connected.
type eventsStopped struct{ error }

func (e eventsStopped) Unwrap() error { return e.error }

// remoteSilence is how long a remote's WebSocket may say nothing, not even
// its beat (shareBeat), before it is taken for lost and connected again.
const remoteSilence = time.Minute

// openRemoteEvents connects to a remote's event stream, whose events next
// returns one by one, and done closes. It asks for a WebSocket, which a
// Cloudflare quick tunnel passes on at once where it holds server-sent
// events back (shareEvents); an AgentBox from before that answers with
// server-sent events instead, read as they come.
func (s *Server) openRemoteEvents(ctx context.Context, c *remoteConn) (next func() (api.Event, error), done func(), err error) {
	header := http.Header{"Authorization": {"Bearer " + c.token}}
	c.sayName(ctx, header)
	conn, resp, err := websocket.Dial(ctx, c.base()+"/v1/events", &websocket.DialOptions{
		HTTPClient: s.peering.remotes.client,
		HTTPHeader: header,
	})
	switch {
	case err == nil:
		conn.SetReadLimit(32 << 20)
		return func() (api.Event, error) {
			for {
				rctx, cancel := context.WithTimeout(ctx, remoteSilence)
				_, data, err := conn.Read(rctx)
				cancel()
				if err != nil {
					return api.Event{}, err
				}
				var ev api.Event
				if json.Unmarshal(data, &ev) == nil && ev.Type != "" && ev.Type != shareBeat {
					return ev, nil
				}
			}
		}, func() { _ = conn.CloseNow() }, nil
	case resp == nil:
		return nil, nil, fmt.Errorf("%s can't be reached: %w", c.r.Name, err)
	case resp.StatusCode != http.StatusOK:
		return nil, nil, remoteStatusError(c, resp)
	}
	resp, err = c.request(ctx, s.peering.remotes.client, http.MethodGet, "/v1/events", nil)
	if err != nil {
		return nil, nil, fmt.Errorf("%s can't be reached: %w", c.r.Name, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		return nil, nil, remoteStatusError(c, resp)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 32<<20)
	return func() (api.Event, error) {
		for sc.Scan() {
			data, ok := bytes.CutPrefix(sc.Bytes(), []byte("data: "))
			if !ok {
				continue
			}
			var ev api.Event
			if json.Unmarshal(data, &ev) == nil && ev.Type != "" {
				return ev, nil
			}
		}
		return api.Event{}, cmp.Or(sc.Err(), io.EOF)
	}, func() { _ = resp.Body.Close() }, nil
}

// remoteStatusError is why a remote didn't answer OK: a remoteRefusal when
// the answer is its own, not what stands between saying it's away
// (ownerAway).
func remoteStatusError(c *remoteConn, resp *http.Response) error {
	var e api.Error
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	out := remoteStatus{code: resp.StatusCode, msg: fmt.Sprintf("%s answered %s", c.r.Name, resp.Status)}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		out.msg = fmt.Sprintf("%s unpaired this AgentBox: pair again with a new link from it", c.r.Name)
	case json.Unmarshal(raw, &e) == nil && e.Error != "":
		out.msg = fmt.Sprintf("%s: %s", c.r.Name, e.Error)
	}
	if ownerAway(resp.StatusCode, raw) {
		return out
	}
	return remoteRefusal{out}
}

// remoteRefusal is an error a remote answered with itself: it can be
// reached.
type remoteRefusal struct{ error }

func (e remoteRefusal) Unwrap() error { return e.error }

// remoteStatus is an owner's answer that wasn't a success, by its HTTP
// status: what findRemoteAgain tells an owner that moved by.
type remoteStatus struct {
	code int
	msg  string
}

func (e remoteStatus) Error() string { return e.msg }

// keptRemote is what is kept on disk of what a remote shares.
type keptRemote struct{ Projects, Agents []json.RawMessage }

// dropRemoteLists forgets what a remote shared, which it no longer does with
// this AgentBox. The caller holds c.mu.
func (s *Server) dropRemoteLists(c *remoteConn) {
	c.projects, c.agents, c.readAt = nil, nil, time.Time{}
	c.dropped++
	s.last.forget(state.LastReadRemote(c.r.ID))
}

// remoteWait is how long the app's lists wait for an owner that answered last
// time, or that never has: an online one takes far less, and the event of its
// that has the app asking is then in the answer.
const remoteWait = time.Second

// remoteListsShown is remoteLists for the app's lists, which don't wait for an
// owner that can't be reached: they get what it last shared, each project
// saying when that was, and EventProject once it has answered again.
func (s *Server) remoteListsShown(ctx context.Context, c *remoteConn) (projects, agents []json.RawMessage) {
	c.mu.Lock()
	wait := remoteWait
	if c.stale && !c.readAt.IsZero() {
		wait = 0
	}
	c.mu.Unlock()
	listed := make(chan struct{})
	var late atomic.Bool
	late.Store(wait == 0)
	s.last.behind.Go(func() {
		changed := s.listRemote(s.background(), c)
		close(listed)
		if changed && late.Load() {
			s.events.publish(api.EventProject, struct{}{})
		}
	})
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-listed:
		case <-ctx.Done():
			late.Store(true)
		case <-timer.C:
			late.Store(true)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	projects = make([]json.RawMessage, len(c.projects))
	for i, p := range c.projects {
		projects[i] = withReadAt(p, c.readAt, c.stale)
	}
	return projects, c.agents
}

// withReadAt says in a remote project when it was read.
func withReadAt(project json.RawMessage, at time.Time, stale bool) json.RawMessage {
	var m map[string]json.RawMessage
	var r api.ProjectRemote
	if json.Unmarshal(project, &m) != nil || json.Unmarshal(m["remote"], &r) != nil {
		return project
	}
	r.FetchedAt, r.Stale = &at, stale
	m["remote"], _ = json.Marshal(r)
	out, err := json.Marshal(m)
	if err != nil {
		return project
	}
	return out
}

// remoteLists are a remote's shared projects and their agents, renamed, read
// again when older than a few seconds or when its events said a project
// changed. A remote that doesn't answer is left alone a while (retryAt), so
// a list of projects doesn't wait on it each time: what it last shared, or
// nothing, shows meanwhile.
func (s *Server) remoteLists(ctx context.Context, c *remoteConn) (projects, agents []json.RawMessage) {
	s.listRemote(ctx, c)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.projects, c.agents
}

// listRemote is remoteLists' read, saying whether it changed what there is to
// show.
func (s *Server) listRemote(ctx context.Context, c *remoteConn) (changed bool) {
	c.mu.Lock()
	if time.Since(c.listedAt) < 5*time.Second || time.Now().Before(c.retryAt) || c.listing {
		c.mu.Unlock()
		return false
	}
	c.listing = true
	dropped := c.dropped
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.listing = false
		c.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	get := func(path string) ([]json.RawMessage, error) {
		resp, err := c.request(ctx, s.peering.remotes.client, http.MethodGet, path, nil)
		if err != nil {
			return nil, fmt.Errorf("%s can't be reached: %w", c.r.Name, err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, remoteStatusError(c, resp)
		}
		var items []json.RawMessage
		if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
			return nil, err
		}
		for i, it := range items {
			items[i] = fromRemote(it, c)
		}
		return items, nil
	}
	token := s.last.token(lastRemote, state.LastReadRemote(c.r.ID), "", s.last.since())
	projects, err := get("/v1/projects")
	var agents []json.RawMessage
	var aerr error
	if err == nil {
		// Its agents can fail on their own (its machines unreadable a moment):
		// the projects still show, with the agents it last listed.
		agents, aerr = get("/v1/agents")
		var refused remoteStatus
		if errors.As(aerr, new(remoteRefusal)) && errors.As(aerr, &refused) && refused.code == http.StatusUnauthorized {
			err = aerr // unpaired since it listed the projects
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dropped != dropped {
		return true // it stopped sharing meanwhile: what it listed before is gone
	}
	if err != nil {
		c.err = err.Error()
		c.backoff = min(max(2*c.backoff, remoteRetryFirst), remoteRetryMax)
		c.retryAt = time.Now().Add(c.backoff)
		// What it last shared shows until it answers again, unless it answered
		// that it doesn't share with this AgentBox any more.
		changed = !c.stale
		c.stale = true
		if lastRevoked(err) {
			changed = changed || len(c.projects) > 0
			s.dropRemoteLists(c)
		}
		return changed
	}
	if aerr != nil && !lastRevoked(aerr) {
		agents = c.agents
	}
	for i, p := range projects {
		projects[i] = withRemote(p, api.ProjectRemote{ID: c.r.ID, Owner: c.r.Name})
	}
	changed = c.stale || !slices.EqualFunc(c.projects, projects, bytesEqual) || !slices.EqualFunc(c.agents, agents, bytesEqual)
	c.projects, c.agents, c.listedAt, c.err = projects, agents, time.Now(), ""
	c.readAt, c.stale = c.listedAt, false
	c.retryAt, c.backoff = time.Time{}, 0
	s.last.put(lastRemote, state.LastReadRemote(c.r.ID), "", token, keptRemote{projects, agents}, c.readAt)
	return changed
}

func bytesEqual(a, b json.RawMessage) bool { return bytes.Equal(a, b) }

// ownerAccess is the access an owner gives this AgentBox, as the projects it
// last listed carry it (withRemote): one level per peer, so the first says.
func ownerAccess(projects []json.RawMessage) string {
	for _, p := range projects {
		var v struct {
			Remote api.ProjectRemote `json:"remote"`
		}
		if json.Unmarshal(p, &v) == nil {
			return v.Remote.Access
		}
	}
	return ""
}

func withRemote(project json.RawMessage, r api.ProjectRemote) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(project, &m) != nil {
		return project
	}
	if access, ok := m[shareAccessKey]; ok {
		_ = json.Unmarshal(access, &r.Access)
		delete(m, shareAccessKey)
	}
	m["remote"], _ = json.Marshal(r)
	out, err := json.Marshal(m)
	if err != nil {
		return project
	}
	return out
}

func (s *Server) remoteConns() []*remoteConn {
	rs := s.peering.remotes
	rs.mu.Lock()
	defer rs.mu.Unlock()
	out := make([]*remoteConn, 0, len(rs.conns))
	for _, c := range rs.conns {
		out = append(out, c)
	}
	return out
}

// renameJSON names the projects in data as they are known here: a
// "project", the project of a "ref", a job's "target" or a chat event's
// "agent" ("project/agent"),
// and the "name" of a project itself. Numbers are kept as they were.
func renameJSON(data json.RawMessage, remote string) json.RawMessage {
	if len(data) == 0 || (data[0] != '{' && data[0] != '[') {
		return data
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return data
	}
	out, err := json.Marshal(renameValue(v, remote))
	if err != nil {
		return data
	}
	return out
}

func renameValue(v any, remote string) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = renameValue(x[i], remote)
		}
	case map[string]any:
		_, isProject := x["displayName"]
		_, hasIcon := x["iconVersion"]
		for k, val := range x {
			str, isStr := val.(string)
			switch {
			case isStr && str != "" && k == "project" && str != state.HomeProject:
				x[k] = remote + remoteSep + str
			case isStr && (k == "ref" || k == "target" || k == "agent") && strings.Contains(str, "/"):
				x[k] = remote + remoteSep + str
			case isStr && str != "" && k == "name" && isProject && hasIcon:
				x[k] = remote + remoteSep + str
			default:
				x[k] = renameValue(val, remote)
			}
		}
	}
	return v
}

// unrename names a remote's projects as their owner knows them, in a
// request's body or query.
func unrename(b []byte, remote string) []byte {
	return bytes.ReplaceAll(b, []byte(`"`+remote+remoteSep), []byte(`"`))
}

// shareProxy is the socket's API with the remote projects in it: what is
// asked of one goes to its owner (proxyRemote), and the lists of projects and
// agents have theirs added.
func (s *Server) shareProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if m := shareProjectRoute.FindStringSubmatch(path); m != nil {
			if id, project, ok := remoteOf(m[2]); ok {
				if m[1] == "projects" && m[3] == "/run-on" && r.Method == http.MethodGet {
					c := s.remoteConn(id)
					if c == nil {
						writeError(w, fmt.Errorf("project %s: this AgentBox isn't paired with the one that shared it any more: %w", m[2], state.ErrNotFound))
						return
					}
					_ = writeJSON(w, http.StatusOK, s.remoteRunOn(r.Context(), c, project))
					return
				}
				// A question one of this computer's agents asked, which the
				// owner's lead made for this AgentBox (sharenotices.go).
				if m[1] == "projects" && s.answerGuestQuestion(w, r, id, project, m[3]) {
					return
				}
				path := "/v1/" + m[1] + "/" + project + m[3]
				// A message, a prompt or an answer is kept while its
				// owner is away (shareoutbox.go).
				if act, ok := shareActivityOf(r.Method, path); ok && shareQueueable(act.kind) {
					if c := s.remoteConn(id); c != nil {
						s.remoteWrite(w, r, c, m[2], path, act)
						return
					}
				}
				s.proxyRemote(w, r, id, path, nil)
				return
			}
		}
		switch {
		case r.Method == http.MethodPost && path == "/v1/agents":
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if err != nil {
				writeError(w, err)
				return
			}
			var req struct {
				Project string `json:"project"`
			}
			_ = json.Unmarshal(body, &req)
			if id, _, ok := remoteOf(req.Project); ok {
				s.proxyRemote(w, r, id, path, body)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		case r.Method == http.MethodGet && path == "/v1/agents" && strings.Contains(r.URL.Query().Get("project"), remoteSep):
			if id, _, ok := remoteOf(r.URL.Query().Get("project")); ok {
				s.proxyRemote(w, r, id, path, nil)
				return
			}
		// GET /v1/agents?project=<a local project> is that project's agents
		// only: no remote's are added to it.
		case r.Method == http.MethodGet && (path == "/v1/projects" || (path == "/v1/agents" && r.URL.Query().Get("project") == "")) && len(s.remoteConns()) > 0:
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			var items []json.RawMessage
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &items) != nil {
				copyRecorded(w, rec)
				return
			}
			for _, c := range s.remoteConns() {
				projects, agents := s.remoteListsShown(r.Context(), c)
				if path == "/v1/projects" {
					items = append(items, projects...)
				} else {
					items = append(items, agents...)
				}
			}
			_ = writeJSON(w, http.StatusOK, items)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func copyRecorded(w http.ResponseWriter, rec *httptest.ResponseRecorder) {
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

// proxyRemote sends a request about one of a remote's projects to its owner,
// as path there, and names its projects as they are known here in the
// answer.
func (s *Server) proxyRemote(w http.ResponseWriter, r *http.Request, id, path string, body []byte) {
	c := s.remoteConn(id)
	if c == nil {
		writeError(w, fmt.Errorf("project %s: this AgentBox isn't paired with the one that shared it any more: %w", r.PathValue("project"), state.ErrNotFound))
		return
	}
	target, err := url.Parse(c.base() + path)
	if err != nil {
		writeError(w, err)
		return
	}
	target.RawQuery = strings.ReplaceAll(r.URL.RawQuery, id+remoteSep, "")
	if body == nil && r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		if body, err = io.ReadAll(io.LimitReader(r.Body, 96<<20)); err != nil {
			writeError(w, err)
			return
		}
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = target
			pr.Out.Host = target.Host
			for _, h := range []string{"Cookie", "Origin", "Referer", "Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-Dest"} {
				pr.Out.Header.Del(h)
			}
			pr.Out.Header.Set("Authorization", "Bearer "+c.token)
			if body != nil {
				b := unrename(body, id)
				pr.Out.Body = io.NopCloser(bytes.NewReader(b))
				pr.Out.ContentLength = int64(len(b))
				pr.Out.Header.Set("Content-Length", strconv.Itoa(len(b)))
			}
		},
		Transport:     s.peering.remotes.client.Transport,
		FlushInterval: -1,
		ModifyResponse: func(resp *http.Response) error {
			if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
				return nil
			}
			raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
			_ = resp.Body.Close()
			if err != nil {
				return err
			}
			out := fromRemote(raw, c)
			resp.Body = io.NopCloser(bytes.NewReader(out))
			resp.ContentLength = int64(len(out))
			resp.Header.Set("Content-Length", strconv.Itoa(len(out)))
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			_ = writeJSON(w, http.StatusBadGateway, api.Error{Error: fmt.Sprintf("%s can't be reached: %v", c.r.Name, err)})
		},
	}
	rp.ServeHTTP(w, r)
}
