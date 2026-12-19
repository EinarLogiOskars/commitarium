//! The bar over an app's own page on Android: native pills laid over the web
//! view, back to Commitarium and to Mayka's chat about the app. The Kotlin
//! side is `AppBarPlugin` in the app's own Android project; a pill sends the
//! page to an address that never loads, taken in `apps::navigating`.

use serde::Serialize;
use std::sync::OnceLock;
use tauri::plugin::{Builder, PluginHandle, TauriPlugin};
use tauri::Wry;

static HANDLE: OnceLock<PluginHandle<Wry>> = OnceLock::new();

pub(crate) fn init() -> TauriPlugin<Wry> {
    Builder::new("app-bar")
        .setup(|_app, api| {
            let handle =
                api.register_android_plugin("com.einarlogi.commitarium", "AppBarPlugin")?;
            let _ = HANDLE.set(handle);
            Ok(())
        })
        .build()
}

#[derive(Serialize)]
struct Show {
    mayka: bool,
    back: &'static str,
    chat: &'static str,
}

/// Shows the bar, with Mayka's pill over one of the user's apps.
pub(crate) fn show(mayka: bool) {
    run(move |handle| {
        let _ = handle.run_mobile_plugin::<serde_json::Value>(
            "show",
            Show {
                mayka,
                back: crate::apps::WAY_BACK,
                chat: crate::apps::TO_MAYKA,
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
