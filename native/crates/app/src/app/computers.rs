//! Every AgentBox computer this app reaches, as one list
//! (desktop/src/renderer/lib/computers.ts): Settings → Computers and the
//! sidebar's computer switcher draw it, and pick from it. A computer is where
//! an AgentBox runs; how the app reaches it (its route) is a detail of the
//! computer, not a kind of its own:
//!
//!   - this: the AgentBox on this computer, reached on it.
//!   - connect: another computer of the AgentBox Connect account this one is
//!     signed in to, reached through this computer's daemon, which serves its
//!     API at /v1/connect/machines/<id>/api (Client::set_computer).
//!   - hub: an environment on a hub this app signed in to, reached through it.
//!   - server: an AgentBox server, the AgentBox a hub runs itself.
//!
//! The sources are read by the caller (settings/computers.rs); this file only
//! merges them, so the list's order and merging are tested without a window.
use agentbox_api::{ConnectMachine, HubEnvironment};
use agentbox_i18n::{t, tv};

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Kind {
    This,
    Connect,
    Hub,
    Server,
}

impl Kind {
    fn rank(self) -> u8 {
        match self {
            Kind::This => 0,
            Kind::Connect => 1,
            Kind::Hub | Kind::Server => 2,
        }
    }

    /// icon is Computers.tsx's kindIcon, in lucide's names.
    pub(crate) fn icon(self) -> &'static str {
        match self {
            Kind::This => "laptop",
            Kind::Connect => "monitor",
            Kind::Hub => "server",
            Kind::Server => "cloud",
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Route {
    Local,
    Connect,
    Hub,
}

#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Computer {
    /// key is unique in the list and stable across refreshes.
    pub key: String,
    pub kind: Kind,
    pub name: String,
    /// online is None when it can't be told.
    pub online: Option<bool>,
    pub route: Route,
    /// via is the host the route goes through: a Connect address or a hub.
    pub via: String,
    /// current: the computer this window manages.
    pub current: bool,
    pub hub: String,
    pub environment_id: String,
    pub connect_id: String,
    pub approval_code: String,
    pub last_seen: String,
}

impl Computer {
    fn new(key: String, kind: Kind, name: String, route: Route) -> Self {
        Self {
            key,
            kind,
            name,
            online: None,
            route,
            via: String::new(),
            current: false,
            hub: String::new(),
            environment_id: String::new(),
            connect_id: String::new(),
            approval_code: String::new(),
            last_seen: String::new(),
        }
    }
}

/// HubSource is a hub signed in to and the environments it last listed.
pub(crate) struct HubSource<'a> {
    pub url: &'a str,
    pub environments: Option<&'a [HubEnvironment]>,
}

/// Sources is what the list is made of (ComputerSources). The native app is
/// never a browser page, so there's no `web`; it opens Connect computers, not
/// hub environments, so its window is on this computer or a Connect one.
pub(crate) struct Sources<'a> {
    /// on_connect is the Connect machine this window is on, and its name.
    pub on_connect: Option<(&'a str, &'a str)>,
    pub this_name: &'a str,
    pub linked: bool,
    pub machines: &'a [ConnectMachine],
    /// this_machine is this computer's own Connect machine, which the
    /// account lists too: the "this" row stands for it.
    pub this_machine: &'a str,
    pub hubs: Vec<HubSource<'a>>,
}

/// host_of is a URL's host (with its port), or the text as it came.
pub(crate) fn host_of(url: &str) -> String {
    let Some((_, rest)) = url.split_once("://") else {
        return url.to_string();
    };
    let host = rest.split(['/', '?', '#']).next().unwrap_or(rest);
    let host = host.rsplit('@').next().unwrap_or(host);
    // new URL() drops a scheme's default port.
    let host = host
        .strip_suffix(":443")
        .filter(|_| url.starts_with("https:"))
        .or_else(|| {
            host.strip_suffix(":80")
                .filter(|_| url.starts_with("http:"))
        })
        .unwrap_or(host);
    host.to_lowercase()
}

/// is_server tells the AgentBox a hub runs itself from an environment that
/// dials in: it has no hostname, address or transport of its own.
pub(crate) fn is_server(env: &HubEnvironment) -> bool {
    env.hostname.is_empty() && env.address.is_empty() && env.transport.is_empty()
}

pub(crate) fn list(src: &Sources) -> Vec<Computer> {
    let on = src.on_connect.map(|(id, _)| id);
    let mut out = Vec::new();
    let mut this = Computer::new(
        "this".into(),
        Kind::This,
        src.this_name.into(),
        Route::Local,
    );
    this.online = Some(true);
    this.current = on.is_none();
    out.push(this);
    if src.linked {
        for m in src.machines {
            // The account lists this computer too: it is the row above.
            if !src.this_machine.is_empty() && m.id == src.this_machine {
                continue;
            }
            let name = if m.name.is_empty() {
                m.hostname.clone()
            } else {
                m.name.clone()
            };
            let mut c = Computer::new(
                format!("connect:{}", m.id),
                Kind::Connect,
                name,
                Route::Connect,
            );
            c.online = Some(m.connected);
            if !m.url.is_empty() {
                c.via = host_of(&m.url);
            }
            c.current = on == Some(m.id.as_str());
            c.connect_id = m.id.clone();
            c.approval_code = m.approval_code.clone();
            c.last_seen = m.last_seen.clone();
            out.push(c);
        }
    }
    // A window on a Connect computer its list doesn't have (yet) still says
    // where it is.
    if let Some((id, name)) = src.on_connect
        && !out.iter().any(|c| c.current)
    {
        let name = if name.is_empty() { id } else { name };
        let mut c = Computer::new(
            format!("connect:{id}"),
            Kind::Connect,
            name.into(),
            Route::Connect,
        );
        c.current = true;
        c.connect_id = id.into();
        out.push(c);
    }
    for hub in &src.hubs {
        for env in hub.environments.unwrap_or_default() {
            let kind = if is_server(env) {
                Kind::Server
            } else {
                Kind::Hub
            };
            let mut c = Computer::new(
                format!("hub:{}#{}", hub.url, env.id),
                kind,
                env.name.clone(),
                Route::Hub,
            );
            c.online = Some(env.online);
            c.via = host_of(hub.url);
            c.hub = hub.url.into();
            c.environment_id = env.id.clone();
            c.last_seen = env.last_seen_at.clone();
            out.push(c);
        }
    }
    // Stable: kind, then online first, then by name.
    out.sort_by(|a, b| {
        a.kind
            .rank()
            .cmp(&b.kind.rank())
            .then((b.online == Some(true)).cmp(&(a.online == Some(true))))
            .then(a.name.to_lowercase().cmp(&b.name.to_lowercase()))
    });
    out
}

/// show: whether the app shows computers at all (showComputers): with this
/// computer alone there's nothing to tell apart.
pub(crate) fn show(list: &[Computer]) -> bool {
    list.len() > 1
}

pub(crate) fn name(c: &Computer) -> String {
    if c.kind == Kind::This && c.name.is_empty() {
        return t("computers.thisComputer");
    }
    c.name.clone()
}

/// route_line is the detail under a computer's name: how the app reaches it.
pub(crate) fn route_line(c: &Computer) -> String {
    match c.route {
        Route::Local => t("computers.route.local"),
        Route::Connect if c.via.is_empty() => t("computers.route.connect"),
        Route::Connect => tv("computers.route.connectVia", &[("host", (&c.via).into())]),
        Route::Hub if c.kind == Kind::Server => {
            tv("computers.route.serverVia", &[("host", (&c.via).into())])
        }
        Route::Hub => tv("computers.route.hubVia", &[("host", (&c.via).into())]),
    }
}

/// switcher_line is route_line for the switcher's narrow rows: a Connect
/// computer's address is long and says nothing the row doesn't (it is in the
/// tooltip), so it is "Through Connect", or "Offline" when it isn't there.
pub(crate) fn switcher_line(c: &Computer) -> String {
    if c.route != Route::Connect {
        return route_line(c);
    }
    if c.online == Some(false) {
        t("computers.route.offline")
    } else {
        t("computers.route.throughConnect")
    }
}

/// status_line is a computer's state, before its route in Settings.
pub(crate) fn status_line(c: &Computer) -> String {
    match c.online {
        Some(true) => t("shell.env.online"),
        None => t("computers.unknown"),
        Some(false) if !c.last_seen.is_empty() => tv(
            "connect.machineSeen",
            &[("date", crate::dates::date_of(&c.last_seen).into())],
        ),
        Some(false) => t("shell.env.offline"),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn machine(id: &str, name: &str, connected: bool) -> ConnectMachine {
        ConnectMachine {
            id: id.into(),
            name: name.into(),
            hostname: format!("{id}.local"),
            url: format!("https://{id}.connect.example.com/x"),
            connected,
            ..Default::default()
        }
    }

    fn sources<'a>(machines: &'a [ConnectMachine]) -> Sources<'a> {
        Sources {
            on_connect: None,
            this_name: "",
            linked: true,
            machines,
            this_machine: "me",
            hubs: Vec::new(),
        }
    }

    #[test]
    fn this_computer_comes_first_and_the_accounts_own_row_for_it_is_left_out() {
        let ms = [
            machine("me", "Mine", true),
            machine("b", "Zed", true),
            machine("c", "Attic", false),
            machine("d", "Box", true),
        ];
        let got = list(&sources(&ms));
        let keys: Vec<_> = got.iter().map(|c| c.key.as_str()).collect();
        // Online ones before offline ones, then by name.
        assert_eq!(keys, ["this", "connect:d", "connect:b", "connect:c"]);
        assert!(got[0].current);
        assert_eq!(got[1].via, "d.connect.example.com");
        assert!(show(&got));
    }

    #[test]
    fn a_computer_alone_shows_no_switcher_and_signed_out_lists_none() {
        let ms = [machine("b", "B", true)];
        let mut src = sources(&ms);
        src.linked = false;
        let got = list(&src);
        assert_eq!(got.len(), 1);
        assert!(!show(&got));
    }

    #[test]
    fn a_window_on_a_connect_computer_marks_it_even_before_the_list_has_it() {
        let ms = [machine("b", "B", true)];
        let mut src = sources(&ms);
        src.on_connect = Some(("b", "B"));
        let got = list(&src);
        assert!(!got[0].current);
        assert!(got.iter().any(|c| c.key == "connect:b" && c.current));
        src.on_connect = Some(("gone", "Gone"));
        let got = list(&src);
        let gone = got.iter().find(|c| c.current).unwrap();
        assert_eq!(
            (gone.key.as_str(), gone.name.as_str()),
            ("connect:gone", "Gone")
        );
    }

    #[test]
    fn a_hubs_environments_follow_and_its_own_agentbox_is_a_server() {
        let envs = [
            HubEnvironment {
                id: "e1".into(),
                name: "Lab".into(),
                online: true,
                hostname: "lab".into(),
                ..Default::default()
            },
            HubEnvironment {
                id: "srv".into(),
                name: "AgentBox server".into(),
                online: true,
                ..Default::default()
            },
        ];
        let mut src = sources(&[]);
        src.hubs.push(HubSource {
            url: "https://hub.example.com:443",
            environments: Some(&envs),
        });
        let got = list(&src);
        assert_eq!(got.len(), 3);
        let server = got.iter().find(|c| c.environment_id == "srv").unwrap();
        assert_eq!(server.kind, Kind::Server);
        assert_eq!(server.via, "hub.example.com");
        assert_eq!(
            route_line(server),
            tv(
                "computers.route.serverVia",
                &[("host", "hub.example.com".into())]
            )
        );
    }

    #[test]
    fn the_switcher_says_through_connect_or_offline() {
        let ms = [machine("b", "B", false)];
        let got = list(&sources(&ms));
        assert_eq!(switcher_line(&got[1]), t("computers.route.offline"));
        assert_eq!(switcher_line(&got[0]), t("computers.route.local"));
        assert_eq!(name(&got[0]), t("computers.thisComputer"));
    }
}
