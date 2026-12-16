//! Pure-Rust async local loopback proxy & QUIC-ready tunnel manager (`TunnelHandle`).
//!
//! Replaces Go's `cmd/libbothub/tunnel.go` lifecycle without a Go runtime or GC.
//! Binds strictly to `127.0.0.1:0` with `TCP_NODELAY`, enforces loopback Host & Origin
//! isolation plus constant-time Bearer token auth, and supports pluggable upstream
//! transports (`Tcp` today, QUIC/Mesh stream hook ready).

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
use tokio::sync::watch;

/// Supported Pebble tunnel link schemes.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum TunnelTransport {
    DirectTcp,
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
                .map_err(|_| std::io::Error::new(std::io::ErrorKind::TimedOut, "upstream dial timeout"))??;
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

    // Extract optional `#token=...` or `#<token>` fragment.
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

    // Extract optional `?directTimeoutMs=...`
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
        "https" => (TunnelTransport::DirectTcp, 443u16),
        "mesh" => (TunnelTransport::MeshQuic, 4433u16),
        "tailscale" => (TunnelTransport::Tailscale, 3789u16),
        "tailcat" => (TunnelTransport::Tailcat, 3789u16),
        other => return Err(TunnelError::UnsupportedTransport(other.to_owned())),
    };

    let upstream_addr = if authority.contains(':') && (!authority.starts_with('[') || authority.contains("]:")) {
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

/// Constant-time byte comparison to prevent timing leaks on Bearer token checks.
pub fn constant_time_eq(a: &[u8], b: &[u8]) -> bool {
    if a.len() != b.len() {
        return false;
    }
    let mut diff = 0u8;
    for (&x, &y) in a.iter().zip(b.iter()) {
        diff |= x ^ y;
    }
    diff == 0
}

/// Returns true iff `raw_host` resolves to loopback (`127.0.0.1`, `localhost`, `::1`).
pub fn is_loopback_host(raw_host: &str) -> bool {
    let trimmed = raw_host.trim();
    let host = if let Some(rest) = trimmed.strip_prefix('[') {
        rest.split(']').next().unwrap_or("")
    } else {
        trimmed.split(':').next().unwrap_or("")
    };
    matches!(host, "127.0.0.1" | "localhost" | "::1")
}

fn is_workspace_raw_file_path(path: &str) -> bool {
    let Some(mid) = path.strip_prefix("/api/bots/").and_then(|s| s.strip_suffix("/files/raw")) else {
        return false;
    };
    !mid.is_empty() && !mid.contains('/')
}

/// Validates HTTP request headers against Pebble's local loopback proxy security rules
/// (matching `cmd/libbothub/tunnel.go` `newTunnelProxyHandler`).
pub fn validate_proxy_request_head(head: &str, expected_token: &str) -> Result<(), (u16, &'static str)> {
    let mut lines = head.split("\r\n");
    let request_line = lines.next().unwrap_or("");
    let mut parts = request_line.split_whitespace();
    let method = parts.next().unwrap_or("");
    let target = parts.next().unwrap_or("/");
    let (path, query) = target.split_once('?').unwrap_or((target, ""));

    let mut host = "";
    let mut origin = "";
    let mut auth = "";

    for line in lines {
        if line.is_empty() {
            break;
        }
        if let Some((name, val)) = line.split_once(':') {
            let val = val.trim();
            if name.eq_ignore_ascii_case("host") {
                host = val;
            } else if name.eq_ignore_ascii_case("origin") {
                origin = val;
            } else if name.eq_ignore_ascii_case("authorization") {
                auth = val;
            }
        }
    }

    if !is_loopback_host(host) {
        return Err((403, r#"{"error":"forbidden host"}"#));
    }
    if !origin.is_empty() {
        return Err((403, r#"{"error":"cross-origin request rejected"}"#));
    }

    if let Some(provided) = auth.strip_prefix("Bearer ").map(str::trim) {
        if !provided.is_empty()
            && (expected_token.is_empty()
                || constant_time_eq(provided.as_bytes(), expected_token.as_bytes()))
        {
            return Ok(());
        }
    }

    let has_ticket = query
        .split('&')
        .any(|kv| kv.strip_prefix("ticket=").is_some_and(|v| !v.trim().is_empty()));
    let public_route = ((method == "GET" || method == "HEAD")
        && is_workspace_raw_file_path(path)
        && has_ticket)
        || (path == "/api/mesh/join" && method == "POST")
        || (path == "/api/mesh/join-requests" && method == "POST")
        || (method == "GET" && path.starts_with("/api/mesh/join-requests/"));

    if public_route {
        Ok(())
    } else {
        Err((401, r#"{"error":"unauthorized"}"#))
    }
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
    /// Starts a new local loopback tunnel proxy for `raw_link` and `explicit_token`.
    pub fn start(raw_link: &str, explicit_token: &str) -> Result<Self, TunnelError> {
        let parsed = parse_tunnel_link(raw_link)?;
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
        let local_url = format!("http://{local_addr}");

        let (shutdown_tx, mut shutdown_rx) = watch::channel(false);
        let metrics = Arc::new(TunnelMetrics {
            active_conns: AtomicU64::new(0),
            total_conns: AtomicU64::new(0),
            bytes_proxied: AtomicU64::new(0),
        });

        let expected_token = Arc::new(token.clone());
        let metrics_bg = Arc::clone(&metrics);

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
                                let Ok((mut client, _)) = accepted else {
                                    break;
                                };
                                let _ = client.set_nodelay(true);
                                let dialer = Arc::clone(&dialer);
                                let expected_token = Arc::clone(&expected_token);
                                let metrics = Arc::clone(&metrics_bg);
                                tokio::spawn(async move {
                                    metrics.active_conns.fetch_add(1, Ordering::Relaxed);
                                    metrics.total_conns.fetch_add(1, Ordering::Relaxed);
                                    let _ = handle_client_conn(&mut client, &expected_token, &dialer, &metrics).await;
                                    metrics.active_conns.fetch_sub(1, Ordering::Relaxed);
                                });
                            }
                        }
                    }
                });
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
    // Read initial HTTP request head (bounded to 16 KiB) to enforce Host/Origin/Bearer auth.
    let mut head_buf = Vec::with_capacity(2048);
    let mut tmp = [0u8; 1024];
    let header_end;
    loop {
        let n = tokio::time::timeout(Duration::from_secs(10), client.read(&mut tmp))
            .await
            .map_err(|_| std::io::Error::new(std::io::ErrorKind::TimedOut, "read header timeout"))??;
        if n == 0 {
            return Ok(());
        }
        head_buf.extend_from_slice(&tmp[..n]);
        if let Some(pos) = find_header_end(&head_buf) {
            header_end = pos;
            break;
        }
        if head_buf.len() > 16 * 1024 {
            write_http_error(client, 431, r#"{"error":"headers too large"}"#).await?;
            return Ok(());
        }
    }

    let head_str = std::str::from_utf8(&head_buf[..header_end]).unwrap_or("");
    if let Err((status, body)) = validate_proxy_request_head(head_str, expected_token) {
        write_http_error(client, status, body).await?;
        return Ok(());
    }

    let mut upstream = match dialer.dial().await {
        Ok(s) => s,
        Err(_) => {
            write_http_error(client, 502, r#"{"error":"bad gateway"}"#).await?;
            return Ok(());
        }
    };

    upstream.write_all(&head_buf).await?;
    metrics
        .bytes_proxied
        .fetch_add(head_buf.len() as u64, Ordering::Relaxed);

    let (up, down) = tokio::io::copy_bidirectional(client, &mut upstream).await?;
    metrics
        .bytes_proxied
        .fetch_add(up + down, Ordering::Relaxed);
    Ok(())
}

fn find_header_end(buf: &[u8]) -> Option<usize> {
    buf.windows(4)
        .position(|w| w == b"\r\n\r\n")
        .map(|p| p + 4)
}

async fn write_http_error(stream: &mut TcpStream, status: u16, body: &str) -> std::io::Result<()> {
    let reason = match status {
        401 => "Unauthorized",
        403 => "Forbidden",
        431 => "Request Header Fields Too Large",
        502 => "Bad Gateway",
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
            serde_json::to_string(&resp).unwrap_or_else(|_| r#"{"error":"serialize failed"}"#.into())
        }
        Err(err) => {
            let resp = TunnelStartResponse {
                url: None,
                token: None,
                matched_link: None,
                error: Some(err.to_string()),
            };
            serde_json::to_string(&resp).unwrap_or_else(|_| r#"{"error":"serialize failed"}"#.into())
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

    #[test]
    fn link_parser_extracts_token_and_timeout() {
        let p = parse_tunnel_link("mesh://10.0.0.5:4433/?directTimeoutMs=1500#token=sec_abc")
            .expect("parse mesh link");
        assert_eq!(p.transport, TunnelTransport::MeshQuic);
        assert_eq!(p.upstream_addr, "10.0.0.5:4433");
        assert_eq!(p.fragment_token.as_deref(), Some("sec_abc"));
        assert_eq!(p.direct_timeout_ms, Some(1500));
        assert_eq!(p.clean_link, "mesh://10.0.0.5:4433");
    }

    #[test]
    fn tunnel_proxies_authorized_http_and_rejects_unauthorized_or_cross_origin() {
        // Spawn a real local mock upstream HTTP server.
        let upstream_listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let upstream_addr = upstream_listener.local_addr().unwrap();
        let upstream_thread = std::thread::spawn(move || {
            if let Ok((mut conn, _)) = upstream_listener.accept() {
                let mut buf = [0u8; 1024];
                let _ = conn.read(&mut buf);
                let _ = conn.write_all(
                    b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 11\r\nConnection: close\r\n\r\n{\"ok\":true}",
                );
            }
        });

        let link = format!("http://{upstream_addr}#token=secret123");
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

        // 2. Cross-origin request -> 403
        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nOrigin: https://evil.example\r\nAuthorization: Bearer secret123\r\n\r\n",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.starts_with("HTTP/1.1 403"), "got: {resp}");
        }

        // 3. Valid Bearer token -> 200 proxied from upstream
        {
            let mut s = std::net::TcpStream::connect(handle.local_addr()).unwrap();
            s.write_all(
                b"GET /api/bots HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer secret123\r\n\r\n",
            )
            .unwrap();
            let mut resp = String::new();
            s.read_to_string(&mut resp).unwrap();
            assert!(resp.contains("HTTP/1.1 200 OK"), "got: {resp}");
            assert!(resp.contains("{\"ok\":true}"), "got: {resp}");
        }

        let st = handle.status();
        assert!(st.total_connections >= 3);
        assert!(st.bytes_proxied > 0);

        handle.stop();
        assert!(!handle.status().running);
        let _ = upstream_thread.join();
    }
}
