//! A call with Mayka in a small window of its own, on a computer, so the
//! app stays free while the call goes on. The call itself stays in the main
//! window (src/voice/useCall.ts); this window only shows it, told what to
//! show by events (src/voice/ownWindow.ts), and asks nothing of Commitarium.

use tauri::AppHandle;
#[cfg(desktop)]
use tauri::{Emitter, Manager, WebviewUrl, WebviewWindowBuilder, WindowEvent};

/// The window's label, which its capability names (capabilities/call.json).
#[cfg(desktop)]
const LABEL: &str = "call";

/// Opens the call's window, or brings it forward. Async, because building a
/// window in a synchronous command deadlocks on Windows (apps.rs).
#[tauri::command]
pub async fn call_window_open(app: AppHandle) -> Result<(), String> {
    #[cfg(desktop)]
    {
        if let Some(window) = app.get_webview_window(LABEL) {
            let _ = window.unminimize();
            return window.set_focus().map_err(|e| e.to_string());
        }
        let window = WebviewWindowBuilder::new(&app, LABEL, WebviewUrl::App("index.html".into()))
            .title("Call with Mayka")
            .inner_size(300.0, 400.0)
            .min_inner_size(220.0, 300.0)
            .always_on_top(true)
            .maximizable(false)
            // The page shows the call and nothing else (main.tsx).
            .initialization_script("window.__COMMITARIUM_CALL__ = true;")
            .build()
            .map_err(|e| e.to_string())?;
        // Closed by its own button: the call goes on, back in the app.
        window.on_window_event({
            let app = app.clone();
            move |event| {
                if matches!(event, WindowEvent::Destroyed) {
                    let _ = app.emit_to("main", "call-window", "closed");
                }
            }
        });
        Ok(())
    }
    #[cfg(not(desktop))]
    {
        let _ = app;
        Err("a call has no window of its own here".into())
    }
}

/// Closes the call's window, when the call ends or goes back into the app.
#[tauri::command]
pub fn call_window_close(app: AppHandle) {
    #[cfg(desktop)]
    if let Some(window) = app.get_webview_window(LABEL) {
        let _ = window.close();
    }
    #[cfg(not(desktop))]
    let _ = app;
}
