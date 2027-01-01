//! A server's own backups (SERVER_COMPLETE_PLAN.md, S1): kept in its data
//! directory, made each night and on request, only the newest kept. They use
//! the same code and format as the app's, so either restores the other's.
//! Kept on the server, they do not survive losing it; the user is told so.

use crate::backup::{self, BackupResult};
use crate::cli_updates::CliUpdater;
use crate::events::Events;
use crate::profiles::ProfileManager;
use crate::runtime::block_on;
use crate::{docker, preview};
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

const DIR: &str = "backups";
const PREFIX: &str = "backup-";
const EVERY: Duration = Duration::from_secs(24 * 60 * 60);
/// How often the nightly backup checks whether one is due, and whether the
/// agents are quiet enough: a backup stops the stack for a while.
const CHECK_EVERY: Duration = Duration::from_secs(15 * 60);
/// How long a nightly backup that failed waits before the next try: each
/// try stops the stack, and what failed it is seldom gone in minutes.
const RETRY_AFTER: Duration = Duration::from_secs(24 * 60 * 60);
pub const PROGRESS_EVENT: &str = "backup_progress";
/// The host's own files a backup carries: what is published and deployed.
/// Device keys stay out: a backup is no way into a server. authentik's
/// secrets go in, with its database: one is no use without the other.
const STATE_FILES: &[&str] = &[
    "publishing.json",
    "deployments.json",
    crate::authentik::FILE,
];

/// A backup as the list shows it.
#[derive(Serialize)]
pub struct Kept {
    name: String,
    created_at_unix_seconds: u64,
    app_version: String,
    /// Bytes on disk.
    size: u64,
}

#[derive(Deserialize)]
struct Manifest {
    app_version: String,
    created_at_unix_seconds: u64,
}

#[derive(Clone)]
pub struct ServerBackups {
    dir: PathBuf,
    data_dir: PathBuf,
    /// One backup or restore at a time.
    running: Arc<Mutex<()>>,
    /// Which one is under way, for the app to tell a stopped stack from a
    /// server it cannot reach.
    underway: Arc<Mutex<Option<&'static str>>>,
}

/// What a backup needs of the host to stop and start the stack.
pub struct Stack<'a> {
    pub events: Events,
    pub profiles: &'a ProfileManager,
    pub updater: &'a CliUpdater,
}

impl ServerBackups {
    pub fn new(data_dir: &Path) -> Self {
        Self {
            dir: data_dir.join(DIR),
            data_dir: data_dir.to_path_buf(),
            running: Arc::default(),
            underway: Arc::default(),
        }
    }

    /// "backup" or "restore" while one runs.
    pub fn underway(&self) -> Option<&'static str> {
        self.underway.lock().ok().and_then(|underway| *underway)
    }

    /// Held while no backup or restore runs, and keeps one from starting:
    /// for whoever starts the stack. `None` while one runs.
    pub(crate) fn quiet(&self) -> Option<std::sync::MutexGuard<'_, ()>> {
        self.running.try_lock().ok()
    }

    fn mark(&self, what: Option<&'static str>) {
        if let Ok(mut underway) = self.underway.lock() {
            *underway = what;
        }
    }

    /// The backups kept, newest first.
    pub fn list(&self) -> Result<Vec<Kept>, String> {
        let Ok(entries) = fs::read_dir(&self.dir) else {
            return Ok(Vec::new());
        };
        let mut kept: Vec<Kept> = entries
            .flatten()
            .filter_map(|entry| {
                let name = entry.file_name().to_str()?.to_string();
                if !name.starts_with(PREFIX) {
                    return None;
                }
                let manifest: Manifest =
                    serde_json::from_slice(&fs::read(entry.path().join("manifest.json")).ok()?)
                        .ok()?;
                Some(Kept {
                    size: size_of(&entry.path()),
                    name,
                    created_at_unix_seconds: manifest.created_at_unix_seconds,
                    app_version: manifest.app_version,
                })
            })
            .collect();
        kept.sort_by_key(|kept| std::cmp::Reverse(kept.created_at_unix_seconds));
        Ok(kept)
    }

    /// Makes a backup now, and then removes the one before it. One backup
    /// is kept, and the old one goes only once the new one is whole, so a
    /// backup that fails costs nothing.
    pub fn create(&self, stack: &Stack) -> Result<BackupResult, String> {
        let _held = self.running.lock().map_err(|_| "a backup is unavailable")?;
        fs::create_dir_all(&self.dir).map_err(|e| format!("create {}: {e}", self.dir.display()))?;
        let name = format!("{PREFIX}{}", now());
        let destination = self.dir.join(&name);
        self.mark(Some("backup"));
        let result = self.with_context(stack, |ctx| backup::create(ctx, &destination));
        self.mark(None);
        // Whether it was made, not how the call ended: a backup is whole
        // and kept even when the stack did not start again after it.
        if destination.join("manifest.json").is_file() {
            self.keep_only(&name);
        }
        result
    }

    /// Restores one of the backups kept.
    pub fn restore(&self, stack: &Stack, name: &str) -> Result<BackupResult, String> {
        if !self.list()?.iter().any(|kept| kept.name == name) {
            return Err("there is no such backup".into());
        }
        let _held = self.running.lock().map_err(|_| "a backup is unavailable")?;
        let source = self.dir.join(name);
        self.mark(Some("restore"));
        let result = self.with_context(stack, |ctx| backup::restore(ctx, &source));
        self.mark(None);
        result
    }

    fn with_context<T>(
        &self,
        stack: &Stack,
        work: impl FnOnce(&backup::Context) -> Result<T, String>,
    ) -> Result<T, String> {
        let progress = |step: &str| {
            stack
                .events
                .publish(PROGRESS_EVENT, &serde_json::json!({ "step": step }))
        };
        let start_stack = || {
            block_on(docker::stack_start(
                stack.events.clone(),
                stack.profiles,
                stack.updater,
            ))
            .map(|_| ())
        };
        work(&backup::Context {
            state_dir: self.data_dir.clone(),
            state_files: STATE_FILES,
            progress: &progress,
            start_stack: &start_stack,
        })
    }

    /// Removes every backup but `name`, the one just made.
    fn keep_only(&self, name: &str) {
        let Ok(entries) = fs::read_dir(&self.dir) else {
            return;
        };
        for entry in entries.flatten() {
            let other = entry
                .file_name()
                .to_str()
                .is_some_and(|other| other.starts_with(PREFIX) && other != name);
            if other {
                let _ = fs::remove_dir_all(entry.path());
            }
        }
    }

    /// Makes a backup each night while the agents are quiet, for as long as
    /// the host runs. `make` says how it went: one that failed is not tried
    /// again for a day.
    pub fn keep_nightly(
        self,
        make: impl Fn(&ServerBackups) -> Result<(), String> + Send + 'static,
    ) {
        thread::spawn(move || {
            // What a host that was killed mid-backup left behind.
            if let Ok(_held) = self.running.lock() {
                backup::sweep_leftovers(&self.dir);
            }
            let mut failed_at = None;
            loop {
                thread::sleep(CHECK_EVERY);
                let newest = self
                    .list()
                    .ok()
                    .and_then(|kept| kept.first().map(|newest| newest.created_at_unix_seconds));
                if !due(newest, failed_at, now()) || agents_working() {
                    continue;
                }
                // A backup on a full disk could fill it: tidying up comes first.
                if crate::cleanup::disk_low(&self.data_dir) {
                    eprintln!("[backups] skipped tonight's backup: the disk is low");
                    continue;
                }
                failed_at = match make(&self) {
                    Ok(()) => None,
                    Err(error) => {
                        eprintln!(
                            "[backups] no backup tonight, and none is tried until tomorrow: {error}"
                        );
                        Some(now())
                    }
                };
            }
        });
    }
}

/// Whether the nightly backup should be made: the newest is a day old or
/// there is none, and the last try, if it failed, was a day ago.
fn due(newest: Option<u64>, failed_at: Option<u64>, now: u64) -> bool {
    let older_than = |at: u64, age: Duration| now.saturating_sub(at) >= age.as_secs();
    newest.is_none_or(|newest| older_than(newest, EVERY))
        && failed_at.is_none_or(|failed_at| older_than(failed_at, RETRY_AFTER))
}

/// Whether any work order is running: a backup stops the stack, which would
/// cut a turn short.
fn agents_working() -> bool {
    #[derive(Deserialize)]
    struct Attention {
        #[serde(default)]
        running: Vec<serde_json::Value>,
    }
    block_on(async {
        let response = reqwest::Client::new()
            .get(preview::coordinator_url("/api/v1/attention"))
            .bearer_auth(crate::bootstrap::coordinator_token())
            .send()
            .await
            .ok()?;
        response.json::<Attention>().await.ok()
    })
    // A coordinator that does not answer may be mid-start: wait for it.
    .is_none_or(|attention| !attention.running.is_empty())
}

fn size_of(path: &Path) -> u64 {
    fs::read_dir(path)
        .map(|entries| {
            entries
                .flatten()
                .map(|entry| match entry.metadata() {
                    Ok(meta) if meta.is_dir() => size_of(&entry.path()),
                    Ok(meta) => meta.len(),
                    Err(_) => 0,
                })
                .sum()
        })
        .unwrap_or(0)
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

    fn fake_backup(dir: &Path, name: &str, at: u64) {
        let path = dir.join(DIR).join(name);
        fs::create_dir_all(&path).unwrap();
        fs::write(
            path.join("manifest.json"),
            format!(r#"{{"app_version":"0.10.0","created_at_unix_seconds":{at}}}"#),
        )
        .unwrap();
    }

    #[test]
    fn backups_list_newest_first_and_only_the_one_just_made_is_kept() {
        let data = tempfile::tempdir().unwrap();
        for at in 1..=3 {
            fake_backup(data.path(), &format!("{PREFIX}{at}"), at);
        }
        fs::create_dir_all(data.path().join(DIR).join("not-a-backup")).unwrap();
        let backups = ServerBackups::new(data.path());
        let kept = backups.list().unwrap();
        assert_eq!(kept.len(), 3);
        assert_eq!(kept[0].created_at_unix_seconds, 3);
        // Kept by name, so a clock set back cannot cost the new backup.
        backups.keep_only(&format!("{PREFIX}2"));
        let kept = backups.list().unwrap();
        assert_eq!(kept.len(), 1);
        assert_eq!(kept[0].name, format!("{PREFIX}2"));
        assert!(data.path().join(DIR).join("not-a-backup").is_dir());
    }

    #[test]
    fn a_nightly_backup_is_due_a_day_after_the_last_and_a_day_after_a_failure() {
        const DAY: u64 = 24 * 60 * 60;
        let now = 10 * DAY;
        // None yet, or the newest is a day old.
        assert!(due(None, None, now));
        assert!(due(Some(now - DAY), None, now));
        assert!(!due(Some(now - DAY + 1), None, now));
        // A try that failed waits a day, however old the newest backup is:
        // every try stops the stack.
        assert!(!due(None, Some(now - 15 * 60), now));
        assert!(!due(Some(now - 5 * DAY), Some(now - DAY + 1), now));
        assert!(due(Some(now - 5 * DAY), Some(now - DAY), now));
        // A clock set back never makes one due early.
        assert!(!due(Some(now + DAY), None, now));
    }
}
