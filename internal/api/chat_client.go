package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// chatPath is where a chat lives. A ref with no slash, like "pawly", is a
// project's own chat, driven by its lead; "pawly/agent-01" is that agent's.
// "pawly/lead.prod" is the prod session of pawly's chat (SessionRef), whose
// routes are the project chat's with ?session=: chatDo adds it.
func chatPath(ref string) (string, error) {
	project, name, ok := strings.Cut(ref, "/")
	if project == "" {
		return "", errors.New("name a project, like pawly, or an agent, like pawly/agent-01")
	}
	// "pawly" and "pawly/lead" are both the project's chat.
	if !ok || isLeadName(name) {
		return "/v1/projects/" + url.PathEscape(project) + "/chat", nil
	}
	path, err := AgentPath(ref)
	return path + "/chat", err
}

// isLeadName is state.IsLeadName: a name a session of a project's chat runs.
func isLeadName(name string) bool {
	return name == LeadName || strings.HasPrefix(name, LeadName+".")
}

// SessionRef is the chat ref of one session of a project's chat: a ref the
// project chat's routes, and its chat events, know it by.
func SessionRef(project, session string) string {
	if session == "" || session == "main" {
		return project + "/" + LeadName
	}
	return project + "/" + LeadName + "." + session
}

// SessionOfRef is the session a project chat's ref names: "" for "pawly",
// which the daemon reads as the session most recently active, and for an
// agent's.
func SessionOfRef(ref string) string {
	_, name, ok := strings.Cut(ref, "/")
	switch {
	case !ok:
		return ""
	case name == LeadName:
		return "main"
	}
	session, _ := strings.CutPrefix(name, LeadName+".")
	if session == name {
		return ""
	}
	return session
}

// withSession adds the session ref names to a project chat's route.
func withSession(path, ref string) string {
	session := SessionOfRef(ref)
	if session == "" {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "session=" + url.QueryEscape(session)
}

// IsProjectChat reports whether a chat ref names a project rather than an agent.
func IsProjectChat(ref string) bool {
	_, name, ok := strings.Cut(ref, "/")
	return !ok || isLeadName(name)
}

func (c *Client) chatDo(ctx context.Context, method, ref, suffix string, body, out any) error {
	path, err := chatPath(ref)
	if err != nil {
		return err
	}
	return c.do(ctx, method, withSession(path+suffix, ref), body, out)
}

// LeadSessions lists the sessions of a project's chat.
func (c *Client) LeadSessions(ctx context.Context, project string) ([]LeadSession, error) {
	var out []LeadSession
	return out, c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/sessions", nil, &out)
}

// NewLeadSession opens a session of a project's chat on a topic.
func (c *Client) NewLeadSession(ctx context.Context, project, topic string) (LeadSession, error) {
	return c.OpenLeadSession(ctx, project, NewLeadSessionRequest{Topic: topic})
}

// OpenLeadSession opens a session as req says: untitled with no topic, on
// the settings of the session it names in From.
func (c *Client) OpenLeadSession(ctx context.Context, project string, req NewLeadSessionRequest) (LeadSession, error) {
	var out LeadSession
	return out, c.do(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/sessions", req, &out)
}

// RenameLeadSession changes a session's topic.
func (c *Client) RenameLeadSession(ctx context.Context, project, session, topic string) (LeadSession, error) {
	var out LeadSession
	return out, c.do(ctx, http.MethodPatch, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session), LeadSessionPatch{Topic: topic}, &out)
}

// PinLeadSession pins a session's tab before the others, or unpins it.
func (c *Client) PinLeadSession(ctx context.Context, project, session string, pinned bool) (LeadSession, error) {
	var out LeadSession
	return out, c.do(ctx, http.MethodPatch, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session), LeadSessionPatch{Pinned: &pinned}, &out)
}

// OrderLeadSessions keeps the order a chat's tabs were dragged into, and
// answers its open sessions in it.
func (c *Client) OrderLeadSessions(ctx context.Context, project string, ids []string) ([]LeadSession, error) {
	var out []LeadSession
	return out, c.do(ctx, http.MethodPut, "/v1/projects/"+url.PathEscape(project)+"/sessions/order", LeadSessionOrder{IDs: ids}, &out)
}

// LeadSessionGroups lists a chat's tab groups in their order.
func (c *Client) LeadSessionGroups(ctx context.Context, project string) ([]LeadSessionGroup, error) {
	var out []LeadSessionGroup
	return out, c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/session-groups", nil, &out)
}

// NewLeadSessionGroup makes a tab group of sessions.
func (c *Client) NewLeadSessionGroup(ctx context.Context, project string, req NewLeadSessionGroup) (LeadSessionGroup, error) {
	var out LeadSessionGroup
	return out, c.do(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/session-groups", req, &out)
}

// UpdateLeadSessionGroup renames, recolours, folds or spreads a tab group.
func (c *Client) UpdateLeadSessionGroup(ctx context.Context, project, group string, req LeadSessionGroupPatch) (LeadSessionGroup, error) {
	var out LeadSessionGroup
	return out, c.do(ctx, http.MethodPatch, "/v1/projects/"+url.PathEscape(project)+"/session-groups/"+url.PathEscape(group), req, &out)
}

// UngroupLeadSessions deletes a tab group, leaving its sessions loose tabs.
func (c *Client) UngroupLeadSessions(ctx context.Context, project, group string) error {
	return c.do(ctx, http.MethodDelete, "/v1/projects/"+url.PathEscape(project)+"/session-groups/"+url.PathEscape(group), nil, nil)
}

// OrderLeadSessionGroups keeps the order a chat's groups were dragged into,
// and answers its groups in it.
func (c *Client) OrderLeadSessionGroups(ctx context.Context, project string, ids []string) ([]LeadSessionGroup, error) {
	var out []LeadSessionGroup
	return out, c.do(ctx, http.MethodPut, "/v1/projects/"+url.PathEscape(project)+"/session-groups/order", LeadSessionGroupOrder{IDs: ids}, &out)
}

// PatchLeadSession changes a session as patch says: its topic, its pin, its
// tab group, or several at once, all or none.
func (c *Client) PatchLeadSession(ctx context.Context, project, session string, patch LeadSessionPatch) (LeadSession, error) {
	var out LeadSession
	return out, c.do(ctx, http.MethodPatch, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session), patch, &out)
}

// GroupLeadSession moves a session into a tab group, or with "" out of one.
func (c *Client) GroupLeadSession(ctx context.Context, project, session, group string) (LeadSession, error) {
	var out LeadSession
	return out, c.do(ctx, http.MethodPatch, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session), LeadSessionPatch{Group: &group}, &out)
}

// ClosedLeadSessions lists the sessions in a project chat's history.
func (c *Client) ClosedLeadSessions(ctx context.Context, project string) ([]LeadSession, error) {
	var out []LeadSession
	return out, c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/sessions?closed=true", nil, &out)
}

// CloseLeadSession moves a session to the chat's history, its conversation
// kept.
func (c *Client) CloseLeadSession(ctx context.Context, project, session string) (LeadSession, error) {
	var out LeadSession
	return out, c.do(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session)+"/close", nil, &out)
}

// ReopenLeadSession moves a session from the chat's history back among the
// open ones.
func (c *Client) ReopenLeadSession(ctx context.Context, project, session string) (LeadSession, error) {
	var out LeadSession
	return out, c.do(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session)+"/reopen", nil, &out)
}

// SeeLeadSession says a session of a project's chat is on screen now, which
// every window and the phone then show read.
func (c *Client) SeeLeadSession(ctx context.Context, project, session string) (LeadSession, error) {
	var out LeadSession
	return out, c.do(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session)+"/seen", SeeLeadSessionRequest{}, &out)
}

// SnoozeLeadSession hides a session from the tabs until until, or with the
// zero time brings it back now.
func (c *Client) SnoozeLeadSession(ctx context.Context, project, session string, until time.Time) (LeadSession, error) {
	var req LeadSessionSnooze
	if !until.IsZero() {
		req.Until = &until
	}
	var out LeadSession
	return out, c.do(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session)+"/snooze", req, &out)
}

// SessionOutput is what a session made: its agents and their pull requests.
func (c *Client) SessionOutput(ctx context.Context, project, session string) (SessionOutput, error) {
	var out SessionOutput
	return out, c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session)+"/output", nil, &out)
}

// DeleteLeadSession deletes a session with its conversation for good; its
// agents are left to no session.
func (c *Client) DeleteLeadSession(ctx context.Context, project, session string) error {
	return c.do(ctx, http.MethodDelete, "/v1/projects/"+url.PathEscape(project)+"/sessions/"+url.PathEscape(session), nil, nil)
}

// HandOverAgent moves an agent to a session of its project's chat, "" to
// none: its notices go there from now on.
func (c *Client) HandOverAgent(ctx context.Context, ref, session string) error {
	path, err := AgentPath(ref)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPut, path+"/session", AgentSessionRequest{Session: session}, nil)
}

// ProjectChat describes a project's chat, and whether it has been used yet.
func (c *Client) ProjectChat(ctx context.Context, project string) (ProjectChat, error) {
	var out ProjectChat
	return out, c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/lead", nil, &out)
}

// ResetProjectChat throws a project's chat away: its conversation, its worktree
// and its private HOME. The project's agents are untouched.
func (c *Client) ResetProjectChat(ctx context.Context, project string) error {
	return c.do(ctx, http.MethodDelete, "/v1/projects/"+url.PathEscape(project)+"/lead", nil, nil)
}

// Chat returns an agent's conversation.
func (c *Client) Chat(ctx context.Context, ref string) (ChatThread, error) {
	var out ChatThread
	return out, c.chatDo(ctx, http.MethodGet, ref, "", nil, &out)
}

// ChatPage returns a page of an agent's conversation: the items before the one
// called before (the end of the conversation when before is ""), going back
// far enough to hold limit messages, and starting where a turn does. Older
// says whether there is more before it.
func (c *Client) ChatPage(ctx context.Context, ref, before string, limit int) (ChatThread, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if before != "" {
		q.Set("before", before)
	}
	var out ChatThread
	return out, c.chatDo(ctx, http.MethodGet, ref, "?"+q.Encode(), nil, &out)
}

// ChatAround returns the part of an agent's conversation around the item id:
// n messages before it and n after, in whole turns (see ChatThread's Older
// and Newer). An id the conversation doesn't have is an empty page.
func (c *Client) ChatAround(ctx context.Context, ref, id string, n int) (ChatThread, error) {
	q := url.Values{"around": {id}, "limit": {strconv.Itoa(n)}}
	var out ChatThread
	return out, c.chatDo(ctx, http.MethodGet, ref, "?"+q.Encode(), nil, &out)
}

// ChatAfter returns the page after the item called after, going forward far
// enough to hold limit messages and ending where a turn does.
func (c *Client) ChatAfter(ctx context.Context, ref, after string, limit int) (ChatThread, error) {
	q := url.Values{"after": {after}, "limit": {strconv.Itoa(limit)}}
	var out ChatThread
	return out, c.chatDo(ctx, http.MethodGet, ref, "?"+q.Encode(), nil, &out)
}

// SearchChat finds query in a conversation (see ChatSearch), with at most
// limit hits; 0 is the daemon's default. kinds, when given, keeps only items
// of those kinds (user, aside, assistant, notice, error).
func (c *Client) SearchChat(ctx context.Context, ref, query string, kinds []string, limit int) (ChatSearch, error) {
	q := url.Values{"q": {query}}
	if len(kinds) > 0 {
		q.Set("kinds", strings.Join(kinds, ","))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out ChatSearch
	return out, c.chatDo(ctx, http.MethodGet, ref, "/search?"+q.Encode(), nil, &out)
}

// StartChat starts the agent's AI tool for its chat, unless it runs.
func (c *Client) StartChat(ctx context.Context, ref string) (ChatSession, error) {
	var out ChatSession
	return out, c.chatDo(ctx, http.MethodPost, ref, "/start", nil, &out)
}

// SendChat sends a message, with any pictures, which starts a turn; the turn
// follows as events.
func (c *Client) SendChat(ctx context.Context, ref, text string, images ...ChatImageUpload) (ChatItem, error) {
	var out ChatItem
	return out, c.chatDo(ctx, http.MethodPost, ref, "/messages", ChatMessageRequest{Text: text, Images: images}, &out)
}

// ChatRead is how far the user has read a chat.
func (c *Client) ChatRead(ctx context.Context, ref string) (ChatRead, error) {
	var out ChatRead
	return out, c.chatDo(ctx, http.MethodGet, ref, "/read", nil, &out)
}

// ReadChat says the user has read a chat up to an item.
func (c *Client) ReadChat(ctx context.Context, ref string, req ReadChatRequest) (ChatRead, error) {
	var out ChatRead
	return out, c.chatDo(ctx, http.MethodPut, ref, "/read", req, &out)
}

// UnreadChat marks a chat unread from an item on.
func (c *Client) UnreadChat(ctx context.Context, ref, item string) (ChatRead, error) {
	var out ChatRead
	return out, c.chatDo(ctx, http.MethodPost, ref, "/unread", UnreadChatRequest{Item: item}, &out)
}

// ChatsUnread lists the chats marked unread and not read since.
func (c *Client) ChatsUnread(ctx context.Context) (ChatsUnread, error) {
	var out ChatsUnread
	return out, c.do(ctx, http.MethodGet, "/v1/chat-reads", nil, &out)
}

// SendChatMessage sends a message with pictures and files.
func (c *Client) SendChatMessage(ctx context.Context, ref string, msg ChatMessageRequest) (ChatItem, error) {
	var out ChatItem
	return out, c.chatDo(ctx, http.MethodPost, ref, "/messages", msg, &out)
}

// EditChatMessage changes the text of a message still waiting for the AI tool;
// a 409 once the tool has it.
func (c *Client) EditChatMessage(ctx context.Context, ref, item, text string) (ChatItem, error) {
	var out ChatItem
	return out, c.chatDo(ctx, http.MethodPatch, ref, "/messages/"+url.PathEscape(item), ChatMessageEdit{Text: text}, &out)
}

// WithdrawChatMessage takes back a message still waiting for the AI tool; a
// 409 once the tool has it.
func (c *Client) WithdrawChatMessage(ctx context.Context, ref, item string) (ChatItem, error) {
	var out ChatItem
	return out, c.chatDo(ctx, http.MethodDelete, ref, "/messages/"+url.PathEscape(item), nil, &out)
}

func (c *Client) CancelChat(ctx context.Context, ref string) (ChatSession, error) {
	var out ChatSession
	return out, c.chatDo(ctx, http.MethodPost, ref, "/cancel", nil, &out)
}

// AnswerChat answers a permission request with one of its options; "" cancels it.
func (c *Client) AnswerChat(ctx context.Context, ref, item, option string) (ChatItem, error) {
	var out ChatItem
	return out, c.chatDo(ctx, http.MethodPost, ref, "/permissions/"+url.PathEscape(item), ChatAnswerRequest{OptionID: option}, &out)
}

// SendStatusToAgent sends a status question the side responder answered on to
// the agent itself, as a message: the answer wasn't enough.
func (c *Client) SendStatusToAgent(ctx context.Context, ref, item string) (ChatItem, error) {
	var out ChatItem
	return out, c.chatDo(ctx, http.MethodPost, ref, "/status/"+url.PathEscape(item)+"/send", nil, &out)
}

func (c *Client) SetChatOption(ctx context.Context, ref, option, value string) (ChatSession, error) {
	var out ChatSession
	return out, c.chatDo(ctx, http.MethodPut, ref, "/options/"+url.PathEscape(option), ChatOptionRequest{Value: value}, &out)
}

// ClearChat removes the conversation; the next message starts a new session.
func (c *Client) ClearChat(ctx context.Context, ref string) error {
	return c.chatDo(ctx, http.MethodDelete, ref, "", nil, nil)
}

// filesPath is where an agent's or a project's lead's worktree file listing
// lives, following the same ref rule as chatPath: "pawly" and "pawly/lead"
// both name the project's lead.
func filesPath(ref string) (string, error) {
	project, name, ok := strings.Cut(ref, "/")
	if project == "" {
		return "", errors.New("name a project, like pawly, or an agent, like pawly/agent-01")
	}
	if !ok || isLeadName(name) {
		return "/v1/projects/" + url.PathEscape(project) + "/files", nil
	}
	path, err := AgentPath(ref)
	return path + "/files", err
}

// Files lists an agent's or a project lead's worktree files, for @ mentions
// in the composer.
func (c *Client) Files(ctx context.Context, ref string) (WorktreeFiles, error) {
	var out WorktreeFiles
	path, err := filesPath(ref)
	if err != nil {
		return out, err
	}
	return out, c.do(ctx, http.MethodGet, path, nil, &out)
}

// ChatRunners lists the AI tools and Claude Code accounts a project's chat (or
// Home's, HomeProject) can switch to.
func (c *Client) ChatRunners(ctx context.Context, project string) (LeadRunners, error) {
	var out LeadRunners
	return out, c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/chat/runners", nil, &out)
}

// ChatRunnersOf lists the AI tools and accounts a chat can switch to, an
// agent's or (as ChatRunners) a project's.
func (c *Client) ChatRunnersOf(ctx context.Context, ref string) (LeadRunners, error) {
	var out LeadRunners
	return out, c.chatDo(ctx, http.MethodGet, ref, "/runners", nil, &out)
}

// SetChatRunnerOf switches a chat's AI tool or account: an agent's at once,
// between turns, a project's (as SetChatRunner) from its next message.
func (c *Client) SetChatRunnerOf(ctx context.Context, ref string, req LeadRunnerRequest) (ChatSession, error) {
	var out ChatSession
	return out, c.chatDo(ctx, http.MethodPut, ref, "/runner", req, &out)
}

// SetChatRunner chooses the AI tool and account a project's chat runs from its
// next message.
func (c *Client) SetChatRunner(ctx context.Context, project string, req LeadRunnerRequest) (ChatSession, error) {
	var out ChatSession
	return out, c.do(ctx, http.MethodPut, "/v1/projects/"+url.PathEscape(project)+"/chat/runner", req, &out)
}

// AgentRunners lists the accounts of its own AI tool an agent's chat can move
// to, in ChatRunners' shape.
func (c *Client) AgentRunners(ctx context.Context, ref string) (LeadRunners, error) {
	var out LeadRunners
	path, err := AgentPath(ref)
	if err != nil {
		return out, err
	}
	return out, c.do(ctx, http.MethodGet, path+"/chat/runners", nil, &out)
}

// SetAgentRunner moves an agent to another account of its AI tool at once,
// resuming its chat on it. Its tool can't change.
func (c *Client) SetAgentRunner(ctx context.Context, ref string, req LeadRunnerRequest) (ChatSession, error) {
	var out ChatSession
	path, err := AgentPath(ref)
	if err != nil {
		return out, err
	}
	return out, c.do(ctx, http.MethodPut, path+"/chat/runner", req, &out)
}

// ListFolder lists one folder of an agent's or a project lead's worktree, for
// the file tree; withIgnored includes what .gitignore leaves out.
func (c *Client) ListFolder(ctx context.Context, ref, dir string, withIgnored bool) (FileList, error) {
	var out FileList
	q := url.Values{"path": {dir}}
	if withIgnored {
		q.Set("ignored", "1")
	}
	return out, c.filesDo(ctx, ref, "/list?"+q.Encode(), &out)
}

// ReadFile reads one file of a worktree for the viewer. full asks for more
// than the usual cap of a large text file, base for what it was at the
// worktree's base when it changed.
func (c *Client) ReadFile(ctx context.Context, ref, file string, full, base bool) (FileContent, error) {
	var out FileContent
	q := url.Values{"path": {file}}
	if full {
		q.Set("full", "1")
	}
	if base {
		q.Set("base", "1")
	}
	return out, c.filesDo(ctx, ref, "/read?"+q.Encode(), &out)
}

// SQLite reads a database in a chat's worktree, read-only: its tables, and
// with table, up to limit of its rows from offset.
func (c *Client) SQLite(ctx context.Context, ref, file, table string, offset, limit int) (SQLiteQuery, error) {
	var out SQLiteQuery
	q := url.Values{"path": {file}, "offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}}
	if table != "" {
		q.Set("table", table)
	}
	return out, c.filesDo(ctx, ref, "/sqlite?"+q.Encode(), &out)
}

// FileStatus is what changed in a worktree since its base; fresh reads it
// again rather than from the daemon's cache.
func (c *Client) FileStatus(ctx context.Context, ref string, fresh bool) (FileStatus, error) {
	var out FileStatus
	rest := "/status"
	if fresh {
		rest += "?fresh=1"
	}
	return out, c.filesDo(ctx, ref, rest, &out)
}

func (c *Client) filesDo(ctx context.Context, ref, rest string, out any) error {
	path, err := filesPath(ref)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodGet, withSession(path+rest, ref), nil, out)
}
