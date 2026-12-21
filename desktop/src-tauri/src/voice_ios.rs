//! The iPhone's speech for a call (voice.rs). The listening and speaking are
//! Swift (gen/apple/Sources/commitarium/Voice.swift), where the audio and
//! speech frameworks are at home; this reaches that class by name, so the
//! crate links with nothing of it.

use std::ffi::{c_char, CStr, CString};

use block2::RcBlock;
use objc2::msg_send;
use objc2::runtime::{AnyClass, AnyObject};
use serde::Serialize;
use tauri::{AppHandle, Emitter};

/// What the phone's speech tells the call.
#[derive(Clone, Serialize)]
struct Heard {
    kind: String,
    text: String,
}

fn voice() -> Result<*mut AnyObject, String> {
    let class = AnyClass::get(c"CommitariumVoice").ok_or("this build has no voice")?;
    // SAFETY: the class has the `shared` class property, an object that
    // lives as long as the app.
    Ok(unsafe { msg_send![class, shared] })
}

fn text_of(string: *mut AnyObject) -> String {
    if string.is_null() {
        return String::new();
    }
    // SAFETY: `string` is an NSString, alive for this call; its UTF-8 bytes
    // are copied before it returns.
    unsafe {
        let bytes: *const c_char = msg_send![string, UTF8String];
        if bytes.is_null() {
            String::new()
        } else {
            CStr::from_ptr(bytes).to_string_lossy().into_owned()
        }
    }
}

/// What the Swift side calls with each thing it has to tell: an event to
/// the app.
fn teller(app: &AppHandle) -> RcBlock<dyn Fn(*mut AnyObject, *mut AnyObject)> {
    let app = app.clone();
    RcBlock::new(move |kind: *mut AnyObject, text: *mut AnyObject| {
        let _ = app.emit(
            "voice",
            Heard {
                kind: text_of(kind),
                text: text_of(text),
            },
        );
    })
}

/// Gets ready to read a reply aloud outside a call.
pub fn read(app: &AppHandle) -> Result<(), String> {
    let voice = voice()?;
    let tell = teller(app);
    // SAFETY: `read:` takes a block of two NSStrings, which it copies and
    // keeps.
    unsafe {
        let _: () = msg_send![voice, read: &*tell];
    }
    Ok(())
}

pub fn read_stop() {
    if let Ok(voice) = voice() {
        // SAFETY: `readStop` takes nothing and returns nothing.
        unsafe {
            let _: () = msg_send![voice, readStop];
        }
    }
}

pub fn start(app: &AppHandle) -> Result<(), String> {
    let voice = voice()?;
    let app = app.clone();
    let tell = RcBlock::new(move |kind: *mut AnyObject, text: *mut AnyObject| {
        let _ = app.emit(
            "voice",
            Heard {
                kind: text_of(kind),
                text: text_of(text),
            },
        );
    });
    // SAFETY: `start:` takes a block of two NSStrings, which it copies and
    // keeps.
    unsafe {
        let _: () = msg_send![voice, start: &*tell];
    }
    Ok(())
}

pub fn stop() {
    if let Ok(voice) = voice() {
        // SAFETY: `stop` takes nothing and returns nothing.
        unsafe {
            let _: () = msg_send![voice, stop];
        }
    }
}

pub fn speak(text: &str) -> Result<(), String> {
    let voice = voice()?;
    let text = CString::new(text.replace('\0', " ")).map_err(|error| error.to_string())?;
    // SAFETY: `speak:` takes an NSString, made here from valid UTF-8.
    unsafe {
        let string: *mut AnyObject =
            msg_send![objc2::class!(NSString), stringWithUTF8String: text.as_ptr()];
        let _: () = msg_send![voice, speak: string];
    }
    Ok(())
}

/// Plays a recorded sentence, after what is waiting.
pub fn play(sound: &[u8]) -> Result<(), String> {
    let voice = voice()?;
    // The data is the pool's; `play:` keeps what it needs of it.
    objc2::rc::autoreleasepool(|_| {
        // SAFETY: NSData copies the bytes before this returns; `play:`
        // takes that object.
        unsafe {
            let data: *mut AnyObject = msg_send![
                objc2::class!(NSData),
                dataWithBytes: sound.as_ptr().cast::<std::ffi::c_void>(),
                length: sound.len()
            ];
            let _: () = msg_send![voice, play: data];
        }
    });
    Ok(())
}

pub fn hush() {
    if let Ok(voice) = voice() {
        // SAFETY: `hush` takes nothing and returns nothing.
        unsafe {
            let _: () = msg_send![voice, hush];
        }
    }
}

/// The sound of a remark, as Voice.swift recorded it.
pub fn audio(finished: bool) -> Vec<u8> {
    let Ok(voice) = voice() else {
        return Vec::new();
    };
    // The data is the pool's until it is copied out.
    objc2::rc::autoreleasepool(|_| {
        // SAFETY: `audio:` takes a BOOL and returns an NSData, whose bytes
        // are copied before the pool lets it go.
        unsafe {
            let data: *mut AnyObject = msg_send![voice, audio: objc2::runtime::Bool::new(finished)];
            if data.is_null() {
                return Vec::new();
            }
            let bytes: *const u8 = msg_send![data, bytes];
            let length: usize = msg_send![data, length];
            if bytes.is_null() || length == 0 {
                return Vec::new();
            }
            std::slice::from_raw_parts(bytes, length).to_vec()
        }
    })
}
