//! Pure-Rust async local loopback proxy & QUIC-ready tunnel manager (`TunnelHandle`).
//!
//! Replaces Go's `cmd/libbothub/tunnel.go` lifecycle without a Go runtime or GC.
//! Binds strictly to `127.0.0.1:0` with `TCP_NODELAY`, enforces loopback `Host` & `Origin`
//! isolation, path-traversal protection, constant-time Bearer token auth, HTTP/1.1
//! non-pipelined `Connection: close` framing (raw bidirectional streaming only for
//! Bearer-authenticated WebSocket upgrades), and pluggable `UpstreamDialer`.

use serde::{Deserialize, Serialize};
use std::fmt;
use std::future::Future;
use std::net::SocketAddr;
use std::pin::Pin;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex, OnceLock};
use std::thread::JoinHandle;
use std::time::Duration;
use tokio::io::{AsyncRead, AsyncReadExt, AsyncWrite, AsyncWriteExt};
use tokio::net::{TcpListener, TcpStream};
use tokio::sync::{watch, Semaphore};

const MAX_HEADER_BYTES: usize = 16 * 1024;
const HEADER_READ_TIMEOUT: Duration = Duration::from_secs(10);
const MAX_CONCURRENT_CONNS: usize = 128;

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

/// Tunnel lifecycle errors.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum TunnelError {
    InvalidLink(String),
    BindFailed(String),
    RuntimeFailed(String),
    UnsupportedTransport(String),
}

impl fmt::Display for TunnelError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::InvalidLink(msg) => write!(f, "invalid tunnel link: {msg}"),
            Self::BindFailed(msg) => write!(f, "failed to bind local proxy: {msg}"),
            Self::RuntimeFailed(msg) => write!(f, "failed to start async runtime: {msg}"),
            Self::UnsupportedTransport(msg) => write!(f, "unsupported transport: {msg}"),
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

/// Trait abstracting bidirectional upstream streams (TCP now, QUIC/Mesh streams via `pebble-mesh`).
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
    pub content_length: usize,
    pub rewritten_head: Vec<u8>,
}

/// Strictly validates an HTTP/1.1 request head (excluding trailing `\r\n\r\n` or including it)
/// against Pebble's loopback proxy security rules, and produces a normalized header block
/// enforcing `Connection: close` for all non-Upgrade requests.
pub fn validate_and_prepare_request_head(
    raw_head: &[u8],
    expected_token: &str,
) -> Result<ValidatedRequest, (u16, &'static str)> {
    // Strip trailing \r\n\r\n if present.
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
    let mut has_transfer_encoding = false;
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
            kept_headers.push(line);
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
            // Stripped for non-Upgrade requests (we inject Connection: close).
        } else if name.eq_ignore_ascii_case("keep-alive")
            || name.eq_ignore_ascii_case("proxy-connection")
        {
            // Stripped to prevent keep-alive reuse across unauthenticated requests.
        } else if name.eq_ignore_ascii_case("upgrade") {
            if val_trimmed.eq_ignore_ascii_case("websocket") {
                upgrade_ws = true;
            }
            kept_headers.push(line);
        } else if name.eq_ignore_ascii_case("content-length") {
            if content_length.is_some() {
                return Err((400, r#"{"error":"duplicate content-length"}"#));
            }
            let parsed = val_trimmed
                .parse::<usize>()
                .map_err(|_| (400, r#"{"error":"invalid content-length"}"#))?;
            content_length = Some(parsed);
            kept_headers.push(line);
        } else if name.eq_ignore_ascii_case("transfer-encoding") {
            has_transfer_encoding = true;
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
    if has_transfer_encoding {
        return Err((501, r#"{"error":"transfer-encoding not supported"}"#));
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

    // Reconstruct normalized request head.
    let mut rewritten = Vec::with_capacity(head.len() + 32);
    rewritten.extend_from_slice(request_line.as_bytes());
    rewritten.extend_from_slice(b"\r\n");
    for h in kept_headers {
        rewritten.extend_from_slice(h.as_bytes());
        rewritten.extend_from_slice(b"\r\n");
    }
    if is_websocket_upgrade {
        rewritten.extend_from_slice(b"Connection: Upgrade\r\n");
    } else {
        rewritten.extend_from_slice(b"Connection: close\r\n");
    }
    rewritten.extend_from_slice(b"\r\n");

    Ok(ValidatedRequest {
        is_websocket_upgrade,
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
    token: String,
    transport: TunnelTransport,
    metrics: Arc<TunnelMetrics>,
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

        let expected_token = Arc::new(token.clone());
        let metrics_bg = Arc::clone(&metrics);
        let conn_sem = Arc::new(Semaphore::new(MAX_CONCURRENT_CONNS));

        let rt = tokio::runtime::Builder::new_current_thread()
            .enable_all()
            .build()
            .map_err(|e| TunnelError::RuntimeFailed(e.to_string()))?;

        let worker = std::thread::Builder::new()
            .name("pebble-tunnel".into())
            .spawn(move || {
                rt.block_on(async move {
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
                                        // Continue on transient OS accept errors (e.g. EMFILE/ECONNRESET).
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
                                let expected_token = Arc::clone(&expected_token);
                                let metrics = Arc::clone(&metrics_bg);
                                tokio::spawn(async move {
                                    let _permit = permit;
                                    metrics.active_conns.fetch_add(1, Ordering::Relaxed);
                                    metrics.total_conns.fetch_add(1, Ordering::Relaxed);
                                    let _ = handle_client_conn(&mut client, &expected_token, &dialer, &metrics).await;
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
            token,
            transport: parsed.transport,
            metrics,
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
        &self.token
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

async fn handle_client_conn(
    client: &mut TcpStream,
    expected_token: &str,
    dialer: &Arc<dyn UpstreamDialer>,
    metrics: &Arc<TunnelMetrics>,
) -> std::io::Result<()> {
    // Single total deadline for reading the entire header block (anti-Slowloris).
    let deadline = tokio::time::Instant::now() + HEADER_READ_TIMEOUT;
    let mut head_buf = Vec::with_capacity(2048);
    let mut tmp = [0u8; 1024];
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

    let validated = match validate_and_prepare_request_head(&head_buf[..header_end], expected_token)
    {
        Ok(v) => v,
        Err((status, body)) => {
            write_http_error(client, status, body).await?;
            return Ok(());
        }
    };

    let trailing = &head_buf[header_end..];

    // Reject pipelined trailing bytes on non-Upgrade requests past declared Content-Length.
    if !validated.is_websocket_upgrade && trailing.len() > validated.content_length {
        write_http_error(client, 400, r#"{"error":"pipelined requests not allowed"}"#).await?;
        return Ok(());
    }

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

    if validated.is_websocket_upgrade {
        // Bearer-authenticated WebSocket upgrade: forward any buffered WS frames and stream.
        if !trailing.is_empty() {
            upstream.write_all(trailing).await?;
            metrics
                .bytes_proxied
                .fetch_add(trailing.len() as u64, Ordering::Relaxed);
        }
        let (up, down) = tokio::io::copy_bidirectional(client, &mut upstream).await?;
        metrics
            .bytes_proxied
            .fetch_add(up + down, Ordering::Relaxed);
        return Ok(());
    }

    // Non-Upgrade HTTP/1.1 request: forward strictly `content_length` body bytes,
    // half-close upstream write side, stream single response back, and close client.
    if !trailing.is_empty() {
        upstream.write_all(trailing).await?;
        metrics
            .bytes_proxied
            .fetch_add(trailing.len() as u64, Ordering::Relaxed);
    }
    let remaining_body = validated.content_length.saturating_sub(trailing.len());
    if remaining_body > 0 {
        let mut limited = client.take(remaining_body as u64);
        let copied = tokio::io::copy(&mut limited, &mut upstream).await?;
        metrics
            .bytes_proxied
            .fetch_add(copied, Ordering::Relaxed);
    }
    let _ = upstream.shutdown().await;

    let resp_bytes = tokio::io::copy(&mut upstream, client).await?;
    metrics
        .bytes_proxied
        .fetch_add(resp_bytes, Ordering::Relaxed);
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
// Global singleton tunnel slot for C-ABI / JNI callers (`BothubStartTunnel`)
// ---------------------------------------------------------------------------

static GLOBAL_TUNNEL: OnceLock<Mutex<Option<TunnelHandle>>> = OnceLock::new();

fn global_slot() -> &'static Mutex<Option<TunnelHandle>> {
    GLOBAL_TUNNEL.get_or_init(|| Mutex::new(None))
}

/// Starts (or replaces) the global tunnel instance and returns JSON matching `cmd/libbothub`.
pub fn start_global_tunnel_json(raw_link: &str, explicit_token: &str) -> String {
    let mut guard = global_slot().lock().unwrap_or_else(|e| e.into_inner());
    if let Some(mut old) = guard.take() {
        old.stop();
    }
    match TunnelHandle::start(raw_link, explicit_token) {
        Ok(handle) => {
            let resp = TunnelStartResponse {
                url: Some(handle.local_url().to_owned()),
                token: if handle.token().is_empty() {
                    None
                } else {
                    Some(handle.token().to_owned())
                },
                matched_link: None,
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

/// Stops the global tunnel instance if active.
pub fn stop_global_tunnel() {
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
    fn strict_loopback_host_and_header_spoofing_checks() {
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
            upstream_listener
                .set_nonblocking(false)
                .unwrap();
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
    fn tunnel_proxies_authorized_http_and_enforces_connection_close() {
        let upstream_listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let upstream_addr = upstream_listener.local_addr().unwrap();
        let seen_head = Arc::new(Mutex::new(String::new()));
        let seen_bg = Arc::clone(&seen_head);
        let upstream_thread = std::thread::spawn(move || {
            if let Ok((mut conn, _)) = upstream_listener.accept() {
                let mut buf = [0u8; 2048];
                let n = conn.read(&mut buf).unwrap_or(0);
                *seen_bg.lock().unwrap() = String::from_utf8_lossy(&buf[..n]).into_owned();
                let _ = conn.write_all(
                    b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 11\r\nConnection: close\r\n\r\n{\"ok\":true}",
                );
            }
        });

        let link = format!("{}://{upstream_addr}#token=secret123", "http");
        let mut handle = TunnelHandle::start(&link, "").expect("start tunnel");
        assert!(handle.status().running);

        // 1. Unauthorized request -> 401
        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n")
                .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.starts_with("HTTP/1.1 401"), "got: {resp}");
        }

        // 2. Valid Bearer token with Connection: keep-alive -> rewritten to Connection: close
        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: keep-alive\r\nAuthorization: Bearer secret123\r\n\r\n",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.contains("HTTP/1.1 200 OK"), "got: {resp}");
            assert!(resp.contains("{\"ok\":true}"), "got: {resp}");
        }

        handle.stop();
        assert!(!handle.status().running);
        let _ = upstream_thread.join();

        let forwarded = seen_head.lock().unwrap();
        assert!(
            forwarded.contains("Connection: close\r\n"),
            "expected Connection: close, got: {forwarded}"
        );
        assert!(
            !forwarded.to_ascii_lowercase().contains("keep-alive"),
            "keep-alive must be stripped: {forwarded}"
        );
    }
}
