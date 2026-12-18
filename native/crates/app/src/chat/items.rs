//! How each of the timeline's rows draws (Timeline.tsx, Work.tsx and the
//! cards beside them): your messages with their pictures and files, the
//! answers, the work folded into a line, subagents, notices, other
//! projects' messages, scheduled runs, an agent's permission request in the
//! lead's chat, compactions, a turn's changed files and its checkpoint's
//! menu; and the zoomed picture over all of it.
use std::sync::Arc;

use agentbox_api::{ChatDiff, ChatItem, ChatPermission};
use agentbox_i18n::{t, tv};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_component::button::{Button, ButtonVariants as _};
use gpui_component::menu::{ContextMenuExt as _, DropdownMenu as _, PopupMenuItem};
use gpui_component::text::TextView;
use gpui_component::{h_flex, v_flex};

use super::rows::{self, Row};
use super::{ChatAction, ChatView};
use crate::diff::{DiffLine, LineKind};
use crate::theme;

/// local_time is a time as the meta line shows it: 14:05.
pub fn local_time(time: &str) -> String {
    chrono::DateTime::parse_from_rfc3339(time)
        .map(|d| d.with_timezone(&chrono::Local).format("%H:%M").to_string())
        .unwrap_or_default()
}

/// glyph is an entry's Lucide icon (Work.tsx iconOf and toolIcons).
fn glyph(it: &ChatItem) -> &'static str {
    if it.kind == "thought" {
        return "brain";
    }
    if let Some(p) = &it.permission {
        let allowed = p
            .options
            .iter()
            .find(|o| o.id == p.outcome)
            .is_some_and(|o| o.kind.starts_with("allow"));
        return if allowed { "shield-check" } else { "shield-x" };
    }
    let Some(tool) = &it.tool else {
        return "wrench";
    };
    if tool.status == "failed" {
        return "circle-alert";
    }
    match tool.kind.as_str() {
        "read" => "eye",
        "edit" => "square-pen",
        "delete" => "trash",
        "move" => "arrow-right-left",
        "search" => "search",
        "execute" => "square-terminal",
        "think" => "brain",
        "fetch" => "globe",
        _ => "wrench",
    }
}

/// icon is a work row's icon: a 16px Lucide icon in a size-6 box.
fn icon(g: &'static str, color: Hsla) -> Div {
    div()
        .flex_none()
        .size_6()
        .flex()
        .items_center()
        .justify_center()
        .text_color(color)
        .child(crate::icons::ic(crate::icons::lucide(g).unwrap_or("wrench")).size(px(16.)))
}

fn chevron(open: bool) -> Div {
    div()
        .flex_none()
        .text_xs()
        .text_color(theme::faint())
        .child(crate::motion::chevron("chev", open, Some(px(12.))))
}

fn card(tint: Hsla) -> Div {
    v_flex()
        .w_full()
        .gap_1()
        .px_3p5()
        .py_2p5()
        .rounded(theme::radius::XL)
        .border_1()
        .border_color(tint.opacity(0.3))
        .bg(tint.opacity(0.06))
        .text_sm()
}

fn link(id: impl Into<ElementId>, label: String) -> Stateful<Div> {
    div()
        .id(id)
        .flex_none()
        .px_1p5()
        .py_0p5()
        .rounded_md()
        .cursor_pointer()
        .text_xs()
        .text_color(theme::muted())
        .hover(|el| el.bg(theme::surface_strong()).text_color(theme::primary()))
        .child(format!("{label}  ↗"))
}

/// OUTPUT_SHOWN is how much of a tool's output shows before Show the rest.
const OUTPUT_SHOWN: usize = 6000;

/// output_shown is the part of a tool's output to lay out, and how many of
/// its lines are left out (0 when it all shows).
fn output_shown(output: &str, whole: bool) -> (String, usize) {
    if whole || output.len() <= OUTPUT_SHOWN {
        return (output.to_string(), 0);
    }
    let mut end = OUTPUT_SHOWN;
    while !output.is_char_boundary(end) {
        end -= 1;
    }
    // Cut at the end of a line, so the rest starts on its own.
    let end = output[..end].rfind('\n').map_or(end, |n| n + 1);
    let rest = output[end..].lines().count().max(1);
    (output[..end].to_string(), rest)
}

fn mono() -> Div {
    div()
        .px_3()
        .py_2()
        .text_xs()
        .font_family(theme::mono())
        .text_color(theme::muted())
}

/// diff_lines is a tool's edit as the diff table reads it, numbered.
pub fn diff_lines(d: &ChatDiff) -> Vec<DiffLine> {
    let (mut old, mut new) = (1u32, 1u32);
    rows::line_diff(&d.old_text, &d.new_text)
        .into_iter()
        .map(|(k, text)| {
            let (kind, o, n) = match k {
                '+' => {
                    new += 1;
                    (LineKind::Add, None, Some(new - 1))
                }
                '-' => {
                    old += 1;
                    (LineKind::Del, Some(old - 1), None)
                }
                _ => {
                    old += 1;
                    new += 1;
                    (LineKind::Context, Some(old - 1), Some(new - 1))
                }
            };
            DiffLine {
                kind,
                text,
                old: o,
                new: n,
            }
        })
        .collect()
}

pub(super) fn diff_block(id: String, d: &ChatDiff) -> AnyElement {
    let (added, removed) = rows::line_counts(d);
    v_flex()
        .w_full()
        .rounded_lg()
        .border_1()
        .border_color(theme::line())
        .overflow_hidden()
        .child(
            h_flex()
                .px_3()
                .py_1()
                .gap_2()
                .text_xs()
                .font_family(theme::mono())
                .child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .truncate()
                        .text_color(theme::muted())
                        .child(d.path.clone()),
                )
                .child(
                    div()
                        .text_color(theme::running())
                        .child(format!("+{added}")),
                )
                .child(
                    div()
                        .text_color(theme::error())
                        .child(format!("−{removed}")),
                ),
        )
        .child(crate::diff::table(
            SharedString::from(id),
            &diff_lines(d),
            crate::highlight::lang_of(&d.path),
        ))
        .into_any_element()
}

impl ChatView {
    fn item(&self, ix: usize) -> &ChatItem {
        &self.items[ix]
    }

    pub(super) fn render_row(&self, ix: usize, view: Entity<Self>, window: &Window) -> AnyElement {
        let Some(r) = self.rows.get(ix) else {
            // After the rows, the messages that didn't go.
            return self.failed_row(ix - self.rows.len(), &view);
        };
        let body = match &r.row {
            Row::User(i) => self.render_user(*i, &view, window),
            Row::Assistant { ix, last } => self.render_assistant(*ix, *last, &view),
            Row::Work { items, live } => self.render_work(&r.key, items, *live, &view),
            Row::Fold {
                turn,
                label,
                open,
                empty,
            } => {
                let turn = turn.clone();
                let v = view.clone();
                div()
                    .w_full()
                    .mb_3()
                    .pb_2()
                    .pt_1()
                    .border_b_1()
                    .border_color(theme::line_faint())
                    .child(
                        h_flex()
                            .id(SharedString::from(format!("fold-{turn}")))
                            .gap_1()
                            .text_sm()
                            .text_color(theme::faint())
                            .when(!*empty, |el| {
                                el.cursor_pointer()
                                    .hover(|el| el.text_color(theme::muted()))
                                    .on_click(move |_, _, cx| {
                                        v.update(cx, |this, cx| this.toggle_turn(&turn, cx))
                                    })
                            })
                            .child(label.clone())
                            .when(!*empty, |el| el.child(chevron(*open))),
                    )
                    .into_any_element()
            }
            Row::Working { since, stalled } => {
                let elapsed = |s: &str| {
                    rows::millis(s)
                        .map(|m| {
                            rows::format_duration(
                                (chrono::Utc::now().timestamp_millis() - m) as f64 / 1000.,
                            )
                        })
                        .unwrap_or_default()
                };
                div()
                    .w_full()
                    .mb_3()
                    .pb_2()
                    .pt_1()
                    .border_b_1()
                    .border_color(theme::line_faint())
                    // Timeline's working: h-6 px-1 text-sm text-subtle.
                    .child(
                        h_flex()
                            .h_6()
                            // items-baseline: the line sits at the box's top.
                            .items_start()
                            .px_1()
                            .text_sm()
                            .line_height(px(20.))
                            .text_color(theme::subtle())
                            .child(tv(
                                "chat.timeline.working",
                                &[("elapsed", elapsed(since).into())],
                            ))
                            .when_some(stalled.as_ref(), |el, s| {
                                el.child(div().text_color(theme::error()).child(tv(
                                    "chat.timeline.stalled",
                                    &[("elapsed", elapsed(s).into())],
                                )))
                            }),
                    )
                    .into_any_element()
            }
            Row::Thinking => {
                let starting = self.session.state == "starting";
                // Timeline's thinking: min-h-7 gap-1.5 px-0.5 pb-2, a Brain
                // in a size-6 box, the words in chat-shine's subtle.
                h_flex()
                    .min_h_7()
                    .pb_2()
                    .px_0p5()
                    .gap_1p5()
                    .text_sm()
                    .line_height(px(20.))
                    .text_color(theme::subtle())
                    .child(
                        div()
                            .flex_none()
                            .size_6()
                            .flex()
                            .items_center()
                            .justify_center()
                            .text_color(theme::subtle())
                            .child(crate::icons::ic("brain").size(px(16.))),
                    )
                    .child(crate::motion::shine(
                        if starting {
                            if self.session.detail.is_empty() {
                                tv(
                                    "chat.timeline.startingTool",
                                    &[("tool", super::tool_label(&self.session.tool).into())],
                                )
                            } else {
                                self.session.detail.clone()
                            }
                        } else {
                            t("chat.work.thinking")
                        },
                        "thinking-shine",
                    ))
                    .into_any_element()
            }
            Row::Woken(i) => {
                let it = self.item(*i);
                h_flex()
                    .mb_3()
                    .gap_2()
                    .text_sm()
                    .text_color(theme::faint())
                    .child(crate::icons::of("⏰"))
                    .child(if it.text.is_empty() {
                        t("chat.timeline.woken")
                    } else {
                        tv(
                            "chat.timeline.wokenBy",
                            &[(
                                "task",
                                it.text.lines().collect::<Vec<_>>().join(", ").into(),
                            )],
                        )
                    })
                    .into_any_element()
            }
            Row::Background {
                names,
                tasks,
                waiting,
            } => self.render_background_row(names, tasks, *waiting, &view),
            Row::Note(i) => self.render_note(*i, &view),
            Row::Subagent { ix, children } => self.render_subagent(*ix, children, &view),
            Row::Compaction(i) => self.render_compaction(*i),
            Row::Status(i) => self.render_status(*i, &view),
            Row::Changes(files) => {
                let key = r.key.clone();
                let open = self.expanded.contains(&key);
                let v = view.clone();
                let k2 = key.clone();
                v_flex()
                    .mb_3()
                    .w_full()
                    .rounded(theme::radius::XL)
                    .border_1()
                    .border_color(theme::line())
                    .child(
                        h_flex()
                            .id(SharedString::from(format!("changes-{key}")))
                            .px_3()
                            .py_1p5()
                            .gap_2()
                            .cursor_pointer()
                            .text_sm()
                            .text_color(theme::muted())
                            .hover(|el| el.text_color(theme::primary()))
                            .active(|s| s.opacity(0.7))
                            .on_click(move |_, _, cx| v.update(cx, |this, cx| this.toggle(&k2, cx)))
                            .child(chevron(open))
                            .child(tv(
                                "chat.changedFiles.count",
                                &[("count", files.len().into())],
                            ))
                            .child(div().flex_1())
                            .child(div().text_xs().text_color(theme::running()).child(format!(
                                "+{}",
                                files.iter().map(|f| f.added).sum::<usize>()
                            )))
                            .child(div().text_xs().text_color(theme::error()).child(format!(
                                "−{}",
                                files.iter().map(|f| f.removed).sum::<usize>()
                            ))),
                    )
                    .when(open, |el| {
                        el.children(files.iter().map(|f| {
                            h_flex()
                                .px_3()
                                .py_0p5()
                                .gap_2()
                                .text_xs()
                                .font_family(theme::mono())
                                .border_t_1()
                                .border_color(theme::line_faint())
                                .child(
                                    div()
                                        .flex_1()
                                        .min_w_0()
                                        .truncate()
                                        .text_color(theme::muted())
                                        .child(f.path.clone()),
                                )
                                .child(
                                    div()
                                        .text_color(theme::running())
                                        .child(format!("+{}", f.added)),
                                )
                                .child(
                                    div()
                                        .text_color(theme::error())
                                        .child(format!("−{}", f.removed)),
                                )
                        }))
                    })
                    .into_any_element()
            }
            Row::Turn(cp) => {
                let n = cp.number;
                let latest = n == self.latest_checkpoint();
                let (v, id) = (view.clone(), cp.id.clone());
                // TurnMarker: -mt-2 mb-3 px-1, its rule seen only on hover.
                h_flex()
                    .group("turn")
                    .mt(px(-8.))
                    .mb_3()
                    .px_1()
                    .gap_2()
                    .child(
                        div()
                            // An id, or the group_hover never shows (meta's).
                            .id(SharedString::from(format!("turn-rule-{}", r.key)))
                            .flex_1()
                            .h(px(1.))
                            .group_hover("turn", |s| s.bg(theme::line())),
                    )
                    .child(
                        Button::new(SharedString::from(format!("turn-{n}")))
                            .ghost()
                            .compact()
                            .h_6()
                            .px_1p5()
                            .rounded(gpui_component::button::ButtonRounded::Size(px(6.)))
                            .text_size(theme::text::CAPTION)
                            .text_color(theme::faint())
                            .child(
                                h_flex()
                                    .gap_1()
                                    .text_size(theme::text::CAPTION)
                                    .line_height(px(18.))
                                    .child(tv("chat.turn.label", &[("n", n.into())]))
                                    .child(crate::icons::ic("ellipsis").size(px(14.))),
                            )
                            .dropdown_menu(move |menu, _, _| {
                                let (back, fork) = (v.clone(), v.clone());
                                let (bid, fid) = (id.clone(), id.clone());
                                menu.item(
                                    PopupMenuItem::new(if latest {
                                        format!(
                                            "{} · {}",
                                            t("chat.turn.rollBackHere"),
                                            t("chat.turn.latest")
                                        )
                                    } else {
                                        t("chat.turn.rollBackHere")
                                    })
                                    .icon(crate::icons::ic("undo-2"))
                                    .disabled(latest)
                                    .on_click(
                                        move |_, _, cx| {
                                            back.update(cx, |_, cx| {
                                                cx.emit(ChatAction::Rollback {
                                                    checkpoint: bid.clone(),
                                                    n,
                                                })
                                            })
                                        },
                                    ),
                                )
                                .item(
                                    PopupMenuItem::new(t("chat.turn.forkHere"))
                                        .icon(crate::icons::ic("git-fork"))
                                        .on_click(move |_, _, cx| {
                                            fork.update(cx, |_, cx| {
                                                cx.emit(ChatAction::Fork {
                                                    checkpoint: fid.clone(),
                                                    n,
                                                })
                                            })
                                        }),
                                )
                            }),
                    )
                    .into_any_element()
            }
        };
        // The match Find shows is marked.
        let found = match &r.row {
            Row::User(i) | Row::Note(i) | Row::Woken(i) | Row::Compaction(i) | Row::Status(i) => {
                self.found(&self.items[*i].id)
            }
            Row::Assistant { ix, .. } | Row::Subagent { ix, .. } => self.found(&self.items[*ix].id),
            _ => false,
        };
        // ChatTab's column: mx-auto w-full max-w-4xl px-6.
        let row = div()
            .w_full()
            .when(found, |el| el.bg(theme::starting().opacity(0.08)))
            .child(
                div()
                    .mx_auto()
                    .w_full()
                    .max_w(px(896.))
                    .px_6()
                    .when(ix == 0, |el| el.pt_4())
                    // A search hit scrolled to is outlined for a moment.
                    .child(crate::motion::revealed(
                        div().rounded_lg().child(body),
                        &r.key,
                        crate::motion::Reveal::Hit,
                    )),
            );
        match self.entering.get(&r.key) {
            Some(t) if t.elapsed() < std::time::Duration::from_millis(800) => {
                crate::motion::enter(row, SharedString::from(format!("arrive-{}", r.key)), 0)
                    .into_any_element()
            }
            _ => row.into_any_element(),
        }
    }

    /// message_menu is a message's right-click menu: Copy, and in a lead's
    /// session, Fork into a new session from it (MessageMenu.tsx).
    fn message_menu(&self, el: Stateful<Div>, it: &ChatItem, view: &Entity<Self>) -> AnyElement {
        if it.streaming {
            return el.into_any_element();
        }
        let (text, id, lead) = (it.text.clone(), it.id.clone(), self.is_lead());
        let v = view.clone();
        el.context_menu(move |menu, window, cx| {
            // Copy takes what is selected, or the whole message (MessageMenu's
            // copy), read as the menu opens: the press on Copy clears the
            // window's selection before its click lands.
            let text = super::select::copy_text(
                gpui_base::TextSelection::selected_text(window, cx).trim(),
                &text,
            );
            // The menu closes on the click: a toast says it copied (MessageMenu's).
            let menu = menu.item(
                PopupMenuItem::new(t("chat.message.copy"))
                    .icon(crate::icons::ic("copy"))
                    .on_click(move |_, _, cx| {
                        cx.write_to_clipboard(ClipboardItem::new_string(text.clone()));
                        crate::toasts::info(cx, t("common.copied"));
                    }),
            );
            if !lead {
                return menu;
            }
            let (v, id) = (v.clone(), id.clone());
            menu.separator().item(
                PopupMenuItem::new(t("chat.message.fork"))
                    .icon(crate::icons::ic("git-fork"))
                    .on_click(move |_, _, cx| {
                        v.update(cx, |_, cx| cx.emit(ChatAction::ForkSession(id.clone())))
                    }),
            )
        })
        .into_any_element()
    }

    /// meta is a message's time and its copy button.
    fn meta(&self, it: &ChatItem, end: bool) -> AnyElement {
        let text = it.text.clone();
        // Timeline's Meta: text-xs faint, its time and a size-6 Copy button.
        h_flex()
            // GPUI keeps whether a group is pointed at in the element's state,
            // so a group_hover without an id never shows: this one didn't.
            .id(SharedString::from(format!("meta-{}", it.id)))
            .gap_1()
            .text_xs()
            .line_height(px(16.))
            // Shown while the message is pointed at (Meta's opacity).
            .text_color(transparent_black())
            .group_hover("chat-msg", |s| s.text_color(theme::faint()))
            .when(end, |el| el.justify_end().pr_1())
            .child(local_time(if it.updated_at.is_empty() {
                &it.created_at
            } else {
                &it.updated_at
            }))
            // Its icon turns to a tick (Timeline's Copy), with no toast.
            .child(crate::app::controls::copy_button(
                SharedString::from(format!("copy-{}", it.id)),
                text,
                t("chat.timeline.copyMessage"),
            ))
            .into_any_element()
    }

    /// corner_copy is a reply's Copy button alone, faint on the chat's ground
    /// while the reply is pointed at (the code blocks' Copy), and kept while
    /// it shows its tick.
    fn corner_copy(&self, it: &ChatItem) -> AnyElement {
        let key = SharedString::from(format!("copy-{}", it.id));
        let ticked = crate::motion::copied(&key);
        crate::app::controls::copy_button(key, it.text.clone(), t("chat.timeline.copyMessage"))
            .bg(theme::chat())
            .text_color(theme::faint())
            .when(!ticked, |el| {
                el.opacity(0.).group_hover("chat-msg", |s| s.opacity(1.))
            })
            .into_any_element()
    }

    fn render_user(&self, ix: usize, view: &Entity<Self>, window: &Window) -> AnyElement {
        let it = self.item(ix);
        let delivery = match it.delivery.as_str() {
            // queued: a command (/compact, a skill), run once the turn ends.
            "waiting" | "sent" | "starting" | "queued" => {
                Some((format!("chat.delivery.{}", it.delivery), theme::faint()))
            }
            "deferred" | "held" | "waking" => {
                Some((format!("chat.delivery.{}", it.delivery), theme::starting()))
            }
            "lost" => Some(("chat.delivery.lost".to_string(), theme::error())),
            _ => None,
        };
        // Someone else's message (from another AgentBox sharing the project)
        // sits on the other side, under their avatar and name, in their
        // colour (Timeline's AuthorName); yours stays on the right.
        let author = it.author.as_ref().filter(|a| !a.name.is_empty());
        let tint = author.map(|a| crate::people::color(&a.name));
        let el = v_flex()
            .id(SharedString::from(format!("user-{}", it.id)))
            .group("chat-msg")
            .w_full()
            .when(author.is_none(), |el| el.items_end())
            .when(author.is_some(), |el| el.items_start())
            .gap_1()
            .pt_1()
            .pb_4()
            .when_some(author.zip(tint), |el, (a, tint)| {
                el.child(
                    h_flex()
                        .pl_1()
                        .gap_1p5()
                        .text_size(theme::text::CAPTION)
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(tint)
                        .child(crate::people::avatar(&a.name, 16.))
                        .child(a.name.clone()),
                )
            })
            .when(!it.to.is_empty(), |el| {
                el.child(
                    div()
                        .text_xs()
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(theme::accent())
                        .child(format!("→ {}", it.to)),
                )
            })
            .when(!it.images.is_empty(), |el| {
                el.child(
                    h_flex()
                        .gap_1p5()
                        .flex_wrap()
                        .when(author.is_none(), |el| el.justify_end())
                        .children(it.images.iter().map(|im| self.thumb(&it.id, im))),
                )
            })
            .when(!it.files.is_empty(), |el| {
                el.child(
                    h_flex()
                        .gap_1p5()
                        .flex_wrap()
                        .when(author.is_none(), |el| el.justify_end())
                        .children(it.files.iter().map(|f| self.file_chip(f, view))),
                )
            })
            .when(!it.text.is_empty(), |el| {
                // Chromium sizes the bubble to the text's exact width, GPUI
                // to the next whole pixel: a line that fits is set against
                // the right edge, so it starts where Electron's does.
                let one_line = author.is_none() && !it.text.contains('\n') && {
                    let w = theme::text_width(window, &it.text, theme::text::BODY);
                    w + 28. <= self.row_width.get() * 0.85
                };
                el.child(
                    div()
                        .max_w(relative(0.85))
                        .when(one_line, |el| el.text_right())
                        .rounded(theme::radius::XXL)
                        .when(tint.is_none(), |el| el.bg(theme::surface_raised()))
                        // Theirs: on the chat's surface, its left edge in
                        // their colour (.person-line).
                        .when_some(tint, |el, tint| {
                            el.bg(theme::surface())
                                .rounded_l(theme::radius::MD)
                                .border_l_2()
                                .border_color(tint.opacity(0.7))
                        })
                        .px_3p5()
                        .py_2p5()
                        .text_sm()
                        .line_height(relative(1.625))
                        .text_color(theme::primary())
                        // Selectable as the answers are, in the same selection
                        // (chat/select.rs): a TextView of the text as written.
                        .child(
                            TextView::markdown(
                                SharedString::from(format!("you-{}", it.id)),
                                super::select::literal_markdown(&it.text),
                            )
                            .text_color(theme::primary()),
                        ),
                )
            })
            .when_some(delivery, |el, (key, color)| {
                let label = div().pr_1().text_xs().text_color(color).child(t(&key));
                // On its way, it says so only if that takes long enough to notice.
                if it.delivery == "waiting" {
                    el.child(crate::motion::appear_late(
                        label,
                        SharedString::from(format!("delivery-{}", it.id)),
                    ))
                } else {
                    el.child(label)
                }
            })
            .child(
                div()
                    .when(author.is_some(), |el| el.pl_1())
                    .child(self.meta(it, author.is_none())),
            )
            .child({
                let (cell, v) = (self.row_width.clone(), view.downgrade());
                canvas(
                    move |b, _, cx| {
                        let w = f32::from(b.size.width);
                        if (cell.get() - w).abs() > 0.5 {
                            cell.set(w);
                            v.update(cx, |_, cx| cx.notify()).ok();
                        }
                    },
                    |_, _, _, _| {},
                )
                .absolute()
                .top_0()
                .left_0()
                .size_full()
            });
        self.message_menu(el, it, view)
    }

    fn thumb(&self, item: &str, im: &agentbox_api::ChatImage) -> AnyElement {
        let name = if im.name.is_empty() {
            t("chat.image.default")
        } else {
            im.name.clone()
        };
        let picture = self.images.get(&im.id).cloned().flatten();
        div()
            .id(SharedString::from(format!("img-{item}-{}", im.id)))
            .size_24()
            .rounded(theme::radius::XL)
            .overflow_hidden()
            .border_1()
            .border_color(theme::line())
            .bg(theme::surface_raised())
            .cursor_pointer()
            .hover(|el| el.border_color(theme::muted()))
            .when_some(picture.clone(), |el, p: Arc<Image>| {
                el.child(
                    img(crate::pictures::image(
                        Some(&format!("{}/{}", self.prefix, im.id)),
                        &p,
                        crate::pictures::Size::Thumb,
                    ))
                    .size_full()
                    .object_fit(ObjectFit::Cover),
                )
            })
            .when(picture.is_none(), |el| {
                el.flex()
                    .items_center()
                    .justify_center()
                    .text_xs()
                    .text_color(theme::faint())
                    .child(name.clone())
            })
            .tooltip({
                let label = tv("chat.image.view", &[("name", (&name).into())]);
                move |window, cx| {
                    gpui_component::tooltip::Tooltip::new(label.clone()).build(window, cx)
                }
            })
            .on_click(move |_, window, cx| {
                if let Some(p) = picture.clone() {
                    crate::large::open_image(p, name.clone(), window, cx);
                }
            })
            .into_any_element()
    }

    fn file_chip(&self, f: &agentbox_api::ChatFile, view: &Entity<Self>) -> AnyElement {
        let v = view.clone();
        let file = f.clone();
        h_flex()
            .id(SharedString::from(format!("file-{}", f.id)))
            .h_11()
            .max_w(px(240.))
            .gap_2()
            .px_1p5()
            .pr_3()
            .rounded(theme::radius::XL)
            .border_1()
            .border_color(theme::line())
            .bg(theme::card())
            .cursor_pointer()
            .hover(|el| el.border_color(theme::muted()))
            .child(
                div()
                    .size_8()
                    .flex_none()
                    .flex()
                    .items_center()
                    .justify_center()
                    .rounded_lg()
                    .bg(theme::surface_raised())
                    .text_color(theme::muted())
                    .child(crate::icons::of("▤")),
            )
            .child(
                v_flex()
                    .min_w_0()
                    .child(
                        div()
                            .text_sm()
                            .truncate()
                            .text_color(theme::primary())
                            .child(f.name.clone()),
                    )
                    .child(
                        div()
                            .text_xs()
                            .text_color(theme::faint())
                            .child(crate::files::human_bytes(f.size)),
                    ),
            )
            .tooltip({
                let label = tv("chat.files.open", &[("name", (&f.name).into())]);
                move |window, cx| {
                    gpui_component::tooltip::Tooltip::new(label.clone()).build(window, cx)
                }
            })
            .on_click(move |_, _, cx| v.update(cx, |this, cx| this.open_file(file.clone(), cx)))
            .into_any_element()
    }

    /// open_file reads a file sent in the chat and opens it with the
    /// system's app for it (api.openChatFile).
    fn open_file(&mut self, f: agentbox_api::ChatFile, cx: &mut Context<Self>) {
        let client = self.client.clone();
        let path = format!("{}/chat/files/{}", self.prefix, f.id);
        cx.spawn(async move |_, cx| {
            let res = client
                .raw(agentbox_api::client::Method::GET, &path, None)
                .await;
            cx.update(|cx| match res {
                Ok(bytes) => {
                    let dir = std::env::temp_dir().join("agentbox-chat-files").join(&f.id);
                    let name = std::path::Path::new(&f.name)
                        .file_name()
                        .map(|n| n.to_owned())
                        .unwrap_or_else(|| "file".into());
                    let file = dir.join(name);
                    match std::fs::create_dir_all(&dir).and_then(|_| std::fs::write(&file, &bytes))
                    {
                        Ok(()) => cx.open_with_system(&file),
                        Err(e) => crate::toasts::error(cx, e.to_string()),
                    }
                }
                Err(e) => crate::toasts::error(cx, e.to_string()),
            });
        })
        .detach();
    }

    fn render_assistant(&self, ix: usize, last: bool, view: &Entity<Self>) -> AnyElement {
        let it = self.item(ix);
        let el = v_flex()
            .id(SharedString::from(format!("assistant-{}", it.id)))
            .group("chat-msg")
            .w_full()
            .min_w_0()
            .px_1()
            .when(last, |el| el.pb_4())
            .when(!last, |el| el.pb_2p5())
            // Timeline's assistant text: text-sm leading-relaxed text-tertiary.
            .text_size(theme::text::BODY)
            .line_height(relative(1.625))
            .text_color(theme::tertiary())
            // A reply streaming in since it started here eases in; one already
            // streaming when the chat loaded is drawn as it is.
            // Laid out a space wider than the column, its blocks drawn back
            // in (mermaid::HANG): lines wrap where Chromium wraps them.
            .child(div().mr(-crate::mermaid::HANG).child(
                if let Some(shown) = self.shown.get(&it.id).filter(|_| it.streaming) {
                    super::stream::reveal(&it.id, &it.text, shown.clone())
                } else {
                    super::stream::message(&it.id, &it.text, it.streaming)
                },
            ))
            .when(last, |el| {
                el.child(div().mt_1p5().child(self.meta(it, false)))
            })
            // A reply between a turn's steps has no meta line in Electron: its
            // Copy shows at its top right on hover, taking no room, so the
            // turn is as tall as Electron's and every reply can be copied.
            .when(!last && !it.streaming, |el| {
                el.relative().child(
                    div()
                        .absolute()
                        .top_0()
                        .right_0()
                        .child(self.corner_copy(it)),
                )
            });
        self.message_menu(el, it, view)
    }

    fn render_work(&self, key: &str, ixs: &[usize], live: bool, view: &Entity<Self>) -> AnyElement {
        let items: Vec<&ChatItem> = ixs.iter().map(|&i| self.item(i)).collect();
        let Some(last) = items.last().copied() else {
            return div().into_any_element();
        };
        let open = self.expanded.contains(key);
        let head = |label: String, g: &'static str, shine: bool, extra: Option<String>| {
            let (v, k) = (view.clone(), key.to_string());
            h_flex()
                .id(SharedString::from(format!("work-{key}")))
                .w_full()
                .min_h_7()
                .gap_1p5()
                .px_0p5()
                .rounded_md()
                .cursor_pointer()
                .text_sm()
                .hover(|el| el.bg(theme::card()))
                .on_click(move |_, _, cx| v.update(cx, |this, cx| this.toggle(&k, cx)))
                .line_height(relative(1.625))
                .child(icon(g, theme::subtle()))
                .child(if shine {
                    crate::motion::shine(label, SharedString::from(format!("work-shine-{key}")))
                } else {
                    div()
                        .min_w_0()
                        .truncate()
                        .text_color(theme::subtle())
                        .child(label)
                        .into_any_element()
                })
                .when_some(extra, |el, e| {
                    el.child(
                        div()
                            .flex_none()
                            .text_xs()
                            .text_color(theme::faint())
                            .child(e),
                    )
                })
                .child(chevron(open))
        };
        // Its steps fade up when it's opened, not when it scrolls back in.
        let opened = crate::motion::changed(&format!("work-open-{key}"), &open);
        let list = || {
            v_flex()
                .ml_3()
                .mt_0p5()
                .pl_2p5()
                .border_l_1()
                .border_color(theme::line_faint())
                .children(items.iter().map(|it| self.render_entry(it, view)))
        };
        if live && rows::is_active(last) {
            let thought = (last.kind == "thought" && !last.text.is_empty() && !open).then(|| {
                let tail: Vec<&str> = last.text.lines().filter(|l| !l.trim().is_empty()).collect();
                let tail = tail[tail.len().saturating_sub(3)..].join("\n");
                div()
                    .ml_8()
                    .text_sm()
                    .text_color(theme::muted())
                    .child(tail)
            });
            return v_flex()
                .pb_2()
                .child(head(
                    rows::live_label(last),
                    glyph(last),
                    true,
                    (items.len() > 1).then(|| format!("+{}", items.len() - 1)),
                ))
                .when(open, |el| {
                    el.child(crate::motion::unfolded(list(), opened, "work-steps-in"))
                })
                .children(thought)
                .into_any_element();
        }
        if items.len() == 1 {
            return div()
                .pb_2()
                .child(self.render_entry(last, view))
                .into_any_element();
        }
        let failed = items
            .iter()
            .any(|i| i.tool.as_ref().is_some_and(|t| t.status == "failed"));
        let first_tool = items
            .iter()
            .find(|i| i.kind == "tool")
            .copied()
            .unwrap_or(items[0]);
        v_flex()
            .pb_2()
            .child(head(
                rows::work_summary(&items),
                glyph(first_tool),
                false,
                failed.then(|| "!".to_string()),
            ))
            .when(open, |el| {
                el.child(crate::motion::unfolded(list(), opened, "work-steps-in"))
            })
            .into_any_element()
    }

    /// render_entry is one tool call, thought or answered request, opening to
    /// its command and output or its diffs; a Hatch page opens in the browser.
    fn render_entry(&self, it: &ChatItem, view: &Entity<Self>) -> AnyElement {
        let open = self.expanded.contains(&it.id);
        let active = rows::is_active(it);
        let failed = it.tool.as_ref().is_some_and(|t| t.status == "failed");
        let detail = self.entry_detail(it, view);
        let page = rows::page_url(it);
        let (v, id) = (view.clone(), it.id.clone());
        let has_detail = detail.is_some();
        let row = h_flex()
            .id(SharedString::from(format!("entry-{}", it.id)))
            .w_full()
            .min_h_7()
            .gap_1p5()
            .px_0p5()
            .rounded_md()
            .text_sm()
            .when(has_detail || page.is_some(), |el| {
                el.cursor_pointer().hover(|el| el.bg(theme::card()))
            })
            .child(icon(
                if page.is_some() { "globe" } else { glyph(it) },
                if failed {
                    theme::error()
                } else if page.is_some() {
                    theme::starting()
                } else {
                    theme::faint()
                },
            ))
            .child(if active && !failed {
                // chat-shine while the call runs.
                crate::motion::shine(
                    rows::live_label(it),
                    SharedString::from(format!("entry-shine-{}", it.id)),
                )
            } else {
                div()
                    .min_w_0()
                    .truncate()
                    .text_color(if failed {
                        theme::error()
                    } else if active {
                        theme::primary()
                    } else {
                        theme::faint()
                    })
                    .when(page.is_some(), |el| el.underline())
                    .child(if active {
                        rows::live_label(it)
                    } else {
                        rows::entry_label(it)
                    })
                    .into_any_element()
            })
            .when(
                it.tool.as_ref().is_some_and(|t| t.status == "stopped"),
                |el| {
                    el.child(
                        div()
                            .text_xs()
                            .text_color(theme::faint())
                            .child(t("chat.work.stopped")),
                    )
                },
            )
            .when(has_detail, |el| el.child(chevron(open)))
            .on_click(move |_, _, cx| {
                if let Some(url) = &page
                    && !has_detail
                {
                    cx.open_url(url);
                    return;
                }
                v.update(cx, |this, cx| this.toggle(&id, cx));
            });
        let opened = crate::motion::changed(&format!("entry-open-{}", it.id), &open);
        v_flex()
            .w_full()
            .min_w_0()
            .child(row)
            .when_some(rows::page_url(it), |el, url| {
                el.child(
                    div().ml_7().child(
                        link(SharedString::from(format!("page-{}", it.id)), url.clone())
                            .on_click(move |_, _, cx| cx.open_url(&url)),
                    ),
                )
            })
            .when(open, |el| {
                el.children(
                    detail
                        .map(|d| {
                            div()
                                .ml_7()
                                .mt_0p5()
                                .mb_1p5()
                                .rounded_lg()
                                .border_1()
                                .border_color(theme::line())
                                .bg(theme::card())
                                .overflow_hidden()
                                .child(d)
                        })
                        .map(|d| crate::motion::unfolded(d, opened, "entry-detail-in")),
                )
            })
            .into_any_element()
    }

    fn entry_detail(&self, it: &ChatItem, view: &Entity<Self>) -> Option<AnyElement> {
        if it.kind == "thought" {
            return (!it.text.is_empty()).then(|| {
                div()
                    .px_3()
                    .py_2()
                    .text_sm()
                    .text_color(theme::faint())
                    .child(it.text.clone())
                    .into_any_element()
            });
        }
        let tool = it.tool.as_ref()?;
        if !tool.diffs.is_empty() {
            return Some(
                v_flex()
                    .gap_1()
                    .p_1()
                    .children(
                        tool.diffs
                            .iter()
                            .enumerate()
                            .map(|(i, d)| diff_block(format!("diff-{}-{i}", it.id), d)),
                    )
                    .into_any_element(),
            );
        }
        let command =
            (tool.kind == "execute" && !tool.command.is_empty()).then(|| tool.command.clone());
        if command.is_none() && tool.output.is_empty() {
            return None;
        }
        // Work.tsx shows the whole output in a box that scrolls past 288px.
        // A long one is laid out a piece at a time here (all of a build's
        // log at once costs frames), with the rest a click away.
        let key = format!("{}:output", it.id);
        let whole = self.expanded.contains(&key);
        let (out, rest) = output_shown(&tool.output, whole);
        let (v, more) = (view.clone(), key.clone());
        Some(
            v_flex()
                .child(
                    mono()
                        .id(SharedString::from(format!("output-{}", it.id)))
                        .max_h(px(288.))
                        .overflow_y_scroll()
                        .when_some(command, |el, c| {
                            el.child(div().text_color(theme::primary()).child(format!("$ {c}")))
                        })
                        .when(!out.is_empty(), |el| el.child(out)),
                )
                .when(rest > 0, |el| {
                    el.child(
                        div()
                            .id(SharedString::from(format!("output-more-{}", it.id)))
                            .px_3()
                            .pb_2()
                            .text_xs()
                            .text_color(theme::subtle())
                            .cursor_pointer()
                            .hover(|s| s.text_color(theme::primary()))
                            .on_click(move |_, _, cx| {
                                v.update(cx, |this, cx| {
                                    this.expanded.insert(more.clone());
                                    cx.notify();
                                });
                            })
                            .child(tv("native.chat.output.rest", &[("count", rest.into())])),
                    )
                })
                .into_any_element(),
        )
    }

    fn render_subagent(&self, ix: usize, children: &[usize], view: &Entity<Self>) -> AnyElement {
        let it = self.item(ix);
        let Some(sub) = &it.subagent else {
            return div().into_any_element();
        };
        let open = self.expanded.contains(&it.id);
        let running = sub.state == "running";
        let kids: Vec<&ChatItem> = children.iter().map(|&i| self.item(i)).collect();
        let work: Vec<&ChatItem> = kids.iter().copied().filter(|i| rows::is_work(i)).collect();
        let current = if running {
            kids.iter().rev().find(|i| rows::is_active(i)).copied()
        } else {
            None
        };
        let summary = match current {
            Some(c) => rows::live_label(c),
            None if !work.is_empty() => rows::work_summary(&work),
            None if running => t("chat.subagent.starting"),
            None => t("chat.subagent.didNothing"),
        };
        let state = match sub.state.as_str() {
            "running" => div()
                .text_xs()
                .text_color(theme::faint())
                .child(t("chat.subagent.working")),
            "completed" => div()
                .text_color(theme::running())
                .child(crate::icons::of("✓")),
            "failed" => div().text_color(theme::error()).child("!"),
            _ => div()
                .text_xs()
                .text_color(theme::faint())
                .child(t("chat.work.stopped")),
        };
        let (v, id) = (view.clone(), it.id.clone());
        div()
            .pb_2()
            .child(
                v_flex()
                    .rounded(theme::radius::XL)
                    .border_1()
                    .border_color(theme::line())
                    .bg(theme::card())
                    .child(
                        h_flex()
                            .id(SharedString::from(format!("sub-{}", it.id)))
                            .items_start()
                            .gap_2()
                            .px_2()
                            .py_1p5()
                            .cursor_pointer()
                            .rounded(theme::radius::XL)
                            .hover(|el| el.bg(theme::surface_raised()))
                            .active(|s| s.bg(theme::surface_strong()))
                            .on_click(move |_, _, cx| v.update(cx, |this, cx| this.toggle(&id, cx)))
                            .child(icon("◆", theme::muted()))
                            .child(
                                v_flex()
                                    .min_w_0()
                                    .flex_1()
                                    .child(
                                        h_flex()
                                            .gap_1p5()
                                            .text_sm()
                                            .child(
                                                div()
                                                    .flex_none()
                                                    .font_weight(FontWeight::MEDIUM)
                                                    .text_color(theme::primary())
                                                    .child(sub.name.clone()),
                                            )
                                            .when(!sub.task.is_empty() && !open, |el| {
                                                el.child(
                                                    div()
                                                        .min_w_0()
                                                        .truncate()
                                                        .text_color(theme::faint())
                                                        .child(sub.task.clone()),
                                                )
                                            }),
                                    )
                                    .child(
                                        div()
                                            .text_xs()
                                            .truncate()
                                            .text_color(theme::faint())
                                            .child(if running {
                                                crate::motion::shine(
                                                    summary,
                                                    SharedString::from(format!(
                                                        "sub-shine-{}",
                                                        it.id
                                                    )),
                                                )
                                            } else {
                                                summary.into_any_element()
                                            }),
                                    ),
                            )
                            .child(state)
                            .child(chevron(open)),
                    )
                    .when(open, |el| {
                        el.child(
                            v_flex()
                                .mx_2()
                                .mb_2()
                                .pt_1p5()
                                .border_t_1()
                                .border_color(theme::line_faint())
                                .when(!sub.task.is_empty(), |el| {
                                    el.child(
                                        div()
                                            .px_1()
                                            .mb_1p5()
                                            .text_sm()
                                            .text_color(theme::faint())
                                            .child(sub.task.clone()),
                                    )
                                })
                                .child(
                                    v_flex()
                                        .ml_3()
                                        .pl_2p5()
                                        .border_l_1()
                                        .border_color(theme::line_faint())
                                        .when(kids.is_empty(), |el| {
                                            el.child(
                                                div()
                                                    .py_1()
                                                    .text_sm()
                                                    .text_color(theme::faint())
                                                    .child(t("chat.subagent.nothingYet")),
                                            )
                                        })
                                        .children(kids.iter().filter_map(|k| {
                                            match k.kind.as_str() {
                                                "assistant" => Some(
                                                    div()
                                                        .py_1()
                                                        .pl_1()
                                                        .text_sm()
                                                        .child(
                                                            TextView::markdown(
                                                                SharedString::from(format!(
                                                                    "md-{}",
                                                                    k.id
                                                                )),
                                                                k.text.clone(),
                                                            )
                                                            .text_color(theme::muted()),
                                                        )
                                                        .into_any_element(),
                                                ),
                                                _ if rows::is_work(k) => {
                                                    Some(self.render_entry(k, view))
                                                }
                                                _ => None,
                                            }
                                        })),
                                ),
                        )
                    }),
            )
            .into_any_element()
    }

    fn render_compaction(&self, ix: usize) -> AnyElement {
        let it = self.item(ix);
        let c = it.compaction.clone().unwrap_or_default();
        if c.state == "running" {
            return div()
                .mb_4()
                .child(
                    card(theme::muted())
                        .child(h_flex().gap_2().child(crate::icons::of("◌")).child(
                            crate::motion::shine(
                                t("chat.compaction.running"),
                                SharedString::from(format!("compaction-shine-{}", it.id)),
                            ),
                        ))
                        .when(c.waiting > 0, |el| {
                            el.child(div().text_color(theme::faint()).child(tv(
                                "chat.compaction.waiting",
                                &[("count", c.waiting.into())],
                            )))
                        }),
                )
                .into_any_element();
        }
        let failed = c.state == "failed";
        div()
            .mb_4()
            .child(
                card(if failed {
                    theme::starting()
                } else {
                    theme::muted()
                })
                .child(
                    h_flex()
                        .items_start()
                        .gap_2()
                        .child(crate::icons::of(if failed { "!" } else { "▤" }))
                        .child(
                            div()
                                .min_w_0()
                                .text_color(theme::muted())
                                .child(it.text.clone()),
                        ),
                ),
            )
            .into_any_element()
    }

    fn render_note(&self, ix: usize, view: &Entity<Self>) -> AnyElement {
        let it = self.item(ix);
        if let Some(pm) = &it.project_message {
            return self.render_project_message(it, pm, view);
        }
        if let Some(run) = &it.scheduled_run {
            let mut lines: Vec<String> = Vec::new();
            if run.trigger == "manual" {
                lines.push(t("chat.scheduled.manual"));
            }
            if !run.event.is_empty() {
                lines.push(run.event.clone());
            }
            if run.late
                && let Some(due) = &run.due_at
            {
                lines.push(tv(
                    "chat.scheduled.late",
                    &[("due", local_time(due).into())],
                ));
            }
            if run.late && run.missed > 0 {
                lines.push(tv("chat.scheduled.missed", &[("count", run.missed.into())]));
            }
            if run.target == "agent" {
                lines.push(if run.agent.is_empty() {
                    t("chat.scheduled.toNewAgent")
                } else {
                    tv("chat.scheduled.toAgent", &[("agent", (&run.agent).into())])
                });
            }
            let tint = if run.late {
                theme::starting()
            } else {
                theme::accent()
            };
            return v_flex()
                .mb_4()
                .gap_1p5()
                .text_sm()
                .child(
                    h_flex()
                        .gap_2()
                        .flex_wrap()
                        .child(
                            div()
                                .px_2p5()
                                .py_0p5()
                                .rounded_full()
                                .bg(tint.opacity(0.08))
                                .text_xs()
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(tint)
                                .child(format!(
                                    "{}  {}",
                                    if run.trigger == "event" { "⚡" } else { "⏰" },
                                    tv(
                                        if run.trigger == "event" {
                                            "chat.scheduled.eventTitle"
                                        } else {
                                            "chat.scheduled.title"
                                        },
                                        &[("title", (&run.title).into())]
                                    )
                                )),
                        )
                        .when(!lines.is_empty(), |el| {
                            el.child(
                                div()
                                    .text_xs()
                                    .text_color(theme::faint())
                                    .child(lines.join(" · ")),
                            )
                        }),
                )
                .child(
                    div().pl_3().border_l_2().border_color(theme::line()).child(
                        TextView::markdown(
                            SharedString::from(format!("md-{}", it.id)),
                            it.text.clone(),
                        )
                        .text_color(theme::muted()),
                    ),
                )
                .into_any_element();
        }
        if let Some(ap) = &it.agent_permission {
            return self.render_agent_permission(it, ap, view);
        }
        if !it.finished.is_empty() {
            // An agent's finish, as its card (EvidenceCard).
            return self.render_finished(&it.id, &it.finished, view);
        }
        if it.kind == "error" {
            return div()
                .mb_4()
                .child(
                    card(theme::error()).child(
                        h_flex()
                            .items_start()
                            .gap_2()
                            .child(div().text_color(theme::error()).child("!"))
                            .child(
                                div()
                                    .min_w_0()
                                    .text_color(theme::primary())
                                    .child(it.text.clone()),
                            ),
                    ),
                )
                .into_any_element();
        }
        if it.kind == "goal"
            && let Some(g) = &it.goal
        {
            return h_flex()
                .mb_3()
                .gap_2()
                .text_sm()
                .text_color(theme::muted())
                .child(crate::icons::of("◎"))
                .child(div().min_w_0().truncate().child(g.objective.clone()))
                .child(
                    div()
                        .text_xs()
                        .text_color(theme::faint())
                        .child(g.status.clone()),
                )
                .into_any_element();
        }
        if it.text.is_empty() && it.handoff.is_empty() {
            return div().into_any_element();
        }
        let key = format!("handoff:{}", it.id);
        let open = self.expanded.contains(&key);
        let v = view.clone();
        div()
            .mb_4()
            .child(
                v_flex()
                    .w_full()
                    .px_3p5()
                    .py_2p5()
                    .rounded(theme::radius::XL)
                    .border_1()
                    .border_color(theme::line())
                    .bg(theme::card())
                    .text_sm()
                    .child(
                        h_flex()
                            .items_start()
                            .gap_2()
                            .child(div().text_color(theme::faint()).child("i"))
                            .child(
                                div()
                                    .min_w_0()
                                    .text_color(theme::muted())
                                    .child(it.text.clone()),
                            ),
                    )
                    .when(!it.handoff.is_empty(), |el| {
                        el.child(
                            h_flex()
                                .id(SharedString::from(format!("handoff-{}", it.id)))
                                .ml_6()
                                .mt_1()
                                .gap_1()
                                .cursor_pointer()
                                .text_xs()
                                .text_color(theme::faint())
                                .hover(|el| el.text_color(theme::primary()))
                                .active(|s| s.opacity(0.7))
                                .on_click(move |_, _, cx| {
                                    v.update(cx, |this, cx| this.toggle(&key, cx))
                                })
                                .child(t("chat.timeline.handoff"))
                                .child(chevron(open)),
                        )
                        .when(open, |el| {
                            el.child(
                                mono()
                                    .ml_6()
                                    .mt_1p5()
                                    .rounded_lg()
                                    .bg(theme::surface_raised())
                                    .child(it.handoff.clone()),
                            )
                        })
                    }),
            )
            .into_any_element()
    }

    fn render_project_message(
        &self,
        it: &ChatItem,
        pm: &agentbox_api::ChatProjectMessage,
        view: &Entity<Self>,
    ) -> AnyElement {
        let home = pm.project == agentbox_api::HOME_PROJECT;
        let name = if home {
            t("chat.project.homeName")
        } else {
            pm.project.clone()
        };
        let incoming = pm.direction == "in";
        let settled = pm.kind == "settled";
        let p = || [("project", (&name).into())];
        let title = if settled {
            tv("chat.project.settled", &p())
        } else if home {
            t(if incoming {
                "chat.project.fromHome"
            } else {
                "chat.project.replyToHome"
            })
        } else if pm.kind == "reply" {
            tv(
                if incoming {
                    "chat.project.replyFrom"
                } else {
                    "chat.project.replyTo"
                },
                &p(),
            )
        } else {
            tv(
                if incoming {
                    "chat.project.from"
                } else {
                    "chat.project.to"
                },
                &p(),
            )
        };
        let tint = if settled {
            theme::running()
        } else {
            theme::accent()
        };
        let (v, project) = (view.clone(), pm.project.clone());
        div()
            .mb_4()
            .when(!incoming && !settled, |el| el.pl_8())
            .child(
                card(tint)
                    .child(
                        h_flex()
                            .gap_2()
                            .flex_wrap()
                            .child(div().text_color(tint).child(if settled {
                                "⇆"
                            } else if incoming {
                                "↙"
                            } else {
                                "↗"
                            }))
                            .child(
                                div()
                                    .min_w_0()
                                    .truncate()
                                    .font_weight(FontWeight::MEDIUM)
                                    .text_color(theme::primary())
                                    .child(title),
                            )
                            .when(!pm.topic.is_empty() && !settled, |el| {
                                el.child(
                                    div()
                                        .px_1p5()
                                        .rounded_md()
                                        .bg(tint.opacity(0.15))
                                        .text_xs()
                                        .text_color(tint)
                                        .child(tv(
                                            "chat.project.aligning",
                                            &[("topic", (&pm.topic).into())],
                                        )),
                                )
                            })
                            .when(pm.expects_reply && pm.topic.is_empty(), |el| {
                                el.child(
                                    div()
                                        .px_1p5()
                                        .rounded_md()
                                        .bg(theme::surface_raised())
                                        .text_xs()
                                        .text_color(theme::muted())
                                        .child(t("chat.project.expectsReply")),
                                )
                            })
                            .child(div().flex_1())
                            .child(
                                link(
                                    SharedString::from(format!("pm-{}", it.id)),
                                    tv("chat.project.open", &[("project", (&name).into())]),
                                )
                                .on_click(move |_, _, cx| {
                                    v.update(cx, |_, cx| {
                                        cx.emit(ChatAction::OpenProject(project.clone()))
                                    })
                                }),
                            ),
                    )
                    .when(settled, |el| {
                        el.child(div().text_xs().text_color(theme::running()).child(
                            if pm.topic.is_empty() {
                                t("chat.project.agreed")
                            } else {
                                format!("{} · {}", pm.topic, t("chat.project.agreed"))
                            },
                        ))
                    })
                    .child(
                        div().mt_1().child(
                            TextView::markdown(
                                SharedString::from(format!("md-{}", it.id)),
                                it.text.clone(),
                            )
                            .text_color(theme::primary()),
                        ),
                    ),
            )
            .into_any_element()
    }

    fn render_agent_permission(
        &self,
        it: &ChatItem,
        ap: &agentbox_api::ChatAgentPermission,
        view: &Entity<Self>,
    ) -> AnyElement {
        let p = &ap.permission;
        let state = agent_permission_state(p);
        let waiting = state == "waiting";
        let tint = match state {
            "waiting" => theme::starting(),
            "denied" => theme::error(),
            "gone" => theme::muted(),
            _ => theme::running(),
        };
        let who = if ap.title.is_empty() {
            &ap.agent
        } else {
            &ap.title
        };
        let tool = ap.tool.clone().unwrap_or_default();
        let detail = if tool.command.is_empty() {
            tool.paths.first().cloned().unwrap_or_default()
        } else {
            tool.command.clone()
        };
        let (v, r) = (view.clone(), ap.r#ref.clone());
        let (pp, pa) = ap.r#ref.split_once('/').unwrap_or((&ap.r#ref, ""));
        let path = format!("/v1/agents/{pp}/{pa}/chat/permissions/{}", ap.item);
        div()
            .mb_4()
            .child(
                card(if waiting {
                    theme::starting()
                } else {
                    theme::muted()
                })
                .child(
                    h_flex()
                        .gap_2()
                        .child(div().text_color(tint).child(match state {
                            "denied" => "✕",
                            "gone" => "○",
                            "waiting" => "!",
                            _ => "✓",
                        }))
                        .child(
                            div()
                                .min_w_0()
                                .flex_1()
                                .truncate()
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(theme::primary())
                                .child(tv(
                                    "chat.agentPermission.asks",
                                    &[("agent", who.into()), ("action", (&tool.kind).into())],
                                )),
                        )
                        .child(
                            link(
                                SharedString::from(format!("ap-{}", it.id)),
                                t("chat.agentPermission.open"),
                            )
                            .on_click(move |_, _, cx| {
                                v.update(cx, |_, cx| cx.emit(ChatAction::OpenAgent(r.clone())))
                            }),
                        ),
                )
                .child(
                    div()
                        .text_color(if waiting {
                            theme::primary()
                        } else {
                            theme::muted()
                        })
                        .child(p.title.clone()),
                )
                .when(!detail.is_empty() && !p.title.contains(&detail), |el| {
                    el.child(mono().px_0().py_0().child(detail.clone()))
                })
                .when(waiting && !tool.diffs.is_empty(), |el| {
                    el.children(
                        tool.diffs
                            .iter()
                            .enumerate()
                            .map(|(i, d)| diff_block(format!("apd-{}-{i}", it.id), d)),
                    )
                })
                .when(waiting, |el| {
                    el.child(self.permission_buttons(&it.id, path.clone(), p, view, false))
                })
                .when(!waiting, |el| {
                    el.child(
                        div()
                            .text_xs()
                            .text_color(tint)
                            .child(t(&format!("chat.agentPermission.{state}"))),
                    )
                }),
            )
            .into_any_element()
    }

    /// permission_buttons answer a permission request (PermissionActions):
    /// Deny, then Allow, the usual answer, with "Always allow …" and the
    /// tool's other ways in a menu on its chevron. A plan's approval approves
    /// on the mode chosen beside Plan. With `keys`, the Y and N it answers to
    /// show on the buttons.
    pub(super) fn permission_buttons(
        &self,
        item: &str,
        path: String,
        p: &ChatPermission,
        view: &Entity<Self>,
        keys: bool,
    ) -> AnyElement {
        let sending = self.answering.contains(item);
        let planned = (!p.plan_approve.is_empty())
            .then(|| p.options.iter().find(|o| o.id == p.plan_approve))
            .flatten();
        let approve = planned.or_else(|| p.options.iter().find(|o| o.kind == "allow_once"));
        let always = if planned.is_some() {
            None
        } else {
            p.options.iter().find(|o| o.kind == "allow_always")
        };
        let others: Vec<_> = match planned {
            Some(pl) => p
                .options
                .iter()
                .filter(|o| o.kind.starts_with("allow") && o.id != pl.id)
                .cloned()
                .collect(),
            None => Vec::new(),
        };
        let deny = p
            .options
            .iter()
            .find(|o| o.kind == "reject_once")
            .or_else(|| p.options.iter().find(|o| o.kind.starts_with("reject")));
        let approve_text = match planned {
            None => t("chat.permission.allow"),
            Some(pl) if pl.mode_kind == "full_access" => t("chat.plan.approveBypass"),
            Some(_) => t("chat.plan.approve"),
        };
        let deny_text = if planned.is_some() {
            t("chat.plan.keepPlanning")
        } else {
            t("chat.permission.deny")
        };
        let agent = self.agent_name.clone();
        let action = self
            .items
            .iter()
            .rev()
            .find_map(|i| {
                i.tool
                    .as_ref()
                    .filter(|tl| !p.call_id.is_empty() && tl.call_id == p.call_id)
                    .map(|tl| tl.kind.clone())
            })
            .unwrap_or_default();
        let answer = |option: String| {
            let (v, item, path) = (view.clone(), item.to_string(), path.clone());
            move |_: &ClickEvent, _: &mut Window, cx: &mut App| {
                v.update(cx, |this, cx| {
                    this.answer(path.clone(), item.clone(), option.clone(), cx)
                })
            }
        };
        let split = always.is_some() || !others.is_empty();
        h_flex()
            .mt(px(10.))
            .flex_wrap()
            .justify_end()
            .gap_1p5()
            .when_some(deny, |el, d| {
                el.child(
                    h_flex()
                        .id(SharedString::from(format!("perm-{item}-{}", d.id)))
                        .h_7()
                        .gap_1p5()
                        .px(px(10.))
                        .rounded_lg()
                        .text_size(theme::text::UI)
                        .text_color(theme::rose(200).opacity(0.9))
                        .when(sending, |el| el.opacity(0.5))
                        .when(!sending, |el| {
                            el.cursor_pointer()
                                .hover(|el| el.bg(theme::rose(400).opacity(0.1)))
                                .on_click(answer(d.id.clone()))
                        })
                        .child(deny_text)
                        .when(keys, |el| el.child(theme::key_cap("N"))),
                )
            })
            .when_some(approve, |el, a| {
                let menu = split.then(|| {
                    let (always, others) = (always.cloned(), others.clone());
                    let (agent, action) = (agent.clone(), action.clone());
                    let (v, item, path) = (view.clone(), item.to_string(), path.clone());
                    Button::new(SharedString::from(format!("perm-{item}-more")))
                        .ghost()
                        .compact()
                        .h_7()
                        .px_1p5()
                        .rounded(gpui_component::button::ButtonRounded::None)
                        .text_color(theme::on_bright())
                        .icon(crate::icons::ic("chevron-down").size(px(14.)))
                        .tooltip(t("chat.permission.moreChoices"))
                        .dropdown_menu_with_anchor(Anchor::TopRight, move |mut menu, _, _| {
                            menu = menu.min_w(px(224.));
                            let pick = |option: String| {
                                let (v, item, path) = (v.clone(), item.clone(), path.clone());
                                move |_: &ClickEvent, _: &mut Window, cx: &mut App| {
                                    v.update(cx, |this, cx| {
                                        this.answer(path.clone(), item.clone(), option.clone(), cx)
                                    })
                                }
                            };
                            if let Some(al) = &always {
                                menu = menu.item(
                                    PopupMenuItem::new(tv(
                                        "chat.permission.alwaysFor",
                                        &[("action", (&action).into()), ("agent", (&agent).into())],
                                    ))
                                    .icon(crate::icons::ic("check"))
                                    .on_click(pick(al.id.clone())),
                                );
                            }
                            for o in &others {
                                menu = menu.item(
                                    PopupMenuItem::new(o.name.clone())
                                        .icon(crate::icons::ic("check"))
                                        .on_click(pick(o.id.clone())),
                                );
                            }
                            menu
                        })
                });
                el.child(
                    h_flex()
                        .items_stretch()
                        .child(
                            h_flex()
                                .id(SharedString::from(format!("perm-{item}-{}", a.id)))
                                .h_7()
                                .gap_1p5()
                                .px_3()
                                .map(|el| {
                                    if split {
                                        el.rounded_l_lg()
                                    } else {
                                        el.rounded_lg()
                                    }
                                })
                                .bg(theme::amber(300))
                                .text_size(theme::text::UI)
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(theme::on_bright())
                                .when(sending, |el| el.opacity(0.6))
                                .when(!sending, |el| {
                                    el.cursor_pointer()
                                        .hover(|el| el.bg(theme::amber(200)))
                                        .on_click(answer(a.id.clone()))
                                })
                                .when(sending, |el| el.child(crate::icons::spinner()))
                                .child(if sending {
                                    t("chat.permission.sending")
                                } else {
                                    approve_text
                                })
                                .when(keys && !sending, |el| el.child(theme::key_cap("Y"))),
                        )
                        .children(menu.map(|m| {
                            div()
                                .flex()
                                .rounded_r_lg()
                                .overflow_hidden()
                                .border_l_1()
                                .border_color(black().opacity(0.2))
                                .bg(theme::amber(300))
                                .when(sending, |el| el.opacity(0.6))
                                .child(m)
                        })),
                )
            })
            .into_any_element()
    }
}

pub fn agent_permission_state(p: &ChatPermission) -> &'static str {
    if p.outcome.is_empty() {
        return "waiting";
    }
    match p
        .options
        .iter()
        .find(|o| o.id == p.outcome)
        .map(|o| o.kind.as_str())
    {
        None => "gone",
        Some(k) if k.starts_with("reject") => "denied",
        Some("allow_always") => "approvedAlways",
        Some(_) => "approved",
    }
}

#[cfg(test)]
mod output_tests {
    use super::{OUTPUT_SHOWN, output_shown};

    #[test]
    fn a_short_output_shows_whole() {
        assert_eq!(output_shown("ok\n", false), ("ok\n".to_string(), 0));
    }

    #[test]
    fn a_long_output_stops_at_a_line_and_counts_the_rest() {
        let line = "x".repeat(99) + "\n";
        let all = line.repeat(100); // 10,000 bytes, 100 lines
        let (shown, rest) = output_shown(&all, false);
        assert!(shown.len() <= OUTPUT_SHOWN && shown.ends_with('\n'));
        assert_eq!(shown.lines().count() + rest, 100);
        assert_eq!(output_shown(&all, true), (all.clone(), 0));
    }

    #[test]
    fn it_never_cuts_a_character() {
        let all = "é".repeat(OUTPUT_SHOWN); // two bytes each, no newline
        let (shown, rest) = output_shown(&all, false);
        assert!(shown.len() <= OUTPUT_SHOWN && rest == 1);
    }
}
