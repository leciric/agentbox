//! Settings → Computers (Computers.tsx, ConnectSettings.tsx, HubDialogs.tsx)
//! and the sidebar's computer switcher: every AgentBox computer this app
//! reaches, in one list (app/computers.rs), and the ways to add one. It took
//! the place of the Phone, Connect, Other apps and the pairing parts of Other
//! AgentBoxes, as in the desktop app.
//!
//! AgentBox Connect (internal/daemon/connect.go): this computer signed in to
//! an account on connect.useagentbox.dev, or on a team's own hub, so the
//! account's phones and computers reach it from anywhere. Another computer of
//! the account opens through this computer's daemon (POST
//! /v1/connect/machines/{id}/open, then every request under
//! /v1/connect/machines/{id}/api: Client::set_computer). A hub this app was
//! signed in to before (hubs.rs) lists its environments here, and approves
//! and lists its devices.
use std::collections::HashMap;
use std::rc::Rc;
use std::time::Duration;

use agentbox_api::client::{Method, message_of};
use agentbox_api::{
    ConnectApproveRequest, ConnectLinkRequest, ConnectMachine, ConnectMachines, ConnectOpen,
    ConnectStatus, HubDevice, HubEnvironment, HubPairingInfo, Pool, RemoteStatus, ShareStatus,
    UpdateConnectRequest,
};
use agentbox_i18n::{t, tv};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_component::{h_flex, v_flex};

use super::super::AppView;
use super::super::computers::{self as model, Computer, Kind};
use super::super::controls::{
    Btn, Choice, button, button_busy, error_line, labeled, long_tip, note_in, select, toggle,
    window_modal,
};
use super::kit::{ask, enc, local_date, mono, note};
use super::{Entry, Group, entry, group};
use crate::hubs::{self, SavedHub};
use crate::theme;
use crate::toasts::{Kind as ToastKind, Toast};

/// The text fields (settings.rs's MORE_FIELDS): a hub's address to sign in
/// to, and the code a device asking a hub shows.
pub(super) const HUB_URL: &str = "connect-hub-url";
pub(super) const PAIR_CODE: &str = "hub-pairing-code";

const DEFAULT_SERVICE: &str = "https://connect.useagentbox.dev";

#[derive(Default)]
pub(in crate::app) struct Computers {
    /// connect is the Connect status of the daemon the window talks to:
    /// this computer's, or on a Connect computer that one's (same account).
    pub(in crate::app) connect: Option<Result<ConnectStatus, String>>,
    pub(in crate::app) machines: Vec<ConnectMachine>,
    /// this_machine is this computer's own Connect machine, as read while
    /// the window was on it: the account lists it too.
    this_machine: String,
    this_name: String,
    /// on is the Connect computer this window is on, and its name.
    pub(in crate::app) on: Option<(String, String)>,
    hubs: Vec<SavedHub>,
    envs: HashMap<String, Vec<HubEnvironment>>,
    remote: Option<RemoteStatus>,
    /// waiting: a Connect computer's key and the code to approve on it
    /// before it opens; asked again every few seconds.
    waiting: HashMap<String, String>,
    waiter: Option<Task<()>>,
    opening: Option<String>,
    // Your AgentBox Connect account.
    service: String,
    adding: bool,
    signing_out: bool,
    busy: bool,
    // Hubs.
    leaving: Option<String>,
    approve: Option<Approve>,
    devices: Option<Devices>,
    pub(in crate::app) switcher: bool,
    /// switcher_closed: when a click beside the switcher's menu closed it,
    /// so that click, on its own button, doesn't open it again.
    switcher_closed: Option<std::time::Instant>,
    poller: Option<Task<()>>,
}

/// Approve is ApproveDeviceDialog: a hub, the code typed, and what it is.
struct Approve {
    hub: String,
    info: Option<HubPairingInfo>,
    error: Option<String>,
    busy: bool,
}

/// Devices is DevicesDialog: what's signed in to a hub, to revoke.
struct Devices {
    hub: String,
    list: Option<Result<Vec<HubDevice>, String>>,
    confirming: Option<String>,
    busy: bool,
}

/// service_label names a service: AgentBox's own, or a hub by its host.
fn service_label(service: &str) -> String {
    if service == DEFAULT_SERVICE {
        t("connect.serviceDefault")
    } else {
        model::host_of(service)
    }
}

/// hub_url is a typed hub address as the daemon takes it: https:// unless
/// it says otherwise, no trailing slash; None when it isn't one.
fn hub_url(typed: &str) -> Option<String> {
    let mut url = typed.trim().trim_end_matches('/').to_string();
    if url.is_empty() {
        return None;
    }
    if !url.contains("://") {
        url = format!("https://{url}");
    }
    let rest = url
        .strip_prefix("https://")
        .or_else(|| url.strip_prefix("http://"))?;
    (!rest.is_empty() && !rest.starts_with('/')).then_some(url)
}

/// HubRow is a hub by its host (lib/placement.ts hubRows): signed in to
/// here, or known to the daemon by its pools, or both.
struct HubRow {
    url: String,
    account: Option<SavedHub>,
    pools: Vec<Pool>,
}

fn hub_rows(accounts: &[SavedHub], pools: &[Pool]) -> Vec<HubRow> {
    let mut rows: Vec<(String, HubRow)> = accounts
        .iter()
        .map(|a| {
            (
                model::host_of(&a.url),
                HubRow {
                    url: a.url.clone(),
                    account: Some(a.clone()),
                    pools: Vec::new(),
                },
            )
        })
        .collect();
    for p in pools {
        let key = model::host_of(&p.hub);
        match rows.iter_mut().find(|(k, _)| *k == key) {
            Some((_, row)) => row.pools.push(p.clone()),
            None => rows.push((
                key,
                HubRow {
                    url: p.hub.clone(),
                    account: None,
                    pools: vec![p.clone()],
                },
            )),
        }
    }
    rows.into_iter().map(|(_, r)| r).collect()
}

/// rich is a message whose tagged parts (<who>, <url>, <code>) stand out:
/// its words, and where each tagged part is.
fn rich(msg: &str) -> (String, Vec<std::ops::Range<usize>>) {
    let mut out = String::new();
    let mut ranges = Vec::new();
    let mut rest = msg;
    while let Some(i) = rest.find('<') {
        out.push_str(&rest[..i]);
        let after = &rest[i + 1..];
        let Some(j) = after.find('>') else {
            out.push('<');
            rest = after;
            continue;
        };
        let tag = &after[..j];
        let close = format!("</{tag}>");
        match after[j + 1..].find(&close) {
            Some(k) if !tag.starts_with('/') => {
                let inner = &after[j + 1..j + 1 + k];
                ranges.push(out.len()..out.len() + inner.len());
                out.push_str(inner);
                rest = &after[j + 1 + k + close.len()..];
            }
            _ => {
                out.push('<');
                rest = after;
            }
        }
    }
    out.push_str(rest);
    (out, ranges)
}

/// rich_note is a SettingNote whose tagged parts are drawn in the title's
/// colour, as the desktop app sets them.
fn rich_note(msg: String, color: Hsla, strong: Hsla) -> AnyElement {
    let (text, ranges) = rich(&msg);
    let style = HighlightStyle {
        color: Some(strong),
        font_weight: Some(FontWeight::MEDIUM),
        ..Default::default()
    };
    div()
        .text_size(theme::text::CAPTION)
        .line_height(relative(1.5))
        .text_color(color)
        .child(StyledText::new(text).with_highlights(ranges.into_iter().map(|r| (r, style))))
        .into_any_element()
}

/// dot is OnlineDot: emerald online, faint offline, a line when unknown.
fn dot(online: Option<bool>) -> Div {
    div()
        .size(px(8.))
        .flex_none()
        .rounded_full()
        .bg(match online {
            Some(true) => theme::emerald(400),
            Some(false) => theme::faint(),
            None => theme::line_strong(),
        })
}

fn icon_box(kind: Kind, size: f32) -> Div {
    div()
        .size(px(size))
        .flex_none()
        .flex()
        .items_center()
        .justify_center()
        .rounded(theme::radius::LG)
        .bg(theme::surface())
        .border_1()
        .border_color(theme::line())
        .text_color(theme::tertiary())
        .child(crate::icons::ic(kind.icon()).size(px(if size > 28. { 16. } else { 14. })))
}

fn pill(text: String, fg: Hsla, bg: Hsla) -> Div {
    div()
        .flex_none()
        .px(px(6.))
        .rounded_full()
        .bg(bg)
        .text_size(theme::text::MICRO)
        .text_color(fg)
        .child(text)
}

impl AppView {
    /// computers_groups is Settings → Computers (computersGroups(local)):
    /// on another computer, only the list and the ways to add one.
    pub(super) fn computers_groups(&self) -> Vec<Group> {
        let local = self.client.computer().is_empty();
        let list = group(
            "computers",
            "computers.title",
            vec![entry(
                "computers-list",
                "computers.listLabel",
                "computers.listDescription",
                "computers.listKeywords",
            )],
        );
        let mut add = vec![];
        if local {
            add.push(entry(
                "connect-account",
                "connect.accountLabel",
                "connect.accountDescription",
                "connect.keywords",
            ));
        }
        add.push(entry(
            "computers-hubs",
            "computers.hubLabel",
            "computers.hubDescription",
            "computers.hubKeywords",
        ));
        add.push(entry(
            "computers-token-hub",
            "computers.tokenTitle",
            "computers.tokenDescription",
            "computers.tokenKeywords",
        ));
        let mut out = vec![list];
        if !local {
            out.push(
                group("computers-add", "computers.addTitle", add)
                    .described("computers.addDescription"),
            );
            return out;
        }
        add.push(entry(
            "phone-chat",
            "defaults.phone.chatLabel",
            "defaults.phone.chatDescription",
            "defaults.phone.chatKeywords",
        ));
        out.push(
            group("computers-add", "computers.addTitle", add).described("computers.addDescription"),
        );
        // Pairing another AgentBox is a card of its own here, as in Other
        // AgentBoxes: under the same heading.
        let mut pair = group(
            "computers-add-pair",
            "",
            vec![entry(
                "share-pair",
                "share.pair.title",
                "share.pair.giveText",
                "peers.peersKeywords",
            )],
        )
        .cards();
        pair.title.clear();
        out.push(pair);
        out.push(
            group(
                "computers-this",
                "computers.thisTitle",
                vec![entry(
                    "share-self",
                    "share.self.heading",
                    "peers.slotsDetails",
                    "share.self.keywords",
                )],
            )
            .described("computers.thisDescription")
            .cards(),
        );
        let mut this = group(
            "computers-this-rows",
            "",
            vec![
                entry(
                    "connect-approval",
                    "connect.approvalLabel",
                    "connect.approvalDescription",
                    "connect.approvalKeywords",
                ),
                entry(
                    "phone-tunnel",
                    "defaults.phone.tunnelLabel",
                    "defaults.phone.tunnelDescription",
                    "defaults.phone.tunnelKeywords",
                ),
                entry(
                    "phones",
                    "defaults.phone.pairedLabel",
                    "defaults.phone.pairedDescription",
                    "defaults.phone.pairedKeywords",
                ),
            ],
        );
        this.title.clear();
        out.push(this);
        out.extend(self.apps_groups());
        out
    }

    pub(super) fn computers_entry(&self, e: &Entry, cx: &mut Context<Self>) -> Option<AnyElement> {
        Some(match e.id {
            "computers-list" => self.computer_list(e, cx),
            "connect-account" => self.connect_account(e, cx),
            "connect-approval" => self.connect_approval(e, cx),
            "computers-hubs" => self.hub_accounts(e, cx),
            "computers-token-hub" => self.pools_connect(e, cx),
            _ => return None,
        })
    }

    /// computer_list is every computer this app reaches, as the list,
    /// the switcher and the palette show it.
    pub(in crate::app) fn computer_list_model(&self) -> Vec<Computer> {
        let c = &self.settings_page.computers;
        let connect = c.connect.as_ref().and_then(|r| r.as_ref().ok());
        model::list(&model::Sources {
            on_connect: c.on.as_ref().map(|(id, name)| (id.as_str(), name.as_str())),
            this_name: &c.this_name,
            linked: connect.is_some_and(|s| s.linked),
            machines: &c.machines,
            this_machine: &c.this_machine,
            hubs: c
                .hubs
                .iter()
                .map(|h| model::HubSource {
                    url: &h.url,
                    environments: c.envs.get(&h.url).map(Vec::as_slice),
                })
                .collect(),
        })
    }

    /// start_computers reads the computers now and every 15 seconds, as the
    /// desktop app's switcher keeps its list (Connect's every 30, a hub's
    /// every 10).
    pub(in crate::app) fn start_computers(&mut self, cx: &mut Context<Self>) {
        self.load_computers(cx);
        self.settings_page.computers.poller = Some(cx.spawn(async move |this, cx| {
            loop {
                cx.background_executor()
                    .timer(Duration::from_secs(15))
                    .await;
                if this.update(cx, |this, cx| this.load_computers(cx)).is_err() {
                    return;
                }
            }
        }));
    }

    pub(in crate::app) fn load_computers(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        let machine = client.computer();
        let local = machine.is_empty();
        cx.spawn(async move |this, cx| {
            let connect = client
                .get::<ConnectStatus>("/v1/connect")
                .await
                .map_err(|e| message_of(&e));
            let linked = connect.as_ref().is_ok_and(|s| s.linked);
            let machines = if linked {
                client
                    .get::<ConnectMachines>("/v1/connect/machines")
                    .await
                    .ok()
                    .map(|m| m.machines)
            } else {
                Some(Vec::new())
            };
            let share = if local {
                client.get::<ShareStatus>("/v1/share").await.ok()
            } else {
                None
            };
            let (saved, envs) = cx
                .background_executor()
                .spawn(async move {
                    let saved = hubs::saved();
                    let envs: Vec<_> = saved
                        .iter()
                        .map(|h| (h.url.clone(), hubs::environments(&h.url).ok()))
                        .collect();
                    (saved, envs)
                })
                .await;
            let remote = if local && !saved.is_empty() {
                client.get::<RemoteStatus>("/v1/remote").await.ok()
            } else {
                None
            };
            this.update(cx, |this, cx| {
                // The window moved meanwhile: this answer is the other one's.
                if this.client.computer() != machine {
                    return;
                }
                let c = &mut this.settings_page.computers;
                if local
                    && let Ok(st) = &connect
                    && !st.machine_id.is_empty()
                {
                    c.this_machine = st.machine_id.clone();
                }
                c.connect = Some(connect);
                if let Some(m) = machines {
                    c.machines = m;
                }
                if let Some(s) = share {
                    c.this_name = s.name;
                }
                for (url, list) in envs {
                    match list {
                        Some(l) => {
                            c.envs.insert(url, l);
                        }
                        // A hub that didn't answer keeps what it last said.
                        None => {}
                    }
                }
                c.envs.retain(|u, _| saved.iter().any(|h| &h.url == u));
                c.hubs = saved;
                c.remote = remote;
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    /// save_connect keeps the status an action answered with.
    fn connect_call(
        &mut self,
        method: Method,
        path: &'static str,
        body: Option<Vec<u8>>,
        failed: Option<&'static str>,
        cx: &mut Context<Self>,
    ) {
        let client = self.client.clone();
        self.settings_page.computers.busy = true;
        cx.spawn(async move |this, cx| {
            let res = client.raw(method, path, body).await;
            this.update(cx, |this, cx| {
                this.settings_page.computers.busy = false;
                match res {
                    Ok(b) => match serde_json::from_slice::<ConnectStatus>(&b) {
                        Ok(st) => {
                            if path == "/v1/connect/link"
                                && let Some(link) = &st.link
                                && !link.verification_uri.is_empty()
                            {
                                cx.open_url(&link.verification_uri);
                            }
                            this.settings_page.computers.connect = Some(Ok(st));
                        }
                        // An answer with no status (DELETE …): read it.
                        Err(_) => this.load_computers(cx),
                    },
                    Err(e) => {
                        let msg = message_of(&e);
                        match failed {
                            Some(key) => Toast::new(ToastKind::Error, t(key))
                                .description(msg)
                                .show(cx),
                            None => crate::toasts::error(cx, msg),
                        }
                        this.load_computers(cx);
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn connect_link(&mut self, service: String, cx: &mut Context<Self>) {
        let body = serde_json::to_vec(&ConnectLinkRequest {
            service,
            ..Default::default()
        })
        .ok();
        self.connect_call(
            Method::POST,
            "/v1/connect/link",
            body,
            Some("connect.signInFailed"),
            cx,
        );
    }

    /// add_hub signs in to a hub straight away: the daemon finds its
    /// service from the hub's address and adds it to the list.
    pub(super) fn connect_add_hub(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(url) = hub_url(&self.field_value(HUB_URL, cx)) else {
            return;
        };
        self.settings_page.computers.adding = false;
        self.clear_field(HUB_URL, window, cx);
        self.connect_link(url, cx);
    }

    /// open_hub_sign_in opens the account row with a hub's address filled
    /// in, for a hub the daemon knows by its token alone (openHubSignIn).
    fn open_hub_sign_in(
        &mut self,
        url: Option<String>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        if let Some(url) = url {
            let c = &mut self.settings_page.computers;
            c.adding = true;
            if let Some(i) = self.settings_page.fields.get(HUB_URL) {
                i.update(cx, |i, cx| i.set_value(url, window, cx));
            }
        }
        self.open_settings_at("computers".into(), window, cx);
        crate::motion::flash("setting:connect-account");
    }

    // --- Opening another computer (useOpenComputer) ---

    pub(in crate::app) fn open_computer(&mut self, c: Computer, cx: &mut Context<Self>) {
        if c.current {
            return;
        }
        match c.kind {
            Kind::This => self.switch_computer(None, cx),
            // Only this computer's daemon opens a Connect computer: from
            // another one, the window comes back here first.
            Kind::Connect => self.open_connect(c, false, cx),
            // This app reaches a daemon through this computer's alone; a
            // hub's environment is the desktop app's to open.
            Kind::Hub | Kind::Server => {}
        }
    }

    fn open_connect(&mut self, c: Computer, quiet: bool, cx: &mut Context<Self>) {
        if c.connect_id.is_empty() {
            return;
        }
        if !quiet {
            self.settings_page.computers.opening = Some(c.key.clone());
        }
        let client = self.client.on_this();
        let path = format!("/v1/connect/machines/{}/open", enc(&c.connect_id));
        cx.spawn(async move |this, cx| {
            let res = client
                .post::<_, ConnectOpen>(&path, &serde_json::json!({}))
                .await;
            this.update(cx, |this, cx| {
                let s = &mut this.settings_page.computers;
                if !quiet {
                    s.opening = None;
                }
                match res {
                    Ok(out) if !out.approval_code.is_empty() => {
                        let fresh = s
                            .waiting
                            .insert(c.key.clone(), out.approval_code.clone())
                            .is_none();
                        if !quiet && fresh {
                            Toast::new(
                                ToastKind::Info,
                                tv(
                                    "computers.approveFirst",
                                    &[
                                        ("name", (&c.name).into()),
                                        ("code", (&out.approval_code).into()),
                                    ],
                                ),
                            )
                            .show(cx);
                        }
                        this.wait_for_approval(c, cx);
                    }
                    Ok(_) => {
                        s.waiting.remove(&c.key);
                        this.switch_computer(Some((c.connect_id.clone(), c.name.clone())), cx);
                    }
                    Err(e) if !quiet => {
                        Toast::new(
                            ToastKind::Error,
                            tv("connect.openFailed", &[("name", (&c.name).into())]),
                        )
                        .description(message_of(&e))
                        .show(cx);
                    }
                    Err(_) => {}
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    /// wait_for_approval asks again every four seconds until someone there
    /// approves this computer, or it's opened some other way.
    fn wait_for_approval(&mut self, c: Computer, cx: &mut Context<Self>) {
        let s = &mut self.settings_page.computers;
        if s.waiter.is_some() {
            return;
        }
        s.waiter = Some(cx.spawn(async move |this, cx| {
            loop {
                cx.background_executor().timer(Duration::from_secs(4)).await;
                let keep = this
                    .update(cx, |this, cx| {
                        let s = &mut this.settings_page.computers;
                        if !s.waiting.contains_key(&c.key) {
                            s.waiter = None;
                            return false;
                        }
                        this.open_connect(c.clone(), true, cx);
                        true
                    })
                    .unwrap_or(false);
                if !keep {
                    return;
                }
            }
        }));
    }

    /// switch_computer moves this window to a Connect computer, or back to
    /// this one. Nothing on screen belongs to the next one, so it starts
    /// over from its Home (App.tsx's target.onChange); the event stream
    /// reconnects there, and its first message reads everything again.
    pub(in crate::app) fn switch_computer(
        &mut self,
        to: Option<(String, String)>,
        cx: &mut Context<Self>,
    ) {
        let id = to.as_ref().map(|(id, _)| id.clone()).unwrap_or_default();
        if id == self.client.computer() {
            return;
        }
        self.client.set_computer(&id);
        let c = &mut self.settings_page.computers;
        c.on = to;
        c.connect = None;
        c.machines.clear();
        c.switcher = false;
        self.forget_computer(cx);
        self.load_computers(cx);
        cx.notify();
    }

    // --- Your AgentBox Connect account (ConnectAccount) ---

    fn connect_status(&self) -> Option<&ConnectStatus> {
        self.settings_page
            .computers
            .connect
            .as_ref()
            .and_then(|r| r.as_ref().ok())
    }

    fn connect_account(&self, e: &Entry, cx: &mut Context<Self>) -> AnyElement {
        let c = &self.settings_page.computers;
        let st = self.connect_status();
        let pending = st
            .and_then(|s| s.link.as_ref())
            .filter(|l| l.error.is_empty())
            .cloned();
        let mut row = self.more_row(e, Some(t("connect.accountDetails")), cx);
        row.control = Some(match st {
            Some(s) if s.linked => button(
                "connect-signout",
                t("connect.signOut"),
                Btn::Secondary,
                c.busy,
                cx.listener(|this, _: &ClickEvent, _, cx| {
                    this.settings_page.computers.signing_out = true;
                    cx.notify();
                }),
            ),
            _ if pending.is_some() => div().into_any_element(),
            _ => {
                let services = st
                    .map(|s| s.services.clone())
                    .filter(|s| !s.is_empty())
                    .unwrap_or_else(|| vec![DEFAULT_SERVICE.to_string()]);
                let chosen = if services.contains(&c.service) {
                    c.service.clone()
                } else {
                    services[0].clone()
                };
                button_busy(
                    "connect-signin",
                    t("connect.signIn"),
                    Btn::Primary,
                    c.busy,
                    st.is_none(),
                    cx.listener(move |this, _: &ClickEvent, _, cx| {
                        this.connect_link(chosen.clone(), cx)
                    }),
                )
            }
        });
        if c.signing_out {
            row.body.push(ask(
                "connect-signout",
                t("connect.signOutTitle"),
                t("connect.signOutDescription"),
                t("connect.signOut"),
                false,
                c.busy,
                cx.listener(|this, _: &ClickEvent, _, cx| {
                    this.settings_page.computers.signing_out = false;
                    this.connect_call(Method::DELETE, "/v1/connect", None, None, cx);
                }),
                cx.listener(|this, _: &ClickEvent, _, cx| {
                    this.settings_page.computers.signing_out = false;
                    cx.notify();
                }),
            ));
        }
        if let Some(Err(err)) = &c.connect {
            row.body.push(error_line(err.clone()));
        }
        let Some(st) = st else {
            return row.render();
        };
        if !st.linked && pending.is_none() {
            let services = if st.services.is_empty() {
                vec![DEFAULT_SERVICE.to_string()]
            } else {
                st.services.clone()
            };
            let chosen = if services.contains(&c.service) {
                c.service.clone()
            } else {
                services[0].clone()
            };
            let choices = services
                .iter()
                .map(|s| Choice::new(s.clone(), service_label(s)))
                .collect();
            row.body.push(
                h_flex()
                    .id("connect-services")
                    .min_w_0()
                    .flex_wrap()
                    .gap_2()
                    .child(
                        div()
                            .text_size(theme::text::UI)
                            .text_color(theme::muted())
                            .child(t("connect.serviceLabel")),
                    )
                    .child(div().min_w_0().flex_1().child(select(
                        "connect-service",
                        choices,
                        &chosen,
                        false,
                        Rc::new(cx.listener(|this, v: &str, _, cx| {
                            this.settings_page.computers.service = v.to_string();
                            cx.notify();
                        })),
                    )))
                    .when(!c.adding, |el| {
                        el.child(button(
                            "connect-add-hub",
                            format!("+ {}", t("connect.addHub")),
                            Btn::Ghost,
                            false,
                            cx.listener(|this, _: &ClickEvent, _, cx| {
                                this.settings_page.computers.adding = true;
                                cx.notify();
                            }),
                        ))
                    })
                    .into_any_element(),
            );
            if c.adding {
                let ready = hub_url(&self.field_value(HUB_URL, cx)).is_some();
                row.body.push(
                    h_flex()
                        .min_w_0()
                        .flex_wrap()
                        .gap_2()
                        .child(
                            div()
                                .flex_1()
                                .min_w(px(200.))
                                .child(self.input_small(HUB_URL)),
                        )
                        .child(button_busy(
                            "connect-hub-signin",
                            t("connect.signInToHub"),
                            Btn::Primary,
                            c.busy,
                            !ready,
                            cx.listener(|this, _: &ClickEvent, window, cx| {
                                this.connect_add_hub(window, cx)
                            }),
                        ))
                        .child(button(
                            "connect-hub-cancel",
                            t("connect.cancel"),
                            Btn::Ghost,
                            false,
                            cx.listener(|this, _: &ClickEvent, _, cx| {
                                this.settings_page.computers.adding = false;
                                cx.notify();
                            }),
                        ))
                        .into_any_element(),
                );
                row.body.push(note(t("connect.hubHint")));
            }
        }
        if st.linked
            && let Some(account) = &st.account
        {
            let who = if !account.name.is_empty() && account.name != account.email {
                format!("{} ({})", account.name, account.email)
            } else {
                account.email.clone()
            };
            let mut line = tv("connect.signedInAs", &[("account", who.into())]);
            if st.service != DEFAULT_SERVICE {
                line = format!(
                    "{line} {}",
                    tv(
                        "connect.onHub",
                        &[("host", service_label(&st.service).into())]
                    )
                );
            }
            row.body
                .push(rich_note(line, theme::subtle(), theme::title()));
            if st.tunnel == "running" {
                row.body.push(
                    h_flex()
                        .gap_1()
                        .items_start()
                        .child(
                            crate::icons::ic("globe")
                                .size(px(14.))
                                .flex_none()
                                .text_color(theme::subtle()),
                        )
                        .child(rich_note(
                            tv("connect.reachableAt", &[("address", (&st.url).into())]),
                            theme::subtle(),
                            theme::primary(),
                        ))
                        .into_any_element(),
                );
            } else {
                let text = if st.tunnel_error.is_empty() {
                    t("connect.starting")
                } else {
                    st.tunnel_error.clone()
                };
                row.body.push(if st.tunnel == "failed" {
                    error_line(text)
                } else {
                    note(text)
                });
            }
        }
        if let Some(link) = pending {
            let uri = link.verification_uri.clone();
            row.body.push(
                v_flex()
                    .id("connect-link")
                    .gap_3()
                    .p_3()
                    .rounded(theme::radius::LG)
                    .border_1()
                    .border_color(theme::line())
                    .child(
                        div()
                            .text_size(theme::text::UI)
                            .text_color(theme::muted())
                            .child(t("connect.approveHint")),
                    )
                    .child(
                        div()
                            .id("connect-code")
                            .w_full()
                            .text_center()
                            .font_family(theme::MONO)
                            .text_size(px(24.))
                            .font_weight(FontWeight::SEMIBOLD)
                            .text_color(theme::title())
                            .child(spaced(&link.user_code)),
                    )
                    .child(
                        div()
                            .w_full()
                            .text_center()
                            .font_family(theme::MONO)
                            .text_size(theme::text::CAPTION)
                            .text_color(theme::muted())
                            .child(link.verification_uri.clone()),
                    )
                    .child(
                        h_flex()
                            .justify_center()
                            .gap_2()
                            .child(button(
                                "connect-open-page",
                                t("connect.openPage"),
                                Btn::Primary,
                                false,
                                move |_, _, cx| cx.open_url(&uri),
                            ))
                            .child(button(
                                "connect-link-cancel",
                                t("connect.cancel"),
                                Btn::Ghost,
                                c.busy,
                                cx.listener(|this, _: &ClickEvent, _, cx| {
                                    this.connect_call(
                                        Method::DELETE,
                                        "/v1/connect/link",
                                        None,
                                        None,
                                        cx,
                                    )
                                }),
                            )),
                    )
                    .into_any_element(),
            );
        }
        if let Some(link) = &st.link
            && !link.error.is_empty()
        {
            row.body.push(error_line(link.error.clone()));
        }
        if !st.error.is_empty() {
            row.body.push(note_in(st.error.clone(), theme::amber(300)));
        }
        row.render()
    }

    // --- Require approval for new devices (ConnectApproval) ---

    fn connect_approval(&self, e: &Entry, cx: &mut Context<Self>) -> AnyElement {
        let c = &self.settings_page.computers;
        let st = self.connect_status();
        let on = st.is_some_and(|s| s.require_approval);
        let mut row = self.more_row(e, None, cx);
        row.control = Some(toggle(
            "connect-approval",
            on,
            st.is_none() || c.busy,
            cx.listener(move |this, _: &ClickEvent, _, cx| {
                let body = serde_json::to_vec(&UpdateConnectRequest {
                    require_approval: Some(!on),
                    ..Default::default()
                })
                .ok();
                this.connect_call(Method::PATCH, "/v1/connect", body, None, cx);
            }),
        ));
        let Some(st) = st else {
            return row.render();
        };
        if !st.pending.is_empty() {
            let mut list = v_flex().id("connect-pending").gap_2();
            for p in &st.pending {
                let code = p.code.clone();
                list = list.child(
                    h_flex()
                        .min_w_0()
                        .flex_wrap()
                        .justify_between()
                        .gap_2()
                        .p(px(10.))
                        .rounded(theme::radius::LG)
                        .border_1()
                        .border_color(theme::line())
                        .child(
                            v_flex()
                                .min_w_0()
                                .child(
                                    div()
                                        .truncate()
                                        .text_size(theme::text::UI)
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(theme::title())
                                        .child(p.name.clone()),
                                )
                                .child(mono(p.code.clone())),
                        )
                        .child(button(
                            SharedString::from(format!("connect-approve-{}", p.code)),
                            t("connect.approve"),
                            Btn::Primary,
                            c.busy,
                            cx.listener(move |this, _: &ClickEvent, _, cx| {
                                let body = serde_json::to_vec(&ConnectApproveRequest {
                                    code: code.clone(),
                                })
                                .ok();
                                this.connect_call(
                                    Method::POST,
                                    "/v1/connect/approve",
                                    body,
                                    None,
                                    cx,
                                );
                            }),
                        )),
                );
            }
            row.body.push(list.into_any_element());
        }
        if !st.approved.is_empty() {
            let mut list = v_flex().id("connect-approved").gap_1p5();
            for d in &st.approved {
                let key = d.key.clone();
                list = list.child(
                    h_flex()
                        .min_w_0()
                        .justify_between()
                        .gap_2()
                        .text_size(theme::text::UI)
                        .child(
                            h_flex()
                                .min_w_0()
                                .gap_1()
                                .child(
                                    crate::icons::ic("key-round")
                                        .size(px(14.))
                                        .flex_none()
                                        .text_color(theme::muted()),
                                )
                                .child(
                                    div()
                                        .min_w_0()
                                        .truncate()
                                        .text_color(theme::primary())
                                        .child(tv(
                                            "connect.approvedOn",
                                            &[
                                                ("name", (&d.name).into()),
                                                ("date", local_date(&d.approved).into()),
                                            ],
                                        )),
                                ),
                        )
                        .child(button(
                            SharedString::from(format!("connect-forget-{}", d.key)),
                            t("connect.forget"),
                            Btn::Ghost,
                            c.busy,
                            cx.listener(move |this, _: &ClickEvent, _, cx| {
                                let path = format!("/v1/connect/devices/{}", enc(&key));
                                this.forget_connect_device(path, cx);
                            }),
                        )),
                );
            }
            row.body.push(list.into_any_element());
        }
        row.render()
    }

    fn forget_connect_device(&mut self, path: String, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = client.raw(Method::DELETE, &path, None).await;
            this.update(cx, |this, cx| {
                if let Err(e) = res {
                    crate::toasts::error(cx, message_of(&e));
                }
                this.load_computers(cx);
            })
            .ok();
        })
        .detach();
    }

    // --- Your computers (ComputerList) ---

    fn computer_list(&self, e: &Entry, cx: &mut Context<Self>) -> AnyElement {
        let c = &self.settings_page.computers;
        let mut row = self.more_row(e, None, cx);
        let mut list = v_flex().id("computers").gap_2();
        for comp in self.computer_list_model() {
            let code = c
                .waiting
                .get(&comp.key)
                .cloned()
                .unwrap_or_else(|| comp.approval_code.clone());
            let opening = c.opening.as_deref() == Some(comp.key.as_str());
            let name = model::name(&comp);
            let mut title = h_flex()
                .min_w_0()
                .gap_2()
                .text_size(theme::text::UI)
                .font_weight(FontWeight::MEDIUM)
                .text_color(theme::title())
                .child(div().min_w_0().truncate().child(name.clone()));
            if comp.current {
                title = title.child(pill(
                    t("computers.current"),
                    theme::brand(300),
                    theme::tint(theme::brand(500), 0.15),
                ));
            }
            if comp.kind == Kind::Server && comp.name != t("computers.server") {
                title = title.child(pill(
                    t("computers.server"),
                    theme::tertiary(),
                    theme::surface_strong(),
                ));
            }
            let line = if code.is_empty() {
                h_flex()
                    .min_w_0()
                    .gap_1p5()
                    .text_size(theme::text::CAPTION)
                    .text_color(theme::subtle())
                    .child(dot(comp.online))
                    .child(div().min_w_0().truncate().child(format!(
                        "{} · {}",
                        model::status_line(&comp),
                        model::route_line(&comp)
                    )))
                    .into_any_element()
            } else {
                rich_note(
                    tv("computers.approve", &[("value", code.into())]),
                    theme::amber(300),
                    theme::title(),
                )
            };
            let hub = matches!(comp.kind, Kind::Hub | Kind::Server);
            let key = comp.key.clone();
            let open = comp.clone();
            list = list.child(
                h_flex()
                    .id(SharedString::from(format!("computer-{key}")))
                    .min_w_0()
                    .flex_wrap()
                    .justify_between()
                    .gap_2()
                    .p(px(10.))
                    .rounded(theme::radius::LG)
                    .border_1()
                    .border_color(theme::line())
                    .child(
                        h_flex()
                            .min_w_0()
                            .flex_1()
                            .gap(px(10.))
                            .child(icon_box(comp.kind, 32.))
                            .child(v_flex().min_w_0().child(title).child(line)),
                    )
                    .when(!comp.current, |el| {
                        let b = button_busy(
                            SharedString::from(format!("computer-open-{key}")),
                            t("computers.switch"),
                            Btn::Secondary,
                            opening,
                            hub,
                            cx.listener(move |this, _: &ClickEvent, _window, cx| {
                                this.open_computer(open.clone(), cx)
                            }),
                        );
                        if hub {
                            let tip: SharedString = t("native.computers.hubOpenElsewhere").into();
                            el.child(
                                div()
                                    .id(SharedString::from(format!("computer-open-tip-{key}")))
                                    .tooltip(move |w, cx| long_tip(tip.clone(), w, cx))
                                    .child(b),
                            )
                        } else {
                            el.child(b)
                        }
                    }),
            );
        }
        row.body.push(list.into_any_element());
        if self.client.computer().is_empty() && self.connect_status().is_some_and(|s| !s.linked) {
            row.body.push(note(t("computers.connectHint")));
        }
        row.render()
    }

    // --- Hubs (HubAccounts) ---

    fn hub_accounts(&self, e: &Entry, cx: &mut Context<Self>) -> AnyElement {
        let c = &self.settings_page.computers;
        let local = self.client.computer().is_empty();
        let pools = self.pools();
        let mut row = self.more_row(e, None, cx);
        row.control = Some(button(
            "computers-hub-signin",
            t("computers.hubSignIn"),
            Btn::Secondary,
            false,
            cx.listener(|this, _: &ClickEvent, window, cx| this.open_hub_sign_in(None, window, cx)),
        ));
        let rows = hub_rows(&c.hubs, pools);
        if !rows.is_empty() {
            let mut list = v_flex().id("computers-hubs").gap_2();
            for hub in rows {
                list = list.child(self.hub_row(hub, local, cx));
            }
            row.body.push(list.into_any_element());
        }
        if let Some(a) = &c.approve {
            row.body.push(self.approve_dialog(a, cx));
        }
        if let Some(d) = &c.devices {
            row.body.push(self.devices_dialog(d, cx));
        }
        row.render()
    }

    fn hub_row(&self, hub: HubRow, local: bool, cx: &mut Context<Self>) -> AnyElement {
        let c = &self.settings_page.computers;
        let busy = self.settings_page.pools.busy();
        let host = model::host_of(&hub.url);
        let joined = hub.account.as_ref().is_some_and(|a| {
            c.remote
                .as_ref()
                .is_some_and(|r| r.configured && r.hub == a.url)
        });
        let mut col = v_flex()
            .id(SharedString::from(format!("hub-{host}")))
            .gap_2()
            .p(px(10.))
            .rounded(theme::radius::LG)
            .border_1()
            .border_color(theme::line())
            .child(
                h_flex()
                    .min_w_0()
                    .gap(px(10.))
                    .child(
                        crate::icons::ic("server")
                            .size(px(16.))
                            .flex_none()
                            .text_color(theme::tertiary()),
                    )
                    .child(
                        v_flex()
                            .min_w_0()
                            .flex_1()
                            .child(
                                div()
                                    .truncate()
                                    .text_size(theme::text::UI)
                                    .font_weight(FontWeight::MEDIUM)
                                    .text_color(theme::title())
                                    .child(host.clone()),
                            )
                            .child(
                                div()
                                    .truncate()
                                    .text_size(theme::text::CAPTION)
                                    .text_color(theme::subtle())
                                    .child(match &hub.account {
                                        Some(a) => a.email.clone(),
                                        None => t("computers.hubNotSignedIn"),
                                    }),
                            ),
                    ),
            );
        for pool in &hub.pools {
            let leaving = c.leaving.as_deref() == Some(pool.name.as_str());
            let name = pool.name.clone();
            col = col.child(
                v_flex()
                    .gap_2()
                    .px(px(10.))
                    .py_2()
                    .rounded(theme::radius::MD)
                    .bg(theme::surface_faint())
                    .child(
                        h_flex()
                            .min_w_0()
                            .flex_wrap()
                            .gap_3()
                            .child(
                                crate::icons::ic("cloud")
                                    .size(px(14.))
                                    .flex_none()
                                    .text_color(theme::sky(300)),
                            )
                            .child(div().min_w_0().flex_1().child(mono(pool.name.clone())))
                            .when(!leaving, |el| {
                                el.child(button(
                                    SharedString::from(format!(
                                        "hub-pool-disconnect-{}",
                                        pool.name
                                    )),
                                    t("pools.disconnect"),
                                    Btn::Ghost,
                                    busy,
                                    cx.listener(move |this, _: &ClickEvent, _, cx| {
                                        this.settings_page.computers.leaving = Some(name.clone());
                                        cx.notify();
                                    }),
                                ))
                            }),
                    )
                    .child(self.pool_users(pool, cx)),
            );
            if leaving {
                let confirm = pool.name.clone();
                col = col.child(ask(
                    &format!("hub-pool-{}", pool.name),
                    tv("pools.disconnect.title", &[("name", (&pool.name).into())]),
                    t("pools.disconnect.body"),
                    t("pools.disconnect"),
                    true,
                    busy,
                    cx.listener(move |this, _: &ClickEvent, _, cx| {
                        this.settings_page.computers.leaving = None;
                        this.disconnect_pool(confirm.clone(), cx);
                    }),
                    cx.listener(|this, _: &ClickEvent, _, cx| {
                        this.settings_page.computers.leaving = None;
                        cx.notify();
                    }),
                ));
            }
        }
        let mut actions = h_flex().flex_wrap().gap_1p5();
        if local && joined {
            actions = actions.child(
                h_flex()
                    .gap_1p5()
                    .px_1()
                    .text_size(theme::text::CAPTION)
                    .text_color(theme::subtle())
                    .child(dot(c.remote.as_ref().map(|r| r.connected)))
                    .child(t("shell.env.thisConnected")),
            );
        }
        match &hub.account {
            Some(a) => {
                let (u1, u2, u3) = (a.url.clone(), a.url.clone(), a.url.clone());
                actions = actions
                    .child(button(
                        SharedString::from(format!("hub-approve-{host}")),
                        t("shell.env.approve"),
                        Btn::Ghost,
                        false,
                        cx.listener(move |this, _: &ClickEvent, window, cx| {
                            this.open_approve(u1.clone(), window, cx)
                        }),
                    ))
                    .child(button(
                        SharedString::from(format!("hub-devices-{host}")),
                        t("shell.env.devices"),
                        Btn::Ghost,
                        false,
                        cx.listener(move |this, _: &ClickEvent, _, cx| {
                            this.open_devices(u2.clone(), cx)
                        }),
                    ))
                    .child(button(
                        SharedString::from(format!("hub-signout-{host}")),
                        t("shell.env.signOut"),
                        Btn::Ghost,
                        false,
                        cx.listener(move |this, _: &ClickEvent, _, cx| {
                            this.hub_sign_out(u3.clone(), cx)
                        }),
                    ));
            }
            None => {
                let url = hub.url.clone();
                actions = actions.child(button(
                    SharedString::from(format!("hub-signin-{host}")),
                    t("computers.hubSignInRow"),
                    Btn::Ghost,
                    false,
                    cx.listener(move |this, _: &ClickEvent, window, cx| {
                        this.open_hub_sign_in(Some(url.clone()), window, cx)
                    }),
                ));
            }
        }
        if !hub.pools.is_empty() {
            actions = actions.child(button(
                SharedString::from(format!("hub-pools-{host}")),
                t("computers.hubPoolsSettings"),
                Btn::Ghost,
                false,
                cx.listener(|this, _: &ClickEvent, window, cx| {
                    this.open_settings_at("general".into(), window, cx);
                    crate::motion::flash("setting:pools-list");
                }),
            ));
        }
        col.child(actions).into_any_element()
    }

    fn hub_sign_out(&mut self, url: String, cx: &mut Context<Self>) {
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move { hubs::sign_out(&url) })
                .await;
            this.update(cx, |this, cx| {
                if let Err(e) = res {
                    crate::toasts::error(cx, e);
                }
                this.load_computers(cx);
            })
            .ok();
        })
        .detach();
    }

    // --- Approve a device (ApproveDeviceDialog) ---

    fn open_approve(&mut self, hub: String, window: &mut Window, cx: &mut Context<Self>) {
        self.clear_field(PAIR_CODE, window, cx);
        self.settings_page.computers.approve = Some(Approve {
            hub,
            info: None,
            error: None,
            busy: false,
        });
        if let Some(i) = self.settings_page.fields.get(PAIR_CODE) {
            i.update(cx, |i, cx| i.focus(window, cx));
        }
        cx.notify();
    }

    /// pairing_code_ready: eight letters, as the desktop app's Continue asks.
    fn pairing_code_ready(code: &str) -> bool {
        code.chars().filter(|c| c.is_ascii_alphabetic()).count() == 8
    }

    pub(super) fn approve_lookup(&mut self, cx: &mut Context<Self>) {
        let code = self.field_value(PAIR_CODE, cx);
        let Some(a) = self.settings_page.computers.approve.as_mut() else {
            return;
        };
        if a.busy || a.info.is_some() || !Self::pairing_code_ready(&code) {
            return;
        }
        a.busy = true;
        a.error = None;
        let hub = a.hub.clone();
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move { hubs::pairing(&hub, code.trim()) })
                .await;
            this.update(cx, |this, cx| {
                if let Some(a) = this.settings_page.computers.approve.as_mut() {
                    a.busy = false;
                    match res {
                        Ok(info) => a.info = Some(info),
                        Err(e) => a.error = Some(e),
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn approve_decide(&mut self, approve: bool, cx: &mut Context<Self>) {
        let Some(a) = self.settings_page.computers.approve.as_mut() else {
            return;
        };
        let Some(info) = &a.info else {
            return;
        };
        a.busy = true;
        a.error = None;
        let (hub, code) = (a.hub.clone(), info.code.clone());
        cx.spawn(async move |this, cx| {
            let res = cx
                .background_executor()
                .spawn(async move { hubs::decide(&hub, &code, approve) })
                .await;
            this.update(cx, |this, cx| {
                match res {
                    Ok(info) => {
                        this.settings_page.computers.approve = None;
                        let what = if info.kind == "environment" {
                            info.name.clone()
                        } else {
                            info.label.clone()
                        };
                        Toast::new(
                            ToastKind::Success,
                            if approve {
                                tv("shell.env.approved", &[("what", what.into())])
                            } else {
                                t("shell.env.denied")
                            },
                        )
                        .show(cx);
                        this.load_computers(cx);
                    }
                    Err(e) => {
                        if let Some(a) = this.settings_page.computers.approve.as_mut() {
                            a.busy = false;
                            a.error = Some(e);
                        }
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn dialog_card(title: String, body: String) -> Stateful<Div> {
        v_flex()
            .id("hub-dialog")
            .gap_4()
            .p_6()
            .bg(theme::modal())
            .child(
                div()
                    .text_size(theme::text::HEADING)
                    .font_weight(FontWeight::SEMIBOLD)
                    .text_color(theme::title())
                    .child(title),
            )
            .child(
                div()
                    .text_size(theme::text::BODY)
                    .line_height(rems(1.4))
                    .text_color(theme::muted())
                    .child(body),
            )
    }

    fn approve_dialog(&self, a: &Approve, cx: &mut Context<Self>) -> AnyElement {
        let close = cx.listener(|this, _: &ClickEvent, _, cx| {
            this.settings_page.computers.approve = None;
            cx.notify();
        });
        let close = Rc::new(close);
        let mut card = Self::dialog_card(
            t("shell.env.approveTitle"),
            match &a.info {
                Some(_) => t("shell.env.approveCheck"),
                None => tv(
                    "shell.env.approveBody",
                    &[("host", model::host_of(&a.hub).into())],
                ),
            },
        );
        match &a.info {
            None => {
                let ready = Self::pairing_code_ready(&self.field_value(PAIR_CODE, cx));
                card = card.child(labeled(t("shell.env.code"), self.input_small(PAIR_CODE)));
                if let Some(err) = &a.error {
                    card = card.child(error_line(err.clone()));
                }
                let c2 = close.clone();
                card = card.child(
                    h_flex()
                        .gap_2()
                        .justify_end()
                        .child(button(
                            "hub-approve-cancel",
                            t("common.cancel"),
                            Btn::Ghost,
                            false,
                            move |e, w, cx| c2(e, w, cx),
                        ))
                        .child(button_busy(
                            "hub-approve-continue",
                            t("shell.env.continue"),
                            Btn::Primary,
                            a.busy,
                            !ready,
                            cx.listener(|this, _: &ClickEvent, _, cx| this.approve_lookup(cx)),
                        )),
                );
            }
            Some(info) => {
                let mut rows: Vec<(String, String)> = vec![
                    (t("shell.env.code"), info.code.clone()),
                    (
                        t("shell.env.what"),
                        if info.kind == "environment" {
                            tv(
                                "shell.env.whatEnvironment",
                                &[("name", (&info.name).into())],
                            )
                        } else {
                            tv("shell.env.whatDevice", &[("label", (&info.label).into())])
                        },
                    ),
                ];
                if !info.hostname.is_empty() {
                    rows.push((t("shell.env.machine"), info.hostname.clone()));
                }
                if !info.version.is_empty() {
                    rows.push((t("shell.env.agentboxVersion"), info.version.clone()));
                }
                if !info.address.is_empty() {
                    rows.push((t("shell.env.from"), info.address.clone()));
                }
                let mut details = v_flex()
                    .id("hub-pairing-info")
                    .gap_1p5()
                    .px_4()
                    .py_3()
                    .rounded(theme::radius::XL)
                    .border_1()
                    .border_color(theme::line())
                    .bg(theme::surface_faint())
                    .text_size(theme::text::UI);
                for (k, v) in rows {
                    details = details.child(
                        h_flex()
                            .gap_4()
                            .items_start()
                            .child(
                                div()
                                    .w(px(90.))
                                    .flex_none()
                                    .text_color(theme::subtle())
                                    .child(k),
                            )
                            .child(div().min_w_0().text_color(theme::primary()).child(v)),
                    );
                }
                card = card
                    .child(details)
                    .child(note_in(t("shell.env.approveWarning"), theme::amber(300)));
                if let Some(err) = &a.error {
                    card = card.child(error_line(err.clone()));
                }
                card = card.child(
                    h_flex()
                        .gap_2()
                        .justify_end()
                        .child(button(
                            "hub-deny",
                            t("shell.env.deny"),
                            Btn::Ghost,
                            a.busy,
                            cx.listener(|this, _: &ClickEvent, _, cx| {
                                this.approve_decide(false, cx)
                            }),
                        ))
                        .child(button_busy(
                            "hub-approve-button",
                            t("shell.env.approveButton"),
                            Btn::Primary,
                            a.busy,
                            false,
                            cx.listener(|this, _: &ClickEvent, _, cx| {
                                this.approve_decide(true, cx)
                            }),
                        )),
                );
            }
        }
        window_modal(
            "hub-approve",
            px(460.),
            card,
            Rc::new(move |e: &ClickEvent, w: &mut Window, cx: &mut App| close(e, w, cx)),
        )
    }

    // --- Devices (DevicesDialog) ---

    fn open_devices(&mut self, hub: String, cx: &mut Context<Self>) {
        self.settings_page.computers.devices = Some(Devices {
            hub: hub.clone(),
            list: None,
            confirming: None,
            busy: false,
        });
        self.load_devices(hub, cx);
        cx.notify();
    }

    fn load_devices(&mut self, hub: String, cx: &mut Context<Self>) {
        cx.spawn(async move |this, cx| {
            let h = hub.clone();
            let res = cx
                .background_executor()
                .spawn(async move { hubs::devices(&h) })
                .await;
            this.update(cx, |this, cx| {
                if let Some(d) = this.settings_page.computers.devices.as_mut()
                    && d.hub == hub
                {
                    d.list = Some(res);
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn revoke_device(&mut self, device: HubDevice, cx: &mut Context<Self>) {
        let Some(d) = self.settings_page.computers.devices.as_mut() else {
            return;
        };
        d.busy = true;
        let hub = d.hub.clone();
        cx.spawn(async move |this, cx| {
            let (h, id) = (hub.clone(), device.id.clone());
            let res = cx
                .background_executor()
                .spawn(async move { hubs::revoke(&h, &id) })
                .await;
            this.update(cx, |this, cx| {
                if let Some(d) = this.settings_page.computers.devices.as_mut() {
                    d.busy = false;
                    d.confirming = None;
                }
                match res {
                    Ok(()) => {
                        Toast::new(
                            ToastKind::Success,
                            tv("shell.env.revoked", &[("label", (&device.label).into())]),
                        )
                        .show(cx);
                        this.load_devices(hub, cx);
                    }
                    Err(e) => Toast::new(ToastKind::Error, t("shell.env.revokeFailed"))
                        .description(e)
                        .show(cx),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn devices_dialog(&self, d: &Devices, cx: &mut Context<Self>) -> AnyElement {
        let close = Rc::new(cx.listener(|this, _: &ClickEvent, _, cx| {
            this.settings_page.computers.devices = None;
            cx.notify();
        }));
        let mut card = Self::dialog_card(
            t("shell.env.devicesTitle"),
            tv(
                "shell.env.devicesBody",
                &[("host", model::host_of(&d.hub).into())],
            ),
        );
        match &d.list {
            None => card = card.child(note(t("common.loading"))),
            Some(Err(e)) => card = card.child(error_line(e.clone())),
            Some(Ok(list)) => {
                let mut ul = v_flex()
                    .id("hub-device-list")
                    .rounded(theme::radius::XL)
                    .border_1()
                    .border_color(theme::line());
                for (i, dev) in list.iter().enumerate() {
                    let confirming = d.confirming.as_deref() == Some(dev.id.as_str());
                    let seen = if dev.last_seen_at.is_empty() {
                        t("shell.env.never")
                    } else {
                        super::defaults::time_ago(&dev.last_seen_at)
                    };
                    let item = dev.clone();
                    ul = ul.child(
                        h_flex()
                            .gap_3()
                            .px(px(14.))
                            .py(px(10.))
                            .when(i > 0, |el| el.border_t_1().border_color(theme::line()))
                            .child(
                                v_flex()
                                    .min_w_0()
                                    .flex_1()
                                    .child(
                                        h_flex()
                                            .gap_2()
                                            .text_size(theme::text::UI)
                                            .text_color(theme::primary())
                                            .child(
                                                div().min_w_0().truncate().child(dev.label.clone()),
                                            )
                                            .when(dev.current, |el| {
                                                el.child(pill(
                                                    t("shell.env.thisApp"),
                                                    theme::brand(300),
                                                    theme::surface_raised(),
                                                ))
                                            }),
                                    )
                                    .child(
                                        div()
                                            .truncate()
                                            .text_size(theme::text::CAPTION)
                                            .text_color(theme::subtle())
                                            .child(tv(
                                                "shell.env.deviceSeen",
                                                &[
                                                    (
                                                        "connected",
                                                        super::defaults::time_ago(&dev.created_at)
                                                            .into(),
                                                    ),
                                                    ("seen", seen.into()),
                                                ],
                                            )),
                                    ),
                            )
                            .when(!dev.current, |el| {
                                el.child(button(
                                    SharedString::from(format!("hub-revoke-{}", dev.id)),
                                    if confirming {
                                        t("shell.env.revokeConfirm")
                                    } else {
                                        t("shell.env.revoke")
                                    },
                                    if confirming {
                                        Btn::Danger
                                    } else {
                                        Btn::DangerQuiet
                                    },
                                    d.busy,
                                    cx.listener(move |this, _: &ClickEvent, _, cx| {
                                        let Some(d) = this.settings_page.computers.devices.as_mut()
                                        else {
                                            return;
                                        };
                                        if d.confirming.as_deref() == Some(item.id.as_str()) {
                                            this.revoke_device(item.clone(), cx);
                                        } else {
                                            d.confirming = Some(item.id.clone());
                                            cx.notify();
                                        }
                                    }),
                                ))
                            }),
                    );
                }
                card = card.child(ul);
            }
        }
        let c2 = close.clone();
        card = card.child(h_flex().justify_end().child(button(
            "hub-devices-done",
            t("common.done"),
            Btn::Primary,
            false,
            move |e, w, cx| c2(e, w, cx),
        )));
        window_modal(
            "hub-devices",
            px(500.),
            card,
            Rc::new(move |e: &ClickEvent, w: &mut Window, cx: &mut App| close(e, w, cx)),
        )
    }

    // --- The sidebar's computer switcher (ComputerSwitcher compact) ---

    /// computer_switcher is the computer this window manages, above the
    /// sidebar's foot, while there's another computer to tell it from: a
    /// click lists them all, and the ways to add and manage them.
    pub(in crate::app) fn computer_switcher(&self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let list = self.computer_list_model();
        if !model::show(&list) {
            return None;
        }
        let c = &self.settings_page.computers;
        let current = list.iter().find(|c| c.current).cloned();
        let open = c.switcher;
        let trigger = h_flex()
            .id("computer-switcher")
            .w_full()
            .min_w_0()
            .gap(px(10.))
            .px_2()
            .py(px(6.))
            .rounded(theme::radius::LG)
            .cursor_pointer()
            .hover(|s| s.bg(theme::surface()))
            .child(icon_box(
                current.as_ref().map_or(Kind::This, |c| c.kind),
                24.,
            ))
            .child(
                v_flex()
                    .min_w_0()
                    .flex_1()
                    .child(
                        div()
                            .truncate()
                            .text_size(theme::text::UI)
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(theme::primary())
                            .child(
                                current
                                    .as_ref()
                                    .map_or_else(|| t("computers.thisComputer"), model::name),
                            ),
                    )
                    .child(
                        div()
                            .truncate()
                            .text_size(theme::text::CAPTION)
                            .text_color(theme::subtle())
                            .child(
                                current
                                    .as_ref()
                                    .map_or_else(|| t("common.loading"), model::switcher_line),
                            ),
                    ),
            )
            .when_some(
                current.as_ref().filter(|c| c.kind != Kind::This),
                |el, c| el.child(dot(c.online)),
            )
            .child(
                crate::icons::ic("chevrons-up-down")
                    .size(px(14.))
                    .flex_none()
                    .text_color(theme::subtle()),
            )
            .on_click(cx.listener(|this, _: &ClickEvent, _, cx| {
                let s = &mut this.settings_page.computers;
                let just = s
                    .switcher_closed
                    .take()
                    .is_some_and(|at| at.elapsed() < Duration::from_millis(500));
                s.switcher = !s.switcher && !just;
                cx.notify();
            }));
        let mut col = v_flex()
            .id("computer-switcher-wrap")
            .border_t_1()
            .border_color(theme::line_faint())
            .px_2()
            .pt_2()
            .child(trigger);
        if open {
            col = col.child(self.switcher_menu(&list, cx));
        }
        Some(col.into_any_element())
    }

    fn switcher_menu(&self, list: &[Computer], cx: &mut Context<Self>) -> AnyElement {
        let c = &self.settings_page.computers;
        let item = |id: SharedString, icon: &'static str| {
            h_flex()
                .id(id)
                .w_full()
                .min_w_0()
                .gap_2()
                .px(px(10.))
                .py(px(6.))
                .rounded(theme::radius::MD)
                .text_size(theme::text::UI)
                .text_color(theme::primary())
                .cursor_pointer()
                .hover(|s| s.bg(theme::surface_strong()))
                .child(
                    crate::icons::ic(icon)
                        .size(px(14.))
                        .flex_none()
                        .text_color(theme::tertiary()),
                )
        };
        let mut menu = v_flex()
            .id("computer-switcher-menu")
            .w(px(280.))
            .p_1()
            .rounded(theme::radius::XL)
            .border_1()
            .border_color(theme::line_strong())
            .bg(theme::modal())
            .shadow(theme::shadow_pop())
            .on_mouse_down_out(cx.listener(|this, _: &MouseDownEvent, _, cx| {
                let s = &mut this.settings_page.computers;
                if s.switcher {
                    s.switcher = false;
                    s.switcher_closed = Some(std::time::Instant::now());
                    cx.notify();
                }
            }))
            .child(
                div()
                    .px(px(10.))
                    .py_1()
                    .text_size(theme::text::CAPTION)
                    .text_color(theme::subtle())
                    .child(t("computers.title")),
            );
        for comp in list {
            let opening = c.opening.as_deref() == Some(comp.key.as_str());
            let hub = matches!(comp.kind, Kind::Hub | Kind::Server);
            let open = comp.clone();
            let tip: SharedString = model::route_line(comp).into();
            let hint = if comp.current {
                crate::icons::ic("check")
                    .size(px(14.))
                    .text_color(theme::brand(300))
                    .into_any_element()
            } else if opening {
                crate::icons::spinner()
            } else {
                dot(comp.online).into_any_element()
            };
            menu = menu.child(
                item(
                    SharedString::from(format!("computer-option-{}", comp.key)),
                    comp.kind.icon(),
                )
                .when(hub && !comp.current, |el| el.opacity(0.5).cursor_default())
                .child(
                    v_flex()
                        .min_w_0()
                        .flex_1()
                        .child(div().truncate().child(model::name(comp)))
                        .child(
                            div()
                                .id(SharedString::from(format!(
                                    "computer-option-line-{}",
                                    comp.key
                                )))
                                .truncate()
                                .text_size(theme::text::CAPTION)
                                .text_color(theme::subtle())
                                .tooltip(move |w, cx| long_tip(tip.clone(), w, cx))
                                .child(model::switcher_line(comp)),
                        ),
                )
                .child(div().flex_none().child(hint))
                .on_click(cx.listener(move |this, _: &ClickEvent, _window, cx| {
                    if hub {
                        return;
                    }
                    this.settings_page.computers.switcher = false;
                    this.open_computer(open.clone(), cx);
                })),
            );
        }
        menu = menu
            .child(div().my_1().h(px(1.)).bg(theme::line_faint()))
            .child(
                item("computer-add".into(), "plus")
                    .child(t("computers.add"))
                    .on_click(cx.listener(|this, _: &ClickEvent, window, cx| {
                        this.settings_page.computers.switcher = false;
                        this.open_settings_at("computers".into(), window, cx);
                    })),
            )
            .child(
                item("computer-signin".into(), "log-in")
                    .child(t("shell.env.connect"))
                    .on_click(cx.listener(|this, _: &ClickEvent, window, cx| {
                        this.settings_page.computers.switcher = false;
                        this.open_hub_sign_in(None, window, cx);
                    })),
            )
            .child(
                item("computer-manage".into(), "settings-2")
                    .child(t("computers.manage"))
                    .on_click(cx.listener(|this, _: &ClickEvent, window, cx| {
                        this.settings_page.computers.switcher = false;
                        this.open_settings_at("computers".into(), window, cx);
                    })),
            );
        div()
            .relative()
            .h_0()
            .child(
                deferred(anchored().anchor(Anchor::BottomLeft).child(menu.occlude()))
                    .with_priority(1),
            )
            .into_any_element()
    }
}

/// spaced is a device code as the desktop app draws it: letters a little
/// apart (tracking-[0.15em]).
fn spaced(code: &str) -> String {
    code.chars()
        .map(|c| c.to_string())
        .collect::<Vec<_>>()
        .join("\u{200A}")
}

#[cfg(test)]
mod tests {
    use super::{hub_rows, hub_url, rich, service_label};
    use crate::hubs::SavedHub;
    use agentbox_api::Pool;

    #[test]
    fn a_typed_hub_address_gets_https_and_loses_its_slash() {
        assert_eq!(
            hub_url("hub.example.com/").as_deref(),
            Some("https://hub.example.com")
        );
        assert_eq!(hub_url("http://h:8080").as_deref(), Some("http://h:8080"));
        assert_eq!(hub_url("  "), None);
        assert_eq!(hub_url("ftp://x"), None);
    }

    #[test]
    fn hubs_merge_by_host_signed_in_ones_first() {
        let accounts = [SavedHub {
            url: "https://hub.example.com".into(),
            email: "me@x".into(),
            token: "t".into(),
        }];
        let pools = [
            Pool {
                name: "gpu".into(),
                hub: "https://HUB.example.com/".into(),
                ..Default::default()
            },
            Pool {
                name: "team".into(),
                hub: "https://other.example".into(),
                ..Default::default()
            },
        ];
        let rows = hub_rows(&accounts, &pools);
        assert_eq!(rows.len(), 2);
        assert!(rows[0].account.is_some());
        assert_eq!(rows[0].pools[0].name, "gpu");
        assert!(rows[1].account.is_none());
    }

    #[test]
    fn rich_text_keeps_the_words_and_marks_the_tagged_ones() {
        let (text, ranges) = rich("Signed in as <who>me@x</who>.");
        assert_eq!(text, "Signed in as me@x.");
        assert_eq!(&text[ranges[0].clone()], "me@x");
        let (text, ranges) = rich("a < b");
        assert_eq!((text.as_str(), ranges.len()), ("a < b", 0));
        assert_eq!(
            service_label("https://connect.useagentbox.dev"),
            agentbox_i18n::t("connect.serviceDefault")
        );
        assert_eq!(service_label("https://hub.example.com"), "hub.example.com");
    }
}
