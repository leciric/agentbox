package daemon

import (
	"context"
	"net/http"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Quiet leads (internal/chat/quiet.go), experimental: with
// state.SettingQuietLead on, a project's lead writes to the user with its
// message_user tool, which posts here, and the rest of its turn is folded away.

// quietLead reports whether a project's lead is to be a quiet one: the setting
// is on, and there is a binary to serve it the tool. A setting that can't be
// read is off, as it is until somebody turns it on.
func (s *Server) quietLead(state.Agent) bool {
	if s.cfg.Binary == "" {
		return false
	}
	on, err := s.store.Flag(context.Background(), state.SettingQuietLead)
	if err != nil {
		s.logf("reading %s: %v", state.SettingQuietLead, err)
	}
	return on && err == nil
}

// leadSay puts what a quiet lead writes to the user in its chat, where every
// client reads it as the lead's message. The socket says which session asked.
func (s *Server) leadSay(w http.ResponseWriter, r *http.Request) error {
	var req api.ChatSayRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	a, err := s.leadFromPath(r)
	if err != nil {
		return err
	}
	item, err := s.chat.SayToUser(a, req.Text)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, item)
}
