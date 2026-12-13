//! Mayka's server cards, applied here (THIN_CLIENT_PLAN.md, T1): adding a
//! domain, authentik, who may open an app, Homelab, deploying, and the apps
//! page. The coordinator keeps each card the user approved, or asked for
//! outright, as a job; it cannot reach this host, so this host asks it for
//! them over loopback with the owner token, waiting a while when there are
//! none. It claims each job, applies it, and reports what it answered, which
//! is the card's result. No app needs to be open.
//!
//! Each run of the host has its own name. A job is claimed once, by one run:
//! when this host restarts in the middle of one, the coordinator fails it
//! rather than hand it out again, so a card is never applied twice.
//!
//! On the user's computer only a deploy applies: it deploys the real app
//! here. The rest need a server, and answer so.

use std::sync::{mpsc, Arc};
use std::thread;
use std::time::Duration;

use serde::{Deserialize, Serialize};

use crate::preview::coordinator_url;
use crate::publishing::{Access, Address, Placing, Reach, Records};
use crate::runtime::block_on;
use crate::server::Shared;

/// How long the coordinator holds the request when nothing waits.
const WAIT_SECONDS: u64 = 25;
/// More than the coordinator holds it, so a quiet wait is not an error.
const REQUEST_TIMEOUT: Duration = Duration::from_secs(40);
/// How long to wait before asking again after the coordinator did not
/// answer, such as while the stack starts.
const RETRY: Duration = Duration::from_secs(10);
/// How often the host says it still applies a job.
const HEARTBEAT: Duration = Duration::from_secs(60);

const NEEDS_A_SERVER: &str =
    "This needs a server: on this computer, apps open in their own windows, and \
the real app on the Apps page runs here.";
const NEEDS_A_PROJECT: &str =
    "That needs a project: its chat, or in a workspace's chat its project_id.";

/// A job as the coordinator hands it out.
#[derive(Debug, Default, Deserialize)]
#[serde(default)]
pub struct Job {
    id: String,
    #[serde(rename = "type")]
    kind: String,
    project_id: String,
    how: String,
    domain: String,
    name: String,
    aliases: Vec<Address>,
    app: String,
    groups: Vec<String>,
    keep_address: bool,
}

/// What the host answered: the card's result.
#[derive(Debug, PartialEq, Serialize)]
pub struct Answer {
    outcome: String,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    failed: bool,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    needs_approval: bool,
}

impl Answer {
    fn done(outcome: impl Into<String>) -> Self {
        Self {
            outcome: outcome.into(),
            failed: false,
            needs_approval: false,
        }
    }

    fn refused(outcome: impl Into<String>) -> Self {
        Self {
            failed: true,
            ..Self::done(outcome)
        }
    }
}

/// The overview's apps, as far as the cards need them.
#[derive(Deserialize)]
struct Overview {
    domains: Vec<Domain>,
    apps: Vec<App>,
}

#[derive(Deserialize)]
struct Domain {
    name: String,
    authentik: bool,
}

#[derive(Clone, Deserialize)]
struct App {
    project_id: String,
    domain: String,
    name: String,
    access: Access,
    aliases: Vec<Address>,
    /// Where it opens: on Homelab a Tailscale address and port, with no
    /// domain to name it by.
    #[serde(default)]
    url: String,
}

fn overview(shared: &Shared) -> Result<Overview, String> {
    let overview = shared.publishing().overview(shared.deployments_ref())?;
    let value = serde_json::to_value(overview).map_err(|e| e.to_string())?;
    serde_json::from_value(value).map_err(|e| e.to_string())
}

/// An address as people type it: `name.domain`, or the domain itself.
fn host_of(domain: &str, name: &str) -> String {
    if name.is_empty() {
        domain.to_string()
    } else {
        format!("{name}.{domain}")
    }
}

/// Where the app opens now: its url's host, which on Homelab is the
/// Tailscale address and port even when the app keeps a domain.
fn app_host(app: &App) -> String {
    if !app.url.is_empty() {
        let url = app.url.trim_end_matches('/');
        return url
            .strip_prefix("https://")
            .or_else(|| url.strip_prefix("http://"))
            .unwrap_or(url)
            .to_string();
    }
    domain_host(app)
}

/// The app's address under its domain, whether or not it serves there now.
fn domain_host(app: &App) -> String {
    host_of(&app.domain, &app.name)
}

/// The app a set_app_access card names: by an address, or the project's own
/// when it names none.
fn find_app<'a>(apps: &'a [App], named: &str, project: &str) -> Option<&'a App> {
    let named = named.trim().to_lowercase();
    let named = named
        .strip_prefix("https://")
        .or_else(|| named.strip_prefix("http://"))
        .unwrap_or(&named);
    let wanted = named.split('/').next().unwrap_or_default();
    if wanted.is_empty() {
        return apps.iter().find(|app| app.project_id == project);
    }
    apps.iter().find(|app| {
        app_host(app) == wanted
            || domain_host(app) == wanted
            || app
                .aliases
                .iter()
                .any(|alias| host_of(&alias.domain, &alias.name) == wanted)
            || app.project_id == wanted
    })
}

/// What a deploy to the card's address changes about an app already at
/// one: the main address it moves from, and the addresses that stop working.
fn deploy_change(job: &Job, app: Option<&App>) -> (Option<String>, Vec<String>) {
    let Some(app) = app.filter(|app| !job.domain.is_empty() && !app.domain.is_empty()) else {
        return (None, Vec::new());
    };
    let main = host_of(&job.domain, &job.name);
    let mut kept = vec![main.clone()];
    kept.extend(job.aliases.iter().map(|a| host_of(&a.domain, &a.name)));
    let mut was = vec![domain_host(app)];
    was.extend(app.aliases.iter().map(|a| host_of(&a.domain, &a.name)));
    let from = (domain_host(app) != main).then(|| domain_host(app));
    let dropped = was
        .into_iter()
        .filter(|address| !kept.contains(address))
        .collect();
    (from, dropped)
}

/// Why a deploy the user did not approve by hand waits for them, or `None`
/// when it moves and drops nothing.
fn moves_an_address(job: &Job, app: Option<&App>) -> Option<String> {
    let (from, dropped) = deploy_change(job, app);
    let gone: Vec<String> = dropped
        .into_iter()
        .filter(|address| Some(address) != from.as_ref())
        .collect();
    let mut changes = Vec::new();
    if let Some(from) = from {
        changes.push(format!(
            "moves the app from {from} to {}",
            deploy_address(job)
        ));
    }
    if !gone.is_empty() {
        changes.push(format!("stops {} working", gone.join(" and ")));
    }
    (!changes.is_empty()).then(|| {
        format!(
            "This {}, so it waits for your approval.",
            changes.join(" and ")
        )
    })
}

/// The address a deploy card proposes, with its extra addresses.
fn deploy_address(job: &Job) -> String {
    std::iter::once(host_of(&job.domain, &job.name))
        .chain(job.aliases.iter().map(|a| host_of(&a.domain, &a.name)))
        .collect::<Vec<_>>()
        .join(" and ")
}

fn access_words(access: Access) -> &'static str {
    match access {
        Access::Public => "open to anyone",
        Access::Private => "behind its password",
        Access::Company => "open with company sign-in",
    }
}

fn access_of(how: &str) -> Access {
    match how {
        "public" => Access::Public,
        "company" => Access::Company,
        _ => Access::Private,
    }
}

/// Applies a job, answering what happened in plain words.
pub fn apply(shared: &Shared, job: &Job) -> Answer {
    let on_a_server = shared.on_a_server().is_ok();
    let result = match job.kind.as_str() {
        "forget_project" => forget_project(shared, job),
        "deploy_app" => deploy(shared, job, on_a_server),
        "add_domain" | "install_authentik" | "set_app_access" | "set_homelab" | "set_apps_page"
        | "list_on_apps_page"
            if !on_a_server =>
        {
            Ok(Answer::refused(NEEDS_A_SERVER))
        }
        "add_domain" => add_domain(shared, job),
        "install_authentik" => install_authentik(shared, job),
        "set_app_access" => set_app_access(shared, job),
        "set_homelab" => set_homelab(shared, job),
        "set_apps_page" => set_apps_page(shared, job),
        "list_on_apps_page" => list_on_apps_page(shared, job),
        _ => Ok(Answer::refused(
            "This is not a change the server's host makes.",
        )),
    };
    result.unwrap_or_else(Answer::refused)
}

/// A deleted project's previews, its deployment and their data go. It has
/// no card: the coordinator queues it when the project is deleted.
fn forget_project(shared: &Shared, job: &Job) -> Result<Answer, String> {
    if job.project_id.is_empty() {
        return Ok(Answer::refused(NEEDS_A_PROJECT));
    }
    shared.forget_project(&job.project_id)?;
    Ok(Answer::done(
        "Removed the project's previews, its deployment and their data.",
    ))
}

fn add_domain(shared: &Shared, job: &Job) -> Result<Answer, String> {
    let records = if job.how == "each_name" {
        Records::EachName
    } else {
        Records::Wildcard
    };
    // The first domain is set as the one domain always was.
    if overview(shared)?.domains.is_empty() {
        shared.publishing().set_domain(&job.domain, records)?;
    } else {
        shared.publishing().add_domain(&job.domain, records)?;
    }
    Ok(Answer::done(match records {
        Records::Wildcard => format!("Added: *.{} points at this server.", job.domain),
        Records::EachName => format!(
            "Added: each address at {} is checked when it is used.",
            job.domain
        ),
    }))
}

fn install_authentik(shared: &Shared, job: &Job) -> Result<Answer, String> {
    let domain = (!job.domain.is_empty()).then_some(job.domain.as_str());
    shared.publishing().install_authentik(domain)?;
    let after = overview(shared)?;
    let domain = domain
        .map(str::to_string)
        .or_else(|| after.domains.first().map(|first| first.name.clone()))
        .unwrap_or_default();
    let shared_by = after.domains.iter().filter(|d| d.authentik).count();
    Ok(Answer::done(if shared_by > 1 {
        format!(
            "authentik signs people in at {domain}. Only people in the \"{domain} people\" group in \
             authentik's admin can sign in there; the user adds them."
        )
    } else {
        format!("authentik signs people in at {domain}. The user adds people in authentik's admin.")
    }))
}

fn set_app_access(shared: &Shared, job: &Job) -> Result<Answer, String> {
    let apps = overview(shared)?.apps;
    let Some(app) = find_app(&apps, &job.app, &job.project_id) else {
        let named = if job.app.is_empty() {
            "of this project"
        } else {
            &job.app
        };
        return Ok(Answer::refused(format!(
            "No app on the server has the address {named}."
        )));
    };
    let access = access_of(&job.how);
    if let Err(error) = shared.publishing().set_access(&app.project_id, access) {
        // Never had a password: it is chosen on the app's page, not here.
        if access == Access::Private {
            return Ok(Answer::refused(
                "It needs a password first: the user sets a default app password in Settings → \
                 Server, or chooses one on the app's Deployment page, under Who can open it.",
            ));
        }
        return Err(error);
    }
    if access == Access::Company {
        shared
            .publishing()
            .set_groups(&app.project_id, &job.groups)?;
    }
    Ok(Answer::done(format!(
        "{} is now {}.",
        app_host(app),
        access_words(access)
    )))
}

fn set_homelab(shared: &Shared, job: &Job) -> Result<Answer, String> {
    if job.how == "on" {
        shared.publishing().set_reach(Reach::Private)?;
        return Ok(Answer::done(
            "Homelab is on. The user signs in to Tailscale in Settings → Server → Homelab.",
        ));
    }
    shared.publishing().set_reach(Reach::Internet)?;
    // Open to anyone on the Tailscale network is open to the whole internet
    // now: say which, so Mayka asks the user about them.
    let open: Vec<String> = overview(shared)?
        .apps
        .iter()
        .filter(|app| app.access == Access::Public)
        .map(app_host)
        .collect();
    if open.is_empty() {
        return Ok(Answer::done(
            "Homelab is off: apps are at the server's domains again.",
        ));
    }
    Ok(Answer::done(format!(
        "Homelab is off: apps are at the server's domains again. Open to anyone on the internet \
         now: {}. Ask the user whether each should stay open or go behind a password.",
        open.join(", ")
    )))
}

/// Deploys the latest version, then, when the card names an address, gives
/// the app that address. A new app gets an address too when its access is
/// settled: the card's, or by default open to anyone in Homelab and behind
/// the default app password on the internet. An app that has one keeps its
/// access unless the card names another.
fn deploy(shared: &Shared, job: &Job, on_a_server: bool) -> Result<Answer, String> {
    if job.project_id.is_empty() {
        return Ok(Answer::refused(
            "Deploying needs a project: its chat, or in a workspace's chat its project_id.",
        ));
    }
    if !on_a_server {
        shared.wait_for_sweep();
        block_on(
            shared
                .deployments_ref()
                .deploy(shared.events(), job.project_id.clone(), None),
        )?;
        return Ok(Answer::done(
            "Deployed on this computer: the real app on the Apps page runs the latest version.",
        ));
    }
    let before = overview(shared)?.apps;
    let app = before.iter().find(|app| app.project_id == job.project_id);
    if job.keep_address {
        // A new app at the domain itself takes over its website.
        if app.is_none() && job.name.is_empty() {
            return Ok(Answer {
                needs_approval: true,
                ..Answer::done(format!(
                    "This puts the app at {} itself, the domain's own website, so it waits for \
                     your approval.",
                    job.domain
                ))
            });
        }
        if let Some(reason) = moves_an_address(job, app) {
            return Ok(Answer {
                needs_approval: true,
                ..Answer::done(reason)
            });
        }
    }
    shared.wait_for_sweep();
    block_on(
        shared
            .deployments_ref()
            .deploy(shared.events(), job.project_id.clone(), None),
    )?;
    let app = overview(shared)?
        .apps
        .into_iter()
        .find(|app| app.project_id == job.project_id);
    let Some(app) = app else {
        return publish_new(shared, job);
    };
    let asked = asked_access(&job.how);
    if !job.domain.is_empty() {
        shared.publishing().publish(
            &job.project_id,
            &job.name,
            asked.unwrap_or(app.access),
            None,
            Placing {
                domain: Some(job.domain.clone()),
                www: None,
                aliases: Some(job.aliases.clone()),
            },
        )?;
    } else if let Some(access) = asked.filter(|access| *access != app.access) {
        if let Err(error) = shared.publishing().set_access(&job.project_id, access) {
            return Ok(Answer::done(format!(
                "Deployed at {}, but its access stayed as it was: {error}.",
                app_host(&app)
            )));
        }
    }
    if asked == Some(Access::Company) {
        shared
            .publishing()
            .set_groups(&job.project_id, &job.groups)?;
    }
    let address = if job.domain.is_empty() {
        app_host(&app)
    } else {
        deploy_address(job)
    };
    Ok(Answer::done(match asked {
        Some(access) => format!("Deployed at {address}, {}.", deployed_words(access)),
        None => format!("Deployed at {address}."),
    }))
}

/// The access a card names, if any.
fn asked_access(how: &str) -> Option<Access> {
    matches!(how, "public" | "private" | "company").then(|| access_of(how))
}

/// Who may open a new app: the card's choice, or the server's default.
/// `None` leaves it to the user, on the internet with no default password.
fn new_app_access(how: &str, homelab: bool, default_password: bool) -> Option<Access> {
    asked_access(how).or(if homelab {
        Some(Access::Public)
    } else if default_password {
        Some(Access::Private)
    } else {
        None
    })
}

fn deployed_words(access: Access) -> &'static str {
    match access {
        Access::Public => "open to anyone",
        Access::Private => "behind its password",
        Access::Company => "behind company sign-in",
    }
}

/// Gives a newly deployed app its address, when who may open it is settled.
fn publish_new(shared: &Shared, job: &Job) -> Result<Answer, String> {
    let publishing = shared.publishing();
    let homelab = publishing.on_private_network()?;
    let Some(access) = new_app_access(&job.how, homelab, publishing.has_default_password()?) else {
        return Ok(Answer::done(
            "Deployed, but it has no address yet, so nobody can open it. Ask the user whether \
             anyone may open it (deploy again, open to anyone) or it needs a password: they set \
             a default app password in Settings → Server, then you deploy again, or they choose \
             one on its Deployment page, under Who can open it.",
        ));
    };
    // An empty name with a domain is the domain itself, for a website.
    if job.name.is_empty() && job.domain.is_empty() {
        return Ok(Answer::done(
            "Deployed, but it has no address yet: the user chooses one on its Deployment page.",
        ));
    }
    let placed = publishing.publish(
        &job.project_id,
        &job.name,
        access,
        None,
        Placing {
            domain: (!job.domain.is_empty()).then(|| job.domain.clone()),
            www: None,
            aliases: Some(job.aliases.clone()),
        },
    );
    if let Err(error) = placed {
        return Ok(Answer::done(format!(
            "Deployed, but it has no address yet: {error}. The user can choose one on its \
             Deployment page."
        )));
    }
    if access == Access::Company {
        publishing.set_groups(&job.project_id, &job.groups)?;
    }
    let address = overview(shared)?
        .apps
        .iter()
        .find(|app| app.project_id == job.project_id)
        .map(app_host)
        .unwrap_or_else(|| deploy_address(job));
    let how = match access {
        Access::Private => "behind the default app password",
        access => deployed_words(access),
    };
    Ok(Answer::done(format!("Deployed at {address}, {how}.")))
}

fn set_apps_page(shared: &Shared, job: &Job) -> Result<Answer, String> {
    let access = (job.how != "off").then(|| access_of(&job.how));
    let domain = (!job.domain.is_empty()).then_some(job.domain.as_str());
    let page = match domain {
        Some(domain) => format!("The apps page at {domain}"),
        None => "The apps page".into(),
    };
    if let Err(error) = shared
        .publishing()
        .set_apps_page(domain, access, None, None)
    {
        if access == Some(Access::Private) {
            return Ok(Answer::refused(
                "It needs a password first: the user chooses one in Settings → Server → Apps page.",
            ));
        }
        return Err(error);
    }
    Ok(Answer::done(match access {
        Some(access) => format!("{page} is on, {}.", access_words(access)),
        None => format!("{page} is off."),
    }))
}

fn list_on_apps_page(shared: &Shared, job: &Job) -> Result<Answer, String> {
    if job.project_id.is_empty() {
        return Ok(Answer::refused(NEEDS_A_PROJECT));
    }
    let listed = job.how != "hide";
    shared.publishing().set_listed(&job.project_id, listed)?;
    Ok(Answer::done(if listed {
        "Listed on the apps page."
    } else {
        "Hidden on the apps page."
    }))
}

/// Applies the server's cards until the process ends.
pub fn watch(shared: Arc<Shared>) {
    thread::spawn(move || {
        let client = reqwest::Client::new();
        let run = this_run().to_string();
        loop {
            let jobs = match block_on(pending(&client, &run)) {
                Ok(jobs) => jobs,
                Err(_) => {
                    thread::sleep(RETRY);
                    continue;
                }
            };
            for job in jobs {
                if block_on(claim(&client, &run, &job.id)).is_err() {
                    // Another run took it, or the coordinator ended it.
                    continue;
                }
                let shared = shared.clone();
                let client = client.clone();
                let run = run.clone();
                thread::spawn(move || {
                    let beating = keep_beating(&client, &run, &job.id);
                    let answer = apply(&shared, &job);
                    shared.facts_nudge().settle();
                    // Still beating until the coordinator has the answer.
                    report(&client, &run, &job.id, &answer);
                    drop(beating);
                });
            }
        }
    });
}

/// This run's name, new each time the host starts. A claim the coordinator
/// hands out once names it: server actions and environment provisioning.
pub(crate) fn this_run() -> &'static str {
    static RUN: std::sync::OnceLock<String> = std::sync::OnceLock::new();
    RUN.get_or_init(new_run)
}

fn new_run() -> String {
    let mut bytes = [0u8; 16];
    if getrandom::fill(&mut bytes).is_err() {
        // Only ever unique per run: the clock does.
        let nanos = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|time| time.as_nanos())
            .unwrap_or_default();
        return format!("run-{nanos:x}");
    }
    bytes.iter().map(|byte| format!("{byte:02x}")).collect()
}

#[derive(Deserialize)]
struct Pending {
    actions: Vec<Job>,
}

async fn pending(client: &reqwest::Client, run: &str) -> Result<Vec<Job>, String> {
    let response = client
        .get(coordinator_url(&format!(
            "/api/v1/server-actions?host_run={run}&wait={WAIT_SECONDS}"
        )))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .timeout(REQUEST_TIMEOUT)
        .send()
        .await
        .map_err(|e| format!("server actions: {e}"))?;
    let pending: Pending = crate::preview::coordinator_json(response, "server actions").await?;
    Ok(pending.actions)
}

async fn claim(client: &reqwest::Client, run: &str, id: &str) -> Result<(), String> {
    let response = client
        .post(coordinator_url(&format!(
            "/api/v1/server-actions/{id}/claim"
        )))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .json(&serde_json::json!({ "host_run": run }))
        .timeout(REQUEST_TIMEOUT)
        .send()
        .await
        .map_err(|e| format!("claim a server action: {e}"))?;
    response
        .status()
        .is_success()
        .then_some(())
        .ok_or_else(|| format!("claim a server action: HTTP {}", response.status()))
}

/// Posts to the coordinator about a job. The request is built inside the
/// future: a timeout starts a tokio timer when the request is sent, so
/// sending it outside an async block panics on a thread outside the runtime,
/// as the job threads are.
async fn post_job(
    client: &reqwest::Client,
    url: String,
    body: serde_json::Value,
) -> Result<reqwest::Response, reqwest::Error> {
    client
        .post(url)
        .bearer_auth(crate::bootstrap::coordinator_token())
        .json(&body)
        .timeout(REQUEST_TIMEOUT)
        .send()
        .await
}

/// Tells the coordinator about once a minute that this run still applies
/// the job, until what it answers is dropped: a job silent for five minutes
/// fails.
fn keep_beating(client: &reqwest::Client, run: &str, id: &str) -> mpsc::Sender<()> {
    let (stop, stopped) = mpsc::channel::<()>();
    let (client, run, id) = (client.clone(), run.to_string(), id.to_string());
    thread::spawn(move || {
        while let Err(mpsc::RecvTimeoutError::Timeout) = stopped.recv_timeout(HEARTBEAT) {
            let _ = block_on(post_job(
                &client,
                coordinator_url(&format!("/api/v1/server-actions/{id}/heartbeat")),
                serde_json::json!({ "host_run": run }),
            ));
        }
    });
    stop
}

/// Reports how a job went, trying again while the coordinator does not
/// answer. A refusal means the coordinator ended the job meanwhile.
fn report(client: &reqwest::Client, run: &str, id: &str, answer: &Answer) {
    let mut body = serde_json::to_value(answer).unwrap_or_default();
    body["host_run"] = run.into();
    let mut wait = Duration::from_secs(1);
    loop {
        let sent = block_on(post_job(
            client,
            coordinator_url(&format!("/api/v1/server-actions/{id}/done")),
            body.clone(),
        ));
        match sent {
            Ok(response) if response.status().is_success() => return,
            Ok(response) if response.status().is_client_error() => {
                eprintln!(
                    "[server actions] the coordinator refused the result of {id}: HTTP {}",
                    response.status()
                );
                return;
            }
            _ => {
                thread::sleep(wait);
                wait = (wait * 2).min(Duration::from_secs(30));
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_homelab_app_is_named_by_its_address() {
        let app: App = serde_json::from_value(serde_json::json!({
            "project_id": "prj_a", "domain": "", "name": "our-week",
            "access": "public", "aliases": [],
            "url": "https://box.tail1.ts.net:8001/"
        }))
        .unwrap();
        assert_eq!(app_host(&app), "box.tail1.ts.net:8001");
        // On Homelab an app keeps its domain but opens at Tailscale.
        let app = App {
            domain: "example.com".into(),
            ..app
        };
        assert_eq!(app_host(&app), "box.tail1.ts.net:8001");
        assert_eq!(
            find_app(std::slice::from_ref(&app), "our-week.example.com", "x")
                .map(|a| a.project_id.as_str()),
            Some("prj_a")
        );
        let app = App {
            url: String::new(),
            ..app
        };
        assert_eq!(app_host(&app), "our-week.example.com");
    }

    /// Job threads are plain threads, outside the async runtime: a job's
    /// heartbeat and result reach the coordinator from there. Sending the
    /// request outside the future aborted the headless host.
    #[test]
    fn a_job_thread_outside_the_runtime_reaches_the_coordinator() {
        use std::io::{Read, Write};
        let coordinator = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let url = format!("http://{}/done", coordinator.local_addr().unwrap());
        let answering = thread::spawn(move || {
            let (mut stream, _) = coordinator.accept().unwrap();
            let mut request = [0u8; 4096];
            let _ = stream.read(&mut request);
            stream
                .write_all(b"HTTP/1.1 200 OK\r\ncontent-length: 0\r\nconnection: close\r\n\r\n")
                .unwrap();
        });
        let status = thread::spawn(move || {
            let client = reqwest::Client::new();
            block_on(post_job(
                &client,
                url,
                serde_json::json!({ "host_run": "run" }),
            ))
            .map(|response| response.status())
        })
        .join()
        .expect("posting from a plain thread does not panic");
        assert_eq!(status.unwrap(), reqwest::StatusCode::OK);
        answering.join().unwrap();
    }

    fn app(project: &str, domain: &str, name: &str, aliases: &[(&str, &str)]) -> App {
        App {
            project_id: project.into(),
            domain: domain.into(),
            name: name.into(),
            access: Access::Public,
            aliases: aliases
                .iter()
                .map(|(domain, name)| Address {
                    domain: (*domain).into(),
                    name: (*name).into(),
                })
                .collect(),
            url: String::new(),
        }
    }

    fn job(value: serde_json::Value) -> Job {
        serde_json::from_value(value).unwrap()
    }

    #[test]
    fn a_job_reads_as_the_coordinator_sends_it() {
        let job = job(serde_json::json!({
            "id": "act_1", "scope": "prj_a", "type": "deploy_app", "project_id": "prj_a",
            "domain": "example.com", "name": "notes", "aliases": [{"domain": "example.org", "name": ""}],
            "keep_address": true, "status": "pending", "created_at": "2026-12-13T00:00:00Z"
        }));
        assert_eq!(job.kind, "deploy_app");
        assert!(job.keep_address);
        assert_eq!(deploy_address(&job), "notes.example.com and example.org");
    }

    #[test]
    fn a_deleted_projects_job_reads_and_needs_its_project() {
        let forget = job(serde_json::json!({
            "id": "forget:prj_a", "scope": "", "type": "forget_project", "project_id": "prj_a",
            "status": "pending", "created_at": "2026-12-13T00:00:00Z"
        }));
        assert_eq!(forget.kind, "forget_project");
        assert_eq!(forget.project_id, "prj_a");
        let dir = tempfile::tempdir().unwrap();
        let shared = Shared::new(dir.path().to_path_buf(), crate::events::Bus::default());
        let answer = apply(
            &shared,
            &job(serde_json::json!({ "type": "forget_project" })),
        );
        assert_eq!(answer, Answer::refused(NEEDS_A_PROJECT));
    }

    #[test]
    fn finds_an_app_by_any_of_its_addresses() {
        let apps = [
            app("prj_a", "example.com", "notes", &[("example.org", "")]),
            app("prj_b", "example.com", "", &[]),
        ];
        let found = |named: &str, project: &str| {
            find_app(&apps, named, project).map(|app| app.project_id.clone())
        };
        assert_eq!(
            found("https://Notes.example.com/x", ""),
            Some("prj_a".into())
        );
        assert_eq!(found("example.org", ""), Some("prj_a".into()));
        assert_eq!(found("example.com", ""), Some("prj_b".into()));
        assert_eq!(found("", "prj_b"), Some("prj_b".into()));
        assert_eq!(found("prj_a", ""), Some("prj_a".into()));
        assert_eq!(found("other.example.com", "prj_a"), None);
    }

    #[test]
    fn a_deploy_that_moves_or_drops_an_address_waits() {
        let current = app("prj_a", "example.com", "notes", &[("example.org", "")]);
        let same = job(serde_json::json!({
            "type": "deploy_app", "domain": "example.com", "name": "notes",
            "aliases": [{"domain": "example.org", "name": ""}]
        }));
        assert_eq!(moves_an_address(&same, Some(&current)), None);
        assert_eq!(moves_an_address(&same, None), None);

        let moved = job(serde_json::json!({
            "type": "deploy_app", "domain": "example.com", "name": "journal",
            "aliases": [{"domain": "example.org", "name": ""}]
        }));
        assert_eq!(
            moves_an_address(&moved, Some(&current)).unwrap(),
            "This moves the app from notes.example.com to journal.example.com and example.org, \
             so it waits for your approval."
        );

        let dropped = job(serde_json::json!({
            "type": "deploy_app", "domain": "example.com", "name": "notes"
        }));
        assert_eq!(
            moves_an_address(&dropped, Some(&current)).unwrap(),
            "This stops example.org working, so it waits for your approval."
        );
    }

    #[test]
    fn says_what_was_done_in_plain_words() {
        assert_eq!(
            access_words(access_of("company")),
            "open with company sign-in"
        );
        assert_eq!(access_of("anything else"), Access::Private);
        let answer = serde_json::to_value(Answer::refused("No.")).unwrap();
        assert_eq!(
            answer,
            serde_json::json!({"outcome": "No.", "failed": true})
        );
        let held = Answer {
            needs_approval: true,
            ..Answer::done("Waits.")
        };
        assert_eq!(
            serde_json::to_value(held).unwrap(),
            serde_json::json!({"outcome": "Waits.", "needs_approval": true})
        );
    }

    #[test]
    fn on_this_computer_other_cards_need_a_server() {
        let dir = tempfile::tempdir().unwrap();
        let shared = Shared::new(dir.path().to_path_buf(), crate::events::Bus::default());
        for kind in [
            "add_domain",
            "install_authentik",
            "set_app_access",
            "set_homelab",
            "set_apps_page",
            "list_on_apps_page",
        ] {
            let answer = apply(&shared, &job(serde_json::json!({ "type": kind })));
            assert_eq!(answer, Answer::refused(NEEDS_A_SERVER), "{kind}");
        }
        let answer = apply(&shared, &job(serde_json::json!({ "type": "deploy_app" })));
        assert!(answer.failed && answer.outcome.starts_with("Deploying needs a project"));
        let answer = apply(&shared, &job(serde_json::json!({ "type": "rm_rf" })));
        assert!(answer.failed);
    }

    #[test]
    fn a_new_app_opens_to_anyone_in_homelab_and_behind_the_default_password_online() {
        assert_eq!(new_app_access("", true, false), Some(Access::Public));
        assert_eq!(new_app_access("", false, true), Some(Access::Private));
        assert_eq!(new_app_access("", false, false), None);
        assert_eq!(new_app_access("public", false, false), Some(Access::Public));
        assert_eq!(
            new_app_access("private", true, false),
            Some(Access::Private)
        );
        assert_eq!(
            new_app_access("company", false, false),
            Some(Access::Company)
        );
    }
}
