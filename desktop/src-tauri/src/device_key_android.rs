//! The device key on Android (MOBILE_APP_PLAN.md, M7). Android has no keychain
//! the `keyring` crate can use, so the key file in app data is encrypted with
//! an Android Keystore key that never leaves the phone's secure hardware. The
//! Kotlin side is `DeviceKeyPlugin` in the app's own Android project.

use serde::{Deserialize, Serialize};
use std::sync::OnceLock;
use tauri::plugin::{Builder, PluginHandle, TauriPlugin};
use tauri::Wry;

static HANDLE: OnceLock<PluginHandle<Wry>> = OnceLock::new();

pub(crate) fn init() -> TauriPlugin<Wry> {
    Builder::new("device-key")
        .setup(|_app, api| {
            let handle =
                api.register_android_plugin("com.einarlogi.commitarium", "DeviceKeyPlugin")?;
            let _ = HANDLE.set(handle);
            Ok(())
        })
        .build()
}

fn handle() -> Result<&'static PluginHandle<Wry>, String> {
    HANDLE
        .get()
        .ok_or_else(|| "the phone's key store is not ready yet".to_string())
}

#[derive(Serialize)]
struct Save<'a> {
    value: &'a str,
}

#[derive(Deserialize)]
struct Loaded {
    value: Option<String>,
}

/// The stored key, or None before the first pairing.
pub(crate) fn load() -> Result<Option<String>, String> {
    let loaded: Loaded = handle()?
        .run_mobile_plugin("load", ())
        .map_err(|e| format!("read the device key: {e}"))?;
    Ok(loaded.value)
}

pub(crate) fn save(value: &str) -> Result<(), String> {
    handle()?
        .run_mobile_plugin::<serde_json::Value>("save", Save { value })
        .map(|_| ())
        .map_err(|e| format!("save the device key: {e}"))
}
