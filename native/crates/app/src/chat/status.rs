//! A status question and AgentBox's answer to it (StatusAnswer.tsx): the
//! side responder (internal/chat/status.go) answers a question about the
//! agent's progress from what the chat and the daemon already held, as of a
//! time it says, without the agent seeing either. The question sits on your
//! side, dashed; under it the answer, plainly AgentBox's; "Send to agent"
//! makes the question a message the agent does see.
use agentbox_api::ChatItem;
use agentbox_i18n::{t, tv};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_component::text::TextView;
use gpui_component::tooltip::Tooltip;
use gpui_component::{h_flex, v_flex};

use super::ChatView;
use crate::theme;

/// as_of says when the newest thing the answer read happened, and how long
/// ago (StatusAnswer's AsOf): "as of 14:05 (3m ago)", the full time on hover.
fn as_of(id: &str, at: &str) -> Option<AnyElement> {
    let when = crate::dates::local(at)?;
    let age = (chrono::Local::now() - when).num_milliseconds().max(0) as f64 / 1000.;
    let full = crate::dates::date_time(when);
    Some(
        div()
            .id(SharedString::from(format!("status-asof-{id}")))
            .child(tv(
                "chat.status.asOf",
                &[
                    ("time", when.format("%H:%M").to_string().into()),
                    ("age", super::rows::format_duration(age).into()),
                ],
            ))
            .tooltip(move |w, cx| Tooltip::new(full.clone()).build(w, cx))
            .into_any_element(),
    )
}

impl ChatView {
    /// render_status is a status row: the question, and AgentBox's answer
    /// in its state (answering, failed or done) with what it can still do.
    pub(super) fn render_status(&self, ix: usize, view: &Entity<Self>) -> AnyElement {
        let it: &ChatItem = &self.items[ix];
        let status = it.status.clone().unwrap_or_default();
        let sending = self.answering.contains(&it.id);
        let sent = !status.sent_item.is_empty();
        let question = v_flex()
            .w_full()
            .items_end()
            .gap_1()
            .child(
                div()
                    .max_w(relative(0.85))
                    .rounded(theme::radius::XXL)
                    .border_1()
                    .border_dashed()
                    .border_color(theme::line())
                    .bg(theme::surface_raised().opacity(0.6))
                    .px_3p5()
                    .py_2p5()
                    .text_sm()
                    .line_height(relative(1.625))
                    .text_color(theme::primary())
                    .child(
                        TextView::markdown(
                            SharedString::from(format!("status-q-{}", it.id)),
                            super::select::literal_markdown(&it.text),
                        )
                        .text_color(theme::primary()),
                    ),
            )
            .child(
                div()
                    .pr_1()
                    .text_size(px(11.5))
                    .text_color(theme::subtle())
                    .child(t(if status.asked {
                        "chat.status.asked"
                    } else {
                        "chat.status.picked"
                    })),
            );
        let body = match status.state.as_str() {
            "answering" => h_flex()
                .gap_2()
                .text_sm()
                .text_color(theme::subtle())
                .child(crate::icons::spin(
                    crate::icons::ic("loader-circle").size(px(14.)),
                ))
                .child(crate::motion::shine(
                    t("chat.status.answering"),
                    SharedString::from(format!("status-shine-{}", it.id)),
                ))
                .into_any_element(),
            "failed" => h_flex()
                .items_start()
                .gap_2()
                .text_sm()
                .text_color(theme::rose(200))
                .child(
                    div()
                        .mt_0p5()
                        .flex_none()
                        .text_color(theme::rose(300))
                        .child(crate::icons::ic("circle-alert").size(px(16.))),
                )
                .child(div().min_w_0().child(tv(
                    "chat.status.failed",
                    &[("error", status.error.clone().into())],
                )))
                .into_any_element(),
            _ => div()
                .w_full()
                .min_w_0()
                .text_sm()
                .line_height(relative(1.625))
                .text_color(theme::tertiary())
                .child(super::stream::message(
                    &format!("status-{}", it.id),
                    &status.answer,
                    false,
                ))
                .into_any_element(),
        };
        let footer = h_flex()
            .mt_2()
            .flex_wrap()
            .gap_2()
            .text_xs()
            .text_color(theme::subtle())
            .child(t("chat.status.notSeen"))
            .child(if sent {
                h_flex()
                    .ml_auto()
                    .gap_1()
                    .text_color(theme::emerald(300))
                    .child(crate::icons::ic("check").size(px(14.)))
                    .child(t("chat.status.sent"))
                    .into_any_element()
            } else {
                let disabled = sending || status.state == "answering";
                let (v, item) = (view.clone(), it.id.clone());
                h_flex()
                    .id(SharedString::from(format!("status-send-{}", it.id)))
                    .ml_auto()
                    .gap_1p5()
                    .px_2p5()
                    .py_1()
                    .rounded_full()
                    .border_1()
                    .border_color(theme::line())
                    .text_color(theme::tertiary())
                    .child(if sending {
                        crate::icons::spin(crate::icons::ic("loader-circle").size(px(14.)))
                    } else {
                        crate::icons::ic("send").size(px(14.)).into_any_element()
                    })
                    .child(t("chat.status.send"))
                    .tooltip(|w, cx| Tooltip::new(t("chat.status.sendTip")).build(w, cx))
                    .when(disabled, |el| el.opacity(0.5))
                    .when(!disabled, |el| {
                        el.cursor_pointer()
                            .hover(|s| s.bg(theme::surface_raised()).text_color(theme::primary()))
                            .on_click(move |_, _, cx| {
                                v.update(cx, |this, cx| this.send_status(item.clone(), cx))
                            })
                    })
                    .into_any_element()
            });
        let answer = v_flex()
            .min_w_0()
            .max_w(relative(0.92))
            .rounded(theme::radius::XL)
            .border_1()
            .border_color(theme::sky(400).opacity(0.2))
            .bg(theme::sky(400).opacity(0.05))
            .px_3p5()
            .py_2p5()
            .child(
                h_flex()
                    .mb_1()
                    .flex_wrap()
                    .gap_x_2()
                    .text_xs()
                    .text_color(theme::subtle())
                    .child(
                        h_flex()
                            .gap_1p5()
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(theme::sky(300))
                            .child(crate::icons::ic("radar").size(px(14.)))
                            .child(t("chat.status.from")),
                    )
                    .when_some(
                        status.as_of.as_deref().and_then(|at| as_of(&it.id, at)),
                        |el, e| el.child(e),
                    ),
            )
            .child(body)
            .child(footer);
        v_flex()
            .id(SharedString::from(format!("status-{}", it.id)))
            .w_full()
            .gap_1p5()
            .pt_1()
            .pb_4()
            .child(question)
            .child(answer)
            .into_any_element()
    }

    /// send_status sends a status question on to the agent as a message
    /// (POST {chat}/status/<item>/send); the item that comes back names it,
    /// and the card says Sent. While it goes, the item is in `answering`,
    /// as a permission request being answered is.
    fn send_status(&mut self, item: String, cx: &mut Context<Self>) {
        if !self.answering.insert(item.clone()) {
            return;
        }
        let client = self.client.clone();
        let path = format!(
            "{}/chat/status/{}/send",
            self.prefix,
            crate::files::encode(&item)
        );
        cx.notify();
        cx.spawn(async move |this, cx| {
            let res = client
                .raw(agentbox_api::client::Method::POST, &path, None)
                .await
                .and_then(|b| Ok(serde_json::from_slice::<ChatItem>(&b)?));
            this.update(cx, |this, cx| {
                this.answering.remove(&item);
                match res {
                    Ok(it) => {
                        if let Some(ix) = this.items.iter().position(|i| i.id == it.id) {
                            this.items[ix] = it;
                        }
                        this.rebuild(cx);
                    }
                    Err(e) => crate::toasts::error(cx, e.to_string()),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }
}
