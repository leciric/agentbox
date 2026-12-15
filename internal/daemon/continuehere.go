package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// "Continue here": an agent of a synced project (projectsync.go) that another
// of the user's computers runs, carried on on this one — whether or not that
// computer is on. Nothing is asked of it: what this computer has is the last
// copy of the agent's records sync brought (the kinds below, which this file
// writes and reads and sync carries without looking inside), and its work is
// on GitHub, where every computer pushes its agents' work in progress
// (agent.Manager.PushWIP, from syncAgentRecords).
//
// Each record has one writer, its owner, so an agent's line is several
// records, one per computer that ran it, and every computer reads the same
// answer from them (liveCopies): the copy that carries on is the one with
// the latest generation, the time its computer took the agent on (when it
// was made, for the first). So:
//
//  1. Here (continueHere, a job): the agent made from its record, its branch
//     and work in progress fetched from GitHub (agent.Arrival.FromRemote),
//     its chat put back and its AI tool's session when one came along; then
//     this computer's record of it, with a newer generation, published.
//  2. There, whenever that computer next syncs (reconcileSyncedAgents, which
//     projectsync.go calls after each pull): its copy is superseded, so it is
//     handed over (agent.Manager.HandOver) — what its worktree held that this
//     computer didn't take pushed to agent.LeftRef — and retired like an
//     agent moved to a paired AgentBox, its past chat saying where it went.
//     Its record then says so, and where that work went.
//  3. Here again, at the next sync: the chat of the agent is told of that
//     work, once (left_noted).

// Kinds of sync record this file owns. Each is keyed by the agent's id.
const (
	syncKindAgent   = "agent"
	syncKindChat    = "agent_chat"
	syncKindSession = "agent_session"
)

// syncedAgent is a syncKindAgent record's body.
type syncedAgent struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Title        string    `json:"title,omitempty"`
	AI           string    `json:"ai"`
	Interface    string    `json:"interface,omitempty"`
	Autonomous   bool      `json:"autonomous,omitempty"`
	FinishNotice string    `json:"finishNotice,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	Branch       string    `json:"branch"`
	BaseRef      string    `json:"baseRef,omitempty"`
	BaseCommit   string    `json:"baseCommit,omitempty"`
	Status       string    `json:"status"`
	// Busy is a turn running when it was written.
	Busy bool `json:"busy,omitempty"`
	// WIP is the work in progress last pushed to its WIP ref, at WIPAt.
	WIP   string    `json:"wip,omitempty"`
	WIPAt time.Time `json:"wipAt,omitzero"`
	// Generation is when its computer took it on: liveCopies' order.
	Generation time.Time `json:"generation"`
	// ContinuedFrom is the computer it was taken from, and Took the commit
	// it started from here.
	ContinuedFrom string `json:"continuedFrom,omitempty"`
	Took          string `json:"took,omitempty"`
	// HandedTo is set once its computer handed it over to that one, and
	// LeftRef is where the work it still had went ("" for none).
	HandedTo string `json:"handedTo,omitempty"`
	LeftRef  string `json:"leftRef,omitempty"`
}

// syncedChat is a syncKindChat record's body, gzipped.
type syncedChat struct {
	SessionID string           `json:"sessionId,omitempty"`
	Items     []syncedChatItem `json:"items"`
}

type syncedChatItem struct {
	ID       string          `json:"id"`
	Position int64           `json:"position"`
	Data     json.RawMessage `json:"data"`
}

// syncedSession is a syncKindSession record's body, gzipped: the AI tool's
// session file (agent.SessionExport), by tool so others can travel the same
// way.
type syncedSession struct {
	Tool     string `json:"tool"`
	ID       string `json:"id"`
	Worktree string `json:"worktree"`
	Data     []byte `json:"data"`
}

// agentCopy is one computer's record of an agent.
type agentCopy struct {
	Owner     string
	UpdatedAt time.Time
	syncedAgent
}

// syncMachine is this computer's Connect machine id: "" when it isn't signed
// in, and syncs nothing.
func (s *Server) syncMachine(ctx context.Context) string {
	id, _ := s.store.Setting(ctx, state.SettingConnectMachine)
	return id
}

// putOwnRecord writes this computer's record of kind and key, unless it holds
// that already: deleted writes a tombstone.
func (s *Server) putOwnRecord(ctx context.Context, sp state.SyncProject, me, kind, key string, body []byte, deleted bool) error {
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	if had, err := s.store.SyncRecord(ctx, sp.SyncID, me, kind, key); err == nil && had.Deleted == deleted && (deleted || had.Hash == hash) {
		return nil
	} else if err != nil && !errors.Is(err, state.ErrNotFound) {
		return err
	} else if errors.Is(err, state.ErrNotFound) && deleted {
		return nil
	}
	seq, err := s.store.NextSyncSeq(ctx, sp.SyncID, me)
	if err != nil {
		return err
	}
	rec := state.SyncRecord{SyncID: sp.SyncID, Owner: me, Kind: kind, Key: key, Seq: seq, Deleted: deleted, Hash: hash, FP: hash, Body: body, UpdatedAt: time.Now()}
	if deleted {
		rec.Body, rec.Hash, rec.FP = nil, "", ""
	}
	return s.store.PutSyncRecords(ctx, []state.SyncRecord{rec})
}

func gzipJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if err := json.NewEncoder(z).Encode(v); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func gunzipJSON(data []byte, v any) error {
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer func() { _ = z.Close() }()
	return json.NewDecoder(io.LimitReader(z, 1<<30)).Decode(v)
}

// syncAgentRecords writes this computer's records of project's agents, for
// sync to carry to the user's other computers: each agent's, after pushing
// its work in progress to GitHub; its chat; and its AI tool's session when
// its chat changed. An agent gone from here leaves a tombstone, unless it was
// handed over, whose record says so instead. Nothing for a project that isn't
// synced, or a computer not signed in to Connect.
func (s *Server) syncAgentRecords(ctx context.Context, project string) error {
	sp, err := s.store.SyncProjectOf(ctx, project)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil || !sp.Enabled {
		return err
	}
	me := s.syncMachine(ctx)
	if me == "" {
		return nil
	}
	agents, err := s.store.Agents(ctx, project)
	if err != nil {
		return err
	}
	m := s.manager(nil)
	live := map[string]bool{}
	var errs []error
	for _, a := range agents {
		if a.IsLead() || a.ID == "" || a.Status == state.AgentCreating {
			continue
		}
		live[a.ID] = true
		if err := s.syncOneAgent(ctx, m, sp, me, a); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.Ref(), err))
		}
	}
	own, err := s.store.SyncRecordsOf(ctx, sp.SyncID, me)
	if err != nil {
		return err
	}
	for _, rec := range own {
		if rec.Deleted || live[rec.Key] || !strings.HasPrefix(rec.Kind, syncKindAgent) {
			continue
		}
		if say, err := s.store.SyncAgentOf(ctx, sp.SyncID, rec.Key); err == nil && say.HandedTo != "" {
			continue // handed over: its record says where it went
		}
		if err := s.putOwnRecord(ctx, sp, me, rec.Kind, rec.Key, nil, true); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Server) syncOneAgent(ctx context.Context, m *agent.Manager, sp state.SyncProject, me string, a state.Agent) error {
	var prev syncedAgent
	if rec, err := s.store.SyncRecord(ctx, sp.SyncID, me, syncKindAgent, a.ID); err == nil && !rec.Deleted {
		_ = json.Unmarshal(rec.Body, &prev)
	}
	say, err := s.store.SyncAgentOf(ctx, sp.SyncID, a.ID)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return err
	}
	if say.HandedTo != "" {
		return nil // handed over, and its retirement here not done yet
	}
	body := syncedAgent{
		ID: a.ID, Name: a.Name, Title: a.Title, AI: a.AI, Interface: a.Interface, Autonomous: a.Autonomous,
		FinishNotice: a.FinishNotice, CreatedAt: a.CreatedAt, Branch: a.Branch, BaseRef: a.BaseRef, BaseCommit: a.BaseCommit,
		Status: string(a.Status), Busy: s.chat.Busy(a), WIP: prev.WIP, WIPAt: prev.WIPAt,
		Generation: a.CreatedAt, ContinuedFrom: say.ContinuedFrom, Took: say.Took,
	}
	if !say.Generation.IsZero() {
		body.Generation = say.Generation
	}
	var errs []error
	if a.Branch != "" {
		wip, err := m.PushWIP(ctx, a, prev.WIP)
		switch {
		case errors.Is(err, agent.ErrNoWIP):
		case err != nil:
			errs = append(errs, err)
		case wip != prev.WIP:
			body.WIP, body.WIPAt = wip, time.Now()
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if err := s.putOwnRecord(ctx, sp, me, syncKindAgent, a.ID, raw, false); err != nil {
		return err
	}
	if changed, err := s.syncAgentChat(ctx, sp, me, a); err != nil {
		errs = append(errs, err)
	} else if changed {
		if e, err := m.ExportSession(ctx, a); err == nil {
			if zb, err := gzipJSON(syncedSession{Tool: e.Tool, ID: e.ID, Worktree: e.Worktree, Data: e.Data}); err == nil {
				errs = append(errs, s.putOwnRecord(ctx, sp, me, syncKindSession, a.ID, zb, false))
			}
		} else if !errors.Is(err, agent.ErrNoSession) {
			s.logf("sync: %s's session stays here: %v", a.Ref(), err)
		}
	}
	return errors.Join(errs...)
}

// syncAgentChat writes a's chat record, and says it changed.
func (s *Server) syncAgentChat(ctx context.Context, sp state.SyncProject, me string, a state.Agent) (bool, error) {
	items, err := s.store.ChatItems(ctx, a.Project, a.Name)
	if err != nil {
		return false, err
	}
	c, err := s.store.Chat(ctx, a.Project, a.Name)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return false, err
	}
	body := syncedChat{SessionID: c.SessionID, Items: make([]syncedChatItem, 0, len(items))}
	for _, it := range items {
		body.Items = append(body.Items, syncedChatItem{ID: it.ID, Position: it.Position, Data: it.Data})
	}
	// The hash is of what it says, not of its gzip, which needn't be stable.
	plain, err := json.Marshal(body)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(plain)
	fp := hex.EncodeToString(sum[:])
	if had, err := s.store.SyncRecord(ctx, sp.SyncID, me, syncKindChat, a.ID); err == nil && !had.Deleted && had.FP == fp {
		return false, nil
	}
	zb, err := gzipJSON(body)
	if err != nil {
		return false, err
	}
	seq, err := s.store.NextSyncSeq(ctx, sp.SyncID, me)
	if err != nil {
		return false, err
	}
	zsum := sha256.Sum256(zb)
	return true, s.store.PutSyncRecords(ctx, []state.SyncRecord{{
		SyncID: sp.SyncID, Owner: me, Kind: syncKindChat, Key: a.ID, Seq: seq, FP: fp, Hash: hex.EncodeToString(zsum[:]), Body: zb, UpdatedAt: time.Now(),
	}})
}

// agentCopies are every computer's records of sync's agents, by agent id.
func (s *Server) agentCopies(ctx context.Context, syncID string) (map[string][]agentCopy, error) {
	recs, err := s.store.SyncRecordsOfKind(ctx, syncID, syncKindAgent)
	if err != nil {
		return nil, err
	}
	out := map[string][]agentCopy{}
	for _, rec := range recs {
		var b syncedAgent
		if json.Unmarshal(rec.Body, &b) != nil || b.ID != rec.Key {
			continue
		}
		out[rec.Key] = append(out[rec.Key], agentCopy{Owner: rec.Owner, UpdatedAt: rec.UpdatedAt, syncedAgent: b})
	}
	return out, nil
}

// liveCopy is the copy of an agent that carries on: the latest generation of
// those not handed over, the owner's id breaking a tie so every computer
// picks the same. false when every copy was handed over.
func liveCopy(copies []agentCopy) (agentCopy, bool) {
	var best agentCopy
	found := false
	for _, c := range copies {
		if c.HandedTo != "" {
			continue
		}
		if !found || c.Generation.After(best.Generation) || (c.Generation.Equal(best.Generation) && c.Owner > best.Owner) {
			best, found = c, true
		}
	}
	return best, found
}

// computerName is how machine reads, from what sync last heard of it.
func (s *Server) computerName(ctx context.Context, sp state.SyncProject, machine string) string {
	if peers, err := s.store.SyncPeers(ctx, sp.SyncID); err == nil {
		for _, p := range peers {
			if p.MachineID == machine && p.Name != "" {
				return p.Name
			}
		}
	}
	if machine == sp.Owner && sp.OwnerName != "" {
		return sp.OwnerName
	}
	return "your other computer"
}

// syncedElsewhere are the agents of project that another of the user's
// computers carries on, as this computer last heard of them.
func (s *Server) syncedElsewhere(ctx context.Context, project string) ([]api.SyncedAgent, error) {
	sp, err := s.store.SyncProjectOf(ctx, project)
	if errors.Is(err, state.ErrNotFound) {
		return []api.SyncedAgent{}, nil
	}
	if err != nil {
		return nil, err
	}
	me := s.syncMachine(ctx)
	copies, err := s.agentCopies(ctx, sp.SyncID)
	if err != nil {
		return nil, err
	}
	synced := map[string]time.Time{}
	if peers, err := s.store.SyncPeers(ctx, sp.SyncID); err == nil {
		for _, p := range peers {
			synced[p.MachineID] = p.LastSynced
		}
	}
	out := []api.SyncedAgent{}
	for _, cs := range copies {
		c, ok := liveCopy(cs)
		if !ok || c.Owner == me {
			continue
		}
		out = append(out, api.SyncedAgent{
			ID: c.ID, Name: c.Name, Title: c.Title, AI: c.AI, Branch: c.Branch, Status: c.Status, Busy: c.Busy,
			Computer: c.Owner, ComputerName: s.computerName(ctx, sp, c.Owner),
			UpdatedAt: c.UpdatedAt, SyncedAt: synced[c.Owner], WIP: c.WIP, WIPAt: c.WIPAt,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// listSyncedAgents is GET /v1/projects/{project}/synced-agents.
func (s *Server) listSyncedAgents(w http.ResponseWriter, r *http.Request) error {
	out, err := s.syncedElsewhere(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// syncedAgentNamed is the agent of project another computer carries on that
// is called name there or has the id name.
func (s *Server) syncedAgentNamed(ctx context.Context, project, name string) (api.SyncedAgent, bool) {
	elsewhere, err := s.syncedElsewhere(ctx, project)
	if err != nil {
		return api.SyncedAgent{}, false
	}
	for _, a := range elsewhere {
		if a.ID == name {
			return a, true
		}
	}
	for _, a := range elsewhere {
		if a.Name == name {
			return a, true
		}
	}
	return api.SyncedAgent{}, false
}

// startContinueHere answers a move of project's agent name to this machine
// when name is an agent another of the user's computers carries on: a job
// carrying it on here. handled is false for any other agent.
func (s *Server) startContinueHere(w http.ResponseWriter, r *http.Request, project, name, to string) (handled bool, err error) {
	sa, ok := s.syncedAgentNamed(r.Context(), project, name)
	if !ok {
		return false, nil
	}
	if to != "local" && to != "here" {
		return true, fmt.Errorf("%s runs on %s: it can only be carried on here (\"local\"), from where it is synced", sa.Name, sa.ComputerName)
	}
	if err := s.diskRefusal("continuing " + sa.Name + " here"); err != nil {
		return true, err
	}
	return true, s.startJob(w, "continue", project+"/"+sa.Name, func(ctx context.Context, log io.Writer) (any, error) {
		return s.continueHere(ctx, log, project, sa.ID)
	})
}

// continueHere carries on here project's agent id, which another of the
// user's computers ran, from the last copy of its records sync brought and
// its work on GitHub.
func (s *Server) continueHere(ctx context.Context, log io.Writer, project, id string) (api.MoveResult, error) {
	var out api.MoveResult
	sp, err := s.store.SyncProjectOf(ctx, project)
	if err != nil {
		return out, fmt.Errorf("%s isn't synced with your other computers: %w", project, err)
	}
	me := s.syncMachine(ctx)
	if me == "" {
		return out, errors.New("this computer isn't signed in to AgentBox Connect")
	}
	guard := "continue:" + id
	if !s.startMoving(guard) {
		return out, errors.New("it is being carried on here already")
	}
	defer s.doneMoving(guard)
	copies, err := s.agentCopies(ctx, sp.SyncID)
	if err != nil {
		return out, err
	}
	c, ok := liveCopy(copies[id])
	if !ok {
		return out, errors.New("no computer carries that agent on any more")
	}
	if c.Owner == me {
		return out, fmt.Errorf("%s runs on this computer already", c.Name)
	}
	from := s.computerName(ctx, sp, c.Owner)
	age := time.Since(c.UpdatedAt).Round(time.Second)
	_, _ = fmt.Fprintf(log, "Carrying %s on here from %s, as its copy synced %s ago says\n", c.Name, from, age)
	if c.Busy {
		_, _ = fmt.Fprintf(log, "It was mid-turn then: what it did after its last push of its work stays on %s\n", from)
	}
	if err := s.awaitImage(ctx, log); err != nil {
		return out, err
	}

	var chatBody syncedChat
	if rec, err := s.store.SyncRecord(ctx, sp.SyncID, c.Owner, syncKindChat, id); err == nil && !rec.Deleted {
		if err := gunzipJSON(rec.Body, &chatBody); err != nil {
			s.logf("continue: %s's chat record: %v", c.Name, err)
		}
	}
	var sess syncedSession
	home := ""
	if rec, err := s.store.SyncRecord(ctx, sp.SyncID, c.Owner, syncKindSession, id); err == nil && !rec.Deleted {
		if err := gunzipJSON(rec.Body, &sess); err == nil && sess.Tool == c.AI && sess.ID == chatBody.SessionID {
			if home, err = agent.SessionHome(agent.SessionExport{Tool: sess.Tool, ID: sess.ID, Worktree: sess.Worktree, Data: sess.Data}); err != nil {
				s.logf("continue: %s's session: %v", c.Name, err)
			}
		}
	}
	if home != "" {
		defer func() { _ = os.RemoveAll(home) }()
	}

	m := s.manager(log)
	arrived, err := m.Arrive(ctx, project, agent.Arrival{
		Name: c.Name, ID: c.ID, Title: c.Title, AI: c.AI, Interface: c.Interface, Autonomous: c.Autonomous,
		FinishNotice: c.FinishNotice, CreatedAt: c.CreatedAt, Branch: c.Branch, BaseRef: c.BaseRef, BaseCommit: c.BaseCommit,
		FromRemote: true, Want: c.WIP, Worktree: sess.Worktree, Session: home, SessionID: sess.ID,
		Added: func(ctx context.Context, a state.Agent, _ map[string]string) error {
			items := make([]state.ChatItem, 0, len(chatBody.Items))
			for _, it := range chatBody.Items {
				items = append(items, state.ChatItem{ID: it.ID, Position: it.Position, Data: it.Data})
			}
			if err := s.store.SaveChatItems(ctx, a.Project, a.Name, items); err != nil {
				return err
			}
			ch := state.Chat{}
			if home != "" {
				ch.SessionID = sess.ID
			}
			return s.store.SaveChat(ctx, a.Project, a.Name, ch)
		},
	})
	if err != nil {
		return out, err
	}
	a := arrived.Agent
	ref := a.Ref()
	took := arrived.WIP
	if took == "" {
		took = arrived.Head
	}
	if err := s.store.SaveSyncAgent(ctx, state.SyncAgent{SyncID: sp.SyncID, AgentID: a.ID, Generation: time.Now(), ContinuedFrom: c.Owner, Took: took}); err != nil {
		return out, fmt.Errorf("recording that it carries on here: %w", err)
	}
	if !arrived.SessionCarried {
		if c.AI == "claude" {
			// Nothing here resumes the session it had there.
			if ch, err := s.store.Chat(ctx, a.Project, a.Name); err == nil && ch.SessionID != "" {
				ch.SessionID = ""
				_ = s.store.SaveChat(ctx, a.Project, a.Name, ch)
			}
		}
		s.mu.Lock()
		if s.movedChats == nil {
			s.movedChats = map[string]bool{}
		}
		s.movedChats[ref] = true
		s.mu.Unlock()
	}
	// The other computers learn at their next sync that it goes on here.
	if err := s.syncAgentRecords(ctx, project); err != nil {
		s.logf("continue: writing %s's records for your other computers: %v", ref, err)
	}
	if err := s.serveAgentAPI(a.Instance); err != nil {
		s.logf("%s: serving its in-agent API: %v", ref, err)
	}
	s.refreshAgents(ctx)
	s.touchIdle(ref)
	s.countFeature(api.FeatureAgentMove)
	s.captureEvent(ctx, a.Project, a.Name, "agent_moved", map[string]any{
		"from": "computer:" + c.Owner, "computer": from, "to": agent.PlacementOf(a), "head": arrived.Head, "wip": arrived.WIP,
		"stale_wip": arrived.StaleWIP, "copy_age_s": int(age.Seconds()), "session_carried": arrived.SessionCarried,
	}, "")
	s.record(ctx, api.AgentEvent{Project: a.Project, Agent: a.Name, Ref: ref, Title: a.Title, Kind: api.AgentMoved, Summary: "Continued here from " + from, At: time.Now()})
	_ = s.chat.Notice(a, continuedNotice(from, age, arrived), chat.NoticeOptions{})
	out = api.MoveResult{From: "computer:" + c.Owner, To: agent.PlacementOf(a), Head: arrived.Head, WIP: arrived.WIP, SessionCarried: arrived.SessionCarried}
	if out.Agent, err = s.describe(ctx, a); err != nil {
		return out, err
	}
	return out, nil
}

// continuedNotice is what an agent's chat says once it is carried on here.
func continuedNotice(from string, age time.Duration, arrived agent.Arrived) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You were carried on here from %s, from what it last synced %s ago and pushed to GitHub: ", from, age)
	if arrived.WIP != "" {
		b.WriteString("your branch and your work in progress, uncommitted changes and untracked files included, as last pushed. ")
	} else {
		b.WriteString("your branch as last pushed; no work in progress was pushed after it, so uncommitted changes there didn't come. ")
	}
	if arrived.StaleWIP != "" {
		fmt.Fprintf(&b, "(Older work in progress, %s, was behind your branch and left on GitHub.) ", shortSHA(arrived.StaleWIP))
	}
	if arrived.SessionCarried {
		b.WriteString("Your AI tool's session came along and resumes. ")
	} else {
		b.WriteString("Your AI tool starts a new session here, told the conversation so far. ")
	}
	b.WriteString("Anything done there after that, running processes, Docker containers and anything outside the worktree didn't come: check, and start again what you need. ")
	fmt.Fprintf(&b, "When %s is back, it stops its copy and pushes any work it had that you didn't get, and you're told where.", from)
	return b.String()
}

// reconcileSyncedAgents acts on what the latest sync of project brought about
// its agents: a copy here that another computer carries on now is handed over
// and retired, and the chat of one carried on here is told where the work its
// old computer still had went. projectsync.go calls it after each pull.
func (s *Server) reconcileSyncedAgents(ctx context.Context, project string) error {
	sp, err := s.store.SyncProjectOf(ctx, project)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil || !sp.Enabled {
		return err
	}
	me := s.syncMachine(ctx)
	if me == "" {
		return nil
	}
	copies, err := s.agentCopies(ctx, sp.SyncID)
	if err != nil {
		return err
	}
	agents, err := s.store.Agents(ctx, project)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range agents {
		if a.IsLead() || a.ID == "" || a.Status == state.AgentCreating {
			continue
		}
		c, ok := liveCopy(copies[a.ID])
		if !ok {
			continue
		}
		if c.Owner != me {
			if err := s.handOverSynced(ctx, sp, me, a, c); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", a.Ref(), err))
			}
			continue
		}
		s.noteLeftWork(ctx, sp, me, a, copies[a.ID])
	}
	return errors.Join(errs...)
}

// noteLeftWork tells a's chat, once, where the computer it was taken from put
// the work it still had.
func (s *Server) noteLeftWork(ctx context.Context, sp state.SyncProject, me string, a state.Agent, copies []agentCopy) {
	say, err := s.store.SyncAgentOf(ctx, sp.SyncID, a.ID)
	if err != nil || say.ContinuedFrom == "" {
		return
	}
	for _, c := range copies {
		if c.Owner != say.ContinuedFrom || c.HandedTo != me || c.LeftRef == "" || c.LeftRef == say.LeftNoted {
			continue
		}
		from := s.computerName(ctx, sp, c.Owner)
		_ = s.chat.Notice(a, fmt.Sprintf("%s is back and handed you over. It had work you didn't get (done after its last push, or never pushed): "+
			"it is on GitHub at %s. Fetch it (git fetch origin %s) and compare it with your branch to take what you need.", from, c.LeftRef, c.LeftRef), chat.NoticeOptions{})
		say.LeftNoted = c.LeftRef
		if err := s.store.SaveSyncAgent(ctx, say); err != nil {
			s.logf("sync: %s: %v", a.Ref(), err)
		}
	}
}

// handOverSynced retires a, which computer c.Owner carries on now: its machine
// stopped, the work it had that the other didn't take pushed to
// agent.LeftRef, its record saying so, and the agent archived here, its past
// chat saying where it went. A failure leaves it here, stopped.
func (s *Server) handOverSynced(ctx context.Context, sp state.SyncProject, me string, a state.Agent, c agentCopy) error {
	ref := a.Ref()
	if !s.startMoving(ref) {
		return nil // being moved already; the next sync tries again
	}
	defer s.doneMoving(ref)
	done := s.markStopping(ref)
	defer done()
	s.expectStop(ref)
	to := s.computerName(ctx, sp, c.Owner)
	s.chat.Stop(ref, "the agent carries on on "+to)
	s.wakeIdle(ref)
	m := s.manager(nil)
	left, err := m.HandOver(ctx, a, c.Took, me)
	if err != nil {
		s.agentBack(ref)
		_ = s.chat.Notice(a, fmt.Sprintf("%s carries this agent on now, but handing it over failed, so it stays here, stopped, with its work in its worktree: %v", to, err), chat.NoticeOptions{})
		if rerr := s.chat.Release(a); rerr != nil {
			s.logf("%s: handing over what was held for it: %v", ref, rerr)
		}
		return err
	}
	cleanup := context.WithoutCancel(ctx)
	say, _ := s.store.SyncAgentOf(cleanup, sp.SyncID, a.ID)
	say.SyncID, say.AgentID, say.HandedTo, say.LeftRef = sp.SyncID, a.ID, c.Owner, left
	if err := s.store.SaveSyncAgent(cleanup, say); err != nil {
		s.agentBack(ref)
		return err
	}
	var body syncedAgent
	if rec, err := s.store.SyncRecord(cleanup, sp.SyncID, me, syncKindAgent, a.ID); err == nil {
		_ = json.Unmarshal(rec.Body, &body)
	}
	body.ID, body.Name, body.Branch, body.AI, body.CreatedAt = a.ID, a.Name, a.Branch, a.AI, a.CreatedAt
	body.Status, body.Busy, body.HandedTo, body.LeftRef = "handed-over", false, c.Owner, left
	if raw, err := json.Marshal(body); err == nil {
		if err := s.putOwnRecord(cleanup, sp, me, syncKindAgent, a.ID, raw, false); err != nil {
			s.logf("sync: %s's record: %v", ref, err)
		}
	}
	s.captureEvent(cleanup, a.Project, a.Name, "agent_moved", map[string]any{
		"from": agent.PlacementOf(a), "to": "computer:" + c.Owner, "computer": to, "left_ref": left,
	}, "")
	if err := s.store.ForgetAgentPRs(cleanup, a.Project, a.Name); err != nil {
		s.logf("%s: forgetting its pull requests here: %v", ref, err)
	}
	s.agentBack(ref)
	if err := s.destroyAgentNow(cleanup, m, a, agent.DestroyOptions{Force: true}); err != nil {
		s.logf("%s: retiring it after it went on on %s: %v", ref, to, err)
	}
	note := fmt.Sprintf("Carried on on %s, which took it on from its last synced copy. Its machine and worktree here are gone; its branch stays.", to)
	if left != "" {
		note += fmt.Sprintf(" Work it had here that %s didn't get is on GitHub at %s.", to, left)
	}
	s.noteInPastChat(cleanup, a, note)
	s.logf("sync: %s carries on on %s; retired here", ref, to)
	s.refreshAgents(cleanup)
	return nil
}
