//! Push notifications on Android (PUSH_PLAN.md, P4), with Firebase Cloud
//! Messaging. The Kotlin side is `PushPlugin` in the app's own Android
//! project, with `PushService` beside it: it asks Firebase for the phone's
//! token and tells of a new token and of a tapped notification over one
//! channel, heard here.
//!
//! A build with no Firebase project named (gen/android/firebase.properties)
//! has no push: registering is refused and the app notifies by itself.

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::OnceLock;

use serde::{Deserialize, Serialize};
use tauri::ipc::{Channel, InvokeResponseBody};
use tauri::plugin::{Builder, PluginHandle, TauriPlugin};
use tauri::{AppHandle, Wry};

static HANDLE: OnceLock<PluginHandle<Wry>> = OnceLock::new();
static APP: OnceLock<AppHandle> = OnceLock::new();

/// Whether the user has notifications on: a token Firebase renews by itself
/// goes to the server only then.
static WANTED: AtomicBool = AtomicBool::new(false);

#[derive(Serialize)]
struct Start {
    events: Channel,
}

#[derive(Deserialize)]
struct Event {
    token: Option<String>,
    tap: Option<crate::push::Tap>,
}

pub(crate) fn init() -> TauriPlugin<Wry> {
    Builder::new("push")
        .setup(|app, api| {
            let handle = api.register_android_plugin("com.einarlogi.commitarium", "PushPlugin")?;
            let _ = APP.set(app.clone());
            let _ = HANDLE.set(handle);
            // The plugin answers on Android's own thread, which this may
            // be: the call waits on another. The tap that opened the app
            // is told as soon as the plugin has the channel.
            std::thread::spawn(|| {
                if let Some(handle) = HANDLE.get() {
                    let _ = handle.run_mobile_plugin::<serde_json::Value>(
                        "start",
                        Start {
                            events: Channel::new(heard),
                        },
                    );
                }
            });
            Ok(())
        })
        .build()
}

/// The plugin tells of a token or a tap, on Android's own thread: what
/// follows is done on another.
fn heard(body: InvokeResponseBody) -> tauri::Result<()> {
    let (Ok(event), Some(app)) = (body.deserialize::<Event>(), APP.get()) else {
        return Ok(());
    };
    tauri::async_runtime::spawn(async move {
        if let Some(tap) = event.tap {
            crate::push::tapped(app, tap);
        }
        if let Some(token) = event.token {
            if WANTED.load(Ordering::Relaxed) {
                crate::push::token(app, "fcm", token, false);
            }
        }
    });
    Ok(())
}

/// Asks Firebase for this phone's token; it is heard a moment later.
pub(crate) async fn register() -> Result<(), String> {
    let handle = HANDLE
        .get()
        .ok_or_else(|| "push notifications are not ready yet".to_string())?;
    WANTED.store(true, Ordering::Relaxed);
    let asked = tauri::async_runtime::spawn_blocking(move || {
        handle
            .run_mobile_plugin::<serde_json::Value>("register", ())
            .map(|_| ())
            .map_err(|e| e.to_string())
    })
    .await
    .map_err(|e| e.to_string())
    .and_then(|asked| asked);
    if asked.is_err() {
        WANTED.store(false, Ordering::Relaxed);
    }
    asked
}

/// Notifications are off: a renewed token stays on the phone.
pub(crate) fn stop() {
    WANTED.store(false, Ordering::Relaxed);
}

#[derive(Serialize)]
struct Shown {
    shown: Vec<String>,
}

/// Tells the plugin what is on screen: it shows no push about that while
/// the app is in front.
pub(crate) async fn on_screen(shown: Vec<String>) {
    let Some(handle) = HANDLE.get() else {
        return;
    };
    let _ = tauri::async_runtime::spawn_blocking(move || {
        let _ = handle.run_mobile_plugin::<serde_json::Value>("screen", Shown { shown });
    })
    .await;
}
