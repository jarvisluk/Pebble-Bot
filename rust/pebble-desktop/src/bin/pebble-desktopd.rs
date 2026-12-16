use std::collections::HashMap;
use std::ffi::c_void;
use std::io::Read;
use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt, PermissionsExt};
use std::os::unix::io::AsRawFd;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::{SystemTime, UNIX_EPOCH};

use base64::engine::general_purpose::STANDARD as BASE64;
use base64::Engine;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tokio::io::{AsyncBufRead, AsyncBufReadExt, AsyncReadExt, AsyncWriteExt, BufReader};
use tokio::net::{UnixListener, UnixStream};
use tokio::signal::unix::{signal, SignalKind};
use tokio::sync::{watch, Mutex, Semaphore};

use pebble_desktop::h264::{
    fragment_annex_b_to_v2, AnnexBSplitter, FrameMeta, NaluSummary,
};
use pebble_desktop::platform::{self, HidInputEvent};
use pebble_desktop::qos::{QoSController, QoSStepInput, TransportClass};

const MAX_REQUEST_LINE_BYTES: usize = 16 * 1024 * 1024;
const MAX_ANNEX_B_B64_LEN: usize = 12 * 1024 * 1024;
const MAX_BINARY_FRAME_BYTES: usize = 16 * 1024 * 1024;
const MAX_PREAUTH_TOKEN_BYTES: usize = 4096;
const MAX_CONCURRENT_CONNECTIONS: usize = 64;
const MAX_QOS_SESSIONS: usize = 64;
const CONNECTION_IO_TIMEOUT: std::time::Duration = std::time::Duration::from_secs(15);

const PBV1_MAGIC: [u8; 4] = *b"PBV1";
const PBV1_STATUS_OK: u8 = 0x00;
const PBV1_STATUS_ERR: u8 = 0x01;
const PBV1_META_LEN: usize = 29;
const PBV1_FLAG_EMIT_CONFIG: u8 = 0x01;
const PBV1_FLAG_IS_HEVC: u8 = 0x02;
const PBV1_FLAG_AVCC_MODE: u8 = 0x04;

const AUTH_TOKEN_ENV: &str = "PEBBLE_DESKTOPD_AUTH_TOKEN";

#[cfg(target_os = "macos")]
type ModeT = u16;
#[cfg(not(target_os = "macos"))]
type ModeT = u32;

extern "C" {
    fn geteuid() -> u32;
    fn umask(mask: ModeT) -> ModeT;
    #[cfg(any(
        target_os = "macos",
        target_os = "freebsd",
        target_os = "openbsd",
        target_os = "netbsd"
    ))]
    fn getpeereid(fd: i32, euid: *mut u32, egid: *mut u32) -> i32;
    fn getsockopt(
        socket: i32,
        level: i32,
        option_name: i32,
        option_value: *mut c_void,
        option_len: *mut u32,
    ) -> i32;
}

struct UmaskGuard {
    prev: ModeT,
}

impl UmaskGuard {
    fn restrict_owner_only() -> Self {
        let prev = unsafe { umask(0o177) };
        Self { prev }
    }
}

impl Drop for UmaskGuard {
    fn drop(&mut self) {
        unsafe {
            umask(self.prev);
        }
    }
}

fn current_euid() -> u32 {
    unsafe { geteuid() }
}

fn constant_time_eq(a: &[u8], b: &[u8]) -> bool {
    if a.len() != b.len() {
        return false;
    }
    let mut diff = 0u8;
    for (&x, &y) in a.iter().zip(b.iter()) {
        diff |= std::hint::black_box(x ^ y);
    }
    std::hint::black_box(diff) == 0
}

fn generate_random_hex_token() -> Result<String, String> {
    let mut buf = [0u8; 32];
    let mut f = std::fs::File::open("/dev/urandom")
        .map_err(|e| format!("failed to open /dev/urandom: {e}"))?;
    f.read_exact(&mut buf)
        .map_err(|e| format!("failed to read random token bytes: {e}"))?;
    let mut hex = String::with_capacity(64);
    for b in buf {
        hex.push_str(&format!("{b:02x}"));
    }
    Ok(hex)
}

#[cfg(any(
    target_os = "macos",
    target_os = "freebsd",
    target_os = "openbsd",
    target_os = "netbsd"
))]
fn verify_peer_credentials(stream: &UnixStream, allowed_pid: Option<u32>) -> Result<(), String> {
    let fd = stream.as_raw_fd();
    let mut peer_uid: u32 = u32::MAX;
    let mut peer_gid: u32 = u32::MAX;
    let rc = unsafe { getpeereid(fd, &mut peer_uid, &mut peer_gid) };
    if rc != 0 {
        return Err(format!(
            "getpeereid failed: {}",
            std::io::Error::last_os_error()
        ));
    }
    let my_uid = current_euid();
    if peer_uid != my_uid {
        return Err(format!(
            "peer UID {peer_uid} does not match daemon UID {my_uid}"
        ));
    }
    if let Some(want_pid) = allowed_pid {
        #[cfg(target_os = "macos")]
        {
            const SOL_LOCAL: i32 = 0;
            const LOCAL_PEERPID: i32 = 0x002;
            let mut peer_pid: i32 = -1;
            let mut len: u32 = std::mem::size_of::<i32>() as u32;
            let rc = unsafe {
                getsockopt(
                    fd,
                    SOL_LOCAL,
                    LOCAL_PEERPID,
                    (&mut peer_pid as *mut i32).cast::<c_void>(),
                    &mut len,
                )
            };
            if rc != 0 {
                return Err(format!(
                    "getsockopt(LOCAL_PEERPID) failed: {}",
                    std::io::Error::last_os_error()
                ));
            }
            if peer_pid <= 0 || peer_pid as u32 != want_pid {
                return Err(format!(
                    "peer PID {peer_pid} does not match allowed PID {want_pid}"
                ));
            }
        }
        #[cfg(not(target_os = "macos"))]
        {
            let _ = want_pid;
            return Err(
                "allowed_peer_pid via LOCAL_PEERPID is only supported on macOS and Linux".into(),
            );
        }
    }
    Ok(())
}

#[cfg(target_os = "linux")]
fn verify_peer_credentials(stream: &UnixStream, allowed_pid: Option<u32>) -> Result<(), String> {
    #[repr(C)]
    struct UCred {
        pid: i32,
        uid: u32,
        gid: u32,
    }
    const SOL_SOCKET: i32 = 1;
    const SO_PEERCRED: i32 = 17;
    let fd = stream.as_raw_fd();
    let mut cred = UCred {
        pid: -1,
        uid: u32::MAX,
        gid: u32::MAX,
    };
    let mut len: u32 = std::mem::size_of::<UCred>() as u32;
    let rc = unsafe {
        getsockopt(
            fd,
            SOL_SOCKET,
            SO_PEERCRED,
            (&mut cred as *mut UCred).cast::<c_void>(),
            &mut len,
        )
    };
    if rc != 0 {
        return Err(format!(
            "getsockopt(SO_PEERCRED) failed: {}",
            std::io::Error::last_os_error()
        ));
    }
    let my_uid = current_euid();
    if cred.uid != my_uid {
        return Err(format!(
            "peer UID {} does not match daemon UID {my_uid}",
            cred.uid
        ));
    }
    if let Some(want_pid) = allowed_pid {
        if cred.pid <= 0 || cred.pid as u32 != want_pid {
            return Err(format!(
                "peer PID {} does not match allowed PID {want_pid}",
                cred.pid
            ));
        }
    }
    Ok(())
}

fn ensure_secure_parent_dir(parent: &Path) -> Result<(), String> {
    if parent.as_os_str().is_empty() {
        return Ok(());
    }
    let my_uid = current_euid();
    if !parent.exists() {
        std::fs::DirBuilder::new()
            .recursive(true)
            .mode(0o700)
            .create(parent)
            .map_err(|e| format!("failed to create socket parent dir {}: {e}", parent.display()))?;
        std::fs::set_permissions(parent, std::fs::Permissions::from_mode(0o700))
            .map_err(|e| format!("failed to chmod 0700 on {}: {e}", parent.display()))?;
        return Ok(());
    }
    let meta = std::fs::symlink_metadata(parent)
        .map_err(|e| format!("failed to stat socket parent dir {}: {e}", parent.display()))?;
    if meta.file_type().is_symlink() {
        return Err(format!(
            "refusing to bind inside symlinked parent dir {}",
            parent.display()
        ));
    }
    if meta.uid() != my_uid {
        return Err(format!(
            "socket parent dir {} is owned by UID {}, expected {my_uid}",
            parent.display(),
            meta.uid()
        ));
    }
    let mode = meta.mode() & 0o777;
    if (mode & 0o077) != 0 {
        return Err(format!(
            "socket parent dir {} has insecure permissions {:04o}; expected 0700",
            parent.display(),
            mode
        ));
    }
    Ok(())
}

fn bind_secure_std_unix_listener(
    socket_path: &Path,
) -> Result<std::os::unix::net::UnixListener, String> {
    if let Some(parent) = socket_path.parent() {
        ensure_secure_parent_dir(parent)?;
    }
    if socket_path.exists() {
        let _ = std::fs::remove_file(socket_path);
    }
    let listener = {
        let _umask_guard = UmaskGuard::restrict_owner_only();
        std::os::unix::net::UnixListener::bind(socket_path)
            .map_err(|e| format!("failed to bind unix socket {}: {e}", socket_path.display()))?
    };
    if let Err(e) = std::fs::set_permissions(socket_path, std::fs::Permissions::from_mode(0o600)) {
        let _ = std::fs::remove_file(socket_path);
        return Err(format!(
            "failed to chmod 0600 on socket {}: {e}",
            socket_path.display()
        ));
    }
    if let Err(e) = listener.set_nonblocking(true) {
        let _ = std::fs::remove_file(socket_path);
        return Err(format!(
            "failed to set nonblocking on socket {}: {e}",
            socket_path.display()
        ));
    }
    Ok(listener)
}

#[derive(Debug, Deserialize)]
struct RpcRequest {
    #[serde(default)]
    id: Value,
    #[serde(default)]
    auth_token: Option<String>,
    method: String,
    #[serde(default)]
    params: Value,
}

#[derive(Debug)]
struct RpcReply {
    #[cfg_attr(not(test), allow(dead_code))]
    ok: bool,
    bytes: Vec<u8>,
}

impl RpcReply {
    fn ok_serialized<T: Serialize>(id: &Value, value: &T) -> Self {
        #[derive(Serialize)]
        struct WireOk<'a, T: Serialize> {
            id: &'a Value,
            ok: bool,
            result: &'a T,
        }
        match serde_json::to_vec(&WireOk {
            id,
            ok: true,
            result: value,
        }) {
            Ok(mut bytes) => {
                bytes.push(b'\n');
                Self { ok: true, bytes }
            }
            Err(e) => Self::err(id, format!("result serialization error: {e}")),
        }
    }

    fn err(id: &Value, message: impl Into<String>) -> Self {
        #[derive(Serialize)]
        struct WireErr<'a> {
            id: &'a Value,
            ok: bool,
            error: String,
        }
        let msg = message.into();
        let mut bytes = serde_json::to_vec(&WireErr {
            id,
            ok: false,
            error: msg,
        })
        .unwrap_or_else(|_| {
            b"{\"id\":null,\"ok\":false,\"error\":\"serialization error\"}".to_vec()
        });
        bytes.push(b'\n');
        Self { ok: false, bytes }
    }
}

#[derive(Debug, Deserialize)]
struct FragmentNaluParams {
    annex_b_b64: String,
    #[serde(default)]
    mtu: usize,
    #[serde(default = "default_epoch")]
    epoch: u16,
    #[serde(default = "default_seq")]
    seq: u32,
    #[serde(default)]
    pts_us: u64,
    #[serde(default)]
    width: u16,
    #[serde(default)]
    height: u16,
    #[serde(default)]
    logical_w: u16,
    #[serde(default)]
    logical_h: u16,
    #[serde(default)]
    logical_x: i16,
    #[serde(default)]
    logical_y: i16,
    #[serde(default = "default_emit_config")]
    emit_config: bool,
    #[serde(default)]
    is_hevc: bool,
    #[serde(default)]
    avcc_mode: bool,
}

fn default_epoch() -> u16 {
    1
}
fn default_seq() -> u32 {
    1
}
fn default_emit_config() -> bool {
    true
}

#[derive(Debug, Serialize)]
struct FragmentPacketDto {
    seq: u32,
    msg_type: u8,
    codec: u8,
    flags: u8,
    nal_type: u8,
    is_keyframe: bool,
    fragment_index: usize,
    fragment_count: usize,
    payload_len: usize,
    wire_b64: String,
}

#[derive(Debug, Serialize)]
struct FragmentNaluResult {
    nalus: Vec<NaluSummary>,
    codec_string: Option<String>,
    packets: Vec<FragmentPacketDto>,
}

#[derive(Debug, Deserialize)]
struct QoSStepParams {
    #[serde(default)]
    session_id: Option<String>,
    #[serde(default)]
    reset: bool,
    #[serde(default)]
    transport: Option<TransportClass>,
    #[serde(default)]
    requested_preset: Option<String>,
    #[serde(default)]
    max_viewport_dim: Option<u32>,
    #[serde(flatten)]
    input: QoSStepInput,
}

struct QoSSessionStore {
    sessions: HashMap<String, (u64, QoSController)>,
    access_counter: u64,
}

impl QoSSessionStore {
    fn new() -> Self {
        Self {
            sessions: HashMap::new(),
            access_counter: 0,
        }
    }

    fn get_or_init_mut(
        &mut self,
        session_id: &str,
        reset: bool,
        transport: Option<TransportClass>,
        requested_preset: Option<&str>,
        max_viewport_dim: Option<u32>,
        now_ms: u64,
    ) -> &mut QoSController {
        self.access_counter = self.access_counter.wrapping_add(1);
        let tick = self.access_counter;

        if reset || !self.sessions.contains_key(session_id) {
            if !self.sessions.contains_key(session_id) && self.sessions.len() >= MAX_QOS_SESSIONS {
                if let Some(oldest_key) = self
                    .sessions
                    .iter()
                    .min_by_key(|(_, (last_tick, _))| *last_tick)
                    .map(|(k, _)| k.clone())
                {
                    self.sessions.remove(&oldest_key);
                }
            }
            let ctrl = QoSController::new(
                transport.unwrap_or_default(),
                requested_preset.or(Some("auto")),
                max_viewport_dim.unwrap_or(1920),
                if now_ms == 0 { now_millis() } else { now_ms },
            );
            self.sessions.insert(session_id.to_string(), (tick, ctrl));
        }

        let entry = self.sessions.get_mut(session_id).expect("session just inserted");
        entry.0 = tick;
        &mut entry.1
    }
}

struct DaemonState {
    auth_token: Option<Vec<u8>>,
    allowed_peer_pid: Option<u32>,
    qos_sessions: Mutex<QoSSessionStore>,
    shutdown_tx: watch::Sender<bool>,
}

impl DaemonState {
    fn verify_token(&self, provided: Option<&[u8]>) -> bool {
        match &self.auth_token {
            None => true,
            Some(expected) => match provided {
                Some(got) => constant_time_eq(expected, got),
                None => false,
            },
        }
    }
}

fn now_millis() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

#[derive(Debug)]
struct CliConfig {
    socket_path: PathBuf,
    auth_token_file: Option<PathBuf>,
    allowed_peer_pid: Option<u32>,
    no_auth: bool,
}

fn parse_cli_args<I: IntoIterator<Item = String>>(iter: I) -> Result<CliConfig, String> {
    let mut socket_path: Option<PathBuf> = None;
    let mut auth_token_file: Option<PathBuf> = None;
    let mut allowed_peer_pid: Option<u32> = None;
    let mut no_auth = false;

    let mut args = iter.into_iter();
    while let Some(arg) = args.next() {
        match arg.as_str() {
            "--socket" | "-s" => {
                let val = args
                    .next()
                    .ok_or_else(|| "missing value after --socket".to_string())?;
                socket_path = Some(PathBuf::from(val));
            }
            "--auth-token-file" => {
                let val = args
                    .next()
                    .ok_or_else(|| "missing value after --auth-token-file".to_string())?;
                auth_token_file = Some(PathBuf::from(val));
            }
            "--allowed-peer-pid" => {
                let val = args
                    .next()
                    .ok_or_else(|| "missing value after --allowed-peer-pid".to_string())?;
                let pid: u32 = val
                    .parse()
                    .map_err(|_| format!("invalid --allowed-peer-pid value: {val}"))?;
                allowed_peer_pid = Some(pid);
            }
            "--no-auth" => {
                no_auth = true;
            }
            "--auth-token" => {
                return Err(
                    "passing --auth-token on the CLI is forbidden (leaks in ps); use PEBBLE_DESKTOPD_AUTH_TOKEN env var or --auth-token-file".into(),
                );
            }
            "--help" | "-h" => {
                return Err(
                    "usage: pebble-desktopd --socket <unix-socket-path> [--auth-token-file <path>] [--allowed-peer-pid <pid>]".into(),
                );
            }
            other => {
                if let Some(stripped) = other.strip_prefix("--socket=") {
                    socket_path = Some(PathBuf::from(stripped));
                } else if let Some(stripped) = other.strip_prefix("--auth-token-file=") {
                    auth_token_file = Some(PathBuf::from(stripped));
                } else if let Some(stripped) = other.strip_prefix("--allowed-peer-pid=") {
                    let pid: u32 = stripped
                        .parse()
                        .map_err(|_| format!("invalid --allowed-peer-pid value: {stripped}"))?;
                    allowed_peer_pid = Some(pid);
                } else if other.starts_with("--auth-token=") {
                    return Err(
                        "passing --auth-token on the CLI is forbidden (leaks in ps); use PEBBLE_DESKTOPD_AUTH_TOKEN env var or --auth-token-file".into(),
                    );
                } else {
                    return Err(format!("unknown argument: {other}"));
                }
            }
        }
    }

    let socket_path =
        socket_path.ok_or_else(|| "missing required argument: --socket <path>".to_string())?;
    Ok(CliConfig {
        socket_path,
        auth_token_file,
        allowed_peer_pid,
        no_auth,
    })
}

fn load_or_generate_auth_token(cfg: &CliConfig) -> Result<Option<Vec<u8>>, String> {
    if cfg.no_auth {
        return Ok(None);
    }
    if let Some(path) = &cfg.auth_token_file {
        if let Some(parent) = path.parent() {
            ensure_secure_parent_dir(parent)?;
        }
        if let Ok(meta) = std::fs::symlink_metadata(path) {
            if meta.file_type().is_symlink() {
                return Err(format!(
                    "refusing to use symlinked auth token file {}",
                    path.display()
                ));
            }
            let my_uid = current_euid();
            if meta.uid() != my_uid {
                return Err(format!(
                    "auth token file {} is owned by UID {}, expected {my_uid}",
                    path.display(),
                    meta.uid()
                ));
            }
            let mode = meta.mode() & 0o777;
            if (mode & 0o077) != 0 {
                return Err(format!(
                    "auth token file {} has insecure permissions {:04o}; expected 0600",
                    path.display(),
                    mode
                ));
            }
            let content = std::fs::read_to_string(path)
                .map_err(|e| format!("failed to read auth token file {}: {e}", path.display()))?;
            let trimmed = content.trim();
            if !trimmed.is_empty() {
                return Ok(Some(trimmed.as_bytes().to_vec()));
            }
        }
        let token = generate_random_hex_token()?;
        let suffix = generate_random_hex_token()?;
        let parent_dir = path
            .parent()
            .filter(|p| !p.as_os_str().is_empty())
            .unwrap_or_else(|| Path::new("."));
        let tmp_path = parent_dir.join(format!(".pebble-auth-token-{}.tmp", &suffix[..16]));
        let write_result = (|| -> Result<(), String> {
            let mut f = std::fs::OpenOptions::new()
                .write(true)
                .create_new(true)
                .mode(0o600)
                .open(&tmp_path)
                .map_err(|e| {
                    format!(
                        "failed to create temp auth token file {}: {e}",
                        tmp_path.display()
                    )
                })?;
            f.set_permissions(std::fs::Permissions::from_mode(0o600))
                .map_err(|e| format!("failed to chmod 0600 {}: {e}", tmp_path.display()))?;
            std::io::Write::write_all(&mut f, token.as_bytes()).map_err(|e| {
                format!(
                    "failed to write temp auth token file {}: {e}",
                    tmp_path.display()
                )
            })?;
            f.sync_all().map_err(|e| {
                format!(
                    "failed to sync temp auth token file {}: {e}",
                    tmp_path.display()
                )
            })?;
            drop(f);
            std::fs::rename(&tmp_path, path).map_err(|e| {
                format!(
                    "failed to atomically rename temp token file into {}: {e}",
                    path.display()
                )
            })?;
            Ok(())
        })();
        if let Err(err) = write_result {
            let _ = std::fs::remove_file(&tmp_path);
            return Err(err);
        }
        return Ok(Some(token.into_bytes()));
    }

    if let Ok(env_tok) = std::env::var(AUTH_TOKEN_ENV) {
        let trimmed = env_tok.trim();
        if !trimmed.is_empty() {
            return Ok(Some(trimmed.as_bytes().to_vec()));
        }
    }

    // Fail-closed default: generate a random 32-byte hex token so unauthenticated callers are rejected.
    let token = generate_random_hex_token()?;
    Ok(Some(token.into_bytes()))
}

#[derive(Debug, PartialEq, Eq)]
enum BoundedRead {
    Eof,
    Line(Vec<u8>),
    TooLong,
}

async fn read_bounded_line<R: AsyncBufRead + Unpin>(
    reader: &mut R,
    max_bytes: usize,
) -> std::io::Result<BoundedRead> {
    let mut out = Vec::new();
    loop {
        let available = reader.fill_buf().await?;
        if available.is_empty() {
            if out.is_empty() {
                return Ok(BoundedRead::Eof);
            }
            return Ok(BoundedRead::Line(out));
        }

        if let Some(nl_pos) = available.iter().position(|&b| b == b'\n') {
            let chunk = &available[..nl_pos];
            if out.len().saturating_add(chunk.len()) > max_bytes {
                reader.consume(nl_pos + 1);
                return Ok(BoundedRead::TooLong);
            }
            out.extend_from_slice(chunk);
            reader.consume(nl_pos + 1);
            return Ok(BoundedRead::Line(out));
        }

        if out.len().saturating_add(available.len()) > max_bytes {
            let to_consume = available.len();
            reader.consume(to_consume);
            return Ok(BoundedRead::TooLong);
        }
        out.extend_from_slice(available);
        let consumed = available.len();
        reader.consume(consumed);
    }
}

async fn handle_request(req: RpcRequest, state: &Arc<DaemonState>) -> (RpcReply, bool) {
    let id = req.id;

    // Constant-time IPC auth token verification BEFORE dispatching ANY method (including inject_hid and shutdown).
    if !state.verify_token(req.auth_token.as_deref().map(str::as_bytes)) {
        return (RpcReply::err(&id, "unauthorized: invalid auth_token"), false);
    }

    match req.method.as_str() {
        "ping" => (
            RpcReply::ok_serialized(
                &id,
                &json!({
                    "pong": true,
                    "version": env!("CARGO_PKG_VERSION"),
                    "platform": platform::platform_name(),
                }),
            ),
            false,
        ),
        "list_displays" => match tokio::task::spawn_blocking(platform::list_displays).await {
            Ok(Ok(displays)) => (
                RpcReply::ok_serialized(&id, &json!({ "displays": displays })),
                false,
            ),
            Ok(Err(e)) => (RpcReply::err(&id, e.to_string()), false),
            Err(e) => (
                RpcReply::err(&id, format!("list_displays task failed: {e}")),
                false,
            ),
        },
        "idle_seconds" => match tokio::task::spawn_blocking(platform::idle_seconds).await {
            Ok(Ok(secs)) => (
                RpcReply::ok_serialized(&id, &json!({ "idle_seconds": secs })),
                false,
            ),
            Ok(Err(e)) => (RpcReply::err(&id, e.to_string()), false),
            Err(e) => (
                RpcReply::err(&id, format!("idle_seconds task failed: {e}")),
                false,
            ),
        },
        "qos_step" => match serde_json::from_value::<QoSStepParams>(req.params) {
            Ok(p) => {
                let session_key = p.session_id.as_deref().unwrap_or("default");
                let mut store = state.qos_sessions.lock().await;
                let qos = store.get_or_init_mut(
                    session_key,
                    p.reset,
                    p.transport,
                    p.requested_preset.as_deref(),
                    p.max_viewport_dim,
                    p.input.now_ms,
                );
                let out = qos.step(&p.input);
                (RpcReply::ok_serialized(&id, &out), false)
            }
            Err(e) => (
                RpcReply::err(&id, format!("invalid qos_step params: {e}")),
                false,
            ),
        },
        "fragment_nalu" => match serde_json::from_value::<FragmentNaluParams>(req.params) {
            Ok(p) => {
                if p.annex_b_b64.len() > MAX_ANNEX_B_B64_LEN {
                    return (
                        RpcReply::err(
                            &id,
                            format!(
                                "annex_b_b64 length {} exceeds limit {MAX_ANNEX_B_B64_LEN}",
                                p.annex_b_b64.len()
                            ),
                        ),
                        false,
                    );
                }
                match BASE64.decode(p.annex_b_b64.as_bytes()) {
                    Ok(raw) => {
                        let meta = FrameMeta {
                            epoch: p.epoch,
                            base_seq: p.seq,
                            pts_us: p.pts_us,
                            width: p.width,
                            height: p.height,
                            logical_w: p.logical_w,
                            logical_h: p.logical_h,
                            logical_x: p.logical_x,
                            logical_y: p.logical_y,
                        };
                        let res = if p.avcc_mode || p.is_hevc {
                            let mut splitter = AnnexBSplitter::new(p.is_hevc);
                            splitter.fragment_to_v2(&raw, meta, p.mtu, p.emit_config, true)
                        } else {
                            fragment_annex_b_to_v2(&raw, meta, p.mtu, p.emit_config)
                        };
                        match res {
                            Ok(out) => {
                                let dto = FragmentNaluResult {
                                    nalus: out.nalus,
                                    codec_string: out.codec_string,
                                    packets: out
                                        .packets
                                        .into_iter()
                                        .map(|pkt| FragmentPacketDto {
                                            seq: pkt.seq,
                                            msg_type: pkt.msg_type,
                                            codec: pkt.codec,
                                            flags: pkt.flags,
                                            nal_type: pkt.nal_type,
                                            is_keyframe: pkt.is_keyframe,
                                            fragment_index: pkt.fragment_index,
                                            fragment_count: pkt.fragment_count,
                                            payload_len: pkt.payload_len,
                                            wire_b64: BASE64.encode(&pkt.wire_bytes),
                                        })
                                        .collect(),
                                };
                                (RpcReply::ok_serialized(&id, &dto), false)
                            }
                            Err(e) => (RpcReply::err(&id, e.to_string()), false),
                        }
                    }
                    Err(e) => (
                        RpcReply::err(&id, format!("invalid base64 in annex_b_b64: {e}")),
                        false,
                    ),
                }
            }
            Err(e) => (
                RpcReply::err(&id, format!("invalid fragment_nalu params: {e}")),
                false,
            ),
        },
        "inject_hid" => match serde_json::from_value::<HidInputEvent>(req.params) {
            Ok(ev) => match tokio::task::spawn_blocking(move || platform::inject_hid(&ev)).await {
                Ok(Ok(res)) => (RpcReply::ok_serialized(&id, &res), false),
                Ok(Err(e)) => (RpcReply::err(&id, e.to_string()), false),
                Err(e) => (
                    RpcReply::err(&id, format!("inject_hid task failed: {e}")),
                    false,
                ),
            },
            Err(e) => (
                RpcReply::err(&id, format!("invalid inject_hid params: {e}")),
                false,
            ),
        },
        "shutdown" => (
            RpcReply::ok_serialized(&id, &json!({ "shutting_down": true })),
            true,
        ),
        other => (
            RpcReply::err(&id, format!("unknown method: {other}")),
            false,
        ),
    }
}

async fn write_binary_error<W: AsyncWriteExt + Unpin>(writer: &mut W, msg: &str) -> bool {
    let msg_bytes = msg.as_bytes();
    let mut buf = Vec::with_capacity(9 + msg_bytes.len());
    buf.extend_from_slice(&PBV1_MAGIC);
    buf.push(PBV1_STATUS_ERR);
    buf.extend_from_slice(&(msg_bytes.len() as u32).to_be_bytes());
    buf.extend_from_slice(msg_bytes);
    if writer.write_all(&buf).await.is_err() {
        return false;
    }
    writer.flush().await.is_ok()
}

async fn handle_binary_pbv1<R: AsyncBufRead + Unpin, W: AsyncWriteExt + Unpin>(
    reader: &mut R,
    writer: &mut W,
    state: &Arc<DaemonState>,
) -> bool {
    let mut header = [0u8; 8];
    if reader.read_exact(&mut header).await.is_err() {
        return false;
    }
    if header[0..4] != PBV1_MAGIC {
        let _ = write_binary_error(writer, "invalid PBV1 magic").await;
        return false;
    }
    let total_len = u32::from_be_bytes([header[4], header[5], header[6], header[7]]) as usize;
    if total_len < 2 + PBV1_META_LEN || total_len > MAX_BINARY_FRAME_BYTES {
        let _ = write_binary_error(
            writer,
            &format!("invalid PBV1 payload length: {total_len}"),
        )
        .await;
        return false;
    }

    // Read and authenticate ONLY the bounded token prefix BEFORE allocating up to 16 MiB.
    let mut tok_len_buf = [0u8; 2];
    if reader.read_exact(&mut tok_len_buf).await.is_err() {
        return false;
    }
    let token_len = u16::from_be_bytes(tok_len_buf) as usize;
    if token_len > MAX_PREAUTH_TOKEN_BYTES || 2 + token_len + PBV1_META_LEN > total_len {
        let _ = write_binary_error(writer, "truncated or oversized PBV1 auth token").await;
        return false;
    }
    let mut token_buf = vec![0u8; token_len];
    if token_len > 0 && reader.read_exact(&mut token_buf).await.is_err() {
        return false;
    }
    if !state.verify_token(Some(&token_buf)) {
        let _ = write_binary_error(writer, "unauthorized: invalid auth_token").await;
        return false;
    }

    let remaining_len = total_len - 2 - token_len;
    let mut rest = vec![0u8; remaining_len];
    if reader.read_exact(&mut rest).await.is_err() {
        return false;
    }

    let m = &rest[..PBV1_META_LEN];
    let frame_seq = u32::from_be_bytes([m[0], m[1], m[2], m[3]]);
    let pts_us = u64::from_be_bytes([m[4], m[5], m[6], m[7], m[8], m[9], m[10], m[11]]);
    let width = u16::from_be_bytes([m[12], m[13]]);
    let height = u16::from_be_bytes([m[14], m[15]]);
    let logical_x = i16::from_be_bytes([m[16], m[17]]);
    let logical_y = i16::from_be_bytes([m[18], m[19]]);
    let logical_w = u16::from_be_bytes([m[20], m[21]]);
    let logical_h = u16::from_be_bytes([m[22], m[23]]);
    let mtu = u16::from_be_bytes([m[24], m[25]]) as usize;
    let epoch = u16::from_be_bytes([m[26], m[27]]);
    let flags = m[28];

    let emit_config = (flags & PBV1_FLAG_EMIT_CONFIG) != 0;
    let is_hevc = (flags & PBV1_FLAG_IS_HEVC) != 0;
    let avcc_mode = (flags & PBV1_FLAG_AVCC_MODE) != 0;
    let raw_annex_b = &rest[PBV1_META_LEN..];

    let meta = FrameMeta {
        epoch,
        base_seq: frame_seq,
        pts_us,
        width,
        height,
        logical_w,
        logical_h,
        logical_x,
        logical_y,
    };

    let frag_res = if avcc_mode || is_hevc {
        let mut splitter = AnnexBSplitter::new(is_hevc);
        splitter.fragment_to_v2(raw_annex_b, meta, mtu, emit_config, true)
    } else {
        fragment_annex_b_to_v2(raw_annex_b, meta, mtu, emit_config)
    };

    let out = match frag_res {
        Ok(o) => o,
        Err(e) => return write_binary_error(writer, &e.to_string()).await,
    };

    let cs_bytes = out.codec_string.as_deref().unwrap_or("").as_bytes();
    let cs_len = cs_bytes.len().min(u16::MAX as usize);
    let total_pkt_bytes: usize = out.packets.iter().map(|p| 4 + p.wire_bytes.len()).sum();

    let mut resp = Vec::with_capacity(4 + 1 + 2 + cs_len + 4 + total_pkt_bytes);
    resp.extend_from_slice(&PBV1_MAGIC);
    resp.push(PBV1_STATUS_OK);
    resp.extend_from_slice(&(cs_len as u16).to_be_bytes());
    resp.extend_from_slice(&cs_bytes[..cs_len]);
    resp.extend_from_slice(&(out.packets.len() as u32).to_be_bytes());
    for pkt in &out.packets {
        resp.extend_from_slice(&(pkt.wire_bytes.len() as u32).to_be_bytes());
        resp.extend_from_slice(&pkt.wire_bytes);
    }

    if writer.write_all(&resp).await.is_err() {
        return false;
    }
    writer.flush().await.is_ok()
}

async fn write_reply<W: AsyncWriteExt + Unpin>(writer: &mut W, reply: &RpcReply) -> bool {
    if writer.write_all(&reply.bytes).await.is_err() {
        return false;
    }
    writer.flush().await.is_ok()
}

async fn serve_connection(stream: UnixStream, state: Arc<DaemonState>) {
    if let Err(reason) = verify_peer_credentials(&stream, state.allowed_peer_pid) {
        eprintln!("rejecting unix socket peer: {reason}");
        return;
    }

    let (reader, mut writer) = stream.into_split();
    let mut buf_reader = BufReader::with_capacity(64 * 1024, reader);

    loop {
        let first_byte = match tokio::time::timeout(CONNECTION_IO_TIMEOUT, buf_reader.fill_buf()).await {
            Ok(Ok(buf)) if buf.is_empty() => break,
            Ok(Ok(buf)) => buf[0],
            _ => break,
        };

        if first_byte == PBV1_MAGIC[0] {
            match tokio::time::timeout(
                CONNECTION_IO_TIMEOUT,
                handle_binary_pbv1(&mut buf_reader, &mut writer, &state),
            )
            .await
            {
                Ok(true) => continue,
                _ => break,
            }
        }

        let line_res = match tokio::time::timeout(
            CONNECTION_IO_TIMEOUT,
            read_bounded_line(&mut buf_reader, MAX_REQUEST_LINE_BYTES),
        )
        .await
        {
            Ok(r) => r,
            Err(_) => break,
        };
        match line_res {
            Ok(BoundedRead::Eof) => break,
            Ok(BoundedRead::TooLong) => {
                let resp = RpcReply::err(
                    &Value::Null,
                    format!("request exceeds maximum line size ({MAX_REQUEST_LINE_BYTES} bytes)"),
                );
                let _ = write_reply(&mut writer, &resp).await;
                break;
            }
            Err(_) => break,
            Ok(BoundedRead::Line(bytes)) => {
                let line_str = match std::str::from_utf8(&bytes) {
                    Ok(s) => s.trim(),
                    Err(e) => {
                        let resp =
                            RpcReply::err(&Value::Null, format!("invalid UTF-8 request: {e}"));
                        if !write_reply(&mut writer, &resp).await {
                            break;
                        }
                        continue;
                    }
                };
                if line_str.is_empty() {
                    continue;
                }
                let (resp, should_shutdown) = match serde_json::from_str::<RpcRequest>(line_str) {
                    Ok(req) => handle_request(req, &state).await,
                    Err(e) => (
                        RpcReply::err(&Value::Null, format!("invalid JSON-RPC request: {e}")),
                        false,
                    ),
                };
                let ok_written = write_reply(&mut writer, &resp).await;
                if should_shutdown {
                    let _ = state.shutdown_tx.send(true);
                    break;
                }
                if !ok_written {
                    break;
                }
            }
        }
    }
}

fn main() {
    let cfg = match parse_cli_args(std::env::args().skip(1)) {
        Ok(c) => c,
        Err(msg) => {
            eprintln!("{msg}");
            std::process::exit(2);
        }
    };

    // Perform all umask/file-permission sensitive setup strictly BEFORE spawning Tokio worker threads.
    let auth_token = match load_or_generate_auth_token(&cfg) {
        Ok(tok) => tok,
        Err(msg) => {
            eprintln!("{msg}");
            std::process::exit(1);
        }
    };

    let std_listener = match bind_secure_std_unix_listener(&cfg.socket_path) {
        Ok(l) => l,
        Err(msg) => {
            eprintln!("{msg}");
            std::process::exit(1);
        }
    };

    let rt = match tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
    {
        Ok(r) => r,
        Err(e) => {
            eprintln!("failed to build tokio runtime: {e}");
            let _ = std::fs::remove_file(&cfg.socket_path);
            std::process::exit(1);
        }
    };

    rt.block_on(async move {
        let listener = match UnixListener::from_std(std_listener) {
            Ok(l) => l,
            Err(e) => {
                eprintln!("failed to convert std unix listener: {e}");
                let _ = std::fs::remove_file(&cfg.socket_path);
                std::process::exit(1);
            }
        };

        let (shutdown_tx, mut shutdown_rx) = watch::channel(false);
        let state = Arc::new(DaemonState {
            auth_token,
            allowed_peer_pid: cfg.allowed_peer_pid,
            qos_sessions: Mutex::new(QoSSessionStore::new()),
            shutdown_tx,
        });
        let conn_limit = Arc::new(Semaphore::new(MAX_CONCURRENT_CONNECTIONS));

        let mut sigterm =
            signal(SignalKind::terminate()).expect("failed to install SIGTERM handler");

        loop {
            tokio::select! {
                _ = shutdown_rx.changed() => {
                    if *shutdown_rx.borrow() {
                        break;
                    }
                }
                _ = tokio::signal::ctrl_c() => {
                    break;
                }
                _ = sigterm.recv() => {
                    break;
                }
                accepted = listener.accept() => {
                    match accepted {
                        Ok((stream, _)) => {
                            let permit = match Arc::clone(&conn_limit).try_acquire_owned() {
                                Ok(p) => p,
                                Err(_) => {
                                    eprintln!("rejecting unix socket connection: max concurrent connections ({MAX_CONCURRENT_CONNECTIONS}) reached");
                                    drop(stream);
                                    continue;
                                }
                            };
                            let st = Arc::clone(&state);
                            tokio::spawn(async move {
                                let _permit = permit;
                                serve_connection(stream, st).await;
                            });
                        }
                        Err(e) => {
                            eprintln!("accept error: {e}");
                            break;
                        }
                    }
                }
            }
        }

        let _ = std::fs::remove_file(&cfg.socket_path);
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Cursor;

    fn test_state(token: Option<&str>) -> Arc<DaemonState> {
        let (shutdown_tx, _) = watch::channel(false);
        Arc::new(DaemonState {
            auth_token: token.map(|s| s.as_bytes().to_vec()),
            allowed_peer_pid: None,
            qos_sessions: Mutex::new(QoSSessionStore::new()),
            shutdown_tx,
        })
    }

    #[tokio::test]
    async fn bounded_line_reader_enforces_limit() {
        let mut ok_reader = BufReader::new(Cursor::new(b"hello\nworld\n".to_vec()));
        assert_eq!(
            read_bounded_line(&mut ok_reader, 16).await.unwrap(),
            BoundedRead::Line(b"hello".to_vec())
        );
        assert_eq!(
            read_bounded_line(&mut ok_reader, 16).await.unwrap(),
            BoundedRead::Line(b"world".to_vec())
        );
        assert_eq!(
            read_bounded_line(&mut ok_reader, 16).await.unwrap(),
            BoundedRead::Eof
        );

        let mut big_reader = BufReader::new(Cursor::new(vec![b'a'; 100]));
        assert_eq!(
            read_bounded_line(&mut big_reader, 32).await.unwrap(),
            BoundedRead::TooLong
        );
    }

    #[test]
    fn ok_serialized_returns_error_on_serialization_failure() {
        struct FailingSerialize;
        impl Serialize for FailingSerialize {
            fn serialize<S: serde::Serializer>(&self, _s: S) -> Result<S::Ok, S::Error> {
                Err(serde::ser::Error::custom("boom"))
            }
        }
        let resp = RpcReply::ok_serialized(&json!(7), &FailingSerialize);
        assert!(!resp.ok);
        let parsed: Value = serde_json::from_slice(&resp.bytes).unwrap();
        assert_eq!(parsed["ok"], false);
        assert!(parsed["error"].as_str().unwrap_or("").contains("boom"));
    }

    #[test]
    fn cli_rejects_raw_auth_token_flag_and_constant_time_eq_works() {
        let err = parse_cli_args(
            ["--socket", "/tmp/a.sock", "--auth-token", "secret"]
                .into_iter()
                .map(String::from),
        )
        .unwrap_err();
        assert!(err.contains("forbidden"));

        assert!(constant_time_eq(b"abc123", b"abc123"));
        assert!(!constant_time_eq(b"abc123", b"abc124"));
        assert!(!constant_time_eq(b"abc123", b"abc12"));
    }

    #[tokio::test]
    async fn rpc_and_binary_pbv1_enforce_auth_token() {
        let st = test_state(Some("super-secret-token"));

        // Missing token rejected on ping AND shutdown
        let (rep, shut) = handle_request(
            RpcRequest {
                id: json!(1),
                auth_token: None,
                method: "shutdown".into(),
                params: Value::Null,
            },
            &st,
        )
        .await;
        assert!(!rep.ok);
        assert!(!shut);

        // Valid token succeeds
        let (rep_ok, _) = handle_request(
            RpcRequest {
                id: json!(2),
                auth_token: Some("super-secret-token".into()),
                method: "ping".into(),
                params: Value::Null,
            },
            &st,
        )
        .await;
        assert!(rep_ok.ok);

        // Binary PBV1 with wrong token returns PBV1_STATUS_ERR
        let bad_tok = b"wrong-token";
        let annex_b = [0x00u8, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84];
        let mut req_bytes = Vec::new();
        let body_len = 2 + bad_tok.len() + PBV1_META_LEN + annex_b.len();
        req_bytes.extend_from_slice(&PBV1_MAGIC);
        req_bytes.extend_from_slice(&(body_len as u32).to_be_bytes());
        req_bytes.extend_from_slice(&(bad_tok.len() as u16).to_be_bytes());
        req_bytes.extend_from_slice(bad_tok);
        req_bytes.extend_from_slice(&[0u8; PBV1_META_LEN]);
        req_bytes.extend_from_slice(&annex_b);

        let mut reader = BufReader::new(Cursor::new(req_bytes));
        let mut out = Vec::new();
        // Wrong token must fail closed and close connection (returns false) before reading body
        assert!(!handle_binary_pbv1(&mut reader, &mut out, &st).await);
        assert_eq!(&out[0..4], &PBV1_MAGIC);
        assert_eq!(out[4], PBV1_STATUS_ERR);

        // Pre-auth oversized PBV1 frame with wrong token must reject without allocating 16 MiB
        let mut huge_req = Vec::new();
        huge_req.extend_from_slice(&PBV1_MAGIC);
        huge_req.extend_from_slice(&(MAX_BINARY_FRAME_BYTES as u32).to_be_bytes());
        huge_req.extend_from_slice(&(bad_tok.len() as u16).to_be_bytes());
        huge_req.extend_from_slice(bad_tok);
        let mut huge_reader = BufReader::new(Cursor::new(huge_req));
        let mut huge_out = Vec::new();
        assert!(!handle_binary_pbv1(&mut huge_reader, &mut huge_out, &st).await);
        assert_eq!(&huge_out[0..4], &PBV1_MAGIC);
        assert_eq!(huge_out[4], PBV1_STATUS_ERR);

        // Binary PBV1 with valid token succeeds with raw v2 packets
        let good_tok = b"super-secret-token";
        let mut good_req = Vec::new();
        let good_body_len = 2 + good_tok.len() + PBV1_META_LEN + annex_b.len();
        good_req.extend_from_slice(&PBV1_MAGIC);
        good_req.extend_from_slice(&(good_body_len as u32).to_be_bytes());
        good_req.extend_from_slice(&(good_tok.len() as u16).to_be_bytes());
        good_req.extend_from_slice(good_tok);
        let mut meta = [0u8; PBV1_META_LEN];
        meta[0..4].copy_from_slice(&1u32.to_be_bytes()); // seq=1
        meta[12..14].copy_from_slice(&1280u16.to_be_bytes()); // w
        meta[14..16].copy_from_slice(&720u16.to_be_bytes()); // h
        meta[26..28].copy_from_slice(&1u16.to_be_bytes()); // epoch
        good_req.extend_from_slice(&meta);
        good_req.extend_from_slice(&annex_b);

        let mut reader2 = BufReader::new(Cursor::new(good_req));
        let mut out2 = Vec::new();
        assert!(handle_binary_pbv1(&mut reader2, &mut out2, &st).await);
        assert_eq!(&out2[0..4], &PBV1_MAGIC);
        assert_eq!(out2[4], PBV1_STATUS_OK);
        let cs_len = u16::from_be_bytes([out2[5], out2[6]]) as usize;
        let pkt_count_off = 7 + cs_len;
        let pkt_count = u32::from_be_bytes([
            out2[pkt_count_off],
            out2[pkt_count_off + 1],
            out2[pkt_count_off + 2],
            out2[pkt_count_off + 3],
        ]);
        assert_eq!(pkt_count, 1);
    }

    #[tokio::test]
    async fn qos_sessions_are_isolated_and_bounded() {
        let st = test_state(Some("tok"));

        // Initialize session A and congest it
        let _ = handle_request(
            RpcRequest {
                id: json!(1),
                auth_token: Some("tok".into()),
                method: "qos_step".into(),
                params: json!({
                    "session_id": "viewer-a",
                    "reset": true,
                    "transport": "wan",
                    "requested_preset": "auto",
                    "max_viewport_dim": 1920,
                    "now_ms": 1000
                }),
            },
            &st,
        )
        .await;
        let _ = handle_request(
            RpcRequest {
                id: json!(2),
                auth_token: Some("tok".into()),
                method: "qos_step".into(),
                params: json!({
                    "session_id": "viewer-a",
                    "now_ms": 2000,
                    "congestion_signal": true
                }),
            },
            &st,
        )
        .await;

        // Session B must still start at full 8000 kbps unaffected by session A
        let (rep_b, _) = handle_request(
            RpcRequest {
                id: json!(3),
                auth_token: Some("tok".into()),
                method: "qos_step".into(),
                params: json!({
                    "session_id": "viewer-b",
                    "reset": true,
                    "transport": "wan",
                    "requested_preset": "auto",
                    "max_viewport_dim": 1920,
                    "now_ms": 2000
                }),
            },
            &st,
        )
        .await;
        assert!(rep_b.ok);
        let v: Value = serde_json::from_slice(&rep_b.bytes).unwrap();
        assert_eq!(v["result"]["bitrate_kbps"], 8000);

        // Cap at MAX_QOS_SESSIONS
        for i in 0..(MAX_QOS_SESSIONS + 10) {
            let mut store = st.qos_sessions.lock().await;
            let _ = store.get_or_init_mut(
                &format!("s-{i}"),
                true,
                Some(TransportClass::Wan),
                Some("auto"),
                Some(1920),
                1000 + i as u64,
            );
            assert!(store.sessions.len() <= MAX_QOS_SESSIONS);
        }
    }

    #[test]
    fn atomic_token_file_creation_enforces_secure_parent_and_0600_mode() {
        let suffix = generate_random_hex_token().unwrap();
        let base = std::env::temp_dir().join(format!("pebble-tok-test-{}", &suffix[..12]));
        let secure_dir = base.join("secure");
        let tok_path = secure_dir.join("auth.token");

        let cfg = CliConfig {
            socket_path: secure_dir.join("d.sock"),
            auth_token_file: Some(tok_path.clone()),
            allowed_peer_pid: None,
            no_auth: false,
        };
        let created = load_or_generate_auth_token(&cfg)
            .expect("atomic token creation in new 0700 parent dir should succeed")
            .expect("token should be Some");
        assert_eq!(created.len(), 64);

        let dir_mode = std::fs::metadata(&secure_dir).unwrap().mode() & 0o777;
        assert_eq!(dir_mode, 0o700);
        let file_mode = std::fs::metadata(&tok_path).unwrap().mode() & 0o777;
        assert_eq!(file_mode, 0o600);

        // Reloading returns the exact same persisted token
        let reloaded = load_or_generate_auth_token(&cfg).unwrap().unwrap();
        assert_eq!(reloaded, created);

        // Pre-existing token file with insecure 0644 permissions is rejected
        std::fs::set_permissions(&tok_path, std::fs::Permissions::from_mode(0o644)).unwrap();
        assert!(load_or_generate_auth_token(&cfg).is_err());
        std::fs::set_permissions(&tok_path, std::fs::Permissions::from_mode(0o600)).unwrap();

        // Insecure world-readable parent dir (0755) is rejected
        let insecure_dir = base.join("insecure");
        std::fs::create_dir_all(&insecure_dir).unwrap();
        std::fs::set_permissions(&insecure_dir, std::fs::Permissions::from_mode(0o755)).unwrap();
        let bad_cfg = CliConfig {
            socket_path: insecure_dir.join("d.sock"),
            auth_token_file: Some(insecure_dir.join("auth.token")),
            allowed_peer_pid: None,
            no_auth: false,
        };
        assert!(load_or_generate_auth_token(&bad_cfg).is_err());

        let _ = std::fs::remove_dir_all(&base);
    }

    #[tokio::test]
    async fn pbv1_rejects_tiny_mtu_37() {
        let st = test_state(Some("tok"));
        let tok = b"tok";
        let annex_b = [0x00u8, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84];
        let body_len = 2 + tok.len() + PBV1_META_LEN + annex_b.len();
        let mut req = Vec::new();
        req.extend_from_slice(&PBV1_MAGIC);
        req.extend_from_slice(&(body_len as u32).to_be_bytes());
        req.extend_from_slice(&(tok.len() as u16).to_be_bytes());
        req.extend_from_slice(tok);
        let mut meta = [0u8; PBV1_META_LEN];
        meta[24..26].copy_from_slice(&37u16.to_be_bytes()); // tiny MTU = 37
        req.extend_from_slice(&meta);
        req.extend_from_slice(&annex_b);

        let mut reader = BufReader::new(Cursor::new(req));
        let mut out = Vec::new();
        assert!(handle_binary_pbv1(&mut reader, &mut out, &st).await);
        assert_eq!(&out[0..4], &PBV1_MAGIC);
        assert_eq!(out[4], PBV1_STATUS_ERR);
        let err_len = u32::from_be_bytes([out[5], out[6], out[7], out[8]]) as usize;
        let err_str = std::str::from_utf8(&out[9..9 + err_len]).unwrap();
        assert!(err_str.contains("invalid MTU"), "unexpected error: {err_str}");
    }
}
