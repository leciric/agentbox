package daemon

import (
	"context"
	"fmt"
	"net/http"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// How far the user has read each chat (state.ChatRead), experimental: with
// state.SettingChatReadMarker on, the app and the paired phone say what was on
// screen, and open a chat where the user stopped. With it off nothing is read
// or written, and there is nothing to: turning it forgets every position.

// setChatReadMarker turns the setting on or off.
func (s *Server) setChatReadMarker(ctx context.Context, on bool) error {
	was, err := s.store.Flag(ctx, state.SettingChatReadMarker)
	if err != nil || was == on {
		return err
	}
	if err := s.store.SetFlag(ctx, state.SettingChatReadMarker, on); err != nil {
		return err
	}
	// Positions from before are old news: every chat starts as read to its end.
	if err := s.store.ForgetChatReads(ctx); err != nil {
		return err
	}
	s.events.publish(api.EventSettings, struct{}{})
	return nil
}

// chatRead is how far a's chat is read, as clients are told.
func (s *Server) chatRead(ctx context.Context, a state.Agent) (api.ChatRead, error) {
	out := api.ChatRead{Agent: a.Ref(), Position: -1}
	on, err := s.store.Flag(ctx, state.SettingChatReadMarker)
	if err != nil || !on {
		return out, err
	}
	r, known, err := s.store.ChatRead(ctx, a.Project, a.Name)
	if err != nil {
		return out, err
	}
	out.On, out.Known, out.Item, out.Position, out.Epoch, out.Marked = true, known, r.Item, r.Position, r.Epoch, r.Marked
	return out, s.chat.Unread(a, &out)
}

// answerChatRead answers with how far a's chat is read, and tells the other
// clients when it moved.
func (s *Server) answerChatRead(w http.ResponseWriter, r *http.Request, a state.Agent, moved bool) error {
	read, err := s.chatRead(r.Context(), a)
	if err != nil {
		return err
	}
	if moved {
		s.events.publish(api.EventChatRead, read)
	}
	return writeJSON(w, http.StatusOK, read)
}

// getChatRead is GET …/chat/read.
func (s *Server) getChatRead(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := from(r)
		if err != nil {
			return err
		}
		return s.answerChatRead(w, r, a, false)
	}
}

// readChat is PUT …/chat/read: the user has read the chat up to an item.
func (s *Server) readChat(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var req api.ReadChatRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		a, err := from(r)
		if err != nil {
			return err
		}
		on, err := s.store.Flag(r.Context(), state.SettingChatReadMarker)
		if err != nil {
			return err
		}
		at, ok := int64(-1), req.Item == ""
		if on && !ok {
			if at, _, _, ok, err = s.chat.ItemPosition(a, req.Item); err != nil {
				return err
			}
		}
		moved := false
		// An item that is gone, cleared or rolled back meanwhile, moves nothing.
		if on && ok {
			moved, err = s.store.AdvanceChatRead(r.Context(), state.ChatRead{Project: a.Project, Agent: a.Name, Item: req.Item, Position: at, Epoch: req.Epoch})
			if err != nil {
				return err
			}
		}
		return s.answerChatRead(w, r, a, moved)
	}
}

// unreadChat is POST …/chat/unread: "Mark as unread from here".
func (s *Server) unreadChat(from agentFrom) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		var req api.UnreadChatRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		a, err := from(r)
		if err != nil {
			return err
		}
		on, err := s.store.Flag(r.Context(), state.SettingChatReadMarker)
		if err != nil {
			return err
		}
		if !on {
			return s.answerChatRead(w, r, a, false)
		}
		_, before, at, ok, err := s.chat.ItemPosition(a, req.Item)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("message %q of %s: %w", req.Item, a.Ref(), state.ErrNotFound)
		}
		err = s.store.MarkChatUnread(r.Context(), state.ChatRead{Project: a.Project, Agent: a.Name, Item: before, Position: at, Marked: req.Item})
		if err != nil {
			return err
		}
		return s.answerChatRead(w, r, a, true)
	}
}

// listChatsUnread is GET /v1/chat-reads.
func (s *Server) listChatsUnread(w http.ResponseWriter, r *http.Request) error {
	out := api.ChatsUnread{Marked: []string{}}
	on, err := s.store.Flag(r.Context(), state.SettingChatReadMarker)
	if err != nil {
		return err
	}
	if on {
		marked, err := s.store.ChatsMarkedUnread(r.Context())
		if err != nil {
			return err
		}
		for _, m := range marked {
			out.Marked = append(out.Marked, m.Project+"/"+m.Agent)
		}
	}
	return writeJSON(w, http.StatusOK, out)
}
