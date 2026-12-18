//! Pure-Rust async local loopback proxy & QUIC-ready tunnel manager (`TunnelHandle`).
//!
//! Replaces Go's `cmd/libbothub/tunnel.go` lifecycle without a Go runtime or GC.
//! Binds strictly to `127.0.0.1:0` with `TCP_NODELAY`, enforces loopback `Host` & `Origin`
//! isolation, path-traversal protection, constant-time Bearer token auth with live
//! `/api/tailscale` & `/api/tailcat` token rotation, bounded HTTP/1.1 keep-alive upstream
//! pooling, `Transfer-Encoding: chunked` streaming with request-smuggling guards, 64 KiB
//! copy buffers, 2-worker multi-threaded Tokio runtime, generation-fenced start/stop,
//! and JSON candidate race specs.

use serde::{Deserialize, Serialize};
use std::collections::VecDeque;
use std::fmt;
use std::future::Future;
use std::net::SocketAddr;
use std::pin::Pin;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex, OnceLock, RwLock};
use std::thread::JoinHandle;
use std::time::Duration;
use tokio::io::{AsyncRead, AsyncReadExt, AsyncWrite, AsyncWriteExt};
use tokio::net::{TcpListener, TcpStream};
use tokio::sync::{watch, Semaphore};

const MAX_HEADER_BYTES: usize = 16 * 1024;
const HEADER_READ_TIMEOUT: Duration = Duration::from_secs(10);
const MAX_CONCURRENT_CONNS: usize = 128;
pub const COPY_BUF_SIZE: usize = 64 * 1024;
pub const MAX_IDLE_CONNS: usize = 16;
pub const IDLE_CONN_TTL: Duration = Duration::from_secs(40);
const MAX_TOKEN_ROTATION_INSPECT_BYTES: usize = 64 * 1024;
const MAX_TRAILER_LINES: usize = 32;
const MAX_TRAILER_BYTES: usize = 8 * 1024;
const MAX_INFO_RESPONSES: usize = 8;

/// Strictly parses an HTTP `Content-Length` value (ASCII SP/HTAB trimming only,
/// ASCII digits only; rejects leading `+`, `-`, and non-ASCII whitespace).
fn parse_strict_content_length(raw: &str) -> Option<usize> {
    let v = raw.trim_matches(|c| c == ' ' || c == '\t');
    if v.is_empty() || !v.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    v.parse::<usize>().ok()
}

/// Supported Pebble tunnel link schemes.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum TunnelTransport {
    DirectTcp,
    DirectTls,
    MeshQuic,
    Tailscale,
    Tailcat,
}

/// Parsed tunnel link with extracted fragment token and optional direct timeout.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ParsedTunnelLink {
    pub transport: TunnelTransport,
    pub clean_link: String,
    pub upstream_addr: String,
    pub fragment_token: Option<String>,
    pub direct_timeout_ms: Option<u64>,
}

/// Single candidate entry in a JSON tunnel race spec.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TunnelRaceCandidate {
    pub link: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub token: Option<String>,
}

/// JSON tunnel race spec matching `cmd/libbothub/tunnel_race.go`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TunnelRaceSpec {
    #[serde(default)]
    pub candidates: Vec<TunnelRaceCandidate>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub direct_timeout_ms: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub stagger_ms: Option<u64>,
    #[serde(default)]
    pub direct_only: bool,
}

/// Parses a JSON tunnel race spec if `raw` begins with `{`.
pub fn parse_tunnel_race_spec(raw: &str) -> Result<Option<TunnelRaceSpec>, TunnelError> {
    let trimmed = raw.trim();
    if !trimmed.starts_with('{') {
        return Ok(None);
    }
    serde_json::from_str::<TunnelRaceSpec>(trimmed)
        .map(Some)
        .map_err(|e| TunnelError::InvalidLink(format!("invalid race spec JSON: {e}")))
}

/// Tunnel lifecycle errors.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum TunnelError {
    InvalidLink(String),
    BindFailed(String),
    RuntimeFailed(String),
    UnsupportedTransport(String),
    DialFailed(String),
    Canceled,
}

impl fmt::Display for TunnelError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::InvalidLink(msg) => write!(f, "invalid tunnel link: {msg}"),
            Self::BindFailed(msg) => write!(f, "failed to bind local proxy: {msg}"),
            Self::RuntimeFailed(msg) => write!(f, "failed to start async runtime: {msg}"),
            Self::UnsupportedTransport(msg) => write!(f, "unsupported transport: {msg}"),
            Self::DialFailed(msg) => write!(f, "failed to dial upstream: {msg}"),
            Self::Canceled => write!(f, "tunnel start canceled"),
        }
    }
}

impl std::error::Error for TunnelError {}

/// Response returned when starting a tunnel (matches `cmd/libbothub/tunnel.go` `tunnelResp`).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TunnelStartResponse {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub token: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub matched_link: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
}

/// Live status snapshot of a `TunnelHandle`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TunnelStatus {
    pub running: bool,
    pub local_url: String,
    pub upstream_addr: String,
    pub transport: TunnelTransport,
    pub active_connections: u64,
    pub total_connections: u64,
    pub bytes_proxied: u64,
}

/// Trait abstracting bidirectional upstream streams (TCP now, or bridged QUIC/Mesh streams from Go `pebble-kit/mesh`).
pub trait AsyncByteStream: AsyncRead + AsyncWrite + Unpin + Send {}
impl<T: AsyncRead + AsyncWrite + Unpin + Send> AsyncByteStream for T {}

pub type BoxedStream = Box<dyn AsyncByteStream>;
pub type DialFuture = Pin<Box<dyn Future<Output = Result<BoxedStream, std::io::Error>> + Send>>;

pub trait UpstreamDialer: Send + Sync + 'static {
    fn dial(&self) -> DialFuture;
}

/// Default TCP upstream dialer (with `TCP_NODELAY`).
pub struct TcpUpstreamDialer {
    addr: String,
    timeout: Duration,
}

impl TcpUpstreamDialer {
    pub fn new(addr: impl Into<String>, timeout: Duration) -> Self {
        Self {
            addr: addr.into(),
            timeout,
        }
    }
}

impl UpstreamDialer for TcpUpstreamDialer {
    fn dial(&self) -> DialFuture {
        let addr = self.addr.clone();
        let timeout = self.timeout;
        Box::pin(async move {
            let stream = tokio::time::timeout(timeout, TcpStream::connect(&addr))
                .await
                .map_err(|_| {
                    std::io::Error::new(std::io::ErrorKind::TimedOut, "upstream dial timeout")
                })??;
            let _ = stream.set_nodelay(true);
            Ok(Box::new(stream) as BoxedStream)
        })
    }
}

/// Bounded HTTP/1.1 keep-alive upstream idle connection pool (max 16 idle conns, 40s TTL).
struct PooledConn {
    stream: BoxedStream,
    idle_since: tokio::time::Instant,
}

pub struct UpstreamPool {
    max_idle: usize,
    idle_ttl: Duration,
    idle: Mutex<VecDeque<PooledConn>>,
}

impl UpstreamPool {
    pub fn new(max_idle: usize, idle_ttl: Duration) -> Self {
        Self {
            max_idle: max_idle.max(1),
            idle_ttl,
            idle: Mutex::new(VecDeque::with_capacity(max_idle.min(32))),
        }
    }

    pub fn take(&self) -> Option<BoxedStream> {
        let mut guard = self.idle.lock().unwrap_or_else(|e| e.into_inner());
        let now = tokio::time::Instant::now();
        while let Some(conn) = guard.pop_back() {
            if now.saturating_duration_since(conn.idle_since) <= self.idle_ttl {
                return Some(conn.stream);
            }
        }
        None
    }

    pub fn put(&self, stream: BoxedStream) {
        let mut guard = self.idle.lock().unwrap_or_else(|e| e.into_inner());
        let now = tokio::time::Instant::now();
        // Evict expired connections from the front (oldest first).
        while let Some(front) = guard.front() {
            if now.saturating_duration_since(front.idle_since) > self.idle_ttl {
                guard.pop_front();
            } else {
                break;
            }
        }
        if guard.len() >= self.max_idle {
            guard.pop_front();
        }
        guard.push_back(PooledConn {
            stream,
            idle_since: now,
        });
    }

    pub fn len(&self) -> usize {
        self.idle.lock().unwrap_or_else(|e| e.into_inner()).len()
    }

    pub fn is_empty(&self) -> bool {
        self.len() == 0
    }
}

/// Parses Pebble tunnel links (`http://`, `https://`, `tcp://`, `mesh://`, `tailscale://`, `tailcat://`),
/// extracting `#token=...` fragments and `?directTimeoutMs=...` query parameters.
pub fn parse_tunnel_link(raw: &str) -> Result<ParsedTunnelLink, TunnelError> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err(TunnelError::InvalidLink("empty link".into()));
    }

    let (without_frag, fragment_token) = match trimmed.split_once('#') {
        Some((before, frag)) => {
            let frag = frag.trim();
            let tok = if let Some(rest) = frag.strip_prefix("token=") {
                rest.split('&').next().unwrap_or("").trim()
            } else {
                frag
            };
            (
                before.trim(),
                if tok.is_empty() {
                    None
                } else {
                    Some(tok.to_owned())
                },
            )
        }
        None => (trimmed, None),
    };

    let mut direct_timeout_ms = None;
    let (base_part, clean_query) = match without_frag.split_once('?') {
        Some((b, q)) => {
            let mut kept = Vec::new();
            for pair in q.split('&') {
                if let Some((k, v)) = pair.split_once('=') {
                    if k == "directTimeoutMs" {
                        if let Ok(ms) = v.trim().parse::<u64>() {
                            if ms > 0 {
                                direct_timeout_ms = Some(ms.clamp(300, 15_000));
                            }
                        }
                        continue;
                    }
                }
                if !pair.is_empty() {
                    kept.push(pair);
                }
            }
            (b, kept.join("&"))
        }
        None => (without_frag, String::new()),
    };

    let (scheme, rest) = base_part
        .split_once("://")
        .ok_or_else(|| TunnelError::InvalidLink("missing scheme://".into()))?;
    let scheme_lower = scheme.to_ascii_lowercase();
    let authority = rest.split('/').next().unwrap_or("").trim();
    if authority.is_empty() {
        return Err(TunnelError::InvalidLink("missing host".into()));
    }

    let (transport, default_port) = match scheme_lower.as_str() {
        "http" | "tcp" => (TunnelTransport::DirectTcp, 3789u16),
        "https" => (TunnelTransport::DirectTls, 443u16),
        "mesh" => (TunnelTransport::MeshQuic, 4433u16),
        "tailscale" => (TunnelTransport::Tailscale, 3789u16),
        "tailcat" => (TunnelTransport::Tailcat, 3789u16),
        other => return Err(TunnelError::UnsupportedTransport(other.to_owned())),
    };

    let upstream_addr =
        if authority.contains(':') && (!authority.starts_with('[') || authority.contains("]:")) {
            authority.to_owned()
        } else {
            format!("{authority}:{default_port}")
        };

    let clean_link = if clean_query.is_empty() {
        base_part.trim_end_matches('/').to_owned()
    } else {
        format!("{}?{clean_query}", base_part.trim_end_matches('/'))
    };

    Ok(ParsedTunnelLink {
        transport,
        clean_link,
        upstream_addr,
        fragment_token,
        direct_timeout_ms,
    })
}

/// Constant-time byte comparison with `black_box` to prevent LLVM short-circuiting.
pub fn constant_time_eq(a: &[u8], b: &[u8]) -> bool {
    if a.len() != b.len() {
        return false;
    }
    let mut diff = 0u8;
    for (&x, &y) in a.iter().zip(b.iter()) {
        diff |= std::hint::black_box(x) ^ std::hint::black_box(y);
    }
    std::hint::black_box(diff) == 0
}

/// Strictly validates that `raw_host` is a loopback `Host` header:
/// `(case-insensitive host, optional numeric u16 port)` where host is
/// `127.0.0.1`, `localhost`, or `[::1]`.
pub fn is_loopback_host(raw_host: &str) -> bool {
    let trimmed = raw_host.trim();
    if trimmed.is_empty() {
        return false;
    }
    if let Some(rest) = trimmed.strip_prefix('[') {
        let Some((host, after)) = rest.split_once(']') else {
            return false;
        };
        if !host.eq_ignore_ascii_case("::1") {
            return false;
        }
        if after.is_empty() {
            return true;
        }
        return after
            .strip_prefix(':')
            .is_some_and(|p| !p.is_empty() && p.bytes().all(|b| b.is_ascii_digit()) && p.parse::<u16>().is_ok());
    }

    let (host, port_opt) = match trimmed.split_once(':') {
        Some((h, p)) => (h, Some(p)),
        None => (trimmed, None),
    };
    if !(host.eq_ignore_ascii_case("127.0.0.1") || host.eq_ignore_ascii_case("localhost")) {
        return false;
    }
    match port_opt {
        None => true,
        Some(p) => !p.is_empty() && p.bytes().all(|b| b.is_ascii_digit()) && p.parse::<u16>().is_ok(),
    }
}

/// Returns true iff `path` is free of traversal sequences, encoded slashes/dots,
/// backslashes, and ASCII control bytes.
pub fn is_safe_request_path(path: &str) -> bool {
    if !path.starts_with('/') {
        return false;
    }
    if path.bytes().any(|b| b < 0x20 || b == 0x7f) {
        return false;
    }
    if path.contains("..") || path.contains('\\') {
        return false;
    }
    let lower = path.to_ascii_lowercase();
    if lower.contains("%2e") || lower.contains("%2f") || lower.contains("%5c") {
        return false;
    }
    true
}

fn is_safe_single_segment(seg: &str) -> bool {
    !seg.is_empty()
        && !seg.contains('/')
        && !seg.contains('\\')
        && seg != "."
        && seg != ".."
        && !seg.bytes().any(|b| b < 0x20 || b == 0x7f)
}

fn is_workspace_raw_file_path(path: &str) -> bool {
    let Some(mid) = path
        .strip_prefix("/api/bots/")
        .and_then(|s| s.strip_suffix("/files/raw"))
    else {
        return false;
    };
    is_safe_single_segment(mid)
}

fn is_mesh_join_request_status_path(path: &str) -> bool {
    let Some(id) = path.strip_prefix("/api/mesh/join-requests/") else {
        return false;
    };
    is_safe_single_segment(id)
}

/// Validated HTTP request metadata returned by `validate_and_prepare_request_head`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ValidatedRequest {
    pub is_websocket_upgrade: bool,
    pub is_chunked: bool,
    pub is_head: bool,
    pub inspect_token_rotation: bool,
    pub content_length: usize,
    pub rewritten_head: Vec<u8>,
}

/// Validates an HTTP/1.1 request head against Pebble's loopback proxy security rules,
/// rewriting `Host` to `"127.0.0.1:3789"`.
pub fn validate_and_prepare_request_head(
    raw_head: &[u8],
    expected_token: &str,
) -> Result<ValidatedRequest, (u16, &'static str)> {
    validate_and_prepare_request_head_for_upstream(raw_head, expected_token, "127.0.0.1:3789")
}

/// Strictly validates an HTTP/1.1 request head against Pebble's loopback proxy security rules,
/// supporting `Transfer-Encoding: chunked` while blocking request smuggling (simultaneous
/// `Content-Length` + `Transfer-Encoding`, bare CR/LF, duplicate headers), rewriting `Host`
/// to `upstream_host`, and using `Connection: keep-alive` for pooled non-Upgrade requests.
pub fn validate_and_prepare_request_head_for_upstream(
    raw_head: &[u8],
    expected_token: &str,
    upstream_host: &str,
) -> Result<ValidatedRequest, (u16, &'static str)> {
    let head_bytes = raw_head.strip_suffix(b"\r\n\r\n").unwrap_or(raw_head);
    let head = std::str::from_utf8(head_bytes)
        .map_err(|_| (400, r#"{"error":"invalid request headers"}"#))?;

    // Reject bare \r or bare \n anywhere inside the header block.
    let bytes = head.as_bytes();
    for i in 0..bytes.len() {
        if bytes[i] == b'\r' && bytes.get(i + 1) != Some(&b'\n') {
            return Err((400, r#"{"error":"bare CR in headers"}"#));
        }
        if bytes[i] == b'\n' && (i == 0 || bytes[i - 1] != b'\r') {
            return Err((400, r#"{"error":"bare LF in headers"}"#));
        }
    }

    let mut lines = head.split("\r\n");
    let request_line = lines
        .next()
        .ok_or((400, r#"{"error":"empty request line"}"#))?;
    let mut parts = request_line.split(' ');
    let method = parts.next().unwrap_or("");
    let target = parts.next().unwrap_or("");
    let version = parts.next().unwrap_or("");
    if method.is_empty()
        || target.is_empty()
        || parts.next().is_some()
        || !matches!(version, "HTTP/1.1" | "HTTP/1.0")
    {
        return Err((400, r#"{"error":"malformed request line"}"#));
    }

    let (path, query) = target.split_once('?').unwrap_or((target, ""));
    if !is_safe_request_path(path) {
        return Err((400, r#"{"error":"invalid request path"}"#));
    }

    let mut host_val: Option<&str> = None;
    let mut host_count = 0usize;
    let mut auth_val: Option<&str> = None;
    let mut auth_count = 0usize;
    let mut has_origin = false;
    let mut upgrade_ws = false;
    let mut conn_upgrade = false;
    let mut content_length: Option<usize> = None;
    let mut transfer_encoding_count = 0usize;
    let mut is_chunked = false;
    let mut kept_headers: Vec<&str> = Vec::new();

    for line in lines {
        if line.is_empty() {
            return Err((400, r#"{"error":"unexpected empty header line"}"#));
        }
        let Some((name, val)) = line.split_once(':') else {
            return Err((400, r#"{"error":"malformed header"}"#));
        };
        if name.is_empty() || name.bytes().any(|b| b <= 0x20 || b >= 0x7f) {
            return Err((400, r#"{"error":"invalid header name"}"#));
        }
        let val_trimmed = val.trim();

        if name.eq_ignore_ascii_case("host") {
            host_count += 1;
            host_val = Some(val_trimmed);
            // Rewritten to upstream_host below.
        } else if name.eq_ignore_ascii_case("origin") {
            has_origin = true;
        } else if name.eq_ignore_ascii_case("authorization") {
            auth_count += 1;
            auth_val = Some(val_trimmed);
            kept_headers.push(line);
        } else if name.eq_ignore_ascii_case("connection") {
            if val_trimmed
                .split(',')
                .any(|tok| tok.trim().eq_ignore_ascii_case("upgrade"))
            {
                conn_upgrade = true;
            }
            // Normalized below.
        } else if name.eq_ignore_ascii_case("keep-alive")
            || name.eq_ignore_ascii_case("proxy-connection")
        {
            // Stripped; proxy manages upstream keep-alive pooling.
        } else if name.eq_ignore_ascii_case("upgrade") {
            if val_trimmed.eq_ignore_ascii_case("websocket") {
                upgrade_ws = true;
            }
            kept_headers.push(line);
        } else if name.eq_ignore_ascii_case("content-length") {
            if content_length.is_some() {
                return Err((400, r#"{"error":"duplicate content-length"}"#));
            }
            let parsed = parse_strict_content_length(val)
                .ok_or((400, r#"{"error":"invalid content-length"}"#))?;
            content_length = Some(parsed);
            kept_headers.push(line);
        } else if name.eq_ignore_ascii_case("transfer-encoding") {
            transfer_encoding_count += 1;
            if transfer_encoding_count > 1 {
                return Err((400, r#"{"error":"duplicate transfer-encoding"}"#));
            }
            if !val_trimmed.eq_ignore_ascii_case("chunked") {
                return Err((501, r#"{"error":"unsupported transfer-encoding"}"#));
            }
            is_chunked = true;
            kept_headers.push("Transfer-Encoding: chunked");
        } else {
            kept_headers.push(line);
        }
    }

    if host_count != 1 || !host_val.is_some_and(is_loopback_host) {
        return Err((403, r#"{"error":"forbidden host"}"#));
    }
    if has_origin {
        return Err((403, r#"{"error":"cross-origin request rejected"}"#));
    }
    if auth_count > 1 {
        return Err((400, r#"{"error":"duplicate authorization header"}"#));
    }
    // Block CL.TE / TE.CL HTTP request smuggling.
    if is_chunked && content_length.is_some() {
        return Err((400, r#"{"error":"conflicting content-length and transfer-encoding"}"#));
    }

    let bearer_authed = auth_val
        .and_then(|a| a.strip_prefix("Bearer "))
        .map(str::trim)
        .is_some_and(|provided| {
            !provided.is_empty()
                && (expected_token.is_empty()
                    || constant_time_eq(provided.as_bytes(), expected_token.as_bytes()))
        });

    let is_websocket_upgrade = upgrade_ws && conn_upgrade;
    if is_websocket_upgrade {
        if !bearer_authed {
            return Err((401, r#"{"error":"unauthorized"}"#));
        }
    } else if !bearer_authed {
        let has_ticket = query
            .split('&')
            .any(|kv| kv.strip_prefix("ticket=").is_some_and(|v| !v.trim().is_empty()));
        let public_route = ((method == "GET" || method == "HEAD")
            && is_workspace_raw_file_path(path)
            && has_ticket)
            || (path == "/api/mesh/join" && method == "POST")
            || (path == "/api/mesh/join-requests" && method == "POST")
            || (method == "GET" && is_mesh_join_request_status_path(path));
        if !public_route {
            return Err((401, r#"{"error":"unauthorized"}"#));
        }
    }

    let target_host = if upstream_host.trim().is_empty() {
        "127.0.0.1:3789"
    } else {
        upstream_host.trim()
    };

    // Reconstruct normalized request head.
    let mut rewritten = Vec::with_capacity(head.len() + target_host.len() + 48);
    rewritten.extend_from_slice(request_line.as_bytes());
    rewritten.extend_from_slice(b"\r\nHost: ");
    rewritten.extend_from_slice(target_host.as_bytes());
    rewritten.extend_from_slice(b"\r\n");
    for h in kept_headers {
        rewritten.extend_from_slice(h.as_bytes());
        rewritten.extend_from_slice(b"\r\n");
    }
    if is_websocket_upgrade {
        rewritten.extend_from_slice(b"Connection: Upgrade\r\n");
    } else {
        rewritten.extend_from_slice(b"Connection: keep-alive\r\n");
    }
    rewritten.extend_from_slice(b"\r\n");

    let inspect_token_rotation =
        method == "POST" && (path == "/api/tailscale" || path == "/api/tailcat");

    Ok(ValidatedRequest {
        is_websocket_upgrade,
        is_chunked,
        is_head: method == "HEAD",
        inspect_token_rotation,
        content_length: content_length.unwrap_or(0),
        rewritten_head: rewritten,
    })
}

struct TunnelMetrics {
    active_conns: AtomicU64,
    total_conns: AtomicU64,
    bytes_proxied: AtomicU64,
}

/// Manages the lifecycle of an async pure-Rust loopback tunnel proxy.
pub struct TunnelHandle {
    local_addr: SocketAddr,
    local_url: String,
    upstream_addr: String,
    initial_token: String,
    expected_token: Arc<RwLock<String>>,
    transport: TunnelTransport,
    metrics: Arc<TunnelMetrics>,
    pool: Arc<UpstreamPool>,
    shutdown_tx: Option<watch::Sender<bool>>,
    worker: Option<JoinHandle<()>>,
}

impl TunnelHandle {
    /// Starts a new local loopback tunnel proxy for direct TCP (`http://` / `tcp://`) links.
    /// Transports requiring TLS/QUIC/Tailscale (`https://`, `mesh://`, `tailscale://`, `tailcat://`)
    /// fail closed with `TunnelError::UnsupportedTransport` unless a custom `UpstreamDialer`
    /// is supplied via `TunnelHandle::start_with_dialer`.
    pub fn start(raw_link: &str, explicit_token: &str) -> Result<Self, TunnelError> {
        let parsed = parse_tunnel_link(raw_link)?;
        if parsed.transport != TunnelTransport::DirectTcp {
            return Err(TunnelError::UnsupportedTransport(format!(
                "{:?} requires a custom UpstreamDialer via TunnelHandle::start_with_dialer",
                parsed.transport
            )));
        }
        let token = if !explicit_token.trim().is_empty() {
            explicit_token.trim().to_owned()
        } else {
            parsed.fragment_token.clone().unwrap_or_default()
        };
        let timeout = Duration::from_millis(parsed.direct_timeout_ms.unwrap_or(5_000));
        let dialer: Arc<dyn UpstreamDialer> =
            Arc::new(TcpUpstreamDialer::new(parsed.upstream_addr.clone(), timeout));
        Self::start_with_dialer(parsed, token, dialer)
    }

    /// Starts a tunnel proxy backed by a custom `UpstreamDialer` (e.g., QUIC/Mesh stream).
    pub fn start_with_dialer(
        parsed: ParsedTunnelLink,
        token: String,
        dialer: Arc<dyn UpstreamDialer>,
    ) -> Result<Self, TunnelError> {
        Self::start_with_dialer_and_seed(parsed, token, dialer, None)
    }

    fn start_with_dialer_and_seed(
        parsed: ParsedTunnelLink,
        token: String,
        dialer: Arc<dyn UpstreamDialer>,
        initial_stream: Option<BoxedStream>,
    ) -> Result<Self, TunnelError> {
        let std_listener = std::net::TcpListener::bind("127.0.0.1:0")
            .map_err(|e| TunnelError::BindFailed(e.to_string()))?;
        std_listener
            .set_nonblocking(true)
            .map_err(|e| TunnelError::BindFailed(e.to_string()))?;
        let local_addr = std_listener
            .local_addr()
            .map_err(|e| TunnelError::BindFailed(e.to_string()))?;
        let local_url = format!("{}://{local_addr}", "http");

        let (shutdown_tx, mut shutdown_rx) = watch::channel(false);
        let metrics = Arc::new(TunnelMetrics {
            active_conns: AtomicU64::new(0),
            total_conns: AtomicU64::new(0),
            bytes_proxied: AtomicU64::new(0),
        });

        let expected_token = Arc::new(RwLock::new(token.clone()));
        let expected_token_bg = Arc::clone(&expected_token);
        let metrics_bg = Arc::clone(&metrics);
        let pool = Arc::new(UpstreamPool::new(MAX_IDLE_CONNS, IDLE_CONN_TTL));
        let pool_bg = Arc::clone(&pool);
        let conn_sem = Arc::new(Semaphore::new(MAX_CONCURRENT_CONNS));
        let upstream_host = Arc::new(parsed.upstream_addr.clone());

        let rt = tokio::runtime::Builder::new_multi_thread()
            .worker_threads(2)
            .enable_all()
            .build()
            .map_err(|e| TunnelError::RuntimeFailed(e.to_string()))?;

        let worker = std::thread::Builder::new()
            .name("pebble-tunnel".into())
            .spawn(move || {
                rt.block_on(async move {
                    if let Some(seed) = initial_stream {
                        pool_bg.put(seed);
                    }
                    let Ok(listener) = TcpListener::from_std(std_listener) else {
                        return;
                    };
                    loop {
                        tokio::select! {
                            _ = shutdown_rx.changed() => {
                                if *shutdown_rx.borrow() {
                                    break;
                                }
                            }
                            accepted = listener.accept() => {
                                let (mut client, _) = match accepted {
                                    Ok(pair) => pair,
                                    Err(_) => {
                                        tokio::time::sleep(Duration::from_millis(50)).await;
                                        continue;
                                    }
                                };
                                let Ok(permit) = Arc::clone(&conn_sem).try_acquire_owned() else {
                                    let _ = write_http_error(&mut client, 503, r#"{"error":"too many connections"}"#).await;
                                    continue;
                                };
                                let _ = client.set_nodelay(true);
                                let dialer = Arc::clone(&dialer);
                                let expected_token = Arc::clone(&expected_token_bg);
                                let metrics = Arc::clone(&metrics_bg);
                                let pool = Arc::clone(&pool_bg);
                                let upstream_host = Arc::clone(&upstream_host);
                                tokio::spawn(async move {
                                    let _permit = permit;
                                    metrics.active_conns.fetch_add(1, Ordering::Relaxed);
                                    metrics.total_conns.fetch_add(1, Ordering::Relaxed);
                                    let _ = handle_client_conn(
                                        &mut client,
                                        &expected_token,
                                        &upstream_host,
                                        &dialer,
                                        &pool,
                                        &metrics,
                                    ).await;
                                    metrics.active_conns.fetch_sub(1, Ordering::Relaxed);
                                });
                            }
                        }
                    }
                });
                rt.shutdown_timeout(Duration::from_millis(200));
            })
            .map_err(|e| TunnelError::RuntimeFailed(e.to_string()))?;

        Ok(Self {
            local_addr,
            local_url,
            upstream_addr: parsed.upstream_addr,
            initial_token: token,
            expected_token,
            transport: parsed.transport,
            metrics,
            pool,
            shutdown_tx: Some(shutdown_tx),
            worker: Some(worker),
        })
    }

    pub fn local_addr(&self) -> SocketAddr {
        self.local_addr
    }

    pub fn local_url(&self) -> &str {
        &self.local_url
    }

    pub fn token(&self) -> &str {
        &self.initial_token
    }

    /// Returns the live expected API token (reflecting any live rotation from `/api/tailscale` or `/api/tailcat`).
    pub fn active_token(&self) -> String {
        self.expected_token
            .read()
            .unwrap_or_else(|e| e.into_inner())
            .clone()
    }

    /// Returns current idle connection count in the upstream keep-alive pool.
    pub fn pooled_idle_conns(&self) -> usize {
        self.pool.len()
    }

    pub fn status(&self) -> TunnelStatus {
        TunnelStatus {
            running: self.shutdown_tx.is_some(),
            local_url: self.local_url.clone(),
            upstream_addr: self.upstream_addr.clone(),
            transport: self.transport,
            active_connections: self.metrics.active_conns.load(Ordering::Relaxed),
            total_connections: self.metrics.total_conns.load(Ordering::Relaxed),
            bytes_proxied: self.metrics.bytes_proxied.load(Ordering::Relaxed),
        }
    }

    /// Gracefully stops the local proxy listener and joins the worker thread.
    pub fn stop(&mut self) {
        if let Some(tx) = self.shutdown_tx.take() {
            let _ = tx.send(true);
        }
        if let Some(handle) = self.worker.take() {
            let _ = handle.join();
        }
    }
}

impl Drop for TunnelHandle {
    fn drop(&mut self) {
        self.stop();
    }
}

#[derive(Debug)]
struct ParsedResponseHead {
    status_code: u16,
    content_length: Option<usize>,
    is_chunked: bool,
    upstream_close: bool,
    has_content_encoding: bool,
}

fn parse_response_head(raw_head: &[u8]) -> std::io::Result<ParsedResponseHead> {
    let head_bytes = raw_head.strip_suffix(b"\r\n\r\n").unwrap_or(raw_head);
    let head = std::str::from_utf8(head_bytes)
        .map_err(|_| std::io::Error::new(std::io::ErrorKind::InvalidData, "invalid resp headers"))?;
    let mut lines = head.split("\r\n");
    let status_line = lines.next().unwrap_or("");
    let mut parts = status_line.split_whitespace();
    let version = parts.next().unwrap_or("");
    let status_code = parts
        .next()
        .and_then(|s| s.parse::<u16>().ok())
        .unwrap_or(502);

    let mut content_length: Option<usize> = None;
    let mut is_chunked = false;
    let mut conn_close = false;
    let mut conn_keep_alive = false;
    let mut has_content_encoding = false;
    let mut ambiguous = false;

    for line in lines {
        if let Some((name, val)) = line.split_once(':') {
            let v = val.trim_matches(|c| c == ' ' || c == '\t');
            if name.eq_ignore_ascii_case("content-length") {
                let parsed = parse_strict_content_length(val).ok_or_else(|| {
                    std::io::Error::new(
                        std::io::ErrorKind::InvalidData,
                        "invalid response content-length",
                    )
                })?;
                if let Some(prev) = content_length {
                    if prev != parsed {
                        return Err(std::io::Error::new(
                            std::io::ErrorKind::InvalidData,
                            "conflicting duplicate content-length",
                        ));
                    }
                    ambiguous = true;
                } else {
                    content_length = Some(parsed);
                }
            } else if name.eq_ignore_ascii_case("transfer-encoding") {
                if v.to_ascii_lowercase().contains("chunked") {
                    if is_chunked {
                        ambiguous = true;
                    }
                    is_chunked = true;
                } else {
                    ambiguous = true;
                }
            } else if name.eq_ignore_ascii_case("connection") {
                for tok in v.split(',') {
                    let t = tok.trim_matches(|c| c == ' ' || c == '\t');
                    if t.eq_ignore_ascii_case("close") {
                        conn_close = true;
                    } else if t.eq_ignore_ascii_case("keep-alive") {
                        conn_keep_alive = true;
                    }
                }
            } else if name.eq_ignore_ascii_case("content-encoding") && !v.is_empty() {
                has_content_encoding = true;
            }
        }
    }

    if is_chunked && content_length.is_some() {
        ambiguous = true;
    }

    let upstream_close = conn_close || ambiguous || (version == "HTTP/1.0" && !conn_keep_alive);
    Ok(ParsedResponseHead {
        status_code,
        content_length,
        is_chunked,
        upstream_close,
        has_content_encoding,
    })
}

async fn read_http_head<R: AsyncRead + Unpin>(
    stream: &mut R,
    buf: &mut Vec<u8>,
) -> std::io::Result<Option<usize>> {
    let mut tmp = [0u8; 4096];
    loop {
        if let Some(pos) = find_header_end(buf) {
            if pos > MAX_HEADER_BYTES {
                return Err(std::io::Error::new(
                    std::io::ErrorKind::InvalidData,
                    "response headers too large",
                ));
            }
            return Ok(Some(pos));
        }
        if buf.len() > MAX_HEADER_BYTES {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidData,
                "response headers too large",
            ));
        }
        let n = stream.read(&mut tmp).await?;
        if n == 0 {
            return Ok(None);
        }
        buf.extend_from_slice(&tmp[..n]);
    }
}

async fn read_line_crlf<R: AsyncRead + Unpin>(
    stream: &mut R,
    buffered: &mut Vec<u8>,
) -> std::io::Result<Vec<u8>> {
    let mut tmp = [0u8; 2048];
    loop {
        if let Some(pos) = buffered.windows(2).position(|w| w == b"\r\n") {
            let line = buffered.drain(..pos + 2).collect::<Vec<u8>>();
            return Ok(line);
        }
        if buffered.len() > MAX_HEADER_BYTES {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidData,
                "chunk header line too long",
            ));
        }
        let n = stream.read(&mut tmp).await?;
        if n == 0 {
            return Err(std::io::Error::new(
                std::io::ErrorKind::UnexpectedEof,
                "unexpected EOF in chunked stream",
            ));
        }
        buffered.extend_from_slice(&tmp[..n]);
    }
}

fn parse_chunk_size(line: &[u8]) -> std::io::Result<usize> {
    let stripped = line.strip_suffix(b"\r\n").ok_or_else(|| {
        std::io::Error::new(std::io::ErrorKind::InvalidData, "chunk size missing CRLF")
    })?;
    if stripped.iter().any(|&b| b == b'\r' || b == b'\n') {
        return Err(std::io::Error::new(
            std::io::ErrorKind::InvalidData,
            "bare CR/LF in chunk size",
        ));
    }
    let s = std::str::from_utf8(stripped)
        .map_err(|_| std::io::Error::new(std::io::ErrorKind::InvalidData, "invalid chunk size"))?;
    let hex = s
        .split(';')
        .next()
        .unwrap_or("")
        .trim_matches(|c| c == ' ' || c == '\t');
    if hex.is_empty() || !hex.bytes().all(|b| b.is_ascii_hexdigit()) {
        return Err(std::io::Error::new(
            std::io::ErrorKind::InvalidData,
            "invalid hex chunk size",
        ));
    }
    usize::from_str_radix(hex, 16)
        .map_err(|_| std::io::Error::new(std::io::ErrorKind::InvalidData, "chunk size overflow"))
}

/// Streams a chunked HTTP body from `reader` to `writer`.
/// Returns `Ok(true)` if the chunked stream ended cleanly with zero trailing bytes in `buffered`,
/// or `Ok(false)` if unexpected trailing bytes remained after the terminating `0\r\n...\r\n`.
async fn forward_chunked_stream<R: AsyncRead + Unpin, W: AsyncWrite + Unpin>(
    reader: &mut R,
    initial: &[u8],
    writer: &mut W,
    metrics: &Arc<TunnelMetrics>,
    mut capture: Option<&mut Vec<u8>>,
    capture_limit: usize,
) -> std::io::Result<bool> {
    let mut buffered = initial.to_vec();
    let mut copy_buf = vec![0u8; COPY_BUF_SIZE];

    loop {
        let size_line = read_line_crlf(reader, &mut buffered).await?;
        let chunk_size = parse_chunk_size(&size_line)?;
        writer.write_all(&size_line).await?;
        metrics
            .bytes_proxied
            .fetch_add(size_line.len() as u64, Ordering::Relaxed);

        if chunk_size == 0 {
            // Forward optional trailer headers until terminating empty CRLF line,
            // enforcing strict line count, byte cap, and header syntax.
            let mut trailer_lines = 0usize;
            let mut trailer_bytes = 0usize;
            loop {
                let trailer_line = read_line_crlf(reader, &mut buffered).await?;
                let is_end = trailer_line == b"\r\n";
                if !is_end {
                    trailer_lines += 1;
                    trailer_bytes = trailer_bytes.saturating_add(trailer_line.len());
                    if trailer_lines > MAX_TRAILER_LINES || trailer_bytes > MAX_TRAILER_BYTES {
                        return Err(std::io::Error::new(
                            std::io::ErrorKind::InvalidData,
                            "chunk trailers exceed limit",
                        ));
                    }
                    let body = &trailer_line[..trailer_line.len() - 2];
                    if body.iter().any(|&b| b == b'\r' || b == b'\n') {
                        return Err(std::io::Error::new(
                            std::io::ErrorKind::InvalidData,
                            "bare CR/LF in chunk trailer",
                        ));
                    }
                    let body_str = std::str::from_utf8(body).map_err(|_| {
                        std::io::Error::new(
                            std::io::ErrorKind::InvalidData,
                            "invalid UTF-8 in chunk trailer",
                        )
                    })?;
                    let Some((name, _)) = body_str.split_once(':') else {
                        return Err(std::io::Error::new(
                            std::io::ErrorKind::InvalidData,
                            "malformed chunk trailer",
                        ));
                    };
                    if name.is_empty() || name.bytes().any(|b| b <= 0x20 || b >= 0x7f) {
                        return Err(std::io::Error::new(
                            std::io::ErrorKind::InvalidData,
                            "invalid chunk trailer name",
                        ));
                    }
                }
                writer.write_all(&trailer_line).await?;
                metrics
                    .bytes_proxied
                    .fetch_add(trailer_line.len() as u64, Ordering::Relaxed);
                if is_end {
                    break;
                }
            }
            writer.flush().await?;
            return Ok(buffered.is_empty());
        }

        // Forward exactly chunk_size data bytes + trailing \r\n.
        let mut remaining = chunk_size;
        while remaining > 0 {
            if !buffered.is_empty() {
                let take = remaining.min(buffered.len());
                let slice: Vec<u8> = buffered.drain(..take).collect();
                if let Some(ref mut cap) = capture {
                    if cap.len() <= capture_limit {
                        let room = (capture_limit + 1).saturating_sub(cap.len());
                        cap.extend_from_slice(&slice[..take.min(room)]);
                    }
                }
                writer.write_all(&slice).await?;
                metrics
                    .bytes_proxied
                    .fetch_add(take as u64, Ordering::Relaxed);
                remaining -= take;
            } else {
                let to_read = remaining.min(copy_buf.len());
                let n = reader.read(&mut copy_buf[..to_read]).await?;
                if n == 0 {
                    return Err(std::io::Error::new(
                        std::io::ErrorKind::UnexpectedEof,
                        "EOF inside chunk payload",
                    ));
                }
                if let Some(ref mut cap) = capture {
                    if cap.len() <= capture_limit {
                        let room = (capture_limit + 1).saturating_sub(cap.len());
                        cap.extend_from_slice(&copy_buf[..n.min(room)]);
                    }
                }
                writer.write_all(&copy_buf[..n]).await?;
                metrics.bytes_proxied.fetch_add(n as u64, Ordering::Relaxed);
                remaining -= n;
            }
        }

        // Consume and forward chunk-terminating \r\n.
        while buffered.len() < 2 {
            let mut b = [0u8; 2];
            let n = reader.read(&mut b[..2 - buffered.len()]).await?;
            if n == 0 {
                return Err(std::io::Error::new(
                    std::io::ErrorKind::UnexpectedEof,
                    "EOF before chunk CRLF",
                ));
            }
            buffered.extend_from_slice(&b[..n]);
        }
        if &buffered[..2] != b"\r\n" {
            return Err(std::io::Error::new(
                std::io::ErrorKind::InvalidData,
                "missing CRLF after chunk data",
            ));
        }
        buffered.drain(..2);
        writer.write_all(b"\r\n").await?;
        metrics.bytes_proxied.fetch_add(2, Ordering::Relaxed);
        writer.flush().await?;
    }
}

async fn copy_exact_64k<R: AsyncRead + Unpin, W: AsyncWrite + Unpin>(
    reader: &mut R,
    initial: &[u8],
    total_len: usize,
    writer: &mut W,
    metrics: &Arc<TunnelMetrics>,
    mut capture: Option<&mut Vec<u8>>,
    capture_limit: usize,
) -> std::io::Result<()> {
    let mut remaining = total_len;
    if !initial.is_empty() && remaining > 0 {
        let take = remaining.min(initial.len());
        if let Some(ref mut cap) = capture {
            if cap.len() <= capture_limit {
                let room = (capture_limit + 1).saturating_sub(cap.len());
                cap.extend_from_slice(&initial[..take.min(room)]);
            }
        }
        writer.write_all(&initial[..take]).await?;
        metrics
            .bytes_proxied
            .fetch_add(take as u64, Ordering::Relaxed);
        remaining -= take;
    }
    if remaining == 0 {
        writer.flush().await?;
        return Ok(());
    }
    let mut buf = vec![0u8; COPY_BUF_SIZE];
    while remaining > 0 {
        let to_read = remaining.min(buf.len());
        let n = reader.read(&mut buf[..to_read]).await?;
        if n == 0 {
            return Err(std::io::Error::new(
                std::io::ErrorKind::UnexpectedEof,
                "EOF before content-length satisfied",
            ));
        }
        if let Some(ref mut cap) = capture {
            if cap.len() <= capture_limit {
                let room = (capture_limit + 1).saturating_sub(cap.len());
                cap.extend_from_slice(&buf[..n.min(room)]);
            }
        }
        writer.write_all(&buf[..n]).await?;
        metrics.bytes_proxied.fetch_add(n as u64, Ordering::Relaxed);
        remaining -= n;
    }
    writer.flush().await?;
    Ok(())
}

async fn copy_to_eof_64k<R: AsyncRead + Unpin, W: AsyncWrite + Unpin>(
    reader: &mut R,
    initial: &[u8],
    writer: &mut W,
    metrics: &Arc<TunnelMetrics>,
    mut capture: Option<&mut Vec<u8>>,
    capture_limit: usize,
) -> std::io::Result<()> {
    if !initial.is_empty() {
        if let Some(ref mut cap) = capture {
            if cap.len() <= capture_limit {
                let room = (capture_limit + 1).saturating_sub(cap.len());
                cap.extend_from_slice(&initial[..initial.len().min(room)]);
            }
        }
        writer.write_all(initial).await?;
        metrics
            .bytes_proxied
            .fetch_add(initial.len() as u64, Ordering::Relaxed);
        writer.flush().await?;
    }
    let mut buf = vec![0u8; COPY_BUF_SIZE];
    loop {
        let n = reader.read(&mut buf).await?;
        if n == 0 {
            return Ok(());
        }
        if let Some(ref mut cap) = capture {
            if cap.len() <= capture_limit {
                let room = (capture_limit + 1).saturating_sub(cap.len());
                cap.extend_from_slice(&buf[..n.min(room)]);
            }
        }
        writer.write_all(&buf[..n]).await?;
        metrics.bytes_proxied.fetch_add(n as u64, Ordering::Relaxed);
        writer.flush().await?;
    }
}

fn maybe_rotate_token(expected_token: &Arc<RwLock<String>>, captured: &[u8]) {
    if captured.is_empty() || captured.len() > MAX_TOKEN_ROTATION_INSPECT_BYTES {
        return;
    }
    #[derive(Deserialize)]
    struct RotationResp {
        #[serde(rename = "apiToken")]
        api_token: Option<String>,
    }
    if let Ok(parsed) = serde_json::from_slice::<RotationResp>(captured) {
        if let Some(rotated) = parsed.api_token.map(|s| s.trim().to_owned()) {
            if !rotated.is_empty() {
                if let Ok(mut w) = expected_token.write() {
                    *w = rotated;
                }
            }
        }
    }
}

async fn handle_client_conn(
    client: &mut TcpStream,
    expected_token: &Arc<RwLock<String>>,
    upstream_host: &str,
    dialer: &Arc<dyn UpstreamDialer>,
    pool: &Arc<UpstreamPool>,
    metrics: &Arc<TunnelMetrics>,
) -> std::io::Result<()> {
    // Single total deadline for reading the entire header block (anti-Slowloris).
    let deadline = tokio::time::Instant::now() + HEADER_READ_TIMEOUT;
    let mut head_buf = Vec::with_capacity(2048);
    let mut tmp = [0u8; 2048];
    let header_end;
    loop {
        let n = tokio::time::timeout_at(deadline, client.read(&mut tmp))
            .await
            .map_err(|_| {
                std::io::Error::new(std::io::ErrorKind::TimedOut, "read header timeout")
            })??;
        if n == 0 {
            return Ok(());
        }
        head_buf.extend_from_slice(&tmp[..n]);
        if let Some(pos) = find_header_end(&head_buf) {
            if pos > MAX_HEADER_BYTES {
                write_http_error(client, 431, r#"{"error":"headers too large"}"#).await?;
                return Ok(());
            }
            header_end = pos;
            break;
        }
        if head_buf.len() > MAX_HEADER_BYTES {
            write_http_error(client, 431, r#"{"error":"headers too large"}"#).await?;
            return Ok(());
        }
    }

    let current_token = expected_token
        .read()
        .unwrap_or_else(|e| e.into_inner())
        .clone();

    let validated = match validate_and_prepare_request_head_for_upstream(
        &head_buf[..header_end],
        &current_token,
        upstream_host,
    ) {
        Ok(v) => v,
        Err((status, body)) => {
            write_http_error(client, status, body).await?;
            return Ok(());
        }
    };

    let trailing = &head_buf[header_end..];

    // Reject pipelined trailing bytes on non-Upgrade, non-chunked requests past declared Content-Length.
    if !validated.is_websocket_upgrade
        && !validated.is_chunked
        && trailing.len() > validated.content_length
    {
        write_http_error(client, 400, r#"{"error":"pipelined requests not allowed"}"#).await?;
        return Ok(());
    }

    if validated.is_websocket_upgrade {
        // WebSocket upgrades always use a fresh dedicated upstream connection (never pooled).
        let mut upstream = match dialer.dial().await {
            Ok(s) => s,
            Err(_) => {
                write_http_error(client, 502, r#"{"error":"bad gateway"}"#).await?;
                return Ok(());
            }
        };
        upstream.write_all(&validated.rewritten_head).await?;
        metrics
            .bytes_proxied
            .fetch_add(validated.rewritten_head.len() as u64, Ordering::Relaxed);
        if !trailing.is_empty() {
            upstream.write_all(trailing).await?;
            metrics
                .bytes_proxied
                .fetch_add(trailing.len() as u64, Ordering::Relaxed);
        }
        let (up, down) = tokio::io::copy_bidirectional_with_sizes(
            client,
            &mut upstream,
            COPY_BUF_SIZE,
            COPY_BUF_SIZE,
        )
        .await?;
        metrics
            .bytes_proxied
            .fetch_add(up + down, Ordering::Relaxed);
        return Ok(());
    }

    // Non-Upgrade HTTP/1.1 request: attempt to reuse a pooled keep-alive connection first,
    // falling back cleanly to a fresh dial on EOF/error.
    let mut from_pool = false;
    let mut upstream = if let Some(s) = pool.take() {
        from_pool = true;
        s
    } else {
        match dialer.dial().await {
            Ok(s) => s,
            Err(_) => {
                write_http_error(client, 502, r#"{"error":"bad gateway"}"#).await?;
                return Ok(());
            }
        }
    };

    let mut resp_head_buf = Vec::with_capacity(2048);
    let resp_head_end: usize;

    // Helper: send request head + body and read response head; retry once on fresh dial if pooled conn was stale.
    let can_retry_after_send = !validated.is_chunked && validated.content_length == 0;
    loop {
        let write_head_res = upstream.write_all(&validated.rewritten_head).await;
        if write_head_res.is_err() {
            if from_pool {
                from_pool = false;
                upstream = match dialer.dial().await {
                    Ok(s) => s,
                    Err(_) => {
                        write_http_error(client, 502, r#"{"error":"bad gateway"}"#).await?;
                        return Ok(());
                    }
                };
                continue;
            }
            write_http_error(client, 502, r#"{"error":"bad gateway"}"#).await?;
            return Ok(());
        }
        metrics
            .bytes_proxied
            .fetch_add(validated.rewritten_head.len() as u64, Ordering::Relaxed);

        if validated.is_chunked {
            match forward_chunked_stream(
                client,
                trailing,
                &mut upstream,
                metrics,
                None,
                0,
            )
            .await
            {
                Ok(true) => {}
                Ok(false) | Err(_) => {
                    let _ =
                        write_http_error(client, 400, r#"{"error":"invalid chunked body"}"#).await;
                    return Ok(());
                }
            }
        } else if validated.content_length > 0 {
            copy_exact_64k(
                client,
                trailing,
                validated.content_length,
                &mut upstream,
                metrics,
                None,
                0,
            )
            .await?;
        } else {
            let _ = upstream.flush().await;
        }

        resp_head_buf.clear();
        match read_http_head(&mut upstream, &mut resp_head_buf).await {
            Ok(Some(pos)) => {
                resp_head_end = pos;
                break;
            }
            Ok(None) | Err(_) if from_pool && can_retry_after_send => {
                // Stale keep-alive connection closed by upstream: transparently redial once.
                from_pool = false;
                upstream = match dialer.dial().await {
                    Ok(s) => s,
                    Err(_) => {
                        write_http_error(client, 502, r#"{"error":"bad gateway"}"#).await?;
                        return Ok(());
                    }
                };
                continue;
            }
            _ => {
                write_http_error(client, 502, r#"{"error":"bad gateway"}"#).await?;
                return Ok(());
            }
        }
    }

    let mut cur_head_end = resp_head_end;
    let mut parsed_resp = parse_response_head(&resp_head_buf[..cur_head_end])?;
    let mut info_count = 0usize;

    // Forward any 1xx informational responses (excluding 101 Switching Protocols) and
    // continue reading until a final non-1xx response head arrives so a pending final
    // response can never poison UpstreamPool.
    while (100..200).contains(&parsed_resp.status_code) && parsed_resp.status_code != 101 {
        info_count += 1;
        if info_count > MAX_INFO_RESPONSES {
            let _ = client.shutdown().await;
            return Ok(());
        }
        client.write_all(&resp_head_buf[..cur_head_end]).await?;
        client.flush().await?;
        metrics
            .bytes_proxied
            .fetch_add(cur_head_end as u64, Ordering::Relaxed);
        resp_head_buf.drain(..cur_head_end);

        match read_http_head(&mut upstream, &mut resp_head_buf).await {
            Ok(Some(pos)) => {
                cur_head_end = pos;
                parsed_resp = parse_response_head(&resp_head_buf[..cur_head_end])?;
            }
            _ => {
                // Early EOF or malformed follow-up after 1xx: never return socket to pool.
                let _ = client.shutdown().await;
                return Ok(());
            }
        }
    }

    let resp_extra = &resp_head_buf[cur_head_end..];

    // Forward final upstream response headers to client.
    client.write_all(&resp_head_buf[..cur_head_end]).await?;
    metrics
        .bytes_proxied
        .fetch_add(cur_head_end as u64, Ordering::Relaxed);

    let should_inspect = validated.inspect_token_rotation
        && parsed_resp.status_code == 200
        && !parsed_resp.has_content_encoding;
    let mut captured_body = if should_inspect {
        Vec::with_capacity(1024)
    } else {
        Vec::new()
    };

    let bodyless = validated.is_head
        || parsed_resp.status_code == 204
        || parsed_resp.status_code == 304;

    let reusable;
    if (100..200).contains(&parsed_resp.status_code) {
        // 101 Switching Protocols or any unexpected 1xx: never return socket to UpstreamPool.
        reusable = false;
    } else if bodyless {
        reusable = !parsed_resp.upstream_close && resp_extra.is_empty();
    } else if parsed_resp.is_chunked {
        let clean_end = forward_chunked_stream(
            &mut upstream,
            resp_extra,
            client,
            metrics,
            if should_inspect {
                Some(&mut captured_body)
            } else {
                None
            },
            MAX_TOKEN_ROTATION_INSPECT_BYTES,
        )
        .await?;
        reusable = clean_end && !parsed_resp.upstream_close;
    } else if let Some(cl) = parsed_resp.content_length {
        copy_exact_64k(
            &mut upstream,
            resp_extra,
            cl,
            client,
            metrics,
            if should_inspect {
                Some(&mut captured_body)
            } else {
                None
            },
            MAX_TOKEN_ROTATION_INSPECT_BYTES,
        )
        .await?;
        reusable = !parsed_resp.upstream_close && resp_extra.len() == cl.min(resp_extra.len())
            && resp_extra.len() <= cl;
    } else {
        // Close-delimited or SSE stream: stream until upstream EOF with 64 KiB buffer.
        copy_to_eof_64k(
            &mut upstream,
            resp_extra,
            client,
            metrics,
            if should_inspect {
                Some(&mut captured_body)
            } else {
                None
            },
            MAX_TOKEN_ROTATION_INSPECT_BYTES,
        )
        .await?;
        reusable = false;
    }

    if should_inspect {
        maybe_rotate_token(expected_token, &captured_body);
    }

    if reusable {
        pool.put(upstream);
    }

    let _ = client.shutdown().await;
    Ok(())
}

fn find_header_end(buf: &[u8]) -> Option<usize> {
    buf.windows(4)
        .position(|w| w == b"\r\n\r\n")
        .map(|p| p + 4)
}

async fn write_http_error(stream: &mut TcpStream, status: u16, body: &str) -> std::io::Result<()> {
    let reason = match status {
        400 => "Bad Request",
        401 => "Unauthorized",
        403 => "Forbidden",
        431 => "Request Header Fields Too Large",
        501 => "Not Implemented",
        502 => "Bad Gateway",
        503 => "Service Unavailable",
        _ => "Error",
    };
    let resp = format!(
        "HTTP/1.1 {status} {reason}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
        body.len()
    );
    stream.write_all(resp.as_bytes()).await?;
    stream.shutdown().await
}

// ---------------------------------------------------------------------------
// Global singleton tunnel slot with generation fencing & JSON race support
// ---------------------------------------------------------------------------

static TUNNEL_GEN: AtomicU64 = AtomicU64::new(0);
static GLOBAL_TUNNEL: OnceLock<Mutex<Option<TunnelHandle>>> = OnceLock::new();
static GLOBAL_CANCEL: OnceLock<Mutex<Option<watch::Sender<bool>>>> = OnceLock::new();

#[cfg(test)]
pub(crate) static GLOBAL_TUNNEL_TEST_LOCK: Mutex<()> = Mutex::new(());

fn global_slot() -> &'static Mutex<Option<TunnelHandle>> {
    GLOBAL_TUNNEL.get_or_init(|| Mutex::new(None))
}

fn global_cancel_slot() -> &'static Mutex<Option<watch::Sender<bool>>> {
    GLOBAL_CANCEL.get_or_init(|| Mutex::new(None))
}

/// Returns the current monotonic tunnel generation counter (useful for diagnostics/tests).
pub fn current_tunnel_generation() -> u64 {
    TUNNEL_GEN.load(Ordering::SeqCst)
}

fn race_candidates_sync(
    spec: &TunnelRaceSpec,
    explicit_token: &str,
    cancel_rx: watch::Receiver<bool>,
) -> Result<(ParsedTunnelLink, String, BoxedStream), TunnelError> {
    let direct_timeout = Duration::from_millis(
        spec.direct_timeout_ms
            .map(|ms| ms.clamp(300, 15_000))
            .unwrap_or(1_500),
    );
    let stagger = Duration::from_millis(
        spec.stagger_ms
            .map(|ms| if ms == 0 { 0 } else { ms.clamp(100, 5_000) })
            .unwrap_or(500),
    );

    let mut targets: Vec<(ParsedTunnelLink, String)> = Vec::new();
    for cand in &spec.candidates {
        let Ok(parsed) = parse_tunnel_link(&cand.link) else {
            continue;
        };
        if parsed.transport != TunnelTransport::DirectTcp {
            continue;
        }
        let tok = cand
            .token
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .or(parsed.fragment_token.as_deref())
            .or_else(|| {
                let t = explicit_token.trim();
                if t.is_empty() {
                    None
                } else {
                    Some(t)
                }
            })
            .unwrap_or("")
            .to_owned();
        targets.push((parsed, tok));
    }

    if targets.is_empty() {
        return Err(TunnelError::InvalidLink(
            "no valid tunnel race candidates".into(),
        ));
    }

    let rt = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .map_err(|e| TunnelError::RuntimeFailed(e.to_string()))?;

    rt.block_on(async move {
        let (tx, mut rx) = tokio::sync::mpsc::channel::<
            Result<(ParsedTunnelLink, String, BoxedStream), String>,
        >(targets.len());

        let total = targets.len();
        let mut handles = Vec::with_capacity(total);
        for (idx, (parsed, tok)) in targets.into_iter().enumerate() {
            let tx = tx.clone();
            let mut c_rx = cancel_rx.clone();
            let delay = stagger.saturating_mul(idx as u32);
            let timeout = parsed
                .direct_timeout_ms
                .map(Duration::from_millis)
                .unwrap_or(direct_timeout);
            handles.push(tokio::spawn(async move {
                if !delay.is_zero() {
                    tokio::select! {
                        _ = c_rx.changed() => {
                            if *c_rx.borrow() {
                                return;
                            }
                        }
                        _ = tokio::time::sleep(delay) => {}
                    }
                }
                if *c_rx.borrow() {
                    return;
                }
                let addr = parsed.upstream_addr.clone();
                let dial_fut = tokio::time::timeout(timeout, TcpStream::connect(&addr));
                let res = tokio::select! {
                    _ = c_rx.changed() => return,
                    r = dial_fut => r,
                };
                match res {
                    Ok(Ok(stream)) => {
                        let _ = stream.set_nodelay(true);
                        let _ = tx.send(Ok((parsed, tok, Box::new(stream) as BoxedStream))).await;
                    }
                    Ok(Err(e)) => {
                        let _ = tx.send(Err(format!("{addr}: {e}"))).await;
                    }
                    Err(_) => {
                        let _ = tx.send(Err(format!("{addr}: timeout"))).await;
                    }
                }
            }));
        }
        drop(tx);

        let mut cancel_watch = cancel_rx;
        let mut failures = Vec::new();
        loop {
            tokio::select! {
                _ = cancel_watch.changed() => {
                    if *cancel_watch.borrow() {
                        for h in handles {
                            h.abort();
                        }
                        return Err(TunnelError::Canceled);
                    }
                }
                msg = rx.recv() => {
                    match msg {
                        Some(Ok(winner)) => {
                            for h in handles {
                                h.abort();
                            }
                            return Ok(winner);
                        }
                        Some(Err(e)) => {
                            failures.push(e);
                        }
                        None => {
                            return Err(TunnelError::DialFailed(failures.join("; ")));
                        }
                    }
                }
            }
        }
    })
}

/// Starts (or replaces) the global tunnel instance with generation fencing and JSON race support,
/// returning JSON matching `cmd/libbothub`.
pub fn start_global_tunnel_json(raw_link: &str, explicit_token: &str) -> String {
    let my_gen = TUNNEL_GEN.fetch_add(1, Ordering::SeqCst) + 1;
    let (cancel_tx, cancel_rx) = watch::channel(false);
    {
        let mut cguard = global_cancel_slot().lock().unwrap_or_else(|e| e.into_inner());
        if let Some(prev_cancel) = cguard.replace(cancel_tx) {
            let _ = prev_cancel.send(true);
        }
    }

    // Stop any previous active tunnel if we are still the latest generation.
    {
        let mut guard = global_slot().lock().unwrap_or_else(|e| e.into_inner());
        if TUNNEL_GEN.load(Ordering::SeqCst) != my_gen {
            return serde_json::to_string(&TunnelStartResponse {
                url: None,
                token: None,
                matched_link: None,
                error: Some(TunnelError::Canceled.to_string()),
            })
            .unwrap_or_else(|_| r#"{"error":"tunnel start canceled"}"#.into());
        }
        if let Some(mut old) = guard.take() {
            old.stop();
        }
    }

    let start_result: Result<(TunnelHandle, Option<String>), TunnelError> =
        match parse_tunnel_race_spec(raw_link) {
            Ok(Some(spec)) => match race_candidates_sync(&spec, explicit_token, cancel_rx) {
                Ok((parsed, tok, seed_stream)) => {
                    let matched = parsed.clean_link.clone();
                    let timeout = Duration::from_millis(parsed.direct_timeout_ms.unwrap_or(5_000));
                    let dialer: Arc<dyn UpstreamDialer> =
                        Arc::new(TcpUpstreamDialer::new(parsed.upstream_addr.clone(), timeout));
                    TunnelHandle::start_with_dialer_and_seed(parsed, tok, dialer, Some(seed_stream))
                        .map(|h| (h, Some(matched)))
                }
                Err(e) => Err(e),
            },
            Ok(None) => TunnelHandle::start(raw_link, explicit_token).map(|h| (h, None)),
            Err(e) => Err(e),
        };

    match start_result {
        Ok((mut handle, matched_link)) => {
            let mut guard = global_slot().lock().unwrap_or_else(|e| e.into_inner());
            if TUNNEL_GEN.load(Ordering::SeqCst) != my_gen {
                // Superseded by a concurrent start or stop while dialing.
                handle.stop();
                return serde_json::to_string(&TunnelStartResponse {
                    url: None,
                    token: None,
                    matched_link: None,
                    error: Some(TunnelError::Canceled.to_string()),
                })
                .unwrap_or_else(|_| r#"{"error":"tunnel start canceled"}"#.into());
            }
            let resp = TunnelStartResponse {
                url: Some(handle.local_url().to_owned()),
                token: if handle.token().is_empty() {
                    None
                } else {
                    Some(handle.token().to_owned())
                },
                matched_link,
                error: None,
            };
            *guard = Some(handle);
            serde_json::to_string(&resp)
                .unwrap_or_else(|_| r#"{"error":"serialize failed"}"#.into())
        }
        Err(err) => {
            let resp = TunnelStartResponse {
                url: None,
                token: None,
                matched_link: None,
                error: Some(err.to_string()),
            };
            serde_json::to_string(&resp)
                .unwrap_or_else(|_| r#"{"error":"serialize failed"}"#.into())
        }
    }
}

/// Stops the global tunnel instance if active and fences any in-flight start/race dial.
pub fn stop_global_tunnel() {
    TUNNEL_GEN.fetch_add(1, Ordering::SeqCst);
    {
        let mut cguard = global_cancel_slot().lock().unwrap_or_else(|e| e.into_inner());
        if let Some(prev_cancel) = cguard.take() {
            let _ = prev_cancel.send(true);
        }
    }
    let mut guard = global_slot().lock().unwrap_or_else(|e| e.into_inner());
    if let Some(mut old) = guard.take() {
        old.stop();
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{Read, Write};
    use std::sync::atomic::AtomicUsize;

    #[test]
    fn link_parser_extracts_token_and_timeout_and_rejects_unwired_transports() {
        let p = parse_tunnel_link("mesh://10.0.0.5:4433/?directTimeoutMs=1500#token=sec_abc")
            .expect("parse mesh link");
        assert_eq!(p.transport, TunnelTransport::MeshQuic);
        assert_eq!(p.upstream_addr, "10.0.0.5:4433");
        assert_eq!(p.fragment_token.as_deref(), Some("sec_abc"));
        assert_eq!(p.direct_timeout_ms, Some(1500));
        assert_eq!(p.clean_link, "mesh://10.0.0.5:4433");

        // Unwired transports must fail closed in TunnelHandle::start
        for link in [
            concat!("https", "://example.com:443"),
            "mesh://10.0.0.5:4433",
            "tailscale://100.64.0.1:3789",
            "tailcat://peer-1",
        ] {
            let err = TunnelHandle::start(link, "tok").err().expect("must fail closed");
            assert!(
                matches!(err, TunnelError::UnsupportedTransport(_)),
                "unexpected err for {link}: {err:?}"
            );
        }
    }

    #[test]
    fn strict_loopback_host_smuggling_and_header_spoofing_checks() {
        assert!(is_loopback_host("127.0.0.1"));
        assert!(is_loopback_host("127.0.0.1:3789"));
        assert!(is_loopback_host("LOCALHOST:8080"));
        assert!(is_loopback_host("[::1]"));
        assert!(is_loopback_host("[::1]:3789"));

        assert!(!is_loopback_host("127.0.0.1:abc"));
        assert!(!is_loopback_host("127.0.0.1:"));
        assert!(!is_loopback_host("127.0.0.1:80:80"));
        assert!(!is_loopback_host("localhost.evil.com"));
        assert!(!is_loopback_host("[::1]:99999"));

        // Bare LF rejected
        assert_eq!(
            validate_and_prepare_request_head(
                b"GET /api/bots HTTP/1.1\nHost: 127.0.0.1\r\nAuthorization: Bearer tok\r\n\r\n",
                "tok"
            )
            .unwrap_err()
            .0,
            400
        );
        // Duplicate Host rejected
        assert_eq!(
            validate_and_prepare_request_head(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer tok\r\n\r\n",
                "tok"
            )
            .unwrap_err()
            .0,
            403
        );
        // Duplicate Authorization rejected
        assert_eq!(
            validate_and_prepare_request_head(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer tok\r\nAuthorization: Bearer other\r\n\r\n",
                "tok"
            )
            .unwrap_err()
            .0,
            400
        );
        // Empty Origin header still rejected
        assert_eq!(
            validate_and_prepare_request_head(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nOrigin:\r\nAuthorization: Bearer tok\r\n\r\n",
                "tok"
            )
            .unwrap_err()
            .0,
            403
        );
        // Simultaneous Content-Length + Transfer-Encoding smuggling blocked with 400
        assert_eq!(
            validate_and_prepare_request_head(
                b"POST /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer tok\r\nContent-Length: 5\r\nTransfer-Encoding: chunked\r\n\r\n",
                "tok"
            )
            .unwrap_err()
            .0,
            400
        );
        // Valid Transfer-Encoding: chunked accepted
        let v = validate_and_prepare_request_head(
            b"POST /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer tok\r\nTransfer-Encoding: chunked\r\n\r\n",
            "tok",
        )
        .expect("chunked request must be accepted");
        assert!(v.is_chunked);
        assert_eq!(v.content_length, 0);
    }

    #[test]
    fn path_traversal_blocked_on_allowlisted_routes() {
        let traversal_paths = [
            "/api/mesh/join-requests/../../bots",
            "/api/mesh/join-requests/%2e%2e/bots",
            "/api/mesh/join-requests/%2E%2E/bots",
            "/api/mesh/join-requests/req1/extra",
            "/api/mesh/join-requests/",
            "/api/bots/../files/raw?ticket=t1",
            "/api/bots/%2e%2e/files/raw?ticket=t1",
            "/api/bots/b1%2fb2/files/raw?ticket=t1",
            "/api/bots/b1\\b2/files/raw?ticket=t1",
        ];
        for path in traversal_paths {
            let req = format!("GET {path} HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n");
            let err = validate_and_prepare_request_head(req.as_bytes(), "secret")
                .expect_err(&format!("expected rejection for {path}"));
            assert!(
                err.0 == 400 || err.0 == 401,
                "unexpected status {} for {path}",
                err.0
            );
        }

        // Valid single-segment allowlisted paths succeed
        assert!(validate_and_prepare_request_head(
            b"GET /api/mesh/join-requests/req_123 HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
            "secret"
        )
        .is_ok());
        assert!(validate_and_prepare_request_head(
            b"GET /api/bots/bot_1/files/raw?ticket=abc HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
            "secret"
        )
        .is_ok());
    }

    #[test]
    fn pipelined_unauthorized_second_request_is_blocked() {
        let upstream_hits = Arc::new(AtomicUsize::new(0));
        let hits_bg = Arc::clone(&upstream_hits);
        let upstream_listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let upstream_addr = upstream_listener.local_addr().unwrap();
        let upstream_thread = std::thread::spawn(move || {
            upstream_listener.set_nonblocking(false).unwrap();
            if let Ok((mut conn, _)) = upstream_listener.accept() {
                hits_bg.fetch_add(1, Ordering::SeqCst);
                let mut buf = [0u8; 2048];
                let _ = conn.read(&mut buf);
                let _ = conn.write_all(
                    b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok",
                );
            }
        });

        let link = format!("{}://{upstream_addr}#token=secret123", "http");
        let mut handle = TunnelHandle::start(&link, "").expect("start tunnel");

        // Send a pipelined pair: allowlisted first request + unauthorized second request on same TCP stream
        let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
        s.write_all(
            b"GET /api/mesh/join-requests/req1 HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: keep-alive\r\n\r\nGET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n",
        )
        .unwrap();
        let mut resp = String::new();
        s.read_to_string(&mut resp).unwrap();
        assert!(
            resp.starts_with("HTTP/1.1 400"),
            "pipelined unauthorized request must be blocked with 400, got: {resp}"
        );
        assert_eq!(
            upstream_hits.load(Ordering::SeqCst),
            0,
            "pipelined request must never reach upstream"
        );

        // Clean up upstream accept thread by sending one valid request
        let mut s2 = std::net::TcpStream::connect(handle.local_addr()).unwrap();
        s2.write_all(
            b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer secret123\r\n\r\n",
        )
        .unwrap();
        let mut resp2 = String::new();
        s2.read_to_string(&mut resp2).unwrap();
        assert!(resp2.contains("HTTP/1.1 200 OK"));

        handle.stop();
        let _ = upstream_thread.join();
    }

    #[test]
    fn tunnel_keep_alive_pool_reuses_upstream_and_rotates_token_live() {
        let accepts = Arc::new(AtomicUsize::new(0));
        let accepts_bg = Arc::clone(&accepts);
        let upstream_listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let upstream_addr = upstream_listener.local_addr().unwrap();
        let upstream_thread = std::thread::spawn(move || {
            // Accept ONE upstream TCP connection and serve 3 sequential keep-alive requests on it!
            let (mut conn, _) = upstream_listener.accept().unwrap();
            accepts_bg.fetch_add(1, Ordering::SeqCst);
            let mut acc = Vec::new();
            let mut tmp = [0u8; 4096];
            for idx in 0..3 {
                // Read full HTTP/1.1 request (headers + Content-Length body)
                let head_end = loop {
                    if let Some(pos) = acc.windows(4).position(|w| w == b"\r\n\r\n") {
                        break pos + 4;
                    }
                    let n = conn.read(&mut tmp).unwrap_or(0);
                    if n == 0 {
                        return;
                    }
                    acc.extend_from_slice(&tmp[..n]);
                };
                let head_str = String::from_utf8_lossy(&acc[..head_end]).into_owned();
                let cl: usize = head_str
                    .lines()
                    .find_map(|l| {
                        let (k, v) = l.split_once(':')?;
                        k.eq_ignore_ascii_case("content-length")
                            .then(|| v.trim().parse::<usize>().ok())
                            .flatten()
                    })
                    .unwrap_or(0);
                while acc.len() < head_end + cl {
                    let n = conn.read(&mut tmp).unwrap_or(0);
                    if n == 0 {
                        return;
                    }
                    acc.extend_from_slice(&tmp[..n]);
                }
                acc.drain(..head_end + cl);

                assert!(
                    head_str.contains("Connection: keep-alive\r\n"),
                    "expected keep-alive on req {idx}: {head_str}"
                );
                if head_str.starts_with("POST /api/tailscale ") {
                    let body = r#"{"ok":true,"apiToken":"rotated_tok_999"}"#;
                    let resp = format!(
                        "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: keep-alive\r\n\r\n{body}",
                        body.len()
                    );
                    conn.write_all(resp.as_bytes()).unwrap();
                } else {
                    let body = format!(r#"{{"req":{idx}}}"#);
                    let resp = format!(
                        "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: keep-alive\r\n\r\n{body}",
                        body.len()
                    );
                    conn.write_all(resp.as_bytes()).unwrap();
                }
            }
        });

        let link = format!("{}://{upstream_addr}#token=initial_tok", "http");
        let mut handle = TunnelHandle::start(&link, "").expect("start tunnel");

        // Request 1: GET /api/bots with initial_tok
        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer initial_tok\r\n\r\n",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.contains(r#"{"req":0}"#), "got: {resp}");
        }
        assert_eq!(handle.pooled_idle_conns(), 1, "healthy upstream conn must be pooled");

        // Request 2: POST /api/tailscale rotates apiToken live on the SAME pooled upstream socket!
        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"POST /api/tailscale HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer initial_tok\r\nContent-Length: 2\r\n\r\n{}",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.contains("rotated_tok_999"), "got: {resp}");
        }
        assert_eq!(handle.active_token(), "rotated_tok_999");

        // Old token is now rejected with 401!
        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer initial_tok\r\n\r\n",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.starts_with("HTTP/1.1 401"), "old token must fail: {resp}");
        }

        // Request 3: New rotated token succeeds on the SAME single pooled upstream socket!
        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer rotated_tok_999\r\n\r\n",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.contains(r#"{"req":2}"#), "got: {resp}");
        }

        handle.stop();
        let _ = upstream_thread.join();
        assert_eq!(
            accepts.load(Ordering::SeqCst),
            1,
            "all 3 HTTP requests must reuse 1 pooled upstream TCP socket"
        );
    }

    #[test]
    fn tunnel_supports_chunked_request_and_response_streaming() {
        let upstream_listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let upstream_addr = upstream_listener.local_addr().unwrap();
        let upstream_thread = std::thread::spawn(move || {
            let (mut conn, _) = upstream_listener.accept().unwrap();
            let mut buf = Vec::new();
            let mut tmp = [0u8; 1024];
            while !buf.windows(5).any(|w| w == b"0\r\n\r\n") {
                let n = conn.read(&mut tmp).unwrap_or(0);
                if n == 0 {
                    break;
                }
                buf.extend_from_slice(&tmp[..n]);
            }
            let req = String::from_utf8_lossy(&buf);
            assert!(req.contains("Transfer-Encoding: chunked\r\n"), "got: {req}");
            assert!(req.contains("5\r\nhello\r\n0\r\n\r\n"), "got: {req}");
            conn.write_all(
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: keep-alive\r\n\r\n6\r\nworld!\r\n0\r\n\r\n",
            )
            .unwrap();
        });

        let link = format!("{}://{upstream_addr}#token=tok1", "http");
        let mut handle = TunnelHandle::start(&link, "").expect("start tunnel");

        let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
        s.write_all(
            b"POST /api/upload HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer tok1\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n0\r\n\r\n",
        )
        .unwrap();
        let mut resp = String::new();
        s.read_to_string(&mut resp).unwrap();
        assert!(resp.contains("HTTP/1.1 200 OK"), "got: {resp}");
        assert!(resp.contains("6\r\nworld!\r\n0\r\n\r\n"), "got: {resp}");

        handle.stop();
        let _ = upstream_thread.join();
    }

    #[test]
    fn json_race_spec_picks_reachable_candidate_and_sets_matched_link() {
        let _test_guard = GLOBAL_TUNNEL_TEST_LOCK.lock().unwrap_or_else(|e| e.into_inner());
        let good_listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let good_addr = good_listener.local_addr().unwrap();
        let accept_thread = std::thread::spawn(move || {
            let _ = good_listener.accept();
        });

        // Closed port for candidate 0, live listener for candidate 1
        let dead_listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let dead_addr = dead_listener.local_addr().unwrap();
        drop(dead_listener);

        let race_json = serde_json::json!({
            "candidates": [
                {"link": format!("tcp://{dead_addr}"), "token": "bad_tok"},
                {"link": format!("tcp://{good_addr}"), "token": "good_tok"}
            ],
            "directTimeoutMs": 500,
            "staggerMs": 100,
            "directOnly": true
        })
        .to_string();

        let gen_before = current_tunnel_generation();
        let resp_str = start_global_tunnel_json(&race_json, "");
        let gen_after = current_tunnel_generation();
        assert!(gen_after > gen_before);

        let v: serde_json::Value = serde_json::from_str(&resp_str).unwrap();
        assert!(v["url"].as_str().is_some(), "expected url, got: {resp_str}");
        assert_eq!(v["token"], "good_tok");
        assert_eq!(v["matchedLink"], format!("tcp://{good_addr}"));

        stop_global_tunnel();
        assert!(current_tunnel_generation() > gen_after);
        let _ = accept_thread.join();
    }

    #[test]
    fn strict_content_length_chunk_size_and_duplicate_response_cl_rejected() {
        // Content-Length: +5, -5, and non-ASCII whitespace rejected with 400
        for bad_cl in ["+5", "-5", "5\u{00A0}", ""] {
            let req = format!(
                "POST /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer tok\r\nContent-Length: {bad_cl}\r\n\r\n"
            );
            assert_eq!(
                validate_and_prepare_request_head(req.as_bytes(), "tok")
                    .expect_err(&format!("expected 400 for Content-Length: {bad_cl:?}"))
                    .0,
                400
            );
        }

        // Chunk size +10, -1, and non-ASCII whitespace rejected
        assert!(parse_chunk_size(b"+10\r\n").is_err());
        assert!(parse_chunk_size(b"-1\r\n").is_err());
        assert!(parse_chunk_size("10\u{00A0}\r\n".as_bytes()).is_err());
        assert!(parse_chunk_size(b"10\r1\r\n").is_err());
        assert_eq!(parse_chunk_size(b" \t1a;ext=1\r\n").unwrap(), 0x1a);

        // Response head: conflicting duplicate Content-Length rejected; identical duplicate forces upstream_close
        assert!(parse_response_head(
            b"HTTP/1.1 200 OK\r\nContent-Length: 5\r\nContent-Length: 10\r\n\r\n"
        )
        .is_err());
        assert!(parse_response_head(b"HTTP/1.1 200 OK\r\nContent-Length: +5\r\n\r\n").is_err());
        let dup_same = parse_response_head(
            b"HTTP/1.1 200 OK\r\nContent-Length: 5\r\nContent-Length: 5\r\nConnection: keep-alive\r\n\r\n",
        )
        .unwrap();
        assert!(dup_same.upstream_close, "duplicate CL must force upstream_close");
        let both_cl_te = parse_response_head(
            b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nContent-Length: 5\r\nConnection: keep-alive\r\n\r\n",
        )
        .unwrap();
        assert!(both_cl_te.upstream_close, "TE+CL response must force upstream_close");
    }

    #[test]
    fn unbounded_and_malformed_chunk_trailers_rejected() {
        let rt = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .unwrap();
        let metrics = Arc::new(TunnelMetrics {
            active_conns: AtomicU64::new(0),
            total_conns: AtomicU64::new(0),
            bytes_proxied: AtomicU64::new(0),
        });

        rt.block_on(async {
            // > 32 trailer lines rejected
            let mut too_many = b"0\r\n".to_vec();
            for i in 0..33 {
                too_many.extend_from_slice(format!("X-T-{i}: val\r\n").as_bytes());
            }
            too_many.extend_from_slice(b"\r\n");
            let mut reader: &[u8] = &too_many;
            let mut sink = Vec::new();
            assert!(
                forward_chunked_stream(&mut reader, &[], &mut sink, &metrics, None, 0)
                    .await
                    .is_err(),
                "must reject > 32 trailer lines"
            );

            // > 8 KiB trailer bytes rejected
            let mut too_big = b"0\r\nX-Big: ".to_vec();
            too_big.extend_from_slice(&vec![b'a'; 8 * 1024 + 16]);
            too_big.extend_from_slice(b"\r\n\r\n");
            let mut reader: &[u8] = &too_big;
            let mut sink = Vec::new();
            assert!(
                forward_chunked_stream(&mut reader, &[], &mut sink, &metrics, None, 0)
                    .await
                    .is_err(),
                "must reject > 8 KiB trailers"
            );

            // Malformed trailer missing ':' rejected
            let bad_trailer = b"0\r\nNotAHeader\r\n\r\n";
            let mut reader: &[u8] = bad_trailer;
            let mut sink = Vec::new();
            assert!(
                forward_chunked_stream(&mut reader, &[], &mut sink, &metrics, None, 0)
                    .await
                    .is_err(),
                "must reject trailer missing colon"
            );

            // Trailing bytes after 0\r\n\r\n returns Ok(false) so socket is not pooled
            let trailing = b"0\r\n\r\nSMUGGLED";
            let mut reader: &[u8] = &[];
            let mut sink = Vec::new();
            let clean = forward_chunked_stream(&mut reader, trailing, &mut sink, &metrics, None, 0)
                .await
                .unwrap();
            assert!(!clean, "unexpected trailing bytes must signal non-reusable");
        });
    }

    #[test]
    fn informational_1xx_forwards_final_response_without_poisoning_pool() {
        let upstream_listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let upstream_addr = upstream_listener.local_addr().unwrap();
        let upstream_thread = std::thread::spawn(move || {
            let (mut conn, _) = upstream_listener.accept().unwrap();
            let mut buf = [0u8; 2048];
            let _ = conn.read(&mut buf);
            // Send 100 Continue followed immediately by 200 OK in the same write
            conn.write_all(
                b"HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 4\r\nConnection: keep-alive\r\n\r\ndone",
            )
            .unwrap();
            // Second request on the SAME reused socket verifies no stale 200 bytes poisoned the pool
            let n = conn.read(&mut buf).unwrap_or(0);
            if n > 0 {
                conn.write_all(
                    b"HTTP/1.1 200 OK\r\nContent-Length: 5\r\nConnection: close\r\n\r\nclean",
                )
                .unwrap();
            }
        });

        let link = format!("{}://{upstream_addr}#token=tok1", "http");
        let mut handle = TunnelHandle::start(&link, "").expect("start tunnel");

        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer tok1\r\n\r\n",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.contains("HTTP/1.1 100 Continue\r\n\r\n"), "got: {resp}");
            assert!(resp.contains("HTTP/1.1 200 OK"), "got: {resp}");
            assert!(resp.ends_with("done"), "got: {resp}");
        }
        assert_eq!(handle.pooled_idle_conns(), 1);

        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer tok1\r\n\r\n",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.ends_with("clean"), "pool was poisoned! got: {resp}");
        }

        handle.stop();
        let _ = upstream_thread.join();
    }

    #[test]
    fn chunked_response_with_trailing_bytes_is_never_pooled() {
        let upstream_listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let upstream_addr = upstream_listener.local_addr().unwrap();
        let upstream_thread = std::thread::spawn(move || {
            let (mut conn, _) = upstream_listener.accept().unwrap();
            let mut buf = [0u8; 2048];
            let _ = conn.read(&mut buf);
            // Send chunked response + unexpected extra bytes in same write
            conn.write_all(
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: keep-alive\r\n\r\n2\r\nok\r\n0\r\n\r\nEXTRA_GARBAGE",
            )
            .unwrap();
        });

        let link = format!("{}://{upstream_addr}#token=tok1", "http");
        let mut handle = TunnelHandle::start(&link, "").expect("start tunnel");

        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer tok1\r\n\r\n",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.contains("2\r\nok\r\n0\r\n\r\n"), "got: {resp}");
        }
        assert_eq!(
            handle.pooled_idle_conns(),
            0,
            "chunked response with trailing bytes must NEVER be returned to UpstreamPool"
        );

        handle.stop();
        let _ = upstream_thread.join();
    }
}
