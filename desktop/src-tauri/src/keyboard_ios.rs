//! The iPhone keyboard without the bar Safari puts above it (the up, down
//! and done buttons for moving between form fields). Commitarium's composer
//! has its own send button and a tap outside closes the keyboard, so the bar
//! only puts a gap between the message and the keyboard.
//!
//! WebKit has no setting for it: the bar is the `inputAccessoryView` of the
//! web view's content view, so that method is replaced with one that returns
//! none. This is what Capacitor's keyboard plugin does too.

use objc2::ffi::class_replaceMethod;
use objc2::runtime::{AnyClass, AnyObject, Imp, Sel};
use objc2::sel;

extern "C-unwind" fn no_accessory_view(_this: *mut AnyObject, _cmd: Sel) -> *mut AnyObject {
    std::ptr::null_mut()
}

/// Run once, before the first keyboard shows.
pub fn hide_form_bar() {
    let Some(class) = AnyClass::get(c"WKContentView") else {
        return;
    };
    // SAFETY: the replacement has the selector's signature (an object
    // returned, no arguments), which the type encoding "@@:" states.
    unsafe {
        let imp: Imp = std::mem::transmute(
            no_accessory_view as extern "C-unwind" fn(*mut AnyObject, Sel) -> *mut AnyObject,
        );
        class_replaceMethod(
            class as *const AnyClass as *mut AnyClass,
            sel!(inputAccessoryView),
            imp,
            c"@@:".as_ptr(),
        );
    }
}
