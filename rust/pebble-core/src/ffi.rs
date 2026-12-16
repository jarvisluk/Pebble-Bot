//! C-ABI and Android JNI FFI surface for `pebble-core`.
//!
//! Drop-in compatible with `cmd/libbothub/main.go` (`BothubStartTunnel`,
//! `BothubStopTunnel`, `BothubFreeString`, `BothubTailscaleStart`,
//! `BothubTailscaleStatus`, `BothubTailscaleLogout`) plus Rust core entrypoints
//! (`PebbleCoreVersion`, `PebbleCoreParseDesktopV2Header`, `PebbleCoreDecodeDesktopV2`,
//! stateful `PebbleCoreStore*`, and legacy `PebbleCoreReduceEventJson`).

use crate::connection::{ClientStore, ReduceOutcome};
use crate::desktop_v2::{
    DesktopV2CodecConfig, DesktopV2FrameHeader, DesktopV2MsgType, V2_FRAME_HEADER_LEN,
};
use crate::models::HubEventEnvelope;
use crate::tunnel;
use serde::Serialize;
use std::ffi::{c_void, CStr, CString};
use std::os::raw::c_char;
use std::panic;
use std::sync::{Arc, Mutex, OnceLock, RwLock};

/// Maximum binary packet size accepted across FFI (16 MiB).
pub const MAX_PACKET_BYTES: usize = 16 * 1024 * 1024;

/// Maximum simultaneous live FFI store handles (bounded by 16-bit 1-based slot index).
const MAX_STORE_HANDLES: usize = (u16::MAX as usize) - 1;

/// Opaque thread-safe handle to a stateful `ClientStore` across C-ABI / JNI.
pub struct ClientStoreHandle {
    store: Mutex<ClientStore>,
}

impl ClientStoreHandle {
    pub fn new() -> Self {
        Self {
            store: Mutex::new(ClientStore::default()),
        }
    }
}

impl Default for ClientStoreHandle {
    fn default() -> Self {
        Self::new()
    }
}

struct StoreSlot {
    generation: u16,
    handle: Option<Arc<ClientStoreHandle>>,
}

#[derive(Default)]
struct StoreHandleTable {
    slots: Vec<StoreSlot>,
    free_list: Vec<u16>,
}

impl StoreHandleTable {
    fn pack_id(generation: u16, index: u16) -> u32 {
        ((generation as u32) << 16) | ((index as u32) + 1)
    }

    fn unpack_id(id: u32) -> Option<(u16, usize)> {
        let slot_one_based = (id & 0xFFFF) as u16;
        let generation = (id >> 16) as u16;
        if slot_one_based == 0 || generation == 0 {
            return None;
        }
        Some((generation, (slot_one_based - 1) as usize))
    }

    fn insert(&mut self, handle: Arc<ClientStoreHandle>) -> Option<u32> {
        if let Some(index) = self.free_list.pop() {
            let slot = &mut self.slots[index as usize];
            slot.handle = Some(handle);
            return Some(Self::pack_id(slot.generation, index));
        }
        if self.slots.len() >= MAX_STORE_HANDLES {
            return None;
        }
        let index = self.slots.len() as u16;
        let generation = 1u16;
        self.slots.push(StoreSlot {
            generation,
            handle: Some(handle),
        });
        Some(Self::pack_id(generation, index))
    }

    fn get(&self, id: u32) -> Option<Arc<ClientStoreHandle>> {
        let (generation, index) = Self::unpack_id(id)?;
        let slot = self.slots.get(index)?;
        if slot.generation != generation {
            return None;
        }
        slot.handle.clone()
    }

    fn remove(&mut self, id: u32) -> Option<Arc<ClientStoreHandle>> {
        let (generation, index) = Self::unpack_id(id)?;
        let slot = self.slots.get_mut(index)?;
        if slot.generation != generation {
            return None;
        }
        let removed = slot.handle.take()?;
        slot.generation = match slot.generation.wrapping_add(1) {
            0 => 1,
            g => g,
        };
        self.free_list.push(index as u16);
        Some(removed)
    }
}

static STORE_HANDLE_TABLE: OnceLock<RwLock<StoreHandleTable>> = OnceLock::new();

fn store_table() -> &'static RwLock<StoreHandleTable> {
    STORE_HANDLE_TABLE.get_or_init(|| RwLock::new(StoreHandleTable::default()))
}

fn store_alloc() -> Option<u32> {
    let mut table = store_table().write().unwrap_or_else(|e| e.into_inner());
    table.insert(Arc::new(ClientStoreHandle::new()))
}

fn store_lookup(id: u32) -> Option<Arc<ClientStoreHandle>> {
    let table = store_table().read().unwrap_or_else(|e| e.into_inner());
    table.get(id)
}

fn store_release(id: u32) {
    let removed = {
        let mut table = store_table().write().unwrap_or_else(|e| e.into_inner());
        table.remove(id)
    };
    drop(removed);
}

#[inline]
fn c_handle_to_id(handle: *mut c_void) -> Option<u32> {
    if handle.is_null() {
        return None;
    }
    u32::try_from(handle as usize).ok()
}

/// Zero-copy C-ABI representation of the 36-byte Desktop v2 frame header.
#[repr(C)]
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct PebbleDesktopV2HeaderC {
    pub ver: u8,
    pub msg_type: u8,
    pub codec: u8,
    pub flags: u8,
    pub stream_epoch: u16,
    pub reserved: u16,
    pub pts_us: u64,
    pub seq: u32,
    pub payload_len: u32,
    pub width: u16,
    pub height: u16,
    pub logical_w: u16,
    pub logical_h: u16,
    pub logical_x: i16,
    pub logical_y: i16,
}

impl From<DesktopV2FrameHeader> for PebbleDesktopV2HeaderC {
    fn from(h: DesktopV2FrameHeader) -> Self {
        Self {
            ver: h.ver,
            msg_type: h.msg_type as u8,
            codec: h.codec as u8,
            flags: h.flags.0,
            stream_epoch: h.stream_epoch,
            reserved: h.reserved,
            pts_us: h.pts_us,
            seq: h.seq,
            payload_len: h.payload_len,
            width: h.width,
            height: h.height,
            logical_w: h.logical_w,
            logical_h: h.logical_h,
            logical_x: h.logical_x,
            logical_y: h.logical_y,
        }
    }
}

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

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct StoreApplyResponseJson {
    ok: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    outcome: Option<ReduceOutcome>,
    #[serde(skip_serializing_if = "Option::is_none")]
    mutated_bot_id: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    needs_resync: Option<bool>,
    #[serde(skip_serializing_if = "Option::is_none")]
    error: Option<String>,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct TailscaleStatusJson<'a> {
    state: &'a str,
    #[serde(skip_serializing_if = "Option::is_none")]
    error: Option<&'a str>,
}

fn serialize_decoded_header(
    header: DesktopV2FrameHeader,
    codec_config: Option<DesktopV2CodecConfig>,
) -> String {
    serde_json::to_string(&DecodedDesktopV2Json {
        ok: true,
        codec_name: Some(header.codec.wire_name()),
        payload_len: Some(header.payload_len as usize),
        header: Some(header),
        codec_config,
        error: None,
    })
    .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into())
}

fn serialize_decode_error(msg: String) -> String {
    serde_json::to_string(&DecodedDesktopV2Json {
        ok: false,
        header: None,
        codec_name: None,
        codec_config: None,
        payload_len: None,
        error: Some(msg),
    })
    .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into())
}

/// Pure-Rust helper for `PebbleCoreDecodeDesktopV2`.
/// Parses only the 36-byte header for `VideoFrame` and `StillJpeg` packets without copying
/// the video payload onto the heap.
pub fn decode_desktop_v2_json(bytes: &[u8]) -> String {
    let header = match DesktopV2FrameHeader::parse(bytes) {
        Ok(h) => h,
        Err(e) => return serialize_decode_error(e.to_string()),
    };
    let expected = match V2_FRAME_HEADER_LEN.checked_add(header.payload_len as usize) {
        Some(n) => n,
        None => {
            return serialize_decode_error(format!(
                "packet length mismatch: expected {}, got {}",
                usize::MAX,
                bytes.len()
            ));
        }
    };
    if expected != bytes.len() {
        return serialize_decode_error(format!(
            "packet length mismatch: expected {expected}, got {}",
            bytes.len()
        ));
    }

    let codec_config = if header.msg_type == DesktopV2MsgType::CodecConfig {
        match DesktopV2CodecConfig::parse(&bytes[V2_FRAME_HEADER_LEN..]) {
            Ok(cfg) => Some(cfg),
            Err(e) => return serialize_decode_error(e.to_string()),
        }
    } else {
        None
    };

    serialize_decoded_header(header, codec_config)
}

/// Pure-Rust helper for stateful `PebbleCoreStoreApplyEvent`.
pub fn store_apply_event_json(handle: &ClientStoreHandle, event_json: &str) -> String {
    let envelope: HubEventEnvelope = match serde_json::from_str(event_json) {
        Ok(ev) => ev,
        Err(e) => {
            return serde_json::to_string(&StoreApplyResponseJson {
                ok: false,
                outcome: None,
                mutated_bot_id: None,
                needs_resync: None,
                error: Some(format!("invalid event json: {e}")),
            })
            .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into());
        }
    };

    let mut store = handle.store.lock().unwrap_or_else(|e| e.into_inner());
    let applied = store.apply_event_with_meta(envelope);
    serde_json::to_string(&StoreApplyResponseJson {
        ok: true,
        outcome: Some(applied.outcome),
        mutated_bot_id: applied.mutated_bot_id,
        needs_resync: Some(applied.needs_resync),
        error: None,
    })
    .unwrap_or_else(|_| r#"{"ok":false,"error":"serialize failed"}"#.into())
}

/// Pure-Rust helper for stateful `PebbleCoreStoreSnapshot`.
pub fn store_snapshot_json(handle: &ClientStoreHandle) -> String {
    let store = handle.store.lock().unwrap_or_else(|e| e.into_inner());
    serde_json::to_string(&*store)
        .unwrap_or_else(|_| r#"{"error":"serialize failed"}"#.into())
}

/// Pure-Rust helper for legacy `PebbleCoreReduceEventJson`.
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

/// Structured JSON for `BothubTailscaleStart` (drop-in symbol parity until tsnet bridge is wired).
pub fn tailscale_start_json(
    state_dir: &str,
    _hostname: &str,
    _control_url: &str,
    _auth_key: &str,
) -> String {
    let err = if state_dir.trim().is_empty() {
        "tailscale stateDir is required"
    } else {
        "tailscale tsnet bridge not wired in pebble-core"
    };
    serde_json::to_string(&TailscaleStatusJson {
        state: "error",
        error: Some(err),
    })
    .unwrap_or_else(|_| r#"{"state":"error","error":"serialize failed"}"#.into())
}

/// Structured JSON for `BothubTailscaleStatus`.
pub fn tailscale_status_json(_include_peers: bool) -> String {
    serde_json::to_string(&TailscaleStatusJson {
        state: "disabled",
        error: None,
    })
    .unwrap_or_else(|_| r#"{"state":"disabled"}"#.into())
}

/// Structured JSON for `BothubTailscaleLogout`.
pub fn tailscale_logout_json() -> String {
    serde_json::to_string(&TailscaleStatusJson {
        state: "disabled",
        error: None,
    })
    .unwrap_or_else(|_| r#"{"state":"disabled"}"#.into())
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

/// Drop-in Tailscale start symbol parity with `cmd/libbothub/main.go`.
#[no_mangle]
pub unsafe extern "C" fn BothubTailscaleStart(
    c_state_dir: *const c_char,
    c_hostname: *const c_char,
    c_control_url: *const c_char,
    c_auth_key: *const c_char,
) -> *mut c_char {
    let res = panic::catch_unwind(|| {
        let state_dir = match from_c_str(c_state_dir) {
            Ok(Some(s)) => s,
            Ok(None) => "",
            Err(_) => return r#"{"state":"error","error":"invalid UTF-8 in state_dir"}"#.to_owned(),
        };
        let hostname = match from_c_str(c_hostname) {
            Ok(Some(s)) => s,
            Ok(None) => "",
            Err(_) => return r#"{"state":"error","error":"invalid UTF-8 in hostname"}"#.to_owned(),
        };
        let control_url = match from_c_str(c_control_url) {
            Ok(Some(s)) => s,
            Ok(None) => "",
            Err(_) => {
                return r#"{"state":"error","error":"invalid UTF-8 in control_url"}"#.to_owned()
            }
        };
        let auth_key = match from_c_str(c_auth_key) {
            Ok(Some(s)) => s,
            Ok(None) => "",
            Err(_) => return r#"{"state":"error","error":"invalid UTF-8 in auth_key"}"#.to_owned(),
        };
        tailscale_start_json(state_dir, hostname, control_url, auth_key)
    });
    match res {
        Ok(json) => into_c_string(json),
        Err(_) => into_c_string(
            r#"{"state":"error","error":"panic in BothubTailscaleStart"}"#.to_owned(),
        ),
    }
}

/// Drop-in Tailscale status symbol parity with `cmd/libbothub/main.go`.
#[no_mangle]
pub extern "C" fn BothubTailscaleStatus(include_peers: i32) -> *mut c_char {
    let res = panic::catch_unwind(|| tailscale_status_json(include_peers != 0));
    match res {
        Ok(json) => into_c_string(json),
        Err(_) => into_c_string(
            r#"{"state":"error","error":"panic in BothubTailscaleStatus"}"#.to_owned(),
        ),
    }
}

/// Drop-in Tailscale logout symbol parity with `cmd/libbothub/main.go`.
#[no_mangle]
pub extern "C" fn BothubTailscaleLogout() -> *mut c_char {
    let res = panic::catch_unwind(tailscale_logout_json);
    match res {
        Ok(json) => into_c_string(json),
        Err(_) => into_c_string(
            r#"{"state":"error","error":"panic in BothubTailscaleLogout"}"#.to_owned(),
        ),
    }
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

/// Zero-copy parser for the 36-byte Desktop v2 binary header.
/// Writes directly into `out_hdr` with zero heap allocation.
/// Returns `0` on success, `-1` on null/invalid args, `-2` on truncated header/payload, `-3` on parse error.
#[no_mangle]
pub unsafe extern "C" fn PebbleCoreParseDesktopV2Header(
    data: *const u8,
    len: usize,
    out_hdr: *mut PebbleDesktopV2HeaderC,
) -> i32 {
    let res = panic::catch_unwind(|| {
        if data.is_null() || out_hdr.is_null() || len > MAX_PACKET_BYTES || len > isize::MAX as usize
        {
            return -1;
        }
        if len < V2_FRAME_HEADER_LEN {
            return -2;
        }
        let header_slice = std::slice::from_raw_parts(data, V2_FRAME_HEADER_LEN);
        match DesktopV2FrameHeader::parse(header_slice) {
            Ok(hdr) => {
                let total = match V2_FRAME_HEADER_LEN.checked_add(hdr.payload_len as usize) {
                    Some(n) => n,
                    None => return -2,
                };
                if total > len {
                    return -2;
                }
                std::ptr::write_unaligned(out_hdr, PebbleDesktopV2HeaderC::from(hdr));
                0
            }
            Err(_) => -3,
        }
    });
    res.unwrap_or(-1)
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

/// Allocates a new stateful `ClientStoreHandle` in the generational handle table.
/// Caller must free with `PebbleCoreStoreFree`.
#[no_mangle]
pub extern "C" fn PebbleCoreStoreNew() -> *mut c_void {
    panic::catch_unwind(|| match store_alloc() {
        Some(id) => (id as usize) as *mut c_void,
        None => std::ptr::null_mut(),
    })
    .unwrap_or(std::ptr::null_mut())
}

/// Applies a `HubEventEnvelope` JSON payload to a stateful `ClientStoreHandle`,
/// returning compact JSON `{"ok":true,"outcome":...,"mutatedBotId":...,"needsResync":...}`.
/// Caller must free the returned string with `BothubFreeString`.
#[no_mangle]
pub unsafe extern "C" fn PebbleCoreStoreApplyEvent(
    handle: *mut c_void,
    event_json: *const c_char,
) -> *mut c_char {
    let res = panic::catch_unwind(|| {
        let Some(id) = c_handle_to_id(handle) else {
            return r#"{"ok":false,"error":"null or invalid store handle"}"#.to_owned();
        };
        let Some(store_handle) = store_lookup(id) else {
            return r#"{"ok":false,"error":"stale or unknown store handle"}"#.to_owned();
        };
        let event = match from_c_str(event_json) {
            Ok(Some(s)) => s,
            Ok(None) => "",
            Err(_) => return r#"{"ok":false,"error":"invalid UTF-8 in event_json"}"#.to_owned(),
        };
        store_apply_event_json(&store_handle, event)
    });
    match res {
        Ok(json) => into_c_string(json),
        Err(_) => into_c_string(
            r#"{"ok":false,"error":"panic in PebbleCoreStoreApplyEvent"}"#.to_owned(),
        ),
    }
}

/// Returns the full JSON snapshot of a stateful `ClientStoreHandle`.
/// Caller must free the returned string with `BothubFreeString`.
#[no_mangle]
pub unsafe extern "C" fn PebbleCoreStoreSnapshot(handle: *mut c_void) -> *mut c_char {
    let res = panic::catch_unwind(|| {
        let Some(id) = c_handle_to_id(handle) else {
            return r#"{"error":"null or invalid store handle"}"#.to_owned();
        };
        let Some(store_handle) = store_lookup(id) else {
            return r#"{"error":"stale or unknown store handle"}"#.to_owned();
        };
        store_snapshot_json(&store_handle)
    });
    match res {
        Ok(json) => into_c_string(json),
        Err(_) => {
            into_c_string(r#"{"error":"panic in PebbleCoreStoreSnapshot"}"#.to_owned())
        }
    }
}

/// Frees a `ClientStoreHandle` previously created by `PebbleCoreStoreNew`.
/// Safe to call with NULL, stale handles, or concurrently with active operations.
#[no_mangle]
pub unsafe extern "C" fn PebbleCoreStoreFree(handle: *mut c_void) {
    if let Some(id) = c_handle_to_id(handle) {
        let _ = panic::catch_unwind(|| {
            store_release(id);
        });
    }
}

/// Legacy stateless reducer: reduces a `HubEventEnvelope` JSON payload into a `ClientStore` JSON snapshot.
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
    pub type JLong = i64;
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
    /// - 200: GetByteArrayRegion
    /// - 228: ExceptionCheck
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
        pub _pad3: [*const c_void; 7],
        pub get_byte_array_region:
            unsafe extern "C" fn(*mut *const JniNativeInterface, JByteArray, JSize, JSize, *mut i8),
        pub _pad4: [*const c_void; 27],
        pub exception_check: unsafe extern "C" fn(*mut *const JniNativeInterface) -> JBoolean,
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
    pub unsafe extern "C" fn Java_bothub_tunnel_BothubTunnelModule_nativeTailscaleStart(
        env: JniEnv,
        _obj: JObject,
        j_state_dir: JString,
        j_hostname: JString,
        j_control_url: JString,
        j_auth_key: JString,
    ) -> JString {
        panic::catch_unwind(|| {
            if !env_is_valid(env) {
                return std::ptr::null_mut();
            }
            let Ok(state_dir) = jstring_to_rust(env, j_state_dir) else {
                return std::ptr::null_mut();
            };
            let Ok(hostname) = jstring_to_rust(env, j_hostname) else {
                return std::ptr::null_mut();
            };
            let Ok(control_url) = jstring_to_rust(env, j_control_url) else {
                return std::ptr::null_mut();
            };
            let Ok(auth_key) = jstring_to_rust(env, j_auth_key) else {
                return std::ptr::null_mut();
            };
            let json = tailscale_start_json(&state_dir, &hostname, &control_url, &auth_key);
            rust_to_jstring(env, &json)
        })
        .unwrap_or(std::ptr::null_mut())
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_bothub_tunnel_BothubTunnelModule_nativeTailscaleStatus(
        env: JniEnv,
        _obj: JObject,
        include_peers: JBoolean,
    ) -> JString {
        panic::catch_unwind(|| {
            if !env_is_valid(env) {
                return std::ptr::null_mut();
            }
            let json = tailscale_status_json(include_peers != 0);
            rust_to_jstring(env, &json)
        })
        .unwrap_or(std::ptr::null_mut())
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_bothub_tunnel_BothubTunnelModule_nativeTailscaleLogout(
        env: JniEnv,
        _obj: JObject,
    ) -> JString {
        panic::catch_unwind(|| {
            if !env_is_valid(env) {
                return std::ptr::null_mut();
            }
            let json = tailscale_logout_json();
            rust_to_jstring(env, &json)
        })
        .unwrap_or(std::ptr::null_mut())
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
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeStoreNew(
        _env: JniEnv,
        _obj: JObject,
    ) -> JLong {
        panic::catch_unwind(|| store_alloc().map(|id| id as JLong).unwrap_or(0)).unwrap_or(0)
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeStoreApplyEvent(
        env: JniEnv,
        _obj: JObject,
        handle: JLong,
        j_event: JString,
    ) -> JString {
        panic::catch_unwind(|| {
            if !env_is_valid(env) {
                return std::ptr::null_mut();
            }
            let Ok(id) = u32::try_from(handle) else {
                return rust_to_jstring(env, r#"{"ok":false,"error":"null or invalid store handle"}"#);
            };
            let Some(store_handle) = store_lookup(id) else {
                return rust_to_jstring(env, r#"{"ok":false,"error":"stale or unknown store handle"}"#);
            };
            let Ok(event) = jstring_to_rust(env, j_event) else {
                return std::ptr::null_mut();
            };
            let json = store_apply_event_json(&store_handle, &event);
            rust_to_jstring(env, &json)
        })
        .unwrap_or(std::ptr::null_mut())
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeStoreSnapshot(
        env: JniEnv,
        _obj: JObject,
        handle: JLong,
    ) -> JString {
        panic::catch_unwind(|| {
            if !env_is_valid(env) {
                return std::ptr::null_mut();
            }
            let Ok(id) = u32::try_from(handle) else {
                return rust_to_jstring(env, r#"{"error":"null or invalid store handle"}"#);
            };
            let Some(store_handle) = store_lookup(id) else {
                return rust_to_jstring(env, r#"{"error":"stale or unknown store handle"}"#);
            };
            let json = store_snapshot_json(&store_handle);
            rust_to_jstring(env, &json)
        })
        .unwrap_or(std::ptr::null_mut())
    }

    #[no_mangle]
    pub unsafe extern "C" fn Java_ai_pebble_android_core_PebbleCoreBridge_nativeStoreFree(
        _env: JniEnv,
        _obj: JObject,
        handle: JLong,
    ) {
        if let Ok(id) = u32::try_from(handle) {
            let _ = panic::catch_unwind(|| {
                store_release(id);
            });
        }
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

    /// Zero-payload-copy JNI Desktop v2 decoder: reads only the 36-byte header via
    /// `GetByteArrayRegion` into a stack `[u8; 36]` for `VideoFrame` / `StillJpeg` packets,
    /// avoiding copying the entire video frame payload onto the heap.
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
            if len_usize < V2_FRAME_HEADER_LEN {
                let json = serialize_decode_error(format!(
                    "truncated header: got {len_usize} bytes, need {V2_FRAME_HEADER_LEN}"
                ));
                return rust_to_jstring(env, &json);
            }

            // Read ONLY the 36-byte header into a stack buffer.
            let mut hdr_buf = [0u8; V2_FRAME_HEADER_LEN];
            (table.get_byte_array_region)(
                env,
                j_bytes,
                0,
                V2_FRAME_HEADER_LEN as JSize,
                hdr_buf.as_mut_ptr() as *mut i8,
            );
            if (table.exception_check)(env) != 0 {
                return std::ptr::null_mut();
            }
            let header = match DesktopV2FrameHeader::parse(&hdr_buf) {
                Ok(h) => h,
                Err(e) => return rust_to_jstring(env, &serialize_decode_error(e.to_string())),
            };
            let expected = match V2_FRAME_HEADER_LEN.checked_add(header.payload_len as usize) {
                Some(n) => n,
                None => {
                    return rust_to_jstring(
                        env,
                        &serialize_decode_error(format!(
                            "packet length mismatch: expected {}, got {len_usize}",
                            usize::MAX
                        )),
                    );
                }
            };
            if expected != len_usize {
                return rust_to_jstring(
                    env,
                    &serialize_decode_error(format!(
                        "packet length mismatch: expected {expected}, got {len_usize}"
                    )),
                );
            }

            let codec_config = if header.msg_type == DesktopV2MsgType::CodecConfig {
                let payload_len = header.payload_len as usize;
                let mut cfg_buf = vec![0u8; payload_len];
                if payload_len > 0 {
                    (table.get_byte_array_region)(
                        env,
                        j_bytes,
                        V2_FRAME_HEADER_LEN as JSize,
                        payload_len as JSize,
                        cfg_buf.as_mut_ptr() as *mut i8,
                    );
                    if (table.exception_check)(env) != 0 {
                        return std::ptr::null_mut();
                    }
                }
                match DesktopV2CodecConfig::parse(&cfg_buf) {
                    Ok(cfg) => Some(cfg),
                    Err(e) => {
                        return rust_to_jstring(env, &serialize_decode_error(e.to_string()));
                    }
                }
            } else {
                None
            };

            let json = serialize_decoded_header(header, codec_config);
            rust_to_jstring(env, &json)
        })
        .unwrap_or(std::ptr::null_mut())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::desktop_v2::{DesktopV2Codec, DesktopV2Flags, DesktopV2Packet, V2_WIRE_VERSION};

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
    fn ffi_decode_desktop_v2_roundtrip_zero_copy_header_and_oversized_guard() {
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
                logical_x: -10,
                logical_y: 20,
            },
            payload: vec![1, 2, 3, 4],
        };
        let wire = pkt.encode();
        unsafe {
            // Zero-copy C struct header parse
            let mut hdr_c = std::mem::zeroed::<PebbleDesktopV2HeaderC>();
            assert_eq!(
                PebbleCoreParseDesktopV2Header(wire.as_ptr(), wire.len(), &mut hdr_c),
                0
            );
            assert_eq!(hdr_c.ver, V2_WIRE_VERSION);
            assert_eq!(hdr_c.msg_type, DesktopV2MsgType::VideoFrame as u8);
            assert_eq!(hdr_c.codec, DesktopV2Codec::H264 as u8);
            assert_eq!(hdr_c.seq, 11);
            assert_eq!(hdr_c.payload_len, 4);
            assert_eq!(hdr_c.logical_x, -10);
            assert_eq!(hdr_c.logical_y, 20);
            // Unaligned output pointer must succeed cleanly via write_unaligned
            let mut unaligned_buf = [0u8; std::mem::size_of::<PebbleDesktopV2HeaderC>() + 8];
            let unaligned_ptr = unaligned_buf.as_mut_ptr().add(1) as *mut PebbleDesktopV2HeaderC;
            assert_eq!(
                PebbleCoreParseDesktopV2Header(wire.as_ptr(), wire.len(), unaligned_ptr),
                0
            );
            let hdr_unaligned = std::ptr::read_unaligned(unaligned_ptr);
            assert_eq!(hdr_unaligned, hdr_c);

            // Truncated header returns -2
            assert_eq!(PebbleCoreParseDesktopV2Header(wire.as_ptr(), 10, &mut hdr_c), -2);
            // Header claims 4-byte payload but caller only passes 36 bytes -> -2
            assert_eq!(
                PebbleCoreParseDesktopV2Header(wire.as_ptr(), V2_FRAME_HEADER_LEN, &mut hdr_c),
                -2
            );
            // Null output returns -1
            assert_eq!(
                PebbleCoreParseDesktopV2Header(wire.as_ptr(), wire.len(), std::ptr::null_mut()),
                -1
            );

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
    fn ffi_stateful_store_handle_lifecycle_and_compact_apply() {
        unsafe {
            let handle = PebbleCoreStoreNew();
            assert!(!handle.is_null());

            let ev = CString::new(
                r#"{"seq":1,"event":"bot_created","payload":{"id":"b1","name":"PebbleBot 🚀","busy":false}}"#,
            )
            .unwrap();
            let ptr = PebbleCoreStoreApplyEvent(handle, ev.as_ptr());
            let json = CStr::from_ptr(ptr).to_str().unwrap().to_owned();
            BothubFreeString(ptr);
            let v: serde_json::Value = serde_json::from_str(&json).unwrap();
            assert_eq!(v["ok"], true);
            assert_eq!(v["outcome"]["status"], "applied");
            assert_eq!(v["mutatedBotId"], "b1");
            assert_eq!(v["needsResync"], false);
            assert!(v.get("state").is_none(), "compact apply must not serialize full state");

            let snap_ptr = PebbleCoreStoreSnapshot(handle);
            let snap_json = CStr::from_ptr(snap_ptr).to_str().unwrap().to_owned();
            BothubFreeString(snap_ptr);
            let snap: serde_json::Value = serde_json::from_str(&snap_json).unwrap();
            assert_eq!(snap["bots"]["b1"]["name"], "PebbleBot 🚀");

            PebbleCoreStoreFree(handle);
            // Double-free and use-after-free must fail closed without UB
            PebbleCoreStoreFree(handle);
            PebbleCoreStoreFree(std::ptr::null_mut());
            let uaf_ptr = PebbleCoreStoreApplyEvent(handle, ev.as_ptr());
            let uaf_json = CStr::from_ptr(uaf_ptr).to_str().unwrap().to_owned();
            BothubFreeString(uaf_ptr);
            let uaf_v: serde_json::Value = serde_json::from_str(&uaf_json).unwrap();
            assert_eq!(uaf_v["ok"], false);
            let uaf_snap = PebbleCoreStoreSnapshot(handle);
            let uaf_snap_json = CStr::from_ptr(uaf_snap).to_str().unwrap().to_owned();
            BothubFreeString(uaf_snap);
            assert!(uaf_snap_json.contains("stale or unknown"));
        }
    }

    #[test]
    fn ffi_store_concurrent_apply_and_free_has_no_uaf() {
        let handle_raw = PebbleCoreStoreNew() as usize;
        assert_ne!(handle_raw, 0);
        let handles: Vec<_> = (0..4)
            .map(|t| {
                std::thread::spawn(move || {
                    let ev = CString::new(format!(
                        r#"{{"seq":{},"event":"bot_created","payload":{{"id":"b{}","name":"Bot","busy":false}}}}"#,
                        t + 1,
                        t
                    ))
                    .unwrap();
                    for _ in 0..50 {
                        unsafe {
                            let ptr = PebbleCoreStoreApplyEvent(handle_raw as *mut c_void, ev.as_ptr());
                            assert!(!ptr.is_null());
                            BothubFreeString(ptr);
                        }
                    }
                })
            })
            .collect();
        unsafe {
            PebbleCoreStoreFree(handle_raw as *mut c_void);
            PebbleCoreStoreFree(handle_raw as *mut c_void);
        }
        for th in handles {
            th.join().unwrap();
        }
    }

    #[test]
    fn ffi_tailscale_symbol_parity() {
        unsafe {
            let dir = CString::new("/tmp/ts-state").unwrap();
            let host = CString::new("pebble-test").unwrap();
            let p_start = BothubTailscaleStart(
                dir.as_ptr(),
                host.as_ptr(),
                std::ptr::null(),
                std::ptr::null(),
            );
            let s_start = CStr::from_ptr(p_start).to_str().unwrap().to_owned();
            BothubFreeString(p_start);
            let v_start: serde_json::Value = serde_json::from_str(&s_start).unwrap();
            assert_eq!(v_start["state"], "error");
            assert!(v_start["error"].as_str().unwrap().contains("not wired"));

            let p_status = BothubTailscaleStatus(1);
            let s_status = CStr::from_ptr(p_status).to_str().unwrap().to_owned();
            BothubFreeString(p_status);
            let v_status: serde_json::Value = serde_json::from_str(&s_status).unwrap();
            assert_eq!(v_status["state"], "disabled");

            let p_logout = BothubTailscaleLogout();
            let s_logout = CStr::from_ptr(p_logout).to_str().unwrap().to_owned();
            BothubFreeString(p_logout);
            let v_logout: serde_json::Value = serde_json::from_str(&s_logout).unwrap();
            assert_eq!(v_logout["state"], "disabled");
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
        let _test_guard = tunnel::GLOBAL_TUNNEL_TEST_LOCK
            .lock()
            .unwrap_or_else(|e| e.into_inner());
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
    fn jni_vtable_offsets_store_tailscale_and_zero_copy_video_decode() {
        use android_jni::*;
        use std::ffi::c_void;
        use std::mem::{offset_of, size_of};
        use std::sync::atomic::{AtomicUsize, Ordering};

        static REGION_BYTES_COPIED: AtomicUsize = AtomicUsize::new(0);
        REGION_BYTES_COPIED.store(0, Ordering::SeqCst);

        let ptr_sz = size_of::<*const c_void>();
        assert_eq!(offset_of!(JniNativeInterface, new_string), 163 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, get_string_length), 164 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, get_string_chars), 165 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, release_string_chars), 166 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, get_array_length), 171 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, get_byte_array_elements), 184 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, release_byte_array_elements), 192 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, get_byte_array_region), 200 * ptr_sz);
        assert_eq!(offset_of!(JniNativeInterface, exception_check), 228 * ptr_sz);

        static PENDING_EXCEPTION: std::sync::atomic::AtomicBool =
            std::sync::atomic::AtomicBool::new(false);
        PENDING_EXCEPTION.store(false, Ordering::SeqCst);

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
            a: JByteArray,
        ) -> JSize {
            (*(a as *const Vec<u8>)).len() as JSize
        }
        unsafe extern "C" fn mock_get_bytes(
            _env: *mut *const JniNativeInterface,
            _a: JByteArray,
            _is_copy: *mut JBoolean,
        ) -> *mut i8 {
            panic!("GetByteArrayElements must NOT be called for VideoFrame!");
        }
        unsafe extern "C" fn mock_rel_bytes(
            _env: *mut *const JniNativeInterface,
            _a: JByteArray,
            _e: *mut i8,
            _m: i32,
        ) {
        }
        unsafe extern "C" fn mock_get_region(
            _env: *mut *const JniNativeInterface,
            a: JByteArray,
            start: JSize,
            len: JSize,
            buf: *mut i8,
        ) {
            let src = &*(a as *const Vec<u8>);
            let s = start as usize;
            let l = len as usize;
            REGION_BYTES_COPIED.fetch_add(l, Ordering::SeqCst);
            std::ptr::copy_nonoverlapping(src[s..s + l].as_ptr(), buf as *mut u8, l);
        }
        unsafe extern "C" fn mock_exception_check(_env: *mut *const JniNativeInterface) -> JBoolean {
            u8::from(PENDING_EXCEPTION.load(Ordering::SeqCst))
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
            _pad3: [std::ptr::null(); 7],
            get_byte_array_region: mock_get_region,
            _pad4: [std::ptr::null(); 27],
            exception_check: mock_exception_check,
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

            // Legacy reduce UTF-16 emoji roundtrip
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

            // Stateful JNI store
            let handle =
                Java_ai_pebble_android_core_PebbleCoreBridge_nativeStoreNew(env, std::ptr::null_mut());
            assert_ne!(handle, 0);
            let apply_jstr = Java_ai_pebble_android_core_PebbleCoreBridge_nativeStoreApplyEvent(
                env,
                std::ptr::null_mut(),
                handle,
                j_ev,
            );
            let apply_vec = Box::from_raw(apply_jstr as *mut Vec<u16>);
            let apply_str = String::from_utf16(&apply_vec).unwrap();
            let av: serde_json::Value = serde_json::from_str(&apply_str).unwrap();
            assert_eq!(av["ok"], true);
            assert_eq!(av["mutatedBotId"], "b1");

            let snap_jstr = Java_ai_pebble_android_core_PebbleCoreBridge_nativeStoreSnapshot(
                env,
                std::ptr::null_mut(),
                handle,
            );
            let snap_vec = Box::from_raw(snap_jstr as *mut Vec<u16>);
            let snap_str = String::from_utf16(&snap_vec).unwrap();
            assert!(snap_str.contains("Emoji 🚀🎉"));
            Java_ai_pebble_android_core_PebbleCoreBridge_nativeStoreFree(
                env,
                std::ptr::null_mut(),
                handle,
            );

            // Zero-copy VideoFrame decode over JNI (only 36 bytes read via GetByteArrayRegion)
            let pkt = DesktopV2Packet {
                header: DesktopV2FrameHeader {
                    ver: V2_WIRE_VERSION,
                    msg_type: DesktopV2MsgType::VideoFrame,
                    codec: DesktopV2Codec::Hevc,
                    flags: DesktopV2Flags::KEY,
                    stream_epoch: 1,
                    reserved: 0,
                    pts_us: 1000,
                    seq: 7,
                    payload_len: 1024,
                    width: 1920,
                    height: 1080,
                    logical_w: 1920,
                    logical_h: 1080,
                    logical_x: 0,
                    logical_y: 0,
                },
                payload: vec![0xAA; 1024],
            };
            let j_pkt = Box::into_raw(Box::new(pkt.encode())) as JByteArray;
            let dec_jstr = Java_ai_pebble_android_core_PebbleCoreBridge_nativeDecodeDesktopV2(
                env,
                std::ptr::null_mut(),
                j_pkt,
            );
            let dec_vec = Box::from_raw(dec_jstr as *mut Vec<u16>);
            let dec_str = String::from_utf16(&dec_vec).unwrap();
            let dv: serde_json::Value = serde_json::from_str(&dec_str).unwrap();
            assert_eq!(dv["ok"], true);
            assert_eq!(dv["codecName"], "hevc");
            assert_eq!(dv["payloadLen"], 1024);
            assert_eq!(
                REGION_BYTES_COPIED.load(Ordering::SeqCst),
                V2_FRAME_HEADER_LEN,
                "VideoFrame JNI decode must only copy the 36-byte header"
            );
            // Pending JNI exception after GetByteArrayRegion must abort cleanly (return null)
            PENDING_EXCEPTION.store(true, Ordering::SeqCst);
            let exc_jstr = Java_ai_pebble_android_core_PebbleCoreBridge_nativeDecodeDesktopV2(
                env,
                std::ptr::null_mut(),
                j_pkt,
            );
            assert!(exc_jstr.is_null());
            PENDING_EXCEPTION.store(false, Ordering::SeqCst);

            let _ = Box::from_raw(j_pkt as *mut Vec<u8>);

            // JNI Tailscale status parity
            let ts_jstr = Java_bothub_tunnel_BothubTunnelModule_nativeTailscaleStatus(
                env,
                std::ptr::null_mut(),
                0,
            );
            let ts_vec = Box::from_raw(ts_jstr as *mut Vec<u16>);
            let ts_str = String::from_utf16(&ts_vec).unwrap();
            assert!(ts_str.contains("\"disabled\""));

            let _ = Box::from_raw(j_ev as *mut Vec<u16>);
        }
    }
}
