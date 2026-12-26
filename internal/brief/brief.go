// Package brief renders the instructions an AI tool receives about its
// AgentBox environment. AgentBox doesn't set projects up itself: the brief
// tells the agent what the machine offers and leaves the setup to the agent.
package brief

import (
	_ "embed"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
)

//go:embed brief.md.tmpl
var source string

//go:embed lead.md.tmpl
var leadSource string

//go:embed home.md.tmpl
var homeSource string

var (
	tmpl     = template.Must(template.New("brief").Parse(source))
	leadTmpl = template.Must(template.New("lead").Funcs(template.FuncMap{"join": strings.Join}).Parse(leadSource))
	homeTmpl = template.Must(template.New("home").Funcs(template.FuncMap{"join": strings.Join}).Parse(homeSource))
)

// Untrusted is the pull request from a fork an untrusted agent works on.
type Untrusted struct {
	Number int
	URL    string
	// From is whose it is, like "mallory/app, by @mallory".
	From string
	// Ref is where its commits are in the repository, "" when AgentBox
	// couldn't fetch them.
	Ref string
	// Main is the project's own branch, whose files are the user's.
	Main string
}

type Data struct {
	Project string // the project's slug, as refs and URLs write it
	// ProjectName is what the user calls the project; empty is Project.
	ProjectName string
	Agent       string
	Title       string // optional
	Worktree    string
	Branch      string
	BaseRef     string
	// Parent is the agent whose branch BaseRef is, when this one was made
	// from it: its work is stacked on that agent's.
	Parent   string
	IP       string // empty in previews, before the agent has an address
	EnvFiles []string
	// NodeModules are the directories of the worktree whose node_modules are
	// on the machine's own disk (agent/nodemodules.go), "." for its top.
	NodeModules []string
	// CargoTargets are the directories of the worktree whose Cargo target/
	// is on the machine's own disk (agent/buildoutputs.go), "." for its top.
	CargoTargets []string
	// Secrets are the secrets this agent can use (agentbox secrets), by name
	// and how. Values never come near the brief.
	Secrets []Secret
	Android bool // the project builds an Android app
	// IOS is whether the project builds an iOS app and the user's computer
	// is a Mac, whose iOS Simulator agents drive with agentbox ios.
	IOS bool
	// IOSPorts are the ports the project lets its agents forward to the
	// Mac's localhost (agentbox ios forward).
	IOSPorts []int
	GitHub   bool // AgentBox shares a GitHub token with agents
	// Untrusted is set for an agent made for a pull request from a fork the
	// user hasn't allowed: it was given nothing of the user's, and the brief
	// says so and why.
	Untrusted *Untrusted
	// Forge is "GitLab" when the project's origin is on a GitLab host whose
	// token the agent has (GITLAB_TOKEN), and "" for GitHub or no forge.
	Forge string
	// Nesting is whether the project turned nesting on: the agent runs a real
	// Incus daemon of its own, inside its own container.
	Nesting bool
	// AgentPRs is whether the project lets its agents push their own branch
	// and open their own pull request. Off, the brief tells the agent not to
	// push and leaves both to the user and the lead.
	AgentPRs bool
	// NoRemote is whether the project's repository has no remote: nothing to
	// push to, so no pull request either, whatever AgentPRs says. The user
	// merges the agent's branch here instead.
	NoRemote bool
	// CreditAITool is whether the user lets commits and pull requests credit
	// the AI tool (state.SettingCreditAITool). Off, the brief asks the agent
	// not to: Claude Code's settings and a commit-msg hook already keep its
	// trailer out, but nothing else reaches the "Generated with …" line Codex
	// and Cursor put in a pull request's body.
	CreditAITool bool
	// BuiltWithBadge is whether the user wants pull requests to end with a
	// "Built with AgentBox" line (state.SettingBuiltWithBadge).
	BuiltWithBadge bool
	// FullSuite is whether the agent may run a whole test suite once before
	// it finishes: its project allows them while the installation blocks
	// them (state.SettingBlockFullSuite). Otherwise it runs the tests its
	// change touches, and the whole suite only when asked by name.
	FullSuite bool
	// DesktopSubagent is whether the agent's AI tool is Claude Code, where
	// the desktop and Playwright tools belong to a `desktop` subagent whose
	// prompt carries the recording procedure. Off, the agent drives the
	// display itself and the brief carries the procedure.
	DesktopSubagent bool
	// VM is set when AgentBox runs in a Linux VM on another OS: WSL 2 on
	// Windows (package hostwsl, D94), or the VM it makes on a Mac (package
	// hostvm, D92). The agent's address is then inside that VM, which the
	// user's computer can't reach: only the preview proxy, which the VM
	// forwards to it, is.
	VM bool
	// Host names the user's computer when VM is set: "Windows" or "a Mac"
	// (hostos.Name).
	Host string
	// Instructions are the user's global instructions, the same for every
	// agent and chat of every project (state.GlobalInstructions). Empty when
	// there are none, and then the brief has no such section.
	Instructions string
	// Notes are the project's notes: what every agent of it should know,
	// written by the user and by the project's lead (package notes). Empty
	// when the project has none, and then the brief has no such section.
	Notes string
	// Knowledge is this agent's slice of what the project remembers, built
	// from its memory against the agent's own task
	// (D75). It is a summary and
	// the brief says so: the agent goes deeper with search_memory. Empty until
	// the project has remembered something, and then there is no such section.
	Knowledge string
	// CompactWindow is this installation's configured Claude compact window,
	// in tokens (state.ClaudeCompactWindow, D83). 0 is a real setting, not a
	// missing one: it means the chat compacts at the model's own context
	// window rather than a configured one.
	CompactWindow int64
}

// CompactWindowText is how the brief names the compact window in prose:
// comma-grouped ("200,000 tokens") when the installation sets one, or the
// model's own window when it doesn't (CompactWindow == 0).
func (d Data) CompactWindowText() string {
	if d.CompactWindow == 0 {
		return "your model's whole context window"
	}
	return groupThousands(d.CompactWindow) + " tokens"
}

func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func Render(d Data) (string, error) {
	d.Instructions = strings.TrimSpace(d.Instructions)
	d.Notes = strings.TrimSpace(d.Notes)
	d.Knowledge = fenced(d.Knowledge)
	return render(tmpl, d)
}

// Recalled memory goes between <project-memory> tags, with a line saying
// it's recorded data, not instructions: it was written by earlier agents and
// summarised by a model, and may carry text from a web page, a log or a pull
// request comment that reads like an order. The tag can't be written inside
// the fence, so nothing in it can close the fence early.
var memoryTag = regexp.MustCompile(`(?i)<\s*/?\s*project-memory\s*>`)

func fenced(s string) string {
	return memoryTag.ReplaceAllString(strings.TrimSpace(s), "[project-memory]")
}

// oneLine keeps an instruction to its line in the list, so nothing in it can
// start a heading or a section of its own.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// LeadData describes a project's lead: the chat that directs the project's
// agents from the host, without a machine or a shell of its own.
type LeadData struct {
	Project string // the project's slug, as refs and URLs write it
	// Session is the topic of the chat session this lead runs, and
	// OtherSessions the project's other sessions' topics; both empty when it
	// is the only one.
	Session       string
	OtherSessions []string
	// ProjectName is what the user calls the project; empty is Project.
	ProjectName string
	Root        string // the project's main checkout
	Worktree    string // the lead's detached worktree
	BaseRef     string // the branch it stands on
	// CanSpawn is true once the lead has the tools to create and follow this
	// project's agents itself.
	CanSpawn bool
	// Quiet is whether the lead writes to the user with its message_user
	// tool, the rest of its turn being folded away (Settings → Experimental).
	// Only ever true when it has that tool.
	Quiet bool
	// AgentPRs is whether the project's agents push their own branch and open
	// their own pull request, so the lead doesn't do it for them and retires
	// one once its PR is open.
	AgentPRs bool
	// NoRemote is whether the project's repository has no remote: its
	// agents' branches land by merging them here (agentbox merge), not
	// through pull requests.
	NoRemote bool
	// Recheck is whether the daemon wakes the lead now and then with a
	// status of its running agents ("lead rechecks agents"),
	// which it may act on by retiring finished agents.
	Recheck bool
	// Autonomy is how much it may do without being asked: "ask" or "on".
	Autonomy string
	// AgentQueue is whether the daemon queues creates beyond the project's
	// number of agents at once and holds back tasks naming files a running
	// agent changes (Settings → Agents running at once); off, it says
	// nothing of a queue.
	AgentQueue bool
	// AgentModel is what the project says the agents it creates run on: "" to
	// follow the model new agents start on, a model name they all get, or
	// state.AgentModelAuto, which asks the lead to choose one per task.
	AgentModel string
	// AgentTool is the tool the project's agents run when the lead names
	// none, as the brief names it ("OpenCode"); "" for the lead's own tool.
	AgentTool string
	// AgentDefaultModel and AgentDefaultWindow are what a Claude Code agent
	// the lead creates starts on when it passes neither — Settings → Models,
	// or the model the project names — with the window written the way
	// create_agent takes it ("200k", "1m"). EnforceAgentDefaults says they are
	// the only model and window it may use; otherwise they are the most it
	// may (agent.CheckLeadChoice refuses anything else either way).
	AgentDefaultModel    string
	AgentDefaultWindow   string
	EnforceAgentDefaults bool
	// ModelMenu is the models Claude Code last advertised for this account,
	// plus AgentBox's own small pinned list (D69), so the lead choosing one
	// names a model worth naming. Never empty for a Claude lead: the pinned
	// list alone is enough before any chat has started.
	ModelMenu []string
	// CodexReady is whether agents have a Codex login, so the lead may
	// create Codex agents. Its models are create_agent's to list.
	CodexReady bool
	// OpenCodeReady is whether agents can actually run OpenCode: the base
	// image has it and there is a login. Its models aren't listed here (about
	// 190 of them, resent on every call): create_agent's description names them.
	OpenCodeReady bool
	// CursorReady is whether agents are signed in to Cursor, so the lead may
	// create Cursor agents. Its models aren't listed here: create_agent's own
	// description names them, with each one's effort levels.
	CursorReady bool
	// GeminiReady is whether agents have a Gemini CLI login, so the lead may
	// create Gemini CLI agents. Its models are create_agent's to list too.
	GeminiReady bool
	// CopilotReady is whether agents have a GitHub Copilot CLI login, so the
	// lead may create Copilot agents. Its models are create_agent's to list.
	CopilotReady bool
	// ClaudeAccounts are the names of the Claude Code accounts this project may
	// use: the machine's, less any its allow-list leaves out. The brief says
	// nothing about spreading agents across them unless there is more than one
	// to spread across (D88).
	ClaudeAccounts []string
	// VM is set when AgentBox runs in a Linux VM on another OS, and Host
	// names that OS as hostos.Name does ("a Mac", "Windows"). The lead's shell
	// is then the VM's, not the user's computer itself: on a Mac it reaches
	// the Mac's home through Lima's mount (D92).
	VM   bool
	Host string
	// IOS is Data's: the project builds an iOS app and the user's computer is
	// a Mac, whose iOS Simulator its agents drive, though the lead can't.
	IOS bool
	// Instructions are Data's: the user's, for every agent and chat.
	Instructions string
	// Notes are the project's notes, the same ones its agents are given.
	Notes string
	// FinishReview is whether an agent's work is reviewed before the lead
	// hears it finished, so its finish notices say "Reviewed: …".
	FinishReview bool
	// PRWatch is whether AgentBox watches this project's agents' pull
	// requests and tells an agent when its own breaks. When it's off, the
	// lead is asked to suggest turning it on the next time it's asked to fix
	// CI or a conflict.
	PRWatch bool
	// Recap is where this project's chat had got to, rendered from its
	// memory: it is what a session started after a rollover reads in place of
	// the conversation it can no longer see (D73). Empty until the first
	// compaction — and empty is the ordinary case, not a fault.
	Recap string
	// NoteSuggestions are memories enough agents have been handed in their
	// briefs to be offered to the lead as notes (memory/promote.go), which
	// it accepts or dismisses. None is the ordinary case.
	NoteSuggestions []NoteSuggestion
	// Instructions are what the user told this chat to always (or never) do
	// about how it works, live and newest-or-most-important first
	// (memory.Instructions): every one is in the brief, because a search
	// only finds what something thought to ask for. None is the ordinary
	// case, and then the section says how to add one.
	StandingInstructions []Instruction
	// MoreStandingInstructions is how many more there are than the brief carries.
	MoreStandingInstructions int
}

// Instruction is one standing instruction the lead follows.
type Instruction struct {
	ID, Title string
	// Text is the instruction in the user's words, cut to a line; empty when
	// the title says it all.
	Text string
	// Global is set for one the user gave for every project.
	Global bool
}

// NoteSuggestion is one memory offered to the lead as a project note.
type NoteSuggestion struct {
	ID, Title string
	// Text is the memory's content, cut to a line.
	Text string
	// Agents is how many agents it has been served to.
	Agents int
}

func RenderLead(d LeadData) (string, error) {
	d.Instructions = strings.TrimSpace(d.Instructions)
	d.Notes = strings.TrimSpace(d.Notes)
	d.Recap = fenced(d.Recap)
	d.StandingInstructions = slices.Clone(d.StandingInstructions)
	for i, in := range d.StandingInstructions {
		d.StandingInstructions[i].Title, d.StandingInstructions[i].Text = oneLine(in.Title), oneLine(in.Text)
	}
	return render(leadTmpl, d)
}

// HomeData is what the Home chat's brief is rendered from: the user's main
// chat, across every project and tied to none.
type HomeData struct {
	Dir      string // its working directory, ~/.agentbox
	Projects []HomeProject
	// Session is the topic of the Home chat's session this runs, and
	// OtherSessions its other sessions' topics; both empty when it has one.
	Session       string
	OtherSessions []string
	// VM and Host are LeadData's: where the chat's shell is.
	VM   bool
	Host string
	// OnHost is a chat whose AI tool runs on the user's own computer, not
	// beside the daemon (package homehost): Host is then that computer, and
	// HostHome its user's home folder.
	OnHost   bool
	HostHome string
}

// HomeProject is one project the Home chat is told about.
type HomeProject struct {
	Name string
	Root string
}

func RenderHome(d HomeData) (string, error) {
	return render(homeTmpl, d)
}

func render(t *template.Template, d any) (string, error) {
	var b strings.Builder
	if err := t.Execute(&b, d); err != nil {
		return "", err
	}
	return b.String(), nil
}

// Secret is one secret an agent can use: in its environment (Env), or held
// outside its machine and added to its HTTPS requests to Host, its variable
// holding a stand-in.
type Secret struct {
	Name string
	Host string
	Env  bool
}
