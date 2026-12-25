// Package agent creates and manages agents. An agent is an Incus instance
// copied from a base, plus a git worktree on its own branch. The worktree and
// the repository's .git directory are mounted into the instance at their host
// paths.
package agent

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/agentrt"
	"agentbox/internal/android"
	"agentbox/internal/api"
	"agentbox/internal/brief"
	"agentbox/internal/credentials"
	"agentbox/internal/github"
	"agentbox/internal/gitrepo"
	"agentbox/internal/hostos"
	"agentbox/internal/image"
	"agentbox/internal/incus"
	"agentbox/internal/iossim"
	"agentbox/internal/naming"
	"agentbox/internal/nodemods"
	"agentbox/internal/notes"
	"agentbox/internal/opencode"
	"agentbox/internal/paths"
	"agentbox/internal/pool"
	"agentbox/internal/runnerapi"
	"agentbox/internal/secrets"
	"agentbox/internal/state"
)

const (
	// MaxNameLen keeps ab-<project>-<agent> within Incus' 63-character limit.
	MaxNameLen   = 24
	session      = "main"
	readyTimeout = 2 * time.Minute
)

// Tool is an AI command line an agent starts in tmux window 1.
type Tool struct {
	Command    string
	Autonomous string // used with --autonomous, where the agent's machine is the sandbox
}

var Tools = map[string]Tool{
	"claude": {Command: "claude", Autonomous: "claude --dangerously-skip-permissions"},
	"codex":  {Command: "codex", Autonomous: "codex --dangerously-bypass-approvals-and-sandbox"},
	// OpenCode's terminal interface is its TUI, and --auto is its own way of
	// saying "the machine is the sandbox": it approves everything that isn't
	// explicitly denied, which is what an autonomous agent needs.
	"opencode": {Command: "opencode", Autonomous: "opencode --auto"},
	// Cursor runs through its SDK, which has no command line, so a Cursor
	// agent has only the chat (interfaceFor).
	"cursor": {},
	// Gemini CLI's terminal interface is its TUI, and --yolo approves every
	// tool call, which an autonomous agent's machine-as-sandbox allows.
	"gemini": {Command: "gemini", Autonomous: "gemini --yolo"},
	// Copilot's terminal interface is its TUI; --yolo allows every tool, path
	// and URL, and autopilot keeps it going without asking.
	"copilot": {Command: "copilot " + strings.Join(copilotFlags, " "), Autonomous: "copilot " + strings.Join(copilotFlags, " ") + " --yolo --autopilot"},
	"none":    {},
}

// claudeChatDefaults are the chat settings a new Claude Code agent starts
// with. Each is resolved on its own — what was chosen for this agent, then the
// project's own choice where it has one, then the installation's setting, then
// AgentBox's own default — rather than one choice deciding both: picking a
// model for an agent shouldn't quietly reset how hard it thinks. Applied once,
// at creation, so agents made before a default changed don't move out from
// under whatever they already have.
//
// Only the model has a project step. A project on state.AgentModelAuto names no
// model at all — its chat chooses one per agent, and an agent it chose nothing
// for lands on the installation's setting, exactly as it would in a project
// that asks for nothing (see Project.DirectAgentModel).
//
// "model" is the one setting wanted() lets through even when this exact value
// isn't among the account's own choices, because the adapter resolves it
// itself (a stored "opus[1m]" from before D91 still resolves to the account's
// Opus 5, and the context window is now a choice of its own). A model that the adapter then refuses outright is reported in the chat
// rather than swallowed. Every other id or value going away falls back to the
// tool's own default instead of failing, which is why an effort is checked
// here, at creation, where saying no is still visible (see ChatChoices).
func (m *Manager) claudeChatDefaults(ctx context.Context, p state.Project, model, effort, window *string) (map[string]string, error) {
	projectModel, projectEffort, projectWindow, projectMode := p.AgentDefaults("claude")
	chosenModel, err := m.chosenSetting(ctx, model, projectModel, state.SettingDefaultClaudeModel, state.DefaultClaudeModel)
	if err != nil {
		return nil, err
	}
	chosenEffort, err := m.chosenSetting(ctx, effort, projectEffort, state.SettingDefaultClaudeEffort, state.DefaultClaudeEffort)
	if err != nil {
		return nil, err
	}
	options := map[string]string{"model": chosenModel, "effort": chosenEffort}
	setModeKind(options, projectMode)
	w, err := m.Store.ClaudeWindows(ctx)
	if err != nil {
		return nil, err
	}
	installation, err := m.Store.ClaudeCompactWindow(ctx)
	if err != nil {
		return nil, err
	}
	if window != nil {
		// The context window (D91) is checked against the model it will run
		// on, so "1m" for Haiku is refused here rather than ignored later.
		chosen, err := w.ContextWindowChoice(w.NormalizeClaudeModel(chosenModel), *window, installation)
		if err != nil {
			return nil, err
		}
		options[state.ChatOptionContextWindow] = chosen
		return options, nil
	}
	// Nobody chose for this agent: the window new agents start with in
	// Settings, where "" is the installation's compact window. It was checked
	// against the agents' default model when it was set, but this agent may
	// run on another — the project's, or one the lead picked — and a model
	// without that window gets the compact window instead of a refusal, since
	// nobody asked for this one.
	// The project's window comes first, read the same forgiving way.
	def := projectWindow
	if def == "" {
		if def, err = m.Store.Setting(ctx, state.SettingDefaultAgentContextWindow); err != nil {
			return nil, err
		}
	}
	if def != "" {
		if chosen, err := w.ContextWindowChoice(w.NormalizeClaudeModel(chosenModel), def, installation); err == nil {
			options[state.ChatOptionContextWindow] = chosen
		}
	}
	return options, nil
}

// chosenSetting resolves one chat setting: the choice made for this agent, or
// the project's, or the installation's setting, or AgentBox's own default.
// explicit is a pointer so that "nobody chose" can be told apart from a value —
// the settings key itself uses "" to mean "back to AgentBox's default", and
// letting a request mean that too would turn an empty, mistyped choice into a
// silent fallback, which is the failure this whole area exists to avoid.
// ChatChoices rejects an explicit empty value before it reaches here. project is
// "" for a setting no project can hold, and for a project that holds none.
func (m *Manager) chosenSetting(ctx context.Context, explicit *string, project, key, builtin string) (string, error) {
	if explicit != nil {
		return strings.TrimSpace(*explicit), nil
	}
	if project != "" {
		return project, nil
	}
	value, err := m.Store.Setting(ctx, key)
	if err != nil {
		return "", err
	}
	if value == "" {
		return builtin, nil
	}
	return value, nil
}

// ChatChoices checks a model and an effort chosen for one agent, before
// anything is built. It validates as much as can honestly be known here and no
// more:
//
//   - Each tool takes its own names, checked below as far as each allows. A
//     shell-only agent has no chat options to seed, so asking for a model
//     there is refused instead of stored somewhere nothing will read it.
//   - An empty choice is refused. Leaving the field out is how you ask for the
//     installation's setting; sending "" is a mistake worth seeing.
//   - The model is not checked against the account's menu. The adapter
//     resolves a preference itself, so a literal check would reject exactly
//     the aliases that do work — "opus[1m]" on an account listing only "opus"
//     (D45). A model the adapter
//     really refuses fails loudly in the chat, where the account's own answer
//     is the one being reported.
//   - The effort is checked against the menu Claude Code last advertised,
//     because that option is a closed list: probed live, "ultra" and "EXTREME"
//     are refused outright, with no alias resolution to rescue them, and
//     wanted() then drops an unoffered value in silence. The menu is only ever
//     one that really arrived over ACP. Two honest limits: a model can offer
//     no effort levels at all (Haiku 4.5 sent none; Haiku 5.5 on adapter 0.88.0
//     offers the whole list), so this says
//     the level is one Claude Code names, not that this agent will have it;
//     and an installation whose chat has never started has no menu to check
//     against, so nothing is rejected there.
func (m *Manager) ChatChoices(ctx context.Context, ai string, model, effort *string) error {
	if model == nil && effort == nil {
		return nil
	}
	if ai == "none" {
		return errors.New("an agent with no AI tool has no model or effort to run on: leave them out")
	}
	if ai == "opencode" {
		// OpenCode has a model and no effort. Its models are provider/model
		// ids and, like Claude Code's, they aren't checked here: what a login
		// can run is OpenCode's answer, given when the session starts, and a
		// model it refuses is reported in the chat rather than swallowed.
		if effort != nil {
			return errors.New("the effort is a Claude Code setting, and OpenCode agents have none: leave it out")
		}
		if strings.TrimSpace(*model) == "" {
			return errors.New("an empty model isn't a choice: leave it out to let OpenCode use the model its own configuration names")
		}
		return nil
	}
	if ai == "cursor" || ai == "copilot" {
		// Cursor and Copilot have models and, for some of them, effort
		// levels (Copilot's reasoning effort), both their
		// own names. Neither is checked against a menu here: which models an
		// account can run is Cursor's answer, and a model's levels differ from
		// one model to the next, so the adapter falls back to the model's own
		// default for a level it doesn't have and the chat shows what it runs.
		for name, chosen := range map[string]*string{"model": model, "effort": effort} {
			if chosen != nil && strings.TrimSpace(*chosen) == "" {
				return fmt.Errorf("an empty %s isn't a choice: leave it out to use the %s %s agents start on", name, name, ChatAdapters[ai].Tool)
			}
		}
		return nil
	}
	if ai == "codex" {
		// Codex has models and reasoning efforts, both its own names
		// (codex-acp's "model" and "reasoning_effort" options). The model
		// isn't checked against a menu, as for the other tools: which models
		// a login can run is Codex's answer. A level is checked against the
		// model's own when Codex's catalog names them both, since codex-acp
		// drops a level its model lacks without a word.
		for name, chosen := range map[string]*string{"model": model, "effort": effort} {
			if chosen != nil && strings.TrimSpace(*chosen) == "" {
				return fmt.Errorf("an empty %s isn't a choice: leave it out to use the %s Codex agents start on", name, name)
			}
		}
		if model == nil || effort == nil {
			return nil
		}
		menu, err := m.Store.Setting(ctx, state.SettingCodexModelChoices)
		if err != nil {
			return err
		}
		return codexEffortOffered(menu, strings.TrimSpace(*model), strings.TrimSpace(*effort))
	}
	if ai == "gemini" {
		// Gemini CLI has a model and no effort: its ACP mode offers no
		// thinking setting. Its models aren't checked here either: the
		// menu is the one its session names, which depends on the login.
		if effort != nil {
			return errors.New("the effort is a Claude Code and Cursor setting, and Gemini CLI agents have none: leave it out")
		}
		if model != nil && strings.TrimSpace(*model) == "" {
			return errors.New("an empty model isn't a choice: leave it out to use the model Gemini CLI agents start on")
		}
		return nil
	}
	if ai != "claude" {
		return fmt.Errorf("unknown AI tool %q: it has no model or effort to choose", ai)
	}
	for name, chosen := range map[string]*string{"model": model, "effort": effort} {
		if chosen != nil && strings.TrimSpace(*chosen) == "" {
			return fmt.Errorf("an empty %s isn't a choice: leave it out to use the %s new agents start on", name, name)
		}
	}
	if effort == nil {
		return nil
	}
	raw, err := m.Store.Setting(ctx, state.SettingClaudeEffortChoices)
	if err != nil {
		return err
	}
	offered := state.ChoiceValues(raw)
	if want := strings.TrimSpace(*effort); len(offered) > 0 && !slices.Contains(offered, want) {
		return fmt.Errorf("this agent's Claude Code doesn't offer the effort %q: it offers %s", want, strings.Join(offered, ", "))
	}
	return nil
}

type Manager struct {
	Store *state.Store
	// Runtime runs the agents' machines: agentrt.Incus, or agentrt.Placed
	// with Pools as its Remote when agents can be placed on pools.
	Runtime agentrt.Runtime
	// Pools are the machines of agents placed on pools (pool.go); nil where
	// agents can't be.
	Pools *pool.Runtime
	// PoolRemote, when set, is where a pool agent's runner clones repo from
	// instead of GitHub: for tests.
	PoolRemote func(repo github.Repo) string
	// PoolOnly, when set, is the one pool every agent runs on: this is an
	// AgentBox server's daemon, which has no Incus, and refuses to make or
	// move a machine anywhere else (daemon.Config.PoolOnly).
	PoolOnly string
	// LeadSandbox, when set, is where what a lead controls runs
	// (daemon.Config.LeadSandbox, LeadCommand), through Binary.
	LeadSandbox string
	Paths       paths.Paths
	Creds       credentials.Store
	// LearnGitHubIdentity asks GitHub, in the background, who an account is,
	// for GitIdentity: called when it isn't known yet. nil asks nobody.
	LearnGitHubIdentity func(account string)
	// Secrets are the keys and tokens the user hands to agents, delivered as a
	// file inside each one (secrets.go).
	Secrets secrets.Store
	User    image.User
	Log     io.Writer // progress messages; may be nil

	// Admit, when set, is asked before an agent's machine boots, and returns
	// once it may: the daemon's admission (daemon/admission.go), which
	// boots machines asked for at once a few seconds apart, and none while
	// the user's computer is under its hard floor.
	Admit func(ctx context.Context, a state.Agent) error

	// AgentSocket, when set, returns the host path of an agent's in-agent API
	// socket; the agent reaches it at api.InAgentSocket.
	AgentSocket func(instance string) string
	// SecretProxySocket, when set, returns the host path of the socket the
	// daemon's secret proxy answers an agent on (internal/secretproxy); the
	// agent reaches it at secretproxy.Addr:443. SecretProxyCA is the proxy's
	// CA certificate, put in the agent's trust store.
	SecretProxySocket func(instance string) string
	SecretProxyCA     []byte
	// Binary, when set, is copied into agents as /usr/local/bin/agentbox.
	Binary string
	// BrowserSocket, when set, returns the host path where an agent's service
	// (one of HostServices) is reachable.
	BrowserSocket func(instance, service string) string
	// AndroidSDK, when set, finds the host's Android SDK, for agents' emulators.
	AndroidSDK func() (android.SDK, error)
	// IOSScreenshot, when set, takes a PNG of the agent's iOS Simulator, on
	// the Mac (the daemon's, internal/iossim).
	IOSScreenshot func(ctx context.Context, a state.Agent) ([]byte, error)
	// LeadSocketPath, when set, returns the socket a project's chat reaches
	// AgentBox through. Its tools are registered against it.
	LeadSocketPath func(project, session string) string
	// LeadQuiet, when set, is whether a project's lead gets a quiet lead's
	// brief and its message_user tool (leadquiet.go): what its running session
	// was started with, so neither changes under it.
	LeadQuiet func(a state.Agent) bool
	// DesktopTheme, when set, is the palette each agent's desktop is painted
	// in — the host's Omarchy theme, when AgentBox is following one. Unset is
	// BrandDesktopTheme, which is what the command-line tool gets.
	DesktopTheme func() DesktopTheme
	// ImageCacheSocket, when set, returns the daemon's shared image cache
	// socket, or "" while the cache is off (imagecache.go).
	ImageCacheSocket func(ctx context.Context) string
	// PackageCacheDir, when set, returns the directory of the package caches
	// agents share, or "" while they're off (pkgcache.go).
	PackageCacheDir func(ctx context.Context) string
	// NodeModules, when set, is the VM's store of agents' node_modules and of
	// their snapshots (nodemodules.go), and NodeModulesOn says whether the
	// agent whose worktree that is gets its node_modules there: only a
	// worktree in a folder the VM shares, since the VM's own disk is where
	// any other one already is.
	NodeModules   *nodemods.Store
	NodeModulesOn func(ctx context.Context, worktree string) bool
	// WorktreeTrashed, when set, is told a destroyed agent's worktree was
	// moved into Paths.WorktreeTrash, for EmptyWorktreeTrash to delete. Unset,
	// a destroy deletes the worktree itself.
	WorktreeTrashed func()
	// ShareRoom, when set, waits for the shared home to have room for a
	// worktree to be made or removed: on a Linux host, virtiofsd holds a file
	// for every inode the VM has looked at, and walking a worktree's
	// node_modules looks at a great many (internal/daemon/share.go).
	ShareRoom func(ctx context.Context, what string)
	// ShareBusy, when set, says whether the shared home is that short of
	// files now: what only measures worktrees skips them then.
	ShareBusy func() bool

	// ghReleases, when set, is where the lead's GitHub CLI is downloaded from
	// instead of GitHub's releases (hostgh.go). Tests point it at a server.
	ghReleases string
	// nodeDist, when set, is where the lead's Node is downloaded from
	// instead of nodejs.org/dist, for tests.
	nodeDist string
	// claudeInstaller, when set, is Claude Code's installer script instead
	// of claude.ai's, for tests.
	claudeInstaller string

	// RecheckAgentAPI runs Start's background recheck of a freshly booted
	// agent's in-agent API socket (goRecheckAgentAPI); nil, the default, runs
	// it in its own goroutine. Tests replace it to run inline, so they don't
	// race the assertions that follow against the goroutine.
	RecheckAgentAPI func(func())
}

func InstanceName(project, agent string) string { return "ab-" + project + "-" + agent }

// ParseRef splits "<project>/<agent>".
func ParseRef(ref string) (project, agent string, err error) {
	// At the last "/": an agent's name never has one, and what a project is
	// called, which a ref may name it by, can.
	i := strings.LastIndex(ref, "/")
	if i < 0 {
		return "", "", fmt.Errorf("invalid agent %q: use <project>/<agent>, like pawly/agent-01", ref)
	}
	project, agent = ref[:i], ref[i+1:]
	if project == "" || agent == "" {
		return "", "", fmt.Errorf("invalid agent %q: use <project>/<agent>, like pawly/agent-01", ref)
	}
	return project, agent, nil
}

func (m *Manager) Get(ctx context.Context, ref string) (state.Agent, error) {
	project, name, err := ParseRef(ref)
	if err != nil {
		return state.Agent{}, err
	}
	return m.Store.Agent(ctx, project, name)
}

type CreateOptions struct {
	Name  string // default: the next free agent-NN
	Title string // what the user calls the agent, shown next to its name
	// Branch is the slug its branch is named with, after the project's
	// prefix, like "fix-login-redirect". Empty makes one from Title, then
	// Task, then the agent's name. Either way a taken branch gets -2, -3….
	Branch     string
	AI         string // claude, codex, opencode, cursor or none
	Interface  string // chat (the default) or cli
	Autonomous bool
	// Model and Effort are the Claude Code chat settings chosen for this one
	// agent. nil is "nobody chose", which falls back to the installation's
	// setting and then to AgentBox's own default, per field. For AI "claude",
	// and for "cursor" in Cursor's own names; see ChatChoices.
	Model  *string
	Effort *string
	// ContextWindow is where this agent's chat compacts, like "200k" or "1m",
	// checked against its model (D91). nil is the installation's compact
	// window. Only for AI "claude".
	ContextWindow *string
	From          string // default: the branch checked out in the project
	// StartAt, when set, is the commit or ref the new branch starts at,
	// rather than From's tip: continuing a past agent starts at its branch,
	// while From stays the branch its work goes back to.
	StartAt string
	// Placement is where the machine runs: local, pool:<name>, or empty for the project's.
	Placement string
	// ClaudeAccount picks a stored Claude Code account for this agent;
	// empty means the project's account, then the machine's default.
	ClaudeAccount string
	// CodexAccount, OpenCodeAccounts (provider → account), CursorAccount,
	// GeminiAccount and CopilotAccount do the same for the other tools; each
	// only applies to an agent that runs its tool.
	CodexAccount     string
	OpenCodeAccounts state.AccountMap
	CursorAccount    string
	GeminiAccount    string
	CopilotAccount   string
	// GitHubAccount picks a stored GitHub account for this agent; empty means
	// the project's account, then the machine's default, then none.
	GitHubAccount string
	CopyEnv       bool // copy gitignored env files from the project
	Clean         bool // start from the base image even if the project has a saved base
	// FinishNotice is this agent's own choice of what it does to its
	// project's chat when it genuinely finishes: state.FinishNoticesChat,
	// state.FinishNoticesOff, or "" to leave it unsaid. It only matters when
	// the project's own FinishNotices is state.FinishNoticesLead.
	// LeadSession is the session of the project's chat that asked for the
	// agent, whose notices it goes to; "" is Main, as for the user's own.
	LeadSession  string
	FinishNotice string
	// Connectors limits which of the project's connectors the agent is
	// given, by name: nil for every one, empty for none. Each must be one
	// of the project's.
	Connectors []string
	// HookVars are kept on the agent for its lifecycle hooks' templates,
	// as {{vars.<name>}}.
	HookVars map[string]string
	// Task is what the agent is about to be asked to do. It is not sent here
	// — the daemon sends it as the agent's first message, and keeps it until
	// then through Added — it only seeds the "What the project knows" section
	// of the brief, so an agent about to work on OAuth starts with what the
	// project learned about OAuth (D75). Every brief written afterwards
	// recovers it from the agent_created event instead.
	Task string
	// Queued makes the agent Name, which waited in its project's queue
	// (Enqueue), rather than a new one: it keeps the name, title and branch
	// it was queued with. The daemon starts them in order as running agents
	// finish (package daemon, queue.go).
	Queued bool
	// BeforeCreate runs once the agent's name and branch are chosen and
	// before anything is made for it: the project's before_create hooks
	// (internal/daemon/hooks.go). An error refuses the create.
	BeforeCreate func(context.Context, state.Agent) error
	// Added, when set, is called once the agent's row is added, before its
	// worktree or machine is made, with the agent as it was added; an error
	// fails the create. The daemon keeps the agent's task there
	// (state.AgentTask), so a create that AgentBox's stop cuts short — the
	// daemon killed, the VM going down — still has it to send.
	Added func(ctx context.Context, a state.Agent) error
	// AwaitImage, when set, lets an agent made from the base image be
	// created while the image isn't ready yet: the agent is added, with its
	// branch and worktree, and AwaitImage is called with it before its
	// machine is made, to return once the image is ready. Without it, a
	// missing image fails the create at once.
	AwaitImage func(ctx context.Context, a state.Agent) error
	// Untrusted, when set, is the pull request from a fork this agent is for,
	// which the user hasn't allowed (untrusted.go).
	Untrusted *api.UntrustedPull
	// Restore, when set, brings back the past agent Name rather than making
	// a new one; StartAt is where its branch is (FindRestorePoint).
	Restore *RestoreOptions
}

// RestoreOptions is what a restored agent keeps of the past one.
type RestoreOptions struct {
	ID         string // its ID, which its token rows carry
	Branch     string // its branch, the whole name
	BaseCommit string // what its changes are measured from
	// Tree is a commit whose files are laid over StartAt as uncommitted
	// work; "" for none.
	Tree string
}

// Create builds an agent from the project's saved base, or from the base image.
func (m *Manager) Create(ctx context.Context, project string, opts CreateOptions) (state.Agent, error) {
	if _, ok := Tools[opts.AI]; !ok {
		return state.Agent{}, fmt.Errorf("unknown AI tool %q: use claude, codex, opencode, cursor, gemini, copilot or none", opts.AI)
	}
	if opts.FinishNotice != "" && opts.FinishNotice != state.FinishNoticesChat && opts.FinishNotice != state.FinishNoticesOff {
		return state.Agent{}, fmt.Errorf("unknown finish notice %q: use chat or off, or leave it out to follow the project", opts.FinishNotice)
	}
	// Before a machine is copied: a choice that could never apply says so now.
	if err := m.ChatChoices(ctx, opts.AI, opts.Model, opts.Effort); err != nil {
		return state.Agent{}, err
	}
	if err := m.CheckConnectorLimit(ctx, project, opts.Connectors); err != nil {
		return state.Agent{}, err
	}
	if err := validateName(opts.Name); err != nil {
		return state.Agent{}, err
	}
	if err := CheckBranchSlug(opts.Branch); err != nil {
		return state.Agent{}, err
	}
	title, err := CleanTitle(opts.Title)
	if err != nil {
		return state.Agent{}, err
	}
	iface, err := interfaceFor(opts.AI, opts.Interface)
	if err != nil {
		return state.Agent{}, err
	}
	p, repo, err := m.project(ctx, project)
	if err != nil {
		return state.Agent{}, err
	}
	if opts.Untrusted != nil {
		if opts, err = m.distrust(opts); err != nil {
			return state.Agent{}, err
		}
	}
	var queued *state.Agent
	if opts.Queued {
		a, err := m.Store.Agent(ctx, project, opts.Name)
		if err != nil {
			return state.Agent{}, err
		}
		if a.Status != state.AgentQueued {
			return state.Agent{}, fmt.Errorf("%s isn't queued", a.Ref())
		}
		queued = &a
	}
	// Before anything is copied: the agent needs a login for its AI tool, and
	// a machine with the tool on it.
	logins, err := m.CheckLogin(opts.AI, p, Logins{Claude: opts.ClaudeAccount, Codex: opts.CodexAccount, OpenCode: opts.OpenCodeAccounts, Cursor: opts.CursorAccount, Gemini: opts.GeminiAccount, Copilot: opts.CopilotAccount})
	if err != nil {
		return state.Agent{}, err
	}
	if opts.ContextWindow != nil {
		if opts.AI != "claude" {
			return state.Agent{}, fmt.Errorf("the context window is a Claude Code setting, and %s agents have none: leave it out", opts.AI)
		}
		if _, err := m.claudeChatDefaults(ctx, p, opts.Model, opts.Effort, opts.ContextWindow); err != nil {
			return state.Agent{}, err
		}
	}
	onPool, err := m.placementFor(ctx, p, repo, opts.Placement)
	if err != nil {
		return state.Agent{}, err
	}
	if opts.Restore != nil && (onPool != "" || opts.Name == "" || opts.StartAt == "") {
		return state.Agent{}, errors.New("a past agent is restored on this machine, by its name, at its commit")
	}
	if onPool == "" {
		if err := m.checkImageTool(ctx, opts.AI); err != nil {
			return state.Agent{}, err
		}
		if err := m.checkNesting(ctx, p); err != nil {
			return state.Agent{}, err
		}
	}
	ghAccount, err := m.GitHubAccountFor(p, opts.GitHubAccount)
	if err != nil {
		return state.Agent{}, err
	}
	source := image.SnapshotRef()
	var awaitImage func(context.Context, state.Agent) error
	base, hasBase, err := m.ProjectBase(ctx, p.Name)
	switch {
	case onPool != "":
		// A pool's runner image is its base; a project's saved base is a
		// snapshot here, which no pod can start from.
		source = ""
	case err != nil:
		return state.Agent{}, err
	case hasBase && !opts.Clean:
		source = base.SnapshotRef()
	default:
		ready, err := m.baseReady(ctx)
		if err != nil {
			return state.Agent{}, err
		}
		if !ready {
			if opts.AwaitImage == nil {
				return state.Agent{}, errors.New("the base image isn't built: run agentbox image build")
			}
			awaitImage = opts.AwaitImage
		}
	}
	from := opts.From
	if from == "" {
		from = repo.CurrentBranch()
	}
	if !p.BaseSyncOff {
		m.syncBase(ctx, p, repo)
	}
	commit, err := repo.ResolveCommit(from)
	if err != nil {
		return state.Agent{}, err
	}
	if opts.StartAt != "" {
		if commit, err = repo.ResolveCommit(opts.StartAt); err != nil {
			return state.Agent{}, err
		}
	} else if newer, ok := newerBase(repo, from); ok {
		m.logf("%s is behind its remote: starting from the remote's %s, and leaving %s where it is", from, newer[:12], from)
		commit = newer
	}
	baseCommit, startAt := commit, ""
	if r := opts.Restore; r != nil {
		// Its changes are still measured from where it was made.
		startAt = commit
		if c, err := repo.ResolveCommit(r.BaseCommit); err == nil && r.BaseCommit != "" {
			baseCommit = c
		}
	}
	return m.build(ctx, plan{
		restore:       opts.Restore,
		untrusted:     opts.Untrusted,
		startAt:       startAt,
		pool:          onPool,
		project:       p,
		repo:          repo,
		name:          opts.Name,
		branch:        opts.Branch,
		title:         title,
		ai:            opts.AI,
		autonomous:    opts.Autonomous,
		model:         opts.Model,
		effort:        opts.Effort,
		contextWindow: opts.ContextWindow,
		logins:        logins,
		githubAccount: ghAccount,
		iface:         iface,
		source:        source,
		baseRef:       from,
		baseCommit:    baseCommit,
		copyEnv:       opts.CopyEnv,
		finishNotice:  opts.FinishNotice,
		leadSession:   opts.LeadSession,
		connectors:    opts.Connectors,
		hookVars:      opts.HookVars,
		task:          opts.Task,
		queued:        queued,
		beforeCreate:  opts.BeforeCreate,
		added:         opts.Added,
		awaitImage:    awaitImage,
	})
}

// CleanTitle collapses a title's whitespace and checks it fits on one line in lists.
func CleanTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if len([]rune(title)) > 80 {
		return "", errors.New("the title is longer than 80 characters")
	}
	return title, nil
}

func validateName(name string) error {
	if name == "" {
		return nil
	}
	if err := naming.Validate("agent", name, MaxNameLen); err != nil {
		return err
	}
	if name == baseName || name == previousBaseName {
		return fmt.Errorf("%q is reserved for the project's saved base", name)
	}
	if name == state.LeadName {
		return fmt.Errorf("%q is reserved for the project's chat", state.LeadName)
	}
	return nil
}

func (m *Manager) project(ctx context.Context, name string) (state.Project, gitrepo.Repo, error) {
	p, err := m.Store.Project(ctx, name)
	if err != nil {
		return state.Project{}, gitrepo.Repo{}, err
	}
	repo, err := gitrepo.Open(p.Root)
	return p, repo, err
}

// LockAgentWorktree (re)locks a's worktree, so a `git worktree prune` run
// elsewhere leaves its entry alone. The daemon calls this for every agent,
// lead included, when it starts, in case a previous daemon or an older
// AgentBox left worktrees unlocked. A worktree git no longer knows about —
// removed, or pruned already — is left alone rather than failing.
func (m *Manager) LockAgentWorktree(ctx context.Context, a state.Agent) error {
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return err
	}
	if !repo.HasWorktree(a.Worktree) {
		return nil
	}
	return repo.LockWorktree(a.Worktree, "agentbox: "+a.Ref())
}

// plan is everything build needs; Create and Fork fill it in differently.
type plan struct {
	pool          string // the pool the machine is placed on; "" is this machine
	project       state.Project
	repo          gitrepo.Repo
	name          string // empty picks the next free agent-NN
	branch        string // the slug asked for; empty makes one, see branchFor
	title         string
	ai            string
	autonomous    bool
	model         *string // the Claude Code model chosen for it; nil falls back
	effort        *string // how hard it thinks; nil falls back
	contextWindow *string // where its chat compacts; nil is the installation's
	logins        Logins  // the stored accounts its AI tool signs in with
	githubAccount string  // the stored GitHub account whose token it gets; "" for none
	iface         string  // chat or cli
	source        string  // instance snapshot to copy
	baseRef       string
	baseCommit    string // the new branch starts here
	tree          string // optional snapshot commit whose files are applied on top
	copyEnv       bool
	finishNotice  string                                   // this agent's own choice; see CreateOptions.FinishNotice
	leadSession   string                                   // see CreateOptions.LeadSession
	connectors    []string                                 // see CreateOptions.Connectors
	hookVars      map[string]string                        // see CreateOptions.HookVars
	task          string                                   // what it is about to be asked to do; see CreateOptions.Task
	added         func(context.Context, state.Agent) error // see CreateOptions.Added
	queued        *state.Agent                             // the queued agent this makes, when it isn't a new one
	awaitImage    func(context.Context, state.Agent) error // see CreateOptions.AwaitImage; nil when the image is ready
	restore       *RestoreOptions                          // see CreateOptions.Restore
	startAt       string                                   // where the worktree starts, when not baseCommit (a restore)
	beforeCreate  func(context.Context, state.Agent) error // see CreateOptions.BeforeCreate
	untrusted     *api.UntrustedPull                       // see CreateOptions.Untrusted
}

// LeftBehindError is a create that failed and couldn't take back the agent it
// had already stored: the agent is still listed, and creating it again would
// make a second one. Every other error from Create means nothing was created.
type LeftBehindError struct {
	Agent string
	Err   error // why the create failed
	Undo  error // why removing the agent failed
}

func (e *LeftBehindError) Error() string {
	return fmt.Sprintf("%v; %s was left behind (removing it failed: %v)", e.Err, e.Agent, e.Undo)
}

func (e *LeftBehindError) Unwrap() error { return e.Err }

// build creates an agent step by step. If a step fails, or ctx is cancelled,
// the finished steps are undone.
func (m *Manager) build(ctx context.Context, pl plan) (state.Agent, error) {
	name := pl.name
	if name == "" {
		var err error
		name, err = m.nextName(ctx, pl.project, pl.repo)
		if err != nil {
			return state.Agent{}, fmt.Errorf("choosing a name: %w", err)
		}
	}
	var branch string
	if r := pl.restore; r != nil && r.Branch != "" {
		branch = r.Branch
	} else if q := pl.queued; q != nil && q.Branch != "" && !pl.repo.BranchExists(q.Branch) {
		// The branch it was queued with, which nothing else took meanwhile.
		branch = q.Branch
	} else {
		branch = m.branchFor(ctx, pl.project, pl.repo, pl.branch, pl.title, pl.task, name)
	}
	a := state.Agent{
		Project:    pl.project.Name,
		Name:       name,
		Title:      pl.title,
		Instance:   InstanceName(pl.project.Name, name),
		AI:         pl.ai,
		Autonomous: pl.autonomous,
		Branch:     branch,
		BaseRef:    pl.baseRef,
		BaseCommit: pl.baseCommit,
		Worktree:   m.WorktreeFor(pl.project, name),
		Status:     state.AgentCreating,
		CreatedAt:  time.Now(),
		Source:     pl.source,

		ClaudeAccount:    pl.logins.Claude,
		CodexAccount:     pl.logins.Codex,
		OpenCodeAccounts: pl.logins.OpenCode,
		CursorAccount:    pl.logins.Cursor,
		GeminiAccount:    pl.logins.Gemini,
		CopilotAccount:   pl.logins.Copilot,
		GitHubAccount:    pl.githubAccount,
		Interface:        pl.iface,
		FinishNotice:     pl.finishNotice,
		Connectors:       pl.connectors,
		HookVars:         pl.hookVars,
		CreatedBySession: pl.leadSession,
		Untrusted:        pl.untrusted,
	}
	if a.Untrusted != nil {
		a.GitHubAccount, a.Connectors = "", []string{}
		var err error
		if a.OpenCodeAccounts, err = m.oneProvider(pl); err != nil {
			return state.Agent{}, err
		}
	}
	if pl.restore != nil {
		a.ID = pl.restore.ID
	}
	if pl.pool != "" {
		// The clone in the runner's pod is its worktree.
		a.Worktree = runnerapi.Workspace
		a.Placement = pool.PoolPrefix + pl.pool
	} else if _, err := os.Stat(a.Worktree); err == nil {
		return state.Agent{}, fmt.Errorf("%s already exists: remove it or choose another --name", a.Worktree)
	}
	if pl.beforeCreate != nil {
		if err := pl.beforeCreate(ctx, a); err != nil {
			return state.Agent{}, fmt.Errorf("creating %s: %w", a.Ref(), err)
		}
	}

	// Undo steps run even when ctx was cancelled (Ctrl-C).
	cleanup := context.WithoutCancel(ctx)
	var undo []func()
	// leftBehind is why the agent's own row couldn't be taken back out: the
	// one leftover that makes trying again create a second agent.
	var leftBehind error
	fail := func(step string, err error) (state.Agent, error) {
		m.logf("%s failed; rolling back", step)
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		err = &CreateError{Ref: a.Ref(), Step: step, Err: err}
		if leftBehind != nil {
			return state.Agent{}, &LeftBehindError{Agent: a.Ref(), Err: err, Undo: leftBehind}
		}
		return state.Agent{}, err
	}

	if pl.queued != nil {
		// Out of the queue, and failing from here on removes it the way a
		// failed create removes a new agent.
		a.ID, a.CreatedAt = pl.queued.ID, pl.queued.CreatedAt
		if err := m.Store.StartQueued(ctx, a); err != nil {
			return state.Agent{}, err
		}
	} else if err := m.Store.AddAgent(ctx, a); err != nil {
		return state.Agent{}, err
	}
	undo = append(undo, func() {
		if err := m.Store.RemoveAgent(cleanup, a.Project, a.Name); err != nil && !errors.Is(err, state.ErrNotFound) {
			leftBehind = err
		}
	})
	if pl.added != nil {
		if err := pl.added(ctx, a); err != nil {
			return fail("state", err)
		}
	}

	if a.AI == "claude" {
		options, err := m.claudeChatDefaults(ctx, pl.project, pl.model, pl.effort, pl.contextWindow)
		if err != nil {
			return fail("chat defaults", err)
		}
		if err := m.Store.SaveChat(ctx, a.Project, a.Name, state.Chat{Options: options}); err != nil {
			return fail("chat defaults", err)
		}
	}
	// OpenCode and Codex have no installation-wide default model of their
	// own — OpenCode's models are a provider's, and Codex's config names its
	// own — so only a model chosen for this one agent, or by its project, is
	// stored, and for Codex its reasoning effort the same way. The chat
	// applies them over ACP when the session starts.
	if a.AI == "opencode" || a.AI == "codex" {
		options := codexOrOpenCodeChatDefaults(a.AI, pl.project, pl.model, pl.effort)
		if len(options) > 0 {
			if err := m.Store.SaveChat(ctx, a.Project, a.Name, state.Chat{Options: options}); err != nil {
				return fail("chat defaults", err)
			}
		}
	}

	// Cursor's model and effort: the ones chosen for this agent, else the
	// project's, else the ones Settings → Models names for new Cursor agents,
	// else none, which is Cursor's own Auto.
	if a.AI == "cursor" {
		options, err := m.cursorChatDefaults(ctx, pl.project, pl.model, pl.effort)
		if err != nil {
			return fail("chat defaults", err)
		}
		if len(options) > 0 {
			if err := m.Store.SaveChat(ctx, a.Project, a.Name, state.Chat{Options: options}); err != nil {
				return fail("chat defaults", err)
			}
		}
	}

	// Gemini CLI's and Copilot's model: the one chosen for this agent, else
	// the project's, else the one Settings → Models names for the tool's new
	// agents, else none, which is the tool's own default.
	if a.AI == "gemini" || a.AI == "copilot" {
		options, err := m.toolChatDefaults(ctx, a.AI, pl.project, pl.model, pl.effort)
		if err != nil {
			return fail("chat defaults", err)
		}
		if len(options) > 0 {
			if err := m.Store.SaveChat(ctx, a.Project, a.Name, state.Chat{Options: options}); err != nil {
				return fail("chat defaults", err)
			}
		}
	}

	if pl.pool != "" {
		placed, step, err := m.buildOnPool(ctx, pl, a, &undo)
		if err != nil {
			return fail(step, err)
		}
		return placed, nil
	}

	m.shareRoom(ctx, "creating "+a.Ref()+"'s worktree")
	m.logf("Creating worktree %s on branch %s (from %s)", a.Worktree, a.Branch, a.BaseRef)
	start := cmp.Or(pl.startAt, a.BaseCommit)
	// A restored agent's branch, still here, is checked out as it is, and
	// stays whatever happens: it is the work being restored.
	keepBranch := pl.restore != nil && pl.repo.BranchExists(a.Branch)
	var err error
	if keepBranch {
		err = pl.repo.AddWorktreeOn(a.Worktree, a.Branch, "agentbox: "+a.Ref())
	} else {
		err = pl.repo.AddWorktree(a.Worktree, a.Branch, start, "agentbox: "+a.Ref())
	}
	if err != nil {
		return fail("worktree", err)
	}
	undo = append(undo, func() {
		_ = pl.repo.RemoveWorktree(a.Worktree)
		if !keepBranch {
			_ = pl.repo.DeleteBranch(a.Branch)
		}
		deleteAgentRefs(pl.repo, a.Name)
	})
	// Before anything of the machine is there to read them.
	if err := hideLoaded(a); err != nil {
		return fail("worktree", err)
	}
	tree := pl.tree
	if pl.restore != nil {
		tree = pl.restore.Tree
	}
	if tree != "" {
		if err := gitrepo.ApplyTree(a.Worktree, tree); err != nil {
			return fail("worktree", err)
		}
	}

	var envFiles []string
	if pl.copyEnv {
		var err error
		if envFiles, err = pl.repo.EnvFiles(); err != nil {
			return fail("env files", err)
		}
		if err := copyFiles(pl.repo.Root, a.Worktree, envFiles); err != nil {
			return fail("env files", err)
		}
		if len(envFiles) > 0 {
			m.logf("Copied %s from the project", strings.Join(envFiles, ", "))
		}
	}

	if m.NodeModules != nil {
		undo = append(undo, func() { m.NodeModules.Remove(a.Instance) })
	}
	// Everything but the machine is there: the agent is listed, its branch
	// and worktree exist, while it waits for the base image to be ready.
	if pl.awaitImage != nil {
		if err := pl.awaitImage(ctx, a); err != nil {
			return fail("base image", err)
		}
	}
	if step, err := m.makeMachine(ctx, a, pl.repo, pl.source, envFiles, pl.task, "", &undo); err != nil {
		return fail(step, err)
	}
	m.logf("Taking the %q snapshot", initialSnapshot)
	if _, err := m.takeSnapshot(ctx, a, initialSnapshot, false); err != nil {
		return fail("snapshot", err)
	}
	if err := m.Store.SetAgentStatus(ctx, a.Project, a.Name, state.AgentReady); err != nil {
		return fail("state", err)
	}
	a.Status = state.AgentReady
	m.EnsureImageCache(ctx, a)
	m.EnsureDockerOnDemand(ctx, a)
	m.EnsureBrowser(ctx, a)
	m.EnsureNesting(ctx, a, pl.project)
	return a, nil
}

// makeMachine makes a's machine from the instance snapshot source, for a's
// worktree, which exists already: the Incus instance, its mounts,
// the in-agent API, its configuration and the tmux session. home, when set,
// is a directory whose contents are copied into the agent user's home before
// the AI tool first starts (Recreate's, for what the old machine's chat
// sessions were). What undoes the instance is appended to undo; on failure it
// returns the step that failed, as build names them.
func (m *Manager) makeMachine(ctx context.Context, a state.Agent, repo gitrepo.Repo, source string, envFiles []string, task, home string, undo *[]func()) (string, error) {
	cleanup := context.WithoutCancel(ctx)
	// Instance commands run to completion even after Ctrl-C, and cancellation is
	// checked between them, so the rollback never races an unfinished Incus operation.
	run := func(step incusStep) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return step(cleanup, m.forSteps())
	}

	// Again for a worktree that was there already (FinishCreate, Recreate).
	if err := hideLoaded(a); err != nil {
		return "worktree", err
	}
	m.logf("Creating instance %s from %s", a.Instance, source)
	// The base image can't be swapped for a new one while it is copied, and
	// a copy started during a swap waits for the new one.
	release := func() {}
	switch base := ProjectBaseInstance(a.Project); source {
	case image.SnapshotRef():
		release = image.UseBase()
	case base + "/" + projectBaseSnapshot:
		// A base an earlier release saved can still mount the agent it was
		// saved from, which Incus refuses to copy once that agent is gone.
		if err := m.cleanBase(cleanup, base); err != nil {
			return "copying the base", err
		}
		release = useProjectBase()
	}
	err := run(func(ctx context.Context, c stepRuntime) error { return c.Copy(ctx, source, a.Instance) })
	release()
	if err != nil {
		return "copying the base", err
	}
	*undo = append(*undo, func() { _ = m.Runtime.Delete(cleanup, a.Instance) })

	copied, err := m.devices().Details(cleanup, a.Instance)
	if err != nil {
		return "copying the base", err
	}
	var steps []incusStep
	// A copy of another agent brings that agent's devices along: its worktree,
	// its .git mounts (its own folder under .git/worktrees among them), its
	// sockets, node_modules and target/. This agent gets its own of each below
	// or as it starts.
	for _, device := range agentDevices(copied.Devices) {
		steps = append(steps, func(ctx context.Context, c stepRuntime) error { return c.RemoveDevice(ctx, a.Instance, device) })
	}
	steps = append(steps,
		setConfig(a.Instance, "raw.idmap="+image.IDMap(m.User)),
		// Every `incus exec` into the machine, and so nothing in it, reports
		// to anyone (doNotTrackEnv says why).
		setConfig(a.Instance, doNotTrackConfig),
		// Same paths as on the host, so the worktree's .git pointer resolves inside the agent.
		func(ctx context.Context, c stepRuntime) error {
			return c.AddDevice(ctx, a.Instance, "worktree", "disk", "source="+a.Worktree, "path="+a.Worktree)
		},
	)
	// .git read-only, with what git writes mounted again on top (gitguard.go).
	gitDevices, err := gitDirDevices(repo, a.Worktree, a.Untrusted != nil)
	if err != nil {
		return "devices", err
	}
	for _, d := range gitDevices {
		steps = append(steps, func(ctx context.Context, c stepRuntime) error {
			return c.AddDevice(ctx, a.Instance, d.name, "disk", d.options...)
		})
	}
	// A copy of a machine made by an earlier release, or of a base saved from
	// one, carries the limits that release set on it.
	steps = append(steps, oldLimitSteps(a.Instance, copied.Config, copied.Devices)...)
	// The VM's GPU, when "GPU for agents" is on (gpu.go); a copy of another
	// agent may carry it when it's off.
	gpu, err := m.wantGPU(ctx)
	if err != nil {
		return "devices", err
	}
	steps = append(steps, m.gpuSteps(a.Instance, gpu, copied.Devices)...)
	steps = append(steps,
		func(ctx context.Context, _ stepRuntime) error { return m.admit(ctx, a) },
		func(ctx context.Context, c stepRuntime) error {
			ClearStaleCgroups(a.Instance)
			return c.Start(ctx, a.Instance)
		},
	)
	for i, step := range steps {
		if err := run(step); err != nil {
			if i == len(steps)-1 {
				return "starting the machine", err
			}
			return "devices", err
		}
	}
	inst, err := m.Runtime.WaitReady(ctx, a.Instance, readyTimeout)
	if err != nil {
		return "waiting for the machine", err
	}
	// A mount can be hidden by one the agent's OS makes at boot, so check, as the
	// agent's user, that git works in the worktree.
	var gitOut bytes.Buffer
	if err := m.Runtime.UserExec(ctx, a.Instance, m.User.Name, "git -C "+shellQuote(a.Worktree)+" rev-parse --git-dir", nil, &gitOut, &gitOut); err != nil {
		return "worktree mount", fmt.Errorf("the worktree isn't usable inside the agent: %w: %s", err, strings.TrimSpace(gitOut.String()))
	}
	// Tools that find a monorepo's root through git write next to the main
	// checkout's .git: Turborepo keeps its cache there. Inside the agent that
	// directory only holds the .git mount, and root made it. Give it to the
	// agent's user, so those writes land in the agent's own filesystem; the
	// project's checkout on the host isn't mounted, and stays untouched.
	if _, err := m.Runtime.Exec(ctx, a.Instance, "chown", fmt.Sprintf("%d:%d", m.User.UID, m.User.GID), filepath.Dir(repo.GitDir)); err != nil {
		return "worktree mount", err
	}
	if err := m.EnsureAgentAPI(ctx, a); err != nil {
		return "in-agent API", err
	}
	// Before anything inside writes to /t: the base image mounts it uncapped.
	m.CapTmp(ctx, a)

	if home != "" {
		m.logf("Copying what the old machine's chats need into the new one")
		if err := m.pushHome(ctx, a, home); err != nil {
			return "home", err
		}
	}
	// Before the brief, which names them, and the session, so the AI tool
	// finds node_modules already there when its lockfile was installed before.
	m.ensureNodeModules(ctx, a)
	m.ensureBuildOutputs(ctx, a)
	m.logf("Configuring git, AI tool logins and the agent brief")
	if err := m.configure(ctx, a, inst.IPv4(), envFiles, task); err != nil {
		return "configure", err
	}
	if values, err := m.secretValues(ctx, a); err == nil {
		m.wireSecretProxy(ctx, a, values)
	}
	// Before the session, so the AI tool's first install finds the caches.
	m.EnsurePackageCache(ctx, a)
	m.logf("Starting the tmux session")
	if err := m.ensureSession(ctx, a); err != nil {
		return "session", err
	}
	return "", nil
}

// CreateError is a create that failed at one of its steps: "worktree",
// "copying the base", "starting the machine", "configure"... The step is
// AgentBox's own words, so a usage event may name it (daemon/errorreason.go).
type CreateError struct {
	Ref, Step string
	Err       error
}

func (e *CreateError) Error() string {
	return fmt.Sprintf("creating %s: %s: %v", e.Ref, e.Step, e.Err)
}

func (e *CreateError) Unwrap() error { return e.Err }

// checkImageTool reports that the base image has the agent's AI tool built
// into it. OpenCode is optional in the image (image.Components), so an
// agent asking for it on an image built without it is refused here, rather
// than starting and failing to find the command. Codex is in every image,
// and an older one gets it from its agent tools update: until then it is
// refused the same way. An image that can't be read at all is left
// to the checks that follow, which say that it isn't built.
func (m *Manager) checkImageTool(ctx context.Context, ai string) error {
	if ai != "codex" && ai != "opencode" {
		return nil
	}
	installed, err := m.installedBuild(ctx)
	if err != nil {
		return nil
	}
	if ai == "codex" {
		if installed.HasCodex() {
			return nil
		}
		return fmt.Errorf("the base image's Codex is %s: try again once it's done (or use --ai claude)", image.CodexComing)
	}
	version, err := m.openCodeVersion(ctx)
	if err != nil {
		return err
	}
	if version == opencode.V2 {
		// Installed by the agent itself at its first start on OpenCode 2, so
		// the image has nothing to carry.
		return nil
	}
	if installed.Components.OpenCode {
		return nil
	}
	return fmt.Errorf("OpenCode is %s: run agentbox image build --opencode (or use --ai claude)", image.OpenCodeMissing)
}

// OpenCodeReady reports whether an agent could run OpenCode right now: the
// base image was built with it, and AgentBox has a login to give it. Both
// halves matter and the image comes first, exactly as they do for Codex — a
// login is no use to an agent whose machine has no OpenCode to run. OpenCode 2
// is not in the image: each agent installs it on demand, so under it only the
// login counts.
func (m *Manager) OpenCodeReady(ctx context.Context) (bool, error) {
	version, err := m.openCodeVersion(ctx)
	if err != nil {
		return false, err
	}
	if version != opencode.V2 {
		on, err := m.Store.Flag(ctx, state.SettingImageOpenCode)
		if err != nil || !on {
			return false, err
		}
	}
	return m.Creds.HasOpenCodeLogin(nil), nil
}

// CursorReady reports whether an agent could run Cursor right now. Every base
// image has the SDK (or gets it from image.UpdateTools, and a chat installs it
// in a machine that still lacks it), so only the sign-in decides.
func (m *Manager) CursorReady() bool { return m.Creds.HasCursorLogin("") }

// CodexReady reports whether an agent could run Codex right now. Every base
// image has it (or gets it from image.UpdateTools; Create says so until
// then), so only a stored login decides: the default is the first account
// there is, so this is true whenever any Codex account is.
func (m *Manager) CodexReady() bool { return m.Creds.HasCodexLogin("") }

// GeminiReady reports whether an agent could run Gemini CLI right now. Every
// base image has it (or gets it from image.UpdateTools, and a chat installs
// it in a machine that still lacks it), so only the login decides.
func (m *Manager) GeminiReady() bool { return m.Creds.HasGeminiLogin("") }

// CopilotReady reports whether an agent could run GitHub Copilot CLI right
// now: each machine installs it (it isn't in the published image), and a chat
// installs it in one that still lacks it, so only the login decides.
func (m *Manager) CopilotReady() bool { return m.Creds.HasCopilotLogin("") }

// setModeKind stores the permission mode a project starts its agents on, by
// kind: plan is the chat's Plan toggle (chat/plan.go), on beside whatever
// level the agent would have had, and any other kind is turned into its tool's
// own value once the session names its modes.
func setModeKind(options map[string]string, kind string) {
	switch kind {
	case "":
	case "plan":
		options[api.ChatOptionPlan] = "true"
	default:
		options[state.ChatOptionModeKind] = kind
	}
}

// cursorChatDefaults is the chat options a new Cursor agent of p starts with.
// The project's model and effort, when it names either, take the place of the
// pair Settings → Models names: an effort belongs to a model, so the two are
// never mixed. For the same reason an effort isn't carried over to a model
// chosen for this one agent.
func (m *Manager) cursorChatDefaults(ctx context.Context, p state.Project, model, effort *string) (map[string]string, error) {
	options := map[string]string{}
	defModel, defEffort, _, mode := p.AgentDefaults("cursor")
	setModeKind(options, mode)
	if defModel == "" && defEffort == "" {
		var err error
		if defModel, err = m.Store.Setting(ctx, state.SettingDefaultCursorModel); err != nil {
			return nil, err
		}
		if defEffort, err = m.Store.Setting(ctx, state.SettingDefaultCursorEffort); err != nil {
			return nil, err
		}
	}
	if model != nil {
		options["model"] = strings.TrimSpace(*model)
	} else if v := strings.TrimSpace(defModel); v != "" {
		options["model"] = v
	}
	if effort != nil {
		options["effort"] = strings.TrimSpace(*effort)
	} else if v := strings.TrimSpace(defEffort); v != "" && model == nil {
		options["effort"] = v
	}
	return options, nil
}

// codexOrOpenCodeChatDefaults is the chat options a new OpenCode or Codex
// agent of p starts with: the model chosen for it, else the project's, and for
// Codex the reasoning effort the same way (codex-acp's own option id), which,
// belonging to a model, isn't carried over to a model chosen for this one
// agent; and the project's permission mode.
func codexOrOpenCodeChatDefaults(ai string, p state.Project, model, effort *string) map[string]string {
	projectModel, projectEffort, _, projectMode := p.AgentDefaults(ai)
	options := map[string]string{}
	if model != nil {
		options["model"] = strings.TrimSpace(*model)
	} else if projectModel != "" {
		options["model"] = projectModel
	}
	if ai == "codex" {
		if effort != nil {
			options[CodexEffortOption] = strings.TrimSpace(*effort)
		} else if v := strings.TrimSpace(projectEffort); v != "" && model == nil {
			options[CodexEffortOption] = v
		}
	}
	setModeKind(options, projectMode)
	return options
}

// CodexEffortOption is the id codex-acp gives its reasoning effort option,
// which a chat's stored options are keyed by.
const CodexEffortOption = "reasoning_effort"

// toolChatDefaults is the chat options a new Gemini CLI or Copilot agent of p
// starts with: the model chosen for it, else the project's, else Settings →
// Models', the project's permission mode, and for Copilot the effort chosen
// for it or by the project (Settings → Models names none), which, belonging
// to a model, isn't carried over to a model chosen for this one agent.
func (m *Manager) toolChatDefaults(ctx context.Context, tool string, p state.Project, model, effort *string) (map[string]string, error) {
	options := map[string]string{}
	defModel, defEffort, _, mode := p.AgentDefaults(tool)
	setModeKind(options, mode)
	if defModel == "" {
		setting := state.SettingDefaultGeminiModel
		if tool == "copilot" {
			setting = state.SettingDefaultCopilotModel
		}
		var err error
		if defModel, err = m.Store.Setting(ctx, setting); err != nil {
			return nil, err
		}
	}
	if model != nil {
		options["model"] = strings.TrimSpace(*model)
	} else if v := strings.TrimSpace(defModel); v != "" {
		options["model"] = v
	}
	if tool == "copilot" {
		if effort != nil {
			options["effort"] = strings.TrimSpace(*effort)
		} else if v := strings.TrimSpace(defEffort); v != "" && model == nil {
			options["effort"] = v
		}
	}
	return options, nil
}

// ClaudeAccountFor resolves which stored Claude Code account an agent uses: the
// one asked for, else the project's, else the machine's default account —
// refused if the project's allow-list leaves it out. Every way an agent
// gets an account comes through here, the lead's own included.
func (m *Manager) ClaudeAccountFor(p state.Project, account string) (string, error) {
	name, err := m.resolveClaudeAccount(p, account)
	if err != nil {
		return "", err
	}
	if len(p.ClaudeAccounts) > 0 && !slices.Contains(p.ClaudeAccounts, name) {
		return "", fmt.Errorf("%s may only use the Claude Code accounts %s, not %q: use one of those, or allow it for the project under Settings → AI accounts", p.Name, strings.Join(p.ClaudeAccounts, ", "), name)
	}
	return name, nil
}

func (m *Manager) resolveClaudeAccount(p state.Project, account string) (string, error) {
	if len(p.Allowed["claude"]) == 0 && len(p.ClaudeAccounts) > 0 {
		// A Project made in code before Allowed, with only ClaudeAccounts.
		p.Allowed = state.AccountLists{"claude": p.ClaudeAccounts}
	}
	for _, name := range []string{account, p.ClaudeAccount, m.allowedDefault(p, "claude", "")} {
		if name == "" {
			continue
		}
		ok, err := m.Creds.HasClaudeAccount(name)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("no Claude Code account named %q: %s", name, m.claudeAccountsHint())
		}
		return name, nil
	}
	name, err := m.Creds.DefaultClaudeAccount()
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", errors.New("agents have no Claude Code login: run agentbox auth claude (or use --ai none)")
	}
	return name, nil
}

// claudeAccountsHint says what to do about an unknown account name: add it, or
// pick one of the ones this machine already has.
func (m *Manager) claudeAccountsHint() string {
	accounts, err := m.Creds.ClaudeAccounts()
	if err != nil || len(accounts) == 0 {
		return "add it with agentbox auth claude --account <name>"
	}
	names := make([]string, len(accounts))
	for i, a := range accounts {
		names[i] = a.Name
	}
	return "this machine has " + strings.Join(names, ", ")
}

// GitHubAccountFor resolves which stored GitHub account an agent uses: the
// one asked for, else the project's, else the machine's default account.
// Unlike Claude Code, GitHub is optional: an agent gets no token when none is
// stored, rather than failing to build.
func (m *Manager) GitHubAccountFor(p state.Project, account string) (string, error) {
	for _, name := range []string{account, p.GitHubAccount} {
		if name == "" {
			continue
		}
		ok, err := m.Creds.HasGitHubAccount(name)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("no GitHub account named %q: add it with agentbox auth github --account %s, or list the accounts with agentbox auth github list", name, name)
		}
		return name, nil
	}
	return m.Creds.DefaultGitHubAccount()
}

// nextName reserves this project's next agent-NN: never one handed out
// before, even if the agent it named is gone, its worktree deleted, or its
// branch too (#name-reuse). state.Store.NextAgentName is what makes the
// reservation atomic and monotonic across concurrent creates; what's
// computed here is only its floor, from everything else that might already
// know a number the counter doesn't: the agents this project has now, past
// agents its memory still mentions, worktree directories left on disk, and
// local or remote agentbox/agent-* branches.
func (m *Manager) nextName(ctx context.Context, p state.Project, repo gitrepo.Repo) (string, error) {
	floor := 1
	raise := func(name string) {
		if n, ok := agentNumber(name); ok && n+1 > floor {
			floor = n + 1
		}
	}

	if agents, err := m.Store.Agents(ctx, p.Name); err == nil {
		for _, a := range agents {
			raise(a.Name)
		}
	}
	if names, err := m.Store.PastAgentNames(ctx, p.Name); err == nil {
		for _, name := range names {
			raise(name)
		}
	}
	for _, dir := range []string{m.Paths.Worktrees(), m.Paths.SharedWorktrees()} {
		if dir == "" {
			continue
		}
		if entries, err := os.ReadDir(filepath.Join(dir, p.Name)); err == nil {
			for _, entry := range entries {
				raise(entry.Name())
			}
		}
	}
	if branches, err := repo.BranchesStartingWith(p.BranchPrefix + "agent-"); err == nil {
		for _, b := range branches {
			raise(strings.TrimPrefix(b, p.BranchPrefix))
		}
	}

	return m.Store.NextAgentName(ctx, p.Name, floor)
}

// agentNumber parses the NN in agent-NN.
func agentNumber(name string) (int, bool) {
	n, ok := strings.CutPrefix(name, "agent-")
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(n)
	if err != nil || i < 1 {
		return 0, false
	}
	return i, true
}

// tmuxConfig matches the desktop app's dark theme, and lets the mouse wheel
// scroll back through the session.
const tmuxConfig = `# Written by AgentBox.
set -g mouse on
set -g history-limit 50000
set -g status-style "bg=#0b0b11,fg=#71717a"
set -g status-left "#[fg=#a78bfa,bold] ◆ agentbox #[default]"
set -g status-left-length 24
set -g status-right "#[fg=#52525b]%H:%M "
set -g window-status-format " #I #W "
set -g window-status-current-format "#[bg=#7c3aed,fg=#ffffff,bold] #I #W #[default]"
set -g pane-border-style "fg=#27272a"
set -g pane-active-border-style "fg=#7c3aed"
set -g message-style "bg=#18181b,fg=#e4e4e7"
set -g mode-style "bg=#7c3aed,fg=#ffffff"
set-environment -g DO_NOT_TRACK 1
`

// configure writes the agent's git identity, AI tool logins and brief.
// Logins are AgentBox's own (see package credentials), and every file is
// written inside the agent; nothing from the host's home is mounted.
func (m *Manager) configure(ctx context.Context, a state.Agent, ip string, envFiles []string, task string) error {
	home := "/home/" + m.User.Name
	type file = homeFile
	var files []file

	gh, err := m.agentGitHubToken(a)
	if err != nil {
		return err
	}
	hooks, err := m.writeGitHooks(ctx, a)
	if err != nil {
		return err
	}
	name, email := m.agentGitIdentity(ctx, a)
	glHost, _ := m.agentGitLab(ctx, a)
	files = append(files, file{home + "/.gitconfig", withGitLab(gitConfig(name, email, gh != "", hooks), glHost) + hiddenConfig(a), 0o644})

	env, err := m.agentEnv(a)
	if err != nil {
		return err
	}
	secretsEnv, err := m.secretsFile(ctx, a)
	if err != nil {
		return err
	}
	files = append(files,
		file{home + "/.config/agentbox/env", env, 0o600},
		file{m.BashEnvPath(), m.bashEnv(), 0o644},
		file{m.SecretsPath(), secretsEnv, 0o600},
	)

	tools, err := m.toolHomeFiles(ctx, a)
	if err != nil {
		return err
	}
	files = append(files, tools...)

	text, err := m.brief(ctx, a, ip, envFiles, task)
	if err != nil {
		return err
	}
	for _, path := range m.briefPaths() {
		files = append(files, file{path, text, 0o644})
	}

	for _, f := range files {
		if err := m.Runtime.WriteFile(ctx, a.Instance, f.path, []byte(f.content), m.User.UID, m.User.GID, f.mode); err != nil {
			return err
		}
	}
	ocVersion, err := m.openCodeVersion(ctx)
	if err != nil {
		return err
	}
	if err := m.importOpenCodeAccounts(ctx, a, ocVersion); err != nil {
		return err
	}
	// The compact window, the subagent limits and the output caps go in now
	// rather than waiting for the first chat, because the agent's terminal
	// starts Claude Code straight away and reads the same settings.json
	// (D83, D84). The chat merges them again every time it starts, so this is
	// only ever the terminal's head start. The model is left to the chat: the
	// terminal has always started on what the image's settings say. Codex's and
	// OpenCode's terminals have no equivalent head start to give: their
	// config.toml and opencode.json above already carry the same window and
	// caps, written whole rather than merged, so there is nothing more to layer
	// on here.
	if a.AI == "claude" {
		window, err := m.agentCompactWindow(ctx, a)
		if err != nil {
			return err
		}
		if err := m.prepareAgentClaudeSettings(ctx, a, func(b []byte) ([]byte, error) {
			return withClaudeSettings(b,
				func(b []byte) ([]byte, error) { return withClaudeCompactWindow(b, window) },
				func(b []byte) ([]byte, error) { return withClaudeEnv(b, subagentLimits) },
				func(b []byte) ([]byte, error) { return withClaudeEnv(b, outputCaps) },
				// Heavy commands wait while the VM's memory is under
				// pressure, by themselves (heavyhooks.go).
				withHeavyHooks,
				m.withBashEnv,
				withDoNotTrack,
				withClaudeAttribution(m.creditAITool(ctx)),
			)
		}); err != nil {
			return err
		}
	}
	return nil
}

// homeFile is one file AgentBox writes into an agent's home.
type homeFile struct {
	path    string
	content string
	mode    os.FileMode
}

// toolHomeFiles are the files in an agent's home its AI tools read when they
// start: their logins, Claude Code's ~/.claude.json, the subagents' and every
// tool's configuration with AgentBox's MCP servers, and tmux's. configure
// writes them when the agent is made, and restoreHomeFiles writes those of
// them that have gone missing since, before the agent starts.
func (m *Manager) toolHomeFiles(ctx context.Context, a state.Agent) ([]homeFile, error) {
	home := "/home/" + m.User.Name
	type file = homeFile
	var files []file
	// The other tools' logins, each where its tool reads it: Codex's
	// ~/.codex/auth.json, Cursor's SDK's ~/.cursor/sdk/auth.json (an API key
	// or a browser sign-in alike, credentials.CursorLogin), and OpenCode's
	// every provider in $XDG_DATA_HOME/opencode — the agent's own home, never
	// the host's (D6). OpenCode 2 keeps its credentials in a database there
	// instead of an auth.json, so they are imported after these files are
	// written (importOpenCodeAccounts).
	logins, err := m.toolLoginFiles(ctx, a)
	if err != nil {
		return nil, err
	}
	for rel, auth := range logins {
		files = append(files, file{home + "/" + rel, string(auth), 0o600})
	}

	// Skip Claude Code's onboarding and the tools' trust prompts for the
	// workspace, and give every AI tool the MCP servers AgentBox provides: two
	// that drive the agent's display — Playwright inside Chromium's pages, and
	// AgentBox's own desktop server for everything outside them
	// (D64) — and one for the
	// project's memory. In Claude Code the desktop server is its desktop
	// subagent's rather than the agent's own
	// (D83).
	// And one for each of the connectors it is given (connectors.go).
	connectorNames, err := m.connectorNames(ctx, a)
	if err != nil {
		return nil, err
	}
	servers := agentMCPServers(home, connectorNames)
	// Claude Code gets every server but the two that drive the display, which
	// are declared in the desktop subagent's definition instead, so that
	// screenshots and page snapshots land in the subagent's context rather
	// than the agent's, and a recording is driven with the real cursor
	// (subagents.go, D83).
	claudeServers := claudeMCPServers(servers)
	desktopDefinition, err := desktopAgent(displayServers(servers)...)
	if err != nil {
		return nil, err
	}
	exploreDefinition, err := exploreAgent()
	if err != nil {
		return nil, err
	}
	claudeState, err := json.Marshal(map[string]any{
		"hasCompletedOnboarding": true,
		"projects":               map[string]any{a.Worktree: map[string]any{"hasTrustDialogAccepted": true}},
		"mcpServers":             claudeServers,
	})
	if err != nil {
		return nil, err
	}
	// For Codex's config.toml below, as configure's settings.json block is
	// for Claude Code (D83): the window chosen for this agent's chat, if one
	// was (D91).
	window, err := m.agentCompactWindow(ctx, a)
	if err != nil {
		return nil, err
	}
	codexConfig := codexConfigFor(a.Worktree, servers, window)
	ocVersion, err := m.openCodeVersion(ctx)
	if err != nil {
		return nil, err
	}
	opencodeConfig, err := openCodeConfig(ocVersion, servers, a.Autonomous)
	if err != nil {
		return nil, err
	}
	files = append(files,
		file{home + "/.tmux.conf", tmuxConfig, 0o644},
		file{home + "/.claude.json", string(claudeState), 0o600},
		file{home + "/" + desktopAgentFile, desktopDefinition, 0o644},
		file{home + "/" + exploreAgentFile, exploreDefinition, 0o644},
		file{home + "/.codex/config.toml", codexConfig, 0o600},
		file{home + "/.config/opencode/opencode.json", string(opencodeConfig), 0o600},
		file{home + "/" + cursorMCPFile, string(cursorMCPConfig(servers)), 0o600},
		file{home + "/" + geminiSettingsFile, string(geminiSettings(servers, m.geminiAuthType(ctx, a))), 0o600},
		file{home + "/" + copilotMCPFile, string(copilotMCPConfig(servers, nil)), 0o600},
		file{home + "/" + copilotSettingsFile, string(copilotSettings(a.Worktree)), 0o600},
	)

	return files, nil
}

// agentCompactWindow is where an agent's Claude Code compacts: the context
// window chosen for its chat (D91), else the installation's compact window.
func (m *Manager) agentCompactWindow(ctx context.Context, a state.Agent) (int64, error) {
	installation, err := m.Store.ClaudeCompactWindow(ctx)
	if err != nil || a.AI != "claude" {
		return installation, err
	}
	chat, err := m.Store.Chat(ctx, a.Project, a.Name)
	if err != nil || chat.Options[state.ChatOptionContextWindow] == "" {
		return installation, nil
	}
	w, err := m.Store.ClaudeWindows(ctx)
	if err != nil {
		return installation, nil
	}
	_, window := w.Launch(chat.Options["model"], chat.Options[state.ChatOptionContextWindow], installation)
	return window, nil
}

// openCodeConfig is OpenCode's ~/.config/opencode/opencode.json: the MCP
// servers every AI tool gets, and, for an autonomous agent, the permissions it
// runs with.
//
// An MCP server is a "local" one in both versions: the command and its
// arguments as a single argv array, rather than Claude Code's command-and-args
// pair or Codex's TOML table. The two versions read different shapes around
// them. OpenCode 1 takes its servers as a map under "mcp" and
// "permission": "allow" as shorthand for every permission, which is what
// --dangerously-skip-permissions is for Claude Code: the agent's machine is
// the sandbox and there is nobody at its chat to answer. OpenCode 2 nests the
// servers under "mcp.servers" and takes an ordered "permissions" ruleset. It
// still parses OpenCode 1's shape, but that compatibility layer drops a local
// server's "environment", which is where the lead's AGENTBOX_SOCKET lives, so
// each version's own shape is written rather than leaning on it.
//
// An agent that stops to ask gets no permission key at all, so the tool asks
// and the chat shows the request.
func openCodeConfig(version opencode.Release, servers []mcpServer, autonomous bool) ([]byte, error) {
	config := map[string]any{"$schema": "https://opencode.ai/config.json"}
	if version == opencode.V2 {
		// D84's depth ceiling has no OpenCode 2 equivalent: the key is still in
		// its schema, marked deprecated, and its config drops it without a
		// word. Nothing here can hold a subagent to it.
		byName := map[string]any{}
		for _, s := range servers {
			byName[s.name] = openCodeServer(s.command, s.args, nil)
		}
		config["mcp"] = map[string]any{"servers": byName}
		if autonomous {
			config["permissions"] = []map[string]string{{"action": "*", "resource": "*", "effect": "allow"}}
		}
		return json.Marshal(config)
	}
	mcp := map[string]any{}
	for _, s := range servers {
		mcp[s.name] = openCodeServer(s.command, s.args, nil)
	}
	// subagent_depth prevents a subagent from launching one of its own, the
	// same ceiling Claude Code's CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH holds it
	// to (D84) — it is OpenCode's own default already, written explicitly so
	// it doesn't quietly change under an upgrade. OpenCode has no concurrency
	// cap to set beside it, and no absolute compact window either: its
	// "compaction" settings are all relative to the model's own context
	// (a fraction reserved, a number of turns kept), not a fixed token count
	// like Claude Code's autoCompactWindow or Codex's
	// model_auto_compact_token_limit, so there is nothing here for
	// state.ClaudeCompactWindow to drive (D83).
	config["mcp"] = mcp
	config["subagent_depth"] = opencodeSubagentDepth
	if autonomous {
		config["permission"] = "allow"
	}
	return json.Marshal(config)
}

// openCodeServer is one local MCP server as both OpenCode versions read it.
// environment is only ever set for the lead, whose AgentBox MCP server needs
// the daemon's socket.
func openCodeServer(command string, args []string, environment map[string]string) map[string]any {
	server := map[string]any{
		"type":    "local",
		"command": append([]string{command}, args...),
		"enabled": true,
	}
	if len(environment) > 0 {
		server["environment"] = environment
	}
	return server
}

// openCodeVersion is which OpenCode this installation runs. Every agent and
// chat reads it from the installation's setting, so a change reaches them the
// next time their tool starts.
func (m *Manager) openCodeVersion(ctx context.Context) (opencode.Release, error) {
	raw, err := m.Store.Setting(ctx, state.SettingOpenCodeVersion)
	if err != nil {
		return opencode.V1, err
	}
	return opencode.ReleaseOf(raw), nil
}

// codexSubagentLimit and opencodeSubagentDepth are Codex's and OpenCode's own
// equivalents of subagentLimits (D84): Codex's [agents] table has a
// concurrency cap but no depth cap it still honours (max_depth exists in the
// binary but is documented there as ignored since its V2 agent runtime), and
// OpenCode has a depth cap but no concurrency cap at all.
const (
	codexSubagentLimit    = 3
	opencodeSubagentDepth = 1
)

// codexConfigFor is Codex's ~/.codex/config.toml: the worktree trusted so its
// onboarding is skipped, every MCP server AgentBox gives every tool, and,
// where compactWindow is set, the same context Claude Code compacts at and a
// subagent concurrency cap (D83, D84). The two bare keys have to come before
// any [table] header — TOML reads a key that follows one as belonging to that
// table rather than to the document root, so model_auto_compact_token_limit
// is written first and [agents] last.
func codexConfigFor(worktree string, servers []mcpServer, compactWindow int64) string {
	var config strings.Builder
	if compactWindow > 0 {
		fmt.Fprintf(&config, "model_auto_compact_token_limit = %d\n", compactWindow)
	}
	fmt.Fprintf(&config, "[projects.%q]\ntrust_level = \"trusted\"\n", worktree)
	for _, s := range servers {
		config.WriteString("\n" + s.codex())
	}
	fmt.Fprintf(&config, "\n[agents]\nmax_concurrent_threads_per_session = %d\n", codexSubagentLimit)
	return config.String()
}

// agentMCPServers is the MCP servers every AI tool is given, written into
// Claude Code's ~/.claude.json, Codex's ~/.codex/config.toml and OpenCode's
// ~/.config/opencode/opencode.json — at creation, again whenever
// PrepareChatModel rewrites Codex's or OpenCode's configuration, and whenever
// the agent's connectors change (SyncConnectors). connectors are the names of
// the enabled connectors it is given, each a relay to the daemon, which holds
// its sign-in: `agentbox connector mcp <name>` (internal/connectors).
func agentMCPServers(home string, connectors []string) []mcpServer {
	servers := []mcpServer{
		// Playwright's page snapshots go outside the worktree, so they don't
		// end up on the agent's branch. --image-responses omit keeps a
		// screenshot out of the agent's own context the way the desktop tools
		// already are (D83): measured on a real page, it cut
		// browser_take_screenshot's result from 193,976 bytes to 511 with no
		// image, and left browser_snapshot's 49,893-byte accessibility tree
		// — what an agent actually clicks by — untouched.
		//
		// It runs behind `agentbox desktop guard` (mcp.Guard), which fails a
		// call that takes longer than playwrightCallTimeout and restarts the
		// server: browser_evaluate is page.evaluate, which no flag of the
		// server's bounds, and one that never returned held an agent's turn
		// until the agent was stopped. --browser opens the machine's
		// browser before a call when it closed for being idle (browser.sh).
		{"playwright", AgentBinaryPath, append([]string{"desktop", "guard", "--name", "Playwright", "--browser", "--timeout", playwrightCallTimeout.String(), "--",
			home + "/.local/share/mise/shims/playwright-mcp"},
			"--cdp-endpoint", BrowserDevTools, "--output-dir", home+"/.cache/playwright-mcp", "--image-responses", "omit"), false},
		{"desktop", AgentBinaryPath, []string{"desktop", "mcp"}, false},
		// What the project remembers, which is the same binary again: search
		// it, report on the task, record what was produced
		// (D72).
		// request_credential waits on the user, which the MCP call itself
		// has to outlast (D95).
		{"memory", AgentBinaryPath, []string{"memory", "mcp"}, true},
	}
	for _, name := range connectors {
		servers = append(servers, mcpServer{name, AgentBinaryPath, []string{"connector", "mcp", name}, false})
	}
	return servers
}

// claudeMCPServers is Claude Code's mcpServers: every server but the ones
// that drive the display, which its desktop subagent declares instead (D83).
func claudeMCPServers(servers []mcpServer) map[string]any {
	out := map[string]any{}
	for _, s := range servers {
		if !drivesDisplay(s) {
			out[s.name] = map[string]any{"type": "stdio", "command": s.command, "args": s.args}
		}
	}
	return out
}

// waitingToolTimeout is how long a tool that waits on a person may take: a
// little longer than the daemon waits (askTimeout in package daemon), so the
// daemon's own answer arrives first.
const waitingToolTimeout = 2*time.Hour + 5*time.Minute

// playwrightCallTimeout is how long one Playwright MCP call may take: well
// past its own navigation timeout (a minute) and a long browser_wait_for, and
// far short of the stall watch's fifteen minutes (package daemon).
const playwrightCallTimeout = 3 * time.Minute

// mcpServer is one MCP server every AI tool is given, written into Claude
// Code's ~/.claude.json, Codex's ~/.codex/config.toml and OpenCode's
// ~/.config/opencode/opencode.json.
type mcpServer struct {
	name    string
	command string
	args    []string
	// waits is a server with a tool that waits on a person, like
	// request_credential, which Codex would otherwise give up on after its
	// default of a minute.
	waits bool
}

// codex renders the server as Codex's TOML table. Every value goes through %q,
// so a path or an argument with a quote in it stays one argument.
func (s mcpServer) codex() string {
	quoted := make([]string, len(s.args))
	for i, arg := range s.args {
		quoted[i] = fmt.Sprintf("%q", arg)
	}
	table := fmt.Sprintf("[mcp_servers.%s]\ncommand = %q\nargs = [%s]\n", s.name, s.command, strings.Join(quoted, ", "))
	if s.waits {
		table += fmt.Sprintf("tool_timeout_sec = %d\n", int(waitingToolTimeout.Seconds()))
	}
	return table
}

// brief renders what one agent is told: its machine, its branch, the secrets it
// was given, the project's notes, which the user and the project's lead write
// for every agent of it, and this agent's slice of what the project remembers.
//
// task is what the agent is about to be asked to do, when the caller knows it;
// an empty one is recovered from the agent_created event. It only decides what
// the memory section is about.
func (m *Manager) brief(ctx context.Context, a state.Agent, ip string, envFiles []string, task string) (string, error) {
	delivered, err := m.Secrets.DeliveredForAgent(ctx, a.Project, a.Name)
	if err != nil {
		return "", err
	}
	if a.Untrusted != nil {
		delivered, envFiles = nil, nil
	}
	p, err := m.Store.Project(ctx, a.Project)
	if err != nil {
		return "", err
	}
	projectNotes, err := notes.Read(m.Paths.ProjectNotes(a.Project))
	if err != nil {
		return "", err
	}
	instructions, _, err := m.Store.GlobalInstructions(ctx)
	if err != nil {
		return "", err
	}
	// What the project knows about this agent's task. A memory that can't be
	// read costs the brief its last section and nothing else: the brief is
	// what makes the machine usable, and it is worth writing without it.
	knowledge := ""
	if a.Untrusted == nil { // what the project knows isn't a stranger's to read
		knowledge, err = m.projectKnowledge(ctx, a, task)
	}
	if err != nil {
		m.logf("couldn't build %s's memory section: %v", a.Ref(), err)
		knowledge = ""
	}
	compactWindow, err := m.agentCompactWindow(ctx, a)
	if err != nil {
		return "", err
	}
	return brief.Render(brief.Data{
		Project:         a.Project,
		ProjectName:     p.DisplayName,
		Agent:           a.Name,
		Title:           a.Title,
		Worktree:        a.Worktree,
		Branch:          a.Branch,
		BaseRef:         a.BaseRef,
		Parent:          m.stackParent(ctx, a),
		IP:              ip,
		EnvFiles:        envFiles,
		NodeModules:     m.nodeModulesDirs(a),
		CargoTargets:    m.buildOutputDirs(a),
		Secrets:         BriefSecrets(delivered),
		Android:         android.IsProject(a.Worktree),
		IOS:             hostos.OS() == "darwin" && iossim.IsProject(a.Worktree),
		IOSPorts:        p.IOSForwardPorts,
		GitHub:          m.Creds.HasGitHubLogin() && a.Untrusted == nil,
		Forge:           m.agentForge(ctx, a),
		Untrusted:       m.briefUntrusted(ctx, a),
		VM:              hostos.InVM(),
		Host:            hostos.Name(),
		Instructions:    instructions,
		Notes:           projectNotes,
		Nesting:         p.Nesting,
		AgentPRs:        p.AgentPRs && a.Untrusted == nil,
		NoRemote:        gitrepo.NoRemote(p.Root),
		CreditAITool:    m.creditAITool(ctx),
		FullSuite:       p.FullTestSuite && m.blockFullSuite(ctx),
		BuiltWithBadge:  m.builtWithBadge(ctx),
		DesktopSubagent: a.AI == "claude",

		Knowledge:     knowledge,
		CompactWindow: compactWindow,
	})
}

// stackParent is the agent whose branch a stands on, "" when a stands on
// none of its project's agents' branches.
func (m *Manager) stackParent(ctx context.Context, a state.Agent) string {
	if a.BaseRef == "" || a.BaseRef == "HEAD" {
		return ""
	}
	agents, err := m.Store.Agents(ctx, a.Project)
	if err != nil {
		return ""
	}
	for _, o := range agents {
		if o.Name != a.Name && !o.IsLead() && o.Branch == a.BaseRef {
			return o.Name
		}
	}
	return ""
}

// blockFullSuite says whether the installation blocks agents' whole test
// suites (state.SettingBlockFullSuite).
func (m *Manager) blockFullSuite(ctx context.Context) bool {
	on, err := m.Store.Flag(ctx, state.SettingBlockFullSuite)
	if err != nil {
		m.logf("reading whether whole test suites are blocked: %v", err)
		return false
	}
	return on
}

// briefPaths are the files the brief is written to inside an agent: one for any
// tool, and the one Claude Code and Codex each read before their first token.
func (m *Manager) briefPaths() []string {
	home := "/home/" + m.User.Name
	return []string{home + "/AGENTBOX.md", home + "/.claude/CLAUDE.md", home + "/.codex/AGENTS.md", home + "/" + geminiBriefFile, home + "/" + copilotBriefFile}
}

// EnvPath is the shell file every agent sources, with its Compose project name
// and, for Claude Code agents, the token of the account they were given.
func (m *Manager) EnvPath() string { return "/home/" + m.User.Name + "/.config/agentbox/env" }

func (m *Manager) agentEnv(a state.Agent) (string, error) {
	// Every agent of a project uses the same Compose project name, so a fork or
	// a project base finds the containers and volumes it was copied with.
	env := "# Written by AgentBox.\nexport COMPOSE_PROJECT_NAME=" + shellQuote(a.Project) + "\n"
	env += doNotTrackEnv
	env += m.packageCacheEnv()
	env += m.cargoBuildDirEnv()
	env += shimPathLine
	// The GitHub token, when the agent has an account, so gh and the API work in it.
	gh, err := m.agentGitHubToken(a)
	if err != nil {
		return "", err
	}
	if gh != "" {
		env += "export GH_TOKEN=" + shellQuote(gh) + "\nexport GITHUB_TOKEN=" + shellQuote(gh) + "\n"
	}
	// The GitLab host's token, when the project is on GitLab (forge.go).
	env += gitLabEnv(m.agentGitLab(context.Background(), a))
	if a.AI == "claude" {
		token, err := m.Creds.ClaudeToken(a.ClaudeAccount)
		if err != nil {
			return "", err
		}
		if token != "" {
			env += "export CLAUDE_CODE_OAUTH_TOKEN=" + shellQuote(token) + "\n"
		}
	}
	// The secrets the user gave this agent, in a file of their own so that
	// adding or removing one never rewrites a login. It is sourced last, and a
	// secret can't be named after anything above (secrets.ValidateName), so
	// nothing here is silently replaced. The test matters when the agent's
	// machine was copied from a base that had the file scrubbed away.
	env += "if [ -r " + shellQuote(m.SecretsPath()) + " ]; then . " + shellQuote(m.SecretsPath()) + "; fi\n"
	return env, nil
}

// writeAgentEnv writes an agent's env file, replacing what was there.
func (m *Manager) writeAgentEnv(ctx context.Context, a state.Agent) error {
	env, err := m.agentEnv(a)
	if err != nil {
		return err
	}
	if err := m.Runtime.WriteFile(ctx, a.Instance, m.EnvPath(), []byte(env), m.User.UID, m.User.GID, 0o600); err != nil {
		return err
	}
	return m.writeBashEnv(ctx, a)
}

// writeAgentEnvIfRunning writes an agent's env file when its machine is up.
// The token is a file inside it, so a stopped or paused agent can't be given
// it now — it gets the current one when Start next writes its env file fresh.
func (m *Manager) writeAgentEnvIfRunning(ctx context.Context, a state.Agent) error {
	inst, err := m.Runtime.Instance(ctx, a.Instance)
	if err != nil {
		return err
	}
	if inst.Status != "Running" {
		return nil
	}
	return m.writeAgentEnv(ctx, a)
}

// writeGitConfig writes an agent's ~/.gitconfig fresh, from its current
// GitHub account and whether to credit the AI tool: see gitConfig.
func (m *Manager) writeGitConfig(ctx context.Context, a state.Agent) error {
	gh, err := m.agentGitHubToken(a)
	if err != nil {
		return err
	}
	hooks, err := m.writeGitHooks(ctx, a)
	if err != nil {
		return err
	}
	home := "/home/" + m.User.Name
	name, email := m.agentGitIdentity(ctx, a)
	glHost, _ := m.agentGitLab(ctx, a)
	return m.Runtime.WriteFile(ctx, a.Instance, home+"/.gitconfig", []byte(withGitLab(gitConfig(name, email, gh != "", hooks), glHost)+hiddenConfig(a)), m.User.UID, m.User.GID, 0o644)
}

// writeGitConfigIfRunning writes an agent's .gitconfig when its machine is
// up, the same way writeAgentEnvIfRunning does for its env file: a stopped or
// paused agent gets it fresh when Start next configures it.
func (m *Manager) writeGitConfigIfRunning(ctx context.Context, a state.Agent) error {
	inst, err := m.Runtime.Instance(ctx, a.Instance)
	if err != nil {
		return err
	}
	if inst.Status != "Running" {
		return nil
	}
	return m.writeGitConfig(ctx, a)
}

// RewriteAgentEnv writes every ready agent's env file again, so a credential
// you started or stopped sharing reaches the agents that already exist. Their
// AI tool and shells pick it up the next time they start. Agents whose machine
// isn't running are skipped: creating one writes the file fresh anyway.
func (m *Manager) RewriteAgentEnv(ctx context.Context) error {
	agents, err := m.Store.Agents(ctx, "")
	if err != nil {
		return err
	}
	var failed []string
	for _, a := range agents {
		if a.IsLead() || a.Status != state.AgentReady {
			continue
		}
		if inst, err := m.Runtime.Instance(ctx, a.Instance); err != nil || inst.Status != "Running" {
			continue
		}
		if err := m.writeAgentEnv(ctx, a); err != nil {
			failed = append(failed, a.Ref())
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("couldn't update %s", strings.Join(failed, ", "))
	}
	return nil
}

// RewriteBriefs writes the brief again in every running, ready agent of a
// project, and rebuilds its lead's, so a change to the project's notes reaches
// the agents that already exist instead of only the next one made. An AI tool
// reads its brief when it starts, so an agent that is mid-conversation gets the
// new notes in its next session.
//
// Agents whose machine isn't running are skipped: nothing in a stopped machine
// would read the file. Start writes the brief again when one comes back up.
func (m *Manager) RewriteBriefs(ctx context.Context, project string) error {
	p, repo, err := m.project(ctx, project)
	if err != nil {
		return err
	}
	envFiles, err := repo.EnvFiles()
	if err != nil {
		return err
	}
	agents, err := m.Store.Agents(ctx, project)
	if err != nil {
		return err
	}
	var failed []string
	for _, a := range agents {
		if a.Status != state.AgentReady {
			continue
		}
		if a.IsLead() {
			// The lead has no machine: its brief is a file in its private HOME.
			if err := m.configureLead(ctx, a, p, repo.Root, m.LeadSocket(a)); err != nil {
				failed = append(failed, a.Ref())
			}
			continue
		}
		inst, err := m.Runtime.Instance(ctx, a.Instance)
		if err != nil || inst.Status != "Running" {
			continue
		}
		if err := m.writeBrief(ctx, a, inst.IPv4(), envFiles); err != nil {
			failed = append(failed, a.Ref())
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("couldn't update %s", strings.Join(failed, ", "))
	}
	return nil
}

// writeBrief writes an agent's brief into its machine, over the copy it was
// created with.
func (m *Manager) writeBrief(ctx context.Context, a state.Agent, ip string, envFiles []string) error {
	// No task here: a rewrite is a brief for an agent that already exists, and
	// what it was asked to do is in the agent_created event by now.
	text, err := m.brief(ctx, a, ip, envFiles, "")
	if err != nil {
		return err
	}
	for _, path := range m.briefPaths() {
		if err := m.Runtime.WriteFile(ctx, a.Instance, path, []byte(text), m.User.UID, m.User.GID, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Restack moves an agent stacked on another's branch onto the branch that
// one merged into: its base becomes ref, and commit — the merged branch's
// last tip — is what its own commits are told from until it has rebased.
// Its brief is written again when its machine is running, so the branch it
// is told to open its pull request against is the new one; Start writes it
// otherwise.
func (m *Manager) Restack(ctx context.Context, a state.Agent, ref, commit string) (state.Agent, error) {
	if err := m.Store.SetAgentBase(ctx, a.Project, a.Name, ref, commit); err != nil {
		return a, err
	}
	a.BaseRef, a.BaseCommit = ref, commit
	inst, err := m.Runtime.Instance(ctx, a.Instance)
	if err != nil || inst.Status != "Running" {
		return a, nil
	}
	return a, m.writeBrief(ctx, a, inst.IPv4(), m.projectEnvFiles(ctx, a.Project))
}

// projectEnvFiles lists a project's gitignored env files for a brief written
// after the agent was created. It is the same list creating one copies, unless
// the project gained an env file since.
func (m *Manager) projectEnvFiles(ctx context.Context, project string) []string {
	_, repo, err := m.project(ctx, project)
	if err != nil {
		return nil
	}
	files, err := repo.EnvFiles()
	if err != nil {
		return nil
	}
	return files
}

// SetClaudeAccount moves an agent to another stored Claude Code account: when
// it's running, the new token is written into it right away; a stopped or
// paused agent gets it the next time it starts (Start writes the env file
// fresh). Either way the change is recorded now, and the AI tool picks the
// token up the next time it starts.
func (m *Manager) SetClaudeAccount(ctx context.Context, a state.Agent, account string) (state.Agent, error) {
	if a.AI != "claude" {
		return a, fmt.Errorf("%s runs %s, not Claude Code: there is no account to change", a.Ref(), a.AI)
	}
	p, err := m.Store.Project(ctx, a.Project)
	if err != nil {
		return a, err
	}
	name, err := m.ClaudeAccountFor(p, account)
	if err != nil {
		return a, err
	}
	a.ClaudeAccount = name
	if err := m.writeAgentEnvIfRunning(ctx, a); err != nil {
		return a, err
	}
	if err := m.Store.SetAgentClaudeAccount(ctx, a.Project, a.Name, name); err != nil {
		return a, err
	}
	return a, nil
}

// SetGitHubAccount moves an agent to another stored GitHub account, or (with
// an empty account) back to none: when it's running, the new token is written
// into it right away; a stopped or paused agent gets it the next time it
// starts (Start writes the env file fresh). Either way the change is recorded
// now, and a new shell or the AI tool picks the token up the next time it
// starts.
func (m *Manager) SetGitHubAccount(ctx context.Context, a state.Agent, account string) (state.Agent, error) {
	if err := RefuseUntrusted(a, "a GitHub account"); err != nil {
		return a, err
	}
	p, err := m.Store.Project(ctx, a.Project)
	if err != nil {
		return a, err
	}
	name, err := m.GitHubAccountFor(p, account)
	if err != nil {
		return a, err
	}
	a.GitHubAccount = name
	if err := m.writeAgentEnvIfRunning(ctx, a); err != nil {
		return a, err
	}
	if err := m.writeGitConfigIfRunning(ctx, a); err != nil {
		return a, err
	}
	if err := m.Store.SetAgentGitHubAccount(ctx, a.Project, a.Name, name); err != nil {
		return a, err
	}
	return a, nil
}

// MoveAgentsClaudeAccount moves every one of a project's Claude Code agents
// still on the from account to the to account — the agents a project-wide
// account change leaves behind, since changing the project only moves its
// lead. Agents already moved to something else (an account set on them
// directly) are left alone. It carries on past an agent it can't move, so one
// unreachable machine doesn't strand the rest on the old account.
func (m *Manager) MoveAgentsClaudeAccount(ctx context.Context, project, from, to string) error {
	if from == to {
		return nil
	}
	agents, err := m.Store.Agents(ctx, project)
	if err != nil {
		return err
	}
	var failed []string
	for _, a := range agents {
		if a.IsLead() || a.AI != "claude" || a.ClaudeAccount != from {
			continue
		}
		if _, err := m.SetClaudeAccount(ctx, a, to); err != nil {
			failed = append(failed, a.Ref())
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("couldn't move %s to the %s Claude Code account", strings.Join(failed, ", "), to)
	}
	return nil
}

// MoveAgentsGitHubAccount is MoveAgentsClaudeAccount for the GitHub account.
func (m *Manager) MoveAgentsGitHubAccount(ctx context.Context, project, from, to string) error {
	if from == to {
		return nil
	}
	agents, err := m.Store.Agents(ctx, project)
	if err != nil {
		return err
	}
	var failed []string
	for _, a := range agents {
		if a.IsLead() || a.Untrusted != nil || a.GitHubAccount != from {
			continue
		}
		if _, err := m.SetGitHubAccount(ctx, a, to); err != nil {
			failed = append(failed, a.Ref())
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("couldn't move %s to the %s GitHub account", strings.Join(failed, ", "), to)
	}
	return nil
}

// ensureSession starts the agent's tmux session unless it is running: window 0
// is a shell, and window 1 runs the AI tool's command line, unless you use the
// tool through the chat.
func (m *Manager) ensureSession(ctx context.Context, a state.Agent) error {
	// Only a session about to be made opens the tool's window.
	hasSession := fmt.Sprintf("tmux has-session -t %s 2>/dev/null", session)
	if m.Runtime.UserExec(ctx, a.Instance, m.User.Name, hasSession, nil, io.Discard, io.Discard) != nil {
		m.prepareToolWindow(ctx, a)
	}
	if err := m.writeHeavyShims(ctx, a); err != nil {
		m.logf("%s: %v; its builds and tests won't wait for memory", a.Ref(), err)
	}
	// DO_NOT_TRACK goes into the tmux server's own environment too, so the
	// windows made from here on have it whatever the shell that started the
	// server had: a session that kept running through a pause was started
	// before this daemon wrote it.
	script := fmt.Sprintf("tmux has-session -t %[1]s 2>/dev/null && { tmux set-environment -g DO_NOT_TRACK 1; exit 0; }\ntmux new-session -d -e DO_NOT_TRACK=1 -s %[1]s -n shell -c %[2]s\n", session, shellQuote(a.Worktree))
	window, err := m.toolWindowScript(ctx, a)
	if err != nil {
		return err
	}
	if strings.Contains(window, "BASH_ENV=") {
		if err := m.writeBashEnv(ctx, a); err != nil { // as in ChatCommand
			return err
		}
	}
	script += window
	var out bytes.Buffer
	if err := m.Runtime.UserExec(ctx, a.Instance, m.User.Name, script, nil, &out, &out); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(out.String()))
	}
	return nil
}

// PrepareShell checks that the agent is running and its tmux session exists.
func (m *Manager) PrepareShell(ctx context.Context, a state.Agent) error {
	if err := m.requireRunning(ctx, a); err != nil {
		return err
	}
	return m.ensureSession(ctx, a)
}

// requireRunning returns an actionable error unless the agent is running.
func (m *Manager) requireRunning(ctx context.Context, a state.Agent) error {
	inst, err := m.Runtime.Instance(ctx, a.Instance)
	if err != nil {
		return err
	}
	switch inst.Status {
	case "Running":
		return nil
	case "Frozen":
		return fmt.Errorf("%s is paused: run agentbox resume %s", a.Ref(), a.Ref())
	case "Starting":
		// Starting it again does nothing: a pool's machine waits for a
		// runner to take its placement, which can take minutes.
		return fmt.Errorf("%s's machine is starting: try again once it runs", a.Ref())
	default:
		return fmt.Errorf("%s is %s: run agentbox start %s", a.Ref(), strings.ToLower(inst.Status), a.Ref())
	}
}

// ShellArgs is the command that attaches the terminal to the agent's tmux
// session, as its own user, in its worktree.
func (m *Manager) ShellArgs(a state.Agent) []string {
	return m.Runtime.UserArgs(a.Instance, m.User.Name, shellAttach(a.Worktree), true)
}

// ExecArgs is the command that runs command in the agent's worktree, in a
// login shell as its own user, on a terminal when tty is set: Exec as a
// command to run on this machine, which a pool agent's `agentbox exec` runs.
func (m *Manager) ExecArgs(a state.Agent, command string, tty bool) []string {
	return m.Runtime.UserArgs(a.Instance, m.User.Name, ExecCommand(a.Worktree, command), tty)
}

// RootArgs is the command that runs the bash command as root in the agent's
// machine with plain pipes, as a command to run on this machine: what
// `agentbox ssh-proxy` starts an sshd with, for a machine that isn't on this
// machine's Incus.
func (m *Manager) RootArgs(a state.Agent, command string) []string {
	return m.Runtime.RootArgs(a.Instance, command)
}

// ShellCommand is ShellArgs on Incus, run as incusPath: the incus command that
// attaches a terminal to an agent's tmux session.
func ShellCommand(incusPath, instance, user, worktree string) []string {
	return agentrt.Incus{Client: incus.Client{Bin: incusPath}}.UserArgs(instance, user, shellAttach(worktree), true)
}

// shellAttach is the shell command that attaches to an agent's tmux session,
// or starts it, in its worktree.
func shellAttach(worktree string) string {
	return fmt.Sprintf("tmux new-session -A -s %s -c %s", session, shellQuote(worktree))
}

// ExecCommand is the shell command Exec runs inside the agent.
func ExecCommand(worktree, command string) string {
	return "cd " + shellQuote(worktree) + " && " + command
}

// Exec runs a command in the agent's worktree, in a login shell as the host user.
func (m *Manager) Exec(ctx context.Context, a state.Agent, command string, stdin io.Reader, stdout, stderr io.Writer) error {
	if err := m.requireRunning(ctx, a); err != nil {
		return err
	}
	return m.Runtime.UserExec(ctx, a.Instance, m.User.Name, "cd "+shellQuote(a.Worktree)+" && "+command, stdin, stdout, stderr)
}

// Start boots a stopped agent (or resumes a paused one) and restores its tmux session.
// startedMeanwhile tells whether a start that failed found the machine
// started by something else between Start's look at it and its own start —
// Incus's boot.autostart after a restart, a wake, another resume — which
// Incus refuses with "The instance is already running". That machine is as
// started as this one would have been: Start carries on with it.
func (m *Manager) startedMeanwhile(ctx context.Context, a state.Agent) bool {
	now, err := m.Runtime.Instance(ctx, a.Instance)
	if err != nil || now.Status != "Running" {
		return false
	}
	m.logf("%s's machine was already running when it was started: carrying on with it", a.Ref())
	return true
}

func (m *Manager) Start(ctx context.Context, a state.Agent) (incus.Instance, error) {
	if _, ok := PoolOf(a); ok && m.Pools != nil {
		// Started on purpose: a machine lost later may be replaced again
		// as many times as ReplaceLost allows.
		m.Pools.ResetReplaced(a.Instance)
		if err := m.startOnPool(ctx, a); err != nil {
			return incus.Instance{}, err
		}
		return m.Runtime.Instance(ctx, a.Instance)
	}
	inst, err := m.Runtime.Instance(ctx, a.Instance)
	if err != nil {
		return inst, err
	}
	// An agent made before this is written, running or not: the key takes
	// effect for the next command run in the machine.
	if err := m.devices().SetConfig(ctx, a.Instance, doNotTrackConfig); err != nil {
		return inst, err
	}
	var booted bool
	switch inst.Status {
	case "Running":
	case "Frozen":
		if err := m.Runtime.Resume(ctx, a.Instance); err != nil {
			return inst, err
		}
	default:
		// A machine only changes cgroup when it starts: this is when one an
		// earlier release put in its shared budget moves out of it.
		if err := m.dropOldLimits(ctx, a.Instance); err != nil {
			return inst, err
		}
		if err := m.settleGPU(ctx, a.Instance); err != nil {
			return inst, err
		}
		if err := m.admit(ctx, a); err != nil {
			return inst, err
		}
		release := m.holdNodeModules(a)
		m.nodeModulesSources(ctx, a)
		// A workspace the worktree gained since it was made gets its
		// target/ mounted now, before Cargo writes one through the share.
		m.ensureBuildOutputs(ctx, a)
		m.buildOutputSources(ctx, a)
		m.guardGitDir(ctx, a)
		ClearStaleCgroups(a.Instance)
		err := m.Runtime.Start(ctx, a.Instance)
		release()
		if err != nil && !m.startedMeanwhile(ctx, a) {
			return inst, err
		}
		booted = true
	}
	if inst.Status != "Running" {
		if err := m.Store.SetPausedAt(ctx, a.Project, a.Name, time.Time{}); err != nil {
			m.logf("clearing when %s was paused: %v", a.Ref(), err)
		}
	}
	if inst, err = m.Runtime.WaitReady(ctx, a.Instance, readyTimeout); err != nil {
		return inst, err
	}
	if err := m.EnsureAgentAPI(ctx, a); err != nil {
		return inst, err
	}
	m.ensureGitGuard(ctx, a)
	if booted {
		// EnsureAgentAPI just checked the socket without waiting for the
		// boot (socketHidden, with no wait): right after Incus.Start,
		// systemd's /run tmpfs may not have mounted yet, so the check can
		// find the socket there and miss the tmpfs that hides it moments
		// later. Catch that once booted, without making the caller wait for
		// a boot that can take a while.
		m.goRecheckAgentAPI(ctx, a)
	}
	// Before the tmux session, so its shells and the AI tool start with
	// whatever the agent's secrets are now, not what they were when it stopped.
	if err := m.WriteSecrets(ctx, a); err != nil {
		return inst, err
	}
	// And its skills, which a change made while it was down couldn't reach.
	// A skill that fails to install isn't worth an agent that won't start.
	if err := m.WriteSkills(ctx, a); err != nil {
		m.logf("installing the skills of %s: %v", a.Ref(), err)
	}
	// The same for its env file: an account changed while it was stopped or
	// paused couldn't be written in then, so it's written fresh now, before
	// anything inside reads it.
	if err := m.writeAgentEnv(ctx, a); err != nil {
		return inst, err
	}
	// And the logins and configuration its AI tools read, those of them the
	// home has lost since it was made (homefiles.go).
	if err := m.restoreHomeFiles(ctx, a); err != nil {
		return inst, err
	}
	// The shared package caches, mounted before anything inside installs: an
	// agent made before they existed gets them here.
	m.EnsurePackageCache(ctx, a)
	// And /t's cap, which an agent made before it doesn't have in its fstab.
	m.CapTmp(ctx, a)
	// Same for .gitconfig: an account change while it was down couldn't write
	// the credential helper in either.
	if err := m.writeGitConfig(ctx, a); err != nil {
		return inst, err
	}
	// The same for the project's notes, which may have changed while the
	// machine was down: nothing else rewrites the brief of an agent that
	// already exists. Never let it keep an agent from starting.
	if err := m.writeBrief(ctx, a, inst.IPv4(), m.projectEnvFiles(ctx, a.Project)); err != nil {
		m.logf("couldn't write %s's brief: %v", a.Ref(), err)
	}
	if err := m.ensureSession(ctx, a); err != nil {
		return inst, err
	}
	m.EnsureImageCache(ctx, a)
	m.EnsureDockerOnDemand(ctx, a)
	m.EnsureBrowser(ctx, a)
	return inst, nil
}

// admit waits, when the daemon asks it to, until the VM has the memory to
// boot a's machine.
func (m *Manager) admit(ctx context.Context, a state.Agent) error {
	if m.Admit == nil {
		return nil
	}
	return m.Admit(ctx, a)
}

func (m *Manager) Stop(ctx context.Context, a state.Agent) error {
	defer m.holdNodeModules(a)()
	// Read while it runs, for its Node.js ABI.
	installs := m.nodeModulesInstalls(ctx, a, true)
	if err := m.Runtime.StopWithin(ctx, a.Instance, 30*time.Second); err != nil {
		if err := m.Runtime.ForceStop(ctx, a.Instance); err != nil {
			return err
		}
	}
	if _, ok := PoolOf(a); ok {
		m.stoppedOnPool(ctx, a)
	}
	// For "remove stopped agents' machines", which counts its days from here.
	if err := m.Store.SetStoppedAt(ctx, a.Project, a.Name, time.Now()); err != nil {
		m.logf("recording when %s was stopped: %v", a.Ref(), err)
	}
	m.releaseNodeModules(a, installs)
	return nil
}

// Pause freezes every process in the agent. It keeps its memory but uses no
// CPU. PausedAt is set to now, so "auto-stop idle agents" counts it as idle
// from this moment rather than from whatever it was last doing before.
func (m *Manager) Pause(ctx context.Context, a state.Agent) error {
	if err := m.Runtime.Pause(ctx, a.Instance); err != nil {
		return err
	}
	if err := m.Store.SetPausedAt(ctx, a.Project, a.Name, time.Now()); err != nil {
		m.logf("recording when %s was paused: %v", a.Ref(), err)
	}
	return nil
}

func (m *Manager) Resume(ctx context.Context, a state.Agent) error {
	if err := m.Runtime.Resume(ctx, a.Instance); err != nil {
		return err
	}
	if err := m.Store.SetPausedAt(ctx, a.Project, a.Name, time.Time{}); err != nil {
		m.logf("clearing when %s was paused: %v", a.Ref(), err)
	}
	return nil
}

type DestroyOptions struct {
	Force bool // discard uncommitted changes
	// DeleteBranch deletes the agent's local branch whatever it holds. Left
	// false, the branch still goes when losing it loses nothing (see
	// BranchDisposable), and stays otherwise.
	DeleteBranch bool
	// DeleteMedia removes the agent's screenshots, recordings, reports, logs
	// and notes along with everything else. Left false, the default, they
	// survive the agent: they're often the best proof of what it did, and
	// deleting is the one part of a destroy that can't be undone. Kept media
	// still expires on its own, per the installation's media retention —
	// which, set to immediately, deletes it here as if this were set.
	// Favorites are kept either way, until deleted by hand.
	DeleteMedia bool
	// PR is the agent's pull request, as the caller found it, kept with the
	// archived agent; zero for none.
	PR state.ArchivedPR
	// Archived, when set, is called the moment the agent is a past agent,
	// before its worktree is removed, so the caller can say so at once.
	Archived func()
}

// worktreeExists reports whether path may still hold a worktree: anything but
// a path that is certainly not there.
func worktreeExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// BranchDisposable reports whether an agent's local branch holds nothing
// that isn't somewhere else: it is merged into the branch the agent was made
// from or the project's current one, here or on a remote, or a remote has the
// branch at the very same commit. An agent that never committed is merged by
// definition.
func BranchDisposable(repo gitrepo.Repo, a state.Agent) bool {
	return repo.MergedInto(a.Branch, a.BaseRef, repo.CurrentBranch()) || repo.OnRemote(a.Branch)
}

// Destroy deletes the agent's instance, snapshots and worktree, and keeps the
// agent as archived (state.ArchiveAgent): its record, its chat and the
// pictures in it stay until the user deletes it (DeleteArchived). Its branch,
// with every commit the agent made, stays unless DeleteBranch is set or
// BranchDisposable says nothing would be lost. Its media stays too, findable
// in the project's media view, unless DeleteMedia is set or the media
// retention is immediately; its favorites stay whatever happens.
func (m *Manager) Destroy(ctx context.Context, a state.Agent, opts DestroyOptions) error {
	if a.Status == state.AgentQueued {
		// Nothing was made for it yet: no machine, worktree or branch.
		return m.Store.RemoveAgent(ctx, a.Project, a.Name)
	}
	_, repo, err := m.project(ctx, a.Project)
	if err != nil {
		return err
	}
	if !opts.Force {
		// A status git couldn't read is no proof of a clean worktree: the
		// machine out of files (ENFILE) once read that way about agents with
		// thousands of lines of work. Only a worktree that isn't there is.
		switch dirty, err := gitrepo.Dirty(a.Worktree); {
		case err != nil && worktreeExists(a.Worktree):
			return fmt.Errorf("%s: can't tell whether it has uncommitted changes (%v): try again, or use --force to discard any", a.Ref(), err)
		case err == nil && dirty:
			return fmt.Errorf("%s has uncommitted changes: commit them in the agent, or use --force to discard them", a.Ref())
		}
	}

	// From here on the agent is going: List leaves it out, so nothing shows a
	// row whose machine is half deleted as "missing" while this runs. A
	// failure before the machine is gone puts it back as it was.
	if err := m.Store.SetAgentStatus(ctx, a.Project, a.Name, state.AgentDestroying); err != nil {
		return err
	}
	restore := func(err error) error {
		if serr := m.Store.SetAgentStatus(context.WithoutCancel(ctx), a.Project, a.Name, a.Status); serr != nil {
			m.logf("Putting %s back as %s: %v", a.Ref(), a.Status, serr)
		}
		return err
	}
	inst, err := m.Runtime.Instance(ctx, a.Instance)
	// Read before the worktree is emptied: which lockfiles its node_modules
	// were installed from, kept once the machine is gone.
	installs := m.nodeModulesInstalls(ctx, a, err == nil && inst.Status == "Running")
	switch {
	case err == nil:
		// A pool's machine goes with its pod: nothing in it needs emptying
		// first, and nothing of it is left behind here.
		cleared := inst.Status == "Running" && !agentrt.IsRemote(m.Runtime, a.Instance)
		if cleared {
			m.clearWorktree(ctx, a)
		} else {
			m.handBackNodeModules(ctx, a)
		}
		m.logf("Deleting instance %s", a.Instance)
		if delErr := m.Runtime.Delete(ctx, a.Instance); delErr != nil {
			// The instance may have been destroyed by an earlier attempt, or
			// concurrently, between the check above and this call. Only a
			// delete that still finds something there is a real failure.
			if _, checkErr := m.Runtime.Instance(ctx, a.Instance); !errors.Is(checkErr, agentrt.ErrNotFound) {
				if cleared {
					// Its commits are on its branch; what the worktree held
					// besides is gone, and git can't read it any more.
					delErr = fmt.Errorf("%s's worktree is already emptied, but deleting its machine failed (%w): destroy it again with --force", a.Ref(), delErr)
				}
				return restore(delErr)
			}
			m.logf("Instance %s was already gone: %v", a.Instance, delErr)
		}
	case !errors.Is(err, agentrt.ErrNotFound):
		return restore(err)
	}
	// Now, with the machine gone and before the agent is archived: from
	// then on its directories are a gone agent's, which a trim removes.
	m.keepNodeModules(a, installs)

	// The machine is gone, so the agent is a past agent now, before the
	// worktree, which can take minutes to delete on a slow disk, or fail on
	// files container root left behind. Archiving after it left a row with
	// no machine behind for all that time — the sidebar's "missing" — and
	// for good when it failed. What is left over is only disk: it is logged,
	// and doesn't fail a destroy that has already happened.
	if err := m.Store.ArchiveAgent(context.WithoutCancel(ctx), a, "", opts.PR, time.Now()); err != nil {
		return err
	}
	if opts.Archived != nil {
		opts.Archived()
	}
	if _, ok := PoolOf(a); ok && m.Pools != nil {
		m.keepPoolWIP(context.WithoutCancel(ctx), repo, a)
		m.forgetOnPool(context.WithoutCancel(ctx), repo, a, opts.DeleteBranch)
	}
	m.removeLeftovers(context.WithoutCancel(ctx), repo, a, opts)
	return nil
}

// shareRoom is ShareRoom, when set.
func (m *Manager) shareRoom(ctx context.Context, what string) {
	if m.ShareRoom != nil {
		m.ShareRoom(ctx, what)
	}
}

// shareBusy is ShareBusy, when set.
func (m *Manager) shareBusy() bool { return m.ShareBusy != nil && m.ShareBusy() }

// removeLeftovers is what Destroy clears once the agent is archived: its
// worktree, its branch when nothing would be lost, and its media when asked.
func (m *Manager) removeLeftovers(ctx context.Context, repo gitrepo.Repo, a state.Agent, opts DestroyOptions) {
	// A pool agent's worktree was in its pod, and its path names nothing
	// here: removing it would remove whatever is there instead.
	if _, onPool := PoolOf(a); !onPool {
		// Its files, uncommitted ones too, stay restorable after its branch
		// and worktree go (restore.go).
		m.keepWorktree(repo, a)
		m.logf("Removing worktree %s", a.Worktree)
		if m.WorktreeTrashed != nil && m.trashWorktree(repo, a) {
			m.WorktreeTrashed()
		} else {
			m.shareRoom(ctx, "removing "+a.Ref()+"'s worktree")
		}
		if err := repo.RemoveWorktree(a.Worktree); err != nil {
			m.logf("Removing worktree %s: %v", a.Worktree, err)
		}
	}
	deleteAgentRefs(repo, a.Name)
	if a.Branch != "" && repo.BranchExists(a.Branch) {
		switch {
		case opts.DeleteBranch:
			if err := repo.DeleteBranch(a.Branch); err != nil {
				m.logf("Deleting branch %s: %v", a.Branch, err)
			}
		case BranchDisposable(repo, a):
			// Nobody asked for this, so a branch git won't delete — checked
			// out in the project's own checkout, say — is no reason to fail
			// a destroy that has already taken the machine.
			if err := repo.DeleteBranch(a.Branch); err != nil {
				m.logf("Keeping branch %s: %v", a.Branch, err)
			} else {
				m.logf("Deleted branch %s: nothing on it is only here", a.Branch)
			}
		default:
			m.logf("Keeping branch %s: it has commits that aren't merged or pushed", a.Branch)
		}
	}
	if retention, err := m.Store.MediaRetention(ctx); err == nil && retention == api.MediaRetentionImmediately {
		opts.DeleteMedia = true
	}
	if opts.DeleteMedia {
		if err := m.deleteAgentMedia(ctx, a); err != nil {
			m.logf("Deleting %s's media: %v", a.Ref(), err)
		}
	} else if err := m.keepAgentMedia(ctx, a); err != nil {
		m.logf("Keeping %s's media: %v", a.Ref(), err)
	}
}

// DeleteArchived forgets an archived agent for good: its record, its chat and
// the pictures sent in it, and the WIP ref Destroy kept to restore it from.
// Its media and branch are left as they are: the media has its own
// retention, and the branch is git's.
func (m *Manager) DeleteArchived(ctx context.Context, project, name string) error {
	if err := m.Store.DeleteArchivedAgent(ctx, project, name); err != nil {
		return err
	}
	_ = os.RemoveAll(m.Paths.ChatImages(project, name))
	if _, repo, err := m.project(ctx, project); err == nil {
		ForgetKept(repo, name)
	}
	return nil
}

// clearWorktree stops everything the agent's user runs in its machine (a
// browser, dev servers) and empties its worktree from inside, as root, which
// can delete what container root left there too. That's one pass over the
// worktree, which on a Mac is a walk through its share: handing every file
// back first (handBackFiles) and deleting them all again from the VM was
// two, node_modules and all, with the browser still rendering meanwhile.
// It stays on the worktree's filesystem: a mount the agent made inside it
// isn't its to empty. What it leaves is removed from the VM after
// (removeLeftovers).
func (m *Manager) clearWorktree(ctx context.Context, a state.Agent) {
	m.logf("Stopping %s and emptying its worktree", a.Ref())
	// Its node_modules on the VM's disk are kept or deleted from the VM
	// after, by a daemon that may not be root: what container root made in
	// them (sudo npm, Docker) is handed back to the user first. Only them:
	// they're on the VM's disk, not a walk through the share.
	script := `pkill -KILL -u "$1"; find "$2" -xdev -mindepth 1 -delete`
	args := []string{strconv.Itoa(m.User.UID), a.Worktree}
	if mounts := m.nodeModulesMounts(a); len(mounts) > 0 {
		script += `; owner=$3; shift 3; for d; do chown -R "$owner" "$d"; done`
		args = append(append(args, fmt.Sprintf("%d:%d", m.User.UID, m.User.GID)), mounts...)
	}
	_, _ = m.Runtime.Exec(ctx, a.Instance, append([]string{"sh", "-c", script, "sh"}, args...)...)
}

// handBackFiles gives files that container root created in the worktree
// (Docker bind mounts, sudo) back to the host user, so git and the host can
// manage them. It only works while the agent is running.
func (m *Manager) handBackFiles(ctx context.Context, a state.Agent) {
	_, _ = m.Runtime.Exec(ctx, a.Instance, "chown", "-R", fmt.Sprintf("%d:%d", m.User.UID, m.User.GID), a.Worktree)
}

// Status is an agent plus its live instance state.
type Status struct {
	state.Agent
	State string // running, stopped, paused, initializing (create job still running), incomplete (unfinished create, nothing running) or missing
	IP    string
	// StartedAt is when Incus last started its machine; zero when unknown.
	StartedAt time.Time
	// PoolQueue is where a pool agent's machine is in its pool's queue, while
	// it waits there for a runner; nil otherwise.
	PoolQueue *pool.Queue
	// PoolRunner is the runner pod a pool agent's machine has, once one took
	// its placement; nil otherwise.
	PoolRunner *pool.Runner
}

func (m *Manager) List(ctx context.Context, project string) ([]Status, error) {
	agents, err := m.Store.Agents(ctx, project)
	if err != nil || len(agents) == 0 {
		return nil, err
	}
	instances, err := m.Runtime.Instances(ctx)
	if err != nil {
		return nil, err
	}
	return m.statuses(ctx, agents, instances)
}

// ListFrom is List(ctx, "") from a listing of Incus's instances already
// taken (a UsageSample's), rather than asking Incus for another.
func (m *Manager) ListFrom(ctx context.Context, instances []incus.Instance) ([]Status, error) {
	agents, err := m.Store.Agents(ctx, "")
	if err != nil || len(agents) == 0 {
		return nil, err
	}
	return m.statuses(ctx, agents, instances)
}

func (m *Manager) statuses(ctx context.Context, agents []state.Agent, instances []incus.Instance) ([]Status, error) {
	var err error
	byName := make(map[string]incus.Instance, len(instances))
	for _, inst := range instances {
		byName[inst.Name] = inst
	}
	// creating is looked up once per project, lazily: most projects have
	// nothing mid-create, and one query tells every agent of a project apart
	// from an interrupted create with no job left running. It is keyed by the
	// agent's own project because List("") spans all of them, and the create
	// job's target is the project it creates in.
	creatingIn := map[string]bool{}
	statuses := make([]Status, 0, len(agents))
	for _, a := range agents {
		s := Status{Agent: a, State: "missing"}
		switch {
		case a.IsLead():
			// No machine to look up: the lead is ready once its worktree is there.
			s.State = "host"
			if _, err := os.Stat(a.Worktree); err != nil {
				s.State = "missing"
			}
		default:
			if inst, ok := byName[a.Instance]; ok {
				s.State, s.IP, s.StartedAt = displayState(inst.Status), inst.IPv4(), inst.LastUsedAt
			}
		}
		if a.Status == state.AgentQueued {
			s.State = state.AgentQueued // no machine yet, and none looked for
		}
		if m.Pools != nil && a.Placement != "" {
			if q, ok := m.Pools.Queued(a.Instance); ok {
				s.PoolQueue = &q
			}
			if run, ok := m.Pools.Runner(a.Instance); ok {
				s.PoolRunner = &run
			}
		}
		if a.Status == state.AgentDestroying {
			// Its machine is being deleted, and it is a past agent the moment
			// that's done: never a row with no machine, "missing".
			continue
		}
		if a.Status == state.AgentCreating {
			creating, ok := creatingIn[a.Project]
			if !ok {
				creating, err = m.Store.HasRunningJob(ctx, "create", a.Project)
				if err != nil {
					return nil, err
				}
				creatingIn[a.Project] = creating
			}
			s.State = "incomplete"
			if creating {
				s.State = "initializing"
			} else if cur, err := m.Store.Agent(ctx, a.Project, a.Name); err == nil && cur.Status != state.AgentCreating {
				// The create job finished between reading the agents and
				// asking after its job: the agent is ready now, not
				// unfinished, so read it as any other.
				s.State = "missing"
				if inst, ok := byName[a.Instance]; ok {
					s.State, s.IP = displayState(inst.Status), inst.IPv4()
				}
			}
		}
		statuses = append(statuses, s)
	}
	return statuses, nil
}

func displayState(status string) string {
	if status == "Frozen" {
		return "paused"
	}
	return strings.ToLower(status)
}

// Diff shows everything the agent changed from its base, onto the branches
// in onto when given, its pull request's base (gitrepo.DiffBase): commits,
// uncommitted edits and untracked files.
func (m *Manager) Diff(a state.Agent, onto []string, stat bool, paths ...string) (string, error) {
	if _, ok := PoolOf(a); ok {
		// Its worktree is in its pod, if it has one at all: its pushed branch.
		p, err := m.Store.Project(context.Background(), a.Project)
		if err != nil {
			return "", err
		}
		return BranchDiff(p.Root, a, onto, stat, paths...)
	}
	return gitrepo.DiffWorktree(a.Worktree, gitrepo.DiffBase(a.Worktree, a.BaseRef, a.BaseCommit, onto...), stat, paths...)
}

// DiffFiles is Diff's files with their line counts and none of their
// patches, for a list to pick from (the review's diff, one file at a time).
func (m *Manager) DiffFiles(a state.Agent, onto []string) ([]gitrepo.FileStat, error) {
	if _, ok := PoolOf(a); ok {
		p, err := m.Store.Project(context.Background(), a.Project)
		if err != nil {
			return nil, err
		}
		rev := "refs/heads/" + a.Branch
		if a.Branch == "" || !(gitrepo.Repo{Root: p.Root}).BranchExists(a.Branch) {
			return nil, nil
		}
		base := gitrepo.DiffBaseAt(p.Root, rev, a.BaseRef, a.BaseCommit, onto...)
		if base == "" {
			return nil, nil
		}
		return gitrepo.NumstatRevs(p.Root, base, rev)
	}
	return gitrepo.NumstatWorktree(a.Worktree, gitrepo.DiffBase(a.Worktree, a.BaseRef, a.BaseCommit, onto...))
}

// Since is what a's work changed after base, a commit its branch was at
// (round two of a review, L3): the diff from base to its work now (its
// worktree, or a pool agent's pushed branch), the files with their counts,
// and the commits since, newest first, at most limit. ancestor is false when
// base isn't in the branch any more, rebased or forced away, so the commits
// are those base doesn't have and the diff is tree against tree.
func (m *Manager) Since(a state.Agent, base string, limit int, withDiff bool) (diff string, files []gitrepo.FileStat, commits []gitrepo.Commit, ancestor bool, err error) {
	dir, rev := a.Worktree, "HEAD"
	if _, ok := PoolOf(a); ok {
		p, err := m.Store.Project(context.Background(), a.Project)
		if err != nil {
			return "", nil, nil, false, err
		}
		dir, rev = p.Root, "refs/heads/"+a.Branch
		if a.Branch == "" || !(gitrepo.Repo{Root: p.Root}).BranchExists(a.Branch) {
			return "", nil, nil, false, fmt.Errorf("%s has no branch %q here", a.Ref(), a.Branch)
		}
	}
	if !gitrepo.HasCommit(dir, base) {
		return "", nil, nil, false, fmt.Errorf("the commit %s was at is gone", a.Branch)
	}
	if rev == "HEAD" {
		files, err = gitrepo.NumstatWorktree(dir, base)
		if err == nil && withDiff {
			diff, err = gitrepo.DiffWorktree(dir, base, false)
		}
	} else {
		files, err = gitrepo.NumstatRevs(dir, base, rev)
		if err == nil && withDiff {
			diff, err = gitrepo.DiffRevs(dir, base, rev, false)
		}
	}
	if err != nil {
		return "", nil, nil, false, err
	}
	if commits, err = gitrepo.LogSince(dir, base, rev, limit); err != nil {
		return "", nil, nil, false, err
	}
	return diff, files, commits, (gitrepo.Repo{Root: dir}).IsAncestor(base, rev), nil
}

func (m *Manager) logf(format string, args ...any) {
	if m.Log != nil {
		_, _ = fmt.Fprintf(m.Log, "==> "+format+"\n", args...)
	}
}

func copyFiles(srcRoot, dstRoot string, rel []string) error {
	for _, r := range rel {
		src, dst := filepath.Join(srcRoot, r), filepath.Join(dstRoot, r)
		info, err := os.Stat(src)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, content, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

// gitConfig builds an agent's ~/.gitconfig: its git identity (GitIdentity), and, when it has a GitHub account, what `gh auth setup-git`
// would set up itself — a credential helper that resolves GH_TOKEN, and
// rewriting git@github.com: and ssh://git@github.com/ remotes to HTTPS, since
// an agent gets a token but never an SSH key. It's written whole every time
// (configure, Start, SetGitHubAccount) so losing the account removes this
// config again rather than leaving it stale. hooksPath is where the hooks
// that take the AI tools' credit out of commits are (writeGitHooks), or "" to
// leave git's hooks where they are.
func gitConfig(name, email string, hasGitHub bool, hooksPath string) string {
	if !hasGitHub {
		return gitConfigWith(name, email, "", hooksPath)
	}
	return gitConfigWith(name, email, "!gh auth git-credential", hooksPath)
}

// gitConfigWith is gitConfig with the github.com credential helper spelled out,
// already encoded as a git config value; "" leaves GitHub out altogether.
func gitConfigWith(name, email, helper, hooksPath string) string {
	var b strings.Builder
	if name != "" && email != "" {
		fmt.Fprintf(&b, "[user]\n\tname = %s\n\temail = %s\n", gitQuote(name), gitQuote(email))
	}
	if hooksPath != "" {
		fmt.Fprintf(&b, "[core]\n\thooksPath = %s\n", gitQuote(hooksPath))
	}
	// The repository's .git is read-only in here but for what commits,
	// fetches and pushes write (gitguard.go): git push -u can't record an
	// upstream, which autoSetupRemote makes up for, and gc can't run.
	b.WriteString("[push]\n\tautoSetupRemote = true\n[gc]\n\tauto = 0\n[maintenance]\n\tauto = false\n")
	if helper != "" {
		fmt.Fprintf(&b, `[credential "https://github.com"]
	helper =
	helper = %s
[url "https://github.com/"]
	insteadOf = git@github.com:
	insteadOf = ssh://git@github.com/
`, helper)
	}
	return b.String()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func gitQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
