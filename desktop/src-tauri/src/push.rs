//! Push notifications on a phone (PUSH_PLAN.md): the phone asks its system
//! for a push token and leaves it with the server it shows, and a tap on a
//! notification tells the page where to go.

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Mutex;

use serde::Serialize;
use tauri::{AppHandle, Emitter};

/// Where a tapped notification leads.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct Tap {
    pub project_id: String,
    pub feature_id: String,
}

/// A tap the page has not taken yet: the one that opened the app, before
/// the page was there to hear of it.
static TAP: Mutex<Option<Tap>> = Mutex::new(None);

/// Whether the server shown holds this phone's token, so it does the
/// notifying and the app makes none of its own.
static REGISTERED: AtomicBool = AtomicBool::new(false);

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
        let body = serde_json::json!({ "platform": platform, "token": token, "sandbox": sandbox });
        match crate::remote::push_token(&app, Some(body)).await {
            Ok(()) => registered(&app, true),
            Err(error) => eprintln!("[push] the server did not take the token: {error}"),
        }
    });
}

fn registered(app: &AppHandle, now: bool) {
    REGISTERED.store(now, Ordering::Relaxed);
    let _ = app.emit(CHANGED, now);
}

/// Asks the system for a push token; the server has it a moment later.
/// Refused where there is no push: a computer notifies by itself.
#[tauri::command]
pub fn push_register(app: AppHandle) -> Result<(), String> {
    #[cfg(target_os = "ios")]
    return crate::push_ios::register(&app);
    #[cfg(not(target_os = "ios"))]
    {
        let _ = app;
        Err("push notifications are not available here".into())
    }
}

/// Takes this phone's token back from the server shown.
#[tauri::command]
pub async fn push_unregister(app: AppHandle) -> Result<(), String> {
    if !REGISTERED.load(Ordering::Relaxed) {
        return Ok(());
    }
    crate::remote::push_token(&app, None).await?;
    registered(&app, false);
    Ok(())
}

#[tauri::command]
pub fn push_registered() -> bool {
    REGISTERED.load(Ordering::Relaxed)
}

/// The tap waiting to be followed, once.
#[tauri::command]
pub fn push_take_tap() -> Option<Tap> {
    TAP.lock().unwrap_or_else(|held| held.into_inner()).take()
}
