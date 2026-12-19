//! AI accounts and account profiles (#1067, #1074), when there's no
//! upstream: GET /v1/auth signs Claude Code, Codex, Gemini CLI and two
//! OpenCode providers in with a few accounts each; the profiles are
//! internal/state/accountprofiles.go's, kept in memory:
//! GET/POST /v1/auth/account-profiles, PATCH/DELETE …/{id} and
//! POST …/{id}/projects. A project reads its accounts through its profile
//! except for the tools it overrides (dress, as Project.useProfile), and
//! PATCH /v1/projects/{p} sets its profile, overrides and own accounts.
//!
//! "Default" is new projects' profile and every neighbour's; the project
//! uses "Client work", which limits Claude Code to work and Codex to its
//! ChatGPT sign-in, and chooses its own Codex accounts.
//!
//! GET /v1/projects/{p}/credentials says what each of the project's agents'
//! tools runs on (toolcredential.go), read from the fleet.
use std::collections::{BTreeMap, HashMap};
use std::sync::Mutex;

use agentbox_api::*;
use bytes::Bytes;
use http_body_util::{BodyExt, Full};
use hyper::body::Incoming;
use hyper::{Method, Request, Response, StatusCode};

use crate::{Body, Fake, json, not_found};

const TOOLS: [&str; 6] = ["claude", "codex", "cursor", "gemini", "copilot", "opencode"];

/// A project's own account columns, and what it chose.
#[derive(Clone, Default)]
struct Own {
    profile: i64,
    overrides: Vec<String>,
    /// Its own columns, as a profile's fields (its id and name unused).
    columns: AccountProfile,
}

struct State {
    profiles: Vec<AccountProfile>,
    next: i64,
    projects: HashMap<String, Own>,
}

static STATE: Mutex<Option<State>> = Mutex::new(None);

fn with<T>(fake: &Fake, f: impl FnOnce(&mut State) -> T) -> T {
    let mut kept = STATE.lock().unwrap();
    let st = kept.get_or_insert_with(|| {
        let mut work = AccountProfile {
            id: 2,
            name: "Client work".into(),
            claude_account: "work".into(),
            ..Default::default()
        };
        work.allowed_accounts.insert("claude".into(), vec!["work".into()]);
        work.allowed_accounts.insert("codex".into(), vec!["work".into()]);
        let mut own = Own {
            profile: 2,
            overrides: vec!["codex".into()],
            ..Default::default()
        };
        own.columns.codex_account = "ci".into();
        own.columns.allowed_accounts.insert("codex".into(), vec!["work".into(), "ci".into()]);
        State {
            profiles: vec![
                AccountProfile {
                    id: 1,
                    name: "Default".into(),
                    default: true,
                    ..Default::default()
                },
                work,
            ],
            next: 3,
            projects: HashMap::from([(fake.opts.project.clone(), own)]),
        }
    });
    f(st)
}

/// auth is GET /v1/auth: a few accounts for most tools.
pub fn auth() -> AuthStatus {
    let tool = |tool: &str, name: &str, default: bool, kind: &str, email: &str| ToolAccount {
        tool: tool.into(),
        name: name.into(),
        default,
        kind: kind.into(),
        email: email.into(),
        saved_at: "2026-11-02T09:14:00Z".into(),
        ..Default::default()
    };
    let opencode = |provider: &str, name: &str, default: bool| ToolAccount {
        provider: provider.into(),
        ..tool("opencode", name, default, "apikey", "")
    };
    let claude = |name: &str, default: bool| ClaudeAccount {
        name: name.into(),
        default,
        saved_at: "2026-11-02T09:14:00Z".into(),
        ..Default::default()
    };
    AuthStatus {
        claude: true,
        claude_accounts: vec![claude("default", true), claude("work", false), claude("personal", false)],
        codex: true,
        codex_accounts: vec![
            tool("codex", "work", true, "chatgpt", "dev@acme.dev"),
            tool("codex", "ci", false, "apikey", ""),
        ],
        gemini: true,
        gemini_accounts: vec![tool("gemini", "personal", true, "google", "me@gmail.com")],
        opencode: true,
        open_code_accounts: vec![
            opencode("anthropic", "default", true),
            opencode("openai", "team", true),
            opencode("openai", "sandbox", false),
        ],
        github: true,
        github_accounts: crate::asks::github_accounts(),
        ..Default::default()
    }
}

/// names are every project this fake answers for.
fn names(fake: &Fake) -> Vec<String> {
    let mut out = vec![fake.opts.project.clone()];
    out.extend(fake.opts.neighbours.iter().map(|(n, _)| n.clone()));
    out
}

fn tool_of(key: &str) -> &str {
    key.split('/').next().unwrap_or(key)
}

fn profile_of<'a>(st: &'a State, own: &Own) -> &'a AccountProfile {
    st.profiles
        .iter()
        .find(|p| p.id == own.profile)
        .or_else(|| st.profiles.iter().find(|p| p.default))
        .expect("a default profile")
}

/// effective is a project's accounts as they read: its profile's, but for
/// the tools it overrides.
fn effective(st: &State, own: &Own) -> AccountProfile {
    let profile = profile_of(st, own);
    let mine = |tool: &str| own.overrides.iter().any(|t| t == tool);
    let pick = |tool: &str, a: &String, b: &String| if mine(tool) { a.clone() } else { b.clone() };
    let c = &own.columns;
    let mut allowed = BTreeMap::new();
    for (k, l) in &c.allowed_accounts {
        if mine(tool_of(k)) {
            allowed.insert(k.clone(), l.clone());
        }
    }
    for (k, l) in &profile.allowed_accounts {
        if !mine(tool_of(k)) {
            allowed.insert(k.clone(), l.clone());
        }
    }
    AccountProfile {
        id: profile.id,
        name: profile.name.clone(),
        claude_account: pick("claude", &c.claude_account, &profile.claude_account),
        codex_account: pick("codex", &c.codex_account, &profile.codex_account),
        cursor_account: pick("cursor", &c.cursor_account, &profile.cursor_account),
        gemini_account: pick("gemini", &c.gemini_account, &profile.gemini_account),
        copilot_account: pick("copilot", &c.copilot_account, &profile.copilot_account),
        open_code_accounts: if mine("opencode") {
            c.open_code_accounts.clone()
        } else {
            profile.open_code_accounts.clone()
        },
        allowed_accounts: allowed,
        ..Default::default()
    }
}

/// dress gives a project its accounts, through its profile.
pub fn dress(p: &mut Project, fake: &Fake) {
    if fake.opts.upstream.is_some() {
        return;
    }
    with(fake, |st| {
        let own = st.projects.get(&p.name).cloned().unwrap_or_default();
        let e = effective(st, &own);
        p.account_profile = e.id;
        p.account_profile_name = e.name;
        p.account_overrides = own.overrides;
        p.claude_account = e.claude_account;
        p.codex_account = e.codex_account;
        p.cursor_account = e.cursor_account;
        p.gemini_account = e.gemini_account;
        p.copilot_account = e.copilot_account;
        p.open_code_accounts = e.open_code_accounts;
        p.claude_accounts = e.allowed_accounts.get("claude").cloned().unwrap_or_default();
        p.allowed_accounts = e.allowed_accounts;
    })
}

/// listed is the profiles with the projects using each.
fn listed(st: &State, all: &[String]) -> Vec<AccountProfile> {
    let default = st.profiles.iter().find(|p| p.default).map_or(1, |p| p.id);
    st.profiles
        .iter()
        .map(|p| {
            let mut p = p.clone();
            p.projects = all
                .iter()
                .filter(|n| st.projects.get(*n).map_or(default, |o| o.profile) == p.id)
                .cloned()
                .collect();
            p.projects.sort();
            p
        })
        .collect()
}

fn error(status: StatusCode, text: String) -> Response<Body> {
    json(
        status,
        &ApiError {
            error: text,
            ..Default::default()
        },
    )
}

/// set_lists applies allowedAccounts: an empty list allows every account.
fn set_lists(into: &mut BTreeMap<String, Vec<String>>, from: BTreeMap<String, Vec<String>>) {
    for (k, l) in from {
        if l.is_empty() {
            into.remove(&k);
        } else {
            into.insert(k, l);
        }
    }
}

pub async fn route(
    fake: &Fake,
    req: Request<Incoming>,
) -> Result<Response<Body>, Box<Request<Incoming>>> {
    if fake.opts.upstream.is_some() {
        return Err(Box::new(req));
    }
    let path = req.uri().path().to_string();
    let parts: Vec<&str> = path.trim_matches('/').split('/').collect();
    let method = req.method().clone();
    let all = names(fake);
    let ours = matches!(parts.as_slice(), ["v1", "auth", "account-profiles", ..])
        || (method == Method::GET && parts.as_slice() == ["v1", "auth"])
        || (method == Method::PATCH
            && matches!(parts.as_slice(), ["v1", "projects", p] if all.iter().any(|n| n == p)))
        || (method == Method::GET
            && matches!(parts.as_slice(), ["v1", "projects", p, "credentials"] if fake.is_fake(p)));
    if !ours {
        return Err(Box::new(req));
    }
    let body: Bytes = req
        .into_body()
        .collect()
        .await
        .map(|b| b.to_bytes())
        .unwrap_or_default();
    let id_of = |s: &str| s.parse::<i64>().unwrap_or(0);
    Ok(match (method, parts.as_slice()) {
        (Method::GET, ["v1", "auth"]) => json(StatusCode::OK, &auth()),
        (Method::GET, ["v1", "auth", "account-profiles"]) => {
            json(StatusCode::OK, &with(fake, |st| listed(st, &all)))
        }
        (Method::POST, ["v1", "auth", "account-profiles"]) => {
            let req: CreateAccountProfileRequest = serde_json::from_slice(&body).unwrap_or_default();
            let name = req.name.trim().to_string();
            with(fake, |st| {
                if name.is_empty() {
                    return error(StatusCode::BAD_REQUEST, "a profile needs a name".into());
                }
                if st.profiles.iter().any(|p| p.name.eq_ignore_ascii_case(&name)) {
                    return error(StatusCode::CONFLICT, format!("there's already a profile named {name:?}"));
                }
                let mut made = match st.profiles.iter().find(|p| p.id == req.from) {
                    Some(from) => from.clone(),
                    None => AccountProfile::default(),
                };
                made.id = st.next;
                made.name = name;
                made.default = false;
                made.projects = vec![];
                st.next += 1;
                st.profiles.push(made.clone());
                json(StatusCode::CREATED, &made)
            })
        }
        (Method::PATCH, ["v1", "auth", "account-profiles", id]) => {
            let req: UpdateAccountProfileRequest = serde_json::from_slice(&body).unwrap_or_default();
            let id = id_of(id);
            with(fake, |st| {
                if let Some(name) = &req.name
                    && st.profiles.iter().any(|p| p.id != id && p.name.eq_ignore_ascii_case(name.trim()))
                {
                    return error(StatusCode::CONFLICT, format!("there's already a profile named {name:?}"));
                }
                let Some(p) = st.profiles.iter_mut().find(|p| p.id == id) else {
                    return error(StatusCode::NOT_FOUND, format!("no account profile {id}"));
                };
                if let Some(n) = req.name {
                    p.name = n.trim().to_string();
                }
                for (field, set) in [
                    (&mut p.claude_account, req.claude_account),
                    (&mut p.codex_account, req.codex_account),
                    (&mut p.cursor_account, req.cursor_account),
                    (&mut p.gemini_account, req.gemini_account),
                    (&mut p.copilot_account, req.copilot_account),
                ] {
                    if let Some(v) = set {
                        *field = v;
                    }
                }
                if let Some(m) = req.open_code_accounts {
                    p.open_code_accounts = m;
                }
                set_lists(&mut p.allowed_accounts, req.allowed_accounts);
                let out = listed(st, &all).into_iter().find(|p| p.id == id).unwrap_or_default();
                json(StatusCode::OK, &out)
            })
        }
        (Method::DELETE, ["v1", "auth", "account-profiles", id]) => {
            let id = id_of(id);
            with(fake, |st| {
                match st.profiles.iter().find(|p| p.id == id) {
                    None => return error(StatusCode::NOT_FOUND, format!("no account profile {id}")),
                    Some(p) if p.default => {
                        return error(StatusCode::CONFLICT, "new projects get the default profile: it can't be deleted".into());
                    }
                    _ => {}
                }
                let default = st.profiles.iter().find(|p| p.default).map_or(1, |p| p.id);
                for own in st.projects.values_mut().filter(|o| o.profile == id) {
                    own.profile = default;
                }
                st.profiles.retain(|p| p.id != id);
                Response::builder()
                    .status(StatusCode::NO_CONTENT)
                    .body(Full::new(Bytes::new()).boxed())
                    .unwrap()
            })
        }
        (Method::POST, ["v1", "auth", "account-profiles", id, "projects"]) => {
            let req: AssignAccountProfileRequest = serde_json::from_slice(&body).unwrap_or_default();
            let id = id_of(id);
            with(fake, |st| {
                if !st.profiles.iter().any(|p| p.id == id) {
                    return error(StatusCode::NOT_FOUND, format!("no account profile {id}"));
                }
                for name in req.projects {
                    st.projects.entry(name).or_default().profile = id;
                }
                Response::builder()
                    .status(StatusCode::NO_CONTENT)
                    .body(Full::new(Bytes::new()).boxed())
                    .unwrap()
            })
        }
        (Method::PATCH, ["v1", "projects", p]) => {
            let req: UpdateProjectRequest = serde_json::from_slice(&body).unwrap_or_default();
            if let Some(placement) = req.placement.clone() {
                crate::pools::set_placement(placement);
            }
            let bad = with(fake, |st| patch_project(st, p, req));
            if let Some(e) = bad {
                return Ok(error(StatusCode::BAD_REQUEST, e));
            }
            let mut out = Project {
                name: p.to_string(),
                display_name: p.to_string(),
                pull_requests: fake.is_fake(p),
                ..Default::default()
            };
            crate::pools::project(&mut out, fake);
            dress(&mut out, fake);
            json(StatusCode::OK, &out)
        }
        (Method::GET, ["v1", "projects", p, "credentials"]) => {
            let fleet = fake.fleet.lock().unwrap().clone();
            let out: Vec<ToolCredential> = fleet
                .iter()
                .filter(|a| a.project == *p && !a.ai.is_empty())
                .map(|a| credential(a))
                .collect();
            json(StatusCode::OK, &out)
        }
        _ => not_found(&path),
    })
}

/// credential is what an agent's tool runs on: Claude Code on its
/// account's token, the others on their own sign-in, nothing when stopped.
fn credential(a: &FleetAgent) -> ToolCredential {
    let running = a.state == "running";
    let mut c = ToolCredential {
        agent: a.r#ref.clone(),
        tool: a.ai.clone(),
        running,
        ..Default::default()
    };
    if !running {
        return c;
    }
    match a.ai.as_str() {
        "claude" => {
            c.variable = "CLAUDE_CODE_OAUTH_TOKEN".into();
            c.account = if a.claude_account.is_empty() {
                "default".into()
            } else {
                a.claude_account.clone()
            };
        }
        "codex" => c.account = a.codex_account.clone(),
        _ => {}
    }
    c
}

/// patch_project applies UpdateProjectRequest's account fields, as the
/// daemon's project setters and updateProjectAccountProfile do.
fn patch_project(st: &mut State, name: &str, req: UpdateProjectRequest) -> Option<String> {
    let own = st.projects.get(name).cloned().unwrap_or_default();
    let mut next = own.clone();
    // A tool a project starts overriding keeps what it read from its
    // profile until it's changed.
    let take = |next: &mut Own, st: &State, tools: &[&str]| {
        let e = effective(st, next);
        for tool in tools {
            if next.overrides.iter().any(|t| t == tool) {
                continue;
            }
            match *tool {
                "claude" => next.columns.claude_account = e.claude_account.clone(),
                "codex" => next.columns.codex_account = e.codex_account.clone(),
                "cursor" => next.columns.cursor_account = e.cursor_account.clone(),
                "gemini" => next.columns.gemini_account = e.gemini_account.clone(),
                "copilot" => next.columns.copilot_account = e.copilot_account.clone(),
                _ => next.columns.open_code_accounts = e.open_code_accounts.clone(),
            }
            next.columns.allowed_accounts.retain(|k, _| tool_of(k) != *tool);
            for (k, l) in &e.allowed_accounts {
                if tool_of(k) == *tool {
                    next.columns.allowed_accounts.insert(k.clone(), l.clone());
                }
            }
            next.overrides.push(tool.to_string());
        }
        next.overrides.sort();
    };
    if let Some(list) = &req.account_overrides {
        if let Some(bad) = list.iter().find(|t| !TOOLS.contains(&t.as_str())) {
            return Some(format!("{bad:?} isn't a tool a project can choose accounts for"));
        }
        let starting: Vec<&str> = list.iter().map(String::as_str).collect();
        take(&mut next, st, &starting);
        next.overrides.retain(|t| list.contains(t));
    }
    if let Some(id) = req.account_profile {
        next.profile = id;
    }
    let mut touched: Vec<&str> = Vec::new();
    for (tool, set) in [
        ("claude", &req.claude_account),
        ("codex", &req.codex_account),
        ("cursor", &req.cursor_account),
        ("gemini", &req.gemini_account),
        ("copilot", &req.copilot_account),
    ] {
        if set.is_some() {
            touched.push(tool);
        }
    }
    if req.open_code_accounts.is_some() {
        touched.push("opencode");
    }
    for k in req.allowed_accounts.keys() {
        let tool = TOOLS.iter().find(|t| **t == tool_of(k)).copied().unwrap_or("opencode");
        touched.push(tool);
    }
    take(&mut next, st, &touched);
    for (field, set) in [
        (&mut next.columns.claude_account, req.claude_account),
        (&mut next.columns.codex_account, req.codex_account),
        (&mut next.columns.cursor_account, req.cursor_account),
        (&mut next.columns.gemini_account, req.gemini_account),
        (&mut next.columns.copilot_account, req.copilot_account),
    ] {
        if let Some(v) = set {
            *field = v;
        }
    }
    if let Some(m) = req.open_code_accounts {
        next.columns.open_code_accounts = m;
    }
    set_lists(&mut next.columns.allowed_accounts, req.allowed_accounts);
    st.projects.insert(name.to_string(), next);
    None
}
