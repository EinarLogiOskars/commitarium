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
