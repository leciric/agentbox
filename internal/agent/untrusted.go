package agent

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"agentbox/internal/brief"
	"agentbox/internal/execfiles"
	"agentbox/internal/gitrepo"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// An agent made for a pull request from a fork the user hasn't allowed is
// untrusted (state.Agent.Untrusted): it will read a stranger's words and may
// run their code, in a machine whose every secret that code can read. So the
// machine has none of the project's, and nothing it writes reaches another
// agent:
//
//   - no secrets, env files, connectors, GitHub or GitLab token, and no AI
//     tool's login but its own: for OpenCode, its model's provider's. It can't
//     run on GitHub Copilot, whose login is itself a GitHub token;
//   - the base image rather than the project's saved base, whose home holds
//     whatever was signed in to there;
//   - .git read-only (gitguard.go), so it can't commit, or move a branch
//     somebody else starts from; no shared package caches or node_modules;
//     and it can't become the project's base;
//   - none of the files tools load by themselves in its folder
//     (execfiles.Loaded).
//
// It still has its own AI tool's login, without which it can't work, and the
// network: code it runs can read the one and send it over the other. And the
// agent itself may run anything the fork brings. The brief says both.
//
// The mark is for good: allowing the pull request later says nothing about
// what already ran in this machine.

// distrust is opts for an untrusted agent.
func (m *Manager) distrust(opts CreateOptions) (CreateOptions, error) {
	if m.PoolOnly != "" {
		return opts, fmt.Errorf("this pull request is from a fork you haven't allowed, and %w", ErrServerUntrusted)
	}
	if opts.AI == "copilot" {
		return opts, errCopilotUntrusted
	}
	opts.Placement = pool.Local
	opts.CopyEnv, opts.Clean = false, true
	opts.Connectors = []string{}
	return opts, nil
}

// ErrServerUntrusted is why an AgentBox server makes no untrusted agent.
var ErrServerUntrusted = errors.New("an AgentBox server has nowhere to run it: a pool's machines clone with your GitHub token. Allow the pull request first, or use AgentBox on a computer")

// copilotProvider is GitHub Copilot as OpenCode calls it.
const copilotProvider = "github-copilot"

// errCopilotUntrusted refuses a tool that signs in with a GitHub token. A
// fine-grained one may be good for nothing else, but gh's own, which signs
// Copilot in as well, can push, and a token doesn't say which it is.
var errCopilotUntrusted = errors.New("this pull request is from a fork the user hasn't allowed, and GitHub Copilot signs in with a GitHub token, which the fork's code could read and use: choose another AI tool or model for it, or the user can allow the pull request first")

// oneProvider is an untrusted OpenCode agent's one login: the provider of the
// model it starts on, and with no model chosen the first one signed in to,
// whose default OpenCode then picks. nil for a provider that needs none, and
// for every other tool.
func (m *Manager) oneProvider(pl plan) (state.AccountMap, error) {
	if pl.ai != "opencode" {
		return pl.logins.OpenCode, nil
	}
	all := pl.logins.OpenCode.Clean()
	provider, _, named := strings.Cut(codexOrOpenCodeChatDefaults(pl.ai, pl.project, pl.model, pl.effort)["model"], "/")
	if !named {
		delete(all, copilotProvider)
		if len(all) == 0 {
			return nil, errCopilotUntrusted
		}
		provider = slices.Min(slices.Collect(maps.Keys(all)))
	}
	if provider == copilotProvider {
		return nil, errCopilotUntrusted
	}
	if all[provider] == "" {
		return nil, nil
	}
	return state.AccountMap{provider: all[provider]}, nil
}

// openCodeOnly are the providers an agent's OpenCode is signed in to, none for
// every one there is a login for.
func openCodeOnly(a state.Agent) []string {
	if a.Untrusted == nil {
		return nil
	}
	if len(a.OpenCodeAccounts) == 0 {
		return []string{""} // no provider's name: not one of them
	}
	return slices.Collect(maps.Keys(a.OpenCodeAccounts))
}

// hideLoaded keeps what tools load by themselves out of an untrusted agent's
// folder, the project's own files with the fork's: which of them it gets
// depends on what it has checked out.
func hideLoaded(a state.Agent) error {
	if a.Untrusted == nil {
		return nil
	}
	return gitrepo.HideFiles(a.Worktree, execfiles.Loaded)
}

// hiddenConfig is what an agent's ~/.gitconfig needs for hideLoaded to outlast
// its next checkout.
func hiddenConfig(a state.Agent) string {
	if a.Untrusted == nil {
		return ""
	}
	return gitrepo.HiddenConfig
}

// agentGitHubToken is the GitHub token an agent holds, "" for none.
func (m *Manager) agentGitHubToken(a state.Agent) (string, error) {
	if a.Untrusted != nil {
		return "", nil
	}
	return m.Creds.GitHubToken(a.GitHubAccount)
}

// agentGitLab is gitLabFor what one agent holds.
func (m *Manager) agentGitLab(ctx context.Context, a state.Agent) (host, token string) {
	if a.Untrusted != nil {
		return "", ""
	}
	return m.gitLabFor(ctx, a.Project)
}

func (m *Manager) agentForge(ctx context.Context, a state.Agent) string {
	if a.Untrusted != nil {
		return ""
	}
	return m.forgeName(ctx, a.Project)
}

// RefuseUntrusted refuses to give an untrusted agent what, and says why.
func RefuseUntrusted(a state.Agent, what string) error {
	if a.Untrusted == nil {
		return nil
	}
	return fmt.Errorf("%s was made for pull request #%d, from %s, which the user hadn't allowed, so it can't be given %s: code from there may have run in its machine. The user can allow the pull request, and a new agent made for it has the project's access",
		a.Ref(), a.Untrusted.Number, a.Untrusted.From(), what)
}

// stayUntrusted refuses to move an untrusted agent to another machine, which
// would sign in to GitHub to fetch its work, and might not know the mark.
func stayUntrusted(a state.Agent) error {
	if a.Untrusted == nil {
		return nil
	}
	return fmt.Errorf("%s works on a pull request from a fork you haven't allowed, and stays on this machine", a.Ref())
}

func (m *Manager) briefUntrusted(ctx context.Context, a state.Agent) *brief.Untrusted {
	u := a.Untrusted
	if u == nil {
		return nil
	}
	out := &brief.Untrusted{Number: u.Number, URL: u.URL, From: u.From(), Ref: u.Ref}
	if _, repo, err := m.project(ctx, a.Project); err == nil {
		// Not the agent's base: it may have been made from the fork's branch.
		out.Main = repo.CurrentBranch()
		if base, _, ok := repo.BaseBranch(); ok {
			out.Main = base
		}
	}
	return out
}
