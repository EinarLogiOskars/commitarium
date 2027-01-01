//! A server's own backups (SERVER_COMPLETE_PLAN.md, S1): kept in its data
//! directory, made each night and on request. The newest is always kept,
//! and older ones while all of them fit in the space the user gives them.
//! They use the same code and format as the app's, so either restores the
//! other's.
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
/// Where the space the user gives the backups is kept, in bytes.
const SPACE_FILE: &str = "backup-space";
/// The space backups get until the user says: some five nights of a small
/// server's.
const SPACE: u64 = 1_000_000_000;
/// The least that can be asked for. The newest backup is kept whatever its
/// size, so less would only mean "one".
const LEAST_SPACE: u64 = 100_000_000;

/// The space the backups may take together, as the settings show it.
#[derive(Debug, PartialEq, Serialize)]
pub struct Space {
    bytes: u64,
    /// The least that can be set.
    least_bytes: u64,
}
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

/// The disk the backups are on: what the retention asks of it. Apart from
/// the backups themselves, so the decisions can be tried without a disk.
struct Disk<'a> {
    /// Clears all that can be rebuilt, which goes before any backup does.
    tidy: Box<dyn Fn() + 'a>,
    /// Bytes free.
    available: Box<dyn Fn() -> u64 + 'a>,
    /// Whether the disk is low, as the cleanup counts it.
    low: Box<dyn Fn() -> bool + 'a>,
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
    /// being made: how old the newest backup is, and why. `None` while all is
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

    /// The space the backups may take together, as the settings show it.
    pub fn space(&self) -> Space {
        Space {
            bytes: self.budget().unwrap_or(SPACE),
            least_bytes: LEAST_SPACE,
        }
    }

    /// The space set, or the first one when none was. `None` when one was
    /// set and cannot be read: the setting is then unknown, and no backup
    /// is removed for being over a space that may not be the user's.
    fn budget(&self) -> Option<u64> {
        match fs::read_to_string(self.data_dir.join(SPACE_FILE)) {
            Ok(bytes) => bytes
                .trim()
                .parse()
                .ok()
                .filter(|bytes| *bytes >= LEAST_SPACE),
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => Some(SPACE),
            Err(_) => None,
        }
    }

    /// Sets it. Backups over it go when the next backup is made, not now:
    /// a setting changed by mistake deletes nothing.
    pub fn set_space(&self, bytes: u64) -> Result<Space, String> {
        if bytes < LEAST_SPACE {
            return Err(format!(
                "backups need at least {} MB of space",
                LEAST_SPACE / 1_000_000
            ));
        }
        // Whole or not at all: a write cut short on a full disk must not
        // leave a file that reads as another setting.
        let file = self.data_dir.join(SPACE_FILE);
        let temporary = self.data_dir.join(format!("{SPACE_FILE}.tmp"));
        fs::write(&temporary, bytes.to_string())
            .and_then(|()| fs::rename(&temporary, &file))
            .map_err(|e| {
                let _ = fs::remove_file(&temporary);
                format!("save the space for backups: {e}")
            })?;
        Ok(self.space())
    }

    /// The backups kept, newest first: by the time in their names, which
    /// the host gave them, and not by the dates of their files.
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
        kept.sort_by_key(|kept| {
            std::cmp::Reverse(sequence(&kept.name).unwrap_or(kept.created_at_unix_seconds))
        });
        Ok(kept)
    }

    /// Makes a backup now, and then removes the oldest of those before it
    /// until all that are kept fit in their space. The new one is kept
    /// whatever its size, and older ones go only once it is whole. When the
    /// disk has no room for it, the oldest go first to make room, never the
    /// newest: a backup that fails never costs the only good one.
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
            self.keep_within_space(&name, &self.disk());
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
        let make_room = |short: u64| self.make_room(short, &self.disk());
        work(&backup::Context {
            state_dir: self.data_dir.clone(),
            state_files: STATE_FILES,
            progress: &progress,
            start_stack: &start_stack,
            make_room: &make_room,
        })
    }

    /// The disk the backups are on, as the host sees it.
    fn disk(&self) -> Disk<'_> {
        Disk {
            tidy: Box::new(crate::cleanup::clear_rebuildable),
            available: Box::new(|| fs2::available_space(&self.data_dir).unwrap_or(u64::MAX)),
            low: Box::new(|| crate::cleanup::disk_low(&self.data_dir)),
        }
    }

    /// The backups kept, `first` before the rest whatever its name says (a
    /// clock set back), then newest first.
    fn ordered(&self, first: Option<&str>) -> Vec<Kept> {
        let mut kept = self.list().unwrap_or_default();
        kept.sort_by_key(|kept| Some(kept.name.as_str()) != first);
        kept
    }

    /// After `name` was made: removes the oldest backups until those kept
    /// fit in their space, and then, while the disk is low even with all
    /// that can be rebuilt cleared, more of the oldest. `name` stays
    /// whatever its size. Backups are never what holds the disk low.
    fn keep_within_space(&self, name: &str, disk: &Disk) {
        self.sweep_broken();
        // A space that cannot be read is not gone by.
        if let Some(space) = self.budget() {
            let kept = self.ordered(Some(name));
            let sizes: Vec<u64> = kept.iter().map(|kept| kept.size).collect();
            self.remove(&kept[kept_within(&sizes, space)..]);
        }
        if (disk.low)() {
            (disk.tidy)();
            self.relieve(Some(name), disk);
        }
    }

    /// Before a backup that would not fit on the disk, `short` bytes too
    /// large for it. What can be rebuilt goes first. Then the oldest backups
    /// go to free what is still missing, never the newest, and none when
    /// even that would not be enough; and while the disk is low, more of
    /// the oldest.
    fn make_room(&self, short: u64, disk: &Disk) {
        let before = (disk.available)();
        (disk.tidy)();
        let short = short.saturating_sub((disk.available)().saturating_sub(before));
        let kept = self.ordered(None);
        let sizes: Vec<u64> = kept.iter().map(|kept| kept.size).collect();
        let going = freed_for_room(&sizes, short);
        if going > 0 {
            eprintln!(
                "[backups] the disk has no room for a new backup: removing the {going} oldest"
            );
        }
        self.remove(&kept[kept.len() - going..]);
        self.relieve(None, disk);
    }

    /// While the disk is low, removes the oldest backup, down to one: the
    /// newest, or `keep`, the one just made.
    fn relieve(&self, keep: Option<&str>, disk: &Disk) {
        let mut kept = self.ordered(keep);
        while kept.len() > 1 && (disk.low)() {
            let oldest = kept.split_off(kept.len() - 1);
            eprintln!(
                "[backups] the disk is low: removing the oldest backup, {}",
                oldest[0].name
            );
            self.remove(&oldest);
        }
    }

    /// Removes a backup's folder that holds no backup: one with no
    /// manifest, which `list` does not show and nothing else would remove.
    /// A backup is written under another name and renamed when whole, so
    /// none of these is one being written.
    fn sweep_broken(&self) {
        let Ok(entries) = fs::read_dir(&self.dir) else {
            return;
        };
        for entry in entries.flatten() {
            let broken = entry
                .file_name()
                .to_str()
                .is_some_and(|name| name.starts_with(PREFIX))
                && entry.file_type().is_ok_and(|kind| kind.is_dir())
                && !entry.path().join("manifest.json").is_file();
            if broken {
                eprintln!(
                    "[backups] removing a folder that holds no backup: {}",
                    entry.path().display()
                );
                let _ = fs::remove_dir_all(entry.path());
            }
        }
    }

    fn remove(&self, backups: &[Kept]) {
        for old in backups {
            if let Err(error) = fs::remove_dir_all(self.dir.join(&old.name)) {
                eprintln!("[backups] could not remove {}: {error}", old.name);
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
                self.sweep_broken();
            }
            let mut failed_at = None;
            loop {
                thread::sleep(CHECK_EVERY);
                if !due(self.newest(), failed_at, now()) || agents_working() {
                    continue;
                }
                // A low disk is no reason to skip: the backup is measured
                // against the room there is, and older backups make way.
                failed_at = match make(&self) {
                    Ok(()) => None,
                    Err(error) => {
                        eprintln!(
                            "[backups] no backup tonight, and none is tried until tomorrow: {error}"
                        );
                        // Said where the user will hear of it too: a night
                        // missed is the newest backup growing old. Not when
                        // the backup was made and only the restart after it
                        // failed.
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

/// How many of the backups, newest first by their sizes, are kept in
/// `space`: the newest always, then each older one while all kept so far
/// still fit. The first that does not fit goes with all older than it, so
/// the ones kept are always the newest in a row.
fn kept_within(sizes: &[u64], space: u64) -> usize {
    let mut total = Some(0_u64);
    let within = sizes
        .iter()
        .take_while(|size| {
            total = total.and_then(|total| total.checked_add(**size));
            total.is_some_and(|total| total <= space)
        })
        .count();
    within.max(1).min(sizes.len())
}

/// How many of the oldest backups go to free `short` bytes on the disk for
/// a new one: as few as it takes, never the newest, and none when all the
/// others together would not free enough. `sizes` are newest first.
fn freed_for_room(sizes: &[u64], short: u64) -> usize {
    if short == 0 {
        return 0;
    }
    let mut freed = 0_u64;
    for (going, size) in sizes.iter().skip(1).rev().enumerate() {
        freed = freed.saturating_add(*size);
        if freed >= short {
            return going + 1;
        }
    }
    0
}

/// The time in a backup's name, which orders the backups.
fn sequence(name: &str) -> Option<u64> {
    name.strip_prefix(PREFIX)?.parse().ok()
}

/// What the server's facts say while the nightly backup is not being made.
fn trouble_line(newest: Option<u64>, error: &str, now: u64) -> String {
    let kept = match newest.map(|newest| now.saturating_sub(newest) / EVERY.as_secs()) {
        None => "there is no backup".to_string(),
        Some(0) => "the newest backup is from today".to_string(),
        Some(1) => "the newest backup is a day old".to_string(),
        Some(days) => format!("the newest backup is {days} days old"),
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

    /// A backup of `size` bytes named for the time `at`. Its archive is a
    /// hole of that length: nothing is written.
    fn sized_backup(dir: &Path, at: u64, size: u64) {
        let name = format!("{PREFIX}{at}");
        fake_backup(dir, &name, at);
        let path = dir.join(DIR).join(&name);
        let manifest = fs::metadata(path.join("manifest.json")).unwrap().len();
        fs::File::create(path.join("data.tar.gz"))
            .unwrap()
            .set_len(size - manifest)
            .unwrap();
    }

    /// A disk with room, where nothing needs tidying.
    fn roomy<'a>() -> Disk<'a> {
        Disk {
            tidy: Box::new(|| {}),
            available: Box::new(|| u64::MAX),
            low: Box::new(|| false),
        }
    }

    fn names(backups: &ServerBackups) -> Vec<String> {
        backups
            .list()
            .unwrap()
            .into_iter()
            .map(|kept| kept.name)
            .collect()
    }

    #[test]
    fn the_newest_backup_is_kept_and_older_ones_while_they_fit() {
        // Smaller than one backup: the newest stays all the same.
        assert_eq!(kept_within(&[300], 100), 1);
        assert_eq!(kept_within(&[300, 200, 200], 100), 1);
        // Exactly fitting.
        assert_eq!(kept_within(&[200, 200, 200, 200, 200], 1000), 5);
        assert_eq!(kept_within(&[200, 200, 200, 200, 201], 1000), 4);
        // Several go at once, after a backup much larger than those before.
        assert_eq!(kept_within(&[700, 200, 200, 200, 200], 1000), 2);
        // One too large goes with all older than it, however small.
        assert_eq!(kept_within(&[200, 900, 10, 10], 1000), 1);
        assert_eq!(kept_within(&[], 1000), 0);
        assert_eq!(kept_within(&[u64::MAX, u64::MAX], u64::MAX), 1);
    }

    #[test]
    fn the_oldest_make_room_for_a_new_backup_but_never_the_newest() {
        // Newest first: as few of the oldest as it takes.
        assert_eq!(freed_for_room(&[500, 300, 200, 100], 100), 1);
        assert_eq!(freed_for_room(&[500, 300, 200, 100], 101), 2);
        assert_eq!(freed_for_room(&[500, 300, 200, 100], 600), 3);
        // All the others would not be enough: none goes for nothing, and
        // the newest is never counted.
        assert_eq!(freed_for_room(&[500, 300, 200, 100], 601), 0);
        assert_eq!(freed_for_room(&[500], 1), 0);
        // Nothing missing: nothing goes.
        assert_eq!(freed_for_room(&[500, 300], 0), 0);
        assert_eq!(freed_for_room(&[], 1), 0);
    }

    #[test]
    fn backups_over_their_space_go_oldest_first_once_a_new_one_is_made() {
        let data = tempfile::tempdir().unwrap();
        let backups = ServerBackups::new(data.path());
        assert_eq!(backups.space().bytes, SPACE);
        for at in 1..=5 {
            sized_backup(data.path(), at, 40_000_000);
        }
        fs::create_dir_all(data.path().join(DIR).join("not-a-backup")).unwrap();
        assert_eq!(backups.list().unwrap()[0].created_at_unix_seconds, 5);
        // All five fit in the space they have.
        backups.keep_within_space(&format!("{PREFIX}5"), &roomy());
        assert_eq!(names(&backups).len(), 5);
        // Room for three.
        backups.set_space(120_000_000).unwrap();
        assert_eq!(names(&backups).len(), 5, "nothing goes until a backup");
        backups.keep_within_space(&format!("{PREFIX}5"), &roomy());
        assert_eq!(names(&backups), ["backup-5", "backup-4", "backup-3"]);
        // The one just made stays even when its name says it is the oldest
        // (a clock set back), and even when it alone is over the space.
        backups.set_space(LEAST_SPACE).unwrap();
        sized_backup(data.path(), 0, 150_000_000);
        backups.keep_within_space(&format!("{PREFIX}0"), &roomy());
        assert_eq!(names(&backups), ["backup-0"]);
        assert!(data.path().join(DIR).join("not-a-backup").is_dir());
    }

    #[test]
    fn room_on_the_disk_is_made_from_the_oldest_and_the_newest_stays() {
        let data = tempfile::tempdir().unwrap();
        let backups = ServerBackups::new(data.path());
        for at in 1..=3 {
            sized_backup(data.path(), at, 1_000);
        }
        backups.make_room(1_500, &roomy());
        assert_eq!(names(&backups), ["backup-3"]);
        // The last one is never removed for room.
        backups.make_room(1, &roomy());
        assert_eq!(names(&backups), ["backup-3"]);
    }

    #[test]
    fn what_can_be_rebuilt_goes_before_any_backup_does() {
        use std::cell::Cell;
        let data = tempfile::tempdir().unwrap();
        let backups = ServerBackups::new(data.path());
        for at in 1..=3 {
            sized_backup(data.path(), at, 1_000);
        }
        // Tidying frees 2,000 bytes: more than was missing, so no backup goes.
        let free = Cell::new(100_u64);
        let tidied = Cell::new(0);
        let disk = Disk {
            tidy: Box::new(|| {
                tidied.set(tidied.get() + 1);
                free.set(free.get() + 2_000);
            }),
            available: Box::new(|| free.get()),
            low: Box::new(|| false),
        };
        backups.make_room(1_500, &disk);
        assert_eq!(tidied.get(), 1);
        assert_eq!(names(&backups).len(), 3);
        // Tidying frees only part: a backup makes up the rest, and one does.
        backups.make_room(2_500, &disk);
        assert_eq!(names(&backups), ["backup-3", "backup-2"]);
    }

    #[test]
    fn backups_never_hold_a_disk_low() {
        use std::cell::Cell;
        let data = tempfile::tempdir().unwrap();
        let backups = ServerBackups::new(data.path());
        for at in 1..=4 {
            sized_backup(data.path(), at, 1_000);
        }
        // Low until two backups are left; all four fit in their space.
        let tidied = Cell::new(false);
        let disk = Disk {
            tidy: Box::new(|| tidied.set(true)),
            available: Box::new(|| u64::MAX),
            low: Box::new(|| names(&backups).len() > 2),
        };
        backups.keep_within_space(&format!("{PREFIX}4"), &disk);
        assert!(tidied.get(), "what can be rebuilt is cleared first");
        assert_eq!(names(&backups), ["backup-4", "backup-3"]);
        // A disk that stays low whatever goes: the one just made stays,
        // even when its name says it is the oldest.
        let low = Disk {
            low: Box::new(|| true),
            ..roomy()
        };
        backups.keep_within_space(&format!("{PREFIX}3"), &low);
        assert_eq!(names(&backups), ["backup-3"]);
        // Before a backup too, and never the last one.
        sized_backup(data.path(), 5, 1_000);
        backups.make_room(1, &low);
        assert_eq!(names(&backups), ["backup-5"]);
    }

    #[test]
    fn a_space_that_cannot_be_read_removes_nothing() {
        let data = tempfile::tempdir().unwrap();
        let backups = ServerBackups::new(data.path());
        for at in 1..=3 {
            sized_backup(data.path(), at, 600_000_000);
        }
        // Set, and then cut short or scrambled: not the 1 GB of a server
        // where none was ever set.
        for unreadable in ["", "lots", "12"] {
            fs::write(data.path().join(SPACE_FILE), unreadable).unwrap();
            assert_eq!(backups.budget(), None, "{unreadable:?}");
            backups.keep_within_space(&format!("{PREFIX}3"), &roomy());
            assert_eq!(names(&backups).len(), 3, "{unreadable:?}");
        }
        fs::remove_file(data.path().join(SPACE_FILE)).unwrap();
        assert_eq!(backups.budget(), Some(SPACE));
        backups.keep_within_space(&format!("{PREFIX}3"), &roomy());
        assert_eq!(names(&backups), ["backup-3"]);
    }

    #[test]
    fn a_backups_folder_with_no_manifest_is_removed() {
        let data = tempfile::tempdir().unwrap();
        let backups = ServerBackups::new(data.path());
        sized_backup(data.path(), 1, 1_000);
        let broken = data.path().join(DIR).join(format!("{PREFIX}2"));
        fs::create_dir_all(&broken).unwrap();
        fs::write(broken.join("forgejo.tar.gz"), b"half").unwrap();
        let other = data.path().join(DIR).join("not-a-backup");
        fs::create_dir_all(&other).unwrap();
        backups.sweep_broken();
        assert!(!broken.exists());
        assert!(other.is_dir());
        assert_eq!(names(&backups), ["backup-1"]);
    }

    #[test]
    fn the_space_for_backups_is_kept_and_has_a_least() {
        let data = tempfile::tempdir().unwrap();
        let backups = ServerBackups::new(data.path());
        assert_eq!(
            backups.space(),
            Space {
                bytes: SPACE,
                least_bytes: LEAST_SPACE
            }
        );
        assert_eq!(
            backups.set_space(10_000_000_000).unwrap().bytes,
            10_000_000_000
        );
        assert_eq!(
            ServerBackups::new(data.path()).space().bytes,
            10_000_000_000
        );
        assert!(backups.set_space(LEAST_SPACE - 1).is_err());
        assert_eq!(backups.space().bytes, 10_000_000_000);
        assert!(!data.path().join(format!("{SPACE_FILE}.tmp")).exists());
        // One that cannot be read shows as the first, and is not gone by.
        fs::write(data.path().join(SPACE_FILE), "lots").unwrap();
        assert_eq!(backups.space().bytes, SPACE);
        assert_eq!(backups.budget(), None);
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
            format!("Backups: the nightly backup is not being made, and the newest backup is 3 days old. Why: {why}")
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
