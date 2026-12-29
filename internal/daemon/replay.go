package daemon

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/gitrepo"
	"agentbox/internal/runnerapi"
	"agentbox/internal/share"
	"agentbox/internal/state"
	"agentbox/internal/timeline"
)

// An agent's replay (internal/timeline/replay.go): its run to scrub through
// and play, a live agent's or a past one's. Nothing is recorded for it: it is
// read, each time it is asked for, out of the chat, the media, the questions,
// the branch and the turns' checkpoints. The chat comes from the chat itself
// (chat.Manager.Items), as every other reader's does, so a past agent's
// compressed tool output is whole here too.

// replayCommits is the most commits of a branch a replay reads.
const replayCommits = 300

// agentReplay is GET /v1/agents/{project}/{agent}/replay: the run's index.
func (s *Server) agentReplay(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentOrArchivedFromPath(r)
	if err != nil {
		return err
	}
	run, err := s.replayRun(r, a)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, timeline.Index(run))
}

// agentReplayMoments is GET /v1/agents/{project}/{agent}/replay/moments?page=N:
// what happened in a page of its moments.
func (s *Server) agentReplayMoments(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentOrArchivedFromPath(r)
	if err != nil {
		return err
	}
	page := 0
	if v := r.URL.Query().Get("page"); v != "" {
		if page, err = strconv.Atoi(v); err != nil || page < 0 {
			return fmt.Errorf("page must be a number from 0, not %q", v)
		}
	}
	items, err := s.runItems(a)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, timeline.Page(items, page))
}

// shareReplay is agentShare's page for a run to play: the same masking, and
// the same pictures, a recording's being a frame of it.
func (s *Server) shareReplay(w http.ResponseWriter, r *http.Request, a state.Agent) error {
	run, err := s.replayRun(r, a)
	if err != nil {
		return err
	}
	ctx := r.Context()
	var b bytes.Buffer
	err = share.WriteReplay(&b, share.Run{Project: a.Project, Agent: a.Name, Title: a.Title, AI: a.AI, Exported: time.Now()}, run, share.Options{
		Redactor: s.shareRedactor(ctx, a),
		Picture: func(m api.MediaItem) (share.Picture, bool) {
			item, err := s.store.MediaItem(ctx, m.ID)
			if err != nil {
				return share.Picture{}, false
			}
			return s.sharePicture(ctx, item, m)
		},
	})
	if err != nil {
		return err
	}
	sendPage(w, share.FileName(a.Project, a.Name+"-replay"), b.Bytes())
	return nil
}

// runItems is a's whole chat, to read: none for an agent with no AI tool to
// chat with (made before the chat).
func (s *Server) runItems(a state.Agent) ([]api.ChatItem, error) {
	if _, ok := chat.ToolNames[a.AI]; !ok {
		return nil, nil
	}
	return s.chat.Items(a)
}

// replayRun reads everything a's replay is made from.
func (s *Server) replayRun(r *http.Request, a state.Agent) (timeline.Run, error) {
	ctx := r.Context()
	run := timeline.Run{Roots: []string{runnerapi.Workspace, a.Worktree}}
	// git and the chat are read side by side: each is most of the wait.
	git := make(chan struct{})
	go func() {
		defer close(git)
		run.Commits, run.Checkpoints = s.replayGit(ctx, a)
	}()
	items, err := s.runItems(a)
	<-git
	if err != nil {
		return run, err
	}
	run.Items = items
	kept, err := s.store.Media(ctx, a.Project, a.Name)
	if err != nil {
		return run, err
	}
	for _, m := range kept {
		run.Media = append(run.Media, toAPIMedia(m, ""))
	}
	questions, err := s.store.Questions(ctx, a.Project, false)
	if err != nil {
		return run, err
	}
	for _, q := range questions {
		if q.Agent == a.Name {
			run.Questions = append(run.Questions, timeline.Question{Text: q.Text, Answer: q.Answer, Asked: q.CreatedAt, Answered: q.AnsweredAt})
		}
	}
	if a.Status == state.AgentArchived {
		if past, err := s.archivedFromPath(r); err == nil && past.PR.Number > 0 {
			run.PR = &api.PullRequest{Number: past.PR.Number, Title: past.PR.Title, URL: past.PR.URL, State: past.PR.State}
		}
	} else {
		// As the cache has it, never prFor: an open replay asks again every
		// few seconds while the agent works, and prFor asks GitHub each time.
		run.PR = s.cachedPR(ctx, a)
	}
	return run, nil
}

// replayGit is what git still has of a's run: its branch's commits, and what
// each turn of a live agent left uncommitted. What can't be read any more, a
// branch that is gone or one in a pool agent's pod, is left out: the chat
// has its own account of the commits and the edits.
func (s *Server) replayGit(ctx context.Context, a state.Agent) ([]timeline.Commit, []timeline.Checkpoint) {
	var dir, base, rev string
	if a.Status == state.AgentArchived {
		p, err := s.store.Project(ctx, a.Project)
		if err != nil {
			return nil, nil
		}
		commit, from, err := archivedRange(p.Root, state.ArchivedAgent{Name: a.Name, Branch: a.Branch, BaseRef: a.BaseRef, BaseCommit: a.BaseCommit})
		if err != nil {
			return nil, nil
		}
		dir, base, rev = p.Root, from, commit
		if base == rev {
			// Merged as it was: its base branch has all of it.
			base = a.BaseCommit
		}
	} else if a.Worktree != "" {
		dir, rev = a.Worktree, "HEAD"
		base = gitrepo.DiffBase(dir, a.BaseRef, a.BaseCommit)
	}
	if dir == "" {
		return nil, nil
	}
	var commits []timeline.Commit
	if log, err := gitrepo.LogFiles(dir, base, rev, replayCommits); err == nil {
		for _, c := range log {
			commits = append(commits, timeline.Commit{SHA: c.SHA, Subject: c.Subject, At: c.At, Files: replayChanges(c.Files)})
		}
	}
	// A past agent's went with it.
	kept, err := s.store.Checkpoints(ctx, a.Project, a.Name)
	if err != nil {
		return commits, nil
	}
	var turns []state.Checkpoint
	var ids []string
	for _, c := range kept {
		if c.Kind == state.CheckpointTurn {
			turns, ids = append(turns, c), append(ids, c.Commit)
		}
	}
	var checkpoints []timeline.Checkpoint
	if log, err := gitrepo.CommitsFiles(dir, ids); err == nil && len(log) == len(turns) {
		for i, c := range log {
			checkpoints = append(checkpoints, timeline.Checkpoint{At: turns[i].CreatedAt, Files: replayChanges(c.Files)})
		}
	}
	return commits, checkpoints
}

func replayChanges(files []gitrepo.FileStat) []timeline.Change {
	out := make([]timeline.Change, len(files))
	for i, f := range files {
		out[i] = timeline.Change{Path: f.Path, Added: f.Added, Removed: f.Removed}
	}
	return out
}
