package hub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"agentbox/hubapi"
)

// The hub's owner adds teammates by their email, and removes them. An account
// added this way has no password and no Microsoft account yet: the first time
// someone signs in with Microsoft with that email (entraCallback), the hub
// links their account to it, and from then on knows them by it.

func (s *Server) userRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h(http.MethodGet+" "+hubapi.PathUsers, s.listUsers)
	h(http.MethodPost+" "+hubapi.PathUsers, s.addUser)
	h(http.MethodDelete+" "+hubapi.PathUsers+"/{id}", s.removeUser)
}

// admin answers the signed-in user when they're one of the hub's admins, with
// the hub's owner, and refuses anyone else with what only an admin does.
// Every owner-only route goes through here: the pool's tokens, queue, stats,
// history and report, and the users.
func (s *Server) admin(r *http.Request, does string) (u User, owner User, err error) {
	if u, _, err = s.authenticate(r); err != nil {
		return User{}, User{}, err
	}
	if owner, err = s.Store.Owner(r.Context()); err != nil {
		return User{}, User{}, err
	}
	if !s.isAdmin(u, owner) {
		return User{}, User{}, httpError{http.StatusForbidden, "only the hub's owner " + does}
	}
	return u, owner, nil
}

// isAdmin is whether u has the owner's rights: they are the owner, or the hub
// gives them to everyone signed in (EveryoneAdmin).
func (s *Server) isAdmin(u, owner User) bool {
	return u.ID == owner.ID || s.EveryoneAdmin
}

func (s *Server) userEntry(ctx context.Context, u User, ownerID string) hubapi.HubUserEntry {
	e := hubapi.HubUserEntry{HubUser: toAPIUser(u), Owner: u.ID == ownerID, CreatedAt: u.CreatedAt}
	if l, err := s.Store.EntraLinkOf(ctx, u.ID); err == nil {
		e.Microsoft = cmpOr(l.Username, l.ObjectID)
	}
	return e
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) error {
	_, owner, err := s.admin(r, "manages its users")
	if err != nil {
		return err
	}
	users, err := s.Store.Users(r.Context())
	if err != nil {
		return err
	}
	out := make([]hubapi.HubUserEntry, len(users))
	for i, u := range users {
		out[i] = s.userEntry(r.Context(), u, owner.ID)
	}
	return writeJSON(w, http.StatusOK, out)
}

// normalizeEmail is an address as the hub keeps it: just the address,
// lowercase.
func normalizeEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || !strings.Contains(s, "@") || len(s) > 254 {
		return "", httpError{http.StatusBadRequest, fmt.Sprintf("%q isn't an email address", s)}
	}
	return strings.ToLower(s), nil
}

func (s *Server) addUser(w http.ResponseWriter, r *http.Request) error {
	by, owner, err := s.admin(r, "adds users")
	if err != nil {
		return err
	}
	var req hubapi.HubAddUserRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	email, err := normalizeEmail(req.Email)
	if err != nil {
		return err
	}
	// The owner is the oldest account (Store.Owner), so one added must be
	// newer, even in the millisecond the hub was claimed in.
	created := time.Now()
	if after := owner.CreatedAt.Add(time.Millisecond); created.Before(after) {
		created = after
	}
	u := User{ID: newID("usr_"), Email: email, Name: cleanLabel(strings.Join(strings.Fields(req.Name), " "), 100), CreatedAt: created}
	if err := s.Store.CreateUser(r.Context(), u); errors.Is(err, ErrExists) {
		return httpError{http.StatusConflict, email + " already has an account on this hub"}
	} else if err != nil {
		return err
	}
	s.logf("%s added the user %s", cmpOr(by.Email, by.ID), email)
	return writeJSON(w, http.StatusCreated, s.userEntry(r.Context(), u, owner.ID))
}

// removeUser deletes an account, which signs it out everywhere: its sessions
// go with it, and its environments, whose tunnels are closed now.
func (s *Server) removeUser(w http.ResponseWriter, r *http.Request) error {
	by, owner, err := s.admin(r, "removes users")
	if err != nil {
		return err
	}
	ctx := r.Context()
	id := r.PathValue("id")
	// Kept to the owner alone, even with EveryoneAdmin: no one removes them,
	// so another admin can't take the hub, and the setup link that recovers
	// the hub (NewSetupLink) always signs them in.
	if id == owner.ID {
		return httpError{http.StatusBadRequest, "the hub's owner can't be removed"}
	}
	u, err := s.Store.UserByID(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return httpError{http.StatusNotFound, "no such user"}
	} else if err != nil {
		return err
	}
	envs, err := s.Store.Environments(ctx, u.ID)
	if err != nil {
		return err
	}
	// First, so that a failure leaves the user there to be removed again.
	if err := s.endAccountsOf(ctx, u.ID); err != nil {
		return err
	}
	if err := s.Store.DeleteUser(ctx, u.ID); err != nil {
		return err
	}
	for _, e := range envs {
		s.closeEnvironment(ctx, e.ID)
	}
	// Their environments' Cloudflare tunnels or tailnet nodes are removed by
	// CleanTunnels, which finds them without an environment.
	s.logf("%s removed the user %s, with %d environments", cmpOr(by.Email, by.ID), cmpOr(u.Email, u.ID), len(envs))
	w.WriteHeader(http.StatusNoContent)
	return nil
}
