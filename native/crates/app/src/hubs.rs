//! The hubs this app is signed in to, and what it asks them directly
//! (desktop/src/main/index.ts's hubs:* handlers): their environments, a
//! pairing to approve or deny, and their devices.
//!
//! Signing in to a hub from the app is gone in the desktop app too: a hub
//! signs computers in as AgentBox Connect does (Settings → Computers →
//! Your AgentBox Connect account, through the daemon). Sessions made before
//! that are kept in the desktop app's hubs.json, and stay usable until
//! they're signed out; this app reads the ones kept as plain text there
//! (Electron's safeStorage encrypts the rest with a key only it can ask the
//! OS keyring for), and its own copy beside its preferences
//! (AGENTBOX_NATIVE_HUBS overrides where), which signing out writes.
use std::path::PathBuf;

use serde::{Deserialize, Serialize};
use serde_json::Value;

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub(crate) struct SavedHub {
    pub url: String,
    pub email: String,
    pub token: String,
}

#[derive(Deserialize)]
struct StoredHub {
    url: String,
    #[serde(default)]
    email: String,
    token: String,
    #[serde(default)]
    encrypted: bool,
}

fn config_dirs() -> Vec<PathBuf> {
    let base = if cfg!(windows) {
        std::env::var_os("APPDATA").map(PathBuf::from)
    } else if cfg!(target_os = "macos") {
        std::env::var_os("HOME").map(|h| PathBuf::from(h).join("Library/Application Support"))
    } else {
        std::env::var_os("XDG_CONFIG_HOME")
            .map(PathBuf::from)
            .or_else(|| std::env::var_os("HOME").map(|h| PathBuf::from(h).join(".config")))
    };
    base.into_iter().collect()
}

/// own is this app's file.
fn own() -> Option<PathBuf> {
    if let Some(p) = std::env::var_os("AGENTBOX_NATIVE_HUBS") {
        return Some(p.into());
    }
    let dir = config_dirs().into_iter().next()?;
    let name = if cfg!(any(windows, target_os = "macos")) {
        "AgentBox"
    } else {
        "agentbox"
    };
    Some(dir.join(name).join("native-hubs.json"))
}

/// electron is the desktop app's: its userData, named after the packaged
/// app's productName, or the package's name when it runs unpacked.
fn electron() -> Vec<PathBuf> {
    if std::env::var_os("AGENTBOX_NATIVE_HUBS").is_some() {
        return Vec::new();
    }
    config_dirs()
        .into_iter()
        .flat_map(|d| {
            [
                d.join("AgentBox/hubs.json"),
                d.join("agentbox-desktop/hubs.json"),
            ]
        })
        .collect()
}

fn read(path: &PathBuf) -> Vec<SavedHub> {
    let Ok(bytes) = std::fs::read(path) else {
        return Vec::new();
    };
    serde_json::from_slice::<Vec<StoredHub>>(&bytes)
        .unwrap_or_default()
        .into_iter()
        .filter(|h| !h.encrypted && !h.token.is_empty())
        .map(|h| SavedHub {
            url: h.url.trim_end_matches('/').to_string(),
            email: h.email,
            token: h.token,
        })
        .collect()
}

/// signed_out are the hubs signed out of here, which the desktop app's file
/// may still list: kept in this app's file as an empty token.
fn signed_out() -> Vec<String> {
    own()
        .and_then(|p| std::fs::read(p).ok())
        .and_then(|b| serde_json::from_slice::<Vec<StoredHub>>(&b).ok())
        .unwrap_or_default()
        .into_iter()
        .filter(|h| h.token.is_empty())
        .map(|h| h.url)
        .collect()
}

/// saved is every hub session this app can use, its own first, each hub once.
pub(crate) fn saved() -> Vec<SavedHub> {
    let gone = signed_out();
    let mut out: Vec<SavedHub> = Vec::new();
    for path in own().into_iter().chain(electron()) {
        for h in read(&path) {
            if !gone.contains(&h.url) && !out.iter().any(|o| o.url == h.url) {
                out.push(h);
            }
        }
    }
    out
}

fn session(url: &str) -> Result<SavedHub, String> {
    saved()
        .into_iter()
        .find(|h| h.url == url)
        .ok_or_else(|| agentbox_i18n::tv("web.main.notSignedIn", &[("url", url.into())]))
}

/// call is main/index.ts's hubCall: a JSON request with the session's
/// token, whose refusal is the hub's {"error": …}.
fn call(hub: &str, method: &str, path: &str, token: &str) -> Result<Value, String> {
    let agent = crate::update::agent();
    let url = format!("{hub}{path}");
    let auth = format!("Bearer {token}");
    let res = match method {
        "POST" => agent
            .post(&url)
            .header("Authorization", &auth)
            .config()
            .http_status_as_error(false)
            .build()
            .send_empty(),
        "DELETE" => agent
            .delete(&url)
            .header("Authorization", &auth)
            .config()
            .http_status_as_error(false)
            .build()
            .call(),
        _ => agent
            .get(&url)
            .header("Authorization", &auth)
            .config()
            .http_status_as_error(false)
            .build()
            .call(),
    };
    let mut res = res.map_err(|e| e.to_string())?;
    let status = res.status();
    let text = res.body_mut().read_to_string().unwrap_or_default();
    if !status.is_success() {
        let msg = serde_json::from_str::<Value>(&text)
            .ok()
            .and_then(|v| v.get("error").and_then(Value::as_str).map(str::to_string))
            .unwrap_or_else(|| {
                if text.trim().is_empty() {
                    format!("HTTP {}", status.as_u16())
                } else {
                    text.trim().to_string()
                }
            });
        return Err(msg);
    }
    if text.trim().is_empty() {
        return Ok(Value::Null);
    }
    serde_json::from_str(&text).map_err(|e| e.to_string())
}

fn typed<T: serde::de::DeserializeOwned>(v: Value) -> Result<T, String> {
    serde_json::from_value(v).map_err(|e| e.to_string())
}

pub(crate) fn environments(hub: &str) -> Result<Vec<agentbox_api::HubEnvironment>, String> {
    let s = session(hub)?;
    typed(call(hub, "GET", "/v1/environments", &s.token)?)
}

pub(crate) fn pairing(hub: &str, code: &str) -> Result<agentbox_api::HubPairingInfo, String> {
    let s = session(hub)?;
    typed(call(
        hub,
        "GET",
        &format!("/v1/pairings/{}", enc(code)),
        &s.token,
    )?)
}

pub(crate) fn decide(
    hub: &str,
    code: &str,
    approve: bool,
) -> Result<agentbox_api::HubPairingInfo, String> {
    let s = session(hub)?;
    let what = if approve { "approve" } else { "deny" };
    typed(call(
        hub,
        "POST",
        &format!("/v1/pairings/{}/{what}", enc(code)),
        &s.token,
    )?)
}

pub(crate) fn devices(hub: &str) -> Result<Vec<agentbox_api::HubDevice>, String> {
    let s = session(hub)?;
    typed(call(hub, "GET", "/v1/devices", &s.token)?)
}

pub(crate) fn revoke(hub: &str, id: &str) -> Result<(), String> {
    let s = session(hub)?;
    call(hub, "DELETE", &format!("/v1/devices/{}", enc(id)), &s.token).map(|_| ())
}

/// sign_out ends the session on the hub (whatever it answers) and forgets
/// it here, for good: the desktop app's file isn't this app's to rewrite.
pub(crate) fn sign_out(hub: &str) -> Result<(), String> {
    if let Ok(s) = session(hub) {
        let _ = call(hub, "POST", "/v1/auth/logout", &s.token);
    }
    let path = own().ok_or("no config folder")?;
    let mut kept: Vec<Value> = std::fs::read(&path)
        .ok()
        .and_then(|b| serde_json::from_slice(&b).ok())
        .unwrap_or_default();
    kept.retain(|h| h.get("url").and_then(Value::as_str) != Some(hub));
    kept.push(serde_json::json!({ "url": hub, "email": "", "token": "", "encrypted": false }));
    if let Some(dir) = path.parent() {
        std::fs::create_dir_all(dir).map_err(|e| e.to_string())?;
    }
    std::fs::write(&path, serde_json::to_vec_pretty(&kept).unwrap_or_default())
        .map_err(|e| e.to_string())
}

fn enc(s: &str) -> String {
    s.bytes()
        .map(|b| {
            if b.is_ascii_alphanumeric() || b"-_.~".contains(&b) {
                (b as char).to_string()
            } else {
                format!("%{b:02X}")
            }
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn plain_sessions_are_read_and_encrypted_ones_and_signed_out_ones_are_not() {
        let dir = std::env::temp_dir().join(format!("hubs-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let file = dir.join("native-hubs.json");
        std::fs::write(
            &file,
            r#"[{"url":"https://a.example/","email":"a@x","token":"ta","encrypted":false},
                {"url":"https://b.example","email":"b@x","token":"AAAA","encrypted":true}]"#,
        )
        .unwrap();
        // SAFETY: tests in this binary don't read this variable elsewhere.
        unsafe { std::env::set_var("AGENTBOX_NATIVE_HUBS", &file) };
        let got = saved();
        assert_eq!(got.len(), 1);
        assert_eq!(got[0].url, "https://a.example");
        assert_eq!(enc("BCDF GHJK"), "BCDF%20GHJK");
        sign_out("https://a.example").unwrap();
        assert!(saved().iter().all(|h| h.url != "https://a.example"));
        unsafe { std::env::remove_var("AGENTBOX_NATIVE_HUBS") };
    }
}
