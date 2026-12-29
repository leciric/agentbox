package api

import (
	"fmt"
	"time"
)

// Chat: a conversation with an agent's AI tool, which runs inside the agent and
// is driven over the Agent Client Protocol.

// ChatThread is an agent's conversation, as of event Seq.
type ChatThread struct {
	Agent   string      `json:"agent"`
	Seq     int64       `json:"seq"` // the last event it includes
	Session ChatSession `json:"session"`
	Items   []ChatItem  `json:"items"`
	// Older says the conversation has items before these: this is a page of
	// it (GET …/chat?limit=&before=), and the next one back starts before
	// Items[0].
	Older bool `json:"older,omitempty"`
	// Newer says the conversation has items after these: a page read around
	// an item (GET …/chat?around=&limit=) or after one (after=), which the
	// next one forward continues from Items[len-1]. The latest page has none.
	Newer bool `json:"newer,omitempty"`
}

// ChatSearch is what a search of a conversation found (GET …/chat/search?q=):
// what it shows you — your messages, the AI tool's answers, its notices —
// that holds the query, ignoring case and accents, in the conversation's
// order. A hit can be older than any page the app has read.
type ChatSearch struct {
	Query string          `json:"query"`
	Hits  []ChatSearchHit `json:"hits"`
	More  bool            `json:"more,omitempty"` // there were more hits than the limit (limit=, 500 by default)
	// Authors is whether the hits say who wrote them (ChatSearchHit.Author).
	// An older AgentBox that shares a project doesn't send it, and then a hit
	// with no author isn't known to be anybody's.
	Authors bool `json:"authors,omitempty"`
}

type ChatSearchHit struct {
	Agent string `json:"agent"` // the chat's ref
	ID    string `json:"id"`    // the item's
	Kind  string `json:"kind"`  // user, aside, assistant, notice or error
	// At is when the item was created.
	At *time.Time `json:"at,omitempty"`
	// Author is ChatItem.Author, on a message somebody sent: who wrote it when
	// it wasn't this app's own user.
	Author *Person `json:"author,omitempty"`
	// Snippet is the item's text around its first match, cut to a line,
	// with every match in it marked.
	Snippet []ChatSnippetPart `json:"snippet"`
}

type ChatSnippetPart struct {
	Text  string `json:"text"`
	Match bool   `json:"match,omitempty"`
}

// ChatSession is the state of the AI tool's session behind a conversation.
type ChatSession struct {
	State string `json:"state"` // off, starting, ready, running, waiting (for your answer) or error
	Tool  string `json:"tool"`  // claude, codex, opencode or cursor
	// NextTool is the AI tool a lead's composer chose for its next message,
	// while it differs from Tool: that message rolls the session over to it.
	NextTool string `json:"nextTool,omitempty"`
	// Account is the account a lead's chat runs its tool on: Claude Code's,
	// Codex's or Cursor's, OpenCode's as "provider: account, …". An agent's
	// is on its own record.
	Account string `json:"account,omitempty"`
	Detail  string `json:"detail,omitempty"` // what it's doing while it starts
	Error   string `json:"error,omitempty"`
	Adapter string `json:"adapter,omitempty"` // the ACP adapter and its version
	// TurnStartedAt is when the running turn started, while one runs.
	TurnStartedAt *time.Time `json:"turnStartedAt,omitempty"`
	// StalledSince is set while the running turn has shown no progress for
	// as long as the daemon's stall watch allows: nothing from the AI tool,
	// and no work on its machine while a tool call runs. It is when the turn
	// last did show some, and it clears the moment the turn shows more.
	StalledSince *time.Time `json:"stalledSince,omitempty"`
	// QuietSince is set while the running turn's AI tool has said nothing for
	// a few minutes with nothing running that explains it, since the last it
	// said. It comes before StalledSince: AgentBox may yet carry the turn on.
	QuietSince  *time.Time    `json:"quietSince,omitempty"`
	Options     []ChatOption  `json:"options"`  // settings the AI tool offers, like its model
	Commands    []ChatCommand `json:"commands"` // slash commands
	ContextUsed int64         `json:"contextUsed,omitempty"`
	ContextSize int64         `json:"contextSize,omitempty"` // tokens the context window holds
	// Limited says the last turn was cut short by the AI tool's usage limit:
	// the one failure that waiting puts right. Cleared when a turn starts.
	Limited bool `json:"limited,omitempty"`
	// LimitedUntil is when the tool said that limit resets, when it said at
	// all. Absent means it didn't, not that the limit is over.
	LimitedUntil *time.Time `json:"limitedUntil,omitempty"`
	// ResumeAt is when AgentBox carries the limited turn on by itself.
	// Absent means it won't: the setting is off, or it has waited enough
	// times already.
	ResumeAt *time.Time `json:"resumeAt,omitempty"`
	// NoImages says the AI tool's adapter doesn't take images in a prompt
	// (ACP's promptCapabilities.image), so the composer doesn't offer to
	// attach any. Until an adapter of this tool has started once there is
	// nothing to go on, and images are allowed.
	NoImages bool `json:"noImages,omitempty"`
	// Background is what the session has running in the background now,
	// outside any turn: its background commands and monitors, by
	// description (claude-agent-acp's async tasks). The session wakes by
	// itself when one finishes, so a chat with any is still working.
	Background []string `json:"background,omitempty"`
	// BackgroundTasks is that work item by item: what is running, and what
	// ended since the session's adapter started, oldest first. Each can be
	// read with its output at GET …/chat/background/{task}.
	BackgroundTasks []ChatBackgroundTask `json:"backgroundTasks,omitempty"`
	// ToolsChanged says the chat's MCP servers (the project's connectors)
	// changed since its adapter started, which reads them only then. The next
	// message restarts it first, resuming the session, unless NoResume;
	// "Reload tools" (POST …/chat/reload) does it now.
	ToolsChanged bool `json:"toolsChanged,omitempty"`
	// QuietChanged says a lead's session was started before quiet leads were
	// turned on or off (Settings.QuietLead), so it goes on as it was started.
	// The next message restarts it first, as for ToolsChanged.
	QuietChanged bool `json:"quietChanged,omitempty"`
	// NoResume says the running adapter can resume no session (neither ACP's
	// session/resume nor session/load), so reloading its tools starts a new
	// session that doesn't remember the conversation.
	NoResume bool `json:"noResume,omitempty"`
}

const (
	ChatOff      = "off"
	ChatStarting = "starting"
	ChatReady    = "ready"
	ChatRunning  = "running"
	ChatWaiting  = "waiting"
	ChatError    = "error"
)

// ChatOptionPlan is AgentBox's own boolean setting beside the permission
// mode, for a tool whose modes include plan: the chat plans, and runs on the
// mode chosen beside it once the plan is approved or Plan is turned off. The
// mode setting doesn't offer plan as a choice then.
const ChatOptionPlan = "plan"

// ChatOption is a setting of the session, like the model or the permission mode.
type ChatOption struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	Category    string             `json:"category,omitempty"` // mode, model, thought_level, or the tool's own
	Type        string             `json:"type"`               // select or boolean
	Value       string             `json:"value"`              // "true" or "false" for a boolean
	Choices     []ChatOptionChoice `json:"choices"`
	// Default is, for the permission mode, the choice the chat runs on when
	// its composer picks none, so that one is shown only when it differs. ""
	// when that isn't known.
	Default string `json:"default,omitempty"`
}

type ChatOptionChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Group       string `json:"group,omitempty"`
	Kind        string `json:"kind,omitempty"` // for modes: standard, plan, auto_review or full_access
	// Efforts are the effort levels a model takes, in Cursor's model menu
	// (Settings.CursorModelChoices), where every model has levels of its own
	// and most have none.
	Efforts []string `json:"efforts,omitempty"`
}

type ChatCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Hint        string `json:"hint,omitempty"` // what to type after it
}

// ChatItem is one entry of a conversation.
type ChatItem struct {
	ID string `json:"id"`
	// Turn is the ID of the user message whose turn this item belongs to.
	Turn string `json:"turn"`
	Kind string `json:"kind"` // user, aside, status, assistant, thought, tool, plan, permission, subagent, compaction, goal, notice or error
	Text string `json:"text,omitempty"`
	// Images, on a user message or an aside, are the pictures sent with it.
	Images []ChatImage `json:"images,omitempty"`
	// Files, on a user message or an aside, are the other files sent with it.
	Files []ChatFile `json:"files,omitempty"`
	// Delivery, on an aside, is how that message reached the AI tool; on a
	// user item, only ChatAsideStarting, while its turn waits for the tool.
	Delivery string `json:"delivery,omitempty"`
	// Woken, on a user item, marks a turn nobody prompted: the AI tool's
	// session started it by itself, because a background task or a monitor it
	// left running finished or spoke. The item's Text then names the tasks
	// that ended since the turn before, if any (a monitor speaking ends
	// none), and is not a message anybody sent.
	Woken bool `json:"woken,omitempty"`
	// Hidden marks an item the AI tool has to read but nobody wants to: the
	// prose AgentBox writes a lead when one of its agents finishes or asks,
	// and the turn that prose starts. The app leaves these out of the
	// timeline and shows the AgentEvent recorded beside them instead; the
	// lead's own answer, an ordinary assistant message, is what stays.
	Hidden bool `json:"hidden,omitempty"`
	// Quiet, on a user item, marks a turn of a quiet lead (Settings.QuietLead):
	// the user reads what the lead sent them (ToUser), and the turn's Work is
	// behind "Show work". It is settled as the turn starts, by what the lead's
	// session was started with, so changing the setting rewrites no turn.
	Quiet bool `json:"quiet,omitempty"`
	// Work marks an item of a quiet turn that is the lead at work rather than
	// talking to the user: text it wrote without sending it, a thought, a tool
	// call, its plan, a subagent and what that did. The app folds these away,
	// and no preview, unread mark, notification or search reads them.
	Work bool `json:"work,omitempty"`
	// ToUser, on an assistant message, marks one a quiet lead sent the user
	// with its message_user tool, or the last thing it wrote in a turn that
	// ended without sending any.
	ToUser bool `json:"toUser,omitempty"`
	// Lifecycle, on a notice, marks something that happened to the agent
	// itself rather than in its conversation: one of the ChatLifecycle*
	// constants. The timeline shows it as a step of its own.
	Lifecycle string `json:"lifecycle,omitempty"`
	// To, on a notice in a project's chat, is the agent the user wrote Text to
	// from its composer (ChatMessageRequest.To): the app shows it as the
	// user's message to that agent, and the lead reads it as "User told
	// agent-31: …" at the start of its next turn.
	To string `json:"to,omitempty"`
	// Author, on a message somebody sent (user, aside, or a notice with
	// To), is who sent it when it wasn't this app's own user: someone on a
	// paired AgentBox, or on the AgentBox that shares the project.
	Author *Person `json:"author,omitempty"`
	// Steer, on a message to an agent, marks one that came from a comment on
	// its pull request (Project settings → "Steer from pull request
	// comments"): who wrote it, where, and their words. Text is what the
	// agent reads, which wraps those words; Author names them too.
	Steer      *ChatSteer      `json:"steer,omitempty"`
	Streaming  bool            `json:"streaming,omitempty"` // more text is coming
	Tool       *ChatTool       `json:"tool,omitempty"`
	Plan       []ChatPlanEntry `json:"plan,omitempty"`
	Permission *ChatPermission `json:"permission,omitempty"`
	Result     *ChatTurnResult `json:"result,omitempty"` // on a user message, once its turn has ended
	// Subagent is set on a subagent's card (D86): a subagent the AI tool
	// started, running in a session of its own.
	Subagent *ChatSubagent `json:"subagent,omitempty"`
	// Compaction is set on a compaction's card (D73): the conversation being
	// saved to the project's memory and carried on in a fresh session.
	Compaction *ChatCompaction `json:"compaction,omitempty"`
	// Goal is set on a goal row (kind goal): the
	// agent's goal as it stood when it was set, checked, met, blocked or
	// cleared. Text says what happened, in AgentBox's words.
	Goal *AgentGoal `json:"goal,omitempty"`
	// Handoff, on the notice a rollback or a fork leaves, is what the fresh
	// session is told of the conversation before it: a context transfer the
	// app lets you read, not a prompt hidden from you.
	Handoff string `json:"handoff,omitempty"`
	// Trimmed says a lean page or event (?lean=1, the phone's) left part of
	// this item out: its tool's output and diffs' texts, or the end of a
	// thought, a title or a command. GET …/chat/items/{id} reads it whole.
	Trimmed bool `json:"trimmed,omitempty"`
	// CacheExpired, on the notice that also carries a Handoff, marks where a
	// chat left idle past its prompt cache's lifetime was carried on from a
	// summary: the session it had was let go, and the next message starts a
	// fresh one that reads the Handoff instead of the whole context re-sent
	// uncached. The app shows it as a small marker rather than a notice.
	CacheExpired *ChatCacheExpired `json:"cacheExpired,omitempty"`
	// ProjectMessage, on a notice, makes it a message between this project's
	// lead and another project's: the notice's Text is what was said.
	ProjectMessage *ChatProjectMessage `json:"projectMessage,omitempty"`
	// ScheduledRun, on a notice in a project's lead chat, makes it one of the
	// project's scheduled tasks arriving: the notice's Text is the task.
	ScheduledRun *ChatScheduledRun `json:"scheduledRun,omitempty"`
	// Held marks an item of a scheduled run that may end without a word
	// (Schedule.QuietIfNothing): it is stored, and goes to no client, until
	// the run turns out to be one to show. The run's turn has ScheduledRun on
	// its own user item too, which is hidden.
	Held bool `json:"held,omitempty"`
	// AgentPermission, on a notice in a project's lead chat, makes it one of
	// the project's agents asking permission in its own chat: a copy of that
	// request, kept in step with it until it is answered or given up, for the
	// user to answer from the lead on the agent's own route.
	AgentPermission *ChatAgentPermission `json:"agentPermission,omitempty"`
	// Finished, on a hidden notice in a project's lead chat, names the agents
	// (refs) whose finishing it tells the lead of. The app shows each one's
	// evidence there, its recordings, screenshots and pull request, in place
	// of the notice's prose.
	Finished []string `json:"finished,omitempty"`
	// Group, on a hidden notice in a project's lead chat, is the group of
	// agents (Group.ID) it tells of: made, or every agent finished. The app
	// shows the group there, with a way to compare them.
	Group string `json:"group,omitempty"`
	// Parent, on a message, thought or tool call a subagent made, is that
	// subagent's card. The app nests the item under the card instead of
	// showing it in the conversation itself.
	Parent string `json:"parent,omitempty"`
	// Status is set on a status question's item (kind "status"): a question
	// about how the work is going, answered by AgentBox from what it already
	// knows instead of by the agent. The item's Text is the question.
	Status    *ChatStatus `json:"status,omitempty"`
	CreatedAt time.Time   `json:"createdAt"`
	UpdatedAt time.Time   `json:"updatedAt"`
}

// ChatSayRequest is a quiet lead's message to its user (message_user, POST
// /v1/project/chat/say on the lead's own socket).
type ChatSayRequest struct {
	Text string `json:"text"`
}

// ChatStatus is a status question's answer (the side responder): the agent's
// chat cheap model reads a snapshot of what AgentBox knows of the work — the
// task, its todo list, its latest tool calls and messages, the diff and the
// pull request — and answers from that alone. Neither the question nor the
// answer ever reaches the working model, unless the user sends the question
// on to it (POST .../chat/status/{item}/send).
type ChatStatus struct {
	State  string `json:"state"`            // ChatStatusAnswering, ChatStatusAnswered, ChatStatusFailed or ChatStatusSteered
	Answer string `json:"answer,omitempty"` // once answered
	// Error says why there is no answer, when State is failed.
	Error string `json:"error,omitempty"`
	// AsOf is when the newest thing the snapshot held happened: what the
	// answer is as old as.
	AsOf *time.Time `json:"asOf,omitempty"`
	// Model is the model that answered, as the tool reported it.
	Model string `json:"model,omitempty"`
	// Asked says the user chose Ask in the composer; without it, AgentBox
	// worked out that the message was a question.
	Asked bool `json:"asked,omitempty"`
	// SentItem is the message the question became when the user sent it on
	// to the agent: an aside of the running turn, or the turn it started.
	SentItem string `json:"sentItem,omitempty"`
}

// What became of a status question.
const (
	ChatStatusAnswering = "answering" // the cheap model is reading the snapshot
	ChatStatusAnswered  = "answered"
	ChatStatusFailed    = "failed"
	// ChatStatusSteered is a message AgentBox looked at and found to be an
	// instruction: it went to the agent as an aside instead, and this item is
	// hidden.
	ChatStatusSteered = "steered"
)

// What a message sent to a chat is (ChatMessageRequest.Intent).
const (
	// ChatIntentTell is an instruction for the agent: steered into the
	// running turn, or a turn of its own. "" means the same, so every caller
	// that isn't the composer keeps doing what it did.
	ChatIntentTell = "tell"
	// ChatIntentAsk is a question about how the work is going, answered by
	// AgentBox from what it knows without interrupting the agent.
	ChatIntentAsk = "ask"
	// ChatIntentAuto is a plain send from the composer: while a turn runs,
	// AgentBox decides between the two, and an instruction when unsure.
	ChatIntentAuto = "auto"
)

// ChatCacheExpired is an idle chat carried on from a summary as its prompt
// cache ran out: compacted in its own session shortly before the cache
// expired (InPlace), or, once it had expired, carried into a fresh session
// told of the conversation by a handoff (ChatItem.Handoff).
type ChatCacheExpired struct {
	// TTLSeconds is how long its prompt cache lasted: 300 or 3600.
	TTLSeconds int64 `json:"ttlSeconds"`
	// ContextUsed is the context, in tokens, the next message would otherwise
	// have re-sent uncached.
	ContextUsed int64 `json:"contextUsed"`
	// InPlace says Claude Code compacted the session itself, with /compact,
	// while its cache was still warm: the session goes on, with no handoff.
	InPlace bool `json:"inPlace,omitempty"`
}

// ChatProjectMessage is a message one project's lead sent another's
// (message_project), or an alignment between them settled:
// shown in both projects' chats, from each one's side.
type ChatProjectMessage struct {
	// Project is the other project: who sent it, or who it went to.
	Project   string `json:"project"`
	Direction string `json:"direction"` // in or out
	Thread    string `json:"thread"`
	// Kind is message, reply or settled; for settled the notice's Text is the
	// summary the two leads agreed.
	Kind string `json:"kind"`
	// Topic is an alignment's; empty for a plain message.
	Topic        string `json:"topic,omitempty"`
	ExpectsReply bool   `json:"expectsReply,omitempty"`
	// Hop is the message's place in its thread, from 0.
	Hop int `json:"hop"`
	// Machine is the paired AgentBox the other project is on, by its
	// name, when it isn't this one (Settings → Other AgentBoxes).
	Machine string `json:"machine,omitempty"`
}

const (
	ProjectMessageIn  = "in"
	ProjectMessageOut = "out"

	ProjectMessageSent    = "message"
	ProjectMessageReply   = "reply"
	ProjectMessageSettled = "settled"
)

// An aside is a message sent while a turn was already running. It belongs to
// that turn rather than heading one of its own, and Delivery says what became
// of it.
const (
	ChatAsideWaiting  = "waiting"  // taken, not yet handed to the AI tool
	ChatAsideSent     = "sent"     // the AI tool took it into the running turn
	ChatAsideDeferred = "deferred" // it couldn't join that turn: it goes in as its own, after
	// ChatAsideQueued is a command for the AI tool (/compact, a skill): it
	// never joins a running turn, whose model would only read it, and goes in
	// as a prompt of its own once the turn ends.
	ChatAsideQueued = "queued"
	ChatAsideLost   = "lost"   // the session ended before it could be delivered
	ChatAsideHeld   = "held"   // sent while the chat compacted: it starts the fresh session's first turn
	ChatAsideWaking = "waking" // sent to a stopped agent that waits for memory: it starts the turn once its machine does
	// ChatAsideStarting is a message sent before the AI tool could take it:
	// on a user item, its turn waits for the tool's session to start; on an
	// aside, the agent's machine is still being made. It goes in once ready.
	ChatAsideStarting = "starting"
	// ChatAsideWithdrawn is a message its sender took back before the AI tool
	// had it. Its text, pictures and files are gone with it.
	ChatAsideWithdrawn = "withdrawn"
)

// ChatMessageEdit is a new text for a message that is still waiting for the AI
// tool (PATCH …/chat/messages/{item}). Its pictures and files stay as sent.
type ChatMessageEdit struct {
	Text string `json:"text"`
}

// ChatCompaction is a compaction's card (D73). While it runs, the chat is
// consolidating the conversation into the project's memory and nothing reaches
// the session: a message sent meanwhile is held, and counted here, so the card
// can say why it hasn't been answered. Its item's Text says how it ended.
type ChatCompaction struct {
	State string `json:"state"` // running, done or failed
	// Waiting is how many messages were held for the fresh session.
	Waiting int `json:"waiting,omitempty"`
	// Error, on a failed card, is what went wrong.
	Error string `json:"error,omitempty"`
}

const (
	ChatCompactionRunning = "running"
	ChatCompactionDone    = "done"
	// Failed is a compaction that couldn't save the conversation, or couldn't
	// replace the session. The chat carries on either way.
	ChatCompactionFailed = "failed"
)

// ChatSubagent is a subagent the AI tool started (D86). What it does — its
// messages and tool calls — are items whose Parent is its card.
type ChatSubagent struct {
	Name string `json:"name"`
	Task string `json:"task"` // what it was asked to do
	// State is running, completed, failed, cancelled, disconnected, or stopped
	// when its session ended before it said.
	State string `json:"state"`
}

// ChatBackgroundTask is one piece of work a session runs outside its turns:
// a command run in the background, a monitor, a subagent that outlived the
// turn that started it. It is what the AI tool's adapter reports (the
// async_task_* and subagent_* updates of claude-agent-acp and codex-acp), so
// a field the adapter doesn't give is absent.
type ChatBackgroundTask struct {
	ID string `json:"id"`
	// Kind is command, monitor, subagent, or task for anything else the
	// adapter runs (a workflow).
	Kind string `json:"kind"`
	// Title is what the AI tool called it: the command's description, the
	// subagent's name.
	Title string `json:"title"`
	// Command is the shell command, when the tool call that started it is
	// in the conversation; for a subagent, the task it was given.
	Command string `json:"command,omitempty"`
	Status  string `json:"status"` // running, done, failed, timed_out or stopped
	// ExitCode is the command's, once it ended and the adapter said.
	ExitCode  *int       `json:"exitCode,omitempty"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	// Summary is what the adapter said of how it ended, or of where it is.
	Summary string `json:"summary,omitempty"`
	// Item is the conversation's item for it: a subagent's card, which holds
	// everything it said and did, or the tool call that started a command.
	Item string `json:"item,omitempty"`
	// HasOutput says GET …/chat/background/{id} has output to give. A
	// subagent has none: its output is its card.
	HasOutput bool `json:"hasOutput,omitempty"`
}

const (
	BackgroundCommand  = "command"
	BackgroundMonitor  = "monitor"
	BackgroundSubagent = "subagent"
	BackgroundOther    = "task"

	BackgroundRunning  = "running"
	BackgroundDone     = "done"
	BackgroundFailed   = "failed"
	BackgroundTimedOut = "timed_out"
	BackgroundStopped  = "stopped"
)

// ChatBackgroundDetail is one background task with a piece of its output:
// the end of it, or with ?before=<offset> the piece that ends there.
type ChatBackgroundDetail struct {
	Task ChatBackgroundTask `json:"task"`
	// Output is bytes [OutputStart, OutputStart+len) of the task's output,
	// which is OutputSize bytes long so far. OutputStart > 0 means there is
	// more before it: ask again with before=OutputStart.
	Output      string `json:"output"`
	OutputStart int64  `json:"outputStart"`
	OutputSize  int64  `json:"outputSize"`
	// OutputError is why the output couldn't be read, when it couldn't: the
	// agent's machine is stopped, the file is gone.
	OutputError string `json:"outputError,omitempty"`
}

// ChatTool is a tool call: a command, a file read or edit, a search.
type ChatTool struct {
	CallID  string   `json:"callId"`
	Name    string   `json:"name,omitempty"` // the tool's own name, like Bash or Edit
	Title   string   `json:"title"`
	Kind    string   `json:"kind"`   // read, edit, delete, move, search, execute, think, fetch or other
	Status  string   `json:"status"` // pending, in_progress, completed, failed, or stopped when the turn ended first
	Command string   `json:"command,omitempty"`
	Paths   []string `json:"paths,omitempty"`
	// Line, when the AI tool said, is the line of Paths[0] the call read or
	// changed from, for the app to open the file there.
	Line   int        `json:"line,omitempty"`
	Output string     `json:"output,omitempty"` // the end of its output
	Diffs  []ChatDiff `json:"diffs,omitempty"`
	// Page, on a call to Hatch's publish_page or update_page, is what it was
	// asked to publish, without the HTML: what the project's artifacts are
	// read from (Artifacts), with what Hatch answered in Output.
	Page *ChatPage `json:"page,omitempty"`
	// Background is set once the call's work went on in the background,
	// where it is no longer the turn's tool time.
	Background bool `json:"background,omitempty"`
}

// ChatPage is the arguments of a call to Hatch's publish_page or
// update_page that its answer doesn't repeat.
type ChatPage struct {
	ID     string `json:"id,omitempty"`    // update_page's: the page it updates
	Title  string `json:"title,omitempty"` // publish_page's
	Public bool   `json:"public,omitempty"`
	// ExpiresInHours is how long publish_page asked the page to last: 0 for
	// Hatch's default (24 hours), -1 for ever.
	ExpiresInHours int `json:"expiresInHours,omitempty"`
}

type ChatDiff struct {
	Path      string `json:"path"`
	OldText   string `json:"oldText"`
	NewText   string `json:"newText"`
	Created   bool   `json:"created,omitempty"`   // the file didn't exist before
	Truncated bool   `json:"truncated,omitempty"` // the texts were too long to keep whole
}

type ChatPlanEntry struct {
	Content string `json:"content"`
	Status  string `json:"status"` // pending, in_progress or completed
}

// ChatPermission is the AI tool asking before it uses a tool, or AgentBox
// asking the user before it does what a lead's tool asked for (Approval).
type ChatPermission struct {
	CallID  string                 `json:"callId"` // the tool call it asks about
	Title   string                 `json:"title"`
	Options []ChatPermissionOption `json:"options"`
	Outcome string                 `json:"outcome,omitempty"` // the ID of the option chosen, or "cancelled"; empty while it waits
	// Approval is set when AgentBox asks rather than the AI tool: what it
	// is about ("skill", "project" for a lead's first message to another
	// project's, "home" for a lead asking the Home chat, "agent" for
	// destroying an agent's uncommitted work, "secret" for where a secret
	// goes, or "profile" for an account profile), with Detail saying what
	// would change and Diffs showing it.
	Approval string     `json:"approval,omitempty"`
	Detail   string     `json:"detail,omitempty"`
	Diffs    []ChatDiff `json:"diffs,omitempty"`
	// Secret is what a "secret" approval is about, which Detail also says in
	// words.
	Secret *ChatSecretApproval `json:"secret,omitempty"`
	// PlanApprove is set on a plan's approval (Claude Code's ExitPlanMode):
	// the option that approves it and runs on the permission mode chosen
	// beside Plan, bypass included.
	PlanApprove string `json:"planApprove,omitempty"`
	// AutoApproved is set when AgentBox answered by itself, the chat being on
	// bypass permissions (Settings.AutoApproveBypass): the request never
	// waited on anybody. Detail is then the command it was about, if any.
	AutoApproved bool `json:"autoApproved,omitempty"`
}

// ChatAgentPermission is an agent's permission request as its lead's chat
// shows it (ChatItem.AgentPermission).
type ChatAgentPermission struct {
	Agent string `json:"agent"` // the agent's name
	Ref   string `json:"ref"`
	Title string `json:"title,omitempty"` // the agent's title
	AI    string `json:"ai"`
	// Item is the request in the agent's chat: answered with
	// POST /v1/agents/{ref}/chat/permissions/{item}, as that chat answers it.
	Item string `json:"item"`
	// Permission is the request as it is now; its Outcome follows the
	// agent's, wherever that was answered.
	Permission ChatPermission `json:"permission"`
	// Tool is the call it asks about as the agent's chat had it, without its
	// output: the command, the paths, the diffs.
	Tool *ChatTool `json:"tool,omitempty"`
	// Dismissed says the user settled the card by hand, as cancelled, from
	// the lead's chat (POST /v1/projects/{p}/chat/agent-permissions/{item}/dismiss):
	// the request was dealt with somewhere the card never heard of.
	Dismissed bool `json:"dismissed,omitempty"`
}

// Approval options: what the user can answer a request for approval with.
const (
	ApproveOption = "approve"
	RefuseOption  = "refuse"
)

type ChatPermissionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // allow_once, allow_always, reject_once or reject_always
	// ModeKind is, for a plan's approval, the kind of permission mode the
	// option runs the plan on, like full_access (ChatOptionChoice.Kind).
	ModeKind string `json:"modeKind,omitempty"`
}

// ChatTurnResult is how a turn ended.
type ChatTurnResult struct {
	State      string    `json:"state"`                // completed, cancelled or failed
	StopReason string    `json:"stopReason,omitempty"` // the AI tool's reason, like end_turn or max_tokens
	EndedAt    time.Time `json:"endedAt"`
	// StartedAt is when the turn began, for a message that waited behind
	// another turn; unset, it began as the message was written.
	StartedAt *time.Time `json:"startedAt,omitempty"`
	// Waits is what the turn waited a minute or more for in all, the longest
	// first: the user, a silent model, a paused machine (Part…).
	Waits []TimingPart `json:"waits,omitempty"`
	// Background is what the session left running when the turn ended: its
	// background tasks and monitors, by description. A turn that ends with
	// any isn't the agent finishing; their end wakes the session again.
	Background []string `json:"background,omitempty"`
}

// TellResult is what became of a message the lead sent one of its agents:
// the item it became in the agent's chat, and what the agent's machine
// needed first.
type TellResult struct {
	ChatItem
	// Woke is "started" or "resumed" when the agent's machine wasn't
	// running and had to be, before its chat could take the message.
	Woke string `json:"woke,omitempty"`
}

// Words is what a message says, for showing it to a person: Text, except for a
// pull request comment (Steer), whose Text is what the agent reads around it.
// Those are its author's words, headed by who wrote them and where.
func (it ChatItem) Words() string {
	if it.Steer == nil {
		return it.Text
	}
	if it.Steer.Text == "" {
		return "" // withdrawn
	}
	return fmt.Sprintf("@%s on pull request #%d: %s", it.Steer.Login, it.Steer.Number, it.Steer.Text)
}

// ChatSteer is a pull request comment that steered an agent.
type ChatSteer struct {
	// Login is the GitHub account that wrote it, and UserID its number.
	Login  string `json:"login"`
	UserID int64  `json:"userId"`
	Number int    `json:"number"` // the pull request
	URL    string `json:"url"`    // the comment
	// Path and Line are where on the diff it was left, when it was.
	Path string `json:"path,omitempty"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text"` // what they wrote, without the prefix
}

type ChatMessageRequest struct {
	// ID, when set, becomes the message's ChatItem.ID: 16 to 64 lower-case hex
	// digits the sender made up. Sent again with the same ID, as a phone does
	// when it lost the connection before the answer came, the message isn't
	// sent twice: the answer is the item the chat has.
	ID     string            `json:"id,omitempty"`
	Text   string            `json:"text"`
	Images []ChatImageUpload `json:"images,omitempty"`
	Files  []ChatFileUpload  `json:"files,omitempty"`
	// Intent is ChatIntentAsk, ChatIntentTell or ChatIntentAuto; "" is tell.
	Intent string `json:"intent,omitempty"`
	// To, on a message to a project's chat, is one of the project's agents by
	// name: the message goes to that agent's chat instead, as its own chat or
	// tell_agent sends it, and the project's chat keeps it as a notice with
	// ChatItem.To that the lead reads at its next turn, starting none. The
	// answer is that notice.
	To string `json:"to,omitempty"`
	// Author is who sent it, set by the daemon for a message a paired
	// AgentBox sent (ChatItem.Author); never read from the request.
	Author *Person `json:"-"`
	// Steer is ChatItem.Steer, set by the daemon; never read from the request.
	Steer *ChatSteer `json:"-"`
	// RunOn, on a message a paired AgentBox sends a shared project's chat, is
	// where the agents that chat makes for it are to run: RunOnOwner (the
	// default) or RunOnPeer, its own computer. It lasts for the session,
	// until someone on the owner's computer writes there.
	RunOn string `json:"runOn,omitempty"`
}

// ChatImage is a picture sent with a message. Its bytes are kept in a file
// beside the conversation rather than in it, and served from
// .../chat/images/{id}.
type ChatImage struct {
	ID       string `json:"id"`
	MimeType string `json:"mimeType"` // image/png, image/jpeg, image/gif or image/webp
	Name     string `json:"name,omitempty"`
	Size     int64  `json:"size"` // bytes
}

// ChatImageUpload is a picture attached to a message being sent.
type ChatImageUpload struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"` // base64
	Name     string `json:"name,omitempty"`
}

// The limits on a message's pictures. MaxChatImageBytes is what Anthropic's
// API takes in one image, 5 MiB once it is base64, as the file it decodes to.
const (
	MaxChatImages     = 8
	MaxChatImageBytes = 5 << 20 / 4 * 3
)

// ChatFile is a file other than a picture sent with a message: a PDF, a CSV,
// a zip. Its bytes are kept beside the conversation, like a picture's, and
// served from .../chat/files/{id}; a copy is put where the AI tool can read
// it, at Path, which its prompt names.
type ChatFile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType,omitempty"`
	Size     int64  `json:"size"` // bytes
	// Path is the copy the AI tool was given: in an agent's worktree, or the
	// lead's, under .agentbox/attachments/, which git ignores.
	Path string `json:"path,omitempty"`
}

// ChatFileUpload is a file attached to a message being sent.
type ChatFileUpload struct {
	Name     string `json:"name"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data"` // base64
}

// The limits on a message's files: how many, how big each, and how big
// together. A text file up to MaxChatEmbeddedBytes also goes to an AI tool
// whose adapter takes it as an ACP resource block, so it needn't read it.
const (
	MaxChatFiles         = 10
	MaxChatFileBytes     = 25 << 20
	MaxChatFilesBytes    = 50 << 20
	MaxChatEmbeddedBytes = 64 << 10
)

// ChatAnswerRequest answers a permission request; an empty option cancels it.
type ChatAnswerRequest struct {
	OptionID string `json:"optionId"`
}

type ChatOptionRequest struct {
	Value string `json:"value"`
}

// ProjectChat is a project's own chat, driven by its lead: the one agent that
// runs on the host, with no machine of its own. A project that has never been
// chatted with has nothing on disk, and Started is false.
type ProjectChat struct {
	Project string `json:"project"`
	// Session is which of the chat's sessions this is (LeadSession.ID); ""
	// when the project has none.
	Session string `json:"session,omitempty"`
	Ref     string `json:"ref"`     // the lead's agent ref, for the chat routes
	Started bool   `json:"started"` // it has a worktree and a private HOME
	// Worktree is where the lead reads the project, standing on BaseRef with a
	// detached HEAD. Both are empty until it has started.
	Worktree string `json:"worktree,omitempty"`
	BaseRef  string `json:"baseRef,omitempty"`
	Chat     string `json:"chat"` // its session's state, as in ChatSession.State
	// Last is the chat's last message someone wrote, the user's or the
	// lead's, for a list of the leads to show; absent before the first.
	Last *ChatLine `json:"last,omitempty"`
}

// LeadSession is one of the sessions of a project's chat: a lead conversation
// of its own on one topic, with its own context and the agents it made, whose
// notices it hears. A project has as many as the user opens, or none. Notes,
// memory, skills, schedules and the agent list are shared by all of them.
type LeadSession struct {
	Project string `json:"project"`
	ID      string `json:"id"`  // for ?session= on the chat's routes
	Ref     string `json:"ref"` // its lead's agent ref, which its chat events carry
	Topic   string `json:"topic"`
	// Untitled says Topic is a placeholder: the session was opened with none,
	// and is named from its conversation once its lead's first turn ends,
	// unless renamed first. The app shows its own word for it meanwhile.
	Untitled bool `json:"untitled,omitempty"`
	// Color is its pastel's name (rose, sky, lemon, mint, lilac, peach,
	// teal, lime), which the app tints its tab and its agents with while
	// the chat has more than one session; "" for none.
	Color string `json:"color"`
	// Chat is its conversation's state, as in ProjectChat.Chat.
	Chat string `json:"chat"`
	// Agents is how many of the project's agents are this session's.
	Agents    int       `json:"agents"`
	Last      *ChatLine `json:"last,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// ActiveAt is its newest message's time, or CreatedAt: the most recently
	// active session hears what belongs to no session.
	ActiveAt time.Time `json:"activeAt"`
	// ClosedAt is when a session in the chat's history was closed: it is read,
	// reopened or continued from there, and starts no turn until reopened.
	ClosedAt *time.Time `json:"closedAt,omitempty"`
	// Status is where an open session stands, one of the Session* below:
	// what its tab, its sidebar row and the phone's bar show, and what a
	// notice is made from. "" for a closed one.
	Status string `json:"status,omitempty"`
	// NeedsYou is how many things wait on the user in it while Status is
	// SessionNeedsYou: its own permission requests, the agents' it shows,
	// and its agents' questions passed on to the user.
	NeedsYou int `json:"needsYou,omitempty"`
	// Questions is how many of NeedsYou are its agents' questions, which
	// notify on their own (EventNotification); the rest are permission
	// requests, which a notice about the session is for.
	Questions int `json:"questions,omitempty"`
	// AgentsWorking is how many of its agents are in a turn.
	AgentsWorking int `json:"agentsWorking,omitempty"`
	// SeenAt is when it was last on screen, in any window or on the phone
	// (POST …/sessions/{session}/seen); nil when it never was.
	SeenAt *time.Time `json:"seenAt,omitempty"`
	// Unread says Last is newer than SeenAt, or, for one never seen, than
	// CreatedAt: a new session isn't unread for being new.
	Unread bool `json:"unread,omitempty"`
	// Settled says a session in the history closed by itself: every pull
	// request of its agents merged or closed, none of them working, and it
	// idle for the project's SettleHours.
	Settled bool `json:"settled,omitempty"`
	// SnoozedUntil is when a snoozed session comes back among the tabs; it
	// comes back sooner when one of its agents asks something or needs a
	// permission. Absent when it isn't snoozed.
	SnoozedUntil *time.Time `json:"snoozedUntil,omitempty"`
	// Parent is the session it was forked or continued from, which the app
	// links to; absent for a session opened afresh.
	Parent *LeadSessionParent `json:"parent,omitempty"`
	// Pinned keeps its tab before the others. The open sessions come in their
	// tabs' order: pinned first, then as they were dragged, then as opened.
	Pinned bool `json:"pinned,omitempty"`
	// Group is the tab group it is in (LeadSessionGroup.ID), absent for
	// none. Pinned sessions are in none; a group's sessions come after the
	// pinned ones in the groups' order, and the loose ones after them all.
	Group string `json:"group,omitempty"`
	// Computer is the other AgentBox Connect computer the session's chat
	// runs on, in a project synced with it; absent for this computer's own.
	// Its ID here is "<id there>@<computer id>". While that computer is off
	// (Online false, past the grace period) it is listed only in the closed
	// sessions; so is one closed here, which has ClosedAt.
	Computer *OnComputer `json:"computer,omitempty"`
}

// LeadSessionGroup is one of a chat's tab groups (GET
// /v1/projects/{project}/session-groups): a button in the row above the
// chat, its sessions (LeadSession.Group) in its menu. It goes once no
// session, open or closed, is in it; one whose sessions are all closed is
// listed but has no tabs to show.
type LeadSessionGroup struct {
	Project string `json:"project"`
	ID      string `json:"id"`
	// Name is "" until the user names it.
	Name string `json:"name"`
	// Color is one of the sessions' colours (LeadSession.Color).
	Color string `json:"color"`
	// Collapsed folds its sessions into its button's menu; false spreads
	// them as tabs after it.
	Collapsed bool `json:"collapsed"`
	// Position is where it sits among the groups, from 1.
	Position int `json:"position"`
}

// NewLeadSessionGroup is POST /v1/projects/{project}/session-groups: a group
// of open, unpinned sessions, at least one, which leave any group they were
// in. Color "" picks one no other group has while one is free.
type NewLeadSessionGroup struct {
	Name     string   `json:"name,omitempty"`
	Color    string   `json:"color,omitempty"`
	Sessions []string `json:"sessions"`
}

// LeadSessionGroupPatch is PATCH /v1/projects/{project}/session-groups/{group}:
// what it leaves out stays as it is.
type LeadSessionGroupPatch struct {
	Name      *string `json:"name,omitempty"`
	Color     *string `json:"color,omitempty"`
	Collapsed *bool   `json:"collapsed,omitempty"`
}

// LeadSessionGroupOrder is PUT /v1/projects/{project}/session-groups/order:
// the chat's groups in the order their buttons were dragged into. One left
// out goes after them.
type LeadSessionGroupOrder struct {
	IDs []string `json:"ids"`
}

// Where a chat session stands (LeadSession.Status), the first that applies.
const (
	// SessionNeedsYou: a permission request or a question waits on the user.
	SessionNeedsYou = "needsYou"
	// SessionFailed: its chat stopped on an error, or its turn stalled.
	SessionFailed = "failed"
	// SessionWorking: its lead is in a turn, or starting one. Not for a
	// scheduled run that isn't in the chat (ChatItem.Held): clients tell the
	// user when a session stops working.
	SessionWorking = "working"
	// SessionIdle: none of these.
	SessionIdle = "idle"
)

// EventLeadSessionStatus carries a LeadSessionStatusChange when any open
// session's Status, NeedsYou, AgentsWorking, Unread or SeenAt changes.
const EventLeadSessionStatus = "lead.session.status"

// LeadSessionStatusChange is a project's open sessions as they are now,
// which a client puts in place of the list it holds.
type LeadSessionStatusChange struct {
	Project  string        `json:"project"`
	Sessions []LeadSession `json:"sessions"`
}

// SeeLeadSessionRequest says when the session was on screen; zero is now.
type SeeLeadSessionRequest struct {
	At *time.Time `json:"at,omitempty"`
}

// LeadSessionParent is where a session came from: the session, and for a
// fork the chat item of that session's it was cut at (Item; "" when it was
// continued from all of it). Topic is the parent's now, "" once it has been
// deleted, and Closed says it is in the chat's history.
type LeadSessionParent struct {
	Session string `json:"session"`
	Item    string `json:"item,omitempty"`
	Topic   string `json:"topic,omitempty"`
	Closed  bool   `json:"closed,omitempty"`
}

// LeadSessionFork names a point in a session's conversation to fork a new
// session from: the session, and the chat item the copy ends with.
type LeadSessionFork struct {
	Session string `json:"session"`
	Item    string `json:"item"`
}

// LeadSessionSnooze snoozes a session until Until (POST
// .../sessions/{session}/snooze), or with none brings it back now.
type LeadSessionSnooze struct {
	Until *time.Time `json:"until,omitempty"`
}

// EventSessionsSettled carries a SessionsSettled when sessions settle into
// the history by themselves, for the app's Undo.
const EventSessionsSettled = "lead.sessions.settled"

// SessionsSettled is the sessions of a project that just settled.
type SessionsSettled struct {
	Project  string        `json:"project"`
	Sessions []LeadSession `json:"sessions"`
}

// SessionOutput is what a session made (GET .../sessions/{session}/output):
// its agents, the live ones first and then those retired, each with its pull
// request.
type SessionOutput struct {
	Project string         `json:"project"`
	Session string         `json:"session"`
	Agents  []SessionAgent `json:"agents"`
}

// SessionAgent is one of a session's agents and its pull request.
type SessionAgent struct {
	Ref    string `json:"ref"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	Branch string `json:"branch"`
	// Archived says its machine is gone (ArchivedAgent): its diff can't be
	// read, its pull request still counts.
	Archived bool `json:"archived,omitempty"`
	// Working says it is busy: a turn running, a question waiting or a job
	// going.
	Working bool `json:"working,omitempty"`
	// PR is its pull request as last read, without waiting on GitHub; absent
	// when none is known.
	PR *PullRequest `json:"pr,omitempty"`
}

// EventLeadSessions carries a LeadSessionsChange when a project's sessions
// are opened, renamed or deleted, or an agent moves between them.
const EventLeadSessions = "lead.sessions"

// LeadSessionsChange names the project whose sessions changed.
type LeadSessionsChange struct {
	Project string `json:"project"`
}

// NewLeadSessionRequest opens a session on a topic, or with none: then it is
// untitled (LeadSession.Untitled) until its first turn names it.
type NewLeadSessionRequest struct {
	Topic string `json:"topic,omitempty"`
	// From is the session it is opened from, whose AI tool, model, permission
	// mode and effort it starts on; absent, the one most recently active.
	From string `json:"from,omitempty"`
	// ContinueFrom is a session, usually one in the chat's history, that the
	// new one picks up from: it is opened on that one's topic and settings,
	// under an id of its own, with a notice of where that one left off.
	ContinueFrom string `json:"continueFrom,omitempty"`
	// ForkFrom opens the session as a fork of another at one of its
	// messages: on that one's topic and settings, its conversation copied up
	// to and including the message, and its lead told what was said there.
	// The agents stay the other session's. Not with ContinueFrom.
	ForkFrom *LeadSessionFork `json:"forkFrom,omitempty"`
	// Group is a tab group (LeadSessionGroup.ID) the new session opens in.
	Group string `json:"group,omitempty"`
}

// LeadSessionPatch renames a session, pins or unpins it, or moves it into a
// tab group (Group, a LeadSessionGroup.ID) or out of one (""); what it leaves
// out stays as it is. Pinning takes it out of its group, and a pinned one
// can't join one.
type LeadSessionPatch struct {
	Topic  string  `json:"topic,omitempty"`
	Pinned *bool   `json:"pinned,omitempty"`
	Group  *string `json:"group,omitempty"`
}

// LeadSessionOrder is PUT /v1/projects/{project}/sessions/order: the chat's
// open sessions in the order their tabs were dragged into. One left out
// goes after them; pinned ones stay first.
type LeadSessionOrder struct {
	IDs []string `json:"ids"`
}

// AgentSessionRequest hands an agent to a session of its project's chat,
// whose notices it then goes to; "" leaves it to none.
type AgentSessionRequest struct {
	Session string `json:"session"`
}

// ChatLine is one message of a chat, cut to its first lines: who wrote it
// (user or assistant), what it says and when.
type ChatLine struct {
	Kind string    `json:"kind"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// ChatCache is how long a project's chat has been idle against its prompt
// cache: Claude Code keeps the conversation's prefix cached for a TTL, and the
// first message after it expires re-sends the whole context uncached. Due is
// the card the app shows once the cache is about to expire, or has, offering
// to compact the conversation first. Only a Claude Code lead has one.
type ChatCache struct {
	Project string `json:"project"`
	Session string `json:"session,omitempty"` // which session's (LeadSession.ID); "" for the Home chat
	// IdleSince is when the last turn ended, which is the last time the model
	// was called; absent when no turn has ended since the daemon started, or
	// while one runs.
	IdleSince  *time.Time `json:"idleSince,omitempty"`
	TTLSeconds int64      `json:"ttlSeconds,omitempty"` // how long the cache lasts
	TTLSource  string     `json:"ttlSource,omitempty"`  // what said so: its settings, or what Claude Code picks
	// DueAt is when the card shows, a margin before ExpiresAt: a tenth of the
	// TTL, or five minutes, whichever is smaller.
	DueAt     *time.Time `json:"dueAt,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// ContextUsed is the context the chat last reported: roughly what its
	// next message re-sends, uncached once the cache has expired.
	ContextUsed int64 `json:"contextUsed,omitempty"`
	// Due says the card is up: DueAt has passed with the chat still idle and
	// ContextUsed worth compacting, and the user hasn't chosen yet.
	Due bool `json:"due"`
}

// ChatCacheChoice is the user's answer to the card: compact first, or send
// as it is. The message is the one they wrote while it was up, if any.
// Compacting with no message only compacts.
type ChatCacheChoice struct {
	Compact bool              `json:"compact"`
	Text    string            `json:"text,omitempty"`
	Images  []ChatImageUpload `json:"images,omitempty"`
	Files   []ChatFileUpload  `json:"files,omitempty"`
}

// EventChatCache carries a ChatCache whenever its card shows or goes.
const EventChatCache = "chat.cache"

const EventChat = "chat"

// ChatRead is how far the user has read a chat (GET …/chat/read), the same in
// every window and on the phone (Settings.ChatReadMarker). What is unread is
// what a person reads after it: replies, questions and notices, not tool
// calls or thinking.
type ChatRead struct {
	Agent string `json:"agent"` // the chat's ref
	// On is false while the setting is off; the rest is then empty.
	On bool `json:"on"`
	// Known is false for a chat with no position yet, which counts as read
	// to its end.
	Known bool `json:"known"`
	// Item is the last item read, "" when nothing is, and Position where it
	// is in the conversation, -1 for nothing.
	Item     string `json:"item"`
	Position int64  `json:"position"`
	// Epoch goes up each time the position goes back. Between two of a chat's
	// ChatReads the later has the higher epoch, or in one epoch the higher
	// position.
	Epoch int64 `json:"epoch"`
	// Marked is the item "Mark as unread from here" named, until it is read:
	// the chat's unread dot is lit.
	Marked string `json:"marked,omitempty"`
	// First is the first unread item, "" when there is none, and Unread how
	// many there are, up to End, the conversation's last item then.
	First  string `json:"first,omitempty"`
	Unread int    `json:"unread"`
	End    string `json:"end,omitempty"`
}

// ReadChatRequest says the user has read a chat up to Item (PUT …/chat/read),
// "" for one with nothing to read yet. It never moves the position back, and
// moves nothing when Epoch isn't the chat's (ChatRead.Epoch).
type ReadChatRequest struct {
	Item  string `json:"item"`
	Epoch int64  `json:"epoch"`
}

// UnreadChatRequest marks a chat unread from Item on (POST …/chat/unread).
type UnreadChatRequest struct {
	Item string `json:"item"`
}

// ChatsUnread are the chats marked unread and not read since, by ref (GET
// /v1/chat-reads).
type ChatsUnread struct {
	Marked []string `json:"marked"`
}

// EventChatRead carries a ChatRead whenever how far a chat is read moves.
const EventChatRead = "chat.read"

// ChatEvent is one change to an agent's conversation. An agent's events are
// numbered one after another, so a client that misses one fetches the thread again.
type ChatEvent struct {
	Agent   string       `json:"agent"`
	Seq     int64        `json:"seq"`
	Item    *ChatItem    `json:"item,omitempty"`    // added, or replaced whole
	Append  *ChatAppend  `json:"append,omitempty"`  // text added to an item
	Session *ChatSession `json:"session,omitempty"` // the session's new state
	Cleared bool         `json:"cleared,omitempty"` // every item was removed
	// After says every item after this one was removed: the conversation was
	// rolled back to the turn it ends.
	After string `json:"after,omitempty"`
	// Checkpoint is a turn, by its user message's ID, whose checkpoint was
	// just taken: it can be rolled back to and forked from now.
	Checkpoint string `json:"checkpoint,omitempty"`
}

// ChatAppend is text added to the end of an item's text.
type ChatAppend struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// LeadRunners is what a chat's composer offers to run on: the AI tools, each
// with whether AgentBox can run it, and the Claude Code accounts the chat may
// use (GET …/chat/runners, a project's chat's or an agent's).
type LeadRunners struct {
	// Tool is the tool the chat runs, NextTool the one chosen for its next
	// message while that differs.
	Tool     string `json:"tool"`
	NextTool string `json:"nextTool,omitempty"`
	// Account is the Claude Code account the chat runs on, or would on Claude
	// Code; Chosen is the one its composer chose, "" for the project's.
	Account string       `json:"account,omitempty"`
	Chosen  string       `json:"chosen,omitempty"`
	Runners []LeadRunner `json:"runners"`
	// ToolAccounts are the accounts the chat runs on, or would, with each of
	// the other tools (codex, cursor and opencode → account; OpenCode's as
	// "provider: account, …"), and ToolChosen the ones its composer chose.
	ToolAccounts map[string]string `json:"toolAccounts,omitempty"`
	ToolChosen   map[string]string `json:"toolChosen,omitempty"`
}

// LeadRunner is one AI tool a lead can run.
type LeadRunner struct {
	Tool string `json:"tool"` // claude, codex, opencode or cursor
	Name string `json:"name"` // how to say it: "Claude Code"
	// Ready says AgentBox has a login for it; Reason says why not otherwise.
	Ready  bool   `json:"ready"`
	Reason string `json:"reason,omitempty"`
	// Installed says this machine already has it: without, the first message
	// installs it, which takes a minute.
	Installed bool `json:"installed"`
	// Missing says an agent's machine can't run it (a Codex or OpenCode its
	// base image didn't have, or the machine isn't running); Reason says why.
	// An agent's chat switches only to a tool its machine has.
	Missing bool `json:"missing,omitempty"`
	// Accounts are the accounts the chat may run the tool on: Claude Code's
	// each with its latest usage reading, Codex's too once it has one, Cursor's none.
	// OpenCode has none to choose: its accounts are the project's, one per
	// provider.
	Accounts []LeadAccount `json:"accounts,omitempty"`
}

// LeadRunnerRequest chooses a chat's AI tool and, for Claude Code, Codex and
// Cursor, its account ("" for the project's). A lead's applies from its next
// message; an agent's at once, between turns (…/agents/{project}/{agent}/chat/runner).
type LeadRunnerRequest struct {
	Tool    string `json:"tool"`
	Account string `json:"account,omitempty"`
}

// The ChatItem.Lifecycle of a notice.
const (
	// ChatLifecycleRemoved is automatic cleanup removing the agent, which
	// says why.
	ChatLifecycleRemoved = "removed"
	// ChatLifecycleRestored is the agent brought back from Past agents,
	// with where its work was found.
	ChatLifecycleRestored = "restored"
)
