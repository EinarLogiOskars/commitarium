//! The host's HTTP API, on loopback. A port here is open to every local
//! process and any page that can reach it, so every route sits behind one
//! check (`Access::allows`): the exact Host, a known Origin, and the launch's
//! token. No route answers without it, no body is read before it, and no CORS
//! header is ever sent.
//!
//! Bodies can hold passwords and API keys, so they are never logged, and a
//! body that cannot be read is refused without repeating any of it. An error
//! answers `{"error": message}`, with the work's own message unchanged.

use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use std::io::{Cursor, Read, Write};
use std::path::PathBuf;
use std::sync::mpsc::RecvTimeoutError;
use std::sync::Arc;
use std::thread;
use std::time::Duration;
use tiny_http::{Header, Method, Request, Response, Server};
use tokio::sync::RwLock;
use zeroize::Zeroizing;

use crate::cli_updates::{self, CliUpdater};
use crate::deployments::Deployments;
use crate::events::{Bus, Events};
use crate::preview::{self, PreviewManager, PreviewTarget};
use crate::profiles::{self, ProfileManager};
use crate::publishing::{Access as PublishAccess, Publishing};
use crate::runtime::block_on;
use crate::server_backups::{ServerBackups, Stack};
use crate::{bootstrap, disk, docker, preview_check, server_facts};

/// How often a quiet stream proves it is alive, and notices a client has gone.
const KEEP_ALIVE: Duration = Duration::from_secs(15);
/// Raised when an app and a host of different versions can no longer work
/// together (`compat.rs`). A client that does not match still reaches
/// `/v1/version` and `/v1/host/update`, whose shapes stay stable for good.
pub use crate::compat::{API_VERSION, MIN_CLIENT_API};
/// How often a service looks at its stack, and how long it waits before
/// starting it again.
const STACK_RETRY: Duration = Duration::from_secs(30);
/// How many looks in a row must find the stack down before a service starts
/// it again: a stack being started or updated is down for a moment too.
const STACK_DOWN_LOOKS: u32 = 2;
/// More than any request needs: the longest is a project's open sessions.
pub const MAX_BODY: usize = 1024 * 1024;

/// What the host is told at launch, over stdin, so it never shows in a
/// process listing.
#[derive(Deserialize, Serialize)]
pub struct Launch {
    pub token: String,
    pub origins: Vec<String>,
    pub data_dir: PathBuf,
}

/// The host's first and only line on stdout: where it listens and what it is.
#[derive(Debug, Deserialize, PartialEq, Serialize)]
pub struct Ready {
    pub port: u16,
    pub version: String,
}

/// What every request can reach: all the host's state. Only this process
/// holds it, so a request from any client sees the same logins and previews.
pub struct Shared {
    data_dir: PathBuf,
    bus: Bus,
    events: Events,
    profiles: ProfileManager,
    previews: PreviewManager,
    deployments: Deployments,
    publishing: Publishing,
    /// The deploy page's versions, kept between its polls.
    versions: crate::deploy_page::VersionsCache,
    backups: ServerBackups,
    updater: Arc<CliUpdater>,
    /// Held for writing until leftovers are swept, because a sweep removes
    /// any preview, and one started during it would be taken for a leftover.
    swept: Arc<RwLock<()>>,
    /// The gateway and its port, on a headless host only.
    #[cfg(unix)]
    gateway: std::sync::OnceLock<(Arc<crate::gateway::Gateway>, u16)>,
    /// Wakes the server's facts to be sent again (`server_facts.rs`).
    facts: server_facts::Nudge,
    /// How the stack's start went, on a server whose host starts it.
    stack: std::sync::Mutex<StackState>,
    /// Whether the stack is meant to be up: not after its user stopped it,
    /// until they start it again. A server keeps it up while this holds.
    stack_wanted: Arc<std::sync::atomic::AtomicBool>,
}

/// How a server's own start of its stack went (THIN_CLIENT_PLAN.md, T2): an
/// app attaching waits on it rather than starting the stack itself. On this
/// computer the app starts the stack, and this stays `starting`.
#[derive(Clone, Debug, PartialEq, Serialize)]
#[serde(tag = "state", rename_all = "lowercase")]
pub enum StackState {
    Starting,
    Ready,
    /// The last start failed; the host keeps trying.
    Failed {
        error: String,
    },
}

impl Shared {
    pub fn new(data_dir: PathBuf, bus: Bus) -> Self {
        let shared = Self {
            deployments: Deployments::new(&data_dir),
            publishing: Publishing::new(&data_dir),
            versions: Default::default(),
            backups: ServerBackups::new(&data_dir),
            data_dir,
            events: Events::new(bus.clone()),
            bus,
            profiles: ProfileManager::new(),
            previews: PreviewManager::default(),
            updater: Arc::default(),
            swept: Arc::default(),
            #[cfg(unix)]
            gateway: std::sync::OnceLock::new(),
            facts: server_facts::Nudge::default(),
            stack: std::sync::Mutex::new(StackState::Starting),
            stack_wanted: Arc::new(std::sync::atomic::AtomicBool::new(true)),
        };
        // An agent that signs in gets its worker with the rest of the stack,
        // and the work waiting on its login continues, with or without an
        // app (THIN_CLIENT_PLAN.md, T2).
        let (events, profiles, updater) = (
            shared.events.clone(),
            shared.profiles.clone(),
            shared.updater.clone(),
        );
        shared.profiles.when_connected(move |agent| {
            let (events, profiles, updater) = (events.clone(), profiles.clone(), updater.clone());
            let agent = agent.to_string();
            thread::spawn(move || {
                if let Err(error) = block_on(docker::stack_up(events, &profiles, &updater)) {
                    eprintln!("[host] start the stack after {agent} signed in: {error}");
                }
                // Even when the stack did not start: the agents list then
                // drops its "needs sign-in".
                tell_logged_in(&agent);
            });
        });
        shared
    }

    pub(crate) fn profiles(&self) -> &ProfileManager {
        &self.profiles
    }

    /// What Mayka is told about the server, or that there is none.
    pub(crate) fn server_facts(&self) -> Result<server_facts::Report, String> {
        if self.on_a_server().is_err() {
            return Ok(server_facts::Report::computer());
        }
        Ok(
            server_facts::Report::server(&self.publishing.overview(&self.deployments)?)?
                .with_line(self.backups.trouble()),
        )
    }

    pub(crate) fn facts_nudge(&self) -> &server_facts::Nudge {
        &self.facts
    }

    pub(crate) fn publishing(&self) -> &Publishing {
        &self.publishing
    }

    pub(crate) fn deployments_ref(&self) -> &Deployments {
        &self.deployments
    }

    pub(crate) fn versions(&self) -> &crate::deploy_page::VersionsCache {
        &self.versions
    }

    pub(crate) fn events(&self) -> Events {
        self.events.clone()
    }

    pub(crate) fn previews_ref(&self) -> &PreviewManager {
        &self.previews
    }

    /// Removes a deleted project's previews, its deployment, and their data.
    pub(crate) fn forget_project(&self, project_id: &str) -> Result<(), String> {
        self.wait_for_sweep();
        block_on(
            self.deployments
                .forget(self.events(), project_id.to_string()),
        )?;
        block_on(preview::delete_project_data(
            &self.events(),
            self.previews.clone(),
            project_id,
        ))
    }

    #[cfg(unix)]
    pub fn previews(&self) -> PreviewManager {
        self.previews.clone()
    }

    #[cfg(unix)]
    pub fn deployments(&self) -> Deployments {
        self.deployments.clone()
    }

    /// Starts again what was deployed, once leftovers are swept. Only a
    /// server keeps its deployments: an app on this computer has none.
    #[cfg(unix)]
    pub fn restore_deployments(&self) {
        self.wait_for_sweep();
        block_on(self.deployments.restore(self.events.clone()));
        self.facts.settle();
    }

    /// Keeps Caddy in step with what is published, on a server.
    #[cfg(unix)]
    pub fn keep_publishing(&self) {
        self.publishing
            .clone()
            .keep_in_sync(self.deployments.clone());
        crate::apps_page::serve(self.publishing.clone(), self.deployments.clone());
    }

    /// A backup each night, on a server: the app on this computer backs up
    /// when its user asks.
    #[cfg(unix)]
    pub fn keep_nightly_backups(self: &Arc<Self>) {
        let shared = self.clone();
        self.backups.clone().keep_nightly(move |backups| {
            shared
                .backed_up(backups.create(&shared.stack()))
                .map(|_| ())
        });
    }

    /// A backup pauses each deployed app while its data is copied, and the
    /// app runs on. Should one not have come through it, it is started
    /// again as it was, without a build; the rest are left alone. Whatever
    /// became of the backup: the apps were paused either way.
    fn backed_up<T>(&self, result: Result<T, String>) -> Result<T, String> {
        #[cfg(unix)]
        {
            self.wait_for_sweep();
            block_on(self.deployments.start_stopped(self.events.clone()));
            self.facts.settle();
        }
        result
    }

    /// A restore replaces deployed apps' data and the record of what is
    /// deployed, so they start again from it, built anew, as when the host
    /// starts.
    fn restored<T>(&self, result: Result<T, String>) -> Result<T, String> {
        #[cfg(unix)]
        self.restore_deployments();
        result
    }

    fn stack(&self) -> Stack<'_> {
        Stack {
            events: self.events.clone(),
            profiles: &self.profiles,
            updater: &self.updater,
        }
    }

    /// Publishing is for a server: an app on this computer opens in windows.
    pub(crate) fn on_a_server(&self) -> Result<(), String> {
        #[cfg(unix)]
        if self.gateway.get().is_some() {
            return Ok(());
        }
        Err("publishing works on a server only".to_string())
    }

    /// Push notifications and the devices paired right now, on a host that
    /// paired phones reach.
    pub(crate) fn push(&self) -> Option<(Arc<crate::push::Push>, Vec<String>, String)> {
        #[cfg(unix)]
        if let Some((gateway, _)) = self.gateway.get() {
            let paired = gateway
                .devices()
                .into_iter()
                .map(|device| device.fingerprint)
                .collect();
            return Some((
                gateway.push(),
                paired,
                gateway.fingerprint().unwrap_or_default(),
            ));
        }
        None
    }

    #[cfg(unix)]
    pub fn use_gateway(&self, gateway: Arc<crate::gateway::Gateway>, port: u16) {
        let _ = self.gateway.set((gateway, port));
    }

    #[cfg(unix)]
    fn gateway(&self) -> Result<&(Arc<crate::gateway::Gateway>, u16), String> {
        self.gateway
            .get()
            .ok_or_else(|| "this host takes no remote devices".to_string())
    }

    /// Clears what an earlier host left and starts the agents' CLI updates.
    /// This uses the real Docker, and never holds up the host's start. Call it
    /// once, before serving: no preview runs yet in a new host, so whatever is
    /// left is from an earlier one.
    pub fn begin_background_work(&self) {
        let Ok(sweeping) = self.swept.clone().try_write_owned() else {
            return;
        };
        let updater = self.updater.clone();
        let profiles = self.profiles.clone();
        let events = self.events.clone();
        thread::spawn(move || {
            preview::sweep_leftovers();
            profiles::sweep_login_containers();
            drop(sweeping);
            cli_updates::spawn(updater, profiles, events);
        });
    }

    /// Brings the stack up and keeps it up, for a host no app starts: at
    /// once, and again whenever it should be running and is not. Docker can
    /// come up after the service does, and a restart after a backup can fail
    /// (a full disk, say), so a failure is tried again until it works.
    /// `first_up` runs once, after the first start that worked. Never
    /// returns.
    pub fn keep_stack_running(&self, first_up: impl FnOnce()) {
        use std::sync::atomic::Ordering;
        let mut first_up = Some(first_up);
        let mut down_looks = 0;
        loop {
            // Held through a start, so a backup never stops a stack that is
            // being started, and the other way around.
            let quiet = self.backups.quiet();
            let up = first_up.is_none() && block_on(docker::coordinator_healthy());
            let look = look(
                self.stack_wanted.load(Ordering::Relaxed),
                quiet.is_none(),
                up,
                first_up.is_some(),
                down_looks,
            );
            match look {
                Look::Leave => {
                    down_looks = 0;
                    if up {
                        self.set_stack(StackState::Ready);
                    }
                }
                Look::Wait => down_looks += 1,
                Look::Start => {
                    if first_up.is_none() {
                        eprintln!("[host] the stack is down: starting it again");
                    }
                    // `wanted` is read again once the start has its turn: a
                    // stop asked for since this look wins.
                    match block_on(docker::stack_start_while(
                        self.events.clone(),
                        &self.profiles,
                        &self.updater,
                        Some(self.stack_wanted.clone()),
                    )) {
                        Ok(_) => {
                            self.set_stack(StackState::Ready);
                            down_looks = 0;
                            if let Some(first_up) = first_up.take() {
                                first_up();
                            }
                        }
                        Err(error) if error == docker::NOT_WANTED => down_looks = 0,
                        Err(error) => {
                            eprintln!("[host] the stack did not start: {error}");
                            self.set_stack(StackState::Failed { error });
                        }
                    }
                }
            }
            drop(quiet);
            thread::sleep(STACK_RETRY);
        }
    }

    /// The user stopped the stack, or started it again.
    fn want_stack(&self, wanted: bool) {
        self.stack_wanted
            .store(wanted, std::sync::atomic::Ordering::Relaxed);
    }

    fn set_stack(&self, state: StackState) {
        if let Ok(mut stack) = self.stack.lock() {
            *stack = state;
        }
    }

    fn stack_state(&self) -> Result<StackState, String> {
        self.stack
            .lock()
            .map(|stack| stack.clone())
            .map_err(|_| "the stack's state is unavailable".to_string())
    }

    pub(crate) fn wait_for_sweep(&self) {
        drop(block_on(self.swept.read()));
    }

    /// Stops what would otherwise be orphaned when the app is gone, and the
    /// deployments: on this computer the real apps stop with Commitarium, and
    /// a server starts its own again when its host starts. Their data stays.
    /// The stack is the user's to stop, so it stays up.
    pub fn stop_previews_and_logins(&self) {
        self.deployments.stop_all();
        preview::stop_all(&self.previews);
        self.profiles.shutdown();
    }
}

/// What a server does about its stack at one look.
#[derive(Debug, PartialEq)]
enum Look {
    /// It is up, or is down on purpose: stopped by its user, or for a
    /// backup or restore.
    Leave,
    /// It looks down, but may be mid-start or mid-update.
    Wait,
    Start,
}

/// `never_started`: the host has not brought the stack up yet, which it
/// does at once whatever is running, so the stack moves to this version.
fn look(wanted: bool, backing_up: bool, up: bool, never_started: bool, down_looks: u32) -> Look {
    if !wanted || backing_up {
        Look::Leave
    } else if never_started {
        Look::Start
    } else if up {
        Look::Leave
    } else if down_looks + 1 < STACK_DOWN_LOOKS {
        Look::Wait
    } else {
        Look::Start
    }
}

/// Tells the coordinator an agent signed in again, so work paused on its
/// login continues (ADR-017). Tried again for about ten minutes while the
/// coordinator does not answer; resuming twice resumes nothing more.
fn tell_logged_in(agent: &str) {
    let client = reqwest::Client::new();
    let mut wait = Duration::from_secs(1);
    let until = std::time::Instant::now() + Duration::from_secs(10 * 60);
    loop {
        // Built inside the future: the timeout needs the runtime.
        let sent = block_on(async {
            client
                .post(crate::preview::coordinator_url(&format!(
                    "/api/v1/agents/{agent}/logged-in"
                )))
                .bearer_auth(bootstrap::coordinator_token())
                .timeout(Duration::from_secs(30))
                .send()
                .await
        });
        match sent {
            Ok(response) if response.status().is_success() => return,
            Ok(response) if response.status().is_client_error() => {
                eprintln!(
                    "[host] the coordinator refused that {agent} signed in: HTTP {}",
                    response.status()
                );
                return;
            }
            _ if std::time::Instant::now() >= until => {
                eprintln!("[host] could not tell the coordinator that {agent} signed in");
                return;
            }
            _ => {
                thread::sleep(wait);
                wait = (wait * 2).min(Duration::from_secs(30));
            }
        }
    }
}

pub struct Access {
    token: String,
    origins: Vec<String>,
    host: String,
}

impl Access {
    pub fn new(launch: Launch, port: u16) -> Self {
        Self {
            token: launch.token,
            origins: launch.origins,
            host: format!("127.0.0.1:{port}"),
        }
    }

    /// `host`, `origin`, and `authorization` are the request's headers. A
    /// program sends no Origin; a page cannot leave it out, so one from
    /// elsewhere is refused even with the right token.
    pub fn allows(
        &self,
        host: Option<&str>,
        origin: Option<&str>,
        authorization: Option<&str>,
    ) -> bool {
        let known_host = host == Some(self.host.as_str());
        let known_origin = origin.is_none_or(|origin| self.origins.iter().any(|o| o == origin));
        let token = authorization
            .and_then(|value| value.strip_prefix("Bearer "))
            .unwrap_or("");
        !self.token.is_empty()
            && known_host
            && known_origin
            && same(token.as_bytes(), self.token.as_bytes())
    }
}

/// Compares without stopping at the first difference.
fn same(a: &[u8], b: &[u8]) -> bool {
    a.len() == b.len() && a.iter().zip(b).fold(0, |diff, (x, y)| diff | (x ^ y)) == 0
}

fn header<'a>(request: &'a Request, name: &'static str) -> Option<&'a str> {
    request
        .headers()
        .iter()
        .find(|header| header.field.equiv(name))
        .map(|header| header.value.as_str())
}

type Reply = Response<Cursor<Vec<u8>>>;

fn json(status: u16, body: String) -> Reply {
    let content_type = Header::from_bytes("Content-Type", "application/json")
        .expect("the content type is a valid header");
    Response::from_string(body)
        .with_status_code(status)
        .with_header(content_type)
}

fn failure(status: u16, message: &str) -> Reply {
    json(status, serde_json::json!({ "error": message }).to_string())
}

fn respond_with<T: Serialize>(result: Result<T, String>) -> Reply {
    match result.and_then(|value| serde_json::to_string(&value).map_err(|e| e.to_string())) {
        Ok(body) => json(200, body),
        Err(error) => match error_code(&error) {
            Some((status, code)) => json(
                status,
                serde_json::json!({ "error": error, "code": code }).to_string(),
            ),
            None => failure(500, &error),
        },
    }
}

/// The stable code of a refusal a client acts on, so it matches the code
/// and not the words.
fn error_code(error: &str) -> Option<(u16, &'static str)> {
    (error == crate::publishing::NO_PASSWORD).then_some((409, "needs_password"))
}

/// A query's value for `name`, as sent: the deploy page's IDs need no
/// decoding.
fn query_value<'a>(query: &'a str, name: &str) -> Option<&'a str> {
    query
        .split('&')
        .filter_map(|pair| pair.split_once('='))
        .find(|(key, _)| *key == name)
        .map(|(_, value)| value)
}

/// Runs `work` with the request's body. A parser's error can quote what it
/// read, so it stays here.
fn with_body<B: DeserializeOwned, T: Serialize>(
    body: &[u8],
    work: impl FnOnce(B) -> Result<T, String>,
) -> Reply {
    match serde_json::from_slice(body) {
        Ok(body) => respond_with(work(body)),
        Err(_) => failure(400, "the request body is not valid"),
    }
}

/// Runs `work` with the request's body, or the body's defaults when there is
/// none: for requests that once had no body, so older clients still work.
fn with_optional_body<B: DeserializeOwned + Default, T: Serialize>(
    body: &[u8],
    work: impl FnOnce(B) -> Result<T, String>,
) -> Reply {
    if body.iter().all(u8::is_ascii_whitespace) {
        return respond_with(work(B::default()));
    }
    match serde_json::from_slice::<Option<B>>(body) {
        Ok(body) => respond_with(work(body.unwrap_or_default())),
        Err(_) => failure(400, "the request body is not valid"),
    }
}

fn respond_to_get(url: &str, shared: &Shared) -> Reply {
    let (path, query) = url.split_once('?').unwrap_or((url, ""));
    match path {
        "/v1/name" => respond_with(Ok(crate::name::read(&shared.data_dir))),
        "/v1/stack/status" => respond_with(docker::stack_status()),
        "/v1/stack/state" => respond_with(shared.stack_state()),
        "/v1/docker/probe" => respond_with(Ok(docker::docker_probe())),
        "/v1/disk/space" => respond_with(disk::disk_space_probe(&shared.data_dir)),
        "/v1/profiles" => respond_with(block_on(profiles::list_profiles(&shared.profiles))),
        "/v1/deployments" => respond_with(shared.deployments.list()),
        "/v1/backups" => respond_with(shared.on_a_server().and_then(|()| shared.backups.list())),
        "/v1/backups/space" => respond_with(shared.on_a_server().map(|()| shared.backups.space())),
        "/v1/backups/underway" => respond_with(Ok(
            serde_json::json!({ "underway": shared.backups.underway() }),
        )),
        "/v1/publishing" => respond_with(
            shared
                .on_a_server()
                .and_then(|()| shared.publishing.overview(&shared.deployments)),
        ),
        "/v1/publishing/app" => match query_value(query, "project_id") {
            Some(project_id) if crate::deploy_page::valid_project_id(project_id) => {
                respond_with(shared.on_a_server().and_then(|()| {
                    crate::deploy_page::app_page(
                        &shared.publishing,
                        &shared.deployments,
                        &shared.versions,
                        project_id,
                        // `versions=kept` never waits on the coordinator,
                        // for opening an app.
                        if query_value(query, "versions") == Some("kept") {
                            crate::deploy_page::Read::Kept
                        } else {
                            crate::deploy_page::Read::Fresh
                        },
                    )
                }))
            }
            _ => failure(400, "a valid project_id is needed"),
        },
        "/v1/agents/cli-status" => respond_with(Ok(cli_updates::agent_cli_status(&shared.updater))),
        "/v1/forgejo/viewer" => respond_with(block_on(bootstrap::get_forgejo_viewer_status())),
        #[cfg(unix)]
        "/v1/host/update" => respond_with(block_on(crate::host_update::check())),
        #[cfg(unix)]
        "/v1/devices" => respond_with(shared.gateway().map(|(gateway, _)| gateway.devices())),
        _ => failure(404, "not found"),
    }
}

#[derive(Deserialize)]
struct ProfileRequest {
    profile_id: String,
}

#[derive(Deserialize)]
struct BeginLogin {
    profile_id: String,
    method: String,
}

#[derive(Deserialize)]
struct LoginCode {
    profile_id: String,
    code: String,
}

#[derive(Deserialize)]
struct ApiKey {
    profile_id: String,
    key: String,
}

#[derive(Deserialize)]
struct ProjectRequest {
    project_id: String,
}

#[derive(Deserialize)]
struct RestoreBackup {
    name: String,
}

#[derive(Deserialize)]
struct BackupSpace {
    bytes: u64,
}

#[derive(Deserialize)]
struct SetDomain {
    domain: String,
    #[serde(default)]
    records: crate::publishing::Records,
}

/// Which of the server's domains; the first when left out.
#[derive(Default, Deserialize)]
struct DomainRequest {
    #[serde(default)]
    domain: Option<String>,
}

#[derive(Deserialize)]
struct SetPlacement {
    placement: crate::publishing::Placement,
}

#[derive(Deserialize)]
struct Publish {
    project_id: String,
    name: String,
    #[serde(default)]
    access: PublishAccess,
    /// A private app's password, when set or changed.
    #[serde(default)]
    password: Option<String>,
    /// Its domain, `www` and extra addresses; each kept as it was when left
    /// out.
    #[serde(flatten)]
    placing: crate::publishing::Placing,
}

#[derive(Deserialize)]
struct SetAccess {
    project_id: String,
    access: PublishAccess,
}

/// The apps page: who may open it, or `None` to turn it off.
#[derive(Deserialize)]
struct SetAppsPage {
    access: Option<PublishAccess>,
    password: Option<String>,
    /// Its address name; `None` keeps the one it has, or `apps`.
    #[serde(default)]
    name: Option<String>,
    /// Whose page; the first domain's when left out.
    #[serde(default)]
    domain: Option<String>,
}

#[derive(Deserialize)]
struct AppsPageName {
    name: String,
    #[serde(default)]
    domain: Option<String>,
}

#[derive(Deserialize)]
struct SetReach {
    reach: crate::publishing::Reach,
}

#[derive(Deserialize)]
struct SetListed {
    project_id: String,
    listed: bool,
}

#[derive(Deserialize)]
struct SetGroups {
    project_id: String,
    groups: Vec<String>,
}

#[derive(Deserialize)]
struct SetPassword {
    project_id: String,
    password: String,
    /// Also make the app open only with this password, in the same change.
    #[serde(default)]
    make_private: bool,
}

#[derive(Deserialize)]
struct SetDefaultPassword {
    password: String,
}

#[derive(Deserialize)]
struct Deploy {
    project_id: String,
    /// The head of the default branch when absent.
    #[serde(default)]
    commit_id: Option<String>,
}

#[derive(Deserialize)]
struct StartPreview {
    project_id: String,
    target: PreviewTarget,
}

#[derive(Deserialize)]
struct PreviewRequest {
    project_id: String,
    feature_id: Option<String>,
}

#[derive(Deserialize)]
struct PreviewCheck {
    check_id: String,
}

#[cfg(unix)]
#[derive(Deserialize)]
struct RevokeDevice {
    device: String,
}

#[derive(Deserialize)]
struct ViewerPassword {
    password: String,
}

#[derive(serde::Deserialize)]
struct NewName {
    name: String,
}

fn respond_to_post(path: &str, body: &[u8], shared: &Shared) -> Reply {
    let events = || shared.events.clone();
    let logins = &shared.profiles;
    let previews = &shared.previews;
    match path {
        "/v1/name" => with_body(body, |new: NewName| {
            crate::name::write(&shared.data_dir, &new.name)
        }),
        #[cfg(unix)]
        "/v1/host/update" => respond_with(
            shared
                .gateway()
                .and_then(|_| block_on(crate::host_update::install())),
        ),
        #[cfg(unix)]
        "/v1/pairing/open" => respond_with(
            shared
                .gateway()
                .and_then(|(gateway, port)| gateway.open_pairing(*port)),
        ),
        #[cfg(unix)]
        "/v1/devices/revoke" => with_body(body, |revoke: RevokeDevice| {
            shared
                .gateway()
                .and_then(|(gateway, _)| gateway.revoke(&revoke.device))
        }),
        "/v1/stack/start" => {
            shared.want_stack(true);
            respond_with(block_on(docker::stack_start(
                events(),
                logins,
                &shared.updater,
            )))
        }
        "/v1/stack/up" => {
            shared.want_stack(true);
            respond_with(block_on(docker::stack_up(
                events(),
                logins,
                &shared.updater,
            )))
        }
        // Stopped on purpose: a server leaves it down until it is started.
        "/v1/stack/down" => {
            shared.want_stack(false);
            respond_with(block_on(docker::stack_down()))
        }
        "/v1/stack/update" => {
            shared.want_stack(true);
            respond_with(block_on(docker::stack_update(
                events(),
                logins,
                &shared.updater,
            )))
        }

        "/v1/profiles/login/begin" => with_body(body, |login: BeginLogin| {
            profiles::begin_login(events(), logins, login.profile_id, login.method)
        }),
        "/v1/profiles/login/code" => with_body(body, |login: LoginCode| {
            profiles::submit_login_code(logins, login.profile_id, login.code)
        }),
        "/v1/profiles/login/key" => with_body(body, |login: ApiKey| {
            profiles::submit_api_key(events(), logins, login.profile_id, login.key)
        }),
        "/v1/profiles/login/cancel" => with_body(body, |login: ProfileRequest| {
            profiles::cancel_login(events(), logins, login.profile_id)
        }),
        "/v1/profiles/verify" => with_body(body, |profile: ProfileRequest| {
            block_on(profiles::verify_profile(logins, profile.profile_id))
        }),
        "/v1/profiles/disconnect" => with_body(body, |profile: ProfileRequest| {
            block_on(profiles::disconnect_profile(logins, profile.profile_id))
        }),
        "/v1/profiles/shutdown" => {
            logins.shutdown();
            respond_with(Ok(()))
        }

        "/v1/deployments/deploy" => with_body(body, |deploy: Deploy| {
            shared.wait_for_sweep();
            block_on(
                shared
                    .deployments
                    .deploy(events(), deploy.project_id, deploy.commit_id),
            )
        }),
        "/v1/deployments/stop" => with_body(body, |stop: ProjectRequest| {
            block_on(shared.deployments.stop(events(), stop.project_id))
        }),
        // The real app on this computer: the deployment, kept on the default
        // branch's head (HELPERS_PLAN.md, H7).
        "/v1/deployments/follow" => with_body(body, |follow: ProjectRequest| {
            shared.wait_for_sweep();
            block_on(shared.deployments.follow_head(events(), follow.project_id))
        }),
        "/v1/backups/create" => respond_with(
            shared
                .on_a_server()
                .and_then(|()| shared.backed_up(shared.backups.create(&shared.stack()))),
        ),
        "/v1/backups/space" => with_body(body, |asked: BackupSpace| {
            shared.on_a_server()?;
            shared.backups.set_space(asked.bytes)
        }),
        "/v1/backups/restore" => with_body(body, |asked: RestoreBackup| {
            shared.on_a_server()?;
            shared.restored(shared.backups.restore(&shared.stack(), &asked.name))
        }),
        "/v1/publishing/domain" => with_body(body, |set: SetDomain| {
            shared.on_a_server()?;
            shared.publishing.set_domain(&set.domain, set.records)
        }),
        "/v1/publishing/add-domain" => with_body(body, |set: SetDomain| {
            shared.on_a_server()?;
            shared.publishing.add_domain(&set.domain, set.records)
        }),
        "/v1/publishing/remove-domain" => with_optional_body(body, |asked: DomainRequest| {
            shared.on_a_server()?;
            shared.publishing.remove_domain(asked.domain.as_deref())
        }),
        "/v1/publishing/placement" => with_body(body, |set: SetPlacement| {
            shared.on_a_server()?;
            shared.publishing.set_placement(set.placement)
        }),
        "/v1/publishing/publish" => with_body(body, |publish: Publish| {
            shared.on_a_server()?;
            shared.publishing.publish(
                &publish.project_id,
                &publish.name,
                publish.access,
                publish.password.as_deref(),
                publish.placing,
            )
        }),
        "/v1/publishing/password" => with_body(body, |set: SetPassword| {
            shared.on_a_server()?;
            shared
                .publishing
                .set_app_password(&set.project_id, &set.password, set.make_private)
        }),
        "/v1/publishing/access" => with_body(body, |set: SetAccess| {
            shared.on_a_server()?;
            shared.publishing.set_access(&set.project_id, set.access)
        }),
        "/v1/publishing/groups" => with_body(body, |set: SetGroups| {
            shared.on_a_server()?;
            shared.publishing.set_groups(&set.project_id, &set.groups)
        }),
        "/v1/publishing/sign-in" => with_body(body, |asked: crate::sign_in::Connect| {
            shared.on_a_server()?;
            shared.publishing.connect_sign_in(asked)
        }),
        "/v1/publishing/authentik/install" => with_optional_body(body, |asked: DomainRequest| {
            shared.on_a_server()?;
            shared.publishing.install_authentik(asked.domain.as_deref())
        }),
        "/v1/publishing/authentik/password" => respond_with(
            shared
                .on_a_server()
                .and_then(|()| shared.publishing.authentik_password()),
        ),
        "/v1/publishing/sign-in/disconnect" => with_optional_body(body, |asked: DomainRequest| {
            shared.on_a_server()?;
            shared
                .publishing
                .disconnect_sign_in(asked.domain.as_deref())
        }),
        "/v1/publishing/reveal" => with_body(body, |asked: ProjectRequest| {
            shared.on_a_server()?;
            shared.publishing.app_password(&asked.project_id)
        }),
        "/v1/publishing/apps-page" => with_body(body, |set: SetAppsPage| {
            shared.on_a_server()?;
            shared.publishing.set_apps_page(
                set.domain.as_deref(),
                set.access,
                set.password.as_deref(),
                set.name.as_deref(),
            )
        }),
        "/v1/publishing/apps-page/check" => with_body(body, |asked: AppsPageName| {
            shared.on_a_server()?;
            shared
                .publishing
                .check_apps_page_name(asked.domain.as_deref(), &asked.name)
        }),
        "/v1/publishing/default-password" => with_body(body, |set: SetDefaultPassword| {
            shared.on_a_server()?;
            shared.publishing.set_default_password(&set.password)
        }),
        "/v1/publishing/default-password/reveal" => respond_with(
            shared
                .on_a_server()
                .and_then(|()| shared.publishing.default_password()),
        ),
        "/v1/publishing/apps-page/reveal" => with_optional_body(body, |asked: DomainRequest| {
            shared.on_a_server()?;
            shared
                .publishing
                .apps_page_password(asked.domain.as_deref())
        }),
        "/v1/publishing/reach" => with_body(body, |set: SetReach| {
            shared.on_a_server()?;
            shared.publishing.set_reach(set.reach)
        }),
        "/v1/publishing/listed" => with_body(body, |set: SetListed| {
            shared.on_a_server()?;
            shared.publishing.set_listed(&set.project_id, set.listed)
        }),
        "/v1/publishing/unpublish" => with_body(body, |asked: ProjectRequest| {
            shared.on_a_server()?;
            shared.publishing.unpublish(&asked.project_id)
        }),
        "/v1/previews/start" => with_body(body, |start: StartPreview| {
            if matches!(start.target, PreviewTarget::Deployment { .. }) {
                return Err("deploy through /v1/deployments/deploy".to_string());
            }
            shared.wait_for_sweep();
            block_on(preview::start_preview(
                events(),
                previews,
                start.project_id,
                start.target,
            ))
        }),
        "/v1/previews/stop" => with_body(body, |stop: PreviewRequest| {
            block_on(preview::stop_preview(
                events(),
                previews,
                stop.project_id,
                stop.feature_id,
            ))
        }),
        "/v1/previews/reset" => with_body(body, |reset: ProjectRequest| {
            block_on(preview::reset_preview_data(
                events(),
                previews,
                reset.project_id,
            ))
        }),
        "/v1/previews/status" => with_body(body, |asked: PreviewRequest| {
            preview::get_preview_status(previews, asked.project_id, asked.feature_id)
        }),
        "/v1/previews/logs" => with_body(body, |asked: PreviewRequest| {
            block_on(preview::get_preview_logs(
                previews,
                asked.project_id,
                asked.feature_id,
            ))
        }),
        "/v1/previews/stop-all" => {
            preview::stop_all(previews);
            respond_with(Ok(()))
        }

        "/v1/preview-check/run" => with_body(body, |check: PreviewCheck| {
            shared.wait_for_sweep();
            block_on(preview_check::run_preview_check(check.check_id))
        }),

        "/v1/forgejo/viewer" => with_body(body, |viewer: ViewerPassword| {
            block_on(bootstrap::configure_forgejo_viewer(viewer.password))
        }),
        _ => failure(404, "not found"),
    }
}

/// Reads no more than `MAX_BODY`, whatever the request claims. `None` means
/// there was more. A key can pass through here, so the bytes do not stay.
fn read_body(request: &mut Request) -> Option<Zeroizing<Vec<u8>>> {
    let claimed = request.body_length().unwrap_or(0);
    if claimed > MAX_BODY {
        return None;
    }
    let mut body = Zeroizing::new(Vec::with_capacity(claimed));
    request
        .as_reader()
        .take(MAX_BODY as u64 + 1)
        .read_to_end(&mut body)
        .ok()?;
    (body.len() <= MAX_BODY).then_some(body)
}

/// Writes straight to the socket, because a response body is buffered and an
/// update must leave at once. Ends when the client goes.
fn stream_events(request: Request, events: &Bus) {
    let updates = events.subscribe();
    let mut client = request.into_writer();
    let start = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\
                 Cache-Control: no-store\r\nConnection: close\r\n\r\n: connected\n\n";
    let mut sent = client
        .write_all(start.as_bytes())
        .and_then(|()| client.flush());
    while sent.is_ok() {
        let frame = match updates.recv_timeout(KEEP_ALIVE) {
            Ok(frame) => frame,
            Err(RecvTimeoutError::Timeout) => ": keep-alive\n\n".to_string(),
            Err(RecvTimeoutError::Disconnected) => return,
        };
        sent = client
            .write_all(frame.as_bytes())
            .and_then(|()| client.flush());
    }
}

fn answer(request: &mut Request, shared: &Shared) -> Reply {
    let path = request.url().to_string();
    match request.method() {
        // Kept stable for good: how a client learns whether it can work here.
        Method::Get if path.split('?').next() == Some("/v1/version") => respond_with(Ok(
            crate::compat::answer(header(request, crate::compat::CLIENT_HEADER)),
        )),
        Method::Get => respond_to_get(&path, shared),
        Method::Post => match read_body(request) {
            Some(body) => {
                let reply = respond_to_post(&path, &body, shared);
                // What the server's facts say may have changed.
                if path.starts_with("/v1/publishing/") || path.starts_with("/v1/deployments/") {
                    shared.facts.nudge();
                }
                reply
            }
            None => failure(413, "the request is too large"),
        },
        _ => failure(405, "method not allowed"),
    }
}

/// Serves requests, each on its own thread, because Docker can be slow and
/// some work takes minutes as one long request.
pub fn serve(server: Server, access: Access, shared: Arc<Shared>) {
    let access = Arc::new(access);
    for mut request in server.incoming_requests() {
        let access = access.clone();
        let shared = shared.clone();
        thread::spawn(move || {
            let allowed = access.allows(
                header(&request, "Host"),
                header(&request, "Origin"),
                header(&request, "Authorization"),
            );
            if !allowed {
                let _ = request.respond(failure(401, "unauthorized"));
                return;
            }
            if *request.method() == Method::Get && request.url() == "/v1/events" {
                stream_events(request, &shared.bus);
                return;
            }
            let response = answer(&mut request, &shared);
            let _ = request.respond(response);
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_servers_stack_says_how_its_start_went() {
        assert_eq!(
            serde_json::to_value(StackState::Starting).unwrap(),
            serde_json::json!({"state": "starting"})
        );
        assert_eq!(
            serde_json::to_value(StackState::Failed {
                error: "Docker is not running".into()
            })
            .unwrap(),
            serde_json::json!({"state": "failed", "error": "Docker is not running"})
        );
        let dir = tempfile::tempdir().unwrap();
        let shared = Shared::new(dir.path().to_path_buf(), Bus::default());
        assert_eq!(shared.stack_state().unwrap(), StackState::Starting);
        shared.set_stack(StackState::Ready);
        assert_eq!(shared.stack_state().unwrap(), StackState::Ready);
    }

    #[test]
    fn a_server_starts_its_stack_again_unless_it_is_down_on_purpose() {
        // At first: started at once, whatever is running.
        assert_eq!(look(true, false, false, true, 0), Look::Start);
        // Up: left alone.
        assert_eq!(look(true, false, true, false, 0), Look::Leave);
        // Down, as after a backup whose restart failed: one more look, in
        // case it is mid-start, then started again, and again if that fails.
        assert_eq!(look(true, false, false, false, 0), Look::Wait);
        assert_eq!(look(true, false, false, false, 1), Look::Start);
        assert_eq!(look(true, false, false, false, 2), Look::Start);
        // Down on purpose: stopped by its user, or for a backup or restore.
        assert_eq!(look(false, false, false, false, 5), Look::Leave);
        assert_eq!(look(true, true, false, false, 5), Look::Leave);
        assert_eq!(look(true, true, false, true, 0), Look::Leave);
    }

    #[test]
    fn stopping_the_stack_says_it_is_not_wanted_until_it_is_started() {
        use std::sync::atomic::Ordering;
        let dir = tempfile::tempdir().unwrap();
        let shared = Shared::new(dir.path().to_path_buf(), Bus::default());
        assert!(shared.stack_wanted.load(Ordering::Relaxed));
        shared.want_stack(false);
        assert!(!shared.stack_wanted.load(Ordering::Relaxed));
        shared.want_stack(true);
        assert!(shared.stack_wanted.load(Ordering::Relaxed));
    }

    #[test]
    fn a_missing_password_is_refused_with_a_code() {
        let reply = respond_with::<()>(Err(crate::publishing::NO_PASSWORD.to_string()));
        assert_eq!(reply.status_code().0, 409);
        let mut body = String::new();
        reply.into_reader().read_to_string(&mut body).unwrap();
        let body: serde_json::Value = serde_json::from_str(&body).unwrap();
        assert_eq!(body["code"], "needs_password");
        assert_eq!(body["error"], crate::publishing::NO_PASSWORD);
        // Any other error stays as it was.
        assert_eq!(respond_with::<()>(Err("no".into())).status_code().0, 500);
    }

    #[test]
    fn the_deploy_page_reads_its_project_from_the_query() {
        assert_eq!(query_value("project_id=prj_a", "project_id"), Some("prj_a"));
        assert_eq!(
            query_value("x=1&project_id=prj_b", "project_id"),
            Some("prj_b")
        );
        assert_eq!(query_value("x=1", "project_id"), None);
        let dir = tempfile::tempdir().unwrap();
        let shared = Shared::new(dir.path().to_path_buf(), Bus::default());
        assert_eq!(
            respond_to_get("/v1/publishing/app", &shared)
                .status_code()
                .0,
            400
        );
        assert_eq!(
            respond_to_get("/v1/publishing/app?project_id=../x", &shared)
                .status_code()
                .0,
            400
        );
        // On this computer, as /v1/publishing: a server's only.
        assert_eq!(
            respond_to_get("/v1/publishing/app?project_id=prj_a", &shared)
                .status_code()
                .0,
            500
        );
    }

    fn access() -> Access {
        Access::new(
            Launch {
                token: "secret".into(),
                origins: vec!["tauri://localhost".into()],
                data_dir: PathBuf::new(),
            },
            4000,
        )
    }

    const HOST: Option<&str> = Some("127.0.0.1:4000");
    const BEARER: Option<&str> = Some("Bearer secret");

    #[test]
    fn the_app_with_its_token_is_let_in() {
        assert!(access().allows(HOST, Some("tauri://localhost"), BEARER));
        assert!(access().allows(HOST, None, BEARER));
    }

    #[test]
    fn a_missing_or_wrong_token_is_refused() {
        assert!(!access().allows(HOST, None, None));
        assert!(!access().allows(HOST, None, Some("Bearer wrong!")));
        assert!(!access().allows(HOST, None, Some("secret")));
    }

    #[test]
    fn another_origin_is_refused_even_with_the_token() {
        assert!(!access().allows(HOST, Some("http://127.0.0.1:5000"), BEARER));
        assert!(!access().allows(HOST, Some("null"), BEARER));
    }

    #[test]
    fn a_name_rebound_to_loopback_is_refused() {
        assert!(!access().allows(Some("evil.example:4000"), None, BEARER));
        assert!(!access().allows(None, None, BEARER));
    }

    #[test]
    fn an_unconfigured_token_lets_nobody_in() {
        let access = Access::new(
            Launch {
                token: String::new(),
                origins: vec![],
                data_dir: PathBuf::new(),
            },
            4000,
        );
        assert!(!access.allows(HOST, None, Some("Bearer ")));
    }
}
