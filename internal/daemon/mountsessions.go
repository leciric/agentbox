package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Another Connect computer's lead sessions, as they are listed here. The
// chat's tabs (and every list of open sessions, the status events among them)
// have those of a computer that can be reached, by reach.go's rule, the same
// as its agents': a short drop takes no tab away, and a computer not heard
// from yet has none. The chat's history has those of a computer that is off,
// to read as last synced, and those closed here.
//
// Closing one here hides it on this computer only, until it is reopened here:
// the session is that computer's, and stays as it is there. So close and
// reopen are answered here rather than sent to it, and delete is refused.

// mountedSession is one of them, and where its computer stands.
type mountedSession struct {
	api.LeadSession
	reach string    // api.Reach*
	at    time.Time // when it was closed here, zero for not
}

func (s *Server) allMountedSessions(ctx context.Context, project string) []mountedSession {
	machines := s.mountMachines(ctx, project)
	if len(machines) == 0 {
		return nil
	}
	closed, err := s.store.ClosedRemoteSessions(ctx, project)
	if err != nil && ctx.Err() == nil {
		s.logf("reading the other computers' sessions closed here: %v", err)
	}
	var out []mountedSession
	for _, m := range machines {
		if !m.Synced {
			continue
		}
		l, ok := s.mountListOf(m, project)
		reach, _ := s.reachOf(ctx, connectOriginPrefix+m.ID)
		online := !s.mountWasDown(m.ID) && reach != api.ReachOffline
		var list []api.LeadSession
		if ok {
			list = slices.Clone(l.sessions)
		} else {
			list = s.syncedSessions(ctx, project, m, online)
		}
		for _, ls := range list {
			ls.Computer = m.on(online)
			out = append(out, mountedSession{LeadSession: ls, reach: reach, at: closed[ls.ID]})
		}
	}
	return out
}

// mountedSessions are the other computers' sessions among project's open
// ones.
func (s *Server) mountedSessions(ctx context.Context, project string) []api.LeadSession {
	var out []api.LeadSession
	for _, m := range s.allMountedSessions(ctx, project) {
		if m.reach == api.ReachOnline && m.at.IsZero() {
			out = append(out, m.LeadSession)
		}
	}
	return out
}

// history is m as the chat's history lists it: nothing in it waits or works,
// and it has no place among the tabs.
func (m mountedSession) history() api.LeadSession {
	ls := m.LeadSession
	ls.Chat, ls.Status, ls.NeedsYou, ls.Questions, ls.AgentsWorking, ls.Unread = api.ChatOff, api.SessionIdle, 0, 0, 0, false
	ls.Pinned, ls.Group, ls.SnoozedUntil, ls.Settled, ls.ClosedAt = false, "", nil, false, nil
	if !m.at.IsZero() {
		ls.ClosedAt = &m.at
	}
	return ls
}

// withMountedHistory serves a project's closed sessions with the other
// computers' ones that are closed here, or whose computer is off, the most
// recently closed or active first.
func (s *Server) withMountedHistory(w http.ResponseWriter, r *http.Request, next http.Handler, project string) {
	rec := httptest.NewRecorder()
	next.ServeHTTP(rec, r)
	var list []api.LeadSession
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil {
		copyRecorded(w, rec)
		return
	}
	own := len(list)
	for _, m := range s.allMountedSessions(r.Context(), project) {
		if m.reach == api.ReachOffline || !m.at.IsZero() {
			list = append(list, m.history())
		}
	}
	if len(list) == own {
		copyRecorded(w, rec)
		return
	}
	when := func(ls api.LeadSession) time.Time {
		if ls.ClosedAt != nil {
			return *ls.ClosedAt
		}
		return ls.ActiveAt
	}
	slices.SortStableFunc(list, func(a, b api.LeadSession) int { return when(b).Compare(when(a)) })
	_ = writeJSON(w, http.StatusOK, list)
}

// keepMountedSessionHere answers what is done to another computer's session
// on this one only, and reports whether rest, what follows its id in the
// route, was one of those.
func (s *Server) keepMountedSessionHere(w http.ResponseWriter, r *http.Request, project, id, rest string) bool {
	closing := r.Method == http.MethodPost && rest == "/close"
	reopening := r.Method == http.MethodPost && rest == "/reopen"
	deleting := r.Method == http.MethodDelete && rest == ""
	if !closing && !reopening && !deleting {
		return false
	}
	ctx := r.Context()
	all := s.allMountedSessions(ctx, project)
	i := slices.IndexFunc(all, func(m mountedSession) bool { return m.ID == id })
	if i < 0 {
		writeError(w, fmt.Errorf("%s has no session %s: %w", project, id, state.ErrNotFound))
		return true
	}
	m := all[i]
	if deleting {
		writeError(w, errors.New("the session is "+cmp.Or(m.Computer.Name, m.Computer.ID)+"'s: delete it there, or close it to hide it here"))
		return true
	}
	var err error
	if closing {
		m.at = cmp.Or(m.at, time.Now())
		err = s.store.CloseRemoteSession(ctx, project, id, m.at)
	} else {
		m.at = time.Time{}
		err = s.store.ReopenRemoteSession(ctx, project, id)
	}
	if err != nil {
		writeError(w, err)
		return true
	}
	s.events.publish(api.EventLeadSessions, api.LeadSessionsChange{Project: project})
	out := m.LeadSession
	if closing {
		out = m.history()
	}
	_ = writeJSON(w, http.StatusOK, out)
	return true
}
