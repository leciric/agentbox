package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/mcp"
)

// profilesTool is the lead's and the Home chat's hand on the account profiles
// and where their projects' agents may run (internal/daemon/chatprofiles.go),
// at the user's own paths. It names accounts and never has a login to show.
// The daemon asks the user before a pool is let into a profile or a profile is
// deleted; this only has to say so.
func profilesTool(ctx context.Context, c *api.Client) mcp.Tool {
	type request struct {
		Profile, Name, From, Tool string
		Default                   *string
		Accounts                  *[]string
		Allow, Disallow, Projects []string
	}
	// on runs an action on the profile it names.
	on := func(name string, run func(a api.AccountProfile, in request) (string, error)) action {
		return action{name, func(raw json.RawMessage) (string, error) {
			var in request
			if err := decodeArgs(raw, &in); err != nil {
				return "", err
			}
			profiles, err := c.AccountProfiles(ctx)
			if err != nil {
				return "", err
			}
			a, err := profileNamed(profiles, in.Profile)
			if err != nil {
				return "", err
			}
			return run(a, in)
		}}
	}
	update := func(a api.AccountProfile, req api.UpdateAccountProfileRequest) (string, error) {
		out, err := c.UpdateAccountProfile(ctx, a.ID, req)
		if err != nil {
			return "", err
		}
		return describeProfile(out), nil
	}
	return actionTool("profiles",
		"Account profiles: which AI accounts the projects that use one may use, the default for each AI tool, and the places their agents "+
			"may run (this computer, the user's others, a hub's pools) with the default one. For when the user asks. Never a login: signing in is theirs, in Settings. "+
			"Allowing a pool, copying a profile that has one, or deleting a profile waits for their approval on a card.",
		"list: the profiles, then every place. create: name, and from to copy one. rename: profile, name. delete: profile; its projects go to the "+
			"default one. set_accounts: profile, tool, default and/or accounts. set_places: profile, default, allow, disallow. "+
			"move_projects: profile, projects",
		map[string]any{
			"profile":  str("its name"),
			"name":     str("the new name"),
			"from":     str("create: the profile to copy"),
			"tool":     str("claude, codex, cursor, gemini, copilot, or opencode/<provider>"),
			"default":  str("the account (\"\" for the machine's default) or place new agents go to"),
			"accounts": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "the only ones the tool may use; [] for every one"},
			"allow":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "places, as list names them; \"computers\" for every computer, later ones too"},
			"disallow": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"projects": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		action{"list", func(json.RawMessage) (string, error) {
			profiles, err := c.AccountProfiles(ctx)
			if err != nil {
				return "", err
			}
			places, err := c.Places(ctx)
			if err != nil {
				return "", err
			}
			return describeProfiles(profiles) + "\nPlaces:\n" + describePlaces(places), nil
		}},
		action{"create", func(raw json.RawMessage) (string, error) {
			var in request
			if err := decodeArgs(raw, &in); err != nil {
				return "", err
			}
			req := api.CreateAccountProfileRequest{Name: in.Name}
			if in.From != "" {
				profiles, err := c.AccountProfiles(ctx)
				if err != nil {
					return "", err
				}
				from, err := profileNamed(profiles, in.From)
				if err != nil {
					return "", err
				}
				req.From = from.ID
			}
			a, err := c.CreateAccountProfile(ctx, req)
			if err != nil {
				return "", err
			}
			return describeProfile(a), nil
		}},
		on("rename", func(a api.AccountProfile, in request) (string, error) {
			return update(a, api.UpdateAccountProfileRequest{Name: &in.Name})
		}),
		on("delete", func(a api.AccountProfile, _ request) (string, error) {
			if err := c.DeleteAccountProfile(ctx, a.ID); err != nil {
				return "", err
			}
			return "Deleted " + a.Name + "." + movedToDefault(a), nil
		}),
		on("set_accounts", func(a api.AccountProfile, in request) (string, error) {
			req, err := accountsRequest(a, in.Tool, in.Default, in.Accounts)
			if err != nil {
				return "", err
			}
			return update(a, req)
		}),
		on("set_places", func(a api.AccountProfile, in request) (string, error) {
			req, err := placesRequest(ctx, c, a.Places, in.Allow, in.Disallow, in.Default)
			if err != nil {
				return "", err
			}
			return update(a, api.UpdateAccountProfileRequest{Places: &req})
		}),
		on("move_projects", func(a api.AccountProfile, in request) (string, error) {
			if err := c.AssignAccountProfile(ctx, a.ID, in.Projects); err != nil {
				return "", err
			}
			return fmt.Sprintf("Moved %s to %s: %s.", strings.Join(in.Projects, ", "), a.Name, describeProfilePlaces(a.Places)), nil
		}),
	)
}

// profileNamed is the profile called name, in any case.
func profileNamed(profiles []api.AccountProfile, name string) (api.AccountProfile, error) {
	name = strings.TrimSpace(name)
	names := make([]string, len(profiles))
	for i, a := range profiles {
		if strings.EqualFold(a.Name, name) {
			return a, nil
		}
		names[i] = a.Name
	}
	if name == "" {
		return api.AccountProfile{}, fmt.Errorf("name the profile: %s", strings.Join(names, ", "))
	}
	return api.AccountProfile{}, fmt.Errorf("no profile is called %q: there are %s", name, strings.Join(names, ", "))
}

func movedToDefault(a api.AccountProfile) string {
	if len(a.Projects) == 0 {
		return ""
	}
	return " " + strings.Join(a.Projects, ", ") + " now use the default profile."
}

// accountsRequest changes one tool's accounts in a profile: its default
// account, and which it may use (none for every one).
func accountsRequest(a api.AccountProfile, tool string, def *string, accounts *[]string) (api.UpdateAccountProfileRequest, error) {
	var req api.UpdateAccountProfileRequest
	if def == nil && accounts == nil {
		return req, errors.New("say what to change: the default account, the accounts it may use, or both")
	}
	if accounts != nil {
		req.AllowedAccounts = map[string][]string{tool: *accounts}
	}
	if def == nil {
		return req, nil
	}
	provider, opencode := strings.CutPrefix(tool, "opencode/")
	switch {
	case tool == "claude":
		req.ClaudeAccount = def
	case tool == "codex":
		req.CodexAccount = def
	case tool == "cursor":
		req.CursorAccount = def
	case tool == "gemini":
		req.GeminiAccount = def
	case tool == "copilot":
		req.CopilotAccount = def
	case opencode && provider != "":
		// The request replaces every provider's.
		all := map[string]string{}
		for p, account := range a.OpenCodeAccounts {
			all[p] = account
		}
		if all[provider] = *def; *def == "" {
			delete(all, provider)
		}
		req.OpenCodeAccounts = &all
	default:
		return req, fmt.Errorf("the tool is %q: it is claude, codex, cursor, gemini, copilot or opencode/<provider>", tool)
	}
	return req, nil
}

// allComputers is how a person or a chat names every computer at once.
const allComputers = "computers"

// placesRequest is a change to a profile's places: places to allow and to stop
// allowing, by id or by name, and the default. Stopping to allow one computer
// or pool of the account's while every one is allowed keeps the others by name.
func placesRequest(ctx context.Context, c *api.Client, have api.ProfilePlaces, allow, disallow []string, def *string) (api.UpdateProfilePlaces, error) {
	req := api.UpdateProfilePlaces{Default: def}
	if len(allow)+len(disallow) == 0 {
		if def == nil {
			return req, errors.New("say what to change: places to allow or to stop allowing, or the default one")
		}
		return req, nil
	}
	known, err := c.Places(ctx)
	if err != nil {
		return req, err
	}
	all, allowed := have.AllComputers, slices.Clone(have.Allowed)
	for _, name := range allow {
		if strings.EqualFold(name, allComputers) {
			all = true
			continue
		}
		id, err := placeNamed(known, name)
		if err != nil {
			return req, err
		}
		if !slices.Contains(allowed, id) {
			allowed = append(allowed, id)
		}
	}
	for _, name := range disallow {
		if strings.EqualFold(name, allComputers) {
			all = false
			continue
		}
		id, err := placeNamed(known, name)
		if err != nil {
			return req, err
		}
		if all && (!strings.HasPrefix(id, api.PlacePoolPrefix) || slices.Contains(have.AccountPools, id)) {
			all = false
			for _, id := range have.AccountPools {
				if !slices.Contains(allowed, id) {
					allowed = append(allowed, id)
				}
			}
			for _, p := range known.Places {
				if p.Kind == api.PlaceKindComputer && p.State != api.PlaceGone && !slices.Contains(allowed, p.ID) {
					allowed = append(allowed, p.ID)
				}
			}
		}
		allowed = slices.DeleteFunc(allowed, func(have string) bool { return have == id })
	}
	req.AllComputers, req.Allowed = &all, &allowed
	return req, nil
}

// placeNamed is the id of the place called name: its id, a pool's name or a
// computer's.
func placeNamed(places api.Places, name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.EqualFold(name, "this computer") {
		return api.PlaceLocal, nil
	}
	var found, ids []string
	for _, p := range places.Places {
		if p.Kind == api.PlaceKindComputer {
			ids = append(ids, p.ID)
			if p.ID == name {
				return p.ID, nil
			}
			if strings.EqualFold(p.Name, name) {
				found = append(found, p.ID)
			}
		}
		for _, pl := range p.Pools {
			ids = append(ids, pl.ID)
			if pl.ID == name {
				return pl.ID, nil
			}
			if pl.Name == name {
				found = append(found, pl.ID)
			}
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no place is called %q: there are %s", name, strings.Join(ids, ", "))
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%q is more than one place: name it by its id, one of %s", name, strings.Join(found, ", "))
}

func describeProfiles(profiles []api.AccountProfile) string {
	var b strings.Builder
	for _, a := range profiles {
		b.WriteString(describeProfile(a))
	}
	return b.String()
}

func describeProfile(a api.AccountProfile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- %s", a.Name)
	if a.Default {
		b.WriteString(" (the profile new projects get)")
	}
	fmt.Fprintf(&b, "\n  projects: %s\n  accounts: %s\n  places: %s\n", cmp.Or(strings.Join(a.Projects, ", "), "none"), describeProfileAccounts(a), describeProfilePlaces(a.Places))
	return b.String()
}

// describeProfileAccounts are the accounts a profile chooses, by name; a tool
// it says nothing of may use every account, on the machine's default.
func describeProfileAccounts(a api.AccountProfile) string {
	defaults := map[string]string{"claude": a.ClaudeAccount, "codex": a.CodexAccount, "cursor": a.CursorAccount, "gemini": a.GeminiAccount, "copilot": a.CopilotAccount}
	for provider, account := range a.OpenCodeAccounts {
		defaults["opencode/"+provider] = account
	}
	for key := range a.AllowedAccounts {
		defaults[key] += "" // listed even with no default of its own
	}
	keys := make([]string, 0, len(defaults))
	for key := range defaults {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var out []string
	for _, key := range keys {
		def, only := defaults[key], a.AllowedAccounts[key]
		if def == "" && len(only) == 0 {
			continue
		}
		s := key + " " + cmp.Or(def, "on the machine's default")
		if len(only) > 0 {
			s += " (only " + strings.Join(only, ", ") + ")"
		}
		out = append(out, s)
	}
	return cmp.Or(strings.Join(out, "; "), "every one, on the machine's defaults")
}

func describeProfilePlaces(p api.ProfilePlaces) string {
	var out []string
	if p.AllComputers {
		every := "every computer"
		if len(p.AccountPools) > 0 {
			every += " and the account's pools (" + strings.Join(p.AccountPools, ", ") + ")"
		}
		out = append(out, every)
	}
	out = append(out, p.Allowed...)
	return strings.Join(out, ", ") + "; new agents go to " + p.Default
}

// describePlaces lists every place, a hub's pools under it.
func describePlaces(places api.Places) string {
	var b strings.Builder
	state := func(state, problem string) string {
		if problem != "" {
			return state + " (" + problem + ")"
		}
		return state
	}
	users := func(profiles []api.PlaceProfile, projects []api.PlaceProject) string {
		var in []string
		for _, a := range profiles {
			in = append(in, a.Name)
		}
		s := "in no profile"
		if len(in) > 0 {
			s = "in " + strings.Join(in, ", ")
		}
		in = nil
		for _, p := range projects {
			in = append(in, p.Name)
		}
		if len(in) > 0 {
			s += "; chosen by the projects " + strings.Join(in, ", ")
		}
		return s
	}
	for _, p := range places.Places {
		if p.Kind == api.PlaceKindHub {
			on := ""
			if p.AccountHub != "" {
				on = " (" + p.AccountName + ", on the AgentBox Connect account)"
			}
			fmt.Fprintf(&b, "- hub %s%s: %s\n", p.Name, on, state(p.State, p.Error))
			for _, pl := range p.Pools {
				fmt.Fprintf(&b, "  - %s: ", pl.ID)
				if d := poolDescriptor(pl.Info); d != "" {
					b.WriteString(d)
				} else {
					b.WriteString(state(pl.State, ""))
				}
				b.WriteString("; " + users(pl.Profiles, pl.Projects) + "\n")
			}
			continue
		}
		fmt.Fprintf(&b, "- %s: %s", p.ID, p.Name)
		switch {
		case p.Self:
			b.WriteString(", this computer")
		case p.From == api.MachineFromConnect:
			b.WriteString(", on AgentBox Connect")
		case p.From == api.MachineFromHub:
			b.WriteString(", on the hub account")
		}
		b.WriteString(", " + state(p.State, p.Error))
		if p.Load != nil {
			fmt.Fprintf(&b, ", %d running, %d queued", p.Load.Running, p.Load.Queued)
		}
		b.WriteString("; " + users(p.Profiles, p.Projects) + "\n")
	}
	for _, e := range places.Errors {
		b.WriteString("Not everything is listed: " + e + "\n")
	}
	return b.String()
}
