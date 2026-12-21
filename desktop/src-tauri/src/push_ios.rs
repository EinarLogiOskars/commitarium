//! Push notifications on the iPhone (PUSH_PLAN.md, P3).
//!
//! The notification plugin leaves push alone on purpose, so the three
//! things push needs are done here: asking Apple for the device's token,
//! hearing the answer, and hearing a tap.
//!
//! The answer comes to the app's delegate, which is the window library's:
//! the two methods are added to its class. Taps come to the notification
//! centre's delegate, which is the plugin's: ours stands in front of it,
//! keeps the push notifications and hands it everything else.

use std::ffi::{c_char, c_void, CStr, CString};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::OnceLock;

use block2::Block;
use objc2::rc::Retained;
use objc2::runtime::{AnyClass, AnyObject, Bool, Imp, NSObject, Sel};
use objc2::{class, define_class, msg_send, sel, ClassType};
use tauri::AppHandle;

use crate::push::Tap;

static APP: OnceLock<AppHandle> = OnceLock::new();

/// The plugin's delegate, which still answers for the app's own
/// notifications (main thread only).
static BEHIND: AtomicUsize = AtomicUsize::new(0);

// UNNotificationPresentationOptions: sound, list and banner.
const SHOWN: usize = 2 | 8 | 16;

/// Whether Apple's test service issued the token, as it does for a build
/// signed for development, whatever its optimisation; one from TestFlight
/// or the App Store is the real service's and carries no such profile.
fn sandbox() -> bool {
    let Some(profile) = std::env::current_exe()
        .ok()
        .and_then(|app| Some(app.parent()?.join("embedded.mobileprovision")))
        .and_then(|path| std::fs::read(path).ok())
    else {
        return false;
    };
    // The profile is a signed envelope around a readable property list.
    let profile = String::from_utf8_lossy(&profile);
    profile
        .split_once("<key>aps-environment</key>")
        .and_then(|(_, after)| after.split_once("</string>"))
        .is_some_and(|(value, _)| value.contains("development"))
}

/// Called before the app's loop starts, so a tap that opens the app finds
/// our delegate there.
pub fn stand_ready(app: &AppHandle) {
    let _ = APP.set(app.clone());
    // SAFETY: on the main thread.
    unsafe { stand_in_front() }
}

/// Called as the app starts, once it has its delegate.
pub fn install() {
    // SAFETY: on the main thread, during launch.
    unsafe {
        hear_the_token();
        offer_the_call();
    }
}

/// The category the relay gives every push, and its one button.
const WORK_CATEGORY: &CStr = c"work";
const CALL_ACTION: &str = "call";

/// Gives a push a Call Mayka button (shown on a long press or a pull down):
/// it opens the app on a call in the chat the work came from, so the user
/// can talk a piece of news through instead of reading it.
unsafe fn offer_the_call() {
    let named = |text: &CStr| -> *mut AnyObject {
        msg_send![class!(NSString), stringWithUTF8String: text.as_ptr()]
    };
    // UNNotificationActionOptionForeground: the button opens the app.
    const FOREGROUND: usize = 1 << 2;
    let action: *mut AnyObject = msg_send![
        class!(UNNotificationAction),
        actionWithIdentifier: named(c"call"),
        title: named(c"Call Mayka"),
        options: FOREGROUND,
    ];
    let actions: *mut AnyObject = msg_send![class!(NSArray), arrayWithObject: action];
    let no_intents: *mut AnyObject = msg_send![class!(NSArray), array];
    let category: *mut AnyObject = msg_send![
        class!(UNNotificationCategory),
        categoryWithIdentifier: named(WORK_CATEGORY),
        actions: actions,
        intentIdentifiers: no_intents,
        options: 0usize,
    ];
    let categories: *mut AnyObject = msg_send![class!(NSSet), setWithObject: category];
    let center: *mut AnyObject =
        msg_send![class!(UNUserNotificationCenter), currentNotificationCenter];
    let _: () = msg_send![center, setNotificationCategories: categories];
}

/// Asks Apple for this device's token. The answer comes to the app's
/// delegate; asking again gives the same token, so every start asks.
pub fn register(app: &AppHandle) -> Result<(), String> {
    app.run_on_main_thread(|| {
        // SAFETY: on the main thread.
        unsafe {
            stand_in_front();
            let application: *mut AnyObject = msg_send![class!(UIApplication), sharedApplication];
            let _: () = msg_send![application, registerForRemoteNotifications];
        }
    })
    .map_err(|e| e.to_string())
}

/// Adds the two methods Apple answers a registration with to the app
/// delegate's class.
unsafe fn hear_the_token() {
    let application: *mut AnyObject = msg_send![class!(UIApplication), sharedApplication];
    let delegate: *mut AnyObject = msg_send![application, delegate];
    let Some(delegate) = delegate.as_ref() else {
        return;
    };
    let class = delegate.class() as *const AnyClass as *mut AnyClass;
    let given: unsafe extern "C-unwind" fn(*mut AnyObject, Sel, *mut AnyObject, *mut AnyObject) =
        token_given;
    let refused: unsafe extern "C-unwind" fn(*mut AnyObject, Sel, *mut AnyObject, *mut AnyObject) =
        token_refused;
    for (name, method) in [
        (
            sel!(application:didRegisterForRemoteNotificationsWithDeviceToken:),
            given,
        ),
        (
            sel!(application:didFailToRegisterForRemoteNotificationsWithError:),
            refused,
        ),
    ] {
        let method: Imp = std::mem::transmute(method);
        objc2::ffi::class_addMethod(class, name, method, c"v@:@@".as_ptr());
    }
    // The application may have noted what its delegate answers when it was
    // set: setting it again has it look once more. It does not keep its
    // delegate alive, so this hold stays.
    let held: *mut AnyObject = msg_send![delegate, retain];
    let _: () = msg_send![application, setDelegate: std::ptr::null_mut::<AnyObject>()];
    let _: () = msg_send![application, setDelegate: held];
}

unsafe extern "C-unwind" fn token_given(
    _this: *mut AnyObject,
    _selector: Sel,
    _application: *mut AnyObject,
    token: *mut AnyObject,
) {
    let (Some(app), Some(token)) = (APP.get(), token.as_ref()) else {
        return;
    };
    let bytes: *const c_void = msg_send![token, bytes];
    let length: usize = msg_send![token, length];
    if bytes.is_null() || length == 0 {
        return;
    }
    let token: String = std::slice::from_raw_parts(bytes.cast::<u8>(), length)
        .iter()
        .map(|byte| format!("{byte:02x}"))
        .collect();
    crate::push::token(app, "apns", token, sandbox());
}

unsafe extern "C-unwind" fn token_refused(
    _this: *mut AnyObject,
    _selector: Sel,
    _application: *mut AnyObject,
    error: *mut AnyObject,
) {
    if error.is_null() {
        return;
    }
    let said: *mut AnyObject = msg_send![error, localizedDescription];
    eprintln!("[push] Apple gave no token: {}", text(said));
}

define_class!(
    // SAFETY: NSObject has no subclassing requirements, and the class keeps
    // no state of its own.
    #[unsafe(super(NSObject))]
    #[name = "CommitariumPushNotifications"]
    struct Notifications;

    impl Notifications {
        /// A notification arrives while the app is in front: a push is
        /// shown, since nothing else in the app says it.
        #[unsafe(method(userNotificationCenter:willPresentNotification:withCompletionHandler:))]
        fn arrives(
            &self,
            center: *mut AnyObject,
            notification: *mut AnyObject,
            done: &Block<dyn Fn(usize)>,
        ) {
            // SAFETY: on the main thread, with the system's own objects.
            unsafe {
                if is_push(notification) {
                    // Not what the user is looking at already.
                    let shown = crate::push::on_screen(&about(notification));
                    return done.call((if shown { 0 } else { SHOWN },));
                }
                match behind(sel!(userNotificationCenter:willPresentNotification:withCompletionHandler:)) {
                    Some(plugin) => {
                        let _: () = msg_send![
                            plugin,
                            userNotificationCenter: center,
                            willPresentNotification: notification,
                            withCompletionHandler: done,
                        ];
                    }
                    None => done.call((0,)),
                }
            }
        }

        /// A notification was tapped: a push tells the page where to go.
        #[unsafe(method(userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:))]
        fn tapped(&self, center: *mut AnyObject, response: *mut AnyObject, done: &Block<dyn Fn()>) {
            // SAFETY: on the main thread, with the system's own objects.
            unsafe {
                let notification: *mut AnyObject = msg_send![response, notification];
                if is_push(notification) {
                    if let Some(app) = APP.get() {
                        let mut tap = about(notification);
                        let action: *mut AnyObject = msg_send![response, actionIdentifier];
                        tap.call = text(action) == CALL_ACTION;
                        crate::push::tapped(app, tap);
                    }
                    return done.call(());
                }
                match behind(sel!(userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:)) {
                    Some(plugin) => {
                        let _: () = msg_send![
                            plugin,
                            userNotificationCenter: center,
                            didReceiveNotificationResponse: response,
                            withCompletionHandler: done,
                        ];
                    }
                    None => done.call(()),
                }
            }
        }
    }
);

/// Puts our delegate in front of whichever the notification centre has.
/// Asked again at every registration, in case the plugin set its own since.
unsafe fn stand_in_front() {
    static OURS: OnceLock<usize> = OnceLock::new();
    let ours = *OURS.get_or_init(|| {
        let ours: Retained<Notifications> = msg_send![Notifications::class(), new];
        // The centre does not keep its delegate alive: this one lives as
        // long as the app.
        Retained::into_raw(ours) as usize
    }) as *mut AnyObject;
    let center: *mut AnyObject =
        msg_send![class!(UNUserNotificationCenter), currentNotificationCenter];
    let current: *mut AnyObject = msg_send![center, delegate];
    if current == ours {
        return;
    }
    if !current.is_null() {
        // Kept for good, as the plugin keeps it.
        let kept: *mut AnyObject = msg_send![current, retain];
        BEHIND.store(kept as usize, Ordering::Relaxed);
    }
    let _: () = msg_send![center, setDelegate: ours];
}

/// The plugin's delegate, if it answers `selector`.
unsafe fn behind(selector: Sel) -> Option<&'static AnyObject> {
    let plugin = (BEHIND.load(Ordering::Relaxed) as *mut AnyObject).as_ref()?;
    let answers: Bool = msg_send![plugin, respondsToSelector: selector];
    answers.as_bool().then_some(plugin)
}

unsafe fn is_push(notification: *mut AnyObject) -> bool {
    let request: *mut AnyObject = msg_send![notification, request];
    let trigger: *mut AnyObject = msg_send![request, trigger];
    if trigger.is_null() {
        return false;
    }
    let Some(push) = AnyClass::get(c"UNPushNotificationTrigger") else {
        return false;
    };
    let is: Bool = msg_send![trigger, isKindOfClass: push];
    is.as_bool()
}

/// What a push is about, as the server sent it along.
unsafe fn about(notification: *mut AnyObject) -> Tap {
    let request: *mut AnyObject = msg_send![notification, request];
    let content: *mut AnyObject = msg_send![request, content];
    let sent: *mut AnyObject = msg_send![content, userInfo];
    Tap {
        server: value(sent, "server"),
        project_id: value(sent, "project_id"),
        feature_id: value(sent, "feature_id"),
        chat_scope: value(sent, "chat_scope"),
        chat_id: value(sent, "chat_id"),
        call: false,
    }
}

/// A text the server sent along with the notification, or nothing.
unsafe fn value(sent: *mut AnyObject, key: &str) -> String {
    if sent.is_null() {
        return String::new();
    }
    let Ok(key) = CString::new(key) else {
        return String::new();
    };
    let key: *mut AnyObject = msg_send![class!(NSString), stringWithUTF8String: key.as_ptr()];
    let found: *mut AnyObject = msg_send![sent, objectForKey: key];
    if found.is_null() {
        return String::new();
    }
    let is_text: Bool = msg_send![found, isKindOfClass: class!(NSString)];
    if !is_text.as_bool() {
        return String::new();
    }
    text(found)
}

unsafe fn text(string: *mut AnyObject) -> String {
    if string.is_null() {
        return String::new();
    }
    let bytes: *const c_char = msg_send![string, UTF8String];
    if bytes.is_null() {
        return String::new();
    }
    CStr::from_ptr(bytes).to_string_lossy().into_owned()
}
