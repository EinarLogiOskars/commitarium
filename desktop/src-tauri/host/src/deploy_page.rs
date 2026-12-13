//! The deploy page from the host (THIN_CLIENT_PLAN.md, T3): one answer for
//! everything a project's deployment page shows, so no client works it out
//! for itself. The deployment and its state, the published app, where a new
//! address would go, the versions merged work left on the default branch,
//! the last deploys and how many merged versions are not deployed.
//!
//! The versions come from the coordinator. They are kept until the
//! deployment or the project's last merge changes (the merge as the host's
//! own look at the projects saw it, `lifecycle.rs`), so a page asking every
//! few seconds does not ask the coordinator each time. Without the
//! coordinator the page still answers, with no versions.

use std::collections::HashMap;
use std::sync::Mutex;
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};

use crate::deployments::{Deploy, DeploymentOf, Deployments};
use crate::preview::{coordinator_json, coordinator_url, PreviewState, PreviewStatus};
use crate::publishing::{
    AppPublishing, AppsPageShown, DomainShown, PublishedApp, Publishing, Reach,
};
use crate::runtime::block_on;

/// Earlier deploys shown, newest first.
const SHOWN_HISTORY: usize = 5;
/// The longest suggested address name.
const SLUG_MAX: usize = 40;
const FETCH_TIMEOUT: Duration = Duration::from_secs(5);
/// Versions are read again at least this often, in case a merge went unseen.
const KEEP_VERSIONS: Duration = Duration::from_secs(5 * 60);
/// After the coordinator did not answer, how long before asking again.
const RETRY_AFTER: Duration = Duration::from_secs(15);

/// A version merged work left on the default branch.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
pub struct Version {
    pub commit_id: String,
    pub title: String,
    pub merged_at: String,
}

/// The coordinator's answer (`GET /api/v1/projects/{id}/merged-versions`).
#[derive(Clone, Debug, Deserialize, PartialEq)]
pub struct MergedVersions {
    pub project_name: String,
    /// Newest first.
    pub versions: Vec<Version>,
}

/// Everything the deploy page shows.
#[derive(Serialize)]
pub struct AppPage {
    deployment: DeploymentShown,
    published: Option<PublishedApp>,
    reach: Reach,
    /// Where a new address goes; `None` while there is no domain, or on the
    /// private network until Tailscale is ready.
    place_domain: Option<String>,
    /// The server's domains; none on the private network.
    domains: Vec<DomainShown>,
    /// On the private network, its apps page.
    tailnet_apps_page: Option<AppsPageShown>,
    /// The address a new app is offered.
    suggested: Suggested,
    /// Newest first; `None` when the coordinator did not answer.
    versions: Option<Vec<Version>>,
    /// Earlier deploys, without the current version, each once.
    history: Vec<Earlier>,
    /// Merged versions newer than the deployed one; `None` when unknown.
    behind: Option<usize>,
    /// What the deployed version is called.
    current_title: Option<String>,
}

#[derive(Serialize)]
struct DeploymentShown {
    current: Option<Deploy>,
    status: Option<PreviewStatus>,
    state: State,
    /// Why it did not start, when it failed.
    failure: Option<String>,
}

#[derive(Clone, Copy, Debug, PartialEq, Serialize)]
#[serde(rename_all = "lowercase")]
enum State {
    Running,
    Starting,
    Failed,
    Stopped,
}

#[derive(Debug, PartialEq, Serialize)]
struct Suggested {
    domain: String,
    name: String,
    www: bool,
}

#[derive(Debug, PartialEq, Serialize)]
struct Earlier {
    commit_id: String,
    deployed_at: u64,
    title: String,
}

/// What a project's versions were read for: read again when it changes.
#[derive(Clone, Debug, PartialEq)]
struct Key {
    current: Option<String>,
    last_merged: Option<String>,
}

struct Cached {
    key: Key,
    read_at: Instant,
    versions: Option<Vec<Version>>,
}

/// The versions last read for each project, and the last merges seen.
#[derive(Default)]
pub struct VersionsCache {
    read: Mutex<HashMap<String, Cached>>,
    /// Each project's last merge, as the host's look at the projects saw it.
    merges: Mutex<HashMap<String, Option<String>>>,
    /// Each project's name, as last read: kept when a later read fails.
    names: Mutex<HashMap<String, String>>,
}

impl VersionsCache {
    /// Notes each project's last merge, from the host's look at the projects.
    pub fn saw_merges(&self, merges: impl IntoIterator<Item = (String, Option<String>)>) {
        if let Ok(mut seen) = self.merges.lock() {
            seen.extend(merges);
        }
    }

    /// The project's versions and name: kept ones while nothing changed,
    /// else read with `fetch`. A failed read answers no versions, and is
    /// not tried again for a little while.
    fn versions(
        &self,
        project_id: &str,
        current: Option<&str>,
        now: Instant,
        fetch: impl FnOnce() -> Result<MergedVersions, String>,
    ) -> (Option<Vec<Version>>, Option<String>) {
        let key = Key {
            current: current.map(str::to_string),
            last_merged: self
                .merges
                .lock()
                .ok()
                .and_then(|merges| merges.get(project_id).cloned())
                .flatten(),
        };
        let kept = self.read.lock().ok().and_then(|read| {
            let cached = read.get(project_id)?;
            let fresh = cached.key == key
                && now.saturating_duration_since(cached.read_at)
                    < if cached.versions.is_some() {
                        KEEP_VERSIONS
                    } else {
                        RETRY_AFTER
                    };
            fresh.then(|| cached.versions.clone())
        });
        let versions = match kept {
            Some(versions) => versions,
            None => {
                let versions = match fetch() {
                    Ok(merged) => {
                        if let Ok(mut names) = self.names.lock() {
                            names.insert(project_id.to_string(), merged.project_name);
                        }
                        Some(merged.versions)
                    }
                    Err(error) => {
                        eprintln!("[deploy page] versions of {project_id}: {error}");
                        None
                    }
                };
                if let Ok(mut read) = self.read.lock() {
                    read.insert(
                        project_id.to_string(),
                        Cached {
                            key,
                            read_at: now,
                            versions: versions.clone(),
                        },
                    );
                }
                versions
            }
        };
        let name = self
            .names
            .lock()
            .ok()
            .and_then(|names| names.get(project_id).cloned());
        (versions, name)
    }
}

/// Whether a project ID is safe to put in a coordinator path.
pub fn valid_project_id(project_id: &str) -> bool {
    !project_id.is_empty()
        && project_id.len() <= 128
        && project_id
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || byte == b'_' || byte == b'-')
}

/// The deploy page of one project.
pub fn app_page(
    publishing: &Publishing,
    deployments: &Deployments,
    cache: &VersionsCache,
    project_id: &str,
) -> Result<AppPage, String> {
    if !valid_project_id(project_id) {
        return Err("the project ID is not valid".to_string());
    }
    let part = publishing.overview(deployments)?.for_app(project_id);
    let deployment = deployments.of(project_id)?;
    let current = deployment
        .current
        .as_ref()
        .map(|deploy| deploy.commit_id.clone());
    let (versions, name) = cache.versions(project_id, current.as_deref(), Instant::now(), || {
        fetch(project_id)
    });
    Ok(page(part, deployment, versions, name.as_deref()))
}

fn fetch(project_id: &str) -> Result<MergedVersions, String> {
    let client = reqwest::Client::new();
    let url = coordinator_url(&format!("/api/v1/projects/{project_id}/merged-versions"));
    // Built inside the future: the timeout needs the runtime.
    block_on(async move {
        let response = client
            .get(url)
            .bearer_auth(crate::bootstrap::coordinator_token())
            .timeout(FETCH_TIMEOUT)
            .send()
            .await
            .map_err(|e| format!("merged versions: {e}"))?;
        coordinator_json(response, "merged versions").await
    })
}

fn page(
    part: AppPublishing,
    deployment: DeploymentOf,
    versions: Option<Vec<Version>>,
    name: Option<&str>,
) -> AppPage {
    let DeploymentOf {
        current,
        history,
        status,
    } = deployment;
    let state = match status.as_ref().map(PreviewStatus::state) {
        Some(PreviewState::Running) => State::Running,
        Some(PreviewState::Starting) => State::Starting,
        Some(PreviewState::Failed) => State::Failed,
        Some(PreviewState::Stopped) => State::Stopped,
        None if current.is_some() => State::Starting,
        None => State::Stopped,
    };
    let failure = (state == State::Failed)
        .then(|| status.as_ref().and_then(|s| s.error().map(str::to_string)))
        .flatten();
    let (history, behind, current_title) = deploys(current.as_ref(), &history, versions.as_deref());
    AppPage {
        suggested: Suggested {
            domain: part.place_domain.clone().unwrap_or_default(),
            name: name.map(slug).unwrap_or_default(),
            www: true,
        },
        deployment: DeploymentShown {
            current,
            status,
            state,
            failure,
        },
        published: part.published,
        reach: part.reach,
        place_domain: part.place_domain,
        domains: part.domains,
        tailnet_apps_page: part.tailnet_apps_page,
        versions,
        history,
        behind,
        current_title,
    }
}

/// The earlier deploys, how far behind the deployed version is, and what it
/// is called. A version is called after its work order, or by its short
/// commit when the versions do not know it.
fn deploys(
    current: Option<&Deploy>,
    history: &[Deploy],
    versions: Option<&[Version]>,
) -> (Vec<Earlier>, Option<usize>, Option<String>) {
    let title = |commit_id: &str| {
        versions
            .and_then(|versions| versions.iter().find(|v| v.commit_id == commit_id))
            .map(|version| version.title.clone())
            .unwrap_or_else(|| commit_id.chars().take(8).collect())
    };
    let current_commit = current.map(|deploy| deploy.commit_id.as_str());
    let mut seen = Vec::new();
    let earlier = history
        .iter()
        .filter(|deploy| Some(deploy.commit_id.as_str()) != current_commit)
        .filter(|deploy| {
            let first = !seen.contains(&deploy.commit_id.as_str());
            seen.push(deploy.commit_id.as_str());
            first
        })
        .take(SHOWN_HISTORY)
        .map(|deploy| Earlier {
            commit_id: deploy.commit_id.clone(),
            deployed_at: deploy.deployed_at,
            title: title(&deploy.commit_id),
        })
        .collect();
    // Merged work since the deployed version: what Deploy latest would add.
    let behind = versions.and_then(|versions| match current_commit {
        Some(commit) => versions.iter().position(|v| v.commit_id == commit),
        None => Some(versions.len()),
    });
    (earlier, behind, current_commit.map(title))
}

/// Letters that lose their accents, as Unicode's compatibility decomposition
/// takes them apart (NFKD), for the Latin letters names use.
const UNACCENTED: &[(&str, &str)] = &[
    ("¹", "1"),
    ("²", "2"),
    ("³", "3"),
    (
        "ªÀÁÂÃÄÅàáâãäåĀāĂăĄąǍǎǞǟǠǡǺǻȀȁȂȃȦȧḀḁẠạẢảẤấẦầẨẩẪẫẬậẮắẰằẲẳẴẵẶặ",
        "a",
    ),
    ("ḂḃḄḅḆḇ", "b"),
    ("ÇçĆćĈĉĊċČčḈḉ", "c"),
    ("ĎďḊḋḌḍḎḏḐḑḒḓ", "d"),
    ("ǄǅǆǱǲǳ", "dz"),
    ("ÈÉÊËèéêëĒēĔĕĖėĘęĚěȄȅȆȇȨȩḔḕḖḗḘḙḚḛḜḝẸẹẺẻẼẽẾếỀềỂểỄễỆệ", "e"),
    ("Ḟḟ", "f"),
    ("ĜĝĞğĠġĢģǦǧǴǵḠḡ", "g"),
    ("ĤĥȞȟḢḣḤḥḦḧḨḩḪḫẖ", "h"),
    ("ÌÍÎÏìíîïĨĩĪīĬĭĮįİǏǐȈȉȊȋḬḭḮḯỈỉỊị", "i"),
    ("Ĳĳ", "ij"),
    ("Ĵĵǰ", "j"),
    ("ĶķǨǩḰḱḲḳḴḵ", "k"),
    ("ĹĺĻļĽľḶḷḸḹḺḻḼḽ", "l"),
    ("Ǉǈǉ", "lj"),
    ("ḾḿṀṁṂṃ", "m"),
    ("ÑñŃńŅņŇňǸǹṄṅṆṇṈṉṊṋ", "n"),
    ("Ǌǋǌ", "nj"),
    (
        "ºÒÓÔÕÖòóôõöŌōŎŏŐőƠơǑǒǪǫǬǭȌȍȎȏȪȫȬȭȮȯȰȱṌṍṎṏṐṑṒṓỌọỎỏỐốỒồỔổỖỗỘộỚớỜờỞởỠỡỢợ",
        "o",
    ),
    ("ṔṕṖṗ", "p"),
    ("ŔŕŖŗŘřȐȑȒȓṘṙṚṛṜṝṞṟ", "r"),
    ("ŚśŜŝŞşŠšſȘșṠṡṢṣṤṥṦṧṨṩẛ", "s"),
    ("ŢţŤťȚțṪṫṬṭṮṯṰṱẗ", "t"),
    (
        "ÙÚÛÜùúûüŨũŪūŬŭŮůŰűŲųƯưǓǔǕǖǗǘǙǚǛǜȔȕȖȗṲṳṴṵṶṷṸṹṺṻỤụỦủỨứỪừỬửỮữỰự",
        "u",
    ),
    ("ṼṽṾṿ", "v"),
    ("ŴŵẀẁẂẃẄẅẆẇẈẉẘ", "w"),
    ("ẊẋẌẍ", "x"),
    ("ÝýÿŶŷŸȲȳẎẏẙỲỳỴỵỶỷỸỹ", "y"),
    ("ŹźŻżŽžẐẑẒẓẔẕ", "z"),
];

/// A plain address name from the project's name: "Simple To-Do" becomes
/// "simple-to-do". Accents are dropped, anything else not a-z or 0-9 joins
/// words with one dash, and it is at most 40 characters.
pub fn slug(name: &str) -> String {
    let mut plain = String::with_capacity(name.len());
    for letter in name.chars() {
        // Combining accents, as in a name already taken apart.
        if ('\u{300}'..='\u{36f}').contains(&letter) {
            continue;
        }
        match UNACCENTED
            .iter()
            .find(|(accented, _)| accented.contains(letter))
        {
            Some((_, base)) => plain.push_str(base),
            None => plain.push(letter.to_ascii_lowercase()),
        }
    }
    let mut slug = String::with_capacity(plain.len());
    let mut dash = false;
    for letter in plain.chars() {
        if letter.is_ascii_lowercase() || letter.is_ascii_digit() {
            if dash && !slug.is_empty() {
                slug.push('-');
            }
            dash = false;
            slug.push(letter);
        } else {
            dash = true;
        }
    }
    slug.truncate(SLUG_MAX);
    slug
}

#[cfg(test)]
mod tests {
    use super::*;

    fn deploy(commit: &str, at: u64) -> Deploy {
        Deploy {
            commit_id: commit.into(),
            deployed_at: at,
        }
    }

    fn version(commit: &str, title: &str) -> Version {
        Version {
            commit_id: commit.into(),
            title: title.into(),
            merged_at: "2026-12-13T10:00:00Z".into(),
        }
    }

    #[test]
    fn a_slug_is_a_plain_address_name() {
        assert_eq!(slug("Simple To-Do"), "simple-to-do");
        assert_eq!(slug("  Mañana en Islandia! "), "manana-en-islandia");
        assert_eq!(slug("¡Vamos, Vikingo!"), "vamos-vikingo");
        assert_eq!(slug("  Crème Brûlée!! "), "creme-brulee");
        assert_eq!(slug("Ærlig Ørn"), "rlig-rn");
        assert_eq!(slug("Þór's app"), "or-s-app");
        assert_eq!(slug("Cafe\u{301} 2"), "cafe-2");
        assert_eq!(slug("ÅSA"), "asa");
        assert_eq!(slug("---"), "");
        assert_eq!(slug(&"a".repeat(50)), "a".repeat(40));
    }

    #[test]
    fn a_slug_cut_at_forty_keeps_what_the_app_did() {
        // Cut after the dashes are joined, as the app cut it.
        let name = format!("{} {}", "a".repeat(39), "b".repeat(5));
        assert_eq!(slug(&name), format!("{}-", "a".repeat(39)));
    }

    #[test]
    fn behind_counts_the_merged_versions_after_the_deployed_one() {
        let versions = [
            version("c3", "Three"),
            version("b2", "Two"),
            version("a1", "One"),
        ];
        let at = |commit: &str| deploys(Some(&deploy(commit, 1)), &[], Some(&versions)).1;
        assert_eq!(at("c3"), Some(0));
        assert_eq!(at("a1"), Some(2));
        // A version the list does not know: unknown, not zero.
        assert_eq!(at("zz"), None);
        // Nothing deployed: every version is new.
        assert_eq!(deploys(None, &[], Some(&versions)).1, Some(3));
        // No versions: unknown.
        assert_eq!(deploys(Some(&deploy("c3", 1)), &[], None).1, None);
    }

    #[test]
    fn history_leaves_out_the_current_version_and_repeats() {
        let versions = [version("cccccccc11", "Three"), version("bbbbbbbb22", "Two")];
        let history = [
            deploy("cccccccc11", 9),
            deploy("bbbbbbbb22", 8),
            deploy("cccccccc11", 7),
            deploy("bbbbbbbb22", 6),
            deploy("dddddddd33", 5),
            deploy("e1", 4),
            deploy("f1", 3),
            deploy("g1", 2),
            deploy("h1", 1),
        ];
        let (earlier, _, title) = deploys(Some(&history[0]), &history, Some(&versions));
        assert_eq!(title.as_deref(), Some("Three"));
        let shown: Vec<(&str, u64, &str)> = earlier
            .iter()
            .map(|e| (e.commit_id.as_str(), e.deployed_at, e.title.as_str()))
            .collect();
        assert_eq!(
            shown,
            [
                ("bbbbbbbb22", 8, "Two"),
                ("dddddddd33", 5, "dddddddd"),
                ("e1", 4, "e1"),
                ("f1", 3, "f1"),
                ("g1", 2, "g1"),
            ]
        );
        // Without versions, each is called by its short commit.
        let (_, _, title) = deploys(Some(&history[0]), &history, None);
        assert_eq!(title.as_deref(), Some("cccccccc"));
    }

    fn merged(name: &str, commits: &[&str]) -> MergedVersions {
        MergedVersions {
            project_name: name.into(),
            versions: commits.iter().map(|c| version(c, c)).collect(),
        }
    }

    #[test]
    fn versions_are_kept_until_the_deployment_or_a_merge_changes() {
        let cache = VersionsCache::default();
        let now = Instant::now();
        let mut asked = 0;
        let mut read = |cache: &VersionsCache, current: Option<&str>, at: Duration| {
            cache.versions("prj_a", current, now + at, || {
                asked += 1;
                Ok(merged("Todo", &["a1"]))
            })
        };
        let (versions, name) = read(&cache, Some("a1"), Duration::ZERO);
        assert_eq!(versions.map(|v| v.len()), Some(1));
        assert_eq!(name.as_deref(), Some("Todo"));
        // A poll a few seconds later is answered from what was kept.
        read(&cache, Some("a1"), Duration::from_secs(5));
        // A new deploy, then a merge, are read again.
        read(&cache, Some("b2"), Duration::from_secs(10));
        cache.saw_merges([("prj_a".to_string(), Some("2026-12-13T10:00:00Z".into()))]);
        read(&cache, Some("b2"), Duration::from_secs(15));
        read(&cache, Some("b2"), Duration::from_secs(20));
        // And at the latest after a while, in case a merge went unseen.
        read(&cache, Some("b2"), KEEP_VERSIONS + Duration::from_secs(20));
        assert_eq!(asked, 4);
    }

    #[test]
    fn without_the_coordinator_the_page_has_no_versions() {
        let cache = VersionsCache::default();
        let now = Instant::now();
        let (versions, name) =
            cache.versions("prj_a", Some("a1"), now, || Ok(merged("Todo", &["a1"])));
        assert!(versions.is_some());
        assert_eq!(name.as_deref(), Some("Todo"));
        // The coordinator goes away and the deployment changes: no
        // versions, and the name it had is kept.
        let down = || Err::<MergedVersions, _>("connection refused".to_string());
        let (versions, name) = cache.versions("prj_a", Some("b2"), now, down);
        assert_eq!(versions, None);
        assert_eq!(name.as_deref(), Some("Todo"));
        // Not asked again at once, but soon.
        let (versions, _) =
            cache.versions("prj_a", Some("b2"), now + Duration::from_secs(1), || {
                panic!("asked again at once")
            });
        assert_eq!(versions, None);
        let (versions, _) = cache.versions("prj_a", Some("b2"), now + RETRY_AFTER, || {
            Ok(merged("Todo", &["b2", "a1"]))
        });
        assert_eq!(versions.map(|v| v.len()), Some(2));
        // With no versions, the page still answers: unknown, not zero.
        let (_, behind, title) = deploys(Some(&deploy("b2", 1)), &[], None);
        assert_eq!((behind, title.as_deref()), (None, Some("b2")));
    }

    #[test]
    fn only_plain_project_ids_reach_the_coordinator() {
        assert!(valid_project_id("prj_01HZX-abc"));
        assert!(!valid_project_id(""));
        assert!(!valid_project_id("../health"));
        assert!(!valid_project_id("prj?x=1"));
    }
}
