//! Settings → Share (#813, #821, #822; ShareSettings.tsx): sharing projects
//! with another AgentBox. One intro line says what it is; then four cards.
//! Pairing works both ways at once: make a one-time link (POST
//! /v1/share/pairings, through the same page phones use) for another
//! AgentBox to paste, or paste one it made (POST /v1/share/remotes). Each
//! AgentBox given a link is a row that says at a glance whether it is
//! connected and what it reaches, and opens to choose its projects
//! (searchable, for many), what it may do and how many agents it may run here
//! (PATCH /v1/share/peers/{id}), and what it did (GET …/activity). The
//! AgentBoxes whose links were pasted here list the projects they share,
//! which show in the sidebar under Remote. This AgentBox's own name and
//! default limit come last. The section reads it all again every three
//! seconds while it is open (phone.rs's poll), and at once on the stream's
//! share events.
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

use agentbox_api::client::Method;
use agentbox_api::{
    AddShareRemoteRequest, ShareActivity, SharePairing, SharePeer, ShareRemote, ShareStatus,
    UpdateSharePeerRequest, UpdateShareRequest,
};
use agentbox_i18n::{t, tv};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_component::{h_flex, v_flex};

use super::super::AppView;
use super::super::controls::{
    Btn, Choice, button, error_line, labeled, note_in, segmented, settings_select_at, toggle,
};
use super::kit::{badge, enc, local_date, local_date_time, mono, note, panel, tick};
use super::{Entry, Group, entry, group};
use crate::theme;

/// MAX_SLOTS is the most agents a paired AgentBox may run here by default
/// (lib/shareSlots.ts maxShareSlots).
pub(super) const MAX_SLOTS: i64 = 64;

/// SLOTS are the limits a peer's own select offers; -1 is the default.
const SLOTS: [i64; 9] = [0, 1, 2, 3, 4, 6, 8, 12, 16];

/// ACTIVITY_PAGE is how many lines of a peer's activity show at first, and
/// MORE how many more each "Show more" adds.
const ACTIVITY_PAGE: usize = 8;
const MORE: usize = 20;

/// PREVIEW is how many of a peer's project names its row shows.
const PREVIEW: usize = 3;

/// The cards a message shows on.
const PAIR: &str = "share-pair";
const PEERS: &str = "share-peers";
const REMOTES: &str = "share-join";
const SELF: &str = "share-self";

#[derive(Default)]
pub(super) struct Share {
    st: Option<Result<ShareStatus, String>>,
    pairing: Option<SharePairing>,
    /// The peers there were when the status was last read, so a new one
    /// pairing with the link shown opens.
    peer_ids: Option<Vec<String>>,
    busy: bool,
    /// What went wrong and what was done, with the card that says it.
    error: Option<(&'static str, String)>,
    said: Option<(&'static str, String)>,
    /// The peer whose row is open (one at a time), its tab, whether its
    /// project list shows only those selected, and whether its Unpair asks.
    open: Option<String>,
    tab: Tab,
    only_selected: bool,
    confirm_unpair: bool,
    /// The project search empties on the next frame (share_sync).
    clear_search: bool,
    /// Each peer's activity, read once its row shows, and how much of it shows.
    activity: HashMap<String, Result<Vec<ShareActivity>, String>>,
    shown: HashMap<String, usize>,
    /// The name and default slots go into their fields on the next frame
    /// (share_sync), as they arrive.
    fill: bool,
}

/// Tab is an open peer's tab.
#[derive(Clone, Copy, Default, PartialEq, Eq, Debug)]
enum Tab {
    #[default]
    Projects,
    Permissions,
    Activity,
}

impl Tab {
    const ALL: [Tab; 3] = [Tab::Projects, Tab::Permissions, Tab::Activity];
    fn key(self) -> &'static str {
        match self {
            Tab::Projects => "projects",
            Tab::Permissions => "permissions",
            Tab::Activity => "activity",
        }
    }
    fn of(key: &str) -> Tab {
        Tab::ALL
            .into_iter()
            .find(|t| t.key() == key)
            .unwrap_or_default()
    }
}

/// Local is a project kept here, as a peer's picker shows it.
#[derive(Clone, Debug, PartialEq)]
struct Local {
    name: String,
    /// label is its display name, or its name when it has none.
    label: String,
}

/// PeerStatus is whether a peer is connected now (its event stream open
/// here), was seen once, or never was (lib/sharePeers.ts).
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum PeerStatus {
    Online,
    Seen,
    Never,
}

fn peer_status(online: bool, last_seen: &str) -> PeerStatus {
    if online {
        PeerStatus::Online
    } else if last_seen.is_empty() {
        PeerStatus::Never
    } else {
        PeerStatus::Seen
    }
}

/// reached is, of the projects kept here (in their order), the names a peer
/// reaches: all of them with all_projects, else those it was given that still
/// exist, so a removed project doesn't count.
fn reached(all_projects: bool, given: &[String], local: &[Local]) -> Vec<String> {
    local
        .iter()
        .filter(|p| all_projects || given.contains(&p.name))
        .map(|p| p.name.clone())
        .collect()
}

/// peer_limit is how many agents a peer may run here: its own limit, or the
/// default (-1).
fn peer_limit(slots: i64, default_slots: i64) -> i64 {
    if slots < 0 { default_slots } else { slots }
}

/// matching is the projects whose name or display name holds every word of
/// the query, in any case; all of them for an empty query.
fn matching<'a>(projects: impl IntoIterator<Item = &'a Local>, query: &str) -> Vec<&'a Local> {
    let words: Vec<String> = query.split_whitespace().map(str::to_lowercase).collect();
    projects
        .into_iter()
        .filter(|p| {
            let hay = format!("{} {}", p.name, p.label).to_lowercase();
            words.iter().all(|w| hay.contains(w.as_str()))
        })
        .collect()
}

/// choose turns the shown projects on or off in a selection, leaving the
/// hidden ones as they are, and keeps the order of `order` (the projects kept
/// here), so the request saves a stable list.
fn choose(selected: &[String], shown: &[String], on: bool, order: &[String]) -> Vec<String> {
    let mut next: HashSet<&str> = selected.iter().map(String::as_str).collect();
    for name in shown {
        if on {
            next.insert(name);
        } else {
            next.remove(name.as_str());
        }
    }
    order
        .iter()
        .filter(|n| next.contains(n.as_str()))
        .cloned()
        .collect()
}

/// preview is the first few names, and how many more there are.
fn preview(names: &[String], n: usize) -> (&[String], usize) {
    (&names[..names.len().min(n)], names.len().saturating_sub(n))
}

/// parse_slots is the default slots as typed: a whole number from 0 to
/// MAX_SLOTS, or None for anything else, which saves nothing
/// (lib/shareSlots.ts parseSlots).
pub(super) fn parse_slots(text: &str) -> Option<i64> {
    let s = text.trim();
    if s.is_empty() || !s.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    s.parse::<i64>().ok().filter(|n| *n <= MAX_SLOTS)
}

/// activity_text says what a peer did, in the app's language.
fn activity_text(a: &ShareActivity) -> String {
    let agent = [("agent", (&a.agent).into())];
    match a.kind.as_str() {
        "create-agent" if a.detail == "chat" => tv("peers.did.create-agent-chat", &agent),
        "create-agent" | "start-agent" | "stop-agent" | "remove-agent" | "prompt" | "answer"
        | "review" | "open-desktop" | "open-terminal" => {
            tv(&format!("peers.did.{}", a.kind), &agent)
        }
        "message" => t("peers.did.message"),
        "merge" if !a.agent.is_empty() => tv("peers.did.merge", &agent),
        "merge" => tv("peers.did.merge-pr", &[("number", (&a.detail).into())]),
        _ => tv("peers.did.other", &[("kind", (&a.kind).into())]),
    }
}

fn access_text(access: &str) -> String {
    match access {
        "view" => t("peers.access.view"),
        "chat" => t("peers.access.chat"),
        _ => t("peers.access.full"),
    }
}

fn status_text(p: &SharePeer) -> String {
    match peer_status(p.online, &p.last_seen) {
        PeerStatus::Online => t("share.status.online"),
        PeerStatus::Seen => tv(
            "share.status.seen",
            &[("when", (&super::defaults::time_ago(&p.last_seen)).into())],
        ),
        PeerStatus::Never => t("share.status.never"),
    }
}

/// apply is a peer with a change made to it, shown before it's saved.
fn apply(p: &mut SharePeer, req: &UpdateSharePeerRequest) {
    if let Some(v) = req.all_projects {
        p.all_projects = v;
    }
    if let Some(v) = &req.projects {
        p.projects = v.clone();
    }
    if let Some(v) = req.slots {
        p.slots = v;
    }
    if let Some(v) = &req.access {
        p.access = v.clone();
    }
    if let Some(v) = req.own_machine {
        p.own_machine = v;
    }
    if let Some(v) = req.sync {
        p.sync = v;
    }
}

/// heading is a card's title, and what goes at its right.
fn heading(title: String, aside: Option<AnyElement>) -> Div {
    h_flex()
        .min_w_0()
        .gap_3()
        .px_5()
        .pt_4()
        .pb_1()
        .child(
            div()
                .flex_1()
                .min_w_0()
                .truncate()
                .text_size(theme::text::UI)
                .font_weight(FontWeight::SEMIBOLD)
                .text_color(theme::primary())
                .child(title),
        )
        .children(aside)
}

/// caption is a small line in a colour of its own, cut at its width.
fn caption(text: impl Into<SharedString>, color: Hsla) -> Div {
    div()
        .min_w_0()
        .truncate()
        .text_size(theme::text::CAPTION)
        .text_color(color)
        .child(text.into())
}

/// titled is a half of the pairing card: what it does, and a line on how.
fn titled(title: String, text: String) -> Div {
    v_flex()
        .min_w_0()
        .child(
            div()
                .text_size(theme::text::UI)
                .font_weight(FontWeight::MEDIUM)
                .text_color(theme::secondary())
                .child(title),
        )
        .child(note(text))
}

/// machine_icon is a monitor in its tile, with a dot at its corner.
fn machine_icon(dot: Hsla) -> Div {
    div()
        .relative()
        .flex_none()
        .size(px(32.))
        .rounded_lg()
        .bg(theme::surface())
        .flex()
        .items_center()
        .justify_center()
        .child(
            crate::icons::ic("monitor")
                .size(px(16.))
                .text_color(theme::subtle()),
        )
        .child(
            div()
                .absolute()
                .bottom(px(-2.))
                .right(px(-2.))
                .size(px(10.))
                .rounded_full()
                .bg(dot),
        )
}

impl AppView {
    pub(super) fn share_groups(&self) -> Vec<Group> {
        vec![
            group(
                "share",
                "native.peers.title",
                vec![
                    entry(
                        PAIR,
                        "share.pair.title",
                        "share.pair.giveText",
                        "peers.peersKeywords",
                    ),
                    entry(
                        PEERS,
                        "share.peers.heading",
                        "peers.peersDescription",
                        "peers.peersKeywords",
                    ),
                    entry(
                        REMOTES,
                        "share.remotes.heading",
                        "peers.joinDescription",
                        "peers.joinKeywords",
                    ),
                    entry(
                        SELF,
                        "share.self.heading",
                        "peers.slotsDetails",
                        "share.self.keywords",
                    ),
                ],
            )
            .described("native.share.intro")
            .cards(),
        ]
    }

    fn share_status(&self) -> Option<&ShareStatus> {
        self.settings_page
            .share
            .st
            .as_ref()
            .and_then(|r| r.as_ref().ok())
    }

    /// share_locals are the projects kept here, in the sidebar's order.
    fn share_locals(&self) -> Vec<Local> {
        self.projects
            .iter()
            .filter(|x| x.remote.is_none())
            .map(|x| Local {
                name: x.name.clone(),
                label: if x.display_name.is_empty() {
                    x.name.clone()
                } else {
                    x.display_name.clone()
                },
            })
            .collect()
    }

    /// load_share reads the share status.
    pub(super) fn load_share(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = client.get::<ShareStatus>("/v1/share").await;
            this.update(cx, |this, cx| {
                this.got_share(res.map_err(|e| e.to_string()));
                this.want_activity(cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    /// got_share takes the status in: a peer that pairs while the link shows
    /// takes the link away and opens its row, to choose what it reaches.
    fn got_share(&mut self, res: Result<ShareStatus, String>) {
        let s = &mut self.settings_page.share;
        if let Ok(st) = &res {
            let ids: Vec<String> = st.peers.iter().map(|p| p.id.clone()).collect();
            if let (Some(had), Some(_)) = (&s.peer_ids, &s.pairing)
                && let Some(fresh) = st.peers.iter().find(|p| !had.contains(&p.id))
            {
                s.pairing = None;
                s.open = Some(fresh.id.clone());
                s.tab = Tab::Projects;
                s.only_selected = false;
                s.confirm_unpair = false;
                s.clear_search = true;
                s.said = Some((
                    PEERS,
                    tv("peers.pairedToast", &[("name", (&fresh.name).into())]),
                ));
            }
            s.peer_ids = Some(ids);
            let was = s.st.as_ref().and_then(|r| r.as_ref().ok());
            if was.is_none_or(|w| w.name != st.name || w.slots != st.slots) {
                s.fill = true;
            }
        }
        s.st = Some(res);
    }

    /// on_share_event takes the stream's share events: the status again
    /// while Settings shows it, and a peer's activity when it did something.
    pub(in crate::app) fn on_share_event(&mut self, peer: Option<String>, cx: &mut Context<Self>) {
        if !self.settings || self.settings_page.open != "phone" {
            return;
        }
        self.load_share(cx);
        if let Some(p) = peer {
            self.load_activity_of(p, cx);
        }
    }

    /// share_sync writes the name and the default slots into their fields
    /// once they're read, but not into the one being typed in, and empties
    /// the project search when another peer opens.
    pub(in crate::app) fn share_sync(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if std::mem::take(&mut self.settings_page.share.clear_search) {
            self.clear_field("share-search", window, cx);
        }
        if !self.settings_page.share.fill {
            return;
        }
        let Some(st) = self.share_status().cloned() else {
            return;
        };
        self.settings_page.share.fill = false;
        for (name, value) in [
            ("share-name", st.name),
            ("share-slots", st.slots.to_string()),
        ] {
            let Some(input) = self.settings_page.fields.get(name) else {
                continue;
            };
            let focused = input.read(cx).focus_handle(cx).is_focused(window);
            if !focused && input.read(cx).value() != value {
                input.update(cx, |i, cx| i.set_value(value, window, cx));
            }
        }
    }

    /// share_commit saves the name or the default slots as they're left or
    /// Enter is pressed: a slots field emptied, or holding anything but 0 to
    /// 64, saves nothing and goes back to what is saved.
    pub(super) fn share_commit(&mut self, name: &str, cx: &mut Context<Self>) {
        let Some(st) = self.share_status() else {
            return;
        };
        let typed = self.field_value(name, cx);
        let req = match name {
            "share-name" if typed != st.name => UpdateShareRequest {
                name: Some(typed),
                ..Default::default()
            },
            "share-slots" => match parse_slots(&typed) {
                Some(n) if n != st.slots => UpdateShareRequest {
                    slots: Some(n),
                    ..Default::default()
                },
                _ => {
                    self.settings_page.share.fill = true;
                    cx.notify();
                    return;
                }
            },
            _ => return,
        };
        self.share_call(
            SELF,
            Method::PATCH,
            "/v1/share".into(),
            serde_json::to_vec(&req).ok(),
            None,
            true,
            cx,
        );
    }

    /// share_call sends one request, says on its card what went wrong, and
    /// reads the status (and the projects, for a remote) again once it's
    /// done. `hold` keeps the page's buttons off until it's back.
    #[allow(clippy::too_many_arguments)]
    fn share_call(
        &mut self,
        card: &'static str,
        method: Method,
        path: String,
        body: Option<Vec<u8>>,
        said: Option<String>,
        hold: bool,
        cx: &mut Context<Self>,
    ) {
        if hold {
            self.settings_page.share.busy = true;
        }
        let client = self.client.clone();
        let remotes = path.starts_with("/v1/share/remotes");
        cx.spawn(async move |this, cx| {
            let res = client.raw(method, &path, body).await;
            this.update(cx, |this, cx| {
                let s = &mut this.settings_page.share;
                if hold {
                    s.busy = false;
                }
                match res {
                    Ok(_) => {
                        s.error = None;
                        if let Some(said) = said {
                            s.said = Some((card, said));
                        }
                        s.fill = true;
                    }
                    Err(e) => s.error = Some((card, e.to_string())),
                }
                this.load_share(cx);
                if remotes {
                    this.load_sidebar(cx);
                    this.reload_projects(cx);
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn pair_share(&mut self, cx: &mut Context<Self>) {
        self.settings_page.share.busy = true;
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = client
                .raw(Method::POST, "/v1/share/pairings", None)
                .await
                .and_then(|b| Ok(serde_json::from_slice::<SharePairing>(&b)?));
            this.update(cx, |this, cx| {
                let s = &mut this.settings_page.share;
                s.busy = false;
                match res {
                    Ok(p) => {
                        s.pairing = Some(p);
                        s.error = None;
                    }
                    Err(e) => s.error = Some((PAIR, format!("{} {e}", t("peers.pairFailed")))),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    /// update_peer saves a peer's change, showing it at once; the status
    /// read after it puts back what the daemon kept.
    fn update_peer(&mut self, id: &str, req: UpdateSharePeerRequest, cx: &mut Context<Self>) {
        if let Some(Ok(st)) = &mut self.settings_page.share.st
            && let Some(p) = st.peers.iter_mut().find(|p| p.id == id)
        {
            apply(p, &req);
        }
        self.share_call(
            PEERS,
            Method::PATCH,
            format!("/v1/share/peers/{}", enc(id)),
            serde_json::to_vec(&req).ok(),
            None,
            false,
            cx,
        );
    }

    /// choose_projects turns projects on or off for a peer, from what it
    /// reaches now.
    fn choose_projects(&mut self, id: &str, names: &[String], on: bool, cx: &mut Context<Self>) {
        let Some(p) = self
            .share_status()
            .and_then(|st| st.peers.iter().find(|p| p.id == id))
        else {
            return;
        };
        let local = self.share_locals();
        let order: Vec<String> = local.iter().map(|x| x.name.clone()).collect();
        let selected = reached(false, &p.projects, &local);
        let next = choose(&selected, names, on, &order);
        self.update_peer(
            id,
            UpdateSharePeerRequest {
                projects: Some(next),
                ..Default::default()
            },
            cx,
        );
    }

    /// toggle_peer opens a peer's row, closing the one open, or closes it.
    fn toggle_peer(&mut self, id: &str, window: &mut Window, cx: &mut Context<Self>) {
        let s = &mut self.settings_page.share;
        if s.open.as_deref() == Some(id) {
            s.open = None;
        } else {
            s.open = Some(id.to_string());
            s.tab = Tab::Projects;
            s.only_selected = false;
            s.confirm_unpair = false;
            self.clear_field("share-search", window, cx);
        }
        cx.notify();
    }

    /// join_share pastes another AgentBox's link.
    pub(super) fn join_share(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let link = self.field_value("share-link", cx);
        if link.is_empty() || self.settings_page.share.busy {
            return;
        }
        self.settings_page.share.busy = true;
        self.clear_field("share-link", window, cx);
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = client
                .post::<_, ShareRemote>("/v1/share/remotes", &AddShareRemoteRequest { link })
                .await;
            this.update(cx, |this, cx| {
                let s = &mut this.settings_page.share;
                s.busy = false;
                match res {
                    Ok(r) => {
                        s.error = None;
                        s.said =
                            Some((PAIR, tv("peers.joinedToast", &[("name", (&r.name).into())])));
                    }
                    Err(e) => s.error = Some((PAIR, e.to_string())),
                }
                this.load_share(cx);
                this.load_sidebar(cx);
                this.reload_projects(cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn load_activity_of(&mut self, peer: String, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = client
                .get::<Vec<ShareActivity>>(&format!(
                    "/v1/share/peers/{}/activity?limit=100",
                    enc(&peer)
                ))
                .await;
            this.update(cx, |this, cx| {
                this.settings_page
                    .share
                    .activity
                    .insert(peer, res.map_err(|e| e.to_string()));
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    /// want_activity reads the activity of every peer shown that hasn't been
    /// read yet (on the section's poll).
    pub(super) fn want_activity(&mut self, cx: &mut Context<Self>) {
        let ids: Vec<String> = self
            .share_status()
            .map(|st| {
                st.peers
                    .iter()
                    .filter(|p| !self.settings_page.share.activity.contains_key(&p.id))
                    .map(|p| p.id.clone())
                    .collect()
            })
            .unwrap_or_default();
        for id in ids {
            self.settings_page
                .share
                .activity
                .insert(id.clone(), Ok(Vec::new()));
            self.load_activity_of(id, cx);
        }
    }

    /// share_messages are what went wrong and what was done, on the card
    /// they're about.
    fn share_messages(&self, card: &str) -> Option<AnyElement> {
        let s = &self.settings_page.share;
        let error = s.error.as_ref().filter(|(c, _)| *c == card);
        let said = s.said.as_ref().filter(|(c, _)| *c == card);
        if error.is_none() && said.is_none() {
            return None;
        }
        Some(
            v_flex()
                .min_w_0()
                .gap_1()
                .px_5()
                .pb_2()
                .when_some(error, |el, (_, e)| el.child(error_line(e.clone())))
                .when_some(said, |el, (_, m)| {
                    el.child(note_in(m.clone(), theme::emerald(300)))
                })
                .into_any_element(),
        )
    }

    /// share_card is one of Share's four cards.
    pub(super) fn share_card(&self, e: &Entry, cx: &mut Context<Self>) -> AnyElement {
        let Some(st) = self.share_status() else {
            // Until the status is read there's nothing to show; a failed
            // read says so once, on the first card.
            return match (&self.settings_page.share.st, e.id) {
                (Some(Err(err)), PAIR) => panel(v_flex().id(PAIR))
                    .px_5()
                    .py_4()
                    .child(error_line(err.clone()))
                    .into_any_element(),
                _ => div().into_any_element(),
            };
        };
        match e.id {
            PAIR => self.share_pair(st, cx),
            PEERS => self.share_peers(st, cx),
            REMOTES => self.share_remotes(st, cx),
            _ => self.share_self(),
        }
    }

    /// share_pair pairs another AgentBox either way: a link for it, or its
    /// link.
    fn share_pair(&self, st: &ShareStatus, cx: &mut Context<Self>) -> AnyElement {
        let s = &self.settings_page.share;
        let typed = !self.field_value("share-link", cx).is_empty();
        // Pairing goes through the phone page: off, it says so in the app's
        // words.
        let not_ready = (!st.ready).then(|| {
            note(if self.settings_page.phone.lan_enabled() {
                tv("peers.noAddress", &[("error", (&st.error).into())])
            } else {
                t("peers.phonesOff")
            })
        });
        let give = v_flex()
            .flex_1()
            .min_w_0()
            .gap_2()
            .pr_5()
            .child(titled(t("share.pair.giveTitle"), t("share.pair.giveText")))
            .child(match &s.pairing {
                Some(p) => self.pairing_link(p, cx),
                None => h_flex()
                    .child(button(
                        "share-make",
                        t("share.pair.make"),
                        Btn::Secondary,
                        !st.ready || s.busy,
                        cx.listener(|this, _: &ClickEvent, _, cx| this.pair_share(cx)),
                    ))
                    .into_any_element(),
            })
            .children(not_ready);
        let take = v_flex()
            .flex_1()
            .min_w_0()
            .gap_2()
            .pl_5()
            .border_l_1()
            .border_color(theme::line_faint())
            .child(titled(t("share.pair.takeTitle"), t("share.pair.takeText")))
            .child(
                h_flex()
                    .min_w_0()
                    .gap_2()
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .child(self.input_small("share-link")),
                    )
                    .child(button(
                        "share-join",
                        t("peers.join"),
                        Btn::Primary,
                        !typed || s.busy,
                        cx.listener(|this, _: &ClickEvent, window, cx| this.join_share(window, cx)),
                    )),
            );
        panel(v_flex().id("share-pair-card"))
            .min_w_0()
            .child(heading(t("share.pair.title"), None))
            .child(
                h_flex()
                    .min_w_0()
                    .items_start()
                    .px_5()
                    .pt_2()
                    .pb_4()
                    .child(give)
                    .child(take),
            )
            .children(self.share_messages(PAIR))
            .into_any_element()
    }

    fn pairing_link(&self, p: &SharePairing, cx: &mut Context<Self>) -> AnyElement {
        let copy = p.link.clone();
        v_flex()
            .id("share-link")
            .min_w_0()
            .gap_2()
            .px_3()
            .py_2p5()
            .rounded(theme::radius::XL)
            .border_1()
            .border_color(theme::line())
            .bg(theme::surface())
            .child(
                h_flex()
                    .min_w_0()
                    .gap_2()
                    .child(
                        crate::icons::ic("link-2")
                            .size(px(16.))
                            .flex_none()
                            .text_color(theme::subtle()),
                    )
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .child(mono(p.link.clone())),
                    ),
            )
            .child(note(tv(
                "share.pair.linkNote",
                &[("time", (&local_date_time(&p.expires)).into())],
            )))
            .child(
                h_flex()
                    .gap_2()
                    .child(button(
                        "share-copy",
                        t("peers.copy"),
                        Btn::Secondary,
                        false,
                        cx.listener(move |this, _: &ClickEvent, _, cx| {
                            cx.write_to_clipboard(ClipboardItem::new_string(copy.clone()));
                            this.settings_page.share.said = Some((PAIR, t("peers.copied")));
                            cx.notify();
                        }),
                    ))
                    .child(button(
                        "share-link-cancel",
                        t("common.cancel"),
                        Btn::Ghost,
                        false,
                        cx.listener(|this, _: &ClickEvent, _, cx| {
                            this.settings_page.share.pairing = None;
                            cx.notify();
                        }),
                    )),
            )
            .into_any_element()
    }

    /// share_peers is every AgentBox given a link: one row each, one open.
    fn share_peers(&self, st: &ShareStatus, cx: &mut Context<Self>) -> AnyElement {
        let local = self.share_locals();
        let count = (!st.peers.is_empty()).then(|| {
            caption(st.peers.len().to_string(), theme::subtle())
                .flex_none()
                .into_any_element()
        });
        panel(v_flex().id("share-peers-card"))
            .min_w_0()
            .child(heading(t("share.peers.heading"), count))
            .children(self.share_messages(PEERS))
            .child(if st.peers.is_empty() {
                v_flex()
                    .items_center()
                    .gap_1()
                    .px_5()
                    .pt_6()
                    .pb_8()
                    .child(
                        div()
                            .mb_1()
                            .size(px(36.))
                            .rounded_xl()
                            .bg(theme::surface())
                            .flex()
                            .items_center()
                            .justify_center()
                            .child(
                                crate::icons::ic("monitor")
                                    .size(px(16.))
                                    .text_color(theme::subtle()),
                            ),
                    )
                    .child(
                        div()
                            .text_size(theme::text::UI)
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(theme::secondary())
                            .child(t("share.peers.emptyTitle")),
                    )
                    .child(
                        div()
                            .max_w(px(384.))
                            .text_center()
                            .text_size(theme::text::CAPTION)
                            .text_color(theme::subtle())
                            .child(t("share.peers.emptyText")),
                    )
                    .into_any_element()
            } else {
                v_flex()
                    .min_w_0()
                    .border_t_1()
                    .border_color(theme::line_faint())
                    .children(st.peers.iter().enumerate().map(|(i, p)| {
                        div()
                            .min_w_0()
                            .when(i > 0, |el| {
                                el.border_t_1().border_color(theme::line_faint())
                            })
                            .child(self.peer_row(p, st.slots, &local, cx))
                    }))
                    .into_any_element()
            })
            .into_any_element()
    }

    /// peer_row says at a glance whether a peer is connected and what it
    /// reaches, and opens to change it.
    fn peer_row(
        &self,
        p: &SharePeer,
        default_slots: i64,
        local: &[Local],
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let open = self.settings_page.share.open.as_deref() == Some(p.id.as_str());
        let reach = reached(p.all_projects, &p.projects, local);
        let limit = peer_limit(p.slots, default_slots);
        let labels: Vec<String> = reach
            .iter()
            .map(|n| {
                local
                    .iter()
                    .find(|x| &x.name == n)
                    .map_or_else(|| n.clone(), |x| x.label.clone())
            })
            .collect();
        let (names, more) = preview(&labels, PREVIEW);
        let mut names = names.join(", ");
        if more > 0 {
            names = format!(
                "{names} {}",
                tv("native.share.summary.more", &[("n", more.into())])
            );
        }
        let summary = format!(
            "{} · {} · {}",
            if p.all_projects {
                t("native.share.summary.all")
            } else {
                tv("native.share.summary.projects", &[("count", reach.len().into())])
            },
            tv("native.share.summary.slots", &[("n", limit.into())]),
            access_text(&p.access),
        );
        let online = peer_status(p.online, &p.last_seen) == PeerStatus::Online;
        let id = p.id.clone();
        let header =
            h_flex()
                .id(SharedString::from(format!("share-peer-toggle-{}", p.id)))
                .min_w_0()
                .gap_3()
                .px_5()
                .py_3()
                .cursor_pointer()
                .hover(|s| s.bg(theme::surface().opacity(0.6)))
                .on_click(cx.listener(move |this, _: &ClickEvent, window, cx| {
                    this.toggle_peer(&id, window, cx)
                }))
                .child(machine_icon(if online {
                    theme::emerald(400)
                } else {
                    theme::line_strong()
                }))
                .child(
                    v_flex()
                        .flex_1()
                        .min_w_0()
                        .gap_0p5()
                        .child(
                            h_flex()
                                .min_w_0()
                                .gap_2()
                                .child(
                                    div()
                                        .min_w_0()
                                        .truncate()
                                        .text_size(theme::text::UI)
                                        .font_weight(FontWeight::MEDIUM)
                                        .text_color(theme::primary())
                                        .child(p.name.clone()),
                                )
                                .child(
                                    caption(
                                        status_text(p),
                                        if online {
                                            theme::emerald(300)
                                        } else {
                                            theme::subtle()
                                        },
                                    )
                                    .flex_none(),
                                ),
                        )
                        .child(caption(summary, theme::subtle()))
                        .when(!p.all_projects && !reach.is_empty(), |el| {
                            el.child(caption(names, theme::faint()))
                        }),
                )
                .when(p.running > 0, |el| {
                    el.child(badge(
                        tv("native.share.summary.running", &[("n", p.running.into())]),
                        theme::accent(),
                    ))
                })
                .child(div().flex_none().text_color(theme::subtle()).child(
                    crate::motion::chevron(
                        SharedString::from(format!("share-chev-{}", p.id)),
                        open,
                        Some(px(16.)),
                    ),
                ));
        v_flex()
            .id(SharedString::from(format!("share-peer-{}", p.id)))
            .min_w_0()
            .when(open, |el| el.bg(theme::surface().opacity(0.4)))
            .child(header)
            .when(open, |el| {
                el.child(self.peer_editor(p, default_slots, local, cx))
            })
            .into_any_element()
    }

    /// peer_editor is an open row: its projects, what it may do, what it
    /// did, and Unpair.
    fn peer_editor(
        &self,
        p: &SharePeer,
        default_slots: i64,
        local: &[Local],
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let s = &self.settings_page.share;
        let tab = s.tab;
        let mut facts = tv(
            "defaults.phone.pairedOn",
            &[("date", (&local_date(&p.paired)).into())],
        );
        if !p.last_addr.is_empty() {
            facts = format!(
                "{facts} · {}",
                tv(
                    "defaults.phone.fromAddr",
                    &[("addr", (&p.last_addr).into())]
                )
            );
        }
        let (unpair_id, unpair_name) = (p.id.clone(), p.name.clone());
        let footer = h_flex()
            .min_w_0()
            .flex_wrap()
            .gap_3()
            .pt_3()
            .border_t_1()
            .border_color(theme::line_faint())
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .text_size(theme::text::CAPTION)
                    .text_color(theme::faint())
                    .child(facts),
            )
            .child(if s.confirm_unpair {
                h_flex()
                    .flex_none()
                    .gap_2()
                    .child(note_in(
                        tv("share.unpair.confirm", &[("name", (&p.name).into())]),
                        theme::secondary(),
                    ))
                    .child(button(
                        SharedString::from(format!("share-unpair-yes-{}", p.id)),
                        t("defaults.phone.unpair"),
                        Btn::Danger,
                        s.busy,
                        cx.listener(move |this, _: &ClickEvent, _, cx| {
                            this.settings_page.share.confirm_unpair = false;
                            this.share_call(
                                PEERS,
                                Method::DELETE,
                                format!("/v1/share/peers/{}", enc(&unpair_id)),
                                None,
                                Some(tv(
                                    "peers.unpairedToast",
                                    &[("name", (&unpair_name).into())],
                                )),
                                true,
                                cx,
                            )
                        }),
                    ))
                    .child(button(
                        SharedString::from(format!("share-unpair-no-{}", p.id)),
                        t("common.cancel"),
                        Btn::Ghost,
                        false,
                        cx.listener(|this, _: &ClickEvent, _, cx| {
                            this.settings_page.share.confirm_unpair = false;
                            cx.notify();
                        }),
                    ))
                    .into_any_element()
            } else {
                button(
                    SharedString::from(format!("share-unpair-{}", p.id)),
                    t("defaults.phone.unpair"),
                    Btn::DangerQuiet,
                    s.busy,
                    cx.listener(|this, _: &ClickEvent, _, cx| {
                        this.settings_page.share.confirm_unpair = true;
                        cx.notify();
                    }),
                )
            });
        v_flex()
            .min_w_0()
            .gap_3()
            .pr_5()
            .pb_4()
            .pl(px(64.))
            .child(segmented(
                &format!("share-tab-{}", p.id),
                Tab::ALL
                    .into_iter()
                    .map(|t_| (t_.key().into(), t(&format!("share.tab.{}", t_.key()))))
                    .collect(),
                Some(tab.key()),
                false,
                Rc::new(cx.listener(|this, v: &str, _, cx| {
                    this.settings_page.share.tab = Tab::of(v);
                    cx.notify();
                })),
            ))
            .child(match tab {
                Tab::Projects => self.project_picker(p, local, cx),
                Tab::Permissions => self.peer_permissions(p, default_slots, cx),
                Tab::Activity => self.peer_activity(p, cx),
            })
            .child(footer)
            .into_any_element()
    }

    /// project_picker chooses what a peer reaches: every project, or those
    /// ticked, found by search and turned on or off together.
    fn project_picker(&self, p: &SharePeer, local: &[Local], cx: &mut Context<Self>) -> AnyElement {
        let s = &self.settings_page.share;
        let query = self.field_value("share-search", cx);
        let only = s.only_selected;
        let selected = reached(false, &p.projects, local);
        let chosen: HashSet<&str> = selected.iter().map(String::as_str).collect();
        let shown = matching(
            local
                .iter()
                .filter(|x| !only || chosen.contains(x.name.as_str())),
            &query,
        );
        let shown_names: Vec<String> = shown.iter().map(|x| x.name.clone()).collect();
        let all_shown_on =
            !shown.is_empty() && shown.iter().all(|x| chosen.contains(x.name.as_str()));
        let none_shown_on = shown.iter().all(|x| !chosen.contains(x.name.as_str()));
        let all_on = p.all_projects;
        let all_id = p.id.clone();
        let switch = h_flex()
            .min_w_0()
            .items_start()
            .gap_3()
            .child(toggle(
                SharedString::from(format!("share-all-{}", p.id)),
                all_on,
                false,
                cx.listener(move |this, _: &ClickEvent, _, cx| {
                    this.update_peer(
                        &all_id,
                        UpdateSharePeerRequest {
                            all_projects: Some(!all_on),
                            ..Default::default()
                        },
                        cx,
                    )
                }),
            ))
            .child(
                v_flex()
                    .flex_1()
                    .min_w_0()
                    .gap_0p5()
                    .child(
                        div()
                            .text_size(theme::text::UI)
                            .text_color(theme::secondary())
                            .child(t("native.share.projects.all")),
                    )
                    .child(note(tv(
                        "native.share.projects.allHint",
                        &[("count", local.len().into())],
                    ))),
            );
        if all_on {
            return switch.into_any_element();
        }
        let (on_id, off_id) = (p.id.clone(), p.id.clone());
        let (on_names, off_names) = (shown_names.clone(), shown_names);
        let toolbar = h_flex()
            .min_w_0()
            .flex_wrap()
            .gap_2()
            .px_2p5()
            .py_2()
            .border_b_1()
            .border_color(theme::line_faint())
            .child(
                div()
                    .flex_1()
                    .min_w(px(160.))
                    .child(self.input_small("share-search")),
            )
            .child(segmented(
                &format!("share-only-{}", p.id),
                vec![
                    (
                        "all".into(),
                        tv("native.share.projects.showAll", &[("n", local.len().into())]),
                    ),
                    (
                        "selected".into(),
                        tv(
                            "native.share.projects.showSelected",
                            &[("n", selected.len().into())],
                        ),
                    ),
                ],
                Some(if only { "selected" } else { "all" }),
                false,
                Rc::new(cx.listener(|this, v: &str, _, cx| {
                    this.settings_page.share.only_selected = v == "selected";
                    cx.notify();
                })),
            ));
        let counts = h_flex()
            .min_w_0()
            .gap_2()
            .px_3()
            .py_1p5()
            .child(
                caption(
                    tv(
                        "native.share.projects.count",
                        &[
                            ("selected", selected.len().into()),
                            ("total", local.len().into()),
                        ],
                    ),
                    theme::subtle(),
                )
                .flex_1(),
            )
            .child(button(
                SharedString::from(format!("share-select-all-{}", p.id)),
                if query.is_empty() {
                    t("native.share.projects.selectAll")
                } else {
                    tv("native.share.projects.selectShown", &[("n", shown.len().into())])
                },
                Btn::Ghost,
                all_shown_on,
                cx.listener(move |this, _: &ClickEvent, _, cx| {
                    this.choose_projects(&on_id, &on_names, true, cx)
                }),
            ))
            .child(button(
                SharedString::from(format!("share-select-none-{}", p.id)),
                t("native.share.projects.selectNone"),
                Btn::Ghost,
                none_shown_on,
                cx.listener(move |this, _: &ClickEvent, _, cx| {
                    this.choose_projects(&off_id, &off_names, false, cx)
                }),
            ));
        let list = if shown.is_empty() {
            div()
                .px_3()
                .pb_3()
                .child(note(if query.is_empty() {
                    t("peers.nothingShared")
                } else {
                    tv("native.share.projects.noMatch", &[("query", (&query).into())])
                }))
                .into_any_element()
        } else {
            div()
                .id(SharedString::from(format!("share-project-list-{}", p.id)))
                .max_h(px(288.))
                .overflow_y_scroll()
                .px_1p5()
                .pb_1p5()
                .child(
                    h_flex()
                        .min_w_0()
                        .flex_wrap()
                        .children(shown.into_iter().map(|x| {
                            let on = chosen.contains(x.name.as_str());
                            let (id, name) = (p.id.clone(), x.name.clone());
                            div().w_1_2().min_w_0().p(px(0.5)).child(
                                h_flex()
                                    .id(SharedString::from(format!(
                                        "share-project-{}-{}",
                                        p.id, x.name
                                    )))
                                    .min_w_0()
                                    .gap_2p5()
                                    .px_2()
                                    .py_1p5()
                                    .rounded_lg()
                                    .text_size(theme::text::UI)
                                    .cursor_pointer()
                                    .when(on, |el| {
                                        el.bg(theme::brand(500).opacity(0.1))
                                            .text_color(theme::primary())
                                    })
                                    .when(!on, |el| {
                                        el.text_color(theme::secondary())
                                            .hover(|s| s.bg(theme::surface()))
                                    })
                                    .on_click(cx.listener(move |this, _: &ClickEvent, _, cx| {
                                        this.choose_projects(
                                            &id,
                                            std::slice::from_ref(&name),
                                            !on,
                                            cx,
                                        )
                                    }))
                                    .child(tick(on))
                                    .child(div().min_w_0().truncate().child(x.label.clone())),
                            )
                        })),
                )
                .into_any_element()
        };
        v_flex()
            .min_w_0()
            .gap_3()
            .child(switch)
            .child(
                v_flex()
                    .min_w_0()
                    .overflow_hidden()
                    .rounded(theme::radius::XL)
                    .border_1()
                    .border_color(theme::line())
                    .child(toolbar)
                    .child(counts)
                    .child(list),
            )
            .into_any_element()
    }

    /// peer_permissions is what a peer may do here and how many agents it
    /// may run, whether the agents its chat asks for may run on its own
    /// computer, and whether it may sync.
    fn peer_permissions(
        &self,
        p: &SharePeer,
        default_slots: i64,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let access = if p.access.is_empty() {
            "full"
        } else {
            p.access.as_str()
        };
        let limit = peer_limit(p.slots, default_slots);
        let own = p.own_machine;
        let own_note = if !own {
            t("peers.ownMachineOff")
        } else if p.machine {
            tv("peers.ownMachineOn", &[("name", (&p.name).into())])
        } else {
            tv("peers.ownMachineAway", &[("name", (&p.name).into())])
        };
        let sync = p.sync;
        let sync_note = if sync {
            tv("peers.sync.allowOn", &[("name", (&p.name).into())])
        } else {
            t("peers.sync.allowOff")
        };
        let mut slots = vec![Choice::new(
            "-1",
            tv("peers.slotsDefault", &[("n", default_slots.into())]),
        )];
        slots.extend(
            SLOTS
                .iter()
                .map(|n| Choice::new(n.to_string(), n.to_string())),
        );
        let (access_id, slots_id) = (p.id.clone(), p.id.clone());
        v_flex()
            .min_w_0()
            .gap_4()
            .child(
                h_flex()
                    .min_w_0()
                    .flex_wrap()
                    .items_start()
                    .gap_3()
                    .child(labeled(
                        t("native.peers.access"),
                        settings_select_at(
                            &format!("share-access-{}", p.id),
                            ["view", "chat", "full"]
                                .into_iter()
                                .map(|v| Choice::new(v, access_text(v)))
                                .collect(),
                            access,
                            false,
                            Rc::new(cx.listener(move |this, v: &str, _, cx| {
                                this.update_peer(
                                    &access_id,
                                    UpdateSharePeerRequest {
                                        access: Some(v.to_string()),
                                        ..Default::default()
                                    },
                                    cx,
                                )
                            })),
                            Anchor::TopLeft,
                        ),
                    ))
                    .child(labeled(
                        t("peers.slots"),
                        v_flex()
                            .gap_1()
                            .child(settings_select_at(
                                &format!("share-slots-{}", p.id),
                                slots,
                                &p.slots.to_string(),
                                false,
                                Rc::new(cx.listener(move |this, v: &str, _, cx| {
                                    if let Ok(n) = v.parse::<i64>() {
                                        this.update_peer(
                                            &slots_id,
                                            UpdateSharePeerRequest {
                                                slots: Some(n),
                                                ..Default::default()
                                            },
                                            cx,
                                        )
                                    }
                                })),
                                Anchor::TopLeft,
                            ))
                            .child(note(tv(
                                "peers.running",
                                &[("running", p.running.into()), ("slots", limit.into())],
                            ))),
                    )),
            )
            // Agents its chat messages ask to run on its own computer
            // (internal/daemon/sharemachines.go): on its accounts, not your
            // slots.
            .child(self.peer_switch(
                format!("share-own-machine-{}", p.id),
                own,
                t("peers.ownMachine"),
                own_note,
                {
                    let id = p.id.clone();
                    move |this: &mut AppView, cx: &mut Context<AppView>| {
                        this.update_peer(
                            &id,
                            UpdateSharePeerRequest {
                                own_machine: Some(!own),
                                ..Default::default()
                            },
                            cx,
                        )
                    }
                },
                cx,
            ))
            // Syncing (internal/daemon/sync.go): it copies the data of the
            // projects it reaches, and merges its own into this AgentBox.
            .child(self.peer_switch(
                format!("share-sync-{}", p.id),
                sync,
                t("peers.sync.allow"),
                sync_note,
                {
                    let id = p.id.clone();
                    move |this: &mut AppView, cx: &mut Context<AppView>| {
                        this.update_peer(
                            &id,
                            UpdateSharePeerRequest {
                                sync: Some(!sync),
                                ..Default::default()
                            },
                            cx,
                        )
                    }
                },
                cx,
            ))
            .into_any_element()
    }

    fn peer_switch(
        &self,
        id: String,
        on: bool,
        label: String,
        detail: String,
        flip: impl Fn(&mut AppView, &mut Context<AppView>) + 'static,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        h_flex()
            .min_w_0()
            .items_start()
            .gap_3()
            .child(toggle(
                SharedString::from(id),
                on,
                false,
                cx.listener(move |this, _: &ClickEvent, _, cx| flip(this, cx)),
            ))
            .child(
                v_flex()
                    .flex_1()
                    .min_w_0()
                    .gap_0p5()
                    .child(
                        div()
                            .text_size(theme::text::UI)
                            .text_color(theme::secondary())
                            .child(label),
                    )
                    .child(note(detail)),
            )
            .into_any_element()
    }

    /// peer_activity is what a paired AgentBox spent and did here, the
    /// newest first, with when (internal/daemon/shareactivity.go).
    fn peer_activity(&self, p: &SharePeer, cx: &mut Context<Self>) -> AnyElement {
        let s = &self.settings_page.share;
        let limit = s.shown.get(&p.id).copied().unwrap_or(ACTIVITY_PAGE);
        let all: &[ShareActivity] = match s.activity.get(&p.id) {
            Some(Ok(a)) => a,
            _ => &[],
        };
        let more = all.len() > limit;
        let id = p.id.clone();
        let usage = tv(
            "peers.usage",
            &[
                (
                    "tokens",
                    (&super::defaults::format_tokens(p.usage.tokens)).into(),
                ),
                ("minutes", p.usage.agent_minutes.into()),
            ],
        );
        v_flex()
            .min_w_0()
            .gap_2()
            .child(note(usage))
            .map(|el| match s.activity.get(&p.id) {
                Some(Err(e)) => el.child(error_line(e.clone())),
                _ if all.is_empty() => el.child(
                    div()
                        .text_size(theme::text::CAPTION)
                        .text_color(theme::faint())
                        .child(t("peers.activityEmpty")),
                ),
                _ => el.child(
                    v_flex()
                        .min_w_0()
                        .gap_1()
                        .border_l_1()
                        .border_color(theme::line_faint())
                        .pl_3()
                        .children(all.iter().take(limit).map(|a| {
                            h_flex()
                                .min_w_0()
                                .items_start()
                                .gap_2()
                                .text_size(theme::text::CAPTION)
                                .child(
                                    div()
                                        .w(px(112.))
                                        .flex_none()
                                        .text_color(theme::faint())
                                        .child(local_date_time(&a.at)),
                                )
                                .child(
                                    div()
                                        .flex_1()
                                        .min_w_0()
                                        .text_color(theme::secondary())
                                        .child(if a.project.is_empty() {
                                            activity_text(a)
                                        } else {
                                            format!("{} · {}", activity_text(a), a.project)
                                        }),
                                )
                        })),
                ),
            })
            .when(more, |el| {
                el.child(h_flex().child(button(
                    SharedString::from(format!("share-activity-more-{}", p.id)),
                    t("peers.activityMore"),
                    Btn::Ghost,
                    false,
                    cx.listener(move |this, _: &ClickEvent, _, cx| {
                        let n = this
                            .settings_page
                            .share
                            .shown
                            .entry(id.clone())
                            .or_insert(ACTIVITY_PAGE);
                        *n += MORE;
                        cx.notify();
                    }),
                )))
            })
            .into_any_element()
    }

    /// share_remotes is what other AgentBoxes share with this one: the
    /// projects in the sidebar under Remote, by whose they are.
    fn share_remotes(&self, st: &ShareStatus, cx: &mut Context<Self>) -> AnyElement {
        panel(v_flex().id("share-remotes-card"))
            .min_w_0()
            .child(heading(t("share.remotes.heading"), None))
            .children(self.share_messages(REMOTES))
            .child(if st.remotes.is_empty() {
                div()
                    .px_5()
                    .pt_1()
                    .pb_4()
                    .child(note(t("share.remotes.empty")))
                    .into_any_element()
            } else {
                v_flex()
                    .min_w_0()
                    .border_t_1()
                    .border_color(theme::line_faint())
                    .children(st.remotes.iter().enumerate().map(|(i, r)| {
                        div()
                            .min_w_0()
                            .when(i > 0, |el| {
                                el.border_t_1().border_color(theme::line_faint())
                            })
                            .child(self.remote_row(r, cx))
                    }))
                    .into_any_element()
            })
            .into_any_element()
    }

    fn remote_row(&self, r: &ShareRemote, cx: &mut Context<Self>) -> AnyElement {
        let busy = self.settings_page.share.busy;
        let id = r.id.clone();
        let names: Vec<&str> = self
            .projects
            .iter()
            .filter(|x| x.remote.as_ref().is_some_and(|m| m.id == r.id))
            .map(|x| {
                if x.display_name.is_empty() {
                    x.name.as_str()
                } else {
                    x.display_name.as_str()
                }
            })
            .collect();
        let machine = if r.machine {
            tv("peers.machineOn", &[("name", (&r.name).into())])
        } else {
            let why = if r.machine_error.is_empty() {
                t("peers.machineConnecting")
            } else {
                r.machine_error.clone()
            };
            tv(
                "peers.machineOff",
                &[("name", (&r.name).into()), ("why", (&why).into())],
            )
        };
        h_flex()
            .id(SharedString::from(format!("share-remote-{}", r.id)))
            .min_w_0()
            .gap_3()
            .px_5()
            .py_3()
            .child(machine_icon(if r.error.is_empty() {
                theme::emerald(400)
            } else {
                theme::rose(500)
            }))
            .child(
                v_flex()
                    .flex_1()
                    .min_w_0()
                    .gap_0p5()
                    .child(
                        h_flex()
                            .min_w_0()
                            .gap_2()
                            .child(
                                div()
                                    .min_w_0()
                                    .truncate()
                                    .text_size(theme::text::UI)
                                    .font_weight(FontWeight::MEDIUM)
                                    .text_color(theme::primary())
                                    .child(r.name.clone()),
                            )
                            .child(
                                caption(
                                    tv("peers.remoteProjects", &[("count", r.projects.into())]),
                                    theme::subtle(),
                                )
                                .flex_none(),
                            ),
                    )
                    .when(!names.is_empty(), |el| {
                        el.child(caption(names.join(", "), theme::secondary()))
                    })
                    .child(if r.error.is_empty() {
                        note(machine)
                    } else {
                        error_line(r.error.clone())
                    }),
            )
            .child(button(
                SharedString::from(format!("share-forget-{}", r.id)),
                t("peers.forget"),
                Btn::Ghost,
                busy,
                cx.listener(move |this, _: &ClickEvent, _, cx| {
                    this.share_call(
                        REMOTES,
                        Method::DELETE,
                        format!("/v1/share/remotes/{}", enc(&id)),
                        None,
                        None,
                        true,
                        cx,
                    )
                }),
            ))
            .into_any_element()
    }

    /// share_self is this AgentBox's side of it: what it is called, and how
    /// many agents each peer may run here unless its row says otherwise.
    fn share_self(&self) -> AnyElement {
        panel(v_flex().id("share-self-card"))
            .min_w_0()
            .child(heading(t("share.self.heading"), None))
            .child(
                h_flex()
                    .min_w_0()
                    .flex_wrap()
                    .items_start()
                    .gap_3()
                    .px_5()
                    .pt_2()
                    .pb_4()
                    .child(labeled(
                        t("peers.nameLabel"),
                        self.input_small("share-name"),
                    ))
                    .child(labeled(
                        t("peers.slotsLabel"),
                        v_flex()
                            .gap_1()
                            .child(self.input_small("share-slots"))
                            .child(note(t("peers.slotsDetails"))),
                    )),
            )
            .children(self.share_messages(SELF))
            .into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::{
        Local, PeerStatus, Tab, activity_text, choose, matching, parse_slots, peer_limit,
        peer_status, preview, reached,
    };
    use agentbox_api::ShareActivity;

    fn locals(names: &[(&str, &str)]) -> Vec<Local> {
        names
            .iter()
            .map(|(n, l)| Local {
                name: n.to_string(),
                label: if l.is_empty() { n } else { l }.to_string(),
            })
            .collect()
    }

    fn strings(v: &[&str]) -> Vec<String> {
        v.iter().map(|s| s.to_string()).collect()
    }

    #[test]
    fn default_slots_as_typed() {
        assert_eq!(parse_slots("3"), Some(3));
        assert_eq!(parse_slots(" 64 "), Some(64));
        assert_eq!(parse_slots("65"), None);
        assert_eq!(parse_slots(""), None);
        assert_eq!(parse_slots("-1"), None);
        assert_eq!(parse_slots("2.5"), None);
    }

    #[test]
    fn what_a_peer_did_reads_in_words() {
        let a = |kind: &str, agent: &str, detail: &str| ShareActivity {
            kind: kind.into(),
            agent: agent.into(),
            detail: detail.into(),
            ..Default::default()
        };
        assert_eq!(
            activity_text(&a("create-agent", "agent-3", "chat")),
            "had the chat make agent-3"
        );
        assert_eq!(
            activity_text(&a("create-agent", "agent-3", "")),
            "made agent-3"
        );
        assert_eq!(
            activity_text(&a("merge", "", "42")),
            "merged pull request #42"
        );
        assert_eq!(
            activity_text(&a("open-desktop", "agent-3", "")),
            "opened agent-3's desktop"
        );
        assert_eq!(activity_text(&a("teleport", "", "")), "did teleport");
    }

    #[test]
    fn a_peer_reaches_what_still_exists_in_local_order() {
        let local = locals(&[("api", ""), ("web", ""), ("docs", "")]);
        assert_eq!(reached(true, &[], &local), strings(&["api", "web", "docs"]));
        assert_eq!(
            reached(false, &strings(&["docs", "gone", "api"]), &local),
            strings(&["api", "docs"])
        );
        assert!(reached(false, &[], &local).is_empty());
    }

    #[test]
    fn a_peer_limit_falls_back_to_the_default() {
        assert_eq!(peer_limit(-1, 4), 4);
        assert_eq!(peer_limit(0, 4), 0);
        assert_eq!(peer_limit(8, 4), 8);
    }

    #[test]
    fn a_peer_is_online_seen_or_never() {
        assert_eq!(peer_status(true, ""), PeerStatus::Online);
        assert_eq!(
            peer_status(true, "2026-01-01T00:00:00Z"),
            PeerStatus::Online
        );
        assert_eq!(peer_status(false, "2026-01-01T00:00:00Z"), PeerStatus::Seen);
        assert_eq!(peer_status(false, ""), PeerStatus::Never);
    }

    #[test]
    fn search_matches_every_word_in_name_or_label() {
        let local = locals(&[("api", "Billing API"), ("web", ""), ("web-admin", "Admin")]);
        let names = |q: &str| -> Vec<String> {
            matching(&local, q).iter().map(|p| p.name.clone()).collect()
        };
        assert_eq!(names(""), strings(&["api", "web", "web-admin"]));
        assert_eq!(names("  "), strings(&["api", "web", "web-admin"]));
        assert_eq!(names("BILLING"), strings(&["api"]));
        assert_eq!(names("web admin"), strings(&["web-admin"]));
        assert!(names("nothing").is_empty());
    }

    #[test]
    fn choose_changes_only_the_shown_and_keeps_order() {
        let order = strings(&["a", "b", "c", "d"]);
        assert_eq!(
            choose(&strings(&["c"]), &strings(&["d", "a"]), true, &order),
            strings(&["a", "c", "d"])
        );
        assert_eq!(
            choose(&strings(&["a", "b", "c"]), &strings(&["b"]), false, &order),
            strings(&["a", "c"])
        );
        // A name no longer kept here drops out.
        assert_eq!(
            choose(&strings(&["gone"]), &strings(&["a"]), true, &order),
            strings(&["a"])
        );
    }

    #[test]
    fn preview_is_the_first_few_and_how_many_more() {
        let names = strings(&["a", "b", "c", "d", "e"]);
        assert_eq!(preview(&names, 3), (&names[..3], 2));
        assert_eq!(preview(&names[..2], 3), (&names[..2], 0));
        assert_eq!(preview(&[], 3), (&[][..], 0));
    }

    #[test]
    fn tabs_read_back_from_their_keys() {
        for t in Tab::ALL {
            assert_eq!(Tab::of(t.key()), t);
        }
        assert_eq!(Tab::of("nope"), Tab::Projects);
    }

    #[test]
    fn share_keys_are_in_the_catalog() {
        for key in [
            "native.share.intro",
            "share.pair.make",
            "share.peers.emptyTitle",
            "share.tab.permissions",
            "native.share.projects.selectShown",
            "share.unpair.confirm",
            "share.remotes.empty",
            "share.self.heading",
        ] {
            assert_ne!(agentbox_i18n::t(key), key, "{key}");
        }
        assert_eq!(
            agentbox_i18n::tv("native.share.summary.projects", &[("count", 0usize.into())]),
            "No projects"
        );
        assert_eq!(
            agentbox_i18n::tv("native.share.summary.slots", &[("n", 1usize.into())]),
            "up to 1 agent"
        );
    }
}
