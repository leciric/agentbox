//! A pool agent's machine is a runner pod on a Kubernetes node, not a
//! container in this computer's VM: its figures come from its runner, against
//! what the pod was given (its request, its limit or the node's allocatable),
//! never the VM's. The desktop app's PodResources.tsx.

use agentbox_api::PodResources;
use agentbox_i18n::{t, tv};
use gpui::prelude::FluentBuilder as _;
use gpui::*;
use gpui_component::{h_flex, v_flex};

use crate::files::human_bytes;
use crate::theme;

/// cores is a count of cores the way a request reads: "0.25", "1.5", "4".
pub(super) fn cores(n: f64) -> String {
    if n >= 10. || n.fract() == 0. {
        format!("{n:.0}")
    } else if n < 1. {
        format!("{n:.2}")
    } else {
        format!("{n:.1}")
    }
}

fn given(request: Option<String>, limit: Option<(String, bool)>) -> Vec<String> {
    let mut out = Vec::new();
    if let Some(r) = request {
        out.push(tv("pod.requested", &[("value", r.as_str().into())]));
    }
    if let Some((l, limited)) = limit {
        let key = if limited { "pod.limit" } else { "pod.node" };
        out.push(tv(key, &[("value", l.as_str().into())]));
    }
    out
}

fn n_cores(n: f64) -> String {
    tv("pod.cores", &[("count", cores(n).as_str().into())])
}

/// limit_lines is CPU, memory and disk, each against what the pod was given.
pub(super) fn limit_lines(pod: &PodResources) -> Vec<(String, String)> {
    let cpu = given(
        (pod.cpu_request > 0.).then(|| n_cores(pod.cpu_request)),
        (pod.cpu_limit > 0.).then(|| (n_cores(pod.cpu_limit), pod.cpu_limited)),
    );
    let mut memory = vec![tv(
        "pod.peak",
        &[("size", human_bytes(pod.memory_peak).as_str().into())],
    )];
    memory.extend(given(
        (pod.memory_request > 0).then(|| human_bytes(pod.memory_request)),
        (pod.memory_limit > 0).then(|| (human_bytes(pod.memory_limit), pod.memory_limited)),
    ));
    let mut disk = tv(
        "pod.workspace",
        &[("size", human_bytes(pod.workspace).as_str().into())],
    );
    if pod.docker > 0 {
        disk = format!(
            "{disk} · {}",
            tv(
                "pod.docker",
                &[("size", human_bytes(pod.docker).as_str().into())]
            )
        );
    }
    let join = |head: String, rest: Vec<String>| {
        std::iter::once(head)
            .chain(rest)
            .collect::<Vec<_>>()
            .join(" · ")
    };
    vec![
        (t("resources.cpu"), join(format!("{:.0}%", pod.cpu), cpu)),
        (t("resources.memory"), join(human_bytes(pod.memory), memory)),
        (t("pod.disk"), disk),
    ]
}

pub(super) fn limits(pod: &PodResources) -> AnyElement {
    v_flex()
        .gap_0p5()
        .min_w_0()
        .children(limit_lines(pod).into_iter().map(|(k, v)| {
            h_flex()
                .min_w_0()
                .gap_3()
                .text_size(theme::text::CAPTION)
                .child(
                    div()
                        .w(px(56.))
                        .flex_none()
                        .text_color(theme::subtle())
                        .child(k),
                )
                .child(
                    div()
                        .min_w_0()
                        .truncate()
                        .font_family(theme::mono())
                        .font_features(theme::tabular_features())
                        .text_color(theme::secondary())
                        .child(v),
                )
        }))
        .into_any_element()
}

/// card heads a pool agent's Resources view.
pub(super) fn card(pod: &PodResources) -> AnyElement {
    let at = match (pod.pod.is_empty(), pod.node.is_empty()) {
        (true, _) => None,
        (false, true) => Some(pod.pod.clone()),
        (false, false) => Some(tv(
            "pod.on",
            &[
                ("pod", pod.pod.as_str().into()),
                ("node", pod.node.as_str().into()),
            ],
        )),
    };
    v_flex()
        .id("resource-pod")
        .min_w_0()
        .gap_1p5()
        .rounded(theme::radius::XL)
        .border_1()
        .border_color(theme::sky(400).opacity(0.3))
        .bg(theme::sky(400).opacity(0.05))
        .px_3()
        .py_2p5()
        .child(
            h_flex()
                .min_w_0()
                .items_baseline()
                .gap_2()
                .child(
                    div()
                        .text_size(theme::text::UI)
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(theme::title())
                        .child(t("pod.title")),
                )
                .children(at.map(|s| {
                    div()
                        .ml_auto()
                        .min_w_0()
                        .truncate()
                        .font_family(theme::mono())
                        .text_size(theme::text::CAPTION)
                        .text_color(theme::muted())
                        .child(s)
                })),
        )
        .child(limits(pod))
        .child(
            div()
                .text_size(theme::text::CAPTION)
                .text_color(theme::subtle())
                .child(t("pod.note")),
        )
        .into_any_element()
}

/// top is the pod's busiest processes, which can be seen but not stopped.
pub(super) fn top(pod: &PodResources, with_limits: bool) -> AnyElement {
    let biggest = pod.top.iter().map(|p| p.memory).max().unwrap_or(0).max(1);
    v_flex()
        .min_w_0()
        .gap_1()
        .when(with_limits, |el| el.child(limits(pod)))
        .children(pod.top.iter().map(|p| {
            let cmd = if p.command.is_empty() {
                p.name.clone()
            } else {
                p.command.clone()
            };
            v_flex()
                .min_w_0()
                .gap_0p5()
                .px_1()
                .py_0p5()
                .child(
                    h_flex()
                        .min_w_0()
                        .gap_3()
                        .text_size(theme::text::CAPTION)
                        .font_family(theme::mono())
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .truncate()
                                .text_color(theme::secondary())
                                .child(cmd),
                        )
                        .child(
                            div()
                                .flex_none()
                                .font_features(theme::tabular_features())
                                .text_color(theme::muted())
                                .child(format!("{:.0}% · {}", p.cpu, human_bytes(p.memory))),
                        ),
                )
                .child(
                    div()
                        .h(px(2.))
                        .w_full()
                        .rounded_full()
                        .bg(theme::line())
                        .child(
                            div()
                                .h_full()
                                .rounded_full()
                                .bg(theme::sky(400).opacity(0.6))
                                .w(relative(p.memory as f32 / biggest as f32)),
                        ),
                )
        }))
        .child(
            div()
                .px_1()
                .text_size(theme::text::CAPTION)
                .text_color(theme::subtle())
                .child(t("pod.topNote")),
        )
        .into_any_element()
}

#[cfg(test)]
mod tests {
    // Not `super::*`: that brings in gpui's `test` macro, which then expands
    // `#[test]` into itself until the recursion limit.
    use super::cores;

    #[test]
    fn cores_read_like_a_request() {
        assert_eq!(cores(0.1), "0.10");
        assert_eq!(cores(1.5), "1.5");
        assert_eq!(cores(4.), "4");
        assert_eq!(cores(12.3), "12");
    }
}
