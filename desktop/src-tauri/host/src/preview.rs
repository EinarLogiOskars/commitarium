//! Disposable project previews backed by a validated Docker Compose model.
//!
//! The renderer supplies only a project identity and target. This module reads
//! the trusted coordinator contract, fetches the canonical commit, asks
//! `preview_compose` to normalize and rewrite the repository Compose file, and
//! only launches that rewritten file.

use crate::events::Events;
use crate::{docker, preview_compose};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::collections::{BTreeMap, HashMap, HashSet, VecDeque};
use std::fs;
use std::io::{BufRead, BufReader, Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{mpsc, Arc, Mutex};
use std::time::{Duration, Instant};

pub const STATUS_EVENT: &str = "preview-status-changed";
pub(crate) const PREVIEW_TEMP_PREFIX: &str = "commitarium-preview-";
const COMPOSE_PROJECT_LABEL: &str = "com.docker.compose.project";
const READY_TIMEOUT: Duration = Duration::from_secs(10 * 60);
const LOG_LIMIT: usize = 400;

#[derive(Clone, Debug, Deserialize, Eq, PartialEq, Serialize)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum PreviewTarget {
    Canonical,
    /// A session's working copy, uncommitted changes included (ADR-019).
    Session {
        feature_id: String,
    },
    /// The app's deployment: a frozen copy of one commit of the default
    /// branch, the head when none is named, with data of its own
    /// (PUBLISHING_PLAN.md).
    Deployment {
        #[serde(default)]
        commit_id: Option<String>,
    },
}

/// Where a preview's sources come from.
enum PreviewSource {
    /// A fresh clone of the default branch head.
    Canonical(ProjectHandoff),
    /// A session's checkout, used in place and never removed.
    Checkout(PathBuf),
}

#[derive(Deserialize)]
struct SessionWorkspace {
    checkout: Option<SessionCheckout>,
}

#[derive(Deserialize)]
struct SessionCheckout {
    relative_path: String,
}

/// The registry key of one preview: a project's default branch, or one of its
/// sessions.
fn preview_key(project_id: &str, feature_id: Option<&str>) -> Result<String, String> {
    validate_identifier("project ID", project_id)?;
    match feature_id {
        None => Ok(project_id.to_string()),
        Some(feature_id) => {
            validate_record_id("work order ID", feature_id)?;
            Ok(format!("{project_id}#{feature_id}"))
        }
    }
}

/// The registry key of a project's deployment.
pub(crate) fn deployment_key(project_id: &str) -> Result<String, String> {
    validate_identifier("project ID", project_id)?;
    Ok(format!("{project_id}{DEPLOYMENT_KEY_SUFFIX}"))
}

/// What ends a deployment's registry key, after its project's ID.
const DEPLOYMENT_KEY_SUFFIX: &str = "@live";

/// The project whose deployment a registry key is; none for a preview.
fn deployed_project(key: &str) -> Option<&str> {
    key.strip_suffix(DEPLOYMENT_KEY_SUFFIX)
}

/// The Compose project of a deployment. It never changes, so the
/// deployment's data carries over from one deploy to the next.
fn deployment_compose_id(project_id: &str) -> String {
    format!("{project_id}-live")
}

/// The Compose project of a session's preview, apart from the default
/// branch's: lowercase, as Compose requires.
fn session_compose_id(project_id: &str, feature_id: &str) -> String {
    format!("{project_id}-{}", feature_id.to_ascii_lowercase())
}

/// The host directory holding the coordinator's managed checkouts.
fn workspaces_root() -> Result<PathBuf, String> {
    if let Ok(configured) = std::env::var("COMMITARIUM_WORKSPACE_SOURCE") {
        let path = PathBuf::from(&configured);
        if path.is_absolute() {
            return Ok(path);
        }
        if let Ok(compose) = std::env::var("COMMITARIUM_COMPOSE_FILE") {
            if let Some(parent) = Path::new(&compose).parent() {
                return Ok(parent.join(path));
            }
        }
    }
    let token = forgejo_token_path()?;
    token
        .parent()
        .map(|internal| internal.join("workspaces"))
        .ok_or_else(|| "the managed checkouts directory is unknown".into())
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum PreviewState {
    Starting,
    Running,
    Failed,
    Stopped,
}

#[derive(Clone, Debug, Eq, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct PreviewUrl {
    service: String,
    url: String,
    open: bool,
}

impl PreviewUrl {
    /// The loopback port of the URL the preview opens.
    pub(crate) fn open_port(&self) -> Option<u16> {
        if !self.open {
            return None;
        }
        self.url.rsplit_once(':')?.1.parse().ok()
    }
}

#[derive(Clone, Debug, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct PreviewStatus {
    project_id: String,
    target: PreviewTarget,
    commit_id: String,
    state: PreviewState,
    urls: Vec<PreviewUrl>,
    error: Option<String>,
    /// What each container did, for a preview that failed after its
    /// containers were created (ADR-028).
    #[serde(skip_serializing_if = "Vec::is_empty")]
    services: Vec<ServiceEvidence>,
    /// False for an API, whose Compose file declares `page: false`: it
    /// runs and is called, but there is nothing to open. Known once it runs.
    page: bool,
}

impl PreviewStatus {
    /// Whether there is a page to open; an API has none.
    pub(crate) fn page(&self) -> bool {
        self.page
    }

    pub(crate) fn commit_id(&self) -> &str {
        &self.commit_id
    }

    pub(crate) fn state(&self) -> &PreviewState {
        &self.state
    }

    pub(crate) fn error(&self) -> Option<&str> {
        self.error.as_deref()
    }

    /// Whether it is starting or running, rather than failed or stopped.
    pub(crate) fn is_up(&self) -> bool {
        matches!(self.state, PreviewState::Starting | PreviewState::Running)
    }

    /// The local port of the address it opens on, while it runs.
    pub(crate) fn open_port(&self) -> Option<u16> {
        if self.state != PreviewState::Running {
            return None;
        }
        let open = self.urls.iter().find(|url| url.open)?;
        open.url.strip_prefix("http://127.0.0.1:")?.parse().ok()
    }
}

/// What one compose service did: its state, exit code, health, and last log
/// lines. The preview shows it when it fails, and the preview check reports
/// it to the coordinator.
#[derive(Clone, Debug, Default, Deserialize, Eq, PartialEq, Serialize)]
pub(crate) struct ServiceEvidence {
    pub(crate) service: String,
    pub(crate) state: String,
    pub(crate) exit_code: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub(crate) health: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub(crate) logs: String,
}

/// The last log lines shown for each stopped service in a failure.
const STOPPED_LOG_LINES: usize = 12;

/// A log without stack frames ("at …", "... 15 common frames omitted"),
/// which would otherwise push the error itself out of the last lines.
fn without_stack_frames(logs: &str) -> String {
    logs.lines()
        .filter(|line| {
            let line = line.trim_start();
            !(line.starts_with("at ") || (line.starts_with("... ") && line.ends_with("omitted")))
        })
        .collect::<Vec<_>>()
        .join("\n")
}

/// Each service whose container exited with an error or keeps restarting,
/// with its last log lines: "credentials-init exited with 1: …".
fn stopped_services(services: &[ServiceEvidence]) -> String {
    services
        .iter()
        .filter(|service| {
            service.state == "restarting" || (service.state == "exited" && service.exit_code != 0)
        })
        .map(|service| {
            let what = if service.state == "restarting" {
                "keeps restarting".to_string()
            } else {
                format!("exited with {}", service.exit_code)
            };
            let logs = last_lines(&without_stack_frames(&service.logs), STOPPED_LOG_LINES);
            if logs.trim().is_empty() {
                format!("{} {what}.", service.service)
            } else {
                format!("{} {what}:\n{}", service.service, logs.trim_end())
            }
        })
        .collect::<Vec<_>>()
        .join("\n\n")
}

/// The last log lines kept for each service.
pub(crate) const EVIDENCE_LOG_LINES: usize = 60;

#[derive(Clone, Debug, Deserialize)]
pub(crate) struct RunConfig {
    pub(crate) open: RunOpen,
}

#[derive(Clone, Debug, Deserialize, Serialize)]
pub(crate) struct RunOpen {
    pub(crate) service: String,
    pub(crate) port: u16,
}

#[derive(Deserialize)]
pub(crate) struct ToolchainManifest {
    pub(crate) status: String,
    pub(crate) run: Option<RunConfig>,
    #[serde(default)]
    source: String,
    #[serde(default)]
    tools: serde_json::Map<String, serde_json::Value>,
    #[serde(default)]
    services: Vec<String>,
}

#[derive(Deserialize)]
pub(crate) struct ProjectHandoff {
    project_id: String,
    pub(crate) source: ProjectHandoffSource,
}

#[derive(Deserialize)]
pub(crate) struct ProjectHandoffSource {
    pub(crate) repository: Repository,
    default_branch: String,
    pub(crate) head_commit_id: String,
}

#[derive(Clone, Deserialize)]
pub(crate) struct Repository {
    owner: String,
    name: String,
}

#[derive(Clone)]
pub(crate) struct ComposeRuntime {
    pub(crate) project_name: String,
    pub(crate) compose_file: PathBuf,
    pub(crate) environment_file: PathBuf,
    pub(crate) source_root: PathBuf,
    /// The workspace network the stack's open service joins, for a project
    /// in a workspace (WORKSPACE_NETWORK_PLAN.md).
    pub(crate) shared: Option<crate::workspace_net::Join>,
}

struct PreviewRecord {
    status: PreviewStatus,
    generation: u64,
    runtime: Option<ComposeRuntime>,
    logs: VecDeque<String>,
    /// While a deployment's new version builds, the version still serving:
    /// its status, with its stack kept in `runtime` (PRODUCTION_BUILDS_PLAN.md,
    /// P4). A stop takes it down like any running stack.
    kept: Option<PreviewStatus>,
}

struct StoppedPreview {
    status: PreviewStatus,
    runtime: Option<ComposeRuntime>,
}

struct PreviewLogSource {
    runtime: Option<ComposeRuntime>,
    cached: Vec<String>,
}

#[derive(Clone, Default)]
pub struct PreviewManager {
    inner: Arc<Mutex<PreviewRegistry>>,
}

#[derive(Default)]
struct PreviewRegistry {
    generation: u64,
    projects: HashMap<String, PreviewRecord>,
}

impl PreviewManager {
    /// Whether `port` is the local port of a preview now running.
    pub fn serves_port(&self, port: u16) -> bool {
        let wanted = format!("http://127.0.0.1:{port}");
        self.inner.lock().is_ok_and(|registry| {
            registry.projects.values().any(|record| {
                // A deployment's serving version, while a new one builds.
                let kept = record.kept.iter().flat_map(|kept| kept.urls.iter());
                record
                    .status
                    .urls
                    .iter()
                    .chain(kept)
                    .any(|open| open.url == wanted)
            })
        })
    }

    fn begin(&self, key: &str, status: PreviewStatus) -> Result<u64, String> {
        let mut registry = self
            .inner
            .lock()
            .map_err(|_| "preview state is unavailable")?;
        registry.generation += 1;
        let generation = registry.generation;
        registry.projects.insert(
            key.to_string(),
            PreviewRecord {
                status,
                generation,
                runtime: None,
                logs: VecDeque::new(),
                kept: None,
            },
        );
        Ok(generation)
    }

    /// Begins a deployment's new version while the one serving keeps
    /// running: its stack stays in the record until the new version is built.
    fn begin_keeping(
        &self,
        key: &str,
        status: PreviewStatus,
    ) -> Result<(u64, Option<ComposeRuntime>), String> {
        let mut registry = self
            .inner
            .lock()
            .map_err(|_| "preview state is unavailable")?;
        registry.generation += 1;
        let generation = registry.generation;
        let (runtime, kept) = match registry.projects.remove(key) {
            Some(mut old) => {
                let kept = if old.status.state == PreviewState::Running {
                    Some(old.status)
                } else {
                    old.kept.take()
                };
                (old.runtime.take(), kept)
            }
            None => (None, None),
        };
        // Only a stack that is serving is kept; anything else (a deploy that
        // was still starting) is taken down by the caller before the new
        // version builds, since both share one Compose project.
        let (runtime, kept, replaced) = match kept {
            Some(kept) => (runtime, Some(kept), None),
            None => (None, None, runtime),
        };
        registry.projects.insert(
            key.to_string(),
            PreviewRecord {
                status,
                generation,
                runtime,
                logs: VecDeque::new(),
                kept,
            },
        );
        Ok((generation, replaced))
    }

    /// The kept stack, once the new version is built and replaces it.
    fn take_kept(&self, key: &str, generation: u64) -> Option<ComposeRuntime> {
        let mut registry = self.inner.lock().ok()?;
        let record = registry.projects.get_mut(key)?;
        if record.generation != generation || record.status.state != PreviewState::Starting {
            return None;
        }
        record.kept.take()?;
        record.runtime.take()
    }

    /// Puts the kept version back when the new one did not build: it is
    /// serving again, and the failure is the new version's alone. Answers its
    /// status and stack, and the new version's failure to report.
    fn reinstate(
        &self,
        key: &str,
        generation: u64,
        fallback: &str,
    ) -> Option<(PreviewStatus, ComposeRuntime, PreviewStatus)> {
        let mut registry = self.inner.lock().ok()?;
        let record = registry.projects.get_mut(key)?;
        if record.generation != generation || record.status.state != PreviewState::Starting {
            return None;
        }
        let runtime = record.runtime.clone()?;
        let kept = record.kept.take()?;
        let mut failed = record.status.clone();
        failed.state = PreviewState::Failed;
        failed.error = Some(bounded(&recent_detail(&record.logs, fallback)));
        record.status = kept.clone();
        Some((kept, runtime, failed))
    }

    fn status(&self, project_id: &str) -> Result<Option<PreviewStatus>, String> {
        let registry = self
            .inner
            .lock()
            .map_err(|_| "preview state is unavailable")?;
        Ok(registry
            .projects
            .get(project_id)
            .map(|record| record.status.clone()))
    }

    fn attach(&self, project_id: &str, generation: u64, runtime: ComposeRuntime) -> bool {
        let Ok(mut registry) = self.inner.lock() else {
            return false;
        };
        let Some(record) = registry.projects.get_mut(project_id) else {
            return false;
        };
        if record.generation != generation || record.status.state != PreviewState::Starting {
            return false;
        }
        record.runtime = Some(runtime);
        true
    }

    fn append_log(&self, project_id: &str, generation: u64, line: String) {
        let Ok(mut registry) = self.inner.lock() else {
            return;
        };
        let Some(record) = registry.projects.get_mut(project_id) else {
            return;
        };
        if record.generation != generation {
            return;
        }
        if record.logs.len() == LOG_LIMIT {
            record.logs.pop_front();
        }
        record.logs.push_back(line);
    }

    fn active(&self, project_id: &str, generation: u64, state: PreviewState) -> bool {
        self.inner.lock().ok().is_some_and(|registry| {
            registry.projects.get(project_id).is_some_and(|record| {
                record.generation == generation && record.status.state == state
            })
        })
    }

    fn running(
        &self,
        project_id: &str,
        generation: u64,
        urls: Vec<PreviewUrl>,
        page: bool,
    ) -> Option<PreviewStatus> {
        let mut registry = self.inner.lock().ok()?;
        let record = registry.projects.get_mut(project_id)?;
        if record.generation != generation || record.status.state != PreviewState::Starting {
            return None;
        }
        record.status.state = PreviewState::Running;
        record.status.urls = urls;
        record.status.page = page;
        Some(record.status.clone())
    }

    /// The runtime of a preview that is still starting or running.
    fn runtime(&self, project_id: &str, generation: u64) -> Option<ComposeRuntime> {
        let registry = self.inner.lock().ok()?;
        let record = registry.projects.get(project_id)?;
        (record.generation == generation && record.status.state != PreviewState::Stopped)
            .then(|| record.runtime.clone())
            .flatten()
    }

    fn fail(
        &self,
        project_id: &str,
        generation: u64,
        fallback: &str,
        services: Vec<ServiceEvidence>,
    ) -> Option<(PreviewStatus, Option<ComposeRuntime>)> {
        let mut registry = self.inner.lock().ok()?;
        let record = registry.projects.get_mut(project_id)?;
        if record.generation != generation || record.status.state == PreviewState::Stopped {
            return None;
        }
        let detail = recent_detail(&record.logs, fallback);
        // A container that stopped says why in its own log, which is gone
        // once the stack is taken down: it leads the error.
        let stopped = stopped_services(&services);
        let detail = if stopped.is_empty() {
            detail
        } else {
            format!("{stopped}\n\n{detail}")
        };
        record.status.state = PreviewState::Failed;
        record.status.error = Some(detail);
        record.status.urls.clear();
        record.status.services = services;
        Some((record.status.clone(), record.runtime.take()))
    }

    fn stop(&self, project_id: &str) -> Result<Option<StoppedPreview>, String> {
        let mut registry = self
            .inner
            .lock()
            .map_err(|_| "preview state is unavailable")?;
        let Some(record) = registry.projects.get_mut(project_id) else {
            return Ok(None);
        };
        record.status.state = PreviewState::Stopped;
        record.status.urls.clear();
        record.status.error = None;
        record.status.services.clear();
        record.kept = None;
        Ok(Some(StoppedPreview {
            status: record.status.clone(),
            runtime: record.runtime.take(),
        }))
    }

    fn logs(&self, project_id: &str) -> Result<Option<PreviewLogSource>, String> {
        let registry = self
            .inner
            .lock()
            .map_err(|_| "preview state is unavailable")?;
        Ok(registry
            .projects
            .get(project_id)
            .map(|record| PreviewLogSource {
                runtime: record.runtime.clone(),
                cached: record.logs.iter().cloned().collect(),
            }))
    }
}

/// Set once the host serves a server's apps through its gateway, over HTTPS.
static DEPLOYMENTS_BEHIND_GATEWAY: AtomicBool = AtomicBool::new(false);

/// Tells deployments they are a server's real app, served over HTTPS through
/// the gateway, from now on.
#[cfg(unix)]
pub(crate) fn serve_deployments_behind_gateway() {
    DEPLOYMENTS_BEHIND_GATEWAY.store(true, Ordering::Relaxed);
}

/// What a stack runs as. Only a server's deployment, served over HTTPS
/// through the gateway, keeps its production settings. Everything opened over
/// plain http on 127.0.0.1 in a window, previews and the real app on this
/// computer alike, is told `COMMITARIUM_PREVIEW=1` so its sign-in works there
/// (ADR-029).
fn runs_as(deployment: bool, behind_gateway: bool) -> preview_compose::RunsAs {
    if deployment && behind_gateway {
        preview_compose::RunsAs::Deployment
    } else {
        preview_compose::RunsAs::Preview
    }
}

pub async fn start_preview(
    events: Events,
    manager: &PreviewManager,
    project_id: String,
    target: PreviewTarget,
) -> Result<PreviewStatus, String> {
    start_preview_with(events, manager, project_id, target, false).await
}

/// Starts a deployment that stopped on its own from the images it last
/// built, without building: only an image that is gone is built again.
pub(crate) async fn start_deployment_again(
    events: Events,
    manager: &PreviewManager,
    project_id: String,
    commit_id: String,
) -> Result<PreviewStatus, String> {
    let target = PreviewTarget::Deployment {
        commit_id: Some(commit_id),
    };
    start_preview_with(events, manager, project_id, target, true).await
}

async fn start_preview_with(
    events: Events,
    manager: &PreviewManager,
    project_id: String,
    target: PreviewTarget,
    reuse_images: bool,
) -> Result<PreviewStatus, String> {
    let (feature_id, pinned) = match &target {
        PreviewTarget::Canonical => (None, None),
        PreviewTarget::Session { feature_id } => (Some(feature_id.clone()), None),
        PreviewTarget::Deployment { commit_id } => (None, Some(commit_id.clone())),
    };
    let key = match &pinned {
        Some(_) => deployment_key(&project_id)?,
        None => preview_key(&project_id, feature_id.as_deref())?,
    };
    let runs_as = runs_as(
        pinned.is_some(),
        DEPLOYMENTS_BEHIND_GATEWAY.load(Ordering::Relaxed),
    );
    let client = reqwest::Client::new();
    let manifest: ToolchainManifest = coordinator_json(
        client
            .get(coordinator_url(&format!(
                "/api/v1/projects/{project_id}/toolchain"
            )))
            .bearer_auth(crate::bootstrap::coordinator_token())
            .send()
            .await
            .map_err(|e| format!("request project stack from coordinator: {e}"))?,
        "project stack",
    )
    .await?;
    if manifest.status != "configured" {
        return Err("choose a project stack before starting a preview".into());
    }
    // Without an open target on the stack, the preview opens what the
    // Compose file declares, and the stack then remembers it.
    let run = manifest.run.clone();
    if let Some(run) = &run {
        validate_run(run)?;
    }
    let (source, commit_id, compose_id) = match &feature_id {
        None => {
            let handoff: ProjectHandoff = coordinator_json(
                client
                    .get(coordinator_url(&format!(
                        "/api/v1/projects/{project_id}/handoff"
                    )))
                    .bearer_auth(crate::bootstrap::coordinator_token())
                    .send()
                    .await
                    .map_err(|e| format!("request project handoff from coordinator: {e}"))?,
                "project handoff",
            )
            .await?;
            let mut handoff = handoff;
            validate_handoff(&handoff, &project_id)?;
            let compose_id = match &pinned {
                None => project_id.clone(),
                Some(commit) => {
                    if let Some(commit) = commit {
                        if !safe_commit(commit) {
                            return Err("the version to deploy is invalid".into());
                        }
                        handoff.source.head_commit_id = commit.clone();
                    }
                    deployment_compose_id(&project_id)
                }
            };
            let commit_id = handoff.source.head_commit_id.clone();
            (PreviewSource::Canonical(handoff), commit_id, compose_id)
        }
        Some(feature_id) => {
            let workspace: SessionWorkspace = coordinator_json(
                client
                    .get(coordinator_url(&format!(
                        "/api/v1/projects/{project_id}/features/{feature_id}/workspace"
                    )))
                    .bearer_auth(crate::bootstrap::coordinator_token())
                    .send()
                    .await
                    .map_err(|e| format!("request session workspace from coordinator: {e}"))?,
                "session workspace",
            )
            .await?;
            let checkout = workspace
                .checkout
                .ok_or("the session has no working copy yet")?;
            validate_record_id("checkout path", &checkout.relative_path)?;
            let path = workspaces_root()?
                .join(&checkout.relative_path)
                .canonicalize()
                .map_err(|e| format!("find the session's working copy: {e}"))?;
            (
                PreviewSource::Checkout(path),
                String::new(),
                session_compose_id(&project_id, feature_id),
            )
        }
    };

    // The test logins go to previews only, never to a deployment, the
    // real app (HELPERS_PLAN.md, H3).
    let test_accounts = match &pinned {
        Some(_) => None,
        None => match crate::test_accounts::fetch(&client, &project_id).await {
            Ok(accounts) => Some(accounts),
            Err(error) => {
                eprintln!("[preview] starting without test accounts: {error}");
                None
            }
        },
    };

    let deployment = pinned.is_some();
    // A project in a workspace reaches the workspace's other projects: the
    // real apps from a deployment, their previews from a preview. Only the
    // main preview and the deployment answer to the project's name there.
    let side = if deployment {
        crate::workspace_net::Side::Live
    } else {
        crate::workspace_net::Side::Preview
    };
    let member = crate::workspace_net::member(&client, &project_id).await;
    if let Some(member) = &member {
        connect_running(&client, manager, member, &project_id, side).await;
    }
    let place = member.map(|member| member.place(side, feature_id.is_none()));
    // A deployment serves the production build; everything else previews
    // with the development override (PRODUCTION_BUILDS_PLAN.md, P1).
    let build = if deployment {
        preview_compose::Build::Production
    } else {
        preview_compose::Build::Development
    };
    let owned = manager.clone();
    // A deployment's serving version keeps running until the new one is
    // built (PRODUCTION_BUILDS_PLAN.md, P4); a preview is replaced at once.
    if !deployment {
        stop_project(&events, owned.clone(), &key).await?;
    }
    let status = PreviewStatus {
        project_id: project_id.clone(),
        target,
        commit_id,
        state: PreviewState::Starting,
        urls: Vec::new(),
        error: None,
        services: Vec::new(),
        page: true,
    };
    let generation = if deployment {
        let (generation, replaced) = owned.begin_keeping(&key, status.clone())?;
        if let Some(replaced) = replaced {
            crate::runtime::spawn_blocking(move || {
                let _ = compose_down(&replaced, false, false);
                remove_source(&replaced.source_root);
            })
            .await
            .map_err(|_| "stop the deploy it replaces: task stopped unexpectedly".to_string())?;
        }
        generation
    } else {
        owned.begin(&key, status.clone())?
    };
    events.publish(STATUS_EVENT, &status);
    let task_events = events.clone();
    crate::runtime::spawn(async move {
        let launch_events = task_events.clone();
        let launch_manager = owned.clone();
        let launch_key = key.clone();
        let result = crate::runtime::spawn_blocking(move || {
            launch_preview(
                launch_events,
                launch_manager,
                launch_key,
                generation,
                source,
                run,
                compose_id,
                test_accounts,
                runs_as,
                build,
                place,
                reuse_images,
            )
        })
        .await;
        if let Ok(Some(open)) = &result {
            if let Err(error) = remember_open_target(&client, &project_id, &manifest, open).await {
                eprintln!("[preview] remember the preview open target: {error}");
            }
        }
        // Work in a workspace can wait for this project's work to be
        // deployed (ONE_MAYKA_PLAN.md, W6): the coordinator hears each
        // deployment that came up or failed, with its commit.
        if deployment {
            if let Ok(Some(status)) = owned.status(&key) {
                if matches!(status.state, PreviewState::Running | PreviewState::Failed) {
                    let live = status.state == PreviewState::Running;
                    if let Err(error) =
                        report_deployment(&client, &project_id, &status.commit_id, live).await
                    {
                        eprintln!("[deploy] {error}");
                    }
                }
            }
        }
        if result.is_err() {
            fail_preview(
                &task_events,
                &owned,
                &key,
                generation,
                "preview task stopped unexpectedly",
                None,
            );
        }
        if let Ok(Some(status)) = owned.status(&key) {
            report_failure(&client, &status, false).await;
        }
    });
    Ok(status)
}

/// Brings the workspace's other projects that are already running onto its
/// network: a project joins only as it starts, so one that ran before it or
/// the workspace was set up would stay unreachable until its next start.
async fn connect_running(
    client: &reqwest::Client,
    manager: &PreviewManager,
    member: &crate::workspace_net::Member,
    project_id: &str,
    side: crate::workspace_net::Side,
) {
    let running: Vec<_> = crate::workspace_net::others(client, member, project_id)
        .await
        .into_iter()
        .filter_map(|(id, other)| {
            let (key, compose_id) = match side {
                crate::workspace_net::Side::Live => {
                    (deployment_key(&id).ok()?, deployment_compose_id(&id))
                }
                crate::workspace_net::Side::Preview => (preview_key(&id, None).ok()?, id),
            };
            let status = manager.status(&key).ok()??;
            if status.state != PreviewState::Running {
                return None;
            }
            let service = &status.urls.iter().find(|url| url.open)?.service;
            Some((
                preview_compose::project_name(&compose_id).ok()?,
                other.place(side, true).join(service)?,
            ))
        })
        .collect();
    if running.is_empty() {
        return;
    }
    let _ = crate::runtime::spawn_blocking(move || {
        for (project_name, join) in running {
            if let Err(error) = crate::workspace_net::connect(&project_name, &join) {
                eprintln!("[preview] {project_name}: {error}");
            }
        }
    })
    .await;
}

/// The last failure reported of each project's main preview and
/// deployment: its commit and error.
static REPORTED: Mutex<BTreeMap<String, (String, String)>> = Mutex::new(BTreeMap::new());

/// Whether this failure of `preview` is new: each is reported once per
/// commit and error.
fn first_report(preview: &str, commit_id: &str, error: &str) -> bool {
    let Ok(mut reported) = REPORTED.lock() else {
        return false;
    };
    let failure = (commit_id.to_string(), error.to_string());
    if reported.get(preview) == Some(&failure) {
        return false;
    }
    reported.insert(preview.to_string(), failure);
    true
}

/// Tells the coordinator that a project's main preview or its deployment
/// failed to start, once per commit and error, with what each container did
/// (THIN_CLIENT_PLAN.md, T2). The coordinator tells the project's assistant,
/// and fixes one failing where its setup work merged.
///
/// `serving` says a deployment's version before this one still serves: the
/// new version failed, and the live app is not down.
async fn report_failure(client: &reqwest::Client, status: &PreviewStatus, serving: bool) {
    let target = match status.target {
        PreviewTarget::Canonical => "canonical",
        PreviewTarget::Deployment { .. } => "deployment",
        PreviewTarget::Session { .. } => return,
    };
    if status.state != PreviewState::Failed {
        return;
    }
    let error = status.error.clone().unwrap_or_default();
    let preview = format!("{}#{target}", status.project_id);
    if !first_report(&preview, &status.commit_id, &error) {
        return;
    }
    let mut body = serde_json::json!({
        "error": error,
        "commit_id": status.commit_id,
        "target": target,
        "serving": serving,
    });
    if !status.services.is_empty() {
        body["evidence"] = serde_json::json!({ "stage": "start", "services": status.services });
    }
    let sent = client
        .post(coordinator_url(&format!(
            "/api/v1/projects/{}/preview-failure",
            status.project_id
        )))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .json(&body)
        .timeout(Duration::from_secs(3 * 60))
        .send()
        .await;
    match sent {
        Ok(response) if response.status().is_success() => {}
        Ok(response) => eprintln!(
            "[preview] the coordinator refused the failure of {preview}: HTTP {}",
            response.status()
        ),
        Err(error) => eprintln!("[preview] report the failure of {preview}: {error}"),
    }
}

pub async fn stop_preview(
    events: Events,
    manager: &PreviewManager,
    project_id: String,
    feature_id: Option<String>,
) -> Result<(), String> {
    let key = preview_key(&project_id, feature_id.as_deref())?;
    stop_project(&events, manager.clone(), &key).await
}

/// Stops a project's deployment, keeping its data for the next deploy.
pub async fn stop_deployment(
    events: Events,
    manager: &PreviewManager,
    project_id: String,
) -> Result<(), String> {
    let key = deployment_key(&project_id)?;
    stop_project(&events, manager.clone(), &key).await
}

/// A deployment's state, or `None` when it is not running.
pub(crate) fn deployment_status(
    manager: &PreviewManager,
    project_id: &str,
) -> Result<Option<PreviewStatus>, String> {
    manager.status(&deployment_key(project_id)?)
}

/// The deployment's version that serves visitors: while a new one builds,
/// the one still running (PRODUCTION_BUILDS_PLAN.md, P4).
pub(crate) fn deployment_serving(
    manager: &PreviewManager,
    project_id: &str,
) -> Result<Option<PreviewStatus>, String> {
    let key = deployment_key(project_id)?;
    let registry = manager
        .inner
        .lock()
        .map_err(|_| "preview state is unavailable")?;
    Ok(registry
        .projects
        .get(&key)
        .map(|record| record.kept.clone().unwrap_or_else(|| record.status.clone())))
}

pub async fn reset_preview_data(
    events: Events,
    manager: &PreviewManager,
    project_id: String,
) -> Result<(), String> {
    cleanup_preview_data(&events, manager.clone(), &project_id, false).await
}

pub async fn delete_project_data(
    events: &Events,
    manager: PreviewManager,
    project_id: &str,
) -> Result<(), String> {
    prune_sessions(events, manager.clone(), project_id, &[]).await?;
    let check = preview_compose::project_name(&crate::preview_check::check_compose_id(project_id))?;
    let deployment = preview_compose::project_name(&deployment_compose_id(project_id))?;
    crate::runtime::spawn_blocking(move || {
        for project in [&check, &deployment] {
            for kind in ["container", "network", "volume", "image"] {
                remove_labeled_resources(kind, project);
            }
        }
    })
    .await
    .map_err(|_| "preview check cleanup stopped unexpectedly".to_string())?;
    cleanup_preview_data(events, manager, project_id, true).await
}

/// Removes the previews of the project's sessions that are no longer open:
/// their containers, networks, data, and images (ADR-019).
pub async fn prune_session_previews(
    events: Events,
    manager: &PreviewManager,
    project_id: String,
    open_sessions: Vec<String>,
) -> Result<(), String> {
    validate_identifier("project ID", &project_id)?;
    for feature_id in &open_sessions {
        validate_record_id("work order ID", feature_id)?;
    }
    prune_sessions(&events, manager.clone(), &project_id, &open_sessions).await
}

/// The Compose projects a prune keeps besides the open sessions': every
/// project of this one is named `<project>-…`, and only sessions go.
fn kept_projects(project_id: &str, open_sessions: &[String]) -> Result<HashSet<String>, String> {
    let mut keep: HashSet<String> = open_sessions
        .iter()
        .map(|feature_id| {
            preview_compose::project_name(&session_compose_id(project_id, feature_id))
        })
        .collect::<Result<_, _>>()?;
    // A running preview check is not a session, and the deployment holds what
    // visitors saved; deleting the project removes both itself.
    keep.insert(preview_compose::project_name(
        &crate::preview_check::check_compose_id(project_id),
    )?);
    keep.insert(preview_compose::project_name(&deployment_compose_id(
        project_id,
    ))?);
    Ok(keep)
}

async fn prune_sessions(
    events: &Events,
    manager: PreviewManager,
    project_id: &str,
    open_sessions: &[String],
) -> Result<(), String> {
    let keep = kept_projects(project_id, open_sessions)?;
    // Running previews of closed sessions stop first.
    let prefix = format!("{project_id}#");
    let closed_keys = manager
        .inner
        .lock()
        .map_err(|_| "preview state is unavailable")?
        .projects
        .keys()
        .filter(|key| {
            key.strip_prefix(&prefix).is_some_and(|feature_id| {
                preview_compose::project_name(&session_compose_id(project_id, feature_id))
                    .is_ok_and(|name| !keep.contains(&name))
            })
        })
        .cloned()
        .collect::<Vec<_>>();
    for key in closed_keys {
        stop_project(events, manager.clone(), &key).await?;
    }
    let session_prefix = format!("{PREVIEW_TEMP_PREFIX}{project_id}-");
    crate::runtime::spawn_blocking(move || {
        for project in compose_projects() {
            // A helper's test preview goes when its record ends.
            if !project.starts_with(&session_prefix)
                || keep.contains(&project)
                || crate::test_preview::is_test_project(&project)
            {
                continue;
            }
            for kind in ["container", "network", "volume", "image"] {
                remove_labeled_resources(kind, &project);
            }
        }
    })
    .await
    .map_err(|_| "preview cleanup stopped unexpectedly".to_string())
}

/// The Compose projects that own containers or volumes.
fn compose_projects() -> HashSet<String> {
    let mut projects = HashSet::new();
    for (kind, list) in [("container", ["ps", "-a"]), ("volume", ["volume", "ls"])] {
        let Ok(output) = docker::docker_command()
            .args(list)
            .args(["--filter", &format!("label={COMPOSE_PROJECT_LABEL}")])
            .args([
                "--format",
                &format!("{{{{.Label \"{COMPOSE_PROJECT_LABEL}\"}}}}"),
            ])
            .output()
        else {
            continue;
        };
        if !output.status.success() {
            eprintln!("[preview] list {kind} projects failed");
            continue;
        }
        projects.extend(
            String::from_utf8_lossy(&output.stdout)
                .lines()
                .map(str::trim)
                .filter(|name| !name.is_empty())
                .map(str::to_string),
        );
    }
    projects
}

pub fn get_preview_status(
    manager: &PreviewManager,
    project_id: String,
    feature_id: Option<String>,
) -> Result<Option<PreviewStatus>, String> {
    let key = preview_key(&project_id, feature_id.as_deref())?;
    manager.status(&key)
}

pub async fn get_preview_logs(
    manager: &PreviewManager,
    project_id: String,
    feature_id: Option<String>,
) -> Result<Vec<String>, String> {
    let key = preview_key(&project_id, feature_id.as_deref())?;
    let Some(source) = manager.logs(&key)? else {
        return Ok(Vec::new());
    };
    let Some(runtime) = source.runtime else {
        return Ok(source.cached);
    };
    let logs = crate::runtime::spawn_blocking(move || compose_logs(&runtime))
        .await
        .map_err(|_| "preview log task stopped unexpectedly".to_string())?;
    let mut combined = source.cached;
    if let Ok(lines) = logs {
        combined.extend(lines);
    }
    if combined.len() > LOG_LIMIT {
        combined.drain(..combined.len() - LOG_LIMIT);
    }
    Ok(combined)
}

async fn stop_project(
    events: &Events,
    manager: PreviewManager,
    project_id: &str,
) -> Result<(), String> {
    let Some(stopped) = manager.stop(project_id)? else {
        return Ok(());
    };
    events.publish(STATUS_EVENT, &stopped.status);
    crate::runtime::spawn_blocking(move || {
        if let Some(runtime) = stopped.runtime {
            let _ = compose_down(&runtime, false, false);
            remove_source(&runtime.source_root);
        }
    })
    .await
    .map_err(|_| "preview stop task stopped unexpectedly".to_string())?;
    Ok(())
}

async fn cleanup_preview_data(
    events: &Events,
    manager: PreviewManager,
    project_id: &str,
    images: bool,
) -> Result<(), String> {
    validate_identifier("project ID", project_id)?;
    let stopped = manager.stop(project_id)?;
    if let Some(stopped) = &stopped {
        events.publish(STATUS_EVENT, &stopped.status);
    }
    let compose_project = preview_compose::project_name(project_id)?;
    crate::runtime::spawn_blocking(move || {
        let mut down_error = None;
        if let Some(runtime) = stopped.and_then(|stopped| stopped.runtime) {
            if let Err(error) = compose_down(&runtime, true, images) {
                down_error = Some(error);
            }
            remove_source(&runtime.source_root);
        }
        remove_labeled_resources("container", &compose_project);
        remove_labeled_resources("network", &compose_project);
        remove_labeled_resources("volume", &compose_project);
        if images {
            remove_labeled_resources("image", &compose_project);
        }
        if let Some(error) = down_error {
            Err(error)
        } else {
            Ok(())
        }
    })
    .await
    .map_err(|_| "preview data cleanup task stopped unexpectedly".to_string())?
}

#[allow(clippy::too_many_arguments)]
fn launch_preview(
    events: Events,
    manager: PreviewManager,
    project_id: String,
    generation: u64,
    preview_source: PreviewSource,
    run: Option<RunConfig>,
    compose_id: String,
    test_accounts: Option<crate::test_accounts::TestAccounts>,
    runs_as: preview_compose::RunsAs,
    build: preview_compose::Build,
    place: Option<crate::workspace_net::Place>,
    reuse_images: bool,
) -> Option<RunOpen> {
    // `project_id` here is the preview's registry key; `root` holds the
    // generated Compose files and is removed on stop. A session's working
    // copy is used in place and never removed.
    let prepared_root = match preview_source {
        PreviewSource::Canonical(handoff) => {
            prepare_commit_source(&handoff.source.repository, &handoff.source.head_commit_id)
                .map(|root| (root.clone(), root.join("source")))
        }
        PreviewSource::Checkout(checkout) => tempfile::Builder::new()
            .prefix(PREVIEW_TEMP_PREFIX)
            .tempdir()
            .map(|temporary| (temporary.keep(), checkout))
            .map_err(|e| format!("create preview directory: {e}")),
    };
    let (root, source) = match prepared_root {
        Ok(paths) => paths,
        Err(error) => {
            fail_preview(&events, &manager, &project_id, generation, &error, None);
            return None;
        }
    };
    let configured = run.as_ref().map(|run| preview_compose::OpenTarget {
        service: run.open.service.clone(),
        port: run.open.port,
    });
    // The test logins live in the preview's directory, removed with it.
    let accounts_file = match test_accounts
        .as_ref()
        .map(|accounts| crate::test_accounts::write(accounts, &root))
        .transpose()
    {
        Ok(path) => path,
        Err(error) => {
            fail_preview(&events, &manager, &project_id, generation, &error, None);
            remove_source(&root);
            return None;
        }
    };
    if let Some(accounts) = &test_accounts {
        manager.append_log(
            &project_id,
            generation,
            format!(
                "[preview] The app gets {} test account(s) at {}.",
                accounts.len(),
                preview_compose::TEST_ACCOUNTS_TARGET
            ),
        );
    }
    let prepared = match preview_compose::normalize_and_rewrite(
        &source,
        &compose_id,
        configured.as_ref(),
        accounts_file.as_deref(),
        runs_as,
        build,
    ) {
        // The stack remembers what the preview opens, which can be a port
        // only the development override publishes; the production file then
        // opens what it declares itself.
        Err(error)
            if build == preview_compose::Build::Production
                && configured.is_some()
                && error.contains("preview open") =>
        {
            preview_compose::normalize_and_rewrite(
                &source,
                &compose_id,
                None,
                accounts_file.as_deref(),
                runs_as,
                build,
            )
        }
        prepared => prepared,
    };
    let prepared = match prepared {
        Ok(prepared) => prepared,
        Err(error) => {
            fail_preview(&events, &manager, &project_id, generation, &error, None);
            remove_source(&root);
            return None;
        }
    };
    let compose_file = root.join("preview.compose.json");
    if let Err(error) = preview_compose::write_rewritten(&prepared, &compose_file) {
        fail_preview(&events, &manager, &project_id, generation, &error, None);
        remove_source(&root);
        return None;
    }
    let environment_file = root.join("preview.env");
    if let Err(error) = fs::write(&environment_file, []) {
        fail_preview(
            &events,
            &manager,
            &project_id,
            generation,
            &format!("write isolated preview environment file: {error}"),
            None,
        );
        remove_source(&root);
        return None;
    }
    let runtime = ComposeRuntime {
        project_name: prepared.project_name.clone(),
        compose_file,
        environment_file,
        source_root: root,
        shared: place.and_then(|place| place.join(&prepared.open.service)),
    };
    // A deployment builds its new version while the serving one keeps
    // running, and replaces it only once built (PRODUCTION_BUILDS_PLAN.md,
    // P4). The start below then finds the images in the build cache.
    if build == preview_compose::Build::Production {
        manager.append_log(
            &project_id,
            generation,
            "[deploy] Building the new version; the running one keeps serving until it is built."
                .into(),
        );
        // Started again as it was: the start below uses the images it
        // built last, and builds only one that is gone.
        let built = reuse_images
            || compose_stream(
                &runtime,
                &manager,
                &project_id,
                generation,
                &["--progress", "plain", "build"],
                "the new version did not build",
            )
            .map_err(|error| {
                fail_preview(&events, &manager, &project_id, generation, &error, None);
                remove_source(&runtime.source_root);
            })
            .is_ok();
        if !built {
            return None;
        }
        if !manager.active(&project_id, generation, PreviewState::Starting) {
            // Stopped, or a newer deploy took over, while this one built.
            remove_source(&runtime.source_root);
            return None;
        }
        if let Some(serving) = manager.take_kept(&project_id, generation) {
            let _ = compose_down(&serving, false, false);
            remove_source(&serving.source_root);
        }
    }
    if !manager.attach(&project_id, generation, runtime.clone()) {
        remove_source(&runtime.source_root);
        return None;
    }
    manager.append_log(
        &project_id,
        generation,
        "[preview] Building and starting the Compose stack.".into(),
    );
    match compose_stream_up(&runtime, &manager, &project_id, generation, build) {
        // A rebuild leaves the preview's previous images untagged.
        Ok(()) => crate::cleanup::spawn(),
        Err(error) => {
            manager.append_log(&project_id, generation, format!("[preview] {error}"));
            fail_preview(&events, &manager, &project_id, generation, &error, None);
            return None;
        }
    }
    if !manager.active(&project_id, generation, PreviewState::Starting) {
        let _ = compose_down(&runtime, false, false);
        remove_source(&runtime.source_root);
        return None;
    }

    let open = RunOpen {
        service: prepared.open.service.clone(),
        port: prepared.open.port,
    };
    let urls = match resolve_urls(&runtime, &prepared.published_ports, &open) {
        Ok(urls) => urls,
        Err(error) => {
            fail_preview(&events, &manager, &project_id, generation, &error, None);
            return None;
        }
    };
    let Some(open_url) = urls.iter().find(|url| url.open) else {
        fail_preview(
            &events,
            &manager,
            &project_id,
            generation,
            "the preview open target has no URL",
            None,
        );
        return None;
    };
    if let Err(error) = wait_for_http(
        &manager,
        &project_id,
        generation,
        &runtime,
        &open.service,
        &open_url.url,
    ) {
        fail_preview(&events, &manager, &project_id, generation, &error, None);
        return None;
    }
    if let Some(status) = manager.running(&project_id, generation, urls, prepared.page) {
        events.publish(STATUS_EVENT, &status);
        watch_stack(
            events,
            manager,
            project_id,
            generation,
            runtime,
            open.service.clone(),
        );
        // A target inferred from the Compose file is reported back so the
        // stack remembers it.
        (run.is_none() && build == preview_compose::Build::Development).then_some(open)
    } else {
        let _ = compose_down(&runtime, false, false);
        remove_source(&runtime.source_root);
        None
    }
}

// The preview runs the exact canonical commit, and a preview check the exact
// commit it checks, fetched as an archive from the internal Forgejo and
// unpacked with the system's tar, so running an app does not need Git or
// Apple's developer tools on the user's machine. The files land in `source`
// under the returned directory.
pub(crate) fn prepare_commit_source(
    repository: &Repository,
    commit: &str,
) -> Result<PathBuf, String> {
    if !safe_commit(commit) {
        return Err("the preview commit is invalid".into());
    }
    let temporary = tempfile::Builder::new()
        .prefix(PREVIEW_TEMP_PREFIX)
        .tempdir()
        .map_err(|e| format!("create preview source directory: {e}"))?;
    let root = temporary.path().to_path_buf();
    let source = root.join("source");
    fs::create_dir_all(&source).map_err(|e| format!("create preview checkout: {e}"))?;
    let archive_url = internal_archive_url(repository, commit)?;
    let token_path = forgejo_token_path()?;
    let token =
        fs::read_to_string(token_path).map_err(|_| "read internal Forgejo token".to_string())?;
    let token = token.trim();
    if token.is_empty() || token.chars().any(char::is_whitespace) {
        return Err("internal Forgejo token is invalid".into());
    }
    let archive = root.join("source.tar.gz");
    // The token goes to curl on stdin, never on its command line.
    let mut download = crate::process::command("curl")
        .args([
            "--fail",
            "--silent",
            "--show-error",
            "--config",
            "-",
            "--output",
        ])
        .arg(&archive)
        .arg(&archive_url)
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| format!("fetch canonical preview source: {e}"))?;
    if let Some(mut stdin) = download.stdin.take() {
        writeln!(stdin, "header = \"Authorization: token {token}\"")
            .map_err(|e| format!("fetch canonical preview source: {e}"))?;
    }
    let output = download
        .wait_with_output()
        .map_err(|e| format!("fetch canonical preview source: {e}"))?;
    if !output.status.success() {
        return Err(format!(
            "fetch canonical preview source: {}",
            bounded(&String::from_utf8_lossy(&output.stderr))
        ));
    }
    // Forgejo wraps the files in one top-level folder named after the
    // repository.
    run_checked(
        crate::process::command("tar")
            .arg("-xzf")
            .arg(&archive)
            .arg("-C")
            .arg(&source)
            .arg("--strip-components=1"),
        "unpack canonical preview source",
    )?;
    let _ = fs::remove_file(&archive);
    Ok(temporary.keep())
}

fn internal_archive_url(repository: &Repository, commit: &str) -> Result<String, String> {
    validate_coordinate("repository owner", &repository.owner)?;
    validate_coordinate("repository name", &repository.name)?;
    let port = std::env::var("COMMITARIUM_FORGEJO_PORT").unwrap_or_else(|_| "3001".into());
    Ok(format!(
        "http://127.0.0.1:{port}/api/v1/repos/{}/{}/archive/{commit}.tar.gz",
        repository.owner, repository.name
    ))
}

/// Saves an open target inferred from the Compose file on the project's
/// stack, keeping its tools and services.
async fn remember_open_target(
    client: &reqwest::Client,
    project_id: &str,
    manifest: &ToolchainManifest,
    open: &RunOpen,
) -> Result<(), String> {
    let source = if manifest.source.is_empty() {
        "runtime"
    } else {
        manifest.source.as_str()
    };
    let response = client
        .put(coordinator_url(&format!(
            "/api/v1/projects/{project_id}/toolchain"
        )))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .json(&serde_json::json!({
            "source": source,
            "tools": manifest.tools,
            "services": manifest.services,
            "run": { "open": open },
        }))
        .send()
        .await
        .map_err(|e| format!("save the preview open target: {e}"))?;
    if !response.status().is_success() {
        return Err(format!(
            "the coordinator refused the open target: HTTP {}",
            response.status()
        ));
    }
    Ok(())
}

/// Tells the coordinator whether a project's deployment is live, and at
/// which commit, so work can wait for other work to be deployed
/// (ONE_MAYKA_PLAN.md, W6). An empty commit with `live` false is a stopped
/// deployment.
pub(crate) async fn report_deployment(
    client: &reqwest::Client,
    project_id: &str,
    commit_id: &str,
    live: bool,
) -> Result<(), String> {
    let response = client
        .put(coordinator_url(&format!(
            "/api/v1/projects/{project_id}/deployment"
        )))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .json(&serde_json::json!({ "commit_id": commit_id, "live": live }))
        .send()
        .await
        .map_err(|e| format!("report the deployment: {e}"))?;
    if !response.status().is_success() {
        return Err(format!(
            "the coordinator refused the deployment report: HTTP {}",
            response.status()
        ));
    }
    Ok(())
}

pub(crate) fn compose_command(runtime: &ComposeRuntime) -> Command {
    let mut command = docker::docker_command();
    preview_compose::sanitize_compose_command(&mut command, &runtime.source_root);
    command
        .arg("compose")
        .arg("--env-file")
        .arg(&runtime.environment_file)
        .args(["-p", &runtime.project_name, "-f"])
        .arg(&runtime.compose_file);
    command
}

pub(crate) fn compose_capture(
    runtime: &ComposeRuntime,
    args: &[&str],
    action: &str,
) -> Result<String, String> {
    let output = compose_command(runtime)
        .args(args)
        .output()
        .map_err(|e| format!("{action}: {e}"))?;
    let mut bytes = output.stdout;
    bytes.extend_from_slice(&output.stderr);
    let message = String::from_utf8_lossy(&bytes).trim().to_string();
    if output.status.success() {
        Ok(message)
    } else if message.is_empty() {
        Err(format!("{action} failed"))
    } else {
        Err(format!("{action}: {}", bounded(&message)))
    }
}

fn compose_stream_up(
    runtime: &ComposeRuntime,
    manager: &PreviewManager,
    project_id: &str,
    generation: u64,
    build: preview_compose::Build,
) -> Result<(), String> {
    // A deployment built its images before the serving version went down;
    // building again here would only lengthen the swap.
    let production = build == preview_compose::Build::Production;
    // A project in a workspace joins the workspace's network between
    // creating and starting its containers, so an app that looks another
    // project up as it starts finds it.
    let mut joining = None;
    if let Some(join) = &runtime.shared {
        let create: &[&str] = if production {
            &["--progress", "plain", "up", "--no-start"]
        } else {
            &["--progress", "plain", "up", "--no-start", "--build"]
        };
        compose_stream(
            runtime,
            manager,
            project_id,
            generation,
            create,
            "start preview stack failed; see preview logs for details",
        )?;
        // Until the containers run, nothing holds the network for Docker:
        // the tidy-up waits, or it removes it and the app cannot start.
        joining = Some(crate::workspace_net::joining());
        // The app still runs without the others; its log says why it
        // cannot reach them.
        if let Err(error) = crate::workspace_net::connect(&runtime.project_name, join) {
            manager.append_log(
                project_id,
                generation,
                format!("[preview] The workspace's other projects cannot be reached: {error}"),
            );
        }
    }
    // Built above for a workspace's project: building again could replace
    // a container, and its place on the network with it.
    let args: &[&str] = if production || runtime.shared.is_some() {
        &["--progress", "plain", "up", "-d"]
    } else {
        &["--progress", "plain", "up", "-d", "--build"]
    };
    let started = compose_stream(
        runtime,
        manager,
        project_id,
        generation,
        args,
        "start preview stack failed; see preview logs for details",
    );
    drop(joining);
    started
}

/// Runs a Compose command with its output in the preview's log; `failure`
/// is the error when it fails, and the log's last lines say why.
fn compose_stream(
    runtime: &ComposeRuntime,
    manager: &PreviewManager,
    project_id: &str,
    generation: u64,
    args: &[&str],
    failure: &str,
) -> Result<(), String> {
    let mut child = compose_command(runtime)
        .args(args)
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| format!("start preview stack: {e}"))?;
    let (sender, receiver) = mpsc::channel();
    if let Some(stdout) = child.stdout.take() {
        spawn_log_reader(stdout, sender.clone());
    }
    if let Some(stderr) = child.stderr.take() {
        spawn_log_reader(stderr, sender.clone());
    }
    drop(sender);
    for line in receiver {
        if !line.trim().is_empty() {
            manager.append_log(project_id, generation, format!("[preview] {line}"));
        }
    }
    let status = child
        .wait()
        .map_err(|e| format!("wait for preview stack startup: {e}"))?;
    if status.success() {
        Ok(())
    } else {
        Err(failure.into())
    }
}

pub(crate) fn spawn_log_reader<R: Read + Send + 'static>(output: R, sender: mpsc::Sender<String>) {
    std::thread::spawn(move || {
        for line in BufReader::new(output).lines().map_while(Result::ok) {
            let _ = sender.send(line);
        }
    });
}

fn compose_down(runtime: &ComposeRuntime, volumes: bool, images: bool) -> Result<(), String> {
    let args = compose_down_args(volumes, images);
    compose_capture(runtime, &args, "stop preview stack").map(|_| ())
}

pub(crate) fn compose_down_args(volumes: bool, images: bool) -> Vec<&'static str> {
    let mut args = vec!["down", "--remove-orphans"];
    if volumes {
        args.push("-v");
    }
    if images {
        args.extend(["--rmi", "local"]);
    }
    args
}

pub(crate) fn resolve_urls(
    runtime: &ComposeRuntime,
    ports: &[preview_compose::PublishedPort],
    open: &RunOpen,
) -> Result<Vec<PreviewUrl>, String> {
    let mut urls = Vec::with_capacity(ports.len());
    for port in ports {
        if port.protocol != "tcp" {
            continue;
        }
        let target = port.target.to_string();
        let args = compose_port_args(&port.protocol, &port.service, &target);
        let output = compose_capture(runtime, &args, "resolve preview port")?;
        let host_port = parse_published_port(&output)?;
        urls.push(PreviewUrl {
            service: port.service.clone(),
            url: format!("http://127.0.0.1:{host_port}"),
            open: port.service == open.service && port.target == open.port,
        });
    }
    Ok(urls)
}

fn compose_port_args<'a>(protocol: &'a str, service: &'a str, target: &'a str) -> [&'a str; 5] {
    ["port", "--protocol", protocol, service, target]
}

fn wait_for_http(
    manager: &PreviewManager,
    project_id: &str,
    generation: u64,
    runtime: &ComposeRuntime,
    open_service: &str,
    url: &str,
) -> Result<(), String> {
    let port = url
        .rsplit_once(':')
        .and_then(|(_, value)| value.parse::<u16>().ok())
        .ok_or_else(|| "resolved preview URL has no valid port".to_string())?;
    let deadline = Instant::now() + READY_TIMEOUT;
    while Instant::now() < deadline {
        if !manager.active(project_id, generation, PreviewState::Starting) {
            return Err("preview start was cancelled".into());
        }
        if let Some(error) = stack_failure(runtime, open_service)? {
            return Err(error);
        }
        if http_responds(port) {
            return Ok(());
        }
        std::thread::sleep(Duration::from_millis(500));
    }
    Err("the preview HTTP port did not become ready within 10 minutes".into())
}

pub(crate) fn http_responds(port: u16) -> bool {
    let address = SocketAddr::from(([127, 0, 0, 1], port));
    let Ok(mut stream) = TcpStream::connect_timeout(&address, Duration::from_millis(500)) else {
        return false;
    };
    let _ = stream.set_read_timeout(Some(Duration::from_secs(1)));
    if stream
        .write_all(b"GET / HTTP/1.0\r\nHost: 127.0.0.1\r\n\r\n")
        .is_err()
    {
        return false;
    }
    let mut prefix = [0_u8; 5];
    stream.read_exact(&mut prefix).is_ok() && &prefix == b"HTTP/"
}

fn watch_stack(
    events: Events,
    manager: PreviewManager,
    project_id: String,
    generation: u64,
    runtime: ComposeRuntime,
    open_service: String,
) {
    std::thread::spawn(move || loop {
        std::thread::sleep(Duration::from_secs(1));
        if !manager.active(&project_id, generation, PreviewState::Running) {
            return;
        }
        let error = match stack_failure(&runtime, &open_service) {
            Ok(None) => continue,
            Ok(Some(error)) | Err(error) => error,
        };
        fail_preview(&events, &manager, &project_id, generation, &error, None);
        report_down(&project_id);
        return;
    });
}

/// Why something failed: the fallback, with the last lines of the log.
fn recent_detail(logs: &VecDeque<String>, fallback: &str) -> String {
    if logs.is_empty() {
        return fallback.to_string();
    }
    let recent = logs
        .iter()
        .rev()
        .take(20)
        .cloned()
        .collect::<Vec<_>>()
        .into_iter()
        .rev()
        .collect::<Vec<_>>()
        .join("\n");
    if recent.contains(fallback) {
        recent
    } else {
        format!("{fallback}\n\n{recent}")
    }
}

/// Tells the coordinator that a deployment that ran has failed, so work
/// waiting for it to be deployed waits again (ONE_MAYKA_PLAN.md, W6). `key`
/// is the registry key; a preview's is not reported.
fn report_down(key: &str) {
    let Some(project_id) = deployed_project(key) else {
        return;
    };
    let project_id = project_id.to_string();
    crate::runtime::spawn(async move {
        if let Err(error) = report_deployment(&reqwest::Client::new(), &project_id, "", false).await
        {
            eprintln!("[deploy] {error}");
        }
    });
}

fn stack_failure(runtime: &ComposeRuntime, open_service: &str) -> Result<Option<String>, String> {
    let services = compose_states(runtime)?;
    Ok(stack_problem(&services, open_service).or_else(|| {
        (!open_service_alive(&services, open_service))
            .then(|| format!("the preview open service {open_service:?} stopped"))
    }))
}

/// Whether the service a preview or deployment opens is still there. A
/// backup pauses a deployed app while its data is copied: paused is alive,
/// or every backup would take the app down as failed.
fn open_service_alive(services: &[ComposeServiceState], open_service: &str) -> bool {
    services.iter().any(|service| {
        service.service == open_service && matches!(service.state.as_str(), "running" | "paused")
    })
}

/// The containers of a running or starting compose project.
pub(crate) fn compose_states(runtime: &ComposeRuntime) -> Result<Vec<ComposeServiceState>, String> {
    let output = compose_capture(
        runtime,
        &["ps", "--all", "--format", "json"],
        "inspect preview stack",
    )?;
    parse_compose_ps(&output)
}

/// Why a stack is failing, naming the service: one that exited with an
/// error or keeps restarting, or the open service that stopped. A service that finished with exit code 0 (a one-off job)
/// is fine, unless it is the one the preview opens.
pub(crate) fn stack_problem(
    services: &[ComposeServiceState],
    open_service: &str,
) -> Option<String> {
    for service in services {
        let name = &service.service;
        if service.state == "restarting" {
            return Some(format!(
                "the preview service {name:?} keeps restarting (exit code {})",
                service.exit_code
            ));
        }
        if service.exit_code != 0 {
            return Some(format!(
                "the preview service {name:?} exited with code {}",
                service.exit_code
            ));
        }
        if service.state == "dead" {
            return Some(format!("the preview service {name:?} died"));
        }
    }
    services
        .iter()
        .find(|service| service.service == open_service && service.state == "exited")
        .map(|_| format!("the preview open service {open_service:?} stopped"))
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
#[serde(rename_all = "PascalCase")]
pub(crate) struct ComposeServiceState {
    pub(crate) service: String,
    pub(crate) state: String,
    #[serde(default)]
    pub(crate) exit_code: i64,
    /// starting, healthy, or unhealthy; empty without a healthcheck.
    #[serde(default)]
    pub(crate) health: String,
}

/// What each container did, with its last log lines. A service whose logs
/// cannot be read is still listed.
pub(crate) fn collect_evidence(runtime: &ComposeRuntime) -> Vec<ServiceEvidence> {
    let Ok(services) = compose_states(runtime) else {
        return Vec::new();
    };
    let tail = EVIDENCE_LOG_LINES.to_string();
    let mut evidence = Vec::new();
    for state in dedupe_services(services) {
        let logs = compose_capture(
            runtime,
            &[
                "logs",
                "--no-color",
                "--no-log-prefix",
                "--tail",
                &tail,
                &state.service,
            ],
            "read preview service logs",
        )
        .map(|logs| last_lines(&logs, EVIDENCE_LOG_LINES))
        .unwrap_or_default();
        evidence.push(ServiceEvidence {
            service: state.service,
            state: state.state,
            exit_code: state.exit_code,
            health: state.health,
            logs,
        });
    }
    evidence
}

/// One entry per service, a failing container first when a service has
/// several.
pub(crate) fn dedupe_services(services: Vec<ComposeServiceState>) -> Vec<ComposeServiceState> {
    let mut kept: Vec<ComposeServiceState> = Vec::new();
    for service in services {
        match kept.iter_mut().find(|kept| kept.service == service.service) {
            Some(existing) => {
                if existing.exit_code == 0 && service.exit_code != 0 {
                    *existing = service;
                }
            }
            None => kept.push(service),
        }
    }
    kept
}

/// The last `count` lines of `text`, at most 16 KiB, ending in a newline.
pub(crate) fn last_lines(text: &str, count: usize) -> String {
    let lines: Vec<&str> = text.lines().collect();
    let start = lines.len().saturating_sub(count);
    let mut kept = lines[start..].join("\n");
    const LIMIT: usize = 16 * 1024;
    if kept.len() > LIMIT {
        let mut cut = kept.len() - LIMIT;
        while !kept.is_char_boundary(cut) {
            cut += 1;
        }
        kept = kept[cut..].to_string();
    }
    if !kept.is_empty() {
        kept.push('\n');
    }
    kept
}

pub(crate) fn parse_compose_ps(output: &str) -> Result<Vec<ComposeServiceState>, String> {
    if let Ok(services) = serde_json::from_str::<Vec<ComposeServiceState>>(output) {
        return Ok(services);
    }
    let services = output
        .lines()
        .filter(|line| !line.trim().is_empty())
        .map(serde_json::from_str::<ComposeServiceState>)
        .collect::<Result<Vec<_>, _>>()
        .map_err(|e| format!("decode preview service status: {e}"))?;
    if services.is_empty() {
        return Err("the preview stack has no containers".into());
    }
    Ok(services)
}

fn fail_preview(
    events: &Events,
    manager: &PreviewManager,
    project_id: &str,
    generation: u64,
    error: &str,
    fallback_runtime: Option<ComposeRuntime>,
) {
    // A deployment's new version that fails before it replaced the serving
    // one leaves that one serving; the failure is reported as the new
    // version's (PRODUCTION_BUILDS_PLAN.md, P4).
    if let Some((kept, runtime, failed)) = manager.reinstate(project_id, generation, error) {
        events.publish(STATUS_EVENT, &kept);
        if let Some(open) = kept.urls.iter().find(|url| url.open) {
            watch_stack(
                events.clone(),
                manager.clone(),
                project_id.to_string(),
                generation,
                runtime,
                open.service.clone(),
            );
        }
        crate::runtime::spawn(async move {
            report_failure(&reqwest::Client::new(), &failed, true).await;
        });
        return;
    }
    // Why a container stopped is in its own log, not in the build output.
    let services = manager
        .runtime(project_id, generation)
        .map(|runtime| collect_evidence(&runtime))
        .unwrap_or_default();
    if let Some((status, runtime)) = manager.fail(project_id, generation, &bounded(error), services)
    {
        events.publish(STATUS_EVENT, &status);
        if let Some(runtime) = runtime.or(fallback_runtime) {
            let _ = compose_down(&runtime, false, false);
            remove_source(&runtime.source_root);
        }
    } else if let Some(runtime) = fallback_runtime {
        let _ = compose_down(&runtime, false, false);
        remove_source(&runtime.source_root);
    }
}

fn compose_logs(runtime: &ComposeRuntime) -> Result<Vec<String>, String> {
    let tail = LOG_LIMIT.to_string();
    let output = compose_capture(
        runtime,
        &["logs", "--tail", &tail, "--no-color"],
        "read preview logs",
    )?;
    Ok(output.lines().map(str::to_string).collect())
}

pub(crate) fn remove_source(path: &Path) {
    let _ = fs::remove_dir_all(path);
}

pub fn sweep_leftovers() {
    sweep_source_directories();
    let Ok(output) = docker::docker_command()
        .args([
            "ps",
            "-a",
            "--filter",
            &format!("label={COMPOSE_PROJECT_LABEL}"),
            "--format",
            &format!("{{{{.Label \"{COMPOSE_PROJECT_LABEL}\"}}}}"),
        ])
        .output()
    else {
        return;
    };
    if !output.status.success() {
        return;
    }
    let projects = String::from_utf8_lossy(&output.stdout)
        .lines()
        .filter(|name| name.starts_with(PREVIEW_TEMP_PREFIX))
        .map(str::to_string)
        .collect::<HashSet<_>>();
    // A test preview may still hold a helper's worker on its network, and
    // keeps nothing (HELPERS_PLAN.md, H6); its record says it failed.
    for project in crate::test_preview::test_projects() {
        crate::test_preview::tear_down(&project);
    }
    for project in projects {
        if crate::test_preview::is_test_project(&project) {
            continue;
        }
        remove_labeled_resources("container", &project);
        remove_labeled_resources("network", &project);
        // A preview check keeps no data.
        if project.ends_with(crate::preview_check::CHECK_SUFFIX) {
            remove_labeled_resources("volume", &project);
        }
    }
}

pub(crate) fn remove_labeled_resources(kind: &str, project: &str) {
    let Ok(output) = docker::docker_command()
        .args([
            kind,
            "ls",
            "-q",
            "--filter",
            &format!("label={COMPOSE_PROJECT_LABEL}={project}"),
        ])
        .output()
    else {
        return;
    };
    if !output.status.success() {
        return;
    }
    let identifiers = String::from_utf8_lossy(&output.stdout)
        .split_whitespace()
        .map(str::to_string)
        .collect::<Vec<_>>();
    if identifiers.is_empty() {
        return;
    }
    let mut command = docker::docker_command();
    command.arg(kind).arg("rm");
    if kind == "container" {
        command.arg("--force");
    }
    let _ = command.args(identifiers).output();
}

fn sweep_source_directories() {
    let Ok(entries) = fs::read_dir(std::env::temp_dir()) else {
        return;
    };
    for entry in entries.flatten() {
        let name = entry.file_name();
        let Some(name) = name.to_str() else { continue };
        if !name.starts_with(PREVIEW_TEMP_PREFIX) {
            continue;
        }
        let path = entry.path();
        match fs::symlink_metadata(&path) {
            Ok(metadata) if metadata.file_type().is_symlink() => {
                let _ = fs::remove_file(path);
            }
            Ok(metadata) if metadata.is_dir() => {
                let _ = fs::remove_dir_all(path);
            }
            _ => {}
        }
    }
}

pub fn stop_all(manager: &PreviewManager) {
    let projects = manager
        .inner
        .lock()
        .ok()
        .map(|registry| registry.projects.keys().cloned().collect::<Vec<_>>())
        .unwrap_or_default();
    for project in projects {
        if let Ok(Some(stopped)) = manager.stop(&project) {
            if let Some(runtime) = stopped.runtime {
                let _ = compose_down(&runtime, false, false);
                remove_source(&runtime.source_root);
            }
        }
    }
    sweep_leftovers();
}

pub(crate) async fn coordinator_json<T: for<'de> Deserialize<'de>>(
    response: reqwest::Response,
    name: &str,
) -> Result<T, String> {
    let status = response.status();
    if !status.is_success() {
        let body = response.text().await.unwrap_or_default();
        if let Ok(value) = serde_json::from_str::<Value>(&body) {
            if let Some(message) = value.pointer("/error/message").and_then(Value::as_str) {
                return Err(message.to_string());
            }
        }
        return Err(format!("coordinator returned HTTP {status} for {name}"));
    }
    response
        .json()
        .await
        .map_err(|e| format!("decode {name}: {e}"))
}

pub(crate) fn coordinator_url(path: &str) -> String {
    let port = std::env::var("COMMITARIUM_COORDINATOR_PORT").unwrap_or_else(|_| "28080".into());
    format!("http://127.0.0.1:{port}{path}")
}

fn forgejo_token_path() -> Result<PathBuf, String> {
    if let Ok(configured) = std::env::var("COMMITARIUM_FORGEJO_TOKEN_FILE") {
        let path = PathBuf::from(configured);
        return path
            .is_file()
            .then_some(path)
            .ok_or_else(|| "COMMITARIUM_FORGEJO_TOKEN_FILE does not name a file".into());
    }
    if let Ok(compose) = std::env::var("COMMITARIUM_COMPOSE_FILE") {
        if let Some(parent) = Path::new(&compose).parent() {
            let candidate = parent.join(".commitarium/forgejo-token");
            if candidate.is_file() {
                return Ok(candidate);
            }
        }
    }
    let mut directory = std::env::current_dir().map_err(|e| format!("current directory: {e}"))?;
    loop {
        let candidate = directory.join(".commitarium/forgejo-token");
        if candidate.is_file() {
            return Ok(candidate);
        }
        if !directory.pop() {
            return Err(
                "internal Forgejo token not found; set COMMITARIUM_FORGEJO_TOKEN_FILE".into(),
            );
        }
    }
}

/// The head commit of a project's default branch, as the coordinator knows
/// it.
pub(crate) async fn head_commit(project_id: &str) -> Result<String, String> {
    validate_identifier("project ID", project_id)?;
    let handoff: ProjectHandoff = coordinator_json(
        reqwest::Client::new()
            .get(coordinator_url(&format!(
                "/api/v1/projects/{project_id}/handoff"
            )))
            .bearer_auth(crate::bootstrap::coordinator_token())
            .send()
            .await
            .map_err(|e| format!("request project handoff from coordinator: {e}"))?,
        "project handoff",
    )
    .await?;
    validate_handoff(&handoff, project_id)?;
    Ok(handoff.source.head_commit_id)
}

pub(crate) fn validate_handoff(handoff: &ProjectHandoff, project_id: &str) -> Result<(), String> {
    if handoff.project_id != project_id {
        return Err("coordinator returned a handoff for another project".into());
    }
    validate_coordinate("repository owner", &handoff.source.repository.owner)?;
    validate_coordinate("repository name", &handoff.source.repository.name)?;
    if handoff.source.default_branch.is_empty()
        || handoff.source.default_branch.len() > 256
        || handoff.source.default_branch.contains('\0')
    {
        return Err("canonical branch is invalid".into());
    }
    if !safe_commit(&handoff.source.head_commit_id) {
        return Err("canonical head is not a valid Git object ID".into());
    }
    Ok(())
}

pub(crate) fn validate_run(run: &RunConfig) -> Result<(), String> {
    if run.open.port == 0 || !safe_service_name(&run.open.service) {
        return Err("preview open target is invalid".into());
    }
    Ok(())
}

fn safe_service_name(value: &str) -> bool {
    !value.is_empty()
        && value.len() <= 63
        && value.bytes().enumerate().all(|(index, byte)| {
            if index == 0 {
                byte.is_ascii_alphanumeric()
            } else {
                byte.is_ascii_alphanumeric() || matches!(byte, b'_' | b'.' | b'-')
            }
        })
}

/// Coordinator record IDs such as work orders and checkouts, which may contain
/// uppercase letters.
fn validate_record_id(name: &str, value: &str) -> Result<(), String> {
    if value.is_empty()
        || value.len() > 128
        || !value
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || b"_-".contains(&byte))
        || !value.as_bytes()[0].is_ascii_alphanumeric()
    {
        return Err(format!("{name} is invalid"));
    }
    Ok(())
}

pub(crate) fn validate_identifier(name: &str, value: &str) -> Result<(), String> {
    if value.is_empty()
        || value.len() > 80
        || !value
            .bytes()
            .all(|byte| byte.is_ascii_lowercase() || byte.is_ascii_digit() || b"_-".contains(&byte))
        || !value.as_bytes()[0].is_ascii_alphanumeric()
    {
        return Err(format!("{name} is invalid"));
    }
    Ok(())
}

fn validate_coordinate(name: &str, value: &str) -> Result<(), String> {
    if value.is_empty()
        || value.len() > 128
        || matches!(value, "." | "..")
        || !value
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'.' | b'_' | b'-'))
    {
        return Err(format!("{name} is invalid"));
    }
    Ok(())
}

pub(crate) fn safe_commit(value: &str) -> bool {
    matches!(value.len(), 40 | 64)
        && value
            .bytes()
            .all(|byte| byte.is_ascii_hexdigit() && !byte.is_ascii_uppercase())
}

pub(crate) fn parse_published_port(output: &str) -> Result<u16, String> {
    output
        .lines()
        .find_map(|line| {
            line.trim()
                .strip_prefix("127.0.0.1:")
                .and_then(|port| port.parse().ok())
        })
        .ok_or_else(|| "Docker did not publish the preview port on loopback".to_string())
}

fn run_checked(command: &mut Command, action: &str) -> Result<(), String> {
    let output = command.output().map_err(|e| format!("{action}: {e}"))?;
    if output.status.success() {
        Ok(())
    } else {
        Err(format!(
            "{action}: {}",
            bounded(&String::from_utf8_lossy(&output.stderr))
        ))
    }
}

pub(crate) fn bounded(value: &str) -> String {
    value.chars().take(4000).collect()
}

#[cfg(test)]
mod tests {

    #[test]
    fn an_app_paused_for_a_backup_is_not_taken_for_stopped() {
        let paused = [ps("web", "paused", 0), ps("db", "paused", 0)];
        assert!(open_service_alive(&paused, "web"));
        assert_eq!(stack_problem(&paused, "web"), None);
        assert!(open_service_alive(&[ps("web", "running", 0)], "web"));
        // Gone, or stopped: that is a failure still.
        assert!(!open_service_alive(&[ps("db", "running", 0)], "web"));
        assert!(!open_service_alive(&[ps("web", "exited", 0)], "web"));
        assert!(!open_service_alive(&[ps("web", "created", 0)], "web"));
    }

    #[test]
    fn a_stopped_container_says_why_first() {
        let service = |name: &str, state: &str, exit_code: i64, logs: &str| ServiceEvidence {
            service: name.into(),
            state: state.into(),
            exit_code,
            health: String::new(),
            logs: logs.into(),
        };
        let stopped = stopped_services(&[
            service("api", "created", 0, ""),
            service(
                "credentials-init",
                "exited",
                1,
                "credentials-init: Existing SQL Server database without credentials failed.",
            ),
            service("mssql-init", "exited", 0, "done"),
            service("worker", "exited", 2, ""),
            service(
                "api",
                "restarting",
                0,
                "Cannot lock composition import FRIDA 5.5",
            ),
        ]);
        assert_eq!(
            stopped,
            "credentials-init exited with 1:\ncredentials-init: Existing SQL Server database without credentials failed.\n\nworker exited with 2.\n\napi keeps restarting:\nCannot lock composition import FRIDA 5.5"
        );
        assert_eq!(stopped_services(&[service("api", "running", 0, "up")]), "");
    }
    use super::*;

    #[test]
    fn a_prune_of_closed_sessions_keeps_the_deployment() {
        let kept = kept_projects("prj_todo", &["fea_open".to_string()]).unwrap();
        let named = |id: &str| preview_compose::project_name(id).unwrap();
        assert!(kept.contains(&named("prj_todo-live")));
        assert!(kept.contains(&named("prj_todo-fea_open")));
        assert!(!kept.contains(&named("prj_todo-fea_closed")));
    }

    #[test]
    fn a_failure_is_reported_once_per_commit_and_error() {
        let preview = "prj_report_once#canonical";
        assert!(first_report(preview, "abc", "web exited"));
        assert!(!first_report(preview, "abc", "web exited"));
        assert!(first_report(preview, "abc", "api exited"));
        assert!(first_report(preview, "def", "api exited"));
        assert!(first_report(
            "prj_report_once#deployment",
            "def",
            "api exited"
        ));
    }

    #[test]
    fn the_real_app_is_a_stack_apart_from_the_preview() {
        // Reset data removes the preview's Compose project, never the
        // deployment's, which is the real app on this computer (H7).
        assert_ne!(
            deployment_key("prj_todo").unwrap(),
            preview_key("prj_todo", None).unwrap()
        );
        assert_eq!(
            preview_compose::project_name(&deployment_compose_id("prj_todo")).unwrap(),
            "commitarium-preview-prj_todo-live"
        );
        assert_eq!(
            preview_compose::project_name("prj_todo").unwrap(),
            "commitarium-preview-prj_todo"
        );
    }

    #[test]
    fn only_a_deployment_that_fails_is_reported_down() {
        let deployed = deployment_key("prj_todo").unwrap();
        assert_eq!(deployed_project(&deployed), Some("prj_todo"));
        assert_eq!(
            deployed_project(&preview_key("prj_todo", None).unwrap()),
            None
        );
        assert_eq!(
            deployed_project(&preview_key("prj_todo", Some("fea_open")).unwrap()),
            None
        );
    }

    #[test]
    fn a_preview_is_up_while_it_starts_or_runs() {
        let status = |state| PreviewStatus {
            project_id: "prj_todo".into(),
            target: PreviewTarget::Deployment { commit_id: None },
            commit_id: "abc".into(),
            state,
            urls: Vec::new(),
            error: None,
            services: Vec::new(),
            page: true,
        };
        assert!(status(PreviewState::Starting).is_up());
        assert!(status(PreviewState::Running).is_up());
        assert!(!status(PreviewState::Failed).is_up());
        assert!(!status(PreviewState::Stopped).is_up());
    }

    fn deployment(commit: &str, state: PreviewState) -> PreviewStatus {
        PreviewStatus {
            project_id: "prj_todo".into(),
            target: PreviewTarget::Deployment { commit_id: None },
            commit_id: commit.into(),
            state,
            urls: vec![PreviewUrl {
                service: "web".into(),
                url: "http://127.0.0.1:49152".into(),
                open: true,
            }],
            error: None,
            services: Vec::new(),
            page: true,
        }
    }

    fn stack(name: &str) -> ComposeRuntime {
        ComposeRuntime {
            project_name: name.into(),
            compose_file: PathBuf::from("/nonexistent/compose.json"),
            environment_file: PathBuf::from("/nonexistent/env"),
            source_root: PathBuf::from("/nonexistent"),
            shared: None,
        }
    }

    /// A deployment's serving version stays while the new one builds, and
    /// comes back when the new one does not build (PRODUCTION_BUILDS_PLAN.md,
    /// P4).
    #[test]
    fn a_deploy_keeps_the_serving_version_until_the_new_one_is_built() {
        let manager = PreviewManager::default();
        let key = deployment_key("prj_todo").unwrap();
        let first = manager
            .begin(&key, deployment("aaa", PreviewState::Starting))
            .unwrap();
        assert!(manager.attach(&key, first, stack("serving")));
        assert!(manager.running(&key, first, Vec::new(), true).is_some());

        // The new version does not build: the serving one is back.
        let (second, replaced) = manager
            .begin_keeping(&key, deployment("bbb", PreviewState::Starting))
            .unwrap();
        assert!(replaced.is_none());
        // While it builds, visitors still reach the serving version.
        assert_eq!(
            deployment_serving(&manager, "prj_todo")
                .unwrap()
                .unwrap()
                .commit_id(),
            "aaa"
        );
        let (kept, runtime, failed) = manager.reinstate(&key, second, "no build").unwrap();
        assert_eq!(kept.commit_id(), "aaa");
        assert_eq!(runtime.project_name, "serving");
        assert_eq!(failed.commit_id(), "bbb");
        assert_eq!(failed.state, PreviewState::Failed);
        assert_eq!(manager.status(&key).unwrap().unwrap().commit_id(), "aaa");

        // A newer deploy while one builds keeps the same serving version; it
        // is handed over only once the newest is built.
        let (third, _) = manager
            .begin_keeping(&key, deployment("ccc", PreviewState::Starting))
            .unwrap();
        let (fourth, replaced) = manager
            .begin_keeping(&key, deployment("ddd", PreviewState::Starting))
            .unwrap();
        assert!(replaced.is_none());
        assert!(manager.take_kept(&key, third).is_none());
        assert_eq!(
            manager.take_kept(&key, fourth).unwrap().project_name,
            "serving"
        );
        assert!(manager.reinstate(&key, fourth, "late").is_none());

        // A deploy that already replaced the serving one and still starts
        // is handed back to be taken down before the next one builds.
        assert!(manager.attach(&key, fourth, stack("starting")));
        let (_, replaced) = manager
            .begin_keeping(&key, deployment("eee", PreviewState::Starting))
            .unwrap();
        assert_eq!(replaced.unwrap().project_name, "starting");
    }

    #[test]
    fn stopping_a_deploy_that_builds_takes_the_serving_version_down() {
        let manager = PreviewManager::default();
        let key = deployment_key("prj_todo").unwrap();
        let first = manager
            .begin(&key, deployment("aaa", PreviewState::Starting))
            .unwrap();
        assert!(manager.attach(&key, first, stack("serving")));
        manager.running(&key, first, Vec::new(), true).unwrap();
        let (building, _) = manager
            .begin_keeping(&key, deployment("bbb", PreviewState::Starting))
            .unwrap();
        let stopped = manager.stop(&key).unwrap().unwrap();
        assert_eq!(stopped.runtime.unwrap().project_name, "serving");
        assert!(!manager.active(&key, building, PreviewState::Starting));
        assert!(manager.take_kept(&key, building).is_none());
    }

    #[test]
    fn session_previews_have_their_own_keys_and_compose_projects() {
        assert_eq!(preview_key("prj_abc", None).unwrap(), "prj_abc");
        assert_eq!(
            preview_key("prj_abc", Some("fea_QX2Z")).unwrap(),
            "prj_abc#fea_QX2Z"
        );
        assert!(preview_key("prj_abc", Some("../fea")).is_err());
        let compose_id = session_compose_id("prj_abc", "fea_QX2Z");
        assert_eq!(compose_id, "prj_abc-fea_qx2z");
        assert_eq!(
            preview_compose::project_name(&compose_id).unwrap(),
            "commitarium-preview-prj_abc-fea_qx2z"
        );
    }

    #[test]
    fn published_ports_must_be_ipv4_loopback_host_ports() {
        assert_eq!(parse_published_port("127.0.0.1:49152\n").unwrap(), 49152);
        assert!(parse_published_port("0.0.0.0:49152").is_err());
        assert!(parse_published_port("not a mapping").is_err());
    }

    #[test]
    fn only_a_servers_deployment_keeps_its_production_settings() {
        use preview_compose::RunsAs;
        assert_eq!(runs_as(true, true), RunsAs::Deployment);
        // The real app on this computer opens over plain http in a window.
        assert_eq!(runs_as(true, false), RunsAs::Preview);
        assert_eq!(runs_as(false, true), RunsAs::Preview);
        assert_eq!(runs_as(false, false), RunsAs::Preview);
    }

    #[test]
    fn run_validation_matches_the_coordinator_contract() {
        assert!(validate_run(&RunConfig {
            open: RunOpen {
                service: "web.v2_api-1".into(),
                port: 5173,
            }
        })
        .is_ok());
        assert!(validate_run(&RunConfig {
            open: RunOpen {
                service: "bad service".into(),
                port: 5173,
            }
        })
        .is_err());
        assert!(validate_run(&RunConfig {
            open: RunOpen {
                service: "web".into(),
                port: 0,
            }
        })
        .is_err());
    }

    fn ps(service: &str, state: &str, exit_code: i64) -> ComposeServiceState {
        ComposeServiceState {
            service: service.into(),
            state: state.into(),
            exit_code,
            health: String::new(),
        }
    }

    #[test]
    fn a_stopped_container_is_named_with_its_exit_code() {
        let running = [ps("web", "running", 0), ps("migrate", "exited", 0)];
        assert_eq!(stack_problem(&running, "web"), None);
        let crashed = [ps("web", "running", 0), ps("api", "exited", 1)];
        assert_eq!(
            stack_problem(&crashed, "web").as_deref(),
            Some("the preview service \"api\" exited with code 1")
        );
        let restarting = [ps("api", "restarting", 2)];
        assert_eq!(
            stack_problem(&restarting, "web").as_deref(),
            Some("the preview service \"api\" keeps restarting (exit code 2)")
        );
        let open_done = [ps("web", "exited", 0)];
        assert_eq!(
            stack_problem(&open_done, "web").as_deref(),
            Some("the preview open service \"web\" stopped")
        );
    }

    #[test]
    fn evidence_keeps_one_entry_per_service_and_the_last_log_lines() {
        let kept = dedupe_services(vec![
            ps("api", "running", 0),
            ps("web", "running", 0),
            ps("api", "exited", 3),
        ]);
        assert_eq!(kept, vec![ps("api", "exited", 3), ps("web", "running", 0)]);
        let logs = (1..=100)
            .map(|n| format!("line {n}"))
            .collect::<Vec<_>>()
            .join("\n");
        let tail = last_lines(&logs, EVIDENCE_LOG_LINES);
        assert!(tail.starts_with("line 41\n") && tail.ends_with("line 100\n"));
        assert_eq!(last_lines("", 60), "");
        assert!(last_lines(&"é".repeat(20_000), 60).len() <= 16 * 1024 + 1);
    }

    #[test]
    fn compose_ps_reads_health_and_the_open_port() {
        let output = r#"{"Service":"db","State":"running","ExitCode":0,"Health":"starting"}"#;
        assert_eq!(parse_compose_ps(output).unwrap()[0].health, "starting");
        let url = PreviewUrl {
            service: "web".into(),
            url: "http://127.0.0.1:49153".into(),
            open: true,
        };
        assert_eq!(url.open_port(), Some(49153));
        assert_eq!(PreviewUrl { open: false, ..url }.open_port(), None);
    }

    #[test]
    fn compose_ps_accepts_array_and_line_delimited_json() {
        let array = r#"[{"Service":"web","State":"running","ExitCode":0}]"#;
        assert_eq!(parse_compose_ps(array).unwrap()[0].service, "web");
        let lines = "{\"Service\":\"web\",\"State\":\"running\",\"ExitCode\":0}\n{\"Service\":\"job\",\"State\":\"exited\",\"ExitCode\":0}\n";
        assert_eq!(parse_compose_ps(lines).unwrap().len(), 2);
    }

    #[test]
    fn destructive_cleanup_uses_explicit_compose_flags() {
        assert_eq!(
            compose_down_args(false, false),
            ["down", "--remove-orphans"]
        );
        assert_eq!(
            compose_down_args(true, false),
            ["down", "--remove-orphans", "-v"]
        );
        assert_eq!(
            compose_down_args(true, true),
            ["down", "--remove-orphans", "-v", "--rmi", "local"]
        );
    }

    #[test]
    fn compose_port_uses_a_bare_port_and_explicit_protocol_flag() {
        assert_eq!(
            compose_port_args("tcp", "frontend", "5173"),
            ["port", "--protocol", "tcp", "frontend", "5173"]
        );
    }
}
