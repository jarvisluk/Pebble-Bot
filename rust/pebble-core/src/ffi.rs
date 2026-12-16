//! C-ABI and Android JNI FFI surface for `pebble-core`.
//!
//! Drop-in compatible with `cmd/libbothub/main.go` (`BothubStartTunnel`,
//! `BothubStopTunnel`, `BothubFreeString`) plus new Rust core entrypoints
//! (`PebbleCoreVersion`, `PebbleCoreDecodeDesktopV2`, `PebbleCoreReduceEventJson`).

use crate::connection::{ClientStore, ReduceOutcome};
use crate::desktop_v2::{
    DesktopV2CodecConfig, DesktopV2FrameHeader, DesktopV2MsgType, DesktopV2Packet,
};
use crate::models::HubEventEnvelope;
use crate::tunnel;
use serde::Serialize;
use std::ffi::{CStr, CString};
use std::os::raw::c_char;
use std::panic;

fn into_c_string(s: String) -> *mut c_char {
    match CString::new(s) {
        Ok(cs) => cs.into_raw(),
        Err(_) => CString::new(r#"{"error":"interior nul byte in response"}"#)
            .expect("static JSON has no nul")
            .into_raw(),
    }
}

unsafe fn from_c_str<'a>(ptr: *const c_char) -> &'a str {
    if ptr.is_null() {
        return "";
    }
    CStr::from_ptr(ptr).to_str().unwrap_or("")
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct DecodedDesktopV2Json {
    ok: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    header: Option<DesktopV2FrameHeader>,
    #[serde(skip_serializing_if = "Option::is_none")]
    codec_name: Option<&'static str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    codec_config: Option<DesktopV2CodecConfig>,
    #[serde(skip_serializing_if = "Option::is_none")]
    payload_len: Option<usize>,
    #[serde(skip_serializing_if = "Option::is_none")]
    error: Option<String>,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct ReduceEventResponseJson {
    ok: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    outcome: Option<ReduceOutcome>,
    #[serde(skip_serializing_if = "Option::is_none")]
    state: Option<ClientStore>,
    #[serde(skip_serializing_if = "Option::is_none")]
    error: Option<String>,
}

/// Pure-Rust helper for `PebbleCoreDecodeDesktopV2`.
pub fn decode_desktop_v2_json(bytes: &[u8]) -> String {
    match DesktopV2Packet::parse(bytes) {
        Ok(pkt) => {
            let codec_config = if pkt.header.msg_type == DesktopV2MsgType::CodecConfig {
                match DesktopV2CodecConfig::parse(&pkt.payload) {
                    Ok(cfg) => Some(cfg),
                    Err(e) => {
                        return serde_json::to_string(&DecodedDesktopV2Json {
                            ok: false,
                            header: None,
                            codec_name: None,
                            codec_config: None,
                            payload_len: None,
                            error: Some(e.to_string()),
                        })
                        .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into());
                    }
                }
            } else {
                None
            };
            serde_json::to_string(&DecodedDesktopV2Json {
                ok: true,
                codec_name: Some(pkt.header.codec.wire_name()),
                payload_len: Some(pkt.payload.len()),
                header: Some(pkt.header),
                codec_config,
                error: None,
            })
            .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into())
        }
        Err(e) => serde_json::to_string(&DecodedDesktopV2Json {
            ok: false,
            header: None,
            codec_name: None,
            codec_config: None,
            payload_len: None,
            error: Some(e.to_string()),
        })
        .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into()),
    }
}

/// Pure-Rust helper for `PebbleCoreReduceEventJson`.
pub fn reduce_event_json(state_json: &str, event_json: &str) -> String {
    let mut store: ClientStore = if state_json.trim().is_empty() {
        ClientStore::default()
    } else {
        match serde_json::from_str(state_json) {
            Ok(s) => s,
            Err(e) => {
                return serde_json::to_string(&ReduceEventResponseJson {
                    ok: false,
                    outcome: None,
                    state: None,
                    error: Some(format!("invalid state json: {e}")),
                })
                .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into());
            }
        }
    };

    let envelope: HubEventEnvelope = match serde_json::from_str(event_json) {
        Ok(ev) => ev,
        Err(e) => {
            return serde_json::to_string(&ReduceEventResponseJson {
                ok: false,
                outcome: None,
                state: None,
                error: Some(format!("invalid event json: {e}")),
            })
            .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into());
        }
    };

    let outcome = store.apply_event(envelope);
    serde_json::to_string(&ReduceEventResponseJson {
        ok: true,
        outcome: Some(outcome),
        state: Some(store),
        error: None,
    })
    .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into())
}

// ---------------------------------------------------------------------------
// C-ABI Exports (Drop-in replacement for cmd/libbothub + new pebble-core API)
// ---------------------------------------------------------------------------

/// Starts the local loopback tunnel proxy. Caller must free the returned string
/// with `BothubFreeString`.
#[no_mangle]
pub unsafe extern "C" fn BothubStartTunnel(
    link: *const c_char,
    token: *const c_char,
) -> *mut c_char {
    let res = panic::catch_unwind(|| {
        let link_str = from_c_str(link);
        let token_str = from_c_str(token);
        tunnel::start_global_tunnel_json(link_str, token_str)
    });
    match res {
        Ok(json) => into_c_string(json),
        Err(_) => into_c_string(r#"{"error":"panic in BothubStartTunnel"}"#.to_owned()),
    }
}

/// Stops any active global tunnel proxy.
#[no_mangle]
pub extern "C" fn BothubStopTunnel() {
    let _ = panic::catch_unwind(tunnel::stop_global_tunnel);
}

/// Frees a UTF-8 string previously returned by any `Bothub*` or `PebbleCore*` function.
#[no_mangle]
pub unsafe extern "C" fn BothubFreeString(s: *mut c_char) {
    if !s.is_null() {
        let _ = CString::from_raw(s);
    }
}

/// Returns the semantic version of `pebble-core`. Caller must free with `BothubFreeString`.
#[no_mangle]
pub extern "C" fn PebbleCoreVersion() -> *mut c_char {
    into_c_string(crate::VERSION.to_owned())
}

/// Decodes a Desktop v2 binary packet and returns a JSON summary.
/// Caller must free the returned string with `BothubFreeString`.
#[no_mangle]
pub unsafe extern "C" fn PebbleCoreDecodeDesktopV2(
    data: *const u8,
    len: usize,
) -> *mut c_char {
    let res = panic::catch_unwind(|| {
        if data.is_null() || len == 0 {
            return r#"{"ok":false,"error":"empty input buffer"}"#.to_owned();
        }
        let slice = std::slice::from_raw_parts(data, len);
        decode_desktop_v2_json(slice)
    });
    match res {
        Ok(json) => into_c_string(json),
        Err(_) => {
            into_c_string(r#"{"ok":false,"error":"panic in PebbleCoreDecodeDesktopV2"}"#.to_owned())
        }
    }
}

/// Reduces a `HubEventEnvelope` JSON payload into a `ClientStore` JSON snapshot.
/// Pass an empty string or NULL for `state_json` to start from a fresh store.
/// Caller must free the returned string with `BothubFreeString`.
#[no_mangle]
pub unsafe extern "C" fn PebbleCoreReduceEventJson(
    state_json: *const c_char,
    event_json: *const c_char,
) -> *mut c_char {
    let res = panic::catch_unwind(|| {
        let state = from_c_str(state_json);
        let event = from_c_str(event_json);
        reduce_event_json(state, event)
    });
    match res {
        Ok(json) => into_c_string(json),
        Err(_) => {
            into_c_string(r#"{"ok":false,"error":"panic in PebbleCoreReduceEventJson"}"#.to_owned())
        }
    }
}

// ---------------------------------------------------------------------------
// Android JNI Entrypoints (zero extra crate dependencies)
// ---------------------------------------------------------------------------

#[cfg(any(target_os = "android", feature = "android-jni"))]
pub mod android_jni {
    use super::*;
    use std::ffi::c_void;

    pub type JObject = *mut c_void;
    pub type JString = *mut c_void;
    pub type JByteArray = *mut c_void;
    pub type JSize = i32;
    pub type JBoolean = u8;

    /// Minimal JNI `JNINativeInterface_` function table offsets (JNI spec 1.6+).
    /// Offsets used:
    /// - 167: NewStringUTF
    /// - 169: GetStringUTFChars
    /// - 170: ReleaseStringUTFChars
    /// - 171: GetArrayLength
    /// - 184: GetByteArrayElements
    /// - 192: ReleaseByteArrayElements
    #[repr(C)]
    pub struct JniNativeInterface {
        _pad0: [*const c_void; 167],
        new_string_utf:
            unsafe extern "C" fn(*mut *const JniNativeInterface, *const c_char) -> JString,
        _get_string_utf_length: *const c_void,
        get_string_utf_chars: unsafe extern "C" fn(
            *mut *const JniNativeInterface,
            JString,
            *mut JBoolean,
        ) -> *const c_char,
        release_string_utf_chars:
            unsafe extern "C" fn(*mut *const JniNativeInterface, JString, *const c_char),
        get_array_length: unsafe extern "C" fn(*mut *const JniNativeInterface, JByteArray) -> JSize,
        _pad1: [*const c_void; 12],
        get_byte_array_elements: unsafe extern "C" fn(
            *mut *const JniNativeInterface,
            JByteArray,
            *mut JBoolean,
        ) -> *mut i8,
        _pad2: [*const c_void; 7],
        release_byte_array_elements:
            unsafe extern "C" fn(*mut *const JniNativeInterface, JByteArray, *mut i8, i32),
    }

    pub type JniEnv = *mut *const JniNativeInterface;

    unsafe fn jstring_to_rust(env: JniEnv, jstr: JString) -> String {
        if env.is_null() || jstr.is_null() {
            return String::new();
        }
        let table = &**env;
        let ptr = (table.get_string_utf_chars)(env, jstr, std::ptr::null_mut());
        if ptr.is_null() {
            return String::new();
        }
        let out = CStr::from_ptr(ptr).to_string_lossy().into_owned();
        (table.release_string_utf_chars)(env, jstr, ptr);
        out
    }

    unsafe fn rust_to_jstring(env: JniEnv, s: &str) -> JString {
        if env.is_null() {
            return std::ptr::null_mut();
        }
        let cstr = CString::new(s).unwrap_or_else(|_| CString::new("").unwrap());
        let table = &**env;
        (table.new_string_utf)(env, cstr.as_ptr())
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_bothub_tunnel_BothubTunnelModule_nativeStartTunnel(
        env: JniEnv,
        _obj: JObject,
        j_link: JString,
        j_token: JString,
    ) -> JString {
        let link = jstring_to_rust(env, j_link);
        let token = jstring_to_rust(env, j_token);
        let json = tunnel::start_global_tunnel_json(&link, &token);
        rust_to_jstring(env, &json)
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_bothub_tunnel_BothubTunnelModule_nativeStopTunnel(
        _env: JniEnv,
        _obj: JObject,
    ) {
        tunnel::stop_global_tunnel();
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeVersion(
        env: JniEnv,
        _obj: JObject,
    ) -> JString {
        rust_to_jstring(env, crate::VERSION)
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeReduceEventJson(
        env: JniEnv,
        _obj: JObject,
        j_state: JString,
        j_event: JString,
    ) -> JString {
        let state = jstring_to_rust(env, j_state);
        let event = jstring_to_rust(env, j_event);
        let json = reduce_event_json(&state, &event);
        rust_to_jstring(env, &json)
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeDecodeDesktopV2(
        env: JniEnv,
        _obj: JObject,
        j_bytes: JByteArray,
    ) -> JString {
        if env.is_null() || j_bytes.is_null() {
            return rust_to_jstring(env, r#"{"ok":false,"error":"null byte array"}"#);
        }
        let table = &**env;
        let len = (table.get_array_length)(env, j_bytes);
        if len <= 0 {
            return rust_to_jstring(env, r#"{"ok":false,"error":"empty byte array"}"#);
        }
        let elems = (table.get_byte_array_elements)(env, j_bytes, std::ptr::null_mut());
        if elems.is_null() {
            return rust_to_jstring(env, r#"{"ok":false,"error":"failed to read byte array"}"#);
        }
        let slice = std::slice::from_raw_parts(elems as *const u8, len as usize);
        let json = decode_desktop_v2_json(slice);
        // JNI_ABORT = 2 (no copy-back needed)
        (table.release_byte_array_elements)(env, j_bytes, elems, 2);
        rust_to_jstring(env, &json)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::desktop_v2::{DesktopV2Codec, DesktopV2Flags, V2_WIRE_VERSION};

    #[test]
    fn ffi_version_and_free() {
        unsafe {
            let ptr = PebbleCoreVersion();
            assert!(!ptr.is_null());
            let ver = CStr::from_ptr(ptr).to_str().unwrap().to_owned();
            BothubFreeString(ptr);
            assert_eq!(ver, crate::VERSION);
        }
    }

    #[test]
    fn ffi_decode_desktop_v2_roundtrip() {
        let pkt = DesktopV2Packet {
            header: DesktopV2FrameHeader {
                ver: V2_WIRE_VERSION,
                msg_type: DesktopV2MsgType::VideoFrame,
                codec: DesktopV2Codec::H264,
                flags: DesktopV2Flags::KEY,
                stream_epoch: 3,
                reserved: 0,
                pts_us: 55_000,
                seq: 11,
                payload_len: 4,
                width: 1280,
                height: 720,
                logical_w: 1280,
                logical_h: 720,
                logical_x: 0,
                logical_y: 0,
            },
            payload: vec![1, 2, 3, 4],
        };
        let wire = pkt.encode();
        unsafe {
            let ptr = PebbleCoreDecodeDesktopV2(wire.as_ptr(), wire.len());
            let json = CStr::from_ptr(ptr).to_str().unwrap().to_owned();
            BothubFreeString(ptr);
            let v: serde_json::Value = serde_json::from_str(&json).unwrap();
            assert_eq!(v["ok"], true);
            assert_eq!(v["codecName"], "h264");
            assert_eq!(v["payloadLen"], 4);
            assert_eq!(v["header"]["seq"], 11);
        }
    }

    #[test]
    fn ffi_reduce_event_json_updates_state() {
        let ev = CString::new(
            r#"{"seq":1,"event":"bot_created","payload":{"id":"b1","name":"PebbleBot","busy":false}}"#,
        )
        .unwrap();
        unsafe {
            let ptr = PebbleCoreReduceEventJson(std::ptr::null(), ev.as_ptr());
            let json = CStr::from_ptr(ptr).to_str().unwrap().to_owned();
            BothubFreeString(ptr);
            let v: serde_json::Value = serde_json::from_str(&json).unwrap();
            assert_eq!(v["ok"], true);
            assert_eq!(v["outcome"]["status"], "applied");
            assert_eq!(v["state"]["bots"]["b1"]["name"], "PebbleBot");
        }
    }

    #[test]
    fn ffi_tunnel_start_and_stop() {
        let link = CString::new(concat!("tcp", "://127.0.0.1:3789")).unwrap();
        let tok = CString::new("test-token").unwrap();
        let expected_prefix = concat!("http", "://127.0.0.1:");
        unsafe {
            let ptr = BothubStartTunnel(link.as_ptr(), tok.as_ptr());
            let json = CStr::from_ptr(ptr).to_str().unwrap().to_owned();
            BothubFreeString(ptr);
            let v: serde_json::Value = serde_json::from_str(&json).unwrap();
            assert!(v["url"].as_str().unwrap().starts_with(expected_prefix));
            assert_eq!(v["token"], "test-token");
        }
        BothubStopTunnel();
    }
}
