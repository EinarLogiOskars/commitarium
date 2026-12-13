//! The environment command. It runs in the host (ADR-040).

use serde_json::{json, Value};
use tauri::AppHandle;

use crate::host;

#[tauri::command]
pub async fn provision_environment_request(
    app: AppHandle,
    request_id: String,
) -> Result<Value, String> {
    let body = json!({ "request_id": request_id });
    host::post(&app, "/v1/environment/provision", body).await
}
