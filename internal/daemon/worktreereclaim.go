package daemon

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
)

// Disk space nothing else gives back (agent.OrphanWorktrees and the rest,
// internal/agent/worktreereclaim.go): auto-cleanup and destroy only remove
// worktrees of agents the daemon knows. A periodic pass, and one as the
// daemon starts, removes worktree directories no agent has and restore
// snapshots older than the setting; Settings → Storage's Free space does
// that now, after showing it, and clears stopped agents' build output too.
// The same pass cleans up projects' repositories (cleanUpRepos).
// Nothing here runs `git worktree prune`, deletes a file that is in no
// commit, or touches a running machine's or a pool agent's worktree.

// worktreeReclaimInterval is how often the pass runs: what it removes is
// leftovers, never urgent.
const worktreeReclaimInterval = 6 * time.Hour

// sweepStaleWorktrees runs reclaimStale once soon after the daemon starts,
// once the restores it recovers are settled, then every interval.
func (s *Server) sweepStaleWorktrees(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(cleanupDelay):
	}
	for {
		s.reclaimStale(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-time.After(worktreeReclaimInterval):
		}
	}
}

// reclaimStale cleans up repositories, then removes agentless worktrees and
// old restore snapshots, and logs each one removed.
func (s *Server) reclaimStale(ctx context.Context, now time.Time) {
	if s.shareBusy() {
		return
	}
	s.cleanUpRepos(ctx)
	m := s.manager(s.cfg.Log)
	orphans, err := m.OrphanWorktrees(ctx, now, false)
	if err != nil {
		s.logf("looking for agentless worktrees: %v", err)
	}
	for _, o := range orphans {
		if o.Kept != "" {
			s.logf("leaving agentless worktree %s: %s", o.Path, o.Kept)
			continue
		}
		if err := m.RemoveOrphanWorktree(ctx, o); err != nil {
			s.logf("removing agentless worktree %s: %v", o.Path, err)
			continue
		}
		s.logf("removed agentless worktree %s: no agent of %s has it", o.Path, o.Project)
	}
	retention, err := s.store.RestoreSnapshotRetention(ctx)
	if err != nil {
		s.logf("pruning restore snapshots: %v", err)
		return
	}
	snaps, err := m.OldRestoreSnapshots(ctx, now, retention)
	if err != nil {
		s.logf("pruning restore snapshots: %v", err)
		return
	}
	if len(snaps) > 0 {
		n := m.PruneRestoreSnapshots(ctx, snaps)
		s.logf("deleted %d restore snapshots of agents removed more than %d days ago", n, int(retention/(24*time.Hour)))
	}
}

// cleanUpRepos has git clean up each project's repository if it is due
// (gitrepo.Repo.GCAuto). AgentBox's other git commands start no clean-up, so
// without this a repository only AgentBox works in would grow for ever.
func (s *Server) cleanUpRepos(ctx context.Context) {
	projects, err := s.store.Projects(ctx)
	if err != nil {
		s.logf("cleaning up repositories: %v", err)
		return
	}
	for _, p := range projects {
		repo, err := gitrepo.Open(p.Root)
		if err != nil {
			continue // gone, or no longer a repository
		}
		if err := repo.GCAuto(ctx); err != nil && ctx.Err() == nil {
			s.logf("%s: git gc --auto: %v", p.Name, err)
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// reclaimPlan is what Free space would delete now, each item with its ID
// and what deletes it.
type reclaimPlan struct {
	plan   api.ReclaimPlan
	delete map[string]func(context.Context) error
	// snapshots are deleted together, for one git gc --auto a repository.
	snapshots map[string]agent.KeptSnapshot
}

func (s *Server) planReclaim(ctx context.Context, measure bool) (reclaimPlan, error) {
	m := s.manager(s.cfg.Log)
	now := time.Now()
	out := reclaimPlan{plan: api.ReclaimPlan{Items: []api.ReclaimItem{}}, delete: map[string]func(context.Context) error{}, snapshots: map[string]agent.KeptSnapshot{}}
	add := func(it api.ReclaimItem, del func(context.Context) error) {
		out.plan.Items = append(out.plan.Items, it)
		out.plan.Bytes += it.Bytes
		out.delete[it.ID] = del
	}
	orphans, err := m.OrphanWorktrees(ctx, now, measure)
	if err != nil {
		return out, err
	}
	for _, o := range orphans {
		if o.Kept != "" {
			out.plan.Kept = append(out.plan.Kept, api.ReclaimKept{Project: o.Project, Path: o.Path, Reason: o.Kept})
			continue
		}
		add(api.ReclaimItem{ID: "agentless:" + o.Path, Kind: api.ReclaimAgentless, Project: o.Project, Path: o.Path, Bytes: o.Bytes},
			func(ctx context.Context) error { return m.RemoveOrphanWorktree(ctx, o) })
	}
	retention, err := s.store.RestoreSnapshotRetention(ctx)
	if err != nil {
		return out, err
	}
	snaps, err := m.OldRestoreSnapshots(ctx, now, retention)
	if err != nil {
		return out, err
	}
	for _, sn := range snaps {
		at := sn.At
		id := "snapshot:" + sn.Project + ":" + sn.Ref
		add(api.ReclaimItem{ID: id, Kind: api.ReclaimSnapshot, Project: sn.Project, Agent: sn.Agent, At: &at}, nil)
		out.snapshots[id] = sn
	}
	if measure {
		builds, err := m.StoppedBuildOutputs(ctx)
		if err != nil {
			return out, err
		}
		for _, b := range builds {
			add(api.ReclaimItem{ID: "build:" + b.Path, Kind: api.ReclaimBuildOutput, Project: b.Project, Agent: b.Agent, Path: b.Dir, Bytes: b.Bytes},
				func(ctx context.Context) error { return m.RemoveBuildOutput(ctx, b) })
		}
	}
	slices.SortStableFunc(out.plan.Items, func(a, b api.ReclaimItem) int {
		switch {
		case a.Bytes > b.Bytes:
			return -1
		case a.Bytes < b.Bytes:
			return 1
		}
		return 0
	})
	return out, nil
}

// reclaimPlanRoute is GET /v1/usage/disk/reclaim: what Free space would
// delete, measured.
func (s *Server) reclaimPlanRoute(w http.ResponseWriter, r *http.Request) error {
	p, err := s.planReclaim(r.Context(), true)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, p.plan)
}

// reclaimRoute is POST /v1/usage/disk/reclaim: deletes the items asked for
// that a fresh plan still has, each checked again right before.
func (s *Server) reclaimRoute(w http.ResponseWriter, r *http.Request) error {
	var req api.ReclaimRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	p, err := s.planReclaim(ctx, true)
	if err != nil {
		return err
	}
	res := api.ReclaimResult{}
	var snaps []agent.KeptSnapshot
	for _, id := range req.IDs {
		if sn, ok := p.snapshots[id]; ok {
			snaps = append(snaps, sn)
			continue
		}
		del, ok := p.delete[id]
		if !ok || del == nil {
			res.Failed = append(res.Failed, id+": not there to delete any more")
			continue
		}
		if err := del(ctx); err != nil {
			res.Failed = append(res.Failed, id+": "+err.Error())
			continue
		}
		res.Removed++
		i := slices.IndexFunc(p.plan.Items, func(it api.ReclaimItem) bool { return it.ID == id })
		res.Bytes += p.plan.Items[i].Bytes
		s.logf("Free space: deleted %s", id)
	}
	if len(snaps) > 0 {
		n := s.manager(s.cfg.Log).PruneRestoreSnapshots(ctx, snaps)
		res.Removed += n
		if n < len(snaps) {
			res.Failed = append(res.Failed, fmt.Sprintf("%d restore snapshots weren't deleted", len(snaps)-n))
		}
		s.logf("Free space: deleted %d restore snapshots", n)
	}
	if res.Removed > 0 {
		s.trim.Kick()
	}
	return writeJSON(w, http.StatusOK, res)
}
