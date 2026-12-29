//! The window: the v2 layout's sidebar (projects), main (the open chat) and
//! rail (the project's lead and agents, with their live state).
use std::time::Duration;

use agentbox_api::{
    AgentChange, ChatEvent, Client, EVENT_AGENT, EVENT_CHAT, EVENT_PROJECT, Event, Fleet,
    FleetAgent, Project,
};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_component::{h_flex, v_flex};

mod add_project;
pub(crate) mod agent;
mod alerts;
mod cockpit;
pub(crate) mod computers;
mod drafts;
pub use alerts::initial_bounds;
mod agent_settings;
pub(crate) mod agent_status;
mod connection;
pub(crate) mod controls;
mod foot;
mod here;
mod home_status;
mod issues;
mod kept;
mod machine_setup;
mod mem_bench;
mod memories;
mod merge;
mod new_agent;
mod new_task;
mod office_entry;
mod panel;
mod past;
mod pod;
mod presence;
mod projects_load;
pub(crate) mod pulls;
mod recap;
mod recap_card;
mod resources;
mod restart_hold;
mod review;
mod running;
mod schedules;
mod search;
mod sessions;
mod settings;
mod sidebar;
mod sidebar_actions;
mod sidebar_dialogs;
mod stale;
mod todos;
mod topbar;
mod tour;
mod update_poll;
mod usage;
mod views;
mod width;
mod work;

use crate::chat::{ChatAction, ChatView};
use crate::terminal::TerminalView;
use crate::vnc::VncView;
pub(crate) use settings::connectors::{PRESETS, Preset};

use crate::{bench, theme};
use agentbox_i18n::t;

/// state_label is an agent's state in the user's language (agent.state.*).
fn state_label(state: &str) -> String {
    let key = format!("agent.state.{state}");
    if agentbox_i18n::has(&key) {
        t(&key)
    } else {
        state.to_string()
    }
}

pub struct AppView {
    client: Client,
    projects: Vec<Project>,
    project: Option<String>,
    fleet: Vec<FleetAgent>,
    /// The fleets of the projects not shown, as last read (kept.rs).
    kept_fleets: kept::Kept<Vec<FleetAgent>>,
    /// The agents each project's lead runs on other computers, as their
    /// notices last described them (Fleet.remote): the panel's "On other
    /// computers".
    remote_agents: std::collections::HashMap<String, Vec<agentbox_api::RemoteAgent>>,
    fleet_error: Option<SharedString>,
    /// The Settings page's banner for a field it could not save; the projects
    /// read has its own state in `projects_load`.
    error: Option<SharedString>,
    /// The sidebar's read of the projects (projects_load.rs), and the read
    /// under way: a new one replaces (and so cancels) it.
    projects_load: projects_load::ProjectsLoad,
    _projects_read: Option<Task<()>>,
    connected: bool,
    /// The daemon's connection, and its start (connection.rs).
    conn: connection::Conn,
    /// A daemon older than this app, and its restart (stale.rs).
    stale: stale::StaleDaemon,
    /// What waits for you after AgentBox stopped unexpectedly (restart_hold.rs).
    restart_hold: restart_hold::RestartHoldState,
    /// When the update status was last read (update_poll.rs).
    update_poll: update_poll::UpdatePoll,
    /// The top bar's chips (topbar.rs).
    topbar: topbar::TopBar,
    /// The welcome tour and What's new (tour.rs).
    onboarding: tour::Onboarding,
    /// The top bar's meters (usage.rs).
    meters: usage::Meters,
    /// Which chat is open: "lead" or an agent's name.
    open: String,
    chat: Option<Entity<ChatView>>,
    /// The open agent's terminal, in the panel.
    terminal: Option<Entity<TerminalView>>,
    /// The open agent's desktop (VNC), in the panel.
    desktop: Option<Entity<VncView>>,
    /// The right-hand panel beside the chat.
    panel: panel::Panel,
    /// The open agent's page: its Snapshots, dialogs and info card.
    agent: agent::AgentPage,
    /// The panel's Browser, Android and picker (views.rs).
    views: views::Views,
    schedules: schedules::Schedules,
    memories: memories::MemoriesPage,
    /// The project's todo list, and every project's open count (todos.rs).
    todos: todos::Todos,
    issues: issues::Issues,
    agent_settings: agent_settings::AgentSettings,
    /// The past agent open (past.rs).
    past: past::Past,
    /// The panel's Resources view of an agent (resources.rs).
    resources: resources::Resources,
    /// What agents have running, its dialog and the Resources view's list
    /// (running.rs).
    running: running::Running,
    /// Home's Status tab (HomeView).
    home_status: home_status::HomeStatus,
    /// The window's presence lease (presence.rs).
    presence: presence::Presence,
    /// Who is in the shared projects, and what this window has open (here.rs).
    here: here::Here,
    /// The panel's widths, and its drawer (width.rs).
    widths: width::Widths,
    side: sidebar::Sidebar,
    /// The New task picker, while it's open.
    new_task: Option<new_task::NewTask>,
    /// The Settings page is open in the main area.
    settings: bool,
    settings_page: settings::SettingsPage,
    /// The lead's panel shows the project's settings, at this section
    /// (settings/panel.rs), over what it showed.
    panel_settings: Option<&'static str>,
    /// The Work page, while it's open in the main area.
    work: Option<Entity<work::WorkView>>,
    /// The Office (crate::office), made the first time it's opened and kept,
    /// and whether it's open over the window now.
    office: Option<Entity<crate::office::OfficeView>>,
    office_open: bool,
    /// Cockpit mode (cockpit.rs): over the page and the panel while open.
    cockpit: cockpit::Cockpit,
    /// The review, over everything, while it's open.
    review: Option<Entity<review::ReviewView>>,
    /// The open project's pull requests, and the one open over the window.
    pulls: pulls::Pulls,
    toasts: Entity<crate::toasts::Toasts>,
    /// A chat's picture or page opened large, over everything (large.rs).
    large: Entity<crate::large::Large>,
    /// The notices, the tray and the window's place (alerts.rs).
    alerts: alerts::Alerts,
    /// The lead's chat sessions, every project's.
    sessions: sessions::Sessions,
    /// The lead's chat should show another session: opened on the next frame.
    reopen_lead: bool,
    /// The focus last seen outside the window's tree (a text box no longer
    /// drawn, as Settings' search once Settings closes): keys go nowhere
    /// while it holds it, so the next frame gives it back to the root.
    stray_focus: Option<FocusHandle>,
    /// The lead's chat opened in the next moments takes the cursor in its
    /// message box (a new session: it may open twice, see session_shown).
    pub(crate) focus_lead: bool,
    /// The doctor's check being handed to the Home chat.
    asking_home: Option<String>,
    _chat_sub: Option<Subscription>,
    _subs: Vec<Subscription>,
    _review_sub: Option<Subscription>,
    _events: Task<()>,
}

impl AppView {
    /// overlaid is whether something is drawn over the window, which a
    /// page's webview (a child window, drawn over everything) must not hide.
    fn overlaid(&self) -> bool {
        self.new_task.is_some()
            || self.review.is_some()
            || self.pulls.open()
            || self.pulls.confirm.is_some()
            || self.agent.destroy.is_some()
            || self.agent.confirm.is_some()
            || self.agent.fork.is_some()
            || self.agent.rename.is_some()
            || self.agent.info.is_some()
            || self.past.continuing
            || self.past.deleting
            || self.schedules.dialog_open()
            || self.settings
            || self.work.is_some()
            || self.media_open()
            || self.office_open
            || self.cockpit.open
            || self.first_run_open()
            || self.onboarding_open()
            || self.running.open
    }

    /// first_run_open is whether the first run is the page.
    fn first_run_open(&self) -> bool {
        self.connected && self.settings_page.first_run.active
    }

    /// cut_off is the daemon never having answered: its page is the window.
    fn cut_off(&self) -> bool {
        !self.connected && !self.conn.answered
    }

    pub fn new(client: Client, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let events = Self::follow(client.clone(), window, cx);
        let pulls = pulls::Pulls::new(window, cx);
        let search_sub = cx.subscribe_in(
            &pulls.search,
            window,
            |this, _, ev: &gpui_component::input::InputEvent, _, cx| pulls::on_search(this, ev, cx),
        );
        let (views, views_sub) = views::Views::new(window, cx);
        let mut this = Self {
            client,
            projects: Vec::new(),
            project: None,
            fleet: Vec::new(),
            kept_fleets: Default::default(),
            remote_agents: Default::default(),
            fleet_error: None,
            error: None,
            projects_load: Default::default(),
            _projects_read: None,
            connected: false,
            conn: Default::default(),
            stale: Default::default(),
            restart_hold: Default::default(),
            update_poll: Default::default(),
            topbar: Default::default(),
            onboarding: Default::default(),
            meters: Default::default(),
            open: "lead".into(),
            chat: None,
            terminal: None,
            desktop: None,
            panel: panel::Panel::new(cx),
            agent: agent::AgentPage::new(window, cx),
            views,
            schedules: schedules::Schedules::new(window, cx),
            memories: Default::default(),
            todos: todos::Todos::new(window, cx),
            issues: issues::Issues::default(),
            agent_settings: agent_settings::AgentSettings::new(window, cx),
            past: past::Past::new(window, cx),
            resources: Default::default(),
            running: Default::default(),
            home_status: Default::default(),
            presence: Default::default(),
            here: Default::default(),
            widths: width::Widths::load(),
            side: sidebar::Sidebar::new(window, cx),
            new_task: None,
            settings: false,
            panel_settings: None,
            settings_page: settings::SettingsPage::new(window, cx),
            work: None,
            office: None,
            office_open: false,
            cockpit: Default::default(),
            review: None,
            pulls,
            toasts: crate::toasts::init(cx),
            large: crate::large::init(cx),
            alerts: Default::default(),
            sessions: sessions::Sessions::new(window, cx),
            reopen_lead: false,
            stray_focus: None,
            focus_lead: false,
            asking_home: None,
            _chat_sub: None,
            _subs: vec![search_sub, views_sub],
            _review_sub: None,
            _events: events,
        };
        // AGENTBOX_NATIVE_COCKPIT=1 opens cockpit mode at start, =<project>
        // or =<project>/<agent> focused there, once Settings says it's on.
        this.cockpit
            .set_pending(std::env::var("AGENTBOX_NATIVE_COCKPIT").ok());
        this.load_settings(window, cx);
        this.load_theme(window, cx);
        this.load_projects(window, cx);
        this.watch_connection(window, cx);
        this.watch_topbar(cx);
        this.start_alerts(window, cx);
        this.start_presence(window, cx);
        if let Ok(secs) =
            std::env::var("AGENTBOX_NATIVE_SCROLL_BENCH").map(|s| s.parse::<u64>().unwrap_or(3))
        {
            // Once the chat is in, scroll it up for a while and report frame times.
            cx.spawn_in(window, async move |this, cx| {
                cx.background_executor()
                    .timer(Duration::from_secs(secs))
                    .await;
                this.update_in(cx, |this, window, cx| {
                    if let Some(chat) = &this.chat {
                        chat.update(cx, |c, cx| c.scroll_bench(-24., 600, window, cx));
                    }
                })
                .ok();
            })
            .detach();
        }
        this.start_mem_bench(window, cx);
        this.start_computers(cx);
        this
    }

    /// follow applies the daemon's events for as long as the window is open.
    fn follow(client: Client, window: &mut Window, cx: &mut Context<Self>) -> Task<()> {
        let mut rx = client.events();
        cx.spawn_in(window, async move |this, cx| {
            while let Some(msg) = rx.recv().await {
                let ok = this.update_in(cx, |this, window, cx| this.on_event(msg, window, cx));
                if ok.is_err() {
                    return;
                }
            }
        })
    }

    fn on_event(&mut self, msg: Option<Event>, window: &mut Window, cx: &mut Context<Self>) {
        let Some(ev) = msg else {
            // (Re)connected: whatever happened meanwhile is in a fresh read.
            self.connected = true;
            self.tray_soon();
            self.load_settings(window, cx);
            self.load_theme(window, cx);
            if self.settings {
                self.load_settings_page(cx);
            }
            self.load_projects(window, cx);
            self.load_computers(cx);
            self.here.forget();
            self.load_here(cx);
            self.reload_review(cx);
            let names: Vec<String> = self.sessions.lists.keys().cloned().collect();
            for p in names {
                self.load_sessions(p, cx);
            }
            self.load_pulls(false, cx);
            self.reload_resources(cx);
            // A release found while the stream was down came in an event
            // this app never saw.
            self.load_update(cx);
            // And what a daemon that just started holds for you.
            self.load_restart_hold(cx);
            for chat in self.cockpit_chats() {
                chat.update(cx, |c, cx| c.load(cx));
            }
            self.cockpit_reconnected(window, cx);
            if let Some(chat) = &self.chat {
                chat.update(cx, |c, cx| c.load(cx));
            }
            return;
        };
        self.office_poke(cx);
        if alerts::moves_tray(&ev.r#type) {
            self.tray_soon();
        }
        match ev.r#type.as_str() {
            EVENT_AGENT => {
                let Ok(change) = serde_json::from_value::<AgentChange>(ev.data) else {
                    return;
                };
                if !self
                    .side
                    .apply_agent(&change.r#ref, Some(&change.state), None)
                    && !change.removed
                {
                    self.load_sidebar(cx);
                }
                self.check_agents(cx);
                cx.notify();
                let mine = self
                    .project
                    .as_deref()
                    .is_some_and(|p| change.r#ref.starts_with(&format!("{p}/")));
                if !mine {
                    return;
                }
                match self.fleet.iter().position(|a| a.r#ref == change.r#ref) {
                    Some(ix) if change.removed => {
                        let gone = self.fleet.remove(ix);
                        // Its chat was open: back to the lead's.
                        if self.open == gone.name {
                            self.open_chat("lead".into(), window, cx);
                        }
                    }
                    Some(ix) => {
                        let a = &mut self.fleet[ix];
                        // A pool agent's place in its pool's queue moves
                        // while its state stays initializing.
                        a.pool_queue = change.pool_queue;
                        a.pool_runner = change.pool_runner;
                        if a.state != change.state {
                            // Being made, it has a create job to cancel;
                            // once made, none, which the fleet says again.
                            if a.state == "initializing" {
                                a.create_job.clear();
                            }
                            a.state = change.state;
                        }
                    }
                    None => self.load_fleet(window, cx),
                }
                self.sync_chat_agent(cx);
                cx.notify();
            }
            EVENT_CHAT => {
                let Ok(chat_ev) = serde_json::from_value::<ChatEvent>(ev.data) else {
                    return;
                };
                // While a message sent from the open chat waits for its turn,
                // what its session says doesn't make it idle (shown_state).
                let state = chat_ev.session.as_ref().map(|s| match &self.chat {
                    Some(c) => c.read(cx).shown_state(&chat_ev.agent, s),
                    None => s.state.clone(),
                });
                if let Some(state) = &state {
                    let was = self.side.chat_of(&chat_ev.agent).map(str::to_string);
                    if self.side.apply_agent(&chat_ev.agent, None, Some(state)) {
                        self.check_agents(cx);
                        cx.notify();
                    }
                    // A lead session's own state, before the daemon's next
                    // read of where its sessions stand.
                    self.apply_session_chat(&chat_ev.agent, state, cx);
                    // The project rail's copy of the agent: its chat state
                    // (what its row says, "Needs you" until the request is
                    // answered) and whether its chat is working (busy).
                    let mut moved = was.is_some_and(|w| w != *state);
                    if agent_status::apply_chat_state(&mut self.fleet, &chat_ev.agent, state) {
                        moved = true;
                        cx.notify();
                    }
                    // The tray reads the daemon, which already knows: read it
                    // again when an agent's chat moves (a request waiting,
                    // answered), not for every streamed event.
                    if moved {
                        self.tray_soon();
                    }
                }
                // A lead's message changes its project's line in the sidebar,
                // and where its session stands (unread).
                if let Some((p, lead)) = chat_ev.agent.split_once('/')
                    && (lead == "lead" || lead.starts_with("lead."))
                    && chat_ev.item.as_ref().is_some_and(|i| {
                        !i.streaming && (i.kind == "user" || i.kind == "assistant")
                    })
                {
                    self.load_line(p.to_string(), cx);
                    self.load_sessions(p.to_string(), cx);
                }
                // Cockpit mode's chats follow their conversations too.
                for chat in self.cockpit_chats() {
                    if chat.read(cx).agent == chat_ev.agent {
                        let ev = chat_ev.clone();
                        chat.update(cx, |c, cx| c.apply(ev, cx));
                    }
                }
                if let Some(chat) = &self.chat
                    && chat.read(cx).agent == chat_ev.agent
                {
                    chat.update(cx, |c, cx| c.apply(chat_ev, cx));
                }
            }
            EVENT_PROJECT => self.load_projects(window, cx),
            agentbox_api::EVENT_RESTART_HOLD => {
                match serde_json::from_value::<agentbox_api::RestartHold>(ev.data) {
                    Ok(hold) => self.apply_restart_hold(hold, cx),
                    Err(_) => self.load_restart_hold(cx),
                }
            }
            agentbox_api::EVENT_LEAD_SESSIONS => {
                if let Ok(c) = serde_json::from_value::<agentbox_api::LeadSessionsChange>(ev.data) {
                    self.load_sessions(c.project, cx);
                }
            }
            agentbox_api::EVENT_LEAD_SESSION_STATUS => {
                if let Ok(c) =
                    serde_json::from_value::<agentbox_api::LeadSessionStatusChange>(ev.data)
                {
                    self.on_session_status(c.project, c.sessions, cx);
                }
            }
            agentbox_api::EVENT_SESSIONS_SETTLED => {
                if let Ok(c) = serde_json::from_value::<agentbox_api::SessionsSettled>(ev.data) {
                    let p = c.project.clone();
                    self.on_sessions_settled(c.project, c.sessions, cx);
                    self.load_sessions(p, cx);
                }
            }
            agentbox_api::EVENT_FILES => {
                if let Ok(change) = serde_json::from_value::<agentbox_api::FilesChange>(ev.data) {
                    self.on_files_event(change, cx);
                }
            }
            agentbox_api::EVENT_MEDIA => self.on_media_event(cx),
            agentbox_api::EVENT_AGENT_RESOURCES => self.on_resources_event(ev.data, cx),
            agentbox_api::EVENT_AGENT_EVENT => {
                if let Some(p) = ev.data.get("project").and_then(|v| v.as_str())
                    && self.project.as_deref() == Some(p)
                {
                    self.panel_sync(window, cx);
                }
            }
            agentbox_api::EVENT_PULLS => {
                let Ok(change) = serde_json::from_value::<agentbox_api::PullsChange>(ev.data)
                else {
                    return;
                };
                if self.project.as_deref() == Some(change.project.as_str()) {
                    self.load_pulls(false, cx);
                    if !change.unchanged {
                        self.load_fleet(window, cx);
                    }
                }
                if let Some(r) = self.review.clone() {
                    r.update(cx, |r, cx| r.pulls_moved(&change.project, cx));
                }
                if !change.unchanged {
                    self.reload_review(cx);
                }
            }
            agentbox_api::EVENT_REVIEW => self.reload_review(cx),
            agentbox_api::EVENT_THEME => self.load_theme(window, cx),
            agentbox_api::EVENT_UPDATE => self.on_update_event(ev.data, cx),
            agentbox_api::EVENT_NOTIFICATION => {
                if let Ok(n) = serde_json::from_value::<agentbox_api::Notification>(ev.data) {
                    self.on_notification(n, cx);
                }
            }
            agentbox_api::EVENT_QUESTION => {
                if let Some(p) = ev.data.get("project").and_then(|v| v.as_str()) {
                    self.load_questions(p.to_string(), cx);
                }
            }
            agentbox_api::EVENT_HERE => {
                if let Ok(ph) = serde_json::from_value::<agentbox_api::ProjectHere>(ev.data) {
                    self.here.apply(ph);
                    cx.notify();
                }
            }
            // Another AgentBox paired, unpaired or was given projects, or one
            // this one paired with came or went; or a paired one did
            // something here (Settings → Share).
            agentbox_api::EVENT_SHARE | agentbox_api::EVENT_LAN => self.on_share_event(None, cx),
            // Connect signed in or out, its tunnel, a device waiting for
            // approval (events.ts EventConnect).
            agentbox_api::EVENT_CONNECT => self.load_computers(cx),
            agentbox_api::EVENT_SHARE_ACTIVITY => {
                let peer = serde_json::from_value::<agentbox_api::ShareActivityEvent>(ev.data)
                    .map(|e| e.peer)
                    .ok();
                self.on_share_event(peer, cx)
            }
            // The agents the lead runs on other computers (the fleet's remote).
            agentbox_api::EVENT_REMOTE_AGENTS => {
                if let Ok(c) = serde_json::from_value::<agentbox_api::RemoteAgentsChange>(ev.data)
                    && self.project.as_deref() == Some(c.project.as_str())
                {
                    self.load_fleet(window, cx);
                }
            }
            agentbox_api::EVENT_TODO => {
                if let Some(p) = ev.data.get("project").and_then(|v| v.as_str()) {
                    self.on_todo_event(p, cx);
                }
            }
            // What the views polling for these would see next, at once.
            agentbox_api::EVENT_SCHEDULE => {
                if let Some(p) = ev.data.get("project").and_then(|v| v.as_str()) {
                    self.on_schedule_event(p, cx);
                }
            }
            agentbox_api::EVENT_JOB => {
                if let Ok(job) = serde_json::from_value::<agentbox_api::Job>(ev.data) {
                    self.job_changed(job, cx);
                }
            }
            agentbox_api::EVENT_USAGE => {
                if let Ok(u) = serde_json::from_value::<agentbox_api::Usage>(ev.data) {
                    self.meters.usage_changed(u);
                    cx.notify();
                }
            }
            agentbox_api::EVENT_DISK => {
                if let Ok(d) = serde_json::from_value::<agentbox_api::DiskGuard>(ev.data) {
                    self.meters.disk_changed(d);
                    cx.notify();
                }
            }
            agentbox_api::EVENT_CONNECTOR => {
                self.on_connector_event(cx);
            }
            // A group's agents carry it: the open project's fleet again.
            agentbox_api::EVENT_GROUP => {
                if ev.data.get("project").and_then(|v| v.as_str()) == self.project.as_deref() {
                    self.load_fleet(window, cx);
                }
            }
            _ => {}
        }
    }

    /// load_settings takes the language the user picked (Settings.language),
    /// unless AGENTBOX_NATIVE_LANG overrides it.
    fn load_settings(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        // The override is only the language's: the rest is read all the same.
        let lang = std::env::var("AGENTBOX_NATIVE_LANG").ok();
        if let Some(lang) = &lang {
            agentbox_i18n::set_language(lang);
        }
        let client = self.client.clone();
        cx.spawn_in(window, async move |this, cx| {
            if let Ok(s) = client.get::<agentbox_api::Settings>("/v1/settings").await {
                if lang.is_none() {
                    agentbox_i18n::set_language(&s.language);
                }
                this.update_in(cx, |this, window, cx| {
                    this.cockpit.offered = s.cockpit_mode;
                    // A cockpit asked for at start opens now that it's known
                    // whether it's on.
                    this.start_cockpit(window, cx);
                })
                .ok();
                cx.update(|window, _| window.refresh()).ok();
            }
        })
        .detach();
    }

    /// load_projects reads the projects, sending the read again while no
    /// daemon answers it (projects_load.rs): at launch that's before the
    /// daemon, or the VM it runs in, is up.
    fn load_projects(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !matches!(self.projects_load, projects_load::ProjectsLoad::Loaded) {
            self.projects_load = projects_load::ProjectsLoad::Waiting;
        }
        let client = self.client.clone();
        self._projects_read = Some(cx.spawn_in(window, async move |this, cx| {
            let began = std::time::Instant::now();
            let mut attempt = 0;
            let res = loop {
                let res = client.get::<Vec<Project>>("/v1/projects").await;
                let Err(e) = &res else { break res };
                attempt += 1;
                let reachless = agentbox_api::client::not_ready(e);
                let Ok(starting) = this.update(cx, |this, _| this.conn.starting.is_some()) else {
                    return;
                };
                match projects_load::retry_after(attempt, began.elapsed(), reachless, starting) {
                    Some(wait) => cx.background_executor().timer(wait).await,
                    None => break res,
                }
            };
            this.update_in(cx, |this, window, cx| {
                match res {
                    Ok(p) => {
                        this.projects = p;
                        this.load_sidebar(cx);
                        let mut names: Vec<String> =
                            this.projects.iter().map(|p| p.name.clone()).collect();
                        names.push(agentbox_api::HOME_PROJECT.into());
                        for n in names {
                            if !this.sessions.lists.contains_key(&n) {
                                this.load_sessions(n, cx);
                            }
                        }
                        this.projects_load = projects_load::ProjectsLoad::Loaded;
                        bench::mark("projects-loaded");
                        if this.project.is_none() {
                            // The app opens on Home, as v2 does; a benchmark
                            // opening an agent (AGENTBOX_NATIVE_OPEN) looks for
                            // it in fake-daemon's project, demo.
                            let first = match std::env::var_os("AGENTBOX_NATIVE_OPEN") {
                                Some(_) => this
                                    .projects
                                    .iter()
                                    .find(|p| p.name == "demo")
                                    .or(this.projects.first())
                                    .map(|p| p.name.clone()),
                                None => Some(agentbox_api::HOME_PROJECT.to_string()),
                            };
                            if let Some(first) = first {
                                this.select_project(first, window, cx);
                            }
                            // AGENTBOX_NATIVE_SETTINGS=<section> opens Settings there (checks).
                            if let Ok(id) = std::env::var("AGENTBOX_NATIVE_SETTINGS") {
                                this.open_settings_at(id, window, cx);
                            }
                            // AGENTBOX_NATIVE_VIEW=project:<name>|media|jobs|work
                            // opens that page at start (native/scripts/parity.sh).
                            if let Ok(v) = std::env::var("AGENTBOX_NATIVE_VIEW") {
                                match v.split_once(':') {
                                    // project:<name>[:pulls]
                                    Some(("project", p)) => {
                                        let (p, place) = p.split_once(':').unwrap_or((p, ""));
                                        this.select_project(p.to_string(), window, cx);
                                        if place == "pulls" {
                                            this.pulls.tab = pulls::RailTab::Pulls;
                                            this.load_pulls(false, cx);
                                        }
                                        // project:<name>:settings[:<section>]
                                        if let Some(rest) = place.strip_prefix("settings") {
                                            let section = rest.trim_start_matches(':');
                                            this.open_project_settings(section, window, cx);
                                        }
                                    }
                                    // home:status|memory, Home's tabs.
                                    Some(("home", tab)) => {
                                        this.sessions.home_tab =
                                            if tab == "status" { 1 } else { 2 };
                                        if tab != "status" {
                                            this.load_global_memory(cx);
                                        }
                                    }
                                    _ if v == "media" => {
                                        this.open_foot_page(foot::FootPage::Media, window, cx)
                                    }
                                    _ if v == "jobs" => {
                                        this.open_foot_page(foot::FootPage::Jobs, window, cx)
                                    }
                                    _ if v == "work" => {
                                        this.open_work(String::new(), String::new(), window, cx)
                                    }
                                    _ => {}
                                }
                            }
                            // AGENTBOX_NATIVE_OFFICE=1 opens the Office at start (checks, recordings).
                            if std::env::var_os("AGENTBOX_NATIVE_OFFICE").is_some() {
                                this.open_office(window, cx);
                            }
                        }
                    }
                    Err(e) => {
                        this.projects_load = projects_load::ProjectsLoad::Failed(
                            agentbox_i18n::tv(
                                "native.sidebar.unreachable",
                                &[("error", e.to_string().into())],
                            )
                            .into(),
                        )
                    }
                }
                cx.notify();
            })
            .ok();
        }));
    }

    fn load_fleet(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(project) = self.project.clone() else {
            return;
        };
        if project == agentbox_api::HOME_PROJECT {
            return; // Home's rail is every project's agents (rail_rows)
        }
        let client = self.client.clone();
        cx.spawn_in(window, async move |this, cx| {
            let res = client
                .get::<Fleet>(&format!("/v1/projects/{project}/fleet"))
                .await;
            this.update_in(cx, |this, window, cx| {
                match res {
                    Ok(f) => {
                        // The agents its lead runs on other computers (a
                        // paired AgentBox's, or the hub account's): kept by
                        // project, so a project's next visit shows them too.
                        if f.remote.is_empty() {
                            this.remote_agents.remove(&project);
                        } else {
                            this.remote_agents.insert(project.clone(), f.remote);
                        }
                        // A project no longer shown keeps what was read for its
                        // next visit, and never lands over the one that is.
                        let Some(agents) =
                            this.kept_fleets
                                .land(this.project.as_deref(), &project, f.agents)
                        else {
                            return;
                        };
                        this.fleet = agents;
                        this.fleet_error = None;
                        bench::mark("fleet-loaded");
                        // AGENTBOX_NATIVE_OPEN=<agent> opens that agent's chat at start (benchmarks).
                        if let Ok(open) = std::env::var("AGENTBOX_NATIVE_OPEN")
                            && this.open == "lead"
                            && this.fleet.iter().any(|a| a.name == open)
                        {
                            this.open_chat(open, window, cx);
                        }
                        this.panel_sync(window, cx);
                        this.sync_chat_agent(cx);
                    }
                    Err(e) if this.project.as_deref() == Some(project.as_str()) => {
                        this.fleet_error = Some(e.to_string().into())
                    }
                    Err(_) => return,
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn select_project(&mut self, name: String, window: &mut Window, cx: &mut Context<Self>) {
        self.close_media(cx);
        self.widths.nav = false;
        self.settings = false;
        self.work = None;
        self.side.page = None;
        self.sessions.history = false;
        self.sessions.reading = None;
        // Picking the project already open is only the navigation above and
        // the lead's chat below: its agents, sessions and pull requests are
        // neither cleared nor read again (an event or a reconnect refreshes
        // them, as it does any open project).
        // Moving to another shows what it last had (the rail's agents here, its
        // sessions and pull requests in their own caches) while the reads
        // replace that in place.
        if kept::select(
            &mut self.kept_fleets,
            &mut self.project,
            &mut self.fleet,
            &name,
        ) {
            self.load_sessions(name, cx);
            self.load_fleet(window, cx);
            self.load_pulls(false, cx);
        }
        self.open_chat("lead".into(), window, cx);
    }

    /// forget_computer drops what this window showed of the computer it
    /// leaves (settings/computers.rs switch_computer): the next one's
    /// projects come with the event stream's reconnect, and the window opens
    /// on its Home, as the desktop app's does.
    pub(super) fn forget_computer(&mut self, cx: &mut Context<Self>) {
        self.close_media(cx);
        self.settings = false;
        self.work = None;
        self.side.page = None;
        self.sessions.history = false;
        self.sessions.reading = None;
        self.sessions.lists.clear();
        self.kept_fleets = Default::default();
        self.fleet.clear();
        self.remote_agents.clear();
        self.projects.clear();
        self.here.forget();
        self.project = None;
        self.open = "lead".into();
        if self.chat.take().is_some() {
            crate::alloc::trim_soon();
        }
        cx.notify();
    }

    fn open_chat(&mut self, who: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(project) = self.project.clone() else {
            return;
        };
        let display = self
            .projects
            .iter()
            .find(|p| p.name == project)
            .map(|p| p.display_name.clone())
            .unwrap_or_else(|| {
                if project == agentbox_api::HOME_PROJECT {
                    t("shell.nav.home")
                } else {
                    project.clone()
                }
            });
        let (prefix, agent, title) = if who == "lead" {
            let (prefix, r, topic) = self.lead_target(&project);
            (
                prefix,
                r,
                format!(
                    "{display} · {}",
                    topic.unwrap_or_else(|| t("v2.header.lead"))
                ),
            )
        } else {
            let t = self
                .fleet
                .iter()
                .find(|a| a.name == who)
                .map(|a| a.title.clone())
                .or_else(|| {
                    self.side
                        .agents
                        .iter()
                        .find(|a| a.project == project && a.name == who)
                        .map(|a| a.title.clone())
                })
                .unwrap_or_default();
            (
                format!("/v1/agents/{project}/{who}"),
                format!("{project}/{who}"),
                format!("{who} · {t}"),
            )
        };
        self.keep_draft(cx);
        // The media viewer is over the chat that was shown, not another
        // one; the lead's chat opened again (a session's state changed) keeps it.
        if who != self.open {
            self.close_media(cx);
        }
        self.open = who;
        self.terminal = None;
        self.desktop = None;
        self.panel.forget();
        self.views.forget(window, cx);
        self.past.agent = None;
        self.agent.reset();
        let client = self.client.clone();
        // Under the top bar (and Home's own header), the chat draws no
        // title of its own, as Electron's.
        let header = false;
        let name = if self.open == "lead" {
            String::new()
        } else {
            self.open.clone()
        };
        let draft = self.side.drafts.get(&agent).cloned();
        let focus = self.focus_lead && self.open == "lead";
        let chat = cx.new(|cx| {
            let mut c = ChatView::new(client, prefix, agent, title.into(), window, cx);
            c.header = header;
            c.agent_name = name;
            if focus {
                c.focus_next = true;
            }
            if let Some(d) = &draft {
                c.set_draft(d, window, cx);
            }
            c
        });
        self._chat_sub = Some(cx.subscribe_in(&chat, window, Self::on_chat_action));
        // The chat left (its items, pictures, players) is let go here: its
        // pages go back to the system once freed (alloc.rs).
        if self.chat.replace(chat).is_some() {
            crate::alloc::trim_soon();
        }
        self.sync_chat_agent(cx);
        if self.open != "lead" {
            self.open_agent_panel(format!("{project}/{}", self.open), cx);
        }
        self.panel_sync(window, cx);
        cx.notify();
    }

    /// sync_chat_agent tells the open chat whether its agent sleeps.
    fn sync_chat_agent(&mut self, cx: &mut Context<Self>) {
        let state = self
            .open_agent()
            .map(|a| a.state.clone())
            .filter(|s| s == "stopped" || s == "paused");
        if let Some(chat) = &self.chat
            && chat.read(cx).asleep != state
        {
            chat.update(cx, |c, cx| {
                c.asleep = state;
                cx.notify();
            });
        }
    }

    /// sync_chat_people hands the open chat who else is in its project
    /// (here.rs), and, in a project another AgentBox shares with this one,
    /// its owner, for the chip that says where the lead's agents run.
    fn sync_chat_people(&mut self, cx: &mut Context<Self>) {
        let Some(chat) = self.chat.clone() else {
            return;
        };
        let (owner, people) = {
            let c = chat.read(cx);
            let project = c.agent.split_once('/').map_or("", |(p, _)| p);
            let owner = self
                .projects
                .iter()
                .find(|p| p.name == project)
                .and_then(|p| p.remote.as_ref())
                .map(|r| r.owner.clone());
            let people = self.people_in(project);
            if c.shared_by == owner && c.people.as_slice() == people {
                return;
            }
            (owner, people.to_vec())
        };
        chat.update(cx, |c, cx| {
            c.shared_by = owner;
            c.people = people;
            cx.notify();
        });
    }

    /// sync_chat_review hands a project's lead chat how many of its agents
    /// wait for review: the banner above its composer (ReviewCount's banner
    /// in ProjectChatPanel). Home's chat has none.
    fn sync_chat_review(&mut self, cx: &mut Context<Self>) {
        let n = match (&self.project, self.open.as_str()) {
            (Some(p), "lead") if !self.is_home() => self.to_review(p),
            _ => 0,
        };
        if let Some(chat) = &self.chat
            && chat.read(cx).review_count != n
        {
            chat.update(cx, |c, cx| {
                c.review_count = n;
                cx.notify();
            });
        }
        // An agent's chat: its review card (AgentReviewCard), from its review
        // item and its pull request (useAgentPr: the fleet's, else the item's).
        let card = self.open_agent().map(|a| {
            let item = self
                .side
                .review
                .iter()
                .find(|i| i.r#ref == a.r#ref)
                .cloned();
            let asked = !a.changes_requested.is_empty()
                && matches!(a.chat.as_str(), "running" | "starting" | "waiting");
            let pr =
                a.pr.clone()
                    .filter(|p| p.number > 0)
                    .or_else(|| item.as_ref().and_then(|i| i.pr.clone()));
            crate::chat::ReviewCard { item, asked, pr }
        });
        if let Some(chat) = &self.chat
            && chat.read(cx).review_card != card
        {
            chat.update(cx, |c, cx| {
                c.review_card = card;
                cx.notify();
            });
        }
    }

    /// sync_chat_requests hands the open chat the credential and connector
    /// requests waiting on you there (chat/requests.rs): a project's chat
    /// every one in the project (ProjectCredentialCards), an agent's the one
    /// it is blocked on (ChatCredentialCard). They come from the project's
    /// questions as last read, so a request is there whether it was asked
    /// while the chat was open, elsewhere, or before a reconnect.
    fn sync_chat_requests(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(chat) = self.chat.clone() else {
            return;
        };
        let (project, read_only) = {
            let c = chat.read(cx);
            (
                c.agent.split('/').next().unwrap_or("").to_string(),
                c.past || c.closed,
            )
        };
        let lead = self.open == "lead";
        let list = if read_only || self.is_home() {
            Vec::new()
        } else {
            let all = self.side.questions_of(&project);
            if lead {
                crate::chat::requests::for_lead(all)
            } else {
                crate::chat::requests::for_agent(all, &self.open)
            }
        };
        let current = chat.read(cx).requests.clone();
        let requests = match current {
            Some(r) => r,
            None if list.is_empty() => return,
            None => {
                let client = self.client.clone();
                let r = cx.new(|_| crate::chat::requests::Requests::new(client, lead));
                chat.update(cx, |c, _| c.requests = Some(r.clone()));
                r
            }
        };
        if requests.read(cx).given() != list.as_slice() {
            requests.update(cx, |r, cx| r.set(list, cx));
            chat.update(cx, |_, cx| cx.notify());
            window.refresh();
        }
    }

    /// open_agent_panel picks the view an agent's chat opens its panel on
    /// (lib/rightPanel.ts openAgentChat): its Desktop while it uses it (in
    /// the last two minutes, lib/pip.ts usingDesktop), else the view it
    /// showed last unless that was the Desktop, else its Timeline.
    fn open_agent_panel(&mut self, r: String, cx: &mut Context<Self>) {
        let shown = self.panel.views.get(&r).copied();
        let off = match shown {
            Some(v) if v != panel::PView::Desktop => v,
            _ => panel::PView::Timeline,
        };
        self.panel.views.insert(r.clone(), off);
        let running = self
            .fleet
            .iter()
            .any(|a| a.r#ref == r && a.state == "running");
        let Some(project) = r.split('/').next().map(str::to_string).filter(|_| running) else {
            return;
        };
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let uses = client
                .get::<Vec<agentbox_api::DesktopUse>>(&format!("/v1/projects/{project}/desktops"))
                .await
                .unwrap_or_default();
            let now = std::time::SystemTime::now();
            let using = uses.iter().any(|u| {
                u.r#ref == r
                    && humantime::parse_rfc3339_weak(
                        u.used_at
                            .split('.')
                            .next()
                            .unwrap_or(&u.used_at)
                            .trim_end_matches('Z'),
                    )
                    .ok()
                    .and_then(|at| now.duration_since(at).ok())
                    .is_some_and(|d| d.as_secs() < 120)
            });
            if using {
                this.update(cx, |this, cx| {
                    this.panel.views.insert(r, panel::PView::Desktop);
                    cx.notify();
                })
                .ok();
            }
        })
        .detach();
    }

    /// pulls_gone gives the lead's panel back to its agents when it shows
    /// pull requests the project turned off, or a link opened (RightPanel's
    /// pullsGone): once the projects are read.
    fn pulls_gone(&mut self) {
        if self.pulls.tab != pulls::RailTab::Pulls {
            return;
        }
        let Some(p) = self.project.as_ref() else {
            return;
        };
        if let Some(p) = self.projects.iter().find(|x| &x.name == p)
            && !p.pull_requests
        {
            self.pulls.tab = pulls::RailTab::Agents;
        }
    }

    /// open_agent_ref opens an agent's chat, in its own project.
    fn open_agent_ref(&mut self, r#ref: String, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(past) = r#ref.strip_prefix("past:") {
            return self.open_past(past.to_string(), window, cx);
        }
        let Some((p, a)) = r#ref.split_once('/') else {
            return;
        };
        // An agent no longer running anywhere is a past agent's record.
        let live = self.fleet.iter().any(|x| x.r#ref == r#ref)
            || self
                .side
                .agents
                .iter()
                .any(|x| x.project == p && x.name == a);
        if !live && self.panel.past_agent(&r#ref).is_some() {
            return self.open_past(r#ref, window, cx);
        }
        if self.project.as_deref() != Some(p) {
            self.select_project(p.to_string(), window, cx);
        }
        self.open_chat(a.to_string(), window, cx);
    }

    /// on_chat_action does what the chat asks of the window.
    fn on_chat_action(
        &mut self,
        _: &Entity<ChatView>,
        ev: &ChatAction,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        match ev.clone() {
            ChatAction::Rollback { checkpoint, n } => {
                self.agent.confirm = Some(agent::Confirm::Rollback { checkpoint, n });
                cx.notify();
            }
            ChatAction::Fork { checkpoint, n } => {
                let name = self.open.clone();
                self.start_fork(
                    agentbox_i18n::tv(
                        "chat.turn.forkTitle",
                        &[("name", (&name).into()), ("n", n.into())],
                    ),
                    t("chat.turn.forkDescription"),
                    agentbox_api::ForkRequest {
                        checkpoint,
                        ..Default::default()
                    },
                    window,
                    cx,
                );
            }
            ChatAction::OpenAgent(r) => self.open_agent_ref(r, window, cx),
            ChatAction::Sent(r) => self.mark_sent(&r, cx),
            ChatAction::SendFailed(r) => self.unmark_sent(&r, cx),
            ChatAction::OpenProject(p) => self.select_project(p, window, cx),
            ChatAction::ReviewProject => {
                if let Some(p) = self.project.clone() {
                    self.open_work(p, "review".into(), window, cx)
                }
            }
            ChatAction::ForkSession(item) => self.fork_session(item, window, cx),
            ChatAction::NewSession { text } => self.session_with_message(text, window, cx),
            ChatAction::ContinuePast => {
                self.past.continuing = true;
                cx.notify();
            }
            ChatAction::DeletePast => {
                self.past.deleting = true;
                cx.notify();
            }
            // Only the closed session's own view (History) emits these.
            ChatAction::ContinueClosed | ChatAction::ReopenClosed | ChatAction::DeleteClosed => {}
            ChatAction::Merge(project, number) => self.ask_merge(project, number, cx),
            ChatAction::OpenReview(item) => {
                // Waiting for a verdict while it finished and has none
                // (lib/work.ts awaitingReview).
                let waiting = !item.fingerprint.is_empty() && item.verdict.is_empty();
                let fallback = agentbox_api::WorkItem {
                    status: if waiting { "review" } else { "reviewed" }.into(),
                    item: *item,
                    ..Default::default()
                };
                // The card's item was read while the agent was live: ask the
                // work list, as the Work page does, whether it still is, and
                // open what it answers (past, status, report).
                let client = self.client.clone();
                let r = fallback.item.r#ref.clone();
                let project = r.split('/').next().unwrap_or_default().to_string();
                let agent = r.rsplit('/').next().unwrap_or_default().to_string();
                cx.spawn_in(window, async move |this, cx| {
                    let found = client
                        .get::<agentbox_api::WorkPage>(&format!(
                            "/v1/projects/{project}/work?q={agent}&limit=200"
                        ))
                        .await
                        .ok()
                        .and_then(|p| work_for(p, &r));
                    this.update_in(cx, |this, window, cx| {
                        this.open_review(found.unwrap_or(fallback), Vec::new(), window, cx)
                    })
                    .ok();
                })
                .detach();
            }
            ChatAction::Wake => {
                if let Some(a) = self.open_agent() {
                    let action = if a.state == "paused" {
                        agent_status::Action::Resume
                    } else {
                        agent_status::Action::Start
                    };
                    let r = a.r#ref.clone();
                    self.run_action(r, action, cx);
                }
            }
        }
    }

    /// lead_frame puts a lead's chat in Electron's frame (ProjectChatPanel's
    /// SessionChatPanel): its session tabs over a rounded-2xl card holding
    /// the session's header and the chat. A project's sits mx-6 mb-6 with a
    /// border (ProjectView); Home's has none, under Home's own header and
    /// tabs (HomeChatPanel). Anything else passes through.
    fn lead_frame(
        &self,
        lead_view: bool,
        no_session: bool,
        content: Div,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        if !lead_view {
            return content.into_any_element();
        }
        let home = self.is_home();
        if home && self.sessions.home_tab == 1 {
            return v_flex()
                .flex_1()
                .min_h_0()
                .child(self.render_home_header(cx))
                .child(div().flex_1().min_h_0().child(self.render_home_status(cx)))
                .into_any_element();
        }
        if home && self.sessions.home_tab == 2 {
            return v_flex()
                .flex_1()
                .min_h_0()
                .child(self.render_home_header(cx))
                // HomeChatPanel's memory tab: what it is, then what it
                // holds (GlobalMemoryPanel, as Settings shows it), which was
                // missing: the tab was its first sentence and nothing else.
                .child(
                    div()
                        .id("home-memory")
                        .flex_1()
                        .min_h_0()
                        .overflow_y_scroll()
                        .child(
                            v_flex()
                                .mx_auto()
                                .max_w(px(896.))
                                .w_full()
                                .px_8()
                                .pt_2()
                                .pb_7()
                                .gap_3()
                                .child(
                                    div()
                                        .text_size(theme::text::UI)
                                        .text_color(theme::muted())
                                        .child(t("chat.home.memoryIntro")),
                                )
                                .child(self.memory_card(cx)),
                        ),
                )
                .into_any_element();
        }
        let history = !home && self.sessions.history;
        v_flex()
            .flex_1()
            .min_h_0()
            .when(home, |el| el.child(self.render_home_header(cx)))
            .child(
                v_flex()
                    .flex_1()
                    .min_h_0()
                    .when(!home, |el| el.mx_6().mb_6())
                    // The history takes the tabs' place too (ProjectChatPanel's
                    // box(SessionHistory)).
                    .when(!history, |el| el.children(self.render_session_tabs(cx)))
                    .child(
                        v_flex()
                            .flex_1()
                            .min_h_0()
                            .when(!history, |el| el.mt(px(-1.)))
                            // No box around the conversation: Home's has
                            // nothing, a project's a hairline under its tabs.
                            .when(home, |el| {
                                el.rounded(theme::radius::XXL)
                                    .border_1()
                                    .border_color(gpui::transparent_black())
                            })
                            .when(!home, |el| {
                                el.rounded_b(theme::radius::XXL)
                                    .border_t_1()
                                    .border_color(theme::line_faint())
                                    .px(px(1.))
                                    .pb(px(1.))
                            })
                            .overflow_hidden()
                            .when(!no_session && !history, |el| {
                                el.children(self.render_session_header(cx))
                            })
                            .child(content),
                    ),
            )
            .into_any_element()
    }

    /// render_home_header is HomeChatPanel's head: Home and its subtitle,
    /// and the Chat, Status and Memory tabs.
    fn render_home_header(&self, cx: &mut Context<Self>) -> AnyElement {
        let tab = |ix: u8, icon: &'static str, label: String, cx: &mut Context<Self>| {
            let on = self.sessions.home_tab == ix;
            h_flex()
                .id(SharedString::from(format!("home-tab-{ix}")))
                .flex_none()
                .h_8()
                .px_3()
                .gap_2()
                .rounded_lg()
                .text_size(theme::text::UI)
                .font_weight(FontWeight::MEDIUM)
                .cursor_pointer()
                .text_color(if on { theme::title() } else { theme::muted() })
                .when(on, |el| el.bg(theme::surface_strong()))
                .when(!on, |el| el.hover(|el| el.text_color(theme::primary())))
                .on_click(cx.listener(move |this, _: &ClickEvent, _, cx| {
                    this.sessions.home_tab = ix;
                    if ix == 2 {
                        this.load_global_memory(cx);
                    }
                    cx.notify();
                }))
                .child(crate::icons::ic(icon).size(px(15.)))
                .child(label)
        };
        h_flex()
            .flex_none()
            .flex_wrap()
            .items_center()
            .justify_between()
            .gap_x_4()
            .gap_y_3()
            .px_8()
            .pb_3()
            .pt_5()
            .child(
                v_flex()
                    .min_w_0()
                    .child(
                        div()
                            .text_size(theme::text::DISPLAY)
                            .line_height(px(28.))
                            .font_weight(FontWeight::SEMIBOLD)
                            .text_color(theme::title())
                            .child(t("shell.nav.home")),
                    )
                    .child(
                        div()
                            .mt_0p5()
                            .text_size(theme::text::UI)
                            .text_color(theme::muted())
                            .child(t("chat.home.subtitle")),
                    ),
            )
            .child(
                h_flex()
                    .min_w_0()
                    .gap_3()
                    .child(
                        h_flex()
                            .gap_0p5()
                            .p(px(2.))
                            .rounded_lg()
                            .bg(theme::surface())
                            .child(tab(0, "messages-square", t("project.view.tab.chat"), cx))
                            .child(tab(1, "activity", t("native.chat.home.tab.status"), cx))
                            .child(tab(2, "brain", t("chat.home.tab.memory"), cx)),
                    )
                    // ChatMenu, on the chat's tab: it was a button that did
                    // nothing.
                    .when(self.sessions.home_tab == 0, |el| {
                        use gpui_component::button::{Button, ButtonVariants as _};
                        use gpui_component::menu::{DropdownMenu as _, PopupMenuItem};
                        let view = cx.entity().downgrade();
                        el.child(
                            Button::new("home-menu")
                                .ghost()
                                .compact()
                                .size(px(32.))
                                .text_color(theme::muted())
                                .icon(crate::icons::ic("ellipsis").size(px(15.)))
                                .tooltip(t("chat.menu.label"))
                                .dropdown_menu_with_anchor(Anchor::TopRight, move |menu, _, _| {
                                    let (v1, v2) = (view.clone(), view.clone());
                                    menu.min_w(px(200.))
                                        .item(
                                            PopupMenuItem::new(t("chat.menu.find"))
                                                .icon(crate::icons::ic("search"))
                                                .on_click(move |_, window, cx| {
                                                    v1.update(cx, |this, cx| {
                                                        if let Some(chat) = this.chat.clone() {
                                                            chat.update(cx, |c, cx| {
                                                                c.find_text(
                                                                    String::new(),
                                                                    window,
                                                                    cx,
                                                                )
                                                            });
                                                        }
                                                    })
                                                    .ok();
                                                }),
                                        )
                                        .item(
                                            PopupMenuItem::new(t("chat.tab.newChat"))
                                                .icon(crate::icons::ic("plus"))
                                                .on_click(move |_, _, cx| {
                                                    v2.update(cx, |this, cx| {
                                                        this.side.dialog = Some(
                                                            sidebar_dialogs::Dialog::NewChat {
                                                                project: agentbox_api::HOME_PROJECT
                                                                    .into(),
                                                            },
                                                        );
                                                        cx.notify();
                                                    })
                                                    .ok();
                                                }),
                                        )
                                }),
                        )
                    }),
            )
            .into_any_element()
    }

    fn is_home(&self) -> bool {
        self.project.as_deref() == Some(agentbox_api::HOME_PROJECT)
    }
}

impl AppView {
    /// show_terminal makes the open agent's terminal, for the panel.
    fn show_terminal(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(project) = self.project.clone() else {
            return;
        };
        if self.terminal.is_none() {
            let path = format!("/v1/agents/{project}/{}/terminal", self.open);
            let client = self.client.clone();
            self.terminal = Some(cx.new(|cx| TerminalView::new(client, path, cx)));
        }
        if let Some(t) = &self.terminal {
            let focus = t.read(cx).focus_handle().clone();
            focus.focus(window, cx);
        }
        cx.notify();
    }
}

impl Render for AppView {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        // What isn't drawn from here on is idle (pictures.rs).
        crate::pictures::frame();
        theme::keep_text_system(window);
        agent::modal_frame(window, cx);
        self.panel.track(&self.fleet);
        self.sync_chat_review(cx);
        self.sync_chat_people(cx);
        self.sync_chat_requests(window, cx);
        self.pulls_gone();
        self.presence_check(window, cx);
        self.here_check(window, cx);
        if self.settings {
            self.share_sync(window, cx);
        }
        bench::mark("first-render");
        controls::set_viewport(window.viewport_size());
        controls::set_scale(window.scale_factor());
        topbar::set_decorations(window);
        self.focus_tour(window, cx);
        // The tour's spotlight reads where its anchors were drawn last.
        crate::spot::measure(self.onboarding_touring());
        match window.focused(cx) {
            None => self.side.root_focus.focus(window, cx),
            // contains_focused reads the last frame's tree, where a box
            // focused as it opens isn't yet: only the same stray focus a
            // frame later is taken back.
            Some(f) if !self.side.root_focus.contains_focused(window, cx) => {
                if self.stray_focus.as_ref() == Some(&f) {
                    self.stray_focus = None;
                    self.side.root_focus.focus(window, cx);
                } else {
                    self.stray_focus = Some(f);
                    window.request_animation_frame();
                }
            }
            Some(_) => self.stray_focus = None,
        }
        // The sidebar's search follows a language switch.
        if self.side.lang != agentbox_i18n::language() {
            self.side.lang = agentbox_i18n::language();
            self.side.search.update(cx, |s, cx| {
                s.set_placeholder(t("v2.filters.search"), window, cx)
            });
        }
        self.widths.window = f32::from(window.viewport_size().width);
        if std::mem::take(&mut self.reopen_lead) && self.open == "lead" {
            cx.defer_in(window, |this, window, cx| {
                this.open_chat("lead".into(), window, cx)
            });
        }
        // The Office covers the window: nothing beneath it is drawn, so the
        // app's own motion (a working agent's pulse) costs nothing meanwhile.
        if let Some(office) = self.render_office() {
            return div()
                .id("app")
                .relative()
                .size_full()
                .bg(theme::ink())
                .child(office)
                .child(self.large.clone())
                .child(self.toasts.clone())
                .into_any_element();
        }
        // Cockpit mode, turned off in Settings while open, closes.
        if self.cockpit.open && !self.cockpit_offered() {
            self.leave_cockpit(cx);
        }
        let cockpit_open = self.cockpit.open;
        let cockpit = cockpit_open.then(|| self.render_cockpit(window, cx));
        let overlay = self.render_new_task(cx);
        let full_page = self.cut_off() || self.first_run_open();
        let lead_view = self.open == "lead"
            && !self.settings
            && self.work.is_none()
            && self.side.page.is_none()
            && self.project.is_some()
            && !full_page;
        let no_session = lead_view
            && self.project.as_ref().is_some_and(|p| {
                self.sessions.lists.contains_key(p) && self.sessions.current(p).is_none()
            });
        // What the page is, for its fade: the kind of page and whose.
        let page_key = SharedString::from(format!(
            "page-in-{}-{}-{}-{:?}-{:?}-{}{}{}",
            self.project.as_deref().unwrap_or(""),
            self.open,
            if self.settings {
                "settings"
            } else if self.work.is_some() {
                "work"
            } else if self.side.page.is_some() {
                "foot"
            } else {
                "chat"
            },
            self.agent.page.as_ref().map(std::mem::discriminant),
            self.side.page.as_ref().map(std::mem::discriminant),
            u8::from(self.sessions.history && lead_view),
            u8::from(no_session),
            u8::from(full_page),
        ));
        h_flex()
            .id("app")
            .track_focus(&self.side.root_focus)
            .relative()
            // Ctrl+N anywhere opens New task.
            // A session's keys go first: Ctrl+Tab and Ctrl+W are a text box's too.
            .capture_key_down(cx.listener(|this, ev: &KeyDownEvent, window, cx| {
                // A block open large has the keys first: its Escape, its
                // zoom, and no session's shortcut acting under it.
                if crate::large::is_open(cx) {
                    return;
                }
                // A confirmation open over the page hears Escape before
                // whatever text box still has the focus under it.
                if ev.keystroke.key == "escape"
                    && !ev.keystroke.modifiers.modified()
                    && agent::modal_escape(window, cx)
                {
                    cx.stop_propagation();
                    return;
                }
                // Escape leaves a session tab's rename as it was (the text
                // box itself has no cancel).
                if ev.keystroke.key == "escape"
                    && !ev.keystroke.modifiers.modified()
                    && this.sessions.renaming.take().is_some()
                {
                    cx.stop_propagation();
                    cx.notify();
                    return;
                }
                // Ctrl+/ lists the shortcuts from anywhere, a text box
                // included (where the key is otherwise the editor's own).
                if ev.keystroke.modifiers.secondary(cx)
                    && ev.keystroke.key == "/"
                    && this.side.dialog.is_none()
                {
                    this.side.dialog = Some(sidebar_dialogs::Dialog::Keys);
                    cx.notify();
                    cx.stop_propagation();
                    return;
                }
                if this.session_key(ev, window, cx) {
                    cx.stop_propagation();
                }
            }))
            .on_key_down(cx.listener(|this, ev: &KeyDownEvent, window, cx| {
                // Nothing opens under a block open large.
                if crate::large::is_open(cx) {
                    return;
                }
                if ev.keystroke.modifiers.secondary(cx)
                    && ev.keystroke.key == "n"
                    && this.new_task.is_none()
                {
                    this.open_new_task(window, cx);
                    cx.stop_propagation();
                }
                // Ctrl+K searches everything; Ctrl+/ lists the shortcuts.
                if ev.keystroke.modifiers.secondary(cx)
                    && ev.keystroke.key == "k"
                    && this.side.palette.is_none()
                {
                    this.open_search(window, cx);
                    cx.stop_propagation();
                }
                if ev.keystroke.modifiers.secondary(cx) && ev.keystroke.key == "," {
                    this.open_settings(window, cx);
                    cx.stop_propagation();
                }
                // Escape closes whatever is open over the page and has no
                // text box of its own to hear it: the shortcut sheet, a
                // confirmation, a popover.
                if ev.keystroke.key == "escape" && this.dismiss_top(cx) {
                    cx.stop_propagation();
                } else if ev.keystroke.key == "escape"
                    && !ev.keystroke.modifiers.modified()
                    && this.cockpit.open
                {
                    // Escape leaves cockpit mode, back where it was entered
                    // (a terminal's or a controlled desktop's own keys stop
                    // before here).
                    this.leave_cockpit(cx);
                    cx.stop_propagation();
                }
                // Ctrl+D opens the panel on the agents' list, and folds it
                // when it's there (panel_shortcut; a terminal's or a
                // controlled desktop's own keys stop before here).
                if ev.keystroke.modifiers.secondary(cx)
                    && ev.keystroke.key == "d"
                    && !this.is_home()
                    && this.project.is_some()
                {
                    this.panel_shortcut(window, cx);
                    cx.stop_propagation();
                }
                // Alt+← goes from an agent's chat back to its lead's, as
                // the sheet says (shortcuts.ts isBackToLeadShortcut). A
                // terminal's or a controlled desktop's own keys stop before
                // here; on a Mac a text box keeps ⌥← for moving a word.
                let m = ev.keystroke.modifiers;
                if m.alt
                    && !m.control
                    && !m.platform
                    && !m.shift
                    && ev.keystroke.key == "left"
                    && this.open != "lead"
                    && this.project.is_some()
                    && !this.settings
                    && this.work.is_none()
                    && !(cfg!(target_os = "macos")
                        && window
                            .focused(cx)
                            .is_some_and(|f| f != this.side.root_focus))
                {
                    this.open_chat("lead".into(), window, cx);
                    cx.stop_propagation();
                }
            }))
            .size_full()
            .bg(theme::ink())
            .text_color(theme::primary())
            .font_family(theme::SANS)
            .font_features(theme::sans_features())
            // Electron's line height (Tailwind's preflight: 1.5), not GPUI's φ.
            .line_height(relative(1.5))
            .child(theme::window_washes(window))
            .child(crate::webview::pages_begin())
            .when(self.widths.dragging(), |el| {
                el.cursor_col_resize()
                    .on_mouse_move(cx.listener(|this, ev: &MouseMoveEvent, _, cx| {
                        this.drag_to(ev.position.x, cx)
                    }))
                    .on_mouse_up(
                        MouseButton::Left,
                        cx.listener(|this, _: &MouseUpEvent, _, cx| this.drag_end(cx)),
                    )
            })
            .when(self.sidebar_docked() && !self.cockpit.open, |el| {
                el.child(self.render_sidebar(cx))
            })
            // TopBar over the page and the panel, as Electron's shell.
            .child(
                v_flex()
                    .flex_1()
                    .min_w_0()
                    .h_full()
                    .child(self.render_top_bar(cx))
                    .when_some(cockpit, |el, c| {
                        el.child(div().flex_1().min_h_0().min_w_0().child(c))
                    })
                    .when(!cockpit_open, |el| {
                        el.child(
                            h_flex()
                                .flex_1()
                                .min_h_0()
                                .min_w_0()
                                .child(
                                    v_flex()
                                        .flex_1()
                                        .min_w_0()
                                        .h_full()
                                        .when(!self.connected && self.conn.answered, |el| {
                                            el.child(self.render_offline_notice())
                                        })
                                        .when_some(
                                            self.render_stale_notice(cx).filter(|_| self.connected),
                                            |el, notice| el.child(notice),
                                        )
                                        .when_some(
                                            self.render_restart_hold_notice(cx)
                                                .filter(|_| self.connected),
                                            |el, notice| el.child(notice),
                                        )
                                        .when(
                                            !self.settings
                                                && self.work.is_none()
                                                && self.side.page.is_none()
                                                && self.chat.is_some()
                                                && !full_page,
                                            |el| {
                                                el.children(self.render_agent_header(cx))
                                                    .children(self.render_past_header(cx))
                                                    .children(self.render_machine_bar(cx))
                                                    .children(self.render_pool_wait(cx))
                                                    .when(!lead_view, |el| {
                                                        el.children(self.render_session_tabs(cx))
                                                            .when(!no_session, |el| {
                                                                el.children(
                                                                    self.render_session_header(cx),
                                                                )
                                                            })
                                                    })
                                            },
                                        )
                                        .child(
                                            self.lead_frame(
                                                lead_view,
                                                no_session,
                                                div()
                                                    .relative()
                                                    .flex_1()
                                                    .min_h_0()
                                                    // A page taking another's place fades
                                                    // up (Electron's animate-fade-in per view).
                                                    .child(crate::motion::fade_in(
                                                        div().size_full().child(match &self.chat {
                                                            _ if self.cut_off() => {
                                                                self.render_unreachable(cx)
                                                            }
                                                            _ if self.first_run_open() => {
                                                                self.render_first_run(cx)
                                                            }
                                                            _ if self.settings => {
                                                                self.render_settings(cx)
                                                            }
                                                            _ if self.work.is_some() => {
                                                                self.render_work(cx)
                                                            }
                                                            _ if self.side.page.is_some() => {
                                                                self.render_foot_page(cx)
                                                            }
                                                            Some(_)
                                                                if lead_view
                                                                    && self.sessions.history =>
                                                            {
                                                                self.render_history(cx)
                                                            }
                                                            Some(_) if no_session => {
                                                                self.render_no_session(cx)
                                                            }
                                                            Some(_)
                                                                if self.open != "lead"
                                                                    && self.agent.page
                                                                        == Some(
                                                                            agent::Page::Snapshots,
                                                                        ) =>
                                                            {
                                                                self.render_snapshots(cx)
                                                            }
                                                            Some(_)
                                                                if self.open != "lead"
                                                                    && self.agent.page
                                                                        == Some(
                                                                            agent::Page::Settings,
                                                                        ) =>
                                                            {
                                                                self.render_agent_settings(cx)
                                                            }
                                                            Some(chat) => {
                                                                chat.clone().into_any_element()
                                                            }
                                                            None => div()
                                                                .size_full()
                                                                .flex()
                                                                .items_center()
                                                                .justify_center()
                                                                .text_color(theme::faint())
                                                                .when(
                                                                    self.projects.is_empty(),
                                                                    |el| {
                                                                        el.child(t(
                                                                    "shell.sidebar.addFirst",
                                                                ))
                                                                    },
                                                                )
                                                                .into_any_element(),
                                                        }),
                                                        page_key,
                                                    ))
                                                    .children(self.render_media_viewer(cx)),
                                                cx,
                                            ),
                                        ),
                                )
                                // Home has no panel (its agents are its Status tab).
                                // Nor have Settings, Media, Jobs or everyone's Work
                                // (chatOf: a project's page or an agent's only);
                                // an agent's panel beside them was just in the way.
                                .when(
                                    !full_page
                                        && !self.is_home()
                                        && self.project.is_some()
                                        && !self.settings
                                        && self.side.page.is_none()
                                        && self
                                            .work
                                            .as_ref()
                                            .is_none_or(|w| !w.read(cx).project().is_empty()),
                                    |el| el.child(self.render_panel(cx)),
                                ),
                        )
                    }),
            )
            // Last, so it draws over the rest.
            .children(self.render_drawer(cx))
            .children(self.render_nav(cx))
            .children(self.render_desktop_full(cx))
            .children(overlay)
            .children(self.review.clone())
            .children(self.render_pull(cx))
            .children(self.render_merge_confirm(cx))
            .children(self.render_agent_dialogs(cx))
            .children(self.render_past_dialogs(cx))
            .children(self.render_schedule_dialogs(cx))
            .children(self.render_onboarding(window, cx))
            .children(self.render_usage_sent(cx))
            .children(self.render_sidebar_dialog(cx))
            .children(self.render_session_changes(cx))
            .children(self.render_move_agents(cx))
            .children(self.render_search(cx))
            .children(self.render_running(cx))
            .child(self.large.clone())
            .child(self.toasts.clone())
            .child(crate::webview::pages_end())
            .into_any_element()
    }
}

impl AppView {
    /// dismiss_top closes the one thing open over the page that Escape
    /// should close, the nearest first, and says whether there was one.
    fn dismiss_top(&mut self, cx: &mut Context<Self>) -> bool {
        if self.running.open {
            self.close_running(cx);
        } else if self.side.dialog.is_some() {
            self.side.dialog = None;
        } else if self.topbar.pop.is_some() {
            self.topbar.pop = None;
        } else if self.side.filter_open {
            self.side.filter_open = false;
        } else if self.settings_page.computers.switcher {
            self.settings_page.computers.switcher = false;
        } else if self.pulls.picker.is_some() {
            self.pulls.picker = None;
        } else if self.agent.info.is_some() {
            self.agent.info = None;
        } else if self.settings {
            // Settings' own Escape hears the key only with the focus inside
            // it; after a click on the page the focus is the window's.
            self.settings = false;
        } else {
            return false;
        }
        cx.notify();
        true
    }
}

/// work_for is the work item of `r#ref` in a work list searched by its agent's
/// name, which also matches other agents (agent-4 in agent-40).
fn work_for(page: agentbox_api::WorkPage, r#ref: &str) -> Option<agentbox_api::WorkItem> {
    page.items.into_iter().find(|w| w.item.r#ref == r#ref)
}

#[cfg(test)]
mod review_lookup_tests {
    use super::work_for;

    #[test]
    fn a_past_agents_work_item_keeps_its_flag() {
        let mk = |r: &str, past| agentbox_api::WorkItem {
            item: agentbox_api::ReviewItem {
                r#ref: r.into(),
                ..Default::default()
            },
            past,
            ..Default::default()
        };
        let page = agentbox_api::WorkPage {
            items: vec![mk("p/agent-4", false), mk("p/agent-40", true)],
            ..Default::default()
        };
        let w = work_for(page, "p/agent-40").unwrap();
        assert!(w.past);
        assert!(work_for(agentbox_api::WorkPage::default(), "p/agent-40").is_none());
    }
}
