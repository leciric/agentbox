package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"agentbox/internal/trace"
)

// Account profiles: a named set of AI account choices across every tool, the
// account each tool's new agents and chat start on and the accounts they may
// use, that projects share instead of each choosing its own (Settings → AI
// accounts). It says where their agents may run too (places.go). A project uses one profile (Project.AccountProfile) and may
// choose a tool's accounts itself instead (Project.AccountOverrides): a
// project's ClaudeAccount, Allowed, CodexAccount and the rest are read back
// as its profile has them, except for the tools it overrides, which come from
// its own columns. Everything that resolves an account (agent.CheckLogin,
// ClaudeAccountFor, the lead's logins) reads those fields, so it goes through
// the profile without knowing there is one.

// AccountTools are the tools a profile chooses accounts for, and that a
// project can override one by one. OpenCode's is every provider's together.
var AccountTools = []string{"claude", "codex", "cursor", "gemini", "copilot", "opencode"}

// AccountProfile is one named set of account choices.
type AccountProfile struct {
	ID   int64
	Name string
	// Default marks the profile new projects get. It can't be removed.
	Default bool
	// The account each tool's new agents and chat use, "" for the machine's
	// default; OpenCode's per provider.
	ClaudeAccount, CodexAccount, CursorAccount, GeminiAccount, CopilotAccount string
	OpenCodeAccounts                                                          AccountMap
	// Allowed are the accounts each tool may use (AccountLists); a tool
	// with no list may use every account.
	Allowed AccountLists
	// Places is where its projects' agents may run (places.go).
	Places Places
}

const profileColumns = `id, name, is_default, claude_account, codex_account, cursor_account, gemini_account, copilot_account, opencode_accounts, allowed_accounts, all_computers, places, default_place`

type rowScanner interface{ Scan(...any) error }

// scanProfile reads a profile, with the account's pools (SetAccountPools).
func (s *Store) scanProfile(r rowScanner) (AccountProfile, error) {
	a, err := scanProfile(r)
	a.Places.AccountPools = s.accountPoolNames()
	return a, err
}

func scanProfile(r rowScanner) (AccountProfile, error) {
	var a AccountProfile
	var opencode, allowed, places string
	if err := r.Scan(&a.ID, &a.Name, &a.Default, &a.ClaudeAccount, &a.CodexAccount, &a.CursorAccount, &a.GeminiAccount, &a.CopilotAccount, &opencode, &allowed,
		&a.Places.AllComputers, &places, &a.Places.Default); err != nil {
		return AccountProfile{}, err
	}
	a.OpenCodeAccounts = ParseAccountMap(opencode)
	a.Allowed = ParseAccountLists(allowed)
	a.Places.Allowed = splitPlaces(places)
	return a, nil
}

// AccountProfiles lists every profile, the default first, then by name.
func (s *Store) AccountProfiles(ctx context.Context) ([]AccountProfile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+profileColumns+` FROM account_profiles ORDER BY is_default DESC, lower(name), id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AccountProfile
	for rows.Next() {
		a, err := s.scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) accountProfilesByID(ctx context.Context) (map[int64]AccountProfile, error) {
	list, err := s.AccountProfiles(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]AccountProfile, len(list))
	for _, a := range list {
		out[a.ID] = a
	}
	return out, nil
}

// AccountProfile finds a profile by its id.
func (s *Store) AccountProfile(ctx context.Context, id int64) (AccountProfile, error) {
	a, err := s.scanProfile(s.db.QueryRowContext(ctx, `SELECT `+profileColumns+` FROM account_profiles WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return AccountProfile{}, fmt.Errorf("account profile %d: %w", id, ErrNotFound)
	}
	return a, err
}

// AccountProfileNamed finds a profile by its name, in any case, or by its id
// written as a number.
func (s *Store) AccountProfileNamed(ctx context.Context, name string) (AccountProfile, error) {
	a, err := s.scanProfile(s.db.QueryRowContext(ctx, `SELECT `+profileColumns+` FROM account_profiles WHERE name = ? OR CAST(id AS TEXT) = ? ORDER BY name = ? DESC LIMIT 1`,
		strings.TrimSpace(name), strings.TrimSpace(name), strings.TrimSpace(name)))
	if errors.Is(err, sql.ErrNoRows) {
		return AccountProfile{}, fmt.Errorf("account profile %q: %w", name, ErrNotFound)
	}
	return a, err
}

// DefaultAccountProfile is the profile new projects get.
func (s *Store) DefaultAccountProfile(ctx context.Context) (AccountProfile, error) {
	a, err := s.scanProfile(s.db.QueryRowContext(ctx, `SELECT `+profileColumns+` FROM account_profiles WHERE is_default = 1 ORDER BY id LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return AccountProfile{}, fmt.Errorf("default account profile: %w", ErrNotFound)
	}
	return a, err
}

// AddAccountProfile makes a profile called name: a copy of from's choices
// when from isn't 0 (duplicating it), else one that chooses nothing: every
// account and every computer allowed, and no pool.
func (s *Store) AddAccountProfile(ctx context.Context, name string, from int64) (AccountProfile, error) {
	name = strings.TrimSpace(name)
	if err := checkProfileName(name); err != nil {
		return AccountProfile{}, err
	}
	a := AccountProfile{Places: Places{AllComputers: true, Default: PlaceLocal}}
	if from != 0 {
		var err error
		if a, err = s.AccountProfile(ctx, from); err != nil {
			return AccountProfile{}, err
		}
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO account_profiles (name, claude_account, codex_account, cursor_account, gemini_account, copilot_account, opencode_accounts, allowed_accounts,
			all_computers, places, default_place)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		name, a.ClaudeAccount, a.CodexAccount, a.CursorAccount, a.GeminiAccount, a.CopilotAccount, a.OpenCodeAccounts.String(), a.Allowed.String(),
		a.Places.AllComputers, strings.Join(a.Places.Allowed, ","), a.Places.Default)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return AccountProfile{}, fmt.Errorf("there's already a profile called %s: %w", name, ErrExists)
		}
		return AccountProfile{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return AccountProfile{}, err
	}
	return s.AccountProfile(ctx, id)
}

func checkProfileName(name string) error {
	if name == "" {
		return errors.New("a profile needs a name")
	}
	if len(name) > 80 {
		return errors.New("a profile's name can be at most 80 characters")
	}
	return nil
}

// ProfileChange is a change to a profile; nil leaves a part as it is.
type ProfileChange struct {
	Name     *string
	Accounts *AccountsChange
	Places   *PlacesChange
}

// ChangeAccountProfile changes a profile's name, accounts and places together:
// all of it, or none when any part is refused. A default its list (as changed)
// leaves out is.
func (s *Store) ChangeAccountProfile(ctx context.Context, id int64, change ProfileChange) error {
	a, err := s.AccountProfile(ctx, id)
	if err != nil {
		return err
	}
	if change.Name != nil {
		a.Name = strings.TrimSpace(*change.Name)
		if err := checkProfileName(a.Name); err != nil {
			return err
		}
	}
	if change.Accounts != nil {
		if err := a.changeAccounts(*change.Accounts); err != nil {
			return err
		}
	}
	if change.Places != nil {
		if a.Places, err = a.Places.with(*change.Places); err != nil {
			return err
		}
		if err := a.Places.checkDefault("the profile " + a.Name); err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx, `UPDATE account_profiles SET name = ?, claude_account = ?, codex_account = ?, cursor_account = ?, gemini_account = ?, copilot_account = ?,
		opencode_accounts = ?, allowed_accounts = ?, all_computers = ?, places = ?, default_place = ? WHERE id = ?`,
		a.Name, a.ClaudeAccount, a.CodexAccount, a.CursorAccount, a.GeminiAccount, a.CopilotAccount, a.OpenCodeAccounts.String(), a.Allowed.String(),
		a.Places.AllComputers, strings.Join(a.Places.Allowed, ","), a.Places.Default, id)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return fmt.Errorf("there's already a profile called %s: %w", a.Name, ErrExists)
	}
	return err
}

// RenameAccountProfile renames a profile.
func (s *Store) RenameAccountProfile(ctx context.Context, id int64, name string) error {
	return s.ChangeAccountProfile(ctx, id, ProfileChange{Name: &name})
}

// AccountsChange is what SetAccountProfileAccounts changes; nil leaves a part
// as it is.
type AccountsChange struct {
	// Defaults are the accounts, by tool (claude, codex, cursor, gemini,
	// copilot), new agents and chats start on, "" for the machine's default.
	Defaults map[string]string
	// OpenCode replaces OpenCode's account per provider, when not nil.
	OpenCode AccountMap
	// Allowed replaces the lists of the keys it names (AccountLists); an
	// empty list allows every account.
	Allowed map[string][]string
}

// SetAccountProfileAccounts changes a profile's defaults and allow-lists
// together, refusing a default its list (as changed) leaves out.
func (s *Store) SetAccountProfileAccounts(ctx context.Context, id int64, change AccountsChange) error {
	return s.ChangeAccountProfile(ctx, id, ProfileChange{Accounts: &change})
}

func (a *AccountProfile) changeAccounts(change AccountsChange) error {
	for tool, account := range change.Defaults {
		switch tool {
		case "claude":
			a.ClaudeAccount = account
		case "codex":
			a.CodexAccount = account
		case "cursor":
			a.CursorAccount = account
		case "gemini":
			a.GeminiAccount = account
		case "copilot":
			a.CopilotAccount = account
		default:
			return fmt.Errorf("%q has no default account: use claude, codex, cursor, gemini or copilot", tool)
		}
	}
	if change.OpenCode != nil {
		a.OpenCodeAccounts = change.OpenCode.Clean()
	}
	for _, key := range slices.Sorted(maps.Keys(change.Allowed)) {
		if err := checkAccountKey(key); err != nil {
			return err
		}
		a.Allowed = a.Allowed.with(key, change.Allowed[key])
	}
	return checkDefaultsAllowed(a.Name, a.asProject())
}

// checkAccountKey refuses what isn't an AccountLists key.
func checkAccountKey(key string) error {
	tool, provider, _ := strings.Cut(key, "/")
	if !slices.Contains(AccountTools, tool) || (tool == "opencode") != (provider != "") || strings.ContainsAny(key, "=;|,") {
		return fmt.Errorf("%q isn't a tool whose accounts are allowed: use claude, codex, cursor, gemini, copilot or opencode/<provider>", key)
	}
	return nil
}

// checkDefaultsAllowed refuses a default its tool's list leaves out.
func checkDefaultsAllowed(name string, p Project) error {
	keys := []string{"claude", "codex", "cursor", "gemini", "copilot"}
	for _, provider := range slices.Sorted(maps.Keys(p.OpenCodeAccounts)) {
		keys = append(keys, OpenCodeKey(provider))
	}
	for _, key := range keys {
		if def := projectDefault(p, key); def != "" && !p.Allowed.Allows(key, def) {
			return fmt.Errorf("%s uses %q by default for %s, so it must stay allowed: make one of %s its default first",
				name, def, key, strings.Join(p.Allowed[key], ", "))
		}
	}
	return nil
}

// asProject is the profile's choices on a Project, for what reads them there.
func (a AccountProfile) asProject() Project {
	return Project{Name: a.Name, ClaudeAccount: a.ClaudeAccount, CodexAccount: a.CodexAccount, CursorAccount: a.CursorAccount,
		GeminiAccount: a.GeminiAccount, CopilotAccount: a.CopilotAccount, OpenCodeAccounts: a.OpenCodeAccounts, Allowed: a.Allowed}
}

// RemoveAccountProfile removes a profile; the projects that used it move to
// the default profile, which is refused itself. It returns those projects.
func (s *Store) RemoveAccountProfile(ctx context.Context, id int64) ([]string, error) {
	a, err := s.AccountProfile(ctx, id)
	if err != nil {
		return nil, err
	}
	if a.Default {
		return nil, fmt.Errorf("%s is the profile new projects get, so it can't be removed", a.Name)
	}
	def, err := s.DefaultAccountProfile(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	moved, err := projectsOfProfile(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET account_profile = ? WHERE account_profile = ?`, def.ID, id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM account_profiles WHERE id = ?`, id); err != nil {
		return nil, err
	}
	return moved, tx.Commit()
}

func projectsOfProfile(ctx context.Context, q querier, id int64) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT name FROM projects WHERE account_profile = ? ORDER BY name`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// ProjectsOfAccountProfile are the projects (slugs) that use a profile.
func (s *Store) ProjectsOfAccountProfile(ctx context.Context, id int64) ([]string, error) {
	return projectsOfProfile(ctx, s.db, id)
}

// SetProjectsAccountProfile makes every project named use the profile, in one
// step; the tools each overrides stay its own.
func (s *Store) SetProjectsAccountProfile(ctx context.Context, id int64, projects []string) error {
	if _, err := s.AccountProfile(ctx, id); err != nil {
		return err
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, name := range projects {
		res, err := tx.ExecContext(ctx, `UPDATE projects SET account_profile = ? WHERE name = ?`, id, name)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("project %q: %w", name, ErrNotFound)
		}
	}
	return tx.Commit()
}

// SetProjectAccountOverrides sets the tools a project chooses accounts for
// itself rather than from its profile. A tool it starts overriding starts on
// what it had from the profile, so nothing changes until it is changed; one
// it stops overriding follows the profile again.
func (s *Store) SetProjectAccountOverrides(ctx context.Context, name string, tools []string) error {
	p, err := s.Project(ctx, name)
	if err != nil {
		return err
	}
	var clean []string
	for _, tool := range tools {
		tool = strings.TrimSpace(tool)
		if !slices.Contains(AccountTools, tool) {
			return fmt.Errorf("%q isn't a tool a project can choose accounts for: use %s", tool, strings.Join(AccountTools, ", "))
		}
		if !slices.Contains(clean, tool) {
			clean = append(clean, tool)
		}
	}
	slices.Sort(clean)
	// The columns get every tool's accounts as they read now, so a tool that
	// starts being overridden keeps them; the others' aren't read.
	return s.updateProject(ctx, p.Name, `UPDATE projects SET claude_account = ?, codex_account = ?, cursor_account = ?, gemini_account = ?, copilot_account = ?,
		opencode_accounts = ?, allowed_accounts = ?, account_overrides = ? WHERE name = ?`,
		p.ClaudeAccount, p.CodexAccount, p.CursorAccount, p.GeminiAccount, p.CopilotAccount, p.OpenCodeAccounts.String(), p.Allowed.String(),
		strings.Join(clean, ","), p.Name)
}

// overrideTools marks tools as a project's own after one of its account
// setters wrote them.
func (s *Store) overrideTools(ctx context.Context, p Project, tools ...string) error {
	own := slices.Clone(p.AccountOverrides)
	for _, tool := range tools {
		if !slices.Contains(own, tool) {
			own = append(own, tool)
		}
	}
	slices.Sort(own)
	return s.updateProject(ctx, p.Name, `UPDATE projects SET account_overrides = ? WHERE name = ?`, strings.Join(own, ","), p.Name)
}

// insertedOverrides are the tools a project being added names accounts for:
// the caller chose them for it, so they stay its own.
func insertedOverrides(p Project) []string {
	var out []string
	if p.ClaudeAccount != "" || len(insertedAllowed(p)["claude"]) > 0 {
		out = append(out, "claude")
	}
	for tool, account := range map[string]string{"codex": p.CodexAccount, "cursor": p.CursorAccount, "gemini": p.GeminiAccount, "copilot": p.CopilotAccount} {
		if account != "" || len(p.Allowed[tool]) > 0 {
			out = append(out, tool)
		}
	}
	opencode := len(p.OpenCodeAccounts.Clean()) > 0
	for key := range p.Allowed {
		opencode = opencode || strings.HasPrefix(key, "opencode/")
	}
	if opencode {
		out = append(out, "opencode")
	}
	slices.Sort(out)
	return out
}

// useProfile reads a project's accounts as its profile has them, except for
// the tools in overrides (its account_overrides column). A profile that is
// gone (zero) leaves every tool as the project's own columns have it.
func (p *Project) useProfile(a AccountProfile, overrides string) {
	p.AccountOverrides = nil
	for _, tool := range strings.Split(overrides, ",") {
		if tool = strings.TrimSpace(tool); slices.Contains(AccountTools, tool) && !slices.Contains(p.AccountOverrides, tool) {
			p.AccountOverrides = append(p.AccountOverrides, tool)
		}
	}
	if a.ID == 0 {
		return
	}
	p.AccountProfileName = a.Name
	own := func(tool string) bool { return slices.Contains(p.AccountOverrides, tool) }
	allowed := AccountLists{}
	for key, list := range p.Allowed {
		if tool, _, _ := strings.Cut(key, "/"); own(tool) {
			allowed[key] = list
		}
	}
	for key, list := range a.Allowed {
		if tool, _, _ := strings.Cut(key, "/"); !own(tool) {
			allowed[key] = slices.Clone(list)
		}
	}
	if len(allowed) == 0 {
		allowed = nil
	}
	p.Allowed = allowed
	if !own("claude") {
		p.ClaudeAccount = a.ClaudeAccount
	}
	if !own("codex") {
		p.CodexAccount = a.CodexAccount
	}
	if !own("cursor") {
		p.CursorAccount = a.CursorAccount
	}
	if !own("gemini") {
		p.GeminiAccount = a.GeminiAccount
	}
	if !own("copilot") {
		p.CopilotAccount = a.CopilotAccount
	}
	if !own("opencode") {
		p.OpenCodeAccounts = ParseAccountMap(a.OpenCodeAccounts.String())
	}
	p.ClaudeAccounts = p.Allowed["claude"]
}

// renameInProfiles carries a renamed account into every profile's default
// and list for key, inside a rename's transaction, and returns the projects
// that use a profile it changed.
func renameInProfiles(ctx context.Context, tx *trace.Tx, key, old, name string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+profileColumns+` FROM account_profiles ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var changed []AccountProfile
	for rows.Next() {
		a, err := scanProfile(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		lists, named := a.Allowed.renamed(key, old, name)
		a.Allowed = lists
		tool, provider, _ := strings.Cut(key, "/")
		if def := map[string]*string{"claude": &a.ClaudeAccount, "codex": &a.CodexAccount, "cursor": &a.CursorAccount,
			"gemini": &a.GeminiAccount, "copilot": &a.CopilotAccount}[tool]; def != nil && *def == old {
			*def, named = name, true
		}
		if tool == "opencode" && a.OpenCodeAccounts[provider] == old {
			a.OpenCodeAccounts[provider], named = name, true
		}
		if named {
			changed = append(changed, a)
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var projects []string
	for _, a := range changed {
		if _, err := tx.ExecContext(ctx, `UPDATE account_profiles SET claude_account = ?, codex_account = ?, cursor_account = ?, gemini_account = ?, copilot_account = ?,
			opencode_accounts = ?, allowed_accounts = ? WHERE id = ?`,
			a.ClaudeAccount, a.CodexAccount, a.CursorAccount, a.GeminiAccount, a.CopilotAccount, a.OpenCodeAccounts.String(), a.Allowed.String(), a.ID); err != nil {
			return nil, err
		}
		names, err := projectsOfProfile(ctx, tx, a.ID)
		if err != nil {
			return nil, err
		}
		projects = append(projects, names...)
	}
	return projects, nil
}
