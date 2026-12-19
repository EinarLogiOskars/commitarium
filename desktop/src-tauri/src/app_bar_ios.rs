//! Commitarium's bar over another page in the iPhone's one window
//! (APP_DESIGN_PLAN.md, Part C): the way back to the apps and Mayka's
//! button, drawn by the app above the web view, never by the page.
//!
//! The page starts below the bar. The bar's height is added to the view
//! controller's safe area, which the web view follows: a plain page is laid
//! out under it, fixed headers included, and a page that fills the screen
//! (`viewport-fit=cover`) gets it in `env(safe-area-inset-top)` along with
//! the status bar. The bar is pinned from the top of the screen to that
//! safe area's edge, so turning the phone needs nothing from here.

use std::ffi::CString;
use std::sync::OnceLock;

use objc2::encode::{Encode, Encoding};
use objc2::rc::Retained;
use objc2::runtime::{AnyObject, NSObject};
use objc2::{class, define_class, msg_send, sel, ClassType};
use tauri::{AppHandle, Manager};

/// The row with the buttons, in points: a navigation bar's height.
const HEIGHT: f64 = 44.0;

// How the bar and its parts are found again in the view tree.
const BAR_TAG: isize = 0x43_4d_42_31;
const TITLE_TAG: isize = BAR_TAG + 1;
const MAYKA_TAG: isize = BAR_TAG + 2;

/// The app the buttons act on; they are pressed long after the bar is made.
static APP: OnceLock<AppHandle> = OnceLock::new();

#[repr(C)]
#[derive(Clone, Copy)]
struct EdgeInsets {
    top: f64,
    left: f64,
    bottom: f64,
    right: f64,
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

/// Shows the bar over the main window's page, with the app's name when it
/// is known and Mayka's button when the page is an app of the user's.
pub fn show(webview: &tauri::Webview, title: Option<String>, mayka: bool) {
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
            let label: *mut AnyObject = msg_send![bar, viewWithTag: TITLE_TAG];
            let text = string(title.as_deref().unwrap_or(""));
            let _: () = msg_send![label, setText: &*text];
            let button: *mut AnyObject = msg_send![bar, viewWithTag: MAYKA_TAG];
            let _: () = msg_send![button, setHidden: !mayka];
        }
    });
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
const CENTER_X: isize = 9;
const CENTER_Y: isize = 10;
const NO_ATTRIBUTE: isize = 0;
const AT_MOST: isize = -1;
const EQUAL: isize = 0;
const AT_LEAST: isize = 1;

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

/// A plain button with an SF Symbol, in the text's colour.
unsafe fn button(
    symbol: &str,
    title: Option<&str>,
    says: &str,
    action: objc2::runtime::Sel,
) -> Retained<AnyObject> {
    let look: Retained<AnyObject> =
        msg_send![class!(UIButtonConfiguration), plainButtonConfiguration];
    let image: Option<Retained<AnyObject>> =
        msg_send![class!(UIImage), systemImageNamed: &*string(symbol)];
    if let Some(image) = image {
        let _: () = msg_send![&*look, setImage: &*image];
    }
    // 17 points, semibold: a navigation bar's symbols.
    let weight: Retained<AnyObject> = msg_send![
        class!(UIImageSymbolConfiguration),
        configurationWithPointSize: 17.0f64,
        weight: 6isize,
    ];
    let _: () = msg_send![&*look, setPreferredSymbolConfigurationForImage: &*weight];
    if let Some(title) = title {
        let _: () = msg_send![&*look, setTitle: &*string(title)];
        let _: () = msg_send![&*look, setImagePadding: 3.0f64];
    }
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
    button
}

/// Builds the bar and lays it over the top of `root`, down to the edge of
/// the safe area (which the caller then moves down by the bar's height).
unsafe fn build(root: &AnyObject) -> Retained<AnyObject> {
    // The material of the system's own bars; it follows light and dark.
    let material: Retained<AnyObject> = msg_send![class!(UIBlurEffect), effectWithStyle: 10isize];
    let bar: Retained<AnyObject> = msg_send![class!(UIVisualEffectView), new];
    let _: () = msg_send![&*bar, setEffect: &*material];
    let _: () = msg_send![&*bar, setTag: BAR_TAG];
    let _: () = msg_send![&*bar, setTranslatesAutoresizingMaskIntoConstraints: false];
    let _: () = msg_send![root, addSubview: &*bar];
    let safe: Retained<AnyObject> = msg_send![root, safeAreaLayoutGuide];
    tie(&bar, TOP, EQUAL, Some(root), TOP, 0.0);
    tie(&bar, LEADING, EQUAL, Some(root), LEADING, 0.0);
    tie(&bar, TRAILING, EQUAL, Some(root), TRAILING, 0.0);
    tie(&bar, BOTTOM, EQUAL, Some(&safe), TOP, 0.0);

    let content: Retained<AnyObject> = msg_send![&*bar, contentView];
    // Clear of a notch when the phone lies on its side.
    let sides: Retained<AnyObject> = msg_send![&*content, safeAreaLayoutGuide];

    let back = button(
        "chevron.backward",
        Some("Apps"),
        "Back to the apps",
        sel!(back:),
    );
    let _: () = msg_send![&*content, addSubview: &*back];
    tie(&back, LEADING, EQUAL, Some(&sides), LEADING, 4.0);
    tie(&back, BOTTOM, EQUAL, Some(&content), BOTTOM, 0.0);
    tie(&back, HEIGHT_OF, EQUAL, None, NO_ATTRIBUTE, HEIGHT);

    let mayka = button("sparkles", None, "Mayka", sel!(mayka:));
    let _: () = msg_send![&*mayka, setTag: MAYKA_TAG];
    let _: () = msg_send![&*content, addSubview: &*mayka];
    tie(&mayka, TRAILING, EQUAL, Some(&sides), TRAILING, -4.0);
    tie(&mayka, BOTTOM, EQUAL, Some(&content), BOTTOM, 0.0);
    tie(&mayka, HEIGHT_OF, EQUAL, None, NO_ATTRIBUTE, HEIGHT);
    tie(&mayka, WIDTH, AT_LEAST, None, NO_ATTRIBUTE, HEIGHT);

    let title: Retained<AnyObject> = msg_send![class!(UILabel), new];
    let _: () = msg_send![&*title, setTag: TITLE_TAG];
    // Semibold, as a navigation bar's title.
    let font: Retained<AnyObject> =
        msg_send![class!(UIFont), systemFontOfSize: 17.0f64, weight: 0.3f64];
    let _: () = msg_send![&*title, setFont: &*font];
    let colour: Retained<AnyObject> = msg_send![class!(UIColor), labelColor];
    let _: () = msg_send![&*title, setTextColor: &*colour];
    let _: () = msg_send![&*title, setTextAlignment: 1isize];
    let _: () = msg_send![&*title, setTranslatesAutoresizingMaskIntoConstraints: false];
    // A long name is cut short before it pushes a button.
    let _: () =
        msg_send![&*title, setContentCompressionResistancePriority: 250.0f32, forAxis: 0isize];
    let _: () = msg_send![&*content, addSubview: &*title];
    tie(&title, CENTER_X, EQUAL, Some(&content), CENTER_X, 0.0);
    tie(&title, CENTER_Y, EQUAL, Some(&back), CENTER_Y, 0.0);
    tie(&title, LEADING, AT_LEAST, Some(&back), TRAILING, 8.0);
    tie(&title, TRAILING, AT_MOST, Some(&mayka), LEADING, -8.0);

    // A hairline where the bar ends and the page begins.
    let line: Retained<AnyObject> = msg_send![class!(UIView), new];
    let colour: Retained<AnyObject> = msg_send![class!(UIColor), separatorColor];
    let _: () = msg_send![&*line, setBackgroundColor: &*colour];
    let _: () = msg_send![&*line, setTranslatesAutoresizingMaskIntoConstraints: false];
    let _: () = msg_send![&*content, addSubview: &*line];
    let traits: Retained<AnyObject> = msg_send![root, traitCollection];
    let scale: f64 = msg_send![&*traits, displayScale];
    tie(&line, LEADING, EQUAL, Some(&content), LEADING, 0.0);
    tie(&line, TRAILING, EQUAL, Some(&content), TRAILING, 0.0);
    tie(&line, BOTTOM, EQUAL, Some(&content), BOTTOM, 0.0);
    tie(
        &line,
        HEIGHT_OF,
        EQUAL,
        None,
        NO_ATTRIBUTE,
        1.0 / scale.max(1.0),
    );

    bar
}
