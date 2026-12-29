// Package api defines the AgentBox daemon's HTTP API: the JSON types it
// exchanges and a client for them. The daemon serves it on a unix socket; the
// CLI and the desktop app are both clients.
package api

import (
	"encoding/json"
	"time"

	"agentbox/hubapi"
)

// LeadName is the reserved agent name of a project's chat. Its ref,
// "<project>/lead", and the bare project name mean the same conversation.
const LeadName = "lead"

// HomeProject is the key the Home chat — the user's main chat, across every
// project — is kept under, in place of a project's name: its chat is at
// /v1/projects/_home/chat and its ref is "_home/lead". No project can be
// called this (state.HomeProject).
const HomeProject = "_home"

// AgentModelAuto is the Project.AgentModel that asks a project's chat to
// choose a model for each agent it creates, from how hard the task is, rather
// than every agent of the project taking the same one. It is not a model name:
// an agent created without one still falls back to the model new agents start
// on, so the chat leaving it out never fails.
const AgentModelAuto = "auto"

// AgentPick is a tool and what it was picked to run on: "" for a model or an
// effort left to the defaults.
type AgentPick struct {
	AI     string `json:"ai"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// Which model distils a project's events into memories (D78).
// ConsolidationModelCheap is the cheap model of whichever AI tool the project
// runs, resolved by the daemon rather than named here, and
// ConsolidationModelChat is the project chat's own model, in the chat's own
// session. Anything else is a model id.
const (
	ConsolidationModelCheap = "cheap"
	ConsolidationModelChat  = ""
)

type Project struct {
	// Name is the project's slug: the identifier in its API paths, refs
	// ("<name>/<agent>"), containers and folders, made from DisplayName when
	// the project was added and never changed afterwards. Requests also take
	// DisplayName wherever they take Name.
	Name string `json:"name"`
	// DisplayName is what the user calls the project, free-form, and what
	// is shown wherever they see it; UpdateProjectRequest renames it.
	DisplayName string   `json:"displayName"`
	Root        string   `json:"root"`
	Branch      string   `json:"branch"` // checked out in the main checkout; new agents start here
	EnvFiles    []string `json:"envFiles"`
	Android     bool     `json:"android"` // it builds an Android app, so its agents can use emulators
	IOS         bool     `json:"ios"`     // it builds an iOS app (on a Mac, its agents use the iOS Simulator)
	// ClaudeAccount is the Claude Code account this project's new agents use;
	// empty means the machine's default account.
	ClaudeAccount string `json:"claudeAccount"`
	// ClaudeAccounts are the Claude Code accounts this project's agents may
	// use; empty allows every account on the machine.
	ClaudeAccounts []string `json:"claudeAccounts"`
	// GitHubAccount is the GitHub account this project's new agents use;
	// empty means the machine's default account.
	GitHubAccount string `json:"githubAccount"`
	// CodexAccount, CursorAccount and GeminiAccount are the Codex, Cursor and
	// Gemini CLI accounts this project's new agents and its chat use; empty means the machine's
	// default. OpenCodeAccounts is OpenCode's, one per provider (provider →
	// account); a provider it leaves out gets that provider's default.
	CodexAccount     string            `json:"codexAccount"`
	OpenCodeAccounts map[string]string `json:"openCodeAccounts"`
	CursorAccount    string            `json:"cursorAccount"`
	GeminiAccount    string            `json:"geminiAccount"`
	CopilotAccount   string            `json:"copilotAccount"`
	// AllowedAccounts are the accounts of each AI tool the project's agents
	// and chat may use, by tool ("claude", "codex", "cursor", "gemini",
	// "copilot", or "opencode/<provider>"); a tool it doesn't list may use
	// every account. Set under Settings → AI accounts.
	AllowedAccounts map[string][]string `json:"allowedAccounts"`
	// AccountProfile is the id of the account profile the project takes its
	// AI accounts from (AccountProfile), AccountProfileName its name. The
	// accounts above are read through it, except for the tools in
	// AccountOverrides ("claude", "codex", "cursor", "gemini", "copilot",
	// "opencode"), which the project chooses itself.
	AccountProfile     int64    `json:"accountProfile"`
	AccountProfileName string   `json:"accountProfileName"`
	AccountOverrides   []string `json:"accountOverrides"`
	// Autonomy is how much this project's chat does on its own: "ask" (propose
	// and wait for you) or "on" (act, within a budget of turns).
	Autonomy string `json:"autonomy"`
	// AgentModel is the model this project's new agents are created on: ""
	// follows the model new agents start on everywhere, a model name is what
	// every agent of this project gets unless one is named for it, and "auto"
	// asks the project's chat to choose per task.
	AgentModel string `json:"agentModel"`
	// AgentTool is the AI tool this project's new agents run when they name
	// none: "" for Claude Code in the app and on the command line and the
	// chat's own tool for the agents it creates, as before there was a
	// choice. AgentModel is a model of this tool's.
	AgentTool string `json:"agentTool"`
	// AgentEffort, AgentContextWindow and AgentMode are what an agent on
	// AgentTool (Claude Code when it is "") starts on unless it is given its
	// own; "" follows the installation. AgentMode is a permission mode's
	// kind: standard, auto_review, full_access or plan.
	AgentEffort        string `json:"agentEffort"`
	AgentContextWindow string `json:"agentContextWindow"`
	AgentMode          string `json:"agentMode"`
	// BranchPrefix comes before the slug in the branch an agent is created
	// on: "agentbox/" (the default) makes agentbox/fix-login. It may be empty,
	// or nested like "thiago/agentbox/". Existing agents keep their branches.
	BranchPrefix string `json:"branchPrefix"`
	// CommitName and CommitEmail are who the project's commits are by, its
	// agents' and its chat's: "" for either follows the GitHub account they
	// push with (its name and public or noreply email), or the user's own
	// git identity when that is the account's.
	CommitName  string `json:"commitName"`
	CommitEmail string `json:"commitEmail"`
	// FinishCheck is the command each new agent of the project must pass
	// before it may finish ("Check before finishing"): run in its worktree
	// after each turn that ends its task, the agent is sent back with its
	// output until it exits 0 or the goal's budget runs out. "" is off.
	// FinishCheckSet says the project chose it; until it does, it is
	// DefaultFinishCheck when the repository has that file, else off.
	FinishCheck    string `json:"finishCheck"`
	FinishCheckSet bool   `json:"finishCheckSet"`
	// FinishNotices is what happens when one of this project's agents
	// finishes: "chat" (tell the project's chat, and let it decide what
	// happens next), "off" (record it in the chat's history, without
	// starting a turn), or "lead" (let the agent that finished decide, with
	// its own FinishNotice — the default for a new project). Questions from
	// agents always start a turn.
	FinishNotices string `json:"finishNotices"`
	// RolloverThreshold is how full this project's chat lets the model's
	// context get, as a percentage of it, before AgentBox consolidates the
	// conversation into the project's memory and carries it on in a fresh
	// session; 80 by default, and 0 switches that off.
	RolloverThreshold int `json:"rolloverThreshold"`
	// ContextBudget is how many estimated tokens one context built from this
	// project's memory may cost — the chat's recap, a worker brief's "What the
	// project knows", or an answer to POST /context; 4,000 by default. A
	// worker agent gets a quarter of it (D75).
	ContextBudget int `json:"contextBudget"`
	// Consolidation is how many new events this project gathers before its
	// chat is asked to distil them into memories (D76); 0 switches
	// consolidation off, both halves of it.
	Consolidation int `json:"consolidation"`
	// ConsolidationModel is the model that distils them (D78): "cheap" for
	// the cheap model of whichever AI tool the project runs, a model id to
	// name one, or "" for whatever the project's chat is running on. "cheap"
	// by default — reading a window of history is not work that needs the
	// model the user chats on.
	ConsolidationModel string `json:"consolidationModel"`
	// Section is the id of the sidebar section the project is in, and "" for
	// a project in no section — which is where every project starts, and
	// where an installation that never makes a section keeps all of them (D79).
	Section string `json:"section"`
	// Position is where the project sits in its list, from 1. Zero means
	// nobody has placed it by hand: it comes after the placed ones, by name.
	Position int `json:"position"`
	// Nesting is whether this project's agents run a real Incus daemon of
	// their own, inside their own container, to test AgentBox features that
	// touch agent machines for real. Off by default: it costs isolation, and
	// needs the base image built with Incus.
	Nesting bool `json:"nesting"`
	// IOSForwardPorts are the ports this project's agents may forward to the
	// Mac's localhost for the iOS Simulator (agentbox ios forward): none
	// until the user names them, since such a port is their browser's
	// localhost too.
	IOSForwardPorts []int `json:"iosForwardPorts"`
	// AgentPRs is whether this project's agents push their own branch and
	// open their own pull request when they finish. On for a project added with
	// a remote, off for one added without; a push publishes, with the user's
	// GitHub token. Projects added before this was on by default keep theirs.
	AgentPRs bool `json:"agentPRs"`
	// NoRemote is whether its repository has no remote at all, such as one
	// AgentBox made from a plain folder: nothing can be pushed, so there are
	// no pull requests or CI, and an agent's branch lands with
	// MergeAgentRequest instead. AgentPRs means nothing until it has one.
	NoRemote bool `json:"noRemote"`
	// GitHubRepo is the owner/name of its origin on GitHub; absent when its
	// origin isn't on GitHub. A pool's agents clone it from there, so only a
	// project that has one can place agents on a pool.
	GitHubRepo string `json:"githubRepo,omitempty"`
	// PRWatch is whether the daemon watches this project's agents' pull
	// requests: "" to follow Settings.PRWatch, "on" or "off" to override it.
	PRWatch string `json:"prWatch"`
	// MaxRunning is how many of this project's agents run at once before a
	// new one queues: its own number, or 0 to follow Settings.MaxRunning.
	// MaxRunningNow is what that comes to.
	MaxRunning    int `json:"maxRunning"`
	MaxRunningNow int `json:"maxRunningNow"`
	// SyncBase is whether the daemon keeps this project's base branch (main)
	// up to date with its remote: it fetches every few minutes and before it
	// creates an agent, and fast-forwards the local branch when it is strictly
	// behind — never a diverged branch, and a checked-out one only when its
	// checkout has no changes. On by default.
	SyncBase bool `json:"syncBase"`
	// SettleHours is how long one of the project's chat sessions waits idle,
	// once its agents' pull requests are all merged or closed and none of
	// them works, before it settles into the history by itself; 0 for never.
	SettleHours int `json:"settleHours"`
	// FullTestSuite is whether this project's agents may run a whole test
	// suite while Settings.BlockFullSuite refuses them; it means nothing
	// while that is off. Off by default.
	FullTestSuite bool `json:"fullTestSuite"`
	// PickUpIssues is whether the project hands its open GitHub issues
	// labelled IssueLabel to new agents by itself. Off by default.
	PickUpIssues bool `json:"pickUpIssues"`
	// PullRequests is whether the app shows this project's Pull requests
	// tab, and reads the project's pull requests to keep its counts. On by
	// default; off, the tab and its polling are gone.
	PullRequests bool `json:"pullRequests"`
	// ReviewFinishes is whether an agent's work is reviewed before the
	// project's chat hears it finished: a cheaper model reads its task, diff,
	// pull request and media, and what it finds goes back to the agent once
	// (AgentReview). On by default.
	ReviewFinishes bool `json:"reviewFinishes"`
	// ReviewModel is the model the finish review runs on, as the agents' AI
	// tool names it ("sonnet"); "" is the review's default for the tool.
	ReviewModel string `json:"reviewModel"`
	// ReviewRounds is how many times the finish review sends an agent's work
	// back to be fixed before the project's chat is told what is left.
	ReviewRounds int `json:"reviewRounds"`
	// Placement is where the project's new agents run: "pool:<name>" for a
	// pool connected with PUT /v1/pools/{name}, absent for this machine or
	// another computer. Places.Default says which of all places it is.
	Placement string `json:"placement,omitempty"`
	// Places is where its agents may run, and go by default: its profile's
	// places, with what it overrides.
	Places ProjectPlaces `json:"places"`
	// PRWatching is what that comes to: whether they are watched now.
	PRWatching bool `json:"prWatching"`
	// PRSteering is whether comments on its agents' pull requests may steer
	// them, by whoever is listed (GET …/pr-steering).
	PRSteering bool      `json:"prSteering"`
	CreatedAt  time.Time `json:"createdAt"`
	// IconVersion changes whenever the project's icon does (GET
	// /v1/projects/{project}/icon): when it was last changed, in unix ms, 0
	// when it has never been looked for. The app keys its copy by it.
	IconVersion int64 `json:"iconVersion"`
	// Remote is set on a project another AgentBox shares with this one
	// (share.go): whose it is.
	Remote *ProjectRemote `json:"remote,omitempty"`
}

// OverviewItem is one line of GET /v1/overview, which answers what the app asks
// each project for as it starts, for all of them in one request. The query
// names the projects under each part: ?lead=web&lead=api&fleet=web. Each part
// of each project is a line of JSON of its own, sent as soon as it is known,
// in whatever order: none waits for another's.
type OverviewItem struct {
	Project string `json:"project"`
	Part    string `json:"part"` // OverviewLead and the rest
	// Status and Body are what the part's own route answered: an error is
	// this part's only.
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body,omitempty"`
	// Late is a part that wasn't ready in time, with no status or body: its
	// own route has it. Every part asked for is a line, one way or the other.
	Late bool `json:"late,omitempty"`
}

// The parts of an overview, each GET /v1/projects/{project}/<part>.
const (
	OverviewLead      = "lead"      // ProjectChat
	OverviewSessions  = "sessions"  // []LeadSession, the open ones
	OverviewQuestions = "questions" // []Question, the answered ones too
	OverviewIcon      = "icon"      // ProjectIcon
	OverviewFleet     = "fleet"     // Fleet
)

// ProjectActivity is when a project last did anything, and when the user
// last wrote to it (GET /v1/project-activity), for ordering the sidebar.
type ProjectActivity struct {
	Project string `json:"project"`
	// LastActivity is the newest chat item of any kind in the project's
	// lead's or any of its agents' chats, but for a scheduled run that had
	// nothing to report.
	LastActivity *time.Time `json:"lastActivity,omitempty"`
	// LastMessage is the newest message the user wrote to the lead or any of
	// its agents: not one AgentBox woke a chat with, nor a hidden prompt.
	LastMessage *time.Time `json:"lastMessage,omitempty"`
}

// ProjectIcon is what a project shows as its icon.
type ProjectIcon struct {
	// Source is "chosen" (the user's), "detected" (found in the repository)
	// or "none".
	Source string `json:"source"`
	Emoji  string `json:"emoji,omitempty"`
	// Image is a data: URL (data:image/png;base64,...).
	Image string `json:"image,omitempty"`
	// DetectedFrom is the repository file a detected icon came from, e.g.
	// "public/favicon.svg".
	DetectedFrom string `json:"detectedFrom,omitempty"`
	// HasDetected is whether there is a detected icon to go back to.
	HasDetected bool `json:"hasDetected,omitempty"`
}

// ProjectIconCandidate is one of the icons found in a project's repository
// (GET /v1/projects/{project}/icon/candidates), to choose from.
type ProjectIconCandidate struct {
	// From is its repository-relative path, e.g. "desktop/build/icon.svg":
	// what SetProjectIconRequest.Candidate names.
	From string `json:"from"`
	// Image is a data: URL.
	Image string `json:"image"`
	// Chosen is whether it is the icon the user chose.
	Chosen bool `json:"chosen,omitempty"`
}

// SetProjectIconRequest chooses a project's icon: exactly one of Emoji,
// Image and Candidate.
type SetProjectIconRequest struct {
	Emoji string `json:"emoji,omitempty"`
	// Candidate is the From of one of the project's ProjectIconCandidates.
	Candidate string `json:"candidate,omitempty"`
	// Image is a data: URL; png, jpeg, gif, webp, svg+xml or x-icon
	// (vnd.microsoft.icon), at most 512 KiB decoded.
	Image string `json:"image,omitempty"`
}

// Section is a group of projects in the sidebar (D79). It is a thing of its
// own rather than a name on each project, so renaming one is one write and an
// empty section can wait to be filled.
type Section struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Position is where the section sits among the sections, from 1.
	Position int `json:"position"`
	// Collapsed is whether the user folded it away. The daemon remembers it,
	// so the sidebar looks the same from another machine.
	Collapsed bool `json:"collapsed"`
	// Color is the section's colour, by name: rose, sky, mint, lilac or
	// peach, the palette of a chat session's colours. "" is none, which is
	// what a section has until the user picks one.
	Color string `json:"color"`
	// Description is a line about the section, "" for none: the sidebar's
	// tooltip for it, at most 200 characters.
	Description string `json:"description"`
	// IconKind is what the sidebar draws in place of the folder: "" for the
	// folder, "emoji", "symbol" (one of the app's icons, by name) or "image"
	// (GET /v1/sections/{id}/icon).
	IconKind string `json:"iconKind,omitempty"`
	// Icon is the emoji or the symbol's name; "" for an image or the folder.
	Icon string `json:"icon,omitempty"`
	// IconVersion changes whenever the icon does, in unix ms; 0 for the
	// folder. The app keys its copy of an image by it.
	IconVersion int64     `json:"iconVersion,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

// SectionIcon is a section's icon (GET /v1/sections/{id}/icon): Kind and
// Icon as on Section, and an image as a data: URL.
type SectionIcon struct {
	// Kind is "" for the folder, "emoji", "symbol" or "image".
	Kind string `json:"kind"`
	Icon string `json:"icon,omitempty"`
	// Image is a data: URL (data:image/png;base64,...).
	Image string `json:"image,omitempty"`
}

// SetSectionIconRequest chooses a section's icon: exactly one of Emoji,
// Symbol and Image. DELETE /v1/sections/{id}/icon goes back to the folder.
type SetSectionIconRequest struct {
	Emoji string `json:"emoji,omitempty"`
	// Symbol is one of the app's icons by name (state.SectionIconSymbols).
	Symbol string `json:"symbol,omitempty"`
	// Image is a data: URL, with the limits of SetProjectIconRequest.Image.
	Image string `json:"image,omitempty"`
}

// AddSectionRequest makes an empty section at the end of the list.
type AddSectionRequest struct {
	Name string `json:"name"`
}

// UpdateSectionRequest renames a section, folds it away, colours it or
// describes it; a nil field stays as it is, and an empty Color or Description
// takes it off.
type UpdateSectionRequest struct {
	Name        *string `json:"name,omitempty"`
	Collapsed   *bool   `json:"collapsed,omitempty"`
	Color       *string `json:"color,omitempty"`
	Description *string `json:"description,omitempty"`
}

// ProjectLayout is the whole of how the projects are organised: the sections
// in order, what is in each, and the projects in no section. A reorder sends
// all of it rather than one move, so two of them can't interleave into an
// order neither asked for, and the daemon writes it in one transaction (D79).
//
// It doesn't have to be complete. Anything it doesn't name — a project or a
// section made while the user was dragging — keeps its place, at the end of
// the list it is already in, and a project it names that has since been
// removed is skipped.
type ProjectLayout struct {
	Sections []SectionProjects `json:"sections"`
	// Loose are the projects in no section, in order.
	Loose []string `json:"loose"`
}

// SidebarLayout is how UI v2's sidebar arranges the projects: for now, the
// ones the user hid. It belongs to the installation, so every window and the
// phone app read the same one; v1's sections (D79) never see it, and nothing
// but the sidebar reads it. GET /v1/sidebar reads it and PUT /v1/sidebar
// replaces it whole, answering with what was kept: each project once, and
// none that's gone.
type SidebarLayout struct {
	// Hidden are the projects hidden from the sidebar, which shows one again
	// only while it has something going on.
	Hidden []string `json:"hidden"`
}

// SectionProjects is one section of a ProjectLayout: which one, and what is
// in it, in order.
type SectionProjects struct {
	ID       string   `json:"id"`
	Projects []string `json:"projects"`
}

// Instructions are the user's global instructions: written once, in Settings
// or with `agentbox instructions set`, and folded into the brief of every
// agent and every project's chat, in every project, before its notes.
type Instructions struct {
	Text string `json:"text"` // markdown; empty when there are none
	// UpdatedAt is when they were last saved, absent when there are none.
	UpdatedAt time.Time `json:"updatedAt,omitzero,omitempty"`
	// Limit is the most characters they may have: they are resent with every
	// model call, so a longer text is refused.
	Limit int `json:"limit"`
}

// InstructionsRequest replaces the global instructions; empty text clears them.
type InstructionsRequest struct {
	Text string `json:"text"`
}

// Notes are a project's notes for its agents: what everyone working on it
// should know, folded into every agent's brief. The user writes them on the
// project's Settings tab, under Notes and brief, and the lead adds what it learns.
type Notes struct {
	Text string `json:"text"` // markdown; empty when the project has no notes
	// UpdatedAt is when the notes were last written, absent when there are none.
	UpdatedAt time.Time `json:"updatedAt,omitzero,omitempty"`
}

// NotesRequest is new notes for a project: the whole text when it replaces
// them, one entry when a lead appends.
type NotesRequest struct {
	Text string `json:"text"`
}

// EditNoteRequest names one entry of a project's notes by quoting it, and says
// what it becomes. Text is empty when the entry is being removed. There are no
// ids in the file to name an entry by, on purpose: it is markdown a person
// edits by hand.
type EditNoteRequest struct {
	Match string `json:"match"`
	Text  string `json:"text,omitempty"`
}

// NoteChange is what an edit or a removal did, with the notes as they now are:
// the entry as it was and as it now is, so a lead reports what it changed
// rather than only that it changed something.
type NoteChange struct {
	Notes
	Was string `json:"was"`           // the entry before the change
	Now string `json:"now,omitempty"` // after it, absent when it was removed
	// Section is the heading the entry sits under, and FromLead whether that
	// is the lead's own section: a change to the user's own text is the
	// user's to be told about.
	Section  string `json:"section,omitempty"`
	FromLead bool   `json:"fromLead"`
}

// UpdateProjectRequest changes what's set; a nil field stays as it is.
type UpdateProjectRequest struct {
	// DisplayName renames the project: what it is called changes, its slug
	// (Project.Name) never does. Anything but empty, if no other project
	// answers to it in any case.
	DisplayName   *string `json:"displayName,omitempty"`
	ClaudeAccount *string `json:"claudeAccount,omitempty"` // "" goes back to the machine's default
	// ClaudeAccounts replaces the accounts the project's agents may use; an
	// empty list allows every account. It must include the project's own
	// account, as it is after ClaudeAccount is applied.
	ClaudeAccounts *[]string `json:"claudeAccounts,omitempty"`
	GitHubAccount  *string   `json:"githubAccount,omitempty"` // "" goes back to the machine's default
	// CodexAccount, CursorAccount and GeminiAccount pick the project's
	// Codex, Cursor and Gemini CLI accounts, "" for the machine's default; OpenCodeAccounts replaces its
	// OpenCode account per provider. Agents already created keep theirs; the
	// project's chat moves to them as its tool next starts.
	CodexAccount     *string            `json:"codexAccount,omitempty"`
	OpenCodeAccounts *map[string]string `json:"openCodeAccounts,omitempty"`
	CursorAccount    *string            `json:"cursorAccount,omitempty"`
	GeminiAccount    *string            `json:"geminiAccount,omitempty"`
	CopilotAccount   *string            `json:"copilotAccount,omitempty"`
	// AllowedAccounts replaces, for each tool it names (as
	// Project.AllowedAccounts keys them), the accounts the project's agents
	// and chat may use; an empty list allows every account. Each must
	// include the tool's default, as it is after this request's defaults.
	AllowedAccounts map[string][]string `json:"allowedAccounts,omitempty"`
	// ClaudeAccount, ClaudeAccounts, the other tools' accounts and
	// AllowedAccounts make the tools they name the project's own choice
	// (Project.AccountOverrides) rather than its profile's.
	//
	// AccountProfile makes the project use another account profile.
	AccountProfile *int64 `json:"accountProfile,omitempty"`
	// AccountOverrides replaces the tools the project chooses accounts for
	// itself: one added keeps what it had from the profile until changed, one
	// left out follows the profile again.
	AccountOverrides *[]string `json:"accountOverrides,omitempty"`
	// MoveClaudeAgents, alongside ClaudeAccount, also moves the project's
	// agents still on the account it replaces to the new one; ignored without
	// ClaudeAccount, and when there's nothing on the old account to move.
	MoveClaudeAgents bool `json:"moveClaudeAgents,omitempty"`
	// MoveGitHubAgents is MoveClaudeAgents for GitHubAccount.
	MoveGitHubAgents bool `json:"moveGitHubAgents,omitempty"`
	// Autonomy is how much the project's chat does on its own: ask or on.
	Autonomy *string `json:"autonomy,omitempty"`
	// AgentModel is the model the project's new agents are created on: "" to
	// follow the model new agents start on, a model name, or "auto".
	AgentModel *string `json:"agentModel,omitempty"`
	// AgentTool, AgentEffort, AgentContextWindow and AgentMode set the
	// Project's. The others belong to the tool, so changing the tool clears
	// whichever of them, the model included, the same request doesn't set.
	AgentTool          *string `json:"agentTool,omitempty"`
	AgentEffort        *string `json:"agentEffort,omitempty"`
	AgentContextWindow *string `json:"agentContextWindow,omitempty"`
	AgentMode          *string `json:"agentMode,omitempty"`
	// BranchPrefix is what the project's new agents' branches are named with,
	// before the agent's name: "" for none. It must make a valid branch name.
	BranchPrefix *string `json:"branchPrefix,omitempty"`
	// CommitName and CommitEmail set the Project's; "" goes back to the
	// GitHub account's. Agents get them as they next start.
	CommitName  *string `json:"commitName,omitempty"`
	CommitEmail *string `json:"commitEmail,omitempty"`
	// FinishCheck sets the project's check before finishing: "" turns it
	// off. FinishCheckDefault true goes back to the repository's
	// DefaultFinishCheck instead. Only agents made from then on get it.
	FinishCheck        *string `json:"finishCheck,omitempty"`
	FinishCheckDefault *bool   `json:"finishCheckDefault,omitempty"`
	// FinishNotices is what a finishing agent does to the project's chat:
	// chat, off or lead.
	FinishNotices *string `json:"finishNotices,omitempty"`
	// RolloverThreshold is how full the chat's context gets before the
	// conversation is compacted, as a percentage of it: 0 switches it off.
	RolloverThreshold *int `json:"rolloverThreshold,omitempty"`
	// ContextBudget is how many estimated tokens one context built from this
	// project's memory may cost.
	ContextBudget *int `json:"contextBudget,omitempty"`
	// Consolidation is how many new events the project gathers before its
	// chat is asked to distil them into memories; 0 switches it off.
	Consolidation *int `json:"consolidation,omitempty"`
	// ConsolidationModel is the model that distils them: "cheap", a model id,
	// or "" for whatever the project's chat runs on.
	ConsolidationModel *string `json:"consolidationModel,omitempty"`
	// Nesting turns this project's agents' nesting on or off: a real Incus
	// daemon of their own, inside their own container. It needs the base
	// image built with Incus (Setup's image.components.incus).
	Nesting *bool `json:"nesting,omitempty"`
	// IOSForwardPorts replaces the ports this project's agents may forward
	// to the Mac's localhost; an empty list allows none.
	IOSForwardPorts *[]int `json:"iosForwardPorts,omitempty"`
	// AgentPRs turns on or off whether this project's agents push their own
	// branch and open their own pull request, in place of the lead.
	AgentPRs *bool `json:"agentPRs,omitempty"`
	// PRWatch is "on" or "off" to override the installation's pull request
	// watch for this project, or "" to follow it again.
	PRWatch *string `json:"prWatch,omitempty"`
	// MaxRunning sets Project.MaxRunning: 1 to 64, or 0 to follow the
	// installation's again.
	MaxRunning *int `json:"maxRunning,omitempty"`
	// SyncBase turns on or off keeping this project's base branch up to date
	// with its remote.
	SyncBase *bool `json:"syncBase,omitempty"`
	// SettleHours sets how long the project's sessions wait idle before
	// settling into the history, in hours; 0 turns settling off.
	SettleHours *int `json:"settleHours,omitempty"`
	// FullTestSuite turns on or off whether this project's agents may run a
	// whole test suite while Settings.BlockFullSuite refuses them.
	FullTestSuite *bool `json:"fullTestSuite,omitempty"`
	// PickUpIssues turns on or off handing the project's issues labelled
	// IssueLabel to new agents by itself.
	PickUpIssues *bool `json:"pickUpIssues,omitempty"`
	// PullRequests turns on or off the project's Pull requests tab in the app.
	PullRequests *bool `json:"pullRequests,omitempty"`
	// ReviewFinishes turns on or off reviewing an agent's work before the
	// project's chat hears it finished.
	ReviewFinishes *bool `json:"reviewFinishes,omitempty"`
	// ReviewModel sets the Project's; "" goes back to the default.
	ReviewModel *string `json:"reviewModel,omitempty"`
	// ReviewRounds sets the Project's, 0 to MaxReviewRounds; -1 goes back to
	// the default.
	ReviewRounds *int `json:"reviewRounds,omitempty"`
	// Placement sets where the project's new agents run: "local" or "" for
	// this machine, or "pool:<name>". A pool needs the project's origin to be
	// on GitHub, and the pool to be connected. It is the project's own
	// default from then on (ProjectPlaces.OwnDefault); a place its profile
	// doesn't allow starts overriding which are (OwnAllowed).
	Placement *string `json:"placement,omitempty"`
	// Places changes where its agents may run, or follows its profile again.
	Places *UpdateProjectPlaces `json:"places,omitempty"`
}

type AddProjectRequest struct {
	Path string `json:"path"`
	// Name is what the project is called, anything but empty if no other
	// project answers to it in any case; empty uses the folder's name. Its
	// slug is made from it (Project.Name).
	Name string `json:"name,omitempty"`
	// ClaudeAccount and GitHubAccount are the project's accounts, chosen when
	// it is added rather than afterwards. Empty means the machine's default,
	// and an account that isn't stored is refused, as it is in
	// UpdateProjectRequest.
	ClaudeAccount string `json:"claudeAccount,omitempty"`
	GitHubAccount string `json:"githubAccount,omitempty"`
	// CodexAccount, OpenCodeAccounts (provider → account), CursorAccount and GeminiAccount
	// are its accounts for the other tools, the same way.
	CodexAccount     string            `json:"codexAccount,omitempty"`
	OpenCodeAccounts map[string]string `json:"openCodeAccounts,omitempty"`
	CursorAccount    string            `json:"cursorAccount,omitempty"`
	GeminiAccount    string            `json:"geminiAccount,omitempty"`
	CopilotAccount   string            `json:"copilotAccount,omitempty"`
	// AccountProfile is the account profile the project uses; 0 is the
	// default profile. The tools named above override it.
	AccountProfile int64 `json:"accountProfile,omitempty"`
	// CopyToLinux, in WSL, makes a Path on a Windows drive a clone of it in
	// ~/src/<name> on the distro's own disk, and adds that clone instead of
	// refusing the path (D91). Elsewhere it changes nothing.
	CopyToLinux bool `json:"copyToLinux,omitempty"`
	// Create makes Path a new repository, on main with an initial commit, and
	// adds that: a folder that doesn't exist yet is made, and one that's the top
	// of a repository with commits is added as it is. A folder with files in
	// it and no commits is refused with ErrorFolderNotEmpty unless
	// CommitFiles, which makes them the initial commit; a folder inside
	// another repository is refused.
	Create      bool `json:"create,omitempty"`
	CommitFiles bool `json:"commitFiles,omitempty"`
	// Init makes a Path that is a folder but not in a git repository one, as
	// Create with CommitFiles would: git init on main, and its files as the
	// initial commit, leaving out what its .gitignore does and the
	// dependencies, caches, build output and large files no .gitignore does
	// (Error.Skipped lists them, in .git/info/exclude from then on). Without
	// it such a folder is refused with ErrorNotARepository, which says so.
	// The filesystem's root and the folders right under it, the home folder
	// and the folders above it are refused either way, as is a folder too
	// big to read in one request.
	Init bool `json:"init,omitempty"`
	// AgentPRs is whether the project's agents push their own branch and open
	// their own pull request (Project.AgentPRs). Absent means on when the
	// repository has a remote, off when it has none; false turns it off.
	AgentPRs *bool `json:"agentPRs,omitempty"`
}

// SkippedPath is a folder or file a new repository's initial commit leaves
// out although no .gitignore does: Path is relative to the folder, Bytes its
// size on disk, and Reason one of "dependencies", "cache", "build-output",
// "large-file" (50 MB or more) or "repository" (a git repository of its own
// inside the folder, which git add would store as an empty gitlink).
type SkippedPath struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	Reason string `json:"reason"`
}

// MergeAgentRequest is POST /v1/agents/{project}/{agent}/merge: the agent's
// branch merged into the branch it started from (Into: the agent's base when
// that's a local branch, the main checkout's otherwise), here on this machine,
// with no remote involved. That's how a project with nowhere to push lands an
// agent's work, and works for any project. Only what the agent committed is
// merged, so an agent with uncommitted changes is refused; so is a merge that
// conflicts (ErrorMergeConflict, nothing changed) and one into a branch checked
// out with uncommitted changes of the user's.
type MergeAgentRequest struct {
	// Message is the merge commit's, when there is one; empty is git's usual.
	Message string `json:"message,omitempty"`
}

// MergeAgentResult is what MergeAgentRequest did.
type MergeAgentResult struct {
	Branch      string `json:"branch"`      // the agent's
	Into        string `json:"into"`        // the branch it merged into
	Commit      string `json:"commit"`      // where Into is now
	FastForward bool   `json:"fastForward"` // Into had nothing of its own: it moved to Branch
	UpToDate    bool   `json:"upToDate"`    // Branch was already in Into: nothing changed
}

// CloneProjectRequest is POST /v1/projects/clone: a repository cloned from a
// link and added as a project, in one job of kind "clone" whose result is the
// Project. It is cloned with the project's GitHub account (GitHubAccount, or
// the machine's default) when it is on github.com, and with this machine's own
// git credentials otherwise or when that fails. A URL that isn't a
// repository's link is refused with ErrorBadRepoURL, and a Path that is
// already there with ErrorFolderExists, before anything is cloned.
type CloneProjectRequest struct {
	// URL is the repository: https://, ssh:// or git@host:owner/repo, on
	// GitHub or any other host.
	URL string `json:"url"`
	// AddProjectRequest is the project, its Path the folder to clone into,
	// which must not exist yet: empty is Settings.CloneFolder/<name>. Name
	// defaults to the repository's. Create, CommitFiles and CopyToLinux mean
	// nothing here.
	AddProjectRequest
}

// HomeAddProjectRequest is the Home chat adding a project: a folder on this
// machine (Path), or a repository cloned from URL first, into Path when it's
// given and ~/src/<name> when it isn't. Name defaults to the folder's, or the
// repository's.
type HomeAddProjectRequest struct {
	Path string `json:"path,omitempty"`
	URL  string `json:"url,omitempty"`
	Name string `json:"name,omitempty"`
	// Init is AddProjectRequest.Init: a Path that isn't a git repository is
	// made one, once the user has said so.
	Init bool `json:"init,omitempty"`
}

// ClaudeModel is a model of the Claude model menu, as Settings → Models lists
// it.
type ClaudeModel struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Added is a model the user added, which they can remove, rather than one
	// Claude Code lists.
	Added bool `json:"added,omitempty"`
	// Hidden is a model the menus leave out.
	Hidden bool `json:"hidden,omitempty"`
}

// NewClaudeModel is a model that wasn't on the menu before Claude Code was
// updated.
type NewClaudeModel struct {
	Value string `json:"value"`
	Name  string `json:"name"`
	// Default is whether new agents already start on it, as they do on the
	// alias "opus" when it moves on to a new Opus.
	Default bool `json:"default,omitempty"`
}

// AddClaudeModel is a model to add to the menus. Name is what they call it,
// its id when empty.
type AddClaudeModel struct {
	Value string `json:"value"`
	Name  string `json:"name,omitempty"`
}

// UncopiedMigration is when AgentBox updated its database without a copy made
// first, and why there was none, such as too little free space.
type UncopiedMigration struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

// Settings belong to this installation rather than to one project.
type Settings struct {
	// UncopiedMigration is the last update of AgentBox's database that changed
	// what was in it without a copy made first, which the app warns of. Absent
	// when the last one had its copy.
	UncopiedMigration *UncopiedMigration `json:"uncopiedMigration,omitempty"`
	// DefaultClaudeModel is the model new Claude Code agents start on. Empty
	// means AgentBox's own default. Agents that already exist keep whatever
	// they have: this only sets the starting point for the next one.
	DefaultClaudeModel string `json:"defaultClaudeModel"`
	// DefaultAgentContextWindow is the context window new Claude Code agents
	// start with: "" for the installation's compact window (the first of
	// ClaudeContextWindows), or "1000000" for the model's whole window.
	DefaultAgentContextWindow string `json:"defaultAgentContextWindow"`
	// EnforceAgentDefaults makes DefaultClaudeModel and
	// DefaultAgentContextWindow the only model and window the lead may create
	// an agent on. Off, they are its ceiling: it may choose a cheaper model or
	// a shorter window for an easy task, never a dearer one.
	EnforceAgentDefaults bool `json:"enforceAgentDefaults"`
	// DefaultLeadModel is the model a project's lead chats on when its own
	// composer hasn't chosen one. Empty means Claude Code's own default, not
	// AgentBox's. Unlike the agents' default it reaches leads that already
	// exist, the next time their chat starts.
	DefaultLeadModel string `json:"defaultLeadModel"`
	// DefaultLeadContextWindow is DefaultAgentContextWindow for the lead's
	// chat, applied the way DefaultLeadModel is.
	DefaultLeadContextWindow string `json:"defaultLeadContextWindow"`
	// CloneFolder is where a project added from a link is cloned when its
	// request names no folder (CloneProjectRequest): ~/src until it is set.
	CloneFolder string `json:"cloneFolder"`
	// DefaultLeadEffort is how hard the lead's chat thinks, one of
	// ClaudeEffortChoices, applied the way DefaultLeadModel is. Empty means
	// Claude Code's own default.
	DefaultLeadEffort string `json:"defaultLeadEffort"`
	// DefaultLeadMode is the permission mode the lead's chat starts in, one of
	// ClaudeModeChoices, applied the way DefaultLeadModel is. Empty means
	// Claude Code's own default, which asks before edits.
	DefaultLeadMode string `json:"defaultLeadMode"`
	// ClaudeModelChoices is the Claude model menu to choose from: the one
	// Claude Code last advertised for this account, plus the models added in
	// Settings → Models (marked in each choice's Description), without the
	// hidden ones. Claude Code's part is empty until a Claude Code chat has
	// started at least once.
	ClaudeModelChoices []ChatOptionChoice `json:"claudeModelChoices"`
	// ClaudeModels is the same menu with the hidden models, which Settings →
	// Models lists, and which name a model something is still on.
	ClaudeModels []ClaudeModel `json:"claudeModels"`
	// NewClaudeModels are models that came with a new Claude Code, for the app
	// to announce until UpdateSettingsRequest.DismissNewClaudeModel.
	NewClaudeModels []NewClaudeModel `json:"newClaudeModels"`
	// ClaudeContextWindows are the context windows a new agent may choose
	// for each model in ClaudeModelChoices, and for "default", in tokens and
	// smallest first (D91). The first is the installation's compact window,
	// which is what an agent gets when nobody chooses. A model with one entry
	// has no choice to offer.
	ClaudeContextWindows map[string][]int64 `json:"claudeContextWindows"`
	// ClaudeMenuKnown is whether a Claude Code adapter has advertised a menu
	// yet. Until it has, ClaudeModelChoices is only the added models and
	// ClaudeEffortChoices is empty, and the app says where the rest comes from.
	ClaudeMenuKnown bool `json:"claudeMenuKnown"`
	// DefaultClaudeEffort is how hard new Claude Code agents think. Empty
	// means AgentBox's own default, like DefaultClaudeModel.
	DefaultClaudeEffort string `json:"defaultClaudeEffort"`
	// ClaudeEffortChoices is the effort menu the Claude Code adapter last
	// advertised, remembered the same way as ClaudeModelChoices. The adapter
	// sends the levels available for the model then running, and some models
	// have none at all, so this is the levels Claude Code has been seen to
	// name rather than a promise about any one model.
	ClaudeEffortChoices []ChatOptionChoice `json:"claudeEffortChoices"`
	// ClaudeModeChoices is the permission-mode menu the Claude Code adapter
	// last advertised, remembered the same way, and empty until a Claude Code
	// chat has started.
	ClaudeModeChoices []ChatOptionChoice `json:"claudeModeChoices"`
	// OpenCodeModelChoices is the model menu OpenCode last named, as
	// "provider/model" ids. Like the Claude Code menus it is remembered rather
	// than composed: it comes from an OpenCode chat's ACP session, or from
	// `opencode models` run against AgentBox's own login, and is empty until
	// one of those has happened.
	OpenCodeModelChoices []ChatOptionChoice `json:"openCodeModelChoices"`
	// OpenCodeReady is true when agents can actually run OpenCode: the base
	// image has it and AgentBox has a login for it. A project's chat reads
	// this to know whether it may create OpenCode agents at all.
	OpenCodeReady bool `json:"openCodeReady"`
	// OpenCodeVersion is which OpenCode the installation runs, "1" or "2".
	// "1" is the one the base image pins and what every installation ran
	// before this setting existed.
	OpenCodeVersion string `json:"openCodeVersion"`
	// CursorModelChoices is the model menu Cursor named for AgentBox's
	// sign-in, each with the effort levels it takes: asked of Cursor on this
	// machine (internal/cursor) in the background, and empty until that has
	// answered once.
	CursorModelChoices []ChatOptionChoice `json:"cursorModelChoices"`
	// CursorReady is true when agents are signed in to Cursor, which is all
	// a Cursor agent needs: every base image has its SDK.
	CursorReady bool `json:"cursorReady"`
	// DefaultCursorModel and DefaultCursorEffort are what new Cursor agents
	// start on; "" is Cursor's Auto and the model's own default level.
	DefaultCursorModel  string `json:"defaultCursorModel"`
	DefaultCursorEffort string `json:"defaultCursorEffort"`
	// GeminiModelChoices is the model menu Gemini CLI names, from a Gemini
	// CLI chat's session or asked of Gemini CLI on this machine in the
	// background; empty until one of those has answered.
	GeminiModelChoices []ChatOptionChoice `json:"geminiModelChoices"`
	// GeminiReady is true when agents have a Gemini CLI login, which is all a
	// Gemini CLI agent needs: every base image has it.
	GeminiReady bool `json:"geminiReady"`
	// DefaultGeminiModel is what new Gemini CLI agents start on; "" is its
	// Auto.
	DefaultGeminiModel string `json:"defaultGeminiModel"`
	// CopilotModelChoices, CopilotReady and DefaultCopilotModel are the same
	// for GitHub Copilot CLI, which each machine installs itself; "" is
	// Copilot's own default model.
	CopilotModelChoices []ChatOptionChoice `json:"copilotModelChoices"`
	CopilotReady        bool               `json:"copilotReady"`
	DefaultCopilotModel string             `json:"defaultCopilotModel"`
	// CodexModelChoices is Codex's model catalog, each model with the
	// reasoning efforts it takes, asked of the Codex agents run in the
	// background; empty until that has answered once. CodexReady is true
	// when agents have a Codex login, which is all a Codex agent needs:
	// every base image has Codex.
	CodexModelChoices []ChatOptionChoice `json:"codexModelChoices"`
	CodexReady        bool               `json:"codexReady"`
	// LastAgentPick is the tool, model and effort last picked in the app's
	// New agent dialog, which it opens on next time in a project that names
	// no tool of its own; empty before the first pick.
	LastAgentPick AgentPick `json:"lastAgentPick"`
	// FirstRun is true while the app's first-run screen is still to be gone
	// through: on an installation made after it existed, until it is finished
	// or skipped (FirstRunDone). One that existed before never shows it.
	FirstRun bool `json:"firstRun"`
	// ResumeAfterLimit says whether a chat whose turn was cut short by a
	// Claude usage limit carries on by itself once the limit resets. On
	// unless it was turned off, and unlike the settings above it applies to
	// every agent that already exists, not only to the next one.
	ResumeAfterLimit bool `json:"resumeAfterLimit"`
	// ContinueAfterRestart says whether the agents and chats that AgentBox
	// stopped mid-turn — an update, a crash, a quit, a reboot — start again
	// and carry on with that turn when it starts again. On unless it was
	// turned off.
	ContinueAfterRestart bool `json:"continueAfterRestart"`
	// CompactIdleChats says whether a Claude Code chat, a lead's or an
	// agent's, left idle past its prompt cache's lifetime (five minutes or an
	// hour) carries on from a summary in a fresh session, rather than having
	// its next message re-send the whole context uncached. On unless it was
	// turned off; it reaches every chat at once.
	CompactIdleChats bool `json:"compactIdleChats"`
	// FewerWorkersForMemory says whether builds and tests start with fewer
	// workers when the VM's memory is short ("Fewer build workers when memory
	// is short"): their share of the cores, no more than the memory free as
	// they start holds at what one worker of their tool takes. Off, their
	// share of the cores alone. On unless it was turned off; it reaches each
	// command as it starts.
	FewerWorkersForMemory bool `json:"fewerWorkersForMemory"`
	// SlowHeavyWriters says whether an agent that keeps writing a lot to the
	// disk has its commands paused in turns to hold it to a steady rate
	// ("Slow agents that keep writing to the disk"), so AgentBox and the
	// others get their share. On unless it was turned off; it reaches every
	// agent at once.
	SlowHeavyWriters bool `json:"slowHeavyWriters"`
	// CreditAITool says whether agents' commits and pull requests credit the
	// AI tool that wrote them, with its Co-authored-by trailer and "Generated
	// with …" line. Off unless it was turned on; it reaches an agent as it
	// starts, and a Claude Code agent's chat as it starts too.
	CreditAITool bool `json:"creditAITool"`
	// BuiltWithBadge says whether agents end their pull requests'
	// descriptions with a "Built with AgentBox" line and badge. Off until
	// turned on.
	BuiltWithBadge bool `json:"builtWithBadge"`
	// BuiltWithBadgeOffer is true while the app should offer BuiltWithBadge:
	// an agent's pull request has been merged, and the user hasn't answered
	// yet. It is made once.
	BuiltWithBadgeOffer bool `json:"builtWithBadgeOffer"`
	// SeenFeatures is the new features whose dot the app has cleared, by
	// their id in its registry (desktop/src/renderer/lib/featureDots.ts):
	// each was used once, wherever the app runs.
	SeenFeatures []string `json:"seenFeatures"`
	// ForgeGitLab turns GitLab on (state.SettingForgeGitLab): a project whose
	// origin is on gitlab.com, or on a GitLab host with a token in
	// AuthStatus.GitLabHosts, has its merge requests read, watched and
	// merged like GitHub's pull requests. Off by default while it is new.
	ForgeGitLab bool `json:"forgeGitLab"`
	// ClaudeCompactWindow is how many tokens of context a Claude Code or Codex
	// chat holds before its tool compacts it (D83); 0 is the model's whole
	// window. OpenCode has no equivalent to set: its own compaction settings
	// are relative to the model's context, not a fixed token count. Every
	// model call sends the whole context again, so this is what decides what
	// a long piece of work costs per step. Like ResumeAfterLimit it reaches
	// agents that already exist, from their next chat.
	ClaudeCompactWindow int64 `json:"claudeCompactWindow"`
	// UpdateCheck says whether the daemon asks once a day whether a newer
	// AgentBox is out, which is also how installations are counted. On unless
	// it was turned off; see UpdateStatus for what else can keep it off.
	UpdateCheck bool `json:"updateCheck"`
	// UsageStats says whether the update check also sends how many times each
	// feature was used, by day: the Feature keys and their counts, nothing
	// else. On unless it was turned off, and never sent while UpdateCheck is
	// off or something blocks it.
	UsageStats bool `json:"usageStats"`
	// AgentGPU says whether every agent gets the GPU of AgentBox's VM, when
	// VMGPU finds one: added to the agents you have, and to each new one, the
	// moment it changes. Off unless it was turned on.
	AgentGPU bool `json:"agentGPU"`
	// BlockFullSuite says whether a Claude Code agent's whole test suite
	// (`go test ./...`, a bare `npm test`) is refused before it runs, with
	// the tests of what it changed to run instead, unless its project allows
	// them (Project.FullTestSuite). Experimental, off unless turned on.
	BlockFullSuite bool `json:"blockFullSuite"`
	// CockpitMode says whether the desktop app's top bar offers cockpit
	// mode: every project's lead in one feed beside a live wall of every
	// agent, and one project's agent on a big stage. Experimental, off unless
	// turned on.
	CockpitMode bool `json:"cockpitMode"`
	// QuietLead says whether projects' chats are quiet: the lead writes to the
	// user with a tool, and the rest of its turn sits behind "Show work"
	// (ChatItem.Quiet). It reaches a running chat before its next turn. The
	// Home chat and the agents' own chats never are. Experimental, off unless
	// turned on.
	QuietLead bool `json:"quietLead"`
	// ChatReadMarker says whether AgentBox keeps how far the user has read
	// each chat (ChatRead): one with unread messages opens at a "New
	// messages" line above the first of them. Experimental, off unless
	// turned on.
	ChatReadMarker bool `json:"chatReadMarker"`
	// AdversarialReview says whether an agent's finish with commits on its
	// branch gets an adversarial review (AdversarialReview). Experimental,
	// off unless turned on.
	AdversarialReview bool `json:"adversarialReview"`
	// AdversarialReviewRoute is where a failing verdict goes: one of
	// AdversarialRoute*, AdversarialRouteLead unless set.
	AdversarialReviewRoute string `json:"adversarialReviewRoute"`
	// AdversarialReviewModel is the model the reviewer runs on; "" is the
	// model finish reviews use for the agent's AI tool, or the tool's own
	// choice when there is none.
	AdversarialReviewModel string `json:"adversarialReviewModel"`
	// AutoApproveBypass says whether AgentBox answers Claude Code's own
	// permission requests by itself, once each, while the chat is on bypass
	// permissions. Experimental, off unless turned on.
	AutoApproveBypass bool `json:"autoApproveBypass"`
	// AutoApproveAgents and AutoApproveLeads say which chats it covers: the
	// agents' (on unless turned off) and the leads' (off unless turned on).
	AutoApproveAgents bool `json:"autoApproveAgents"`
	AutoApproveLeads  bool `json:"autoApproveLeads"`
	// AutoApproveExcluded are the projects it leaves out, by name. Every
	// other one is included, new ones too.
	AutoApproveExcluded []string `json:"autoApproveExcluded"`
	// VMGPU is the GPU AgentBox's VM has to give agents.
	VMGPU VMGPU `json:"vmGPU"`
	// ErrorReports says whether the app sends a report of each uncaught error
	// by itself (ReportKindError). On unless the user turned it off.
	ErrorReports bool `json:"errorReports"`
	// PRWatch says whether the daemon watches every agent's open pull request
	// until it's merged or closed, and tells the agent when it conflicts with
	// its base, its checks fail or a reviewer asks for changes. On unless it
	// was turned off; a project can override it (Project.PRWatch).
	PRWatch bool `json:"prWatch"`
	// MergeWhenGreen offers "Resolved — merge when CI is green" in the
	// review: the daemon merges a pull request the user resolved once its
	// checks pass. Off unless turned on.
	MergeWhenGreen bool `json:"mergeWhenGreen"`
	// MaxRunning is how many agents a project runs at once before new ones
	// queue, for every project without its own number (Project.MaxRunning).
	MaxRunning int `json:"maxRunning"`
	// AgentQueue is whether the daemon enforces MaxRunning, queueing creates
	// beyond it, and flags agents changing the same files. Off unless turned
	// on: with it off, every create starts at once.
	AgentQueue bool `json:"agentQueue"`
	// MediaRetention is how long a removed agent's media is kept before the
	// daemon purges it: one of the MediaRetention values.
	MediaRetention string `json:"mediaRetention"`
	// Language is the language the desktop app speaks, a BCP 47 tag like
	// "en-US" or "pt-BR": DefaultLanguage until somebody picks another. The
	// daemon only keeps it; which languages exist is the app's to say, so a
	// new one is a catalog there and nothing here. The CLI, the brief and the
	// chats stay in English whatever it is.
	Language string `json:"language"`
	// Timezone is the IANA timezone the desktop app last ran in, which
	// scheduled tasks are read in when they name none: the daemon runs in a
	// VM whose clock is in UTC. Empty until an app has said.
	Timezone string `json:"timezone"`
	// DefaultClaudeCompactWindow is what ClaudeCompactWindow is when nobody
	// chose, so a client can offer to go back to it.
	DefaultClaudeCompactWindow int64 `json:"defaultClaudeCompactWindow"`
	// DiskFloorMin and DiskFloorPercent are the free space the disk guard
	// keeps on every disk AgentBox writes to: the larger of DiskFloorMin bytes
	// and DiskFloorPercent of the disk (DiskGuard).
	DiskFloorMin     int64   `json:"diskFloorMin"`
	DiskFloorPercent float64 `json:"diskFloorPercent"`
	// AgentMemoryShare is the share of the VM's memory, in percent, one
	// agent's machine may have: a process that takes it past that is killed
	// inside its machine, and the agent told, so one runaway build can't take
	// the VM's daemon, Incus and other agents down with it. It follows the
	// VM's memory cap. DefaultAgentMemoryShare (50) until the user chose,
	// from MinAgentMemoryShare to MaxAgentMemoryShare.
	AgentMemoryShare        int `json:"agentMemoryShare"`
	DefaultAgentMemoryShare int `json:"defaultAgentMemoryShare"`
	MinAgentMemoryShare     int `json:"minAgentMemoryShare"`
	MaxAgentMemoryShare     int `json:"maxAgentMemoryShare"`
	// AgentMemoryLimit is what AgentMemoryShare comes to now, in bytes, and
	// VMMemory what it is a share of: the most the VM may grow to. 0 when
	// the VM's size isn't known.
	AgentMemoryLimit int64 `json:"agentMemoryLimit"`
	VMMemory         int64 `json:"vmMemory"`
	// AutoStopIdle and IdleTimeSeconds are "auto-stop idle agents": while on,
	// the daemon stops a running or paused agent once it has gone
	// IdleTimeSeconds with no chat turn in progress, no running job, no
	// pending question or credential request, no terminal input and no
	// recording. Off unless it was turned on. Stopping keeps the worktree and
	// branch, like stopping by hand.
	AutoStopIdle bool `json:"autoStopIdle"`
	// RemoveStopped and RemoveStoppedDays are "remove stopped agents'
	// machines": while on, the daemon removes the machine and worktree of an
	// agent stopped for RemoveStoppedDays when nothing would be lost
	// (StoppedMachines says which). The agent stays as a past agent with its
	// branch, pull request and chat. Off unless it was turned on.
	RemoveStopped     bool `json:"removeStopped"`
	RemoveStoppedDays int  `json:"removeStoppedDays"`
	// DockerPruneOnStop says whether stopping an agent — by hand, retired,
	// idle or every agent at once — first frees its Docker space: its build
	// cache and every image no container uses, never its volumes. On unless
	// it was turned off.
	DockerPruneOnStop bool `json:"dockerPruneOnStop"`
	// IdleTimeSeconds is how long an agent may go idle before AutoStopIdle
	// stops it; DefaultIdleTimeSeconds when nobody chose.
	IdleTimeSeconds int `json:"idleTimeSeconds"`
	// IdleReclaim is "reclaim idle agents' memory": while on, an agent whose
	// chat has been idle IdleFreezeSeconds has what it left running (dev
	// servers, the desktop's browser, watchers, Docker) frozen and the file
	// cache it no longer reads given back, woken as soon as something
	// touches it, and one that finished and stayed idle IdleStopSeconds has
	// its machine stopped, started again by the next message. On unless it
	// was turned off.
	IdleReclaim       bool `json:"idleReclaim"`
	IdleFreezeSeconds int  `json:"idleFreezeSeconds"`
	IdleStopSeconds   int  `json:"idleStopSeconds"`
	// AutoCleanup is "clean up finished agents": while on, an agent whose
	// pull request or branch was merged, or that finished having changed
	// nothing, is removed once it has been idle AutoCleanupIdleSeconds,
	// never one with uncommitted or unpushed work or still working. A
	// removed agent stays in Past agents, from where it can be restored. On
	// unless it was turned off.
	AutoCleanup            bool `json:"autoCleanup"`
	AutoCleanupIdleSeconds int  `json:"autoCleanupIdleSeconds"`
	// RestoreSnapshotDays is how many days a removed agent's restore
	// snapshot (its worktree's files, uncommitted ones included) is kept,
	// after which the daemon deletes it; 0 keeps them for good. 30 unless
	// changed.
	RestoreSnapshotDays int `json:"restoreSnapshotDays"`
	// LeadRecheck is "lead rechecks agents": while on, every
	// LeadRecheckMinutes the daemon wakes each project's chat with a short
	// status of its running agents — only when an agent has been idle a
	// while, and not twice for the same state — so it can retire finished
	// agents.
	LeadRecheck        bool `json:"leadRecheck"`
	LeadRecheckMinutes int  `json:"leadRecheckMinutes"`
	// LeadSleep is "stop idle chats": while on, a chat (a project's or an
	// agent's) that sat idle LeadSleepMinutes has its AI tool stopped to give its memory back,
	// and its next message, notice or schedule resumes the same session.
	// Claude Code only. On unless it was turned off.
	LeadSleep        bool `json:"leadSleep"`
	LeadSleepMinutes int  `json:"leadSleepMinutes"`
	// ImageCache is "shared image cache": while on, every agent's Docker
	// pulls Docker Hub's images through one cache in AgentBox's VM, so an
	// image is downloaded and stored once. On unless it was turned off.
	// Images from other registries (ghcr.io, quay.io…) are pulled directly.
	ImageCache bool `json:"imageCache"`
	// ImageCacheMaxBytes is the most the cache may hold, the images read
	// longest ago going first; DefaultImageCacheMaxBytes when nobody chose.
	// It also never takes the disk below the disk floor.
	ImageCacheMaxBytes        int64 `json:"imageCacheMaxBytes"`
	DefaultImageCacheMaxBytes int64 `json:"defaultImageCacheMaxBytes"`
	// ImageCacheBytes is how much the cache holds now.
	ImageCacheBytes int64 `json:"imageCacheBytes"`
	// PackageCache is "shared package caches": while on, every agent's pnpm,
	// npm, Yarn, Go, pip, uv, Corepack and Playwright download into one
	// directory in AgentBox's VM, so a dependency or a browser is downloaded
	// once. On unless it was turned off.
	PackageCache bool `json:"packageCache"`
	// PackageCacheMaxBytes is the most the caches may hold together, what
	// was used longest ago going first; DefaultPackageCacheMaxBytes when
	// nobody chose. They also never keep the disk below the disk floor.
	PackageCacheMaxBytes        int64 `json:"packageCacheMaxBytes"`
	DefaultPackageCacheMaxBytes int64 `json:"defaultPackageCacheMaxBytes"`
	// PackageCacheBytes is how much they held when last measured.
	PackageCacheBytes int64 `json:"packageCacheBytes"`
	// LocalNodeModules is "Keep agents' node_modules in the VM": while on, a
	// new agent's node_modules are on a disk of AgentBox's VM rather than in
	// its worktree, where the worktree is in a folder the VM shares, and
	// start filled when its lockfile was installed by an agent before. The
	// computer AgentBox runs on sees them empty. On unless it was turned off.
	LocalNodeModules bool `json:"localNodeModules"`

	// ClaudeCodeUpdate is "Keep Claude Code up to date": the daemon moving
	// Claude Code and its ACP adapter past the versions this AgentBox pins,
	// to the newest on npm, without an AgentBox release.
	ClaudeCodeUpdate ToolAutoUpdate `json:"claudeCodeUpdate"`
	// CodexUpdate is "Keep Codex up to date": the same for Codex and codex-acp.
	CodexUpdate ToolAutoUpdate `json:"codexUpdate"`
}

// ToolAutoUpdate is where keeping one AI tool up to date has got to. The
// versions are the tool's own (Claude Code's, not its adapter's).
type ToolAutoUpdate struct {
	// On is the setting. Off, the tool runs the version AgentBox pins.
	On bool `json:"on"`
	// Installed is the version the agents' base image has, "" before there
	// is one; Pinned the one this AgentBox pins, which it never goes below.
	Installed string `json:"installed"`
	Pinned    string `json:"pinned"`
	// Latest is the newest release the last check found, "" before one, and
	// CheckedAt when it ran.
	Latest    string     `json:"latest"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	// Error is why the last check, or the update it started, failed: agents
	// keep Installed.
	Error string `json:"error,omitempty"`
	// Checking is set while a check or its update runs, Job being the
	// update's job once it has one.
	Checking bool   `json:"checking"`
	Job      string `json:"job,omitempty"`
	// Leads is the version project chats run from AgentBox's tools directory
	// on this machine ("" before one is installed there): for Claude Code,
	// the one its adapter's Agent SDK carries; for Codex, its adapter's.
	// LeadsError is why moving it last failed: they keep Leads.
	Leads      string `json:"leads,omitempty"`
	LeadsError string `json:"leadsError,omitempty"`
}

// UpdateSettingsRequest changes what's set; a nil field stays as it is.
type UpdateSettingsRequest struct {
	// DefaultClaudeModel is "" to go back to AgentBox's own default.
	DefaultClaudeModel *string `json:"defaultClaudeModel,omitempty"`
	// DefaultAgentContextWindow and DefaultLeadContextWindow are "" for the
	// installation's compact window, or "1m" for the model's whole window,
	// which is refused for a default model without one, like Haiku. A request
	// that moves a role's model to one without a 1M window has to bring its
	// window back to the compact one in the same request.
	DefaultAgentContextWindow *string `json:"defaultAgentContextWindow,omitempty"`
	// EnforceAgentDefaults turns Settings.EnforceAgentDefaults on or off.
	EnforceAgentDefaults *bool `json:"enforceAgentDefaults,omitempty"`
	// DefaultLeadModel is "" to go back to Claude Code's own default.
	DefaultLeadModel         *string `json:"defaultLeadModel,omitempty"`
	DefaultLeadContextWindow *string `json:"defaultLeadContextWindow,omitempty"`
	// CloneFolder is a full path, or "" to go back to ~/src.
	CloneFolder *string `json:"cloneFolder,omitempty"`
	// DefaultClaudeEffort is "" to go back to AgentBox's own default.
	DefaultClaudeEffort *string `json:"defaultClaudeEffort,omitempty"`
	// DefaultLeadEffort and DefaultLeadMode are "" to go back to Claude
	// Code's own default. Each is refused when the remembered menu doesn't
	// have it.
	DefaultLeadEffort *string `json:"defaultLeadEffort,omitempty"`
	DefaultLeadMode   *string `json:"defaultLeadMode,omitempty"`
	// DefaultCursorModel and DefaultCursorEffort are what new Cursor agents
	// start on, in Cursor's own names; "" goes back to Cursor's Auto and the
	// model's own default level.
	DefaultCursorModel  *string `json:"defaultCursorModel,omitempty"`
	DefaultCursorEffort *string `json:"defaultCursorEffort,omitempty"`
	// DefaultGeminiModel is what new Gemini CLI agents start on, in Gemini
	// CLI's own ids; "" goes back to its Auto.
	DefaultGeminiModel *string `json:"defaultGeminiModel,omitempty"`
	// DefaultCopilotModel is the same for GitHub Copilot CLI; "" goes back to
	// Copilot's own default.
	DefaultCopilotModel *string `json:"defaultCopilotModel,omitempty"`
	// LastAgentPick remembers what the New agent dialog just created an agent
	// with (Settings.LastAgentPick).
	LastAgentPick *AgentPick `json:"lastAgentPick,omitempty"`
	// FirstRunDone, true, ends the first run for good (Settings.FirstRun).
	FirstRunDone *bool `json:"firstRunDone,omitempty"`
	// OpenCodeVersion switches the installation between OpenCode 1 ("1", the
	// default) and OpenCode 2 ("2"), when the base image carries both.
	OpenCodeVersion *string `json:"openCodeVersion,omitempty"`
	// ResumeAfterLimit turns the automatic resume after a Claude usage limit
	// on or off, for every agent.
	ResumeAfterLimit *bool `json:"resumeAfterLimit,omitempty"`
	// ContinueAfterRestart turns "Continue agents after restarts" on or off.
	ContinueAfterRestart *bool `json:"continueAfterRestart,omitempty"`
	// CompactIdleChats turns "Compact idle chats when their cache expires" on
	// or off.
	CompactIdleChats *bool `json:"compactIdleChats,omitempty"`
	// FewerWorkersForMemory turns "Fewer build workers when memory is short"
	// on or off.
	FewerWorkersForMemory *bool `json:"fewerWorkersForMemory,omitempty"`
	// SlowHeavyWriters turns "Slow agents that keep writing to the disk" on
	// or off.
	SlowHeavyWriters *bool `json:"slowHeavyWriters,omitempty"`
	// CreditAITool turns "Credit the AI tool in commits and pull requests"
	// on or off.
	CreditAITool *bool `json:"creditAITool,omitempty"`
	// BuiltWithBadge turns the "Built with AgentBox" footer on agents' pull
	// requests on or off. Either way it counts as answering the offer.
	BuiltWithBadge *bool `json:"builtWithBadge,omitempty"`
	// DismissBuiltWithBadgeOffer closes the offer without turning the
	// footer on.
	DismissBuiltWithBadgeOffer *bool `json:"dismissBuiltWithBadgeOffer,omitempty"`
	// AddClaudeModel puts a model on the Claude model menus by its id, and
	// RemoveClaudeModel takes an added one off.
	AddClaudeModel    *AddClaudeModel `json:"addClaudeModel,omitempty"`
	RemoveClaudeModel *string         `json:"removeClaudeModel,omitempty"`
	// HideClaudeModel leaves a model, by its value, out of the menus, and
	// ShowClaudeModel puts it back. What runs on it isn't touched.
	HideClaudeModel *string `json:"hideClaudeModel,omitempty"`
	ShowClaudeModel *string `json:"showClaudeModel,omitempty"`
	// DismissNewClaudeModel closes the notice of a new model, by its name.
	DismissNewClaudeModel *string `json:"dismissNewClaudeModel,omitempty"`
	// SeeFeature adds a feature's id to SeenFeatures, clearing its dot.
	SeeFeature *string `json:"seeFeature,omitempty"`
	// ForgeGitLab turns GitLab on or off (Settings.ForgeGitLab).
	ForgeGitLab *bool `json:"forgeGitLab,omitempty"`
	// ClaudeCompactWindow is 0 for the model's whole window, or between
	// 100000 and 1000000 tokens.
	ClaudeCompactWindow *int64 `json:"claudeCompactWindow,omitempty"`
	// UpdateCheck turns the daily update check on or off.
	UpdateCheck *bool `json:"updateCheck,omitempty"`
	// UpdateChannel picks what the update check offers: UpdateChannelStable
	// or UpdateChannelNightly. Changing it checks again at once.
	UpdateChannel *string `json:"updateChannel,omitempty"`
	// UsageStats turns the anonymous usage stats on or off. Off also forgets
	// the counts not sent yet.
	UsageStats *bool `json:"usageStats,omitempty"`
	// AgentGPU turns "GPU for agents" on or off.
	AgentGPU *bool `json:"agentGPU,omitempty"`
	// BlockFullSuite turns refusing agents' whole test suites on or off.
	BlockFullSuite *bool `json:"blockFullSuite,omitempty"`
	// CockpitMode turns offering cockpit mode on or off.
	CockpitMode *bool `json:"cockpitMode,omitempty"`
	// QuietLead turns quiet leads on or off.
	QuietLead *bool `json:"quietLead,omitempty"`
	// ChatReadMarker turns keeping how far each chat is read on or off.
	// Either way every position is forgotten.
	ChatReadMarker *bool `json:"chatReadMarker,omitempty"`
	// AdversarialReview turns the adversarial review on or off.
	AdversarialReview *bool `json:"adversarialReview,omitempty"`
	// AdversarialReviewRoute sets where a failing verdict goes
	// (AdversarialRoute*).
	AdversarialReviewRoute *string `json:"adversarialReviewRoute,omitempty"`
	// AdversarialReviewModel sets the reviewer's model; "" goes back to the
	// default.
	AdversarialReviewModel *string `json:"adversarialReviewModel,omitempty"`
	// AutoApproveBypass turns answering Claude Code's own permission
	// requests on bypass permissions on or off.
	AutoApproveBypass *bool `json:"autoApproveBypass,omitempty"`
	// AutoApproveAgents and AutoApproveLeads include or leave out the
	// agents' and the leads' chats.
	AutoApproveAgents *bool `json:"autoApproveAgents,omitempty"`
	AutoApproveLeads  *bool `json:"autoApproveLeads,omitempty"`
	// AutoApproveExcluded replaces the projects left out.
	AutoApproveExcluded *[]string `json:"autoApproveExcluded,omitempty"`
	// ErrorReports turns automatic error reports on or off.
	ErrorReports *bool `json:"errorReports,omitempty"`
	// PRWatch turns the pull request watch on or off.
	PRWatch *bool `json:"prWatch,omitempty"`
	// MergeWhenGreen turns "Resolved — merge when CI is green" on or off.
	MergeWhenGreen *bool `json:"mergeWhenGreen,omitempty"`
	// MaxRunning sets Settings.MaxRunning, 1 to 64.
	MaxRunning *int `json:"maxRunning,omitempty"`
	// AgentQueue turns Settings.AgentQueue on or off.
	AgentQueue *bool `json:"agentQueue,omitempty"`
	// MediaRetention is one of the MediaRetention values.
	MediaRetention *string `json:"mediaRetention,omitempty"`
	// Language sets Settings.Language: a language tag, "" going back to
	// DefaultLanguage.
	Language *string `json:"language,omitempty"`
	// Timezone sets Settings.Timezone: an IANA name, which the app sends as
	// it starts.
	Timezone *string `json:"timezone,omitempty"`
	// AutoStopIdle turns "auto-stop idle agents" on or off.
	AutoStopIdle *bool `json:"autoStopIdle,omitempty"`
	// RemoveStopped turns "remove stopped agents' machines" on or off, and
	// RemoveStoppedDays is after how many days, from 1 to 365.
	RemoveStopped     *bool `json:"removeStopped,omitempty"`
	RemoveStoppedDays *int  `json:"removeStoppedDays,omitempty"`
	// DockerPruneOnStop turns freeing an agent's Docker space on stop on or
	// off.
	DockerPruneOnStop *bool `json:"dockerPruneOnStop,omitempty"`
	// IdleTimeSeconds is how long AutoStopIdle waits before stopping an idle
	// agent, at least 60.
	IdleTimeSeconds *int `json:"idleTimeSeconds,omitempty"`
	// IdleReclaim turns "reclaim idle agents' memory" on or off;
	// IdleFreezeSeconds and IdleStopSeconds set its waits, from 60 seconds
	// to a day.
	IdleReclaim       *bool `json:"idleReclaim,omitempty"`
	IdleFreezeSeconds *int  `json:"idleFreezeSeconds,omitempty"`
	IdleStopSeconds   *int  `json:"idleStopSeconds,omitempty"`
	// AutoCleanup turns "clean up finished agents" on or off, and
	// AutoCleanupIdleSeconds sets how long an agent is idle first, from 60
	// seconds to 30 days.
	AutoCleanup            *bool `json:"autoCleanup,omitempty"`
	AutoCleanupIdleSeconds *int  `json:"autoCleanupIdleSeconds,omitempty"`
	// RestoreSnapshotDays sets how many days removed agents' restore
	// snapshots are kept, 0 (for good) to 3650.
	RestoreSnapshotDays *int `json:"restoreSnapshotDays,omitempty"`
	// LeadRecheck turns "lead rechecks agents" on or off, and
	// LeadRecheckMinutes is how often, from 5 to 1440.
	LeadRecheck        *bool `json:"leadRecheck,omitempty"`
	LeadRecheckMinutes *int  `json:"leadRecheckMinutes,omitempty"`
	// LeadSleep turns "stop idle chats" on or off, and LeadSleepMinutes is
	// after how long, from 5 to 1440.
	LeadSleep        *bool `json:"leadSleep,omitempty"`
	LeadSleepMinutes *int  `json:"leadSleepMinutes,omitempty"`
	// DiskFloorMin sets Settings.DiskFloorMin, in bytes, 0 going back to the
	// default; DiskFloorPercent sets Settings.DiskFloorPercent, a negative
	// one going back to the default.
	DiskFloorMin     *int64   `json:"diskFloorMin,omitempty"`
	DiskFloorPercent *float64 `json:"diskFloorPercent,omitempty"`
	// AgentMemoryShare sets Settings.AgentMemoryShare, in percent, 0 going
	// back to the default. Running agents take it at once.
	AgentMemoryShare *int `json:"agentMemoryShare,omitempty"`
	// ImageCache turns the shared image cache on or off, for running agents
	// at once and for the others as they start.
	ImageCache *bool `json:"imageCache,omitempty"`
	// ImageCacheMaxBytes sets its cap, 0 going back to the default; at least
	// 1 GiB otherwise.
	ImageCacheMaxBytes *int64 `json:"imageCacheMaxBytes,omitempty"`
	// ClearImageCache empties it.
	ClearImageCache bool `json:"clearImageCache,omitempty"`
	// PackageCache turns the shared package caches on or off, for running
	// agents at once and for the others as they start.
	PackageCache *bool `json:"packageCache,omitempty"`
	// PackageCacheMaxBytes sets their cap, 0 going back to the default; at
	// least 1 GiB otherwise.
	PackageCacheMaxBytes *int64 `json:"packageCacheMaxBytes,omitempty"`
	// ClearPackageCache empties them.
	ClearPackageCache bool `json:"clearPackageCache,omitempty"`
	// LocalNodeModules turns "Keep agents' node_modules in the VM" on or off,
	// for agents made from now on.
	LocalNodeModules *bool `json:"localNodeModules,omitempty"`
	// ClaudeCodeAutoUpdate turns "Keep Claude Code up to date" on, which
	// checks at once, or off, which puts agents back on the pinned versions.
	ClaudeCodeAutoUpdate *bool `json:"claudeCodeAutoUpdate,omitempty"`
	// CheckClaudeCode checks for a newer Claude Code now, while it's on.
	CheckClaudeCode bool `json:"checkClaudeCode,omitempty"`
	// CodexAutoUpdate and CheckCodex are the same for "Keep Codex up to date".
	CodexAutoUpdate *bool `json:"codexAutoUpdate,omitempty"`
	CheckCodex      bool  `json:"checkCodex,omitempty"`
}

// DefaultLanguage is Settings.Language when nobody chose one.
const DefaultLanguage = "en-US"

// How long a removed agent's media is kept (Settings.MediaRetention).
// Immediately deletes it with the agent; forever never purges it.
const (
	MediaRetentionImmediately = "immediately"
	MediaRetentionDay         = "1d"
	MediaRetentionWeek        = "7d"
	MediaRetentionMonth       = "30d"
	MediaRetentionForever     = "forever"
)

type Agent struct {
	// Untrusted is set on an agent made for a pull request from a fork the
	// user hadn't allowed: it was given no secrets, connectors or GitHub
	// account, for as long as it lives.
	Untrusted *UntrustedPull `json:"untrusted,omitempty"`

	Ref        string `json:"ref"`
	Project    string `json:"project"`
	Name       string `json:"name"`
	Title      string `json:"title"` // what the user calls the agent; may be empty
	Instance   string `json:"instance"`
	AI         string `json:"ai"`
	Autonomous bool   `json:"autonomous"`
	Branch     string `json:"branch"`
	BaseRef    string `json:"baseRef"`
	BaseCommit string `json:"baseCommit"`
	Worktree   string `json:"worktree"`
	Source     string `json:"source"`
	// Placement is where the agent's machine runs: absent for this machine, or
	// "pool:<name>".
	Placement string `json:"placement,omitempty"`
	// ClaudeAccount is the Claude Code account whose token the agent holds.
	ClaudeAccount string `json:"claudeAccount"`
	// CodexAccount, OpenCodeAccounts (provider → account), CursorAccount and GeminiAccount
	// are the accounts whose login it was given for its tool, when it runs
	// that tool.
	CodexAccount     string            `json:"codexAccount,omitempty"`
	OpenCodeAccounts map[string]string `json:"openCodeAccounts,omitempty"`
	CursorAccount    string            `json:"cursorAccount,omitempty"`
	GeminiAccount    string            `json:"geminiAccount,omitempty"`
	CopilotAccount   string            `json:"copilotAccount,omitempty"`
	// GitHubAccount is the GitHub account whose token the agent holds; empty
	// means it has none.
	GitHubAccount string `json:"githubAccount"`
	// Interface is how you work with the AI tool: chat, in the app's Chat tab,
	// or cli, its own command line in the terminal.
	Interface string `json:"interface"`
	Chat      string `json:"chat,omitempty"` // the chat session's state, while this daemon has one
	// LeadSession is the session of its project's chat that made it, and
	// that its notices go to (LeadSession.ID): absent for nobody's, as an
	// agent the user made is, whose notices go to the session most recently
	// active.
	LeadSession string `json:"leadSession,omitempty"`
	// StalledSince is set while its chat's running turn has stalled
	// (ChatSession.StalledSince): its chat still says running, but nothing
	// has come of it since then.
	StalledSince *time.Time `json:"stalledSince,omitempty"`
	// Context is how full its chat's context window is; absent when the AI
	// tool hasn't said, and for an agent without a chat.
	Context *AgentContext `json:"context,omitempty"`
	// Stuck is the git operation its worktree was left in the middle of,
	// while the agent sits idle. Absent while it works, and for a pool agent,
	// whose worktree is in its pod.
	Stuck *AgentStuck `json:"stuck,omitempty"`
	// Background is what its chat left running when its last turn ended — a
	// background command, a monitor — by description (ChatSession.Background).
	// While any runs, an agent whose chat is ready is awaiting, not idle: the
	// work's end wakes it, and it hasn't finished.
	Background []string `json:"background,omitempty"`
	// Outcome is how the agent's last turn left it, as the daemon judged it
	// when the turn ended (AgentOutcome*): it says what an agent whose chat
	// is ready is doing — asking, done, stopped on an error, idle. Empty
	// while nothing has been judged, as for an agent that hasn't had a turn.
	// A running chat is working whatever it says.
	Outcome string `json:"outcome,omitempty"`
	// OutcomeNote is what to show with Outcome: the question it asked, the
	// error it stopped on, why it isn't resuming.
	OutcomeNote string `json:"outcomeNote,omitempty"`
	// OutcomeUntil is when an agent with outcome "limited" resumes by itself.
	// Absent means AgentBox won't (the setting is off, or it has waited
	// enough times): "Resume now" is the way on.
	OutcomeUntil *time.Time `json:"outcomeUntil,omitempty"`
	// ChangesRequested is what the user asked it to change from the review
	// (RequestChangesRequest), while it works on that: set from the request
	// until its chat's turn ends.
	ChangesRequested string `json:"changesRequested,omitempty"`
	State            string `json:"state"` // running, stopped, paused, initializing, incomplete, missing, queued or unknown (Unreachable)
	// QueuePosition is a queued agent's place in its project's queue, 1 for
	// the next to start; 0 for any agent that isn't queued.
	QueuePosition int `json:"queuePosition,omitempty"`
	// Waiting says, in one line, why a queued agent hasn't started yet: the
	// project runs as many as it may, or a running agent is changing files
	// its task names.
	Waiting string `json:"waiting,omitempty"`
	// Overlaps are the other agents of its project that changed some of the
	// same files as this one, with those files. Absent when none did.
	Overlaps []FileOverlap `json:"overlaps,omitempty"`
	// WaitingForImage is set while an initializing agent waits for the base
	// image, which is being downloaded or built (ImageStatus says how far):
	// its worktree and branch are there, and its machine is made as soon as
	// the image is ready.
	WaitingForImage bool `json:"waitingForImage,omitempty"`
	// PoolQueue is set while a pool agent's machine waits for a runner in its
	// pool's queue, being made or started again; absent once a runner took
	// it, and for an agent on this machine.
	PoolQueue *PoolQueue `json:"poolQueue,omitempty"`
	// PoolRunner is the runner pod a pool agent's machine runs in, once a
	// runner took its placement; absent before, and for an agent on this
	// machine.
	PoolRunner *PoolRunner `json:"poolRunner,omitempty"`
	// Unreachable is set for a pool agent whose hub can't be reached right
	// now: State is what its machine last was, "unknown" when AgentBox
	// hasn't heard since it started. The machine may well be running.
	Unreachable bool `json:"unreachable,omitempty"`
	// CreateJob is the job making the agent, while one is: cancelling it
	// (POST /v1/jobs/{id}/cancel) stops making it, and removes it.
	CreateJob string `json:"createJob,omitempty"`
	// Memory is what the daemon holds of the agent: its machine waiting to
	// boot. Absent when it holds nothing.
	Memory *MemoryHold `json:"memory,omitempty"`
	// Reclaimed says idle reclaim has its memory (Settings.IdleReclaim):
	// "frozen" when what it left running is frozen by idle reclaim,
	// "stopped" when its machine was stopped after it finished. Absent
	// otherwise.
	Reclaimed string `json:"reclaimed,omitempty"`
	// Hold says the agent is On hold, its machine stopped or not yet booted:
	// HoldMemory while its boot waits its turn, a few seconds, or for the
	// user's computer to be over its hard floor (Memory says which), and
	// boots by itself; HoldIdle after it sat
	// idle, until a message, opening it or its lead starts it again;
	// HoldRestart after AgentBox stopped unexpectedly, or restarted too many
	// times in a row while it worked, until the user resumes it
	// (RestartHold). Absent otherwise. Being on hold never removes an agent.
	Hold string `json:"hold,omitempty"`
	// Goal is what it works towards (AgentGoal): absent for an agent with
	// none.
	Goal      *AgentGoal `json:"goal,omitempty"`
	IP        string     `json:"ip"`
	CreatedAt time.Time  `json:"createdAt"`
	// Computer is the other AgentBox Connect computer the agent runs on,
	// absent for this computer's own: the daemon reaches it there over its
	// Connect session (connectview.go), and its name here is "<name>@<id>".
	Computer *OnComputer `json:"computer,omitempty"`
}

// AgentContext is how full an agent's context window is.
type AgentContext struct {
	// Percent is of the window it compacts at (ChatSession.ContextSize), at
	// most 100: what the app's context ring shows.
	Percent int `json:"percent"`
	// At is when the AI tool said so; absent when that isn't known.
	At *time.Time `json:"at,omitempty"`
}

// AgentStuck is a git operation left unfinished in an agent's worktree.
type AgentStuck struct {
	Git   string    `json:"git"` // GitRebase, GitMerge or GitCherryPick
	Since time.Time `json:"since"`
}

// The git operations an AgentStuck names.
const (
	GitRebase     = "rebase"
	GitMerge      = "merge"
	GitCherryPick = "cherry-pick"
)

// OnComputer is the other AgentBox Connect computer an agent or a session of
// a project's chat is on, shown in this computer's project as its own are.
type OnComputer struct {
	ID   string `json:"id"` // its Connect machine id
	Name string `json:"name"`
	// Online is false while it can't be reached: what is shown is its last
	// synced state, read-only.
	Online bool `json:"online"`
}

// ArchivedAgent is a past agent: one whose machine was removed, by the user or
// the lead's retire_agent, kept with its chat until the user deletes it.
type ArchivedAgent struct {
	Ref     string `json:"ref"`
	Project string `json:"project"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	// Task is its first message, as it was sent.
	Task       string    `json:"task"`
	AI         string    `json:"ai"`
	Interface  string    `json:"interface"`
	Branch     string    `json:"branch"`
	BaseRef    string    `json:"baseRef"`
	BaseCommit string    `json:"baseCommit"`
	CreatedAt  time.Time `json:"createdAt"`
	ArchivedAt time.Time `json:"archivedAt"`
	// PR is its pull request as last read: when it was archived, and since
	// for one still open. Absent when none was found.
	PR *PullRequest `json:"pr,omitempty"`
	// Tokens and CostUSD are what its chat used, from the token ledger.
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"costUsd"`
}

// The pull request states GET /v1/archived-agents filters on (its pr
// parameter): PRStateNone is an agent with none.
const (
	PRStateOpen   = "open"
	PRStateMerged = "merged"
	PRStateClosed = "closed"
	PRStateNone   = "none"
)

// DeleteArchivedRequest deletes past agents in bulk, by ref (project/name).
type DeleteArchivedRequest struct {
	Refs []string `json:"refs"`
}

// DeleteArchivedResult is what a bulk delete did: Deleted by ref, and Failed
// with why for any it couldn't.
type DeleteArchivedResult struct {
	Deleted []string          `json:"deleted"`
	Failed  map[string]string `json:"failed,omitempty"`
}

// ContinueArchivedRequest starts a new agent from a past one's branch, given a
// short summary of its chat and then Message, when there is one.
type ContinueArchivedRequest struct {
	Message string `json:"message,omitempty"`
	// AI is the new agent's tool; empty is the past agent's.
	AI string `json:"ai,omitempty"`
}

// WorktreeFiles is an agent's or a project's lead's worktree files, for @
// mentions in the composer: paths, relative to its root, tracked plus
// untracked-but-not-ignored. Truncated means there were more than were sent.
type WorktreeFiles struct {
	Files     []string `json:"files"`
	Truncated bool     `json:"truncated"`
}

type CreateAgentRequest struct {
	// Task, when set, is sent to the agent as its first message once it is
	// ready. A project's chat uses it to hand work over in one step.
	Task string `json:"task,omitempty"`
	// Pull is the number of the pull request the agent is made for: to review
	// it, try it or carry it on. When it is from a fork the user hasn't
	// allowed, the agent is made untrusted (Agent.Untrusted). Left out, the
	// daemon takes it from a pull request's number in Title or Task, or from
	// where the agent starts.
	Pull int `json:"pull,omitempty"`
	// Continues is the daemon's own, never sent: what the past agent this one
	// carries on was made for, when that was untrusted. Allowing the pull
	// request since changes nothing about the work it left.
	Continues *UntrustedPull `json:"-"`
	// Fork is the daemon's own, never sent: what it found out about the pull
	// request the agent is for, before it chose where the agent runs.
	Fork ForkRead `json:"-"`
	// Issue, when set, is the number of one of the project's GitHub issues
	// the agent is made for: its task is the issue (title, body and comments)
	// followed by Task, when there is one, its pull request is to say
	// "Closes #N", and the issue shows the agent in the Issues view. Title
	// and Branch are made from the issue when left empty.
	Issue   int    `json:"issue,omitempty"`
	Project string `json:"project"`
	// Machine, when set, runs the agent on another machine of the project
	// (GET /v1/projects/{project}/machines): a hub machine by name or ID,
	// "connect:<id>" for a computer of the AgentBox Connect account, or
	// "share:<id>" for a paired AgentBox's. The job is that machine's, its
	// notices come back here as the lead's do, and the project's chat hears
	// them. Empty is this machine.
	Machine string `json:"machine,omitempty"`
	Name    string `json:"name,omitempty"`
	Title   string `json:"title,omitempty"`
	// Branch is the slug the agent's branch is named with, after the
	// project's prefix: lowercase kebab-case, like "fix-login-redirect".
	// Empty makes one from Title, then Task, then the agent's name; a
	// branch already taken gets -2, -3… appended.
	Branch    string `json:"branch,omitempty"`
	AI        string `json:"ai"`
	Interface string `json:"interface,omitempty"` // chat (the default) or cli
	// Autonomous starts the AI tool without permission prompts, the agent's
	// own machine being the sandbox. Absent means autonomous, which is what
	// every surface that creates an agent already does; send false explicitly
	// for an agent that asks first.
	Autonomous *bool `json:"autonomous,omitempty"`
	// Model is the model this one agent starts on, whatever the installation's
	// default is. Absent falls back to that default, and then to AgentBox's
	// own. It is stored as given, not checked against the account's menu: the
	// tool resolves a preference itself, and one it refuses is reported in the
	// agent's chat rather than quietly swapped. For AI "claude" it is a Claude
	// Code model name, and for "opencode" one of OpenCode's "provider/model"
	// ids; sending it for Codex or for an agent with no AI tool is an error,
	// so a choice that could never apply fails where it was made.
	Model *string `json:"model,omitempty"`
	// Effort is how hard this one agent thinks, with the same fallback as
	// Model. It is a Claude Code setting only: no other tool has one. Unlike a model, an effort the
	// adapter has never advertised is refused outright rather than resolved,
	// so a value outside the remembered menu is rejected here.
	Effort *string `json:"effort,omitempty"`
	// ContextWindow is where this agent's chat compacts, like "200k" or
	// "1m", and must be one of its model's (D91). Omitted is the
	// installation's compact window. Claude Code agents only.
	ContextWindow *string `json:"contextWindow,omitempty"`
	From          string  `json:"from,omitempty"`
	// StartAt, when set, is the commit or ref the agent's branch starts at
	// instead of From's tip; From stays the branch it is based on.
	StartAt string `json:"startAt,omitempty"`
	// Placement is where the machine runs: "local", "pool:<name>", or empty
	// for the project's.
	Placement string `json:"placement,omitempty"`
	// ClaudeAccount overrides the project's Claude Code account for this agent.
	ClaudeAccount string `json:"claudeAccount,omitempty"`
	// CodexAccount, OpenCodeAccounts (provider → account), CursorAccount and GeminiAccount
	// override the project's for an agent on that tool.
	CodexAccount     string            `json:"codexAccount,omitempty"`
	OpenCodeAccounts map[string]string `json:"openCodeAccounts,omitempty"`
	CursorAccount    string            `json:"cursorAccount,omitempty"`
	GeminiAccount    string            `json:"geminiAccount,omitempty"`
	CopilotAccount   string            `json:"copilotAccount,omitempty"`
	// GitHubAccount overrides the project's GitHub account for this agent.
	GitHubAccount string `json:"githubAccount,omitempty"`
	NoEnv         bool   `json:"noEnv,omitempty"`
	Clean         bool   `json:"clean,omitempty"`
	// CatchUp brings the new agent's machine up to the base image AgentBox
	// makes now, before it is given its task: the system packages and the
	// agent tools its project's base is behind on. It is how refreshing a
	// project base catches the base up, and the task is told what was done,
	// or what failed. An agent that isn't behind is left as it is.
	CatchUp bool `json:"catchUp,omitempty"`
	// FinishNotice is this one agent's own choice of what it does to the
	// project's chat when it genuinely finishes: "chat" wakes it and "off"
	// only records the finish. It only matters when the project's own
	// FinishNotices is "lead" — otherwise the project decides for every
	// agent and this is ignored. Empty defers to the project, which for
	// "lead" means the same as "chat".
	FinishNotice string `json:"finishNotice,omitempty"`
	// Goal is what the agent works towards, with checks the daemon verifies
	// after each of its turns (AgentGoal).
	Goal *GoalSpec `json:"goal,omitempty"`
	// Queue and Size are accepted for the callers that still send them,
	// and do nothing: an agent queues when its project already runs as many
	// as it may (Project.MaxRunningNow), whatever a create says, and the
	// VM's memory pressure, not a size, decides when its heavy commands run.
	Queue *bool  `json:"queue,omitempty"`
	Size  string `json:"size,omitempty"`
	// IgnoreOverlap starts the agent even though files its task names are
	// being changed by a running agent of the project. Without it, such an
	// agent waits in the queue until that one has finished (Agent.Waiting).
	IgnoreOverlap bool `json:"ignoreOverlap,omitempty"`
	// Connectors limits which of the project's connectors the agent is
	// given, by name; absent gives it every one, and an empty list none. An
	// agent's own connectors, added to it later, aren't limited by it.
	Connectors *[]string `json:"connectors,omitempty"`
	// HookVars are kept on the agent for the project's lifecycle hooks,
	// whose templates read them as {{vars.<name>}} and whose when conditions
	// test them: a board card the task already has, say, so the hook that
	// makes one is skipped.
	HookVars map[string]string `json:"hookVars,omitempty"`
	// ToolNotice is the daemon's own, never sent: why an agent that named no
	// AI tool runs Claude Code rather than its lead's (Job.Notice).
	ToolNotice string `json:"-"`
	// RanOn and PlaceNotice are the daemon's own too, never sent: where the
	// past agent it continues ran, and where an agent that named no place is
	// made and why (Job.Notice; internal/daemon/places.go).
	RanOn       string `json:"-"`
	PlaceNotice string `json:"-"`
	// OriginID, OriginName and OriginProject are, for an agent another
	// machine's lead asked for through the hub, that machine's environment
	// and the project there, whose lead its notices go to. Only the daemon
	// sets them, from what the hub says (internal/daemon/peers.go).
	OriginID      string `json:"-"`
	OriginName    string `json:"-"`
	OriginProject string `json:"-"`
	// OriginSession is the session of that project's chat whose lead asked
	// for it, which its notices go to there.
	OriginSession string `json:"-"`
	// LeadSession is the session of the project's chat that asked for it,
	// whose notices it goes to: set by the daemon from the lead socket the
	// request came in on, never sent. "" is Main.
	LeadSession string `json:"-"`
	// SharedBy is the paired AgentBox the agent counts against
	// (internal/daemon/sharepeers.go), set by the daemon.
	SharedBy string `json:"-"`
	// ShareHold is the slot of SharedBy's held for the agent from when its
	// create was accepted until its job ends (holdShareSlot), set by the
	// daemon.
	ShareHold string `json:"-"`
}

// MemoryHold is what the daemon holds of an agent: its machine's boot, in
// turn or for the user's computer. Nothing else waits or is paused for
// memory.
//
// Only Machine ("waiting"), Since and Why (HoldWhyTurn or HoldWhyHost) are
// set now. The rest is a daemon before this one's, which the apps still
// read from one: Waiting, heavy commands waiting for memory (until 19 Nov
// 2026), and the experimental "Pause whole agents for memory" (gone, 24 Nov
// 2026): Paused heavy commands, Machine "paused", Ahead, a pressure.Reason
// for Why with its Stalled and Rate, Available, Total and SwapFull.
type MemoryHold struct {
	Paused  int `json:"paused,omitempty"`
	Waiting int `json:"waiting,omitempty"`
	// Machine is "waiting" while the agent's machine waits to boot, "" for
	// nothing.
	Machine string `json:"machine,omitempty"`
	Ahead   int    `json:"ahead,omitempty"`
	// Since is when it began to wait.
	Since time.Time `json:"since"`
	// Why is what it waits for: HoldWhyTurn or HoldWhyHost.
	Why     string  `json:"why,omitempty"`
	Stalled float64 `json:"stalled,omitempty"`
	Rate    int64   `json:"rate,omitempty"`
	// Available and Total are the VM's memory, MemAvailable and MemTotal.
	Available int64 `json:"available,omitempty"`
	Total     int64 `json:"total,omitempty"`
	SwapFull  bool  `json:"swapFull,omitempty"`
}

// PressureStatus is the VM's memory pressure and the heavy commands going:
// GET /v1/pressure.
type PressureStatus struct {
	// Some and Full are the VM's memory PSI, avg10: the share of the last 10
	// seconds, in percent, some task (Some) or every task (Full) stalled
	// waiting for memory.
	Some float64 `json:"some"`
	Full float64 `json:"full"`
	// Why is how short the VM's memory is now, a pressure.Reason; nothing
	// waits for it.
	Why string `json:"why,omitempty"`
	// Runs are the heavy commands going, oldest first.
	Runs []HeavyRun `json:"runs"`
	// Host is the last report of the user's computer's own load
	// (internal/hostload), when one came within HostLoadTTL.
	Host *HostLoad `json:"host,omitempty"`
	// Agents is every agent's machine together under their shared limit,
	// in AgentBox's VM; nil outside it.
	Agents *AgentsMemory `json:"agents,omitempty"`
}

// AgentsMemory is every agent's machine together under the shared limit
// they are placed in (agentbox.agents): what they use, its memory.high (none,
// 0, since nothing waits for memory) and the memory.max past which the kernel
// kills in them (0 for none), and the share of the last 10 seconds, in
// percent, some task of theirs stalled on memory. The limit is the VM's
// memory less what everything else in it holds and a margin.
type AgentsMemory struct {
	Used    int64   `json:"used"`
	High    int64   `json:"high,omitempty"`
	Max     int64   `json:"max,omitempty"`
	Stalled float64 `json:"stalled,omitempty"`
}

// HostLoadTTL is how long the daemon goes by a HostLoad: a front end reports
// every couple of seconds, and one that stops (the app closed, on a Mac or
// Windows) holds nothing back.
const HostLoadTTL = 15 * time.Second

// HostLoad is how loaded the computer AgentBox's VM runs on is, as its front
// end reads it, PUT /v1/host/load. Nothing waits or runs fewer jobs for it
// (24 Nov 2026, the user's decision): what the daemon acts on is HoldBoots,
// Reclaim and VMCeiling.
type HostLoad struct {
	OS string `json:"os"` // "linux", "darwin" or "windows"
	// Memory, CPU and IO are the host's PSI some avg10, in percent (Linux);
	// -1 where there's none.
	Memory float64 `json:"memory"`
	CPU    float64 `json:"cpu"`
	IO     float64 `json:"io"`
	// CPUShare is the share of all cores busy, in percent (Windows); -1
	// elsewhere.
	CPUShare float64 `json:"cpuShare"`
	// Level is a Mac's memory pressure level: normal, warn or critical.
	Level       string `json:"level,omitempty"`
	MemoryTotal int64  `json:"memoryTotal,omitempty"`
	Available   int64  `json:"available,omitempty"`
	// Why is what is over its threshold now: "memory", "cpu" or "io"; ""
	// for nothing. Shown, never acted on.
	Why string `json:"why,omitempty"`
	// Reclaim asks the daemon to drop the VM's caches so their memory goes
	// back to the host: set by front ends that don't size the VM's memory
	// themselves (Lima, WSL), while the host is short of memory.
	Reclaim bool `json:"reclaim,omitempty"`
	// VMCeiling is the most the VM may grow to now, which the agents'
	// shared limit follows rather than the cap: what it holds of the
	// host's memory and what the host has available beyond its reserve, no
	// more than the cap. 0 when the front end doesn't size the VM itself.
	VMCeiling int64 `json:"vmCeiling,omitempty"`
	// HoldBoots says the host is below its hard floor now (the larger of
	// 2 GiB and 6% of its memory, Cloud Hypervisor's supervisor): no agent's
	// machine boots until it is over it again, the supervisor stopping
	// agents meanwhile.
	HoldBoots bool      `json:"holdBoots,omitempty"`
	At        time.Time `json:"at"`
}

// HeavyRun is one heavy command of an agent's.
type HeavyRun struct {
	Agent   string `json:"agent"` // its ref
	Key     string `json:"key"`
	Command string `json:"command,omitempty"`
	// State is "running". A daemon before this one's also said "waiting"
	// (until 19 Nov 2026) and "paused" (by "Pause whole agents for
	// memory", gone 24 Nov 2026).
	State string    `json:"state"`
	Since time.Time `json:"since"`
	// Placed says its processes are in a cgroup of their own.
	Placed bool `json:"placed,omitempty"`
	// Workers is how many workers it started with, and why; nil when its
	// start wasn't seen by this daemon.
	Workers *HeavyWorkers `json:"workers,omitempty"`
}

type ForkRequest struct {
	Name     string `json:"name,omitempty"`
	Title    string `json:"title,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
	// Checkpoint forks from one of the source's checkpoints instead (its ID,
	// or a turn's number): the branch starts from its files, and the new
	// agent's chat from the conversation up to that turn.
	Checkpoint string `json:"checkpoint,omitempty"`
}

// A Checkpoint is an agent's worktree at the end of one of its chat turns
// (kind "turn"), or as it was just before a rollback (kind "saved"), which
// can be forked from but not rolled back to.
type Checkpoint struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Turn is the chat item ID of the user message heading the turn, and
	// Number which turn of the conversation it is, from 1.
	Turn      string    `json:"turn,omitempty"`
	Number    int       `json:"number"`
	Prompt    string    `json:"prompt"`
	Commit    string    `json:"commit"`
	Head      string    `json:"head"`
	CreatedAt time.Time `json:"createdAt"`
}

// RollbackRequest puts an agent's worktree and conversation back to the end
// of a turn: Checkpoint is its checkpoint's ID, or the turn's number.
type RollbackRequest struct {
	Checkpoint string `json:"checkpoint"`
}

// RollbackResult says where what the agent had before the rollback was saved.
type RollbackResult struct {
	Saved Checkpoint `json:"saved"`
}

// UpdateAgentRequest changes what's set; a nil field stays as it is.
type UpdateAgentRequest struct {
	Title *string `json:"title,omitempty"`
	// ClaudeAccount writes another stored account's token into the agent;
	// "" goes back to the project's account.
	ClaudeAccount *string `json:"claudeAccount,omitempty"`
	// GitHubAccount writes another stored account's token into the agent;
	// "" goes back to the project's account.
	GitHubAccount *string `json:"githubAccount,omitempty"`
	// Interface switches between the chat and the AI tool's command line.
	Interface *string `json:"interface,omitempty"`
}

// AgentAccountRequest moves a running agent to another account of its AI
// tool (the lead's switch_agent_account): Account for Claude Code, Codex,
// Cursor or Gemini CLI, "" for the project's; OpenCodeAccounts, provider → account, laid
// over the ones an OpenCode agent has.
type AgentAccountRequest struct {
	Account          string            `json:"account,omitempty"`
	OpenCodeAccounts map[string]string `json:"openCodeAccounts,omitempty"`
}

// AgentAccountSwitch is what moving an agent to another account did.
type AgentAccountSwitch struct {
	Agent string `json:"agent"`
	Tool  string `json:"tool"` // how to say it: "Claude Code"
	// Account is the one it runs on now, OpenCode's as "provider: account, …".
	Account string `json:"account"`
	// Note is what its chat said about the move, "" when no chat was running
	// (the next one starts on the new account).
	Note string `json:"note,omitempty"`
	// Resumes says its chat's session carries on on the new account; false
	// when the tool's adapter can't resume a session.
	Resumes bool `json:"resumes"`
}

type Snapshot struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	Head      string    `json:"head"`
}

type SnapshotRequest struct {
	Name       string `json:"name,omitempty"`
	Consistent bool   `json:"consistent,omitempty"`
}

type RestoreRequest struct {
	Snapshot string `json:"snapshot"`
}

// RecreateRequest gives an agent whose machine is gone a new one from the base
// image, for its worktree, branch and chat, which stay as they are: what
// `agentbox vm migrate` does for each agent it moves into AgentBox's VM.
type RecreateRequest struct {
	// Home is a directory, on the daemon's machine, whose contents go into
	// the agent user's home before its AI tool starts: the old machine's chat
	// sessions, so its chat resumes where it was.
	Home string `json:"home,omitempty"`
	// Stopped leaves the new machine stopped, for an agent that wasn't running.
	Stopped bool `json:"stopped,omitempty"`
}

// MoveRequest moves an agent to another machine, where it carries on from
// where it was: its branch, its worktree with what is uncommitted and
// untracked in it, its conversation and, for Claude Code, its session. What
// ran in its machine — processes, Docker containers, its desktop — doesn't
// come along. Between this machine and a pool its row, chat, pull request
// watch and review stay its own; to a paired AgentBox they all go with it, and
// it is a past agent here.
type MoveRequest struct {
	// To is where: "local" for this machine, "pool:<name>", or a paired
	// AgentBox this one pasted the link of, by its name or ID (or
	// "agentbox:<name>"), which must let this one send it agents.
	To string `json:"to"`
}

// MoveResult is what a move job answers.
type MoveResult struct {
	Agent Agent `json:"agent"`
	// From and To are the placements it moved between.
	From string `json:"from"`
	To   string `json:"to"`
	// Head is its branch's commit, and WIP the commit of its worktree on it,
	// as they were moved.
	Head string `json:"head"`
	WIP  string `json:"wip"`
	// SessionCarried says its AI tool's session came along and resumes;
	// otherwise a new session is told the conversation.
	SessionCarried bool `json:"sessionCarried"`
	// Resumed says a turn the move cut short carries on there.
	Resumed bool `json:"resumed"`
	// AgentBox is the paired AgentBox it moved to, by name, and Ref the
	// agent as that AgentBox knows it now (project/agent); both empty for a
	// move on this AgentBox, whose Agent is the agent as it is now.
	AgentBox string `json:"agentBox,omitempty"`
	Ref      string `json:"ref,omitempty"`
}

// SyncedAgent is an agent of a project synced with the user's other computers
// that another of them carries on, as this computer last heard of it
// (GET /v1/projects/{project}/synced-agents). Moving it "local" carries it on
// here ("Continue here"), whether or not that computer is on.
type SyncedAgent struct {
	// ID is the agent's own, the same on every computer; Name its name there.
	ID     string `json:"id"`
	Name   string `json:"name"`
	Title  string `json:"title,omitempty"`
	AI     string `json:"ai"`
	Branch string `json:"branch"`
	// Status is its status there, and Activity what it was doing (working,
	// asking, done, failed), when last heard.
	Status   string `json:"status"`
	Activity string `json:"activity,omitempty"`
	// Computer is the computer that runs it (its Connect machine id), and
	// ComputerName how it reads.
	Computer     string `json:"computer"`
	ComputerName string `json:"computerName"`
	// UpdatedAt is when that computer last wrote its record, and SyncedAt
	// when this one last synced with it: how old the copy here is.
	UpdatedAt time.Time `json:"updatedAt"`
	SyncedAt  time.Time `json:"syncedAt,omitzero"`
	// WIP is the work in progress it last pushed to GitHub.
	WIP string `json:"wip,omitempty"`
}

// MigrationCheckRequest asks the daemon to compare what it has with a copy of
// another installation's state.db it was made from (POST /v1/migration/check).
type MigrationCheckRequest struct {
	// Backup is that copy, a path on the daemon's machine.
	Backup string `json:"backup"`
}

// MigrationCheck is what the daemon found: everything Backup had, and whether
// it's here. OK is no problems.
type MigrationCheck struct {
	OK bool `json:"ok"`
	// Found are the things that arrived, one line each, like "2 projects:
	// blog, shop".
	Found []string `json:"found"`
	// Problems are what's missing, one line each.
	Problems []string `json:"problems"`
}

type Base struct {
	Snapshot  string    `json:"snapshot"`
	SavedFrom string    `json:"savedFrom"`
	SavedAt   time.Time `json:"savedAt"`
	// Image is the version of the base image the base descends from, and
	// Tools the version of its agent tools, as the machine it was saved from
	// recorded them; either is empty for a base from before it was recorded.
	Image string `json:"image,omitempty"`
	Tools string `json:"tools,omitempty"`
	// Behind is what the base image AgentBox makes now has that this base
	// doesn't; nil when it has everything, or on Previous. Refreshing the base
	// with CatchUp brings it up to date.
	Behind *BaseBehind `json:"behind,omitempty"`
	// Previous is the base this one replaced, kept by the save so it can be
	// undone; nil when there is nothing to go back to. It is one step only:
	// the next save keeps this base and drops that one.
	Previous *Base `json:"previous,omitempty"`
}

// BaseBehind is how far a project base is behind the base image.
type BaseBehind struct {
	// ImageTo is the image version the base would catch up to, set when the
	// image moved on since ImageFrom, which is empty when the base doesn't
	// record one. Changes are what each version since changed, in words.
	ImageFrom string            `json:"imageFrom,omitempty"`
	ImageTo   string            `json:"imageTo,omitempty"`
	Changes   []BaseImageChange `json:"changes,omitempty"`
	// Components are the optional parts of the image the base lacks, named
	// for a person: "Incus", "Codex".
	Components []string `json:"components,omitempty"`
	// Tools are the agent tools that move, and ToolsUnknown says the base
	// doesn't record its tools, so a catch-up installs every pinned one.
	Tools        []BaseToolChange `json:"tools,omitempty"`
	ToolsUnknown bool             `json:"toolsUnknown,omitempty"`
}

type BaseImageChange struct {
	Version string `json:"version"`
	What    string `json:"what"`
}

// BaseToolChange is one agent tool that moves: From is empty for one the base
// hasn't got, To for one that goes.
type BaseToolChange struct {
	Name string `json:"name"`
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
}

type SaveBaseRequest struct {
	Agent string `json:"agent"` // agent name within the project
}

// StopAgentsRequest is POST /v1/agents/stop, "Free resources": stop every
// running or paused agent of every project, or only Refs when it names some.
// It runs as a job of kind "stop-agents", whose result is a StopAgentsResult.
type StopAgentsRequest struct {
	Refs []string `json:"refs,omitempty"`
}

// StopAgentsResult is what stopping the agents gave back. Each agent's
// Memory and CPU are what it held and used just before it was stopped, so
// FreedMemory and FreedCPU are their sums; HostMemoryBefore and
// HostMemoryAfter are the host's own memory in use around the whole job,
// which is what the user actually gets back once the kernel settles.
type StopAgentsResult struct {
	Stopped          []StoppedAgent     `json:"stopped"`
	Failed           []StopAgentFailure `json:"failed,omitempty"`
	FreedMemory      int64              `json:"freedMemory"` // bytes of RAM and swap
	FreedCPU         float64            `json:"freedCPU"`    // percent; 100 is one full core
	HostMemoryBefore int64              `json:"hostMemoryBefore"`
	HostMemoryAfter  int64              `json:"hostMemoryAfter"`
}

type StoppedAgent struct {
	Ref     string  `json:"ref"`
	Title   string  `json:"title,omitempty"`
	Memory  int64   `json:"memory"` // RAM and swap its cgroup held, in bytes
	CPU     float64 `json:"cpu"`    // percent; 100 is one full core
	Working bool    `json:"working"`
}

type StopAgentFailure struct {
	Ref   string `json:"ref"`
	Title string `json:"title,omitempty"`
	Error string `json:"error"`
}

type Job struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`   // create, fork, restore, base-save, image-build, clone
	Target     string          `json:"target"` // project or agent ref
	Status     string          `json:"status"`
	Error      string          `json:"error,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	CreatedAt  time.Time       `json:"createdAt"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
	// AI and Notice are on the reply that starts a create job only: the AI
	// tool the agent runs, which a request naming none leaves to the
	// project's lead, and why it runs Claude Code instead when the lead's
	// tool can't run agents here; and, for a request naming no place, where
	// the agent runs and why.
	AI     string `json:"ai,omitempty"`
	Notice string `json:"notice,omitempty"`
	// Machine is on that reply when the agent is made on another computer, the
	// one the request named or, when it named none, the one its project's new
	// agents go to by default: as CreateAgentRequest.Machine names it. It is
	// made by a job of that computer's, which can't be followed or cancelled
	// here; the project's chat hears how it goes. The job answered is that one
	// when the request named the computer, and else one here that has already
	// ended, whose log says where the agent went.
	Machine string `json:"machine,omitempty"`
}

const (
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
)

func (j Job) Done() bool { return j.Status != JobRunning }

type HostUsage struct {
	CPU       float64 `json:"cpu"` // percent of all cores
	Cores     int     `json:"cores"`
	MemUsed   int64   `json:"memUsed"`
	MemTotal  int64   `json:"memTotal"`
	PoolUsed  int64   `json:"poolUsed"`
	PoolTotal int64   `json:"poolTotal"`
	// DiskRead and DiskWrite are what the host's physical disks read and
	// wrote over the sample, in bytes a second: whole disks only, so neither
	// a partition nor a device-mapper device counts the same bytes twice.
	DiskRead  int64 `json:"diskRead"`
	DiskWrite int64 `json:"diskWrite"`
	// Pressure is how much the host is stalling on disk and memory; nil when
	// its kernel doesn't keep pressure stall information.
	Pressure *HostPressure `json:"pressure,omitempty"`
}

// HostMemory is GET /v1/usage/host: the daemon's machine as its kernel sees
// it, /proc/meminfo's MemTotal and MemAvailable in bytes and its CPUs. It asks
// Incus nothing, so it answers at once however busy the machine is: the app's
// top bar reads it on Windows rather than have wsl.exe run a command in the
// distro, which can take WSL 30 seconds and fail under load.
type HostMemory struct {
	Total     int64 `json:"total"`
	Available int64 `json:"available"`
	CPUs      int   `json:"cpus"`
}

// HostPressure is the kernel's pressure stall information (PSI) for the
// host, each the share of the last ten seconds in percent ("avg10"): "some"
// while at least one task was stalled waiting on disk or memory, "full"
// while every non-idle task was at once, which is what freezes the desktop.
type HostPressure struct {
	IOSome     float64 `json:"ioSome"`
	IOFull     float64 `json:"ioFull"`
	MemorySome float64 `json:"memorySome"`
	MemoryFull float64 `json:"memoryFull"`
	// Stalling is set while io full or memory full is past 10%, where the
	// user's desktop starts to freeze.
	Stalling bool `json:"stalling"`
}

type AgentUsage struct {
	Ref       string  `json:"ref"`
	State     string  `json:"state"`
	CPU       float64 `json:"cpu"` // percent; 100 is one full core
	Memory    int64   `json:"memory"`
	Processes int64   `json:"processes"`
	// DiskRead and DiskWrite are what it read from and wrote to the host's
	// disks over the sample, in bytes a second, from its cgroup's io.stat.
	DiskRead  int64 `json:"diskRead"`
	DiskWrite int64 `json:"diskWrite"`
	// Pod is set for an agent whose machine is a pool's runner pod: its
	// figures are the pod's, against what the pod was given, not this VM's.
	Pod *PodResources `json:"pod,omitempty"`
}

// PodResources is a pool agent's runner pod as its runner reports it: what it
// was given, and what it holds besides the figures every agent has.
type PodResources struct {
	// At is when the runner sampled it.
	At   time.Time `json:"at"`
	Pod  string    `json:"pod,omitempty"`
	Node string    `json:"node,omitempty"`
	// CPURequest is the cores the pod requested, and CPULimit those it may
	// use: its limit, or the node's allocatable when it has none
	// (CPULimited false). 0 is unknown.
	CPURequest float64 `json:"cpuRequest"`
	CPULimit   float64 `json:"cpuLimit"`
	CPULimited bool    `json:"cpuLimited"`
	// MemoryRequest and MemoryLimit are the same in bytes.
	MemoryRequest int64 `json:"memoryRequest"`
	MemoryLimit   int64 `json:"memoryLimit"`
	MemoryLimited bool  `json:"memoryLimited"`
	// CPU (percent of one core, over the runner's last interval), Memory
	// (without reclaimable caches) and Processes are the pod's as sampled.
	CPU       float64 `json:"cpu"`
	Memory    int64   `json:"memory"`
	Processes int64   `json:"processes"`
	// MemoryPeak is the most the pod has held since it started.
	MemoryPeak int64 `json:"memoryPeak"`
	// Workspace and Docker are the bytes in its workspace and in Docker's
	// directory, measured every minute or so.
	Workspace int64 `json:"workspace"`
	Docker    int64 `json:"docker"`
	// Top are its busiest processes.
	Top []PodProcess `json:"top"`
}

// PodProcess is one of a pod's busiest processes: CPU in percent of one core,
// Memory its resident memory.
type PodProcess struct {
	PID     int     `json:"pid"`
	Name    string  `json:"name"`
	Command string  `json:"command"`
	CPU     float64 `json:"cpu"`
	Memory  int64   `json:"memory"`
}

type Usage struct {
	Host   HostUsage    `json:"host"`
	Agents []AgentUsage `json:"agents"`
}

// DiskUsageItem is one thing measured: an agent's machine, a project's saved
// base, a project's media, and so on.
type DiskUsageItem struct {
	Label string `json:"label"`
	Bytes int64  `json:"bytes"`
	// Kind is what the item is, for an app that names it in its own
	// language (DiskItemBaseImage and so on); "" for an agent or a project,
	// whose Label is its name. Name is the project or tool it belongs to.
	Kind string `json:"kind,omitempty"`
	Name string `json:"name,omitempty"`
	// BuildOutput is, for an agent's worktree, how much of it is build
	// output (node_modules, Cargo's target/ and the like, where git ignores
	// them) that Free space can clear once its machine is stopped.
	BuildOutput int64 `json:"buildOutput,omitempty"`
}

// Kinds of ReclaimItem: what Free space (GET and POST
// /v1/usage/disk/reclaim) can delete.
const (
	// ReclaimAgentless is a worktree directory no agent has, left by a
	// failed create or an interrupted destroy; Path is it.
	ReclaimAgentless = "agentless"
	// ReclaimSnapshot is a removed agent's restore snapshot older than
	// Settings.RestoreSnapshotDays; At is when its agent was removed. Its
	// size isn't known: git shares its objects with everything else.
	ReclaimSnapshot = "snapshot"
	// ReclaimBuildOutput is a build output directory (node_modules,
	// target/...) git ignores, in a stopped agent's worktree; Path is it,
	// relative to the worktree.
	ReclaimBuildOutput = "build-output"
)

// ReclaimItem is one thing Free space can delete.
type ReclaimItem struct {
	// ID is what POST /v1/usage/disk/reclaim takes to delete it.
	ID      string     `json:"id"`
	Kind    string     `json:"kind"`
	Project string     `json:"project"`
	Agent   string     `json:"agent,omitempty"`
	Path    string     `json:"path,omitempty"`
	Bytes   int64      `json:"bytes"`
	At      *time.Time `json:"at,omitempty"`
}

// ReclaimKept is an agentless worktree Free space leaves alone, and why: it
// holds files that are in no commit.
type ReclaimKept struct {
	Project string `json:"project"`
	Path    string `json:"path"`
	Reason  string `json:"reason"`
}

// ReclaimPlan is what Free space would delete now (GET
// /v1/usage/disk/reclaim), with the bytes it would free. It never lists
// uncommitted or unpushed work, a running machine's files, or a pool
// agent's.
type ReclaimPlan struct {
	Items []ReclaimItem `json:"items"`
	Bytes int64         `json:"bytes"`
	Kept  []ReclaimKept `json:"kept,omitempty"`
}

// ReclaimRequest is POST /v1/usage/disk/reclaim: the IDs of the plan's items
// to delete. Each is looked at again first; one that isn't in a fresh plan
// any more is skipped.
type ReclaimRequest struct {
	IDs []string `json:"ids"`
}

// ReclaimResult is what POST /v1/usage/disk/reclaim deleted. Bytes counts
// what was moved to the trash, which is emptied in the background.
type ReclaimResult struct {
	Removed int      `json:"removed"`
	Bytes   int64    `json:"bytes"`
	Failed  []string `json:"failed,omitempty"`
}

// DiskUsageCategory groups items of one kind, largest first, with its own
// total.
type DiskUsageCategory struct {
	Kind  string          `json:"kind"` // DiskMachines, DiskBases, DiskWorktrees, DiskMedia, DiskCaches or DiskState
	Label string          `json:"label"`
	Bytes int64           `json:"bytes"`
	Items []DiskUsageItem `json:"items,omitempty"`
}

// Kinds of DiskUsageCategory. In VM mode the machines and bases are on the
// VM's pool disk, the worktrees and media in the host's home, and state.db on
// the VM's system disk.
const (
	DiskMachines  = "machines"
	DiskBases     = "bases"
	DiskWorktrees = "worktrees"
	DiskMedia     = "media"
	DiskState     = "state"
	// DiskCaches is what agents share to save downloading and writing again:
	// the package managers' caches and the Docker image cache.
	DiskCaches = "caches"
)

// Kinds of DiskUsageItem.
const (
	DiskItemBaseImage    = "base-image"
	DiskItemProjectBase  = "project-base"  // Name is the project
	DiskItemPreviousBase = "previous-base" // Name is the project
	DiskItemPackageCache = "package-cache" // Name is the tool's directory, "other" for the rest
	DiskItemDockerImages = "docker-images"
	DiskItemStateDB      = "state-db"
	DiskItemDaemonLog    = "daemon-log"
)

// DiskTrim is the VM's last trim, which gives the host's disk back the space
// the VM freed: when, how many bytes the VM's file systems reported trimmed,
// and what failed. POST /v1/usage/disk/trim trims now and answers with it.
type DiskTrim struct {
	At    time.Time `json:"at"`
	Bytes int64     `json:"bytes"`
	Error string    `json:"error,omitempty"`
}

// DatabaseSpace is what AgentBox's database (state.db) takes on disk, and what
// rebuilding it would give back: GET /v1/usage/disk/database.
type DatabaseSpace struct {
	Bytes int64 `json:"bytes"`
	// Free is how much of it holds nothing: at least what reclaiming gives
	// back, which also closes gaps this doesn't count.
	Free int64 `json:"free"`
	// Needed is the free disk space reclaiming takes while it runs, and
	// Available what there is.
	Needed    int64 `json:"needed"`
	Available int64 `json:"available"`
	// GivesBack says the database gives its free space back by itself, as one
	// that was made or reclaimed by an AgentBox that does.
	GivesBack bool `json:"givesBack,omitempty"`
	// Compressed is how many past agents' chats have their tool calls
	// compressed, and ToCompress how many are still to be.
	Compressed int `json:"compressed"`
	ToCompress int `json:"toCompress"`
	// Reclaiming says it is being rebuilt now.
	Reclaiming bool `json:"reclaiming,omitempty"`
}

// DatabaseReclaimed is the database's size before and after POST
// /v1/usage/disk/database/reclaim rebuilt it. Until that answers, nothing
// AgentBox would save is saved: it waits.
type DatabaseReclaimed struct {
	Before int64 `json:"before"`
	After  int64 `json:"after"`
}

// DiskUsage is what AgentBox uses on disk, broken down by kind, largest
// first, with a total. The "Storage pool" indicator in the top bar opens it,
// computed when the popover opens rather than kept warm on a poll: it walks
// every worktree and media directory on the host, and queries Incus for every
// machine and saved base.
type DiskUsage struct {
	Total      int64               `json:"total"`
	Categories []DiskUsageCategory `json:"categories"`
	// Trim is the VM's last trim; nil outside a VM, and before the first.
	Trim *DiskTrim `json:"trim,omitempty"`
}

// AgentDisk is what one agent takes up on disk, for its info card: its
// machine's root disk (the container's own volume on the storage pool) and its
// worktree on the host, measured separately because they are different disks
// and grow for different reasons. A size is left out when it couldn't be
// measured, such as a machine whose volume Incus can't read. The daemon
// caches each agent's for a minute, so MeasuredAt says how fresh it is.
type AgentDisk struct {
	Machine    *int64    `json:"machine,omitempty"`
	Worktree   *int64    `json:"worktree,omitempty"`
	MeasuredAt time.Time `json:"measuredAt"`
}

// StoppedMachine is an agent whose machine is stopped but still on disk,
// and what "remove stopped agents' machines" would do with it now.
type StoppedMachine struct {
	Ref     string `json:"ref"`
	Project string `json:"project"`
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Branch  string `json:"branch"`
	// StoppedSince is when its machine stopped, or, when AgentBox didn't
	// see that happen, when it was last seen doing anything.
	StoppedSince time.Time `json:"stoppedSince"`
	// Machine is the bytes its machine holds on disk; left out when Incus
	// can't say.
	Machine *int64 `json:"machine,omitempty"`
	// Remove says why it would be removed now; Keep, when it wouldn't, why
	// not. Exactly one is set, unless the safety checks weren't asked for.
	Remove string `json:"remove,omitempty"`
	Keep   string `json:"keep,omitempty"`
}

// StoppedMachines is every agent holding a stopped machine, for one project
// or all of them, with the setting's days the verdicts were made against.
type StoppedMachines struct {
	Days     int              `json:"days"`
	Machines []StoppedMachine `json:"machines"`
}

// RemoveStoppedRequest removes the machines of the agents listed, by ref,
// each only if it is still safe to on a fresh look.
type RemoveStoppedRequest struct {
	Agents []string `json:"agents"`
}

// RemoveStoppedResult is what RemoveStoppedRequest did: the agents removed,
// and the rest kept, each with why.
type RemoveStoppedResult struct {
	Removed []string         `json:"removed"`
	Kept    []StoppedMachine `json:"kept"`
}

// MemoryUsageAgent is one agent's share of the host's memory: what its own
// cgroup holds, running or paused — a paused agent still holds every page it
// had.
type MemoryUsageAgent struct {
	Ref    string `json:"ref"`
	Title  string `json:"title,omitempty"`
	State  string `json:"state"`
	Memory int64  `json:"memory"`
	Swap   int64  `json:"swap"`
	// Idle says the daemon knows the agent to be doing nothing: its machine
	// runs or is paused with no turn of its chat going, no background work
	// it waits on and no heavy command. False for a busy one, and when the
	// daemon can't say: what stops an agent for memory (the VM's front end,
	// with the user's computer out of it) takes an idle one first.
	Idle bool `json:"idle,omitempty"`
}

// ZramUsage is what a host's zram swap devices report: SwapBytes is the
// logical swap they hold, and RealBytes is what that actually costs in RAM
// once compressed.
type ZramUsage struct {
	SwapBytes int64 `json:"swapBytes"`
	RealBytes int64 `json:"realBytes"`
}

// MemoryUsage is the host's memory, broken down the way the "Host memory"
// popover shows it: every agent, largest first, and what's left once they're
// accounted for. Computed when the popover opens, not kept warm on a poll.
type MemoryUsage struct {
	HostTotal  int64 `json:"hostTotal"`
	AgentsUsed int64 `json:"agentsUsed"`
	OtherUsed  int64 `json:"otherUsed"`
	SwapTotal  int64 `json:"swapTotal"`
	SwapUsed   int64 `json:"swapUsed"`
	AgentsSwap int64 `json:"agentsSwap"`
	// Used is the VM's used memory, which AgentsUsed, Leads, AgentBox,
	// Zram.RealBytes and Kernel add up to. FileCache is on top of it: the
	// agents' file cache, given back when memory runs short.
	Used      int64              `json:"used"`
	FileCache int64              `json:"fileCache"`
	Leads     int64              `json:"leads"`
	AgentBox  int64              `json:"agentbox"`
	Kernel    int64              `json:"kernel"`
	Zram      *ZramUsage         `json:"zram,omitempty"`
	Agents    []MemoryUsageAgent `json:"agents"`
}

// CPUUsageAgent is one agent's share of the host's CPU: its current use.
type CPUUsageAgent struct {
	Ref   string  `json:"ref"`
	Title string  `json:"title,omitempty"`
	State string  `json:"state"`
	CPU   float64 `json:"cpu"`
}

// CPUUsage is the host's CPU, broken down the way the "Host CPU" popover
// shows it: every agent, largest first, and what the host itself is using
// outside them. Sampled over an interval when the popover opens, the same as
// Usage.
type CPUUsage struct {
	HostCPU   float64         `json:"hostCPU"`
	HostCores int             `json:"hostCores"`
	OtherCPU  float64         `json:"otherCPU"`
	Agents    []CPUUsageAgent `json:"agents"`
}

// ClaudeAccount is one stored Claude Code login agents can be given.
type ClaudeAccount struct {
	Name    string `json:"name"`
	Default bool   `json:"default"` // used when neither the agent nor its project names one
	// SavedAt is the day the token was stored. It is the zero time for a token
	// stored before AgentBox recorded it, which the app shows as unknown.
	SavedAt time.Time `json:"savedAt"`
	// Valid is what Anthropic last said about the token: "valid", "rejected",
	// or "" when it hasn't been checked or couldn't be. A check costs no model
	// tokens and its answer stands for an hour.
	Valid string `json:"valid,omitempty"`
}

type AuthStatus struct {
	Claude   bool `json:"claude"` // at least one Claude Code account is stored
	Codex    bool `json:"codex"`
	OpenCode bool `json:"opencode"` // agentbox auth opencode stored a provider login
	// Cursor is true when agents are signed in to Cursor, with an API key or
	// Cursor's browser sign-in; CursorEmail is whose account it is, when
	// Cursor said.
	Cursor      bool   `json:"cursor"`
	CursorEmail string `json:"cursorEmail,omitempty"`
	// Gemini is true when agents have a Gemini CLI login, a Google sign-in or
	// a Gemini API key; GeminiEmail is whose Google account, for a sign-in.
	Gemini      bool   `json:"gemini"`
	GeminiEmail string `json:"geminiEmail,omitempty"`
	// Copilot is true when agents have a GitHub Copilot CLI login, a GitHub
	// token with Copilot access; CopilotUser is whose GitHub account, when
	// known.
	Copilot        bool            `json:"copilot"`
	CopilotUser    string          `json:"copilotUser,omitempty"`
	ClaudeAccounts []ClaudeAccount `json:"claudeAccounts"`
	// CodexAccounts, OpenCodeAccounts, CursorAccounts, GeminiAccounts and
	// CopilotAccounts are the stored logins for the other tools; Codex,
	// OpenCode, Cursor, Gemini and Copilot say there is a default one agents
	// can use.
	CodexAccounts    []ToolAccount `json:"codexAccounts"`
	OpenCodeAccounts []ToolAccount `json:"openCodeAccounts"`
	CursorAccounts   []ToolAccount `json:"cursorAccounts"`
	GeminiAccounts   []ToolAccount `json:"geminiAccounts"`
	CopilotAccounts  []ToolAccount `json:"copilotAccounts"`
	// GitHub is true when at least one GitHub account is stored.
	GitHub         bool            `json:"github"`
	GitHubAccounts []GitHubAccount `json:"githubAccounts"`
	// GitHubUser and GitHubError describe the default account: who its token
	// belongs to, or why it couldn't be checked.
	GitHubUser  string `json:"githubUser,omitempty"`
	GitHubError string `json:"githubError,omitempty"`
	// GitLabHosts are the GitLab hosts with a token, in name order.
	GitLabHosts []GitLabHost `json:"gitlabHosts"`
}

// ToolCredential is what an agent's AI tool really runs on, read by the daemon
// from the environment of the tool's running process, not from settings: a
// project secret such as ANTHROPIC_API_KEY that reached it would show here as
// the variable it runs on (internal/toolcreds). Values never leave the agent.
type ToolCredential struct {
	Agent string `json:"agent"` // project/agent
	Tool  string `json:"tool"`
	// Running is false when the tool's process isn't running: the rest is then empty.
	Running bool `json:"running"`
	// Variable is the environment variable it authenticates with
	// (CLAUDE_CODE_OAUTH_TOKEN, ANTHROPIC_API_KEY, OPENAI_API_KEY…), or empty
	// when it has none and uses its own stored sign-in.
	Variable string `json:"variable,omitempty"`
	// Account is the Claude account whose token is in its environment.
	Account string `json:"account,omitempty"`
	// Others are the other credential, provider and endpoint variables it has.
	Others []string `json:"others,omitempty"`
	// Error is why it couldn't be read.
	Error string `json:"error,omitempty"`
}

// GitHubAccount is one stored GitHub login agents can be given.
type GitHubAccount struct {
	Name    string    `json:"name"`
	Default bool      `json:"default"` // used when neither the agent nor its project names one
	SavedAt time.Time `json:"savedAt"`
	// Login is who this account is on GitHub, remembered when its token was
	// saved. It is empty for an account stored before AgentBox kept logins,
	// until its token is saved again or the Setup page looks it up.
	Login string `json:"login,omitempty"`
}

// GitHubTokenRequest stores a GitHub token under an account.
type GitHubTokenRequest struct {
	Token string `json:"token"`
	// Account names the login; empty means the account called "default".
	Account string `json:"account,omitempty"`
}

// ToolAccount is one stored Codex, OpenCode, Cursor, Gemini CLI or Copilot login
// agents can be given.
type ToolAccount struct {
	Tool string `json:"tool"` // codex, opencode, cursor, gemini or copilot
	// Provider is the OpenCode provider it signs in to ("anthropic"); empty
	// for Codex and Cursor.
	Provider string `json:"provider,omitempty"`
	Name     string `json:"name"`
	// Default is the account of its tool (and provider) agents get when
	// neither the agent nor its project names one.
	Default bool      `json:"default"`
	SavedAt time.Time `json:"savedAt"`
	// Kind is how it signs in: apikey, chatgpt (Codex), google (Gemini CLI),
	// token (Copilot's GitHub token), oauth or wellknown (OpenCode's), empty
	// when its file doesn't say. Email is a GitHub login for Copilot.
	Kind string `json:"kind,omitempty"`
	// Email is whose account it is, when its file says.
	Email string `json:"email,omitempty"`
	// Expired is true for a Cursor key that has stopped working, which is no
	// sign-in agents can use until it is signed in again.
	Expired bool       `json:"expired,omitempty"`
	Expiry  *time.Time `json:"expiry,omitempty"`
}

// ToolAccountRequest stores a Codex or OpenCode login under an account, from
// an API key: Codex's from OpenAI, OpenCode's from Provider. A ChatGPT or
// OAuth sign-in is `agentbox auth codex|opencode --account <name>`.
type ToolAccountRequest struct {
	// Account names the login; empty means the account called "default".
	Account  string `json:"account,omitempty"`
	Provider string `json:"provider,omitempty"` // OpenCode's only
	APIKey   string `json:"apiKey"`
}

// RenameToolAccountRequest gives a stored Codex, OpenCode or Cursor account
// another name.
type RenameToolAccountRequest struct {
	Name string `json:"name"`
}

// RenamedToolAccount is what a rename carried over to the new name. The
// login is the same, so the agents holding it keep running.
type RenamedToolAccount struct {
	Tool     string   `json:"tool"`
	Provider string   `json:"provider,omitempty"`
	Old      string   `json:"old"`
	Name     string   `json:"name"`
	Projects []string `json:"projects"`
	Agents   []string `json:"agents"`
}

// CursorKeyRequest signs agents in to Cursor with an API key from Cursor's
// dashboard. The daemon asks Cursor whose it is before keeping it.
type CursorKeyRequest struct {
	APIKey string `json:"apiKey"`
	// Account names the login; empty means the account called "default".
	Account string `json:"account,omitempty"`
}

// CursorLoginRequest starts Cursor's browser sign-in for an account; empty
// means the account called "default".
type CursorLoginRequest struct {
	Account string `json:"account,omitempty"`
}

// CursorKeyResponse says whose Cursor account the key belongs to, when
// Cursor said.
type CursorKeyResponse struct {
	Email string `json:"email,omitempty"`
}

// The states of a Cursor browser sign-in (CursorLogin.State).
const (
	CursorLoginIdle     = "idle"     // none was started since the daemon started
	CursorLoginStarting = "starting" // installing what it needs, or waiting for Cursor's page
	CursorLoginWaiting  = "waiting"  // URL is the page to open and finish it in
	CursorLoginDone     = "done"
	CursorLoginFailed   = "failed"
)

// CursorLogin is the progress of Cursor's browser sign-in, which mints an
// API key named "AgentBox" on the account (POST /v1/auth/cursor/login, then
// GET the same path until it is done or failed).
type CursorLogin struct {
	State string `json:"state"`
	// Account is the account the sign-in is for.
	Account string `json:"account,omitempty"`
	URL     string `json:"url,omitempty"`
	Email   string `json:"email,omitempty"`
	Error   string `json:"error,omitempty"`
}

// GitHubLoginRequest starts a GitHub sign-in through gh's login code for an
// account; empty means the account called "default".
type GitHubLoginRequest struct {
	Account string `json:"account,omitempty"`
}

// How a GitHub sign-in that ended without a token ended (GitHubLogin.Outcome).
const (
	GitHubLoginExpired = "expired" // the code timed out before it was entered
	GitHubLoginDenied  = "denied"  // the user cancelled on GitHub's page
)

// GitHubLogin is how far a sign-in through `gh auth login --web` has got
// (POST /v1/auth/github/login starts it as a job, GET
// /v1/auth/github/login/{job} is polled while it runs). gh's code appears a
// moment after it starts: the user types it in at VerificationURI, in any
// browser, and the token is stored under Account like a pasted one.
type GitHubLogin struct {
	Job     string `json:"job"`
	Account string `json:"account"`
	// Status is the job's: running, succeeded, failed or cancelled.
	Status          string     `json:"status"`
	Error           string     `json:"error,omitempty"`
	UserCode        string     `json:"userCode,omitempty"`
	VerificationURI string     `json:"verificationUri,omitempty"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
	// Outcome is expired or denied for a failed sign-in that ended so, and
	// empty for any other ending.
	Outcome string `json:"outcome,omitempty"`
	// User is the GitHub login the token belongs to, once it is stored.
	User string `json:"user,omitempty"`
}

// RenameGitHubAccountRequest gives a stored GitHub account another name.
type RenameGitHubAccountRequest struct {
	Name string `json:"name"`
}

// RenamedGitHubAccount is what a rename carried over to the new name. The
// token is the same, so the agents holding it keep running: nothing needs a
// restart.
type RenamedGitHubAccount struct {
	Old  string `json:"old"`
	Name string `json:"name"`
	// Projects are the projects whose new agents get the account.
	Projects []string `json:"projects"`
	// Agents are the agents holding its token, by project/name.
	Agents []string `json:"agents"`
}

// PullRequest is what GitHub knows about a pull request.
type PullRequest struct {
	Number    int        `json:"number"`
	Title     string     `json:"title"`
	State     string     `json:"state"`  // open, closed or merged
	Checks    string     `json:"checks"` // passing, failing, pending, or empty for none
	URL       string     `json:"url"`
	Draft     bool       `json:"draft,omitempty"`
	Additions int        `json:"additions,omitempty"`
	Deletions int        `json:"deletions,omitempty"`
	Comments  int        `json:"comments,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	// BaseBranch and HeadBranch are what it would merge into, and its own
	// branch.
	BaseBranch string `json:"baseBranch,omitempty"`
	HeadBranch string `json:"headBranch,omitempty"`
	// Fork is set when its head branch is in another repository, which no
	// other pull request can be stacked on.
	Fork bool `json:"fork,omitempty"`
	// From is whose fork that is and whether the user trusts it, for a pull
	// request that has Fork set.
	From *PullFork `json:"from,omitempty"`
	// HeadSHA is the commit its branch is at. That, not HeadBranch, is what
	// ties it to an agent: an agent's work is pushed under any branch name.
	HeadSHA string `json:"headSha,omitempty"`
	// Author is who opened it: their GitHub login, and avatar when GitHub
	// sent one.
	Author       string `json:"author,omitempty"`
	AuthorAvatar string `json:"authorAvatar,omitempty"`
	// Agent is the name of this project's agent whose commits it carries,
	// when there is one; only the project pull requests list sets it.
	Agent string `json:"agent,omitempty"`
	// Conflict, Review and Watched come from the pull request watch, which
	// reads an agent's open pull request on its own schedule: whether it
	// conflicts with its base, GitHub's review decision (approved,
	// changes_requested, review_required, or ""), and whether the watch has
	// read it at all — without it, Conflict says nothing either way.
	Conflict bool   `json:"conflict,omitempty"`
	Review   string `json:"review,omitempty"`
	Watched  bool   `json:"watched,omitempty"`
	// Labels are the labels on it, with GitHub's colours.
	Labels []Label `json:"labels,omitempty"`
	// MergeWhenGreen is set while it waits to be merged when its checks
	// pass, or when that was given up, with why; only the project pull
	// requests list sets it.
	MergeWhenGreen *MergeWhenGreen `json:"mergeWhenGreen,omitempty"`
}

// Label is one of a repository's GitHub labels. Color is six hex digits, with
// no #, as GitHub gives it.
type Label struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
}

// ProjectLabels is every label of a project's repository, for the Pull
// requests tab's label picker.
type ProjectLabels struct {
	Labels []Label `json:"labels"`
}

// EditLabelsRequest puts labels on a pull request and takes others off, by
// name. A label it already has, or one it hasn't, is no error: two edits that
// cross each other both land.
type EditLabelsRequest struct {
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// Why a project's pull requests couldn't be read. The app says a different
// sentence for each, because the fix is different: no account is stored at
// all, the account used can't see the repository, GitHub refused its token,
// the account's hourly budget is spent (waiting fixes it), or something else
// GitHub said.
const (
	GitHubNoAccount   = "noAccount"
	GitHubNoAccess    = "noAccess"
	GitHubBadToken    = "badToken"
	GitHubRateLimited = "rateLimited"
	GitHubOtherErr    = "other"
)

// GitHubError is a failure to read GitHub, named well enough for the app to
// turn it into a sentence with a fix in it. Which account was used matters as
// much as what went wrong: a repository one account can't see is another
// account's everyday repository.
type GitHubError struct {
	// Kind is one of GitHubNoAccount, GitHubNoAccess, GitHubBadToken,
	// GitHubRateLimited or GitHubOtherErr.
	Kind string `json:"kind"`
	// ResetAt is, for GitHubRateLimited, when AgentBox reads GitHub again.
	ResetAt *time.Time `json:"resetAt,omitempty"`
	// Message is what went wrong in AgentBox's or GitHub's own words, for the
	// kinds the app has nothing better to say about.
	Message string `json:"message,omitempty"`
	// Account is the stored account this was read with, and Login who that
	// account is on GitHub, when it is known. Repo is what was being read.
	Account string `json:"account,omitempty"`
	Login   string `json:"login,omitempty"`
	Repo    string `json:"repo,omitempty"`
}

// ProjectPullRequests is a project repository's pull requests, and whether
// its GitHub account can merge one.
type ProjectPullRequests struct {
	Project string `json:"project"`
	// GitHub is the repository they belong to, matching Fleet.GitHub.
	GitHub string `json:"github,omitempty"`
	// GitHubAccount is the stored account they were read with: the project's,
	// or the machine's default when it doesn't pick one.
	GitHubAccount string `json:"githubAccount,omitempty"`
	// GitHubLogin is who that account is on GitHub, which is what the tab's
	// Mine filter matches authors against. Empty for an account stored before
	// AgentBox remembered logins.
	GitHubLogin  string        `json:"githubLogin,omitempty"`
	GitHubError  *GitHubError  `json:"githubError,omitempty"` // why they couldn't be read
	PullRequests []PullRequest `json:"pullRequests"`
	// Why there is no repository to read, when there is none. NoOrigin is a
	// checkout with no origin remote at all; NonGitHubRemote is the origin it
	// does have, with any credentials redacted, when that origin doesn't
	// resolve to a GitHub repository. Neither is a GitHubError — nothing was
	// read and no account is at fault — but they are different problems with
	// different fixes, and one message for both cost a user a long debugging
	// session (D57).
	NoOrigin        bool   `json:"noOrigin,omitempty"`
	NonGitHubRemote string `json:"nonGitHubRemote,omitempty"`
	// CanMerge is whether the account can merge into this repository.
	// CanMergeKnown is false when GitHub didn't say — some fine-grained and
	// GitHub App tokens omit the field — in which case CanMerge isn't
	// meaningful and the UI should not rely on it alone.
	CanMerge      bool `json:"canMerge,omitempty"`
	CanMergeKnown bool `json:"canMergeKnown,omitempty"`
	// MergeMethods lists the merge methods ("merge", "squash", "rebase")
	// this repository accepts.
	MergeMethods []string `json:"mergeMethods,omitempty"`
	// FetchedAt is when GitHub last answered for this repository; absent
	// means it never has yet. The daemon serves what it has at once and
	// re-reads GitHub behind the answer, so this can be a few seconds old.
	FetchedAt *time.Time `json:"fetchedAt,omitempty"`
	// Stale is set when that was a while ago, or before the daemon started,
	// and GitHub hasn't answered since: it is for showing, with FetchedAt,
	// and not for merging by.
	Stale bool `json:"stale,omitempty"`
	// Refreshing is true while a re-read is running. With no FetchedAt, it
	// means the first read is still out: an empty list isn't an empty
	// repository yet.
	Refreshing bool `json:"refreshing,omitempty"`
}

// IssueLabel is the label that has a project picking an issue up by itself,
// when the project's PickUpIssues is on.
const IssueLabel = "agentbox"

// Issue is one of a project repository's open GitHub issues, with the agent
// it was handed to, if any.
type Issue struct {
	Number       int        `json:"number"`
	Title        string     `json:"title"`
	URL          string     `json:"url"`
	Author       string     `json:"author,omitempty"`
	AuthorAvatar string     `json:"authorAvatar,omitempty"`
	Labels       []Label    `json:"labels,omitempty"`
	Comments     int        `json:"comments,omitempty"`
	CreatedAt    *time.Time `json:"createdAt,omitempty"`
	UpdatedAt    *time.Time `json:"updatedAt,omitempty"`
	// Handed is set once the issue was handed to an agent.
	Handed *IssueHandoff `json:"handed,omitempty"`
}

// IssueHandoff is the agent an issue was handed to and what came of it.
type IssueHandoff struct {
	// Agent is the agent's name; empty while Job is still making it.
	Agent string `json:"agent,omitempty"`
	Job   string `json:"job,omitempty"`
	// Title is the agent's title, and Status its status, while it is there;
	// Retired says it has since been retired.
	AgentTitle string `json:"agentTitle,omitempty"`
	Status     string `json:"status,omitempty"`
	Retired    bool   `json:"retired,omitempty"`
	// Auto says the project picked the issue up by itself (PickUpIssues).
	Auto bool      `json:"auto,omitempty"`
	At   time.Time `json:"at"`
	// PullRequest is the pull request the agent opened, once one is seen.
	PullRequest *IssuePullRequest `json:"pullRequest,omitempty"`
}

// IssuePullRequest is the pull request an issue's agent opened.
type IssuePullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	State  string `json:"state"` // open, closed or merged
}

// ProjectIssues is a project repository's open issues, as the Issues view and
// the lead's list_resources issues read them. The repository fields say the same as
// ProjectPullRequests' do.
type ProjectIssues struct {
	Project         string       `json:"project"`
	GitHub          string       `json:"github,omitempty"`
	GitHubAccount   string       `json:"githubAccount,omitempty"`
	GitHubError     *GitHubError `json:"githubError,omitempty"`
	NoOrigin        bool         `json:"noOrigin,omitempty"`
	NonGitHubRemote string       `json:"nonGitHubRemote,omitempty"`
	Issues          []Issue      `json:"issues"`
	// PickUpIssues is the project's setting, so the view can say whether
	// issues labelled Label are picked up by themselves.
	PickUpIssues bool   `json:"pickUpIssues"`
	Label        string `json:"label"`
	// FetchedAt and Stale say how old the issues are, as
	// ProjectPullRequests' do; stale ones are read again behind the answer,
	// and EventIssues says when that ended.
	FetchedAt *time.Time `json:"fetchedAt,omitempty"`
	Stale     bool       `json:"stale,omitempty"`
}

// MergePullRequestRequest merges a pull request with the given method:
// "merge", "squash" or "rebase".
type MergePullRequestRequest struct {
	Method string `json:"method"`
	// HeadSHA is the head commit the user saw, when the view knows it: GitHub
	// merges only that, and refuses when the branch has moved since.
	HeadSHA string `json:"headSha,omitempty"`
	// Confirmed says the user confirmed this merge on the phone it came
	// from: a phone's merge without it is refused. The app needn't set it.
	Confirmed bool `json:"confirmed,omitempty"`
}

// MergeWhenGreenRequest is POST /v1/projects/{project}/pulls/{number}/merge-when-green:
// the user resolved an agent's work in the review (Agent, the work they saw
// by its Fingerprint), and the daemon is to merge its pull request with
// Method once its checks pass, at once when they already do. DELETE on the
// same path cancels it, or dismisses one that was given up.
type MergeWhenGreenRequest struct {
	Method      string `json:"method"`
	Agent       string `json:"agent"`
	Fingerprint string `json:"fingerprint"`
	// Confirmed says the user confirmed it on the phone it came from, as a
	// merge's (MergePullRequestRequest.Confirmed).
	Confirmed bool `json:"confirmed,omitempty"`
}

// MergeWhenGreen is a pull request waiting to be merged on its first green,
// mergeable head, while its agent fixes what is red or conflicting, or, with
// Error, one the daemon gave up on: closed, refused by GitHub for a reason no
// fix changes, its agent gone, or unmergeable past the limits.
type MergeWhenGreen struct {
	Number   int        `json:"number"`
	Method   string     `json:"method"`
	At       time.Time  `json:"at"`
	Error    string     `json:"error,omitempty"`
	FailedAt *time.Time `json:"failedAt,omitempty"`
	// Waiting is what a pending one waits on now: MergeWaitChecks,
	// MergeWaitFailing, MergeWaitConflict, MergeWaitDraft or MergeWaitRetry;
	// empty before the watch first looked. Detail says more: the failing
	// checks, or GitHub's message.
	Waiting string `json:"waiting,omitempty"`
	Detail  string `json:"detail,omitempty"`
	// FixRounds is how many fixes were pushed and came out red or
	// conflicting again.
	FixRounds int `json:"fixRounds,omitempty"`
}

// What a pending merge when green waits on (MergeWhenGreen.Waiting).
const (
	MergeWaitChecks   = "checks"   // its checks are running
	MergeWaitFailing  = "failing"  // its checks failed: its agent is fixing them
	MergeWaitConflict = "conflict" // it conflicts with its base: its agent is rebasing
	MergeWaitDraft    = "draft"    // it was turned back into a draft
	MergeWaitRetry    = "retry"    // GitHub refused the merge for now
)

// PullRequestDetail is one pull request as the app's pull request view shows
// it: the list's fields, read fresh, and its description and check
// runs. Body is GitHub markdown; its pictures are read through the
// daemon's /pulls/image, since a private repository's need the token.
type PullRequestDetail struct {
	PullRequest
	Body      string      `json:"body"`
	CheckRuns []PullCheck `json:"checkRuns"`
	// ChangedFiles is how many files it changes, before they are listed.
	ChangedFiles int `json:"changedFiles"`
	// FetchedAt and Stale are as in ProjectPullRequests.
	FetchedAt *time.Time `json:"fetchedAt,omitempty"`
	Stale     bool       `json:"stale,omitempty"`
}

// ForgeLink is the pull request or issue a link in a terminal names, for the
// card shown while the link is pointed at.
type ForgeLink struct {
	Kind   string `json:"kind"` // pull or issue
	Repo   string `json:"repo"` // owner/name
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"` // open or closed; a pull request also merged
	// Checks and Draft are a pull request's, as PullRequest has them.
	Checks string `json:"checks,omitempty"`
	Draft  bool   `json:"draft,omitempty"`
	Author string `json:"author,omitempty"`
	URL    string `json:"url"`
	// Project is the AgentBox project whose repository it is in, which can
	// show it in the app; empty for any other repository.
	Project string `json:"project,omitempty"`
}

// What a ForgeLink is (ForgeLink.Kind).
const (
	ForgeLinkPull  = "pull"
	ForgeLinkIssue = "issue"
)

// PullCheck is one check run on a pull request's head. Status is queued,
// in_progress or completed; Conclusion, once completed, is GitHub's: success,
// failure, neutral, cancelled, skipped, timed_out or action_required.
type PullCheck struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion,omitempty"`
	URL        string `json:"url,omitempty"`
}

// PullRequestFiles is the files a pull request changes, without their diffs:
// each is read on its own, from PullRequestFileDiff. Truncated is set when
// GitHub had more than it lists.
type PullRequestFiles struct {
	Files     []PullFile `json:"files"`
	Truncated bool       `json:"truncated,omitempty"`
	// FetchedAt and Stale are as in ProjectPullRequests.
	FetchedAt *time.Time `json:"fetchedAt,omitempty"`
	Stale     bool       `json:"stale,omitempty"`
}

// PullFile is one file a pull request changes. Status is GitHub's: added,
// removed, modified, renamed, copied, changed or unchanged. HasDiff is false
// for a binary file and for one whose diff GitHub found too big to send.
type PullFile struct {
	Path         string `json:"path"`
	PreviousPath string `json:"previousPath,omitempty"`
	Status       string `json:"status"`
	Additions    int    `json:"additions"`
	Deletions    int    `json:"deletions"`
	HasDiff      bool   `json:"hasDiff"`
}

// PullFileDiff is one file's unified diff, hunks only, without the file
// header.
type PullFileDiff struct {
	Path  string `json:"path"`
	Patch string `json:"patch"`
	// FetchedAt and Stale are as in ProjectPullRequests.
	FetchedAt *time.Time `json:"fetchedAt,omitempty"`
	Stale     bool       `json:"stale,omitempty"`
}

// FleetAgent is one agent of a project, with enough to follow it without
// opening it: what it is, what its chat is doing, what it has changed, what it
// has shown, and where its branch stands on GitHub.
type FleetAgent struct {
	Agent
	// SessionTopic is the topic of the chat session it is (LeadSession),
	// while that session exists.
	SessionTopic string       `json:"sessionTopic,omitempty"`
	Changes      AgentChanges `json:"changes"`
	Media        int          `json:"media"` // items it has kept
	PR           *PullRequest `json:"pr,omitempty"`
	// Busy is true while its AI tool is working or waiting for an answer.
	Busy bool `json:"busy,omitempty"`
	// Idle is true when it has finished what it was doing and is holding a
	// machine for nothing. LastActive is when it last did anything.
	Idle       bool       `json:"idle,omitempty"`
	LastActive *time.Time `json:"lastActive,omitempty"`
	// Retire says whether it can be retired now, and what keeps its work.
	Retire RetireAdvice `json:"retire"`
}

// RemoteAgent is an agent a project's lead made on another machine of its hub
// account: it runs there, and its notices come back here.
type RemoteAgent struct {
	Machine   string `json:"machine"`   // the machine's name on the hub
	MachineID string `json:"machineId"` // its environment's ID
	Name      string `json:"name"`      // the agent's name there, like agent-03
	Title     string `json:"title,omitempty"`
	Branch    string `json:"branch,omitempty"`
	// Status is creating, working, asking, done, failed or retired, as its
	// last notice said.
	Status    string    `json:"status"`
	Summary   string    `json:"summary,omitempty"`
	PRURL     string    `json:"prUrl,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Shared says the machine is a paired AgentBox's computer, which the
	// project is shared with, rather than the hub account's (sharemachines.go);
	// Here, in what a paired AgentBox is sent, that it is its own.
	Shared bool `json:"shared,omitempty"`
	Here   bool `json:"here,omitempty"`
	// Synced says the machine is another of this user's AgentBox Connect
	// computers, which the project is synced with (computer sync): its
	// MachineID is "connect:<Connect machine id>". The app shows such an
	// agent as one of the project's own, from GET /v1/agents
	// (Agent.Computer), and not from here.
	Synced bool `json:"synced,omitempty"`
	// Reach is whether its machine can be reached now (Reach*): a machine
	// that stopped answering is online until it hasn't for a minute.
	Reach string `json:"reach"`
	// Review says it waits for the user's review, as last heard. Set on
	// Fleet.Away's, whose reviews are listed nowhere until they are back.
	Review bool `json:"review,omitempty"`
}

// Where another computer stands (RemoteAgent.Reach). Unknown is before it
// was ever heard from or given up on: not called off, nor shown as on.
const (
	ReachOnline  = "online"
	ReachOffline = "offline"
	ReachUnknown = "unknown"
)

// Machine is another machine connected to the same hub account, which a
// project's lead can create and direct agents on (list_resources machines).
type Machine struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	Hostname string `json:"hostname,omitempty"`
	// HasProject is whether it has this project, found by its repository's
	// URL, and Project what the project is called there. A machine without
	// it clones it when the lead first creates an agent on it, unless it is a
	// Connect computer, which never clones one.
	HasProject bool   `json:"hasProject"`
	Project    string `json:"project,omitempty"`
	// Error is why the machine couldn't be asked, when it couldn't.
	Error string `json:"error,omitempty"`
	// Shared says it is the computer of a paired AgentBox the project is
	// shared with, not one of the hub account's: its agents run on that
	// person's AI accounts and GitHub access.
	Shared bool `json:"shared,omitempty"`
	// From is where it is one of this machine's: the hub account, AgentBox
	// Connect, or a paired AgentBox (MachineFrom*).
	From string `json:"from,omitempty"`
	// State says, in a sentence, whether agents can be made there and why
	// not: offline, off, can't be asked, or without the project and what
	// that means for it (MachineState).
	State string `json:"state"`
}

// MachineState is m.State: what list_resources machines and the app say of
// it.
func MachineState(m Machine) string {
	switch {
	case !m.Online && m.Error != "":
		return m.Error
	case !m.Online:
		return "offline"
	case m.Error != "":
		return "reachable, but couldn't say whether it has this project: " + m.Error
	case m.HasProject:
		return "reachable, has this project as " + m.Project
	case m.From == MachineFromConnect:
		return "reachable, doesn't have this project; agents can't be made there until it is added there from the same repository"
	}
	return "reachable, doesn't have this project yet (creating an agent there clones it)"
}

// Where a Machine comes from.
const (
	MachineFromHub     = "hub"
	MachineFromConnect = "connect"
	MachineFromShare   = "share"
)

// RetireAdvice is whether an agent can be retired, and what would keep its
// work. An agent's deliverable is its branch, which outlives the agent.
type RetireAdvice struct {
	// Safe is false when the agent has work that isn't committed, so retiring
	// it by destroying the machine would lose something.
	Safe   bool   `json:"safe"`
	Reason string `json:"reason,omitempty"` // why it isn't safe, or isn't idle
	Branch string `json:"branch,omitempty"` // what keeps the work afterwards
}

// Retire ways, in order of how much they free.
const (
	// RetirePause freezes it: no CPU, memory kept, back in an instant.
	RetirePause = "pause"
	// RetireStop shuts the machine down: memory freed, disk kept, back in seconds.
	RetireStop = "stop"
	// RetireDestroy removes the machine and the worktree. The branch stays.
	RetireDestroy = "destroy"
)

// Question is an agent asking its project's chat for a decision it can't make
// alone. The lead answers it, or passes it to the user when it can't.
//
// A question can also be a credential request (request_credential, D95):
// Kind github or secret, which only the user answers, from the app, and whose
// Answer is what happened ("pushing works now"), never the credential.
type Question struct {
	ID      string `json:"id"`
	Project string `json:"project"`
	Agent   string `json:"agent"`
	Ref     string `json:"ref"`
	// Kind is empty for a decision, github or secret for a credential, or
	// QuestionConnector for a connector request.
	Kind string `json:"kind,omitempty"`
	// SecretName is the variable a secret request's value goes into.
	SecretName string `json:"secretName,omitempty"`
	// Connector is the connector a connector request (Kind
	// QuestionConnector) asks for, and ConnectorURL its server: the
	// project's connector's, or the one the agent gave for a new one.
	Connector    string `json:"connector,omitempty"`
	ConnectorURL string `json:"url,omitempty"`
	// Ports are the ports a CredentialIOSPorts request asks the user to let
	// the project's agents forward to the Mac.
	Ports []int `json:"ports,omitempty"`
	// Question is what is asked; on a credential request, the agent's reason.
	Question string `json:"question"`
	Context  string `json:"context,omitempty"` // what the agent was doing
	// Status is pending (waiting for the chat), escalated (waiting for you),
	// answered or cancelled.
	Status     string `json:"status"`
	Answer     string `json:"answer,omitempty"`
	AnsweredBy string `json:"answeredBy,omitempty"` // lead or user
	// Author is who answered, when AnsweredBy is user and it wasn't this
	// app's own user (Person).
	Author     *Person    `json:"author,omitempty"`
	Escalation string     `json:"escalation,omitempty"` // why the chat couldn't answer
	CreatedAt  time.Time  `json:"createdAt"`
	AnsweredAt *time.Time `json:"answeredAt,omitempty"`
}

// AskRequest is an agent asking its project's chat. The call waits for the answer.
type AskRequest struct {
	Question string `json:"question"`
	Context  string `json:"context,omitempty"`
}

type AnswerQuestionRequest struct {
	Answer string `json:"answer"`
}

// The kinds of credential an agent can ask the user for.
const (
	CredentialGitHub = "github"
	CredentialSecret = "secret"
	// CredentialIOSPorts is agentbox ios forward asking the user to let the
	// project's agents forward Ports to the Mac's localhost, answered with
	// Allow or a refusal.
	CredentialIOSPorts = "ios_ports"
)

// CredentialRequest is an agent asking the user for a credential it lacks.
// The call waits for the answer, which says what happened and never carries
// the credential.
type CredentialRequest struct {
	Kind   string `json:"kind"`           // github or secret
	Name   string `json:"name,omitempty"` // the variable a secret goes into
	Reason string `json:"reason"`         // what failed, and what it is for
}

// AnswerCredentialRequest is the user's answer to a credential request, from
// the app: a GitHub account (already stored — a new one is saved first, with
// the same route as agentbox auth github), a secret's value, or a refusal.
// Exactly one of them.
//
// A connector request (QuestionConnector) is answered on the same route with
// Connector, the connector's name, once the user has added and connected it
// (the Connectors routes), or with a refusal. Answering turns the connector on
// if it was off and gives it to the agent if its create_agent limit left it
// out; a connector that can't be used yet is refused, and the request keeps
// waiting. The request is also answered on its own when the connector the
// agent asked for becomes usable — a sign-in finishing — so answering one
// already answered that way succeeds with it as it is.
type AnswerCredentialRequest struct {
	GitHubAccount string `json:"githubAccount,omitempty"`
	Value         string `json:"value,omitempty"`
	Connector     string `json:"connector,omitempty"`
	Refuse        bool   `json:"refuse,omitempty"`
	Reason        string `json:"reason,omitempty"` // why it was refused, for the agent
	// Allow answers an iOS ports request: the ports join the project's.
	Allow bool `json:"allow,omitempty"`
}

// EscalateQuestionRequest passes a question to the user.
type EscalateQuestionRequest struct {
	Why string `json:"why,omitempty"`
}

const EventQuestion = "question"

// RetireRequest retires a project's finished agents.
type RetireRequest struct {
	How string `json:"how"` // pause, stop (the default) or destroy
	// IdleFor is how long an agent must have been idle, like "30m". Empty
	// means any agent that isn't busy right now.
	IdleFor string `json:"idleFor,omitempty"`
	// Agents names the ones to retire; empty means every idle one.
	Agents []string `json:"agents,omitempty"`
	// Force retires an agent whose work isn't committed. Its branch is kept
	// unless merged or pushed, but uncommitted changes in a destroyed
	// worktree are lost.
	Force bool `json:"force,omitempty"`
	// DryRun says what would happen without doing it.
	DryRun bool `json:"dryRun,omitempty"`
}

// RetireResult is what happened, or what would have.
type RetireResult struct {
	How     string         `json:"how"`
	DryRun  bool           `json:"dryRun,omitempty"`
	Retired []RetiredAgent `json:"retired"`
	Skipped []RetiredAgent `json:"skipped"`
}

type RetiredAgent struct {
	Name   string `json:"name"`
	Title  string `json:"title,omitempty"`
	Branch string `json:"branch,omitempty"` // where its work stays
	Reason string `json:"reason,omitempty"` // why it was skipped, or what failed
	// Unpushed is set, when agents are named, on one whose branch has
	// commits that are nowhere else: not on a remote and not merged. A
	// commit only in its pull request's head still counts, as retiring
	// doesn't read the pull request. Retiring keeps the branch, so they stay
	// on it; it's said so the phone can warn before retiring it.
	Unpushed bool `json:"unpushed,omitempty"`
	// UnpushedUnknown is set instead when its branch couldn't be read, so
	// whether it has such commits isn't known: not the same as none.
	UnpushedUnknown bool `json:"unpushedUnknown,omitempty"`
}

// FlaggedFile is a file an agent's branch adds or changes that makes an AI tool,
// an editor or CI run code (internal/execfiles): the review warns about it and
// asks the agent to justify it. Kind is the rule's kind (ai-tool, editor, ci,
// git-hook).
type FlaggedFile struct {
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Added bool   `json:"added,omitempty"` // new on the branch, not changed
}

// AgentChanges is the size of an agent's diff against its base: where it left
// its pull request's base branch, or without one the branch it was made from
// and the project's base branch, as they are now (gitrepo.DiffBase).
type AgentChanges struct {
	Files      int  `json:"files"`
	Insertions int  `json:"insertions"`
	Deletions  int  `json:"deletions"`
	Dirty      bool `json:"dirty"` // it has uncommitted work
	// Unpushed is a pool agent's work its branch on GitHub doesn't have yet:
	// commits it made in its runner's pod and didn't push, or files it didn't
	// commit. The counts are of all of it, pushed or not. The review reads
	// the pushed branch, so it doesn't see this part.
	Unpushed bool `json:"unpushed,omitempty"`
}

// LeadAgentDiff is an agent's diff as its project's chat reads it.
type LeadAgentDiff struct {
	Diff string `json:"diff"`
	// Pool is an agent on a pool, whose diff is its branch as it pushed it:
	// what it committed in its runner's pod and didn't push isn't in it.
	Pool bool `json:"pool,omitempty"`
}

// AgentEvent is one thing an agent reported: it was created, it finished, it
// asked its project's chat something, or that question was answered. The app
// shows these in the project chat's rail, a thread per agent, instead of the
// prose notices the lead is told the same things in — the notice is written
// for a model reading a conversation, and reads badly in a timeline.
//
// An event is a record of a moment, kept as it was: what the agent had
// changed when it finished, not what it has changed since. The one thing read
// live is the question behind Question, so the thread can show its answer and
// offer to answer it.
type AgentEvent struct {
	ID      string `json:"id"`
	Project string `json:"project"`
	Agent   string `json:"agent"`
	Ref     string `json:"ref"`
	Title   string `json:"title,omitempty"` // what the agent was called at the time
	// Kind is created, finished, asked or answered.
	Kind string `json:"kind"`
	// Summary is what there is to read: the agent's last message on a finish,
	// cut down (see Cut), or the task it was given on a creation. A finish
	// with nothing worth quoting leaves it empty.
	Summary string `json:"summary,omitempty"`
	Cut     bool   `json:"cut,omitempty"` // Summary is the start of a longer one
	// Changes and PR are what the agent had to show for itself when it
	// finished, and are only set on a finish.
	Changes *AgentChanges `json:"changes,omitempty"`
	PR      *PullRequest  `json:"pr,omitempty"`
	// Flagged are the files of its changes that make tools run code, on a
	// finish.
	Flagged []FlaggedFile `json:"flagged,omitempty"`
	// Untrusted is the agent's own (Agent.Untrusted), on a finish.
	Untrusted *UntrustedPull `json:"untrusted,omitempty"`
	// FlaggedUnread is set instead when they couldn't be read: not the same
	// as none.
	FlaggedUnread bool `json:"flaggedUnread,omitempty"`
	// Outcome is how the turn left the agent, on finished (done or idle),
	// asking and failed: one of AgentOutcome*.
	Outcome string `json:"outcome,omitempty"`
	// ResumeAt is when the agent resumes by itself, on limited.
	ResumeAt *time.Time `json:"resumeAt,omitempty"`
	// Question is the ID of the question this event is about, on asked and
	// answered.
	Question string `json:"question,omitempty"`
	// Review is what the review of a finish found, on reviewed.
	Review *AgentReview `json:"review,omitempty"`
	// Adversarial is what the adversarial review of a finish found, on
	// adversarial_review.
	Adversarial *AdversarialReview `json:"adversarial,omitempty"`
	// Late is, on a finish recorded after its turn ended, what brought it:
	// the agent opened a pull request or met its goal after a finish that
	// had nothing to review.
	Late string    `json:"late,omitempty"`
	At   time.Time `json:"at"`
}

// AdversarialReview is the experimental review that runs when an agent
// finishes a turn with commits on its branch (Settings.AdversarialReview),
// looking for work that only looks verified. Two halves: a deterministic check
// of the branch's diff for tests deleted or skipped, assertions removed,
// golden files rewritten, lint warnings silenced and thresholds loosened
// (Checks), then a model in a session of its own on the agent's machine,
// given the task, the diff, those findings and what the agent says it ran,
// which may run the tests of the packages touched and judges whether the
// evidence is enough for the task (Verdict, Findings).
type AdversarialReview struct {
	// Verdict is AdversarialOK, AdversarialConcerns, AdversarialFail, or
	// AdversarialError when the model half couldn't run (Note says why;
	// Checks still hold what the diff showed).
	Verdict  string               `json:"verdict"`
	Findings []AdversarialFinding `json:"findings,omitempty"`
	// Checks are the deterministic check's findings, as the model was given
	// them.
	Checks []AdversarialFinding `json:"checks,omitempty"`
	// Ran is the commands the reviewer ran to check, such as the tests of a
	// touched package, with how each ended.
	Ran []string `json:"ran,omitempty"`
	// Round is 1 for the review of a finish, 2 for the finish that followed
	// a failing verdict sent back to the agent. There is no third.
	Round int `json:"round"`
	// Route is where a failing verdict went: AdversarialRouteLead or
	// AdversarialRouteAgent, as the setting was when it ran.
	Route string `json:"route"`
	// SentBack is set when the findings went to the agent to fix.
	SentBack bool `json:"sentBack,omitempty"`
	// Earlier is, on a second round, what the first sent back.
	Earlier []AdversarialFinding `json:"earlier,omitempty"`
	// Finish is the ID of the finished event this review is of.
	Finish string `json:"finish"`
	// Commits is how many commits the branch had over its base.
	Commits int    `json:"commits,omitempty"`
	Model   string `json:"model,omitempty"`
	Note    string `json:"note,omitempty"`
}

// AdversarialFinding is one thing an AdversarialReview found.
type AdversarialFinding struct {
	// Severity is high, medium or low.
	Severity string `json:"severity"`
	// Kind is the deterministic check's kind (diffcheck's, like
	// deleted-test), or "" for the model's own.
	Kind    string `json:"kind,omitempty"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Summary string `json:"summary"`
	// Fix is what would settle it, when the model said.
	Fix string `json:"fix,omitempty"`
}

// The verdicts of an AdversarialReview.
const (
	AdversarialOK       = "ok"
	AdversarialConcerns = "concerns"
	AdversarialFail     = "fail"
	AdversarialError    = "error"
)

// Where a failing AdversarialReview goes (Settings.AdversarialReviewRoute).
const (
	// AdversarialRouteLead attaches it to the finish notice the project's
	// chat gets.
	AdversarialRouteLead = "lead"
	// AdversarialRouteAgent sends the agent back with the findings, once;
	// the chat is told the outcome when it finishes again.
	AdversarialRouteAgent = "agent"
)

// AgentReview is the review of an agent's work that runs as it finishes,
// before the project's chat is told (Project.ReviewFinishes): a session that
// never saw the agent's conversation reads its task, its diff, its pull
// request's description, its media (screenshots and recordings' frames, as
// images) and the repository's REVIEW.md, and passes the work or names what
// is wrong with it. Problems go back to the agent, up to Rounds times; the
// chat hears the finish after a pass, or once the rounds are spent with
// whatever is left.
type AgentReview struct {
	// Verdict is AgentReviewPass, AgentReviewProblems, or AgentReviewError
	// when the review couldn't be made (Note says why).
	Verdict  string   `json:"verdict"`
	Problems []string `json:"problems,omitempty"`
	// Notes are the review's style notes, at most five: never blocking, and
	// never a reason to send the work back.
	Notes []string `json:"notes,omitempty"`
	// Round is 1 for the review of a finish, 2 for the review of the finish
	// that followed problems sent back, and so on.
	Round int `json:"round"`
	// Rounds is how many times the project's review sends work back
	// (Project.ReviewRounds), as it was when this review ran.
	Rounds int `json:"rounds,omitempty"`
	// Pushback is what the agent disputed of the problems sent back to it,
	// with its reasons, which this review weighed.
	Pushback []ReviewPushback `json:"pushback,omitempty"`
	// SentBack is set when these problems went to the agent to fix; unset on
	// problems the chat was told of instead.
	SentBack bool `json:"sentBack,omitempty"`
	// Earlier is, on a second round, what the first sent back.
	Earlier []string `json:"earlier,omitempty"`
	// Finish is the ID of the finished event this review is of.
	Finish string `json:"finish"`
	// Model is the model the review ran on, as the AI tool reported it.
	Model string `json:"model,omitempty"`
	// Images is how many screenshots and recording frames it looked at.
	Images int    `json:"images,omitempty"`
	Note   string `json:"note,omitempty"`
}

// ReviewPushback is an agent disputing a problem its finish review sent back:
// the problem, as sent, and why the agent says it is wrong.
type ReviewPushback struct {
	Problem string `json:"problem"`
	Reason  string `json:"reason"`
}

// The verdicts of an AgentReview.
const (
	AgentReviewPass     = "pass"
	AgentReviewProblems = "problems"
	AgentReviewError    = "error"
)

// The kinds of AgentEvent.
const (
	AgentCreated  = "created"
	AgentFinished = "finished"
	AgentAsked    = "asked"
	AgentAnswered = "answered"
	// AgentIdleStopped is the daemon stopping an agent on its own, because
	// "auto-stop idle agents" found it idle for as long as the setting allows.
	// Summary is what to show for it, like "Stopped after 2h idle".
	AgentIdleStopped = "idle_stopped"
	// AgentHookFailed is one of the project's lifecycle hooks failing for
	// the agent (hooks.go). Summary says which and why, like "Hook
	// linear-ticket (before_create) failed: …".
	AgentHookFailed = "hook_failed"
	// AgentDockerPruned is the daemon freeing an agent's Docker space as it
	// stopped it (Settings.DockerPruneOnStop). Summary says how much, like
	// "Freed 24.0 GiB of Docker images and build cache". Only recorded when
	// it freed something.
	AgentDockerPruned = "docker_pruned"
	// AgentPRBroken is the pull request watch finding the agent's pull
	// request newly broken: Summary says how, PR is the pull request.
	AgentPRBroken = "pr_broken"
	// AgentStalled is the stall watch finding the agent's running turn
	// stalled: no progress for as long as it allows. Summary says for how
	// long.
	AgentStalled = "stalled"
	// AgentChatLost is the agent's AI tool exiting in the middle of a turn:
	// killed, crashed, or cut off with its machine. Summary is what the chat
	// said about it.
	AgentChatLost = "chat_lost"
	// AgentAsking is an agent that ended its turn on a question in its own
	// words, without `agentbox ask`: it waits for an answer, and isn't
	// finished. Summary is the question.
	AgentAsking = "asking"
	// AgentFailed is an agent whose turn stopped on an error, or was cut
	// short by a limit, in the middle of its work. Summary says what.
	AgentFailed = "failed"
	// AgentLimited is an agent whose turn the AI tool's usage limit cut short:
	// it is paused, not finished, and AgentBox carries it on when the limit
	// resets (ResumeAt). Summary says what the tool said.
	AgentLimited = "limited"
	// AgentReviewed is the review of a finish (Review), recorded once it has
	// run: before the project's chat hears of the finish, or the agent is
	// sent back to fix what it found.
	AgentReviewed = "reviewed"
	// AgentAdversarialReviewed is the adversarial review of a finish
	// (Adversarial), recorded once it has run.
	AgentAdversarialReviewed = "adversarial_review"
	// AgentMachineReplaced is a pool agent placed again by itself on a new
	// runner, its work in progress restored, after its runner was taken
	// away: told to stop (spot preemption, eviction, drain or scale-down) or
	// vanished. Summary says why, like "Its machine was replaced: …".
	AgentMachineReplaced = "machine_replaced"
	// AgentMachineLost is a pool agent whose runner was taken away and that
	// AgentBox couldn't, or wouldn't any more, place again: it stays
	// stopped. Summary says why.
	AgentMachineLost = "machine_lost"
	// AgentMoved is an agent moved to another machine with its work and
	// conversation (MoveRequest). Summary says from where to where.
	AgentMoved = "moved"
)

// How an agent's last turn left it (Agent.Outcome, AgentEvent.Outcome). A
// running turn is working, whatever the last one said; an agent waiting on
// background work it left is Agent.Background.
const (
	// AgentOutcomeDone finished with something to show: a pull request, or
	// changes on its branch.
	AgentOutcomeDone = "done"
	// AgentOutcomeIdle ended its turn with nothing to show and nothing
	// asked: a question answered, a check made, or work that didn't happen.
	AgentOutcomeIdle = "idle"
	// AgentOutcomeAsking ended its turn on a question for whoever drives it.
	AgentOutcomeAsking = "asking"
	// AgentOutcomeFailed stopped mid-work: an error, its AI tool exiting, a
	// limit or a refusal.
	AgentOutcomeFailed = "failed"
	// AgentOutcomeLimited is paused on the AI tool's usage limit, carried on
	// by AgentBox when it resets (Agent.OutcomeUntil). It isn't finished or
	// failed.
	AgentOutcomeLimited = "limited"
	// AgentOutcomeResuming had a turn AgentBox's restart cut short, which is
	// being carried on.
	AgentOutcomeResuming = "resuming"
)

// ReviewItem is an agent in "Ready to review": it finished its work, and the
// user hasn't looked at it since — opening it in the review marks it reviewed
// — or did, and it changed after.
// Riskiest first (Risk), or newest first by FinishedAt, as the user chose
// (ReviewPage.Order).
type ReviewItem struct {
	Project string `json:"project"`
	Agent   string `json:"agent"`
	Ref     string `json:"ref"`
	Title   string `json:"title,omitempty"`
	Branch  string `json:"branch,omitempty"`
	// BaseRef is the branch it stands on: another agent's, when it is
	// stacked on that one's work.
	BaseRef string `json:"baseRef,omitempty"`
	AI      string `json:"ai,omitempty"`
	// Summary is what the agent said when it finished, cut down the way its
	// finish event cuts it.
	Summary string `json:"summary,omitempty"`
	// Changes is what its branch changed when it finished.
	Changes *AgentChanges `json:"changes,omitempty"`
	// PR is its pull request, as the project's pull request cache and watch
	// have it now, or as it was when it finished when the cache has none.
	PR         *PullRequest `json:"pr,omitempty"`
	FinishedAt time.Time    `json:"finishedAt"`
	// Fingerprint is the work as it is now, which a verdict is recorded
	// against: when it changes, the agent comes back.
	Fingerprint string `json:"fingerprint"`
	// Verdict and ReviewedAt are set on the Reviewed list (?reviewed=1): what
	// the user decided, and when, about the work as it still is.
	Verdict    string     `json:"verdict,omitempty"`
	ReviewedAt *time.Time `json:"reviewedAt,omitempty"`
	// MachineKept is set on a reviewed agent whose machine the daemon did
	// not free, because it holds uncommitted or unpushed work.
	MachineKept bool `json:"machineKept,omitempty"`
	// MergeWhenGreen is set while its pull request waits to be merged when
	// its checks pass, or when that was given up, with why.
	MergeWhenGreen *MergeWhenGreen `json:"mergeWhenGreen,omitempty"`
	// Case is its case at a glance, on finished work (CaseGlance).
	Case *CaseGlance `json:"case,omitempty"`
	// Risk is how risky it is to wave through and why, which the list is
	// ordered by; only on work waiting for review.
	Risk *ReviewRisk `json:"risk,omitempty"`
	// Headline is the review's title and description, made once when the
	// work first came up for review and kept since; nil until it is made,
	// when the review falls back to the summary.
	Headline *ReviewHeadline `json:"headline,omitempty"`
	// Updated is set on work that came back from a Send back (ReviewRound)
	// and hasn't been opened in the review since it did (POST .../round/seen).
	Updated bool `json:"updated,omitempty"`
	// Computer is the other Connect computer the agent runs on, absent for
	// this computer's own (Agent.Computer). Opening it, a verdict and a
	// merge go to that computer; dropping it is this computer's alone.
	Computer *OnComputer `json:"computer,omitempty"`
	// Returned says it was listed here before its computer went off, and is
	// back with it: nothing new to alert about.
	Returned bool `json:"returned,omitempty"`
}

// ReviewRisk ranks work waiting for review: the higher the score, the sooner
// it is worth looking at. Reasons say why, the weightiest first, and there is
// always one: RiskClear when nothing stands out. A client shows the first
// RiskShown, which include what isn't known.
type ReviewRisk struct {
	Score   int          `json:"score"`
	Reasons []RiskReason `json:"reasons"`
}

// RiskReason is one reason in a ReviewRisk: a Risk* code, which each client
// words, with how many (files, lines, problems, claims). Unknown is what
// couldn't be read, on RiskUnknown.
type RiskReason struct {
	Code    string   `json:"code"`
	Count   int      `json:"count,omitempty"`
	Unknown []string `json:"unknown,omitempty"`
}

// RiskShown is how many of a ReviewRisk's reasons a list shows.
const RiskShown = 3

// The codes of a RiskReason, and what RiskUnknown names (RiskOf*).
const (
	RiskCIFiles       = "ciFiles"
	RiskHookFiles     = "hookFiles"
	RiskAIToolFiles   = "aiToolFiles"
	RiskEditorFiles   = "editorFiles"
	RiskChecksFailing = "checksFailing"
	RiskChecksFlaky   = "checksFlaky"
	RiskChecksPending = "checksPending"
	RiskProblems      = "problems"
	RiskAdversarial   = "adversarial"
	RiskFailedClaims  = "failedClaims"
	RiskLarge         = "large"
	RiskMedium        = "medium"
	RiskNoProof       = "noProof"
	RiskNoTests       = "noTests"
	RiskNoMedia       = "noMedia"
	RiskUnproven      = "unproven"
	RiskUnknown       = "unknown"
	RiskClear         = "clear"
	RiskOfFiles       = "files"
	RiskOfSize        = "size"
	RiskOfChecks      = "checks"
	RiskOfProof       = "proof"
)

// The orders of what's ready to review: riskiest first (ReviewItem.Risk) or
// newest first.
const (
	ReviewByRisk = "risk"
	ReviewNewest = "newest"
)

// ReviewOrderRequest is PUT /v1/review/order: the order the lists of what's
// ready to review come in from now on, in every client. One request asks for
// another with ?order=.
type ReviewOrderRequest struct {
	Order string `json:"order"`
}

// ReviewHeadline is what the review says an agent's work is: a short title,
// one plain sentence of what changed for the user, and at most three short
// bullets when one sentence isn't enough. The tool's cheap model makes it
// from the task, the diff and the agent's summary when the work first comes
// up for review; it isn't made again when the work moves. The agent (PUT
// /v1/self/headline) or the lead (PUT /v1/agents/{project}/{agent}/headline)
// replaces it when the work really changed.
type ReviewHeadline struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Bullets     []string `json:"bullets,omitempty"`
	// Source is who made it: "model", "agent" or "lead".
	Source string    `json:"source"`
	At     time.Time `json:"at"`
}

// SetReviewHeadlineRequest is PUT .../headline: the review's new title and
// description, which replace the ones it has.
type SetReviewHeadlineRequest struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Bullets     []string `json:"bullets,omitempty"`
}

// ReviewPage is GET /v1/review with ?limit= (and the same under a project),
// and ?cursor= for the page after Next: ready to review a page at a time, or
// with ?reviewed=1 the reviewed. Total is how many the list holds in all, so a
// count doesn't stop at the pages loaded. Without ?limit= the routes answer a
// plain list of every item.
type ReviewPage struct {
	Items []ReviewItem `json:"items"`
	Next  string       `json:"next,omitempty"`
	Total int          `json:"total"`
	// Order is what the items are in, ReviewByRisk or ReviewNewest; not on
	// the reviewed, which are always by verdict.
	Order string `json:"order,omitempty"`
}

// ReviewRequest is POST /v1/agents/{project}/{agent}/review: the user's verdict
// (reviewed or dismissed) on the work they saw, by its Fingerprint.
//
// Reviewed frees the agent's machine when nothing would be lost
// (freeReviewed). Retire asks for it to be retired either way: with work that
// exists only on its machine (uncommitted, or commits not pushed) nothing is
// recorded and ReviewResult.Unsafe says what that work is, so the app can
// ask; Force, once asked, records the verdict and stops the machine, its
// worktree and branch kept.
type ReviewRequest struct {
	Verdict     string `json:"verdict"`
	Fingerprint string `json:"fingerprint"`
	Retire      bool   `json:"retire,omitempty"`
	Force       bool   `json:"force,omitempty"`
}

// ReviewResult answers a ReviewRequest with Retire (without, the answer is
// 204). Unsafe is the work only the agent's machine holds, when nothing was
// recorded for it; Retired is whether its machine was stopped or freed now.
type ReviewResult struct {
	Unsafe  string `json:"unsafe,omitempty"`
	Retired bool   `json:"retired,omitempty"`
}

// WorkItem is one agent's work on the Work page, a live agent's or a past
// one's (its machine removed, kept in archived_agents): its review item, as
// "Ready to review" would show it, with what the page lists beside it.
type WorkItem struct {
	// Item is the agent as the review shows it. Its Fingerprint is set only
	// on a live agent that finished, the only work a verdict is recorded on;
	// a past agent's FinishedAt is when its machine was removed.
	Item ReviewItem `json:"item"`
	Task string     `json:"task,omitempty"`
	Past bool       `json:"past,omitempty"`
	// Status is WorkWorking, WorkReview, WorkReviewed or WorkDone.
	Status string `json:"status"`
	// Report is the newest report the agent filed when it finished.
	Report      *AgentReport `json:"report,omitempty"`
	Screenshots int          `json:"screenshots,omitempty"`
	Recordings  int          `json:"recordings,omitempty"`
	// At is what the list sorts by, newest first: when it finished, or for
	// one still at work, when it was created.
	At time.Time `json:"at"`
}

// What a WorkItem's Status can be: at work (or stopped short of finishing),
// finished and waiting for review, reviewed, or finished with nothing to
// review (its pull request merged or closed, or a past agent's).
const (
	WorkWorking  = "working"
	WorkReview   = "review"
	WorkReviewed = "reviewed"
	WorkDone     = "done"
)

// The filters GET /v1/work takes (?filter=): waiting for review, or by its
// pull request's state, or with none.
const (
	WorkFilterReview = "review"
	WorkFilterOpen   = "open"
	WorkFilterMerged = "merged"
	WorkFilterClosed = "closed"
	WorkFilterNone   = "none"
)

// WorkPage is a page of GET /v1/work, newest first, after ?cursor=; with
// WorkFilterReview in the order of Ready to review, which Order names. Total is
// how many the filter and the search keep; Counts is how many each filter
// keeps under the search, by filter, "" being all.
// With ?brief=1 an item is what a list's row shows: no Task, and of its
// Report only the Status, whoever opens one reading the rest.
type WorkPage struct {
	Items  []WorkItem     `json:"items"`
	Next   string         `json:"next,omitempty"`
	Total  int            `json:"total"`
	Counts map[string]int `json:"counts"`
	Order  string         `json:"order,omitempty"`
}

// The verdicts of a ReviewRequest, and ReviewChanges, which only
// RequestChanges records.
const (
	ReviewReviewed  = "reviewed"
	ReviewDismissed = "dismissed"
	ReviewChanges   = "changes"
	// ReviewDeclined is what Decline records: the user refused the work.
	ReviewDeclined = "declined"
)

// DeclineRequest is POST /v1/agents/{project}/{agent}/decline: the user
// refuses the work they saw (by its Fingerprint). The agent's open pull
// request is closed, the review is marked declined and the agent is deleted
// with its worktree and branch. It needs no reason: Request changes is where
// the user says what to do instead.
type DeclineRequest struct {
	Fingerprint string `json:"fingerprint,omitempty"`
	// Confirmed says the user confirmed it on the phone it came from, as a
	// merge's (MergePullRequestRequest.Confirmed).
	Confirmed bool `json:"confirmed,omitempty"`
}

// DeclineResult says what Decline did: PR is the pull request it closed, nil
// when the agent had none open.
type DeclineResult struct {
	PR *PullRequest `json:"pr,omitempty"`
}

// RequestChangesRequest is POST /v1/agents/{project}/{agent}/request-changes:
// what the user wants changed in the work they saw (by its Fingerprint),
// sent to the agent as tell_agent sends a message, and recorded as the
// verdict "changes" until the agent finishes again.
// Notes are the IDs of the draft ReviewNotes to send with it: the agent gets
// each as its file and lines, the code they quote and the note, after Text,
// which may then be empty.
type RequestChangesRequest struct {
	Text        string  `json:"text"`
	Fingerprint string  `json:"fingerprint,omitempty"`
	Notes       []int64 `json:"notes,omitempty"`
}

// ReviewNote is a note the user left on lines of an agent's diff in the
// review (GET/POST /v1/agents/{project}/{agent}/review-notes): the file, the
// side of the diff its lines are numbered on, ReviewSideNew for added and
// unchanged lines or ReviewSideOld for removed ones, the lines Start to End,
// the Code they quote as diff lines (each led by "+", "-" or " ") and Body,
// what the user wrote. Status is ReviewNoteDraft until Request changes sends
// it, then ReviewNotePending, or ReviewNoteResolved once the code it quotes
// has changed in the agent's worktree, or the user said so.
//
// A note's Target says what it is on (M3 of the Case Review):
// ReviewTargetDiff (or "", as every note before it was) for lines of the
// diff, with Path, Side, Start, End and Code; ReviewTargetMedia for a spot in
// one of the agent's media, with Media, Rect (a screenshot's region, or a
// recording frame's) and At (seconds into a recording); ReviewTargetClaim for
// a claim of the agent's case, with Claim, its ID, and ClaimText, what it
// said. Send back attaches a crop of every media note's region, as a picture
// the agent can look at.
type ReviewNote struct {
	ID         int64      `json:"id"`
	Target     string     `json:"target,omitempty"`
	Path       string     `json:"path"`
	Side       string     `json:"side"`
	Start      int        `json:"start"`
	End        int        `json:"end"`
	Code       string     `json:"code"`
	Media      string     `json:"media,omitempty"`
	Rect       *CaseRect  `json:"rect,omitempty"`
	At         *float64   `json:"at,omitempty"`
	Claim      string     `json:"claim,omitempty"`
	ClaimText  string     `json:"claimText,omitempty"`
	Body       string     `json:"body"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"createdAt"`
	SentAt     *time.Time `json:"sentAt,omitempty"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	// Answer is what the agent said it did about a sent note (agentbox
	// review answer), at AnsweredAt: round two shows it beside the note.
	Answer     string     `json:"answer,omitempty"`
	AnsweredAt *time.Time `json:"answeredAt,omitempty"`
}

// AnswerNoteRequest is POST /v1/self/review-notes/{id}/answer: an agent
// saying what it did about a note it was sent.
type AnswerNoteRequest struct {
	Answer string `json:"answer"`
}

// ReviewRound is GET /v1/agents/{project}/{agent}/round (L3 of the Case
// Review): what changed since the user sent the work back, for the agent
// that came back from it. Round is 2 for the first time back. Since is when
// the user sent it back, Asked what they asked in a line, and Tip where the
// branch was then. Commits are those on the branch since Tip, newest first;
// Rewritten when Tip isn't in the branch any more (a rebase or force push),
// so the changes since are tree against tree. Files are the files changed
// since Tip, with Insertions and Deletions; the interdiff itself is GET
// /v1/agents/{project}/{agent}/diff?since=verdict. Notes are the notes sent
// back, each with the agent's answer. Evidence is each piece of proof whose
// latest take changed since: round one's (Before, the "after" the user saw)
// against round two's (After); Same counts those that didn't change.
// GET answers 204 for an agent that was never sent back, or hasn't finished
// since.
type ReviewRound struct {
	Round      int             `json:"round"`
	Since      time.Time       `json:"since"`
	Asked      string          `json:"asked,omitempty"`
	Tip        string          `json:"tip,omitempty"`
	Commits    []RoundCommit   `json:"commits"`
	Rewritten  bool            `json:"rewritten,omitempty"`
	Files      []string        `json:"files"`
	Insertions int             `json:"insertions"`
	Deletions  int             `json:"deletions"`
	Notes      []ReviewNote    `json:"notes"`
	Evidence   []RoundEvidence `json:"evidence"`
	Same       int             `json:"same"`
}

type RoundCommit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

// RoundEvidence is one piece of proof across two rounds, by Name (a pair's
// name, or the item's): Before is what the user saw at their verdict (a
// pair's after), After what the agent has now. Either is missing for proof
// that is new, or gone.
type RoundEvidence struct {
	Name   string     `json:"name"`
	Kind   string     `json:"kind"`
	Before *MediaItem `json:"before,omitempty"`
	After  *MediaItem `json:"after,omitempty"`
}

// What a ReviewNote is on.
const (
	ReviewTargetDiff  = "diff"
	ReviewTargetMedia = "media"
	ReviewTargetClaim = "claim"
)

// ReviewCase is an agent's work as a case (GET /v1/agents/{project}/{agent}/case,
// M1 of the Case Review): what it was asked, what it claims, and the proof
// for each claim. The finish reviewer writes it (Source CaseSourceReviewer)
// as it reviews a finish; where it didn't, or couldn't, the daemon infers
// one (CaseSourceInferred) from the agent's media and report: a
// before/after pair is a claim, and so is each bullet of the report's
// summary. Finish is the finished event it is of; Marks are kept against it.
type ReviewCase struct {
	Finish string      `json:"finish,omitempty"`
	Source string      `json:"source"`
	Task   string      `json:"task,omitempty"`
	Claims []CaseClaim `json:"claims"`
	// Gaps are what was asked and nothing shows ("no pt-BR frame").
	Gaps []string `json:"gaps,omitempty"`
	// Unlinked are changed files no claim explains.
	Unlinked []string `json:"unlinked,omitempty"`
	// Left is what the agent's report says it left open.
	Left []string `json:"left,omitempty"`
	// Model is the model that wrote it, for a reviewer's case.
	Model string `json:"model,omitempty"`
}

// The sources of a ReviewCase.
const (
	CaseSourceReviewer = "reviewer"
	CaseSourceInferred = "inferred"
)

// AgentClaim is one thing an agent declares its work does, in its own words
// (agentbox claim add, or the report tool's claims): L1 of the Case Review.
// ID is the agent's own short name for it, which its media names with
// --claim; Kind is CaseVisual, CaseBehaviour, CaseCode or "" for unsaid. The
// case puts these first, exactly as written, with the media that names them
// as their proof, and the finish reviewer checks them.
type AgentClaim struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Kind      string    `json:"kind,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// AddClaimRequest is POST .../claims: a claim to add, or to replace the one
// of the same ID.
type AddClaimRequest struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Kind string `json:"kind,omitempty"`
}

// CaseClaim is one thing the agent claims its work does. Status is how we
// know: CaseChecked (a test, CI or the reviewer verified it), CaseShown (media
// shows it), CaseSaid (nothing does) or CaseFailed (a check, or the reviewer,
// found it untrue). Kind is CaseVisual, CaseBehaviour or CaseCode; By is who
// wrote the claim (CaseByAgent, CaseByReviewer, CaseByInferred). Reviewer is
// the finish reviewer's own words on it. Mark is the user's: "y", "n" or "".
type CaseClaim struct {
	ID       string         `json:"id"`
	Text     string         `json:"text"`
	Kind     string         `json:"kind"`
	Status   string         `json:"status"`
	By       string         `json:"by"`
	Evidence []CaseEvidence `json:"evidence,omitempty"`
	Files    []string       `json:"files,omitempty"`
	Reviewer string         `json:"reviewer,omitempty"`
	Mark     string         `json:"mark,omitempty"`
	// Was is the user's mark on this claim when they sent the work back
	// (L3), on the agent's next round. Carried is Mark being that one,
	// kept: a claim marked y that nothing since touched (none of its files,
	// none of its proof), until the user marks it again.
	Was     string `json:"was,omitempty"`
	Carried bool   `json:"carried,omitempty"`
}

// The statuses, kinds and authors of a CaseClaim, and its marks.
const (
	CaseChecked    = "checked"
	CaseShown      = "shown"
	CaseSaid       = "said"
	CaseFailed     = "failed"
	CaseVisual     = "visual"
	CaseBehaviour  = "behaviour"
	CaseCode       = "code"
	CaseByAgent    = "agent"
	CaseByReviewer = "reviewer"
	CaseByInferred = "inferred"
	CaseMarkYes    = "y"
	CaseMarkNo     = "n"
)

// CaseEvidence is one piece of a claim's proof: a media item's ID, with,
// for a recording, the second it shows the claim at, and the region of the
// picture that shows it.
type CaseEvidence struct {
	Media  string    `json:"media"`
	At     *float64  `json:"at,omitempty"`
	Region *CaseRect `json:"region,omitempty"`
}

// CaseRect is a region of a picture as fractions of its width and height,
// 0 to 1 from its top left.
type CaseRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// CaseMarkRequest is PUT /v1/agents/{project}/{agent}/case/marks: the user's
// mark on a claim of the case of Finish, CaseMarkYes, CaseMarkNo or "" to
// clear it.
type CaseMarkRequest struct {
	Finish string `json:"finish"`
	Claim  string `json:"claim"`
	Mark   string `json:"mark"`
}

// CaseGlance is a case at a glance: each claim's status (with the user's
// mark when there is one) and how many gaps. The review's closing card reads
// it to say how much the next agent in the walk has for you.
type CaseGlance struct {
	Claims []CaseDot `json:"claims"`
	Gaps   int       `json:"gaps,omitempty"`
}

// CaseDot is one claim in a CaseGlance.
type CaseDot struct {
	Status string `json:"status"`
	Mark   string `json:"mark,omitempty"`
}

// The sides a ReviewNote's lines are numbered on, and its statuses.
const (
	ReviewSideNew      = "new"
	ReviewSideOld      = "old"
	ReviewNoteDraft    = "draft"
	ReviewNotePending  = "pending"
	ReviewNoteResolved = "resolved"
)

// AddReviewNoteRequest is POST /v1/agents/{project}/{agent}/review-notes: a
// new draft note.
//
// Target is ReviewTargetDiff (or "") for lines of the diff, ReviewTargetMedia
// with Media (and Rect, At) for a spot in a picture or a recording, or
// ReviewTargetClaim with Claim and ClaimText for a claim of the case.
type AddReviewNoteRequest struct {
	Target    string    `json:"target,omitempty"`
	Path      string    `json:"path,omitempty"`
	Side      string    `json:"side,omitempty"`
	Start     int       `json:"start,omitempty"`
	End       int       `json:"end,omitempty"`
	Code      string    `json:"code,omitempty"`
	Media     string    `json:"media,omitempty"`
	Rect      *CaseRect `json:"rect,omitempty"`
	At        *float64  `json:"at,omitempty"`
	Claim     string    `json:"claim,omitempty"`
	ClaimText string    `json:"claimText,omitempty"`
	Body      string    `json:"body"`
}

// EditReviewNoteRequest is PATCH /v1/agents/{project}/{agent}/review-notes/{id}:
// a draft's new Body, or a sent note marked resolved or not.
type EditReviewNoteRequest struct {
	Body     *string `json:"body,omitempty"`
	Resolved *bool   `json:"resolved,omitempty"`
}

// EventGroup says a group of agents given one task changed: it was made, one
// of its agents was made or finished, the lead recommended one, or it was
// decided. It carries the group's ID and project (GroupChange).
const EventGroup = "group"

// GroupChange is EventGroup's data.
type GroupChange struct {
	ID      string `json:"id"`
	Project string `json:"project"`
}

// EventReview says "Ready to review" changed: an agent finished, or a verdict
// was recorded. It carries the project.
const EventReview = "review"

// EventAgentEvent carries an AgentEvent on the event stream.
const EventAgentEvent = "agent.event"

// Fleet is a project's agents, and anything still being created.
type Fleet struct {
	Project  string       `json:"project"`
	Agents   []FleetAgent `json:"agents"`
	Creating []Job        `json:"creating"` // create jobs still running
	// Idle is how many agents finished and are holding a machine for nothing.
	Idle int `json:"idle"`
	// GitHub is the repository the project pushes to, when it has one, and
	// GitHubAccount the stored account it is read with.
	GitHub        string       `json:"github,omitempty"`
	GitHubAccount string       `json:"githubAccount,omitempty"`
	GitHubError   *GitHubError `json:"githubError,omitempty"` // why pull requests couldn't be read
	// PullsFetchedAt is when GitHub last answered about this repository's
	// pull requests, and PullsRefreshing whether a re-read is running. The
	// rest of the fleet is read fresh; only the pull requests are served
	// from cache.
	PullsFetchedAt *time.Time `json:"pullsFetchedAt,omitempty"`
	// PullsStale is ProjectPullRequests' Stale.
	PullsStale bool `json:"pullsStale,omitempty"`
	// Remote are the agents this project's lead runs on other machines of
	// its hub account, as their notices last described them, while those
	// machines can be reached; Away are those of the machines that can't,
	// which no other list or count has until they are back.
	Remote          []RemoteAgent `json:"remote,omitempty"`
	Away            []RemoteAgent `json:"away,omitempty"`
	PullsRefreshing bool          `json:"pullsRefreshing,omitempty"`
	// Elsewhere are the agents the user's other computers carry on in this
	// project, when it is synced with them: move_agent "local" carries one
	// on here. Those of a computer that is off are in Away.
	Elsewhere []SyncedAgent `json:"elsewhere,omitempty"`
}

// RemoteAgentsChange is EventRemoteAgents' data.
type RemoteAgentsChange struct {
	Project string `json:"project"`
}

// Event is one message on the /v1/events stream.
type Event struct {
	Type string          `json:"type"` // job, job.log, agent, usage
	Time time.Time       `json:"time"`
	Data json.RawMessage `json:"data"`
	// Seq is the event's place among the daemon's, 0 for one that has none.
	// A stream gives it as the event's id (EventsResume), not in its data.
	Seq uint64 `json:"-"`
}

// EventsResume is the query parameter, "1", with which a client of /v1/events
// is told each event's id, and that it can ask for those after one: it sends
// the last it saw in Last-Event-ID as it connects again. When the daemon still
// has all of them the answer has the header EventsResumed, "1", and starts with
// them. Without that header events may be missing, and the client reads again
// what it shows.
const (
	EventsResume  = "resume"
	EventsResumed = "AgentBox-Events-Resumed"
)

const (
	EventJob     = "job"
	EventJobLog  = "job.log"
	EventAgent   = "agent"
	EventUsage   = "usage"
	EventProject = "project"
	// EventPulls says a repository's pull requests were re-read and
	// something moved, so a client can refresh instead of waiting for its
	// next poll.
	EventPulls = "pulls"
	// EventIssues carries an IssuesChange: a project's issues were read again
	// behind an answer that was already given, or couldn't be.
	EventIssues = "issues"
	// EventRemoteAgents carries a RemoteAgentsChange: one of a project's
	// agents on another machine moved (Fleet.Remote).
	EventRemoteAgents = "remote-agents"
	// EventTheme says the look AgentBox should wear has changed: the host's
	// Omarchy theme, or the setting that decides whether to follow it.
	EventTheme = "theme"
	// EventUpdate carries a new UpdateStatus: a check found something, or the
	// setting behind it changed.
	EventUpdate = "update"
	// EventIncus carries a new IncusStatus: Incus stopped answering the
	// daemon, or answers again.
	EventIncus = "incus"
	// EventDisk carries a new DiskGuard: a disk AgentBox writes to came near
	// its floor of free space, reached it, or has room again, or the guard
	// paused or resumed an agent.
	EventDisk = "disk"
	// EventRestartHold carries a new RestartHold: what waits for the user
	// after AgentBox stopped unexpectedly changed.
	EventRestartHold = "restart-hold"
)

// EventSettings says the daemon changed something Settings holds, like the
// Claude model menu after an update: a client reads GET /v1/settings again.
const EventSettings = "settings"

// RestartHold is what AgentBox didn't carry on by itself as it started
// (GET /v1/restart-hold, and EventRestartHold): the agents On hold
// (HoldRestart) and the chats whose turn waits, until the user resumes them
// all (POST /v1/restart-hold/resume), one at a time as the VM's memory
// allows, or each by hand. Nothing waits when Agents and Chats are 0.
type RestartHold struct {
	// Unexpected says AgentBox stopped unexpectedly (a crash, the VM or the
	// computer going down with it running): nothing resumed by itself. False
	// when all that waits restarted too many times in a row while it worked.
	Unexpected bool `json:"unexpected,omitempty"`
	// Why is the VM's own account of it (a crash loop), when it gave one.
	Why string `json:"why,omitempty"`
	// Since is when AgentBox started holding them.
	Since time.Time `json:"since,omitzero,omitempty"`
	// Agents are the agents waiting, Chats the projects' chats and the Home
	// chat.
	Agents []string `json:"agents"`
	Chats  []string `json:"chats"`
}

// ResumeAllResult is what POST /v1/restart-hold/resume set going: the
// agents and chats it resumes, one after another.
type ResumeAllResult struct {
	Agents int `json:"agents"`
	Chats  int `json:"chats"`
}

// DiskGuard is what the daemon's disk guard last found (GET /v1/disk, and
// EventDisk). It keeps a floor of free space on every disk AgentBox writes
// to: nearing it, it warns; at it, it refuses new agents, forks, image builds
// and saved bases, and pauses the agents writing the most, which it resumes
// once there's room again. It never stops or deletes anything.
type DiskGuard struct {
	// Level is the worst disk's: DiskOK, DiskLow or DiskFull.
	Level string          `json:"level"`
	Disks []DiskGuardDisk `json:"disks"`
	// Paused are the agents the guard paused, by ref.
	Paused []string `json:"paused"`
	// Since is when Level last changed.
	Since time.Time `json:"since"`
	// Message says where things stand, in one line.
	Message string `json:"message"`
}

// DiskGuardDisk is one disk the guard watches, in bytes.
type DiskGuardDisk struct {
	// Label says what's on it: "Storage pool", "Worktrees", a few joined
	// when they share one file system.
	Label string `json:"label"`
	// Path is what was measured; "" for the storage pool.
	Path  string `json:"path,omitempty"`
	Free  int64  `json:"free"`
	Total int64  `json:"total"`
	Floor int64  `json:"floor"`
	Level string `json:"level"`
	// Advice says what frees this disk or gives it room: the command or the
	// Settings change, and what can be cleared.
	Advice string `json:"advice,omitempty"`
}

// Disk guard levels.
const (
	DiskOK   = "ok"
	DiskLow  = "low"
	DiskFull = "full"
)

// IncusStatus is what the daemon's watch on Incus last found
// (daemon/incuswatch.go). While Incus doesn't answer, every call the daemon
// makes to it fails at once with Detail, instead of waiting on it.
type IncusStatus struct {
	Answering bool `json:"answering"`
	// Since is when Incus stopped answering; absent while it answers.
	Since *time.Time `json:"since,omitempty"`
	// Detail says what is wrong, and what the daemon did about it.
	Detail string `json:"detail,omitempty"`
	// Restarted is when the daemon last restarted incus.service, which it
	// does in AgentBox's VM, where it may.
	Restarted *time.Time `json:"restarted,omitempty"`
}

// Appearance is the setting behind Theme: what AgentBox wears.
const (
	// AppearanceFollow wears the desktop theme this machine is running, in
	// whichever mode that theme is. The default, so a machine running Omarchy
	// matches the desktop around it without anyone finding a switch.
	AppearanceFollow = "follow"
	// AppearanceDark and AppearanceLight pin AgentBox to its own colours, one
	// way round or the other, whatever the desktop around it is doing.
	AppearanceDark  = "dark"
	AppearanceLight = "light"
	// AppearanceDracula wears Dracula (VS Code's Dracula Official palette)
	// whatever the desktop is running: a theme AgentBox carries itself, which
	// the daemon reports in Theme as it would a followed one, so the app and
	// the agents' desktops wear it the same way.
	AppearanceDracula = "dracula"
	// AppearanceDeepOcean wears Material Theme's high-contrast Deep Ocean,
	// carried and reported the same way as Dracula.
	AppearanceDeepOcean = "deep-ocean"
)

// DraculaTheme is the palette reported when AppearanceDracula is chosen.
var DraculaTheme = Theme{
	Appearance: AppearanceDracula, Available: true, Name: "Dracula", Mode: "dark",
	Background: "#282a36", Surface: "#44475a", Foreground: "#f8f8f2",
	Muted: "#6272a4", Accent: "#bd93f9",
}

// DeepOceanTheme is the palette reported when AppearanceDeepOcean is chosen:
// Material Theme's Ocean High Contrast (its editor, its foreground, its
// highlight, its comment grey and its teal accent).
var DeepOceanTheme = Theme{
	Appearance: AppearanceDeepOcean, Available: true, Name: "Deep Ocean", Mode: "dark",
	Background: "#0f111a", Surface: "#1f2233", Foreground: "#babed8",
	Muted: "#464b5d", Accent: "#80cbc4",
}

// CarriedTheme is the palette of a theme AgentBox carries itself, Dracula or
// Deep Ocean, and false for any other appearance.
func CarriedTheme(appearance string) (Theme, bool) {
	switch appearance {
	case AppearanceDracula:
		return DraculaTheme, true
	case AppearanceDeepOcean:
		return DeepOceanTheme, true
	}
	return Theme{}, false
}

// Theme is the look AgentBox wears: the desktop theme this machine is running,
// and the appearance setting, which says whether to follow it and — when it
// doesn't — which way round to be. It is reported whether or not it is
// followed, so the app can say what it found and offer to use it.
//
// The colours are a deliberately small fixed set, because every one of them
// has to mean something both to a stylesheet in the Electron app and to an
// agent's tint2 dock and openbox window decorations. They are always plain
// "#rrggbb", or all empty when there is no theme to report.
type Theme struct {
	// Appearance is the setting: AppearanceFollow, AppearanceLight,
	// AppearanceDark, AppearanceDracula or AppearanceDeepOcean.
	Appearance string `json:"appearance"`
	// Available says a theme was found on this machine. False on every
	// machine without Omarchy, which is most of them. Under AppearanceDracula
	// or AppearanceDeepOcean the palette below is that theme's, not the
	// machine's, and this is true.
	Available bool `json:"available"`
	// Name is the theme's, as Omarchy records it ("tokyo-night"), and "" when
	// there is none.
	Name string `json:"name"`
	// Mode is "dark" or "light", and "" when there is no theme.
	Mode string `json:"mode"`
	// Background is the base background, Surface what sits on it (a panel, a
	// dock), Foreground the text on that, Muted the dimmed text, and Accent
	// the one highlight colour that carries most of a theme's character.
	Background string `json:"background"`
	Surface    string `json:"surface"`
	Foreground string `json:"foreground"`
	Muted      string `json:"muted"`
	Accent     string `json:"accent"`
}

// Applied says whether a client should actually wear this theme: there is one,
// and the setting says to follow it, or the setting is a theme AgentBox
// carries (Dracula, Deep Ocean). A pinned light
// or dark is AgentBox's own colours, so it is not "applied" even though it
// changes how the app looks.
func (t Theme) Applied() bool {
	_, carried := CarriedTheme(t.Appearance)
	return carried || t.Appearance == AppearanceFollow && t.Available
}

// Describe names the theme for a log line.
func (t Theme) Describe() string {
	if !t.Applied() {
		return "AgentBox's own colours"
	}
	if t.Name == "" {
		return "this machine's theme"
	}
	return t.Name
}

// UpdateThemeRequest sets the appearance: AppearanceFollow, AppearanceLight,
// AppearanceDark, AppearanceDracula or AppearanceDeepOcean.
type UpdateThemeRequest struct {
	Appearance *string `json:"appearance"`
}

// PullsChange reports that a project repository's pull requests were re-read
// and are not what they were.
type PullsChange struct {
	Project   string    `json:"project"`
	GitHub    string    `json:"github"`
	FetchedAt time.Time `json:"fetchedAt"`
	// Unchanged is a re-read that found what was already there. It is still
	// sent, so a client showing "refreshing" can stop.
	Unchanged bool `json:"unchanged,omitempty"`
	// Number is set when it is only this pull request's view, or its files,
	// that was read again behind an answer; the list says nothing new.
	Number int `json:"number,omitempty"`
}

// IssuesChange is EventIssues' data.
type IssuesChange struct {
	Project string `json:"project"`
}

// ProjectChange reports a project added or removed, from the CLI or the app.
// An empty Name means the list itself changed rather than one project: a
// section was made, renamed or deleted, or the projects were reordered (D79).
type ProjectChange struct {
	Name    string `json:"name"`
	Removed bool   `json:"removed,omitempty"`
}

type JobLogLine struct {
	Job  string `json:"job"`
	N    int    `json:"n"` // the line's position in the log, from 0
	Line string `json:"line"`
}

// AgentChange reports a new state for an agent, or its removal.
type AgentChange struct {
	Ref     string `json:"ref"`
	State   string `json:"state"`
	IP      string `json:"ip,omitempty"`
	Removed bool   `json:"removed,omitempty"`
	// Memory is what the daemon holds of the agent's heavy commands
	// (Agent.Memory).
	Memory *MemoryHold `json:"memory,omitempty"`
	// WaitingForImage is Agent.WaitingForImage.
	WaitingForImage bool `json:"waitingForImage,omitempty"`
	// PoolQueue is Agent.PoolQueue.
	PoolQueue *PoolQueue `json:"poolQueue,omitempty"`
	// PoolRunner is Agent.PoolRunner.
	PoolRunner *PoolRunner `json:"poolRunner,omitempty"`
	// Unreachable is Agent.Unreachable.
	Unreachable bool `json:"unreachable,omitempty"`
	// Reclaimed is Agent.Reclaimed.
	Reclaimed string `json:"reclaimed,omitempty"`
	// Hold is Agent.Hold.
	Hold string `json:"hold,omitempty"`
	// QueuePosition, Waiting and Overlaps are Agent's.
	QueuePosition int           `json:"queuePosition,omitempty"`
	Waiting       string        `json:"waiting,omitempty"`
	Overlaps      []FileOverlap `json:"overlaps,omitempty"`
}

// FileOverlap is another agent of the same project that changed some of the
// same files, since each one's start commit.
type FileOverlap struct {
	Agent string   `json:"agent"`
	Files []string `json:"files"`
}

// QueuedAgentRequest changes a queued agent: IgnoreOverlap lets it start
// once there is room even though a running agent is changing files its task
// names (POST /v1/agents/{project}/{agent}/queue).
type QueuedAgentRequest struct {
	IgnoreOverlap bool `json:"ignoreOverlap"`
}

// Why an agent is On hold (Agent.Hold).
const (
	HoldMemory  = "memory"
	HoldIdle    = "idle"
	HoldRestart = "restart"
)

// Why machines waiting to boot wait (MemoryHold.Why, with Machine
// "waiting"): another machine boots just
// before it, a few seconds (pressure.DefaultBootStep), or the user's
// computer, outside the VM, is below its hard floor (HostLoad.HoldBoots).
// Never for the VM's memory: a daemon before 19 Nov 2026 also said
// "memory" and "builds".
const (
	HoldWhyTurn = "turn"
	HoldWhyHost = "host"
)

// The ways idle reclaim holds an agent's memory (Agent.Reclaimed).
const (
	ReclaimedFrozen  = "frozen"
	ReclaimedStopped = "stopped"
)

// HeavyRequest says, from inside an agent, that a heavy command (a test
// run, a build) starts: it does at once, whatever the VM's memory. Asking
// again with the same key renews it.
type HeavyRequest struct {
	Key string `json:"key"`
	// Command is what it runs, for saying what was paused.
	Command string `json:"command,omitempty"`
	// TTLSeconds is how long a command not in a cgroup of its own (one that
	// didn't join its run, HeavyJoin) counts as running without being asked
	// for again or ended: 15 minutes when 0.
	TTLSeconds int `json:"ttlSeconds,omitempty"`
	// WaitSeconds is how long a daemon before 19 Nov 2026 waited to start
	// it; nothing waits now.
	WaitSeconds int `json:"waitSeconds,omitempty"`
	// Workers is set when asking again while it runs: the count it started
	// with, for a daemon that restarted since and didn't see it start.
	Workers int `json:"workers,omitempty"`
}

// HeavyStart is the answer to a HeavyRequest: Started, always, from a
// daemon since 19 Nov 2026. Why was an earlier daemon's reason it waited.
type HeavyStart struct {
	Started bool   `json:"started"`
	Why     string `json:"why,omitempty"`
	// Workers is how many workers the command starts with (GOMAXPROCS,
	// CARGO_BUILD_JOBS, make -j…): the VM's cores split between the heavy
	// commands running as it started, in every agent, and fewer when memory
	// is short (Count.Memory). 0 from a daemon before 20 Nov 2026, which
	// leaves the counts as they are.
	Workers int `json:"workers,omitempty"`
	// Count is how Workers was made; nil from a daemon before 26 Nov 2026.
	// With Count.Memory the command also gets the worker settings only that
	// sets (agent.MemoryWorkerEnv, agent.WorkerArgs).
	Count *HeavyWorkers `json:"count,omitempty"`
}

// HeavyWorkers is how a heavy command's worker count was made, as it
// started: what the app shows beside it ("4 workers: 2.1 GiB free").
type HeavyWorkers struct {
	Workers int `json:"workers"`
	// CPU is its share of the VM's cores (Cores) between the heavy commands
	// running as it started (Running), this one counted: its count when
	// memory doesn't count.
	CPU     int `json:"cpu"`
	Cores   int `json:"cores"`
	Running int `json:"running"`
	// Memory says memory counted too: Settings.FewerWorkersForMemory was on
	// and the VM's memory was read. The fields below are set only then.
	Memory bool `json:"memory,omitempty"`
	// Limit is what made Workers: "cpu" (its share of the cores), "memory"
	// (what Free holds at PerWorker each), "agent" (the same, with Free what
	// its agent's own memory limit leaves) or "least" (Free holds none, and
	// it starts with one).
	Limit string `json:"limit"`
	// Tool is what its memory per worker is known by: "go test", "vitest",
	// "npm test" (a package script, whatever it runs)…
	Tool string `json:"tool,omitempty"`
	// PerWorker is what one worker was taken to need: learned from the
	// project's runs of Tool that finished (Learned), or AgentBox's default
	// for it until one has.
	PerWorker int64 `json:"perWorker,omitempty"`
	Learned   bool  `json:"learned,omitempty"`
	// Free is the memory it could start in: what the VM had available
	// (counting what the kernel can take back from its caches) and could
	// still grow to, less what the other heavy commands running would likely
	// still take (Claimed); no more than its agent's limit left, with Limit
	// "agent" when that was less.
	Free    int64 `json:"free,omitempty"`
	Claimed int64 `json:"claimed,omitempty"`
}

// TestPolicy is what the in-agent API says about the agent's test runs
// (GET /v1/self/tests): whether a whole suite is refused, and the commit its
// branch started from, which what it changed is counted against.
type TestPolicy struct {
	BlockFullSuite bool   `json:"blockFullSuite"`
	Base           string `json:"base,omitempty"`
}

// HeavyJoin puts a process of the agent's, by its PID inside the agent, in
// the cgroup of a started heavy command, with everything it starts after.
type HeavyJoin struct {
	PID int `json:"pid"`
}

// Self is what the in-agent API reports about the agent calling it.
type Self struct {
	Ref      string `json:"ref"`
	Project  string `json:"project"`
	Agent    string `json:"agent"`
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
	IP       string `json:"ip"`
	State    string `json:"state"`
}

type Error struct {
	Error string `json:"error"`
	// Code, when there is one, says which refusal this is, for a client that
	// offers a way past it rather than only showing the message.
	Code string `json:"code,omitempty"`
	// Feature, with ErrorNotOnServer, is which feature the server refused
	// (ServerFeature*), so a client can say so in its own words and language;
	// Error is the daemon's sentence in English.
	Feature string `json:"feature,omitempty"`
	// Skipped, with ErrorNotARepository and ErrorFolderNotEmpty, is what the
	// initial commit the same request with Init (or CommitFiles) makes would
	// leave out on top of the folder's .gitignore, biggest first.
	Skipped []SkippedPath `json:"skipped,omitempty"`
}

// ErrorNotARepository is the Code of AddProjectRequest refusing a folder that
// isn't a git repository: the same request with Init makes it one.
const ErrorNotARepository = "not-a-repository"

// ErrorMergeConflict is the Code of MergeAgentRequest refusing a merge whose
// branches change the same lines; the message names the files.
const ErrorMergeConflict = "merge-conflict"

// ErrorSettled is the Code of answering a question or a permission request
// that was already answered or closed (HTTP 409): answering it again changes
// nothing, so a client may take it as done.
const ErrorSettled = "settled"

// ErrorFolderNotEmpty is the Code of AddProjectRequest.Create refusing a
// folder that has files in it: the same request with CommitFiles gets past it.
const ErrorFolderNotEmpty = "folder-not-empty"

// ErrorFolderExists is the Code of CloneProjectRequest refusing a folder that
// is already there: AddProjectRequest with the same Path adds it as it is.
const ErrorFolderExists = "folder-exists"

// ErrorBadRepoURL is the Code of CloneProjectRequest refusing a URL that isn't
// a repository's link, such as a path or a host with no repository.
const ErrorBadRepoURL = "bad-repo-url"

// VersionInfo is what GET /v1/version reports about the daemon.
type VersionInfo struct {
	Version string `json:"version"`
	// The daemon process's groups, on the host API. A process keeps the groups
	// it started with, so clients can tell a daemon that started before its
	// user joined incus-admin.
	Groups []int `json:"groups,omitempty"`
	// Whether the daemon can reach Incus: the command on its PATH, and a socket
	// it may open. A daemon that started before host setup says false while the
	// app and the command line say true, and is restarted. Absent from a daemon
	// older than this field, which is left alone.
	Incus *bool `json:"incus,omitempty"`
	// Server is set when the daemon is an AgentBox server's: it has no Incus
	// and no VM, and runs every agent on one pool. The app hides what needs
	// Incus (snapshots, devices, Android, the base image, nesting, local
	// machines), which such a daemon refuses with ErrorNotOnServer.
	Server *ServerInfo `json:"server,omitempty"`
}

// ServerInfo is what VersionInfo says of an AgentBox server.
type ServerInfo struct {
	// Pool is the pool every agent runs on, the placement "pool:<Pool>".
	Pool string `json:"pool"`
	// Hub is that pool's hub.
	Hub string `json:"hub"`
}

// ErrorNotOnServer is the Code of a request an AgentBox server refuses
// because it needs what such a server doesn't have: Incus, a VM or this
// machine's own folders (VersionInfo.Server).
const ErrorNotOnServer = "not-on-server"

// The features an AgentBox server refuses, as Error.Feature names them with
// ErrorNotOnServer.
const (
	ServerFeatureSnapshots        = "snapshots"
	ServerFeatureFork             = "fork"
	ServerFeatureRecreate         = "recreate"
	ServerFeatureAndroid          = "android"
	ServerFeatureIOS              = "ios"
	ServerFeatureMachineDisk      = "machine-disk"
	ServerFeatureProjectBase      = "project-base"
	ServerFeatureBaseImage        = "base-image"
	ServerFeatureStoppedMachines  = "stopped-machines"
	ServerFeatureTransfer         = "transfer"
	ServerFeaturePastAgentRestore = "past-agent-restore"
	ServerFeatureDiskTrim         = "disk-trim"
	ServerFeaturePackageCache     = "package-cache"
	ServerFeatureHostCommands     = "host-commands"
	ServerFeatureVMShare          = "vm-share"
	ServerFeatureAddFolder        = "add-folder"
	ServerFeatureCloneFolder      = "clone-folder"
	ServerFeatureNesting          = "nesting"
	ServerFeaturePlacement        = "placement"
)

// UpdateStatus is what GET /v1/update reports: whether the daily update check
// runs, and what it last found.
type UpdateStatus struct {
	// Current is the daemon's own version.
	Current string `json:"current"`
	// Enabled is the setting (Settings.UpdateCheck).
	Enabled bool `json:"enabled"`
	// Channel is what the check offers: UpdateChannelStable, only stable
	// releases, or UpdateChannelNightly, the nightly builds as well. It
	// defaults to the channel Current came from.
	Channel string `json:"channel"`
	// Nightly says Current is a nightly build.
	Nightly bool `json:"nightly,omitempty"`
	// Blocked says why the check is off whatever the setting says — a
	// development build, AGENTBOX_NO_UPDATE_CHECK=1 or DO_NOT_TRACK=1 in the
	// daemon's environment, or running inside an agent's machine — and is
	// empty when nothing is in its way.
	Blocked string `json:"blocked,omitempty"`
	// Available is the newer release the last check found; absent when there
	// is none, or none is known.
	Available *UpdateAvailable `json:"available,omitempty"`
	// CheckedAt is when a check last got an answer.
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}

// The update channels (UpdateStatus.Channel).
const (
	UpdateChannelStable  = "stable"
	UpdateChannelNightly = "nightly"
)

// UpdateAvailable is a newer release of AgentBox, and its release page. On
// the stable channel, running a nightly, it can be a lower version: the
// latest stable, to go back to.
type UpdateAvailable struct {
	Version string `json:"version"`
	URL     string `json:"url"`
}

// UpdateRelease is what GET /v1/update/release answers: the update channel's
// latest release as GitHub lists it, and the files it offers, which the app
// picks its own package from to update itself in place. Assets is empty when
// GitHub couldn't be reached and the last check's find stands in.
type UpdateRelease struct {
	Version string         `json:"version"`
	URL     string         `json:"url"`
	Assets  []ReleaseAsset `json:"assets,omitempty"`
}

// ReleaseAsset is one file of a release: a package of the app, the
// command-line tool, or the SHA256SUMS (SHA256SUMS-mac) they're checked against.
type ReleaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
}

// TerminalResize is sent as a text frame on a terminal WebSocket to resize it.
// Binary frames carry raw terminal bytes in both directions.
type TerminalResize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// BrowserStatus describes an agent's desktop and the browser on it: Chromium
// on the agent's virtual display, which the agent drives and you can watch.
// The display runs without Chromium, so the two are reported apart.
type BrowserStatus struct {
	Display bool          `json:"display"` // the display and its VNC server
	Running bool          `json:"running"` // Chromium itself
	Version string        `json:"version,omitempty"`
	Pages   []BrowserPage `json:"pages"` // most recently used first
}

// DesktopUse is when one of a project's agents last used its desktop: its AI
// tool drove the display, or showed or recorded it (GET
// /v1/projects/{project}/desktops). The lead's chat shows a live view of the
// desktops in use, and only those.
type DesktopUse struct {
	Ref    string    `json:"ref"`
	UsedAt time.Time `json:"usedAt"`
}

type BrowserPage struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

type BrowserOpenRequest struct {
	URL string `json:"url"`
}

// ElementPickRequest starts the element picker on the page an agent's browser
// shows (POST .../browser/pick): Hint is what the overlay says over the page,
// in the app's language.
type ElementPickRequest struct {
	Hint string `json:"hint,omitempty"`
}

// ElementPickResult is what the picker ended with: the element clicked, or
// none when it was cancelled, with Escape or POST .../browser/pick/cancel.
type ElementPickResult struct {
	Element *ElementPick `json:"element,omitempty"`
}

// ElementPick is an element picked on a page in an agent's browser, to send
// to a chat with a message: where it is, what it is and how it looks.
type ElementPick struct {
	URL      string `json:"url"`
	Title    string `json:"title,omitempty"`
	Selector string `json:"selector"`
	Tag      string `json:"tag"`
	// HTML is its outer HTML, trimmed: long text and attributes cut, SVG paths
	// dropped, at most 3,000 characters.
	HTML   string         `json:"html"`
	Text   string         `json:"text,omitempty"`
	Styles []ElementStyle `json:"styles"` // computed, those not at their default
	// Box is where it is in the page's viewport (Viewport), in CSS pixels.
	Box      ElementBox  `json:"box"`
	Viewport ElementSize `json:"viewport"`
	// Image is the element cropped from a screenshot of the page, with a
	// little of what is around it.
	Image *ChatImageUpload `json:"image,omitempty"`
}

type ElementStyle struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type ElementBox struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type ElementSize struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// PreviewInfo is where the preview proxy listens, which serves
// http://<port>.<agent>.<project>.localhost:<its port>. Addr is empty when it's off.
type PreviewInfo struct {
	Addr string `json:"addr"`
}

// MediaItem is something kept as proof of an agent's work.
type MediaItem struct {
	ID    string `json:"id"`
	Agent string `json:"agent"` // project/agent
	// AgentName and AgentTitle say which agent this came from and what it was
	// for, so a project's media can be labelled and filtered without looking
	// each agent up. AgentTitle is empty for an agent without one.
	AgentName  string `json:"agentName,omitempty"`
	AgentTitle string `json:"agentTitle,omitempty"`
	// AgentGone is true when the agent that made this item has been
	// destroyed: it was kept past its agent, per the project's media
	// retention, rather than deleted with it.
	AgentGone bool      `json:"agentGone,omitempty"`
	Kind      string    `json:"kind"` // screenshot, recording, report, log, note or file
	Name      string    `json:"name"`
	File      string    `json:"file,omitempty"` // the file or directory name; empty for a note
	Path      string    `json:"path,omitempty"` // on the host API: where it's stored
	Mime      string    `json:"mime,omitempty"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256,omitempty"`
	Source    string    `json:"source"` // agent or user
	Text      string    `json:"text,omitempty"`
	Meta      MediaMeta `json:"meta"`
	CreatedAt time.Time `json:"createdAt"`
	// ExpiresAt is when a kept item is swept, for an item whose agent is
	// gone; unset for one whose agent still exists.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Removed   bool       `json:"removed,omitempty"` // in events: the item was deleted
	// Unseen is true, in GET /v1/media, for an item the user was told about
	// and hasn't opened or marked seen yet.
	Unseen bool `json:"unseen,omitempty"`
	// Favorite items are never removed automatically, by the retention
	// sweep or with their agent, so they have no ExpiresAt.
	Favorite bool `json:"favorite,omitempty"`
}

// UpdateMediaRequest is PATCH /v1/media/{id}: what to change about an item.
// Unfavoriting one whose agent is gone starts its retention clock then.
type UpdateMediaRequest struct {
	Favorite *bool `json:"favorite,omitempty"`
}

// MediaSteps is a recording cut into steps, with the stretches where its
// screen stands still, for the review's player (GET /v1/media/{id}/steps,
// L2 of the Case Review). The daemon works them out once, the first time
// they're asked for, and keeps them beside the item's thumbnail.
type MediaSteps struct {
	// Steps are in the order they play, each from its At to the next's.
	Steps []MediaStep `json:"steps"`
	// From is where the steps came from: "notes" the agent saved while it
	// recorded, "actions" it took on its display (clicks, typing, pages
	// opened), "shots" it took, or "" when there are none.
	From string `json:"from,omitempty"`
	// Idle are the stretches where nothing on screen moves, which the
	// player hatches on its bar and skips.
	Idle []MediaSpan `json:"idle"`
	// Duration is the video's length in seconds, when it is known.
	Duration float64 `json:"duration,omitempty"`
}

// MediaStep is one step of a recording: where it starts, in seconds into
// the video, and what it is.
type MediaStep struct {
	At     float64 `json:"at"`
	Title  string  `json:"title"`
	Detail string  `json:"detail,omitempty"`
}

// MediaSpan is a stretch of a video, in seconds into it.
type MediaSpan struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

type MediaMeta struct {
	Width    int         `json:"width,omitempty"`
	Height   int         `json:"height,omitempty"`
	Duration float64     `json:"duration,omitempty"` // seconds
	Target   string      `json:"target,omitempty"`   // browser or display
	URL      string      `json:"url,omitempty"`
	Entry    string      `json:"entry,omitempty"` // for a directory, the file to open
	Tests    *TestCounts `json:"tests,omitempty"`
	// Recorded is how long a trimmed recording took on the wall clock, in
	// seconds, and Cuts the stretches of it, in the same seconds, its video
	// leaves out: where the screen stood still. A note made during one is
	// placed in the video by taking out what was cut before it.
	Recorded float64    `json:"recorded,omitempty"`
	Cuts     []MediaCut `json:"cuts,omitempty"`
	// Pair and Side make the item one half of a before/after pair: Pair
	// names what both halves show, Side is "before" or "after". The review
	// shows a pair together, to compare.
	Pair string `json:"pair,omitempty"`
	Side string `json:"side,omitempty"`
	// Group is the screen or flow the item belongs to, Caption what it shows
	// in a sentence, and Made how it was made: app (the real app), preview
	// (the desktop's preview against fixtures) or daemon (the app on a real
	// daemon). agentbox media pr lays the proof out by them.
	Group   string `json:"group,omitempty"`
	Caption string `json:"caption,omitempty"`
	Made    string `json:"made,omitempty"`
	// Raw is an edited recording's original, unedited: the name of its file,
	// served with ?raw=1. Both have the same timeline.
	Raw string `json:"raw,omitempty"`
	// Claims are the IDs of the agent's claims (AgentClaim) this item is
	// proof of, and Focus the part of a screenshot that shows them, as
	// fractions of the picture: the box of the element the agent named when
	// it took it (L1 of the Case Review).
	Claims []string  `json:"claims,omitempty"`
	Focus  *CaseRect `json:"focus,omitempty"`
}

type MediaCut struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

type TestCounts struct {
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

type ScreenshotRequest struct {
	Target   string `json:"target,omitempty"` // browser (default), display or android
	FullPage bool   `json:"fullPage,omitempty"`
	Name     string `json:"name,omitempty"`
	// Pair and Side make it one half of a before/after pair (MediaMeta).
	// A side alone takes its pair from Name; a pair without Name is named
	// <pair>-<side>.
	Pair string `json:"pair,omitempty"`
	Side string `json:"side,omitempty"`
	// Claims are the agent's claims it is proof of (MediaMeta.Claims).
	// Focus is what in it shows them: a CSS selector on the browser's page,
	// whose box is taken as the picture is, or "x,y,w,h" in the picture's
	// pixels for any target.
	Claims []string `json:"claims,omitempty"`
	Focus  string   `json:"focus,omitempty"`
	// Group, Caption and Made present it with the rest of the proof
	// (MediaMeta).
	Group   string `json:"group,omitempty"`
	Caption string `json:"caption,omitempty"`
	Made    string `json:"made,omitempty"`
}

type RecordRequest struct {
	Target       string `json:"target,omitempty"` // auto (default), display, browser or android
	Input        string `json:"input,omitempty"`  // playwright (default) or desktop, which overlays the keys and shows the cursor
	Name         string `json:"name,omitempty"`
	LimitSeconds int    `json:"limitSeconds,omitempty"`
	// NoTrim keeps every frame, where a recording otherwise plays a stretch
	// the screen stood still for as a moment of it.
	NoTrim bool `json:"noTrim,omitempty"`
	// WholeDisplay films the desktop as it is, where a display recording
	// otherwise makes the browser in front fullscreen first.
	WholeDisplay bool `json:"wholeDisplay,omitempty"`
	// Pair and Side make it one half of a before/after pair, as
	// ScreenshotRequest's do.
	Pair string `json:"pair,omitempty"`
	Side string `json:"side,omitempty"`
	// Edit has the recording edited as it stops: zoomed in on the clicks,
	// with its notes as captions. By default it is kept as recorded. An
	// edited recording keeps its original beside it (MediaMeta.Raw).
	Edit bool `json:"edit,omitempty"`
	// Claims are the agent's claims it is proof of (MediaMeta.Claims).
	Claims []string `json:"claims,omitempty"`
	// Group, Caption and Made present it with the rest of the proof
	// (MediaMeta).
	Group   string `json:"group,omitempty"`
	Caption string `json:"caption,omitempty"`
	Made    string `json:"made,omitempty"`
}

type RecordingStatus struct {
	Recording    bool       `json:"recording"`
	Target       string     `json:"target,omitempty"`
	Input        string     `json:"input,omitempty"`
	Name         string     `json:"name,omitempty"`
	Source       string     `json:"source,omitempty"`
	StartedAt    *time.Time `json:"startedAt,omitempty"`
	LimitSeconds int        `json:"limitSeconds,omitempty"`
}

type AddMediaRequest struct {
	Path string `json:"path"`
	Kind string `json:"kind,omitempty"`
	Name string `json:"name,omitempty"`
	// Pair and Side make it one half of a before/after pair, and Claims the
	// proof of claims, as ScreenshotRequest's do.
	Pair   string   `json:"pair,omitempty"`
	Side   string   `json:"side,omitempty"`
	Claims []string `json:"claims,omitempty"`
	// Group, Caption and Made present it with the rest of the proof
	// (MediaMeta).
	Group   string `json:"group,omitempty"`
	Caption string `json:"caption,omitempty"`
	Made    string `json:"made,omitempty"`
}

type NoteRequest struct {
	Text string `json:"text"`
	Name string `json:"name,omitempty"`
	// Claims are the agent's claims the note is proof of: made while a
	// recording runs, the step it starts is where those claims' proof starts.
	Claims []string `json:"claims,omitempty"`
}

type LogsRequest struct {
	Service  string `json:"service,omitempty"`
	Since    string `json:"since,omitempty"`
	Terminal bool   `json:"terminal,omitempty"`
	Window   string `json:"window,omitempty"`
	Android  bool   `json:"android,omitempty"` // the emulator's logcat
	Package  string `json:"package,omitempty"` // for logcat: only this app's lines
	Name     string `json:"name,omitempty"`
}

type ExportRequest struct {
	Dir string `json:"dir,omitempty"`
}

type ExportResult struct {
	Dir   string `json:"dir"`
	Items int    `json:"items"`
}

// DeleteMediaRequest deletes several items at once: the ones named by ID, or,
// with All, everything the list's own filters match. An ID that is already
// gone is not an error, since the end it asks for is the end it gets.
type DeleteMediaRequest struct {
	IDs []string `json:"ids,omitempty"`
	All bool     `json:"all,omitempty"`
	// Agent and Kind narrow All the same way they narrow the project's list.
	// On an agent's own route the agent is the route's, whatever Agent says.
	Agent string `json:"agent,omitempty"`
	Kind  string `json:"kind,omitempty"`
	// Query narrows All to what the list's search keeps (?q=), so "Delete
	// all" takes what a search shows, including what isn't loaded yet.
	Query string `json:"query,omitempty"`
}

// MediaPage is one page of a Media view: GET /v1/media, a project's or an
// agent's media with ?limit=, newest first. Next is the cursor (?cursor=)
// for the page after it, empty on the last one. Without ?limit= those routes
// answer every item at once, as a plain list.
//
// Every route takes the same filters: ?project= (on /v1/media), ?agent= (a
// project's agent), ?kind= (a comma-separated list), ?only= (one kind of
// those), ?favorite=1, ?unseen=1 and ?q=, a search every item has to
// match each word (or "quoted phrase") of in its name, file, kind, type,
// agent, page URL or a note's text.
type MediaPage struct {
	Items []MediaItem `json:"items"`
	Next  string      `json:"next,omitempty"`
}

// MediaCounts is GET .../media/counts, with a list's own filters: the counts
// a Media view puts on its filters, from every item rather than the pages
// loaded. Total, Bytes, Kinds, Favorites and Unseen count what ?project=,
// ?agent= and ?kind= keep; Agents what ?project= and ?kind= keep, for
// choosing an agent; Projects what ?kind= keeps, for choosing a project.
// Matching is what every filter and the search keep: what the list shows
// once it's scrolled to its end, and what "Delete all" takes.
type MediaCounts struct {
	Total         int                 `json:"total"`
	Bytes         int64               `json:"bytes"`
	Kinds         map[string]int      `json:"kinds"`
	Favorites     int                 `json:"favorites"`
	Unseen        int                 `json:"unseen"`
	Agents        []MediaAgentCount   `json:"agents"`
	Projects      []MediaProjectCount `json:"projects"`
	Matching      int                 `json:"matching"`
	MatchingBytes int64               `json:"matchingBytes"`
}

// MediaAgentCount is one agent's items, newest agent first.
type MediaAgentCount struct {
	Agent string `json:"agent"` // project/agent
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	Gone  bool   `json:"gone,omitempty"`
	Count int    `json:"count"`
	Bytes int64  `json:"bytes"`
}

// MediaProjectCount is one project's items, newest project first.
type MediaProjectCount struct {
	Project string `json:"project"`
	Count   int    `json:"count"`
}

// DeleteMediaResult is what a bulk delete took away. Bytes is what that freed
// on disk, which is why people delete media in the first place.
type DeleteMediaResult struct {
	Deleted int   `json:"deleted"`
	Bytes   int64 `json:"bytes"`
}

const EventMedia = "media"

// Notification is one thing the app tells the user needs them, across
// projects (GET /v1/notifications, and EventNotification as it happens): an
// agent asking something, or a credential or connector only they can give.
// What agents merely did, such as finishing, is not one: it is the review
// list's. Clicking one goes to the project chat where it is answered.
//
// A kept screenshot or recording is stored as a NotifyMedia notification too,
// as the Media views' record of what's unseen; it is announced on
// EventNotification for them and left out of the list.
type Notification struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // NotifyQuestion, or NotifyMedia on the event
	Project string `json:"project"`
	Agent   string `json:"agent"` // the agent's name
	Ref     string `json:"ref"`
	Title   string `json:"title,omitempty"` // what the agent was called at the time
	// Text is what to show under the headline: the question, or the media
	// item's name.
	Text  string     `json:"text,omitempty"`
	Media *MediaItem `json:"media,omitempty"` // on NotifyMedia
	// Question is the question's ID, on NotifyQuestion.
	Question string `json:"question,omitempty"`
	// Session is the session of the project's chat whose lead made the
	// agent and was told the same: opening the notification goes there. Set
	// on a shared project's notices to the paired AgentBox that asked for
	// the agent.
	Session string `json:"session,omitempty"`
	// PRURL is the pull request a NotifyFinished agent opened, if any.
	PRURL string    `json:"prUrl,omitempty"`
	At    time.Time `json:"at"`
	Seen  bool      `json:"seen,omitempty"`
}

// The kinds of Notification. NotifyFinished and NotifyFailed reach only the
// paired AgentBox that asked for an agent in a shared project, which hears
// what its lead hears (internal/daemon/sharenotices.go); the inbox lists
// questions alone.
const (
	NotifyQuestion = "question"
	NotifyMedia    = "media"
	NotifyFinished = "finished"
	NotifyFailed   = "failed"
)

// NotificationPage is GET /v1/notifications with ?limit=, and ?cursor= for
// the page after Next: the inbox's questions a page at a time, newest first.
// ?unseen=1 keeps those not seen yet. Total is how many the filter keeps in
// all, so a badge doesn't count only the pages loaded. Without ?limit= the
// route answers every one as a plain list.
type NotificationPage struct {
	Items []Notification `json:"items"`
	Next  string         `json:"next,omitempty"`
	Total int            `json:"total"`
}

// SeeNotificationsRequest marks notifications seen: those listed by ID, those
// about the listed media items, or all of them.
type SeeNotificationsRequest struct {
	IDs   []string `json:"ids,omitempty"`
	Media []string `json:"media,omitempty"`
	All   bool     `json:"all,omitempty"`
	// Kind is every notification of that kind, for the inbox's "Mark all
	// read", which can't list questions it hasn't loaded.
	Kind string `json:"kind,omitempty"`
	// AllMedia is every notification about a media item, for the Media
	// view's "Mark seen", which can't list items it hasn't loaded.
	AllMedia bool `json:"allMedia,omitempty"`
}

// SeeNotificationsResult is how many were newly marked seen.
type SeeNotificationsResult struct {
	Seen int `json:"seen"`
}

// EventNotification carries a Notification as it is made, and EventNotificationsSeen
// a SeeNotificationsRequest once applied, so every window's bell agrees.
const (
	EventNotification      = "notification"
	EventNotificationsSeen = "notification.seen"
)

// SetupCheck is one thing AgentBox needs, or can use, on this machine.
type SetupCheck struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"` // ok, missing, outdated, optional, warn, updating or building
	Required bool   `json:"required"`
	Detail   string `json:"detail,omitempty"`
	Fix      string `json:"fix,omitempty"` // a command that fixes it
	// Job is the background job the daemon is fixing it with by itself, whose
	// log the app can follow: only while one runs.
	Job string `json:"job,omitempty"`
}

// ToolInstall is one AI tool as installed in AgentBox's own machine (the VM,
// or the WSL distro on Windows), where its sign-in and the project's chat run
// it. The app offers to install a missing one rather than waiting for the
// first sign-in or chat message to do it unasked.
type ToolInstall struct {
	Tool      string `json:"tool"` // claude, codex, opencode, cursor, gemini or copilot
	Name      string `json:"name"` // what the app calls it: "Claude Code"
	Installed bool   `json:"installed"`
	// Job is the install under way, whose log the app follows: only while it runs.
	Job string `json:"job,omitempty"`
}

// ToolInstalls answers GET /v1/tools/installs.
type ToolInstalls struct {
	Tools []ToolInstall `json:"tools"`
}

type SetupStatus struct {
	Ready  bool         `json:"ready"` // every required check is ok
	Checks []SetupCheck `json:"checks"`
	// Image is what building the base image would fetch, so the app can show
	// it before the build starts rather than only a spinner while it runs.
	Image ImageBuild `json:"image"`
}

// ImageComponents are the optional parts of the base image. Each is off by
// default: each is a download most agents never need.
type ImageComponents struct {
	// Android adds scrcpy, which mirrors an agent's Android emulator.
	Android bool `json:"android"`
	// Codex adds the Codex CLI and the ACP adapter the chat drives it with.
	Codex bool `json:"codex"`
	// OpenCode adds the OpenCode CLI, which is its own ACP adapter.
	OpenCode bool `json:"opencode"`
	// DevCaches fills the Go, npm and Electron caches from AgentBox's own
	// repository, for agents that work on AgentBox itself.
	DevCaches bool `json:"devCaches"`
	// Incus adds Incus itself, so a project that turns nesting on can run a
	// real Incus daemon inside an agent's container.
	Incus bool `json:"incus"`
}

// ImageBuild describes the base image build: the version it would produce, the
// optional components chosen for it, and what a local build downloads.
type ImageBuild struct {
	// Version is the image version this AgentBox builds.
	Version string `json:"version"`
	// Components are the optional parts the next build will include, as saved
	// on this installation.
	Components ImageComponents `json:"components"`
	// Installed are the components the base image on this machine really has.
	// They differ from Components after someone turns one on and hasn't
	// rebuilt.
	Installed ImageComponents `json:"installed"`
	// Downloads is everything a local build can fetch, optional parts
	// included, so the app can show what turning one on would cost.
	Downloads []ImageDownload `json:"downloads"`
	// Hint is one line about the sizes, to show with the list.
	Hint string `json:"hint"`
}

// ImageDownload is one thing a local base image build fetches.
type ImageDownload struct {
	Name    string `json:"name"`
	Purpose string `json:"purpose"` // one sentence on why an agent has it
	MB      int    `json:"mb"`      // approximate download size in megabytes
	// Option is the component that fetches it: empty for every build,
	// otherwise "android", "codex", "opencode" or "dev-caches".
	Option string `json:"option,omitempty"`
}

// BuildImageRequest asks for the agents' base image to be made. A nil
// component keeps what the installation already chose, so rebuilding never
// silently drops one someone turned on.
type BuildImageRequest struct {
	Android   *bool `json:"android,omitempty"`
	Codex     *bool `json:"codex,omitempty"`
	OpenCode  *bool `json:"opencode,omitempty"`
	DevCaches *bool `json:"devCaches,omitempty"`
	Incus     *bool `json:"incus,omitempty"`
	// Local builds the image here even when a published one could be
	// downloaded instead.
	Local bool `json:"local,omitempty"`
}

const (
	SetupOK       = "ok"
	SetupMissing  = "missing"
	SetupOutdated = "outdated"
	SetupOptional = "optional"
	// SetupWarn is something present and usable, but with a caveat worth
	// reading — unlike missing, it never blocks the setup wizard: a Claude
	// Code token Anthropic rejected, or a base image whose agent tools failed
	// to update in place.
	SetupWarn = "warn"
	// SetupUpdating is something usable that the daemon is bringing up to date
	// by itself, in the background (SetupCheck.Job): the base image while its
	// agent tools move on. Like ok, it doesn't block the setup wizard.
	SetupUpdating = "updating"
	// SetupBuilding is the base image being built for the first time
	// (SetupCheck.Job). It doesn't block the wizard either: what needs the
	// image waits for the build.
	SetupBuilding = "building"
)

// ImageStatus is the base image as the top bar shows it: whether agents can
// be made from it, and the build started last, which runs in the background.
type ImageStatus struct {
	Ready    bool   `json:"ready"`
	Snapshot string `json:"snapshot"`
	// Build is idle, building or failed: failed until a build succeeds.
	Build string `json:"build"`
	// Job is that build's job, whose log the app shows.
	Job string `json:"job,omitempty"`
	// Step is the build's latest step, while it runs.
	Step string `json:"step,omitempty"`
	// Progress is how far that step has got, when it says ("40% of 1800 MB"
	// while downloading).
	Progress string `json:"progress,omitempty"`
	// Error is why it failed.
	Error string `json:"error,omitempty"`
	// Waiting counts the jobs, agents being made among them, that start once
	// the build is done.
	Waiting int `json:"waiting"`
}

const (
	ImageBuildIdle   = "idle"
	ImageBuilding    = "building"
	ImageBuildFailed = "failed"
)

type ClaudeTokenRequest struct {
	Token string `json:"token"`
	// Account names the login; empty means the account called "default".
	Account string `json:"account,omitempty"`
}

// RenameClaudeAccountRequest gives a stored Claude Code account another name.
type RenameClaudeAccountRequest struct {
	Name string `json:"name"`
}

// RenamedClaudeAccount is what a rename carried over to the new name. The
// token is the same, so the agents on it keep running: nothing needs a restart.
type RenamedClaudeAccount struct {
	Old  string `json:"old"`
	Name string `json:"name"`
	// Projects are the projects whose own account or allow-list named it.
	Projects []string `json:"projects"`
	// Agents are the agents on it, by project/name, the projects' chats
	// included.
	Agents []string `json:"agents"`
}

// ClaudeLoginRequest starts an in-app Claude Code login: AgentBox runs
// `claude setup-token` itself and stores what it mints (D59).
type ClaudeLoginRequest struct {
	// Account names the login; empty means the account called "default".
	Account string `json:"account,omitempty"`
}

// ClaudeLogin is how far a login has got, and what it needs from you. It is
// polled while its job runs: Status is the job's, and the URLs appear a moment
// after it starts.
type ClaudeLogin struct {
	Job     string `json:"job"`
	Account string `json:"account"`
	// Status is the login job's: running, succeeded, failed or cancelled.
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	// URL is the page to approve, empty until Claude Code asks for a browser.
	// Approving it finishes the login on its own, because it comes back to
	// Claude Code on this machine.
	URL string `json:"url,omitempty"`
	// CodeURL is a second, parallel login, for a browser that can't reach this
	// machine: approving it ends in a code, which goes back through
	// ClaudeLoginCodeRequest. Only one of the two is worth finishing.
	CodeURL string `json:"codeUrl,omitempty"`
}

// ClaudeLoginCodeRequest hands a running login the code copied out of CodeURL.
type ClaudeLoginCodeRequest struct {
	Code string `json:"code"`
}

// CodexLoginRequest starts an in-app Codex login: AgentBox runs `codex login`
// itself, on the daemon's machine, and stores the login it writes.
type CodexLoginRequest struct {
	// Account names the login; empty means the account called "default".
	Account string `json:"account,omitempty"`
	// DeviceAuth signs in with a one-time code entered on OpenAI's page
	// instead of in the browser, for when the browser can't reach Codex's
	// callback (port 1455 busy on the user's computer, say). ChatGPT refuses
	// it until device code login is turned on for the account.
	DeviceAuth bool `json:"deviceAuth,omitempty"`
}

// CodexLogin is how far a Codex login has got, and what it needs from you. It
// is polled while its job runs: Status is the job's, and the page appears a
// moment after it starts.
type CodexLogin struct {
	Job     string `json:"job"`
	Account string `json:"account"`
	// Status is the login job's: running, succeeded, failed or cancelled.
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	// URL is the page to sign in on, empty until Codex has printed it.
	URL string `json:"url,omitempty"`
	// Code is the one-time code to enter on URL, when the login is by device
	// code (DeviceAuth). Empty when approving URL in the browser finishes the
	// login, which it does in AgentBox's VM too: the computer it runs on
	// passes Codex's callback port on to it (LoginCallbackHost).
	Code string `json:"code,omitempty"`
}

// CodexCallbackPort is where Codex's browser login listens for OpenAI's
// redirect, on localhost: the redirect URI it registers is
// http://127.0.0.1:1455/auth/callback (Codex 0.177.4), so no other port will
// do.
const CodexCallbackPort = 1455

// LoginCallbackPath is where the computer AgentBox's VM runs on passes on
// what its browser sends the login callback port (LoginCallbackHost), for
// the daemon to pass on to the login listening on that port in the VM.
const LoginCallbackPath = "/v1/auth/callback/net"

// LoginCallbackHost is GET /v1/auth/callback/host, which the computer
// AgentBox's VM runs on asks every lan.ReportEvery: whether a login in the VM
// is waiting for the browser's callback, and on which port, for it to open
// that port on its own loopback address meanwhile.
type LoginCallbackHost struct {
	Port int  `json:"port"`
	Open bool `json:"open"`
}

// LoginCallbackHostReport is PUT /v1/auth/callback/host: how that port is on
// the user's computer. Error says why it couldn't be opened, such as a login
// on that computer holding it.
type LoginCallbackHostReport struct {
	Port      int    `json:"port"`
	Listening bool   `json:"listening"`
	Error     string `json:"error,omitempty"`
}

// AndroidStatus describes an agent's Android emulator.
type AndroidStatus struct {
	Available bool     `json:"available"`         // this machine can run emulators: KVM and an Android SDK
	Problem   string   `json:"problem,omitempty"` // why it can't
	SDK       string   `json:"sdk,omitempty"`     // the Android SDK on the host, shared read-only with agents
	Images    []string `json:"images"`            // installed system images, best first
	Running   bool     `json:"running"`           // the emulator runs
	Booted    bool     `json:"booted"`            // and Android has finished starting
	Image     string   `json:"image,omitempty"`   // the running device's system image
	Device    string   `json:"device,omitempty"`  // like "Pixel 7, Android 15 (API 35)"
	// GPU: the emulator renders on the agent's GPU, and on SwiftShader, its
	// software renderer, otherwise: with no GPU, or when it didn't start on
	// the GPU, which GPUProblem then says.
	GPU        bool   `json:"gpu"`
	GPUProblem string `json:"gpuProblem,omitempty"`
}

type AndroidStartRequest struct {
	Image    string `json:"image,omitempty"`    // a system image; default: the best installed one
	MemoryMB int    `json:"memoryMB,omitempty"` // default 2048
	Cores    int    `json:"cores,omitempty"`    // default 4
}

type AndroidInstallRequest struct {
	Path string `json:"path"` // an APK in the agent; relative paths are relative to its worktree
}

type AndroidInstallResult struct {
	Output string `json:"output"`
}

// IOSStatus describes the iOS Simulator, which runs on the Mac that
// AgentBox's VM runs on (internal/iossim): every agent shares the Mac's
// simulators, and each has the one it opened last.
type IOSStatus struct {
	Available bool        `json:"available"`         // a Mac with Xcode, whose simulator helper the daemon reaches
	Problem   string      `json:"problem,omitempty"` // why not
	Xcode     string      `json:"xcode,omitempty"`   // like "Xcode 26.1"
	Devices   []IOSDevice `json:"devices"`
	Device    string      `json:"device,omitempty"` // the agent's simulator, by UDID
}

// IOSDevice is one simulator, as xcrun simctl lists it.
type IOSDevice struct {
	UDID    string `json:"udid"`
	Name    string `json:"name"`    // like "iPhone 17 Pro"
	Runtime string `json:"runtime"` // like "iOS 26.0"
	State   string `json:"state"`   // "Booted", "Shutdown", "Booting" or "Shutting Down"
}

// IOSDeviceRequest names a simulator; empty is the agent's own, or else the
// only one booted.
type IOSDeviceRequest struct {
	Device string `json:"device,omitempty"`
}

// IOSInput is a touch, a key or a button on a simulator. X and Y are a
// fraction of the screen's width and height from its top left, unless Pixels
// says they are pixels of its screenshots.
type IOSInput struct {
	Device string `json:"device,omitempty"`
	// "touch" (Phase "down", "move" or "up": the app's viewer), "tap",
	// "swipe" (from X,Y to X2,Y2), "key" (Key, held with Modifiers), "text"
	// or "button" (Button, pressed and let go unless Phase says which).
	Type       string   `json:"type"`
	Phase      string   `json:"phase,omitempty"`
	X          float64  `json:"x,omitempty"`
	Y          float64  `json:"y,omitempty"`
	X2         float64  `json:"x2,omitempty"`
	Y2         float64  `json:"y2,omitempty"`
	Pixels     bool     `json:"pixels,omitempty"`
	DurationMS int      `json:"durationMs,omitempty"` // a swipe's or a long press's; default 300 and 80
	Key        string   `json:"key,omitempty"`        // "return", "escape", "backspace", "tab", "space", "up", "a", "1"…
	Modifiers  []string `json:"modifiers,omitempty"`  // "shift", "command", "option", "control"
	Text       string   `json:"text,omitempty"`
	Button     string   `json:"button,omitempty"` // "home", "lock", "siri", "volumeUp" or "volumeDown"
}

// IOSInstallRequest installs an app built for the simulator: a .app
// directory in the agent's worktree, which the Mac sees at the same path.
type IOSInstallRequest struct {
	Device string `json:"device,omitempty"`
	Path   string `json:"path"`
}

// IOSLaunchRequest starts (or, with Terminate, stops) an installed app.
type IOSLaunchRequest struct {
	Device    string   `json:"device,omitempty"`
	BundleID  string   `json:"bundleId"`
	Args      []string `json:"args,omitempty"`
	Terminate bool     `json:"terminate,omitempty"`
}

// IOSOpenURLRequest opens a URL on a simulator: a web page in Safari, or a
// link into an app.
type IOSOpenURLRequest struct {
	Device string `json:"device,omitempty"`
	URL    string `json:"url"`
}

// IOSForwardRequest makes ports of an agent's machine reach the Mac's
// 127.0.0.1 at the same numbers, so an app in the iOS Simulator reaches
// the agent's servers at http://localhost:<port>: a plain http:// host that
// App Transport Security lets through, where the preview proxy's
// *.localhost names aren't. No ports lists them; Stop gives them back (all
// of the agent's, with no ports).
type IOSForwardRequest struct {
	Ports []int `json:"ports,omitempty"`
	Stop  bool  `json:"stop,omitempty"`
}

// IOSForward is a port of the Mac's 127.0.0.1 that goes to an agent's.
type IOSForward struct {
	Port  int    `json:"port"`
	Agent string `json:"agent"` // project/agent
}

// PreviewHeader routes a request through the preview proxy to
// <port>.<agent>.<project> when its Host can't say so: the iOS Simulator's
// forwards (internal/iossim) keep Host as localhost:<port>, which the
// agent's servers then build their URLs from.
const PreviewHeader = "X-AgentBox-Preview"

// IOSUIRequest reads a simulator's screen through its accessibility tree,
// or acts on an element of it. Action is empty to read it, "tap", "type"
// (Text, into the text field Target names, if any), "scroll-to" (scroll
// Target into view) or "wait" (until Target, an id:<id> or a label's text,
// is on the screen, or with Gone isn't). Target is id:<identifier> or a
// label; Near picks, among elements with the same label, the one nearest
// an element whose label has that text.
type IOSUIRequest struct {
	Device    string `json:"device,omitempty"`
	Action    string `json:"action,omitempty"`
	Target    string `json:"target,omitempty"`
	Near      string `json:"near,omitempty"`
	Text      string `json:"text,omitempty"`
	Gone      bool   `json:"gone,omitempty"`
	TimeoutMS int    `json:"timeoutMs,omitempty"`
	// Force taps an element the hit-test couldn't confirm a tap lands on.
	Force bool `json:"force,omitempty"`
	// All lists every element, off the screen too.
	All bool `json:"all,omitempty"`
}

// IOSUIResult is the screen, or what an action did to it, as text to print.
type IOSUIResult struct {
	Screen string `json:"screen"`
	Text   string `json:"text"`
	// Unchanged: an action changed nothing in the accessibility tree, so
	// Look is a screenshot (PNG) for the agent to see whether it did.
	Unchanged bool   `json:"unchanged,omitempty"`
	Look      []byte `json:"look,omitempty"`
}

// IOSApp is an app installed on a simulator. A development build (Expo's
// dev client) opens the agent's Metro with OpenURL.
type IOSApp struct {
	BundleID  string `json:"bundleId"`
	Name      string `json:"name"`
	DevClient bool   `json:"devClient,omitempty"`
	OpenURL   string `json:"openUrl,omitempty"` // with <port> for Metro's
}

// IOSResult is what a simulator command printed, when it printed anything.
type IOSResult struct {
	Output string `json:"output,omitempty"`
}

// InAgentSocket is where the in-agent API socket appears inside every agent.
const InAgentSocket = "/run/agentbox.sock"

// InAgentMarker is a file provision.sh writes into the agent base image, so
// code can tell it's running on an agent's machine without relying on
// InAgentSocket, which a boot race can hide for a while (socketHidden).
const InAgentMarker = "/etc/agentbox-image"

// The hub: accounts, and the environments that connect to it. A hub serves
// these, not the daemon, so they are defined in agentbox/hubapi, which the hub
// imports too. They are aliased here because the CLI, the desktop app and the
// generated TypeScript all read the API's types from one place.

type (
	HubUser                     = hubapi.HubUser
	HubInfo                     = hubapi.HubInfo
	HubLoginRequest             = hubapi.HubLoginRequest
	HubSetupRequest             = hubapi.HubSetupRequest
	HubSession                  = hubapi.HubSession
	HubMCPPairing               = hubapi.HubMCPPairing
	HubMCPPairingRequest        = hubapi.HubMCPPairingRequest
	HubPairRequest              = hubapi.HubPairRequest
	HubPairing                  = hubapi.HubPairing
	HubPairTokenRequest         = hubapi.HubPairTokenRequest
	HubPairResult               = hubapi.HubPairResult
	HubPairingInfo              = hubapi.HubPairingInfo
	HubDevice                   = hubapi.HubDevice
	HubEnvironment              = hubapi.HubEnvironment
	HubCreateEnvironmentRequest = hubapi.HubCreateEnvironmentRequest
	HubEnvironmentToken         = hubapi.HubEnvironmentToken
	HubPoolInfo                 = hubapi.PoolInfo
	HubPoolDescriptor           = hubapi.PoolDescriptor
)

// RemoteStatus is this machine's connection to a hub, as an environment.
type RemoteStatus struct {
	Configured bool      `json:"configured"`
	Hub        string    `json:"hub,omitempty"`
	Connected  bool      `json:"connected"`
	Since      time.Time `json:"since,omitzero,omitempty"`
	Error      string    `json:"error,omitempty"`
	// Pairing is a connection waiting for approval on a hub (POST
	// /v1/remote/pair), until it's approved and the machine connects, or it
	// fails.
	Pairing *RemotePairing `json:"pairing,omitempty"`
}

// What an app paired over remote MCP may do. Each level includes the ones
// before it. They are hubapi's MCPAccess* values.
const (
	MCPAccessRead = "read" // see projects, agents, pull requests and the lead's chat
	MCPAccessChat = "chat" // and send messages to a project's lead
	MCPAccessFull = "full" // and call the lead's own tools
)

// The apps the wizard knows how to set up; anything else is MCPClientOther.
// Claude, ChatGPT and Poke sign in through a hub; Claude Code, Claude Desktop
// and Cursor are given a bearer token.
const (
	MCPClientClaude        = "claude"
	MCPClientChatGPT       = "chatgpt"
	MCPClientPoke          = "poke"
	MCPClientClaudeCode    = "claude-code"
	MCPClientClaudeDesktop = "claude-desktop"
	MCPClientCursor        = "cursor"
	MCPClientOther         = "other"
)

// The ways an app paired over remote MCP reaches this machine.
const (
	// MCPRouteLocal is an app on this computer, at a loopback address of
	// it (MCPLocal), with a bearer token. No hub, nothing on the network.
	MCPRouteLocal = "local"
	// MCPRouteTunnel is an app anywhere, through the tunnel phones use
	// (MCPTunnel), with a bearer token.
	MCPRouteTunnel = "tunnel"
	// MCPRouteHub is an app that signs in through the hub this machine is
	// connected to, with OAuth or the hub's token.
	MCPRouteHub = "hub"
)

// MCPLocalPath is where, on the daemon's socket, the computer AgentBox's VM
// runs on passes on what apps on it send to the local MCP port
// (internal/lan.Forward). Only a local pairing's bearer token gets through.
const MCPLocalPath = "/v1/remote/mcp/local/serve"

// MCPPairing lets another app — Claude, ChatGPT, Claude Code, Cursor — use
// this machine's AgentBox over remote MCP, by one of the MCPRoute* ways. The
// machine keeps and enforces Access and Projects; revoking it is deleting it.
type MCPPairing struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Route  string `json:"route"`  // an MCPRoute* value
	Client string `json:"client"` // an MCPClient* value: which instructions to show
	Access string `json:"access"` // an MCPAccess* value
	// Projects are the projects it covers, by name; none is all of them,
	// including those added later.
	Projects   []string  `json:"projects"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt time.Time `json:"lastUsedAt,omitzero,omitempty"`
	// Apps are the OAuth clients signed in with it, by the name each gave
	// the hub, when the hub could be asked.
	Apps []string `json:"apps,omitempty"`
}

// MCPPairings is GET /v1/remote/mcp: the ways other apps can reach this
// machine, and those paired.
type MCPPairings struct {
	// Available is false when this machine has no hub to be reached
	// through, or its hub is too old; Reason is "no-hub", "offline" (the
	// hub can't be reached now) or "old-hub", and Error what the hub said.
	// They're the hub's route only: Local and Tunnel need no hub.
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Error     string `json:"error,omitempty"`
	Hub       string `json:"hub,omitempty"`
	// URL is the MCP endpoint apps are given through the hub.
	URL    string    `json:"url,omitempty"`
	Local  MCPLocal  `json:"local"`
	Tunnel MCPTunnel `json:"tunnel"`
	// Pairings are the apps paired by every route, the oldest first.
	Pairings []MCPPairing `json:"pairings"`
}

// MCPLocal is the route for apps on this computer: a port on its loopback
// address, open while any app is paired for it.
type MCPLocal struct {
	Port int `json:"port"`
	// URL is what such an app is given: http://127.0.0.1:<port>/mcp.
	URL       string `json:"url"`
	Listening bool   `json:"listening"`
	// Error says why the port can't be opened, or what it waits for.
	Error string `json:"error,omitempty"`
}

// MCPTunnel is the route through the tunnel phones use (LANTunnel), which
// runs while either wants it. A quick tunnel's URL changes every time it
// starts; a named tunnel's, or the hub's, doesn't.
type MCPTunnel struct {
	// Enabled is whether apps may reach this machine through it
	// (PATCH /v1/remote/mcp).
	Enabled   bool   `json:"enabled"`
	Mode      string `json:"mode"`                // a LANTunnel* mode: quick, named or hub
	State     string `json:"state"`               // as LANTunnel's
	URL       string `json:"url,omitempty"`       // the MCP endpoint, while it runs
	Error     string `json:"error,omitempty"`     // why it doesn't
	Transport string `json:"transport,omitempty"` // as LANTunnel's: "tailscale" is reached only from the tailnet
}

// UpdateMCPRequest is PATCH /v1/remote/mcp: what's set is changed.
type UpdateMCPRequest struct {
	Tunnel *bool `json:"tunnel,omitempty"`
	Port   *int  `json:"port,omitempty"` // the local route's; 0 is the default
}

// MCPLocalHost is GET /v1/remote/mcp/local/host, which the computer AgentBox's
// VM runs on asks every lan.ReportEvery: whether to open the local MCP port,
// and which.
type MCPLocalHost struct {
	Port int  `json:"port"`
	Open bool `json:"open"`
}

// MCPLocalHostReport is PUT /v1/remote/mcp/local/host: how that port is.
type MCPLocalHostReport struct {
	Port      int    `json:"port"`
	Listening bool   `json:"listening"`
	Error     string `json:"error,omitempty"`
}

// MCPPairRequest is POST /v1/remote/mcp/pairings.
type MCPPairRequest struct {
	Label string `json:"label"`
	// Route is an MCPRoute* value; "" is the hub's when this machine is
	// connected to one, and the local one otherwise.
	Route    string   `json:"route,omitempty"`
	Client   string   `json:"client,omitempty"`
	Access   string   `json:"access"`
	Projects []string `json:"projects,omitempty"`
	// Token asks the hub for a bearer token as well as a code, for an app
	// that takes an API key instead of signing in with OAuth. Local and
	// tunnel pairings always have one, and no code.
	Token bool `json:"token,omitempty"`
}

// MCPPairingSecret is a pairing with what its app is given, shown once: the
// URL, the code to type when the app signs in through the hub (which works
// once, until CodeExpiresAt), and the bearer token when there is one.
type MCPPairingSecret struct {
	Pairing       MCPPairing `json:"pairing"`
	URL           string     `json:"url"`
	Code          string     `json:"code,omitempty"`
	CodeExpiresAt time.Time  `json:"codeExpiresAt,omitzero,omitempty"`
	Token         string     `json:"token,omitempty"`
}

// Pool is a pool of machines, on a Kubernetes cluster reached through a hub,
// that agents can run on (GET /v1/pools). It never carries the pool's token.
type Pool struct {
	Name string `json:"name"`
	Hub  string `json:"hub"`
	// Projects are the projects whose agents may run on it, sorted; none
	// until some are chosen.
	Projects []string `json:"projects"`
	// HubPool is the hub's pool its agents go to (hubapi.PathPoolPools);
	// "" is the hub's default pool.
	HubPool string `json:"hubPool,omitempty"`
	// Info is what the hub says of that pool: its descriptor, and how many
	// runners it has and placements wait in it. Nil when the hub didn't
	// answer, or is older than named pools (its one pool says nothing of
	// itself); InfoError says why, when it is an error.
	Info      *HubPoolInfo `json:"info,omitempty"`
	InfoError string       `json:"infoError,omitempty"`
	// Encryption says whether what goes between this machine and the pool's
	// is encrypted end to end, past the hub. Nil from a daemon older than
	// that, whose pools are all in the clear.
	Encryption *PoolEncryption `json:"encryption,omitempty"`
	// FromAccount says it came with a hub on the AgentBox Connect account this
	// machine is signed in to, not by hand. Problem is why no new agent can go
	// there, when AgentBox knows: its hub left the account, or it needs its key.
	FromAccount bool   `json:"fromAccount,omitempty"`
	Problem     string `json:"problem,omitempty"`
}

// What a pool's encryption is (PoolEncryption.State).
const (
	// PoolEncrypted: the pool was connected with its connect key, and its
	// machines are reached only encrypted.
	PoolEncrypted = "encrypted"
	// PoolEncryptionFailing: it was, and a machine can't be reached that way:
	// Reason says why. Nothing was sent to it in the clear.
	PoolEncryptionFailing = "failing"
	// PoolInTheClear: it was connected with no key. It works, and its hub, and
	// any proxy that ends TLS on the way, can read what goes through.
	PoolInTheClear = "clear"
	// PoolNeedsKey: it was connected with no key, and its machines take only
	// encrypted connections: agents can't run there until it is connected
	// again with its connect key.
	PoolNeedsKey = "needs-key"
)

// PoolEncryption is a pool's encryption (Pool.Encryption).
type PoolEncryption struct {
	State string `json:"state"`
	// Reason is why, in words, when it is failing or needs a key.
	Reason string `json:"reason,omitempty"`
	// Fingerprint names the runner key the pool's machines must have, for
	// comparing with what agentbox pool key new said; "" with no key.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// HubPoolsRequest is POST /v1/pools/discover: the pools a hub serves to a
// pool token, before any is connected, for choosing which to add.
type HubPoolsRequest struct {
	Hub   string `json:"hub"`
	Token string `json:"token"`
}

// HubPools is POST /v1/pools/discover's answer. Legacy says the hub
// predates naming its pools: it has one, the default, which Pools then
// holds with an empty name.
type HubPools struct {
	Pools  []HubPoolInfo `json:"pools"`
	Legacy bool          `json:"legacy,omitempty"`
}

// PoolBenchRequest is POST /v1/agents/{project}/{agent}/pool-bench: time what
// a user waits for with a pool agent, from the daemon, reading only.
type PoolBenchRequest struct {
	// Samples is how many times each operation runs; 5 when zero.
	Samples int `json:"samples,omitempty"`
	// Old also times the old way, a WebSocket through the hub for each
	// connection and command, for comparing.
	Old bool `json:"old,omitempty"`
}

// PoolBench is what POST .../pool-bench measured.
type PoolBench struct {
	Pool string `json:"pool"`
	Hub  string `json:"hub"`
	// Ops are the times on the runner's mux, as the daemon reaches it now.
	Ops []PoolBenchOp `json:"ops"`
	// Old are the same the old way, when asked for.
	Old []PoolBenchOp `json:"old,omitempty"`
}

// PoolBenchOp is one operation's times.
type PoolBenchOp struct {
	Op string `json:"op"`
	// SamplesMs are its times in milliseconds, in the order they ran: the
	// first is a cold one.
	SamplesMs []int64 `json:"samplesMs"`
	MedianMs  int64   `json:"medianMs"`
	Bytes     int64   `json:"bytes,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// PoolProjectsRequest is PUT /v1/pools/{name}/projects: the projects the
// pool serves, replacing those it did.
type PoolProjectsRequest struct {
	Projects []string `json:"projects"`
}

// PoolQueue is where a pool agent's machine is in its pool's queue
// (Agent.PoolQueue).
type PoolQueue struct {
	// Position is its place in line, 1 being next; 0 when the hub didn't say.
	Position int `json:"position,omitempty"`
	// Waiting is set once it has been queued long enough that the pool is
	// waiting for a machine, such as a node the cluster adds.
	Waiting bool `json:"waiting,omitempty"`
}

// PoolRunner is the runner pod a pool agent's machine runs in
// (Agent.PoolRunner).
type PoolRunner struct {
	// Pod is the runner pod's name.
	Pod string `json:"pod"`
	// Node is the Kubernetes node the pod runs on; absent when the runner
	// didn't say (a chart from before it did).
	Node string `json:"node,omitempty"`
}

// PoolConnectRequest is PUT /v1/pools/{name}: connects (or reconnects) a pool
// with the pool token its admin gave out (abx_k_…).
type PoolConnectRequest struct {
	Hub   string `json:"hub"`
	Token string `json:"token"`
	// HubPool is the hub's pool to place on; "" is its default. The hub must
	// serve it.
	HubPool string `json:"hubPool,omitempty"`
	// Key is the pool's connect key (abx_ck_…), for one that is encrypted end
	// to end; "" connects it in the clear, which a pool connected with a key
	// before refuses.
	Key string `json:"key,omitempty"`
}

// PoolKeyRequest is PUT /v1/pools/{name}/key: the pool's connect key
// (abx_ck_…) for this machine, "" to forget the one it has.
type PoolKeyRequest struct {
	Key string `json:"key"`
}

// RemoteConnectRequest connects to a hub with an environment's token.
type RemoteConnectRequest struct {
	Hub   string `json:"hub"`
	Token string `json:"token"`
}

// RemotePairRequest connects this machine to a hub by asking it for approval,
// with no token: the hub shows Code to whoever approves it.
type RemotePairRequest struct {
	Hub string `json:"hub"`
	// Name is the environment's, by default this machine's hostname.
	Name string `json:"name,omitempty"`
}

// RemotePairing is a request to connect to a hub that waits for a device
// signed in to it to approve Code, at ApproveURL or by typing it.
type RemotePairing struct {
	Hub        string    `json:"hub"`
	Code       string    `json:"code"`
	ApproveURL string    `json:"approveURL"`
	ExpiresAt  time.Time `json:"expiresAt"`
	// QR is ApproveURL as a QR code, as in HubPairing.
	QR []string `json:"qr,omitempty"`
	// Error is why it stopped: denied, expired, or the hub failing. It
	// stays until the next pairing or connection.
	Error string `json:"error,omitempty"`
}

// The features anonymous usage stats count (Settings.UsageStats). A key names
// what was used and nothing about what it was used on: no names, paths,
// repositories or text ever go into one, which is why they are a fixed list
// rather than made up where they are counted. The model, effort and context
// keys are the one exception, still from fixed lists: a prefix below, the AI
// tool, and a value matched against the daemon's own list of known models,
// efforts and windows (internal/daemon/usagemodels.go), anything else
// "other", like turn.model.claude.opus_5_5 or agent.create.context.claude.1m. The daemon counts
// the first group at its own chokepoints; the app counts the second, the ones
// only it can see, through POST /v1/usage-stats/{feature}, which takes nothing
// but a key on this list. The keys go to useagentbox.dev as they are, so
// renaming one splits its history there: add a key rather than reuse one.
const (
	FeatureAgentCreateClaude   = "agent.create.claude"
	FeatureAgentCreateCodex    = "agent.create.codex"
	FeatureAgentCreateOpenCode = "agent.create.opencode"
	FeatureAgentCreateCursor   = "agent.create.cursor"
	FeatureAgentCreateGemini   = "agent.create.gemini"
	FeatureAgentCreateCopilot  = "agent.create.copilot"
	FeatureAgentCreateByLead   = "agent.create.by_lead"
	FeatureAgentDestroy        = "agent.destroy"
	FeatureAgentRetire         = "agent.retire"
	FeatureAgentFork           = "agent.fork"
	FeatureAgentMove           = "agent.move"
	FeatureGroupFanOut         = "group.fan_out"
	FeatureGroupKeep           = "group.keep"
	FeatureAgentSnapshot       = "agent.snapshot"
	FeatureAgentRestore        = "agent.restore"
	FeatureAgentRollback       = "agent.rollback"
	FeatureAgentForkTurn       = "agent.fork.turn"
	FeatureAgentTurn           = "agent.turn"
	FeatureLeadTurnClaude      = "lead.turn.claude"
	FeatureLeadTurnCodex       = "lead.turn.codex"
	FeatureLeadTurnOpenCode    = "lead.turn.opencode"
	FeatureLeadTurnCursor      = "lead.turn.cursor"
	FeatureLeadTurnGemini      = "lead.turn.gemini"
	FeatureLeadTurnCopilot     = "lead.turn.copilot"
	FeatureAgentCreateModel    = "agent.create.model"
	FeatureAgentCreateEffort   = "agent.create.effort"
	FeatureAgentCreateContext  = "agent.create.context"
	FeatureTurnModel           = "turn.model"
	FeatureTurnEffort          = "turn.effort"
	FeatureTurnContext         = "turn.context"
	FeatureChatModel           = "chat.model.change"
	FeatureChatEffort          = "chat.effort.change"
	FeatureChatWindow          = "chat.window.change"
	FeatureChatMode            = "chat.mode.change"
	FeatureProjectAdd          = "project.add"
	FeatureNotesSave           = "notes.save"
	FeaturePullMerge           = "pr.merge"
	FeaturePullLabels          = "pr.labels"
	FeatureQuestionAnswer      = "question.answer"
	FeatureSecretSet           = "secret.set"
	FeatureImageBuild          = "image.build"
	FeatureSettingsChange      = "settings.change"

	FeatureDesktopOpen         = "desktop.open"
	FeatureTerminalOpen        = "terminal.open"
	FeatureAndroidOpen         = "android.open"
	FeatureAgentMediaView      = "media.view.agent"
	FeatureProjectMediaView    = "media.view.project"
	FeaturePullList            = "pr.list"
	FeatureMemoryView          = "memory.view"
	FeatureTokensView          = "tokens.view"
	FeatureSettingsEnvironment = "settings.view.environment"
	FeatureSettingsAccounts    = "settings.view.accounts"
	FeatureSettingsLead        = "settings.view.lead"
	FeatureSettingsAgents      = "settings.view.agents"
	FeatureSettingsGeneral     = "settings.view.general"
	FeatureSettingsModels      = "settings.view.models"
	FeatureSettingsResources   = "settings.view.resources"
	FeatureSettingsProject     = "settings.view.project"
	FeatureSettingsSearch      = "settings.search"
	FeatureChatFind            = "chat.find"   // a search inside a chat, counted once per opening of its find bar
	FeatureSearchOpen          = "search.open" // the search palette, AgentBox-wide
	FeatureMenuOpenChat        = "menu.agent.open_chat"
	FeatureMenuOpenTerminal    = "menu.agent.open_terminal"
	FeatureMenuInfo            = "menu.agent.info"
	FeatureMenuLifecycle       = "menu.agent.lifecycle"
	FeatureMenuRetire          = "menu.agent.retire"
	FeatureMenuReplay          = "menu.agent.replay"
	FeatureMenuMove            = "menu.agent.move"
	FeatureMenuCopyBranch      = "menu.agent.copy_branch"
	FeatureMenuOpenPullRequest = "menu.agent.open_pr"
	FeatureMenuDestroy         = "menu.agent.destroy"
)

// UsageStatsPending is GET /v1/usage-stats/pending: exactly what the next
// update check would send, for Settings to show. Usage and Events are the
// JSON bodies as they would be posted, "" when nothing waits.
type UsageStatsPending struct {
	// On is whether anything is counted and sent at all (Settings.UsageStats,
	// and nothing blocking the update check).
	On        bool   `json:"on"`
	UsageURL  string `json:"usageUrl"`
	Usage     string `json:"usage"`
	EventsURL string `json:"eventsUrl"`
	Events    string `json:"events"`
	// EventsWaiting is every event not sent yet, of which Events holds the
	// first report's worth.
	EventsWaiting int `json:"eventsWaiting"`
	// Health is the health events waiting, posted to EventsURL in a body
	// of their own; "" when none waits.
	Health string `json:"health"`
	// Setup is the same for the setup funnel's events.
	Setup string `json:"setup"`
}

// SetupFunnelReport is POST /v1/usage-events/setup: the steps of Setup the
// front end took on the user's machine before the daemon was up to keep
// them, the KVM check and the VM's making, handed over once it is. The
// daemon keeps them as setup events like its own, when the usage stats are
// on, and only their class of error leaves it.
type SetupFunnelReport struct {
	// Began is when the first of them began, in Unix seconds.
	Began int64             `json:"began"`
	Steps []SetupFunnelStep `json:"steps"`
}

// SetupFunnelStep is one of a SetupFunnelReport's steps.
type SetupFunnelStep struct {
	// Step is kvm_check or vm_ready.
	Step string `json:"step"`
	// Outcome is ok or failed, and for kvm_check missing or no_permission.
	Outcome string `json:"outcome"`
	// At is when it ended, in Unix seconds, and DurationS how long it took.
	At        int64 `json:"at"`
	DurationS int64 `json:"durationS"`
	// Error is a failed step's error, which the daemon only classifies.
	Error string `json:"error,omitempty"`
}

// AppFeatures are the keys the app may count through the API.
var AppFeatures = []string{
	FeatureDesktopOpen, FeatureTerminalOpen, FeatureAndroidOpen, FeatureAgentMediaView, FeatureProjectMediaView,
	FeaturePullList, FeatureMemoryView, FeatureTokensView,
	FeatureSettingsEnvironment, FeatureSettingsAccounts, FeatureSettingsLead, FeatureSettingsAgents,
	FeatureSettingsGeneral, FeatureSettingsModels, FeatureSettingsResources, FeatureSettingsProject, FeatureSettingsSearch, FeatureSearchOpen,
	FeatureChatFind, FeatureMenuOpenChat, FeatureMenuOpenTerminal, FeatureMenuInfo, FeatureMenuLifecycle, FeatureMenuRetire, FeatureMenuReplay, FeatureMenuMove,
	FeatureMenuCopyBranch, FeatureMenuOpenPullRequest, FeatureMenuDestroy,
}

// Problem reports (internal/report, internal/daemon/report.go): what a user
// sends AgentBox's developers from the app's "Report a problem" or `agentbox
// report`, and what the app sends by itself about an uncaught error once
// Settings.ErrorReports is on. The daemon assembles, redacts and sends every
// one, to useagentbox.dev, so there is one redaction for all of it.

// The kinds of report.
const (
	ReportKindProblem = "problem" // the user's own, with their message
	ReportKindError   = "error"   // an uncaught error the app sent by itself
)

// The sections a report may carry, by ID. The daemon makes the first four;
// the app adds its own.
const (
	ReportSectionSystem    = "system"     // version, OS, mode and setup state
	ReportSectionDaemonLog = "daemon-log" // the end of daemon.log
	ReportSectionVMLog     = "vm-log"     // the end of the VM supervisor's vm.log, in a VM
	ReportSectionAppLog    = "app-log"    // the end of the app's main-process log
	ReportSectionAppErrors = "app-errors" // the app's recent uncaught errors, main process and windows
	ReportSectionError     = "error"      // the one error an error report is about
)

// ReportSection is one part of a report, which the user sees in full and
// may leave out before it's sent.
type ReportSection struct {
	ID      string `json:"id"` // one of the ReportSection* IDs, or another [a-z0-9-] name
	Title   string `json:"title"`
	Content string `json:"content"`
}

// ReportDraftRequest is POST /v1/reports/draft: the sections only the client
// can collect, to be redacted alongside the daemon's.
type ReportDraftRequest struct {
	Sections []ReportSection `json:"sections"`
}

// ReportDraft is everything a report would send, already redacted: what the
// user is shown before sending it.
type ReportDraft struct {
	// Install, Version, OS and Arch go with every report, as they go with the
	// update check: the install is the same random ID.
	Install  string          `json:"install"`
	Version  string          `json:"version"`
	OS       string          `json:"os"`
	Arch     string          `json:"arch"`
	Sections []ReportSection `json:"sections"`
	// Endpoint is where the report goes.
	Endpoint string `json:"endpoint"`
}

// ReportRequest is POST /v1/reports: send a report. The daemon redacts the
// message and every section again before sending them.
type ReportRequest struct {
	Kind     string          `json:"kind"` // ReportKindProblem or ReportKindError
	Message  string          `json:"message"`
	Sections []ReportSection `json:"sections"`
}

// ReportSent is the answer to a report that was sent.
type ReportSent struct {
	ID string `json:"id"` // the server's ID for it, to quote when asking about it
}

// TerminalTail is the end of one agent's terminal, for the thumbnail in its
// row of the agent list: the tmux window read (its AI tool's when it is used
// from the terminal, else the shell), the pane's foreground command, whether
// that is something other than a shell at its prompt, and the pane's last
// few lines of text, oldest first.
type TerminalTail struct {
	Ref     string   `json:"ref"`
	Window  string   `json:"window"`
	Command string   `json:"command,omitempty"`
	Busy    bool     `json:"busy"`
	Lines   []string `json:"lines"`
}

// TerminalTails answers GET /v1/projects/{project}/terminals: one tail per
// agent asked for that could be read; an agent that isn't running is left out.
type TerminalTails struct {
	Agents []TerminalTail `json:"agents"`
}

// VMGPU is the GPU AgentBox's VM has to give agents (Settings.VMGPU).
type VMGPU struct {
	// Kind is "dxg" (WSL's /dev/dxg), "render" (a DRM render node), "host"
	// (the Linux host's GPU, which the VM gets when it next starts with
	// "GPU for agents" on, and agents nothing until then), or "" when the
	// VM has none.
	Kind string `json:"kind"`
	// Node is the device: /dev/dxg or /dev/dri/renderD128, the host's for
	// "host".
	Node string `json:"node"`
	// Reason says why the VM has none, when Kind is "", or why readying it
	// failed (VMGPUSetupFailed); and what's still to do, such as restarting
	// the VM, when Kind is "host".
	Reason string `json:"reason"`
	// Setup is how far readying the GPU has got when the VM's can be readied
	// but isn't ready, as on a Mac's krunkit VM: one of the VMGPUSetup values.
	// "" when there's nothing to ready, Kind's GPU being there or there being
	// none to have. With Kind's GPU there and "GPU for agents" on, a krunkit
	// VM building a newer driver says VMGPUSetupRunning, then
	// VMGPUSetupFailed if it failed, agents keeping the one they have.
	Setup string `json:"setup"`
}

// VMGPU.Setup's values.
const (
	// VMGPUSetupAvailable: turning "GPU for agents" on readies the GPU (on a
	// Mac, Debian's generic kernel and a Venus driver built in the VM).
	VMGPUSetupAvailable = "available"
	// VMGPUSetupRunning: it's being readied, which takes minutes.
	VMGPUSetupRunning = "running"
	// VMGPUSetupRestart: ready once the VM restarts on its new kernel.
	VMGPUSetupRestart = "restart"
	// VMGPUSetupFailed: readying it failed, Reason says why. Turning "GPU for
	// agents" off and on tries again.
	VMGPUSetupFailed = "failed"
)

// GPUReport is GET .../browser/gpu: what an agent's desktop renders on, as
// its own glxinfo and vulkaninfo see it.
type GPUReport struct {
	// Device is the GPU device in the agent (/dev/dxg, a render node), ""
	// when it has none.
	Device string `json:"device"`
	// Display says whether the desktop answered: the renderer is empty when
	// it didn't.
	Display bool `json:"display"`
	// Renderer is OpenGL's renderer string on the desktop, and Accelerated
	// whether it is a GPU's rather than Mesa's software one (llvmpipe).
	Renderer    string `json:"renderer"`
	Accelerated bool   `json:"accelerated"`
	// Vulkan are the Vulkan devices the agent sees.
	Vulkan []VulkanDevice `json:"vulkan"`
	// Error is what went wrong asking, when something did.
	Error string `json:"error,omitempty"`
}

// VulkanDevice is one Vulkan physical device: its name and type
// ("DISCRETE_GPU", "INTEGRATED_GPU", "CPU", ...).
type VulkanDevice struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// GitHubRepo is one of the repositories the default GitHub account can push
// to, as the first run lists them to clone one as the first project.
type GitHubRepo struct {
	// FullName is owner/name.
	FullName    string `json:"fullName"`
	Description string `json:"description,omitempty"`
	Private     bool   `json:"private"`
	// PushedAt is when it was last pushed to, RFC 3339; the list is newest
	// first.
	PushedAt string `json:"pushedAt,omitempty"`
	// CloneURL is its https:// URL, what CloneProjectRequest.URL takes.
	CloneURL string `json:"cloneUrl"`
	// ReadOnly is whether the account can't push to it: it has no write
	// access, or the repository is archived (Archived). It can be cloned and
	// worked in, but its agents can't push their branches there.
	ReadOnly bool `json:"readOnly,omitempty"`
	Archived bool `json:"archived,omitempty"`
}

// GitHubRepoSearch is the repositories one GitHub account can reach whose
// name or description matches a query, or its most recently pushed ones for
// no query (GET /v1/github/repos/search?account=&q=&refresh=1). The daemon
// reads every repository of the account and keeps the list, so asking again
// as someone types costs GitHub nothing. A failure to read GitHub is in
// Error, beside whatever was read before it.
type GitHubRepoSearch struct {
	// Account is the stored account they were read with, the one asked for or
	// the default, and Login who that is on GitHub, when it is known.
	Account string       `json:"account,omitempty"`
	Login   string       `json:"login,omitempty"`
	Repos   []GitHubRepo `json:"repos"`
	// Matches is how many match in all; Repos is only the first of them.
	Matches int `json:"matches"`
	// Read is how many repositories have been read, and Reading whether the
	// rest are still being read: ask again in a moment.
	Read    int  `json:"read"`
	Reading bool `json:"reading,omitempty"`
	// Truncated is whether the account has more than AgentBox reads.
	Truncated bool `json:"truncated,omitempty"`
	// SSOOrgs are the organisations GitHub said it left out until the login is
	// authorised for their single sign-on, and SSOUnnamed how many more it
	// left out whose names it doesn't tell.
	SSOOrgs    []string `json:"ssoOrgs,omitempty"`
	SSOUnnamed int      `json:"ssoUnnamed,omitempty"`
	// AccessURL is where, on GitHub, the user asks an organisation to approve
	// the app this login is from. GitHub says nothing when an organisation
	// hides its private repositories from an app, so this only says that one
	// could; absent for a token that isn't an app's.
	AccessURL string `json:"accessUrl,omitempty"`
	// FineGrained is whether the token is a fine-grained one, which reaches
	// only the repositories it was given.
	FineGrained bool         `json:"fineGrained,omitempty"`
	Error       *GitHubError `json:"error,omitempty"`
}

// DebugStats is what `agentbox debug stats` prints: the daemon's process and
// Go runtime figures, and the size of what it keeps in memory, to tell what
// grows over a long uptime. Served on the socket only, at /debug/stats.
type DebugStats struct {
	UptimeSeconds float64 `json:"uptimeSeconds"`
	CPUSeconds    float64 `json:"cpuSeconds"` // user and system, since it started
	Goroutines    int     `json:"goroutines"`
	Threads       int     `json:"threads"`
	FDs           int     `json:"fds"`
	RSS           int64   `json:"rss"`    // bytes resident
	Locked        int64   `json:"locked"` // bytes mlocked (VmLck)
	HeapAlloc     uint64  `json:"heapAlloc"`
	HeapInuse     uint64  `json:"heapInuse"`
	HeapIdle      uint64  `json:"heapIdle"`
	HeapReleased  uint64  `json:"heapReleased"`
	StackInuse    uint64  `json:"stackInuse"`
	Sys           uint64  `json:"sys"` // all the Go runtime has from the OS
	MemoryLimit   int64   `json:"memoryLimit"`
	NumGC         uint32  `json:"numGC"`
	GCCPUFraction float64 `json:"gcCPUFraction"`
	// DBOpen and DBInUse are state.db's pooled connections.
	DBOpen  int `json:"dbOpen"`
	DBInUse int `json:"dbInUse"`
	// Chats are the conversations in memory, ChatsLoaded those with their
	// transcript loaded, and ChatItems the items those hold.
	Chats            int `json:"chats"`
	ChatsLoaded      int `json:"chatsLoaded"`
	ChatItems        int `json:"chatItems"`
	Jobs             int `json:"jobs"` // jobs kept in memory
	EventSubscribers int `json:"eventSubscribers"`
}

// AccountProfile is a named set of AI account choices across every tool,
// which projects use instead of choosing each tool's accounts themselves
// (Settings → AI accounts): GET /v1/account-profiles lists them.
type AccountProfile struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Default marks the profile new projects get, which can't be removed.
	Default bool `json:"default"`
	// The accounts each tool's new agents and chat start on, "" for the
	// machine's default, as Project has them.
	ClaudeAccount    string            `json:"claudeAccount"`
	CodexAccount     string            `json:"codexAccount"`
	CursorAccount    string            `json:"cursorAccount"`
	GeminiAccount    string            `json:"geminiAccount"`
	CopilotAccount   string            `json:"copilotAccount"`
	OpenCodeAccounts map[string]string `json:"openCodeAccounts"`
	// AllowedAccounts are the accounts each tool may use, keyed as
	// Project.AllowedAccounts; a tool it doesn't list may use every account.
	AllowedAccounts map[string][]string `json:"allowedAccounts"`
	// Places is where its projects' agents may run, and go by default.
	Places ProfilePlaces `json:"places"`
	// Projects are the projects (slugs) that use it.
	Projects []string `json:"projects"`
}

// CreateAccountProfileRequest makes a profile (POST /v1/account-profiles):
// a copy of From's choices when From is set, else one that chooses nothing.
type CreateAccountProfileRequest struct {
	Name string `json:"name"`
	From int64  `json:"from,omitempty"`
}

// UpdateAccountProfileRequest changes a profile (PATCH
// /v1/account-profiles/{id}): its name, and its accounts as
// UpdateProjectRequest changes a project's. Every project using it follows.
type UpdateAccountProfileRequest struct {
	Name             *string             `json:"name,omitempty"`
	ClaudeAccount    *string             `json:"claudeAccount,omitempty"`
	CodexAccount     *string             `json:"codexAccount,omitempty"`
	CursorAccount    *string             `json:"cursorAccount,omitempty"`
	GeminiAccount    *string             `json:"geminiAccount,omitempty"`
	CopilotAccount   *string             `json:"copilotAccount,omitempty"`
	OpenCodeAccounts *map[string]string  `json:"openCodeAccounts,omitempty"`
	AllowedAccounts  map[string][]string `json:"allowedAccounts,omitempty"`
	// Places changes where its projects' agents may run.
	Places *UpdateProfilePlaces `json:"places,omitempty"`
}

// AssignAccountProfileRequest makes every project named use a profile
// (POST /v1/account-profiles/{id}/projects); the tools each overrides stay
// its own.
type AssignAccountProfileRequest struct {
	Projects []string `json:"projects"`
}
