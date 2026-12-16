use std::ffi::c_void;
use std::ptr;

use super::{
    DisplayInfo, HidEventKind, HidInputEvent, MouseButton, PlatformError,
    MAX_PHYSICAL_IDLE_SECONDS,
};

type CGDirectDisplayID = u32;
type CGError = i32;
type CGEventRef = *mut c_void;
type CGEventSourceRef = *mut c_void;
type CGDisplayModeRef = *mut c_void;

#[cfg(target_pointer_width = "64")]
type CGFloat = f64;
#[cfg(target_pointer_width = "32")]
type CGFloat = f32;

#[repr(C)]
#[derive(Debug, Clone, Copy)]
struct CGPoint {
    x: CGFloat,
    y: CGFloat,
}

#[repr(C)]
#[derive(Debug, Clone, Copy)]
struct CGSize {
    width: CGFloat,
    height: CGFloat,
}

#[repr(C)]
#[derive(Debug, Clone, Copy)]
struct CGRect {
    origin: CGPoint,
    size: CGSize,
}

const K_CG_ERROR_SUCCESS: CGError = 0;
const K_CG_EVENT_SOURCE_STATE_COMBINED_SESSION_STATE: i32 = 0;
const K_CG_ANY_INPUT_EVENT_TYPE: u32 = u32::MAX;
const K_CG_HID_EVENT_TAP: u32 = 0;

const K_CG_MOUSE_BUTTON_LEFT: u32 = 0;
const K_CG_MOUSE_BUTTON_RIGHT: u32 = 1;
const K_CG_MOUSE_BUTTON_CENTER: u32 = 2;

const K_CG_EVENT_LEFT_MOUSE_DOWN: u32 = 1;
const K_CG_EVENT_LEFT_MOUSE_UP: u32 = 2;
const K_CG_EVENT_RIGHT_MOUSE_DOWN: u32 = 3;
const K_CG_EVENT_RIGHT_MOUSE_UP: u32 = 4;
const K_CG_EVENT_MOUSE_MOVED: u32 = 5;
const K_CG_EVENT_LEFT_MOUSE_DRAGGED: u32 = 6;
const K_CG_EVENT_RIGHT_MOUSE_DRAGGED: u32 = 7;
const K_CG_EVENT_OTHER_MOUSE_DOWN: u32 = 25;
const K_CG_EVENT_OTHER_MOUSE_UP: u32 = 26;
const K_CG_EVENT_OTHER_MOUSE_DRAGGED: u32 = 27;

const K_CG_MOUSE_EVENT_CLICK_STATE: u32 = 1;

#[link(name = "CoreGraphics", kind = "framework")]
extern "C" {
    fn CGGetActiveDisplayList(
        max_displays: u32,
        active_displays: *mut CGDirectDisplayID,
        display_count: *mut u32,
    ) -> CGError;
    fn CGMainDisplayID() -> CGDirectDisplayID;
    fn CGDisplayBounds(display: CGDirectDisplayID) -> CGRect;
    fn CGDisplayPixelsWide(display: CGDirectDisplayID) -> usize;
    fn CGDisplayPixelsHigh(display: CGDirectDisplayID) -> usize;
    fn CGDisplayCopyDisplayMode(display: CGDirectDisplayID) -> CGDisplayModeRef;
    fn CGDisplayModeGetPixelWidth(mode: CGDisplayModeRef) -> usize;
    fn CGDisplayModeGetPixelHeight(mode: CGDisplayModeRef) -> usize;
    fn CGDisplayModeRelease(mode: CGDisplayModeRef);
    fn CGDisplayIsAsleep(display: CGDirectDisplayID) -> u32;

    fn CGEventSourceSecondsSinceLastEventType(state_id: i32, event_type: u32) -> f64;

    fn CGEventCreateMouseEvent(
        source: CGEventSourceRef,
        mouse_type: u32,
        mouse_cursor_position: CGPoint,
        mouse_button: u32,
    ) -> CGEventRef;
    fn CGEventCreateKeyboardEvent(
        source: CGEventSourceRef,
        virtual_key: u16,
        key_down: bool,
    ) -> CGEventRef;
    fn CGEventSetFlags(event: CGEventRef, flags: u64);
    fn CGEventSetIntegerValueField(event: CGEventRef, field: u32, value: i64);
    fn CGEventPost(tap: u32, event: CGEventRef);
}

#[link(name = "CoreFoundation", kind = "framework")]
extern "C" {
    fn CFRelease(cf: *const c_void);
}

pub fn platform_name() -> &'static str {
    "macos"
}

pub fn list_displays() -> Result<Vec<DisplayInfo>, PlatformError> {
    let mut count: u32 = 0;
    let err = unsafe { CGGetActiveDisplayList(0, ptr::null_mut(), &mut count) };
    if err != K_CG_ERROR_SUCCESS {
        return Err(PlatformError::SystemError(format!(
            "CGGetActiveDisplayList(count) failed with CGError={err}"
        )));
    }
    if count == 0 {
        return Ok(Vec::new());
    }

    let mut ids = vec![0u32; count as usize];
    let mut actual_count: u32 = 0;
    let err = unsafe { CGGetActiveDisplayList(count, ids.as_mut_ptr(), &mut actual_count) };
    if err != K_CG_ERROR_SUCCESS {
        return Err(PlatformError::SystemError(format!(
            "CGGetActiveDisplayList(list) failed with CGError={err}"
        )));
    }
    ids.truncate(actual_count as usize);

    let main_id = unsafe { CGMainDisplayID() };
    let mut out = Vec::with_capacity(ids.len());

    for id in ids {
        if id == 0 {
            continue;
        }
        let bounds = unsafe { CGDisplayBounds(id) };
        let mut pw = unsafe { CGDisplayPixelsWide(id) };
        let mut ph = unsafe { CGDisplayPixelsHigh(id) };
        let mode = unsafe { CGDisplayCopyDisplayMode(id) };
        if !mode.is_null() {
            let mpw = unsafe { CGDisplayModeGetPixelWidth(mode) };
            let mph = unsafe { CGDisplayModeGetPixelHeight(mode) };
            if mpw > 0 && mph > 0 {
                pw = mpw;
                ph = mph;
            }
            unsafe { CGDisplayModeRelease(mode) };
        }
        let is_asleep = unsafe { CGDisplayIsAsleep(id) != 0 };
        let logical_x = bounds.origin.x as f64;
        let logical_y = bounds.origin.y as f64;
        let logical_width = bounds.size.width as f64;
        let logical_height = bounds.size.height as f64;
        if pw == 0
            || ph == 0
            || !logical_x.is_finite()
            || !logical_y.is_finite()
            || !logical_width.is_finite()
            || !logical_height.is_finite()
            || logical_width <= 0.0
            || logical_height <= 0.0
        {
            continue;
        }
        out.push(DisplayInfo {
            id,
            is_main: id == main_id,
            is_asleep,
            pixel_width: pw.min(u32::MAX as usize) as u32,
            pixel_height: ph.min(u32::MAX as usize) as u32,
            logical_x,
            logical_y,
            logical_width,
            logical_height,
        });
    }

    Ok(out)
}

pub fn idle_seconds() -> Result<f64, PlatformError> {
    let secs = unsafe {
        CGEventSourceSecondsSinceLastEventType(
            K_CG_EVENT_SOURCE_STATE_COMBINED_SESSION_STATE,
            K_CG_ANY_INPUT_EVENT_TYPE,
        )
    };
    if !secs.is_finite() || secs < 0.0 {
        return Err(PlatformError::SystemError(format!(
            "CGEventSourceSecondsSinceLastEventType returned invalid value: {secs}"
        )));
    }
    Ok(secs.min(MAX_PHYSICAL_IDLE_SECONDS))
}

fn cg_mouse_button(btn: MouseButton) -> u32 {
    match btn {
        MouseButton::Left => K_CG_MOUSE_BUTTON_LEFT,
        MouseButton::Right => K_CG_MOUSE_BUTTON_RIGHT,
        MouseButton::Middle => K_CG_MOUSE_BUTTON_CENTER,
    }
}

fn cg_mouse_event_type(kind: HidEventKind, btn: MouseButton) -> Result<u32, PlatformError> {
    match (kind, btn) {
        (HidEventKind::MouseMove, _) => Ok(K_CG_EVENT_MOUSE_MOVED),
        (HidEventKind::MouseDown, MouseButton::Left) => Ok(K_CG_EVENT_LEFT_MOUSE_DOWN),
        (HidEventKind::MouseDown, MouseButton::Right) => Ok(K_CG_EVENT_RIGHT_MOUSE_DOWN),
        (HidEventKind::MouseDown, MouseButton::Middle) => Ok(K_CG_EVENT_OTHER_MOUSE_DOWN),
        (HidEventKind::MouseUp, MouseButton::Left) => Ok(K_CG_EVENT_LEFT_MOUSE_UP),
        (HidEventKind::MouseUp, MouseButton::Right) => Ok(K_CG_EVENT_RIGHT_MOUSE_UP),
        (HidEventKind::MouseUp, MouseButton::Middle) => Ok(K_CG_EVENT_OTHER_MOUSE_UP),
        (HidEventKind::MouseDrag, MouseButton::Left) => Ok(K_CG_EVENT_LEFT_MOUSE_DRAGGED),
        (HidEventKind::MouseDrag, MouseButton::Right) => Ok(K_CG_EVENT_RIGHT_MOUSE_DRAGGED),
        (HidEventKind::MouseDrag, MouseButton::Middle) => Ok(K_CG_EVENT_OTHER_MOUSE_DRAGGED),
        _ => Err(PlatformError::InvalidInput(format!(
            "not a direct mouse event kind: {kind:?}"
        ))),
    }
}

fn post_mouse_event(
    event_type: u32,
    x: f64,
    y: f64,
    btn: MouseButton,
    click_count: u32,
    flags: u64,
) -> Result<(), PlatformError> {
    let pt = CGPoint {
        x: x as CGFloat,
        y: y as CGFloat,
    };
    let ev = unsafe { CGEventCreateMouseEvent(ptr::null_mut(), event_type, pt, cg_mouse_button(btn)) };
    if ev.is_null() {
        return Err(PlatformError::SystemError(
            "CGEventCreateMouseEvent returned null".into(),
        ));
    }
    unsafe {
        if flags != 0 {
            CGEventSetFlags(ev, flags);
        }
        if click_count > 0 {
            CGEventSetIntegerValueField(ev, K_CG_MOUSE_EVENT_CLICK_STATE, click_count as i64);
        }
        CGEventPost(K_CG_HID_EVENT_TAP, ev);
        CFRelease(ev as *const c_void);
    }
    Ok(())
}

fn post_key_event(key_code: u16, key_down: bool, flags: u64) -> Result<(), PlatformError> {
    let ev = unsafe { CGEventCreateKeyboardEvent(ptr::null_mut(), key_code, key_down) };
    if ev.is_null() {
        return Err(PlatformError::SystemError(
            "CGEventCreateKeyboardEvent returned null".into(),
        ));
    }
    unsafe {
        if flags != 0 {
            CGEventSetFlags(ev, flags);
        }
        CGEventPost(K_CG_HID_EVENT_TAP, ev);
        CFRelease(ev as *const c_void);
    }
    Ok(())
}

pub fn inject_hid_live(ev: &HidInputEvent) -> Result<(), PlatformError> {
    match ev.kind {
        HidEventKind::MouseMove
        | HidEventKind::MouseDown
        | HidEventKind::MouseUp
        | HidEventKind::MouseDrag => {
            let x = ev.x.unwrap_or(0.0);
            let y = ev.y.unwrap_or(0.0);
            let event_type = cg_mouse_event_type(ev.kind, ev.button)?;
            let clicks = match ev.kind {
                HidEventKind::MouseDown | HidEventKind::MouseUp => ev.click_count.max(1),
                _ => 0,
            };
            post_mouse_event(event_type, x, y, ev.button, clicks, ev.flags)
        }
        HidEventKind::MouseClick => {
            let x = ev.x.unwrap_or(0.0);
            let y = ev.y.unwrap_or(0.0);
            let clicks = ev.click_count.max(1);
            let down_type = cg_mouse_event_type(HidEventKind::MouseDown, ev.button)?;
            let up_type = cg_mouse_event_type(HidEventKind::MouseUp, ev.button)?;
            for i in 1..=clicks {
                post_mouse_event(down_type, x, y, ev.button, i, ev.flags)?;
                post_mouse_event(up_type, x, y, ev.button, i, ev.flags)?;
            }
            Ok(())
        }
        HidEventKind::KeyDown => post_key_event(ev.key_code.unwrap_or(0), true, ev.flags),
        HidEventKind::KeyUp => post_key_event(ev.key_code.unwrap_or(0), false, ev.flags),
        HidEventKind::KeyPress => {
            let kc = ev.key_code.unwrap_or(0);
            post_key_event(kc, true, ev.flags)?;
            post_key_event(kc, false, ev.flags)
        }
    }
}
