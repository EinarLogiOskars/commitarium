//! Push notifications to paired phones (PUSH_PLAN.md). A phone hands the host
//! its push token; when the coordinator's attention list gains something that
//! notifies, the host sends it once to every phone, through the relay that
//! holds the publisher's Apple and Google keys. The relay keeps nothing, and
//! a server with no relay behaves as before.

use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, HashSet};
use std::fs;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};
use std::sync::Mutex;
use std::time::Duration;

const TARGETS_FILE: &str = "push-targets.json";
const LEDGER_FILE: &str = "push-ledger.json";
/// What was announced is remembered this far back, so a restart repeats
/// nothing.
const MAX_LEDGER: usize = 2_000;
const DEFAULT_RELAY: &str = "https://push.einarlogi.is";
const RELAY_SETTING: &str = "COMMITARIUM_PUSH_RELAY";
const PUSH_PATH: &str = "/commitarium/v1/push";
/// The relay's bounds, in bytes.
const MAX_TITLE: usize = 256;
const MAX_BODY: usize = 1024;
const MAX_TOKEN: usize = 4096;

/// Where a phone is reached: which system, and its token there.
#[derive(Clone, Debug, Deserialize, PartialEq, Serialize)]
pub struct Target {
    pub platform: String,
    pub token: String,
    /// An iPhone development build, which Apple reaches through its sandbox.
    #[serde(default)]
    pub sandbox: bool,
}

impl Target {
    fn valid(&self) -> bool {
        let token_ok = !self.token.is_empty()
            && self.token.len() <= MAX_TOKEN
            && self
                .token
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b"_:.-".contains(&b));
        token_ok
            && match self.platform.as_str() {
                "apns" => true,
                "fcm" => !self.sandbox,
                _ => false,
            }
    }
}

/// Something to tell the user's phones about, and where a tap leads.
#[derive(Clone, Debug, PartialEq)]
pub struct Notice {
    pub id: String,
    pub kind: String,
    pub title: String,
    pub body: String,
    pub project_id: String,
    pub feature_id: String,
}

pub struct Push {
    dir: PathBuf,
    /// Each paired phone's target, by the device's fingerprint.
    targets: Mutex<BTreeMap<String, Target>>,
    /// What was announced, oldest first; none until the first look.
    ledger: Mutex<Option<Vec<String>>>,
    relay: Option<String>,
    client: reqwest::Client,
}

#[derive(Serialize)]
struct Message<'a> {
    platform: &'a str,
    token: &'a str,
    title: &'a str,
    body: &'a str,
    data: BTreeMap<&'static str, &'a str>,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    sandbox: bool,
}

impl Push {
    pub fn open(dir: &Path) -> Self {
        Self::with_relay(dir, relay_setting(std::env::var(RELAY_SETTING).ok()))
    }

    fn with_relay(dir: &Path, relay: Option<String>) -> Self {
        Self {
            dir: dir.to_path_buf(),
            targets: Mutex::new(read(&dir.join(TARGETS_FILE)).unwrap_or_default()),
            ledger: Mutex::new(read(&dir.join(LEDGER_FILE))),
            relay,
            client: reqwest::Client::builder()
                .timeout(Duration::from_secs(20))
                .build()
                .unwrap_or_default(),
        }
    }

    /// A phone says where it is reached; `false` when that is not a target.
    pub fn register(&self, device: &str, target: Target) -> bool {
        if !target.valid() {
            return false;
        }
        let mut targets = self.targets.lock().expect("push targets stay usable");
        // One phone is one device: a token another pairing held moves here.
        targets.retain(|_, held| held.token != target.token || held.platform != target.platform);
        targets.insert(device.to_string(), target);
        write(&self.dir.join(TARGETS_FILE), &*targets);
        true
    }

    /// A phone turns push off, or is no longer paired.
    pub fn forget(&self, device: &str) {
        let mut targets = self.targets.lock().expect("push targets stay usable");
        if targets.remove(device).is_some() {
            write(&self.dir.join(TARGETS_FILE), &*targets);
        }
    }

    fn forget_token(&self, token: &str) {
        let mut targets = self.targets.lock().expect("push targets stay usable");
        let before = targets.len();
        targets.retain(|_, held| held.token != token);
        if targets.len() != before {
            write(&self.dir.join(TARGETS_FILE), &*targets);
        }
    }

    pub fn has(&self, device: &str) -> bool {
        self.targets
            .lock()
            .expect("push targets stay usable")
            .contains_key(device)
    }

    /// What of `current` has not been announced, marking it announced. The
    /// first look ever adopts what is there without a word: notifications are
    /// for what changes from then on.
    pub fn unannounced(&self, current: Vec<Notice>) -> Vec<Notice> {
        let mut ledger = self.ledger.lock().expect("the push ledger stays usable");
        let first = ledger.is_none();
        let known = ledger.get_or_insert_with(Vec::new);
        let seen: HashSet<&str> = known.iter().map(String::as_str).collect();
        let mut fresh: Vec<Notice> = Vec::new();
        for notice in current {
            if !seen.contains(notice.id.as_str()) && fresh.iter().all(|n| n.id != notice.id) {
                fresh.push(notice);
            }
        }
        if fresh.is_empty() && !first {
            return fresh;
        }
        known.extend(fresh.iter().map(|notice| notice.id.clone()));
        if known.len() > MAX_LEDGER {
            known.drain(..known.len() - MAX_LEDGER);
        }
        write(&self.dir.join(LEDGER_FILE), &*known);
        if first {
            fresh.clear();
        }
        fresh
    }

    /// Sends each notice to every phone. A phone whose token no longer works
    /// is forgotten; anything else that goes wrong is logged and let go, since
    /// the app shows what is waiting when it is opened.
    pub async fn deliver(&self, notices: &[Notice]) {
        let Some(relay) = &self.relay else {
            return;
        };
        let targets: Vec<Target> = self
            .targets
            .lock()
            .expect("push targets stay usable")
            .values()
            .cloned()
            .collect();
        for notice in notices {
            let title = clamp(&notice.title, MAX_TITLE);
            let body = clamp(&notice.body, MAX_BODY);
            for target in &targets {
                let message = Message {
                    platform: &target.platform,
                    token: &target.token,
                    title,
                    body,
                    data: BTreeMap::from([
                        ("event_id", clamp(&notice.id, 256)),
                        ("kind", notice.kind.as_str()),
                        ("project_id", notice.project_id.as_str()),
                        ("feature_id", notice.feature_id.as_str()),
                    ]),
                    sandbox: target.sandbox,
                };
                match self
                    .client
                    .post(format!("{relay}{PUSH_PATH}"))
                    .json(&message)
                    .send()
                    .await
                {
                    Ok(response) if response.status() == reqwest::StatusCode::GONE => {
                        self.forget_token(&target.token);
                    }
                    Ok(response) if !response.status().is_success() => {
                        eprintln!("[push] the relay answered {}", response.status());
                    }
                    Ok(_) => {}
                    Err(error) => eprintln!("[push] the relay was not reached: {error}"),
                }
            }
        }
    }
}

/// The relay to use: the publisher's unless the setting names another, and
/// none when it says "off".
fn relay_setting(setting: Option<String>) -> Option<String> {
    let setting = setting.unwrap_or_default();
    let setting = setting.trim().trim_end_matches('/');
    match setting {
        "" => Some(DEFAULT_RELAY.to_string()),
        "off" => None,
        other => Some(other.to_string()),
    }
}

/// `text` cut to at most `max` bytes, on a character.
fn clamp(text: &str, max: usize) -> &str {
    if text.len() <= max {
        return text;
    }
    let mut end = max;
    while !text.is_char_boundary(end) {
        end -= 1;
    }
    &text[..end]
}

fn read<T: for<'de> Deserialize<'de>>(path: &Path) -> Option<T> {
    match fs::read(path) {
        Ok(body) => serde_json::from_slice(&body).ok(),
        Err(error) if error.kind() == ErrorKind::NotFound => None,
        Err(error) => {
            eprintln!("[push] read {}: {error}", path.display());
            None
        }
    }
}

/// Written to the side and moved in, so a crash never leaves half a file.
fn write<T: Serialize + ?Sized>(path: &Path, value: &T) {
    let side = path.with_extension("new");
    let written = serde_json::to_vec_pretty(value)
        .map_err(|e| e.to_string())
        .and_then(|body| private_file(&side, &body).map_err(|e| e.to_string()))
        .and_then(|()| fs::rename(&side, path).map_err(|e| e.to_string()));
    if let Err(error) = written {
        eprintln!("[push] write {}: {error}", path.display());
    }
}

/// Push tokens are for this host alone.
fn private_file(path: &Path, body: &[u8]) -> std::io::Result<()> {
    use std::io::Write;
    let mut options = fs::OpenOptions::new();
    options.write(true).create(true).truncate(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(0o600);
    }
    options.open(path)?.write_all(body)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn dir(name: &str) -> PathBuf {
        let dir =
            std::env::temp_dir().join(format!("commitarium-push-{name}-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn notice(id: &str) -> Notice {
        Notice {
            id: id.to_string(),
            kind: "attention".to_string(),
            title: "Review is waiting".to_string(),
            body: "Editor".to_string(),
            project_id: "prj_1".to_string(),
            feature_id: "fea_1".to_string(),
        }
    }

    fn apns(token: &str) -> Target {
        Target {
            platform: "apns".to_string(),
            token: token.to_string(),
            sandbox: false,
        }
    }

    #[test]
    fn the_first_look_adopts_what_is_there_and_later_ones_announce_once() {
        let dir = dir("ledger");
        let push = Push::with_relay(&dir, None);
        assert!(push.unannounced(vec![notice("a"), notice("b")]).is_empty());
        let fresh = push.unannounced(vec![notice("a"), notice("c"), notice("c")]);
        assert_eq!(fresh, vec![notice("c")]);
        assert!(push.unannounced(vec![notice("a"), notice("c")]).is_empty());
        // A restart repeats nothing, and what came while it was down is told.
        let again = Push::with_relay(&dir, None);
        assert_eq!(
            again.unannounced(vec![notice("c"), notice("d")]),
            vec![notice("d")]
        );
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn a_first_look_at_nothing_still_counts() {
        let dir = dir("empty");
        let push = Push::with_relay(&dir, None);
        assert!(push.unannounced(Vec::new()).is_empty());
        assert_eq!(push.unannounced(vec![notice("a")]), vec![notice("a")]);
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn a_phone_registers_moves_and_leaves() {
        let dir = dir("targets");
        let push = Push::with_relay(&dir, None);
        assert!(push.register("one", apns("abc123")));
        assert!(!push.register("one", apns("not a token")));
        assert!(!push.register(
            "one",
            Target {
                platform: "sms".to_string(),
                token: "abc".to_string(),
                sandbox: false
            }
        ));
        // The same phone paired again is one phone.
        assert!(push.register("two", apns("abc123")));
        assert!(!push.has("one") && push.has("two"));
        assert!(Push::with_relay(&dir, None).has("two"));
        push.forget("two");
        assert!(!Push::with_relay(&dir, None).has("two"));
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn the_relay_is_the_publishers_unless_set_or_off() {
        assert_eq!(relay_setting(None).as_deref(), Some(DEFAULT_RELAY));
        assert_eq!(
            relay_setting(Some(" ".into())).as_deref(),
            Some(DEFAULT_RELAY)
        );
        assert_eq!(relay_setting(Some("off".into())), None);
        assert_eq!(
            relay_setting(Some("https://push.example.org/".into())).as_deref(),
            Some("https://push.example.org")
        );
    }

    #[test]
    fn text_is_cut_on_a_character() {
        assert_eq!(clamp("það", 4), "þa");
        assert_eq!(clamp("abc", 8), "abc");
    }
}
