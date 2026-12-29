package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/secrets"
	"agentbox/internal/state"
	"agentbox/internal/toolcreds"
)

// The secrets routes. Reading gives names, scopes and times, never a value:
// a value goes in once and from then on only into the agents that get it
// ([D52](decisions.md#d52)). Writing and removing also rewrite the file inside
// every running agent that holds the secret, so an agent that is up now has
// what the list says it has.

// listGlobalSecrets is the secrets every agent of every project gets, each
// naming the projects and agents that override it with their own.
func (s *Server) listGlobalSecrets(w http.ResponseWriter, r *http.Request) error {
	stored, err := s.secrets().List(r.Context(), state.GlobalProject, "")
	if err != nil {
		return err
	}
	out, err := s.secretsInfo(r.Context(), state.GlobalProject, stored)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// setGlobalSecret stores a secret for every agent of every project and writes
// it into every running agent that doesn't override it.
func (s *Server) setGlobalSecret(w http.ResponseWriter, r *http.Request) error {
	return s.setSecret(w, r, state.GlobalProject, "")
}

func (s *Server) setGlobalSecretDelivery(w http.ResponseWriter, r *http.Request) error {
	return s.setDelivery(w, r, state.GlobalProject, "")
}

func (s *Server) removeGlobalSecret(w http.ResponseWriter, r *http.Request) error {
	return s.removeSecret(w, r, state.GlobalProject, "")
}

// listProjectSecrets is a project's own secrets, the ones every agent of it
// gets, including agents created later, and after them those other projects
// share with it and the global ones, marked overridden when its agents get
// another of that name.
func (s *Server) listProjectSecrets(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	out, err := s.projectSecretsList(r.Context(), p.Name)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// projectSecretsList is a project's own secrets, then those shared with it,
// then the global ones, each marked overridden when a narrower one has its
// name.
func (s *Server) projectSecretsList(ctx context.Context, project string) ([]api.Secret, error) {
	l, err := s.secrets().Layers(ctx, project, "")
	if err != nil {
		return nil, err
	}
	out, err := s.secretsInfo(ctx, project, l.Project)
	if err != nil {
		return nil, err
	}
	wider, err := s.widerSecrets(ctx, project, l)
	return append(out, wider...), err
}

// widerSecrets is what reaches a project's agents besides its own: the
// secrets shared with it, then the global ones.
func (s *Server) widerSecrets(ctx context.Context, project string, l secrets.Layers) ([]api.Secret, error) {
	var out []api.Secret
	for _, sec := range l.Shared {
		info, err := s.sharedSecretInfo(ctx, project, sec, hasSecret(l.Project, sec.Name) || hasSecret(l.Own, sec.Name))
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	for _, sec := range l.Global {
		info, err := s.secretInfo(ctx, "", sec)
		if err != nil {
			return nil, err
		}
		info = globalIn(info, project)
		info.Overridden = hasSecret(l.Shared, sec.Name) || hasSecret(l.Project, sec.Name) || hasSecret(l.Own, sec.Name)
		out = append(out, info)
	}
	return out, nil
}

// setProjectSecret stores a secret for the whole project and writes it into
// every running agent of it.
func (s *Server) setProjectSecret(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	return s.setSecret(w, r, p.Name, "")
}

func (s *Server) setProjectSecretDelivery(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	return s.setDelivery(w, r, p.Name, "")
}

func (s *Server) removeProjectSecret(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	return s.removeSecret(w, r, p.Name, "")
}

// listAgentSecrets is everything one agent holds: the global secrets, those
// shared with its project, its project's and its own, each saying which scope
// it comes from. The app's agent page shows all but the agent's own read-only
// above them, from this one answer.
func (s *Server) listAgentSecrets(w http.ResponseWriter, r *http.Request) error {
	a, err := s.secretsAgent(r)
	if err != nil {
		return err
	}
	l, err := s.secrets().Layers(r.Context(), a.Project, a.Name)
	if err != nil {
		return err
	}
	// A shared or global one the project or the agent has its own of doesn't
	// reach it (agent > project > shared > global, secrets.ForAgent): it is
	// listed, marked overridden, so the shadowing is visible.
	out, err := s.widerSecrets(r.Context(), a.Project, l)
	if err != nil {
		return err
	}
	// An agent's own secret of a name its project also has is the one it gets
	// (secrets.ForAgent), so the project's copy is not listed as reaching it.
	for _, sec := range l.Project {
		if hasSecret(l.Own, sec.Name) {
			continue
		}
		info, err := s.secretInfo(r.Context(), a.Project, sec)
		if err != nil {
			return err
		}
		out = append(out, info)
	}
	for _, sec := range l.Own {
		info, err := s.secretInfo(r.Context(), a.Project, sec)
		if err != nil {
			return err
		}
		out = append(out, info)
	}
	if out == nil {
		out = []api.Secret{}
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) setAgentSecret(w http.ResponseWriter, r *http.Request) error {
	a, err := s.secretsAgent(r)
	if err != nil {
		return err
	}
	if err := agent.RefuseUntrusted(a, "a secret"); err != nil {
		return err
	}
	return s.setSecret(w, r, a.Project, a.Name)
}

func (s *Server) setAgentSecretDelivery(w http.ResponseWriter, r *http.Request) error {
	a, err := s.secretsAgent(r)
	if err != nil {
		return err
	}
	return s.setDelivery(w, r, a.Project, a.Name)
}

func (s *Server) removeAgentSecret(w http.ResponseWriter, r *http.Request) error {
	a, err := s.secretsAgent(r)
	if err != nil {
		return err
	}
	return s.removeSecret(w, r, a.Project, a.Name)
}

// secretsAgent finds the agent a secrets route is about. A project's lead is
// refused: its AI tool runs on the host, where a secret would land in the
// user's own environment rather than in a machine of its own.
func (s *Server) secretsAgent(r *http.Request) (state.Agent, error) {
	a, err := s.store.Agent(r.Context(), r.PathValue("project"), r.PathValue("agent"))
	if err != nil {
		return state.Agent{}, err
	}
	if a.IsLead() {
		return state.Agent{}, fmt.Errorf("%s is the project's chat, which runs on this machine rather than in an agent: give the secret to the project instead", a.Ref())
	}
	return a, nil
}

// setSecret stores one secret and delivers it. Storing and delivering are
// reported apart: a value that is stored but couldn't reach a running agent is
// not a failed request, it is a stored secret and a named agent that will pick
// it up when it starts.
func (s *Server) setSecret(w http.ResponseWriter, r *http.Request, project, agent string) error {
	name := strings.TrimSpace(r.PathValue("name"))
	var req api.SetSecretRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if agent != "" && req.LeadManaged != nil && *req.LeadManaged {
		return errLeadManagedAgentSecret
	}
	if project == state.GlobalProject && req.LeadManaged != nil && *req.LeadManaged {
		return errLeadManagedGlobalSecret
	}
	stored, err := s.secrets().Set(r.Context(), project, agent, name, req.Value)
	if err != nil {
		return err
	}
	// Nothing is logged about the value, and the event carries only the name.
	s.logf("secret %s set for %s", stored.Name, secretScope(project, agent))
	if project != state.GlobalProject && agent == "" && req.LeadManaged != nil {
		if err := s.setLeadManaged(r.Context(), project, name, *req.LeadManaged); err != nil {
			return err
		}
	}
	// Setting a value leaves the flag as it was, so the answer reads it back.
	if row, err := s.store.Secret(r.Context(), project, agent, name); err == nil {
		stored.LeadManaged = row.LeadManaged
	}
	if err := s.deliver(r.Context(), project, agent); err != nil {
		return err
	}
	info, err := s.secretInfo(r.Context(), project, stored)
	if err != nil {
		return err
	}
	s.countFeature(api.FeatureSecretSet)
	return writeJSON(w, http.StatusOK, info)
}

// setDelivery changes how one secret reaches its agents, and delivers it
// that way: their secrets files and /etc/hosts are written again.
func (s *Server) setDelivery(w http.ResponseWriter, r *http.Request, project, agent string) error {
	name := strings.TrimSpace(r.PathValue("name"))
	var req api.SecretDelivery
	if err := readJSON(r, &req); err != nil {
		return err
	}
	stored, err := s.storeDelivery(r.Context(), project, agent, name, secrets.Delivery{Host: req.Host, Header: req.Header, Prefix: req.Prefix, Env: req.Env})
	if err != nil {
		return err
	}
	info, err := s.secretInfo(r.Context(), project, stored)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, info)
}

// storeDelivery saves how a secret reaches its agents and has it reach them
// that way.
func (s *Server) storeDelivery(ctx context.Context, project, agent, name string, d secrets.Delivery) (secrets.Secret, error) {
	stored, err := s.secrets().SetDelivery(ctx, project, agent, name, d)
	if err != nil {
		return secrets.Secret{}, err
	}
	s.logf("secret %s of %s: delivered %s", stored.Name, secretScope(project, agent), describeDelivery(stored.Delivery))
	return stored, s.deliver(ctx, project, agent)
}

var (
	errLeadManagedAgentSecret  = errors.New("only a project's own secrets can be managed by its lead: an agent's own secret is the user's to set")
	errLeadManagedGlobalSecret = errors.New("only a project's own secrets can be managed by its lead: a global secret belongs to no project's lead")
)

// patchProjectSecret changes what can change about a project secret without
// its value: whether the lead keeps it fresh.
func (s *Server) patchProjectSecret(w http.ResponseWriter, r *http.Request) error {
	p, err := s.store.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	name := strings.TrimSpace(r.PathValue("name"))
	var req api.SecretSettingsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if err := s.setLeadManaged(r.Context(), p.Name, name, req.LeadManaged); err != nil {
		return err
	}
	row, err := s.store.Secret(r.Context(), p.Name, "", name)
	if err != nil {
		return err
	}
	info, err := s.secretInfo(r.Context(), p.Name, secrets.Secret{
		Project: row.Project, Name: row.Name, UpdatedAt: row.UpdatedAt, LeadManaged: row.LeadManaged,
		Delivery: secrets.Delivery{Host: row.Delivery.Host, Header: row.Delivery.Header, Prefix: row.Delivery.Prefix, Env: row.Delivery.Env},
	})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, info)
}

// describeDelivery says how a secret is delivered, in a log line.
func describeDelivery(d secrets.Delivery) string {
	var ways []string
	if d.Host != "" {
		ways = append(ways, "as "+d.Header+" to "+d.Host)
	}
	if d.Env {
		ways = append(ways, "in the environment")
	}
	if len(ways) == 0 {
		return "to no agent"
	}
	return strings.Join(ways, " and ")
}

func (s *Server) setLeadManaged(ctx context.Context, project, name string, managed bool) error {
	if err := s.secrets().SetLeadManaged(ctx, project, name, managed); err != nil {
		return err
	}
	if managed {
		s.logf("secret %s of %s is managed by its lead now", name, project)
	} else {
		s.logf("secret %s of %s is no longer managed by its lead", name, project)
	}
	return nil
}

func (s *Server) removeSecret(w http.ResponseWriter, r *http.Request, project, agent string) error {
	name := strings.TrimSpace(r.PathValue("name"))
	// Its shares go with it, and with them who else has to lose it.
	reached := []string{project}
	if agent == "" && project != state.GlobalProject {
		peers, err := s.sharedWith(r.Context(), project, name)
		if err != nil {
			return err
		}
		reached = append(reached, peers...)
	}
	if err := s.secrets().Remove(r.Context(), project, agent, name); err != nil {
		return err
	}
	s.logf("secret %s removed from %s", name, secretScope(project, agent))
	// The file is written again without it, so an agent that is running loses
	// the variable when its next shell or its AI tool starts.
	var err error
	if len(reached) > 1 {
		s.sharesChanged(reached...)
		err = s.deliverTo(r.Context(), reached)
	} else {
		err = s.deliver(r.Context(), project, agent)
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// deliver writes the secrets file again inside the agents a change reaches:
// one agent, every running agent of the project and of those it shares secrets
// with, or, for a global secret (project state.GlobalProject), every running
// agent of every project. Each file is rendered whole from every scope
// (secrets.ForAgent), so an agent that overrides a global keeps its own value,
// and removing an override gives the global back.
func (s *Server) deliver(ctx context.Context, project, agent string) error {
	m := s.manager(nil)
	if project == state.GlobalProject {
		return m.RewriteSecrets(ctx, "") // every project's
	}
	if agent == "" {
		peers, err := s.sharedWith(ctx, project, "")
		if err != nil {
			return err
		}
		return s.deliverTo(ctx, append([]string{project}, peers...))
	}
	a, err := s.store.Agent(ctx, project, agent)
	if err != nil {
		return err
	}
	if a.Status != state.AgentReady {
		return nil // it is still being built; create writes the file itself
	}
	if inst, err := s.runtime().Instance(ctx, a.Instance); err != nil || inst.Status != "Running" {
		return nil // it gets the file when it starts
	}
	if err := m.WriteSecrets(ctx, a); err != nil {
		return fmt.Errorf("the secret is stored, but couldn't be written into %s: it gets it when it starts: %w", a.Ref(), err)
	}
	return nil
}

// deliverTo writes the secrets files again in every running agent of these
// projects.
func (s *Server) deliverTo(ctx context.Context, projects []string) error {
	var errs []error
	for _, p := range projects {
		errs = append(errs, s.manager(nil).RewriteSecrets(ctx, p))
	}
	return errors.Join(errs...)
}

// leadSecrets tells a project's chat which secrets its agents have, by name.
// Read-only, and values have no route at all: the chat can say "the key is in
// $STRIPE_SECRET_KEY" and cannot read one, which is the whole point of it
// being a separate, narrower route than the project's own.
func (s *Server) leadSecrets(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	stored, err := s.secrets().Project(r.Context(), project)
	if err != nil {
		return err
	}
	out, err := s.secretsInfo(r.Context(), project, stored)
	if err != nil {
		return err
	}
	// Those shared with it and the global ones reach its agents too, unless
	// overridden.
	l, err := s.secrets().Layers(r.Context(), project, "")
	if err != nil {
		return err
	}
	wider, err := s.widerSecrets(r.Context(), project, l)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, append(out, wider...))
}

func (s *Server) secretsInfo(ctx context.Context, project string, stored []secrets.Secret) ([]api.Secret, error) {
	out := make([]api.Secret, 0, len(stored))
	for _, sec := range stored {
		info, err := s.secretInfo(ctx, project, sec)
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

// secretInfo describes a secret and where it is delivered. A project secret
// names the agents of the project that hold it; agents made later get it too,
// which the field's documentation says rather than this list pretending to
// predict them.
func (s *Server) secretInfo(ctx context.Context, project string, sec secrets.Secret) (api.Secret, error) {
	info := api.Secret{
		Name:        sec.Name,
		Scope:       sec.Scope(),
		Project:     sec.Project,
		Agent:       sec.Agent,
		UpdatedAt:   sec.UpdatedAt,
		Agents:      []string{},
		Warning:     toolcreds.Warning(sec.Name),
		LeadManaged: sec.LeadManaged,
		Delivery:    apiDelivery(sec.Delivery),
	}
	if sec.Agent != "" {
		info.Agents = append(info.Agents, sec.Project+"/"+sec.Agent)
		return info, nil
	}
	if sec.Project == state.GlobalProject {
		info.Project = "" // the sentinel stays in the database: a global has no project
		return s.globalSecretInfo(ctx, info)
	}
	var err error
	if info.SharedWith, err = s.sharedWith(ctx, project, sec.Name); err != nil {
		return api.Secret{}, err
	}
	info.Agents, err = s.agentsGetting(ctx, project, sec.Name)
	return info, err
}

// agentsGetting is the agents of a project that get its secret name, or the
// one shared with it: all but those with their own of that name.
func (s *Server) agentsGetting(ctx context.Context, project, name string) ([]string, error) {
	agents, err := s.store.Agents(ctx, project)
	if err != nil {
		return nil, err
	}
	refs := []string{}
	for _, a := range agents {
		if a.IsLead() {
			continue // no machine of its own, so no secrets file
		}
		// An agent with its own secret of this name has that one instead.
		if _, err := s.store.Secret(ctx, project, a.Name, name); err == nil {
			continue
		} else if !errors.Is(err, state.ErrNotFound) {
			return nil, err
		}
		refs = append(refs, a.Ref())
	}
	return refs, nil
}

// sharedSecretInfo describes a secret another project shares with project, as
// project sees it: whose it is, and which of project's own agents get it.
// Who else it is shared with, and whether its own lead manages it, are the
// other project's business.
func (s *Server) sharedSecretInfo(ctx context.Context, project string, sec secrets.Secret, overridden bool) (api.Secret, error) {
	info := api.Secret{
		Name: sec.Name, Scope: state.ScopeShared, Project: project, SharedFrom: sec.Project,
		UpdatedAt: sec.UpdatedAt, Agents: []string{}, Warning: toolcreds.Warning(sec.Name),
		Delivery: apiDelivery(sec.Delivery), Overridden: overridden,
	}
	if overridden {
		return info, nil
	}
	var err error
	info.Agents, err = s.agentsGetting(ctx, project, sec.Name)
	return info, err
}

// globalSecretInfo fills in where a global secret is: every agent of every
// project, except the projects and agents that have their own of its name,
// which it names as overriding it.
func (s *Server) globalSecretInfo(ctx context.Context, info api.Secret) (api.Secret, error) {
	rows, err := s.store.SecretsNamed(ctx, info.Name)
	if err != nil {
		return api.Secret{}, err
	}
	overridden := map[string]bool{}
	for _, row := range rows {
		switch {
		case row.Project == state.GlobalProject || row.Project == "":
			continue // the global itself, or a wide connector's token
		case row.Agent == "":
			overridden[row.Project] = true
			info.OverriddenBy = append(info.OverriddenBy, row.Project)
		default:
			overridden[row.Project+"/"+row.Agent] = true
			info.OverriddenBy = append(info.OverriddenBy, row.Project+"/"+row.Agent)
		}
	}
	shares, err := s.store.SecretSharesNamed(ctx, info.Name)
	if err != nil {
		return api.Secret{}, err
	}
	for _, sh := range shares {
		if !overridden[sh.Peer] {
			overridden[sh.Peer] = true
			info.OverriddenBy = append(info.OverriddenBy, sh.Peer)
		}
	}
	agents, err := s.store.Agents(ctx, "")
	if err != nil {
		return api.Secret{}, err
	}
	for _, a := range agents {
		if a.IsLead() || overridden[a.Project] || overridden[a.Project+"/"+a.Name] {
			continue
		}
		info.Agents = append(info.Agents, a.Ref())
	}
	return info, nil
}

// globalIn narrows a global secret's description to one project, for that
// project's lists and its lead: the agents of it the global reaches, and the
// scopes of it that override it. Other projects' agents and names aren't that
// project's business.
func globalIn(info api.Secret, project string) api.Secret {
	mine := func(ref string) bool { return ref == project || strings.HasPrefix(ref, project+"/") }
	agents := []string{}
	for _, a := range info.Agents {
		if mine(a) {
			agents = append(agents, a)
		}
	}
	var by []string
	for _, o := range info.OverriddenBy {
		if mine(o) {
			by = append(by, o)
		}
	}
	info.Agents, info.OverriddenBy = agents, by
	return info
}

func hasSecret(list []secrets.Secret, name string) bool {
	_, ok := secretNamed(list, name)
	return ok
}

func secretNamed(list []secrets.Secret, name string) (secrets.Secret, bool) {
	i := slices.IndexFunc(list, func(sec secrets.Secret) bool { return sec.Name == name })
	if i < 0 {
		return secrets.Secret{}, false
	}
	return list[i], true
}

// secretScope names a scope in a log line: every project, a project, or one
// agent.
func secretScope(project, agent string) string {
	if project == state.GlobalProject {
		return "every project"
	}
	if agent == "" {
		return "project " + project
	}
	return project + "/" + agent
}
