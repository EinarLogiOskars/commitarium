//! Starts the jobs nobody clicks for: every validation job, and preview
//! checks. It also follows the projects
//! (`lifecycle.rs`). Each job is started once per host run; a job's own claim
//! keeps a manual run from racing it, and an unreachable coordinator just
//! means nothing to start yet.

use std::collections::HashSet;
use std::sync::Arc;
use std::thread;
use std::time::Duration;

use serde::Deserialize;

use crate::lifecycle::{Lifecycle, Projects};
use crate::preview::{coordinator_json, coordinator_url};
use crate::runtime::block_on;
use crate::server::Shared;
use crate::{environment, preview_check, test_preview};

const POLL_EVERY: Duration = Duration::from_secs(10);

#[derive(Deserialize)]
struct Attention {
    items: Vec<AttentionItem>,
}

#[derive(Deserialize)]
struct AttentionItem {
    kind: String,
    validation_job_id: Option<String>,
}

#[derive(Deserialize)]
struct PreviewChecks {
    checks: Vec<Pending>,
}

#[derive(Deserialize)]
struct Pending {
    id: String,
}

/// Watches for jobs until the process ends.
pub fn watch(shared: Arc<Shared>) {
    thread::spawn(move || {
        let client = reqwest::Client::new();
        let mut started = Started::default();
        let mut lifecycle = Lifecycle::default();
        loop {
            if let Ok(projects) = block_on(pending::<Projects>(
                &client,
                "/api/v1/host/projects",
                "projects",
            )) {
                lifecycle.look(&shared, projects);
            }
            block_on(start_pending(&client, &shared, &mut started));
            thread::sleep(POLL_EVERY);
        }
    });
}

#[derive(Default)]
struct Started {
    validation: HashSet<String>,
    preview_checks: HashSet<String>,
}

async fn start_pending(client: &reqwest::Client, shared: &Arc<Shared>, started: &mut Started) {
    let mut validation = Vec::new();
    if let Ok(attention) = pending::<Attention>(client, "/api/v1/attention", "attention").await {
        validation.extend(pending_validation(attention));
    }
    for job_id in validation {
        if started.validation.insert(job_id.clone()) {
            thread::spawn(move || block_on(environment::run_validation_job(job_id)));
        }
    }

    // Helpers' test previews (HELPERS_PLAN.md, H6) start once leftovers of
    // an earlier run are gone, like preview checks.
    let waiting = shared.clone();
    test_preview::look(client, move || waiting.wait_for_sweep()).await;

    let Ok(checks) =
        pending::<PreviewChecks>(client, "/api/v1/preview-checks/pending", "preview checks").await
    else {
        return;
    };
    for check in checks.checks {
        if started.preview_checks.insert(check.id.clone()) {
            let shared = shared.clone();
            thread::spawn(move || {
                shared.wait_for_sweep();
                block_on(preview_check::run_preview_check(check.id))
            });
        }
    }
}

async fn pending<T: for<'de> Deserialize<'de>>(
    client: &reqwest::Client,
    path: &str,
    name: &str,
) -> Result<T, String> {
    let response = client
        .get(coordinator_url(path))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .send()
        .await
        .map_err(|e| format!("{name}: {e}"))?;
    coordinator_json(response, name).await
}

/// The validation jobs waiting to run. Every one runs here, whatever the
/// merge policy: merging still waits for the user where it says so.
fn pending_validation(attention: Attention) -> impl Iterator<Item = String> {
    attention.items.into_iter().filter_map(|item| {
        (item.kind == "validation_pending")
            .then_some(item.validation_job_id)
            .flatten()
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_pending_validation_job_starts_by_itself() {
        let attention: Attention = serde_json::from_str(
            r#"{"items": [
                {"kind": "validation_pending", "validation_job_id": "val_auto"},
                {"kind": "validation_pending", "validation_job_id": "val_manual"},
                {"kind": "validation_pending"},
                {"kind": "validation_running", "validation_job_id": "val_running"},
                {"kind": "merge_ready", "validation_job_id": "val_other"}
            ]}"#,
        )
        .unwrap();

        assert_eq!(
            pending_validation(attention).collect::<Vec<_>>(),
            ["val_auto", "val_manual"]
        );
    }
}
