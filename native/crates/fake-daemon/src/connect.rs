//! FAKE_CONNECT: AgentBox Connect (internal/daemon/connect.go), kept in
//! memory, for Settings → Computers and the sidebar's switcher.
//!
//! - `FAKE_CONNECT=linked` (or `1`): this computer is signed in as Ada
//!   Lovelace, its tunnel running, approval required, a phone waiting for
//!   approval and a laptop approved. The account has three other computers:
//!   Studio Mac (online), Attic NUC (online, which asks for approval of this
//!   one the first time it's opened, and lets it in a few seconds later), and
//!   Lab box (offline, last seen two days ago).
//! - `FAKE_CONNECT=signedout`: not signed in, offering AgentBox Connect and
//!   a hub. Signing in shows a code to approve in the browser, and is signed
//!   in eight seconds later, as if approved there.
//!
//! Opening a computer (POST /v1/connect/machines/{id}/open) and then
//! everything under /v1/connect/machines/{id}/api/… is served by this fake as
//! if it were that computer: the same projects (main.rs strips the prefix),
//! with its own Connect status.
//!
//! `FAKE_HUB_LISTEN=127.0.0.1:7790` also serves a hub's own API there, over
//! plain HTTP, for the hub dialogs (any token): two environments, a pairing
//! with the code BCDF-GHJK, and three devices. Point the native app at a
//! session for it with AGENTBOX_NATIVE_HUBS (crates/app/src/hubs.rs).
use std::sync::Mutex;
use std::time::{Duration, Instant};

use agentbox_api::*;
use bytes::Bytes;
use http_body_util::{BodyExt, Full};
use hyper::body::Incoming;
use hyper::{Method, Request, Response, StatusCode};

use crate::{Body, Fake, json, not_found, now};

const DEFAULT: &str = "https://connect.useagentbox.dev";
const HUB: &str = "https://hub.acme.dev";
const THIS: &str = "m-this";

pub fn on() -> bool {
    std::env::var("FAKE_CONNECT").is_ok_and(|v| !v.is_empty() && v != "0")
}

struct State {
    st: ConnectStatus,
    machines: Vec<ConnectMachine>,
    /// linking: when a pending sign-in is approved "in the browser".
    linking: Option<Instant>,
    /// asked: when the Attic NUC first asked this computer to be approved.
    asked: Option<Instant>,
}

static STATE: Mutex<Option<State>> = Mutex::new(None);

/// ago is an RFC 3339 time that many seconds ago (ahead, when negative).
fn ago(secs: i64) -> String {
    let now = std::time::SystemTime::now();
    let at = if secs >= 0 {
        now - Duration::from_secs(secs as u64)
    } else {
        now + Duration::from_secs(secs.unsigned_abs())
    };
    humantime::format_rfc3339_seconds(at).to_string()
}

fn linked() -> ConnectStatus {
    ConnectStatus {
        linked: true,
        service: DEFAULT.into(),
        services: vec![DEFAULT.into(), format!("{HUB}/connect")],
        account: Some(ConnectAccount {
            id: "acct-1".into(),
            email: "ada@example.com".into(),
            name: "Ada Lovelace".into(),
        }),
        machine_id: THIS.into(),
        hostname: "ada-desktop".into(),
        url: "https://m-this.connect.useagentbox.dev".into(),
        tunnel: "running".into(),
        require_approval: true,
        pending: vec![ConnectPending {
            code: "WXYZ-2345".into(),
            name: "Ada's iPhone".into(),
            key: "k-phone".into(),
            expires: ago(-600),
        }],
        approved: vec![ConnectDevice {
            key: "k-laptop".into(),
            name: "Work laptop".into(),
            approved: ago(86400 * 12),
        }],
        ..Default::default()
    }
}

fn signed_out() -> ConnectStatus {
    ConnectStatus {
        service: DEFAULT.into(),
        services: vec![DEFAULT.into(), format!("{HUB}/connect")],
        tunnel: "off".into(),
        ..Default::default()
    }
}

fn machines() -> Vec<ConnectMachine> {
    let m = |id: &str, name: &str, connected: bool, seen: i64| ConnectMachine {
        id: id.into(),
        name: name.into(),
        hostname: format!("{}.local", id.trim_start_matches("m-")),
        url: format!("https://{id}.connect.useagentbox.dev"),
        version: "0.31.0".into(),
        last_seen: ago(seen),
        connected,
        ..Default::default()
    };
    vec![
        m(THIS, "ada-desktop", true, 0),
        m("m-studio", "Studio Mac", true, 0),
        m("m-attic", "Attic NUC", true, 0),
        m("m-lab", "Lab box", false, 2 * 86400 + 3600),
    ]
}

fn with<T>(f: impl FnOnce(&mut State) -> T) -> T {
    let mut kept = STATE.lock().unwrap();
    let st = kept.get_or_insert_with(|| State {
        st: if std::env::var("FAKE_CONNECT").is_ok_and(|v| v == "signedout") {
            signed_out()
        } else {
            linked()
        },
        machines: machines(),
        linking: None,
        asked: None,
    });
    // A sign-in pending long enough was approved in the browser.
    if st
        .linking
        .is_some_and(|at| at.elapsed() > Duration::from_secs(8))
    {
        st.linking = None;
        let service = st.st.service.clone();
        st.st = linked();
        st.st.service = service;
    }
    f(st)
}

/// on_machine strips the prefix a Connect computer's API is served under:
/// the machine and the rest of the path, which this fake answers itself.
pub fn on_machine(path: &str) -> Option<(String, String)> {
    if !on() {
        return None;
    }
    let rest = path.strip_prefix("/v1/connect/machines/")?;
    let (id, rest) = rest.split_once('/')?;
    let rest = rest.strip_prefix("api")?;
    rest.starts_with('/')
        .then(|| (id.to_string(), rest.to_string()))
}

pub async fn route(
    fake: &Fake,
    req: Request<Incoming>,
    machine: Option<&str>,
) -> Result<Response<Body>, Box<Request<Incoming>>> {
    if !on() {
        return Err(Box::new(req));
    }
    let path = req.uri().path().to_string();
    let parts: Vec<&str> = path.trim_matches('/').split('/').collect();
    if !matches!(parts.as_slice(), ["v1", "connect", ..]) {
        return Err(Box::new(req));
    }
    let method = req.method().clone();
    let body: Bytes = req
        .into_body()
        .collect()
        .await
        .map(|b| b.to_bytes())
        .unwrap_or_default();
    let changed = |fake: &Fake| fake.emit(EVENT_CONNECT, &serde_json::json!({}));
    Ok(match (method, parts.as_slice()) {
        // On another computer of the account: its own status, this one in
        // its list rather than itself.
        (Method::GET, ["v1", "connect"]) if machine.is_some() => {
            let id = machine.unwrap_or_default();
            let mut st = linked();
            st.machine_id = id.into();
            st.url = format!("https://{id}.connect.useagentbox.dev");
            st.pending.clear();
            json(StatusCode::OK, &st)
        }
        (Method::GET, ["v1", "connect"]) => json(StatusCode::OK, &with(|s| s.st.clone())),
        (Method::PATCH, ["v1", "connect"]) => {
            let req: UpdateConnectRequest = serde_json::from_slice(&body).unwrap_or_default();
            let st = with(|s| {
                if let Some(on) = req.require_approval {
                    s.st.require_approval = on;
                }
                s.st.clone()
            });
            changed(fake);
            json(StatusCode::OK, &st)
        }
        (Method::DELETE, ["v1", "connect"]) => {
            let st = with(|s| {
                s.st = signed_out();
                s.st.clone()
            });
            changed(fake);
            json(StatusCode::OK, &st)
        }
        (Method::POST, ["v1", "connect", "link"]) => {
            let req: ConnectLinkRequest = serde_json::from_slice(&body).unwrap_or_default();
            if req.service.contains("unreachable") {
                return Ok(json(
                    StatusCode::BAD_GATEWAY,
                    &ApiError {
                        error: format!("{}: no Connect service answers there", req.service),
                        ..Default::default()
                    },
                ));
            }
            let st = with(|s| {
                let service = if req.service.is_empty() {
                    DEFAULT.to_string()
                } else if req.service == DEFAULT || req.service.ends_with("/connect") {
                    req.service.clone()
                } else {
                    format!("{}/connect", req.service.trim_end_matches('/'))
                };
                if !s.st.services.contains(&service) {
                    s.st.services.push(service.clone());
                }
                s.st.service = service.clone();
                s.st.link = Some(ConnectLink {
                    user_code: "KXRT-PLMQ".into(),
                    verification_uri: format!(
                        "{}/device?code=KXRT-PLMQ",
                        service.trim_end_matches("/connect")
                    ),
                    expires: ago(-900),
                    ..Default::default()
                });
                s.linking = Some(Instant::now());
                s.st.clone()
            });
            // Its approval comes in an event, as the daemon's does.
            let events = fake.events.clone();
            tokio::spawn(async move {
                tokio::time::sleep(Duration::from_secs(9)).await;
                let ev = Event {
                    r#type: EVENT_CONNECT.into(),
                    time: now(),
                    data: serde_json::json!({}),
                };
                let _ = events.send(format!(
                    "event: {EVENT_CONNECT}\ndata: {}\n\n",
                    serde_json::to_string(&ev).unwrap()
                ));
            });
            json(StatusCode::OK, &st)
        }
        (Method::DELETE, ["v1", "connect", "link"]) => {
            with(|s| {
                s.st.link = None;
                s.linking = None;
            });
            changed(fake);
            Response::builder()
                .status(StatusCode::NO_CONTENT)
                .body(Full::new(Bytes::new()).boxed())
                .unwrap()
        }
        (Method::POST, ["v1", "connect", "approve"]) => {
            let req: ConnectApproveRequest = serde_json::from_slice(&body).unwrap_or_default();
            let st = with(|s| {
                let at = s.st.pending.iter().position(|p| p.code == req.code)?;
                let p = s.st.pending.remove(at);
                s.st.approved.push(ConnectDevice {
                    key: p.key,
                    name: p.name,
                    approved: now(),
                });
                Some(s.st.clone())
            });
            changed(fake);
            match st {
                Some(st) => json(StatusCode::OK, &st),
                None => json(
                    StatusCode::NOT_FOUND,
                    &ApiError {
                        error: format!("no device is waiting with the code {}", req.code),
                        ..Default::default()
                    },
                ),
            }
        }
        (Method::DELETE, ["v1", "connect", "devices", key]) => {
            with(|s| s.st.approved.retain(|d| d.key != *key));
            changed(fake);
            Response::builder()
                .status(StatusCode::NO_CONTENT)
                .body(Full::new(Bytes::new()).boxed())
                .unwrap()
        }
        (Method::GET, ["v1", "connect", "machines"]) => {
            let list = with(|s| {
                if !s.st.linked {
                    return Vec::new();
                }
                let waiting = s
                    .asked
                    .is_some_and(|at| at.elapsed() < Duration::from_secs(10));
                s.machines
                    .iter()
                    .cloned()
                    .map(|mut m| {
                        if m.id == "m-attic" && waiting {
                            m.approval_code = "QRST-7788".into();
                        }
                        m
                    })
                    .collect()
            });
            json(
                StatusCode::OK,
                &ConnectMachines {
                    machines: list,
                    ..Default::default()
                },
            )
        }
        (Method::POST, ["v1", "connect", "machines", id, "open"]) => {
            let found = with(|s| {
                let m = s.machines.iter().find(|m| m.id == *id)?.clone();
                // The Attic NUC asks for this computer to be approved there,
                // and lets it in ten seconds after it first asked.
                let code = if m.id == "m-attic" {
                    let at = *s.asked.get_or_insert_with(Instant::now);
                    if at.elapsed() < Duration::from_secs(10) {
                        "QRST-7788".to_string()
                    } else {
                        String::new()
                    }
                } else {
                    String::new()
                };
                Some((m, code))
            });
            match found {
                None => not_found(&path),
                Some((m, _)) if !m.connected => json(
                    StatusCode::BAD_GATEWAY,
                    &ApiError {
                        error: format!("{} isn't connected to AgentBox Connect", m.name),
                        ..Default::default()
                    },
                ),
                Some((_, code)) if !code.is_empty() => json(
                    StatusCode::OK,
                    &ConnectOpen {
                        approval_code: code,
                        ..Default::default()
                    },
                ),
                Some((m, _)) => json(
                    StatusCode::OK,
                    &ConnectOpen {
                        url: m.url,
                        token: "fake-session".into(),
                        ..Default::default()
                    },
                ),
            }
        }
        _ => not_found(&path),
    })
}

// --- A hub's own API (FAKE_HUB_LISTEN) ---

static DEVICES: Mutex<Option<Vec<HubDevice>>> = Mutex::new(None);

fn devices<T>(f: impl FnOnce(&mut Vec<HubDevice>) -> T) -> T {
    let mut kept = DEVICES.lock().unwrap();
    let list = kept.get_or_insert_with(|| {
        let d = |id: &str, label: &str, made: i64, seen: Option<i64>, current: bool| HubDevice {
            id: id.into(),
            label: label.into(),
            created_at: ago(made),
            last_seen_at: seen.map(ago).unwrap_or_default(),
            current,
        };
        vec![
            d(
                "d1",
                "AgentBox app on ada-desktop",
                86400 * 30,
                Some(30),
                true,
            ),
            d("d2", "Ada's iPhone", 86400 * 9, Some(3 * 3600), false),
            d("d3", "AgentBox app on old-laptop", 86400 * 90, None, false),
        ]
    });
    f(list)
}

fn pairing() -> HubPairingInfo {
    HubPairingInfo {
        code: "BCDF-GHJK".into(),
        kind: "device".into(),
        label: "AgentBox app on studio-mac".into(),
        hostname: "studio-mac".into(),
        version: "0.31.0".into(),
        address: "203.0.113.24".into(),
        created_at: ago(40),
        expires_at: ago(-560),
        ..Default::default()
    }
}

async fn hub(req: Request<Incoming>) -> Result<Response<Body>, std::convert::Infallible> {
    let path = req.uri().path().to_string();
    let parts: Vec<&str> = path.trim_matches('/').split('/').collect();
    let method = req.method().clone();
    if std::env::var_os("FAKE_LOG").is_some() {
        eprintln!("hub: {method} {path}");
    }
    let refuse =
        |status: StatusCode, error: &str| json(status, &serde_json::json!({ "error": error }));
    if !req.headers().contains_key("authorization") {
        return Ok(refuse(StatusCode::UNAUTHORIZED, "sign in first"));
    }
    let same = |code: &str| code.replace('-', "").eq_ignore_ascii_case("BCDFGHJK");
    Ok(match (method, parts.as_slice()) {
        (Method::GET, ["v1", "environments"]) => json(
            StatusCode::OK,
            &vec![
                HubEnvironment {
                    id: "env-ci".into(),
                    name: "CI runner".into(),
                    online: true,
                    hostname: "ci-01".into(),
                    transport: "tunnel".into(),
                    ..Default::default()
                },
                HubEnvironment {
                    id: "env-server".into(),
                    name: "AgentBox server".into(),
                    online: true,
                    ..Default::default()
                },
            ],
        ),
        (Method::GET, ["v1", "pairings", code]) if same(code) => json(StatusCode::OK, &pairing()),
        (Method::GET, ["v1", "pairings", _]) => refuse(
            StatusCode::NOT_FOUND,
            "No device is asking with that code. Check it, or ask again.",
        ),
        (Method::POST, ["v1", "pairings", code, _]) if same(code) => {
            json(StatusCode::OK, &pairing())
        }
        (Method::GET, ["v1", "devices"]) => json(StatusCode::OK, &devices(|d| d.clone())),
        (Method::DELETE, ["v1", "devices", id]) => {
            devices(|d| d.retain(|x| x.id != *id));
            Response::builder()
                .status(StatusCode::NO_CONTENT)
                .body(Full::new(Bytes::new()).boxed())
                .unwrap()
        }
        (Method::POST, ["v1", "auth", "logout"]) => json(StatusCode::OK, &serde_json::json!({})),
        _ => refuse(StatusCode::NOT_FOUND, "not in the fake hub"),
    })
}

/// serve_hub serves the hub's API at FAKE_HUB_LISTEN, when it's set.
pub async fn serve_hub() {
    let Ok(addr) = std::env::var("FAKE_HUB_LISTEN") else {
        return;
    };
    let ln = match tokio::net::TcpListener::bind(&addr).await {
        Ok(l) => l,
        Err(e) => {
            eprintln!("fake-daemon: hub on {addr}: {e}");
            return;
        }
    };
    eprintln!("fake-daemon: a hub at http://{addr}");
    loop {
        let Ok((conn, _)) = ln.accept().await else {
            continue;
        };
        tokio::spawn(async move {
            let _ = hyper::server::conn::http1::Builder::new()
                .serve_connection(
                    hyper_util::rt::TokioIo::new(conn),
                    hyper::service::service_fn(hub),
                )
                .await;
        });
    }
}
