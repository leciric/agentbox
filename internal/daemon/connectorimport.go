package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/connectors"
	"agentbox/internal/hostos"
	"agentbox/internal/state"
)

// Importing the MCP servers the user's own AI tools have as connectors
// (connectors/found.go). A scan reads the tools' configurations in the user's
// home, the same homes their skills are looked for in; an import scans again
// and adds what was picked, so a header's value goes from the tool's file
// into a secret without passing through the app.

// probeTimeout bounds asking a server whether it wants a sign-in.
const probeTimeout = 10 * time.Second

func (s *Server) scanConnectors(w http.ResponseWriter, r *http.Request) error {
	var req api.ScanConnectorsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	found, unreadable, err := s.connectorCandidates(r.Context(), req.Project)
	if err != nil {
		return err
	}
	out := api.ConnectorScan{Candidates: make([]api.ConnectorCandidate, 0, len(found)), Unreadable: []api.ConnectorUnreadable{}}
	for _, c := range found {
		out.Candidates = append(out.Candidates, c.ConnectorCandidate)
	}
	for _, u := range unreadable {
		out.Unreadable = append(out.Unreadable, api.ConnectorUnreadable{Tool: u.Tool, Path: u.Path, Error: u.Err.Error()})
	}
	return writeJSON(w, http.StatusOK, out)
}

// connectorCandidates is what the user's AI tools have, as it would be
// imported into project ("" for AgentBox-wide).
func (s *Server) connectorCandidates(ctx context.Context, project string) ([]connectors.Candidate, []connectors.Unreadable, error) {
	var have []state.Connector
	var err error
	if project == "" {
		have, err = s.store.Connectors(ctx, "", "")
	} else {
		if _, err = s.store.Project(ctx, project); err != nil {
			return nil, nil, err
		}
		have, err = s.store.ProjectConnectors(ctx, project)
	}
	if err != nil {
		return nil, nil, err
	}
	seen := make([]api.Connector, 0, len(have))
	for _, c := range have {
		conn := api.Connector{Name: c.Name, URL: c.URL}
		if c.Command != nil {
			// The AI tools' files have whole paths, where the user may have typed ~.
			command := c.Command.Command
			if rest, ok := strings.CutPrefix(command, "~/"); ok {
				home := hostos.Home()
				if home == "" {
					home, _ = os.UserHomeDir()
				}
				command = filepath.Join(home, rest)
			}
			conn.Command = &api.ConnectorCommand{Command: command, Args: c.Command.Args}
		}
		seen = append(seen, conn)
	}
	found, unreadable := connectors.FindServers(s.skillHomesFor())
	return connectors.Candidates(found, seen, s.connectors.OAuth.CheckURL, s.commandsRefused() == nil), unreadable, nil
}

func (s *Server) importConnectors(w http.ResponseWriter, r *http.Request) error {
	var req api.ImportConnectorsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if len(req.Servers) == 0 {
		return errors.New("pick a server to import")
	}
	ctx := r.Context()
	found, _, err := s.connectorCandidates(ctx, req.Project)
	if err != nil {
		return err
	}
	byURL := map[string]connectors.Candidate{}
	for _, c := range found {
		if c.URL != "" {
			byURL[c.URL] = c
		} else {
			byURL[c.Key] = c
		}
	}
	out := api.ImportConnectorsResult{Added: []api.Connector{}, Failed: []api.ImportConnectorFailure{}}
	fail := func(srv api.ImportConnector, name string, err error) {
		out.Failed = append(out.Failed, api.ImportConnectorFailure{URL: srv.URL, Key: srv.Key, Name: name, Error: err.Error()})
	}

	// A server with no header to send is asked whether it wants a sign-in,
	// all of them at once: one that doesn't answer shouldn't hold up the rest.
	auth := make([]string, len(req.Servers))
	var probes sync.WaitGroup
	for i, srv := range req.Servers {
		if c, ok := byURL[srv.URL]; ok && c.URL != "" && c.Header == "" && c.Problem == "" && c.Existing == "" {
			probes.Go(func() {
				ctx, cancel := context.WithTimeout(ctx, probeTimeout)
				defer cancel()
				auth[i] = s.connectors.OAuth.AuthOf(ctx, c.URL)
			})
		}
	}
	probes.Wait()

	secretsSet := false
	var added []string
	for i, srv := range req.Servers {
		c, ok := byURL[cmp.Or(srv.URL, srv.Key)]
		if !ok {
			fail(srv, srv.Name, errors.New("none of your AI tools has this server any more: scan again"))
			continue
		}
		name := cmp.Or(strings.TrimSpace(srv.Name), c.Name)
		set := api.SetConnectorRequest{URL: c.URL, Auth: auth[i]}
		switch {
		case c.Problem != "":
			fail(srv, name, fmt.Errorf("%s can't be a connector: %s", cmp.Or(c.URL, c.Command), problemText(c.Problem)))
			continue
		case c.Existing != "":
			fail(srv, name, fmt.Errorf("it is a connector already, %s", c.Existing))
			continue
		}
		if err := s.connectorNameFree(ctx, req.Project, name); err != nil {
			fail(srv, name, err)
			continue
		}
		scope := req.Project
		if c.URL == "" {
			// AgentBox-wide whatever is imported into: off, until the user
			// approves it on their computer and turns it on for a project.
			if scope = ""; req.Project != "" {
				if err := s.connectorNameFree(ctx, "", name); err != nil {
					fail(srv, name, err)
					continue
				}
			}
			command, err := importCommand(c, srv.Values)
			if err != nil {
				fail(srv, name, err)
				continue
			}
			set = api.SetConnectorRequest{Command: command}
		}
		if c.Header != "" {
			secret, stored, err := s.importSecret(ctx, req.Project, c, srv.Value)
			if err != nil {
				fail(srv, name, err)
				continue
			}
			secretsSet = secretsSet || (stored && req.Project != "")
			set = api.SetConnectorRequest{URL: c.URL, Auth: api.ConnectorSecret, Secret: secret, Header: c.Header, Scheme: c.Scheme}
		}
		conn, err := s.connectors.Set(ctx, scope, "", name, set)
		if err != nil {
			fail(srv, name, err)
			continue
		}
		info, err := s.connectorInfo(ctx, conn)
		if err != nil {
			return err
		}
		out.Added = append(out.Added, info)
		added = append(added, conn.Name)
	}
	if secretsSet {
		if err := s.deliver(ctx, req.Project, ""); err != nil {
			s.logf("connectors imported into %s: %v", scopeRef(req.Project, ""), err)
		}
	}
	if len(added) > 0 {
		s.logf("connectors imported into %s from the user's AI tools: %s", scopeRef(req.Project, ""), strings.Join(added, ", "))
	}
	return writeJSON(w, http.StatusOK, out)
}

// importCommand is a stdio server as the connector that runs it: with its
// variables' values from the tool's file, and those the file has the user's
// shell fill in from values, entered by the user.
func importCommand(c connectors.Candidate, values map[string]string) (*api.SetConnectorCommand, error) {
	env := map[string]*string{}
	for k, v := range c.Env {
		if slices.Contains(c.Needs, k) {
			if v = values[k]; v == "" {
				return nil, fmt.Errorf("its variable %s comes from your shell, which AgentBox can't read: enter its value", k)
			}
		}
		env[k] = &v
	}
	return &api.SetConnectorCommand{Command: c.Command, Args: c.Args, Env: env}, nil
}

// connectorNameFree refuses a name a connector of the scope has: an import
// adds, and never changes one.
func (s *Server) connectorNameFree(ctx context.Context, project, name string) error {
	var err error
	if project == "" {
		_, err = s.store.Connector(ctx, "", "", name)
	} else {
		_, err = s.store.ProjectConnector(ctx, project, name)
	}
	switch {
	case err == nil:
		return fmt.Errorf("a connector is called %s already: import it under another name", name)
	case errors.Is(err, state.ErrNotFound):
		return nil
	}
	return err
}

// importSecret stores the value a candidate's header sends, as a secret of
// the scope — the project's, or the one an AgentBox-wide connector keeps —
// and says which. A value from the tool's file goes under c.Secret, or a
// name of its own when the scope has another value there; one the tool reads
// from the user's shell is value, entered by the user, or failing that the
// scope's secret of that name. stored is whether a value was written.
func (s *Server) importSecret(ctx context.Context, project string, c connectors.Candidate, value string) (name string, stored bool, err error) {
	name = c.Secret
	if c.NeedsValue {
		if value == "" {
			if _, err := s.secrets().Resolve(ctx, project, "", name); err == nil {
				return name, false, nil
			}
			return "", false, fmt.Errorf("its %s header comes from $%s in your shell, which AgentBox can't read: enter its value", c.Header, c.Variable)
		}
	} else {
		value = c.Value
		for i := 2; ; i++ {
			have, err := s.secrets().Own(ctx, project, "", name)
			if err != nil || have == value {
				break
			}
			name = fmt.Sprintf("%s_%d", c.Secret, i)
		}
	}
	if project == "" {
		err = s.connectors.SetSecret(ctx, name, value)
	} else {
		_, err = s.secrets().Set(ctx, project, "", name, value)
	}
	if err != nil {
		return "", false, err
	}
	s.logf("secret %s set for %s, from an AI tool's MCP server", name, scopeRef(project, ""))
	return name, true, nil
}

// problemText is a ConnectorCandidate's Problem in words, for the API's and
// the command line's.
func problemText(problem string) string {
	switch problem {
	case api.ConnectorProblemStdio:
		return "it is a command, and this AgentBox can't run one on your computer: that needs AgentBox on Linux or Windows for now"
	case api.ConnectorProblemCommand:
		return "its command has something in it that can't be run, or shown, as it is"
	case api.ConnectorProblemSSE:
		return "it speaks the older SSE transport, and connectors speak streamable HTTP"
	case api.ConnectorProblemVariable:
		return "its address has an environment variable in it"
	case api.ConnectorProblemURL:
		return "a connector's address is https, and not on this machine"
	}
	return problem
}
