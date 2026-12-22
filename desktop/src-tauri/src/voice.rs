//! A call with Mayka: the phone's speech, for the call the app runs
//! (src/voice). The app hands over sentences to say and hears back what the
//! user said, as "voice" events: a kind and its text (Voice.swift lists
//! them). These commands are the iPhone's; a computer listens and speaks
//! through its page instead (src/voice/webVoice.ts) and never calls them.

use tauri::AppHandle;

#[cfg(not(target_os = "ios"))]
const NOT_HERE: &str = "calls are not available here";

/// Whether this device can call her.
#[tauri::command]
pub fn voice_available() -> bool {
    cfg!(target_os = "ios")
}

/// Starts listening; the first time, the phone asks for the microphone and
/// speech recognition.
#[tauri::command]
pub fn voice_start(app: AppHandle) -> Result<(), String> {
    #[cfg(target_os = "ios")]
    {
        crate::voice_ios::start(&app)
    }
    #[cfg(not(target_os = "ios"))]
    {
        let _ = app;
        Err(NOT_HERE.into())
    }
}

#[tauri::command]
pub fn voice_stop() {
    #[cfg(target_os = "ios")]
    crate::voice_ios::stop();
}

/// Says a sentence, after the ones already waiting.
#[tauri::command]
pub fn voice_speak(text: String) -> Result<(), String> {
    #[cfg(target_os = "ios")]
    {
        crate::voice_ios::speak(&text)
    }
    #[cfg(not(target_os = "ios"))]
    {
        let _ = text;
        Err(NOT_HERE.into())
    }
}

/// Plays a sentence the server's voice recorded (the request's body, as
/// audio), after the ones already waiting.
#[tauri::command]
pub fn voice_play(request: tauri::ipc::Request<'_>) -> Result<(), String> {
    let tauri::ipc::InvokeBody::Raw(sound) = request.body() else {
        return Err("expected the audio as the request's body".into());
    };
    #[cfg(target_os = "ios")]
    {
        crate::voice_ios::play(sound)
    }
    #[cfg(not(target_os = "ios"))]
    {
        let _ = sound;
        Err(NOT_HERE.into())
    }
}

/// The sound of what the user said, for the server's own recognition (16 kHz,
/// one channel, 16-bit): the oldest finished remark, once for each "closed"
/// event, or with `finished` false the remark being said so far.
#[tauri::command]
pub fn voice_audio(finished: bool) -> tauri::ipc::Response {
    #[cfg(target_os = "ios")]
    {
        tauri::ipc::Response::new(crate::voice_ios::audio(finished))
    }
    #[cfg(not(target_os = "ios"))]
    {
        let _ = finished;
        tauri::ipc::Response::new(Vec::new())
    }
}

/// Gets the phone ready to read a reply aloud outside a call: her voice and
/// no microphone. The sentences then go through `voice_speak` and
/// `voice_play`; each "spoke" event carries how many have been said.
#[tauri::command]
pub fn voice_read(app: AppHandle) -> Result<(), String> {
    #[cfg(target_os = "ios")]
    {
        crate::voice_ios::read(&app)
    }
    #[cfg(not(target_os = "ios"))]
    {
        let _ = app;
        Err(NOT_HERE.into())
    }
}

/// Stops the reading aloud.
#[tauri::command]
pub fn voice_read_stop() {
    #[cfg(target_os = "ios")]
    crate::voice_ios::read_stop();
}

/// Stops her mid-word and drops what she had yet to say.
#[tauri::command]
pub fn voice_hush() {
    #[cfg(target_os = "ios")]
    crate::voice_ios::hush();
}
