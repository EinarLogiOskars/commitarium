//! Mayka's voice and ears on a call: the stack's optional voice service
//! (docker/voice.Dockerfile). Its image is large, so a server has it only
//! once the user turns voice on in Settings. The coordinator keeps that
//! choice and cannot reach this host, so this host asks it now and then:
//! turned on, the image is pulled and the service started; turned off, the
//! service is removed (its image and any chosen model stay for next time).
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
/// How often the choice is looked at. Turning voice on is rare and its
/// download takes minutes, so half a minute more is not felt.
const EVERY: Duration = Duration::from_secs(30);

#[derive(Deserialize)]
struct Choice {
    on: bool,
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
        loop {
            // No answer (the stack is starting, say) changes nothing.
            if let Ok(choice) = block_on(chosen(&client)) {
                // Tried again on the next look when it did not work.
                if follow(choice.on, first) {
                    first = false;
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

/// False when what was to be done could not be.
fn follow(on: bool, first: bool) -> bool {
    let running = docker::compose(&[VOICE], &["ps", "-q", "--status", "running", VOICE])
        .map(|found| !found.trim().is_empty())
        .unwrap_or(false);
    if on == running && !(on && first) {
        return true;
    }
    let done = if on {
        docker::compose(&[VOICE], &["pull", VOICE])
            .and_then(|_| docker::compose(&[VOICE], &["up", "-d", "--no-build", VOICE]))
    } else {
        // Removed, not only stopped: a stopped container would hold an old
        // image past the cleanup after an upgrade.
        docker::compose(&[VOICE], &["rm", "--stop", "--force", VOICE])
    };
    if let Err(error) = &done {
        eprintln!(
            "[voice] could not {} the voice service: {error}",
            if on { "start" } else { "stop" }
        );
    }
    done.is_ok()
}
