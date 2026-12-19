//! An app at its own address on the iPhone, in a layer of its own over
//! Commitarium (APP_DESIGN_PLAN.md, Part C). The phone has one window, and
//! it used to leave Commitarium for the app, and leave the app for Mayka's
//! chat about it: closing the chat loaded the app again from its start,
//! and whatever the user was in the middle of was gone.
//!
//! Now the window never leaves Commitarium. The app runs in a web view of
//! its own, laid over Commitarium's with the bar above it. Mayka's button
//! slides Commitarium's web view in over the app, showing her chat, and
//! closing the chat slides it away again: the app underneath was never
//! touched. The way back takes the layer away, and Commitarium is where it
//! was.
//!
//! The layer is a child view controller, so the bar's height is added to
//! its safe area alone and Commitarium's own layout is left as it is. The
//! app's web view keeps the default data store, the one Commitarium's has,
//! so a sign-in at the server's front door holds in both.

use std::ffi::CString;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Mutex, OnceLock};

use block2::RcBlock;
use objc2::encode::{Encode, Encoding};
use objc2::rc::Retained;
use objc2::runtime::{AnyObject, Bool, NSObject};
use objc2::{class, define_class, msg_send, ClassType};
use tauri::{AppHandle, Manager, Url};

use crate::app_bar_ios::{EdgeInsets, Rect, HEIGHT};

/// The layer's view controller, kept while an app is open (main thread
/// only).
static LAYER: AtomicUsize = AtomicUsize::new(0);

/// The project whose app the layer shows, for any thread to ask.
static SHOWS: Mutex<Option<String>> = Mutex::new(None);

/// How long Commitarium's web view takes to slide over the app or away.
pub(crate) const SLIDE: f64 = 0.32;

// UIViewAutoresizingFlexibleWidth | FlexibleHeight.
const FILLS: usize = 2 | 16;
// UIViewAnimationOptionCurveEaseOut.
const EASE_OUT: usize = 2 << 16;

#[repr(C)]
#[derive(Clone, Copy)]
struct Transform {
    a: f64,
    b: f64,
    c: f64,
    d: f64,
    tx: f64,
    ty: f64,
}

// SAFETY: CoreGraphics' CGAffineTransform is these six CGFloats, in order.
unsafe impl Encode for Transform {
    const ENCODING: Encoding = Encoding::Struct("CGAffineTransform", &[f64::ENCODING; 6]);
}

/// Moved `by` points to the right, and nothing else.
fn moved(by: f64) -> Transform {
    Transform {
        a: 1.0,
        b: 0.0,
        c: 0.0,
        d: 1.0,
        tx: by,
        ty: 0.0,
    }
}

define_class!(
    // SAFETY: NSObject has no subclassing requirements, and the class keeps
    // no state of its own.
    #[unsafe(super(NSObject))]
    #[name = "CommitariumAppLayerOpens"]
    struct Opens;

    impl Opens {
        /// A link that asks for a new window opens in the layer itself: there
        /// is no other window on a phone.
        #[unsafe(method(webView:createWebViewWithConfiguration:forNavigationAction:windowFeatures:))]
        fn open(
            &self,
            web_view: *mut AnyObject,
            _configuration: *mut AnyObject,
            action: *mut AnyObject,
            _features: *mut AnyObject,
        ) -> *mut AnyObject {
            // SAFETY: WebKit hands its own web view and navigation action.
            unsafe {
                if let (Some(web_view), Some(action)) = (web_view.as_ref(), action.as_ref()) {
                    let request: *mut AnyObject = msg_send![action, request];
                    if !request.is_null() {
                        let _: *mut AnyObject = msg_send![web_view, loadRequest: request];
                    }
                }
            }
            std::ptr::null_mut()
        }
    }
);

/// A web view does not keep its delegate alive, so the one there is lives as
/// long as the app.
fn opens() -> *mut AnyObject {
    static OPENS: OnceLock<usize> = OnceLock::new();
    *OPENS.get_or_init(|| {
        // SAFETY: `new` on an NSObject subclass without state.
        let opens: Retained<Opens> = unsafe { msg_send![Opens::class(), new] };
        Retained::into_raw(opens) as usize
    }) as *mut AnyObject
}

/// The project whose app is open in the layer, if one is.
pub(crate) fn shows() -> Option<String> {
    SHOWS.lock().ok().and_then(|shows| shows.clone())
}

/// Runs on the main thread with the window's root view, Commitarium's own
/// web view and the window's view controller.
fn on_main(app: &AppHandle, run: impl FnOnce(&AnyObject, &AnyObject, &AnyObject) + Send + 'static) {
    let Some(main) = app.get_webview_window("main") else {
        return;
    };
    let _ = main.with_webview(move |platform| {
        let web_view = platform.inner() as *mut AnyObject;
        let controller = platform.view_controller() as *mut AnyObject;
        // SAFETY: on the main thread, with the window's own web view and
        // view controller, which outlive this call.
        unsafe {
            let Some(web_view) = web_view.as_ref() else {
                return;
            };
            let root: *mut AnyObject = msg_send![web_view, superview];
            if let (Some(root), Some(controller)) = (root.as_ref(), controller.as_ref()) {
                run(root, web_view, controller);
            }
        }
    });
}

/// Opens an app at its own address in the layer, over Commitarium.
pub(crate) fn open(app: &AppHandle, address: &Url, project_id: &str) -> Result<(), String> {
    let address = CString::new(address.as_str()).map_err(|e| e.to_string())?;
    if let Ok(mut shows) = SHOWS.lock() {
        *shows = Some(project_id.to_string());
    }
    on_main(app, move |root, web_view, controller| {
        // SAFETY: on the main thread, with live UIKit objects.
        unsafe {
            take_away(root, web_view);
            let bounds: Rect = msg_send![root, bounds];
            let child: Retained<AnyObject> = msg_send![class!(UIViewController), new];
            let view: *mut AnyObject = msg_send![&*child, view];
            let Some(view) = view.as_ref() else {
                return;
            };
            let _: () = msg_send![view, setFrame: bounds];
            let _: () = msg_send![view, setAutoresizingMask: FILLS];
            let background: Retained<AnyObject> = msg_send![class!(UIColor), systemBackgroundColor];
            let _: () = msg_send![view, setBackgroundColor: &*background];

            let configuration: Retained<AnyObject> = msg_send![class!(WKWebViewConfiguration), new];
            let _: () = msg_send![&*configuration, setAllowsInlineMediaPlayback: true];
            let page: Retained<AnyObject> = msg_send![
                msg_send![class!(WKWebView), alloc],
                initWithFrame: bounds,
                configuration: &*configuration,
            ];
            let _: () = msg_send![&*page, setAutoresizingMask: FILLS];
            let _: () = msg_send![&*page, setUIDelegate: opens()];
            let _: () = msg_send![view, addSubview: &*page];

            // Above Commitarium's own web view, which stays as it is.
            let _: () = msg_send![controller, addChildViewController: &*child];
            let _: () = msg_send![root, addSubview: view];
            let _: () = msg_send![&*child, didMoveToParentViewController: controller];
            // The page starts below the bar, as app_bar_ios.rs describes.
            let insets = EdgeInsets {
                top: HEIGHT,
                left: 0.0,
                bottom: 0.0,
                right: 0.0,
            };
            let _: () = msg_send![&*child, setAdditionalSafeAreaInsets: insets];
            crate::app_bar_ios::attach(view, true);

            let text: Retained<AnyObject> =
                msg_send![class!(NSString), stringWithUTF8String: address.as_ptr()];
            let url: Option<Retained<AnyObject>> = msg_send![class!(NSURL), URLWithString: &*text];
            if let Some(url) = url {
                let request: Retained<AnyObject> =
                    msg_send![class!(NSURLRequest), requestWithURL: &*url];
                let _: *mut AnyObject = msg_send![&*page, loadRequest: &*request];
            }
            LAYER.store(Retained::into_raw(child) as usize, Ordering::Relaxed);
        }
    });
    Ok(())
}

/// Takes the layer away: Commitarium is under it, where the user left it.
pub(crate) fn close(app: &AppHandle) {
    if let Ok(mut shows) = SHOWS.lock() {
        *shows = None;
    }
    // SAFETY: on the main thread, with live UIKit objects.
    on_main(app, |root, web_view, _| unsafe {
        take_away(root, web_view)
    });
}

/// Removes the layer's views and gives Commitarium's web view its place
/// back, wherever a slide had left it.
unsafe fn take_away(root: &AnyObject, web_view: &AnyObject) {
    let _: () = msg_send![web_view, setTransform: moved(0.0)];
    let child = LAYER.swap(0, Ordering::Relaxed) as *mut AnyObject;
    let Some(child) = Retained::from_raw(child) else {
        return;
    };
    // While the frost it holds is still there.
    crate::app_bar_ios::release_thinning();
    let none: *mut AnyObject = std::ptr::null_mut();
    let _: () = msg_send![&*child, willMoveToParentViewController: none];
    let view: *mut AnyObject = msg_send![&*child, view];
    if !view.is_null() {
        let _: () = msg_send![view, removeFromSuperview];
    }
    let _: () = msg_send![&*child, removeFromParentViewController];
    let _ = root;
}

/// Slides Commitarium's web view in from the right, over the app: it shows
/// Mayka's chat about the app by now.
pub(crate) fn slide_in(app: &AppHandle) {
    on_main(app, |root, web_view, _| {
        // SAFETY: on the main thread, with live UIKit objects; the web view
        // outlives the animation, as the window does.
        unsafe {
            if LAYER.load(Ordering::Relaxed) == 0 {
                return;
            }
            let bounds: Rect = msg_send![root, bounds];
            let _: () = msg_send![web_view, setTransform: moved(bounds.width)];
            let _: () = msg_send![root, bringSubviewToFront: web_view];
            let sliding = web_view as *const AnyObject as usize;
            let arrive = RcBlock::new(move || {
                let _: () = msg_send![sliding as *mut AnyObject, setTransform: moved(0.0)];
            });
            let none: *mut AnyObject = std::ptr::null_mut();
            let _: () = msg_send![
                class!(UIView),
                animateWithDuration: SLIDE,
                delay: 0.0f64,
                options: EASE_OUT,
                animations: &*arrive,
                completion: none,
            ];
        }
    });
}

/// Slides Commitarium's web view away to the right again; the app is under
/// it as the user left it.
pub(crate) fn slide_out(app: &AppHandle) {
    on_main(app, |root, web_view, _| {
        // SAFETY: as in `slide_in`; the root view outlives the animation too.
        unsafe {
            if LAYER.load(Ordering::Relaxed) == 0 {
                let _: () = msg_send![web_view, setTransform: moved(0.0)];
                return;
            }
            let bounds: Rect = msg_send![root, bounds];
            let sliding = web_view as *const AnyObject as usize;
            let under = root as *const AnyObject as usize;
            let leave = RcBlock::new(move || {
                let _: () = msg_send![sliding as *mut AnyObject, setTransform: moved(bounds.width)];
            });
            let left = RcBlock::new(move |_finished: Bool| {
                // The app in front again, and Commitarium back in its place
                // under it. A layer closed meanwhile has already done both.
                let layer = LAYER.load(Ordering::Relaxed) as *mut AnyObject;
                if let Some(layer) = layer.as_ref() {
                    let view: *mut AnyObject = msg_send![layer, view];
                    if !view.is_null() {
                        let _: () = msg_send![under as *mut AnyObject, bringSubviewToFront: view];
                    }
                }
                let _: () = msg_send![sliding as *mut AnyObject, setTransform: moved(0.0)];
            });
            let _: () = msg_send![
                class!(UIView),
                animateWithDuration: SLIDE,
                delay: 0.0f64,
                options: EASE_OUT,
                animations: &*leave,
                completion: &*left,
            ];
        }
    });
}
