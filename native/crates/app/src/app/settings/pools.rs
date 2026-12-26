//! Settings → General → Pools (PoolSettings.tsx): the Kubernetes clusters, each
//! behind a hub, that this machine can place agents on (GET, PUT and DELETE
//! /v1/pools; `agentbox pool connect|list|disconnect`). Connecting asks the
//! hub first; the token is write-only, as the daemon never gives it back. A
//! pool a project or an agent still uses can't be disconnected, and the
//! daemon's refusal says which. Which projects a pool serves is each
//! project's own setting (its placement, project.rs); a pool's card only
//! lists them. The list is read as the section opens, and by
//! a project's settings and the new agent dialog, which offer its pools.
use agentbox_api::client::Method;
use agentbox_api::{Pool, PoolConnectRequest, Project};
use agentbox_i18n::{t, tv};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_component::{h_flex, v_flex};

use super::super::AppView;
use super::super::controls::{Btn, Choice, button, button_busy, error_line, labeled, note_in};
use super::kit::{enc, mono, note};
use super::{Entry, Group, entry, group};
use crate::theme;
use crate::toasts::{Kind, Toast};

/// The connect form's fields (settings.rs's MORE_FIELDS).
pub(super) const NAME: &str = "pool-name";
pub(super) const HUB: &str = "pool-hub";
pub(super) const TOKEN: &str = "pool-token";

#[derive(Default)]
pub(in crate::app) struct Pools {
    pub(in crate::app) list: Option<Result<Vec<Pool>, String>>,
    busy: bool,
    error: Option<String>,
    /// leaving is the pool whose Disconnect asks to be confirmed.
    leaving: Option<String>,
    /// all_users is the pool whose list of projects is unfolded.
    all_users: Option<String>,
}

impl Pools {
    /// busy: a pool is being connected or disconnected.
    pub(in crate::app) fn busy(&self) -> bool {
        self.busy
    }
}

/// pool_of is the pool a placement names, "pool:<name>"; None for this machine.
pub(in crate::app) fn pool_of(placement: &str) -> Option<&str> {
    placement.strip_prefix("pool:").filter(|n| !n.is_empty())
}

/// hub_host is a hub's URL without its scheme, as a place's detail shows it.
pub(in crate::app) fn hub_host(hub: &str) -> &str {
    hub.trim_start_matches("https://")
        .trim_start_matches("http://")
        .trim_end_matches('/')
}

/// LOCAL is this machine as a placement a request sends: the daemon stores
/// it as "", but a new agent's "" is the project's placement.
pub(in crate::app) const LOCAL: &str = "local";

/// placement_value is a stored placement as the pickers' value: "" is LOCAL.
pub(in crate::app) fn placement_value(placement: &str) -> &str {
    if placement.is_empty() {
        LOCAL
    } else {
        placement
    }
}

/// serves says whether a pool takes a project's agents: a pool serves only
/// the projects that chose it as their placement, which the daemon grants in
/// the same save (Pool.projects), and none until one does.
pub(in crate::app) fn serves(pool: &Pool, project: &str) -> bool {
    pool.projects.iter().any(|p| p == project)
}

/// pool_users is who uses a pool, as its card lists them (lib/placement.ts
/// poolUsers): the projects with access to it and any whose placement names
/// it, sorted, each with whether its new agents go there; one with access
/// only was given it before, or has since moved its default elsewhere.
pub(in crate::app) fn pool_users(pool: &Pool, projects: &[Project]) -> Vec<(String, bool)> {
    let placement = format!("pool:{}", pool.name);
    let mut names: Vec<String> = pool.projects.clone();
    names.extend(
        projects
            .iter()
            .filter(|p| p.placement == placement)
            .map(|p| p.name.clone()),
    );
    names.sort();
    names.dedup();
    names
        .into_iter()
        .map(|n| {
            let in_use = projects
                .iter()
                .any(|p| p.name == n && p.placement == placement);
            (n, in_use)
        })
        .collect()
}

/// placement_choices is everything a project's agents can run on
/// (lib/placement.ts places): this machine, then the pools that serve the
/// project (every pool, for the project's own setting, where choosing one is
/// what grants it), each greyed with the reason where the project has no origin on
/// GitHub, which a pool's agents clone it from. A saved pool since
/// disconnected, or that stopped serving the project, is still listed, the
/// latter greyed with why. A kind of place is a group of the menu, so
/// another kind is one more group.
pub(in crate::app) fn placement_choices(
    project: Option<&Project>,
    pools: &[Pool],
    every_pool: bool,
) -> Vec<Choice> {
    let mut out =
        vec![Choice::new(LOCAL, t("placement.local")).described(t("placement.localDetail"))];
    let no_github = project.is_some_and(|p| p.github_repo.is_empty());
    let group = t("settings.group.pools.title");
    let saved = project.and_then(|p| pool_of(&p.placement));
    let pool = |name: &str, detail: String, unserved: bool| Choice {
        value: format!("pool:{name}").into(),
        label: tv("placement.pool", &[("name", name.into())]),
        description: if no_github {
            t("placement.needsGitHubShort")
        } else if unserved {
            t("placement.notServed")
        } else {
            detail
        },
        group: group.clone(),
        disabled: no_github || unserved,
    };
    for p in pools {
        let unserved = !every_pool && project.is_some_and(|x| !serves(p, &x.name));
        if unserved && saved != Some(p.name.as_str()) {
            continue;
        }
        out.push(pool(
            &p.name,
            tv("placement.poolDetail", &[("hub", hub_host(&p.hub).into())]),
            unserved,
        ));
    }
    if let Some(saved) = saved
        && !pools.iter().any(|p| p.name == saved)
    {
        out.push(pool(saved, String::new(), false));
    }
    out
}

/// valid_name is a pool's name as the daemon takes it: lowercase letters,
/// digits and dashes, starting with a letter or a digit.
fn valid_name(name: &str) -> bool {
    let mut chars = name.chars();
    chars
        .next()
        .is_some_and(|c| c.is_ascii_lowercase() || c.is_ascii_digit())
        && chars.all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
}

impl AppView {
    pub(super) fn pools_groups(&self) -> Vec<Group> {
        vec![
            group(
                "pools",
                "settings.group.pools.title",
                vec![
                    entry(
                        "pools-connect",
                        "pools.connect.title",
                        "pools.connect.description",
                        "settings.entry.pools.keywords",
                    ),
                    entry(
                        "pools-list",
                        "settings.entry.pools.label",
                        "",
                        "settings.entry.pools.keywords",
                    ),
                ],
            )
            .described("settings.group.pools.description"),
        ]
    }

    /// pools is the pools read last, empty until they are.
    pub(in crate::app) fn pools(&self) -> &[Pool] {
        match &self.settings_page.pools.list {
            Some(Ok(l)) => l,
            _ => &[],
        }
    }

    /// load_pools reads the pools this machine can place agents on.
    pub(in crate::app) fn load_pools(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = client.get::<Vec<Pool>>("/v1/pools").await;
            this.update(cx, |this, cx| {
                this.settings_page.pools.list = Some(res.map_err(|e| e.to_string()));
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    /// connect_pool sends the form; the daemon asks the hub before it saves.
    pub(super) fn connect_pool(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let name = self.field_value(NAME, cx).trim().to_lowercase();
        let hub = self.field_value(HUB, cx).trim().to_string();
        let token = self.field_value(TOKEN, cx).trim().to_string();
        if !valid_name(&name) || hub.is_empty() || token.is_empty() || self.settings_page.pools.busy
        {
            return;
        }
        self.settings_page.pools.busy = true;
        self.settings_page.pools.error = None;
        let client = self.client.clone();
        let body = serde_json::to_vec(&PoolConnectRequest {
            hub,
            token,
            ..Default::default()
        })
        .ok();
        cx.spawn_in(window, async move |this, cx| {
            let res = client
                .raw(Method::PUT, &format!("/v1/pools/{}", enc(&name)), body)
                .await;
            this.update_in(cx, |this, window, cx| {
                this.settings_page.pools.busy = false;
                match res {
                    Ok(_) => {
                        for f in [NAME, HUB, TOKEN] {
                            this.clear_field(f, window, cx);
                        }
                        Toast::new(
                            Kind::Success,
                            tv("pools.connect.done", &[("name", (&name).into())]),
                        )
                        .show(cx);
                    }
                    Err(e) => {
                        this.settings_page.pools.error = Some(agentbox_api::client::message_of(&e))
                    }
                }
                this.load_pools(cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    pub(super) fn disconnect_pool(&mut self, name: String, cx: &mut Context<Self>) {
        self.settings_page.pools.busy = true;
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = client
                .raw(Method::DELETE, &format!("/v1/pools/{}", enc(&name)), None)
                .await;
            this.update(cx, |this, cx| {
                let p = &mut this.settings_page.pools;
                p.busy = false;
                p.leaving = None;
                match res {
                    Ok(_) => {
                        p.error = None;
                        Toast::new(
                            Kind::Success,
                            tv("pools.disconnect.done", &[("name", (&name).into())]),
                        )
                        .show(cx);
                    }
                    Err(e) => p.error = Some(agentbox_api::client::message_of(&e)),
                }
                this.load_pools(cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    /// pool_users lists, read-only, the projects that use a pool
    /// (PoolSettings.tsx PoolUsers): a handful at once and the rest unfolded,
    /// each opening that project's settings at its placement, which is where
    /// a project is given a pool.
    pub(super) fn pool_users(&self, pool: &Pool, cx: &mut Context<Self>) -> AnyElement {
        const SHOWN: usize = 6;
        let users = pool_users(pool, &self.projects);
        if users.is_empty() {
            return note(t("pools.users.none")).into_any_element();
        }
        let all = self.settings_page.pools.all_users.as_deref() == Some(pool.name.as_str());
        let count = users.len();
        let mut chips = h_flex().flex_wrap().gap_1p5().min_w_0();
        for (name, in_use) in users.into_iter().take(if all { usize::MAX } else { SHOWN }) {
            let label = self
                .projects
                .iter()
                .find(|x| x.name == name)
                .map(super::super::sidebar_actions::label_of)
                .unwrap_or_else(|| name.clone());
            let tip: SharedString = if in_use {
                tv("pools.users.open", &[("name", (&label).into())])
            } else {
                tv("pools.users.openAccessOnly", &[("name", (&label).into())])
            }
            .into();
            let open = name.clone();
            chips = chips.child(
                h_flex()
                    .id(SharedString::from(format!(
                        "pool-user-{}-{}",
                        pool.name, name
                    )))
                    .min_w_0()
                    .gap_1()
                    .px_2()
                    .py_0p5()
                    .rounded(theme::radius::MD)
                    .border_1()
                    .border_color(theme::line_faint())
                    .text_size(theme::text::CAPTION)
                    .text_color(theme::secondary())
                    .cursor_pointer()
                    .hover(|s| {
                        s.border_color(theme::line_strong())
                            .text_color(theme::primary())
                    })
                    .tooltip(move |w, cx| super::super::controls::long_tip(tip.clone(), w, cx))
                    .child(
                        crate::icons::ic("folder-git-2")
                            .size(px(12.))
                            .flex_none()
                            .text_color(theme::subtle()),
                    )
                    .child(div().min_w_0().truncate().child(label))
                    .when(!in_use, |el| {
                        el.child(
                            div()
                                .flex_none()
                                .text_color(theme::subtle())
                                .child(format!("· {}", t("pools.users.accessOnly"))),
                        )
                    })
                    .on_click(cx.listener(move |this, _: &ClickEvent, window, cx| {
                        this.open_settings_at(format!("project:{open}"), window, cx);
                        crate::motion::flash("setting:p-placement");
                    })),
            );
        }
        let mut col = v_flex()
            .gap_1p5()
            .min_w_0()
            .child(note(tv(
                "pools.users.count",
                &[("count", (count as i64).into())],
            )))
            .child(chips);
        if count > SHOWN {
            let name = pool.name.clone();
            col = col.child(h_flex().child(button(
                SharedString::from(format!("pool-users-more-{}", pool.name)),
                if all {
                    t("pools.users.fewer")
                } else {
                    tv(
                        "pools.users.more",
                        &[("count", ((count - SHOWN) as i64).into())],
                    )
                },
                Btn::Ghost,
                false,
                cx.listener(move |this, _: &ClickEvent, _, cx| {
                    let a = &mut this.settings_page.pools.all_users;
                    *a = if a.as_deref() == Some(name.as_str()) {
                        None
                    } else {
                        Some(name.clone())
                    };
                    cx.notify();
                }),
            )));
        }
        col.into_any_element()
    }

    pub(super) fn pools_entry(&self, e: &Entry, cx: &mut Context<Self>) -> Option<AnyElement> {
        match e.id {
            "pools-connect" => Some(self.pools_connect(e, cx)),
            "pools-list" => Some(self.pools_list(e, cx)),
            _ => None,
        }
    }

    pub(super) fn pools_connect(&self, e: &Entry, cx: &mut Context<Self>) -> AnyElement {
        let p = &self.settings_page.pools;
        let mut row = self.more_row(e, None, cx);
        let ready = valid_name(self.field_value(NAME, cx).trim())
            && !self.field_value(HUB, cx).trim().is_empty()
            && !self.field_value(TOKEN, cx).trim().is_empty();
        row.body.push(
            h_flex()
                .gap_3()
                .items_start()
                .flex_wrap()
                .child(labeled(
                    t("pools.connect.name"),
                    v_flex()
                        .gap_1()
                        .child(self.input_small(NAME))
                        .child(note(t("pools.connect.nameHint"))),
                ))
                .child(labeled(
                    t("pools.connect.hub"),
                    v_flex()
                        .gap_1()
                        .child(self.input_small(HUB))
                        .child(note(t("pools.connect.hubHint"))),
                ))
                .into_any_element(),
        );
        row.body.push(labeled(
            t("pools.connect.token"),
            v_flex()
                .gap_1()
                .child(self.input_small(TOKEN))
                .child(note(t("pools.connect.tokenHint"))),
        ));
        if let Some(err) = &p.error {
            row.body.push(error_line(err.clone()));
        }
        row.body.push(
            h_flex()
                .gap_3()
                .justify_end()
                .when(p.busy, |el| el.child(note(t("pools.connect.checking"))))
                .child(button_busy(
                    "pool-connect",
                    t("pools.connect.submit"),
                    Btn::Primary,
                    p.busy,
                    !ready,
                    cx.listener(|this, _: &ClickEvent, window, cx| this.connect_pool(window, cx)),
                ))
                .into_any_element(),
        );
        row.render()
    }

    fn pools_list(&self, e: &Entry, cx: &mut Context<Self>) -> AnyElement {
        let p = &self.settings_page.pools;
        let list = self.pools();
        let mut row = self.more_row(e, None, cx);
        row.label = tv("pools.list.title", &[("count", (list.len() as i64).into())]);
        match &p.list {
            None => {}
            Some(Err(err)) => row.body.push(error_line(err.clone())),
            Some(Ok(l)) if l.is_empty() => row.body.push(note(t("pools.list.empty"))),
            Some(Ok(_)) => {}
        }
        for pool in list {
            row.body.push(self.pool_row(pool, cx));
        }
        row.render()
    }

    fn pool_row(&self, pool: &Pool, cx: &mut Context<Self>) -> AnyElement {
        let p = &self.settings_page.pools;
        let placement = format!("pool:{}", pool.name);
        let agents = self
            .fleet
            .iter()
            .filter(|a| a.placement == placement)
            .count() as i64;
        let used = if agents > 0 {
            tv("pools.list.agents", &[("count", agents.into())])
        } else {
            t("pools.list.idle")
        };
        let leaving = p.leaving.as_deref() == Some(pool.name.as_str());
        let name = pool.name.clone();
        let confirm = pool.name.clone();
        v_flex()
            .id(SharedString::from(format!("pool-{}", pool.name)))
            .gap_2()
            .px_3()
            .py_2p5()
            .rounded(theme::radius::XL)
            .border_1()
            .border_color(theme::line_faint())
            .bg(theme::surface_faint())
            .child(
                h_flex()
                    .min_w_0()
                    .gap_3()
                    .flex_wrap()
                    .child(
                        crate::icons::ic("cloud")
                            .size(px(16.))
                            .flex_none()
                            .text_color(theme::sky(300)),
                    )
                    .child(
                        v_flex()
                            .flex_1()
                            .min_w_0()
                            .child(mono(pool.name.clone()))
                            .child(note(hub_host(&pool.hub).to_string())),
                    )
                    .child(note(used))
                    .when(!leaving, |el| {
                        el.child(button(
                            SharedString::from(format!("pool-disconnect-{}", pool.name)),
                            t("pools.disconnect"),
                            Btn::Ghost,
                            p.busy,
                            cx.listener(move |this, _: &ClickEvent, _, cx| {
                                this.settings_page.pools.leaving = Some(name.clone());
                                cx.notify();
                            }),
                        ))
                    }),
            )
            .child(self.pool_users(pool, cx))
            .when(leaving, |el| {
                el.child(note_in(
                    format!(
                        "{} {}",
                        tv("pools.disconnect.title", &[("name", (&pool.name).into())]),
                        t("pools.disconnect.body")
                    ),
                    theme::amber(300),
                ))
                .child(
                    h_flex()
                        .gap_2()
                        .justify_end()
                        .child(button(
                            SharedString::from(format!("pool-keep-{}", pool.name)),
                            t("common.cancel"),
                            Btn::Ghost,
                            p.busy,
                            cx.listener(|this, _: &ClickEvent, _, cx| {
                                this.settings_page.pools.leaving = None;
                                cx.notify();
                            }),
                        ))
                        .child(button_busy(
                            SharedString::from(format!("pool-leave-{}", pool.name)),
                            t("pools.disconnect"),
                            Btn::Danger,
                            p.busy,
                            false,
                            cx.listener(move |this, _: &ClickEvent, _, cx| {
                                this.disconnect_pool(confirm.clone(), cx)
                            }),
                        )),
                )
            })
            .into_any_element()
    }
}

#[cfg(test)]
mod tests {
    // Not super::*, whose gpui::* brings gpui's own #[test].
    use super::{hub_host, placement_choices, placement_value, pool_of, pool_users, valid_name};
    use agentbox_api::{Pool, Project};
    use agentbox_i18n::t;

    #[test]
    fn a_placement_names_its_pool() {
        assert_eq!(pool_of("pool:team"), Some("team"));
        assert_eq!(pool_of(""), None);
        assert_eq!(pool_of("local"), None);
        assert_eq!(pool_of("pool:"), None);
        assert_eq!(hub_host("https://hub.acme.dev/"), "hub.acme.dev");
    }

    #[test]
    fn a_project_without_github_cant_pick_a_pool() {
        let pools = vec![Pool {
            name: "team".into(),
            hub: "https://hub.acme.dev".into(),
            projects: vec!["app".into()],
            ..Default::default()
        }];
        let on_github = Project {
            name: "app".into(),
            github_repo: "acme/app".into(),
            placement: "pool:gone".into(),
            ..Default::default()
        };
        let got = placement_choices(Some(&on_github), &pools, false);
        let values: Vec<_> = got.iter().map(|c| c.value.to_string()).collect();
        assert_eq!(values, ["local", "pool:team", "pool:gone"]);
        assert!(got.iter().all(|c| !c.disabled));
        let elsewhere = Project {
            name: "app".into(),
            ..Default::default()
        };
        let got = placement_choices(Some(&elsewhere), &pools, false);
        assert!(!got[0].disabled && got[1].disabled);
        assert_eq!(placement_value(""), "local");
        assert_eq!(placement_value("pool:team"), "pool:team");
    }

    #[test]
    fn only_pools_serving_the_project_are_offered() {
        let pools = vec![
            Pool {
                name: "team".into(),
                hub: "https://hub.acme.dev".into(),
                projects: vec!["other".into()],
                ..Default::default()
            },
            Pool {
                name: "gpu".into(),
                hub: "https://hub.acme.dev".into(),
                projects: vec![],
                ..Default::default()
            },
        ];
        let p = Project {
            name: "app".into(),
            github_repo: "acme/app".into(),
            ..Default::default()
        };
        let values: Vec<_> = placement_choices(Some(&p), &pools, false)
            .iter()
            .map(|c| c.value.to_string())
            .collect();
        assert_eq!(values, ["local"]);
        // The saved one stays, greyed with why.
        let saved = Project {
            placement: "pool:team".into(),
            ..p
        };
        let got = placement_choices(Some(&saved), &pools, false);
        assert_eq!(got.len(), 2);
        assert!(got[1].disabled);
        assert_eq!(got[1].description, t("placement.notServed"));
    }

    #[test]
    fn the_projects_own_setting_offers_every_pool() {
        let pools = vec![Pool {
            name: "team".into(),
            hub: "https://hub.acme.dev".into(),
            projects: vec![],
            ..Default::default()
        }];
        let p = Project {
            name: "app".into(),
            github_repo: "acme/app".into(),
            ..Default::default()
        };
        let got = placement_choices(Some(&p), &pools, true);
        let values: Vec<_> = got.iter().map(|c| c.value.to_string()).collect();
        assert_eq!(values, ["local", "pool:team"]);
        assert!(!got[1].disabled);
    }

    #[test]
    fn a_pool_lists_who_uses_it() {
        let pool = Pool {
            name: "team".into(),
            hub: "https://hub.acme.dev".into(),
            projects: vec!["web".into(), "api".into()],
            ..Default::default()
        };
        let project = |name: &str, placement: &str| Project {
            name: name.into(),
            placement: placement.into(),
            ..Default::default()
        };
        let got = pool_users(
            &pool,
            &[
                project("api", "pool:team"),
                project("web", ""),
                project("cli", "pool:team"),
                project("docs", "pool:other"),
            ],
        );
        assert_eq!(
            got,
            [
                ("api".to_string(), true),
                ("cli".to_string(), true),
                ("web".to_string(), false)
            ]
        );
    }

    #[test]
    fn pool_names_are_the_daemons() {
        assert!(valid_name("team"));
        assert!(valid_name("gpu-lab-2"));
        assert!(!valid_name(""));
        assert!(!valid_name("-team"));
        assert!(!valid_name("Team"));
        assert!(!valid_name("my pool"));
    }
}
