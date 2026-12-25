package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

func newAddCmd(a *app) *cobra.Command {
	var name, claudeAccount, githubAccount, codexAccount, cursorAccount, geminiAccount, copilotAccount string
	var openCodeAccounts map[string]string
	var copyToLinux, create, commitFiles, initRepo bool
	var cloneURL string
	cmd := &cobra.Command{
		Use:   "add <path>",
		Short: "Register a git repository, or any folder, as a project",
		Long: `Register a git repository as a project.

A folder that isn't a git repository is refused, with what adding it would do,
unless --init: AgentBox runs git init there on main and commits what's in it as
the initial commit, leaving out what a .gitignore there leaves out and, on top,
installed dependencies (node_modules, .venv), caches, build output (a Rust
target) and files of 50 MB or more, which it lists and keeps out for good in
.git/info/exclude. With no remote, agents work as usual and their branches
land with agentbox merge; pushing and pull requests wait for one (git remote add).

With --new, <path> is a repository to start: AgentBox makes the folder, runs
git init on main and makes an initial commit, so agents have a commit to branch
from, then registers it. A folder that is already a repository with commits is
added as it is; one with files in it and no commits is only committed with
--commit-files.

With --clone, AgentBox clones the repository at that link (https:// or
git@host:owner/repo, on GitHub or any other host) into <path>, or into the
clone folder (~/src unless Settings changed it) when there is no <path>, and
registers it. A github.com repository is cloned with the project's GitHub
account (--github-account, or this machine's default), so a private one needs
no other login; anything else, or one that account can't see, with this
machine's own git credentials. A link given as <path>, with no --clone, is
cloned the same way: agentbox add https://github.com/acme/my-app. An AgentBox
server (agentbox daemon --pool-only) adds projects only this way, from GitHub,
and clones them under its own data directory.`,
		Example: `  agentbox add ~/code/my-app
  agentbox add --init ~/Documents/some-folder
  agentbox add --new ~/code/my-new-app
  agentbox add --clone https://github.com/acme/my-app
  agentbox add https://github.com/acme/my-app
  agentbox add --clone git@gitlab.com:acme/my-app.git ~/code/my-app`,
		Args: func(cmd *cobra.Command, args []string) error {
			if cloneURL != "" {
				return cobra.MaximumNArgs(1)(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if cloneURL == "" && len(args) == 1 && repoLink(args[0]) {
				cloneURL, args = args[0], nil
			}
			var path string
			if len(args) > 0 {
				var err error
				if path, err = filepath.Abs(args[0]); err != nil {
					return err
				}
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			req := api.AddProjectRequest{
				Path: path, Name: name, ClaudeAccount: claudeAccount, GitHubAccount: githubAccount, CopyToLinux: copyToLinux,
				CodexAccount: codexAccount, OpenCodeAccounts: openCodeAccounts, CursorAccount: cursorAccount, GeminiAccount: geminiAccount, CopilotAccount: copilotAccount,
				Create: create, CommitFiles: commitFiles, Init: initRepo,
			}
			var p api.Project
			if cloneURL != "" {
				p, err = cloneProject(cmd, c, api.CloneProjectRequest{URL: cloneURL, AddProjectRequest: req})
			} else {
				p, err = c.AddProject(cmd.Context(), req)
			}
			if api.HasReason(err, api.ErrorFolderNotEmpty) {
				return fmt.Errorf("%w%s\nadd --commit-files to make them its initial commit", err, skippedLines(err))
			}
			if api.HasReason(err, api.ErrorNotARepository) {
				return fmt.Errorf("%w%s\nadd --init to go ahead", err, skippedLines(err))
			}
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Added project %s\n\n", p.Called())
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			if p.Name != p.Called() {
				_, _ = fmt.Fprintf(w, "  id\t%s (in refs like %s/agent-01; either name works in commands)\n", p.Name, p.Name)
			}
			_, _ = fmt.Fprintf(w, "  root\t%s\n", p.Root)
			_, _ = fmt.Fprintf(w, "  branch\t%s (new agents start here)\n", p.Branch)
			_, _ = fmt.Fprintf(w, "  env files\t%s\n", describeEnvFiles(p.EnvFiles))
			_, _ = fmt.Fprintf(w, "  claude account\t%s\n", cmpOrDefault("claude", p.ClaudeAccount))
			_, _ = fmt.Fprintf(w, "  github account\t%s\n", cmpOrDefault("github", p.GitHubAccount))
			if p.Android {
				_, _ = fmt.Fprintf(w, "  android\tdetected: its agents can run their own emulator (agentbox android start)\n")
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&name, "name", "", `what the project is called, anything you like, such as "Organic Web App" (default: the directory's name)`)
	cmd.Flags().StringVar(&claudeAccount, "claude-account", "", "Claude Code account its agents use (default: this machine's default account)")
	cmd.Flags().StringVar(&githubAccount, "github-account", "", "GitHub account its agents use (default: this machine's default account)")
	cmd.Flags().StringVar(&codexAccount, "codex-account", "", "Codex account its agents and chat use (default: this machine's default account)")
	cmd.Flags().StringVar(&cursorAccount, "cursor-account", "", "Cursor account its agents and chat use (default: this machine's default account)")
	cmd.Flags().StringVar(&geminiAccount, "gemini-account", "", "Gemini CLI account its agents and chat use (default: this machine's default account)")
	cmd.Flags().StringVar(&copilotAccount, "copilot-account", "", "GitHub Copilot CLI account its agents and chat use (default: this machine's default account)")
	cmd.Flags().StringToStringVar(&openCodeAccounts, "opencode-account", nil, "OpenCode account its agents use for a provider, as provider=account; repeat it for several (default: each provider's default)")
	cmd.Flags().BoolVar(&create, "new", false, "make <path> a new repository, on main with an initial commit, and add that")
	cmd.Flags().BoolVar(&commitFiles, "commit-files", false, "with --new, commit the files already in <path> as the initial commit")
	cmd.Flags().BoolVar(&initRepo, "init", false, "make <path>, a folder that isn't a git repository, one: git init and its files as the initial commit")
	cmd.Flags().StringVar(&cloneURL, "clone", "", "clone the repository at this link into <path> (default: the clone folder, ~/src) and add that")
	cmd.Flags().BoolVar(&copyToLinux, "copy", false, "in WSL, add a clone in ~/src/<name> of a repository on a Windows drive, rather than refusing it")
	return cmd
}

// repoLink reports whether what add was given as its path is a repository's
// link instead (https://…, ssh://…, git@host:owner/repo), to be cloned. A
// folder with a colon in its name is still a folder: ./a:b, /x/a:b.
func repoLink(arg string) bool {
	if i := strings.Index(arg, "://"); i > 0 {
		switch strings.ToLower(arg[:i]) {
		case "https", "http", "ssh", "git":
			return true
		}
		return false
	}
	user, rest, ok := strings.Cut(arg, "@")
	if !ok || user == "" || strings.ContainsAny(user, `/\:`) {
		return false
	}
	host, repo, ok := strings.Cut(rest, ":")
	return ok && host != "" && !strings.ContainsAny(host, `/\`) && strings.Contains(repo, "/")
}

// skippedLines lists what a refusal to make a repository says its initial
// commit would leave out, one per line, or "" when nothing.
func skippedLines(err error) string {
	var se *api.StatusError
	if !errors.As(err, &se) || len(se.Skipped) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nleft out of the initial commit, on top of its .gitignore:")
	for _, s := range se.Skipped {
		fmt.Fprintf(&b, "\n  %s (%s, %s)", s.Path, s.Reason, humanBytes(s.Bytes))
	}
	return b.String()
}

// cloneProject runs the job that clones a repository and adds it, its
// progress on stderr, and answers the project it added.
func cloneProject(cmd *cobra.Command, c *api.Client, req api.CloneProjectRequest) (api.Project, error) {
	j, err := c.CloneProject(cmd.Context(), req)
	if api.HasReason(err, api.ErrorFolderExists) {
		return api.Project{}, fmt.Errorf("%w (agentbox add <folder> adds it as it is)", err)
	}
	if err != nil {
		return api.Project{}, err
	}
	if j, err = waitJob(cmd, c, j); err != nil {
		return api.Project{}, err
	}
	var p api.Project
	if err := json.Unmarshal(j.Result, &p); err != nil {
		return api.Project{}, fmt.Errorf("reading the cloned project: %w", err)
	}
	_, _ = fmt.Fprintln(cmd.ErrOrStderr())
	return p, nil
}

// cmpOrDefault describes a project's Claude Code or GitHub account, which is
// empty until the project picks one.
func cmpOrDefault(tool, account string) string {
	if account == "" {
		return fmt.Sprintf("this machine's default (agentbox %s-account <project> <account> to change)", tool)
	}
	return account
}

func describeEnvFiles(files []string) string {
	if len(files) == 0 {
		return "none"
	}
	return strings.Join(files, ", ") + " (copied into new agents)"
}

// newProjectCmd groups the settings that belong to one project, as opposed to
// the installation-wide ones the app's overview holds.
func newProjectCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "Settings of one project",
		Long:  `Settings that belong to one project, rather than to this installation.`,
	}
	cmd.AddCommand(newAddCmd(a), newProjectModelCmd(a), newProjectBranchPrefixCmd(a), newProjectRenameCmd(a), newProjectIOSPortsCmd(a), newProjectPlacementCmd(a), newProjectPlacesCmd(a), newProjectFilesCmd(a))
	return cmd
}

// newProjectRenameCmd changes what a project is called. Its id, the slug in
// its refs, containers, folders and branches, stays as it is.
func newProjectRenameCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <project> <name>",
		Short: "Change what a project is called",
		Long: `Change what a project is called: any name, if no other project has it.

Only the name changes. The project's id, which its agents' refs, machines,
folders and branches are named with, stays as it is.`,
		Example: `  agentbox project rename organic-web-app "Organic Web App"`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			p, err := c.RenameProject(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Renamed %s to %s\n", p.Name, p.Called())
			return nil
		},
	}
}

// newProjectModelCmd shows or sets the model this project's agents are created
// on, in newAutonomyCmd's show-or-set shape.
func newProjectModelCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "model <project> [<model>|auto|default]",
		Short: "The model this project's agents are created on",
		Long: `Shows or sets the model this project's new agents are created on.

  default   follow the model new agents start on everywhere, chosen on the
            app's overview (this is how a project starts)
  <model>   every agent of this project is created on it — a name Claude Code
            itself uses, like sonnet, unless one is named for a single agent
  auto      the project's chat chooses a model for each agent it creates, from
            how hard the task is, and says which it chose

Agents that already exist keep the model they have: this is the starting point
for the next one.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), agentModelWords(p.AgentModel))
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			// "default" is how you ask for the installation's setting on a
			// command line, where an empty argument can't be typed. It is
			// also the model menu's own word for "no model of my own", which
			// is never stored as a model id.
			model := strings.TrimSpace(args[1])
			if model == "default" {
				model = ""
			}
			p, err := c.SetAgentModel(cmd.Context(), args[0], model)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), agentModelWords(p.AgentModel))
			return nil
		},
	}
}

func agentModelWords(model string) string {
	switch model {
	case "":
		return "default — the model new agents start on, chosen on the app's overview"
	case "auto":
		return "auto — its chat chooses a model for each agent it creates"
	default:
		return model + " — every new agent of this project starts on it"
	}
}

// newProjectBranchPrefixCmd shows or sets what this project's agents' branches
// are named with, before the agent's name.
func newProjectBranchPrefixCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "branch-prefix <project> [<prefix>]",
		Short: "What this project's agents' branches start with",
		Long: `Shows or sets what this project's new agents' branches start with, before the
slug named after its work. A project starts on agentbox/, which puts an agent
titled "Fix login" on the branch agentbox/fix-login.

In a repository you share with others, a prefix of your own keeps your agents'
branches out of theirs:

  agentbox project branch-prefix myapp thiago/agentbox/

An empty prefix ('') names each branch after its agent alone. The prefix has to
make a valid branch name, by git check-ref-format's rules. Agents that already
exist keep the branch they were made on.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), branchPrefixWords(p.BranchPrefix))
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			p, err := c.SetBranchPrefix(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), branchPrefixWords(p.BranchPrefix))
			return nil
		},
	}
}

func branchPrefixWords(prefix string) string {
	if prefix == "" {
		return "no prefix — a new agent's branch is its name, like agent-01"
	}
	return prefix + " — a new agent's branch is like " + prefix + "agent-01"
}

// newProjectPlacementCmd shows or sets where a project's new agents run, in
// newProjectBranchPrefixCmd's show-or-set shape.
func newProjectPlacementCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "placement <project> [local|machine:<id>|pool:<name>]",
		Short: "Where this project's new agents run",
		Long: `Shows or sets the project's own default place: local, on this machine,
machine:<id>, on another of your computers, or pool:<name>, on a pool of a hub
(agentbox places). One its profile doesn't allow is allowed for this project
alone. A pool needs the project's origin to be on GitHub, since its agents clone
it from there. Agents that already exist stay where they are; agentbox create
--placement overrides it for one. agentbox project places shows every place it
may use, and has it follow its profile again.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), placementWords(p.Places.Default))
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			p, err := c.SetPlacement(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), placementWords(p.Places.Default))
			return nil
		},
	}
}

func placementWords(placement string) string {
	switch {
	case placement == "" || placement == api.PlaceLocal:
		return "local — new agents run on this machine"
	case strings.HasPrefix(placement, api.PlaceMachinePrefix):
		return placement + " — new agents run on that computer"
	}
	return placement + " — new agents run on that pool"
}

func newProjectsCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "projects",
		Short: "List projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			projects, err := c.Projects(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(projects) == 0 {
				_, _ = fmt.Fprintln(out, "No projects yet. Add one with: agentbox add <path>")
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
			_, _ = fmt.Fprintln(w, "PROJECT\tID\tCLAUDE ACCOUNT\tGITHUB ACCOUNT\tROOT")
			for _, p := range projects {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", p.Called(), p.Name, orDash(p.ClaudeAccount), orDash(p.GitHubAccount), p.Root)
			}
			return w.Flush()
		},
	}
}

func newRemoveCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <project>",
		Short: "Unregister a project (the repository itself is not touched)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if err := c.RemoveProject(cmd.Context(), args[0]); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Removed project %s\n", args[0])
			return nil
		},
	}
}

// newFinishNoticesCmd sets what happens when one of a project's agents
// finishes, in newAutonomyCmd's show-or-set shape.
func newFinishNoticesCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "finish-notices <project> [chat|off|lead]",
		Short: "What happens when one of a project's agents finishes",
		Long: `Shows or sets what happens when one of a project's agents finishes.

  lead  the agent that finished chose, with create_agent's "notify"; one that
        chose nothing is treated as chat (the default for a new project)
  chat  the project's chat is told, and takes a turn to decide what happens
        next, whatever the agent chose
  off   the finish is only recorded in the chat's history: it reads it the next
        time you write, and nothing is spent until then, whatever the agent chose

Questions are not affected either way: an agent that runs "agentbox ask" is
blocked until it gets an answer, so its question always wakes the chat.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), finishNoticeWords(p.FinishNotices))
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			p, err := c.SetFinishNotices(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), finishNoticeWords(p.FinishNotices))
			return nil
		},
	}
}

// newNestingCmd shows or sets whether a project's agents run their own Incus
// daemon, in newFinishNoticesCmd's show-or-set shape.
func newNestingCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "nesting <project> [on|off]",
		Short: "Whether a project's agents run a real Incus daemon of their own",
		Long: `Shows or sets whether a project's agents run their own Incus, inside their own
container, so agents working on AgentBox can test features that touch agent
machines (image builds, devices, networking) for real. Off by default: it costs
isolation, and needs the base image built with agentbox image build --incus.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), nestingWords(p.Nesting))
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			on, err := parseOnOff(args[1])
			if err != nil {
				return err
			}
			p, err := c.SetNesting(cmd.Context(), args[0], on)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), nestingWords(p.Nesting))
			return nil
		},
	}
}

func nestingWords(on bool) string {
	if on {
		return "on — its agents run their own Incus"
	}
	return "off"
}

// noRemoteNote is what agent-prs adds for a project with nowhere to push.
func noRemoteNote(p api.Project) string {
	if !p.NoRemote {
		return ""
	}
	return " (but its repository has no remote, so its agents don't push: git remote add origin <url> first; until then agentbox merge lands their branches)"
}

// newAgentPRsCmd shows or sets whether a project's agents push their own
// branch and open their own pull request, in newNestingCmd's shape.
func newAgentPRsCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "agent-prs <project> [on|off]",
		Short: "Whether a project's agents push their branch and open a PR themselves",
		Long: `Shows or sets whether a project's agents push their own branch and open their
own pull request when they finish, rather than leaving both to you or the
project's chat, which then only retires an agent once its PR is open. They
still never push to the base branch, merge, close, or force-push someone else's
branch. On for a project added with a GitHub remote, off for one added without;
projects added earlier keep their setting. A push publishes, with your GitHub token.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s%s\n", p.Called(), agentPRsWords(p.AgentPRs), noRemoteNote(p))
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			on, err := parseOnOff(args[1])
			if err != nil {
				return err
			}
			p, err := c.SetAgentPRs(cmd.Context(), args[0], on)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s%s\n", p.Called(), agentPRsWords(p.AgentPRs), noRemoteNote(p))
			return nil
		},
	}
}

func agentPRsWords(on bool) string {
	if on {
		return "on — its agents push their branch and open a pull request"
	}
	return "off — its agents don't push"
}

func parseOnOff(s string) (bool, error) {
	switch s {
	case "on":
		return true, nil
	case "off":
		return false, nil
	default:
		return false, fmt.Errorf("%q: use on or off", s)
	}
}

func finishNoticeWords(notices string) string {
	switch notices {
	case "off":
		return "off — only recorded, no chat turn and no tokens"
	case "lead":
		return "lead — the agent that finished chose, with create_agent's \"notify\""
	default:
		return "chat — its chat is told, and decides what happens next"
	}
}

// newRolloverCmd shows or sets how full a project chat's context gets before
// the conversation is compacted, in newFinishNoticesCmd's show-or-set shape.
// With "now" it compacts the chat there and then, whatever the threshold is.
func newRolloverCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "rollover <project> [percent|off|now]",
		Short: "How full a project chat's context gets before it is compacted",
		Long: `Shows or sets when a project's chat is compacted.

A project's chat is one conversation that never ends, and a model's context is
finite. Past this percentage of it, AgentBox consolidates the conversation into
the project's memory, starts a fresh session and gives it a recap of where the
chat had got to. The chat you see carries on, with a notice where the session
changed.

  <percent>  compact at this much of the context window, between 10 and 95
  off        never compact; the AI tool's own compaction, if it has one, is
             then the only thing standing between the chat and a full context
  now        compact the chat immediately, whatever the threshold says

The default is 80.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			show := func(p api.Project) {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), rolloverWords(p.RolloverThreshold))
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						show(p)
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			if args[1] == "now" {
				if err := c.RolloverChat(cmd.Context(), args[0]); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: the chat was consolidated into the project's memory and carried on in a fresh session\n", args[0])
				return nil
			}
			percent := 0
			if args[1] != "off" {
				if percent, err = strconv.Atoi(args[1]); err != nil {
					return fmt.Errorf("invalid threshold %q: use a percentage, off or now", args[1])
				}
			}
			p, err := c.SetRolloverThreshold(cmd.Context(), args[0], percent)
			if err != nil {
				return err
			}
			show(p)
			return nil
		},
	}
}

// newContextBudgetCmd shows or sets how many tokens one context built from a
// project's memory may cost, in newFinishNoticesCmd's show-or-set shape.
func newContextBudgetCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "context-budget <project> [tokens]",
		Short: "How much of a model's context this project's memory may fill",
		Long: `Shows or sets how much AgentBox spends telling a model what this project knows.

Every brief AgentBox writes carries a slice of the project's memory: the chat
gets what it is doing, the story so far, what is open and what memory says
about it, and every agent gets a smaller slice picked out for its own task.
Both are built to this budget, in tokens, and what doesn't fit is given up —
artifacts first, then reports, then past events, then knowledge. What the
project is doing and where it stands is never given up.

The count is an estimate, not a tokenizer: four bytes to a token. It is close
for English prose and low for code, paths and JSON.

The default is 4,000 tokens, and a worker agent gets a quarter of it.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			show := func(p api.Project) {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %d tokens a context, %d for one agent\n",
					p.Called(), p.ContextBudget, p.ContextBudget/4)
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						show(p)
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			tokens, err := strconv.Atoi(args[1])
			if err != nil {
				return fmt.Errorf("invalid budget %q: use a number of tokens", args[1])
			}
			p, err := c.SetContextBudget(cmd.Context(), args[0], tokens)
			if err != nil {
				return err
			}
			show(p)
			return nil
		},
	}
}

func rolloverWords(percent int) string {
	if percent <= 0 {
		return "off — the conversation is never compacted by AgentBox"
	}
	return fmt.Sprintf("%d%% — compacted into the project's memory at %d%% of the context window", percent, percent)
}

// newConsolidationCmd shows or sets how many new events a project gathers
// before its chat is asked to turn them into memories, in newRolloverCmd's
// show-or-set shape. With "now" it runs a consolidation there and then.
func newConsolidationCmd(a *app) *cobra.Command {
	var distil bool
	cmd := &cobra.Command{
		Use:   "consolidation <project> [events|off|now]",
		Short: "How much history a project gathers before it is distilled into memories",
		Long: `Shows or sets when a project's raw history is turned into memories.

AgentBox records what happens on a project — agents created and finished,
questions asked, pull requests merged — and that history only grows. A
consolidation is what turns a stretch of it into the handful of things worth
remembering: new memories, memories that replace ones that went stale, and
issues that are simply over.

  <events>  ask the project's chat to distil, once this many new events have
            been recorded since the last pass; between 20 and 2000
  off       never consolidate: no distillation, and no mechanical pass either,
            so the project's memories are only ever added to
  now       consolidate immediately, whatever the setting says

"now" runs the mechanical pass — near-duplicates, importance decay — which
calls no model and costs nothing. Add --distil to also ask the project's chat
to read the events since the last pass, which spends the project's tokens.

The default is 200.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			show := func(p api.Project) {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), consolidationWords(p.Consolidation))
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						show(p)
						state, err := c.ProjectMemory(p.Name).Consolidation(cmd.Context())
						if err == nil {
							_, _ = fmt.Fprint(cmd.OutOrStdout(), describeConsolidation(state))
						}
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			if args[1] == "now" {
				passes, err := c.ProjectMemory(args[0]).Consolidate(cmd.Context(), distil)
				if err != nil {
					return err
				}
				for _, p := range passes {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", args[0], passWords(p))
				}
				return nil
			}
			every := 0
			if args[1] != "off" {
				if every, err = strconv.Atoi(args[1]); err != nil {
					return fmt.Errorf("invalid consolidation %q: use a number of events, off or now", args[1])
				}
			}
			p, err := c.SetConsolidation(cmd.Context(), args[0], every)
			if err != nil {
				return err
			}
			show(p)
			return nil
		},
	}
	cmd.Flags().BoolVar(&distil, "distil", false, "with \"now\", also ask the project's chat to read the events since the last pass")
	return cmd
}

// newConsolidationModelCmd shows or sets which model distils a project's
// events into memories, in newConsolidationCmd's show-or-set shape.
func newConsolidationModelCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "consolidation-model <project> [cheap|<model>|chat]",
		Short: "Which model turns this project's history into memories",
		Long: `Shows or sets the model a consolidation reads with.

Distilling a stretch of history into a handful of memories is summarising, not
engineering, and it does not need the model you chat on — which is usually the
most capable and most expensive one your account has. It runs in a session of
its own, through the same AI tool and the same login as the project's chat, so
the conversation you are having is neither interrupted nor spent on it.

  cheap     the cheap model of whichever AI tool this project runs
  <model>   a model id, the same way you would name one in the composer
  chat      whatever the project's chat is running on, in the chat's own
            session — no second session, and the chat's own context spent on it

If the model can't be run — the account doesn't offer it, or its session won't
start — the pass falls back to the chat's own session rather than being lost,
and the pass table under the project's Settings → Memory says which model each pass really ran on.

The default is cheap.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			show := func(p api.Project) {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), consolidationModelWords(p.ConsolidationModel))
			}
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range projects {
					if p.Is(args[0]) {
						show(p)
						return nil
					}
				}
				return fmt.Errorf("no project named %q", args[0])
			}
			model := args[1]
			if model == "chat" {
				model = api.ConsolidationModelChat
			}
			p, err := c.SetConsolidationModel(cmd.Context(), args[0], model)
			if err != nil {
				return err
			}
			show(p)
			return nil
		},
	}
}

func consolidationModelWords(model string) string {
	switch model {
	case api.ConsolidationModelChat:
		return "the chat's own model, in the chat's own session"
	case api.ConsolidationModelCheap:
		return "cheap — the cheap model of whichever AI tool this project runs"
	}
	return model + " — in a session of its own"
}

func consolidationWords(every int) string {
	if every <= 0 {
		return "off — its memories are only ever added to"
	}
	return fmt.Sprintf("every %d events — its chat is asked to distil them into memories", every)
}

// describeConsolidation is the compression this has bought, in one line, plus
// what is waiting. It is the whole point of consolidation made visible.
func describeConsolidation(c api.MemoryConsolidation) string {
	out := fmt.Sprintf("  %d events, %d live memories", c.Events, c.Memories)
	if c.Memories > 0 && c.Events > 0 {
		out += fmt.Sprintf(" (%.0f events per memory)", float64(c.Events)/float64(c.Memories))
	}
	out += "\n"
	if c.Pending > 0 {
		out += fmt.Sprintf("  %d events waiting to be distilled\n", c.Pending)
	}
	if c.Duplicates > 0 {
		out += fmt.Sprintf("  %d near-duplicate pairs flagged\n", c.Duplicates)
	}
	if c.Passes > 0 {
		out += fmt.Sprintf("  %d passes, %d memories written, %d replaced, %d closed\n",
			c.Passes, c.MemoriesWritten, c.MemoriesSuperseded, c.MemoriesResolved)
	}
	return out
}

func passWords(p api.ConsolidationPass) string {
	if p.Error != "" {
		return fmt.Sprintf("the %s pass didn't finish: %s", p.Kind, p.Error)
	}
	if p.Kind == api.ConsolidationDistill {
		return fmt.Sprintf("%d events became %d memories, %d replaced, %d closed",
			p.EventsRead, p.MemoriesWritten, p.MemoriesSuperseded, p.MemoriesResolved)
	}
	return fmt.Sprintf("merged %d memories, aged %d, flagged %d near-duplicate pairs",
		p.MemoriesSuperseded, p.MemoriesDecayed, p.DuplicatesFound)
}

func newBriefCmd(a *app) *cobra.Command {
	var agentName string
	cmd := &cobra.Command{
		Use:   "brief <project>",
		Short: "Show the instructions an agent receives about its environment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			text, err := c.Brief(cmd.Context(), args[0], agentName)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprint(cmd.OutOrStdout(), text)
			return nil
		},
	}
	cmd.Flags().StringVar(&agentName, "agent", "agent-01", "agent name to preview")
	return cmd
}

func newProjectIOSPortsCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "ios-ports <project> [<port>… | none]",
		Short: "The ports this project's agents may forward to the Mac for the iOS Simulator",
		Long: `Shows or sets the ports this project's agents may forward to the Mac's localhost
(agentbox ios forward), where an app in the iOS Simulator reaches their Metro and API.
A forwarded port is your browser's localhost too, its cookies and sign-in callbacks
included, so agents get none until you name them:

  agentbox project ios-ports myapp 8081 5236

'none' takes them all back.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			var p api.Project
			if len(args) == 1 {
				projects, err := c.Projects(cmd.Context())
				if err != nil {
					return err
				}
				i := slices.IndexFunc(projects, func(p api.Project) bool { return p.Is(args[0]) })
				if i < 0 {
					return fmt.Errorf("no project named %q", args[0])
				}
				p = projects[i]
			} else {
				ports := []int{}
				if len(args) != 2 || args[1] != "none" {
					for _, arg := range args[1:] {
						port, err := strconv.Atoi(arg)
						if err != nil {
							return fmt.Errorf("%q isn't a port", arg)
						}
						ports = append(ports, port)
					}
				}
				if p, err = c.SetIOSForwardPorts(cmd.Context(), args[0], ports); err != nil {
					return err
				}
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), iosPortsWords(p.IOSForwardPorts))
			return nil
		},
	}
}

func iosPortsWords(ports []int) string {
	if len(ports) == 0 {
		return "agents may forward no ports to the Mac"
	}
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = strconv.Itoa(p)
	}
	return "agents may forward " + strings.Join(parts, ", ") + " to the Mac"
}

// newMaxRunningCmd shows or sets how many agents a project runs at once
// before new ones queue: a project's own number, or with --all the
// installation's, which every project without its own follows.
func newMaxRunningCmd(a *app) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "max-running [project] [n|default] | --all [n|on|off]",
		Short: "How many agents a project runs at once before new ones queue",
		Long: `Shows or sets how many of a project's agents run at once. A create beyond it,
from you, the app or the project's chat, queues the agent: it gets its name and
branch at once, and starts by itself, in order, when a running agent finishes,
stops or waits for review. "default" makes the project follow the installation's
number again; --all shows or sets that number (2 unless changed).

It is off unless turned on: "--all on" makes the daemon hold projects to their
number and flag agents changing the same files, "--all off" starts every create
at once again (and whatever is queued).`,
		Args: cobra.RangeArgs(0, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if all {
				if len(args) > 1 {
					return errors.New("with --all, give only the number")
				}
				settings, err := c.Settings(cmd.Context())
				if len(args) == 1 && (args[0] == "on" || args[0] == "off") {
					on := args[0] == "on"
					settings, err = c.UpdateSettings(cmd.Context(), api.UpdateSettingsRequest{AgentQueue: &on})
				} else if len(args) == 1 {
					n, convErr := strconv.Atoi(args[0])
					if convErr != nil {
						return fmt.Errorf("%q isn't a number of agents", args[0])
					}
					settings, err = c.UpdateSettings(cmd.Context(), api.UpdateSettingsRequest{MaxRunning: &n})
				}
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintf(out, "every project: %d at once (%s)\n", settings.MaxRunning, queueWord(settings.AgentQueue))
				return nil
			}
			if len(args) == 0 {
				return errors.New("name a project, or use --all for the installation's number")
			}
			var p api.Project
			if len(args) == 1 {
				p, err = c.Project(cmd.Context(), args[0])
			} else {
				n := 0
				if args[1] != "default" {
					if n, err = strconv.Atoi(args[1]); err != nil {
						return fmt.Errorf("%q isn't a number of agents, or default", args[1])
					}
				}
				p, err = c.UpdateProject(cmd.Context(), args[0], api.UpdateProjectRequest{MaxRunning: &n})
			}
			if err != nil {
				return err
			}
			how := "its own number"
			if p.MaxRunning == 0 {
				how = "the installation's"
			}
			_, _ = fmt.Fprintf(out, "%s: %d at once (%s)\n", p.Called(), p.MaxRunningNow, how)
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "the installation's number, for every project without its own, or on/off")
	return cmd
}

// queueWord says whether the daemon enforces the number of agents at once.
func queueWord(on bool) string {
	if on {
		return "enforced"
	}
	return `off: not enforced, "agentbox max-running --all on" turns it on`
}
