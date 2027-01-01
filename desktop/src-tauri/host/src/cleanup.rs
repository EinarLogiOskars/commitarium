//! Removes the Docker images and volumes Commitarium left behind and no
//! longer uses, so updates and rebuilds do not fill the user's disk.
//!
//! Only Commitarium's own resources are considered, each recognized by its
//! repository or label, never the user's other images or volumes:
//!
//! - release images (`ghcr.io/einarlogioskars/commitarium-*`) of versions
//!   other than the running one, in installed releases only;
//! - approved-environment derivatives (`commitarium-<provider>-environment`)
//!   the environment overlay no longer selects;
//! - untagged images from Commitarium's own builds: the stack, previews and
//!   preview checks (Compose labels their project), and environment
//!   derivatives (labelled with their base image);
//! - the provider and journal volumes of agents that were removed;
//! - preview, check and deployment images (`commitarium-preview-*`) no
//!   container has used for two days, rebuilt when next wanted, and on a
//!   server at once those of a project the coordinator no longer has.
//!
//! Nothing a container uses, running or stopped, is removed. It runs after
//! the builds and updates that leave things behind, and every few hours on
//! its own (SERVER_COMPLETE_PLAN.md, S6).
//!
//! The BuildKit cache is kept small too, on a server and on this computer:
//! what no build has used for two days goes, and the rest is held under a
//! share of the disk, least recently used first. Docker keeps one cache for
//! every build of a builder and cannot tell Commitarium's from the user's
//! other builds, so theirs is trimmed by the same rule. It is only cache:
//! a build whose cache went runs longer once, and no image, container or
//! volume is touched by it. When the disk runs low, everything that can be
//! rebuilt goes at once. Every failure is logged and otherwise ignored.

use std::collections::HashSet;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::OnceLock;
use std::time::{Duration, Instant};

use crate::{agents, docker, environment};

const RELEASE_REPOSITORIES: &[&str] = &[
    "ghcr.io/einarlogioskars/commitarium-coordinator",
    "ghcr.io/einarlogioskars/commitarium-worker",
    "ghcr.io/einarlogioskars/commitarium-codex-worker",
    "ghcr.io/einarlogioskars/commitarium-claude-worker",
    "ghcr.io/einarlogioskars/commitarium-voice",
    "ghcr.io/einarlogioskars/commitarium-voice-card",
];
const ENVIRONMENT_REPOSITORIES: &[&str] = &[
    "commitarium-codex-environment",
    "commitarium-claude-environment",
];
/// Compose names preview, check and deployment images after their project.
const PREVIEW_IMAGES: &str = "commitarium-preview-*";
/// How long an unused preview image is kept, so a preview opened again soon
/// starts without a rebuild.
const PREVIEW_IMAGE_KEEP: &str = "48h";
/// How long build cache no build has used is kept.
const BUILD_CACHE_KEEP: &str = "48h";
/// The most build cache kept, however recent: this share of the disk, but
/// no less than `BUILD_CACHE_LEAST`, so a small server does not build every
/// deploy from nothing, and no more than `BUILD_CACHE_MOST`: cache is
/// rebuilt, so it does not grow with the disk the way the user's own work
/// may.
const BUILD_CACHE_PERCENT: u64 = 10;
const BUILD_CACHE_LEAST: u64 = 5 * 1024 * 1024 * 1024;
const BUILD_CACHE_MOST: u64 = 20 * 1024 * 1024 * 1024;
/// How often the host tidies up on its own.
const TIDY_EVERY: Duration = Duration::from_secs(6 * 60 * 60);
/// How often the host checks its disk.
const CHECK_DISK_EVERY: Duration = Duration::from_secs(30 * 60);
/// Below this much free the disk is low, and on a server below this share
/// too. This computer's disk is the user's, and large: a tenth of it free
/// is not low, and clearing caches would not be what fills it.
const LOW_DISK_BYTES: u64 = 5 * 1024 * 1024 * 1024;
const LOW_DISK_PERCENT: u64 = 10;
const COMPOSE_PROJECT_LABEL: &str = "com.docker.compose.project";
const COMPOSE_VOLUME_LABEL: &str = "com.docker.compose.volume";
const NONE: &str = "<none>";

/// One image reference as `docker image ls` lists it.
#[derive(Clone, Debug, Default)]
struct ImageRow {
    id: String,
    repository: String,
    tag: String,
    size: String,
    /// The Compose project label, read only for untagged images.
    project: Option<String>,
    /// Whether the image carries the environment base-image label, read only
    /// for untagged images.
    environment_build: bool,
}

/// One named volume as `docker volume ls` lists it.
#[derive(Clone, Debug, Default)]
struct VolumeRow {
    name: String,
    project: String,
    volume: String,
    /// No container, running or stopped, mounts it.
    dangling: bool,
}

/// What a cleanup would remove, and why.
#[derive(Debug, Eq, PartialEq)]
struct Removal {
    /// The tag to untag, or the ID of an untagged image or a volume's name.
    reference: String,
    size: String,
    reason: &'static str,
}

/// How thorough a cleanup is.
#[derive(Clone, Copy, Default)]
struct Sweep {
    /// Docker is Commitarium's alone, as on a server: remove the images of
    /// projects the coordinator does not have. On this computer another
    /// Commitarium may share Docker.
    own_docker: bool,
    /// The disk is low: unused preview images and build cache go however
    /// recent.
    low_disk: bool,
}

static RUNNING: AtomicBool = AtomicBool::new(false);

/// Run a cleanup in the background, at most one at a time. Safe to call
/// whenever Commitarium may have replaced an image.
pub(crate) fn spawn() {
    if RUNNING.swap(true, Ordering::AcqRel) {
        return;
    }
    std::thread::spawn(|| {
        run(Sweep::default());
        RUNNING.store(false, Ordering::Release);
    });
}

/// Clears all that can be rebuilt, now, and returns when it is done: for a
/// server about to give up something that cannot be, such as a backup.
/// Waits for a cleanup that is under way, for a while.
pub(crate) fn clear_rebuildable() {
    let waited = Instant::now();
    while RUNNING.swap(true, Ordering::AcqRel) {
        if waited.elapsed() >= Duration::from_secs(10 * 60) {
            return;
        }
        std::thread::sleep(Duration::from_secs(1));
    }
    eprintln!("[cleanup] the disk is short of room: clearing all that can be rebuilt");
    run(Sweep {
        own_docker: true,
        low_disk: true,
    });
    RUNNING.store(false, Ordering::Release);
}

/// The disk the host's data is on, whose size sets how much build cache is
/// kept. Unset until `keep_tidy`: then only the cache's age limits it.
static DISK: OnceLock<PathBuf> = OnceLock::new();

/// Tidy up every few hours for as long as the host runs, and check the disk
/// where `data_dir` lives more often, clearing all that can be rebuilt when
/// it runs low. A server, whose Docker is Commitarium's alone, also removes
/// the images of deleted projects.
pub fn keep_tidy(data_dir: &Path, server: bool) {
    let data_dir = data_dir.to_path_buf();
    let _ = DISK.set(data_dir.clone());
    std::thread::spawn(move || {
        let mut last: Option<Instant> = None;
        loop {
            std::thread::sleep(CHECK_DISK_EVERY);
            let low_disk = running_low(&data_dir, server);
            let due = last.is_none_or(|last| last.elapsed() >= TIDY_EVERY);
            if !(low_disk || due) || RUNNING.swap(true, Ordering::AcqRel) {
                continue;
            }
            if low_disk {
                eprintln!("[cleanup] the disk is low: clearing all that can be rebuilt");
            }
            run(Sweep {
                own_docker: server,
                low_disk,
            });
            RUNNING.store(false, Ordering::Release);
            last = Some(Instant::now());
            if low_disk && running_low(&data_dir, server) {
                eprintln!("[cleanup] the disk is still low after cleaning up");
            }
        }
    });
}

fn running_low(dir: &Path, server: bool) -> bool {
    if server {
        return disk_low(dir);
    }
    fs2::available_space(dir).is_ok_and(|available| available < LOW_DISK_BYTES)
}

/// Whether the disk holding `dir` has under 5 GB or a tenth free.
pub(crate) fn disk_low(dir: &Path) -> bool {
    let (Ok(available), Ok(total)) = (fs2::available_space(dir), fs2::total_space(dir)) else {
        return false;
    };
    low(available, total)
}

fn low(available: u64, total: u64) -> bool {
    available < LOW_DISK_BYTES
        || available.saturating_mul(100) < total.saturating_mul(LOW_DISK_PERCENT)
}

fn run(sweep: Sweep) {
    crate::workspace_net::prune();
    // Environment derivatives are tagged before the overlay selects them;
    // waiting for the builds keeps a new one from looking unused.
    let _images = environment::environment_images_lock();
    match plan_images(docker::release_mode().then(release_tag).flatten()) {
        Ok(removals) => {
            for removal in removals {
                remove("image", &removal);
            }
        }
        Err(error) => eprintln!("[cleanup] images: {error}"),
    }
    match plan_preview_images(sweep.low_disk, sweep.own_docker) {
        Ok(removals) => {
            for removal in removals {
                remove("image", &removal);
            }
        }
        Err(error) => eprintln!("[cleanup] preview images: {error}"),
    }
    match plan_volumes() {
        Ok(removals) => {
            for removal in removals {
                remove("volume", &removal);
            }
        }
        Err(error) => eprintln!("[cleanup] volumes: {error}"),
    }
    // After a build too: that is when the cache grew, and what the build
    // just used is the last to go.
    let ceiling = DISK
        .get()
        .and_then(|disk| fs2::total_space(disk).ok())
        .map(build_cache_ceiling);
    prune_build_cache(sweep.low_disk, ceiling);
}

/// Unused preview, check and deployment images built over two days ago, any
/// unused one when the disk is low, and on a server at once those of a
/// project that was deleted. A deployment's image stays while its container exists, running
/// or stopped.
fn plan_preview_images(low_disk: bool, own_docker: bool) -> Result<Vec<Removal>, String> {
    let list = |until: Option<&str>| -> Result<Vec<ImageRow>, String> {
        let reference = format!("reference={PREVIEW_IMAGES}");
        let mut args = vec!["image", "ls", "--no-trunc", "--filter", &reference];
        let until = until.map(|until| format!("until={until}"));
        if let Some(until) = &until {
            args.extend(["--filter", until]);
        }
        args.extend(["--format", "{{.ID}}\t{{.Repository}}\t{{.Tag}}\t{{.Size}}"]);
        Ok(parse_images(&docker_output(&args)?))
    };
    let images = list(None)?;
    let old: HashSet<String> = if low_disk {
        images.iter().map(|image| image.id.clone()).collect()
    } else {
        list(Some(PREVIEW_IMAGE_KEEP))?
            .into_iter()
            .map(|image| image.id)
            .collect()
    };
    Ok(select_preview_images(
        &images,
        &old,
        &used_images()?,
        own_docker.then(projects).flatten().as_ref(),
        low_disk,
    ))
}

/// The projects the coordinator has, or `None` when it does not answer: then
/// no image counts as a deleted project's.
fn projects() -> Option<HashSet<String>> {
    #[derive(serde::Deserialize)]
    struct Project {
        id: String,
    }
    let projects = crate::runtime::block_on(async {
        reqwest::Client::new()
            .get(crate::preview::coordinator_url("/api/v1/projects"))
            .bearer_auth(crate::bootstrap::coordinator_token())
            .timeout(Duration::from_secs(10))
            .send()
            .await
            .ok()?
            .error_for_status()
            .ok()?
            .json::<Vec<Project>>()
            .await
            .ok()
    })?;
    Some(projects.into_iter().map(|project| project.id).collect())
}

/// The project an image was built for: its Compose project, and so its
/// repository, starts `commitarium-preview-<project>-`.
fn image_project(repository: &str) -> Option<&str> {
    repository
        .strip_prefix(crate::preview::PREVIEW_TEMP_PREFIX)?
        .split('-')
        .next()
        .filter(|project| !project.is_empty())
}

fn select_preview_images(
    images: &[ImageRow],
    old: &HashSet<String>,
    used: &HashSet<String>,
    projects: Option<&HashSet<String>>,
    low_disk: bool,
) -> Vec<Removal> {
    images
        .iter()
        .filter(|image| !used.contains(&image.id) && image.tag != NONE)
        .filter_map(|image| {
            let project = image_project(&image.repository)?;
            let reason = if projects.is_some_and(|projects| !projects.contains(project)) {
                "an image of a deleted project"
            } else if low_disk {
                "a preview image, while the disk is low"
            } else if old.contains(&image.id) {
                "a preview image unused for two days"
            } else {
                return None;
            };
            Some(Removal {
                reference: format!("{}:{}", image.repository, image.tag),
                size: image.size.clone(),
                reason,
            })
        })
        .collect()
}

/// How much build cache a disk of `total` bytes keeps.
fn build_cache_ceiling(total: u64) -> u64 {
    let share = u128::from(total) * u128::from(BUILD_CACHE_PERCENT) / 100;
    u64::try_from(share)
        .unwrap_or(u64::MAX)
        .clamp(BUILD_CACHE_LEAST, BUILD_CACHE_MOST)
}

/// The `docker builder prune` runs that keep the cache small, in order:
/// all of it when the disk is low; otherwise what no build has used for two
/// days, then the least recently used of the rest down to the ceiling.
/// `--all` takes in every kind of cache record; it removes no image.
fn build_cache_prunes(low_disk: bool, ceiling: Option<u64>) -> Vec<Vec<String>> {
    let prune = |more: &[&str]| -> Vec<String> {
        ["builder", "prune", "--force", "--all"]
            .iter()
            .chain(more)
            .map(|arg| arg.to_string())
            .collect()
    };
    if low_disk {
        return vec![prune(&[])];
    }
    let mut prunes = vec![prune(&["--filter", &format!("until={BUILD_CACHE_KEEP}")])];
    // Never a ceiling of nothing: BuildKit reads 0 as no ceiling at all, and
    // would then prune everything.
    if let Some(ceiling) = ceiling.filter(|ceiling| *ceiling > 0) {
        prunes.push(prune(&["--max-used-space", &ceiling.to_string()]));
    }
    prunes
}

/// Docker before 28 has no `--max-used-space`; its `--keep-storage` prunes
/// down to a size the same way.
fn with_older_ceiling_flag(args: &[String]) -> Option<Vec<String>> {
    args.iter().any(|arg| arg == "--max-used-space").then(|| {
        args.iter()
            .map(|arg| match arg.as_str() {
                "--max-used-space" => "--keep-storage".to_string(),
                _ => arg.clone(),
            })
            .collect()
    })
}

fn prune_build_cache(low_disk: bool, ceiling: Option<u64>) {
    for args in build_cache_prunes(low_disk, ceiling) {
        let run =
            |args: &[String]| docker_output(&args.iter().map(String::as_str).collect::<Vec<_>>());
        let result = run(&args).or_else(|error| match with_older_ceiling_flag(&args) {
            Some(older) if error.contains("unknown flag") => run(&older),
            _ => Err(error),
        });
        match result {
            Ok(output) => {
                if let Some(total) = output.lines().find(|line| line.starts_with("Total")) {
                    eprintln!("[cleanup] build cache: {total}");
                }
            }
            Err(error) => eprintln!("[cleanup] build cache: {error}"),
        }
    }
}

fn release_tag() -> Option<String> {
    std::env::var("COMMITARIUM_IMAGE_TAG")
        .ok()
        .filter(|tag| !tag.is_empty())
}

fn remove(kind: &str, removal: &Removal) {
    // Without --force Docker itself still refuses anything a container uses.
    match docker::docker_command()
        .args([kind, "rm", &removal.reference])
        .output()
    {
        Ok(output) if output.status.success() => eprintln!(
            "[cleanup] removed {kind} {} ({}, {})",
            removal.reference, removal.reason, removal.size
        ),
        Ok(output) => eprintln!(
            "[cleanup] could not remove {kind} {}: {}",
            removal.reference,
            String::from_utf8_lossy(&output.stderr).trim()
        ),
        Err(error) => eprintln!(
            "[cleanup] could not remove {kind} {}: {error}",
            removal.reference
        ),
    }
}

fn plan_images(release_tag: Option<String>) -> Result<Vec<Removal>, String> {
    let mut images = parse_images(&docker_output(&[
        "image",
        "ls",
        "--all",
        "--no-trunc",
        "--format",
        "{{.ID}}\t{{.Repository}}\t{{.Tag}}\t{{.Size}}",
    ])?);
    label_untagged(&mut images)?;
    let used = used_images()?;
    let selected = environment::approved_environment_images()?;
    Ok(select_images(
        &images,
        &used,
        release_tag.as_deref(),
        &selected,
    ))
}

/// Read the labels of the untagged images, which alone decide whether an
/// untagged image came from one of Commitarium's builds.
fn label_untagged(images: &mut [ImageRow]) -> Result<(), String> {
    let ids: Vec<String> = images
        .iter()
        .filter(|image| image.repository == NONE && image.tag == NONE)
        .map(|image| image.id.clone())
        .collect::<HashSet<_>>()
        .into_iter()
        .collect();
    if ids.is_empty() {
        return Ok(());
    }
    let mut args = vec!["image", "inspect", "--format", "{{.Id}}\t{{json .Config}}"];
    args.extend(ids.iter().map(String::as_str));
    for line in docker_output(&args)?.lines() {
        let Some((id, config)) = line.split_once('\t') else {
            continue;
        };
        let labels = serde_json::from_str::<serde_json::Value>(config)
            .ok()
            .and_then(|config| config.get("Labels").cloned())
            .unwrap_or_default();
        for image in images.iter_mut().filter(|image| image.id == id) {
            image.project = labels
                .get(COMPOSE_PROJECT_LABEL)
                .and_then(serde_json::Value::as_str)
                .map(str::to_string);
            image.environment_build = labels.get(environment::BASE_IMAGE_LABEL).is_some();
        }
    }
    Ok(())
}

/// The image IDs of every container, running or stopped.
fn used_images() -> Result<HashSet<String>, String> {
    let containers = docker_output(&["ps", "--all", "--quiet", "--no-trunc"])?;
    let containers: Vec<&str> = containers.split_whitespace().collect();
    if containers.is_empty() {
        return Ok(HashSet::new());
    }
    let mut args = vec!["container", "inspect", "--format", "{{.Image}}"];
    args.extend(containers);
    Ok(docker_output(&args)?
        .lines()
        .map(str::trim)
        .filter(|id| !id.is_empty())
        .map(str::to_string)
        .collect())
}

fn plan_volumes() -> Result<Vec<Removal>, String> {
    let volumes = parse_volumes(
        &docker_output(&[
            "volume",
            "ls",
            "--filter",
            &format!("label={COMPOSE_PROJECT_LABEL}={}", docker::PROJECT_NAME),
            "--format",
            &format!(
                "{{{{.Name}}}}\t{{{{.Label \"{COMPOSE_PROJECT_LABEL}\"}}}}\t{{{{.Label \"{COMPOSE_VOLUME_LABEL}\"}}}}"
            ),
        ])?,
        &docker_output(&["volume", "ls", "--quiet", "--filter", "dangling=true"])?,
    );
    // Only the coordinator's own answer counts; a cached or failed list
    // could leave out an agent that still exists.
    let agents: Vec<String> = agents::fetch(false)?
        .into_iter()
        .map(|agent| agent.id)
        .collect();
    Ok(select_volumes(&volumes, &agents))
}

fn docker_output(args: &[&str]) -> Result<String, String> {
    let output = docker::docker_command()
        .args(args)
        .output()
        .map_err(|e| format!("docker {}: {e}", args[..2].join(" ")))?;
    if !output.status.success() {
        return Err(format!(
            "docker {}: {}",
            args[..2].join(" "),
            String::from_utf8_lossy(&output.stderr).trim()
        ));
    }
    Ok(String::from_utf8_lossy(&output.stdout).into_owned())
}

fn parse_images(listing: &str) -> Vec<ImageRow> {
    listing
        .lines()
        .filter_map(|line| {
            let mut fields = line.split('\t');
            let row = ImageRow {
                id: fields.next()?.trim().to_string(),
                repository: fields.next()?.trim().to_string(),
                tag: fields.next()?.trim().to_string(),
                size: fields.next().unwrap_or_default().trim().to_string(),
                ..ImageRow::default()
            };
            (!row.id.is_empty()).then_some(row)
        })
        .collect()
}

fn parse_volumes(listing: &str, dangling: &str) -> Vec<VolumeRow> {
    let dangling: HashSet<&str> = dangling.split_whitespace().collect();
    listing
        .lines()
        .filter_map(|line| {
            let mut fields = line.split('\t');
            let name = fields.next()?.trim().to_string();
            Some(VolumeRow {
                dangling: dangling.contains(name.as_str()),
                project: fields.next()?.trim().to_string(),
                volume: fields.next()?.trim().to_string(),
                name,
            })
        })
        .collect()
}

/// The images to remove: old release tags (only given the running release's
/// tag), environment derivatives the overlay no longer selects, and untagged
/// images of Commitarium's builds. Anything a container uses is kept.
fn select_images(
    images: &[ImageRow],
    used: &HashSet<String>,
    release_tag: Option<&str>,
    selected_environments: &[String],
) -> Vec<Removal> {
    let mut removals = Vec::new();
    let mut seen = HashSet::new();
    for image in images {
        if used.contains(&image.id) {
            continue;
        }
        let tagged = image.repository != NONE && image.tag != NONE;
        let reference = format!("{}:{}", image.repository, image.tag);
        let (reference, reason) = if tagged
            && release_tag.is_some_and(|current| image.tag != current)
            && RELEASE_REPOSITORIES.contains(&image.repository.as_str())
        {
            (reference, "an earlier release")
        } else if tagged
            && ENVIRONMENT_REPOSITORIES.contains(&image.repository.as_str())
            && !selected_environments.contains(&reference)
        {
            (reference, "a replaced agent environment")
        } else if !tagged
            && (image.environment_build
                || image.project.as_deref().is_some_and(|project| {
                    project == docker::PROJECT_NAME
                        || project.starts_with(crate::preview::PREVIEW_TEMP_PREFIX)
                }))
        {
            (image.id.clone(), "an untagged Commitarium build")
        } else {
            continue;
        };
        if seen.insert(reference.clone()) {
            removals.push(Removal {
                reference,
                size: image.size.clone(),
                reason,
            });
        }
    }
    removals
}

/// The volumes of removed agents that no container mounts. Without any
/// agent listed nothing is removed, so a coordinator that has lost its
/// agents never costs the user their logins.
fn select_volumes(volumes: &[VolumeRow], agents: &[String]) -> Vec<Removal> {
    if agents.is_empty() {
        return Vec::new();
    }
    volumes
        .iter()
        .filter(|volume| {
            volume.dangling
                && volume.project == docker::PROJECT_NAME
                && volume.name == format!("{}_{}", docker::PROJECT_NAME, volume.volume)
                && removed_agent_volume(&volume.volume, agents)
        })
        .map(|volume| Removal {
            reference: volume.name.clone(),
            size: String::new(),
            reason: "a removed agent",
        })
        .collect()
}

/// Whether `volume` is the provider or journal volume of an agent that is
/// not in `agents`.
fn removed_agent_volume(volume: &str, agents: &[String]) -> bool {
    let Some(id) = volume.strip_prefix("agent-").and_then(|rest| {
        rest.strip_suffix("-profile")
            .or_else(|| rest.strip_suffix("-journal"))
    }) else {
        return false;
    };
    agents::valid_id(id) && !agents.iter().any(|agent| agent == id) && {
        let (profile, journal) = agents::volumes(id);
        volume == profile || volume == journal
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn unused_preview_images_go_and_used_or_others_stay() {
        let images = [
            tagged("a", "commitarium-preview-prj_1-web:latest"),
            tagged("b", "commitarium-preview-prj_1-check-api:latest"),
            // A deployment's, its container stopped but kept.
            tagged("c", "commitarium-preview-prj_1-live-web:latest"),
            tagged("d", "someone-preview-web:latest"),
            untagged("e", None, false),
        ];
        let used = HashSet::from(["c".to_string()]);
        let old = HashSet::from(["a", "b", "c", "d", "e"].map(String::from));
        let projects = HashSet::from(["prj_1".to_string()]);
        assert_eq!(
            references(&select_preview_images(
                &images,
                &old,
                &used,
                Some(&projects),
                false
            )),
            [
                "commitarium-preview-prj_1-web:latest",
                "commitarium-preview-prj_1-check-api:latest"
            ]
        );
    }

    #[test]
    fn a_deleted_projects_images_go_at_once_and_recent_ones_stay() {
        let images = [
            tagged("a", "commitarium-preview-prj_1-web:latest"),
            tagged("b", "commitarium-preview-prj_gone-web:latest"),
            tagged("c", "commitarium-preview-prj_gone-live-web:latest"),
        ];
        let used = HashSet::from(["c".to_string()]);
        let projects = HashSet::from(["prj_1".to_string()]);
        let none = HashSet::new();
        assert_eq!(
            references(&select_preview_images(
                &images,
                &none,
                &used,
                Some(&projects),
                false
            )),
            ["commitarium-preview-prj_gone-web:latest"]
        );
        // A coordinator that does not answer deletes nothing on its word.
        assert!(select_preview_images(&images, &none, &used, None, false).is_empty());
        assert_eq!(
            references(&select_preview_images(&images, &none, &used, None, true)).len(),
            2
        );
    }

    #[test]
    fn a_disk_is_low_under_five_gigabytes_or_a_tenth_free() {
        const GB: u64 = 1024 * 1024 * 1024;
        assert!(!low(27 * GB, 38 * GB));
        assert!(low(4 * GB, 38 * GB));
        assert!(low(9 * GB, 100 * GB));
        assert!(!low(11 * GB, 100 * GB));
    }

    #[test]
    fn build_cache_is_kept_under_a_share_of_the_disk() {
        const GB: u64 = 1024 * 1024 * 1024;
        // A tenth of the disk.
        assert_eq!(build_cache_ceiling(80 * GB), 8 * GB);
        // A small server keeps enough to build from: never under 5 GB, and
        // never nothing, whatever the disk's size reads as.
        assert_eq!(build_cache_ceiling(40 * GB), 5 * GB);
        assert_eq!(build_cache_ceiling(0), 5 * GB);
        // A large disk keeps no more for it: cache is rebuilt.
        assert_eq!(build_cache_ceiling(200 * GB), 20 * GB);
        assert_eq!(build_cache_ceiling(2000 * GB), 20 * GB);
    }

    #[test]
    fn build_cache_goes_by_age_then_by_size_and_all_of_it_on_a_low_disk() {
        let words = |prune: &Vec<String>| prune.join(" ");
        let prunes = build_cache_prunes(false, Some(4_000_000_000));
        assert_eq!(
            prunes.iter().map(words).collect::<Vec<_>>(),
            [
                "builder prune --force --all --filter until=48h",
                "builder prune --force --all --max-used-space 4000000000",
            ]
        );
        // Without a disk to size it by, only the age limits it.
        assert_eq!(
            build_cache_prunes(false, None)
                .iter()
                .map(words)
                .collect::<Vec<_>>(),
            ["builder prune --force --all --filter until=48h"]
        );
        assert_eq!(
            build_cache_prunes(true, Some(4_000_000_000))
                .iter()
                .map(words)
                .collect::<Vec<_>>(),
            ["builder prune --force --all"]
        );
        // A ceiling of 0 would read as none and prune everything.
        assert_eq!(
            build_cache_prunes(false, Some(0))
                .iter()
                .map(words)
                .collect::<Vec<_>>(),
            ["builder prune --force --all --filter until=48h"]
        );
        // An older Docker names the ceiling differently.
        assert_eq!(
            with_older_ceiling_flag(&prunes[1]).map(|older| words(&older)),
            Some("builder prune --force --all --keep-storage 4000000000".to_string())
        );
        assert_eq!(with_older_ceiling_flag(&prunes[0]), None);
    }

    fn tagged(id: &str, reference: &str) -> ImageRow {
        let (repository, tag) = reference.rsplit_once(':').unwrap();
        ImageRow {
            id: id.into(),
            repository: repository.into(),
            tag: tag.into(),
            size: "1GB".into(),
            ..ImageRow::default()
        }
    }

    fn untagged(id: &str, project: Option<&str>, environment_build: bool) -> ImageRow {
        ImageRow {
            id: id.into(),
            repository: NONE.into(),
            tag: NONE.into(),
            size: "1GB".into(),
            project: project.map(str::to_string),
            environment_build,
        }
    }

    fn references(removals: &[Removal]) -> Vec<&str> {
        removals
            .iter()
            .map(|removal| removal.reference.as_str())
            .collect()
    }

    #[test]
    fn earlier_releases_go_and_the_running_one_stays() {
        let images = [
            tagged("a", "ghcr.io/einarlogioskars/commitarium-coordinator:0.7.0"),
            tagged("b", "ghcr.io/einarlogioskars/commitarium-coordinator:0.8.0"),
            tagged(
                "c",
                "ghcr.io/einarlogioskars/commitarium-claude-worker:0.7.0",
            ),
            tagged(
                "d",
                "ghcr.io/einarlogioskars/commitarium-codex-worker:0.6.0",
            ),
            // Still used by a stopped container.
            tagged("e", "ghcr.io/einarlogioskars/commitarium-worker:0.7.0"),
            // Not Commitarium's.
            tagged("f", "ghcr.io/someone/commitarium-worker:0.7.0"),
            tagged("g", "postgres:16-alpine"),
        ];
        let used = HashSet::from(["e".to_string()]);
        assert_eq!(
            references(&select_images(&images, &used, Some("0.8.0"), &[])),
            [
                "ghcr.io/einarlogioskars/commitarium-coordinator:0.7.0",
                "ghcr.io/einarlogioskars/commitarium-claude-worker:0.7.0",
                "ghcr.io/einarlogioskars/commitarium-codex-worker:0.6.0",
            ]
        );
    }

    #[test]
    fn development_keeps_every_release_and_its_own_builds() {
        let images = [
            tagged("a", "ghcr.io/einarlogioskars/commitarium-coordinator:0.7.0"),
            tagged("b", "commitarium-coordinator:latest"),
            tagged("c", "commitarium-codex-agent-worker:latest"),
            tagged("d", "commitarium-claude-worker:latest"),
            tagged("e", "commitarium-preview-prj_1-web:latest"),
        ];
        assert!(select_images(&images, &HashSet::new(), None, &[]).is_empty());
    }

    #[test]
    fn only_the_selected_and_running_environments_stay() {
        let images = [
            tagged("a", "commitarium-codex-environment:new"),
            tagged("b", "commitarium-codex-environment:old"),
            tagged("c", "commitarium-claude-environment:new"),
            tagged("d", "commitarium-claude-environment:old"),
            tagged("e", "commitarium-claude-environment:running"),
            tagged("f", "someone-codex-environment:old"),
        ];
        let used = HashSet::from(["e".to_string()]);
        let selected = [
            "commitarium-codex-environment:new".to_string(),
            "commitarium-claude-environment:new".to_string(),
        ];
        assert_eq!(
            references(&select_images(&images, &used, None, &selected)),
            [
                "commitarium-codex-environment:old",
                "commitarium-claude-environment:old"
            ]
        );
        // Without an approved environment every unused derivative goes.
        assert_eq!(
            select_images(&images, &used, None, &[]).len(),
            4,
            "the running derivative stays"
        );
    }

    #[test]
    fn untagged_images_go_only_when_commitarium_built_them() {
        let images = [
            untagged("stack", Some("commitarium"), false),
            untagged("preview", Some("commitarium-preview-prj_1"), false),
            untagged("check", Some("commitarium-preview-prj_1-check"), false),
            untagged("environment", None, true),
            untagged("other-project", Some("odyno"), false),
            untagged("lookalike", Some("commitarium-other"), false),
            untagged("unlabelled", None, false),
            untagged("running", Some("commitarium"), false),
            // Listed once per platform or reference: removed once.
            untagged("stack", Some("commitarium"), false),
        ];
        let used = HashSet::from(["running".to_string()]);
        assert_eq!(
            references(&select_images(&images, &used, Some("0.8.0"), &[])),
            ["stack", "preview", "check", "environment"]
        );
    }

    #[test]
    fn image_listings_are_parsed_with_their_sizes() {
        let rows = parse_images(
            "sha256:aa\tghcr.io/einarlogioskars/commitarium-worker\t0.7.0\t61.9MB\nsha256:bb\t<none>\t<none>\t1GB\n\n",
        );
        assert_eq!(rows.len(), 2);
        assert_eq!(rows[0].tag, "0.7.0");
        assert_eq!(rows[0].size, "61.9MB");
        assert_eq!(rows[1].repository, NONE);
    }

    fn volume_line(name: &str) -> String {
        let (project, volume) = name.split_once('_').unwrap();
        format!("{name}\t{project}\t{volume}\n")
    }

    #[test]
    fn only_unmounted_volumes_of_removed_agents_go() {
        let listing: String = [
            "commitarium_agent-gone-profile",
            "commitarium_agent-gone-journal",
            "commitarium_agent-kept-profile",
            "commitarium_agent-kept-journal",
            "commitarium_agent-mounted-profile",
            "commitarium_codex-profile",
            "commitarium_codex-reviewer-profile",
            "commitarium_claude-worker-journal",
            "commitarium_coordinator-data",
            "commitarium_forgejo-data",
            "commitarium_commitarium-credentials",
            "commitarium_commitarium-toolchains",
            "commitarium_codex-cli",
            "commitarium_agent-codex-profile",
            "commitarium_agent--profile",
        ]
        .iter()
        .map(|name| volume_line(name))
        .collect();
        let dangling = listing
            .lines()
            .filter_map(|line| line.split('\t').next())
            .filter(|name| !name.is_empty() && *name != "commitarium_agent-mounted-profile")
            .collect::<Vec<_>>()
            .join("\n");
        let volumes = parse_volumes(&listing, &dangling);
        let agents = ["kept".to_string(), "codex".to_string()];
        assert_eq!(
            references(&select_volumes(&volumes, &agents)),
            [
                "commitarium_agent-gone-profile",
                "commitarium_agent-gone-journal"
            ]
        );
    }

    #[test]
    fn volumes_of_other_projects_and_without_agents_stay() {
        let volumes = parse_volumes(
            "odyno_agent-gone-profile\todyno\tagent-gone-profile\ncommitarium-preview-prj_1.data\tcommitarium-preview-prj_1\tdata\nother_name\tcommitarium\tagent-gone-journal\n",
            "odyno_agent-gone-profile\ncommitarium-preview-prj_1.data\nother_name\n",
        );
        assert!(select_volumes(&volumes, &["kept".to_string()]).is_empty());
        let gone = parse_volumes(
            "commitarium_agent-gone-profile\tcommitarium\tagent-gone-profile\n",
            "commitarium_agent-gone-profile\n",
        );
        assert!(select_volumes(&gone, &[]).is_empty());
        assert_eq!(select_volumes(&gone, &["kept".to_string()]).len(), 1);
    }

    /// Lists what a cleanup would remove from this machine's Docker, as an
    /// installed release of this version would, without removing anything.
    #[test]
    #[ignore = "reads the local Docker and coordinator"]
    fn live_dry_run() {
        if std::env::var_os("COMMITARIUM_ENVIRONMENT_COMPOSE_FILE").is_none() {
            let home = std::env::var("HOME").unwrap();
            std::env::set_var(
                "COMMITARIUM_ENVIRONMENT_COMPOSE_FILE",
                format!("{home}/Library/Application Support/com.einarlogi.commitarium/runtime/compose.environment.yml"),
            );
        }
        let release = env!("CARGO_PKG_VERSION").to_string();
        for removal in plan_images(Some(release)).unwrap() {
            println!(
                "image\t{}\t{}\t{}",
                removal.reference, removal.size, removal.reason
            );
        }
        for removal in plan_volumes().unwrap() {
            println!("volume\t{}\t{}", removal.reference, removal.reason);
        }
    }
}
