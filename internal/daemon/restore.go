package daemon

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// Restoring brings a past agent back as it was (POST
// /v1/archived-agents/{project}/{agent}/restore, agentbox restore): the same
// name and ID, a machine and a worktree on its branch with the work found for
// it (agent.FindRestorePoint says where it looks, and in what order), and its
// chat, which a new session of its AI tool is handed as it starts. Unlike
// continuing a past agent, which makes a new one told a summary, nothing is
// new but the machine.

func (s *Server) restoreArchived(w http.ResponseWriter, r *http.Request) error {
	past, err := s.archivedFromPath(r)
	if err != nil {
		return err
	}
	// What it is restored from is on this computer, wherever it ran.
	req := api.CreateAgentRequest{Project: past.Project, RanOn: cmp.Or(past.Placement, state.PlaceLocal)}
	if past.Untrusted != nil {
		req.Fork = api.ForkRead{Done: true, Stranger: strangersPull(*past.Untrusted)}
	}
	if err := s.placeNew(r.Context(), &req, reachHere); err != nil {
		return err
	}
	j, err := s.launchJob("create", past.Project, s.restoreJob(past, req))
	if err != nil {
		return err
	}
	j.Notice = req.PlaceNotice
	return writeJSON(w, http.StatusAccepted, j)
}

// restoreJob is the job that restores past.
func (s *Server) restoreJob(past state.ArchivedAgent, req api.CreateAgentRequest) func(context.Context, io.Writer) (any, error) {
	return func(ctx context.Context, log io.Writer) (any, error) {
		m := s.manager(log)
		_, _ = fmt.Fprintln(log, placedLine(req))
		_, _ = fmt.Fprintf(log, "Looking for %s's work\n", past.Ref())
		pt, err := m.FindRestorePoint(ctx, past)
		p, perr := s.store.Project(ctx, past.Project)
		if perr != nil {
			return nil, perr
		}
		repo, rerr := gitrepo.Open(p.Root)
		if rerr != nil {
			return nil, rerr
		}
		defer agent.ForgetFetched(repo, past.Name)
		if errors.Is(err, agent.ErrNothingLeft) {
			return nil, nothingLeftError(past, pt)
		}
		if err != nil {
			return nil, err
		}
		for _, f := range pt.Found {
			_, _ = fmt.Fprintf(log, "Found %s\n", f)
		}
		// Its branch here moves on to newer work found on a remote, which is
		// only ever a fast-forward (FindRestorePoint).
		if pt.BranchHere {
			if tip, err := repo.BranchTip(past.Branch); err == nil && tip != pt.Commit {
				if err := repo.MoveBranch(past.Branch, pt.Commit, tip); err != nil {
					return nil, fmt.Errorf("moving %s on to the work found: %w", past.Branch, err)
				}
			}
		}

		if _, err := s.store.HoldForRestore(ctx, past.Project, past.Name); err != nil {
			return nil, err
		}
		s.chat.Forget(past.Ref())
		var making func()
		defer func() {
			if making != nil {
				making()
			}
		}()
		from := past.BaseRef
		if _, err := repo.ResolveCommit(from); from == "" || err != nil {
			from = "" // gone: the project's branch
		}
		github := past.GitHubAccount
		if _, err := m.GitHubAccountFor(p, github); err != nil {
			github = ""
		}
		a, err := m.Create(ctx, past.Project, agent.CreateOptions{
			Name: past.Name, Title: past.Title, AI: past.AI, Interface: past.Interface, Autonomous: true,
			Untrusted: past.Untrusted,
			From:      from, StartAt: pt.Commit, Placement: req.Placement, GitHubAccount: github, CopyEnv: !past.NoFiles,
			Restore: &agent.RestoreOptions{ID: past.ID, Branch: past.Branch, BaseCommit: past.BaseCommit, Tree: pt.Tree},
			Added: func(ctx context.Context, a state.Agent) error {
				making = s.beingMade(ctx, a.Ref())
				return nil
			},
			AwaitImage: func(ctx context.Context, a state.Agent) error { return s.awaitImageFor(ctx, a, log) },
		})
		if err != nil {
			if uerr := s.store.UndoRestore(context.WithoutCancel(ctx), past.Project, past.Name); uerr != nil {
				s.logf("putting %s back in Past agents: %v", past.Ref(), uerr)
			}
			return nil, err
		}
		made := context.WithoutCancel(ctx)
		if err := s.store.FinishRestore(made, past.Project, past.Name, s.restoreHandoff(made, past, pt)); err != nil {
			return nil, fmt.Errorf("%s is back, but its chat couldn't be: %w", a.Ref(), err)
		}
		agent.ForgetKept(repo, past.Name)
		s.chat.Forget(a.Ref())
		s.noteLifecycle(made, a.Project, a.Name, api.ChatLifecycleRestored, restoredNotice(pt))
		s.captureEvent(made, a.Project, a.Name, "agent_restored", map[string]any{"branch": a.Branch, "found": pt.Found}, "")
		s.addActiveAgent(made, a.Project, a.Name)
		s.refreshAgentsBehind()
		return s.agentReady(made, a)
	}
}

// nothingLeftError says plainly that a past agent can't be restored, and
// where it looked.
func nothingLeftError(past state.ArchivedAgent, pt agent.RestorePoint) error {
	var b strings.Builder
	fmt.Fprintf(&b, "nothing of %s's work is left to restore", past.Ref())
	if len(pt.Missed) > 0 {
		fmt.Fprintf(&b, ": %s", strings.Join(pt.Missed, "; "))
	}
	if past.PR.Number > 0 && past.PR.State == state.PRMerged {
		fmt.Fprintf(&b, ". Its pull request #%d was merged, so its work is in %s: continuing it starts a new agent from there", past.PR.Number, cmp.Or(past.BaseRef, "the project's branch"))
	}
	return errors.New(b.String())
}

// restoredNotice is what a restored agent's chat says of where its work came
// from.
func restoredNotice(pt agent.RestorePoint) string {
	var b strings.Builder
	b.WriteString("Restored from Past agents, with a new machine and a new session of its AI tool.")
	for _, f := range pt.Found {
		fmt.Fprintf(&b, "\n- Found %s.", f)
	}
	return b.String()
}

// restoreHandoff is what the restored agent's new session is told: that it
// was brought back, then the conversation it continues.
func (s *Server) restoreHandoff(ctx context.Context, past state.ArchivedAgent, pt agent.RestorePoint) string {
	stored, err := s.store.ChatItems(ctx, past.Project, state.RestoringName(past.Name))
	if err != nil {
		s.logf("reading %s's chat for its new session: %v", past.Ref(), err)
		return ""
	}
	items := make([]*api.ChatItem, 0, len(stored))
	for _, st := range stored {
		var it api.ChatItem
		if json.Unmarshal(st.Data, &it) == nil {
			items = append(items, &it)
		}
	}
	intro := fmt.Sprintf("[AgentBox: your machine was removed on %s and has just been restored: a new machine, and a new session that never saw your conversation, so it follows. Your worktree is back on %s", past.ArchivedAt.Format(time.DateOnly), cmp.Or(past.Branch, "a new branch"))
	if pt.Tree != "" {
		intro += ", with your uncommitted work"
	}
	intro += ". Check where the work stands before carrying on.]"
	return chat.Handoff(items, intro)
}

// noteLifecycle adds a notice of something that happened to an agent itself
// to the end of its chat, where its timeline shows it (api.ChatLifecycle*):
// written to the store directly, for an agent whose chat isn't running —
// removed, or not started yet.
func (s *Server) noteLifecycle(ctx context.Context, project, name, kind, text string) {
	pos, turn := int64(0), ""
	if last, ok, err := s.store.LastChatItem(ctx, project, name); err == nil && ok {
		pos = last.Position + 1
		var it api.ChatItem
		if json.Unmarshal(last.Data, &it) == nil {
			turn = it.Turn
		}
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	now := time.Now()
	data, err := json.Marshal(api.ChatItem{ID: hex.EncodeToString(id), Turn: turn, Kind: "notice", Text: text, Lifecycle: kind, CreatedAt: now, UpdatedAt: now})
	if err == nil {
		err = s.store.SaveChatItems(ctx, project, name, []state.ChatItem{{ID: hex.EncodeToString(id), Position: pos, Data: data}})
	}
	if err != nil {
		s.logf("noting in %s/%s's chat that it was %s: %v", project, name, kind, err)
	}
	s.chat.Forget(project + "/" + name)
}

// recoverRestores finishes or undoes what a daemon that stopped mid-restore
// left (state.RecoverRestores).
func (s *Server) recoverRestores(ctx context.Context) {
	done, err := s.store.RecoverRestores(ctx)
	for _, ref := range done {
		s.logf("recovered the restore of %s, which AgentBox stopped in", ref)
	}
	if err != nil {
		s.logf("%v", err)
	}
}
