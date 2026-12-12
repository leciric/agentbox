package daemon

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
)

// The AI tools AgentBox signs in with and runs the project's chat with live in
// its own machine: the VM, or the WSL distro on Windows, never the user's own
// system. Each installs itself the first time a sign-in or a chat needs it
// (agent.InstallLeadTool: Claude Code's own installer, npm for the others,
// Cursor's SDK), which on a fresh install is a silent wait of minutes. These
// endpoints let the app show which are missing and install one when the user
// asks, as a job whose log it follows, before going on to the sign-in.

// toolInstaller installs AI tools and says whether one is there. The daemon's
// is the Manager's; tests stand in a fake, which must not download anything.
type toolInstaller interface {
	Installed(ctx context.Context, tool string) bool
	Install(ctx context.Context, tool string, status func(string)) error
}

// managerTools is the real toolInstaller.
type managerTools struct{ m *agent.Manager }

func (t managerTools) Installed(ctx context.Context, tool string) bool {
	return t.m.LeadToolInstalled(ctx, tool)
}

func (t managerTools) Install(ctx context.Context, tool string, status func(string)) error {
	return t.m.InstallLeadTool(ctx, tool, status)
}

func (s *Server) tools() toolInstaller {
	s.mu.Lock()
	fake := s.toolInstallerFor
	s.mu.Unlock()
	if fake != nil {
		return fake
	}
	return managerTools{s.manager(nil)}
}

// toolInstalls answers GET /v1/tools/installs: each AI tool, in the order the
// composer offers them, whether it's installed, and the install under way.
func (s *Server) toolInstalls(w http.ResponseWriter, r *http.Request) error {
	tools := s.tools()
	out := api.ToolInstalls{Tools: make([]api.ToolInstall, 0, len(agent.LeadTools))}
	for _, tool := range agent.LeadTools {
		row := api.ToolInstall{Tool: tool, Name: agent.ChatAdapters[tool].Tool, Job: s.runningToolInstall(tool)}
		// A tool half-written by a running install isn't installed yet.
		row.Installed = row.Job == "" && tools.Installed(r.Context(), tool)
		out.Tools = append(out.Tools, row)
	}
	return writeJSON(w, http.StatusOK, out)
}

// installTool answers POST /v1/tools/{tool}/install: a job installing the
// tool, or the one already doing it, so two clicks (or the app and the CLI)
// never run two installers into one directory.
func (s *Server) installTool(w http.ResponseWriter, r *http.Request) error {
	tool := r.PathValue("tool")
	if !slices.Contains(agent.LeadTools, tool) {
		return fmt.Errorf("AgentBox can't install %q: use %s", tool, strings.Join(agent.LeadTools, ", "))
	}
	tools := s.tools() // before taking mu, which s.tools takes too
	s.mu.Lock()
	defer s.mu.Unlock()
	if id := s.toolInstallJobs[tool]; id != "" {
		if j, ok := s.jobs.get(id); ok && !j.snapshot().Done() {
			return writeJSON(w, http.StatusAccepted, j.snapshot())
		}
	}
	name := agent.ChatAdapters[tool].Tool
	j, err := s.launchJob("tool-install", tool, func(ctx context.Context, log io.Writer) (any, error) {
		began := time.Now()
		status := func(line string) { _, _ = fmt.Fprintf(log, "==> %s\n", line) }
		status("Installing " + name + " in AgentBox's machine")
		if err := tools.Install(ctx, tool, status); err != nil {
			return nil, err
		}
		status(fmt.Sprintf("%s is installed (%s)", name, time.Since(began).Round(time.Second)))
		return map[string]string{"tool": tool}, nil
	})
	if err != nil {
		return err
	}
	if s.toolInstallJobs == nil {
		s.toolInstallJobs = map[string]string{}
	}
	s.toolInstallJobs[tool] = j.ID
	return writeJSON(w, http.StatusAccepted, j)
}

// runningToolInstall is the job installing tool, while one runs.
func (s *Server) runningToolInstall(tool string) string {
	s.mu.Lock()
	id := s.toolInstallJobs[tool]
	s.mu.Unlock()
	if id == "" || s.jobs == nil {
		return ""
	}
	if j, ok := s.jobs.get(id); ok && !j.snapshot().Done() {
		return id
	}
	return ""
}
