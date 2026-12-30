package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // a phone's quiet hours are in its own time zone, which the machine may have no file for

	"agentbox/internal/api"
	"agentbox/internal/push"
	"agentbox/internal/state"
)

// Push notifications to the paired phones' app (mobile/), for what the
// desktop would have the user look at: an agent finished, an agent or the
// lead needs them, a pull request is ready to review, a pull request's checks
// turned red. The app registers its Expo push token on the network port
// (PUT /lan/push, only the phone itself), with which kinds it wants and its
// quiet hours; the daemon posts to Expo's push service itself
// (internal/push), which reaches the phone wherever it is. Nothing goes
// through the hub, which has no push relay: Expo holds the app's APNs and FCM
// credentials, so none is needed.
//
// What is pushed stays within the phone's scopes: only a phone that may read
// gets anything, and only while phones are on. A push carries the project,
// the agent and the pull request, never more than its title and a line, and
// the app opens that agent's chat, or the project's review, on a tap. Quiet
// hours drop what happens in them rather than hold it: the app shows it all
// when opened, and a pile of notifications at 7:00 helps nobody.

// phonePushState is the daemon's side of pushing. The zero value posts to
// Expo.
type phonePushState struct {
	client push.Client
	// now is the clock quiet hours are read against; nil is time.Now.
	now func() time.Time
	// sent is what a single push was already sent for, by key, such as a
	// permission request the chat reports again as it changes.
	mu   sync.Mutex
	sent map[string]time.Time
	// receiptAfter is how long after a push its receipt is asked for, and
	// testEvery how often a test's is, for at most testFor; zero is the
	// defaults below.
	receiptAfter, testEvery, testFor time.Duration
}

// Expo takes a push at once and hands it to Apple or Google after: only its
// receipt says that they refused it (the app was removed, or the project has
// no APNs or FCM key). Expo advises 15 minutes; a test, which somebody waits
// for, asks sooner.
const (
	pushReceiptAfter     = 15 * time.Minute
	pushTestReceiptEvery = time.Second
	pushTestReceiptFor   = 8 * time.Second
)

// pushNote is one thing to push, to every phone that wants its kind.
type pushNote struct {
	kind, title, body string
	project, agent    string
	pr                int
	// answer, when set, lets a phone answer from the notification
	// (phonepushanswer.go).
	answer *pushAnswer
}

// data is what the notification carries for the app: what to open.
func (n pushNote) data() map[string]string {
	ref := n.project
	if n.agent != "" {
		ref += "/" + n.agent
	}
	d := map[string]string{"kind": n.kind, "ref": ref}
	if n.pr > 0 {
		d["pr"] = strconv.Itoa(n.pr)
	}
	return d
}

func (n pushNote) message(token string) push.Message {
	ref := n.data()["ref"]
	return push.Message{
		To: token, Title: n.title, Body: n.body, Data: n.data(),
		Sound: "default", Priority: "high", ChannelID: "default", ThreadID: ref,
	}
}

// pushPhones sends n to the phones that want it, in the background: a push
// is never what the thing it reports waits on.
func (s *Server) pushPhones(n pushNote) {
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(s.runCtx), 30*time.Second)
		defer cancel()
		s.sendPushes(ctx, n)
	}()
}

// pushOnce is pushPhones for what may be reported more than once, by key:
// it pushes only the first time in a day.
func (s *Server) pushOnce(key string, n pushNote) {
	p := &s.phonePush
	p.mu.Lock()
	now := time.Now()
	if p.sent == nil {
		p.sent = map[string]time.Time{}
	}
	for k, at := range p.sent {
		if now.Sub(at) > 24*time.Hour {
			delete(p.sent, k)
		}
	}
	_, seen := p.sent[key]
	p.sent[key] = now
	p.mu.Unlock()
	if !seen {
		s.pushPhones(n)
	}
}

// sendPushes sends n to every phone that wants it now, and forgets the
// tokens Expo says reach nobody. It returns how many it sent.
func (s *Server) sendPushes(ctx context.Context, n pushNote) int {
	if on, err := s.store.Flag(ctx, state.SettingLAN); err != nil || !on {
		return 0
	}
	phones, err := s.store.PhonePushes(ctx)
	if err != nil {
		s.logf("push: %v", err)
		return 0
	}
	now := time.Now()
	if s.phonePush.now != nil {
		now = s.phonePush.now()
	}
	var to []state.PhonePush
	for _, p := range phones {
		if p.Token != "" && p.Phone.Can(state.PhoneScopeRead) && slices.Contains(p.Kinds, n.kind) && !quietAt(p, now) {
			to = append(to, p)
		}
	}
	if len(to) == 0 {
		return 0
	}
	// Where the project stands, read once for every phone (phonestatus.go).
	st, title, _ := s.projectStatus(ctx, n.project)
	msgs := make([]push.Message, 0, len(to))
	for _, p := range to {
		msgs = append(msgs, withStatus(n.messageTo(p), n, p, st, title))
	}
	return s.deliverPushes(ctx, msgs)
}

// deliverPushes posts msgs to Expo and returns how many it took. What became
// of those is read later, in the background.
func (s *Server) deliverPushes(ctx context.Context, msgs []push.Message) int {
	sent, taken, _ := s.postPushes(ctx, msgs)
	if sent > 0 {
		go func() {
			ctx := s.runCtx
			select {
			case <-ctx.Done():
				return
			case <-time.After(cmp.Or(s.phonePush.receiptAfter, pushReceiptAfter)):
			}
			ctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			_, _ = s.readReceipts(ctx, taken)
		}()
	}
	return sent
}

// postPushes posts msgs to Expo. It returns how many it took, their tokens by
// ticket, and why it refused the last it didn't.
func (s *Server) postPushes(ctx context.Context, msgs []push.Message) (int, map[string]string, error) {
	tickets, err := s.phonePush.client.Send(ctx, msgs)
	if err != nil {
		s.logf("push: %v", err)
	}
	sent, taken := 0, map[string]string{}
	for i, t := range tickets {
		if t.Status == "ok" {
			sent++
			taken[t.ID] = msgs[i].To
			continue
		}
		err = s.pushRefused(ctx, msgs[i].To, t)
	}
	return sent, taken, err
}

// readReceipts reads what became of the pushes taken, a token by ticket, and
// drops them from it. It returns how many arrived at Apple's or Google's, and
// why the last that didn't was refused. One with no receipt yet stays.
func (s *Server) readReceipts(ctx context.Context, taken map[string]string) (int, error) {
	receipts, err := s.phonePush.client.Receipts(ctx, slices.Sorted(maps.Keys(taken)))
	if err != nil {
		s.logf("push: %v", err)
		return 0, err
	}
	delivered := 0
	for id, r := range receipts {
		token, ok := taken[id]
		if !ok {
			continue
		}
		delete(taken, id)
		if r.Status == "ok" {
			delivered++
			continue
		}
		err = s.pushRefused(ctx, token, r)
	}
	return delivered, err
}

// pushRefused is a push that Expo, Apple or Google refused: a token that
// reaches nobody is forgotten. It returns why, in words.
func (s *Server) pushRefused(ctx context.Context, token string, t push.Ticket) error {
	if t.Gone() {
		if err := s.store.DropPushToken(ctx, token); err != nil {
			s.logf("push: forgetting a phone's token: %v", err)
		}
		return errors.New("this phone's push token no longer works: open the app again to get a new one")
	}
	err := fmt.Errorf("refused by Expo's push service: %s", strings.TrimSpace(t.Details.Error+" "+t.Message))
	s.logf("push: %v", err)
	return err
}

// quietAt says now is in the phone's quiet hours, read in its time zone.
func quietAt(p state.PhonePush, now time.Time) bool {
	if p.QuietFrom == p.QuietTo {
		return false
	}
	if loc, err := time.LoadLocation(p.TimeZone); err == nil && p.TimeZone != "" {
		now = now.In(loc)
	}
	m := now.Hour()*60 + now.Minute()
	if p.QuietFrom < p.QuietTo {
		return m >= p.QuietFrom && m < p.QuietTo
	}
	return m >= p.QuietFrom || m < p.QuietTo
}

// who is how a push names an agent: its title, or its name without one.
func who(name, title string) string {
	if title != "" {
		return title
	}
	return name
}

// pushFinished is an agent's finish: its pull request ready to review when
// it has one open, or just the finish.
func (s *Server) pushFinished(a state.Agent, ev api.AgentEvent) {
	n := pushNote{kind: api.PushFinished, project: a.Project, agent: a.Name, title: who(a.Name, a.Title) + " finished", body: headWords(ev.Summary, 160)}
	if ev.PR != nil && ev.PR.State == "open" {
		n.kind, n.pr = api.PushPRReady, ev.PR.Number
		n.title = fmt.Sprintf("PR #%d is ready to review", ev.PR.Number)
		n.body = who(a.Name, a.Title)
		if ev.PR.Title != "" {
			n.body += ": " + ev.PR.Title
		}
	}
	s.pushPhones(n)
}

// pushFailed is an agent that stopped on an error.
func (s *Server) pushFailed(a state.Agent, note string) {
	s.pushPhones(pushNote{kind: api.PushFinished, project: a.Project, agent: a.Name, title: who(a.Name, a.Title) + " stopped on an error", body: headWords(note, 160)})
}

// pushQuestion is a question that reached the user (notifyQuestion).
func (s *Server) pushQuestion(q state.Question, title string) {
	s.pushOnce("question/"+q.ID, pushNote{kind: api.PushNeedsYou, project: q.Project, agent: q.Agent, title: who(q.Agent, title) + " needs you", body: headWords(q.Text, 160), answer: questionAnswer(q)})
}

// pushPermission is an agent's permission request, while it waits: the chat
// reports it again as it changes, and once answered.
func (s *Server) pushPermission(a state.Agent, p api.ChatAgentPermission) {
	if p.Permission.Outcome != "" {
		return
	}
	body := p.Permission.Title
	if p.Permission.Detail != "" {
		body = p.Permission.Detail
	}
	s.pushOnce("permission/"+p.Ref+"/"+p.Item, pushNote{kind: api.PushNeedsYou, project: a.Project, agent: a.Name, title: who(a.Name, a.Title) + " asks for permission", body: headWords(body, 160), answer: permissionAnswer(p)})
}

// pushChecksFailed is a pull request whose checks just turned red, or are
// red again on a new head. An agent that is gone has no chat to open: the
// tap opens the project's.
func (s *Server) pushChecksFailed(project, agent, title string, here bool, number int, failing string) {
	body := who(agent, title)
	if failing != "" {
		body += ": " + failing
	}
	n := pushNote{kind: api.PushCIFailed, project: project, pr: number, title: fmt.Sprintf("Checks failed on PR #%d", number), body: body}
	if here {
		n.agent = agent
	}
	s.pushPhones(n)
}

// lanPush is GET, PUT and DELETE /lan/push and POST /lan/push/test on the
// network port: the phone's own push notifications.
func (s *Server) lanPush(w http.ResponseWriter, r *http.Request, addr string) {
	p, ok := s.lanPhoneOf(w, r, addr)
	if !ok {
		return
	}
	ctx := r.Context()
	if r.URL.Path == "/lan/push/test" {
		if r.Method != http.MethodPost {
			writeLANError(w, http.StatusMethodNotAllowed, "POST only")
			return
		}
		s.lanPushTest(w, r, p)
		return
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var req api.PhonePush
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10) // the line's words take a few KB
		if err := readJSON(r, &req); err != nil {
			writeLANError(w, http.StatusBadRequest, err.Error())
			return
		}
		row, err := phonePushRow(req)
		if err == nil {
			// Settings changed without the token, or the words: what was
			// registered, if anything, stays.
			if cur, cerr := s.store.PhonePushOf(ctx, p.ID); cerr == nil {
				row.Token = cmp.Or(row.Token, cur.Token)
				row.Platform = cmp.Or(row.Platform, cur.Platform)
				if row.Labels == nil {
					row.Labels = cur.Labels
				}
			}
			// The same phone under another pairing: what it chose there
			// goes with its token. Only registering sends a token, so what
			// comes with it is what the app read, not a new choice.
			if had, herr := s.store.PhonePushByToken(ctx, req.Token); herr == nil && had.PhoneID != p.ID {
				row.Kinds, row.QuietFrom, row.QuietTo = had.Kinds, had.QuietFrom, had.QuietTo
			}
		}
		if err != nil {
			writeLANError(w, http.StatusBadRequest, err.Error())
			return
		}
		row.PhoneID = p.ID
		if err := s.store.SetPhonePush(ctx, row); err != nil {
			writeLANError(w, http.StatusInternalServerError, err.Error())
			return
		}
	case http.MethodDelete:
		if err := s.store.RemovePhonePush(ctx, p.ID); err != nil {
			writeLANError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		writeLANError(w, http.StatusMethodNotAllowed, "GET, PUT or DELETE")
		return
	}
	out := api.PhonePush{Kinds: slices.Clone(api.PushKinds)}
	row, err := s.store.PhonePushOf(ctx, p.ID)
	switch {
	case err == nil:
		out = api.PhonePush{Registered: row.Token != "", Kinds: row.Kinds, QuietFrom: row.QuietFrom, QuietTo: row.QuietTo, TimeZone: row.TimeZone}
	case !errors.Is(err, state.ErrNotFound):
		writeLANError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = writeJSON(w, http.StatusOK, out)
}

// phonePushRow checks what a phone asks for.
func phonePushRow(req api.PhonePush) (state.PhonePush, error) {
	if req.Token != "" && !push.IsToken(req.Token) {
		return state.PhonePush{}, fmt.Errorf("%q isn't an Expo push token", req.Token)
	}
	kinds := []string{}
	for _, k := range api.PushKinds {
		if slices.Contains(req.Kinds, k) {
			kinds = append(kinds, k)
		}
	}
	for _, k := range req.Kinds {
		if !slices.Contains(api.PushKinds, k) {
			return state.PhonePush{}, fmt.Errorf("%q isn't something a phone can be notified about", k)
		}
	}
	const day = 24 * 60
	if req.QuietFrom < 0 || req.QuietFrom >= day || req.QuietTo < 0 || req.QuietTo >= day {
		return state.PhonePush{}, errors.New("quiet hours are minutes after midnight, 0 to 1439")
	}
	if req.TimeZone != "" {
		if _, err := time.LoadLocation(req.TimeZone); err != nil {
			return state.PhonePush{}, fmt.Errorf("%q isn't a time zone", req.TimeZone)
		}
	}
	labels, err := pushLabels(req)
	if err != nil {
		return state.PhonePush{}, err
	}
	return state.PhonePush{Token: req.Token, Kinds: kinds, QuietFrom: req.QuietFrom, QuietTo: req.QuietTo, TimeZone: req.TimeZone,
		Platform: req.Platform, Labels: labels}, nil
}

// lanPushTest sends the phone a notification now, whatever its kinds and
// quiet hours, and says what it was: the app shows it itself when it couldn't
// be pushed, a build with no EAS project among them.
func (s *Server) lanPushTest(w http.ResponseWriter, r *http.Request, p state.Phone) {
	n := pushNote{kind: "test", title: "AgentBox", body: "Notifications from AgentBox on your computer reach this phone."}
	out := api.PhonePushTest{Title: n.title, Body: n.body, Data: n.data()}
	row, err := s.store.PhonePushOf(r.Context(), p.ID)
	switch {
	case errors.Is(err, state.ErrNotFound) || err == nil && row.Token == "":
		out.Error = "this phone has no push token registered"
	case err != nil:
		writeLANError(w, http.StatusInternalServerError, err.Error())
		return
	default:
		row.Phone = p
		if err := s.testPush(r.Context(), n.messageTo(row)); err != nil {
			out.Error = err.Error()
		} else {
			out.Sent = true
		}
	}
	_ = writeJSON(w, http.StatusOK, out)
}

// testPush sends m and waits a little for its receipt, so that a project with
// no push credentials says so rather than "sent". No receipt by then is taken
// for sent: Expo has it.
func (s *Server) testPush(ctx context.Context, m push.Message) error {
	sent, taken, err := s.postPushes(ctx, []push.Message{m})
	if sent == 0 {
		return cmp.Or(err, errors.New("the push service, Expo's, didn't take it"))
	}
	every := cmp.Or(s.phonePush.testEvery, pushTestReceiptEvery)
	for end := time.Now().Add(cmp.Or(s.phonePush.testFor, pushTestReceiptFor)); time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
		n, err := s.readReceipts(ctx, taken)
		if n > 0 || len(taken) == 0 {
			return err
		}
	}
	return nil
}
