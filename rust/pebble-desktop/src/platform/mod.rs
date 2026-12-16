use serde::{Deserialize, Serialize};
use std::fmt;

#[cfg(target_os = "macos")]
mod macos;
#[cfg(not(target_os = "macos"))]
mod stub;

#[cfg(target_os = "macos")]
use macos as imp;
#[cfg(not(target_os = "macos"))]
use stub as imp;

pub const MAX_PHYSICAL_IDLE_SECONDS: f64 = 365.0 * 24.0 * 3600.0;
pub const MAX_COORD_ABS: f64 = 32768.0;
pub const MAX_VIRTUAL_KEYCODE: u16 = 0x7F;

pub const MOD_FLAG_SHIFT: u64 = 1 << 17;
pub const MOD_FLAG_CONTROL: u64 = 1 << 18;
pub const MOD_FLAG_OPTION: u64 = 1 << 19;
pub const MOD_FLAG_COMMAND: u64 = 1 << 20;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct DisplayInfo {
    pub id: u32,
    pub is_main: bool,
    pub is_asleep: bool,
    pub pixel_width: u32,
    pub pixel_height: u32,
    pub logical_x: f64,
    pub logical_y: f64,
    pub logical_width: f64,
    pub logical_height: f64,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum MouseButton {
    Left,
    Right,
    Middle,
}

impl Default for MouseButton {
    fn default() -> Self {
        Self::Left
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum HidEventKind {
    MouseMove,
    MouseDown,
    MouseUp,
    MouseDrag,
    MouseClick,
    KeyDown,
    KeyUp,
    KeyPress,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct HidInputEvent {
    pub kind: HidEventKind,
    #[serde(default)]
    pub x: Option<f64>,
    #[serde(default)]
    pub y: Option<f64>,
    #[serde(default)]
    pub button: MouseButton,
    #[serde(default)]
    pub click_count: u32,
    #[serde(default)]
    pub key_code: Option<u16>,
    #[serde(default)]
    pub flags: u64,
    #[serde(default)]
    pub dry_run: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct HidInjectResult {
    pub injected: bool,
    pub dry_run: bool,
    pub validated: bool,
    pub kind: HidEventKind,
    pub platform: String,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum PlatformError {
    InvalidInput(String),
    SystemError(String),
    Unsupported(String),
}

impl fmt::Display for PlatformError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            PlatformError::InvalidInput(msg) => write!(f, "invalid input: {msg}"),
            PlatformError::SystemError(msg) => write!(f, "system error: {msg}"),
            PlatformError::Unsupported(msg) => write!(f, "unsupported platform: {msg}"),
        }
    }
}

impl std::error::Error for PlatformError {}

pub fn platform_name() -> &'static str {
    imp::platform_name()
}

pub fn list_displays() -> Result<Vec<DisplayInfo>, PlatformError> {
    imp::list_displays()
}

pub fn idle_seconds() -> Result<f64, PlatformError> {
    imp::idle_seconds()
}

pub fn validate_hid_event(ev: &HidInputEvent) -> Result<(), PlatformError> {
    match ev.kind {
        HidEventKind::MouseMove
        | HidEventKind::MouseDown
        | HidEventKind::MouseUp
        | HidEventKind::MouseDrag
        | HidEventKind::MouseClick => {
            let x = ev.x.ok_or_else(|| {
                PlatformError::InvalidInput("mouse event requires finite x coordinate".into())
            })?;
            let y = ev.y.ok_or_else(|| {
                PlatformError::InvalidInput("mouse event requires finite y coordinate".into())
            })?;
            if !x.is_finite() || !y.is_finite() {
                return Err(PlatformError::InvalidInput(
                    "mouse coordinates must be finite".into(),
                ));
            }
            if x.abs() > MAX_COORD_ABS || y.abs() > MAX_COORD_ABS {
                return Err(PlatformError::InvalidInput(format!(
                    "mouse coordinates ({x}, {y}) exceed safe bounds [-{MAX_COORD_ABS}, {MAX_COORD_ABS}]"
                )));
            }
            if ev.click_count > 10 {
                return Err(PlatformError::InvalidInput(format!(
                    "click_count {} exceeds safe limit 10",
                    ev.click_count
                )));
            }
            Ok(())
        }
        HidEventKind::KeyDown | HidEventKind::KeyUp | HidEventKind::KeyPress => {
            let kc = ev.key_code.ok_or_else(|| {
                PlatformError::InvalidInput("keyboard event requires key_code".into())
            })?;
            if kc > MAX_VIRTUAL_KEYCODE {
                return Err(PlatformError::InvalidInput(format!(
                    "key_code 0x{kc:x} exceeds valid macOS virtual keycode range 0x00..=0x{MAX_VIRTUAL_KEYCODE:x}"
                )));
            }
            Ok(())
        }
    }
}

pub fn inject_hid(ev: &HidInputEvent) -> Result<HidInjectResult, PlatformError> {
    validate_hid_event(ev)?;
    if ev.dry_run {
        return Ok(HidInjectResult {
            injected: false,
            dry_run: true,
            validated: true,
            kind: ev.kind,
            platform: platform_name().to_string(),
        });
    }
    imp::inject_hid_live(ev)?;
    Ok(HidInjectResult {
        injected: true,
        dry_run: false,
        validated: true,
        kind: ev.kind,
        platform: platform_name().to_string(),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn validate_hid_rejects_out_of_bounds_mouse() {
        let ev = HidInputEvent {
            kind: HidEventKind::MouseMove,
            x: Some(99999.0),
            y: Some(10.0),
            button: MouseButton::Left,
            click_count: 0,
            key_code: None,
            flags: 0,
            dry_run: true,
        };
        assert!(matches!(
            inject_hid(&ev),
            Err(PlatformError::InvalidInput(_))
        ));
    }

    #[test]
    fn validate_hid_rejects_nan_and_bad_keycode() {
        let nan_ev = HidInputEvent {
            kind: HidEventKind::MouseClick,
            x: Some(f64::NAN),
            y: Some(0.0),
            button: MouseButton::Left,
            click_count: 1,
            key_code: None,
            flags: 0,
            dry_run: true,
        };
        assert!(matches!(
            inject_hid(&nan_ev),
            Err(PlatformError::InvalidInput(_))
        ));

        let bad_key = HidInputEvent {
            kind: HidEventKind::KeyPress,
            x: None,
            y: None,
            button: MouseButton::Left,
            click_count: 0,
            key_code: Some(0x200),
            flags: 0,
            dry_run: true,
        };
        assert!(matches!(
            inject_hid(&bad_key),
            Err(PlatformError::InvalidInput(_))
        ));
    }

    #[test]
    fn dry_run_mouse_and_key_succeed() {
        let mouse_ev = HidInputEvent {
            kind: HidEventKind::MouseMove,
            x: Some(100.0),
            y: Some(200.0),
            button: MouseButton::Left,
            click_count: 0,
            key_code: None,
            flags: 0,
            dry_run: true,
        };
        let res = inject_hid(&mouse_ev).expect("dry-run mouse should succeed");
        assert!(res.dry_run && res.validated && !res.injected);

        let key_ev = HidInputEvent {
            kind: HidEventKind::KeyPress,
            x: None,
            y: None,
            button: MouseButton::Left,
            click_count: 0,
            key_code: Some(0x24), // Return
            flags: MOD_FLAG_COMMAND,
            dry_run: true,
        };
        let res = inject_hid(&key_ev).expect("dry-run key should succeed");
        assert!(res.dry_run && res.validated && !res.injected);
    }

    #[test]
    fn native_display_and_idle_queries() {
        let displays = list_displays().expect("list_displays should succeed");
        #[cfg(target_os = "macos")]
        {
            for d in &displays {
                assert!(d.id != 0);
                assert!(d.pixel_width > 0 && d.pixel_height > 0);
                assert!(d.logical_width > 0.0 && d.logical_height > 0.0);
            }
        }
        let idle = idle_seconds().expect("idle_seconds should succeed");
        assert!(idle.is_finite() && idle >= 0.0 && idle <= MAX_PHYSICAL_IDLE_SECONDS);
    }
}
