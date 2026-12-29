package api

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// The replay API: an agent's run to watch again, moment by moment, read out
// of what is already kept of it (internal/timeline/replay.go). A long run is
// thousands of moments, so it comes in two parts. Replay is the index: when
// each moment was and what kind of thing it is, the marks to jump to, the
// files as they changed and the pictures, small enough to draw the whole
// scrubber from at once. What was said, run and printed comes a page of
// moments at a time (ReplayPage), as the playhead gets there.

// Replay is a run's index. Every time in it is in milliseconds from Start.
type Replay struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	// Working is true while a turn is still running: there is more to come.
	Working bool `json:"working,omitempty"`
	// Times and Kinds have an entry for each moment, in order: when it began,
	// and one of the TimelineKind* or ReplayKind* constants.
	Times []int64  `json:"times"`
	Kinds []string `json:"kinds"`
	// PageSize is how many moments a page has, and Pages what tells each
	// page's contents apart: a page whose entry hasn't changed needn't be
	// read again.
	PageSize int      `json:"pageSize"`
	Pages    []string `json:"pages"`
	// Marks are what there is to jump to, in order of time.
	Marks []ReplayMark `json:"marks"`
	// Files are the paths the run changed, and Changes how each one's count
	// moved, in order of time: a file's state at a moment is its last change
	// by then.
	Files   []string       `json:"files"`
	Changes []ReplayChange `json:"changes"`
	// Media are its screenshots and recordings, oldest first.
	Media []MediaItem `json:"media"`
}

// ReplayMark is a point of a run worth jumping to.
type ReplayMark struct {
	// Kind is one of the ReplayMark* constants.
	Kind string `json:"kind"`
	At   int64  `json:"at"`
	// Title is its first line in the run's own words: the message, the
	// commit's subject, the command. Text is the whole of a question or an
	// answer, which no moment of the chat holds.
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
	// Ref is a commit's hash, or a pull request's number.
	Ref string `json:"ref,omitempty"`
	URL string `json:"url,omitempty"`
}

const (
	ReplayMarkTurn     = "turn"     // a message it was sent
	ReplayMarkCommit   = "commit"   // a commit it made
	ReplayMarkFailed   = "failed"   // a command that failed
	ReplayMarkQuestion = "question" // it asked something
	ReplayMarkAnswer   = "answer"   // and was answered
	ReplayMarkPR       = "pr"       // its pull request was opened
)

// ReplayChange is what a file's count was from a moment on.
type ReplayChange struct {
	At      int64 `json:"at"`
	File    int   `json:"file"` // its place in Replay.Files
	Added   int   `json:"added,omitempty"`
	Removed int   `json:"removed,omitempty"`
	// Gone is true when what the run had changed in it was put back.
	Gone bool `json:"gone,omitempty"`
}

// The kinds of moment besides the timeline's own.
const (
	ReplayKindMessage  = "message"  // the agent speaking
	ReplayKindQuestion = "question" // its AI tool asking permission
)

// ReplayPage is one page of a run's moments, whole.
type ReplayPage struct {
	Page    int            `json:"page"`
	Moments []ReplayMoment `json:"moments"`
}

// ReplayMoment is what happened at one moment: a message, or a tool call.
type ReplayMoment struct {
	// Item is the chat item it is, for opening the chat there.
	Item string `json:"item"`
	Kind string `json:"kind"`
	// Text is a message's words, a plan, or what a subagent was asked.
	Text string `json:"text,omitempty"`
	// Command is what it ran, or what the tool calls itself, and Output the
	// end of what that printed.
	Command string `json:"command,omitempty"`
	Output  string `json:"output,omitempty"`
	// Paths are the files it read or changed, and Lines the first lines of
	// its edits, marked + and -, under "--- " and the file's path.
	Paths []string `json:"paths,omitempty"`
	Lines []string `json:"lines,omitempty"`
	// Status is failed, passed for tests, running, or empty.
	Status string `json:"status,omitempty"`
	// Took is how long it ran, in milliseconds.
	Took int64 `json:"took,omitempty"`
	// Subagent is true for a call one of its subagents made.
	Subagent bool `json:"subagent,omitempty"`
}

// AgentReplay is the index of the agent ref's run (a live agent or a past one).
func (c *Client) AgentReplay(ctx context.Context, ref string) (Replay, error) {
	var out Replay
	return out, c.agentDo(ctx, http.MethodGet, ref, "/replay", nil, &out)
}

// AgentReplayPage is a page of its moments, from 0.
func (c *Client) AgentReplayPage(ctx context.Context, ref string, page int) (ReplayPage, error) {
	var out ReplayPage
	return out, c.agentDo(ctx, http.MethodGet, ref, fmt.Sprintf("/replay/moments?page=%d", page), nil, &out)
}

// AgentShareReplay is the agent ref's run as one self-contained HTML page
// that plays it, redacted as AgentShare's is.
func (c *Client) AgentShareReplay(ctx context.Context, ref string) (string, error) {
	var out string
	return out, c.agentDo(ctx, http.MethodGet, ref, "/share?replay=1", nil, &out)
}
