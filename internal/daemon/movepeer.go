package daemon

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/github"
	"agentbox/internal/state"
	"agentbox/internal/transfer"
)

// Moving an agent to a paired AgentBox: the leg of "Continue on another
// machine" (move.go) where the agent stops being this daemon's and becomes
// the other's — its row, chat, timeline, memory events, checkpoints, pull
// request watch, review and notices with it — and runs there from then on.
//
// As a sync does (sync.go), it goes from the AgentBox that pasted the link,
// the peer, which is the one that reaches the other, to the owner, through
// its share gateway; and the owner takes it only when it said that peer may
// send it agents (state.SharePeer.Agents, off until then), into a project it
// shares with that peer whose GitHub repository is the agent's project's.
//
//  1. The check (/share/agents/check), before the agent's turn is ended, so
//     a refusal changes nothing: the permission, the project, a login for
//     its AI tool and a base image there, the name it would have, and
//     whether the owner has the commit its branch started from.
//  2. The freeze, here (agent.Manager.Leave): its turn ended, its machine
//     stopped, its worktree a work-in-progress commit, its session copied
//     out; then one archive (transfer.Instance.WriteAgent) of its rows, a git
//     bundle of its branch, that commit and its checkpoints (the owner may
//     not share this machine's GitHub access), and its session, encrypted
//     with a key both sides derive from the pairing (movePassphrase).
//  3. The arrival, there (/share/agents/arrive): the archive read, the agent
//     made in the project (agent.Manager.Arrive), its rows written under the
//     name it has there, its session resumed or a new one told the
//     conversation, and a turn the move cut short carried on. It runs as a
//     job there, whether or not the request that brought it waits for it.
//  4. The retirement, here, only once the owner says it has the agent: its
//     pull requests no longer watched here, and the agent destroyed and
//     archived (a past agent, whose chat says where it went).
//
// Two daemons failing halfway: until step 4 nothing here is gone, and a move
// that fails leaves the agent here, stopped, with its work in its worktree.
// When the answer to step 3 doesn't come back (a dropped connection, a
// timeout), this side asks /share/agents/arrived by the move's id until the
// owner says it has it, or that it failed or never came: each arrival is kept
// by that id there (state.AgentArrival), and one sent twice is made once.

const (
	// maxAgentArchive is the largest agent an owner takes from a peer.
	maxAgentArchive = 4 << 30
	// arrivalWait is how long the sender waits, after the answer to an
	// arrival didn't come, for the owner to say how it went.
	arrivalWait = 15 * time.Minute
)

// movePassphrase encrypts the agents moved over one pairing, as
// syncPassphrase does its archives.
func movePassphrase(key string) string { return shareMAC(key, "move") }

// moveTargetPrefix names a paired AgentBox in a MoveRequest.To.
const moveTargetPrefix = "agentbox:"

// moveTarget is the paired AgentBox a MoveRequest.To names: nil when it
// names this machine or a pool.
func (s *Server) moveTarget(to string) (*remoteConn, error) {
	name, explicit := strings.CutPrefix(to, moveTargetPrefix)
	if !explicit && (to == "local" || to == "" || strings.HasPrefix(to, "pool:")) {
		return nil, nil
	}
	name = strings.TrimSpace(name)
	conns := s.remoteConns()
	slices.SortFunc(conns, func(a, b *remoteConn) int { return strings.Compare(a.r.ID, b.r.ID) })
	var named []*remoteConn
	for _, c := range conns {
		if c.r.ID == name {
			return c, nil
		}
		if strings.EqualFold(c.r.Name, name) {
			named = append(named, c)
		}
	}
	switch {
	case len(named) == 1:
		return named[0], nil
	case len(named) > 1:
		return nil, fmt.Errorf("this AgentBox is paired with %d AgentBoxes called %s: name one by its ID (%s)", len(named), name, strings.Join(remoteIDs(named), ", "))
	}
	if len(conns) == 0 {
		return nil, fmt.Errorf(`there is no %q to move to: "local", "pool:<name>", or a paired AgentBox (paste its link in Settings → Other AgentBoxes first)`, to)
	}
	return nil, fmt.Errorf(`there is no %q to move to: "local", "pool:<name>", or one of the paired AgentBoxes %s`, to, strings.Join(pairedNames(conns), ", "))
}

func remoteIDs(conns []*remoteConn) []string {
	out := make([]string, len(conns))
	for i, c := range conns {
		out[i] = c.r.ID
	}
	return out
}

func pairedNames(conns []*remoteConn) []string {
	out := make([]string, len(conns))
	for i, c := range conns {
		out[i] = fmt.Sprintf("%q", c.r.Name)
	}
	return out
}

// The peer's side: sending.

// startMoveToPeer is POST …/move to a paired AgentBox: what can be refused is
// refused now, before the agent's turn is ended, and the rest is a job.
func (s *Server) startMoveToPeer(w http.ResponseWriter, r *http.Request, a state.Agent, c *remoteConn) error {
	origin, err := s.manager(nil).CheckLeave(r.Context(), a)
	if err != nil {
		return err
	}
	if _, err := s.askMovePeer(r.Context(), c, a, origin, ""); err != nil {
		return err
	}
	return s.startJob(w, "move", a.Ref(), func(ctx context.Context, log io.Writer) (any, error) {
		return s.moveToPeer(ctx, log, a.Project, a.Name, c)
	})
}

// askMovePeer asks the owner c whether it would take a: /share/agents/check.
func (s *Server) askMovePeer(ctx context.Context, c *remoteConn, a state.Agent, origin, move string) (api.ShareAgentCheckReply, error) {
	var reply api.ShareAgentCheckReply
	body, err := json.Marshal(s.moveCheck(a, origin, move))
	if err != nil {
		return reply, err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	resp, err := s.syncRequest(cctx, c, "/share/agents/check", bytes.NewReader(body))
	if err != nil {
		return reply, err
	}
	defer func() { _ = resp.Body.Close() }()
	return reply, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&reply)
}

func (s *Server) moveCheck(a state.Agent, origin, move string) api.ShareAgentCheck {
	return api.ShareAgentCheck{Move: move, Origin: origin, Project: a.Project, Agent: a.Name, AI: a.AI, Base: a.BaseCommit}
}

// moveToPeer moves project/name to the owner c, as a job writing to log.
func (s *Server) moveToPeer(ctx context.Context, log io.Writer, project, name string, c *remoteConn) (api.MoveResult, error) {
	a, err := s.store.Agent(ctx, project, name)
	if err != nil {
		return api.MoveResult{}, err
	}
	ref := a.Ref()
	if !s.startMoving(ref) {
		return api.MoveResult{}, fmt.Errorf("%s is moving already", ref)
	}
	defer s.doneMoving(ref)
	done := s.markStopping(ref)
	defer done()
	s.expectStop(ref)
	midTurn := s.chat.Busy(a)
	where := c.r.Name + "'s AgentBox"
	s.chat.Stop(ref, "the agent is moving to "+where)
	s.wakeIdle(ref)

	m := s.manager(log)
	res, arrived, err := s.sendToPeer(ctx, log, m, a, c, midTurn)
	if err != nil {
		s.agentBack(ref)
		s.refreshAgents(ctx)
		_ = s.chat.Notice(a, fmt.Sprintf("Moving the agent to %s failed, so it stays on this machine, stopped, with its work in its worktree: %v", where, err), chat.NoticeOptions{})
		if rerr := s.chat.Release(a); rerr != nil {
			s.logf("%s: handing over what was held for it: %v", ref, rerr)
		}
		return api.MoveResult{}, err
	}
	s.countFeature(api.FeatureAgentMove)
	there := arrived.Project + "/" + arrived.Agent
	res.AgentBox, res.Ref = c.r.Name, there
	res.SessionCarried, res.Resumed = arrived.SessionCarried, arrived.Resumed

	// It is the owner's now: retired here, its chat saying where it went.
	cleanup := context.WithoutCancel(ctx)
	_, _ = fmt.Fprintf(log, "It arrived on %s as %s; retiring it here\n", where, there)
	s.captureEvent(cleanup, a.Project, a.Name, "agent_moved", map[string]any{
		"from": res.From, "to": res.To, "agentbox": c.r.Name, "agentbox_id": c.r.ID, "as": there,
		"head": res.Head, "wip": res.WIP, "session_carried": res.SessionCarried, "mid_turn": midTurn,
	}, "")
	if err := s.store.ForgetAgentPRs(cleanup, a.Project, a.Name); err != nil {
		s.logf("%s: forgetting its pull requests here: %v", ref, err)
	}
	s.agentBack(ref)
	if err := s.destroyAgentNow(cleanup, m, a, agent.DestroyOptions{Force: true}); err != nil {
		// It runs there already; what is left here is only a stopped copy.
		s.logf("%s: retiring it after it moved to %s: %v", ref, where, err)
		_, _ = fmt.Fprintf(log, "Retiring it here failed (%v): remove it here by hand, it runs on %s\n", err, where)
	}
	// Said in its chat once it is a past agent here, so nothing starts it to
	// say so.
	s.noteInPastChat(cleanup, a, fmt.Sprintf("Moved to %s, where it is %s and carries on with its work and this conversation. Its machine and worktree here are gone; its branch stays.", where, there))
	s.refreshAgents(cleanup)
	return res, nil
}

// noteInPastChat adds a notice at the end of a past agent's chat.
func (s *Server) noteInPastChat(ctx context.Context, a state.Agent, text string) {
	var last int64
	if err := s.store.DB().QueryRowContext(ctx, `SELECT coalesce(max(position), 0) FROM chat_items WHERE project = ? AND agent = ?`, a.Project, a.Name).Scan(&last); err != nil {
		s.logf("%s: %v", a.Ref(), err)
		return
	}
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	id, now := "moved-"+hex.EncodeToString(raw), time.Now()
	data, err := json.Marshal(api.ChatItem{ID: id, Kind: "notice", Text: text, CreatedAt: now, UpdatedAt: now})
	if err == nil {
		err = s.store.SaveChatItems(ctx, a.Project, a.Name, []state.ChatItem{{ID: id, Position: last + 1, Data: data}})
	}
	if err != nil {
		s.logf("%s: noting where it went: %v", a.Ref(), err)
	}
}

// sendToPeer freezes a, sends it to c and answers what c made of it; a
// failure leaves a here, stopped, with its work in its worktree.
func (s *Server) sendToPeer(ctx context.Context, log io.Writer, m *agent.Manager, a state.Agent, c *remoteConn, midTurn bool) (api.MoveResult, api.ShareAgentArrived, error) {
	res := api.MoveResult{From: agent.PlacementOf(a), To: moveTargetPrefix + c.r.Name}
	var arrived api.ShareAgentArrived
	origin, err := m.CheckLeave(ctx, a)
	if err != nil {
		return res, arrived, err
	}
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	move := hex.EncodeToString(id)
	// Again, now that its turn has ended: the owner's answer may have
	// changed, and the name it gives may be another by now.
	check, err := s.askMovePeer(ctx, c, a, origin, move)
	if err != nil {
		return res, arrived, err
	}
	l, err := m.Leave(ctx, a)
	if err != nil {
		return res, arrived, err
	}
	defer l.Release()
	res.Head, res.WIP = l.Head, l.WIP

	dir, err := os.MkdirTemp("", "agentbox-move-*")
	if err != nil {
		return res, arrived, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	bundle := filepath.Join(dir, "repo.bundle")
	base := ""
	if check.HasBase {
		base = a.BaseCommit
	}
	if err := l.Bundle(ctx, bundle, base); err != nil {
		return res, arrived, fmt.Errorf("bundling its branch: %w", err)
	}
	session := ""
	if chat, err := s.store.Chat(ctx, a.Project, a.Name); err == nil {
		session = chat.SessionID
	}
	meta := transfer.AgentMeta{
		From: s.shareName(ctx), Project: a.Project, Name: a.Name, ID: a.ID, Title: a.Title, AI: a.AI,
		Interface: a.Interface, Autonomous: a.Autonomous, FinishNotice: a.FinishNotice, CreatedAt: a.CreatedAt,
		Branch: a.Branch, BaseRef: a.BaseRef, BaseCommit: a.BaseCommit, Head: l.Head, WIP: l.WIP, Refs: l.Refs, Files: l.Files, NoFiles: a.NoFiles,
		Worktree: a.Worktree, SessionID: session, MidTurn: midTurn,
	}
	archive := filepath.Join(dir, "agent.agentbox")
	f, err := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return res, arrived, err
	}
	rows, err := s.transferInstance().WriteAgent(ctx, f, meta, bundle, l.Home, movePassphrase(state.HashPhoneToken(c.token)))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return res, arrived, fmt.Errorf("packing it: %w", err)
	}
	size := int64(0)
	if st, err := os.Stat(archive); err == nil {
		size = st.Size()
	}
	_, _ = fmt.Fprintf(log, "Sending it to %s: %s, with %d chat items and its session %s\n", c.r.Name, transfer.Size(size), rows["chat_items"], map[bool]string{true: "along", false: "left behind"}[l.Home != ""])
	arrived, err = s.sendArrival(ctx, c, s.moveCheck(a, origin, move), archive)
	if err != nil {
		var refused remoteRefusal
		if errors.As(err, &refused) {
			// The owner answered, and said no: nothing was made there.
			return res, arrived, err
		}
		_, _ = fmt.Fprintf(log, "Its answer didn't come (%v): asking %s whether it has the agent\n", err, c.r.Name)
		if arrived, err = s.awaitArrival(ctx, c, move, err); err != nil {
			return res, arrived, err
		}
	}
	return res, arrived, nil
}

// sendArrival sends the owner c the agent's archive: /share/agents/arrive,
// the check on a line and then the archive.
func (s *Server) sendArrival(ctx context.Context, c *remoteConn, check api.ShareAgentCheck, archive string) (api.ShareAgentArrived, error) {
	var out api.ShareAgentArrived
	head, err := json.Marshal(check)
	if err != nil {
		return out, err
	}
	f, err := os.Open(archive)
	if err != nil {
		return out, err
	}
	defer func() { _ = f.Close() }()
	resp, err := s.syncRequest(ctx, c, "/share/agents/arrive", io.MultiReader(bytes.NewReader(append(head, '\n')), f))
	if err != nil {
		return out, err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return out, fmt.Errorf("%s's answer: %w", c.r.Name, err)
	}
	return out, nil
}

// awaitArrival asks the owner c how the move went until it says, for a move
// whose answer didn't come back (why).
func (s *Server) awaitArrival(ctx context.Context, c *remoteConn, move string, why error) (api.ShareAgentArrived, error) {
	var out api.ShareAgentArrived
	deadline := time.Now().Add(arrivalWait)
	body, _ := json.Marshal(api.ShareAgentCheck{Move: move})
	for {
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		resp, err := s.syncRequest(rctx, c, "/share/agents/arrived", bytes.NewReader(body))
		if err == nil {
			err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
			_ = resp.Body.Close()
			cancel()
			if err == nil && out.Agent != "" {
				return out, nil
			}
		} else {
			cancel()
			var status remoteStatus
			if errors.As(err, &status) && (status.code == http.StatusNotFound || status.code == http.StatusConflict) {
				// It never got the agent, or making it there failed.
				return out, err
			}
		}
		if time.Now().After(deadline) {
			return out, fmt.Errorf("%s didn't say whether it has the agent (%v), so it stays here, stopped: look there before starting it here, or it runs in both places", c.r.Name, why)
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// The owner's side: receiving.

// arrivals are the agents arriving from peers now, by move id: what
// /share/agents/arrived answers while one is made, and after it failed.
type arrivals struct {
	mu sync.Mutex
	by map[string]*arrival
}

type arrival struct {
	peer string
	done chan struct{}
	out  api.ShareAgentArrived
	err  error
}

// sharePeerMayMove is the peer asking to move an agent here, when the owner
// lets it.
func (s *Server) sharePeerMayMove(w http.ResponseWriter, r *http.Request, addr string) (state.SharePeer, bool) {
	p, ok := s.sharePeerOf(w, r, addr)
	if !ok {
		return p, false
	}
	if !p.Agents {
		writeLANError(w, http.StatusForbidden, fmt.Sprintf(`it doesn't take agents from this AgentBox yet. There, in Settings → Other AgentBoxes, turn on "May send agents here" for %s`, p.Name))
		return p, false
	}
	return p, true
}

// shareAgentCheck answers whether an agent may move here: /share/agents/check.
func (s *Server) shareAgentCheck(w http.ResponseWriter, r *http.Request, addr string) {
	p, ok := s.sharePeerMayMove(w, r, addr)
	if !ok {
		return
	}
	var check api.ShareAgentCheck
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&check); err != nil {
		writeLANError(w, http.StatusBadRequest, "not a move: "+err.Error())
		return
	}
	reply, err := s.arrivalCheck(r.Context(), p, check)
	if err != nil {
		writeLANError(w, http.StatusConflict, err.Error())
		return
	}
	_ = writeJSON(w, http.StatusOK, reply)
}

// arrivalCheck is whether the agent check describes may move here from p,
// and into which project, under which name.
func (s *Server) arrivalCheck(ctx context.Context, p state.SharePeer, check api.ShareAgentCheck) (api.ShareAgentCheckReply, error) {
	var reply api.ShareAgentCheckReply
	if check.Origin == "" {
		return reply, errors.New("the agent's project has no GitHub repository, which a project here is found by")
	}
	if err := s.diskRefusal("taking an agent from " + p.Name); err != nil {
		return reply, err
	}
	project, err := s.arrivalProject(ctx, p, check.Origin)
	if err != nil {
		return reply, err
	}
	m := s.manager(nil)
	if err := m.CheckArrive(ctx, project, check.AI); err != nil {
		return reply, fmt.Errorf("it can't run %s's agent here: %w", check.AI, err)
	}
	name, err := m.ArrivalName(ctx, project, check.Agent, false)
	if err != nil {
		return reply, err
	}
	reply = api.ShareAgentCheckReply{Project: project, Agent: name, HasBase: m.HasCommit(ctx, project, check.Base)}
	if !reply.HasBase && check.Base != "" {
		if err := m.FetchOrigin(ctx, project); err != nil {
			s.logf("share: fetching %s for %s's agent: %v", project, p.Name, err)
		}
		reply.HasBase = m.HasCommit(ctx, project, check.Base)
	}
	return reply, nil
}

// arrivalProject is the project here an agent of the GitHub repository
// origin (owner/name) moves into from p: one this machine shares with it.
func (s *Server) arrivalProject(ctx context.Context, p state.SharePeer, origin string) (string, error) {
	projects, err := s.syncProjects(ctx)
	if err != nil {
		return "", err
	}
	var notShared []string
	for _, proj := range projects {
		gh, err := github.RepoOf(proj.Root)
		if err != nil || !strings.EqualFold(gh.Owner+"/"+gh.Name, origin) {
			continue
		}
		if p.Shares(proj.Name) {
			return proj.Name, nil
		}
		notShared = append(notShared, proj.Name)
	}
	if len(notShared) > 0 {
		return "", fmt.Errorf("its project for %s, %s, isn't shared with %s: share it first, in Settings → Other AgentBoxes", origin, strings.Join(notShared, ", "), p.Name)
	}
	return "", fmt.Errorf("it has no project of the repository %s: add it there first, and share it with %s", origin, p.Name)
}

// shareAgentArrive takes an agent a peer moves here: /share/agents/arrive,
// an api.ShareAgentCheck on a line and then the agent's archive. The arrival
// is a job, which goes on if the request ends before it does.
func (s *Server) shareAgentArrive(w http.ResponseWriter, r *http.Request, addr string) {
	p, ok := s.sharePeerMayMove(w, r, addr)
	if !ok {
		return
	}
	ctx := r.Context()
	body := bufio.NewReader(http.MaxBytesReader(w, r.Body, maxAgentArchive))
	line, err := body.ReadBytes('\n')
	var check api.ShareAgentCheck
	if err == nil {
		err = json.Unmarshal(line, &check)
	}
	if err != nil || check.Move == "" {
		writeLANError(w, http.StatusBadRequest, fmt.Sprintf("not a move: %v", err))
		return
	}
	if had, err := s.store.AgentArrivalOf(ctx, p.ID, check.Move); err == nil {
		// Sent again: it is here already.
		_ = writeJSON(w, http.StatusOK, api.ShareAgentArrived{Project: had.Project, Agent: had.Agent})
		return
	}
	if _, err := s.arrivalCheck(ctx, p, check); err != nil {
		writeLANError(w, http.StatusConflict, err.Error())
		return
	}
	key, err := s.store.SharePeerKey(ctx, p.ID)
	if err != nil {
		writeLANError(w, http.StatusInternalServerError, err.Error())
		return
	}
	dir, err := os.MkdirTemp("", "agentbox-arrive-*")
	if err != nil {
		writeLANError(w, http.StatusInternalServerError, err.Error())
		return
	}
	path := filepath.Join(dir, "agent.agentbox")
	if err := writeFileFrom(path, body); err != nil {
		_ = os.RemoveAll(dir)
		writeLANError(w, http.StatusBadRequest, err.Error())
		return
	}
	ar, started := s.startArrival(p, check, dir, path, movePassphrase(key))
	if !started {
		_ = os.RemoveAll(dir)
	}
	select {
	case <-ar.done:
	case <-ctx.Done():
		return
	}
	if ar.err != nil {
		writeLANError(w, http.StatusConflict, ar.err.Error())
		return
	}
	_ = writeJSON(w, http.StatusOK, ar.out)
}

// startArrival starts making the agent in the archive at path, which dir
// holds and the arrival removes; started is false when the move id is
// arriving already.
func (s *Server) startArrival(p state.SharePeer, check api.ShareAgentCheck, dir, path, passphrase string) (*arrival, bool) {
	s.arrivals.mu.Lock()
	defer s.arrivals.mu.Unlock()
	if ar, ok := s.arrivals.by[check.Move]; ok && ar.peer == p.ID {
		return ar, false
	}
	if s.arrivals.by == nil {
		s.arrivals.by = map[string]*arrival{}
	}
	ar := &arrival{peer: p.ID, done: make(chan struct{})}
	s.arrivals.by[check.Move] = ar
	finish := func(out api.ShareAgentArrived, err error) {
		ar.out, ar.err = out, err
		close(ar.done)
		_ = os.RemoveAll(dir)
		// Kept while the sender may still ask how it went (awaitArrival);
		// one that arrived is in the store for good.
		time.AfterFunc(arrivalWait+time.Minute, func() {
			s.arrivals.mu.Lock()
			delete(s.arrivals.by, check.Move)
			s.arrivals.mu.Unlock()
		})
	}
	_, err := s.launchJob("arrive", check.Project+"/"+check.Agent+" from "+p.Name, func(ctx context.Context, log io.Writer) (any, error) {
		out, err := s.arrive(ctx, log, p, check, dir, path, passphrase)
		finish(out, err)
		return out, err
	})
	if err != nil {
		finish(api.ShareAgentArrived{}, err)
	}
	return ar, true
}

// arrive makes here the agent a peer sent, as a job writing to log.
func (s *Server) arrive(ctx context.Context, log io.Writer, p state.SharePeer, check api.ShareAgentCheck, dir, path, passphrase string) (api.ShareAgentArrived, error) {
	var out api.ShareAgentArrived
	in := s.transferInstance()
	archive, err := in.ReadAgent(path, passphrase, dir)
	if err != nil {
		return out, fmt.Errorf("reading the agent sent: %w", err)
	}
	_ = os.Remove(path)
	meta := archive.Meta
	if meta.Name != check.Agent || meta.Project != check.Project {
		return out, errors.New("what was sent isn't the agent it said")
	}
	project, err := s.arrivalProject(ctx, p, check.Origin)
	if err != nil {
		return out, err
	}
	// Its machine here is made from the base image.
	if err := s.awaitImage(ctx, log); err != nil {
		return out, err
	}
	from := p.Name + "'s AgentBox"
	m := s.manager(log)
	var counted transfer.AgentRows
	arrived, err := m.Arrive(ctx, project, agent.Arrival{
		Name: meta.Name, ID: meta.ID, Title: meta.Title, AI: meta.AI, Interface: meta.Interface,
		Autonomous: meta.Autonomous, FinishNotice: meta.FinishNotice, CreatedAt: meta.CreatedAt,
		Branch: meta.Branch, BaseRef: meta.BaseRef, BaseCommit: meta.BaseCommit,
		Head: meta.Head, WIP: meta.WIP, Refs: meta.Refs, Bundle: archive.Bundle,
		Files: meta.Files, NoFiles: meta.NoFiles,
		Worktree: meta.Worktree, Session: archive.Session, SessionID: meta.SessionID,
		Added: func(ctx context.Context, a state.Agent, refs map[string]string) error {
			// Its rows, under the name it has here, and the move it came
			// by, so the sender asking again finds it here.
			if counted, err = in.ImportAgentRecords(ctx, archive, a.Project, a.Name, refs); err != nil {
				return err
			}
			if !arrivedSession(archive, meta) {
				// Nothing here resumes the session it had there.
				c, err := s.store.Chat(ctx, a.Project, a.Name)
				if err != nil {
					return err
				}
				c.SessionID, c.Handoff = "", ""
				if err := s.store.SaveChat(ctx, a.Project, a.Name, c); err != nil {
					return err
				}
			}
			return s.store.AddAgentArrival(ctx, state.AgentArrival{ID: check.Move, Peer: p.ID, Project: a.Project, Agent: a.Name, At: time.Now()})
		},
	})
	if err != nil {
		return out, err
	}
	a := arrived.Agent
	ref := a.Ref()
	_, _ = fmt.Fprintf(log, "%s arrived from %s with %d chat items\n", ref, from, counted["chat_items"])
	s.logf("share: %s moved %s/%s here as %s", p.Name, meta.Project, meta.Name, ref)
	if !arrived.SessionCarried {
		s.mu.Lock()
		if s.movedChats == nil {
			s.movedChats = map[string]bool{}
		}
		s.movedChats[ref] = true
		s.mu.Unlock()
	}
	if err := s.serveAgentAPI(a.Instance); err != nil {
		s.logf("%s: serving its in-agent API: %v", ref, err)
	}
	s.refreshAgents(ctx)
	s.touchIdle(ref)
	s.captureEvent(ctx, a.Project, a.Name, "agent_moved", map[string]any{
		"from": "agentbox:" + p.Name, "agentbox_id": p.ID, "was": meta.Project + "/" + meta.Name, "to": agent.PlacementOf(a),
		"head": meta.Head, "wip": meta.WIP, "session_carried": arrived.SessionCarried, "mid_turn": meta.MidTurn,
	}, "")
	s.record(ctx, api.AgentEvent{
		Project: a.Project, Agent: a.Name, Ref: ref, Title: a.Title,
		Kind: api.AgentMoved, Summary: "Moved here from " + from, At: time.Now(),
	})
	out = api.ShareAgentArrived{Project: a.Project, Agent: a.Name, SessionCarried: arrived.SessionCarried}
	if meta.MidTurn {
		resumed, err := s.chat.ResumeMoved(a, "this machine, on another AgentBox")
		if err != nil {
			s.logf("chat %s: resuming its turn here: %v", ref, err)
		}
		out.Resumed = resumed
	} else {
		_ = s.chat.Notice(a, movedNotice(from, "this AgentBox", arrived.SessionCarried), chat.NoticeOptions{})
	}
	return out, nil
}

// arrivedSession says the archive brought the session its chat names.
func arrivedSession(archive transfer.AgentArchive, meta transfer.AgentMeta) bool {
	return archive.Session != "" && meta.SessionID != "" && meta.AI == "claude"
}

// shareAgentArrived answers a peer asking how a move went, when its answer
// didn't come back: /share/agents/arrived, with the move's id.
func (s *Server) shareAgentArrived(w http.ResponseWriter, r *http.Request, addr string) {
	p, ok := s.sharePeerOf(w, r, addr)
	if !ok {
		return
	}
	var check api.ShareAgentCheck
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&check); err != nil || check.Move == "" {
		writeLANError(w, http.StatusBadRequest, "not a move")
		return
	}
	if had, err := s.store.AgentArrivalOf(r.Context(), p.ID, check.Move); err == nil {
		_ = writeJSON(w, http.StatusOK, api.ShareAgentArrived{Project: had.Project, Agent: had.Agent})
		return
	}
	s.arrivals.mu.Lock()
	ar, ok := s.arrivals.by[check.Move]
	s.arrivals.mu.Unlock()
	if !ok || ar.peer != p.ID {
		writeLANError(w, http.StatusNotFound, "no agent of that move came here")
		return
	}
	select {
	case <-ar.done:
		if ar.err != nil {
			writeLANError(w, http.StatusConflict, ar.err.Error())
			return
		}
		_ = writeJSON(w, http.StatusOK, ar.out)
	default:
		// Still being made: an empty answer, asked again.
		_ = writeJSON(w, http.StatusOK, api.ShareAgentArrived{})
	}
}
