//! Mayka's voice and ears on a call: the stack's optional voice service
//! (docker/voice.Dockerfile). Its image is large, so a server has it only
//! once the user turns voice on in Settings. The coordinator keeps that
//! choice and cannot reach this host, so this host asks it now and then:
//! turned on, the image is pulled and the service started; turned off, the
//! service is removed (its image and any chosen model stay for next time).
//!
//! The service has a second form that runs on the server's NVIDIA graphics
//! card, several times faster and a few GB larger. It is run in place of the
//! plain one where the user asked for the card and Docker can reach one.
//!
//! Only where the stack runs from released images: in development, starting
//! the service would build it, which is left to hand.

#[cfg(any(unix, test))]
use std::collections::{HashMap, HashSet};
use std::thread;
use std::time::Duration;

use serde::Deserialize;

use crate::docker;
use crate::preview::coordinator_url;
use crate::runtime::block_on;

/// The Compose profile and service of the voice.
pub const VOICE: &str = "voice";
/// The same for the voice on a graphics card.
pub const VOICE_CARD: &str = "voice-card";
/// How often the choice is looked at. Turning voice on is rare and its
/// download takes minutes, so half a minute more is not felt.
const EVERY: Duration = Duration::from_secs(30);
/// How many looks in a row the card's service may need bringing up before
/// the plain one is run instead.
const CARD_TRIES: u32 = 4;

#[derive(Deserialize)]
struct Choice {
    on: bool,
    /// The user asked for the graphics card. A coordinator from before the
    /// choice existed does not say.
    #[serde(default)]
    card: bool,
}

/// Follows the user's choice for as long as the host runs.
pub fn watch() {
    if !docker::release_mode() {
        return;
    }
    thread::spawn(|| {
        let client = reqwest::Client::new();
        // The first look of a run brings a wanted voice up to this
        // version's image even when one runs: the host starts anew on an
        // upgrade, and nothing else moves the voice to the new release.
        let mut first = true;
        // Looks in a row at which the card's service had to be brought up
        // or could not be. After a few (a driver too old, a service that
        // starts and falls over) the plain one speaks until the host starts
        // anew.
        let mut card_troubles = 0;
        loop {
            // No answer (the stack is starting, say) changes nothing.
            if let Ok(choice) = block_on(chosen(&client)) {
                let card =
                    choice.on && choice.card && card_troubles < CARD_TRIES && card_reachable();
                let wanted = choice.on.then_some(if card { VOICE_CARD } else { VOICE });
                // Tried again on the next look when it did not work.
                let followed = follow(wanted, first);
                if followed.is_ok() {
                    first = false;
                }
                if card {
                    card_troubles = match followed {
                        Ok(Followed::AsItWas) => 0,
                        _ => card_troubles + 1,
                    };
                }
            }
            thread::sleep(EVERY);
        }
    });
}

async fn chosen(client: &reqwest::Client) -> Result<Choice, String> {
    let response = client
        .get(coordinator_url("/api/v1/voice"))
        .bearer_auth(crate::bootstrap::coordinator_token())
        .timeout(Duration::from_secs(10))
        .send()
        .await
        .map_err(|e| format!("voice choice: {e}"))?;
    crate::preview::coordinator_json(response, "voice choice").await
}

/// Whether Docker can hand a container an NVIDIA graphics card: the NVIDIA
/// container runtime is set up on this machine.
fn card_reachable() -> bool {
    docker::docker_command()
        .args(["info", "--format", "{{json .Runtimes}}"])
        .output()
        .map(|output| {
            output.status.success()
                && String::from_utf8_lossy(&output.stdout).contains("\"nvidia\"")
        })
        .unwrap_or(false)
}

fn running(service: &str) -> bool {
    docker::compose(
        &[VOICE, VOICE_CARD],
        &["ps", "-q", "--status", "running", service],
    )
    .map(|found| !found.trim().is_empty())
    .unwrap_or(false)
}

enum Followed {
    /// Nothing had to be started.
    AsItWas,
    Started,
}

/// Brings up the form of the service that is `wanted` and removes the other,
/// or both when none is.
fn follow(wanted: Option<&str>, first: bool) -> Result<Followed, ()> {
    let both = [VOICE, VOICE_CARD];
    let start = wanted.filter(|service| first || !running(service));
    // Fetched while the other form still speaks: the card's is some GB.
    if let Some(service) = start {
        // First in a way that shows how far it is; whatever that could not
        // do, the plain fetch after it does.
        download(service);
        docker::compose(&both, &["pull", service]).map_err(|error| {
            eprintln!("[voice] could not fetch the {service} service: {error}");
        })?;
    }
    for service in both {
        if wanted == Some(service) {
            continue;
        }
        // Removed, not only stopped: a stopped container would hold an old
        // image past the cleanup after an upgrade. Both forms answer to one
        // name, so the other goes before the wanted one comes.
        let there = docker::compose(&both, &["ps", "-a", "-q", service])
            .map(|found| !found.trim().is_empty())
            .unwrap_or(true);
        if there {
            docker::compose(&both, &["rm", "--stop", "--force", service]).map_err(|error| {
                eprintln!("[voice] could not stop the {service} service: {error}");
            })?;
        }
    }
    let Some(service) = start else {
        return Ok(Followed::AsItWas);
    };
    docker::compose(&both, &["up", "-d", "--no-build", service]).map_err(|error| {
        eprintln!("[voice] could not start the {service} service: {error}");
    })?;
    Ok(Followed::Started)
}

/// How far the download of an image is, from what Docker tells of each of
/// its layers while fetching it.
#[cfg(any(unix, test))]
#[derive(Default)]
struct Download {
    /// Each layer's size in bytes by the first twelve characters of its
    /// digest, as the image's description lists them. Empty where that
    /// could not be read: then only what is here so far is known.
    sizes: HashMap<String, u64>,
    /// What is here of each layer still on its way.
    here: HashMap<String, u64>,
    /// Layers that were here before the download began.
    had: HashSet<String>,
}

#[cfg(any(unix, test))]
impl Download {
    /// Takes in one line of Docker's account of a download. An error it
    /// reports ends the download.
    fn hear(&mut self, line: &str) -> Result<(), String> {
        let Ok(event) = serde_json::from_str::<serde_json::Value>(line) else {
            return Ok(());
        };
        if let Some(error) = event.get("error").and_then(|error| error.as_str()) {
            return Err(error.to_string());
        }
        let (Some(layer), Some(status)) = (
            event.get("id").and_then(|id| id.as_str()),
            event.get("status").and_then(|status| status.as_str()),
        ) else {
            return Ok(());
        };
        match status {
            "Already exists" => {
                self.had.insert(layer.to_string());
            }
            "Downloading" => {
                let current = event
                    .pointer("/progressDetail/current")
                    .and_then(|current| current.as_u64());
                if let Some(current) = current {
                    self.here.insert(layer.to_string(), current);
                }
            }
            "Download complete" | "Verifying Checksum" | "Extracting" | "Pull complete" => {
                // All of it is here: its size where known, else what was
                // last counted.
                if let Some(size) = self.sizes.get(layer) {
                    self.here.insert(layer.to_string(), *size);
                }
            }
            _ => {}
        }
        Ok(())
    }

    /// What is here and what the whole download is, in MiB; the whole only
    /// where the layers' sizes are known.
    fn megabytes(&self) -> (u64, Option<u64>) {
        const MIB: u64 = 1 << 20;
        if self.sizes.is_empty() {
            return (self.here.values().sum::<u64>() / MIB, None);
        }
        let wanted = |layer: &&String| !self.had.contains(*layer);
        let whole: u64 = self
            .sizes
            .keys()
            .filter(wanted)
            .map(|layer| self.sizes[layer])
            .sum();
        let here: u64 = self
            .sizes
            .keys()
            .filter(wanted)
            .map(|layer| {
                self.here
                    .get(layer)
                    .copied()
                    .unwrap_or(0)
                    .min(self.sizes[layer])
            })
            .sum();
        (here / MIB, Some(whole / MIB))
    }
}

/// The sizes of an image's layers for this machine, from its description in
/// the registry. Empty where it cannot be read.
#[cfg(unix)]
fn layer_sizes(image: &str) -> HashMap<String, u64> {
    let described = docker::docker_command()
        .args(["manifest", "inspect", "--verbose", image])
        .output()
        .ok()
        .filter(|output| output.status.success())
        .and_then(|output| serde_json::from_slice::<serde_json::Value>(&output.stdout).ok());
    let Some(described) = described else {
        return HashMap::new();
    };
    let architecture = match std::env::consts::ARCH {
        "x86_64" => "amd64",
        "aarch64" => "arm64",
        other => other,
    };
    // One description, or one for each kind of machine.
    let ours = match described.as_array() {
        Some(each) => each.iter().find(|one| {
            one.pointer("/Descriptor/platform/architecture")
                .and_then(|a| a.as_str())
                == Some(architecture)
        }),
        None => Some(&described),
    };
    let layers = ours.and_then(|one| {
        ["/OCIManifest/layers", "/SchemaV2Manifest/layers"]
            .iter()
            .find_map(|at| one.pointer(at).and_then(|layers| layers.as_array()))
    });
    layers
        .into_iter()
        .flatten()
        .filter_map(|layer| {
            let digest = layer.get("digest")?.as_str()?.split(':').nth(1)?;
            Some((digest.get(..12)?.to_string(), layer.get("size")?.as_u64()?))
        })
        .collect()
}

/// The image a service runs, as the stack's definitions name it.
#[cfg(unix)]
fn image_of(service: &str) -> Option<String> {
    let config = docker::compose(&[VOICE, VOICE_CARD], &["config", "--format", "json"]).ok()?;
    let config: serde_json::Value = serde_json::from_str(&config).ok()?;
    Some(
        config
            .pointer(&format!("/services/{service}/image"))?
            .as_str()?
            .to_string(),
    )
}

/// Tells the coordinator how far the voice's download is, for Settings to
/// show; `None` when it is over. Best effort: a download goes on untold.
#[cfg(unix)]
fn tell(client: &reqwest::Client, progress: Option<(u64, Option<u64>)>) {
    let body = match progress {
        Some((done, total)) => serde_json::json!({ "done": done, "total": total }),
        None => serde_json::json!({}),
    };
    tell_at(client, &coordinator_url("/api/v1/voice/download"), &body);
}

/// Sends the word to an address. The request is made inside the runtime: one
/// with a timeout needs the runtime's timer from the moment it is made, and
/// this runs on the voice's own plain thread.
#[cfg(unix)]
fn tell_at(client: &reqwest::Client, address: &str, body: &serde_json::Value) {
    let _ = block_on(async {
        client
            .post(address)
            .bearer_auth(crate::bootstrap::coordinator_token())
            .timeout(Duration::from_secs(5))
            .json(body)
            .send()
            .await
    });
}

/// Fetches a service's image through Docker's own socket, which says how far
/// each layer is, and passes that on. Whatever goes wrong here is left to
/// the plain fetch that follows.
#[cfg(unix)]
fn download(service: &str) {
    let Some(image) = image_of(service) else {
        return;
    };
    // Nothing to show for an image that is here already.
    let here_already = docker::docker_command()
        .args(["image", "inspect", "--format", "{{.Id}}", &image])
        .output()
        .map(|output| output.status.success())
        .unwrap_or(false);
    if here_already {
        return;
    }
    let client = reqwest::Client::new();
    if let Err(error) = fetch(&image, |progress| tell(&client, Some(progress))) {
        eprintln!("[voice] the download of {image} stopped: {error}");
    }
    tell(&client, None);
}

/// Has Docker fetch an image, saying every two seconds how far it is.
#[cfg(unix)]
fn fetch(image: &str, mut say: impl FnMut((u64, Option<u64>))) -> Result<(), String> {
    use std::io::{BufRead, BufReader, Write};
    use std::os::unix::net::UnixStream;
    use std::time::Instant;

    let mut socket = UnixStream::connect("/var/run/docker.sock").map_err(|e| e.to_string())?;
    // A download Docker says nothing of for two minutes is left to the plain
    // fetch, so a stalled one cannot hold the voice's thread here for good.
    let _ = socket.set_read_timeout(Some(Duration::from_secs(120)));
    let mut download = Download {
        sizes: layer_sizes(image),
        ..Download::default()
    };
    // HTTP/1.0, so the answer comes as plain lines until the socket closes.
    let request = format!("POST /images/create?fromImage={image} HTTP/1.0\r\nHost: docker\r\n\r\n");
    socket
        .write_all(request.as_bytes())
        .map_err(|e| e.to_string())?;
    let mut lines = BufReader::new(socket).lines();
    let status = lines.next().and_then(Result::ok).unwrap_or_default();
    if !status.contains(" 200 ") {
        return Err(format!("Docker answered {status:?}"));
    }
    let mut said = Instant::now() - Duration::from_secs(10);
    for line in lines.map_while(Result::ok) {
        download.hear(&line)?;
        if said.elapsed() >= Duration::from_secs(2) {
            say(download.megabytes());
            said = Instant::now();
        }
    }
    say(download.megabytes());
    Ok(())
}

#[cfg(not(unix))]
fn download(_service: &str) {}

#[cfg(test)]
mod tests {
    use super::*;

    fn layer(status: &str, id: &str, current: Option<u64>) -> String {
        match current {
            Some(current) => format!(
                r#"{{"status":"{status}","progressDetail":{{"current":{current},"total":1}},"id":"{id}"}}"#
            ),
            None => format!(r#"{{"status":"{status}","progressDetail":{{}},"id":"{id}"}}"#),
        }
    }

    #[test]
    fn a_download_counts_what_is_here_of_what_was_not() {
        const MIB: u64 = 1 << 20;
        let mut download = Download::default();
        download.sizes.insert("aaaaaaaaaaaa".into(), 100 * MIB);
        download.sizes.insert("bbbbbbbbbbbb".into(), 300 * MIB);
        download.sizes.insert("cccccccccccc".into(), 50 * MIB);
        assert_eq!(download.megabytes(), (0, Some(450)));
        // A layer that was here already is no part of the download.
        download
            .hear(&layer("Already exists", "cccccccccccc", None))
            .unwrap();
        download
            .hear(&layer("Pulling fs layer", "aaaaaaaaaaaa", None))
            .unwrap();
        download
            .hear(&layer("Downloading", "aaaaaaaaaaaa", Some(40 * MIB)))
            .unwrap();
        // Something Docker fetches besides the layers is not counted.
        download
            .hear(&layer("Downloading", "dddddddddddd", Some(5 * MIB)))
            .unwrap();
        assert_eq!(download.megabytes(), (40, Some(400)));
        download
            .hear(&layer("Download complete", "aaaaaaaaaaaa", None))
            .unwrap();
        download
            .hear(&layer("Downloading", "bbbbbbbbbbbb", Some(150 * MIB)))
            .unwrap();
        assert_eq!(download.megabytes(), (250, Some(400)));
        download
            .hear(&layer("Pull complete", "bbbbbbbbbbbb", None))
            .unwrap();
        assert_eq!(download.megabytes(), (400, Some(400)));
        // Lines that are no layer's news change nothing; an error ends it.
        download.hear(r#"{"status":"Digest: sha256:abc"}"#).unwrap();
        download.hear("not json").unwrap();
        assert!(download.hear(r#"{"error":"no such image"}"#).is_err());
    }

    /// Against this machine's own Docker, fetching a small public image:
    /// `cargo test fetches_through_docker -- --ignored --nocapture`.
    #[cfg(unix)]
    #[test]
    #[ignore]
    fn fetches_through_docker() {
        let mut last = (0, None);
        fetch("alpine:3.19", |progress| {
            println!("{progress:?}");
            last = progress;
        })
        .unwrap();
        assert!(
            last.1.is_some_and(|whole| whole > 0 && last.0 == whole),
            "{last:?}"
        );
    }

    /// Telling of a download from a plain thread, as the voice's is, must not
    /// bring the host down, whether or not anyone answers.
    #[cfg(unix)]
    #[test]
    fn telling_from_a_plain_thread_does_not_panic() {
        std::thread::spawn(|| {
            let client = reqwest::Client::new();
            tell_at(
                &client,
                "http://127.0.0.1:9/nobody",
                &serde_json::json!({ "done": 1 }),
            );
        })
        .join()
        .expect("telling panicked");
    }

    #[test]
    fn a_download_of_unknown_size_counts_what_is_here() {
        let mut download = Download::default();
        download
            .hear(&layer("Downloading", "aaaaaaaaaaaa", Some(3 << 20)))
            .unwrap();
        download
            .hear(&layer("Downloading", "bbbbbbbbbbbb", Some(4 << 20)))
            .unwrap();
        assert_eq!(download.megabytes(), (7, None));
    }
}
