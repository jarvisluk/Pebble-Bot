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
pub const MAX_TEXT_UTF8_BYTES: usize = 64 * 1024;
pub const UNICODE_CHUNK_MAX_UNITS: usize = 20;

pub const MOD_FLAG_SHIFT: u64 = 1 << 17;
pub const MOD_FLAG_CONTROL: u64 = 1 << 18;
pub const MOD_FLAG_OPTION: u64 = 1 << 19;
pub const MOD_FLAG_COMMAND: u64 = 1 << 20;

pub const KEYCODE_RETURN: u16 = 0x24;
pub const KEYCODE_TAB: u16 = 0x30;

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

#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
pub struct DisplayBounds {
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
}

impl DisplayBounds {
    /// Maps normalized `(nx, ny)` in `[0.0, 1.0]` to logical `(x, y)` coordinates,
    /// clamping out-of-range normalized inputs and supporting negative multi-monitor origins.
    pub fn map_normalized(&self, nx: f64, ny: f64) -> Result<(f64, f64), PlatformError> {
        if !self.x.is_finite()
            || !self.y.is_finite()
            || !self.width.is_finite()
            || !self.height.is_finite()
            || self.width <= 0.0
            || self.height <= 0.0
        {
            return Err(PlatformError::InvalidInput(
                "display bounds must have finite origin and positive width/height".into(),
            ));
        }
        if !nx.is_finite() || !ny.is_finite() {
            return Err(PlatformError::InvalidInput(
                "normalized coordinates must be finite".into(),
            ));
        }
        let cx = nx.clamp(0.0, 1.0);
        let cy = ny.clamp(0.0, 1.0);
        let lx = self.x + cx * self.width;
        let ly = self.y + cy * self.height;
        if lx.abs() > MAX_COORD_ABS || ly.abs() > MAX_COORD_ABS {
            return Err(PlatformError::InvalidInput(format!(
                "mapped coordinates ({lx}, {ly}) exceed safe bounds [-{MAX_COORD_ABS}, {MAX_COORD_ABS}]"
            )));
        }
        Ok((lx, ly))
    }
}

impl From<&DisplayInfo> for DisplayBounds {
    fn from(info: &DisplayInfo) -> Self {
        Self {
            x: info.logical_x,
            y: info.logical_y,
            width: info.logical_width,
            height: info.logical_height,
        }
    }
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
    Scroll,
    KeyDown,
    KeyUp,
    KeyPress,
    FlagsChanged,
    TextUtf8,
}

#[derive(Debug, Clone, PartialEq)]
pub enum HidEvent {
    Scroll { dx: i32, dy: i32 },
    TextUtf8 { text: String },
    FlagsChanged { key_code: u16, flags: u64 },
}

impl From<HidEvent> for HidInputEvent {
    fn from(ev: HidEvent) -> Self {
        match ev {
            HidEvent::Scroll { dx, dy } => HidInputEvent {
                kind: HidEventKind::Scroll,
                dx: Some(dx),
                dy: Some(dy),
                ..Default::default()
            },
            HidEvent::TextUtf8 { text } => HidInputEvent {
                kind: HidEventKind::TextUtf8,
                text: Some(text),
                ..Default::default()
            },
            HidEvent::FlagsChanged { key_code, flags } => HidInputEvent {
                kind: HidEventKind::FlagsChanged,
                key_code: Some(key_code),
                flags,
                ..Default::default()
            },
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct HidInputEvent {
    pub kind: HidEventKind,
    #[serde(default)]
    pub x: Option<f64>,
    #[serde(default)]
    pub y: Option<f64>,
    #[serde(default)]
    pub nx: Option<f64>,
    #[serde(default)]
    pub ny: Option<f64>,
    #[serde(default)]
    pub bounds: Option<DisplayBounds>,
    #[serde(default)]
    pub dx: Option<i32>,
    #[serde(default)]
    pub dy: Option<i32>,
    #[serde(default)]
    pub text: Option<String>,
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

impl Default for HidInputEvent {
    fn default() -> Self {
        Self {
            kind: HidEventKind::MouseMove,
            x: None,
            y: None,
            nx: None,
            ny: None,
            bounds: None,
            dx: None,
            dy: None,
            text: None,
            button: MouseButton::Left,
            click_count: 0,
            key_code: None,
            flags: 0,
            dry_run: false,
        }
    }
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
    PermissionDenied(String),
    SystemError(String),
    Unsupported(String),
}

pub type DesktopError = PlatformError;

impl fmt::Display for PlatformError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            PlatformError::InvalidInput(msg) => write!(f, "invalid input: {msg}"),
            PlatformError::PermissionDenied(msg) => write!(f, "permission denied: {msg}"),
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

pub fn is_accessibility_trusted() -> bool {
    imp::is_accessibility_trusted()
}

/// Splits a UTF-8 string into UTF-16 code unit chunks of at most `max_units` (default 20),
/// never splitting a UTF-16 surrogate pair across chunk boundaries.
pub fn split_utf16_chunks(text: &str, max_units: usize) -> Vec<Vec<u16>> {
    if text.is_empty() {
        return Vec::new();
    }
    let limit = if max_units == 0 {
        UNICODE_CHUNK_MAX_UNITS
    } else {
        max_units
    };
    let units: Vec<u16> = text.encode_utf16().collect();
    let mut chunks = Vec::new();
    let mut off = 0usize;
    while off < units.len() {
        let mut end = (off + limit).min(units.len());
        if end < units.len() && end > off + 1 {
            let last = units[end - 1];
            if (0xD800..=0xDBFF).contains(&last) {
                end -= 1;
            }
        }
        chunks.push(units[off..end].to_vec());
        off = end;
    }
    chunks
}

pub fn resolve_mouse_coords(ev: &HidInputEvent) -> Result<(f64, f64), PlatformError> {
    if let (Some(nx), Some(ny), Some(bounds)) = (ev.nx, ev.ny, ev.bounds) {
        return bounds.map_normalized(nx, ny);
    }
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
    Ok((x, y))
}

pub fn validate_hid_event(ev: &HidInputEvent) -> Result<(), PlatformError> {
    match ev.kind {
        HidEventKind::MouseMove
        | HidEventKind::MouseDown
        | HidEventKind::MouseUp
        | HidEventKind::MouseDrag
        | HidEventKind::MouseClick => {
            let _ = resolve_mouse_coords(ev)?;
            if ev.click_count > 10 {
                return Err(PlatformError::InvalidInput(format!(
                    "click_count {} exceeds safe limit 10",
                    ev.click_count
                )));
            }
            Ok(())
        }
        HidEventKind::Scroll => {
            if ev.dx.is_none() && ev.dy.is_none() {
                return Err(PlatformError::InvalidInput(
                    "scroll event requires dx or dy".into(),
                ));
            }
            if let (Some(nx), Some(ny), Some(bounds)) = (ev.nx, ev.ny, ev.bounds) {
                let _ = bounds.map_normalized(nx, ny)?;
            } else if let (Some(x), Some(y)) = (ev.x, ev.y) {
                if !x.is_finite()
                    || !y.is_finite()
                    || x.abs() > MAX_COORD_ABS
                    || y.abs() > MAX_COORD_ABS
                {
                    return Err(PlatformError::InvalidInput(
                        "scroll pointer coordinates out of safe bounds".into(),
                    ));
                }
            }
            Ok(())
        }
        HidEventKind::KeyDown
        | HidEventKind::KeyUp
        | HidEventKind::KeyPress
        | HidEventKind::FlagsChanged => {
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
        HidEventKind::TextUtf8 => {
            let text = ev.text.as_deref().ok_or_else(|| {
                PlatformError::InvalidInput("text_utf8 event requires text payload".into())
            })?;
            if text.len() > MAX_TEXT_UTF8_BYTES {
                return Err(PlatformError::InvalidInput(format!(
                    "text_utf8 length {} exceeds limit {MAX_TEXT_UTF8_BYTES}",
                    text.len()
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
    fn display_bounds_normalized_mapping_clamps_and_supports_negative_origins() {
        let left_monitor = DisplayBounds {
            x: -1920.0,
            y: -200.0,
            width: 1920.0,
            height: 1080.0,
        };
        let (x0, y0) = left_monitor.map_normalized(0.0, 0.0).unwrap();
        assert_eq!((x0, y0), (-1920.0, -200.0));

        let (xm, ym) = left_monitor.map_normalized(0.5, 0.5).unwrap();
        assert_eq!((xm, ym), (-960.0, 340.0));

        // Clamping beyond [0, 1]
        let (xc, yc) = left_monitor.map_normalized(-0.25, 1.75).unwrap();
        assert_eq!((xc, yc), (-1920.0, 880.0));

        assert!(matches!(
            left_monitor.map_normalized(f64::NAN, 0.5),
            Err(PlatformError::InvalidInput(_))
        ));
    }

    #[test]
    fn split_utf16_chunks_preserves_surrogate_pairs_within_20_units() {
        // 19 ASCII chars + 1 emoji (2 UTF-16 code units) => must NOT split the emoji at index 20!
        let text = format!("{}😀tail", "a".repeat(19));
        let chunks = split_utf16_chunks(&text, UNICODE_CHUNK_MAX_UNITS);
        assert_eq!(chunks.len(), 2);
        assert_eq!(chunks[0].len(), 19);
        assert_eq!(chunks[1].len(), 2 + 4); // emoji (2) + "tail" (4)
        let reconstructed: String = chunks
            .iter()
            .flat_map(|c| c.iter().copied())
            .collect::<Vec<u16>>()
            .pipe_utf16_decode();
        assert_eq!(reconstructed, text);
    }

    trait Utf16DecodeExt {
        fn pipe_utf16_decode(&self) -> String;
    }
    impl Utf16DecodeExt for Vec<u16> {
        fn pipe_utf16_decode(&self) -> String {
            String::from_utf16(self).expect("valid UTF-16 without split surrogates")
        }
    }

    #[test]
    fn validate_hid_rejects_out_of_bounds_mouse() {
        let ev = HidInputEvent {
            kind: HidEventKind::MouseMove,
            x: Some(99999.0),
            y: Some(10.0),
            dry_run: true,
            ..Default::default()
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
            click_count: 1,
            dry_run: true,
            ..Default::default()
        };
        assert!(matches!(
            inject_hid(&nan_ev),
            Err(PlatformError::InvalidInput(_))
        ));

        let bad_key = HidInputEvent {
            kind: HidEventKind::KeyPress,
            key_code: Some(0x200),
            dry_run: true,
            ..Default::default()
        };
        assert!(matches!(
            inject_hid(&bad_key),
            Err(PlatformError::InvalidInput(_))
        ));
    }

    #[test]
    fn dry_run_mouse_key_scroll_text_and_flags_succeed() {
        let mouse_ev = HidInputEvent {
            kind: HidEventKind::MouseMove,
            nx: Some(0.5),
            ny: Some(0.5),
            bounds: Some(DisplayBounds {
                x: -1440.0,
                y: 0.0,
                width: 1440.0,
                height: 900.0,
            }),
            dry_run: true,
            ..Default::default()
        };
        let res = inject_hid(&mouse_ev).expect("dry-run normalized mouse should succeed");
        assert!(res.dry_run && res.validated && !res.injected);

        let key_ev = HidInputEvent {
            kind: HidEventKind::KeyPress,
            key_code: Some(KEYCODE_RETURN),
            flags: MOD_FLAG_COMMAND,
            dry_run: true,
            ..Default::default()
        };
        let res = inject_hid(&key_ev).expect("dry-run key should succeed");
        assert!(res.dry_run && res.validated && !res.injected);

        let mut scroll_ev: HidInputEvent = HidEvent::Scroll { dx: -12, dy: 48 }.into();
        scroll_ev.dry_run = true;
        let res = inject_hid(&scroll_ev).expect("dry-run scroll should succeed");
        assert!(res.dry_run && res.validated && res.kind == HidEventKind::Scroll);

        let mut text_ev: HidInputEvent = HidEvent::TextUtf8 {
            text: "hello\nworld\t😀".into(),
        }
        .into();
        text_ev.dry_run = true;
        let res = inject_hid(&text_ev).expect("dry-run text_utf8 should succeed");
        assert!(res.dry_run && res.validated && res.kind == HidEventKind::TextUtf8);

        let mut flags_ev: HidInputEvent = HidEvent::FlagsChanged {
            key_code: 0x38,
            flags: MOD_FLAG_SHIFT,
        }
        .into();
        flags_ev.dry_run = true;
        let res = inject_hid(&flags_ev).expect("dry-run flags_changed should succeed");
        assert!(res.dry_run && res.validated && res.kind == HidEventKind::FlagsChanged);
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
