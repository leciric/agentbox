package daemon

import (
	"context"
	"net/http"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// The user's global instructions: one text, written in Settings or with
// `agentbox instructions set`, folded into the brief of every agent and every
// project's chat, in every project (package brief).

func (s *Server) getInstructions(w http.ResponseWriter, r *http.Request) error {
	out, err := s.instructions(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// setInstructions replaces them, and rewrites every brief that already exists
// the way a change to a project's notes does (notesChanged), for every
// project, in the background: running agents and chats read the new text at
// their next start, and new ones are made with it.
func (s *Server) setInstructions(w http.ResponseWriter, r *http.Request) error {
	var req api.InstructionsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := s.store.SetGlobalInstructions(r.Context(), req.Text); err != nil {
		return err
	}
	s.rewriteEveryBrief()
	out, err := s.instructions(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) instructions(ctx context.Context) (api.Instructions, error) {
	text, at, err := s.store.GlobalInstructions(ctx)
	if err != nil {
		return api.Instructions{}, err
	}
	return api.Instructions{Text: text, UpdatedAt: at, Limit: state.MaxGlobalInstructions}, nil
}

// rewriteEveryBrief rewrites the briefs of every project's agents and chats,
// aside: a machine that won't take the file costs a line in the log, not the
// save, and Start writes the brief again when a stopped one comes back up.
// One pass at a time: each brief is rendered from the text as it is then, so
// two passes side by side could leave an agent with the older save's, written
// last by the pass that started first.
func (s *Server) rewriteEveryBrief() {
	s.briefRewrites.Go(func() {
		s.everyBrief.Lock()
		defer s.everyBrief.Unlock()
		ctx := context.Background()
		projects, err := s.store.Projects(ctx)
		if err != nil {
			s.logf("rewriting briefs after a change to the global instructions: %v", err)
			return
		}
		m := s.manager(s.cfg.Log)
		for _, p := range projects {
			if err := m.RewriteBriefs(ctx, p.Name); err != nil {
				s.logf("rewriting %s's briefs after a change to the global instructions: %v", p.Name, err)
			}
		}
	})
}
