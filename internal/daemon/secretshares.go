package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/secrets"
	"agentbox/internal/state"
)

// Sharing a project's secret with another project, and what a project's lead
// may change about its own.
//
// A share is a link (state.SecretShare): the other project's agents get the
// secret as it is now, and lose it with the share. The user makes and stops
// one in the project's Settings. A lead's share, its request for a secret of
// another project, and any change that could send a value somewhere new wait
// for the user on a card in its chat (askApproval), whatever the chat's
// permission mode: a lead misled by something it read could otherwise point a
// key at any host. What only takes a value away applies at once.
//
// A lead never learns which secrets another project has. Asking for one that
// isn't there puts up the same card, and only the card, which the user reads
// and the lead doesn't, says so.

// approvalSecret is the api.ChatPermission.Approval of these cards.
const approvalSecret = "secret"

// shareProjectSecret answers PUT /v1/projects/{project}/secrets/{name}/shares/{peer}.
func (s *Server) shareProjectSecret(w http.ResponseWriter, r *http.Request) error {
	from, to, err := s.shareEnds(r)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if err := s.shareSecret(r.Context(), from, name, to, "the user"); err != nil {
		return err
	}
	return s.writeOwnSecret(w, r, from.Name, name)
}

// unshareProjectSecret answers DELETE on the same path.
func (s *Server) unshareProjectSecret(w http.ResponseWriter, r *http.Request) error {
	from, to, err := s.shareEnds(r)
	if err != nil {
		return err
	}
	if err := s.unshareSecret(r.Context(), from.Name, strings.TrimSpace(r.PathValue("name")), to.Name, "the user"); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) shareEnds(r *http.Request) (from, to state.Project, err error) {
	if from, err = s.store.Project(r.Context(), r.PathValue("project")); err != nil {
		return from, to, err
	}
	to, err = s.store.Project(r.Context(), r.PathValue("peer"))
	return from, to, err
}

// shareSecret makes a share and gives the other project's running agents the
// secret.
func (s *Server) shareSecret(ctx context.Context, from state.Project, name string, to state.Project, by string) error {
	err := s.store.ShareSecret(ctx, from.Name, name, to.Name, time.Now())
	if errors.Is(err, state.ErrSharedTwice) {
		return fmt.Errorf("%s already gets a $%s from another project: that share has to stop first", to.DisplayName, name)
	}
	if err != nil {
		return err
	}
	s.logf("secret %s of %s is shared with %s now, by %s", name, from.Name, to.Name, by)
	s.sharesChanged(from.Name, to.Name)
	return s.deliverTo(ctx, []string{to.Name})
}

// unshareSecret stops a share, and takes the secret from the other project's
// running agents.
func (s *Server) unshareSecret(ctx context.Context, from, name, to, by string) error {
	if err := s.store.UnshareSecret(ctx, from, name, to); err != nil {
		return err
	}
	s.logf("secret %s of %s is no longer shared with %s, by %s", name, from, to, by)
	s.sharesChanged(from, to)
	return s.deliverTo(ctx, []string{to})
}

// sharesChanged has the apps read both projects' settings again.
func (s *Server) sharesChanged(projects ...string) {
	for _, p := range projects {
		s.events.publish(api.EventProject, api.ProjectChange{Name: p})
	}
}

// sharedWith is the projects project's secret name is shared with, or with
// no name, those any of its secrets are.
func (s *Server) sharedWith(ctx context.Context, project, name string) ([]string, error) {
	shares, err := s.store.SecretShares(ctx, project)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, sh := range shares {
		if (name == "" || sh.Name == name) && !slices.Contains(out, sh.Peer) {
			out = append(out, sh.Peer)
		}
	}
	return out, nil
}

// ownSecret is one of a project's own secrets, without its value: not an
// agent's, a global one, nor one shared with the project, which its lead is
// told apart since none of them is its to share or change.
func (s *Server) ownSecret(ctx context.Context, project, name string) (secrets.Secret, error) {
	if err := secrets.ValidateName(name); err != nil {
		return secrets.Secret{}, err
	}
	l, err := s.secrets().Layers(ctx, project, "")
	if err != nil {
		return secrets.Secret{}, err
	}
	if sec, ok := secretNamed(l.Project, name); ok {
		return sec, nil
	}
	if sec, ok := secretNamed(l.Shared, name); ok {
		return secrets.Secret{}, fmt.Errorf("$%s belongs to project %s, which shares it with this one: only there can it be shared or changed", name, sec.Project)
	}
	if _, ok := secretNamed(l.Global, name); ok {
		return secrets.Secret{}, fmt.Errorf("$%s is a global secret, for every project: only the user changes it, in AgentBox's Settings", name)
	}
	return secrets.Secret{}, fmt.Errorf("this project has no secret $%s of its own: %w", name, state.ErrNotFound)
}

// writeOwnSecret answers with one of a project's own secrets as it is now.
func (s *Server) writeOwnSecret(w http.ResponseWriter, r *http.Request, project, name string) error {
	sec, err := s.ownSecret(r.Context(), project, name)
	if err != nil {
		return err
	}
	info, err := s.secretInfo(r.Context(), project, sec)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, info)
}

// leadShareEnds reads a lead's share, ask or unshare: its own project, the
// other one and the secret's name.
func (s *Server) leadShareEnds(r *http.Request) (own, other state.Project, name string, err error) {
	var req api.LeadSecretShareRequest
	if err = readJSON(r, &req); err != nil {
		return own, other, "", err
	}
	name = strings.TrimSpace(r.PathValue("name"))
	if err = secrets.ValidateName(name); err != nil {
		return own, other, "", err
	}
	if own, err = s.store.Project(r.Context(), r.PathValue("project")); err != nil {
		return own, other, "", err
	}
	to := strings.TrimPrefix(strings.TrimSpace(req.Project), "@")
	if to == "" {
		return own, other, "", errors.New("name the other project")
	}
	if other, err = s.store.Project(r.Context(), to); err != nil {
		return own, other, "", err
	}
	if own.Name == other.Name {
		return own, other, "", errors.New("that is this project: name the other one")
	}
	return own, other, name, nil
}

// leadShareSecret shares one of the lead's project's secrets with another
// project once the user approves.
func (s *Server) leadShareSecret(w http.ResponseWriter, r *http.Request) error {
	own, other, name, err := s.leadShareEnds(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	if _, err := s.ownSecret(ctx, own.Name, name); err != nil {
		return err
	}
	peers, err := s.sharedWith(ctx, own.Name, name)
	if err != nil {
		return err
	}
	if !slices.Contains(peers, other.Name) {
		if err := s.askToShare(ctx, own.Name, own, other, name); err != nil {
			return err
		}
	}
	return s.writeOwnSecret(w, r, own.Name, name)
}

// leadAskSecret asks for a secret of another project to be shared with the
// lead's, once the user approves. What it answers before the user does
// depends on nothing but the asking project's own secrets.
func (s *Server) leadAskSecret(w http.ResponseWriter, r *http.Request) error {
	own, other, name, err := s.leadShareEnds(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	l, err := s.secrets().Layers(ctx, own.Name, "")
	if err != nil {
		return err
	}
	have, ok := secretNamed(l.Shared, name)
	if ok && have.Project != other.Name {
		return fmt.Errorf("this project already gets $%s from %s: stop that share first (secrets unshare)", name, have.Project)
	}
	if !ok {
		if err := s.askToShare(ctx, own.Name, other, own, name); err != nil {
			return err
		}
		if l, err = s.secrets().Layers(ctx, own.Name, ""); err != nil {
			return err
		}
		if have, ok = secretNamed(l.Shared, name); !ok {
			return fmt.Errorf("the share of $%s has stopped already", name)
		}
	}
	info, err := s.sharedSecretInfo(ctx, own.Name, have, hasSecret(l.Project, name))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, info)
}

// askToShare puts up the card for sharing from's secret name with to, in
// asking's chat, and shares it once the user approves. It is the one way a
// lead's share is made.
func (s *Server) askToShare(ctx context.Context, asking string, from, to state.Project, name string) error {
	before, exists, err := s.secretToShare(ctx, from.Name, name)
	if err != nil {
		return err
	}
	card := &api.ChatSecretApproval{Name: name, From: from.DisplayName, To: to.DisplayName}
	detail := fmt.Sprintf("From %s to %s. ", from.DisplayName, to.DisplayName)
	if exists {
		d := apiDelivery(before.Delivery)
		card.Delivery = &d
		detail += fmt.Sprintf("Delivered %s. ", describeDelivery(before.Delivery))
	}
	if card.Note, err = s.shareNote(ctx, from, to, name, exists); err != nil {
		return err
	}
	if err := s.askApproval(ctx, asking, api.ChatPermission{
		Approval: approvalSecret,
		Title:    fmt.Sprintf("Share the secret $%s of %s with %s", name, from.DisplayName, to.DisplayName),
		Detail:   detail + card.Note,
		Secret:   card,
	}); err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("the user approved, but %s has no secret $%s of its own to share: the user would have to add it there", from.DisplayName, name)
	}
	// They approved what the card showed, not what it has become since.
	if now, ok, err := s.secretToShare(ctx, from.Name, name); err != nil {
		return err
	} else if !ok || now.Delivery != before.Delivery {
		return fmt.Errorf("$%s changed while the user was deciding, so nothing was shared: ask again", name)
	}
	return s.shareSecret(ctx, from, name, to, "a lead, with the user's approval")
}

func (s *Server) secretToShare(ctx context.Context, project, name string) (secrets.Secret, bool, error) {
	list, err := s.secrets().List(ctx, project, "")
	if err != nil {
		return secrets.Secret{}, false, err
	}
	sec, ok := secretNamed(list, name)
	return sec, ok, nil
}

// shareNote is what the user should know before approving a share, and the
// lead that asked may not: it is on the card alone.
func (s *Server) shareNote(ctx context.Context, from, to state.Project, name string, exists bool) (string, error) {
	if !exists {
		return fmt.Sprintf("%s has no secret $%s of its own, so approving shares nothing.", from.DisplayName, name), nil
	}
	l, err := s.secrets().Layers(ctx, to.Name, "")
	if err != nil {
		return "", err
	}
	if other, ok := secretNamed(l.Shared, name); ok {
		return fmt.Sprintf("%s already gets a $%s from %s: stop that share first, or approving changes nothing.", to.DisplayName, name, s.projectCalled(ctx, other.Project)), nil
	}
	note := fmt.Sprintf("Every agent of %s gets it for as long as it is shared, with each new value and delivery it is given.", to.DisplayName)
	if hasSecret(l.Project, name) {
		note += fmt.Sprintf(" %s has its own $%s, which its agents go on using instead.", to.DisplayName, name)
	}
	return note, nil
}

// leadUnshareSecret stops a share between the lead's project and another, of
// either's secret. It only takes a value away, so nobody is asked.
func (s *Server) leadUnshareSecret(w http.ResponseWriter, r *http.Request) error {
	own, other, name, err := s.leadShareEnds(r)
	if err != nil {
		return err
	}
	err = s.unshareSecret(r.Context(), own.Name, name, other.Name, "its lead")
	if errors.Is(err, state.ErrNotFound) {
		err = s.unshareSecret(r.Context(), other.Name, name, own.Name, "the lead of "+own.Name)
	}
	if errors.Is(err, state.ErrNotFound) {
		return fmt.Errorf("$%s isn't shared between this project and %s: %w", name, other.DisplayName, state.ErrNotFound)
	} else if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// leadChangeSecret changes how one of the project's own secrets is delivered
// and whether the lead manages it. What could send the value somewhere new
// waits for the user; the rest applies at once.
func (s *Server) leadChangeSecret(w http.ResponseWriter, r *http.Request) error {
	ctx, project, name := r.Context(), r.PathValue("project"), strings.TrimSpace(r.PathValue("name"))
	var req api.LeadSecretSettingsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	before, err := s.ownSecret(ctx, project, name)
	if err != nil {
		return err
	}
	after := before
	if after.Delivery, err = changedDelivery(before.Delivery, req); err != nil {
		return err
	}
	if after.Delivery, err = s.secrets().CheckDelivery(ctx, project, "", name, after.Delivery); err != nil {
		return err
	}
	if req.LeadManaged != nil {
		after.LeadManaged = *req.LeadManaged
	}
	if secrets.Widens(before.Delivery, after.Delivery) || (after.LeadManaged && !before.LeadManaged) {
		if err := s.askToChange(ctx, project, before, after); err != nil {
			return err
		}
		if now, err := s.ownSecret(ctx, project, name); err != nil {
			return err
		} else if now.Delivery != before.Delivery || now.LeadManaged != before.LeadManaged {
			return fmt.Errorf("$%s's settings changed while the user was deciding, so this wasn't applied: ask again", name)
		}
	}
	if after.LeadManaged != before.LeadManaged {
		if err := s.setLeadManaged(ctx, project, name, after.LeadManaged); err != nil {
			return err
		}
	}
	if after.Delivery != before.Delivery {
		if _, err := s.storeDelivery(ctx, project, "", name, after.Delivery); err != nil {
			return err
		}
	}
	s.sharesChanged(project)
	return s.writeOwnSecret(w, r, project, name)
}

// changedDelivery is d with what the request names changed.
func changedDelivery(d secrets.Delivery, req api.LeadSecretSettingsRequest) (secrets.Delivery, error) {
	if req.Host != nil {
		d.Host = *req.Host
	}
	if req.Header != nil {
		d.Header = *req.Header
	}
	if req.Prefix != nil {
		d.Prefix = *req.Prefix
	}
	if req.Env != nil {
		d.Env = *req.Env
	}
	if strings.TrimSpace(d.Host) == "" && (req.Header != nil && *req.Header != "" || req.Prefix != nil && *req.Prefix != "") {
		return d, errors.New("a header and a prefix go with a host: say which host's requests carry the secret")
	}
	return d, nil
}

// askToChange puts up the card for a lead's change to one of its project's
// secrets: how it is delivered and who manages it, before and after.
func (s *Server) askToChange(ctx context.Context, project string, before, after secrets.Secret) error {
	p, err := s.store.Project(ctx, project)
	if err != nil {
		return err
	}
	was, is := apiDelivery(before.Delivery), apiDelivery(after.Delivery)
	card := &api.ChatSecretApproval{
		Name: before.Name, From: p.DisplayName, Before: &was, Delivery: &is,
		LeadManagedBefore: before.LeadManaged, LeadManaged: after.LeadManaged,
	}
	var detail []string
	if before.Delivery != after.Delivery {
		detail = append(detail, fmt.Sprintf("Delivered %s now; it would be delivered %s.", describeDelivery(before.Delivery), describeDelivery(after.Delivery)))
	}
	if before.LeadManaged != after.LeadManaged {
		detail = append(detail, "Its lead would keep it fresh and answer agents' requests for it without asking you.")
	}
	peers, err := s.sharedWith(ctx, project, before.Name)
	if err != nil {
		return err
	}
	if len(peers) > 0 {
		for i, peer := range peers {
			peers[i] = s.projectCalled(ctx, peer)
		}
		card.Note = "It is shared, so this also changes it for the agents of " + strings.Join(peers, ", ") + "."
		detail = append(detail, card.Note)
	}
	return s.askApproval(ctx, project, api.ChatPermission{
		Approval: approvalSecret,
		Title:    fmt.Sprintf("Change the settings of the secret $%s of %s", before.Name, p.DisplayName),
		Detail:   strings.Join(detail, " "),
		Secret:   card,
	})
}

// projectCalled is what the user calls a project, for a card.
func (s *Server) projectCalled(ctx context.Context, slug string) string {
	if p, err := s.store.Project(ctx, slug); err == nil {
		return p.DisplayName
	}
	return slug
}

func apiDelivery(d secrets.Delivery) api.SecretDelivery {
	return api.SecretDelivery{Host: d.Host, Header: d.Header, Prefix: d.Prefix, Env: d.Env}
}
