//! lib/accountMatrix.ts: which accounts a project, or an account profile,
//! may use, and which is its default, per AI tool. A tool is keyed as the
//! daemon keys allowedAccounts: its name, or "opencode/<provider>" for one
//! OpenCode provider's accounts. A key with no list allows every account,
//! those added later included.
use std::collections::BTreeMap;

use agentbox_api::{AccountProfile, Project, UpdateAccountProfileRequest, UpdateProjectRequest};

/// An account as the matrix needs it: its name, and whether it is the
/// machine's default for its tool.
#[derive(Clone, Debug, PartialEq)]
pub(super) struct MatrixAccount {
    pub name: String,
    pub default: bool,
}

/// Choices are what a project, or an account profile, says about its
/// accounts: both have the same fields, so one set of helpers draws and
/// changes either.
#[derive(Clone, Debug, Default, PartialEq)]
pub(super) struct Choices {
    pub claude: String,
    pub codex: String,
    pub cursor: String,
    pub gemini: String,
    pub copilot: String,
    pub open_code: BTreeMap<String, String>,
    pub allowed: BTreeMap<String, Vec<String>>,
    /// A project's Claude Code allow-list as it was kept before
    /// allowedAccounts; a profile has none.
    pub claude_accounts: Option<Vec<String>>,
}

impl Choices {
    pub fn of_project(p: &Project) -> Self {
        Self {
            claude: p.claude_account.clone(),
            codex: p.codex_account.clone(),
            cursor: p.cursor_account.clone(),
            gemini: p.gemini_account.clone(),
            copilot: p.copilot_account.clone(),
            open_code: p.open_code_accounts.clone(),
            allowed: p.allowed_accounts.clone(),
            claude_accounts: Some(p.claude_accounts.clone()),
        }
    }

    pub fn of_profile(p: &AccountProfile) -> Self {
        Self {
            claude: p.claude_account.clone(),
            codex: p.codex_account.clone(),
            cursor: p.cursor_account.clone(),
            gemini: p.gemini_account.clone(),
            copilot: p.copilot_account.clone(),
            open_code: p.open_code_accounts.clone(),
            allowed: p.allowed_accounts.clone(),
            claude_accounts: None,
        }
    }

    /// write_project puts these choices back on a project.
    pub fn write_project(&self, p: &mut Project) {
        p.claude_account = self.claude.clone();
        p.codex_account = self.codex.clone();
        p.cursor_account = self.cursor.clone();
        p.gemini_account = self.gemini.clone();
        p.copilot_account = self.copilot.clone();
        p.open_code_accounts = self.open_code.clone();
        p.allowed_accounts = self.allowed.clone();
        if let Some(c) = &self.claude_accounts {
            p.claude_accounts = c.clone();
        }
    }

    pub fn write_profile(&self, p: &mut AccountProfile) {
        p.claude_account = self.claude.clone();
        p.codex_account = self.codex.clone();
        p.cursor_account = self.cursor.clone();
        p.gemini_account = self.gemini.clone();
        p.copilot_account = self.copilot.clone();
        p.open_code_accounts = self.open_code.clone();
        p.allowed_accounts = self.allowed.clone();
    }
}

/// Patch is a change to Choices, as both UpdateProjectRequest and
/// UpdateAccountProfileRequest spell it.
#[derive(Clone, Debug, Default, PartialEq)]
pub(super) struct Patch {
    pub claude: Option<String>,
    pub codex: Option<String>,
    pub cursor: Option<String>,
    pub gemini: Option<String>,
    pub copilot: Option<String>,
    pub open_code: Option<BTreeMap<String, String>>,
    pub allowed: BTreeMap<String, Vec<String>>,
}

impl Patch {
    pub fn project_request(&self) -> UpdateProjectRequest {
        UpdateProjectRequest {
            claude_account: self.claude.clone(),
            codex_account: self.codex.clone(),
            cursor_account: self.cursor.clone(),
            gemini_account: self.gemini.clone(),
            copilot_account: self.copilot.clone(),
            open_code_accounts: self.open_code.clone(),
            allowed_accounts: self.allowed.clone(),
            ..Default::default()
        }
    }

    pub fn profile_request(&self) -> UpdateAccountProfileRequest {
        UpdateAccountProfileRequest {
            claude_account: self.claude.clone(),
            codex_account: self.codex.clone(),
            cursor_account: self.cursor.clone(),
            gemini_account: self.gemini.clone(),
            copilot_account: self.copilot.clone(),
            open_code_accounts: self.open_code.clone(),
            allowed_accounts: self.allowed.clone(),
            ..Default::default()
        }
    }

    /// tools are the tools this patch changes, as accountOverrides names
    /// them: what a project's own save makes its own.
    pub fn tools(&self) -> Vec<String> {
        let mut out: Vec<String> = self.allowed.keys().map(|k| tool_of(k).to_string()).collect();
        for (tool, set) in [
            ("claude", &self.claude),
            ("codex", &self.codex),
            ("cursor", &self.cursor),
            ("gemini", &self.gemini),
            ("copilot", &self.copilot),
        ] {
            if set.is_some() {
                out.push(tool.into());
            }
        }
        if self.open_code.is_some() {
            out.push("opencode".into());
        }
        out.sort();
        out.dedup();
        out
    }
}

pub(super) fn allowed_list(c: &Choices, key: &str) -> Vec<String> {
    if let Some(l) = c.allowed.get(key) {
        return l.clone();
    }
    if key == "claude"
        && let Some(l) = &c.claude_accounts
    {
        return l.clone();
    }
    Vec::new()
}

pub(super) fn is_allowed(c: &Choices, key: &str, name: &str) -> bool {
    let list = allowed_list(c, key);
    list.is_empty() || list.iter().any(|n| n == name)
}

pub(super) fn provider_of(key: &str) -> Option<&str> {
    key.strip_prefix("opencode/")
}

/// own_default is the account the choices name as their default, "" for
/// the machine's.
pub(super) fn own_default(c: &Choices, key: &str) -> String {
    match key {
        "claude" => c.claude.clone(),
        "codex" => c.codex.clone(),
        "cursor" => c.cursor.clone(),
        "gemini" => c.gemini.clone(),
        "copilot" => c.copilot.clone(),
        _ => provider_of(key)
            .and_then(|p| c.open_code.get(p).cloned())
            .unwrap_or_default(),
    }
}

/// effective_default is the account new agents get when they name none, as
/// the daemon resolves it: the choices' own, else the machine's default
/// when allowed, else the first allowed.
pub(super) fn effective_default(c: &Choices, key: &str, accounts: &[MatrixAccount]) -> Option<String> {
    let own = own_default(c, key);
    if !own.is_empty() && accounts.iter().any(|a| a.name == own) {
        return Some(own);
    }
    let allowed: Vec<&MatrixAccount> = accounts.iter().filter(|a| is_allowed(c, key, &a.name)).collect();
    allowed
        .iter()
        .find(|a| a.default)
        .or(allowed.first())
        .map(|a| a.name.clone())
}

/// default_patch makes name the default for key.
pub(super) fn default_patch(c: &Choices, key: &str, name: &str) -> Patch {
    let name = Some(name.to_string());
    match key {
        "claude" => Patch { claude: name, ..Default::default() },
        "codex" => Patch { codex: name, ..Default::default() },
        "cursor" => Patch { cursor: name, ..Default::default() },
        "gemini" => Patch { gemini: name, ..Default::default() },
        "copilot" => Patch { copilot: name, ..Default::default() },
        _ => {
            let mut m = c.open_code.clone();
            m.insert(provider_of(key).unwrap_or_default().to_string(), name.unwrap_or_default());
            Patch { open_code: Some(m), ..Default::default() }
        }
    }
}

/// toggle_patch allows name, or stops allowing it: None when that would
/// leave no account of the tool. Every account allowed is stored as no
/// list, so accounts added later are allowed too. Taking away the own
/// default moves the default to the first account left.
pub(super) fn toggle_patch(c: &Choices, key: &str, accounts: &[MatrixAccount], name: &str) -> Option<Patch> {
    let current: Vec<&str> = accounts
        .iter()
        .filter(|a| is_allowed(c, key, &a.name))
        .map(|a| a.name.as_str())
        .collect();
    let next: Vec<String> = if current.contains(&name) {
        current.iter().filter(|n| **n != name).map(|n| n.to_string()).collect()
    } else {
        accounts
            .iter()
            .map(|a| a.name.as_str())
            .filter(|n| *n == name || current.contains(n))
            .map(String::from)
            .collect()
    };
    if next.is_empty() {
        return None;
    }
    let mut patch = Patch::default();
    let list = if next.len() == accounts.len() { Vec::new() } else { next.clone() };
    patch.allowed.insert(key.to_string(), list);
    if !next.iter().any(|n| n == name) && own_default(c, key) == name {
        let d = default_patch(c, key, &next[0]);
        patch.claude = d.claude;
        patch.codex = d.codex;
        patch.cursor = d.cursor;
        patch.gemini = d.gemini;
        patch.copilot = d.copilot;
        patch.open_code = d.open_code;
    }
    Some(patch)
}

/// apply_patch is the choices as they will be once the daemon has taken
/// patch: what a tick shows at once, before the save answers.
pub(super) fn apply_patch(c: &Choices, patch: &Patch) -> Choices {
    let mut next = c.clone();
    for (field, set) in [
        (&mut next.claude, &patch.claude),
        (&mut next.codex, &patch.codex),
        (&mut next.cursor, &patch.cursor),
        (&mut next.gemini, &patch.gemini),
        (&mut next.copilot, &patch.copilot),
    ] {
        if let Some(v) = set {
            *field = v.clone();
        }
    }
    if let Some(m) = &patch.open_code {
        next.open_code = m.clone();
    }
    for (key, list) in &patch.allowed {
        if list.is_empty() {
            next.allowed.remove(key);
        } else {
            next.allowed.insert(key.clone(), list.clone());
        }
    }
    if next.claude_accounts.is_some() {
        next.claude_accounts = Some(next.allowed.get("claude").cloned().unwrap_or_default());
    }
    next
}

/// tool_of is the tool a key belongs to, as accountOverrides names it.
pub(super) fn tool_of(key: &str) -> &str {
    key.split('/').next().unwrap_or(key)
}

/// through_profile is a project as it reads once it uses profile: every
/// tool it doesn't override takes the profile's choices, as the daemon
/// reads it.
pub(super) fn through_profile(p: &Project, profile: &AccountProfile) -> Project {
    let own = |tool: &str| p.account_overrides.iter().any(|t| t == tool);
    let mut allowed = BTreeMap::new();
    for (key, list) in &p.allowed_accounts {
        if own(tool_of(key)) {
            allowed.insert(key.clone(), list.clone());
        }
    }
    for (key, list) in &profile.allowed_accounts {
        if !own(tool_of(key)) {
            allowed.insert(key.clone(), list.clone());
        }
    }
    let pick = |tool: &str, mine: &String, theirs: &String| {
        if own(tool) { mine.clone() } else { theirs.clone() }
    };
    let mut out = p.clone();
    out.account_profile = profile.id;
    out.account_profile_name = profile.name.clone();
    out.claude_accounts = allowed.get("claude").cloned().unwrap_or_default();
    out.allowed_accounts = allowed;
    out.claude_account = pick("claude", &p.claude_account, &profile.claude_account);
    out.codex_account = pick("codex", &p.codex_account, &profile.codex_account);
    out.cursor_account = pick("cursor", &p.cursor_account, &profile.cursor_account);
    out.gemini_account = pick("gemini", &p.gemini_account, &profile.gemini_account);
    out.copilot_account = pick("copilot", &p.copilot_account, &profile.copilot_account);
    if !own("opencode") {
        out.open_code_accounts = profile.open_code_accounts.clone();
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn accounts(names: &[(&str, bool)]) -> Vec<MatrixAccount> {
        names
            .iter()
            .map(|(n, d)| MatrixAccount { name: n.to_string(), default: *d })
            .collect()
    }

    #[test]
    fn every_account_allowed_is_no_list() {
        let all = accounts(&[("work", true), ("personal", false)]);
        let mut c = Choices::default();
        c.allowed.insert("codex".into(), vec!["work".into()]);
        let p = toggle_patch(&c, "codex", &all, "personal").unwrap();
        assert_eq!(p.allowed.get("codex"), Some(&vec![]));
        let after = apply_patch(&c, &p);
        assert!(!after.allowed.contains_key("codex"));
        assert!(is_allowed(&after, "codex", "personal"));
    }

    #[test]
    fn the_last_account_stays() {
        let all = accounts(&[("work", true), ("personal", false)]);
        let mut c = Choices::default();
        c.allowed.insert("claude".into(), vec!["work".into()]);
        assert_eq!(toggle_patch(&c, "claude", &all, "work"), None);
    }

    #[test]
    fn taking_away_the_default_moves_it() {
        let all = accounts(&[("work", true), ("personal", false)]);
        let c = Choices { codex: "work".into(), ..Default::default() };
        let p = toggle_patch(&c, "codex", &all, "work").unwrap();
        assert_eq!(p.codex.as_deref(), Some("personal"));
        assert_eq!(p.allowed.get("codex"), Some(&vec!["personal".to_string()]));
    }

    #[test]
    fn the_default_is_the_own_then_the_machines_then_the_first() {
        let all = accounts(&[("a", false), ("b", true)]);
        let mut c = Choices::default();
        assert_eq!(effective_default(&c, "gemini", &all).as_deref(), Some("b"));
        c.allowed.insert("gemini".into(), vec!["a".into()]);
        assert_eq!(effective_default(&c, "gemini", &all).as_deref(), Some("a"));
        c.gemini = "b".into();
        assert_eq!(effective_default(&c, "gemini", &all).as_deref(), Some("b"));
    }

    #[test]
    fn opencode_is_per_provider() {
        let c = Choices::default();
        let p = default_patch(&c, "opencode/openai", "team");
        assert_eq!(p.open_code.unwrap().get("openai").map(String::as_str), Some("team"));
        assert_eq!(tool_of("opencode/openai"), "opencode");
    }

    #[test]
    fn a_project_reads_through_its_profile_but_for_its_own_tools() {
        let mut p = Project {
            codex_account: "mine".into(),
            claude_account: "old".into(),
            account_overrides: vec!["codex".into()],
            ..Default::default()
        };
        p.allowed_accounts.insert("codex".into(), vec!["mine".into()]);
        p.allowed_accounts.insert("claude".into(), vec!["old".into()]);
        let mut profile = AccountProfile { id: 2, name: "Work".into(), claude_account: "work".into(), ..Default::default() };
        profile.allowed_accounts.insert("codex".into(), vec!["theirs".into()]);
        let out = through_profile(&p, &profile);
        assert_eq!(out.account_profile, 2);
        assert_eq!(out.account_profile_name, "Work");
        assert_eq!(out.codex_account, "mine");
        assert_eq!(out.claude_account, "work");
        assert_eq!(out.allowed_accounts.get("codex"), Some(&vec!["mine".to_string()]));
        assert!(!out.allowed_accounts.contains_key("claude"));
        assert!(out.claude_accounts.is_empty());
    }

    #[test]
    fn a_patch_names_the_tools_it_touches() {
        let mut p = Patch { claude: Some("x".into()), ..Default::default() };
        p.allowed.insert("opencode/openai".into(), vec![]);
        assert_eq!(p.tools(), vec!["claude".to_string(), "opencode".to_string()]);
    }
}
