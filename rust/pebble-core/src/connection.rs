//! Deterministic connection & exponential-backoff reconnect state machine,
//! plus SSE/WS event stream deduplication and canonical `ClientStore` reducer.

use crate::models::{
    Bot, ChatMessage, ClusterPeer, ConnectionState, HostInfo, HubEvent, HubEventEnvelope,
    VaultItemMeta,
};
use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, HashSet, VecDeque};

/// Hard cap on accumulated live streaming text per bot (256 KiB).
pub const MAX_LIVE_CHUNK_BYTES: usize = 256 * 1024;

/// Exponential backoff & stability reset configuration.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BackoffConfig {
    pub base_delay_ms: u64,
    pub max_delay_ms: u64,
    pub jitter_fraction: f64,
    pub stable_reset_ms: i64,
    pub max_attempts: Option<u32>,
}

impl Default for BackoffConfig {
    fn default() -> Self {
        Self {
            base_delay_ms: 500,
            max_delay_ms: 30_000,
            jitter_fraction: 0.20,
            stable_reset_ms: 10_000,
            max_attempts: None,
        }
    }
}

impl BackoffConfig {
    /// Computes deterministic backoff delay in milliseconds for `attempt` (0-indexed)
    /// using `jitter_unit` clamped to `[-1.0, 1.0]`.
    pub fn delay_ms(&self, attempt: u32, jitter_unit: f64) -> u64 {
        let shift = attempt.min(16);
        let exp = self
            .base_delay_ms
            .saturating_mul(1u64 << shift)
            .min(self.max_delay_ms);
        let u = jitter_unit.clamp(-1.0, 1.0);
        let jittered = (exp as f64) * (1.0 + self.jitter_fraction * u);
        (jittered.round().max(100.0)) as u64
    }
}

/// Inputs driving `ReconnectStateMachine`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum ConnectionEvent {
    Connect { endpoint: String },
    Connected { conn_seq: u64 },
    TransportError { conn_seq: u64, message: String },
    Unauthorized { conn_seq: u64, message: String },
    ReconnectTimerFired { conn_seq: u64 },
    Heartbeat { conn_seq: u64 },
    Disconnect,
}

/// Side effects emitted by `ReconnectStateMachine` for the host platform to execute.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum ConnectionEffect {
    CancelTimers,
    StopEventStream,
    DialEndpoint { conn_seq: u64, endpoint: String },
    StartEventStream { conn_seq: u64 },
    ScheduleReconnect { conn_seq: u64, attempt: u32, delay_ms: u64 },
}

/// Pure, deterministic connection & reconnect state machine.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ReconnectStateMachine {
    pub state: ConnectionState,
    pub conn_seq: u64,
    pub endpoint: String,
    pub reconnect_attempts: u32,
    pub connected_at_ms: Option<i64>,
    pub last_error: Option<String>,
    pub config: BackoffConfig,
}

impl Default for ReconnectStateMachine {
    fn default() -> Self {
        Self::new(BackoffConfig::default())
    }
}

impl ReconnectStateMachine {
    pub fn new(config: BackoffConfig) -> Self {
        Self {
            state: ConnectionState::Idle,
            conn_seq: 0,
            endpoint: String::new(),
            reconnect_attempts: 0,
            connected_at_ms: None,
            last_error: None,
            config,
        }
    }

    pub fn transition(
        &mut self,
        event: ConnectionEvent,
        now_ms: i64,
        jitter_unit: f64,
    ) -> Vec<ConnectionEffect> {
        match event {
            ConnectionEvent::Connect { endpoint } => {
                self.conn_seq = self.conn_seq.wrapping_add(1);
                self.endpoint = endpoint.clone();
                self.state = ConnectionState::Connecting;
                self.reconnect_attempts = 0;
                self.connected_at_ms = None;
                self.last_error = None;
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StopEventStream,
                    ConnectionEffect::DialEndpoint {
                        conn_seq: self.conn_seq,
                        endpoint,
                    },
                ]
            }
            ConnectionEvent::Connected { conn_seq } => {
                if conn_seq != self.conn_seq {
                    return Vec::new();
                }
                self.state = ConnectionState::Connected;
                self.connected_at_ms = Some(now_ms);
                self.last_error = None;
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StartEventStream { conn_seq },
                ]
            }
            ConnectionEvent::Heartbeat { conn_seq } => {
                if conn_seq != self.conn_seq || self.state != ConnectionState::Connected {
                    return Vec::new();
                }
                self.maybe_reset_backoff(now_ms);
                Vec::new()
            }
            ConnectionEvent::Unauthorized { conn_seq, message } => {
                if conn_seq != self.conn_seq {
                    return Vec::new();
                }
                self.conn_seq = self.conn_seq.wrapping_add(1);
                self.state = ConnectionState::Unauthorized;
                self.connected_at_ms = None;
                self.last_error = Some(message);
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StopEventStream,
                ]
            }
            ConnectionEvent::TransportError { conn_seq, message } => {
                if conn_seq != self.conn_seq {
                    return Vec::new();
                }
                self.maybe_reset_backoff(now_ms);
                self.connected_at_ms = None;
                self.last_error = Some(message);

                if let Some(max) = self.config.max_attempts {
                    if self.reconnect_attempts >= max {
                        self.conn_seq = self.conn_seq.wrapping_add(1);
                        self.state = ConnectionState::Error;
                        return vec![
                            ConnectionEffect::CancelTimers,
                            ConnectionEffect::StopEventStream,
                        ];
                    }
                }

                let attempt = self.reconnect_attempts;
                self.reconnect_attempts = self.reconnect_attempts.saturating_add(1);
                self.state = ConnectionState::Reconnecting;
                let delay_ms = self.config.delay_ms(attempt, jitter_unit);
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StopEventStream,
                    ConnectionEffect::ScheduleReconnect {
                        conn_seq: self.conn_seq,
                        attempt,
                        delay_ms,
                    },
                ]
            }
            ConnectionEvent::ReconnectTimerFired { conn_seq } => {
                if conn_seq != self.conn_seq || self.state != ConnectionState::Reconnecting {
                    return Vec::new();
                }
                vec![ConnectionEffect::DialEndpoint {
                    conn_seq: self.conn_seq,
                    endpoint: self.endpoint.clone(),
                }]
            }
            ConnectionEvent::Disconnect => {
                self.conn_seq = self.conn_seq.wrapping_add(1);
                self.state = ConnectionState::Idle;
                self.reconnect_attempts = 0;
                self.connected_at_ms = None;
                self.last_error = None;
                vec![
                    ConnectionEffect::CancelTimers,
                    ConnectionEffect::StopEventStream,
                ]
            }
        }
    }

    fn maybe_reset_backoff(&mut self, now_ms: i64) {
        if let Some(start) = self.connected_at_ms {
            if now_ms.saturating_sub(start) >= self.config.stable_reset_ms {
                self.reconnect_attempts = 0;
            }
        }
    }
}

// ---------------------------------------------------------------------------
// SSE / WS Event Deduplication & ClientStore Reducer
// ---------------------------------------------------------------------------

/// Reason why `EventDeduplicator` requested a full resync.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum ResyncReason {
    EpochChanged,
    SequenceRegression,
    GapDetected,
}

/// Result of checking an incoming event against the deduplicator.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum DedupVerdict {
    Accept,
    Duplicate,
    ResyncRequired {
        expected: Option<u64>,
        got: Option<u64>,
        reason: ResyncReason,
    },
}

/// Parses an SSE event cursor in `"epoch:seq"` or plain numeric `"seq"` format.
pub fn parse_sse_cursor(raw: &str) -> Option<(Option<String>, u64)> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return None;
    }
    if let Some((ep, seq_str)) = trimmed.rsplit_once(':') {
        let ep = ep.trim();
        if !ep.is_empty() {
            if let Ok(seq) = seq_str.trim().parse::<u64>() {
                return Some((Some(ep.to_owned()), seq));
            }
        }
    }
    if let Ok(seq) = trimmed.parse::<u64>() {
        return Some((None, seq));
    }
    None
}

/// Bounded epoch + sequence + event-ID deduplicator for SSE/WS streams.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct EventDeduplicator {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_epoch: Option<String>,
    pub last_seq: Option<u64>,
    pub max_seen_ids: usize,
    #[serde(default)]
    seen_order: VecDeque<String>,
    #[serde(skip)]
    seen_set: HashSet<String>,
}

impl Default for EventDeduplicator {
    fn default() -> Self {
        Self::new(2048)
    }
}

impl EventDeduplicator {
    pub fn new(max_seen_ids: usize) -> Self {
        Self {
            last_epoch: None,
            last_seq: None,
            max_seen_ids: max_seen_ids.max(16),
            seen_order: VecDeque::new(),
            seen_set: HashSet::new(),
        }
    }

    /// Rebuilds the internal HashSet from `seen_order` after deserialization,
    /// deduplicating entries and enforcing `max_seen_ids`.
    fn rebuild_set_if_needed(&mut self) {
        let cap = self.max_seen_ids.max(16);
        self.max_seen_ids = cap;
        if self.seen_set.len() != self.seen_order.len() || self.seen_order.len() > cap {
            self.seen_set.clear();
            let mut deduped = VecDeque::with_capacity(self.seen_order.len().min(cap));
            for id in self.seen_order.drain(..) {
                if !id.is_empty() && self.seen_set.insert(id.clone()) {
                    deduped.push_back(id);
                }
            }
            while deduped.len() > cap {
                if let Some(evicted) = deduped.pop_front() {
                    self.seen_set.remove(&evicted);
                }
            }
            self.seen_order = deduped;
        }
    }

    fn record_id(&mut self, id: &str) {
        if id.is_empty() || self.seen_set.contains(id) {
            return;
        }
        if self.seen_order.len() >= self.max_seen_ids {
            if let Some(evicted) = self.seen_order.pop_front() {
                self.seen_set.remove(&evicted);
            }
        }
        self.seen_order.push_back(id.to_owned());
        self.seen_set.insert(id.to_owned());
    }

    /// Advances the deduplicator cursor (e.g. after a `ResyncRequired` event from the hub).
    pub fn advance_cursor(&mut self, epoch: Option<String>, seq: Option<u64>) {
        if let Some(ep) = epoch.filter(|s| !s.trim().is_empty()) {
            if self.last_epoch.as_deref() != Some(ep.as_str()) {
                self.seen_order.clear();
                self.seen_set.clear();
            }
            self.last_epoch = Some(ep);
        }
        if let Some(s) = seq {
            self.last_seq = Some(s);
        }
    }

    pub fn check_and_record(&mut self, seq: Option<u64>, event_id: Option<&str>) -> DedupVerdict {
        self.rebuild_set_if_needed();

        let id_clean = event_id.map(str::trim).filter(|s| !s.is_empty());
        let (parsed_epoch, parsed_seq) = match id_clean.and_then(parse_sse_cursor) {
            Some((ep, s)) => (ep, Some(s)),
            None => (None, None),
        };
        let effective_seq = seq.or(parsed_seq);

        // 1. Check epoch change first (server restart / new epoch must trigger resync, not drop).
        let epoch_changed = match (&self.last_epoch, &parsed_epoch) {
            (Some(prev_ep), Some(new_ep)) => prev_ep != new_ep,
            (None, Some(_)) => self.last_seq.is_some(),
            _ => false,
        };
        if epoch_changed {
            let expected = self.last_seq.map(|p| p.saturating_add(1));
            self.seen_order.clear();
            self.seen_set.clear();
            self.last_epoch = parsed_epoch;
            self.last_seq = effective_seq;
            if let Some(id) = id_clean {
                self.record_id(id);
            }
            return DedupVerdict::ResyncRequired {
                expected,
                got: effective_seq,
                reason: ResyncReason::EpochChanged,
            };
        }

        if self.last_epoch.is_none() && parsed_epoch.is_some() {
            self.last_epoch = parsed_epoch;
        }

        // 2. Sequence checks (regression < last_seq triggers resync; == last_seq is duplicate; > last_seq+1 is gap).
        let mut verdict = DedupVerdict::Accept;
        if let Some(s) = effective_seq {
            if let Some(prev) = self.last_seq {
                if s == prev {
                    return DedupVerdict::Duplicate;
                }
                if s < prev {
                    // Sequence regression (e.g. post-restart counter reset) -> resync instead of silently dropping!
                    let expected = prev.saturating_add(1);
                    self.seen_order.clear();
                    self.seen_set.clear();
                    self.last_seq = Some(s);
                    if let Some(id) = id_clean {
                        self.record_id(id);
                    }
                    return DedupVerdict::ResyncRequired {
                        expected: Some(expected),
                        got: Some(s),
                        reason: ResyncReason::SequenceRegression,
                    };
                }
                let expected = prev.saturating_add(1);
                if s > expected {
                    verdict = DedupVerdict::ResyncRequired {
                        expected: Some(expected),
                        got: Some(s),
                        reason: ResyncReason::GapDetected,
                    };
                }
            }
            if let Some(id) = id_clean {
                if self.seen_set.contains(id) {
                    return DedupVerdict::Duplicate;
                }
            }
            self.last_seq = Some(s);
        } else if let Some(id) = id_clean {
            if self.seen_set.contains(id) {
                return DedupVerdict::Duplicate;
            }
        }

        if let Some(id) = id_clean {
            self.record_id(id);
        }

        verdict
    }

    pub fn reset(&mut self) {
        self.last_epoch = None;
        self.last_seq = None;
        self.seen_order.clear();
        self.seen_set.clear();
    }
}

/// Maximum number of step labels retained on an active `LiveTurnState`.
pub const MAX_LIVE_TURN_STEPS: usize = 256;

/// Structured Plan B live turn state per bot, preserving ordered segments and step updates.
#[derive(Debug, Clone, PartialEq, Eq, Default, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct LiveTurnState {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub turn_id: Option<String>,
    #[serde(default)]
    pub segments: BTreeMap<u32, String>,
    #[serde(default)]
    pub steps: Vec<String>,
    #[serde(default)]
    pub finalized: bool,
}

impl LiveTurnState {
    fn total_segment_bytes(&self) -> usize {
        self.segments.values().map(String::len).sum()
    }

    /// Concatenates all ordered segments into a single rendered string (capped at `MAX_LIVE_CHUNK_BYTES`).
    pub fn rendered_text(&self) -> String {
        let cap = self.total_segment_bytes().min(MAX_LIVE_CHUNK_BYTES);
        let mut out = String::with_capacity(cap);
        for seg in self.segments.values() {
            let remaining = MAX_LIVE_CHUNK_BYTES.saturating_sub(out.len());
            if remaining == 0 {
                break;
            }
            if seg.len() <= remaining {
                out.push_str(seg);
            } else {
                let mut end = remaining;
                while end > 0 && !seg.is_char_boundary(end) {
                    end -= 1;
                }
                out.push_str(&seg[..end]);
                break;
            }
        }
        out
    }

    /// Applies an incoming `TurnChunkPayload` to this live turn state.
    pub fn push_chunk(&mut self, chunk: &crate::models::TurnChunkPayload) {
        if let Some(ref tid) = chunk.turn_id {
            if !tid.is_empty() {
                if self.turn_id.as_deref().is_some_and(|cur| cur != tid) {
                    self.segments.clear();
                    self.steps.clear();
                    self.finalized = false;
                }
                self.turn_id = Some(tid.clone());
            }
        }

        if !chunk.chunk.is_empty() {
            let current_total = self.total_segment_bytes();
            let remaining = MAX_LIVE_CHUNK_BYTES.saturating_sub(current_total);
            if remaining > 0 {
                let text_to_add = if chunk.chunk.len() <= remaining {
                    chunk.chunk.as_str()
                } else {
                    let mut end = remaining;
                    while end > 0 && !chunk.chunk.is_char_boundary(end) {
                        end -= 1;
                    }
                    &chunk.chunk[..end]
                };
                if let Some(seg_seq) = chunk.segment_seq {
                    let key = seg_seq.min(u32::MAX as u64) as u32;
                    self.segments.entry(key).or_default().push_str(text_to_add);
                } else {
                    let key = self.segments.keys().next_back().copied().unwrap_or(0);
                    self.segments.entry(key).or_default().push_str(text_to_add);
                }
            }
        }

        if let Some(ref step) = chunk.step {
            if !step.is_empty() && self.steps.len() < MAX_LIVE_TURN_STEPS {
                self.steps.push(step.clone());
            }
        }

        if chunk.finalized == Some(true) {
            self.finalized = true;
        }
    }
}

/// Outcome returned by `ClientStore::apply_event`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "status", rename_all = "snake_case")]
pub enum ReduceOutcome {
    Applied,
    DuplicateIgnored,
    ResyncRequired {
        #[serde(skip_serializing_if = "Option::is_none")]
        expected_seq: Option<u64>,
        #[serde(skip_serializing_if = "Option::is_none")]
        got_seq: Option<u64>,
    },
}

/// Compact metadata returned by `ClientStore::apply_event_with_meta` (for zero-copy stateful FFI).
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ApplyEventResult {
    pub outcome: ReduceOutcome,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub mutated_bot_id: Option<String>,
    pub needs_resync: bool,
}

/// Canonical cross-platform client state store (replaces duplicated Swift/Kotlin/TS reducers).
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ClientStore {
    #[serde(default)]
    pub connection: ConnectionState,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub host_info: Option<HostInfo>,
    #[serde(default)]
    pub bots: BTreeMap<String, Bot>,
    #[serde(default)]
    pub messages: BTreeMap<String, Vec<ChatMessage>>,
    #[serde(default)]
    pub live_chunks: BTreeMap<String, String>,
    #[serde(default)]
    pub live_turns: BTreeMap<String, LiveTurnState>,
    #[serde(default)]
    pub peers: Vec<ClusterPeer>,
    #[serde(default)]
    pub vault_items: Vec<VaultItemMeta>,
    #[serde(default)]
    pub vault_revision: u64,
    #[serde(default)]
    pub settings_revision: u64,
    #[serde(default)]
    pub needs_resync: bool,
    #[serde(default = "default_max_messages_per_bot")]
    pub max_messages_per_bot: usize,
    #[serde(default)]
    pub dedup: EventDeduplicator,
}

fn default_max_messages_per_bot() -> usize {
    200
}

impl Default for ClientStore {
    fn default() -> Self {
        Self {
            connection: ConnectionState::Idle,
            host_info: None,
            bots: BTreeMap::new(),
            messages: BTreeMap::new(),
            live_chunks: BTreeMap::new(),
            live_turns: BTreeMap::new(),
            peers: Vec::new(),
            vault_items: Vec::new(),
            vault_revision: 0,
            settings_revision: 0,
            needs_resync: false,
            max_messages_per_bot: default_max_messages_per_bot(),
            dedup: EventDeduplicator::default(),
        }
    }
}

fn insert_message_ordered(list: &mut Vec<ChatMessage>, msg: ChatMessage, max_len: usize) {
    if let Some(ts) = msg.created_at.as_deref().filter(|s| !s.is_empty()) {
        // Insert before the first existing message with a strictly greater timestamp
        // (preserving arrival order for equal timestamps).
        let pos = list
            .iter()
            .position(|m| m.created_at.as_deref().is_some_and(|existing_ts| existing_ts > ts))
            .unwrap_or(list.len());
        list.insert(pos, msg);
    } else {
        list.push(msg);
    }
    if list.len() > max_len {
        let excess = list.len() - max_len;
        list.drain(0..excess);
    }
}

impl ClientStore {
    pub fn apply_event(&mut self, envelope: HubEventEnvelope) -> ReduceOutcome {
        self.apply_event_with_meta(envelope).outcome
    }

    pub fn apply_event_with_meta(&mut self, envelope: HubEventEnvelope) -> ApplyEventResult {
        // Handle ResyncRequired before dedup so its cursor always updates self.dedup cleanly.
        if let HubEvent::ResyncRequired(payload) = envelope.event {
            let prev_expected = self.dedup.last_seq.map(|s| s.saturating_add(1));
            self.dedup
                .advance_cursor(payload.epoch.clone(), payload.latest_seq);
            self.needs_resync = true;
            return ApplyEventResult {
                outcome: ReduceOutcome::ResyncRequired {
                    expected_seq: prev_expected,
                    got_seq: payload.latest_seq,
                },
                mutated_bot_id: None,
                needs_resync: self.needs_resync,
            };
        }

        let verdict = self
            .dedup
            .check_and_record(envelope.seq, envelope.event_id.as_deref());
        let mut resync_info: Option<(Option<u64>, Option<u64>)> = None;
        match verdict {
            DedupVerdict::Duplicate => {
                return ApplyEventResult {
                    outcome: ReduceOutcome::DuplicateIgnored,
                    mutated_bot_id: None,
                    needs_resync: self.needs_resync,
                };
            }
            DedupVerdict::ResyncRequired { expected, got, .. } => {
                self.needs_resync = true;
                resync_info = Some((expected, got));
            }
            DedupVerdict::Accept => {}
        }

        let mut mutated_bot_id: Option<String> = None;

        match envelope.event {
            HubEvent::Message(msg) => {
                if let Some(bot_id) = msg.bot_id.clone().filter(|s| !s.is_empty()) {
                    mutated_bot_id = Some(bot_id.clone());
                    let list = self.messages.entry(bot_id.clone()).or_default();
                    let updated_msg = if let Some(existing) = list.iter_mut().find(|m| m.id == msg.id)
                    {
                        existing.merge_from(msg);
                        existing.clone()
                    } else {
                        insert_message_ordered(list, msg.clone(), self.max_messages_per_bot);
                        msg
                    };
                    if updated_msg.role == "assistant" {
                        let should_clear = match self.live_turns.get(&bot_id) {
                            None => true,
                            Some(active) => match (&active.turn_id, &updated_msg.turn_id) {
                                (Some(a), Some(b)) => a == b,
                                _ => true,
                            },
                        };
                        if should_clear {
                            self.live_turns.remove(&bot_id);
                            self.live_chunks.remove(&bot_id);
                        }
                    }
                    if let Some(bot) = self.bots.get_mut(&bot_id) {
                        if let Some(latest) = list.last() {
                            bot.last_message = Some(Box::new(latest.clone()));
                        }
                    }
                }
            }
            HubEvent::MessageUpdated(patch) => {
                if let Some(bot_id) = patch.bot_id.clone().filter(|s| !s.is_empty()) {
                    mutated_bot_id = Some(bot_id.clone());
                    let list = self.messages.entry(bot_id.clone()).or_default();
                    let updated_msg =
                        if let Some(existing) = list.iter_mut().find(|m| m.id == patch.id) {
                            existing.merge_from(patch);
                            existing.clone()
                        } else {
                            insert_message_ordered(list, patch.clone(), self.max_messages_per_bot);
                            patch
                        };
                    if updated_msg.role == "assistant" {
                        let should_clear = match self.live_turns.get(&bot_id) {
                            None => true,
                            Some(active) => match (&active.turn_id, &updated_msg.turn_id) {
                                (Some(a), Some(b)) => a == b,
                                _ => true,
                            },
                        };
                        if should_clear {
                            self.live_turns.remove(&bot_id);
                            self.live_chunks.remove(&bot_id);
                        }
                    }
                    if let Some(bot) = self.bots.get_mut(&bot_id) {
                        if let Some(latest) = list.last() {
                            bot.last_message = Some(Box::new(latest.clone()));
                        }
                    }
                }
            }
            HubEvent::BotStatus(bot) | HubEvent::BotCreated(bot) => {
                mutated_bot_id = Some(bot.id.clone());
                self.bots.insert(bot.id.clone(), bot);
            }
            HubEvent::BotDeleted { id } => {
                mutated_bot_id = Some(id.clone());
                self.bots.remove(&id);
                self.messages.remove(&id);
                self.live_chunks.remove(&id);
                self.live_turns.remove(&id);
            }
            HubEvent::TurnChunk(chunk) => {
                let bot_id = chunk.bot_id.clone();
                mutated_bot_id = Some(bot_id.clone());
                let turn = self.live_turns.entry(bot_id.clone()).or_default();
                turn.push_chunk(&chunk);
                let rendered = turn.rendered_text();
                self.live_chunks.insert(bot_id, rendered);
            }
            HubEvent::HostInfo(info) => {
                self.host_info = Some(info);
            }
            HubEvent::PeersChanged { peers } => {
                self.peers = peers;
            }
            HubEvent::VaultItemsSynced { items } => {
                self.vault_items = items;
                self.vault_revision = self.vault_revision.saturating_add(1);
            }
            HubEvent::VaultUpdated => {
                self.vault_revision = self.vault_revision.saturating_add(1);
            }
            HubEvent::SettingsChanged => {
                self.settings_revision = self.settings_revision.saturating_add(1);
            }
            HubEvent::SyncMerged(_) => {
                self.needs_resync = true;
            }
            HubEvent::ResyncRequired(_) => unreachable!("handled above"),
            HubEvent::Ping => {}
        }

        let outcome = if let Some((expected_seq, got_seq)) = resync_info {
            ReduceOutcome::ResyncRequired {
                expected_seq,
                got_seq,
            }
        } else {
            ReduceOutcome::Applied
        };

        ApplyEventResult {
            outcome,
            mutated_bot_id,
            needs_resync: self.needs_resync,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::models::TurnChunkPayload;

    #[test]
    fn reconnect_backoff_is_deterministic_and_resets_after_stability() {
        let mut fsm = ReconnectStateMachine::new(BackoffConfig {
            base_delay_ms: 500,
            max_delay_ms: 8_000,
            jitter_fraction: 0.20,
            stable_reset_ms: 10_000,
            max_attempts: Some(4),
        });

        let eff = fsm.transition(
            ConnectionEvent::Connect {
                endpoint: "mesh://peer-1".into(),
            },
            1_000,
            0.0,
        );
        assert_eq!(fsm.state, ConnectionState::Connecting);
        assert_eq!(fsm.conn_seq, 1);
        assert!(matches!(eff[2], ConnectionEffect::DialEndpoint { conn_seq: 1, .. }));

        assert!(fsm
            .transition(ConnectionEvent::Connected { conn_seq: 99 }, 1_100, 0.0)
            .is_empty());

        let eff = fsm.transition(ConnectionEvent::Connected { conn_seq: 1 }, 1_200, 0.0);
        assert_eq!(fsm.state, ConnectionState::Connected);
        assert!(eff.contains(&ConnectionEffect::StartEventStream { conn_seq: 1 }));

        let eff1 = fsm.transition(
            ConnectionEvent::TransportError {
                conn_seq: 1,
                message: "eof".into(),
            },
            2_000,
            0.0,
        );
        assert_eq!(fsm.state, ConnectionState::Reconnecting);
        assert!(eff1.contains(&ConnectionEffect::ScheduleReconnect {
            conn_seq: 1,
            attempt: 0,
            delay_ms: 500,
        }));

        let eff2 = fsm.transition(
            ConnectionEvent::TransportError {
                conn_seq: 1,
                message: "timeout".into(),
            },
            2_600,
            0.5,
        );
        assert!(eff2.contains(&ConnectionEffect::ScheduleReconnect {
            conn_seq: 1,
            attempt: 1,
            delay_ms: 1100,
        }));

        fsm.transition(ConnectionEvent::Connected { conn_seq: 1 }, 4_000, 0.0);
        fsm.transition(ConnectionEvent::Heartbeat { conn_seq: 1 }, 15_000, 0.0);
        assert_eq!(fsm.reconnect_attempts, 0);
    }

    #[test]
    fn unauthorized_and_max_error_fence_stale_conn_seq() {
        let mut fsm = ReconnectStateMachine::new(BackoffConfig {
            max_attempts: Some(1),
            ..Default::default()
        });
        fsm.transition(
            ConnectionEvent::Connect {
                endpoint: "mesh://peer-2".into(),
            },
            0,
            0.0,
        );
        assert_eq!(fsm.conn_seq, 1);
        fsm.transition(
            ConnectionEvent::Unauthorized {
                conn_seq: 1,
                message: "bad token".into(),
            },
            10,
            0.0,
        );
        assert_eq!(fsm.state, ConnectionState::Unauthorized);
        assert_eq!(fsm.conn_seq, 2);
        // Stale callback for conn_seq=1 must be ignored
        assert!(fsm
            .transition(ConnectionEvent::Connected { conn_seq: 1 }, 20, 0.0)
            .is_empty());

        // Max attempts reached -> Error fences conn_seq
        fsm.transition(
            ConnectionEvent::Connect {
                endpoint: "mesh://peer-2".into(),
            },
            30,
            0.0,
        );
        let seq = fsm.conn_seq;
        fsm.transition(
            ConnectionEvent::TransportError {
                conn_seq: seq,
                message: "err1".into(),
            },
            40,
            0.0,
        );
        fsm.transition(
            ConnectionEvent::TransportError {
                conn_seq: seq,
                message: "err2".into(),
            },
            50,
            0.0,
        );
        assert_eq!(fsm.state, ConnectionState::Error);
        assert_eq!(fsm.conn_seq, seq.wrapping_add(1));
    }

    #[test]
    fn store_deduplicates_events_detects_gaps_caps_chunks_and_rebuilds_dedup() {
        let mut store = ClientStore::default();

        // u64::MAX seq does not overflow on saturating_add
        let max_ev = HubEventEnvelope {
            seq: Some(u64::MAX),
            event_id: Some("ev-max".into()),
            event: HubEvent::Ping,
        };
        assert_eq!(store.apply_event(max_ev), ReduceOutcome::Applied);

        // Reset and test live_chunks cap
        store.dedup.reset();
        let big_chunk = "a".repeat(MAX_LIVE_CHUNK_BYTES + 1024);
        let chunk_ev = HubEventEnvelope {
            seq: Some(1),
            event_id: Some("ev-big".into()),
            event: HubEvent::TurnChunk(TurnChunkPayload {
                bot_id: "b1".into(),
                chunk: big_chunk,
                turn_id: None,
                segment_seq: None,
                step: None,
                finalized: None,
            }),
        };
        assert_eq!(store.apply_event(chunk_ev), ReduceOutcome::Applied);
        assert_eq!(store.live_chunks["b1"].len(), MAX_LIVE_CHUNK_BYTES);

        // Deserialized EventDeduplicator with duplicates and > max_seen_ids is cleaned on rebuild
        let mut dedup: EventDeduplicator = serde_json::from_str(
            r#"{"lastSeq":null,"maxSeenIds":16,"seenOrder":["a","a","b","c","d","e","f","g","h","i","j","k","l","m","n","o","p","q","r"]}"#,
        )
        .unwrap();
        assert_eq!(dedup.check_and_record(None, Some("r")), DedupVerdict::Duplicate);
        assert_eq!(dedup.seen_order.len(), 16);
    }

    #[test]
    fn dedup_epoch_seq_resync_regression_gap_and_resync_cursor_update() {
        let mut dedup = EventDeduplicator::default();
        assert_eq!(parse_sse_cursor("ep1:10"), Some((Some("ep1".into()), 10)));
        assert_eq!(parse_sse_cursor("42"), Some((None, 42)));
        assert_eq!(parse_sse_cursor("opaque-id"), None);

        // First event establishes epoch "ep1" and seq 10
        assert_eq!(dedup.check_and_record(None, Some("ep1:10")), DedupVerdict::Accept);
        assert_eq!(dedup.last_epoch.as_deref(), Some("ep1"));
        assert_eq!(dedup.last_seq, Some(10));

        // Exact duplicate ignored
        assert_eq!(dedup.check_and_record(None, Some("ep1:10")), DedupVerdict::Duplicate);

        // Next sequential event accepted
        assert_eq!(dedup.check_and_record(None, Some("ep1:11")), DedupVerdict::Accept);

        // Gap (11 -> 15) triggers ResyncRequired(GapDetected)
        assert_eq!(
            dedup.check_and_record(None, Some("ep1:15")),
            DedupVerdict::ResyncRequired {
                expected: Some(12),
                got: Some(15),
                reason: ResyncReason::GapDetected,
            }
        );

        // Sequence regression within same epoch (15 -> 2) triggers ResyncRequired, NOT Duplicate!
        assert_eq!(
            dedup.check_and_record(None, Some("ep1:2")),
            DedupVerdict::ResyncRequired {
                expected: Some(16),
                got: Some(2),
                reason: ResyncReason::SequenceRegression,
            }
        );
        assert_eq!(dedup.last_seq, Some(2));

        // Epoch change ("ep1" -> "ep2:1") triggers ResyncRequired(EpochChanged)
        assert_eq!(
            dedup.check_and_record(None, Some("ep2:1")),
            DedupVerdict::ResyncRequired {
                expected: Some(3),
                got: Some(1),
                reason: ResyncReason::EpochChanged,
            }
        );
        assert_eq!(dedup.last_epoch.as_deref(), Some("ep2"));
        assert_eq!(dedup.last_seq, Some(1));

        // HubEvent::ResyncRequired updates self.dedup cursor to payload.latest_seq
        let mut store = ClientStore::default();
        store.apply_event(HubEventEnvelope {
            seq: None,
            event_id: Some("ep1:5".into()),
            event: HubEvent::Ping,
        });
        let res = store.apply_event(HubEventEnvelope {
            seq: None,
            event_id: None,
            event: HubEvent::ResyncRequired(crate::models::ResyncRequiredPayload {
                epoch: Some("ep2".into()),
                latest_seq: Some(100),
            }),
        });
        assert_eq!(
            res,
            ReduceOutcome::ResyncRequired {
                expected_seq: Some(6),
                got_seq: Some(100),
            }
        );
        assert!(store.needs_resync);
        assert_eq!(store.dedup.last_epoch.as_deref(), Some("ep2"));
        assert_eq!(store.dedup.last_seq, Some(100));
        // Event 101 in ep2 is now cleanly accepted!
        let next = store.apply_event(HubEventEnvelope {
            seq: None,
            event_id: Some("ep2:101".into()),
            event: HubEvent::Ping,
        });
        assert_eq!(next, ReduceOutcome::Applied);
    }

    #[test]
    fn plan_b_live_turn_segments_selective_clear_ordered_messages_and_partial_merge() {
        let mut store = ClientStore::default();

        // Out-of-order segments for turn t2
        store.apply_event(HubEventEnvelope {
            seq: Some(1),
            event_id: None,
            event: HubEvent::TurnChunk(TurnChunkPayload {
                bot_id: "b1".into(),
                chunk: "world!".into(),
                turn_id: Some("t2".into()),
                segment_seq: Some(2),
                step: Some("synthesizing".into()),
                finalized: None,
            }),
        });
        store.apply_event(HubEventEnvelope {
            seq: Some(2),
            event_id: None,
            event: HubEvent::TurnChunk(TurnChunkPayload {
                bot_id: "b1".into(),
                chunk: "Hello, ".into(),
                turn_id: Some("t2".into()),
                segment_seq: Some(1),
                step: None,
                finalized: Some(false),
            }),
        });
        assert_eq!(store.live_chunks["b1"], "Hello, world!");
        assert_eq!(store.live_turns["b1"].turn_id.as_deref(), Some("t2"));
        assert_eq!(store.live_turns["b1"].steps, vec!["synthesizing"]);

        // Assistant message from an OLDER turn t1 must NOT clear active turn t2!
        let msg_t1: ChatMessage = serde_json::from_str(
            r#"{"id":"m2","botId":"b1","turnId":"t1","role":"assistant","text":"older reply","createdAt":"2026-12-16T10:02:00Z"}"#,
        )
        .unwrap();
        store.apply_event(HubEventEnvelope {
            seq: Some(3),
            event_id: None,
            event: HubEvent::Message(msg_t1),
        });
        assert!(store.live_turns.contains_key("b1"), "t1 message must not clear t2 live turn");
        assert_eq!(store.live_chunks["b1"], "Hello, world!");

        // Earlier-timestamped message m1 inserted BEFORE m2
        let msg_m1: ChatMessage = serde_json::from_str(
            r#"{"id":"m1","botId":"b1","role":"user","text":"hi","createdAt":"2026-12-16T10:01:00Z"}"#,
        )
        .unwrap();
        store.apply_event(HubEventEnvelope {
            seq: Some(4),
            event_id: None,
            event: HubEvent::Message(msg_m1),
        });
        let ids: Vec<&str> = store.messages["b1"].iter().map(|m| m.id.as_str()).collect();
        assert_eq!(ids, vec!["m1", "m2"]);

        // MessageUpdated merges partial fields without wiping existing text or createdAt
        let patch: ChatMessage = serde_json::from_str(
            r#"{"id":"m2","botId":"b1","role":"","costUsd":0.012,"outputTokens":42}"#,
        )
        .unwrap();
        store.apply_event(HubEventEnvelope {
            seq: Some(5),
            event_id: None,
            event: HubEvent::MessageUpdated(patch),
        });
        let m2 = store.messages["b1"].iter().find(|m| m.id == "m2").unwrap();
        assert_eq!(m2.text.as_deref(), Some("older reply"));
        assert_eq!(m2.role, "assistant");
        assert_eq!(m2.cost_usd, Some(0.012));
        assert_eq!(m2.output_tokens, Some(42));

        // Final assistant message matching turn_id "t2" DOES clear the active live turn
        let msg_t2: ChatMessage = serde_json::from_str(
            r#"{"id":"m3","botId":"b1","turnId":"t2","role":"assistant","text":"Hello, world!","createdAt":"2026-12-16T10:03:00Z"}"#,
        )
        .unwrap();
        store.apply_event(HubEventEnvelope {
            seq: Some(6),
            event_id: None,
            event: HubEvent::Message(msg_t2),
        });
        assert!(!store.live_turns.contains_key("b1"));
        assert!(!store.live_chunks.contains_key("b1"));
    }
}
