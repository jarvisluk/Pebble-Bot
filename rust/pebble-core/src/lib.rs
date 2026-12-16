//! Pebble shared client core: canonical models, Desktop v2 wire protocol,
//! deterministic connection/store state machine, async local tunnel proxy, and C/JNI FFI.

pub mod connection;
pub mod desktop_v2;
pub mod ffi;
pub mod models;
pub mod tunnel;

pub const VERSION: &str = env!("CARGO_PKG_VERSION");
