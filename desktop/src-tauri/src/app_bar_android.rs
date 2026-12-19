//! The bar over an app's own page on Android: native pills laid over the web
//! view, back to Commitarium and to Mayka's chat about the app. The Kotlin
//! side is `AppBarPlugin` in the app's own Android project; a tap on a pill
//! comes back here over a channel, past the page, which cannot stop it.

use serde::{Deserialize, Serialize};
use std::sync::OnceLock;
use tauri::ipc::{Channel, InvokeResponseBody};
use tauri::plugin::{Builder, PluginHandle, TauriPlugin};
use tauri::{AppHandle, Wry};

static HANDLE: OnceLock<PluginHandle<Wry>> = OnceLock::new();
static APP: OnceLock<AppHandle> = OnceLock::new();

pub(crate) fn init() -> TauriPlugin<Wry> {
    Builder::new("app-bar")
        .setup(|app, api| {
            let handle =
                api.register_android_plugin("com.einarlogi.commitarium", "AppBarPlugin")?;
            let _ = HANDLE.set(handle);
            let _ = APP.set(app.clone());
            Ok(())
        })
        .build()
}

#[derive(Serialize)]
struct Show {
    mayka: bool,
    taps: Channel,
}

#[derive(Deserialize)]
struct Tap {
    pill: String,
}

/// A tap on a pill. It arrives on Android's own thread, where the window
/// cannot be asked to go anywhere: the way out is taken on another.
fn tapped(body: InvokeResponseBody) -> tauri::Result<()> {
    let (Ok(tap), Some(app)) = (body.deserialize::<Tap>(), APP.get()) else {
        return Ok(());
    };
    tauri::async_runtime::spawn(async move {
        let _ = match tap.pill.as_str() {
            "mayka" => crate::apps::open_mayka_from_app(app),
            _ => crate::apps::return_from_app(app),
        };
    });
    Ok(())
}

/// One channel for every bar: Tauri keeps each channel made for a plugin.
fn taps() -> Channel {
    static TAPS: OnceLock<Channel> = OnceLock::new();
    TAPS.get_or_init(|| Channel::new(tapped)).clone()
}

/// Shows the bar, with Mayka's pill over one of the user's apps.
pub(crate) fn show(mayka: bool) {
    run(move |handle| {
        let _ = handle.run_mobile_plugin::<serde_json::Value>(
            "show",
            Show {
                mayka,
                taps: taps(),
            },
        );
    });
}

pub(crate) fn hide() {
    run(|handle| {
        let _ = handle.run_mobile_plugin::<serde_json::Value>("hide", ());
    });
}

/// A page's load is reported on Android's own thread, where the plugin's
/// answer would arrive too: the call waits for it on another thread. One
/// thread takes them in turn, so the bar ends as the last page left it.
fn run(call: impl FnOnce(&'static PluginHandle<Wry>) + Send + 'static) {
    type Call = Box<dyn FnOnce(&'static PluginHandle<Wry>) + Send>;
    static CALLS: OnceLock<std::sync::mpsc::Sender<Call>> = OnceLock::new();
    let calls = CALLS.get_or_init(|| {
        let (sender, receiver) = std::sync::mpsc::channel::<Call>();
        std::thread::spawn(move || {
            for call in receiver {
                if let Some(handle) = HANDLE.get() {
                    call(handle);
                }
            }
        });
        sender
    });
    let _ = calls.send(Box::new(call));
}
