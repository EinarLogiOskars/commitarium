//! Push notifications on a phone (PUSH_PLAN.md): the phone asks its system
//! for a push token and leaves it with the server it shows, and a tap on a
//! notification tells the page where to go.

use std::sync::Mutex;

use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Emitter};

/// Where a tapped notification leads.
#[derive(Clone, Debug, Default, Deserialize, PartialEq, Serialize)]
pub struct Tap {
    /// The server that sent it, by fingerprint; the one shown may be another.
    #[serde(default)]
    pub server: String,
    #[serde(default)]
    pub project_id: String,
    #[serde(default)]
    pub feature_id: String,
    /// The chat the work came from: where it is, and which one there, empty
    /// for the most recently used.
    #[serde(default)]
    pub chat_scope: String,
    #[serde(default)]
    pub chat_id: String,
    /// The notification's Call Mayka button was pressed: the chat opens on a
    /// call (src/voice).
    #[serde(default)]
    pub call: bool,
}

/// What the page says is on screen: work orders by id, chats as
/// `scope/chat`. A push about one of them is not shown.
static ON_SCREEN: Mutex<Vec<String>> = Mutex::new(Vec::new());

/// Whether what a push is about is on screen already.
#[cfg_attr(not(target_os = "ios"), allow(dead_code))]
pub(crate) fn on_screen(tap: &Tap) -> bool {
    let shown = ON_SCREEN.lock().unwrap_or_else(|held| held.into_inner());
    shown.iter().any(|shown| {
        *shown == tap.feature_id
            || (!tap.chat_id.is_empty() && *shown == format!("{}/{}", tap.chat_scope, tap.chat_id))
    })
}

/// The page says what is on screen, and nothing when it is hidden.
#[tauri::command]
pub async fn push_on_screen(shown: Vec<String>) -> Result<(), String> {
    if shown.len() > 16 || shown.iter().any(|shown| shown.len() > 256) {
        return Err("too much is on screen".into());
    }
    #[cfg(target_os = "android")]
    crate::push_android::on_screen(shown.clone()).await;
    *ON_SCREEN.lock().unwrap_or_else(|held| held.into_inner()) = shown;
    Ok(())
}

/// The tap waiting to be followed, left where it is: the page looks before
/// it switches to the tap's server, and takes it once it is there.
#[tauri::command]
pub fn push_peek_tap() -> Option<Tap> {
    TAP.lock().unwrap_or_else(|held| held.into_inner()).clone()
}

/// A tap the page has not taken yet: the one that opened the app, before
/// the page was there to hear of it.
static TAP: Mutex<Option<Tap>> = Mutex::new(None);

/// The server that took this phone's token, by fingerprint: it does the
/// notifying, and while it is the one shown the app makes none of its own.
static REGISTERED: Mutex<Option<String>> = Mutex::new(None);

#[cfg_attr(not(mobile), allow(dead_code))]
const TAPPED: &str = "push-tap";
const CHANGED: &str = "push-registered";

/// A notification was tapped.
#[cfg_attr(not(mobile), allow(dead_code))]
pub(crate) fn tapped(app: &AppHandle, tap: Tap) {
    if tap.project_id.is_empty() {
        return;
    }
    *TAP.lock().unwrap_or_else(|held| held.into_inner()) = Some(tap);
    let _ = app.emit(TAPPED, ());
}

/// The system gave this phone a token: leave it with the server shown.
#[cfg_attr(not(mobile), allow(dead_code))]
pub(crate) fn token(app: &AppHandle, platform: &'static str, token: String, sandbox: bool) {
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        let body = serde_json::json!({
            "platform": platform,
            "token": token,
            "sandbox": sandbox,
            "kinds": crate::desktop_services::wanted_kinds(&app),
        });
        match crate::remote::push_token(&app, Some(body)).await {
            Ok(server) => registered(&app, Some(server)),
            // A server without push, or one not reached: the app goes on
            // notifying by itself.
            Err(error) => {
                eprintln!("[push] the server did not take the token: {error}");
                registered(&app, None);
            }
        }
    });
}

fn registered(app: &AppHandle, server: Option<String>) {
    *REGISTERED.lock().unwrap_or_else(|held| held.into_inner()) = server;
    let _ = app.emit(CHANGED, shown_is_registered(app));
}

fn shown_is_registered(app: &AppHandle) -> bool {
    let registered = REGISTERED
        .lock()
        .unwrap_or_else(|held| held.into_inner())
        .clone();
    registered.is_some()
        && registered
            == crate::remote::active_host(app)
                .ok()
                .flatten()
                .map(|host| host.fingerprint)
}

/// Asks the system for a push token; the server has it a moment later.
/// Refused where there is no push: a computer notifies by itself, and so
/// does an Android build that names no Firebase project.
#[tauri::command]
pub async fn push_register(app: AppHandle) -> Result<(), String> {
    #[cfg(target_os = "ios")]
    {
        crate::push_ios::register(&app)
    }
    #[cfg(target_os = "android")]
    {
        let _ = app;
        crate::push_android::register().await
    }
    #[cfg(desktop)]
    {
        let _ = app;
        Err("push notifications are not available here".into())
    }
}

/// Takes this phone's token back from the server shown. Asked whenever
/// notifications are off, since the server may hold one from an earlier run.
#[tauri::command]
pub async fn push_unregister(app: AppHandle) -> Result<(), String> {
    #[cfg(target_os = "android")]
    crate::push_android::stop();
    crate::remote::push_token(&app, None).await?;
    registered(&app, None);
    Ok(())
}

#[tauri::command]
pub fn push_registered(app: AppHandle) -> bool {
    shown_is_registered(&app)
}

/// The tap waiting to be followed, once.
#[tauri::command]
pub fn push_take_tap() -> Option<Tap> {
    TAP.lock().unwrap_or_else(|held| held.into_inner()).take()
}
