//! The bar over an app's own page on Android: native pills laid over the web
//! view, back to Commitarium and to Mayka's chat about the app. The Kotlin
//! side is `AppBarPlugin` in the app's own Android project; a tap on a pill
//! comes back here over a channel, past the page, which cannot stop it.
//!
//! The same plugin holds the layer an app at its own address runs in, as
//! app_layer_ios.rs describes for the iPhone: a web view of its own over
//! Commitarium's, which slides in over it for Mayka's chat about the app.

use serde::{Deserialize, Serialize};
use std::sync::{Mutex, OnceLock};
use tauri::ipc::{Channel, InvokeResponseBody};
use tauri::plugin::{Builder, PluginHandle, TauriPlugin};
use tauri::{AppHandle, Url, Wry};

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
            // The phone's back, with Mayka's chat over the app.
            "chat-back" => crate::apps::close_app_chat(app),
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

/// The project whose app the layer shows.
static SHOWS: Mutex<Option<String>> = Mutex::new(None);

/// How long Commitarium's web view takes to slide over the app or away,
/// as `AppBarPlugin` has it.
pub(crate) const SLIDE: f64 = 0.32;

#[derive(Serialize)]
struct Open {
    url: String,
    taps: Channel,
}

/// The project whose app is open in the layer, if one is.
pub(crate) fn shows() -> Option<String> {
    SHOWS.lock().ok().and_then(|shows| shows.clone())
}

/// Opens an app at its own address in the layer, over Commitarium.
pub(crate) fn open(_app: &AppHandle, address: &Url, project_id: &str) -> Result<(), String> {
    if let Ok(mut shows) = SHOWS.lock() {
        *shows = Some(project_id.to_string());
    }
    let url = address.to_string();
    run(move |handle| {
        let _ =
            handle.run_mobile_plugin::<serde_json::Value>("openLayer", Open { url, taps: taps() });
    });
    Ok(())
}

/// Takes the layer away: Commitarium is under it, where the user left it.
pub(crate) fn close(_app: &AppHandle) {
    if let Ok(mut shows) = SHOWS.lock() {
        *shows = None;
    }
    layer("closeLayer");
}

/// Slides Commitarium's web view in over the app: it shows Mayka's chat.
pub(crate) fn slide_in(_app: &AppHandle) {
    layer("slideIn");
}

/// Slides it away again; the app is under it as the user left it.
pub(crate) fn slide_out(_app: &AppHandle) {
    layer("slideOut");
}

#[derive(Deserialize)]
struct Snapshot {
    path: String,
}

/// The app's page as it is drawn, as a PNG. The plugin writes it to a file
/// of the app's own, read and removed here: a picture is too large to pass
/// as JSON.
pub(crate) fn snapshot(
    _app: &AppHandle,
    sender: tokio::sync::oneshot::Sender<Result<Vec<u8>, String>>,
) {
    run(move |handle| {
        let png = handle
            .run_mobile_plugin::<Snapshot>("snapshot", ())
            .map_err(|_| "the app could not be captured".to_string())
            .and_then(|shot| {
                let png = std::fs::read(&shot.path).map_err(|e| e.to_string());
                let _ = std::fs::remove_file(&shot.path);
                png
            });
        let _ = sender.send(png);
    });
}

fn layer(command: &'static str) {
    run(move |handle| {
        let _ = handle.run_mobile_plugin::<serde_json::Value>(command, ());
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
