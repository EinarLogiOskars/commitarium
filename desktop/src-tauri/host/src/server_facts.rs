//! What the server is like, in short lines for Mayka (THIN_CLIENT_PLAN.md,
//! T1): where it runs, Homelab, its domains with their DNS, company sign-in
//! and apps page, and the deployed apps with their addresses. The host sends
//! it to the coordinator whenever it changes, so Mayka reads it in every chat
//! instead of asking, whether or not an app is open. On the user's computer
//! it says there is no server. Nothing here is a secret: the overview it is
//! built from never holds one.

use std::sync::{Arc, Condvar, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};

use crate::preview::coordinator_url;
use crate::publishing::Overview;
use crate::runtime::block_on;
use crate::server::Shared;

/// How often the facts are rebuilt with no nudge, for what changes on its
/// own (an app that stops, DNS, Tailscale), and sent even when nothing
/// changed, in case the coordinator lost them. Building them looks up DNS,
/// so not more often.
const REBUILD_EVERY: Duration = Duration::from_secs(10 * 60);
/// How soon facts that could not be built or sent are tried again.
const RETRY: Duration = Duration::from_secs(30);
/// After something starts apps (a job, the host starting its deployments),
/// how long the facts are rebuilt every `SETTLE_STEP`: a deployment is
/// still starting when the work that started it returns.
const SETTLE_FOR: Duration = Duration::from_secs(2 * 60);
const SETTLE_STEP: Duration = Duration::from_secs(20);

/// What this computer, with no server, tells Mayka.
const NO_SERVER: &str = "No server: Commitarium runs on the user's own computer. Each app's real version \
runs here and opens in its own window. Publishing an app at a domain, the apps page and company sign-in \
need a server.";

/// What is sent to the coordinator.
#[derive(Debug, PartialEq, Serialize)]
pub struct Report {
    /// `server` or `computer`.
    place: &'static str,
    text: String,
    /// Each deployed app's main address, so a project's chat knows its own.
    apps: Vec<AppAddress>,
}

#[derive(Debug, PartialEq, Serialize)]
struct AppAddress {
    project_id: String,
    address: String,
}

impl Report {
    pub fn computer() -> Self {
        Self {
            place: "computer",
            text: NO_SERVER.into(),
            apps: Vec::new(),
        }
    }

    /// Adds a line the overview does not hold, such as a nightly backup
    /// that is not being made.
    pub fn with_line(mut self, line: Option<String>) -> Self {
        if let Some(line) = line {
            self.text = format!("{}\n{line}", self.text);
        }
        self
    }

    pub fn server(overview: &Overview) -> Result<Self, String> {
        let value = serde_json::to_value(overview).map_err(|e| e.to_string())?;
        let shown: Shown = serde_json::from_value(value).map_err(|e| e.to_string())?;
        Ok(Self::of(&shown))
    }

    fn of(shown: &Shown) -> Self {
        Self {
            place: "server",
            text: describe(shown),
            apps: shown
                .apps
                .iter()
                .filter(|app| !app.url.is_empty())
                .map(|app| AppAddress {
                    project_id: app.project_id.clone(),
                    address: host(&app.url).to_string(),
                })
                .collect(),
        }
    }
}

/// The overview as a client reads it: only what the facts say.
#[derive(Deserialize)]
struct Shown {
    domains: Vec<Domain>,
    server_address: Option<String>,
    apps: Vec<App>,
    authentik: Authentik,
    apps_page: Option<AppsPage>,
    reach: String,
    tailscale: Option<Tailscale>,
    placement: Option<String>,
    #[serde(default)]
    default_password: bool,
}

#[derive(Deserialize)]
struct Domain {
    name: String,
    records: String,
    sign_in: Option<SignIn>,
    authentik: bool,
    apps_page: Option<AppsPage>,
}

#[derive(Deserialize)]
struct SignIn {
    issuer: String,
}

#[derive(Deserialize)]
struct AppsPage {
    access: String,
    url: String,
}

#[derive(Deserialize)]
struct App {
    project_id: String,
    domain: String,
    name: String,
    access: String,
    url: String,
    urls: Vec<String>,
    www: bool,
    aliases: Vec<Alias>,
    live: bool,
    groups: Vec<String>,
    record_problem: Option<String>,
}

#[derive(Deserialize)]
struct Alias {
    name: String,
}

#[derive(Deserialize)]
struct Authentik {
    installed: bool,
    running: bool,
    admin_url: Option<String>,
    memory_total_bytes: Option<u64>,
}

#[derive(Deserialize)]
struct Tailscale {
    state: String,
    name: Option<String>,
    own: bool,
}

fn access(access: &str) -> &'static str {
    match access {
        "public" => "open to anyone",
        "company" => "behind company sign-in",
        _ => "behind a password",
    }
}

fn host(url: &str) -> &str {
    let url = url.strip_prefix("https://").unwrap_or(url);
    url.strip_suffix('/').unwrap_or(url)
}

/// The domain authentik lives at, from its admin page's address.
fn authentik_home<'a>(admin_url: Option<&str>, domains: &'a [Domain]) -> Option<&'a str> {
    let url = admin_url?;
    let rest = url
        .strip_prefix("https://")
        .or_else(|| url.strip_prefix("http://"))
        .unwrap_or(url);
    let name = rest.split(['/', ':']).next().unwrap_or_default();
    domains
        .iter()
        .find(|domain| name == format!("auth.{}", domain.name))
        .map(|domain| domain.name.as_str())
}

/// Whether a domain's records check out, from its apps' addresses.
fn dns_checked(domain: &Domain, apps: &[App]) -> &'static str {
    let here: Vec<&App> = apps
        .iter()
        .filter(|app| app.domain == domain.name)
        .collect();
    if here.is_empty() {
        "not checked yet (no app there)"
    } else if here.iter().any(|app| app.record_problem.is_some()) {
        "a record is missing (see the apps)"
    } else {
        "its records point here"
    }
}

/// A domain in one line: its DNS, its company sign-in and its apps page.
fn describe_domain(domain: &Domain, apps: &[App]) -> String {
    let dns = if domain.records == "wildcard" {
        "one wildcard record"
    } else {
        "a record for each address"
    };
    let sign_in = match &domain.sign_in {
        Some(_) if domain.authentik => "authentik on this server".to_string(),
        Some(provider) => format!("connected (issuer {})", provider.issuer),
        None => "not connected".into(),
    };
    let page = match &domain.apps_page {
        Some(page) => format!("on, {}, at {}", access(&page.access), host(&page.url)),
        None => "off".into(),
    };
    format!(
        "Domain: {}, DNS as {dns}, {}; company sign-in {sign_in}; apps page {page}",
        domain.name,
        dns_checked(domain, apps)
    )
}

/// An app by its addresses, main first: "site.is (and www) + site.com".
fn describe_app(app: &App) -> String {
    let urls: Vec<&str> = if !app.urls.is_empty() {
        app.urls.iter().map(String::as_str).collect()
    } else if !app.url.is_empty() {
        vec![app.url.as_str()]
    } else {
        Vec::new()
    };
    let mut place = urls.into_iter().map(host).collect::<Vec<_>>().join(" + ");
    if place.is_empty() {
        place = app.name.clone();
    }
    let www = app.www && (app.name.is_empty() || app.aliases.iter().any(|a| a.name.is_empty()));
    let mut how = access(&app.access).to_string();
    if app.access == "company" && !app.groups.is_empty() {
        how += &format!(", groups {}", app.groups.join(", "));
    }
    if !app.live {
        how += ", stopped";
    }
    if let Some(problem) = &app.record_problem {
        how += &format!(", DNS: {problem}");
    }
    format!("{place}{} ({how})", if www { " (and www)" } else { "" })
}

fn describe(o: &Shown) -> String {
    let mut lines = Vec::new();
    if let Some(placement) = &o.placement {
        let place = match placement.as_str() {
            "home" => "at home",
            "cloud" => "in the cloud",
            _ => "somewhere else",
        };
        lines.push(format!("Where the owner said it runs: {place}"));
    }
    let private = o.reach == "private";
    if private {
        let state = o
            .tailscale
            .as_ref()
            .map_or("starting".to_string(), |t| t.state.replace('_', " "));
        let own = if o.tailscale.as_ref().is_some_and(|t| t.own) {
            ", the server's own Tailscale"
        } else {
            ""
        };
        let name = o
            .tailscale
            .as_ref()
            .and_then(|t| t.name.as_deref())
            .map(|name| format!(", named {name}"))
            .unwrap_or_default();
        lines.push(format!("Homelab: on (Tailscale {state}{own}{name})"));
    } else {
        lines.push("Homelab: off".into());
        if o.domains.is_empty() {
            lines.push("Domain: not set yet".into());
        }
        for domain in &o.domains {
            lines.push(describe_domain(domain, &o.apps));
        }
    }
    if let Some(address) = &o.server_address {
        lines.push(format!("Public IP address: {address}"));
    }
    if let Some(memory) = o.authentik.memory_total_bytes.filter(|bytes| *bytes > 0) {
        lines.push(format!("Memory: {:.1} GB", memory as f64 / 1024f64.powi(3)));
    }
    if o.authentik.installed {
        let home = authentik_home(o.authentik.admin_url.as_deref(), &o.domains)
            .map(|home| format!(" at auth.{home}"))
            .unwrap_or_default();
        let running = if o.authentik.running {
            "running"
        } else {
            "stopped"
        };
        lines.push(format!("authentik: set up on this server{home}, {running}"));
    }
    if private {
        lines.push(match &o.apps_page {
            Some(page) => format!(
                "Apps page: on, {}, at {}",
                access(&page.access),
                host(&page.url)
            ),
            None => "Apps page: off".into(),
        });
    }
    lines.push(
        if o.default_password {
            "Default app password: set (a new app deployed with a password gets it)"
        } else {
            "Default app password: not set"
        }
        .into(),
    );
    lines.push(if o.apps.is_empty() {
        "Deployed apps: none".into()
    } else {
        format!(
            "Deployed apps: {}",
            o.apps
                .iter()
                .map(describe_app)
                .collect::<Vec<_>>()
                .join(", ")
        )
    });
    lines.join("\n")
}

/// Wakes the publisher when something the facts say may have changed.
#[derive(Default)]
pub struct Nudge {
    changed: Mutex<bool>,
    wake: Condvar,
    settle_until: Mutex<Option<Instant>>,
}

impl Nudge {
    pub fn nudge(&self) {
        if let Ok(mut changed) = self.changed.lock() {
            *changed = true;
            self.wake.notify_all();
        }
    }

    /// Nudges now, and keeps rebuilding the facts often for a while, for
    /// apps that are still starting.
    pub fn settle(&self) {
        if let Ok(mut until) = self.settle_until.lock() {
            *until = Some(Instant::now() + SETTLE_FOR);
        }
        self.nudge();
    }

    fn settling(&self) -> bool {
        self.settle_until
            .lock()
            .ok()
            .and_then(|until| *until)
            .is_some_and(|until| Instant::now() < until)
    }

    /// Waits for a nudge, or `timeout`.
    fn wait(&self, timeout: Duration) {
        let Ok(changed) = self.changed.lock() else {
            thread::sleep(timeout);
            return;
        };
        if let Ok((mut changed, _)) = self
            .wake
            .wait_timeout_while(changed, timeout, |changed| !*changed)
        {
            *changed = false;
        }
    }
}

/// Sends the facts to the coordinator until the process ends: right away,
/// on every nudge when they changed, and every ten minutes regardless. An
/// unreachable coordinator is tried again on the next round.
pub fn publish(shared: Arc<Shared>) {
    thread::spawn(move || {
        let client = reqwest::Client::new();
        let mut sent: Option<(String, Instant)> = None;
        let mut last_error = String::new();
        loop {
            let mut wait = RETRY;
            let report = shared.server_facts();
            let body = report
                .as_ref()
                .ok()
                .and_then(|report| serde_json::to_string(report).ok());
            if let Some(body) = body {
                let due = sent
                    .as_ref()
                    .is_none_or(|(last, at)| *last != body || at.elapsed() >= REBUILD_EVERY);
                if !due {
                    wait = REBUILD_EVERY;
                } else {
                    match block_on(send(&client, body.clone())) {
                        Ok(()) => {
                            sent = Some((body, Instant::now()));
                            last_error.clear();
                            wait = REBUILD_EVERY;
                        }
                        Err(error) if error != last_error => {
                            eprintln!("[server facts] {error}");
                            last_error = error;
                        }
                        Err(_) => {}
                    }
                }
            }
            if shared.facts_nudge().settling() {
                wait = wait.min(SETTLE_STEP);
            }
            shared.facts_nudge().wait(wait);
        }
    });
}

async fn send(client: &reqwest::Client, body: String) -> Result<(), String> {
    let response = client
        .put(coordinator_url("/api/v1/server/facts"))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .header("Content-Type", "application/json")
        .body(body)
        .timeout(Duration::from_secs(20))
        .send()
        .await
        .map_err(|_| "the coordinator is not answering yet".to_string())?;
    if !response.status().is_success() {
        return Err(format!(
            "the coordinator refused the server's facts: HTTP {}",
            response.status()
        ));
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn base() -> serde_json::Value {
        serde_json::json!({
            "domains": [
                {"name": "example.com", "records": "wildcard", "sign_in": null, "authentik": false, "apps_page": null}
            ],
            "domain": "example.com",
            "server_address": "203.0.113.7",
            "apps": [],
            "sign_in": null,
            "authentik": {
                "installed": false, "running": false, "admin_url": null, "admin_user": "akadmin",
                "memory_total_bytes": 8u64 * 1024 * 1024 * 1024, "memory_needed_gb": 3
            },
            "apps_page": null,
            "reach": "internet",
            "tailscale": null,
            "records": "wildcard",
            "placement": "cloud"
        })
    }

    fn app(more: serde_json::Value) -> serde_json::Value {
        let mut app = serde_json::json!({
            "project_id": "p1", "domain": "example.com", "name": "notes", "access": "public",
            "url": "https://notes.example.com", "urls": ["https://notes.example.com"], "www": true,
            "aliases": [], "live": true, "groups": [], "listed": true, "record_problem": null
        });
        for (key, value) in more.as_object().unwrap() {
            app[key] = value.clone();
        }
        app
    }

    fn report(value: serde_json::Value) -> Report {
        Report::of(&serde_json::from_value::<Shown>(value).unwrap())
    }

    #[test]
    fn says_what_mayka_would_otherwise_ask() {
        assert_eq!(
            report(base()).text,
            [
                "Where the owner said it runs: in the cloud",
                "Homelab: off",
                "Domain: example.com, DNS as one wildcard record, not checked yet (no app there); company sign-in not connected; apps page off",
                "Public IP address: 203.0.113.7",
                "Memory: 8.0 GB",
                "Default app password: not set",
                "Deployed apps: none",
            ]
            .join("\n")
        );
    }

    #[test]
    fn says_whether_new_apps_get_a_default_password() {
        let mut overview = base();
        overview["default_password"] = true.into();
        assert!(report(overview)
            .text
            .contains("Default app password: set (a new app deployed with a password gets it)"));
    }

    #[test]
    fn describes_every_domain_and_each_apps_full_addresses() {
        let mut overview = base();
        let provider = serde_json::json!({
            "issuer": "https://auth.einarlogi.is/application/o/commitarium/", "client_id": "x",
            "scopes": "", "groups_claim": "", "redirect_url": null, "sign_out_url": null
        });
        overview["domains"] = serde_json::json!([
            {"name": "einarlogi.is", "records": "wildcard", "sign_in": provider, "authentik": true,
             "apps_page": {"name": "apps", "access": "company", "url": "https://apps.einarlogi.is"}},
            {"name": "einarlogi.com", "records": "each_name", "sign_in": null, "authentik": false, "apps_page": null}
        ]);
        overview["authentik"]["installed"] = true.into();
        overview["authentik"]["running"] = true.into();
        overview["authentik"]["admin_url"] = "https://auth.einarlogi.is/if/admin/".into();
        overview["apps"] = serde_json::json!([
            app(serde_json::json!({
                "domain": "einarlogi.is", "name": "", "url": "https://einarlogi.is",
                "urls": ["https://einarlogi.is", "https://einarlogi.com"],
                "aliases": [{"domain": "einarlogi.com", "name": "", "url": "https://einarlogi.com"}]
            })),
            app(serde_json::json!({
                "project_id": "p2", "domain": "einarlogi.is", "name": "notes", "access": "company",
                "groups": ["family"], "url": "https://notes.einarlogi.is",
                "urls": ["https://notes.einarlogi.is"], "live": false,
                "record_problem": "notes.einarlogi.is does not point here"
            }))
        ]);
        let report = report(overview);
        for line in [
            "Domain: einarlogi.is, DNS as one wildcard record, a record is missing (see the apps); company sign-in authentik on this server; apps page on, behind company sign-in, at apps.einarlogi.is",
            "Domain: einarlogi.com, DNS as a record for each address, not checked yet (no app there); company sign-in not connected; apps page off",
            "authentik: set up on this server at auth.einarlogi.is, running",
            "Deployed apps: einarlogi.is + einarlogi.com (and www) (open to anyone), notes.einarlogi.is (behind company sign-in, groups family, stopped, DNS: notes.einarlogi.is does not point here)",
        ] {
            assert!(report.text.contains(line), "missing {line}:\n{}", report.text);
        }
        assert_eq!(
            report.apps,
            [
                AppAddress {
                    project_id: "p1".into(),
                    address: "einarlogi.is".into()
                },
                AppAddress {
                    project_id: "p2".into(),
                    address: "notes.einarlogi.is".into()
                },
            ]
        );
    }

    #[test]
    fn names_homelabs_state_instead_of_a_domain() {
        let mut overview = base();
        overview["reach"] = "private".into();
        overview["placement"] = "home".into();
        overview["tailscale"] = serde_json::json!({
            "state": "needs_login", "login_url": null, "name": null, "address": null, "own": false,
            "https_settings": ""
        });
        let text = report(overview).text;
        assert!(
            text.contains("Homelab: on (Tailscale needs login)"),
            "{text}"
        );
        assert!(!text.contains("Domain:"), "{text}");
        assert!(text.contains("Apps page: off"), "{text}");
    }

    #[test]
    fn reads_the_hosts_own_overview() {
        let dir = tempfile::tempdir().unwrap();
        let overview = crate::publishing::Publishing::new(dir.path())
            .overview(&crate::deployments::Deployments::new(dir.path()))
            .unwrap();
        let report = Report::server(&overview).unwrap();
        assert_eq!(report.place, "server");
        assert!(
            report.text.contains("Domain: not set yet"),
            "{}",
            report.text
        );
        assert!(
            report.text.ends_with("Deployed apps: none"),
            "{}",
            report.text
        );
    }

    #[test]
    fn this_computer_has_no_server() {
        let report = Report::computer();
        assert_eq!(report.place, "computer");
        assert!(report.text.starts_with("No server"));
        assert!(report.apps.is_empty());
    }

    #[test]
    fn settling_keeps_the_facts_fresh_for_a_while() {
        let nudge = Nudge::default();
        assert!(!nudge.settling());
        nudge.settle();
        assert!(nudge.settling());
        // It nudges too: the wait returns at once.
        let started = Instant::now();
        nudge.wait(Duration::from_secs(5));
        assert!(started.elapsed() < Duration::from_secs(1));
    }

    #[test]
    fn a_nudge_wakes_the_publisher_at_once() {
        let nudge = Arc::new(Nudge::default());
        let waking = nudge.clone();
        let started = Instant::now();
        let waiter = thread::spawn(move || waking.wait(Duration::from_secs(10)));
        thread::sleep(Duration::from_millis(50));
        nudge.nudge();
        waiter.join().unwrap();
        assert!(started.elapsed() < Duration::from_secs(5));
    }
}
