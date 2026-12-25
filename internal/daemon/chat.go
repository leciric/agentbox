package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/state"
)

// The chat: each agent's AI tool behind its ACP adapter, run by package chat.

// launchChat starts an ACP adapter: inside the agent, beside the daemon for a
// project's lead, which has no machine of its own, and for the Home chat on
// the user's computer when it can (launchHome).
func (s *Server) launchChat(ctx context.Context, a state.Agent, status func(string)) (*chat.Process, error) {
	// The daemon's log, so what a failing chat did is recoverable afterwards.
	m := s.manager(s.cfg.Log)
	var where placed
	if a.IsHome() {
		var proc *chat.Process
		if proc, where = s.launchHome(ctx, m, a, status); proc != nil {
			return proc, nil
		}
	}
	auth, err := m.ChatAuth(ctx, a)
	if err != nil {
		return nil, err
	}
	if !a.IsLead() {
		// A pool agent's works on while AgentBox is away (pooldetached.go).
		if proc, err := s.launchPoolChat(ctx, m, a, status); proc != nil || err != nil {
			if err != nil {
				return nil, err
			}
			proc.Notice, proc.Moved, proc.Auth = where.notice, where.moved || s.takeMovedChat(a.Ref()), auth
			return proc, nil
		}
		stderr := chat.NewTail()
		p, err := m.ChatStart(ctx, a, status, stderr)
		if err != nil {
			return nil, err
		}
		if p != nil {
			proc := chat.StartRemote(p.Stdin, p.Stdout, p, stderr)
			proc.Notice, proc.Moved, proc.Auth = where.notice, where.moved || s.takeMovedChat(a.Ref()), auth
			proc.ExitCause = func(waitErr error) string { return s.chatKilledWhy(a, waitErr) }
			return proc, nil
		}
		// The incus command stands in for Incus (tests): ChatCommand below.
	}
	launch := m.ChatCommand
	if a.IsLead() {
		launch = m.LeadChatCommand
	}
	cmd, err := launch(ctx, a, status)
	if err != nil {
		return nil, err
	}
	proc, err := chat.StartCommand(cmd)
	if err != nil {
		return nil, err
	}
	if a.IsLead() {
		// Under the lead chats' shared limit, before it starts anything.
		s.capLeadChat(a, proc, cmd.Process.Pid)
	}
	// Its AI tool runs again: a turn that dies from here on is a failure.
	s.agentBack(a.Ref())
	proc.Notice, proc.Moved, proc.Auth = where.notice, where.moved || s.takeMovedChat(a.Ref()), auth
	return proc, nil
}

// prepareChatModel writes the model a chat should start on, and the context it
// compacts at, into its AI tool's own configuration, before launchChat starts
// the adapter. Both paths the manager has — an agent's own machine, and a
// project's lead on the host — lead to a HOME of their own, so this is scoped
// per agent (see PrepareChatModel). The chat works the compact window out at
// every start, from the chat's own context window and the installation's
// (D83, D91), so a change to either reaches its next session.
func (s *Server) prepareChatModel(ctx context.Context, a state.Agent, model string, window int64) error {
	return s.manager(s.cfg.Log).PrepareChatModel(ctx, a, model, window)
}

// agentInfo describes an agent for the API, with the state of its chat.
func (s *Server) agentInfo(st agent.Status) api.Agent {
	info := toAPIAgent(st)
	s.queueInfo(&info)
	if st.State == "initializing" || st.State == state.AgentQueued {
		// Still being made: whatever its chat, outcome or memory says is
		// noise from the machine coming up, not news. It reads as starting
		// in every client until the create job is done, or as waiting for
		// the memory to boot its machine.
		info.Memory = s.admitHold(info.Ref)
		info.WaitingForImage = s.waitingOnImage(info.Ref)
		info.CreateJob = s.makingJob(info.Ref)
		return info
	}
	info.Chat = s.chat.State(info.Ref)
	info.Background = s.chat.Background(info.Ref)
	o := s.outcomeOf(context.Background(), info.Project, info.Ref)
	info.Outcome, info.OutcomeNote = o.kind, o.note
	if !o.until.IsZero() {
		until := o.until
		info.OutcomeUntil = &until
	}
	info.ChangesRequested = s.changesRequested(context.Background(), info.Project, info.Name, info.Chat)
	info.Memory = s.memoryHold(info.Ref)
	info.Reclaimed = s.reclaimedOf(info.Ref, info.State)
	info.Hold = holdOfInfo(info.Hold, info.State)
	info.Goal = s.goalOf(context.Background(), info.Project, info.Name)
	if p, ok := s.chat.Progress(info.Ref); ok {
		info.StalledSince = p.Stalled
	}
	info.Context = contextOf(s.chat.ContextFill(info.Ref))
	info.Stuck = stuckOf(st, info)
	return info
}

func (s *Server) getChat(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		// Without a limit it is the whole conversation, which is what the CLI
		// reads; the app asks for it a page at a time.
		q := r.URL.Query()
		limit := 0
		if v := q.Get("limit"); v != "" {
			if limit, err = strconv.Atoi(v); err != nil || limit < 0 {
				return fmt.Errorf("limit must be a number of messages, not %q", v)
			}
		}
		// from is the oldest item the app holds, when it reads the chat again:
		// it gets everything since, so nothing it shows goes missing. around
		// is what a search found, with limit messages on each side of it, and
		// after is the next page forward from there.
		var thread api.ChatThread
		// lean is the phone's: small pages of small items (chat.Lean), what
		// an item leaves out read with getChatItem.
		lean := q.Get("lean") == "1"
		if from := q.Get("from"); from != "" && lean {
			thread, err = s.chat.LeanReread(a, from, limit)
		} else if from != "" {
			thread, err = s.chat.Reread(a, from, limit)
		} else if around := q.Get("around"); around != "" {
			thread, err = s.chat.Around(a, around, limit)
		} else if after := q.Get("after"); after != "" {
			thread, err = s.chat.PageAfter(a, after, limit)
		} else if lean {
			thread, err = s.chat.LeanPage(a, q.Get("before"), limit)
		} else {
			thread, err = s.chat.Page(a, q.Get("before"), limit)
		}
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, thread)
	}
}

// getChatItem is GET …/chat/items/{item}: one item of a chat whole, what a
// lean page or event left out of it (ChatItem.Trimmed).
func (s *Server) getChatItem(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		it, err := s.chat.Item(a, r.PathValue("item"))
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, it)
	}
}

// chatSearchLimit is how many hits a search of one chat returns unless it
// asks for fewer or more, and the most it can ask for.
const (
	chatSearchLimit    = 500
	chatSearchLimitMax = 5000
)

// searchChat is GET …/chat/search: q, what to find; limit, how many hits at
// most; kinds, a comma-separated list of item kinds (user, aside, assistant,
// notice, error) to keep only those, an unknown one being an error.
func (s *Server) searchChat(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		q := r.URL.Query()
		limit := chatSearchLimit
		if v := q.Get("limit"); v != "" {
			if limit, err = strconv.Atoi(v); err != nil || limit <= 0 {
				return fmt.Errorf("limit must be a number of hits, not %q", v)
			}
			limit = min(limit, chatSearchLimitMax)
		}
		var kinds []string
		if v := q.Get("kinds"); v != "" {
			kinds = strings.Split(v, ",")
		}
		found, err := s.chat.Search(r.Context(), a, q.Get("q"), kinds, limit)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, found)
	}
}

func (s *Server) startChat(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		session, err := s.chat.Start(a)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, session)
	}
}

// sendChat answers with your message at once; the turn it starts follows as events.
func (s *Server) sendChat(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		var req api.ChatMessageRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		req.Author = shareAuthor(r.Context())
		if req.To != "" {
			if !a.IsLead() {
				return errors.New("to is for a project's chat: write in the agent's own chat")
			}
			item, err := s.sendToAgent(r.Context(), a, req)
			if err != nil {
				return err
			}
			return writeJSON(w, http.StatusAccepted, item)
		}
		// The agents this session of the chat makes from here count against
		// the paired AgentBox that wrote this, or no one's (sharepeers.go):
		// keyed by the session it lands in, whatever the path named.
		undo := s.heardInChat(r.Context(), a)
		// And where they run: here, or its own computer (sharemachines.go).
		if err := s.choseRunOn(r.Context(), a, req.RunOn); err != nil {
			undo()
			return err
		}
		t, err := s.tellAgentMessage(r.Context(), a, req)
		if err != nil {
			undo()
			return err
		}
		item := t.item
		if a.IsLead() {
			s.countFeature(agentFeature(a.AI, api.FeatureLeadTurnClaude, api.FeatureLeadTurnCodex, api.FeatureLeadTurnOpenCode, api.FeatureLeadTurnCursor, api.FeatureLeadTurnGemini, api.FeatureLeadTurnCopilot))
		} else {
			s.countFeature(api.FeatureAgentTurn)
		}
		return writeJSON(w, http.StatusAccepted, item)
	}
}

// editChatMessage changes the text of a message still waiting for the AI tool
// (chat.Manager.EditWaiting); 409 once the tool has it.
func (s *Server) editChatMessage(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		var req api.ChatMessageEdit
		if err := readJSON(r, &req); err != nil {
			return err
		}
		item, err := s.chat.EditWaiting(a, r.PathValue("item"), req.Text)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, item)
	}
}

// withdrawChatMessage takes back a message still waiting for the AI tool
// (chat.Manager.WithdrawWaiting); 409 once the tool has it.
func (s *Server) withdrawChatMessage(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		item, err := s.chat.WithdrawWaiting(a, r.PathValue("item"))
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, item)
	}
}

// chatImage serves a picture sent in the chat. An image never changes once
// sent, so the app may keep it as long as it likes.
func (s *Server) chatImage(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		path, err := s.chat.ImagePath(a, r.PathValue("image"))
		if err == nil {
			_, err = os.Stat(path)
		}
		if err != nil {
			http.NotFound(w, r)
			return nil
		}
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, path)
		return nil
	}
}

// chatFile serves a file sent in the chat, as bytes to save or open, never
// to render: what it holds is whatever the user sent.
func (s *Server) chatFile(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		path, err := s.chat.ImagePath(a, r.PathValue("file"))
		if err == nil {
			_, err = os.Stat(path)
		}
		if err != nil {
			http.NotFound(w, r)
			return nil
		}
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, path)
		return nil
	}
}

// chatBackgroundTask is one of a chat's background tasks with the end of its
// output, or with ?before=<offset> the piece that ends there (?limit= bytes).
func (s *Server) chatBackgroundTask(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		q := r.URL.Query()
		var before, limit int64
		if v := q.Get("before"); v != "" {
			if before, err = strconv.ParseInt(v, 10, 64); err != nil || before < 0 {
				return fmt.Errorf("before must be an offset into the output, not %q", v)
			}
		}
		if v := q.Get("limit"); v != "" {
			if limit, err = strconv.ParseInt(v, 10, 64); err != nil || limit < 0 {
				return fmt.Errorf("limit must be a number of bytes, not %q", v)
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		detail, err := s.chat.BackgroundTask(ctx, a, r.PathValue("task"), before, limit)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, detail)
	}
}

func (s *Server) cancelChat(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		session, err := s.chat.Cancel(a)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, session)
	}
}

// reloadChatTools restarts a chat's AI tool with the MCP servers it has now,
// resuming its session (chat.Manager.ReloadTools).
func (s *Server) reloadChatTools(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		session, err := s.chat.ReloadTools(a)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, session)
	}
}

// resumeChatLimit is "Resume now" on an agent paused on a usage limit.
func (s *Server) resumeChatLimit(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	if err := s.resumeLimited(a); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) answerChat(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		var req api.ChatAnswerRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		// Secrets are never a paired AgentBox's (shareNever), nor is letting
		// one go somewhere new.
		if s.chat.Approval(a, r.PathValue("item")) == approvalSecret {
			if err := refuseSharePeer(r.Context(), "answer for where a secret goes"); err != nil {
				return err
			}
		}
		item, err := s.chat.Answer(a, r.PathValue("item"), req.OptionID)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, item)
	}
}

// dismissAgentPermission answers
// POST /v1/projects/{project}/chat/agent-permissions/{item}/dismiss: the user
// settles a card of an agent's permission request in the lead's chat by hand,
// once it was dealt with somewhere the card never heard of. Only the card
// changes (chat.Manager.DismissAgentPermission).
func (s *Server) dismissAgentPermission(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		lead, err := from(r)
		if err != nil {
			return err
		}
		item, err := s.chat.DismissAgentPermission(lead, r.PathValue("item"))
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, item)
	}
}

func (s *Server) setChatOption(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		var req api.ChatOptionRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		session, err := s.chat.SetOption(r.Context(), a, r.PathValue("option"), req.Value)
		if err != nil {
			return err
		}
		s.countChatOption(session, r.PathValue("option"))
		return writeJSON(w, http.StatusOK, session)
	}
}

func (s *Server) clearChat(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		if err := s.chat.Clear(a); err != nil {
			return err
		}
		// A new chat has no cache to lose.
		if a.IsLead() {
			s.settleLeadCache(a.Ref(), true)
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}
