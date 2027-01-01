//! Deployments (PUBLISHING_PLAN.md): each app's frozen copy of one commit,
//! apart from its preview, with data of its own. What is deployed is kept in
//! a file, so a host that starts again deploys the same versions again.
//!
//! On this computer the same stack is the user's real app (HELPERS_PLAN.md,
//! H7): it follows the default branch, started when its window opens and
//! moved to the new head when work merges while it is up (`lifecycle.rs`),
//! and stops when the app quits.
//! Only a server starts its deployments again by itself.

use crate::events::Events;
use crate::preview::{self, PreviewManager, PreviewState, PreviewStatus, PreviewTarget};
use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

const FILE: &str = "deployments.json";
/// Enough to roll back a good way, small enough to read at a glance.
const HISTORY: usize = 20;
/// How long a leaving host waits to tell the coordinator its deployments
/// stopped.
const QUIT_REPORT_TIMEOUT: Duration = Duration::from_secs(2);
/// How often a deploy looks whether its new version runs yet, and for how
/// long, to record it once it does.
const RECORD_POLL: Duration = Duration::from_secs(2);
const RECORD_WAIT: Duration = Duration::from_secs(2 * 60 * 60);

/// One deploy: which commit, and when.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
pub struct Deploy {
    pub commit_id: String,
    /// Seconds since the Unix epoch.
    pub deployed_at: u64,
    /// False for an API, which has no page to open (`page: false` in its
    /// Compose file). Kept here so the Apps page knows while it is stopped.
    #[serde(default = "yes", skip_serializing_if = "is_yes")]
    pub page: bool,
}

fn yes() -> bool {
    true
}

fn is_yes(value: &bool) -> bool {
    *value
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
struct Record {
    /// What should be running: `None` once stopped.
    current: Option<Deploy>,
    /// Every deploy, newest first.
    history: Vec<Deploy>,
}

impl Record {
    fn deployed(&mut self, deploy: Deploy) {
        self.history.insert(0, deploy.clone());
        self.history.truncate(HISTORY);
        self.current = Some(deploy);
    }
}

/// A project's deployment as a client sees it.
#[derive(Serialize)]
pub struct Deployment {
    project_id: String,
    current: Option<Deploy>,
    history: Vec<Deploy>,
    /// The running copy's state, while one runs or starts.
    status: Option<PreviewStatus>,
}

/// One project's deployment, for its deploy page (`deploy_page.rs`).
pub struct DeploymentOf {
    pub current: Option<Deploy>,
    /// Newest first.
    pub history: Vec<Deploy>,
    pub status: Option<PreviewStatus>,
}

#[derive(Clone)]
pub struct Deployments {
    manager: PreviewManager,
    file: PathBuf,
    /// Orders changes to the file.
    records: Arc<Mutex<()>>,
}

impl Deployments {
    pub fn new(data_dir: &Path) -> Self {
        Self {
            manager: PreviewManager::default(),
            file: data_dir.join(FILE),
            records: Arc::default(),
        }
    }

    /// Whether `port` is the local port of a running deployment.
    pub fn serves_port(&self, port: u16) -> bool {
        self.manager.serves_port(port)
    }

    fn read(&self) -> Result<BTreeMap<String, Record>, String> {
        match fs::read(&self.file) {
            Ok(body) => serde_json::from_slice(&body)
                .map_err(|_| format!("{} is not valid", self.file.display())),
            Err(error) if error.kind() == ErrorKind::NotFound => Ok(BTreeMap::new()),
            Err(error) => Err(format!("read {}: {error}", self.file.display())),
        }
    }

    fn write(&self, records: &BTreeMap<String, Record>) -> Result<(), String> {
        let body = serde_json::to_vec_pretty(records).map_err(|e| e.to_string())?;
        let temporary = self.file.with_extension("json.new");
        fs::write(&temporary, body)
            .and_then(|()| fs::rename(&temporary, &self.file))
            .map_err(|e| format!("save the deployments: {e}"))
    }

    fn change(&self, project_id: &str, change: impl FnOnce(&mut Record)) -> Result<(), String> {
        let _held = self
            .records
            .lock()
            .map_err(|_| "deployments are unavailable")?;
        let mut records = self.read()?;
        change(records.entry(project_id.to_string()).or_default());
        self.write(&records)
    }

    /// Deploys `commit_id`, or the default branch's head. The running copy
    /// is replaced in place, keeping its data. The new version is recorded
    /// once it runs: until then, and when it does not build, the one serving
    /// stays what is deployed, and what a host that starts again deploys
    /// (PRODUCTION_BUILDS_PLAN.md, P4).
    pub async fn deploy(
        &self,
        events: Events,
        project_id: String,
        commit_id: Option<String>,
    ) -> Result<PreviewStatus, String> {
        let status = preview::start_preview(
            events,
            &self.manager,
            project_id.clone(),
            PreviewTarget::Deployment { commit_id },
        )
        .await?;
        let deployments = self.clone();
        let commit_id = status.commit_id().to_string();
        crate::runtime::spawn(async move {
            deployments.record_once_running(project_id, commit_id).await;
        });
        Ok(status)
    }

    /// Records a deploy when its version runs, and nothing when it fails,
    /// is stopped, or a newer deploy takes over first.
    async fn record_once_running(&self, project_id: String, commit_id: String) {
        let deadline = SystemTime::now() + RECORD_WAIT;
        loop {
            let status = preview::deployment_status(&self.manager, &project_id)
                .ok()
                .flatten();
            match status
                .as_ref()
                .map(|status| (status.state(), status.commit_id(), status.page()))
            {
                Some((PreviewState::Starting, commit, _)) if commit == commit_id => {}
                Some((PreviewState::Running, commit, page)) if commit == commit_id => {
                    let deploy = Deploy {
                        commit_id,
                        deployed_at: now(),
                        page,
                    };
                    if let Err(error) = self.change(&project_id, |record| record.deployed(deploy)) {
                        eprintln!("[deploy] record the deploy of {project_id}: {error}");
                    }
                    return;
                }
                _ => return,
            }
            if SystemTime::now() > deadline {
                return;
            }
            tokio::time::sleep(RECORD_POLL).await;
        }
    }

    /// Keeps the deployment on the default branch's head: started, or
    /// moved to the head, when it is not already up at it. The real app on
    /// this computer follows the default branch this way (HELPERS_PLAN.md,
    /// H7); its data is kept.
    pub async fn follow_head(
        &self,
        events: Events,
        project_id: String,
    ) -> Result<PreviewStatus, String> {
        let head = preview::head_commit(&project_id).await?;
        if let Some(status) = preview::deployment_status(&self.manager, &project_id)? {
            if status.is_up() && status.commit_id() == head {
                return Ok(status);
            }
        }
        self.deploy(events, project_id, Some(head)).await
    }

    /// Whether the project's deployment is starting or running.
    pub fn is_up(&self, project_id: &str) -> bool {
        preview::deployment_status(&self.manager, project_id)
            .ok()
            .flatten()
            .is_some_and(|status| status.is_up())
    }

    /// Stops a deployment and forgets it, for a project being deleted, which
    /// removes its data too.
    pub async fn forget(&self, events: Events, project_id: String) -> Result<(), String> {
        preview::stop_deployment(events, &self.manager, project_id.clone()).await?;
        let _held = self
            .records
            .lock()
            .map_err(|_| "deployments are unavailable")?;
        let mut records = self.read()?;
        if records.remove(&project_id).is_some() {
            self.write(&records)?;
        }
        Ok(())
    }

    /// Stops a deployment. Its data stays for the next deploy.
    pub async fn stop(&self, events: Events, project_id: String) -> Result<(), String> {
        preview::stop_deployment(events, &self.manager, project_id.clone()).await?;
        let recorded = self.change(&project_id, |record| record.current = None);
        // It is down whether or not the record was written: work waiting
        // for this project's work to be deployed waits again.
        if let Err(error) =
            preview::report_deployment(&reqwest::Client::new(), &project_id, "", false).await
        {
            eprintln!("[deploy] {error}");
        }
        recorded
    }

    pub fn list(&self) -> Result<Vec<Deployment>, String> {
        let records = self.read()?;
        records
            .into_iter()
            .map(|(project_id, record)| {
                Ok(Deployment {
                    status: preview::deployment_status(&self.manager, &project_id)?,
                    project_id,
                    current: record.current,
                    history: record.history,
                })
            })
            .collect()
    }

    /// One project's deployment: what is deployed, every deploy newest
    /// first, and the running copy's state. Empty when never deployed.
    pub fn of(&self, project_id: &str) -> Result<DeploymentOf, String> {
        let record = self.read()?.remove(project_id).unwrap_or_default();
        Ok(DeploymentOf {
            current: record.current,
            history: record.history,
            status: preview::deployment_status(&self.manager, project_id)?,
        })
    }

    /// The local port of each running deployment, by project.
    pub fn running_ports(&self) -> BTreeMap<String, u16> {
        let Ok(records) = self.read() else {
            return BTreeMap::new();
        };
        records
            .into_keys()
            .filter_map(|project_id| {
                let status = preview::deployment_serving(&self.manager, &project_id).ok()??;
                Some((project_id, status.open_port()?))
            })
            .collect()
    }

    /// The deployed projects that are APIs: nothing to open, so the Apps
    /// page leaves them out.
    pub fn apis(&self) -> BTreeSet<String> {
        self.read()
            .unwrap_or_default()
            .into_iter()
            .filter(|(_, record)| {
                // Stopped, its last deploy still says so.
                let last = record.current.as_ref().or(record.history.first());
                last.is_some_and(|deploy| !deploy.page)
            })
            .map(|(project_id, _)| project_id)
            .collect()
    }

    /// Starts again what was deployed, for a host that has just started.
    pub async fn restore(&self, events: Events) {
        let Ok(records) = self.read() else {
            return;
        };
        for (project_id, record) in records {
            let Some(current) = record.current else {
                continue;
            };
            let started = preview::start_preview(
                events.clone(),
                &self.manager,
                project_id.clone(),
                PreviewTarget::Deployment {
                    commit_id: Some(current.commit_id),
                },
            )
            .await;
            if let Err(error) = started {
                eprintln!("[deployments] {project_id} did not start again: {error}");
            }
        }
    }

    /// Starts what is deployed and not running, as it was and without a
    /// build, after a backup: each app was paused while its data was copied,
    /// and one that did not come through it must not stay down until the
    /// host next starts. An app that is running is left alone.
    pub async fn start_stopped(&self, events: Events) {
        let Ok(records) = self.read() else {
            return;
        };
        for (project_id, record) in records {
            let Some(current) = record.current else {
                continue;
            };
            let status = preview::deployment_status(&self.manager, &project_id)
                .ok()
                .flatten();
            if !needs_start(status.as_ref().map(|status| status.state())) {
                continue;
            }
            eprintln!("[deployments] {project_id} is not running: starting it again");
            let started = preview::start_deployment_again(
                events.clone(),
                &self.manager,
                project_id.clone(),
                current.commit_id,
            )
            .await;
            if let Err(error) = started {
                eprintln!("[deployments] {project_id} did not start again: {error}");
            }
        }
    }

    /// Stops every running copy, for a host that is leaving. What is
    /// deployed stays recorded, so the next host starts it again. Not on a
    /// thread inside the async runtime.
    pub fn stop_all(&self) {
        let deployed: Vec<String> = self
            .read()
            .map(|records| {
                records
                    .into_iter()
                    .filter(|(_, record)| record.current.is_some())
                    .map(|(project_id, _)| project_id)
                    .collect()
            })
            .unwrap_or_default();
        preview::stop_all(&self.manager);
        // They are not live until the next host starts them again (it
        // reports them then). The coordinator may be stopping too, so this
        // waits only briefly.
        let Ok(client) = reqwest::Client::builder()
            .timeout(QUIT_REPORT_TIMEOUT)
            .build()
        else {
            return;
        };
        crate::runtime::block_on(async {
            for project_id in deployed {
                if let Err(error) =
                    preview::report_deployment(&client, &project_id, "", false).await
                {
                    eprintln!("[deploy] {error}");
                }
            }
        });
    }
}

/// Whether a deployed app should be started: it has no copy here, or its
/// copy failed or stopped. One that runs, or is starting, is left alone.
fn needs_start(state: Option<&PreviewState>) -> bool {
    !matches!(state, Some(PreviewState::Running | PreviewState::Starting))
}

fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|elapsed| elapsed.as_secs())
        .unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn after_a_backup_only_an_app_that_is_not_running_is_started() {
        assert!(needs_start(None));
        assert!(needs_start(Some(&PreviewState::Failed)));
        assert!(needs_start(Some(&PreviewState::Stopped)));
        assert!(!needs_start(Some(&PreviewState::Running)));
        assert!(!needs_start(Some(&PreviewState::Starting)));
    }

    fn deploy(commit: &str, at: u64) -> Deploy {
        Deploy {
            commit_id: commit.into(),
            deployed_at: at,
            page: true,
        }
    }

    #[test]
    fn a_deploy_becomes_current_and_heads_the_history() {
        let mut record = Record::default();
        record.deployed(deploy("a", 1));
        record.deployed(deploy("b", 2));
        assert_eq!(record.current, Some(deploy("b", 2)));
        assert_eq!(record.history, vec![deploy("b", 2), deploy("a", 1)]);
    }

    #[test]
    fn the_history_keeps_the_newest() {
        let mut record = Record::default();
        for at in 0..(HISTORY as u64 + 5) {
            record.deployed(deploy("c", at));
        }
        assert_eq!(record.history.len(), HISTORY);
        assert_eq!(record.history[0].deployed_at, HISTORY as u64 + 4);
    }

    #[test]
    fn records_are_kept_in_the_data_directory() {
        let dir = tempfile::tempdir().unwrap();
        let deployments = Deployments::new(dir.path());
        deployments
            .change("prj_one", |record| record.deployed(deploy("abc", 5)))
            .unwrap();
        deployments
            .change("prj_one", |record| record.current = None)
            .unwrap();
        let again = Deployments::new(dir.path());
        let records = again.read().unwrap();
        assert_eq!(records["prj_one"].current, None);
        assert_eq!(records["prj_one"].history, vec![deploy("abc", 5)]);
    }

    #[test]
    fn a_deployed_api_is_known_while_it_is_stopped_and_an_old_record_is_a_page() {
        let dir = tempfile::tempdir().unwrap();
        let deployments = Deployments::new(dir.path());
        deployments
            .change("prj_web", |record| record.deployed(deploy("abc", 5)))
            .unwrap();
        deployments
            .change("prj_api", |record| {
                record.deployed(Deploy {
                    page: false,
                    ..deploy("abc", 5)
                })
            })
            .unwrap();
        deployments
            .change("prj_api", |record| record.current = None)
            .unwrap();
        let again = Deployments::new(dir.path());
        assert_eq!(again.apis(), BTreeSet::from(["prj_api".to_string()]));
        // A record written before the flag existed has a page.
        let old: Deploy = serde_json::from_str(r#"{"commit_id":"abc","deployed_at":5}"#).unwrap();
        assert!(old.page);
    }

    #[test]
    fn a_deleted_project_is_forgotten() {
        let dir = tempfile::tempdir().unwrap();
        let deployments = Deployments::new(dir.path());
        for project in ["prj_one", "prj_two"] {
            deployments
                .change(project, |record| record.deployed(deploy("abc", 5)))
                .unwrap();
        }
        crate::runtime::block_on(
            deployments.forget(Events::new(crate::events::Bus::default()), "prj_one".into()),
        )
        .unwrap();
        let records = deployments.read().unwrap();
        assert!(!records.contains_key("prj_one"));
        assert!(records.contains_key("prj_two"));
    }
}
