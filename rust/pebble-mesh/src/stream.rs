use std::fmt;

use tokio::io::{AsyncRead, AsyncReadExt, AsyncWrite, AsyncWriteExt};

use crate::MeshError;

pub const PING_REQUEST_LINE: &[u8] = b"PEBBLE-PING\n";
pub const PING_RESPONSE_LINE: &[u8] = b"PEBBLE-PONG\n";

/// Maximum framed message size (16 MiB) for length-prefixed stream frames.
pub const MAX_STREAM_FRAME_BYTES: usize = 16 * 1024 * 1024;

/// Typed QUIC stream discriminator byte matching Go `internal/mesh/node.go`.
///
/// Core 7 stream types: `0x01..0x07` (`ControlRpc`, `EventSync`, `AgentTurn`,
/// `BlobCas`, `GitPack`, `Ssh`, `Pty`). Extended types `0x08..0x0E` are also
/// supported for full wire-format parity with Go.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
#[repr(u8)]
pub enum StreamKind {
    ControlRpc = 0x01,
    EventSync = 0x02,
    AgentTurn = 0x03,
    BlobCas = 0x04,
    GitPack = 0x05,
    Ssh = 0x06,
    Pty = 0x07,
    Http = 0x08,
    PqcAuth = 0x09,
    Embedding = 0x0A,
    PortProxy = 0x0B,
    TaskTrace = 0x0C,
    DesktopVideo = 0x0D,
    DiagLog = 0x0E,
}

impl StreamKind {
    pub fn from_byte(b: u8) -> Result<Self, MeshError> {
        match b {
            0x01 => Ok(Self::ControlRpc),
            0x02 => Ok(Self::EventSync),
            0x03 => Ok(Self::AgentTurn),
            0x04 => Ok(Self::BlobCas),
            0x05 => Ok(Self::GitPack),
            0x06 => Ok(Self::Ssh),
            0x07 => Ok(Self::Pty),
            0x08 => Ok(Self::Http),
            0x09 => Ok(Self::PqcAuth),
            0x0A => Ok(Self::Embedding),
            0x0B => Ok(Self::PortProxy),
            0x0C => Ok(Self::TaskTrace),
            0x0D => Ok(Self::DesktopVideo),
            0x0E => Ok(Self::DiagLog),
            other => Err(MeshError::InvalidStreamKind(other)),
        }
    }

    pub fn as_byte(self) -> u8 {
        self as u8
    }

    pub fn is_core(self) -> bool {
        (self as u8) >= 0x01 && (self as u8) <= 0x07
    }

    pub fn name(self) -> &'static str {
        match self {
            Self::ControlRpc => "control_rpc",
            Self::EventSync => "event_sync",
            Self::AgentTurn => "agent_turn",
            Self::BlobCas => "blob_cas",
            Self::GitPack => "git_pack",
            Self::Ssh => "ssh",
            Self::Pty => "pty",
            Self::Http => "http",
            Self::PqcAuth => "pqc_auth",
            Self::Embedding => "embedding",
            Self::PortProxy => "port_proxy",
            Self::TaskTrace => "task_trace",
            Self::DesktopVideo => "desktop_video",
            Self::DiagLog => "diag_log",
        }
    }
}

impl fmt::Display for StreamKind {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.name())
    }
}

/// Writes the 1-byte `StreamKind` prefix at the start of a newly opened QUIC stream.
pub async fn write_stream_kind<W: AsyncWrite + Unpin>(
    writer: &mut W,
    kind: StreamKind,
) -> Result<(), MeshError> {
    writer.write_all(&[kind.as_byte()]).await?;
    Ok(())
}

/// Reads the 1-byte `StreamKind` prefix from an accepted QUIC stream.
pub async fn read_stream_kind<R: AsyncRead + Unpin>(
    reader: &mut R,
) -> Result<StreamKind, MeshError> {
    let mut b = [0u8; 1];
    reader.read_exact(&mut b).await?;
    StreamKind::from_byte(b[0])
}

/// Encodes a typed stream frame: `[kind:1][len:4 BE][payload:len]`.
pub fn encode_stream_frame(kind: StreamKind, payload: &[u8]) -> Result<Vec<u8>, MeshError> {
    if payload.len() > MAX_STREAM_FRAME_BYTES {
        return Err(MeshError::Transport(format!(
            "stream frame payload {} exceeds max {}",
            payload.len(),
            MAX_STREAM_FRAME_BYTES
        )));
    }
    let mut buf = Vec::with_capacity(5 + payload.len());
    buf.push(kind.as_byte());
    buf.extend_from_slice(&(payload.len() as u32).to_be_bytes());
    buf.extend_from_slice(payload);
    Ok(buf)
}

/// Decodes a typed stream frame: `[kind:1][len:4 BE][payload:len]`.
pub fn decode_stream_frame(raw: &[u8]) -> Result<(StreamKind, &[u8]), MeshError> {
    if raw.len() < 5 {
        return Err(MeshError::Transport(format!(
            "truncated stream frame header ({} bytes)",
            raw.len()
        )));
    }
    let kind = StreamKind::from_byte(raw[0])?;
    let len = u32::from_be_bytes([raw[1], raw[2], raw[3], raw[4]]) as usize;
    if len > MAX_STREAM_FRAME_BYTES {
        return Err(MeshError::Transport(format!(
            "stream frame length {len} exceeds max {MAX_STREAM_FRAME_BYTES}"
        )));
    }
    if raw.len() < 5 + len {
        return Err(MeshError::Transport(format!(
            "truncated stream frame body: got {}, expected {}",
            raw.len() - 5,
            len
        )));
    }
    Ok((kind, &raw[5..5 + len]))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn all_core_stream_kinds_roundtrip() {
        for b in 0x01u8..=0x07u8 {
            let k = StreamKind::from_byte(b).unwrap();
            assert_eq!(k.as_byte(), b);
            assert!(k.is_core());
            let encoded = encode_stream_frame(k, b"payload").unwrap();
            let (dec_k, dec_p) = decode_stream_frame(&encoded).unwrap();
            assert_eq!(dec_k, k);
            assert_eq!(dec_p, b"payload");
        }
        assert!(StreamKind::from_byte(0x00).is_err());
        let diag = StreamKind::from_byte(0x0E).unwrap();
        assert_eq!(diag, StreamKind::DiagLog);
        assert_eq!(diag.as_byte(), 0x0E);
        assert_eq!(diag.name(), "diag_log");
        assert!(!diag.is_core());
        let encoded = encode_stream_frame(diag, b"diag-entry").unwrap();
        let (dec_k, dec_p) = decode_stream_frame(&encoded).unwrap();
        assert_eq!(dec_k, StreamKind::DiagLog);
        assert_eq!(dec_p, b"diag-entry");
        assert!(StreamKind::from_byte(0x0F).is_err());
    }
}
