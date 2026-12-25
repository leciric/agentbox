package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/image"
	"agentbox/internal/incus"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

func newImageCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "image",
		Short: "Manage the base image agents are created from",
	}

	var local, android, codex, withOpenCode, devCaches, withIncus bool
	build := &cobra.Command{
		Use:   "build",
		Short: "Build the base image (replaces an existing one; existing agents are unaffected)",
		Long: `Makes the base image agents are copied from. With no optional component, it
downloads the image AgentBox publishes for this version (Debian and the agent tools
it may redistribute, Codex and Gemini CLI among them), then installs the rest,
Claude Code first of all, here, and so does it with --opencode, whose tools it
installs the same way. With --android, --dev-caches or --incus, with --local, or
when there is no published image to download, it builds the image here from Debian
instead, which takes a few minutes longer.

Four components are optional and off until you ask, because most agents use
none of them: --android adds scrcpy, which mirrors an Android emulator's screen,
--opencode adds the OpenCode CLI, which is its own adapter, --dev-caches
fills the Go, npm and Electron caches from AgentBox's own repository, for a
machine whose agents work on AgentBox itself, and --incus adds Incus itself, for
a project whose agents need to run a real Incus daemon of their own (its
"nesting" setting). What you choose is remembered, so a later rebuild keeps it;
turn one off again with --android=false, --opencode=false, --dev-caches=false or
--incus=false. Codex is in every image.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			var req api.BuildImageRequest
			f := cmd.Flags()
			if f.Changed("android") {
				req.Android = &android
			}
			if f.Changed("opencode") {
				req.OpenCode = &withOpenCode
			}
			if f.Changed("dev-caches") {
				req.DevCaches = &devCaches
			}
			if f.Changed("incus") {
				req.Incus = &withIncus
			}
			out := cmd.OutOrStdout()
			components, err := buildComponents(cmd.Context(), c, req)
			if err != nil {
				return err
			}
			req.Local = local
			if !local && !components.NeedsLocalBuild() && len(image.ImagesURLs()) > 0 {
				also := ""
				if components.Any() {
					also = ", and " + components.Summary()
				}
				_, _ = fmt.Fprintf(out, "Downloading the published base image, then installing Claude Code and the tools it leaves out%s. Should that fail, it is built here, which downloads:\n\n%s\n%s.\n\n",
					also, image.DownloadTable(image.DownloadsFor(components)), image.DownloadsHint)
			} else {
				_, _ = fmt.Fprintf(out, "Making the base image here, with %s. It downloads:\n\n%s\n%s.\n\n",
					components.Summary(), image.DownloadTable(image.DownloadsFor(components)), image.DownloadsHint)
			}
			start := time.Now()
			j, err := c.BuildImage(cmd.Context(), req)
			if err != nil {
				return err
			}
			if _, err := waitJob(cmd, c, j); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(out, "\nBase image %s ready in %s\n", image.SnapshotRef(), time.Since(start).Round(time.Second))
			return nil
		},
	}
	build.Flags().BoolVar(&local, "local", false, "build the image here from Debian rather than download the published one")
	build.Flags().BoolVar(&android, "android", false, "build in scrcpy, for watching an agent's Android emulator")
	// Codex is in every image now: the flag stays so older scripts still run.
	build.Flags().BoolVar(&codex, "codex", false, "build in the Codex CLI and its chat adapter")
	_ = build.Flags().MarkDeprecated("codex", "Codex is in every base image now")
	build.Flags().BoolVar(&withOpenCode, "opencode", false, "build in the OpenCode CLI, which is its own chat adapter")
	build.Flags().BoolVar(&devCaches, "dev-caches", false, "fill the Go, npm and Electron caches from AgentBox's own repository, for agents that work on AgentBox")
	build.Flags().BoolVar(&withIncus, "incus", false, "build in Incus, for a project whose agents run a real Incus daemon of their own")
	cmd.AddCommand(build)

	version := &cobra.Command{
		Use:   "version",
		Short: "Print the version of the base image this AgentBox builds",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), image.Version)
			return nil
		},
	}
	cmd.AddCommand(version)

	// What CI publishes (.github/workflows/published-image.yml). It runs here,
	// against the machine's own Incus, without the daemon.
	var commit string
	publish := &cobra.Command{
		Use:    "build-for-publishing <dir>",
		Short:  "Build the image AgentBox publishes into dir, with its SHA256SUMS and the sources of its packages",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			u, err := hostUser()
			if err != nil {
				return err
			}
			if err := image.CheckHost(u); err != nil {
				return err
			}
			return image.BuildForPublishing(cmd.Context(), incus.Client{}, u, args[0], commit, cmd.OutOrStdout())
		},
	}
	publish.Flags().StringVar(&commit, "commit", "", "the commit it is built from, for image.json")
	cmd.AddCommand(publish)
	// The Published image workflow, after build-for-publishing: the delta from
	// the image published before, as GitHub has it.
	cmd.AddCommand(&cobra.Command{
		Use:    "make-delta <dir> <previous-dir>",
		Short:  "Add to the image in dir a delta from the published image in previous-dir",
		Hidden: true,
		Args:   cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return image.MakeDelta(cmd.Context(), args[0], args[1], cmd.OutOrStdout())
		},
	})
	return cmd
}

// buildComponents works out which optional components the build will include,
// so the command can say so before it starts: the ones the flags name, and
// otherwise the ones this installation already chose. It is the same rule the
// daemon applies, and only what's printed depends on it.
func buildComponents(ctx context.Context, c *api.Client, req api.BuildImageRequest) (image.Components, error) {
	status, err := c.Setup(ctx)
	if err != nil {
		return image.Components{}, err
	}
	components := image.Components{
		Android:   status.Image.Components.Android,
		OpenCode:  status.Image.Components.OpenCode,
		DevCaches: status.Image.Components.DevCaches,
		Incus:     status.Image.Components.Incus,
	}
	if req.Android != nil {
		components.Android = *req.Android
	}
	if req.OpenCode != nil {
		components.OpenCode = *req.OpenCode
	}
	if req.DevCaches != nil {
		components.DevCaches = *req.DevCaches
	}
	if req.Incus != nil {
		components.Incus = *req.Incus
	}
	return components, nil
}

func newCreateCmd(a *app) *cobra.Command {
	var req api.CreateAgentRequest
	// Three settings a new agent can be given, or not. A flag left off has to
	// be told apart from one set to its zero value: "" is not "the model new
	// agents start on", and --autonomous=false is a real choice, so each is
	// read from the flag only when it was actually typed.
	var (
		autonomous, queue     bool
		model, effort, window string
		goal                  string
		goalChecks            []string
		goalBudget            int
		hookVars              []string
	)
	cmd := &cobra.Command{
		Use:   "create <project>",
		Short: "Create an agent: an isolated machine with its own worktree and branch",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req.Project = args[0]
			f := cmd.Flags()
			req.Autonomous = &autonomous
			if f.Changed("model") {
				req.Model = &model
			}
			if f.Changed("effort") {
				req.Effort = &effort
			}
			if f.Changed("context-window") {
				req.ContextWindow = &window
			}
			for _, kv := range hookVars {
				name, value, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("--hook-var %q: give it as name=value", kv)
				}
				if req.HookVars == nil {
					req.HookVars = map[string]string{}
				}
				req.HookVars[strings.TrimSpace(name)] = value
			}
			req.Goal = goalSpec(goal, goalChecks, goalBudget)
			if req.Goal == nil && (len(goalChecks) > 0 || goalBudget != 0) {
				return errors.New("--goal-check and --goal-budget go with --goal")
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if !f.Changed("ai") {
				// The project's tool, when it names one; Claude Code, as
				// always, when it doesn't. Never the chat's: that is the
				// chat's own.
				p, err := c.Project(cmd.Context(), req.Project)
				if err != nil {
					return err
				}
				req.AI = cmp.Or(p.AgentTool, "claude")
			}
			start := time.Now()
			j, err := c.CreateAgent(cmd.Context(), req)
			if err != nil {
				return err
			}
			if j.Notice != "" {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), j.Notice)
			}
			return finishAgentJob(cmd, c, j, start)
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Name, "name", "", "agent name (default: the next free agent-NN)")
	f.StringVar(&req.Title, "title", "", `a title shown next to the agent's name, like "Medication reminders"`)
	f.StringVar(&req.Branch, "branch", "", "its branch, after the project's prefix, in lowercase kebab-case like fix-login-redirect (default: made from --title, then the agent's name; a taken branch gets -2, -3…)")
	f.StringVar(&req.AI, "ai", "", "AI tool to start: claude, codex, opencode, cursor, gemini, copilot or none (default: the project's, then claude)")
	f.StringVar(&req.Interface, "interface", "", "how you use the AI tool: chat (the default: the app's Chat tab, or agentbox chat) or cli (its command line, in the terminal)")
	f.BoolVar(&autonomous, "autonomous", true, "start the AI tool without permission prompts (the agent's machine is the sandbox); --autonomous=false asks first")
	f.StringVar(&model, "model", "", "the model this agent runs on, as its tool names it: for Claude Code like opus, sonnet or haiku (default: the project's, then the model new agents start on in Settings, then opus)")
	f.StringVar(&window, "context-window", "", "this agent's context window, where its chat compacts: any window from "+state.FormatContextWindow(state.MinContextWindow)+" up to its model's whole window, like 200k or 1m (a longer one is refused); default: the window new agents start with in Settings, then the installation's compact window")
	f.StringVar(&effort, "effort", "", "how hard this agent thinks, as Claude Code names it, like xhigh or low (default: the effort new agents start on, then high)")
	f.IntVar(&req.Pull, "pull", 0, "the pull request it is for; one from a fork you haven't allowed gets it no secrets, connectors or GitHub access (agentbox forks)")
	f.StringVar(&req.From, "from", "", "branch or commit to start from (default: the branch checked out in the project)")
	f.StringVar(&req.Placement, "placement", "", "where its machine runs: local, or pool:<name>, a place the project may use (default: the project's default place, agentbox project places)")
	f.StringVar(&req.Machine, "machine", "", "run it on another of your computers the project may use, by its name (agentbox places)")
	cmd.MarkFlagsMutuallyExclusive("placement", "machine")
	f.StringVar(&req.ClaudeAccount, "claude-account", "", "a stored Claude Code account for this agent (default: the project's, then this machine's default)")
	f.StringVar(&req.CodexAccount, "codex-account", "", "with --ai codex, a stored Codex account for this agent (default: the project's, then this machine's default)")
	f.StringVar(&req.CursorAccount, "cursor-account", "", "with --ai cursor, a stored Cursor account for this agent (default: the project's, then this machine's default)")
	f.StringVar(&req.GeminiAccount, "gemini-account", "", "with --ai gemini, a stored Gemini CLI account for this agent (default: the project's, then this machine's default)")
	f.StringVar(&req.CopilotAccount, "copilot-account", "", "with --ai copilot, a stored GitHub Copilot CLI account for this agent (default: the project's, then this machine's default)")
	f.StringToStringVar(&req.OpenCodeAccounts, "opencode-account", nil, "with --ai opencode, a stored OpenCode account for a provider, as provider=account; repeat it for several (default: the project's, then each provider's default)")
	f.StringVar(&req.GitHubAccount, "github-account", "", "a stored GitHub account for this agent (default: the project's, then this machine's default, then none)")
	f.BoolVar(&queue, "queue", false, "accepted and ignored: an agent queues by itself when its project runs as many as it may")
	f.BoolVar(&req.IgnoreOverlap, "ignore-overlap", false, "start it even if files its task names are being changed by a running agent, rather than queue it behind that agent")
	f.StringVar(&req.Size, "size", "", "accepted and ignored: the VM's memory pressure, not a size, decides when an agent's tests and builds run")
	_ = f.MarkHidden("queue")
	_ = f.MarkHidden("size")
	f.StringVar(&req.Task, "task", "", "its first message, sent once it's ready: what to do")
	f.StringVar(&goal, "goal", "", "what done looks like; after each turn AgentBox runs the --goal-check checks and sends the agent back until they pass")
	f.StringArrayVar(&goalChecks, "goal-check", nil, "with --goal: a shell command that must exit 0 in its worktree; repeat it for several")
	f.IntVar(&goalBudget, "goal-budget", 0, "with --goal: the most times the agent is sent back (default 10)")
	f.StringArrayVar(&hookVars, "hook-var", nil, "a variable for the project's lifecycle hooks, as name=value, which they read as {{vars.<name>}}; repeat it for several")
	f.BoolVar(&req.NoEnv, "no-env", false, "don't give it any of the project's gitignored files (.env and what .worktreeinclude adds)")
	f.BoolVar(&req.Clean, "clean", false, "start from the base image even if the project has a saved base")
	f.BoolVar(&req.CatchUp, "catch-up", false, "bring the machine up to the current base image's packages and agent tools before its task: how a project base is refreshed")
	return cmd
}

// finishAgentJob waits for a job that makes an agent, then describes the agent.
// One made on another computer is that computer's job, which says how it goes in
// the project's chat.
func finishAgentJob(cmd *cobra.Command, c *api.Client, j api.Job, start time.Time) error {
	if j.Machine != "" {
		where := fmt.Sprintf("Creating it on %s (job %s there).", j.Machine, j.ID)
		if j.Done() {
			where = "Creating it. " + strings.TrimSpace(j.Notice) // the project's default place
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s The project's chat hears how it goes.\n", where)
		return nil
	}
	j, err := waitJob(cmd, c, j)
	if err != nil {
		return err
	}
	var ag api.Agent
	if err := json.Unmarshal(j.Result, &ag); err != nil {
		return fmt.Errorf("reading the job result: %w", err)
	}
	printAgent(cmd, ag, time.Since(start))
	return nil
}

func printAgent(cmd *cobra.Command, ag api.Agent, took time.Duration) {
	out := cmd.OutOrStdout()
	if ag.State == state.AgentQueued {
		_, _ = fmt.Fprintf(out, "\nAgent %s queued, #%d in line: %s.\nIt starts by itself when there is room; agentbox start %s starts it now.\n", ag.Ref, ag.QueuePosition, ag.Waiting, ag.Ref)
		return
	}
	_, _ = fmt.Fprintf(out, "\nAgent %s ready in %s\n\n", ag.Ref, took.Round(100*time.Millisecond))
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if ag.Title != "" {
		_, _ = fmt.Fprintf(w, "  title\t%s\n", ag.Title)
	}
	_, _ = fmt.Fprintf(w, "  ai\t%s\n", describeAI(ag.AI, ag.Autonomous))
	if ag.AI != "none" {
		_, _ = fmt.Fprintf(w, "  interface\t%s\n", ag.Interface)
	}
	if ag.ClaudeAccount != "" {
		_, _ = fmt.Fprintf(w, "  account\t%s (Claude Code)\n", ag.ClaudeAccount)
	}
	if account := cmp.Or(ag.CodexAccount, ag.CursorAccount, ag.GeminiAccount, ag.CopilotAccount, describeAccountMap(ag.OpenCodeAccounts)); account != "" {
		_, _ = fmt.Fprintf(w, "  account\t%s (%s)\n", account, describeAI(ag.AI, true))
	}
	if ag.GitHubAccount != "" {
		_, _ = fmt.Fprintf(w, "  account\t%s (GitHub)\n", ag.GitHubAccount)
	}
	if name, err := pool.ParsePlacement(ag.Placement); err == nil && name != "" {
		_, _ = fmt.Fprintf(w, "  machine\ta runner pod of the pool %s\n", name)
	} else {
		_, _ = fmt.Fprintf(w, "  machine\tcopy of %s\n", ag.Source)
	}
	_, _ = fmt.Fprintf(w, "  branch\t%s (from %s)\n", ag.Branch, ag.BaseRef)
	_, _ = fmt.Fprintf(w, "  worktree\t%s\n", ag.Worktree)
	if ag.IP != "" {
		_, _ = fmt.Fprintf(w, "  ip\t%s\n", ag.IP)
	}
	_ = w.Flush()
	if ag.Interface == "chat" {
		_, _ = fmt.Fprintf(out, "\nChat with it in the app, or: agentbox chat %s \"<message>\"", ag.Ref)
	}
	_, _ = fmt.Fprintf(out, "\nAttach with: agentbox shell %s\n", ag.Ref)
}

func newListCmd(a *app) *cobra.Command {
	var (
		archived bool
		past     pastFlags
	)
	cmd := &cobra.Command{
		Use:     "list [project]",
		Aliases: []string{"ls"},
		Short:   "List agents (--archived: past agents, whose machine was removed)",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project := firstArg(args)
			if archived {
				return listPast(cmd, a, project, past)
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			agents, err := c.Agents(cmd.Context(), project)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(agents) == 0 {
				_, _ = fmt.Fprintln(out, "No agents. Create one with: agentbox create <project>")
				return nil
			}
			w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
			// TITLE comes last: it can contain spaces, and scripts read the columns before it.
			_, _ = fmt.Fprintln(w, "AGENT\tAI\tSTATE\tBRANCH\tIP\tCREATED\tGOAL\tTITLE")
			var goals []string
			for _, ag := range agents {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					ag.Ref, describeAI(ag.AI, ag.Autonomous), machineState(ag), ag.Branch, orDash(ag.IP), ago(ag.CreatedAt), goalColumn(ag.Goal), orDash(ag.Title))
				if g := ag.Goal; g != nil && g.Status != api.GoalCleared {
					goals = append(goals, fmt.Sprintf("  %s: %s", ag.Ref, g.Objective))
				}
			}
			if err := w.Flush(); err != nil {
				return err
			}
			if len(goals) > 0 {
				_, _ = fmt.Fprintf(out, "\nGoals (agentbox goal <project/agent> for the checks):\n%s\n", strings.Join(goals, "\n"))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&archived, "archived", false, "list past agents instead, as agentbox past list does")
	past.add(cmd)
	return cmd
}

func newTitleCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "title <project/agent> <title>",
		Short: `Set the title shown next to an agent's name ("" clears it)`,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			ag, err := c.UpdateAgent(cmd.Context(), args[0], api.UpdateAgentRequest{Title: &args[1]})
			if err != nil {
				return err
			}
			if ag.Title == "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Cleared the title of %s\n", ag.Ref)
			} else {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s is titled %q\n", ag.Ref, ag.Title)
			}
			return nil
		},
	}
}

func newShellCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "shell <project/agent>",
		Short: "Attach to the agent's terminal (tmux: window 0 is a shell, window 1 the AI tool's command line unless it uses the chat; detach with Ctrl-b d)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			ag, err := c.AgentAction(cmd.Context(), args[0], "session")
			if err != nil {
				return err
			}
			var argv []string
			if onPool(ag) {
				// Its machine is a runner pod: the daemon's runtime knows
				// its placement and reaches it through the hub.
				if argv, err = c.TerminalCommand(cmd.Context(), args[0], "", true); err != nil {
					return err
				}
			} else {
				u, err := hostUser()
				if err != nil {
					return err
				}
				argv = agent.ShellCommand(incus.Client{}.Path(), ag.Instance, u.Name, ag.Worktree)
			}
			bin, err := exec.LookPath(argv[0])
			if err != nil {
				return err
			}
			return syscall.Exec(bin, argv, os.Environ())
		},
	}
}

func newExecCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "exec <project/agent> -- <command>...",
		Short: "Run a command in the agent's worktree (login shell, as your user)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			command, err := commandLine(args[1:])
			if err != nil {
				return err
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			ag, err := c.Agent(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if ag.State != "running" {
				return notRunning(ag)
			}
			var run *exec.Cmd
			if onPool(ag) {
				// Its machine is a runner pod, which the daemon's runtime
				// reaches through the hub; with a terminal here, as Incus
				// decides below, the command gets one there.
				tty := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
				argv, err := c.TerminalCommand(cmd.Context(), args[0], command, tty)
				if err != nil {
					return err
				}
				run = exec.CommandContext(cmd.Context(), argv[0], argv[1:]...)
			} else {
				u, err := hostUser()
				if err != nil {
					return err
				}
				// The incus command, not the API: with a terminal on stdin it
				// gives the command one too, as ssh does.
				run = incus.Client{}.UserCommand(cmd.Context(), ag.Instance, u.Name, agent.ExecCommand(ag.Worktree, command))
			}
			run.Stdin, run.Stdout, run.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
			err = run.Run()
			if code, ok := incus.ExitCode(err); ok {
				return exitCodeError(code)
			}
			return err
		},
	}
	cmd.Flags().SetInterspersed(false)
	return cmd
}

// onPool is whether ag's machine is on a pool rather than this machine's Incus.
func onPool(ag api.Agent) bool {
	name, err := pool.ParsePlacement(ag.Placement)
	return err == nil && name != ""
}

// commandLine joins the words after the agent into one shell command, as ssh
// does. Flag parsing stops at the agent, so a "--" separator arrives as a word.
func commandLine(words []string) (string, error) {
	if len(words) > 0 && words[0] == "--" {
		words = words[1:]
	}
	if len(words) == 0 {
		return "", errors.New("missing command: agentbox exec <project/agent> -- <command>")
	}
	return strings.Join(words, " "), nil
}

func notRunning(ag api.Agent) error {
	if ag.State == "paused" {
		return fmt.Errorf("%s is paused: run agentbox resume %s", ag.Ref, ag.Ref)
	}
	return fmt.Errorf("%s is %s: run agentbox start %s", ag.Ref, ag.State, ag.Ref)
}

// newActionCmd builds start, stop, pause and resume.
func newActionCmd(a *app, action, short, done string) *cobra.Command {
	var all, now bool
	cmd := &cobra.Command{
		Use:   action + " <project/agent>",
		Short: short,
		Args: func(cmd *cobra.Command, args []string) error {
			if all {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			if all {
				return stopAll(cmd, c)
			}
			ag, err := c.AgentAction(cmd.Context(), args[0], action)
			if err != nil {
				return err
			}
			msg := done + " " + ag.Ref
			if action == "start" && ag.IP != "" { // a pool's machine has none
				msg += " (ip " + ag.IP + ")"
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), msg)
			return nil
		},
	}
	if action == "stop" {
		cmd.Use = "stop <project/agent> | --all"
		cmd.Flags().BoolVar(&all, "all", false, "stop every running or paused agent of every project")
	}
	if action == "start" {
		// Accepted for scripts that still pass it: starting a queued agent
		// always starts it now.
		cmd.Flags().BoolVar(&now, "now", false, "accepted and ignored: start always starts a queued agent now")
		_ = cmd.Flags().MarkHidden("now")
	}
	return cmd
}

// stopAll is `agentbox stop --all`: the app's "Free resources", followed as
// a job, then what it freed.
func stopAll(cmd *cobra.Command, c *api.Client) error {
	j, err := c.StopAgents(cmd.Context(), api.StopAgentsRequest{})
	if err != nil {
		return err
	}
	final, err := waitJob(cmd, c, j)
	if err != nil {
		return err
	}
	var result api.StopAgentsResult
	if err := json.Unmarshal(final.Result, &result); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if len(result.Stopped) == 0 && len(result.Failed) == 0 {
		_, _ = fmt.Fprintln(out, "No agent was running.")
		return nil
	}
	_, _ = fmt.Fprintf(out, "Stopped %d, freeing %s of memory and %.1f cores\n", len(result.Stopped), humanBytes(result.FreedMemory), result.FreedCPU/100)
	for _, f := range result.Failed {
		_, _ = fmt.Fprintf(out, "Couldn't stop %s: %s\n", f.Ref, f.Error)
	}
	if len(result.Failed) > 0 {
		return exitCodeError(1)
	}
	return nil
}

func newDestroyCmd(a *app) *cobra.Command {
	var force, deleteBranch, deleteMedia bool
	cmd := &cobra.Command{
		Use: "destroy <project/agent>",
		Short: "Delete an agent's machine, snapshots and worktree (its branch stays if it has commits " +
			"that aren't merged or pushed, and its media for the media retention, unless --delete-branch or --delete-media)",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			ag, err := c.Agent(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := c.DestroyAgent(cmd.Context(), args[0], force, deleteBranch, deleteMedia); err != nil {
				return err
			}
			msg := "Destroyed " + ag.Ref
			var kept []string
			if !deleteBranch {
				kept = append(kept, "branch "+ag.Branch+" unless it was merged or pushed")
			}
			if !deleteMedia {
				kept = append(kept, "its media")
			}
			if len(kept) > 0 {
				msg += fmt.Sprintf(" (%s kept)", strings.Join(kept, ", "))
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), msg)
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "discard uncommitted changes")
	cmd.Flags().BoolVar(&deleteBranch, "delete-branch", false, "also delete the agent's branch, even with commits that aren't merged or pushed")
	cmd.Flags().BoolVar(&deleteMedia, "delete-media", false, "also delete its media, instead of keeping it in the project's media view")
	return cmd
}

func newDiffCmd(a *app) *cobra.Command {
	var stat bool
	cmd := &cobra.Command{
		Use:   "diff <project/agent>",
		Short: "Show what the agent changed since it was created (commits, uncommitted and untracked files)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			diff, err := c.Diff(cmd.Context(), args[0], stat)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprint(cmd.OutOrStdout(), diff)
			return nil
		},
	}
	cmd.Flags().BoolVar(&stat, "stat", false, "show a summary instead of the full diff")
	return cmd
}

func newMergeCmd(a *app) *cobra.Command {
	var message string
	cmd := &cobra.Command{
		Use:   "merge <project/agent>",
		Short: "Merge the agent's branch into the branch it started from, on this machine",
		Long: `Merge the agent's branch into the branch it started from (its parent's, for
a stacked agent; the project's checked-out branch otherwise), here, with no
remote involved: how a project with nowhere to push lands an agent's work.

Only what the agent committed is merged, so an agent with uncommitted changes
is refused. A merge that conflicts changes nothing and names the files: have
the agent merge the base into its branch and resolve them, then merge again.
Where the branch is checked out, its files move with it, so that checkout
mustn't have uncommitted changes to tracked files.`,
		Example: `  agentbox merge my-app/agent-03`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			m, err := c.MergeAgent(cmd.Context(), args[0], api.MergeAgentRequest{Message: message})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			switch {
			case m.UpToDate:
				_, _ = fmt.Fprintf(out, "%s is already in %s: nothing to merge\n", m.Branch, m.Into)
			case m.FastForward:
				_, _ = fmt.Fprintf(out, "Merged %s into %s (fast-forward to %s)\n", m.Branch, m.Into, shortSHA(m.Commit))
			default:
				_, _ = fmt.Fprintf(out, "Merged %s into %s (merge commit %s)\n", m.Branch, m.Into, shortSHA(m.Commit))
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&message, "message", "m", "", "the merge commit's message, when one is needed")
	return cmd
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func newPathCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "path <project/agent>",
		Short: "Print the agent's worktree path, as its machine sees it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			ag, err := c.Agent(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), ag.Worktree)
			return nil
		},
	}
}

func describeAI(ai string, autonomous bool) string {
	if autonomous {
		return ai + " (autonomous)"
	}
	return ai
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func ago(t time.Time) string {
	switch d := time.Since(t); {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
