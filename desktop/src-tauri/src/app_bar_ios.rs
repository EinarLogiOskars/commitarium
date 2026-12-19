//! Commitarium's bar over another page in the iPhone's one window
//! (APP_DESIGN_PLAN.md, Part C): the way back to the apps and Mayka's
//! button, drawn by the app above the web view, never by the page.
//!
//! The bar is a blur that fades out downwards, with the two buttons as
//! pills on it: what the page scrolls under it shows through, blurred, so
//! the bar takes the page's own colour and none of the phone's.
//!
//! The page starts below the bar. The bar's height is added to the view
//! controller's safe area, which the web view follows: a plain page is laid
//! out under it, fixed headers included, and a page that fills the screen
//! (`viewport-fit=cover`) gets it in `env(safe-area-inset-top)` along with
//! the status bar. The bar is pinned from the top of the screen to that
//! safe area's edge, so turning the phone needs nothing from here.

use std::ffi::CString;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::OnceLock;

use block2::RcBlock;

use objc2::encode::{Encode, Encoding, RefEncode};
use objc2::rc::{Allocated, Retained};
use objc2::runtime::{AnyObject, NSObject};
use objc2::{class, define_class, msg_send, sel, ClassType};
use tauri::{AppHandle, Manager};

/// The row with the buttons, in points: a navigation bar's height.
pub(crate) const HEIGHT: f64 = 44.0;

// How the bar and its parts are found again in the view tree.
const BAR_TAG: isize = 0x43_4d_42_31;
const MAYKA_TAG: isize = BAR_TAG + 2;
const LAYER_BAR_TAG: isize = BAR_TAG + 3;

/// A pill's height and least width, and its gap to the screen's edge.
const PILL: f64 = 38.0;
const EDGE: f64 = 12.0;
/// The frost's mask is this wide: more than any screen.
const MASK_WIDTH: f64 = 4096.0;
/// How far below the bar the frost runs as it fades out, over the page.
const FADE: f64 = 32.0;
/// How much of the system's material the frost takes: enough to blur what
/// is under it, too little to grey it.
const THIN: f64 = 0.3;

/// What holds the frost at `THIN`, kept for as long as the bar is up (main
/// thread only).
static THINNING: AtomicUsize = AtomicUsize::new(0);

/// The app the buttons act on; they are pressed long after the bar is made.
static APP: OnceLock<AppHandle> = OnceLock::new();

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct EdgeInsets {
    pub(crate) top: f64,
    pub(crate) left: f64,
    pub(crate) bottom: f64,
    pub(crate) right: f64,
}

#[repr(C)]
#[derive(Clone, Copy)]
pub(crate) struct Rect {
    pub(crate) x: f64,
    pub(crate) y: f64,
    pub(crate) width: f64,
    pub(crate) height: f64,
}

// SAFETY: CoreGraphics' CGRect is a CGPoint and a CGSize, two CGFloats each.
unsafe impl Encode for Rect {
    const ENCODING: Encoding = Encoding::Struct(
        "CGRect",
        &[
            Encoding::Struct("CGPoint", &[f64::ENCODING, f64::ENCODING]),
            Encoding::Struct("CGSize", &[f64::ENCODING, f64::ENCODING]),
        ],
    );
}

/// CoreGraphics' colour, only ever held by pointer.
#[repr(C)]
struct CgColor {
    _private: [u8; 0],
}

// SAFETY: a CGColorRef is a pointer to the opaque struct CGColor.
unsafe impl RefEncode for CgColor {
    const ENCODING_REF: Encoding = Encoding::Pointer(&Encoding::Struct("CGColor", &[]));
}

// SAFETY: UIKit's UIEdgeInsets is these four CGFloats, in this order.
unsafe impl Encode for EdgeInsets {
    const ENCODING: Encoding = Encoding::Struct(
        "UIEdgeInsets",
        &[f64::ENCODING, f64::ENCODING, f64::ENCODING, f64::ENCODING],
    );
}

define_class!(
    // SAFETY: NSObject has no subclassing requirements, and the class keeps
    // no state of its own.
    #[unsafe(super(NSObject))]
    #[name = "CommitariumAppBarButtons"]
    struct Buttons;

    impl Buttons {
        #[unsafe(method(back:))]
        fn back(&self, _sender: *mut AnyObject) {
            if let Some(app) = APP.get() {
                let _ = crate::apps::return_from_app(app);
            }
        }

        #[unsafe(method(mayka:))]
        fn mayka(&self, _sender: *mut AnyObject) {
            if let Some(app) = APP.get() {
                let _ = crate::apps::open_mayka_from_app(app);
            }
        }
    }
);

/// What the buttons call. A control does not keep its target alive, so the
/// one there is lives as long as the app.
fn buttons() -> *mut AnyObject {
    static BUTTONS: OnceLock<usize> = OnceLock::new();
    *BUTTONS.get_or_init(|| {
        // SAFETY: `new` on an NSObject subclass without state.
        let buttons: Retained<Buttons> = unsafe { msg_send![Buttons::class(), new] };
        Retained::into_raw(buttons) as usize
    }) as *mut AnyObject
}

/// Shows the bar over the main window's page, with Mayka's button when the
/// page is an app of the user's.
pub fn show(webview: &tauri::Webview, mayka: bool) {
    let _ = APP.set(webview.app_handle().clone());
    let _ = webview.with_webview(move |platform| {
        let web_view = platform.inner() as *mut AnyObject;
        let controller = platform.view_controller() as *mut AnyObject;
        // SAFETY: on the main thread, with the window's own web view and
        // view controller, which outlive this call.
        unsafe {
            let root: *mut AnyObject = msg_send![web_view, superview];
            let (Some(root), Some(controller)) = (root.as_ref(), controller.as_ref()) else {
                return;
            };
            let found: *mut AnyObject = msg_send![root, viewWithTag: BAR_TAG];
            let bar = match found.as_ref() {
                Some(bar) => bar,
                None => {
                    let bar = build(root);
                    let insets = EdgeInsets {
                        top: HEIGHT,
                        left: 0.0,
                        bottom: 0.0,
                        right: 0.0,
                    };
                    let _: () = msg_send![controller, setAdditionalSafeAreaInsets: insets];
                    // The view tree keeps the bar from here on.
                    &*Retained::as_ptr(&bar)
                }
            };
            let button: *mut AnyObject = msg_send![bar, viewWithTag: MAYKA_TAG];
            let _: () = msg_send![button, setHidden: !mayka];
        }
    });
}

/// Lays the bar over a view of its own (the layer an app runs in,
/// app_layer_ios.rs), whose safe area already has room for it.
pub(crate) unsafe fn attach(app: &tauri::AppHandle, root: &AnyObject, mayka: bool) {
    // What the buttons act on.
    let _ = APP.set(app.clone());
    let bar = build(root);
    // A tag of its own: `show` and `hide` look for the main window's bar
    // through every view under the root, this one's view included.
    let _: () = msg_send![&*bar, setTag: LAYER_BAR_TAG];
    let button: *mut AnyObject = msg_send![&*bar, viewWithTag: MAYKA_TAG];
    let _: () = msg_send![button, setHidden: !mayka];
}

/// Takes the bar away and gives the page the whole screen again.
pub fn hide(webview: &tauri::Webview) {
    let _ = webview.with_webview(|platform| {
        let web_view = platform.inner() as *mut AnyObject;
        let controller = platform.view_controller() as *mut AnyObject;
        // SAFETY: as in `show`.
        unsafe {
            let root: *mut AnyObject = msg_send![web_view, superview];
            if root.is_null() {
                return;
            }
            let bar: *mut AnyObject = msg_send![root, viewWithTag: BAR_TAG];
            if bar.is_null() {
                return;
            }
            // While the frost it holds is still there.
            release_thinning();
            let _: () = msg_send![bar, removeFromSuperview];
            let none = EdgeInsets {
                top: 0.0,
                left: 0.0,
                bottom: 0.0,
                right: 0.0,
            };
            let _: () = msg_send![controller, setAdditionalSafeAreaInsets: none];
        }
    });
}

unsafe fn string(text: &str) -> Retained<AnyObject> {
    let text = CString::new(text.replace('\0', "")).unwrap_or_default();
    msg_send![class!(NSString), stringWithUTF8String: text.as_ptr()]
}

// NSLayoutAttribute and NSLayoutRelation, as UIKit numbers them.
const TOP: isize = 3;
const BOTTOM: isize = 4;
const LEADING: isize = 5;
const TRAILING: isize = 6;
const WIDTH: isize = 7;
const HEIGHT_OF: isize = 8;
const NO_ATTRIBUTE: isize = 0;
const EQUAL: isize = 0;

/// One layout rule: `a.attribute (relation) b.attribute + constant`.
unsafe fn tie(
    a: &AnyObject,
    a_attribute: isize,
    relation: isize,
    b: Option<&AnyObject>,
    b_attribute: isize,
    constant: f64,
) {
    let rule: Retained<AnyObject> = msg_send![
        class!(NSLayoutConstraint),
        constraintWithItem: a,
        attribute: a_attribute,
        relatedBy: relation,
        toItem: b,
        attribute: b_attribute,
        multiplier: 1.0f64,
        constant: constant,
    ];
    let _: () = msg_send![&*rule, setActive: true];
}

/// A round glass button with an SF Symbol: the system's own glass where it
/// has it (iOS 26), a grey pill before that.
unsafe fn pill(symbol: &str, says: &str, action: objc2::runtime::Sel) -> Retained<AnyObject> {
    let configuration = class!(UIButtonConfiguration);
    let glass: bool = msg_send![configuration, respondsToSelector: sel!(glassButtonConfiguration)];
    let look: Retained<AnyObject> = if glass {
        msg_send![configuration, glassButtonConfiguration]
    } else {
        msg_send![configuration, grayButtonConfiguration]
    };
    // A capsule, which at this size is a circle.
    let _: () = msg_send![&*look, setCornerStyle: 4isize];
    let image: Option<Retained<AnyObject>> =
        msg_send![class!(UIImage), systemImageNamed: &*string(symbol)];
    if let Some(image) = image {
        let _: () = msg_send![&*look, setImage: &*image];
    }
    // 16 points, semibold.
    let weight: Retained<AnyObject> = msg_send![
        class!(UIImageSymbolConfiguration),
        configurationWithPointSize: 16.0f64,
        weight: 6isize,
    ];
    let _: () = msg_send![&*look, setPreferredSymbolConfigurationForImage: &*weight];
    let colour: Retained<AnyObject> = msg_send![class!(UIColor), labelColor];
    let _: () = msg_send![&*look, setBaseForegroundColor: &*colour];
    let none: Option<&AnyObject> = None;
    let button: Retained<AnyObject> =
        msg_send![class!(UIButton), buttonWithConfiguration: &*look, primaryAction: none];
    let _: () = msg_send![&*button, setAccessibilityLabel: &*string(says)];
    let _: () = msg_send![&*button, setTranslatesAutoresizingMaskIntoConstraints: false];
    // Touch up inside.
    let _: () = msg_send![
        &*button,
        addTarget: buttons(),
        action: action,
        forControlEvents: 1usize << 6,
    ];
    tie(&button, WIDTH, EQUAL, None, NO_ATTRIBUTE, PILL);
    tie(&button, HEIGHT_OF, EQUAL, None, NO_ATTRIBUTE, PILL);
    button
}

/// Lets go of what held the last frost thin. A paused animator has to be
/// stopped before it is released.
pub(crate) unsafe fn release_thinning() {
    let held = THINNING.swap(0, Ordering::Relaxed) as *mut AnyObject;
    if let Some(animator) = Retained::from_raw(held) {
        let _: () = msg_send![&*animator, stopAnimation: true];
    }
}

/// The frost behind the pills: a thin blur of what is under it, whole at the
/// top of the screen and gone a little below the bar. `width` and `height`
/// are the bar's, which a mask has to be told.
unsafe fn frost(width: f64, height: f64) -> Retained<AnyObject> {
    let frost: Retained<AnyObject> = msg_send![class!(UIVisualEffectView), new];
    let _: () = msg_send![&*frost, setUserInteractionEnabled: false];
    let _: () = msg_send![&*frost, setTranslatesAutoresizingMaskIntoConstraints: false];

    // A system material blurs and also tints with the phone's light or dark,
    // which greys an app in the other. The only open way to less of one is
    // to stop its arrival part of the way: the blur is then soft and the
    // tint next to nothing.
    let material: Retained<AnyObject> = msg_send![class!(UIBlurEffect), effectWithStyle: 6isize];
    // The view outlives the one run of this, which is at the pause below.
    let view = Retained::as_ptr(&frost) as usize;
    let arrive = RcBlock::new(move || {
        let view = view as *mut AnyObject;
        let _: () = msg_send![view, setEffect: &*material];
    });
    let animator: Allocated<AnyObject> = msg_send![class!(UIViewPropertyAnimator), alloc];
    // One second, linear: the fraction below is then the share itself.
    let animator: Retained<AnyObject> = msg_send![
        animator,
        initWithDuration: 1.0f64,
        curve: 3isize,
        animations: &*arrive,
    ];
    // Without this the material arrives whole when the app comes back.
    let _: () = msg_send![&*animator, setPausesOnCompletion: true];
    let _: () = msg_send![&*animator, pauseAnimation];
    let _: () = msg_send![&*animator, setFractionComplete: THIN];
    release_thinning();
    THINNING.store(Retained::into_raw(animator) as usize, Ordering::Relaxed);

    let frame = Rect {
        x: 0.0,
        y: 0.0,
        width,
        height,
    };
    let fade: Retained<AnyObject> = msg_send![class!(CAGradientLayer), layer];
    let _: () = msg_send![&*fade, setFrame: frame];
    let colours: Retained<AnyObject> = msg_send![class!(NSMutableArray), new];
    let stops: Retained<AnyObject> = msg_send![class!(NSMutableArray), new];
    // Whole over the status bar, then eased out across the pills and below.
    for (alpha, stop) in [
        (1.0f64, 0.0f64),
        (1.0, 0.35),
        (0.8, 0.52),
        (0.5, 0.68),
        (0.2, 0.84),
        (0.0, 1.0),
    ] {
        let colour: Retained<AnyObject> =
            msg_send![class!(UIColor), colorWithWhite: 0.0f64, alpha: alpha];
        let colour: *const CgColor = msg_send![&*colour, CGColor];
        let _: () = msg_send![&*colours, addObject: colour as *const AnyObject];
        let stop: Retained<AnyObject> = msg_send![class!(NSNumber), numberWithDouble: stop];
        let _: () = msg_send![&*stops, addObject: &*stop];
    }
    let _: () = msg_send![&*fade, setColors: &*colours];
    let _: () = msg_send![&*fade, setLocations: &*stops];
    let mask: Retained<AnyObject> = msg_send![class!(UIView), new];
    let _: () = msg_send![&*mask, setFrame: frame];
    let layer: Retained<AnyObject> = msg_send![&*mask, layer];
    let _: () = msg_send![&*layer, addSublayer: &*fade];
    let _: () = msg_send![&*frost, setMaskView: &*mask];
    frost
}

/// Builds the bar and lays it over the top of `root`, down to the edge of
/// the safe area (which the caller then moves down by the bar's height).
unsafe fn build(root: &AnyObject) -> Retained<AnyObject> {
    // The bar itself is clear: the frost and the pills are laid in it.
    let bar: Retained<AnyObject> = msg_send![class!(UIView), new];
    let _: () = msg_send![&*bar, setTag: BAR_TAG];
    let _: () = msg_send![&*bar, setTranslatesAutoresizingMaskIntoConstraints: false];
    let _: () = msg_send![root, addSubview: &*bar];
    let safe: Retained<AnyObject> = msg_send![root, safeAreaLayoutGuide];
    tie(&bar, TOP, EQUAL, Some(root), TOP, 0.0);
    tie(&bar, LEADING, EQUAL, Some(root), LEADING, 0.0);
    tie(&bar, TRAILING, EQUAL, Some(root), TRAILING, 0.0);
    tie(&bar, BOTTOM, EQUAL, Some(&safe), TOP, 0.0);

    // A mask is not laid out with its view, so it is made wider than any
    // screen, turned either way, and as tall as the status bar with the row
    // and the fade. The window's safe area is asked, since the root's also
    // counts the row once the bar is up.
    let window: *mut AnyObject = msg_send![root, window];
    let insets: EdgeInsets = match window.as_ref() {
        Some(window) => msg_send![window, safeAreaInsets],
        None => msg_send![root, safeAreaInsets],
    };
    let frost = frost(MASK_WIDTH, insets.top + HEIGHT + FADE);
    let _: () = msg_send![&*bar, addSubview: &*frost];
    tie(&frost, TOP, EQUAL, Some(&bar), TOP, 0.0);
    tie(&frost, LEADING, EQUAL, Some(&bar), LEADING, 0.0);
    tie(&frost, TRAILING, EQUAL, Some(&bar), TRAILING, 0.0);
    // Touches pass through the frost, so its tail over the page takes none.
    tie(&frost, BOTTOM, EQUAL, Some(&bar), BOTTOM, FADE);

    // Clear of a notch when the phone lies on its side.
    let sides: Retained<AnyObject> = msg_send![&*bar, safeAreaLayoutGuide];
    let lift = -(HEIGHT - PILL) / 2.0;

    let back = pill("chevron.backward", "Back to the apps", sel!(back:));
    let _: () = msg_send![&*bar, addSubview: &*back];
    tie(&back, LEADING, EQUAL, Some(&sides), LEADING, EDGE);
    tie(&back, BOTTOM, EQUAL, Some(&bar), BOTTOM, lift);

    let mayka = pill("sparkles", "Mayka", sel!(mayka:));
    let _: () = msg_send![&*mayka, setTag: MAYKA_TAG];
    let _: () = msg_send![&*bar, addSubview: &*mayka];
    tie(&mayka, TRAILING, EQUAL, Some(&sides), TRAILING, -EDGE);
    tie(&mayka, BOTTOM, EQUAL, Some(&bar), BOTTOM, lift);

    bar
}
