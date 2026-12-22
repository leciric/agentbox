package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Removing an agent on another computer, and dropping its review, from this
// one. Both are kept here alone (state.RemovedRemoteAgent, state.RemoteReview):
// the agent, its machine and its branch stay as they are there, and nothing
// about it is published, since only an agent's own computer writes its sync
// record. They hold over sync rounds and restarts, until the agent's own
// computer reports something new of it:
//
//   - a notice about it (saveRemoteEvent), which it sends when the agent works,
//     asks, finishes or fails;
//   - its sync record with something new in its chat (hasNews): the record
//     itself is written again for much less, and comes again as it was when a
//     computer syncs from the start.
//
// A dropped review comes back with a finish made after it was dropped.

// failedCreate says a notice is about a create_agent that failed there, with
// no agent made: its lead is told, and nothing is kept. An AgentBox from
// before it said so itself is recognised by its words (createFailedNote).
func failedCreate(unmade bool, status, branch, summary string) bool {
	return unmade || (status == state.RemoteFailed && branch == "" &&
		strings.HasPrefix(summary, "create_agent failed: ") && strings.HasSuffix(summary, createFailedSafe))
}

// saveRemoteEvent keeps what a notice from machine says of one of the agents
// this computer's lead made there.
func (s *Server) saveRemoteEvent(ctx context.Context, machineID, machineName string, ev peerEvent) error {
	if failedCreate(ev.Unmade, ev.Status, ev.Branch, ev.Summary) {
		return nil
	}
	// News, whichever it is: a removal here ends with it.
	if err := s.store.ReviveRemoteAgent(ctx, ev.Project, machineID, ev.Agent); err != nil {
		return err
	}
	if ev.Status == state.RemoteRetired {
		// Destroyed there: forget it rather than list it for ever.
		return s.store.RemoveRemoteAgent(ctx, ev.Project, machineID, ev.Agent)
	}
	return s.store.SaveRemoteAgent(ctx, state.RemoteAgent{
		Project: ev.Project, MachineID: machineID, MachineName: machineName, Agent: ev.Agent,
		Title: ev.Title, Branch: ev.Branch, Status: ev.Status, Summary: headWords(ev.Summary, 200), PRURL: ev.PRURL, UpdatedAt: time.Now(),
	})
}

// removedAgents are the agents removed from project here, by remoteKey.
func (s *Server) removedAgents(ctx context.Context, project string) map[string]state.RemovedRemoteAgent {
	rows, err := s.store.RemovedRemoteAgents(ctx, project)
	if err != nil {
		s.logf("%s's removed agents on other computers: %v", project, err)
	}
	out := make(map[string]state.RemovedRemoteAgent, len(rows))
	for _, r := range rows {
		out[remoteKey(r.MachineID, r.Agent)] = r
	}
	return out
}

func remoteKey(machineID, agent string) string { return machineID + "\x00" + agent }

// lastDone is the last thing an agent's chat did, by its item's id and when:
// what somebody said, or what the agent said or ran. AgentBox's own notes in
// a chat, which a daemon that starts writes too, aren't it.
func lastDone(chat []syncItem) (id string, at time.Time) {
	for _, it := range slices.Backward(chat) {
		var x struct {
			Kind      string    `json:"kind"`
			CreatedAt time.Time `json:"createdAt"`
		}
		if json.Unmarshal(it.Data, &x) == nil && slices.Contains([]string{"user", "assistant", "tool"}, x.Kind) {
			return it.ID, x.CreatedAt
		}
	}
	return "", time.Time{}
}

// hasNews says a, as its computer's record now has it, did something since it
// was removed here.
func hasNews(r state.RemovedRemoteAgent, a syncAgent) bool {
	if r.AgentID != "" && a.ID != r.AgentID {
		return true // another agent by that name
	}
	if a.Generation().After(r.RemovedAt) {
		return true // taken on there since
	}
	if id, at := lastDone(a.Chat); id != "" {
		return id != r.LastItem && (at.IsZero() || at.After(r.RemovedAt))
	}
	// Used from its terminal: how a turn ended is all its record tells.
	// "working" is also what a daemon that just started says.
	return r.Activity != "" && a.Activity != r.Activity && slices.Contains([]string{state.RemoteAsking, state.RemoteDone, state.RemoteFailed}, a.Activity)
}

// removeRemoteAgent is DELETE /v1/projects/{project}/remote-agents/{machine}/{agent}.
func (s *Server) removeRemoteAgent(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	project, machine, name := r.PathValue("project"), r.PathValue("machine"), r.PathValue("agent")
	if _, err := s.store.Project(ctx, project); err != nil {
		return err
	}
	removed := state.RemovedRemoteAgent{Project: project, MachineID: machine, Agent: name, RemovedAt: time.Now()}
	known := false
	rows, err := s.store.RemoteAgents(ctx, project)
	if err != nil {
		return err
	}
	for _, a := range rows {
		if a.MachineID == machine && a.Agent == name {
			known, removed.Activity = true, a.Status
		}
	}
	id, connected := strings.CutPrefix(machine, connectOriginPrefix)
	if connected {
		if recs, ok := s.syncedAgentRecords(ctx, project, id); ok {
			if a, ok := recs[name]; ok {
				known, removed.AgentID, removed.Activity = true, a.ID, a.Activity
				removed.LastItem, _ = lastDone(a.Chat)
			}
		}
		// One its computer listed, whose record hasn't come yet.
		for _, a := range s.listedOn(ctx, project, id) {
			known = known || a.Name == name+mountSep+id
		}
	}
	if !known {
		return fmt.Errorf("%s has no agent %s on %s: %w", project, name, machine, state.ErrNotFound)
	}
	if err := s.store.ForgetRemoteAgent(ctx, removed, s.finishKnown(ctx, project, machine, name)); err != nil {
		return err
	}
	s.logf("%s: %s on %s removed from this computer", project, name, machine)
	s.events.publish(api.EventReview, project)
	if connected {
		s.publishMountChange(project, id)
	} else {
		s.events.publish(api.EventRemoteAgents, api.RemoteAgentsChange{Project: project})
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// listedOn are the agents computer id last listed in project, as they came.
func (s *Server) listedOn(ctx context.Context, project, id string) []api.Agent {
	m, ok := s.mountMachine(ctx, project, id)
	if !ok {
		return nil
	}
	l, _ := s.mountListOf(m, project)
	return l.agents
}

// ---------------------------------------------------------------- reviews

// remoteReviews are what project knows of its other computers' reviews, by
// remoteKey.
func (s *Server) remoteReviews(ctx context.Context, project string) map[string]state.RemoteReview {
	rows, err := s.store.RemoteReviews(ctx, project)
	if err != nil {
		s.logf("%s's reviews on other computers: %v", project, err)
	}
	out := make(map[string]state.RemoteReview, len(rows))
	for _, r := range rows {
		out[remoteKey(r.MachineID, r.Agent)] = r
	}
	return out
}

func markIn(fingerprint string) reviewMark {
	var m reviewMark
	_ = json.Unmarshal([]byte(fingerprint), &m)
	return m
}

// finishKnown is the finish an agent's review was last listed for, "" for
// none known.
func (s *Server) finishKnown(ctx context.Context, project, machine, agent string) string {
	r := s.remoteReviews(ctx, project)[remoteKey(machine, agent)]
	if r.Item == "" {
		return ""
	}
	return markIn(r.Mark).Finish
}

// dropped says it, an item of r's agent, is one the user dropped here: until
// the agent finishes again, after the drop. A finish made before it that this
// computer only heard of since, the agent's computer having been off, isn't
// new work.
func dropped(r state.RemoteReview, it api.ReviewItem) bool {
	if r.DroppedAt.IsZero() {
		return false
	}
	finish := markIn(it.Fingerprint).Finish
	return !it.FinishedAt.After(r.DroppedAt) || (finish != "" && finish == r.DroppedFinish)
}

// keepReviews keeps what computer m's list says of its agents' reviews in
// project: the ones waiting, and that the rest aren't.
func (s *Server) keepReviews(ctx context.Context, m mountMachine, project string, l mountList) {
	waiting := map[string]string{}
	for _, raw := range l.review {
		var x struct {
			Agent string `json:"agent"`
		}
		if json.Unmarshal(raw, &x) == nil {
			waiting[strings.TrimSuffix(x.Agent, mountSep+m.ID)] = string(raw)
		}
	}
	had := s.remoteReviews(ctx, project)
	machine := connectOriginPrefix + m.ID
	for _, a := range l.agents {
		name := strings.TrimSuffix(a.Name, mountSep+m.ID)
		was, known := had[remoteKey(machine, name)]
		now := was
		now.Project, now.MachineID, now.Agent, now.Item = project, machine, name, waiting[name]
		if now.Item != "" {
			var it api.ReviewItem
			_ = json.Unmarshal([]byte(now.Item), &it)
			// The same work reads as before: only news is seen now.
			if was.SeenAt.IsZero() || markIn(was.Mark).movedTo(markIn(it.Fingerprint)) {
				now.Mark, now.SeenAt = it.Fingerprint, time.Now()
			}
		}
		if now.SeenAt.IsZero() {
			now.SeenAt = time.Now() // read, and not waiting
		}
		if known && now == was {
			continue
		}
		if err := s.store.SaveRemoteReview(ctx, now); err != nil {
			s.logf("keeping %s's review of %s: %v", m.Name, name, err)
			return
		}
	}
}

// dropMounted answers a verdict on computer machine's agent base that drops
// it: kept here, whether or not that computer is on, and never sent there.
// handled is false for any other verdict, which is the agent's computer's.
func (s *Server) dropMounted(w http.ResponseWriter, r *http.Request, project, machine, base string) (handled bool, err error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return true, err
	}
	var req api.ReviewRequest
	if json.Unmarshal(body, &req) != nil || req.Verdict != api.ReviewDismissed {
		return false, nil
	}
	ctx := r.Context()
	if _, ok := s.mountMachine(ctx, project, machine); !ok {
		return false, nil // refused as any request about it is
	}
	id := connectOriginPrefix + machine
	finish := cmp.Or(markIn(req.Fingerprint).Finish, s.finishKnown(ctx, project, id, base))
	if err := s.store.DropRemoteReview(ctx, project, id, base, finish, time.Now()); err != nil {
		return true, err
	}
	s.events.publish(api.EventReview, project)
	w.WriteHeader(http.StatusNoContent)
	return true, nil
}

// ---------------------------------------------------------------- the fleet

// remoteAgents are a project's agents on other machines, for its fleet: those
// on machines that can be reached, and those away, on the ones that can't.
func (s *Server) remoteAgents(ctx context.Context, project string) (on, away []api.RemoteAgent) {
	rows, err := s.store.RemoteAgents(ctx, project)
	if err != nil {
		s.logf("listing %s's agents on other machines: %v", project, err)
		return nil, nil
	}
	copies := map[string]bool{}
	if elsewhere, err := s.syncedElsewhere(ctx, project); err == nil {
		for _, e := range elsewhere {
			copies[remoteKey(syncConnectPrefix+e.Computer, e.Name)] = true
		}
	}
	reviews, removed := s.remoteReviews(ctx, project), s.removedAgents(ctx, project)
	asking, _ := sharePeerFrom(ctx)
	add := func(a state.RemoteAgent) {
		peer, shared := strings.CutPrefix(a.MachineID, shareOriginPrefix)
		key := remoteKey(a.MachineID, a.Agent)
		out := api.RemoteAgent{
			Machine: a.MachineName, MachineID: a.MachineID, Name: a.Agent, Title: a.Title, Branch: a.Branch,
			Status: a.Status, Summary: a.Summary, PRURL: a.PRURL, UpdatedAt: a.UpdatedAt,
			Shared: shared, Here: shared && asking.ID != "" && peer == asking.ID,
			Synced: copies[key], Reach: api.ReachOnline,
		}
		if !out.Here { // who asks from it is on it
			out.Reach, _ = s.reachOf(ctx, a.MachineID)
		}
		if out.Reach == api.ReachOnline {
			on = append(on, out)
			return
		}
		r := reviews[key]
		if !r.SeenAt.IsZero() {
			var it api.ReviewItem
			out.Review = r.Item != "" && json.Unmarshal([]byte(r.Item), &it) == nil && !dropped(r, it)
		} else if strings.HasPrefix(a.MachineID, connectOriginPrefix) {
			// Its computer's review list was never read: finished is what
			// was last heard.
			out.Review = a.Status == state.RemoteDone && !dropped(r, api.ReviewItem{FinishedAt: a.UpdatedAt})
		}
		away = append(away, out)
	}
	listed := map[string]bool{}
	for _, a := range rows {
		listed[remoteKey(a.MachineID, a.Agent)] = true
		add(a)
	}
	// Those a synced computer listed itself, whose records hadn't come when it
	// went off: while it is on, GET /v1/agents has them.
	for _, m := range s.mountMachines(ctx, project) {
		machine := connectOriginPrefix + m.ID
		if s.reachable(ctx, machine) {
			continue
		}
		l, _ := s.mountListOf(m, project)
		for _, a := range l.agents {
			name := strings.TrimSuffix(a.Name, mountSep+m.ID)
			key := remoteKey(machine, name)
			if _, gone := removed[key]; gone || listed[key] {
				continue
			}
			status := state.RemoteDone
			if a.Chat == api.ChatRunning {
				status = state.RemoteWorking
			}
			add(state.RemoteAgent{Project: project, MachineID: machine, MachineName: m.Name, Agent: name, Title: a.Title, Branch: a.Branch, Status: status, UpdatedAt: l.at})
		}
	}
	return on, away
}
