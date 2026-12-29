package daemon

import (
	"context"
	"fmt"
	"net/http"
	"sync"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// How far the user has read each chat (state.ChatRead), experimental: with
// state.SettingChatReadMarker on, the app and the paired phone say what was on
// screen, and open a chat where the user stopped. With it off nothing is read
// or written, and there is nothing to: turning it forgets every position.

// setChatReadMarker turns the setting on or off, which forgets every position.
func (s *Server) setChatReadMarker(ctx context.Context, on bool) error {
	changed, err := s.store.SetChatReadMarker(ctx, on)
	if err != nil || !changed {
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
	return out, s.chat.Unread(a, &out, s.groupsGone(ctx))
}

// groupsGone says which groups have left the list the app draws their cards
// from (listGroups), read once, if one is asked about at all.
func (s *Server) groupsGone(ctx context.Context) func(group string) bool {
	listed := sync.OnceValue(func() map[string]bool {
		groups, err := s.store.Groups(ctx, "", recentGroups)
		if err != nil {
			s.logf("reading the groups a chat tells of: %v", err)
			return nil
		}
		out := map[string]bool{}
		for _, g := range groups {
			out[g.ID] = true
		}
		return out
	})
	return func(group string) bool {
		all := listed()
		return all != nil && !all[group]
	}
}

// answerChatRead answers with how far a's chat is read, and tells the other
// clients when it moved.
func (s *Server) answerChatRead(w http.ResponseWriter, r *http.Request, a state.Agent, moved bool) error {
	ctx := r.Context()
	if moved {
		// The others are told of it even when whoever moved it hung up.
		ctx = context.WithoutCancel(ctx)
	}
	read, err := s.chatRead(ctx, a)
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
		moved := false
		advance := func(at int64, _ string, _ int64) (err error) {
			moved, err = s.store.AdvanceChatRead(r.Context(), state.ChatRead{Project: a.Project, Agent: a.Name, Item: req.Item, Position: at, Epoch: req.Epoch})
			return err
		}
		switch {
		case !on:
		case req.Item == "":
			err = advance(-1, "", -1)
		default:
			// An item that is gone, cleared or rolled back meanwhile, moves nothing.
			_, err = s.chat.AtItem(a, req.Item, advance)
		}
		if err != nil {
			return err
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
		moved := false
		ok, err := s.chat.AtItem(a, req.Item, func(_ int64, before string, at int64) (err error) {
			moved, err = s.store.MarkChatUnread(r.Context(), state.ChatRead{Project: a.Project, Agent: a.Name, Item: before, Position: at, Marked: req.Item})
			return err
		})
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("message %q of %s: %w", req.Item, a.Ref(), state.ErrNotFound)
		}
		return s.answerChatRead(w, r, a, moved)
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
