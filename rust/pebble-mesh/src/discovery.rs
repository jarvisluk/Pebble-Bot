use std::collections::{BTreeMap, HashMap, HashSet};
use std::net::{IpAddr, Ipv4Addr};

use blake2::digest::{Update, VariableOutput};
use blake2::Blake2bVar;
use chrono::Utc;
use serde::{Deserialize, Serialize};

use crate::identity::{format_peer_link, PeerId};
use crate::MeshError;

pub const MDNS_SERVICE_TYPE: &str = "_pebble._tcp.local.";
pub const MDNS_MULTICAST_IP4: &str = "224.0.0.251";
pub const MDNS_PORT: u16 = 5353;
pub const MDNS_DEFAULT_TTL: u32 = 120;
pub const SAS_DOMAIN_SEP: &str = "pebble-lan-sas-v1";

const DNS_TYPE_A: u16 = 1;
const DNS_TYPE_PTR: u16 = 12;
const DNS_TYPE_TXT: u16 = 16;
const DNS_TYPE_AAAA: u16 = 28;
const DNS_TYPE_SRV: u16 = 33;
const DNS_CLASS_IN: u16 = 1;
const DNS_MAX_NAME_LEN: usize = 255;

#[derive(Clone, Debug, Default)]
pub struct LanServiceInfo {
    pub peer_id: String,
    pub mesh_id: String,
    pub host_id: String,
    pub name: String,
    pub priority_tier: String,
    pub mesh_port: u16,
    pub http_port: u16,
    pub version: String,
    pub ips: Vec<Ipv4Addr>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LanDiscoveredPeer {
    pub peer_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub mesh_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub host_id: String,
    pub name: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub priority_tier: String,
    pub mesh_port: u16,
    #[serde(default, skip_serializing_if = "is_zero_u16")]
    pub http_port: u16,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub version: String,
    pub addrs: Vec<String>,
    pub mesh_link: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_seen_at: String,
}

fn is_zero_u16(v: &u16) -> bool {
    *v == 0
}

/// Truncates a string to at most `max_bytes` bytes on a valid UTF-8 char boundary.
fn truncate_utf8_bytes(s: &str, max_bytes: usize) -> &str {
    if s.len() <= max_bytes {
        return s;
    }
    let mut end = max_bytes;
    while end > 0 && !s.is_char_boundary(end) {
        end -= 1;
    }
    &s[..end]
}

fn is_link_local_ipv6(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V6(v6) => (v6.segments()[0] & 0xffc0) == 0xfe80,
        IpAddr::V4(_) => false,
    }
}

/// Excluded virtual/tunnel/loopback interface prefixes that must never be used for
/// LAN mDNS advertisement (matching Go commit `31bfcc05`).
const EXCLUDED_LAN_INTERFACE_PREFIXES: &[&str] = &[
    "utun",
    "tailscale",
    "wg",
    "docker",
    "tun",
    "tap",
    "lo",
    "awdl",
    "llw",
    "bridge",
];

/// Returns `true` if `iface_name` is a virtual, tunnel, loopback, or Apple AWDL/bridge
/// interface that should be excluded from LAN mDNS discovery advertisement.
pub fn is_excluded_lan_interface(iface_name: &str) -> bool {
    let lower = iface_name.trim().to_ascii_lowercase();
    if lower.is_empty() {
        return true;
    }
    EXCLUDED_LAN_INTERFACE_PREFIXES
        .iter()
        .any(|prefix| lower.starts_with(prefix))
}

/// Returns `true` if `ip` is an RFC 1918 private LAN IPv4 address suitable for LAN
/// mDNS advertisement (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`).
/// Excludes loopback, link-local, CGNAT (`100.64.0.0/10`), multicast, broadcast,
/// unspecified, and public addresses.
pub fn is_lan_advertise_ipv4(ip: Ipv4Addr) -> bool {
    ip.is_private()
}

/// Computes the 6-digit Short Authentication String (`"123 456"`) matching Go `ComputeSASCode`.
pub fn compute_sas_code(inviter_peer_id: &str, joiner_peer_id: &str, nonce: &str) -> String {
    let mut hasher = Blake2bVar::new(32).expect("valid blake2b output size");
    hasher.update(SAS_DOMAIN_SEP.as_bytes());
    hasher.update(&[0]);
    hasher.update(inviter_peer_id.trim().to_lowercase().as_bytes());
    hasher.update(&[0]);
    hasher.update(joiner_peer_id.trim().to_lowercase().as_bytes());
    hasher.update(&[0]);
    hasher.update(nonce.trim().as_bytes());
    let mut sum = [0u8; 32];
    hasher.finalize_variable(&mut sum).expect("blake2b finalize");
    let val = u32::from_be_bytes([sum[0], sum[1], sum[2], sum[3]]) % 1_000_000;
    format!("{:03} {:03}", val / 1000, val % 1000)
}

/// Derives the 12-hex-char Mesh ID matching Go `MeshIDFromSeed`.
pub fn mesh_id_from_seed(seed: &str) -> String {
    let s = seed.trim();
    if s.is_empty() {
        return String::new();
    }
    let mut hasher = Blake2bVar::new(32).expect("valid blake2b output size");
    hasher.update(format!("pebble-mesh-id-v1:{}", s.to_lowercase()).as_bytes());
    let mut sum = [0u8; 32];
    hasher.finalize_variable(&mut sum).expect("blake2b finalize");
    hex::encode(&sum[..6])
}

fn sanitize_dns_label(raw: &str) -> String {
    let mut out = String::new();
    for ch in raw.trim().chars() {
        if ch.is_ascii_alphanumeric() || ch == '-' || ch == '_' {
            out.push(ch);
        } else if ch == ' ' {
            out.push('-');
        }
        if out.len() >= 48 {
            break;
        }
    }
    let trimmed = out.trim_matches(|c| c == '-' || c == '_');
    if trimmed.is_empty() {
        "pebble".to_string()
    } else {
        trimmed.to_string()
    }
}

fn encode_dns_name(buf: &mut Vec<u8>, name: &str) -> Result<(), MeshError> {
    let trimmed = name.trim().trim_end_matches('.');
    if trimmed.is_empty() {
        buf.push(0);
        return Ok(());
    }
    let mut total_wire_len = 1usize; // trailing 0 byte
    for label in trimmed.split('.') {
        if label.is_empty() || label.len() > 63 {
            return Err(MeshError::InvalidDiscoveryPacket(format!(
                "invalid dns label {label:?}"
            )));
        }
        total_wire_len += 1 + label.len();
        if total_wire_len > DNS_MAX_NAME_LEN {
            return Err(MeshError::InvalidDiscoveryPacket(
                "dns name exceeds 255-byte wire limit".into(),
            ));
        }
    }
    for label in trimmed.split('.') {
        buf.push(label.len() as u8);
        buf.extend_from_slice(label.as_bytes());
    }
    buf.push(0);
    Ok(())
}

fn decode_dns_name(msg: &[u8], offset: usize) -> Result<(String, usize), MeshError> {
    if offset >= msg.len() {
        return Err(MeshError::InvalidDiscoveryPacket(
            "dns name offset out of range".into(),
        ));
    }
    let mut labels = Vec::new();
    let mut total_wire_len = 1usize;
    let mut cur = offset;
    let mut next_offset: Option<usize> = None;
    let mut jumps = 0u8;

    loop {
        if cur >= msg.len() {
            return Err(MeshError::InvalidDiscoveryPacket("truncated dns name".into()));
        }
        let tag = msg[cur];
        if tag == 0 {
            let end = next_offset.unwrap_or(cur + 1);
            let full = if labels.is_empty() {
                ".".to_string()
            } else {
                format!("{}.", labels.join("."))
            };
            return Ok((full, end));
        }
        match tag & 0xC0 {
            0xC0 => {
                if cur + 1 >= msg.len() {
                    return Err(MeshError::InvalidDiscoveryPacket(
                        "truncated dns pointer".into(),
                    ));
                }
                let ptr = (u16::from_be_bytes([msg[cur], msg[cur + 1]]) & 0x3FFF) as usize;
                if ptr >= msg.len() {
                    return Err(MeshError::InvalidDiscoveryPacket(
                        "invalid dns pointer".into(),
                    ));
                }
                if next_offset.is_none() {
                    next_offset = Some(cur + 2);
                }
                cur = ptr;
                jumps += 1;
                if jumps > 16 {
                    return Err(MeshError::InvalidDiscoveryPacket("dns pointer loop".into()));
                }
                continue;
            }
            0x00 => {
                let len = tag as usize;
                total_wire_len += 1 + len;
                if total_wire_len > DNS_MAX_NAME_LEN {
                    return Err(MeshError::InvalidDiscoveryPacket(
                        "decoded dns name exceeds 255 bytes".into(),
                    ));
                }
                cur += 1;
                if cur + len > msg.len() {
                    return Err(MeshError::InvalidDiscoveryPacket(
                        "truncated dns label".into(),
                    ));
                }
                labels.push(String::from_utf8_lossy(&msg[cur..cur + len]).to_string());
                cur += len;
            }
            _ => {
                return Err(MeshError::InvalidDiscoveryPacket(format!(
                    "invalid reserved dns label prefix 0x{tag:02x}"
                )));
            }
        }
    }
}

fn write_dns_rr(
    buf: &mut Vec<u8>,
    name: &str,
    rr_type: u16,
    rr_class: u16,
    ttl: u32,
    rdata: &[u8],
) -> Result<(), MeshError> {
    if rdata.len() > u16::MAX as usize {
        return Err(MeshError::InvalidDiscoveryPacket(format!(
            "dns rdata length {} exceeds u16::MAX",
            rdata.len()
        )));
    }
    encode_dns_name(buf, name)?;
    buf.extend_from_slice(&rr_type.to_be_bytes());
    buf.extend_from_slice(&rr_class.to_be_bytes());
    buf.extend_from_slice(&ttl.to_be_bytes());
    buf.extend_from_slice(&(rdata.len() as u16).to_be_bytes());
    buf.extend_from_slice(rdata);
    Ok(())
}

fn encode_mdns_txt(kv: &BTreeMap<String, String>) -> Vec<u8> {
    let mut buf = Vec::new();
    for (k, v) in kv {
        if k.trim().is_empty() || v.trim().is_empty() {
            continue;
        }
        let full = format!("{k}={v}");
        let entry = truncate_utf8_bytes(&full, 255);
        buf.push(entry.len() as u8);
        buf.extend_from_slice(entry.as_bytes());
    }
    if buf.is_empty() {
        buf.push(0);
    }
    buf
}

fn decode_mdns_txt(rdata: &[u8]) -> HashMap<String, String> {
    let mut out = HashMap::new();
    let mut i = 0;
    while i < rdata.len() {
        let n = rdata[i] as usize;
        i += 1;
        if n == 0 {
            continue;
        }
        if i + n > rdata.len() {
            break;
        }
        let item = String::from_utf8_lossy(&rdata[i..i + n]);
        i += n;
        if let Some((k, v)) = item.split_once('=') {
            let k = k.trim().to_lowercase();
            if !k.is_empty() {
                out.insert(k, v.trim().to_string());
            }
        }
    }
    out
}

/// Builds an mDNS PTR query packet for `_pebble._tcp.local.` matching Go `BuildMDNSQueryPacket`.
pub fn build_mdns_query_packet(
    service_type: Option<&str>,
    unicast_response: bool,
) -> Result<Vec<u8>, MeshError> {
    let svc = service_type
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .unwrap_or(MDNS_SERVICE_TYPE);
    let mut buf = Vec::with_capacity(64);
    let mut hdr = [0u8; 12];
    hdr[4..6].copy_from_slice(&1u16.to_be_bytes()); // QDCOUNT = 1
    buf.extend_from_slice(&hdr);
    encode_dns_name(&mut buf, svc)?;
    let qclass = if unicast_response {
        DNS_CLASS_IN | 0x8000
    } else {
        DNS_CLASS_IN
    };
    buf.extend_from_slice(&DNS_TYPE_PTR.to_be_bytes());
    buf.extend_from_slice(&qclass.to_be_bytes());
    Ok(buf)
}

/// Builds an mDNS announcement response packet matching Go `BuildMDNSResponsePacket`.
pub fn build_mdns_response_packet(info: &LanServiceInfo, ttl: u32) -> Result<Vec<u8>, MeshError> {
    let peer_id = info.peer_id.trim();
    if peer_id.is_empty() {
        return Err(MeshError::InvalidDiscoveryPacket(
            "peer id is required for mdns announcement".into(),
        ));
    }
    if info.mesh_port == 0 {
        return Err(MeshError::InvalidDiscoveryPacket(
            "valid mesh port is required for mdns announcement".into(),
        ));
    }
    let short_id = truncate_utf8_bytes(peer_id, 10);
    let label_base = sanitize_dns_label(&info.name);
    let raw_instance_label = format!("{label_base}-{short_id}");
    let instance_label = truncate_utf8_bytes(&raw_instance_label, 63);
    let instance_name = format!("{instance_label}.{MDNS_SERVICE_TYPE}");
    let host_target = format!("pebble-{}.local.", sanitize_dns_label(short_id));

    let mut txt = BTreeMap::new();
    txt.insert("v".into(), "1".into());
    txt.insert("peer".into(), peer_id.to_string());
    txt.insert(
        "name".into(),
        if info.name.trim().is_empty() {
            "Pebble".into()
        } else {
            info.name.trim().to_string()
        },
    );
    txt.insert("mport".into(), info.mesh_port.to_string());
    if !info.mesh_id.trim().is_empty() {
        txt.insert("mesh".into(), info.mesh_id.trim().to_string());
    }
    if !info.host_id.trim().is_empty() {
        txt.insert("host".into(), info.host_id.trim().to_string());
    }
    if !info.priority_tier.trim().is_empty() {
        txt.insert("tier".into(), info.priority_tier.trim().to_string());
    }
    if info.http_port > 0 {
        txt.insert("hport".into(), info.http_port.to_string());
    }
    if !info.version.trim().is_empty() {
        txt.insert("ver".into(), info.version.trim().to_string());
    }

    let mut ptr_rdata = Vec::new();
    encode_dns_name(&mut ptr_rdata, &instance_name)?;

    let srv_port = if info.http_port > 0 {
        info.http_port
    } else {
        info.mesh_port
    };
    let mut srv_rdata = Vec::new();
    srv_rdata.extend_from_slice(&[0u8; 4]); // priority=0, weight=0
    srv_rdata.extend_from_slice(&srv_port.to_be_bytes());
    encode_dns_name(&mut srv_rdata, &host_target)?;

    let txt_rdata = encode_mdns_txt(&txt);
    let an_count = (3 + info.ips.len()) as u16;

    let mut buf = Vec::with_capacity(256);
    let mut hdr = [0u8; 12];
    hdr[2..4].copy_from_slice(&0x8400u16.to_be_bytes()); // QR=1, AA=1
    hdr[6..8].copy_from_slice(&an_count.to_be_bytes());
    buf.extend_from_slice(&hdr);

    write_dns_rr(
        &mut buf,
        MDNS_SERVICE_TYPE,
        DNS_TYPE_PTR,
        DNS_CLASS_IN,
        ttl,
        &ptr_rdata,
    )?;
    write_dns_rr(
        &mut buf,
        &instance_name,
        DNS_TYPE_SRV,
        DNS_CLASS_IN | 0x8000,
        ttl,
        &srv_rdata,
    )?;
    write_dns_rr(
        &mut buf,
        &instance_name,
        DNS_TYPE_TXT,
        DNS_CLASS_IN | 0x8000,
        ttl,
        &txt_rdata,
    )?;
    for ip4 in &info.ips {
        write_dns_rr(
            &mut buf,
            &host_target,
            DNS_TYPE_A,
            DNS_CLASS_IN | 0x8000,
            ttl,
            &ip4.octets(),
        )?;
    }

    Ok(buf)
}

/// Parses an mDNS response packet into `LanDiscoveredPeer` records matching Go `ParseMDNSResponsePacket`.
pub fn parse_mdns_response_packet(
    pkt: &[u8],
    src_ip: Option<IpAddr>,
) -> Option<Vec<LanDiscoveredPeer>> {
    if pkt.len() < 12 {
        return None;
    }
    let flags = u16::from_be_bytes([pkt[2], pkt[3]]);
    if (flags & 0x8000) == 0 {
        return None;
    }
    let qd_count = u16::from_be_bytes([pkt[4], pkt[5]]) as usize;
    let an_count = u16::from_be_bytes([pkt[6], pkt[7]]) as usize;
    let ns_count = u16::from_be_bytes([pkt[8], pkt[9]]) as usize;
    let ar_count = u16::from_be_bytes([pkt[10], pkt[11]]) as usize;
    let mut offset = 12usize;

    for _ in 0..qd_count {
        let (_, next) = decode_dns_name(pkt, offset).ok()?;
        if next + 4 > pkt.len() {
            return None;
        }
        offset = next + 4;
    }

    let mut ptrs: HashMap<String, u32> = HashMap::new();
    let mut srvs: HashMap<String, (String, u16)> = HashMap::new();
    let mut txts: HashMap<String, HashMap<String, String>> = HashMap::new();
    let mut hosts: HashMap<String, Vec<IpAddr>> = HashMap::new();

    for _ in 0..(an_count + ns_count + ar_count) {
        let Ok((name, next)) = decode_dns_name(pkt, offset) else {
            break;
        };
        if next + 10 > pkt.len() {
            break;
        }
        let rr_type = u16::from_be_bytes([pkt[next], pkt[next + 1]]);
        let ttl = u32::from_be_bytes([pkt[next + 4], pkt[next + 5], pkt[next + 6], pkt[next + 7]]);
        let rd_len = u16::from_be_bytes([pkt[next + 8], pkt[next + 9]]) as usize;
        let rdata_start = next + 10;
        if rdata_start + rd_len > pkt.len() {
            break;
        }
        let rdata = &pkt[rdata_start..rdata_start + rd_len];
        offset = rdata_start + rd_len;
        let lower_name = name.to_lowercase();

        match rr_type {
            DNS_TYPE_PTR => {
                if lower_name == MDNS_SERVICE_TYPE.to_lowercase() {
                    if let Ok((target, _)) = decode_dns_name(pkt, rdata_start) {
                        ptrs.insert(target.to_lowercase(), ttl);
                    }
                }
            }
            DNS_TYPE_SRV if rd_len >= 6 => {
                let port = u16::from_be_bytes([rdata[4], rdata[5]]);
                if let Ok((target, _)) = decode_dns_name(pkt, rdata_start + 6) {
                    srvs.insert(lower_name, (target.to_lowercase(), port));
                }
            }
            DNS_TYPE_TXT => {
                txts.insert(lower_name, decode_mdns_txt(rdata));
            }
            DNS_TYPE_A if rd_len == 4 => {
                let ip = IpAddr::V4(Ipv4Addr::new(rdata[0], rdata[1], rdata[2], rdata[3]));
                hosts.entry(lower_name).or_default().push(ip);
            }
            DNS_TYPE_AAAA if rd_len == 16 => {
                let mut octets = [0u8; 16];
                octets.copy_from_slice(rdata);
                let ip = IpAddr::V6(std::net::Ipv6Addr::from(octets));
                if !is_link_local_ipv6(ip) {
                    hosts.entry(lower_name).or_default().push(ip);
                }
            }
            _ => {}
        }
    }

    let svc_suffix = format!(".{}", MDNS_SERVICE_TYPE.to_lowercase());
    let mut candidates: HashSet<String> = ptrs.keys().cloned().collect();
    for inst in txts.keys() {
        if inst.ends_with(&svc_suffix) {
            candidates.insert(inst.clone());
        }
    }
    if candidates.is_empty() {
        return None;
    }

    let now_str = Utc::now().to_rfc3339();
    let mut out = Vec::new();
    for inst in candidates {
        if ptrs.get(&inst).copied() == Some(0) {
            continue;
        }
        let Some(kv) = txts.get(&inst) else { continue };
        let Some(peer_str) = kv.get("peer").map(|s| s.trim()) else {
            continue;
        };
        let Ok(pid) = PeerId::parse(peer_str) else {
            continue;
        };
        let mut mesh_port = kv
            .get("mport")
            .and_then(|s| s.parse::<u16>().ok())
            .unwrap_or(0);
        let http_port = kv
            .get("hport")
            .and_then(|s| s.parse::<u16>().ok())
            .unwrap_or(0);
        let srv = srvs.get(&inst);
        if mesh_port == 0 {
            if let Some((_, p)) = srv {
                mesh_port = *p;
            }
        }
        if mesh_port == 0 {
            continue;
        }
        let mut ips = Vec::new();
        if let Some((target, _)) = srv {
            if let Some(list) = hosts.get(target) {
                ips.extend(list.iter().copied());
            }
        }
        if ips.is_empty() {
            if let Some(ip) = src_ip {
                if !is_link_local_ipv6(ip) {
                    ips.push(ip);
                }
            }
        }
        let mut addrs = Vec::new();
        let mut seen = HashSet::new();
        for ip in ips {
            let addr = match ip {
                IpAddr::V4(v4) => format!("{v4}:{mesh_port}"),
                IpAddr::V6(v6) => format!("[{v6}]:{mesh_port}"),
            };
            if seen.insert(addr.clone()) {
                addrs.push(addr);
            }
        }
        let primary_addr = addrs.first().map(|s| s.as_str()).unwrap_or("");
        let mesh_link = format_peer_link(pid, primary_addr);
        out.push(LanDiscoveredPeer {
            peer_id: pid.to_string(),
            mesh_id: kv.get("mesh").cloned().unwrap_or_default(),
            host_id: kv.get("host").cloned().unwrap_or_default(),
            name: kv
                .get("name")
                .cloned()
                .unwrap_or_else(|| "Pebble".to_string()),
            priority_tier: kv.get("tier").cloned().unwrap_or_default(),
            mesh_port,
            http_port,
            version: kv.get("ver").cloned().unwrap_or_default(),
            addrs,
            mesh_link,
            last_seen_at: now_str.clone(),
        });
    }

    if out.is_empty() {
        None
    } else {
        Some(out)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::identity::Identity;

    #[test]
    fn mdns_announcement_roundtrip_and_sas_determinism() {
        let id = Identity::generate().unwrap();
        let info = LanServiceInfo {
            peer_id: id.peer_id().to_string(),
            mesh_id: mesh_id_from_seed("cluster-alpha"),
            host_id: "mac-mini".into(),
            name: "Mac Mini".into(),
            priority_tier: "primary".into(),
            mesh_port: 9443,
            http_port: 8080,
            version: "0.1.0".into(),
            ips: vec![Ipv4Addr::new(192, 168, 1, 42)],
        };
        let pkt = build_mdns_response_packet(&info, MDNS_DEFAULT_TTL).unwrap();
        let peers = parse_mdns_response_packet(&pkt, None).expect("parsed peer");
        assert_eq!(peers.len(), 1);
        let p = &peers[0];
        assert_eq!(p.peer_id, info.peer_id);
        assert_eq!(p.mesh_id, info.mesh_id);
        assert_eq!(p.host_id, "mac-mini");
        assert_eq!(p.name, "Mac Mini");
        assert_eq!(p.mesh_port, 9443);
        assert_eq!(p.http_port, 8080);
        assert_eq!(p.addrs, vec!["192.168.1.42:9443".to_string()]);

        let query = build_mdns_query_packet(None, false).unwrap();
        assert!(query.len() > 12);

        let sas1 = compute_sas_code(&info.peer_id, &info.peer_id, "nonce-1");
        let sas2 = compute_sas_code(&info.peer_id.to_uppercase(), &info.peer_id, "nonce-1");
        assert_eq!(sas1, sas2);
        assert_eq!(sas1.len(), 7);
    }

    #[test]
    fn utf8_truncation_reserved_dns_bits_and_link_local_ipv6_filtering() {
        // Multi-byte UTF-8 truncation must not panic
        let mut txt = BTreeMap::new();
        txt.insert("name".into(), "🚀".repeat(80)); // 320 bytes
        let encoded = encode_mdns_txt(&txt);
        assert!(encoded[0] as usize <= 255);

        // Reserved DNS label bits (0x40, 0x80) rejected
        let bad_label = [0x41u8, b'a', 0x00];
        assert!(decode_dns_name(&bad_label, 0).is_err());

        // Link-local IPv6 src_ip is filtered out when no A records exist
        let id = Identity::generate().unwrap();
        let info = LanServiceInfo {
            peer_id: id.peer_id().to_string(),
            name: "NoIP".into(),
            mesh_port: 9443,
            ..Default::default()
        };
        let pkt = build_mdns_response_packet(&info, MDNS_DEFAULT_TTL).unwrap();
        let ll_v6: IpAddr = "fe80::1".parse().unwrap();
        let peers = parse_mdns_response_packet(&pkt, Some(ll_v6)).unwrap();
        assert!(peers[0].addrs.is_empty());
    }

    #[test]
    fn lan_interface_and_rfc1918_ipv4_filters() {
        for excluded in [
            "utun0",
            "utun4",
            "tailscale0",
            "wg0",
            "docker0",
            "tun0",
            "tap0",
            "lo0",
            "lo",
            "awdl0",
            "llw0",
            "bridge0",
            "BRIDGE100",
            "",
        ] {
            assert!(
                is_excluded_lan_interface(excluded),
                "{excluded:?} should be excluded"
            );
        }
        for allowed in ["en0", "en1", "eth0", "wlan0", "wlp2s0"] {
            assert!(
                !is_excluded_lan_interface(allowed),
                "{allowed:?} should be allowed"
            );
        }

        // RFC 1918 private ranges accepted
        assert!(is_lan_advertise_ipv4(Ipv4Addr::new(10, 0, 0, 1)));
        assert!(is_lan_advertise_ipv4(Ipv4Addr::new(172, 16, 0, 1)));
        assert!(is_lan_advertise_ipv4(Ipv4Addr::new(172, 31, 255, 254)));
        assert!(is_lan_advertise_ipv4(Ipv4Addr::new(192, 168, 1, 42)));

        // Non-RFC1918 ranges rejected (CGNAT/Tailscale, loopback, link-local, public, multicast)
        assert!(!is_lan_advertise_ipv4(Ipv4Addr::new(100, 64, 0, 1)));
        assert!(!is_lan_advertise_ipv4(Ipv4Addr::new(127, 0, 0, 1)));
        assert!(!is_lan_advertise_ipv4(Ipv4Addr::new(169, 254, 1, 1)));
        assert!(!is_lan_advertise_ipv4(Ipv4Addr::new(172, 15, 0, 1)));
        assert!(!is_lan_advertise_ipv4(Ipv4Addr::new(172, 32, 0, 1)));
        assert!(!is_lan_advertise_ipv4(Ipv4Addr::new(8, 8, 8, 8)));
        assert!(!is_lan_advertise_ipv4(Ipv4Addr::new(224, 0, 0, 251)));
        assert!(!is_lan_advertise_ipv4(Ipv4Addr::UNSPECIFIED));
    }
}
