package state

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"agentbox/internal/trace"
)

// The Codex, OpenCode and Cursor accounts projects, agents and leads' chats
// name (credentials/toolaccounts.go). Codex's and Cursor's are one name each,
// like a Claude Code account; OpenCode's are one per provider, an AccountMap.

// AccountMap names an account per key: OpenCode's provider → account, or a
// lead chat's tool → account. A key with an empty account isn't kept.
type AccountMap map[string]string

// ParseAccountMap reads the "key=account,…" a column holds; nil for none.
func ParseAccountMap(s string) AccountMap {
	var m AccountMap
	for _, pair := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && k != "" && v != "" {
			if m == nil {
				m = AccountMap{}
			}
			m[k] = v
		}
	}
	return m
}

// String is the map as a column holds it, by key.
func (m AccountMap) String() string {
	var pairs []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if m[k] != "" {
			pairs = append(pairs, k+"="+m[k])
		}
	}
	return strings.Join(pairs, ",")
}

// Clean is the map without its empty accounts, never nil.
func (m AccountMap) Clean() AccountMap {
	out := AccountMap{}
	for k, v := range m {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// toolColumn is the column of projects and agents that names a tool's account.
func toolColumn(tool string) (string, error) {
	switch tool {
	case "codex":
		return "codex_account", nil
	case "opencode":
		return "opencode_accounts", nil
	case "cursor":
		return "cursor_account", nil
	case "gemini":
		return "gemini_account", nil
	case "copilot":
		return "copilot_account", nil
	}
	return "", fmt.Errorf("%q has no accounts: use codex, opencode, cursor, gemini or copilot", tool)
}

// SetProjectToolAccount picks the Codex, Cursor, Gemini CLI or Copilot account a project's new
// agents and its lead use; "" for the machine's default.
func (s *Store) SetProjectToolAccount(ctx context.Context, name, tool, account string) error {
	if tool == "opencode" {
		return fmt.Errorf("OpenCode's accounts are per provider: use SetProjectOpenCodeAccounts")
	}
	col, err := toolColumn(tool)
	if err != nil {
		return err
	}
	if account != "" {
		p, err := s.Project(ctx, name)
		if err != nil {
			return err
		}
		if !p.Allowed.Allows(tool, account) {
			return notAllowed(p, tool, account)
		}
	}
	p, err := s.Project(ctx, name)
	if err != nil {
		return err
	}
	if err := s.updateProject(ctx, p.Name, `UPDATE projects SET `+col+` = ? WHERE name = ?`, account, p.Name); err != nil {
		return err
	}
	return s.overrideTools(ctx, p, tool)
}

// SetProjectOpenCodeAccounts picks a project's OpenCode account for each
// provider; a provider left out gets its default.
func (s *Store) SetProjectOpenCodeAccounts(ctx context.Context, name string, accounts AccountMap) error {
	p, err := s.Project(ctx, name)
	if err != nil {
		return err
	}
	for provider, account := range accounts.Clean() {
		if !p.Allowed.Allows(OpenCodeKey(provider), account) {
			return notAllowed(p, OpenCodeKey(provider), account)
		}
	}
	if err := s.updateProject(ctx, p.Name, `UPDATE projects SET opencode_accounts = ?, allowed_accounts = ? WHERE name = ?`, accounts.String(), p.Allowed.String(), p.Name); err != nil {
		return err
	}
	return s.overrideTools(ctx, p, "opencode")
}

// notAllowed refuses account as a project's default for key: the project
// may not use it.
func notAllowed(p Project, key, account string) error {
	return fmt.Errorf("%s may only use the %s accounts %s, not %q: allow it under Settings → AI accounts first",
		p.Name, key, strings.Join(p.Allowed[key], ", "), account)
}

func (s *Store) updateProject(ctx context.Context, name, query string, args ...any) error {
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("project %q: %w", name, ErrNotFound)
	}
	return nil
}

// SetAgentToolAccounts records the Codex, OpenCode, Cursor, Gemini CLI and
// GitHub Copilot CLI accounts whose logins an agent, or a lead, holds.
func (s *Store) SetAgentToolAccounts(ctx context.Context, project, name, codex string, opencode AccountMap, cursor, gemini, copilot string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET codex_account = ?, opencode_accounts = ?, cursor_account = ?, gemini_account = ?, copilot_account = ? WHERE project = ? AND name = ?`,
		codex, opencode.String(), cursor, gemini, copilot, project, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("agent %s/%s: %w", project, name, ErrNotFound)
	}
	return nil
}

// ToolAccountRename is what renaming a Codex, OpenCode or Cursor account
// carried over: the projects that named it, and the agents (leads included)
// that hold it, by project/name.
type ToolAccountRename struct {
	Projects []string
	Agents   []string
}

// RenameToolAccount carries every reference to a Codex, OpenCode (one
// provider's) or Cursor account over to its new name, in one transaction:
// projects', agents' and leads' chats' choices. move, when not nil, runs
// inside the transaction, where the credentials store renames the login, and
// an error from it undoes the whole rename.
func (s *Store) RenameToolAccount(ctx context.Context, tool, provider, old, name string, move func() error) (ToolAccountRename, error) {
	var done ToolAccountRename
	col, err := toolColumn(tool)
	if err != nil {
		return done, err
	}
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return done, err
	}
	defer func() { _ = tx.Rollback() }()

	// renamed is a column's value with the account renamed, and whether it
	// named it at all.
	renamed := func(value string) (string, bool) {
		if tool != "opencode" {
			return name, value == old
		}
		m := ParseAccountMap(value)
		if m[provider] != old {
			return value, false
		}
		m[provider] = name
		return m.String(), true
	}
	for _, table := range []struct{ name, query string }{
		{"projects", `SELECT name, '', ` + col + ` FROM projects ORDER BY name`},
		{"agents", `SELECT project, name, ` + col + ` FROM agents ORDER BY project, name`},
	} {
		rows, err := tx.QueryContext(ctx, table.query)
		if err != nil {
			return done, err
		}
		type change struct{ a, b, value string }
		var changes []change
		for rows.Next() {
			var a, b, value string
			if err := rows.Scan(&a, &b, &value); err != nil {
				_ = rows.Close()
				return done, err
			}
			if v, ok := renamed(value); ok {
				changes = append(changes, change{a, b, v})
			}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return done, err
		}
		for _, c := range changes {
			if table.name == "projects" {
				_, err = tx.ExecContext(ctx, `UPDATE projects SET `+col+` = ? WHERE name = ?`, c.value, c.a)
				done.Projects = append(done.Projects, c.a)
			} else {
				_, err = tx.ExecContext(ctx, `UPDATE agents SET `+col+` = ? WHERE project = ? AND name = ?`, c.value, c.a, c.b)
				done.Agents = append(done.Agents, c.a+"/"+c.b)
			}
			if err != nil {
				return done, err
			}
		}
	}
	// The projects that allow it by name allow it by its new one.
	key := tool
	if tool == "opencode" {
		key = OpenCodeKey(provider)
	}
	rows, err := tx.QueryContext(ctx, `SELECT name, allowed_accounts FROM projects WHERE allowed_accounts != '' ORDER BY name`)
	if err != nil {
		return done, err
	}
	allowed := map[string]string{}
	for rows.Next() {
		var project, value string
		if err := rows.Scan(&project, &value); err != nil {
			_ = rows.Close()
			return done, err
		}
		if lists, ok := ParseAccountLists(value).renamed(key, old, name); ok {
			allowed[project] = lists.String()
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return done, err
	}
	for _, project := range slices.Sorted(maps.Keys(allowed)) {
		if _, err := tx.ExecContext(ctx, `UPDATE projects SET allowed_accounts = ? WHERE name = ?`, allowed[project], project); err != nil {
			return done, err
		}
		if !slices.Contains(done.Projects, project) {
			done.Projects = append(done.Projects, project)
		}
	}
	// And the profiles that name it, with the projects that use them.
	profiled, err := renameInProfiles(ctx, tx, key, old, name)
	if err != nil {
		return done, err
	}
	for _, project := range profiled {
		if !slices.Contains(done.Projects, project) {
			done.Projects = append(done.Projects, project)
		}
	}
	if tool != "opencode" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM tool_limits WHERE tool = ? AND account = ?`, tool, name); err != nil {
			return done, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tool_limits SET account = ? WHERE tool = ? AND account = ?`, name, tool, old); err != nil {
			return done, err
		}
	}
	// A lead's composer may have chosen it (Chat.ToolAccounts); OpenCode's
	// isn't chosen there, so it has nothing to carry.
	if tool != "opencode" {
		rows, err := tx.QueryContext(ctx, `SELECT project, agent, tool_accounts FROM chats WHERE tool_accounts != ''`)
		if err != nil {
			return done, err
		}
		type change struct{ project, agent, value string }
		var changes []change
		for rows.Next() {
			var c change
			if err := rows.Scan(&c.project, &c.agent, &c.value); err != nil {
				_ = rows.Close()
				return done, err
			}
			m := ParseAccountMap(c.value)
			if m[tool] == old {
				m[tool] = name
				c.value = m.String()
				changes = append(changes, c)
			}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return done, err
		}
		for _, c := range changes {
			if _, err := tx.ExecContext(ctx, `UPDATE chats SET tool_accounts = ? WHERE project = ? AND agent = ?`, c.value, c.project, c.agent); err != nil {
				return done, err
			}
		}
	}
	if move != nil {
		if err := move(); err != nil {
			return ToolAccountRename{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ToolAccountRename{}, err
	}
	return done, nil
}

// AccountLists are the accounts a project's agents and its chat may use, per
// AI tool: a tool's name ("claude", "codex", "cursor", "gemini", "copilot"),
// or OpenCodeKey(provider) for one OpenCode provider's. A key with no list
// allows every account of it, which is what every project did before it chose.
// Settings → AI accounts is the one place that sets them.
type AccountLists map[string][]string

// OpenCodeKey is the AccountLists key of an OpenCode provider's accounts.
func OpenCodeKey(provider string) string { return "opencode/" + provider }

// ParseAccountLists reads the "key=a|b;key=c" projects.allowed_accounts holds.
func ParseAccountLists(s string) AccountLists {
	var l AccountLists
	for _, part := range strings.Split(s, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || k == "" {
			continue
		}
		var list []string
		for _, a := range strings.Split(v, "|") {
			if a = strings.TrimSpace(a); a != "" && !slices.Contains(list, a) {
				list = append(list, a)
			}
		}
		if len(list) > 0 {
			if l == nil {
				l = AccountLists{}
			}
			l[k] = list
		}
	}
	return l
}

// String is the lists as projects.allowed_accounts holds them, by key.
func (l AccountLists) String() string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(l)) {
		if len(l[k]) > 0 {
			parts = append(parts, k+"="+strings.Join(l[k], "|"))
		}
	}
	return strings.Join(parts, ";")
}

// Allows says whether account may be used for key: every account may when
// the key has no list.
func (l AccountLists) Allows(key, account string) bool {
	return len(l[key]) == 0 || slices.Contains(l[key], account)
}

// with is a copy of the lists with key's replaced; an empty list clears it.
func (l AccountLists) with(key string, list []string) AccountLists {
	out := AccountLists{}
	for k, v := range l {
		out[k] = slices.Clone(v)
	}
	delete(out, key)
	var clean []string
	for _, a := range list {
		if a = strings.TrimSpace(a); a != "" && !slices.Contains(clean, a) {
			clean = append(clean, a)
		}
	}
	if len(clean) > 0 {
		out[key] = clean
	}
	return out
}

// renamed is a copy of the lists with old renamed to name under key, and
// whether any list named it. A list that already holds name keeps one entry.
func (l AccountLists) renamed(key, old, name string) (AccountLists, bool) {
	if !slices.Contains(l[key], old) {
		return l, false
	}
	var list []string
	for _, a := range l[key] {
		if a == old {
			a = name
		}
		if !slices.Contains(list, a) {
			list = append(list, a)
		}
	}
	return l.with(key, list), true
}

// projectDefault is the account a project names as its default for key, ""
// for the machine's default.
func projectDefault(p Project, key string) string {
	switch key {
	case "claude":
		return p.ClaudeAccount
	case "codex":
		return p.CodexAccount
	case "cursor":
		return p.CursorAccount
	case "gemini":
		return p.GeminiAccount
	case "copilot":
		return p.CopilotAccount
	}
	if provider, ok := strings.CutPrefix(key, "opencode/"); ok {
		return p.OpenCodeAccounts[provider]
	}
	return ""
}

// ProjectAccountsChange is what SetProjectToolAccounts changes; nil leaves a
// part as it is.
type ProjectAccountsChange struct {
	// Defaults are the accounts of Codex, Cursor, Gemini CLI and Copilot
	// (by tool) a project's new agents and chat use, "" for the machine's.
	Defaults map[string]string
	// OpenCode replaces OpenCode's account per provider, when not nil.
	OpenCode AccountMap
	// Allowed replaces the lists of the keys it names (AccountLists); an
	// empty list allows every account. Claude Code's goes through
	// SetProjectClaudeAccounts, with the project's own account.
	Allowed map[string][]string
}

// SetProjectToolAccounts changes a project's other tools' defaults and
// allow-lists together, refusing a default its list (as changed) leaves out,
// so the app can allow an account and make it the default, or the reverse,
// in one step.
func (s *Store) SetProjectToolAccounts(ctx context.Context, name string, change ProjectAccountsChange) error {
	p, err := s.Project(ctx, name)
	if err != nil {
		return err
	}
	for tool, account := range change.Defaults {
		switch tool {
		case "codex":
			p.CodexAccount = account
		case "cursor":
			p.CursorAccount = account
		case "gemini":
			p.GeminiAccount = account
		case "copilot":
			p.CopilotAccount = account
		default:
			return fmt.Errorf("%q has no default account to set here: use codex, cursor, gemini or copilot", tool)
		}
	}
	if change.OpenCode != nil {
		p.OpenCodeAccounts = change.OpenCode.Clean()
	}
	for _, key := range slices.Sorted(maps.Keys(change.Allowed)) {
		tool, provider, _ := strings.Cut(key, "/")
		if key == "claude" || !slices.Contains([]string{"codex", "cursor", "gemini", "copilot", "opencode"}, tool) ||
			(tool == "opencode") != (provider != "") || strings.ContainsAny(key, "=;|") {
			return fmt.Errorf("%q isn't a tool whose accounts are allowed here: use codex, cursor, gemini, copilot or opencode/<provider>", key)
		}
		p.Allowed = p.Allowed.with(key, change.Allowed[key])
	}
	keys := []string{"codex", "cursor", "gemini", "copilot"}
	for provider := range p.OpenCodeAccounts {
		keys = append(keys, OpenCodeKey(provider))
	}
	for _, key := range keys {
		if def := projectDefault(p, key); def != "" && !p.Allowed.Allows(key, def) {
			return fmt.Errorf("%s uses %q by default for %s, so it must stay allowed: make one of %s its default first",
				name, def, key, strings.Join(p.Allowed[key], ", "))
		}
	}
	// The tools it changed become the project's own rather than its
	// profile's (accountprofiles.go).
	var tools []string
	for tool := range change.Defaults {
		tools = append(tools, tool)
	}
	if change.OpenCode != nil {
		tools = append(tools, "opencode")
	}
	for key := range change.Allowed {
		tool, _, _ := strings.Cut(key, "/")
		tools = append(tools, tool)
	}
	if err := s.updateProject(ctx, p.Name, `UPDATE projects SET codex_account = ?, cursor_account = ?, gemini_account = ?, copilot_account = ?,
		opencode_accounts = ?, allowed_accounts = ? WHERE name = ?`,
		p.CodexAccount, p.CursorAccount, p.GeminiAccount, p.CopilotAccount, p.OpenCodeAccounts.String(), p.Allowed.String(), p.Name); err != nil {
		return err
	}
	return s.overrideTools(ctx, p, tools...)
}
