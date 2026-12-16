use std::path::PathBuf;
use std::sync::Arc;
use std::time::{SystemTime, UNIX_EPOCH};

use base64::engine::general_purpose::STANDARD as BASE64;
use base64::Engine;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader};
use tokio::net::{UnixListener, UnixStream};
use tokio::sync::{watch, Mutex};

use pebble_desktop::h264::{fragment_annex_b_to_v2, FrameMeta, NaluSummary};
use pebble_desktop::platform::{self, HidInputEvent};
use pebble_desktop::qos::{QoSController, QoSStepInput, TransportClass};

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

async fn handle_request(req: RpcRequest, state: &Arc<DaemonState>) -> (RpcResponse, bool) {
    let id = req.id;
    match req.method.as_str() {
        "ping" => (
            RpcResponse {
                id,
                ok: true,
                result: Some(json!({
                    "pong": true,
                    "version": env!("CARGO_PKG_VERSION"),
                    "platform": platform::platform_name(),
                })),
                error: None,
            },
            false,
        ),
        "list_displays" => match platform::list_displays() {
            Ok(displays) => (
                RpcResponse {
                    id,
                    ok: true,
                    result: Some(json!({ "displays": displays })),
                    error: None,
                },
                false,
            ),
            Err(e) => (
                RpcResponse {
                    id,
                    ok: false,
                    result: None,
                    error: Some(e.to_string()),
                },
                false,
            ),
        },
        "idle_seconds" => match platform::idle_seconds() {
            Ok(secs) => (
                RpcResponse {
                    id,
                    ok: true,
                    result: Some(json!({ "idle_seconds": secs })),
                    error: None,
                },
                false,
            ),
            Err(e) => (
                RpcResponse {
                    id,
                    ok: false,
                    result: None,
                    error: Some(e.to_string()),
                },
                false,
            ),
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
                (
                    RpcResponse {
                        id,
                        ok: true,
                        result: serde_json::to_value(out).ok(),
                        error: None,
                    },
                    false,
                )
            }
            Err(e) => (
                RpcResponse {
                    id,
                    ok: false,
                    result: None,
                    error: Some(format!("invalid qos_step params: {e}")),
                },
                false,
            ),
        },
        "fragment_nalu" => match serde_json::from_value::<FragmentNaluParams>(req.params) {
            Ok(p) => match BASE64.decode(p.annex_b_b64.as_bytes()) {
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
                            (
                                RpcResponse {
                                    id,
                                    ok: true,
                                    result: serde_json::to_value(dto).ok(),
                                    error: None,
                                },
                                false,
                            )
                        }
                        Err(e) => (
                            RpcResponse {
                                id,
                                ok: false,
                                result: None,
                                error: Some(e.to_string()),
                            },
                            false,
                        ),
                    }
                }
                Err(e) => (
                    RpcResponse {
                        id,
                        ok: false,
                        result: None,
                        error: Some(format!("invalid base64 in annex_b_b64: {e}")),
                    },
                    false,
                ),
            },
            Err(e) => (
                RpcResponse {
                    id,
                    ok: false,
                    result: None,
                    error: Some(format!("invalid fragment_nalu params: {e}")),
                },
                false,
            ),
        },
        "inject_hid" => match serde_json::from_value::<HidInputEvent>(req.params) {
            Ok(ev) => match platform::inject_hid(&ev) {
                Ok(res) => (
                    RpcResponse {
                        id,
                        ok: true,
                        result: serde_json::to_value(res).ok(),
                        error: None,
                    },
                    false,
                ),
                Err(e) => (
                    RpcResponse {
                        id,
                        ok: false,
                        result: None,
                        error: Some(e.to_string()),
                    },
                    false,
                ),
            },
            Err(e) => (
                RpcResponse {
                    id,
                    ok: false,
                    result: None,
                    error: Some(format!("invalid inject_hid params: {e}")),
                },
                false,
            ),
        },
        "shutdown" => {
            let _ = state.shutdown_tx.send(true);
            (
                RpcResponse {
                    id,
                    ok: true,
                    result: Some(json!({ "shutting_down": true })),
                    error: None,
                },
                true,
            )
        }
        other => (
            RpcResponse {
                id,
                ok: false,
                result: None,
                error: Some(format!("unknown method: {other}")),
            },
            false,
        ),
    }
}

async fn serve_connection(stream: UnixStream, state: Arc<DaemonState>) {
    let (reader, mut writer) = stream.into_split();
    let mut lines = BufReader::new(reader).lines();

    while let Ok(Some(line)) = lines.next_line().await {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }
        let (resp, should_close) = match serde_json::from_str::<RpcRequest>(trimmed) {
            Ok(req) => handle_request(req, &state).await,
            Err(e) => (
                RpcResponse {
                    id: Value::Null,
                    ok: false,
                    result: None,
                    error: Some(format!("invalid JSON-RPC request: {e}")),
                },
                false,
            ),
        };
        let mut encoded = match serde_json::to_string(&resp) {
            Ok(s) => s,
            Err(e) => format!(
                "{{\"id\":null,\"ok\":false,\"error\":\"serialization error: {e}\"}}"
            ),
        };
        encoded.push('\n');
        if writer.write_all(encoded.as_bytes()).await.is_err() {
            break;
        }
        let _ = writer.flush().await;
        if should_close {
            break;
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
            let _ = std::fs::create_dir_all(parent);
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
            accepted = listener.accept() => {
                match accepted {
                    Ok((stream, _)) => {
                        let st = Arc::clone(&state);
                        tokio::spawn(async move {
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
