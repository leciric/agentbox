package daemon

import (
	"errors"
	"net/http"

	"agentbox/internal/api"
)

// getAgentFiles lists what a project's new agents would be given of its
// gitignored files. The repository chooses some (.worktreeinclude), so the
// user can see them.
func (s *Server) getAgentFiles(w http.ResponseWriter, r *http.Request) error {
	return s.writeAgentFiles(w, r)
}

// errFilesUserOnly refuses a project's chat the switch that sends secrets off
// this computer.
var errFilesUserOnly = errors.New("only the user chooses whether a project's gitignored files leave this computer, in the project's settings or their own terminal: ask them to")

// setAgentFiles turns sending them off this computer on or off. A project's
// agents have no route to it, and its chat, whose shell reaches the daemon's
// socket as the user's own does, is refused (peer.go).
func (s *Server) setAgentFiles(w http.ResponseWriter, r *http.Request) error {
	if s.fromLead(r.Context()) {
		return errFilesUserOnly
	}
	project := r.PathValue("project")
	if _, err := s.store.Project(r.Context(), project); err != nil {
		return err
	}
	var req api.AgentFilesRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := s.store.SetProjectSendFiles(r.Context(), project, req.Send); err != nil {
		return err
	}
	return s.writeAgentFiles(w, r)
}

func (s *Server) writeAgentFiles(w http.ResponseWriter, r *http.Request) error {
	in, kept, err := s.manager(nil).AgentFiles(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	out := api.AgentFiles{HasFile: in.HasFile, Files: []api.AgentFile{}, Skipped: []api.SkippedFile{}, Send: kept.Send}
	for _, f := range in.Files {
		out.Files = append(out.Files, api.AgentFile(f))
	}
	for _, f := range in.Skipped {
		out.Skipped = append(out.Skipped, api.SkippedFile(f))
	}
	return writeJSON(w, http.StatusOK, out)
}
