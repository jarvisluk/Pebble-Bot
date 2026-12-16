use std::os::unix::fs::PermissionsExt;
use std::path::PathBuf;
use std::sync::Arc;
use std::time::{SystemTime, UNIX_EPOCH};

use base64::engine::general_purpose::STANDARD as BASE64;
use base64::Engine;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tokio::io::{AsyncBufRead, AsyncBufReadExt, AsyncWriteExt, BufReader};
use tokio::net::{UnixListener, UnixStream};
use tokio::signal::unix::{signal, SignalKind};
use tokio::sync::{watch, Mutex, Semaphore};

use pebble_desktop::h264::{fragment_annex_b_to_v2, FrameMeta, NaluSummary};
use pebble_desktop::platform::{self, HidInputEvent};
use pebble_desktop::qos::{QoSController, QoSStepInput, TransportClass};

const MAX_REQUEST_LINE_BYTES: usize = 16 * 1024 * 1024;
const MAX_ANNEX_B_B64_LEN: usize = 12 * 1024 * 1024;
const MAX_CONCURRENT_CONNECTIONS: usize = 64;

#[derive(Debug, Deserialize)]
struct RpcRequest {
    #[serde(default)]
    id: Value,
    method: String,
    #[serde(default)]
    params: Value,
}

#[derive(Debug, Serialize)]
struct RpcResponse {
    id: Value,
    ok: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    result: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    error: Option<String>,
}

impl RpcResponse {
    fn ok_value(id: Value, value: Value) -> Self {
        Self {
            id,
            ok: true,
            result: Some(value),
            error: None,
        }
    }

    fn ok_serialized<T: Serialize>(id: Value, value: T) -> Self {
        match serde_json::to_value(value) {
            Ok(v) => Self::ok_value(id, v),
            Err(e) => Self::err(id, format!("result serialization error: {e}")),
        }
    }

    fn err(id: Value, message: impl Into<String>) -> Self {
        Self {
            id,
            ok: false,
            result: None,
            error: Some(message.into()),
        }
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

struct DaemonState {
    qos: Mutex<QoSController>,
    shutdown_tx: watch::Sender<bool>,
}

fn now_millis() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

fn parse_socket_arg() -> Result<PathBuf, String> {
    let mut args = std::env::args().skip(1);
    while let Some(arg) = args.next() {
        match arg.as_str() {
            "--socket" | "-s" => {
                let val = args
                    .next()
                    .ok_or_else(|| "missing value after --socket".to_string())?;
                return Ok(PathBuf::from(val));
            }
            "--help" | "-h" => {
                return Err("usage: pebble-desktopd --socket <unix-socket-path>".into());
            }
            other => {
                if let Some(stripped) = other.strip_prefix("--socket=") {
                    return Ok(PathBuf::from(stripped));
                }
                return Err(format!("unknown argument: {other}"));
            }
        }
    }
    Err("missing required argument: --socket <path>".into())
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

async fn handle_request(req: RpcRequest, state: &Arc<DaemonState>) -> (RpcResponse, bool) {
    let id = req.id;
    match req.method.as_str() {
        "ping" => (
            RpcResponse::ok_value(
                id,
                json!({
                    "pong": true,
                    "version": env!("CARGO_PKG_VERSION"),
                    "platform": platform::platform_name(),
                }),
            ),
            false,
        ),
        "list_displays" => match tokio::task::spawn_blocking(platform::list_displays).await {
            Ok(Ok(displays)) => (RpcResponse::ok_value(id, json!({ "displays": displays })), false),
            Ok(Err(e)) => (RpcResponse::err(id, e.to_string()), false),
            Err(e) => (RpcResponse::err(id, format!("list_displays task failed: {e}")), false),
        },
        "idle_seconds" => match tokio::task::spawn_blocking(platform::idle_seconds).await {
            Ok(Ok(secs)) => (RpcResponse::ok_value(id, json!({ "idle_seconds": secs })), false),
            Ok(Err(e)) => (RpcResponse::err(id, e.to_string()), false),
            Err(e) => (RpcResponse::err(id, format!("idle_seconds task failed: {e}")), false),
        },
        "qos_step" => match serde_json::from_value::<QoSStepParams>(req.params) {
            Ok(p) => {
                let mut qos = state.qos.lock().await;
                if p.reset {
                    let transport = p.transport.unwrap_or_default();
                    *qos = QoSController::new(
                        transport,
                        p.requested_preset.as_deref(),
                        p.max_viewport_dim.unwrap_or(1920),
                        p.input.now_ms,
                    );
                }
                let out = qos.step(&p.input);
                (RpcResponse::ok_serialized(id, out), false)
            }
            Err(e) => (RpcResponse::err(id, format!("invalid qos_step params: {e}")), false),
        },
        "fragment_nalu" => match serde_json::from_value::<FragmentNaluParams>(req.params) {
            Ok(p) => {
                if p.annex_b_b64.len() > MAX_ANNEX_B_B64_LEN {
                    return (
                        RpcResponse::err(
                            id,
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
                        match fragment_annex_b_to_v2(&raw, meta, p.mtu, p.emit_config) {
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
                                (RpcResponse::ok_serialized(id, dto), false)
                            }
                            Err(e) => (RpcResponse::err(id, e.to_string()), false),
                        }
                    }
                    Err(e) => (
                        RpcResponse::err(id, format!("invalid base64 in annex_b_b64: {e}")),
                        false,
                    ),
                }
            }
            Err(e) => (
                RpcResponse::err(id, format!("invalid fragment_nalu params: {e}")),
                false,
            ),
        },
        "inject_hid" => match serde_json::from_value::<HidInputEvent>(req.params) {
            Ok(ev) => match tokio::task::spawn_blocking(move || platform::inject_hid(&ev)).await {
                Ok(Ok(res)) => (RpcResponse::ok_serialized(id, res), false),
                Ok(Err(e)) => (RpcResponse::err(id, e.to_string()), false),
                Err(e) => (RpcResponse::err(id, format!("inject_hid task failed: {e}")), false),
            },
            Err(e) => (
                RpcResponse::err(id, format!("invalid inject_hid params: {e}")),
                false,
            ),
        },
        "shutdown" => (
            RpcResponse::ok_value(id, json!({ "shutting_down": true })),
            true,
        ),
        other => (RpcResponse::err(id, format!("unknown method: {other}")), false),
    }
}

async fn write_response<W: AsyncWriteExt + Unpin>(writer: &mut W, resp: &RpcResponse) -> bool {
    let mut encoded = match serde_json::to_string(resp) {
        Ok(s) => s,
        Err(e) => format!("{{\"id\":null,\"ok\":false,\"error\":\"serialization error: {e}\"}}"),
    };
    encoded.push('\n');
    if writer.write_all(encoded.as_bytes()).await.is_err() {
        return false;
    }
    writer.flush().await.is_ok()
}

async fn serve_connection(stream: UnixStream, state: Arc<DaemonState>) {
    let (reader, mut writer) = stream.into_split();
    let mut buf_reader = BufReader::with_capacity(64 * 1024, reader);

    loop {
        match read_bounded_line(&mut buf_reader, MAX_REQUEST_LINE_BYTES).await {
            Ok(BoundedRead::Eof) => break,
            Ok(BoundedRead::TooLong) => {
                let resp = RpcResponse::err(
                    Value::Null,
                    format!("request exceeds maximum line size ({MAX_REQUEST_LINE_BYTES} bytes)"),
                );
                let _ = write_response(&mut writer, &resp).await;
                break;
            }
            Err(_) => break,
            Ok(BoundedRead::Line(bytes)) => {
                let line_str = match std::str::from_utf8(&bytes) {
                    Ok(s) => s.trim(),
                    Err(e) => {
                        let resp = RpcResponse::err(Value::Null, format!("invalid UTF-8 request: {e}"));
                        if !write_response(&mut writer, &resp).await {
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
                        RpcResponse::err(Value::Null, format!("invalid JSON-RPC request: {e}")),
                        false,
                    ),
                };
                let ok_written = write_response(&mut writer, &resp).await;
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

#[tokio::main]
async fn main() {
    let socket_path = match parse_socket_arg() {
        Ok(p) => p,
        Err(msg) => {
            eprintln!("{msg}");
            std::process::exit(2);
        }
    };

    if let Some(parent) = socket_path.parent() {
        if !parent.as_os_str().is_empty() {
            let existed = parent.exists();
            if let Err(e) = std::fs::create_dir_all(parent) {
                eprintln!("failed to create socket parent dir {}: {e}", parent.display());
                std::process::exit(1);
            }
            if !existed {
                if let Err(e) = std::fs::set_permissions(parent, std::fs::Permissions::from_mode(0o700)) {
                    eprintln!("failed to chmod 0700 on {}: {e}", parent.display());
                    std::process::exit(1);
                }
            }
        }
    }
    if socket_path.exists() {
        let _ = std::fs::remove_file(&socket_path);
    }

    let listener = match UnixListener::bind(&socket_path) {
        Ok(l) => l,
        Err(e) => {
            eprintln!("failed to bind unix socket {}: {e}", socket_path.display());
            std::process::exit(1);
        }
    };
    if let Err(e) = std::fs::set_permissions(&socket_path, std::fs::Permissions::from_mode(0o600)) {
        eprintln!("failed to chmod 0600 on socket {}: {e}", socket_path.display());
        let _ = std::fs::remove_file(&socket_path);
        std::process::exit(1);
    }

    let (shutdown_tx, mut shutdown_rx) = watch::channel(false);
    let state = Arc::new(DaemonState {
        qos: Mutex::new(QoSController::new(
            TransportClass::Wan,
            Some("auto"),
            1920,
            now_millis(),
        )),
        shutdown_tx,
    });
    let conn_limit = Arc::new(Semaphore::new(MAX_CONCURRENT_CONNECTIONS));

    let mut sigterm = signal(SignalKind::terminate()).expect("failed to install SIGTERM handler");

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
                        let permit = match Arc::clone(&conn_limit).acquire_owned().await {
                            Ok(p) => p,
                            Err(_) => break,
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

    let _ = std::fs::remove_file(&socket_path);
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Cursor;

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
        let resp = RpcResponse::ok_serialized(json!(7), FailingSerialize);
        assert!(!resp.ok);
        assert!(resp.result.is_none());
        assert!(resp.error.as_deref().unwrap_or("").contains("boom"));
    }
}
