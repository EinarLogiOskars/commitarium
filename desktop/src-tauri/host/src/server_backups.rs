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
use std::sync::{Arc, Mutex, MutexGuard, TryLockError};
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
    /// Why the last nightly backup was not made, until one is.
    trouble: Arc<Mutex<Option<String>>>,
}

/// Says a backup or restore is under way until it is dropped, however the
/// work ends.
struct Underway<'a>(&'a ServerBackups);

impl Drop for Underway<'_> {
    fn drop(&mut self) {
        self.0.mark(None);
    }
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
            trouble: Arc::default(),
        }
    }

    /// "backup" or "restore" while one runs.
    pub fn underway(&self) -> Option<&'static str> {
        self.underway.lock().ok().and_then(|underway| *underway)
    }

    /// Held while no backup or restore runs, and keeps one from starting:
    /// for whoever starts the stack. `None` while one runs.
    pub(crate) fn quiet(&self) -> Option<MutexGuard<'_, ()>> {
        match self.running.try_lock() {
            Ok(held) => Some(held),
            // A backup that panicked is over: it holds nothing back.
            Err(TryLockError::Poisoned(poisoned)) => Some(poisoned.into_inner()),
            Err(TryLockError::WouldBlock) => None,
        }
    }

    /// Waits for its turn: one backup or restore at a time.
    fn turn(&self) -> MutexGuard<'_, ()> {
        self.running
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner())
    }

    fn mark(&self, what: Option<&'static str>) {
        *self
            .underway
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner()) = what;
    }

    fn begin(&self, what: &'static str) -> Underway<'_> {
        self.mark(Some(what));
        Underway(self)
    }

    /// One line for the server's facts while the nightly backup is not
    /// being made: how old the backup kept is, and why. `None` while all is
    /// well.
    pub(crate) fn trouble(&self) -> Option<String> {
        let error = self
            .trouble
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner())
            .clone()?;
        Some(trouble_line(self.newest(), &error, now()))
    }

    /// When the newest backup kept was made.
    fn newest(&self) -> Option<u64> {
        self.list()
            .ok()
            .and_then(|kept| kept.first().map(|newest| newest.created_at_unix_seconds))
    }

    fn set_trouble(&self, error: Option<String>) {
        *self
            .trouble
            .lock()
            .unwrap_or_else(|poisoned| poisoned.into_inner()) = error;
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
        let _held = self.turn();
        fs::create_dir_all(&self.dir).map_err(|e| format!("create {}: {e}", self.dir.display()))?;
        let name = format!("{PREFIX}{}", now());
        let destination = self.dir.join(&name);
        let underway = self.begin("backup");
        let result = self.with_context(stack, |ctx| backup::create(ctx, &destination));
        drop(underway);
        // Whether it was made, not how the call ended: a backup is whole
        // and kept even when the stack did not start again after it.
        if destination.join("manifest.json").is_file() {
            self.keep_only(&name);
            self.set_trouble(None);
        }
        result
    }

    /// Restores one of the backups kept.
    pub fn restore(&self, stack: &Stack, name: &str) -> Result<BackupResult, String> {
        if !self.list()?.iter().any(|kept| kept.name == name) {
            return Err("there is no such backup".into());
        }
        let _held = self.turn();
        let source = self.dir.join(name);
        let _underway = self.begin("restore");
        self.with_context(stack, |ctx| backup::restore(ctx, &source))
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
            {
                let _held = self.turn();
                backup::sweep_leftovers(&self.dir);
            }
            let mut failed_at = None;
            loop {
                thread::sleep(CHECK_EVERY);
                if !due(self.newest(), failed_at, now()) || agents_working() {
                    continue;
                }
                // A backup on a full disk could fill it: tidying up comes first.
                if crate::cleanup::disk_low(&self.data_dir) {
                    eprintln!("[backups] skipped tonight's backup: the disk is low");
                    self.set_trouble(Some("the disk is low".into()));
                    continue;
                }
                failed_at = match make(&self) {
                    Ok(()) => None,
                    Err(error) => {
                        eprintln!(
                            "[backups] no backup tonight, and none is tried until tomorrow: {error}"
                        );
                        // Said where the user will hear of it too: with one
                        // backup kept, a night missed is a backup growing
                        // old. Not when the backup was made and only the
                        // restart after it failed.
                        if due(self.newest(), None, now()) {
                            self.set_trouble(Some(error));
                        }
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

/// What the server's facts say while the nightly backup is not being made.
fn trouble_line(newest: Option<u64>, error: &str, now: u64) -> String {
    let kept = match newest.map(|newest| now.saturating_sub(newest) / EVERY.as_secs()) {
        None => "there is no backup".to_string(),
        Some(0) => "the backup kept is from today".to_string(),
        Some(1) => "the backup kept is a day old".to_string(),
        Some(days) => format!("the backup kept is {days} days old"),
    };
    format!("Backups: the nightly backup is not being made, and {kept}. Why: {error}")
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
    fn a_backup_that_panicked_holds_nothing_back() {
        let data = tempfile::tempdir().unwrap();
        let backups = ServerBackups::new(data.path());
        let poisoning = backups.clone();
        let _ = thread::spawn(move || {
            let _held = poisoning.turn();
            let _underway = poisoning.begin("backup");
            panic!("a backup that panics");
        })
        .join();
        assert!(backups.running.is_poisoned());
        // The stack may be started, a backup may run, and none is under way.
        assert!(backups.quiet().is_some());
        drop(backups.turn());
        assert_eq!(backups.underway(), None);
        // While one runs, the stack is left alone.
        let held = backups.turn();
        assert!(backups.quiet().is_none());
        drop(held);
    }

    #[test]
    fn a_nightly_backup_that_is_not_made_says_so_with_the_age_of_the_one_kept() {
        const DAY: u64 = 24 * 60 * 60;
        let why = "there is not enough room for a backup";
        assert_eq!(
            trouble_line(Some(10 * DAY), why, 13 * DAY + 60),
            format!("Backups: the nightly backup is not being made, and the backup kept is 3 days old. Why: {why}")
        );
        assert!(trouble_line(Some(10 * DAY), why, 11 * DAY).contains("a day old"));
        assert!(trouble_line(None, why, DAY).contains("there is no backup"));
        let data = tempfile::tempdir().unwrap();
        let backups = ServerBackups::new(data.path());
        assert_eq!(backups.trouble(), None);
        backups.set_trouble(Some(why.into()));
        assert!(backups.trouble().unwrap().contains("there is no backup"));
        backups.set_trouble(None);
        assert_eq!(backups.trouble(), None);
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
