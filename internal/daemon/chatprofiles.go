package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// Account profiles from a chat: every project's lead and the Home chat reach
// them at the user's own paths (their profiles tool), to make, rename and
// change them and to move projects between them. A profile names accounts and
// never holds a login, and signing in stays the user's.
//
// Two changes wait for the user on a card in the chat that asked
// (askApproval), whatever its permission mode: allowing a hub's pool in a
// profile, by adding it or by copying a profile that has one, which lets
// projects' code and logins go to somebody else's machines; and deleting a
// profile. The rest applies at once. All of it is logged with the chat that
// did it.

// approvalProfile is the api.ChatPermission.Approval of these cards.
const approvalProfile = "profile"

// profileRoutes are what a chat's profiles tool reaches.
func (s *Server) profileRoutes(handle func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	handle("GET /v1/places", s.listPlaces)
	handle("GET /v1/auth/account-profiles", s.listAccountProfiles)
	handle("POST /v1/auth/account-profiles", s.chatCreateProfile)
	handle("PATCH /v1/auth/account-profiles/{id}", s.chatUpdateProfile)
	handle("DELETE /v1/auth/account-profiles/{id}", s.chatDeleteProfile)
	handle("POST /v1/auth/account-profiles/{id}/projects", s.chatAssignProfile)
}

// profileChat is the project whose chat a request came from, the Home chat's
// being state.HomeProject.
func profileChat(r *http.Request) string {
	return cmp.Or(r.PathValue("project"), state.HomeProject)
}

// logProfile logs what a chat did to the profiles.
func (s *Server) logProfile(r *http.Request, format string, args ...any) {
	who := "the Home chat"
	if project := profileChat(r); project != state.HomeProject {
		who = project + "'s chat"
	}
	if session := leadSessionOf(r.Context()); session != "" {
		who += " (session " + session + ")"
	}
	s.logf("profiles: %s %s", who, fmt.Sprintf(format, args...))
}

func (s *Server) chatCreateProfile(w http.ResponseWriter, r *http.Request) error {
	var req api.CreateAccountProfileRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	ctx := r.Context()
	from := state.AccountProfile{}
	if req.From != 0 {
		var err error
		if from, err = s.store.AccountProfile(ctx, req.From); err != nil {
			return err
		}
		// Those named in it: the account's go with every computer, which a new
		// profile allows anyway.
		named := func(p state.Places) []string { return state.Places{Allowed: p.Allowed}.Pools() }
		if err := s.approvePools(ctx, r, named(from.Places), "a new profile "+req.Name, "It is a copy of "+from.Name+", which may."); err != nil {
			return err
		}
		if now, err := s.store.AccountProfile(ctx, req.From); err != nil {
			return err
		} else if !slices.Equal(named(now.Places), named(from.Places)) {
			return errProfileChanged(from.Name)
		}
	}
	a, err := s.addAccountProfile(ctx, req)
	if err != nil {
		return err
	}
	if from.ID != 0 {
		s.logProfile(r, "made the profile %s, a copy of %s", a.Name, from.Name)
	} else {
		s.logProfile(r, "made the profile %s", a.Name)
	}
	return s.writeProfile(w, r, http.StatusCreated, a.ID)
}

func (s *Server) chatUpdateProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := profileID(r)
	if err != nil {
		return err
	}
	var req api.UpdateAccountProfileRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	ctx := r.Context()
	a, err := s.store.AccountProfile(ctx, id)
	if err != nil {
		return err
	}
	// Every computer brings the pools of the hubs on the account with it.
	everyComputer := req.Places != nil && req.Places.AllComputers != nil && *req.Places.AllComputers
	if req.Places != nil && (req.Places.Allowed != nil || everyComputer) {
		if err := s.placesFixed(); err != nil {
			return err
		}
		// By id from here on, so what is approved is what is saved.
		change, err := s.placesChange(ctx, a.Places, nil, req.Places.Allowed, nil)
		if err != nil {
			return err
		}
		req.Places.Allowed = change.Allowed
		want := a.Places
		if change.Allowed != nil {
			want.Allowed = *change.Allowed
		}
		if req.Places.AllComputers != nil {
			want.AllComputers = *req.Places.AllComputers
		}
		added := slices.DeleteFunc(want.Pools(), func(name string) bool {
			return a.Places.Allows(state.PlacePoolPrefix + name)
		})
		if len(added) > 0 {
			detail, err := s.profileProjects(ctx, a)
			if err != nil {
				return err
			}
			if err := s.approvePools(ctx, r, added, "the profile "+a.Name, detail); err != nil {
				return err
			}
			if now, err := s.store.AccountProfile(ctx, id); err != nil {
				return err
			} else if !reflect.DeepEqual(now.Places, a.Places) {
				return errProfileChanged(a.Name)
			}
		}
	}
	if err := s.changeAccountProfile(ctx, id, req); err != nil {
		return err
	}
	s.logProfile(r, "changed the profile %s: %s", a.Name, describeProfileChange(req))
	return s.writeProfile(w, r, http.StatusOK, id)
}

func (s *Server) chatDeleteProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := profileID(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	a, err := s.store.AccountProfile(ctx, id)
	if err != nil {
		return err
	}
	if a.Default {
		return fmt.Errorf("%s is the profile new projects get, so it can't be removed", a.Name)
	}
	def, err := s.store.DefaultAccountProfile(ctx)
	if err != nil {
		return err
	}
	detail, err := s.profileProjects(ctx, a)
	if err != nil {
		return err
	}
	if err := s.askApproval(ctx, profileChat(r), api.ChatPermission{
		Approval: approvalProfile,
		Title:    "Delete the profile " + a.Name,
		Detail:   detail + " They would use " + def.Name + " instead, its accounts and its places.",
	}); err != nil {
		return err
	}
	if err := s.removeAccountProfile(ctx, id); err != nil {
		return err
	}
	s.logProfile(r, "deleted the profile %s, with the user's approval", a.Name)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) chatAssignProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := profileID(r)
	if err != nil {
		return err
	}
	var req api.AssignAccountProfileRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if len(req.Projects) == 0 {
		return errors.New("name the projects to move")
	}
	a, err := s.store.AccountProfile(r.Context(), id)
	if err != nil {
		return err
	}
	names, err := s.giveAccountProfile(r.Context(), id, req.Projects)
	if err != nil {
		return err
	}
	s.logProfile(r, "moved %s to the profile %s", strings.Join(names, ", "), a.Name)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// approvePools waits for the user to let who's projects onto pools; nothing to
// ask when there are none.
func (s *Server) approvePools(ctx context.Context, r *http.Request, pools []string, who, detail string) error {
	if len(pools) == 0 {
		return nil
	}
	what := "pool "
	if len(pools) > 1 {
		what = "pools "
	}
	return s.askApproval(ctx, profileChat(r), api.ChatPermission{
		Approval: approvalProfile,
		Title:    fmt.Sprintf("Allow the %s%s in %s", what, strings.Join(pools, ", "), who),
		Detail:   detail + " Agents of its projects could then run there, on the hub's machines, with the project's code and the accounts they use.",
	})
}

// profileProjects says which projects use a profile, for a card.
func (s *Server) profileProjects(ctx context.Context, a state.AccountProfile) (string, error) {
	projects, err := s.store.ProjectsOfAccountProfile(ctx, a.ID)
	if err != nil {
		return "", err
	}
	if len(projects) == 0 {
		return "No project uses it now.", nil
	}
	return "Projects that use it: " + strings.Join(projects, ", ") + ".", nil
}

func errProfileChanged(name string) error {
	return fmt.Errorf("the profile %s changed while the user was deciding, so nothing was done: look at it again and ask again", name)
}

func (s *Server) writeProfile(w http.ResponseWriter, r *http.Request, status int, id int64) error {
	a, err := s.store.AccountProfile(r.Context(), id)
	if err != nil {
		return err
	}
	out, err := s.apiAccountProfile(r.Context(), a)
	if err != nil {
		return err
	}
	return writeJSON(w, status, out)
}

// describeProfileChange is a change to a profile, for the log: names only,
// which is all a request has.
func describeProfileChange(req api.UpdateAccountProfileRequest) string {
	var out []string
	if req.Name != nil {
		out = append(out, "renamed to "+*req.Name)
	}
	for _, d := range []struct {
		tool    string
		account *string
	}{{"claude", req.ClaudeAccount}, {"codex", req.CodexAccount}, {"cursor", req.CursorAccount}, {"gemini", req.GeminiAccount}, {"copilot", req.CopilotAccount}} {
		if d.account != nil {
			out = append(out, fmt.Sprintf("%s on %s by default", d.tool, cmp.Or(*d.account, "the machine's default account")))
		}
	}
	if req.OpenCodeAccounts != nil {
		out = append(out, "OpenCode's default accounts")
	}
	for _, key := range slices.Sorted(maps.Keys(req.AllowedAccounts)) {
		out = append(out, fmt.Sprintf("%s may use %s", key, cmp.Or(strings.Join(req.AllowedAccounts[key], ", "), "every account")))
	}
	if p := req.Places; p != nil {
		if p.AllComputers != nil {
			out = append(out, fmt.Sprintf("every computer allowed: %v", *p.AllComputers))
		}
		if p.Allowed != nil {
			out = append(out, "places allowed: "+cmp.Or(strings.Join(*p.Allowed, ", "), "none by name"))
		}
		if p.Default != nil {
			out = append(out, "new agents go to "+*p.Default)
		}
	}
	return cmp.Or(strings.Join(out, "; "), "nothing")
}
