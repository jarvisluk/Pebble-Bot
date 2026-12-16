use std::ffi::c_void;
use std::ptr;
use std::sync::{Mutex, OnceLock};

use super::{
    resolve_mouse_coords, split_utf16_chunks, DesktopError, DisplayInfo, HidEventKind,
    HidInputEvent, MouseButton, PlatformError, KEYCODE_RETURN, KEYCODE_TAB,
    MAX_PHYSICAL_IDLE_SECONDS, MOD_FLAG_COMMAND, MOD_FLAG_CONTROL, MOD_FLAG_OPTION,
    MOD_FLAG_SHIFT, UNICODE_CHUNK_MAX_UNITS,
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
const K_CG_EVENT_SOURCE_STATE_HID_SYSTEM_STATE: i32 = 1;
const K_CG_ANY_INPUT_EVENT_TYPE: u32 = u32::MAX;
const K_CG_HID_EVENT_TAP: u32 = 0;
const K_CG_SCROLL_EVENT_UNIT_PIXEL: u32 = 0;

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
const K_CG_EVENT_FLAGS_CHANGED: u32 = 12;
const K_CG_EVENT_OTHER_MOUSE_DOWN: u32 = 25;
const K_CG_EVENT_OTHER_MOUSE_UP: u32 = 26;
const K_CG_EVENT_OTHER_MOUSE_DRAGGED: u32 = 27;

const K_CG_MOUSE_EVENT_CLICK_STATE: u32 = 1;

#[link(name = "ApplicationServices", kind = "framework")]
extern "C" {
    fn AXIsProcessTrusted() -> bool;
}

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

    fn CGEventSourceCreate(state_id: i32) -> CGEventSourceRef;
    fn CGEventSourceSecondsSinceLastEventType(state_id: i32, event_type: u32) -> f64;

    fn CGEventCreateMouseEvent(
        source: CGEventSourceRef,
        mouse_type: u32,
        mouse_cursor_position: CGPoint,
        mouse_button: u32,
    ) -> CGEventRef;
    fn CGEventCreateScrollWheelEvent2(
        source: CGEventSourceRef,
        units: u32,
        wheel_count: u32,
        wheel1: i32,
        wheel2: i32,
        wheel3: i32,
    ) -> CGEventRef;
    fn CGEventCreateKeyboardEvent(
        source: CGEventSourceRef,
        virtual_key: u16,
        key_down: bool,
    ) -> CGEventRef;
    fn CGEventKeyboardSetUnicodeString(
        event: CGEventRef,
        string_length: usize,
        unicode_string: *const u16,
    );
    fn CGEventSetType(event: CGEventRef, event_type: u32);
    fn CGEventSetFlags(event: CGEventRef, flags: u64);
    fn CGEventSetIntegerValueField(event: CGEventRef, field: u32, value: i64);
    fn CGEventPost(tap: u32, event: CGEventRef);
}

#[link(name = "CoreFoundation", kind = "framework")]
extern "C" {
    fn CFRelease(cf: *const c_void);
}

#[derive(Debug, Default)]
struct MacInputState {
    held_buttons: u8,
    held_flags: u64,
}

impl MacInputState {
    fn button_bit(btn: MouseButton) -> u8 {
        match btn {
            MouseButton::Left => 1 << 0,
            MouseButton::Right => 1 << 1,
            MouseButton::Middle => 1 << 2,
        }
    }

    fn on_mouse_down(&mut self, btn: MouseButton) {
        self.held_buttons |= Self::button_bit(btn);
    }

    fn on_mouse_up(&mut self, btn: MouseButton) {
        self.held_buttons &= !Self::button_bit(btn);
    }

    fn active_drag_button(&self) -> Option<MouseButton> {
        if self.held_buttons & (1 << 0) != 0 {
            Some(MouseButton::Left)
        } else if self.held_buttons & (1 << 1) != 0 {
            Some(MouseButton::Right)
        } else if self.held_buttons & (1 << 2) != 0 {
            Some(MouseButton::Middle)
        } else {
            None
        }
    }

    fn modifier_flag_for_keycode(kc: u16) -> Option<u64> {
        match kc {
            0x38 | 0x3C => Some(MOD_FLAG_SHIFT),
            0x3B | 0x3E => Some(MOD_FLAG_CONTROL),
            0x3A | 0x3D => Some(MOD_FLAG_OPTION),
            0x37 | 0x36 => Some(MOD_FLAG_COMMAND),
            _ => None,
        }
    }

    fn on_key_modifier(&mut self, kc: u16, down: bool) -> Option<u64> {
        let bit = Self::modifier_flag_for_keycode(kc)?;
        if down {
            self.held_flags |= bit;
        } else {
            self.held_flags &= !bit;
        }
        Some(self.held_flags)
    }

    fn on_flags_changed(&mut self, flags: u64) -> u64 {
        self.held_flags = flags;
        self.held_flags
    }
}

fn input_state() -> &'static Mutex<MacInputState> {
    static STATE: OnceLock<Mutex<MacInputState>> = OnceLock::new();
    STATE.get_or_init(|| Mutex::new(MacInputState::default()))
}

pub fn platform_name() -> &'static str {
    "macos"
}

pub fn is_accessibility_trusted() -> bool {
    unsafe { AXIsProcessTrusted() }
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
    let src = unsafe { CGEventSourceCreate(K_CG_EVENT_SOURCE_STATE_HID_SYSTEM_STATE) };
    let ev = unsafe { CGEventCreateMouseEvent(src, event_type, pt, cg_mouse_button(btn)) };
    if ev.is_null() {
        if !src.is_null() {
            unsafe { CFRelease(src as *const c_void) };
        }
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
        if !src.is_null() {
            CFRelease(src as *const c_void);
        }
    }
    Ok(())
}

fn post_scroll_event(dx: i32, dy: i32, flags: u64) -> Result<(), PlatformError> {
    if dx == 0 && dy == 0 {
        return Ok(());
    }
    let src = unsafe { CGEventSourceCreate(K_CG_EVENT_SOURCE_STATE_HID_SYSTEM_STATE) };
    let ev = unsafe {
        CGEventCreateScrollWheelEvent2(src, K_CG_SCROLL_EVENT_UNIT_PIXEL, 2, dy, dx, 0)
    };
    if ev.is_null() {
        if !src.is_null() {
            unsafe { CFRelease(src as *const c_void) };
        }
        return Err(PlatformError::SystemError(
            "CGEventCreateScrollWheelEvent2 returned null".into(),
        ));
    }
    unsafe {
        if flags != 0 {
            CGEventSetFlags(ev, flags);
        }
        CGEventPost(K_CG_HID_EVENT_TAP, ev);
        CFRelease(ev as *const c_void);
        if !src.is_null() {
            CFRelease(src as *const c_void);
        }
    }
    Ok(())
}

fn post_key_event(key_code: u16, key_down: bool, flags: u64) -> Result<(), PlatformError> {
    let src = unsafe { CGEventSourceCreate(K_CG_EVENT_SOURCE_STATE_HID_SYSTEM_STATE) };
    let ev = unsafe { CGEventCreateKeyboardEvent(src, key_code, key_down) };
    if ev.is_null() {
        if !src.is_null() {
            unsafe { CFRelease(src as *const c_void) };
        }
        return Err(PlatformError::SystemError(
            "CGEventCreateKeyboardEvent returned null".into(),
        ));
    }
    unsafe {
        CGEventSetFlags(ev, flags);
        CGEventPost(K_CG_HID_EVENT_TAP, ev);
        CFRelease(ev as *const c_void);
        if !src.is_null() {
            CFRelease(src as *const c_void);
        }
    }
    Ok(())
}

fn post_flags_changed_event(key_code: u16, flags: u64) -> Result<(), PlatformError> {
    let src = unsafe { CGEventSourceCreate(K_CG_EVENT_SOURCE_STATE_HID_SYSTEM_STATE) };
    let ev = unsafe { CGEventCreateKeyboardEvent(src, key_code, true) };
    if ev.is_null() {
        if !src.is_null() {
            unsafe { CFRelease(src as *const c_void) };
        }
        return Err(PlatformError::SystemError(
            "CGEventCreateKeyboardEvent(flags_changed) returned null".into(),
        ));
    }
    unsafe {
        CGEventSetType(ev, K_CG_EVENT_FLAGS_CHANGED);
        CGEventSetFlags(ev, flags);
        CGEventPost(K_CG_HID_EVENT_TAP, ev);
        CFRelease(ev as *const c_void);
        if !src.is_null() {
            CFRelease(src as *const c_void);
        }
    }
    Ok(())
}

fn post_unicode_units(units: &[u16]) -> Result<(), PlatformError> {
    if units.is_empty() {
        return Ok(());
    }
    let src = unsafe { CGEventSourceCreate(K_CG_EVENT_SOURCE_STATE_HID_SYSTEM_STATE) };
    let down = unsafe { CGEventCreateKeyboardEvent(src, 0, true) };
    let up = unsafe { CGEventCreateKeyboardEvent(src, 0, false) };
    if down.is_null() || up.is_null() {
        unsafe {
            if !down.is_null() {
                CFRelease(down as *const c_void);
            }
            if !up.is_null() {
                CFRelease(up as *const c_void);
            }
            if !src.is_null() {
                CFRelease(src as *const c_void);
            }
        }
        return Err(PlatformError::SystemError(
            "CGEventCreateKeyboardEvent(unicode) returned null".into(),
        ));
    }
    unsafe {
        CGEventSetFlags(down, 0);
        CGEventSetFlags(up, 0);
        CGEventKeyboardSetUnicodeString(down, units.len(), units.as_ptr());
        CGEventKeyboardSetUnicodeString(up, units.len(), units.as_ptr());
        CGEventPost(K_CG_HID_EVENT_TAP, down);
        CGEventPost(K_CG_HID_EVENT_TAP, up);
        CFRelease(down as *const c_void);
        CFRelease(up as *const c_void);
        if !src.is_null() {
            CFRelease(src as *const c_void);
        }
    }
    Ok(())
}

fn post_text_utf8(text: &str) -> Result<(), PlatformError> {
    if text.is_empty() {
        return Ok(());
    }
    let mut seg = String::new();
    let flush_seg = |seg: &mut String| -> Result<(), PlatformError> {
        if seg.is_empty() {
            return Ok(());
        }
        for chunk in split_utf16_chunks(seg, UNICODE_CHUNK_MAX_UNITS) {
            post_unicode_units(&chunk)?;
        }
        seg.clear();
        Ok(())
    };

    let chars: Vec<char> = text.chars().collect();
    let mut i = 0usize;
    while i < chars.len() {
        match chars[i] {
            '\r' => {
                flush_seg(&mut seg)?;
                if i + 1 < chars.len() && chars[i + 1] == '\n' {
                    i += 1;
                }
                post_key_event(KEYCODE_RETURN, true, 0)?;
                post_key_event(KEYCODE_RETURN, false, 0)?;
            }
            '\n' => {
                flush_seg(&mut seg)?;
                post_key_event(KEYCODE_RETURN, true, 0)?;
                post_key_event(KEYCODE_RETURN, false, 0)?;
            }
            '\t' => {
                flush_seg(&mut seg)?;
                post_key_event(KEYCODE_TAB, true, 0)?;
                post_key_event(KEYCODE_TAB, false, 0)?;
            }
            ch => seg.push(ch),
        }
        i += 1;
    }
    flush_seg(&mut seg)
}

fn require_accessibility_trust(trusted: bool) -> Result<(), DesktopError> {
    if !trusted {
        return Err(DesktopError::PermissionDenied(
            "macOS Accessibility permission is required for HID injection (AXIsProcessTrusted=false)"
                .into(),
        ));
    }
    Ok(())
}

pub fn inject_hid_live(ev: &HidInputEvent) -> Result<(), PlatformError> {
    require_accessibility_trust(is_accessibility_trusted())?;

    match ev.kind {
        HidEventKind::MouseMove => {
            let (x, y) = resolve_mouse_coords(ev)?;
            let (drag_btn, combined_flags) = {
                let st = input_state().lock().unwrap();
                (st.active_drag_button(), st.held_flags | ev.flags)
            };
            if let Some(btn) = drag_btn {
                let event_type = cg_mouse_event_type(HidEventKind::MouseDrag, btn)?;
                post_mouse_event(event_type, x, y, btn, 0, combined_flags)
            } else {
                post_mouse_event(
                    K_CG_EVENT_MOUSE_MOVED,
                    x,
                    y,
                    MouseButton::Left,
                    0,
                    combined_flags,
                )
            }
        }
        HidEventKind::MouseDown => {
            let (x, y) = resolve_mouse_coords(ev)?;
            let combined_flags = {
                let mut st = input_state().lock().unwrap();
                st.on_mouse_down(ev.button);
                st.held_flags | ev.flags
            };
            let event_type = cg_mouse_event_type(HidEventKind::MouseDown, ev.button)?;
            let clicks = ev.click_count.max(1);
            post_mouse_event(event_type, x, y, ev.button, clicks, combined_flags)
        }
        HidEventKind::MouseUp => {
            let (x, y) = resolve_mouse_coords(ev)?;
            let combined_flags = {
                let mut st = input_state().lock().unwrap();
                st.on_mouse_up(ev.button);
                st.held_flags | ev.flags
            };
            let event_type = cg_mouse_event_type(HidEventKind::MouseUp, ev.button)?;
            let clicks = ev.click_count.max(1);
            post_mouse_event(event_type, x, y, ev.button, clicks, combined_flags)
        }
        HidEventKind::MouseDrag => {
            let (x, y) = resolve_mouse_coords(ev)?;
            let combined_flags = {
                let st = input_state().lock().unwrap();
                st.held_flags | ev.flags
            };
            let event_type = cg_mouse_event_type(HidEventKind::MouseDrag, ev.button)?;
            post_mouse_event(event_type, x, y, ev.button, 0, combined_flags)
        }
        HidEventKind::MouseClick => {
            let (x, y) = resolve_mouse_coords(ev)?;
            let combined_flags = {
                let st = input_state().lock().unwrap();
                st.held_flags | ev.flags
            };
            let clicks = ev.click_count.max(1);
            let down_type = cg_mouse_event_type(HidEventKind::MouseDown, ev.button)?;
            let up_type = cg_mouse_event_type(HidEventKind::MouseUp, ev.button)?;
            for i in 1..=clicks {
                post_mouse_event(down_type, x, y, ev.button, i, combined_flags)?;
                post_mouse_event(up_type, x, y, ev.button, i, combined_flags)?;
            }
            Ok(())
        }
        HidEventKind::Scroll => {
            let combined_flags = {
                let st = input_state().lock().unwrap();
                st.held_flags | ev.flags
            };
            if ev.nx.is_some() && ev.ny.is_some() && ev.bounds.is_some()
                || (ev.x.is_some() && ev.y.is_some())
            {
                if let Ok((x, y)) = resolve_mouse_coords(ev) {
                    let _ = post_mouse_event(
                        K_CG_EVENT_MOUSE_MOVED,
                        x,
                        y,
                        MouseButton::Left,
                        0,
                        combined_flags,
                    );
                }
            }
            post_scroll_event(ev.dx.unwrap_or(0), ev.dy.unwrap_or(0), combined_flags)
        }
        HidEventKind::FlagsChanged => {
            let kc = ev.key_code.unwrap_or(0);
            let flags = {
                let mut st = input_state().lock().unwrap();
                st.on_flags_changed(ev.flags)
            };
            post_flags_changed_event(kc, flags)
        }
        HidEventKind::KeyDown => {
            let kc = ev.key_code.unwrap_or(0);
            let mod_update = {
                let mut st = input_state().lock().unwrap();
                let updated = st.on_key_modifier(kc, true);
                (updated, st.held_flags | ev.flags)
            };
            if let Some(flags) = mod_update.0 {
                post_flags_changed_event(kc, flags | ev.flags)
            } else {
                post_key_event(kc, true, mod_update.1)
            }
        }
        HidEventKind::KeyUp => {
            let kc = ev.key_code.unwrap_or(0);
            let mod_update = {
                let mut st = input_state().lock().unwrap();
                let updated = st.on_key_modifier(kc, false);
                (updated, st.held_flags | ev.flags)
            };
            if let Some(flags) = mod_update.0 {
                post_flags_changed_event(kc, flags)
            } else {
                post_key_event(kc, false, mod_update.1)
            }
        }
        HidEventKind::KeyPress => {
            let kc = ev.key_code.unwrap_or(0);
            let combined_flags = {
                let st = input_state().lock().unwrap();
                st.held_flags | ev.flags
            };
            post_key_event(kc, true, combined_flags)?;
            post_key_event(kc, false, combined_flags)
        }
        HidEventKind::TextUtf8 => {
            let text = ev.text.as_deref().unwrap_or("");
            post_text_utf8(text)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ax_trust_gate_returns_permission_denied_when_untrusted() {
        let err = require_accessibility_trust(false).unwrap_err();
        assert!(matches!(err, DesktopError::PermissionDenied(_)));
        assert!(require_accessibility_trust(true).is_ok());
    }

    #[test]
    fn held_button_drag_and_modifier_state_tracking() {
        let mut st = MacInputState::default();
        assert_eq!(st.active_drag_button(), None);

        // Left button held promotes move to LeftMouseDragged
        st.on_mouse_down(MouseButton::Left);
        assert_eq!(st.active_drag_button(), Some(MouseButton::Left));
        assert_eq!(
            cg_mouse_event_type(HidEventKind::MouseDrag, st.active_drag_button().unwrap()).unwrap(),
            K_CG_EVENT_LEFT_MOUSE_DRAGGED
        );

        // Release left, hold right -> RightMouseDragged
        st.on_mouse_up(MouseButton::Left);
        assert_eq!(st.active_drag_button(), None);
        st.on_mouse_down(MouseButton::Right);
        assert_eq!(st.active_drag_button(), Some(MouseButton::Right));
        assert_eq!(
            cg_mouse_event_type(HidEventKind::MouseDrag, st.active_drag_button().unwrap()).unwrap(),
            K_CG_EVENT_RIGHT_MOUSE_DRAGGED
        );
        st.on_mouse_up(MouseButton::Right);
        assert_eq!(st.active_drag_button(), None);

        // Modifier flag tracking (Shift + Command)
        assert_eq!(st.on_key_modifier(0x38, true), Some(MOD_FLAG_SHIFT));
        assert_eq!(
            st.on_key_modifier(0x37, true),
            Some(MOD_FLAG_SHIFT | MOD_FLAG_COMMAND)
        );
        assert_eq!(st.on_key_modifier(0x38, false), Some(MOD_FLAG_COMMAND));
        assert_eq!(st.on_flags_changed(0), 0);
    }
}
