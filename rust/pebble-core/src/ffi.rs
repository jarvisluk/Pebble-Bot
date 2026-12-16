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

/// Maximum binary packet size accepted across FFI (16 MiB).
pub const MAX_PACKET_BYTES: usize = 16 * 1024 * 1024;

fn into_c_string(s: String) -> *mut c_char {
    match CString::new(s) {
        Ok(cs) => cs.into_raw(),
        Err(_) => CString::new(r#"{"error":"interior nul byte in response"}"#)
            .expect("static JSON has no nul")
            .into_raw(),
    }
}

/// Converts a nullable C string to `Result<Option<&str>, Utf8Error>`, failing closed on invalid UTF-8.
unsafe fn from_c_str<'a>(ptr: *const c_char) -> Result<Option<&'a str>, std::str::Utf8Error> {
    if ptr.is_null() {
        return Ok(None);
    }
    CStr::from_ptr(ptr).to_str().map(Some)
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
        let link_str = match from_c_str(link) {
            Ok(Some(s)) => s,
            Ok(None) => "",
            Err(_) => return r#"{"error":"invalid UTF-8 in link"}"#.to_owned(),
        };
        let token_str = match from_c_str(token) {
            Ok(Some(s)) => s,
            Ok(None) => "",
            Err(_) => return r#"{"error":"invalid UTF-8 in token"}"#.to_owned(),
        };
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
        if len > MAX_PACKET_BYTES || len > isize::MAX as usize {
            return r#"{"ok":false,"error":"input buffer exceeds maximum packet size"}"#.to_owned();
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
        let state = match from_c_str(state_json) {
            Ok(Some(s)) => s,
            Ok(None) => "",
            Err(_) => return r#"{"ok":false,"error":"invalid UTF-8 in state_json"}"#.to_owned(),
        };
        let event = match from_c_str(event_json) {
            Ok(Some(s)) => s,
            Ok(None) => "",
            Err(_) => return r#"{"ok":false,"error":"invalid UTF-8 in event_json"}"#.to_owned(),
        };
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
// Android JNI Entrypoints (UTF-16 safe, panic-fenced, RAII guards)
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
    /// Verified pointer-slot indices:
    /// - 163: NewString
    /// - 164: GetStringLength
    /// - 165: GetStringChars
    /// - 166: ReleaseStringChars
    /// - 171: GetArrayLength
    /// - 184: GetByteArrayElements
    /// - 192: ReleaseByteArrayElements
    #[repr(C)]
    pub struct JniNativeInterface {
        pub _pad0: [*const c_void; 163],
        pub new_string:
            unsafe extern "C" fn(*mut *const JniNativeInterface, *const u16, JSize) -> JString,
        pub get_string_length:
            unsafe extern "C" fn(*mut *const JniNativeInterface, JString) -> JSize,
        pub get_string_chars: unsafe extern "C" fn(
            *mut *const JniNativeInterface,
            JString,
            *mut JBoolean,
        ) -> *const u16,
        pub release_string_chars:
            unsafe extern "C" fn(*mut *const JniNativeInterface, JString, *const u16),
        pub _pad_utf: [*const c_void; 4],
        pub get_array_length:
            unsafe extern "C" fn(*mut *const JniNativeInterface, JByteArray) -> JSize,
        pub _pad1: [*const c_void; 12],
        pub get_byte_array_elements: unsafe extern "C" fn(
            *mut *const JniNativeInterface,
            JByteArray,
            *mut JBoolean,
        ) -> *mut i8,
        pub _pad2: [*const c_void; 7],
        pub release_byte_array_elements:
            unsafe extern "C" fn(*mut *const JniNativeInterface, JByteArray, *mut i8, i32),
    }

    pub type JniEnv = *mut *const JniNativeInterface;

    struct JStringCharsGuard {
        env: JniEnv,
        jstr: JString,
        chars: *const u16,
    }

    impl Drop for JStringCharsGuard {
        fn drop(&mut self) {
            unsafe {
                let table = &**self.env;
                (table.release_string_chars)(self.env, self.jstr, self.chars);
            }
        }
    }

    struct JByteArrayGuard {
        env: JniEnv,
        arr: JByteArray,
        elems: *mut i8,
    }

    impl Drop for JByteArrayGuard {
        fn drop(&mut self) {
            unsafe {
                let table = &**self.env;
                // JNI_ABORT = 2 (no copy-back needed)
                (table.release_byte_array_elements)(self.env, self.arr, self.elems, 2);
            }
        }
    }

    #[inline]
    unsafe fn env_is_valid(env: JniEnv) -> bool {
        !env.is_null() && !(*env).is_null()
    }

    /// Reads a Java `String` via UTF-16 (`GetStringChars`), returning `Err(())`
    /// if a JNI getter fails (e.g. pending OOM exception).
    unsafe fn jstring_to_rust(env: JniEnv, jstr: JString) -> Result<String, ()> {
        if !env_is_valid(env) {
            return Err(());
        }
        if jstr.is_null() {
            return Ok(String::new());
        }
        let table = &**env;
        let len = (table.get_string_length)(env, jstr);
        if len < 0 {
            return Err(());
        }
        if len == 0 {
            return Ok(String::new());
        }
        let chars = (table.get_string_chars)(env, jstr, std::ptr::null_mut());
        if chars.is_null() {
            return Err(());
        }
        let _guard = JStringCharsGuard { env, jstr, chars };
        let slice = std::slice::from_raw_parts(chars, len as usize);
        Ok(String::from_utf16_lossy(slice))
    }

    /// Creates a Java `String` via UTF-16 (`NewString`) so 4-byte Unicode characters
    /// (emojis, supplementary planes) never trigger ART CheckJNI Modified UTF-8 aborts.
    unsafe fn rust_to_jstring(env: JniEnv, s: &str) -> JString {
        if !env_is_valid(env) {
            return std::ptr::null_mut();
        }
        let utf16: Vec<u16> = s.encode_utf16().collect();
        let Ok(len) = JSize::try_from(utf16.len()) else {
            return std::ptr::null_mut();
        };
        let table = &**env;
        (table.new_string)(env, utf16.as_ptr(), len)
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_bothub_tunnel_BothubTunnelModule_nativeStartTunnel(
        env: JniEnv,
        _obj: JObject,
        j_link: JString,
        j_token: JString,
    ) -> JString {
        panic::catch_unwind(|| {
            if !env_is_valid(env) {
                return std::ptr::null_mut();
            }
            let Ok(link) = jstring_to_rust(env, j_link) else {
                return std::ptr::null_mut();
            };
            let Ok(token) = jstring_to_rust(env, j_token) else {
                return std::ptr::null_mut();
            };
            let json = tunnel::start_global_tunnel_json(&link, &token);
            rust_to_jstring(env, &json)
        })
        .unwrap_or(std::ptr::null_mut())
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_bothub_tunnel_BothubTunnelModule_nativeStopTunnel(
        _env: JniEnv,
        _obj: JObject,
    ) {
        let _ = panic::catch_unwind(tunnel::stop_global_tunnel);
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeVersion(
        env: JniEnv,
        _obj: JObject,
    ) -> JString {
        panic::catch_unwind(|| {
            if !env_is_valid(env) {
                return std::ptr::null_mut();
            }
            rust_to_jstring(env, crate::VERSION)
        })
        .unwrap_or(std::ptr::null_mut())
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeReduceEventJson(
        env: JniEnv,
        _obj: JObject,
        j_state: JString,
        j_event: JString,
    ) -> JString {
        panic::catch_unwind(|| {
            if !env_is_valid(env) {
                return std::ptr::null_mut();
            }
            let Ok(state) = jstring_to_rust(env, j_state) else {
                return std::ptr::null_mut();
            };
            let Ok(event) = jstring_to_rust(env, j_event) else {
                return std::ptr::null_mut();
            };
            let json = reduce_event_json(&state, &event);
            rust_to_jstring(env, &json)
        })
        .unwrap_or(std::ptr::null_mut())
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeDecodeDesktopV2(
        env: JniEnv,
        _obj: JObject,
        j_bytes: JByteArray,
    ) -> JString {
        panic::catch_unwind(|| {
            if !env_is_valid(env) {
                return std::ptr::null_mut();
            }
            if j_bytes.is_null() {
                return rust_to_jstring(env, r#"{"ok":false,"error":"null byte array"}"#);
            }
            let table = &**env;
            let len = (table.get_array_length)(env, j_bytes);
            if len <= 0 {
                return rust_to_jstring(env, r#"{"ok":false,"error":"empty byte array"}"#);
            }
            let len_usize = len as usize;
            if len_usize > MAX_PACKET_BYTES {
                return rust_to_jstring(
                    env,
                    r#"{"ok":false,"error":"input buffer exceeds maximum packet size"}"#,
                );
            }
            let elems = (table.get_byte_array_elements)(env, j_bytes, std::ptr::null_mut());
            if elems.is_null() {
                return std::ptr::null_mut();
            }
            let _guard = JByteArrayGuard {
                env,
                arr: j_bytes,
                elems,
            };
            let slice = std::slice::from_raw_parts(elems as *const u8, len_usize);
            let json = decode_desktop_v2_json(slice);
            rust_to_jstring(env, &json)
        })
        .unwrap_or(std::ptr::null_mut())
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
    fn ffi_decode_desktop_v2_roundtrip_and_oversized_guard() {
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

            // Oversized len must fail closed before slice::from_raw_parts
            let ptr_big = PebbleCoreDecodeDesktopV2(wire.as_ptr(), MAX_PACKET_BYTES + 1);
            let json_big = CStr::from_ptr(ptr_big).to_str().unwrap().to_owned();
            BothubFreeString(ptr_big);
            let v_big: serde_json::Value = serde_json::from_str(&json_big).unwrap();
            assert_eq!(v_big["ok"], false);
        }
    }

    #[test]
    fn ffi_fails_closed_on_invalid_utf8_c_strings() {
        let bad_utf8: [u8; 3] = [0xFF, 0xFE, 0x00];
        unsafe {
            let ptr = BothubStartTunnel(bad_utf8.as_ptr() as *const c_char, std::ptr::null());
            let json = CStr::from_ptr(ptr).to_str().unwrap().to_owned();
            BothubFreeString(ptr);
            assert!(json.contains("invalid UTF-8"), "got: {json}");

            let ptr2 = PebbleCoreReduceEventJson(
                std::ptr::null(),
                bad_utf8.as_ptr() as *const c_char,
            );
            let json2 = CStr::from_ptr(ptr2).to_str().unwrap().to_owned();
            BothubFreeString(ptr2);
            assert!(json2.contains("invalid UTF-8"), "got: {json2}");
        }
    }

    #[test]
    fn ffi_reduce_event_json_updates_state() {
        let ev = CString::new(
            r#"{"seq":1,"event":"bot_created","payload":{"id":"b1","name":"PebbleBot 🚀","busy":false}}"#,
        )
        .unwrap();
        unsafe {
            let ptr = PebbleCoreReduceEventJson(std::ptr::null(), ev.as_ptr());
            let json = CStr::from_ptr(ptr).to_str().unwrap().to_owned();
            BothubFreeString(ptr);
            let v: serde_json::Value = serde_json::from_str(&json).unwrap();
            assert_eq!(v["ok"], true);
            assert_eq!(v["outcome"]["status"], "applied");
            assert_eq!(v["state"]["bots"]["b1"]["name"], "PebbleBot 🚀");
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

    #[cfg(any(target_os = "android", feature = "android-jni"))]
    #[test]
    fn jni_vtable_offsets_and_utf16_emoji_roundtrip() {
        use android_jni::*;
        use std::ffi::c_void;
        use std::mem::{offset_of, size_of};

        let ptr_sz = size_of::<*const c_void>();
        assert_eq!(offset_of!(JniNativeInterface, new_string), 163 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, get_string_length), 164 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, get_string_chars), 165 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, release_string_chars), 166 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, get_array_length), 171 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, get_byte_array_elements), 184 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, release_byte_array_elements), 192 * ptr_sz);

        unsafe extern "C" fn mock_new_string(
            _env: *mut *const JniNativeInterface,
            chars: *const u16,
            len: JSize,
        ) -> JString {
            let v = std::slice::from_raw_parts(chars, len as usize).to_vec();
            Box::into_raw(Box::new(v)) as JString
        }
        unsafe extern "C" fn mock_get_len(
            _env: *mut *const JniNativeInterface,
            s: JString,
        ) -> JSize {
            (*(s as *const Vec<u16>)).len() as JSize
        }
        unsafe extern "C" fn mock_get_chars(
            _env: *mut *const JniNativeInterface,
            s: JString,
            _is_copy: *mut JBoolean,
        ) -> *const u16 {
            (*(s as *const Vec<u16>)).as_ptr()
        }
        unsafe extern "C" fn mock_rel_chars(
            _env: *mut *const JniNativeInterface,
            _s: JString,
            _chars: *const u16,
        ) {
        }
        unsafe extern "C" fn mock_arr_len(
            _env: *mut *const JniNativeInterface,
            _a: JByteArray,
        ) -> JSize {
            0
        }
        unsafe extern "C" fn mock_get_bytes(
            _env: *mut *const JniNativeInterface,
            _a: JByteArray,
            _is_copy: *mut JBoolean,
        ) -> *mut i8 {
            std::ptr::null_mut()
        }
        unsafe extern "C" fn mock_rel_bytes(
            _env: *mut *const JniNativeInterface,
            _a: JByteArray,
            _e: *mut i8,
            _m: i32,
        ) {
        }

        let table = JniNativeInterface {
            _pad0: [std::ptr::null(); 163],
            new_string: mock_new_string,
            get_string_length: mock_get_len,
            get_string_chars: mock_get_chars,
            release_string_chars: mock_rel_chars,
            _pad_utf: [std::ptr::null(); 4],
            get_array_length: mock_arr_len,
            _pad1: [std::ptr::null(); 12],
            get_byte_array_elements: mock_get_bytes,
            _pad2: [std::ptr::null(); 7],
            release_byte_array_elements: mock_rel_bytes,
        };
        let mut table_ptr: *const JniNativeInterface = &table;
        let env: JniEnv = &mut table_ptr;

        let ev_utf16: Vec<u16> =
            r#"{"seq":1,"event":"bot_created","payload":{"id":"b1","name":"Emoji 🚀🎉"}}"#
                .encode_utf16()
                .collect();
        let j_ev = Box::into_raw(Box::new(ev_utf16)) as JString;

        unsafe {
            // Null env must safely return null without panicking
            assert!(Java_ai_pebble_android_core_PebbleCoreBridge_nativeVersion(
                std::ptr::null_mut(),
                std::ptr::null_mut()
            )
            .is_null());

            let out_jstr = Java_ai_pebble_android_core_PebbleCoreBridge_nativeReduceEventJson(
                env,
                std::ptr::null_mut(),
                std::ptr::null_mut(),
                j_ev,
            );
            assert!(!out_jstr.is_null());
            let out_vec = Box::from_raw(out_jstr as *mut Vec<u16>);
            let out_str = String::from_utf16(&out_vec).expect("valid UTF-16 output");
            assert!(out_str.contains("Emoji 🚀🎉"), "got: {out_str}");
            let _ = Box::from_raw(j_ev as *mut Vec<u16>);
        }
    }
}
