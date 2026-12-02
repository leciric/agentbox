//! Settings → Agents → Pools (PoolSettings.tsx): the Kubernetes clusters, each
//! behind a hub, that this machine can place agents on (GET, PUT and DELETE
//! /v1/pools; `agentbox pool connect|list|disconnect`). Connecting asks the
//! hub first; the token is write-only, as the daemon never gives it back. A
//! pool a project or an agent still uses can't be disconnected, and the
//! daemon's refusal says which. The list is read as the section opens, and by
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

/// placement_choices is everything a project's agents can run on
/// (lib/placement.ts places): this machine, then the pools, each greyed with
/// the reason where the project has no origin on GitHub, which a pool's
/// agents clone it from. A saved pool since disconnected is still listed. A
/// kind of place is a group of the menu, so another kind is one more group.
pub(in crate::app) fn placement_choices(project: Option<&Project>, pools: &[Pool]) -> Vec<Choice> {
    let mut out =
        vec![Choice::new(LOCAL, t("placement.local")).described(t("placement.localDetail"))];
    let no_github = project.is_some_and(|p| p.github_repo.is_empty());
    let group = t("settings.group.pools.title");
    let pool = |name: &str, detail: String| Choice {
        value: format!("pool:{name}").into(),
        label: tv("placement.pool", &[("name", name.into())]),
        description: if no_github {
            t("placement.needsGitHubShort")
        } else {
            detail
        },
        group: group.clone(),
        disabled: no_github,
    };
    for p in pools {
        out.push(pool(
            &p.name,
            tv("placement.poolDetail", &[("hub", hub_host(&p.hub).into())]),
        ));
    }
    if let Some(saved) = project.and_then(|p| pool_of(&p.placement))
        && !pools.iter().any(|p| p.name == saved)
    {
        out.push(pool(saved, String::new()));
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
        let body = serde_json::to_vec(&PoolConnectRequest { hub, token }).ok();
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

    fn disconnect_pool(&mut self, name: String, cx: &mut Context<Self>) {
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

    pub(super) fn pools_entry(&self, e: &Entry, cx: &mut Context<Self>) -> Option<AnyElement> {
        match e.id {
            "pools-connect" => Some(self.pools_connect(e, cx)),
            "pools-list" => Some(self.pools_list(e, cx)),
            _ => None,
        }
    }

    fn pools_connect(&self, e: &Entry, cx: &mut Context<Self>) -> AnyElement {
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
        let projects = self
            .projects
            .iter()
            .filter(|x| x.placement == placement)
            .count() as i64;
        let agents = self
            .fleet
            .iter()
            .filter(|a| a.placement == placement)
            .count() as i64;
        let mut used = Vec::new();
        if projects > 0 {
            used.push(tv("pools.list.projects", &[("count", projects.into())]));
        }
        if agents > 0 {
            used.push(tv("pools.list.agents", &[("count", agents.into())]));
        }
        let used = if used.is_empty() {
            t("pools.list.idle")
        } else {
            used.join(" · ")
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
    use super::{hub_host, placement_choices, placement_value, pool_of, valid_name};
    use agentbox_api::{Pool, Project};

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
        }];
        let on_github = Project {
            github_repo: "acme/app".into(),
            placement: "pool:gone".into(),
            ..Default::default()
        };
        let got = placement_choices(Some(&on_github), &pools);
        let values: Vec<_> = got.iter().map(|c| c.value.to_string()).collect();
        assert_eq!(values, ["local", "pool:team", "pool:gone"]);
        assert!(got.iter().all(|c| !c.disabled));
        let elsewhere = Project::default();
        let got = placement_choices(Some(&elsewhere), &pools);
        assert!(!got[0].disabled && got[1].disabled);
        assert_eq!(placement_value(""), "local");
        assert_eq!(placement_value("pool:team"), "pool:team");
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
