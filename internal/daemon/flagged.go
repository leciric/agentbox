package daemon

import (
	"fmt"
	"net/http"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/execfiles"
	"agentbox/internal/gitrepo"
	"agentbox/internal/state"
)

// Files that make AI tools or CI run code (internal/execfiles) are what the
// AI Hulud worm commits to run a credential stealer. A branch that adds or
// changes one isn't blocked from merging, but the review warns about it and
// the lead is told to have the agent justify it.

// flaggedFilesOf is what a's branch adds or changes that execfiles lists,
// measured as the review's diff is: from the merge-base with its pull
// request's base branch (what GitHub shows), or with no pull request, with
// the project's branch. Never from the commit the agent started at: a branch
// that merged main in would own everything main changed since, workflows
// included. The error is a worktree git can't read, or one that is gone.
func flaggedFilesOf(a state.Agent, pr *api.PullRequest) ([]api.FlaggedFile, error) {
	base := gitrepo.DiffBase(a.Worktree, a.BaseRef, a.BaseCommit, prBase(pr)...)
	changed, err := gitrepo.ChangedFiles(a.Worktree, base)
	if err != nil {
		return nil, err
	}
	return flagged(changed), nil
}

func flagged(changed []gitrepo.ChangedFile) []api.FlaggedFile {
	var out []api.FlaggedFile
	for _, f := range changed {
		if r, ok := execfiles.Match(f.Path); ok {
			out = append(out, api.FlaggedFile{Path: f.Path, Kind: string(r.Kind), Added: f.Added})
		}
	}
	return out
}

// flaggedFiles is GET /v1/agents/{project}/{agent}/flagged-files.
func (s *Server) flaggedFiles(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	out, _ := flaggedFilesOf(a, s.cachedPR(r.Context(), a))
	if out == nil {
		out = []api.FlaggedFile{}
	}
	return writeJSON(w, http.StatusOK, out)
}

// flaggedNotice is what the lead is told about them: a problem the agent
// must explain, not something to merge on its say-so.
func flaggedNotice(files []api.FlaggedFile) string {
	var b strings.Builder
	b.WriteString("\n\nWARNING: its branch adds or changes files that make AI tools, editors or CI run code, which is what the AI Hulud worm commits to run a credential stealer:")
	for _, f := range files {
		verb := "changed"
		if f.Added {
			verb = "added"
		}
		fmt.Fprintf(&b, "\n- %s (%s)", f.Path, verb)
	}
	b.WriteString("\nTreat this as a problem until the agent justifies each file: ask it (tell_agent) why the task needed it, and read the diff yourself. Don't call the work finished, and tell the user. It doesn't block merging; that is the user's call.")
	return b.String()
}
