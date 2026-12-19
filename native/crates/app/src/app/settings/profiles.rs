//! Account profiles (AccountProfiles.tsx): a named set of account choices
//! across every AI tool, which each project uses instead of choosing each
//! tool's accounts itself. Settings → AI accounts makes and edits them
//! (render_profiles) and says which project uses which
//! (render_project_profiles); a project's Settings shows and changes its own
//! (render_project_profile), and can choose one tool's accounts itself.
//!
//! The routes are the daemon's: GET/POST /v1/auth/account-profiles,
//! PATCH/DELETE /v1/auth/account-profiles/{id}, POST …/{id}/projects, and
//! PATCH /v1/projects/{p} for a project's own accounts and overrides.
//!
//! Every change shows at once, as Electron's optimistic mutations: the
//! profiles and projects are changed first, the save goes out, and only a
//! failed save puts them back, with the reason in a toast.
use std::collections::{BTreeSet, HashMap};
use std::rc::Rc;

use agentbox_api::client::Method;
use agentbox_api::{
    AccountProfile, AssignAccountProfileRequest, CreateAccountProfileRequest, Project,
    UpdateProjectRequest,
};
use agentbox_i18n::{t, tv};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_component::input::Input;
use gpui_component::tooltip::Tooltip;
use gpui_component::{Sizable as _, h_flex, v_flex};

use super::super::AppView;
use super::super::controls::{
    Btn, Choice, Row, button, button_icon, error_line, select, settings_select,
};
use super::Entry;
use super::defaults::ai_label;
use super::kit::{badge, enc, note, tick};
use super::matrix::{
    Choices, MatrixAccount, Patch, allowed_list, apply_patch, default_patch, effective_default,
    is_allowed, through_profile, toggle_patch, tool_of,
};
use crate::theme;

/// The profile name's field, and the projects list's filter (MORE_FIELDS).
pub(super) const NAME: &str = "profile-name";
pub(super) const FILTER: &str = "profiles-filter";

/// The page's account profiles.
#[derive(Default)]
pub(super) struct Profiles {
    pub list: Option<Result<Vec<AccountProfile>, String>>,
    /// The profile open in the editor; the first when none is.
    selected: Option<i64>,
    /// Whether Delete is asking.
    asking: bool,
    creating: bool,
    /// The projects ticked for giving a profile at once.
    picked: BTreeSet<String>,
    /// The profile whose name the name field holds.
    name_of: Option<i64>,
    /// A project's last failed save, under its row (SettingNote).
    errors: HashMap<String, String>,
}

/// One account, as a chip shows it.
struct Column {
    m: MatrixAccount,
    expired: bool,
    /// Its five-hour window used, when its tool reports one.
    usage: Option<f64>,
}

/// One tool's accounts (an OpenCode provider's on their own).
struct Table {
    key: String,
    title: String,
    accounts: Vec<Column>,
}

impl Table {
    fn matrix(&self) -> Vec<MatrixAccount> {
        self.accounts.iter().map(|c| c.m.clone()).collect()
    }
}

/// What a chip changes: a profile, or a project's own accounts.
#[derive(Clone)]
enum Whose {
    Profile(i64),
    Project(String),
}

fn label_of(p: &Project) -> String {
    if p.display_name.is_empty() {
        p.name.clone()
    } else {
        p.display_name.clone()
    }
}

impl AppView {
    fn profile_list(&self) -> &[AccountProfile] {
        match &self.settings_page.profiles.list {
            Some(Ok(l)) => l,
            _ => &[],
        }
    }

    fn profile_list_mut(&mut self) -> Option<&mut Vec<AccountProfile>> {
        match &mut self.settings_page.profiles.list {
            Some(Ok(l)) => Some(l),
            _ => None,
        }
    }

    fn current_profile(&self) -> Option<&AccountProfile> {
        let list = self.profile_list();
        let sel = self.settings_page.profiles.selected;
        list.iter()
            .find(|p| Some(p.id) == sel)
            .or(list.first())
    }

    /// account_tables are the tables of every tool with an account, as
    /// GET /v1/auth lists them (AccountProfiles.tsx's tables).
    fn account_tables(&self) -> Vec<Table> {
        let Some(auth) = self.settings_page.accounts.auth.as_ref() else {
            return Vec::new();
        };
        let mut out = Vec::new();
        if !auth.claude_accounts.is_empty() {
            out.push(Table {
                key: "claude".into(),
                title: ai_label("claude").into(),
                accounts: auth
                    .claude_accounts
                    .iter()
                    .map(|a| Column {
                        m: MatrixAccount { name: a.name.clone(), default: a.default },
                        expired: a.valid == "rejected",
                        usage: self.meters.five_hour("claude", &a.name),
                    })
                    .collect(),
            });
        }
        for (key, list) in [
            ("codex", &auth.codex_accounts),
            ("cursor", &auth.cursor_accounts),
            ("gemini", &auth.gemini_accounts),
            ("copilot", &auth.copilot_accounts),
        ] {
            if list.is_empty() {
                continue;
            }
            out.push(Table {
                key: key.into(),
                title: ai_label(key).into(),
                accounts: list
                    .iter()
                    .map(|a| Column {
                        m: MatrixAccount { name: a.name.clone(), default: a.default },
                        expired: a.expired,
                        usage: self.meters.five_hour(key, &a.name),
                    })
                    .collect(),
            });
        }
        let providers: BTreeSet<&str> = auth
            .open_code_accounts
            .iter()
            .map(|a| a.provider.as_str())
            .collect();
        for provider in providers {
            out.push(Table {
                key: format!("opencode/{provider}"),
                title: format!("{} · {provider}", ai_label("opencode")),
                accounts: auth
                    .open_code_accounts
                    .iter()
                    .filter(|a| a.provider == provider)
                    .map(|a| Column {
                        m: MatrixAccount { name: a.name.clone(), default: a.default },
                        expired: a.expired,
                        usage: None,
                    })
                    .collect(),
            });
        }
        out
    }

    /// load_profiles reads the profiles (GET /v1/auth/account-profiles).
    pub(super) fn load_profiles(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn_in(window, async move |this, cx| {
            let res = client
                .get::<Vec<AccountProfile>>("/v1/auth/account-profiles")
                .await
                .map_err(|e| e.to_string());
            this.update_in(cx, |this, window, cx| {
                this.settings_page.profiles.list = Some(res);
                this.sync_profile_name(false, window, cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    /// reload_profiles reads them again with no window to hand (after a
    /// failed save, or a delete).
    fn reload_profiles(&mut self, cx: &mut Context<Self>) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            if let Ok(l) = client
                .get::<Vec<AccountProfile>>("/v1/auth/account-profiles")
                .await
            {
                this.update(cx, |this, cx| {
                    this.settings_page.profiles.list = Some(Ok(l));
                    cx.notify();
                })
                .ok();
            }
        })
        .detach();
    }

    /// sync_profile_name puts the open profile's name in the name field,
    /// when it holds another's (or always, `force`).
    fn sync_profile_name(&mut self, force: bool, window: &mut Window, cx: &mut Context<Self>) {
        let Some((id, name)) = self.current_profile().map(|p| (p.id, p.name.clone())) else {
            return;
        };
        if !force && self.settings_page.profiles.name_of == Some(id) {
            return;
        }
        self.settings_page.profiles.name_of = Some(id);
        if let Some(i) = self.settings_page.fields.get(NAME) {
            i.update(cx, |i, cx| i.set_value(name, window, cx));
        }
    }

    fn select_profile(&mut self, id: i64, window: &mut Window, cx: &mut Context<Self>) {
        let pp = &mut self.settings_page.profiles;
        pp.selected = Some(id);
        pp.asking = false;
        self.sync_profile_name(false, window, cx);
        cx.notify();
    }

    /// rename_profile saves the name field as the open profile's name, as
    /// it's left or Enter is pressed; an empty one puts the name back.
    pub(super) fn rename_profile(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(p) = self.current_profile() else {
            return;
        };
        if self.settings_page.profiles.name_of != Some(p.id) {
            return;
        }
        let (id, old) = (p.id, p.name.clone());
        let next = self.field_value(NAME, cx);
        if !next.is_empty() && next != old {
            self.save_profile(id, Patch::default(), Some(next), cx);
        } else {
            self.sync_profile_name(true, window, cx);
        }
    }

    /// snapshot is what a failed save puts back.
    fn snapshot(&self) -> (Option<Vec<AccountProfile>>, Vec<Project>) {
        let list = match &self.settings_page.profiles.list {
            Some(Ok(l)) => Some(l.clone()),
            _ => None,
        };
        (list, self.projects.clone())
    }

    /// save_failed puts the snapshot back, says why, and reads the truth
    /// again (saveFailed).
    fn save_failed(
        &mut self,
        before: (Option<Vec<AccountProfile>>, Vec<Project>),
        err: String,
        cx: &mut Context<Self>,
    ) {
        if let Some(l) = before.0 {
            self.settings_page.profiles.list = Some(Ok(l));
        }
        self.projects = before.1;
        crate::toasts::error(cx, err);
        self.reload_profiles(cx);
        self.reload_projects(cx);
        cx.notify();
    }

    /// send is one request to the daemon, its answer's bytes or why not.
    fn send(
        &self,
        method: Method,
        path: String,
        body: Option<Vec<u8>>,
        cx: &mut Context<Self>,
        done: impl FnOnce(&mut Self, Result<Vec<u8>, String>, &mut Context<Self>) + 'static,
    ) {
        let client = self.client.clone();
        cx.spawn(async move |this, cx| {
            let res = client
                .raw(method, &path, body)
                .await
                .map(|b| b.to_vec())
                .map_err(|e| e.to_string());
            this.update(cx, |this, cx| done(this, res, cx)).ok();
        })
        .detach();
    }

    /// save_profile changes a profile's accounts (or its name): shown at
    /// once, through the projects using it too, and saved behind
    /// (useProfileSave).
    fn save_profile(&mut self, id: i64, patch: Patch, name: Option<String>, cx: &mut Context<Self>) {
        let before = self.snapshot();
        let mut changed = None;
        if let Some(list) = self.profile_list_mut()
            && let Some(p) = list.iter_mut().find(|p| p.id == id)
        {
            apply_patch(&Choices::of_profile(p), &patch).write_profile(p);
            if let Some(n) = &name {
                p.name = n.clone();
            }
            changed = Some(p.clone());
        }
        if let Some(profile) = &changed {
            for p in self.projects.iter_mut().filter(|p| p.account_profile == id) {
                *p = through_profile(p, profile);
            }
        }
        let mut req = patch.profile_request();
        req.name = name;
        let body = serde_json::to_vec(&req).unwrap_or_default();
        self.send(
            Method::PATCH,
            format!("/v1/auth/account-profiles/{id}"),
            Some(body),
            cx,
            move |this, res, cx| {
                if let Err(e) = res {
                    this.save_failed(before, e, cx);
                }
            },
        );
        cx.notify();
    }

    /// assign_profile makes projects use a profile, at once (useAssignProfile).
    fn assign_profile(&mut self, id: i64, projects: Vec<String>, cx: &mut Context<Self>) {
        let before = self.snapshot();
        if let Some(profile) = self.profile_list().iter().find(|p| p.id == id).cloned() {
            for p in self.projects.iter_mut().filter(|p| projects.contains(&p.name)) {
                *p = through_profile(p, &profile);
            }
        }
        if let Some(list) = self.profile_list_mut() {
            for p in list.iter_mut() {
                if p.id == id {
                    let mut all: BTreeSet<String> = p.projects.drain(..).collect();
                    all.extend(projects.iter().cloned());
                    p.projects = all.into_iter().collect();
                } else {
                    p.projects.retain(|n| !projects.contains(n));
                }
            }
        }
        for n in &projects {
            self.settings_page.profiles.errors.remove(n);
        }
        let body = serde_json::to_vec(&AssignAccountProfileRequest { projects: projects.clone() })
            .unwrap_or_default();
        self.send(
            Method::POST,
            format!("/v1/auth/account-profiles/{id}/projects"),
            Some(body),
            cx,
            move |this, res, cx| {
                if let Err(e) = res {
                    for n in &projects {
                        this.settings_page.profiles.errors.insert(n.clone(), e.clone());
                    }
                    this.save_failed(before, e, cx);
                }
            },
        );
        cx.notify();
    }

    /// free_name is base, or base 2, 3… when a profile has it already.
    fn free_name(&self, base: &str) -> String {
        let taken: BTreeSet<String> = self
            .profile_list()
            .iter()
            .map(|p| p.name.to_lowercase())
            .collect();
        if !taken.contains(&base.to_lowercase()) {
            return base.to_string();
        }
        (2..)
            .map(|n| format!("{base} {n}"))
            .find(|n| !taken.contains(&n.to_lowercase()))
            .unwrap_or_default()
    }

    /// create_profile makes a profile, a copy of `from` when it's not 0,
    /// and opens it, its name in the name field.
    fn create_profile(&mut self, name: String, from: i64, window: &mut Window, cx: &mut Context<Self>) {
        self.settings_page.profiles.creating = true;
        let body = serde_json::to_vec(&CreateAccountProfileRequest { name, from }).unwrap_or_default();
        let client = self.client.clone();
        cx.spawn_in(window, async move |this, cx| {
            let res = client
                .raw(Method::POST, "/v1/auth/account-profiles", Some(body))
                .await
                .map_err(|e| e.to_string())
                .and_then(|b| serde_json::from_slice::<AccountProfile>(&b).map_err(|e| e.to_string()));
            this.update_in(cx, |this, window, cx| {
                this.settings_page.profiles.creating = false;
                match res {
                    Ok(made) => {
                        let id = made.id;
                        if let Some(list) = this.profile_list_mut() {
                            list.push(made);
                        }
                        this.select_profile(id, window, cx);
                    }
                    Err(e) => crate::toasts::error(cx, e),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    /// delete_profile removes one; its projects move to the default.
    fn delete_profile(&mut self, id: i64, cx: &mut Context<Self>) {
        let before = self.snapshot();
        let pp = &mut self.settings_page.profiles;
        pp.selected = None;
        pp.asking = false;
        pp.name_of = None;
        if let Some(list) = self.profile_list_mut() {
            list.retain(|p| p.id != id);
        }
        self.send(
            Method::DELETE,
            format!("/v1/auth/account-profiles/{id}"),
            None,
            cx,
            move |this, res, cx| {
                match res {
                    Err(e) => this.save_failed(before, e, cx),
                    Ok(_) => {
                        this.reload_profiles(cx);
                        this.reload_projects(cx);
                    }
                }
            },
        );
        cx.notify();
    }

    /// save_project_accounts changes a project's own accounts for a tool it
    /// overrides, or which tools it overrides: shown at once, saved behind
    /// (useProjectAccountsSave).
    fn save_project_accounts(&mut self, project: String, req: UpdateProjectRequest, patch: Option<Patch>, cx: &mut Context<Self>) {
        let before = self.snapshot();
        let profile = self
            .projects
            .iter()
            .find(|p| p.name == project)
            .and_then(|p| self.profile_list().iter().find(|x| x.id == p.account_profile).cloned());
        if let Some(p) = self.projects.iter_mut().find(|p| p.name == project) {
            if let Some(over) = &req.account_overrides {
                p.account_overrides = over.clone();
                if let Some(profile) = &profile {
                    *p = through_profile(p, profile);
                }
            } else if let Some(patch) = &patch {
                apply_patch(&Choices::of_project(p), patch).write_project(p);
                let mut own: BTreeSet<String> = p.account_overrides.drain(..).collect();
                own.extend(patch.tools());
                p.account_overrides = own.into_iter().collect();
            }
        }
        self.settings_page.profiles.errors.remove(&project);
        let body = serde_json::to_vec(&req).unwrap_or_default();
        let name = project.clone();
        self.send(
            Method::PATCH,
            format!("/v1/projects/{}", enc(&project)),
            Some(body),
            cx,
            move |this, res, cx| match res.and_then(|b| {
                serde_json::from_slice::<Project>(&b).map_err(|e| e.to_string())
            }) {
                Ok(saved) => {
                    if let Some(p) = this.projects.iter_mut().find(|p| p.name == saved.name) {
                        *p = saved;
                    }
                    cx.notify();
                }
                Err(e) => {
                    this.settings_page.profiles.errors.insert(name, e.clone());
                    this.save_failed(before, e, cx);
                }
            },
        );
        cx.notify();
    }

    /// patch_choices sends a chip's change to whoever it's of.
    fn patch_choices(&mut self, whose: &Whose, patch: Patch, cx: &mut Context<Self>) {
        match whose {
            Whose::Profile(id) => self.save_profile(*id, patch, None, cx),
            Whose::Project(name) => {
                let req = patch.project_request();
                self.save_project_accounts(name.clone(), req, Some(patch), cx)
            }
        }
    }

    /// profiles_entry draws Settings → AI accounts' two profile settings,
    /// and a project's own row.
    pub(super) fn profiles_entry(&self, e: &Entry, cx: &mut Context<Self>) -> Option<AnyElement> {
        Some(match e.id {
            "account-profiles" => self.render_profiles(cx),
            "project-accounts" => self.render_project_profiles(cx),
            "p-ai-accounts" => self.render_project_profile(&e.scope, e, cx),
            _ => return None,
        })
    }

    /// render_profiles is AccountProfiles: the profiles as tabs, and the
    /// open one's name, copy, delete and accounts per tool.
    fn render_profiles(&self, cx: &mut Context<Self>) -> AnyElement {
        let pp = &self.settings_page.profiles;
        let pad = || v_flex().min_w_0().px_5().py_4().gap_4();
        match &pp.list {
            None => return pad().child(note(t("common.loading"))).into_any_element(),
            Some(Err(e)) => return pad().child(error_line(e.clone())).into_any_element(),
            Some(Ok(_)) => {}
        }
        if self.settings_page.accounts.auth.is_none() {
            return pad().child(note(t("common.loading"))).into_any_element();
        }
        let list = self.profile_list();
        let current = self.current_profile();
        let creating = pp.creating;
        let tabs = h_flex()
            .min_w_0()
            .flex_wrap()
            .items_center()
            .gap_1p5()
            .children(list.iter().map(|p| {
                let on = Some(p.id) == current.map(|c| c.id);
                let id = p.id;
                h_flex()
                    .id(SharedString::from(format!("profile-tab-{id}")))
                    .min_w_0()
                    .max_w(px(224.))
                    .items_center()
                    .gap_1p5()
                    .rounded_lg()
                    .border_1()
                    .px_2p5()
                    .py_1()
                    .text_size(theme::text::UI)
                    .cursor_pointer()
                    .map(|el| {
                        if on {
                            el.border_color(theme::line_strong())
                                .bg(theme::surface_strong())
                                .text_color(theme::title())
                        } else {
                            el.border_color(theme::line_faint())
                                .text_color(theme::secondary())
                                .hover(|s| s.bg(theme::surface()))
                        }
                    })
                    .on_click(cx.listener(move |this, _: &ClickEvent, window, cx| {
                        this.select_profile(id, window, cx)
                    }))
                    .child(div().min_w_0().truncate().child(p.name.clone()))
                    .child(
                        div()
                            .text_size(theme::text::CAPTION)
                            .text_color(theme::subtle())
                            .child(p.projects.len().to_string()),
                    )
            }))
            .child(button_icon(
                "profile-new",
                "plus",
                t("accounts.profiles.new"),
                Btn::Ghost,
                creating,
                cx.listener(|this, _: &ClickEvent, window, cx| {
                    let name = this.free_name(&t("accounts.profiles.newName"));
                    this.create_profile(name, 0, window, cx)
                }),
            ));
        let editor = current.map(|cur| self.render_profile_editor(cur, creating, cx));
        pad()
            .child(tabs)
            .children(editor)
            .child(
                div()
                    .text_size(theme::text::CAPTION)
                    .line_height(relative(1.625))
                    .text_color(theme::subtle())
                    .child(t("accounts.profiles.note")),
            )
            .into_any_element()
    }

    fn render_profile_editor(&self, cur: &AccountProfile, creating: bool, cx: &mut Context<Self>) -> AnyElement {
        let id = cur.id;
        let tables = self.account_tables();
        let name = match self.settings_page.fields.get(NAME) {
            Some(i) => div().w(px(224.)).max_w_full().child(Input::new(i).small()).into_any_element(),
            None => div().into_any_element(),
        };
        let copy_name = tv("accounts.profiles.copyName", &[("name", (&cur.name).into())]);
        let head = h_flex()
            .min_w_0()
            .flex_wrap()
            .items_center()
            .gap_2()
            .child(name)
            .when(cur.default, |el| el.child(badge(t("accounts.profiles.forNew"), theme::accent())))
            .child(
                div()
                    .text_size(theme::text::CAPTION)
                    .text_color(theme::subtle())
                    .child(tv("accounts.profiles.usedBy", &[("count", cur.projects.len().into())])),
            )
            .child(
                h_flex()
                    .ml_auto()
                    .items_center()
                    .gap_1()
                    .child(button_icon(
                        "profile-duplicate",
                        "copy",
                        t("accounts.profiles.duplicate"),
                        Btn::Ghost,
                        creating,
                        cx.listener(move |this, _: &ClickEvent, window, cx| {
                            let name = this.free_name(&copy_name);
                            this.create_profile(name, id, window, cx)
                        }),
                    ))
                    .child(self.render_delete_profile(cur, cx)),
            );
        let body = if tables.is_empty() {
            note(t("accounts.matrix.noAccounts"))
        } else {
            let choices = Choices::of_profile(cur);
            v_flex()
                .min_w_0()
                .children(tables.iter().map(|table| {
                    self.render_chips(&choices, table, &Whose::Profile(id), true, cx)
                }))
                .into_any_element()
        };
        v_flex()
            .id(SharedString::from(format!("profile-editor-{id}")))
            .min_w_0()
            .gap_2()
            .rounded_xl()
            .border_1()
            .border_color(theme::line())
            .px_4()
            .py_3()
            .child(head)
            .child(body)
            .into_any_element()
    }

    /// render_delete_profile asks once, inline: its projects move to the
    /// default profile. The default one can't go.
    fn render_delete_profile(&self, cur: &AccountProfile, cx: &mut Context<Self>) -> AnyElement {
        let id = cur.id;
        if cur.default {
            let tip = SharedString::from(t("accounts.profiles.cantDelete"));
            return div()
                .id("profile-delete-locked")
                .tooltip(move |w, cx| Tooltip::new(tip.clone()).build(w, cx))
                .child(button_icon("profile-delete", "trash-2", t("accounts.profiles.delete"), Btn::Ghost, true, |_, _, _| {}))
                .into_any_element();
        }
        if !self.settings_page.profiles.asking {
            return button_icon(
                "profile-delete",
                "trash-2",
                t("accounts.profiles.delete"),
                Btn::DangerQuiet,
                false,
                cx.listener(|this, _: &ClickEvent, _, cx| {
                    this.settings_page.profiles.asking = true;
                    cx.notify();
                }),
            );
        }
        h_flex()
            .items_center()
            .gap_1()
            .text_size(theme::text::CAPTION)
            .text_color(theme::subtle())
            .child(tv("accounts.profiles.deleteQuestion", &[("count", cur.projects.len().into())]))
            .child(button(
                "profile-delete-yes",
                t("accounts.profiles.delete"),
                Btn::Danger,
                false,
                cx.listener(move |this, _: &ClickEvent, _, cx| this.delete_profile(id, cx)),
            ))
            .child(button(
                "profile-delete-no",
                t("common.cancel"),
                Btn::Ghost,
                false,
                cx.listener(|this, _: &ClickEvent, _, cx| {
                    this.settings_page.profiles.asking = false;
                    cx.notify();
                }),
            ))
            .into_any_element()
    }

    /// render_chips is AccountChips: one tool's accounts for a profile or a
    /// project. A tick allows an account; the star makes it the one new
    /// agents and the chat start on.
    fn render_chips(
        &self,
        choices: &Choices,
        table: &Table,
        whose: &Whose,
        titled: bool,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let matrix = table.matrix();
        let def = effective_default(choices, &table.key, &matrix);
        let limited = !allowed_list(choices, &table.key).is_empty();
        let scope = match whose {
            Whose::Profile(id) => format!("profile-{id}"),
            Whose::Project(n) => format!("project-{n}"),
        };
        let chips = table.accounts.iter().map(|a| {
            let on = is_allowed(choices, &table.key, &a.m.name);
            let toggle = toggle_patch(choices, &table.key, &matrix, &a.m.name);
            let is_default = on && def.as_deref() == Some(a.m.name.as_str());
            let base = format!("{scope}-{}-{}", table.key, a.m.name);
            let allow = {
                let whose = whose.clone();
                let toggle = toggle.clone();
                let tip = (toggle.is_none()).then(|| SharedString::from(t("accounts.matrix.lastOne")));
                div()
                    .id(SharedString::from(format!("allow-{base}")))
                    .flex_none()
                    .size(px(24.))
                    .flex()
                    .items_center()
                    .justify_center()
                    .rounded_md()
                    .border_1()
                    .map(|el| {
                        if on {
                            el.border_color(transparent_black())
                                .bg(theme::surface_strong())
                                .text_color(theme::title())
                        } else {
                            el.border_color(theme::line()).text_color(theme::muted())
                        }
                    })
                    .when(on, |el| el.child(crate::icons::ic("check").size(px(14.))))
                    .when_some(tip, |el, tip| {
                        el.opacity(0.6)
                            .tooltip(move |w, cx| Tooltip::new(tip.clone()).build(w, cx))
                    })
                    .when_some(toggle, |el, patch| {
                        el.cursor_pointer()
                            .hover(|s| s.bg(theme::surface()))
                            .on_click(cx.listener(move |this, _: &ClickEvent, _, cx| {
                                this.patch_choices(&whose, patch.clone(), cx)
                            }))
                    })
            };
            let star = {
                let whose = whose.clone();
                let patch = default_patch(choices, &table.key, &a.m.name);
                let tip = SharedString::from(if is_default {
                    t("accounts.matrix.isDefault")
                } else {
                    t("accounts.matrix.makeDefaultShort")
                });
                let color = if is_default { theme::brand(400) } else { theme::faint() };
                div()
                    .id(SharedString::from(format!("star-{base}")))
                    .flex_none()
                    .size(px(24.))
                    .flex()
                    .items_center()
                    .justify_center()
                    .rounded_md()
                    .when(!on, |el| el.invisible())
                    .when(on, |el| {
                        el.tooltip(move |w, cx| Tooltip::new(tip.clone()).build(w, cx))
                    })
                    .child(if is_default {
                        crate::icons::filled_star(px(14.), color)
                    } else {
                        crate::icons::ic("star").size(px(14.)).text_color(color).into_any_element()
                    })
                    .when(on && !is_default, |el| {
                        el.cursor_pointer()
                            .hover(|s| s.bg(theme::surface()))
                            .on_click(cx.listener(move |this, _: &ClickEvent, _, cx| {
                                this.patch_choices(&whose, patch.clone(), cx)
                            }))
                    })
            };
            h_flex()
                .min_w_0()
                .items_center()
                .gap_0p5()
                .rounded_lg()
                .border_1()
                .py_0p5()
                .pl_0p5()
                .pr_2()
                .map(|el| {
                    if on {
                        el.border_color(theme::line()).bg(theme::surface_raised())
                    } else {
                        el.border_color(theme::line_faint())
                    }
                })
                .child(allow)
                .child(star)
                .child(
                    div()
                        .min_w_0()
                        .truncate()
                        .font_family(theme::mono())
                        .text_size(theme::text::UI)
                        .text_color(theme::secondary())
                        .child(a.m.name.clone()),
                )
                .when(a.m.default, |el| el.child(badge(t("accounts.matrix.machineDefault"), theme::accent())))
                .when(a.expired, |el| el.child(badge(t("settings.toolAccounts.expired"), theme::error())))
                .when_some(a.usage, |el, now| el.child(usage(now)))
        });
        h_flex()
            .min_w_0()
            .items_start()
            .gap_3()
            .py_2p5()
            .border_b_1()
            .border_color(theme::line_faint())
            .child(
                v_flex()
                    .w(px(160.))
                    .flex_none()
                    .min_w_0()
                    .pt_1()
                    .when(titled, |el| {
                        el.child(
                            div()
                                .truncate()
                                .text_size(theme::text::UI)
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(theme::title())
                                .child(table.title.clone()),
                        )
                    })
                    .when(!limited, |el| {
                        el.child(
                            div()
                                .text_size(theme::text::CAPTION)
                                .text_color(theme::subtle())
                                .child(t("accounts.matrix.every")),
                        )
                    }),
            )
            .child(h_flex().flex_1().min_w_0().flex_wrap().gap_1p5().children(chips))
            .into_any_element()
    }

    /// render_project_profiles is ProjectProfiles: every project with the
    /// profile it uses, one select each, and several at once: tick them,
    /// pick a profile.
    fn render_project_profiles(&self, cx: &mut Context<Self>) -> AnyElement {
        let pad = || v_flex().min_w_0().px_5().py_4().gap_3();
        let pp = &self.settings_page.profiles;
        if pp.list.is_none() {
            return pad().child(note(t("common.loading"))).into_any_element();
        }
        let list: Vec<&Project> = self.projects.iter().filter(|p| !p.name.is_empty()).collect();
        if list.is_empty() {
            return pad().child(note(t("accounts.matrix.noProjects"))).into_any_element();
        }
        let filter = self.field_value(FILTER, cx).to_lowercase();
        let shown: Vec<&Project> = list
            .into_iter()
            .filter(|p| filter.is_empty() || label_of(p).to_lowercase().contains(&filter))
            .collect();
        let profiles = self.profile_list();
        let choices: Vec<Choice> = profiles
            .iter()
            .map(|p| Choice::new(p.id.to_string(), p.name.clone()))
            .collect();
        let all_picked = !shown.is_empty() && shown.iter().all(|p| pp.picked.contains(&p.name));
        let shown_names: Vec<String> = shown.iter().map(|p| p.name.clone()).collect();
        let filter_field = match self.settings_page.fields.get(FILTER) {
            Some(i) => div().w(px(224.)).max_w_full().child(Input::new(i).small()).into_any_element(),
            None => div().into_any_element(),
        };
        let bulk = (!pp.picked.is_empty()).then(|| {
            let mut assign = choices.clone();
            assign.insert(0, {
                let mut c = Choice::new("", t("accounts.profiles.assignTo"));
                c.disabled = true;
                c
            });
            h_flex()
                .min_w_0()
                .flex_wrap()
                .items_center()
                .gap_2()
                .child(
                    div()
                        .text_size(theme::text::UI)
                        .text_color(theme::secondary())
                        .child(tv("accounts.profiles.picked", &[("count", pp.picked.len().into())])),
                )
                .child(select(
                    "profiles-bulk",
                    assign,
                    "",
                    false,
                    Rc::new(cx.listener(|this, v: &str, _, cx| {
                        let Ok(id) = v.parse::<i64>() else { return };
                        let picked: Vec<String> =
                            std::mem::take(&mut this.settings_page.profiles.picked).into_iter().collect();
                        this.assign_profile(id, picked, cx)
                    })),
                ))
                .child(button(
                    "profiles-bulk-cancel",
                    t("common.cancel"),
                    Btn::Ghost,
                    false,
                    cx.listener(|this, _: &ClickEvent, _, cx| {
                        this.settings_page.profiles.picked.clear();
                        cx.notify();
                    }),
                ))
        });
        let head_cell = |text: String| {
            div()
                .flex_1()
                .px_3()
                .py_2()
                .text_size(theme::text::UI)
                .text_color(theme::subtle())
                .child(text)
        };
        let header = h_flex()
            .bg(theme::surface_faint())
            .border_b_1()
            .border_color(theme::line_faint())
            .child(
                div()
                    .id("profiles-pick-all")
                    .w(px(32.))
                    .flex_none()
                    .px_3()
                    .py_2()
                    .cursor_pointer()
                    .child(tick(all_picked))
                    .on_click(cx.listener(move |this, _: &ClickEvent, _, cx| {
                        let pp = &mut this.settings_page.profiles;
                        if all_picked {
                            pp.picked.clear();
                        } else {
                            pp.picked = shown_names.iter().cloned().collect();
                        }
                        cx.notify();
                    })),
            )
            .child(head_cell(t("accounts.matrix.project")))
            .child(head_cell(t("accounts.profiles.profile")));
        let rows = shown.iter().enumerate().map(|(i, p)| {
            let name = p.name.clone();
            let picked = pp.picked.contains(&p.name);
            let overrides = (!p.account_overrides.is_empty()).then(|| {
                tv(
                    "accounts.profiles.overrides",
                    &[(
                        "tools",
                        (&p.account_overrides.iter().map(|x| ai_label(x)).collect::<Vec<_>>().join(", ")).into(),
                    )],
                )
            });
            let n2 = name.clone();
            h_flex()
                .min_w_0()
                .items_center()
                .when(i > 0, |el| el.border_t_1().border_color(theme::line_faint()))
                .child(
                    div()
                        .id(SharedString::from(format!("profiles-pick-{name}")))
                        .w(px(32.))
                        .flex_none()
                        .px_3()
                        .py_1p5()
                        .cursor_pointer()
                        .child(tick(picked))
                        .on_click(cx.listener(move |this, _: &ClickEvent, _, cx| {
                            let pp = &mut this.settings_page.profiles;
                            if !pp.picked.remove(&name) {
                                pp.picked.insert(name.clone());
                            }
                            cx.notify();
                        })),
                )
                .child(
                    v_flex()
                        .flex_1()
                        .min_w_0()
                        .px_3()
                        .py_1p5()
                        .child(
                            div()
                                .truncate()
                                .text_size(theme::text::UI)
                                .text_color(theme::secondary())
                                .child(label_of(p)),
                        )
                        .children(overrides.map(|o| {
                            div()
                                .truncate()
                                .text_size(theme::text::CAPTION)
                                .text_color(theme::subtle())
                                .child(o)
                        })),
                )
                .child(
                    div().flex_1().min_w_0().px_3().py_1p5().child(select(
                        &format!("profile-of-{n2}"),
                        choices.clone(),
                        &p.account_profile.to_string(),
                        false,
                        Rc::new(cx.listener(move |this, v: &str, _, cx| {
                            if let Ok(id) = v.parse::<i64>() {
                                this.assign_profile(id, vec![n2.clone()], cx)
                            }
                        })),
                    )),
                )
        });
        pad()
            .child(
                h_flex()
                    .min_w_0()
                    .flex_wrap()
                    .items_center()
                    .gap_2()
                    .child(filter_field)
                    .children(bulk),
            )
            .child(
                v_flex()
                    .min_w_0()
                    .rounded_xl()
                    .border_1()
                    .border_color(theme::line())
                    .overflow_hidden()
                    .child(header)
                    .children(rows),
            )
            .into_any_element()
    }

    /// render_project_profile is ProjectProfileRow: which profile a project
    /// uses, a way to the profiles, and each tool's accounts as the project
    /// gets them, any of which it can choose itself instead.
    fn render_project_profile(&self, name: &str, e: &Entry, cx: &mut Context<Self>) -> AnyElement {
        let Some(project) = self.projects.iter().find(|p| p.name == name) else {
            return div().into_any_element();
        };
        let mut row = Row::new(
            SharedString::from(format!("setting-{}", e.id)),
            e.label.clone(),
            e.description.clone(),
        );
        let profiles = self.profile_list();
        let n = project.name.clone();
        let select_el = (!profiles.is_empty()).then(|| {
            settings_select(
                &format!("project-profile-{n}"),
                profiles
                    .iter()
                    .map(|p| Choice::new(p.id.to_string(), p.name.clone()))
                    .collect(),
                &project.account_profile.to_string(),
                false,
                Rc::new(cx.listener(move |this, v: &str, _, cx| {
                    if let Ok(id) = v.parse::<i64>() {
                        this.assign_profile(id, vec![n.clone()], cx)
                    }
                })),
            )
        });
        row.control = Some(
            h_flex()
                .flex_wrap()
                .items_center()
                .gap_2()
                .children(select_el.map(|s| div().w(px(200.)).child(s)))
                .child(button(
                    "project-profiles-edit",
                    t("accounts.profiles.edit"),
                    Btn::Ghost,
                    false,
                    cx.listener(|this, _: &ClickEvent, window, cx| {
                        crate::motion::flash("setting:account-profiles".to_string());
                        this.open_setting("accounts".into(), t("accounts.profiles.label"), window, cx)
                    }),
                ))
                .into_any_element(),
        );
        let tables = self.account_tables();
        let mut tools: Vec<String> = Vec::new();
        for table in &tables {
            let tool = tool_of(&table.key).to_string();
            if !tools.contains(&tool) {
                tools.push(tool);
            }
        }
        let choices = Choices::of_project(project);
        for tool in tools {
            let own = project.account_overrides.contains(&tool);
            let keys: Vec<&Table> = tables.iter().filter(|t| tool_of(&t.key) == tool).collect();
            let n = project.name.clone();
            let overrides = project.account_overrides.clone();
            let flip = tool.clone();
            let label = if own {
                tv(
                    "accounts.profiles.useProfile",
                    &[("profile", (&project.account_profile_name).into())],
                )
            } else {
                t("accounts.profiles.chooseHere")
            };
            row.body.push(
                v_flex()
                    .min_w_0()
                    .gap_1()
                    .rounded_lg()
                    .border_1()
                    .border_color(theme::line_faint())
                    .px_3()
                    .py_2()
                    .child(
                        h_flex()
                            .min_w_0()
                            .flex_wrap()
                            .items_center()
                            .gap_2()
                            .child(
                                div()
                                    .text_size(theme::text::UI)
                                    .font_weight(FontWeight::MEDIUM)
                                    .text_color(theme::title())
                                    .child(ai_label(&tool)),
                            )
                            .when(!own, |el| {
                                el.child(
                                    div()
                                        .min_w_0()
                                        .truncate()
                                        .text_size(theme::text::CAPTION)
                                        .text_color(theme::subtle())
                                        .child(summary(&choices, &keys)),
                                )
                            })
                            .when(own, |el| {
                                el.child(badge(t("accounts.profiles.ownChoice"), theme::sky(300)))
                            })
                            .child(div().ml_auto().child(button(
                                SharedString::from(format!("override-{}-{tool}", project.name)),
                                label,
                                Btn::Ghost,
                                false,
                                cx.listener(move |this, _: &ClickEvent, _, cx| {
                                    let mut next: Vec<String> =
                                        overrides.iter().filter(|x| **x != flip).cloned().collect();
                                    if !own {
                                        next.push(flip.clone());
                                        next.sort();
                                    }
                                    let req = UpdateProjectRequest {
                                        account_overrides: Some(next),
                                        ..Default::default()
                                    };
                                    this.save_project_accounts(n.clone(), req, None, cx)
                                }),
                            ))),
                    )
                    .when(own, |el| {
                        el.children(keys.iter().map(|table| {
                            self.render_chips(
                                &choices,
                                table,
                                &Whose::Project(project.name.clone()),
                                keys.len() > 1,
                                cx,
                            )
                        }))
                    })
                    .into_any_element(),
            );
        }
        if let Some(err) = self.settings_page.profiles.errors.get(&project.name) {
            row.body.push(error_line(err.clone()));
        }
        row.render()
    }
}

/// usage is an account's five-hour window: a short bar and its share.
fn usage(now: f64) -> AnyElement {
    let pct = (now * 100.).round() as i64;
    let color = if now >= 0.9 {
        theme::rose(400)
    } else if now >= 0.7 {
        theme::amber(400)
    } else {
        theme::brand(400)
    };
    h_flex()
        .ml_1()
        .items_center()
        .gap_1()
        .text_size(theme::text::CAPTION)
        .text_color(theme::subtle())
        .child(
            div()
                .h(px(4.))
                .w(px(32.))
                .rounded_full()
                .overflow_hidden()
                .bg(theme::surface_strong())
                .child(
                    div()
                        .h_full()
                        .rounded_full()
                        .bg(color)
                        .w(px(32. * now.max(0.02) as f32)),
                ),
        )
        .child(format!("{pct}%"))
        .into_any_element()
}

/// summary says what a tool's accounts are for a project through its
/// profile: the default it starts on, and what else it may use.
fn summary(choices: &Choices, keys: &[&Table]) -> String {
    keys.iter()
        .map(|table| {
            let matrix = table.matrix();
            let def = effective_default(choices, &table.key, &matrix).unwrap_or_default();
            let allowed: Vec<&str> = table
                .accounts
                .iter()
                .filter(|a| is_allowed(choices, &table.key, &a.m.name))
                .map(|a| a.m.name.as_str())
                .collect();
            let rest: Vec<&str> = allowed.iter().copied().filter(|n| *n != def).collect();
            let what = if allowed.len() == table.accounts.len() && table.accounts.len() > 1 {
                tv("accounts.profiles.summaryEvery", &[("account", (&def).into())])
            } else if !rest.is_empty() {
                tv(
                    "accounts.profiles.summaryAlso",
                    &[("account", (&def).into()), ("others", (&rest.join(", ")).into())],
                )
            } else {
                def.clone()
            };
            if keys.len() > 1 {
                let short = table.title.split(" · ").nth(1).unwrap_or(&table.title);
                format!("{short}: {what}")
            } else {
                what
            }
        })
        .collect::<Vec<_>>()
        .join(" · ")
}
