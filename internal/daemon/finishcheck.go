package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A project's check before finishing (Project.FinishCheck): a command every
// new agent must pass before it may finish. It is not a mechanism of its own
// but a goal check (goals.go): each agent made from then on gets it as a
// command check on its goal, or on a goal of its own when it was given none,
// so the daemon runs it in the agent's worktree after each turn that ends
// its task, sends the agent back with the output while it fails, and, once
// the goal's budget is spent, tells the lead the agent is blocked with the
// last output. A pool agent's goal checks run in its runner pod
// (pool.Runtime.UserExec), so the check needs nothing else there.
//
// Until the project chooses one it is api.DefaultFinishCheck when the
// repository has that file, else off.

// finishCheckObjective is the goal an agent given no goal of its own gets
// for the check.
const finishCheckObjective = "Finish your task with the project's check before finishing passing"

// maxFinishCheckLen bounds the command a project may set.
const maxFinishCheckLen = 1000

// finishCheckOf is the command p's new agents must pass before they finish:
// "" for none.
func finishCheckOf(p state.Project) string {
	if p.FinishCheckSet {
		return p.FinishCheck
	}
	if p.Root == "" {
		return ""
	}
	if fi, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(api.DefaultFinishCheck))); err == nil && fi.Mode().IsRegular() {
		return api.DefaultFinishCheck
	}
	return ""
}

// finishCheckRequest is what an UpdateProjectRequest sets the check to: the
// command, and whether the project chose it (false: back to the default).
func finishCheckRequest(req api.UpdateProjectRequest) (string, bool, error) {
	if req.FinishCheckDefault != nil && *req.FinishCheckDefault {
		return "", false, nil
	}
	if req.FinishCheck == nil {
		return "", false, errors.New("finishCheckDefault false needs the finishCheck to set instead")
	}
	command := strings.TrimSpace(*req.FinishCheck)
	switch {
	case strings.ContainsAny(command, "\r\n"):
		return "", false, errors.New("the check before finishing is one shell line: put several steps in a script")
	case len(command) > maxFinishCheckLen:
		return "", false, errors.New("the check before finishing is too long: put it in a script")
	}
	return command, true, nil
}

// withFinishCheck is the goal an agent is given (spec, nil for none) with the
// project's check before finishing added: the same goal when it already
// checks that command or there is none, else a copy, or a goal of its own
// for an agent given none.
func withFinishCheck(spec *api.GoalSpec, command string) *api.GoalSpec {
	if command == "" {
		return spec
	}
	check := api.GoalCheck{Kind: api.GoalCheckCommand, Command: command}
	if spec == nil {
		return &api.GoalSpec{Objective: finishCheckObjective, Checks: []api.GoalCheck{check}, Budget: api.DefaultGoalBudget}
	}
	if slices.ContainsFunc(spec.Checks, func(c api.GoalCheck) bool {
		return c.Kind == api.GoalCheckCommand && strings.TrimSpace(c.Command) == command
	}) {
		return spec
	}
	out := *spec
	out.Checks = append(slices.Clone(spec.Checks), check)
	return &out
}

// projectFinishCheck is finishCheckOf the named project: "" when it can't be
// read, which leaves an agent as it would be without one.
func (s *Server) projectFinishCheck(ctx context.Context, project string) string {
	p, err := s.store.Project(ctx, project)
	if err != nil {
		s.logf("%s: reading its check before finishing: %v", project, err)
		return ""
	}
	return finishCheckOf(p)
}
