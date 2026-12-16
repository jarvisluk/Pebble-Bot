use super::{DisplayInfo, HidInputEvent, PlatformError};

pub fn platform_name() -> &'static str {
    "stub"
}

pub fn is_accessibility_trusted() -> bool {
    false
}

pub fn list_displays() -> Result<Vec<DisplayInfo>, PlatformError> {
    Ok(Vec::new())
}

pub fn idle_seconds() -> Result<f64, PlatformError> {
    Ok(0.0)
}

pub fn inject_hid_live(_ev: &HidInputEvent) -> Result<(), PlatformError> {
    Err(PlatformError::Unsupported(
        "native HID injection is only implemented on macOS".into(),
    ))
}
