use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum TransportClass {
    Lan,
    Tailscale,
    Tailcat,
    Wan,
    Cellular,
}

impl Default for TransportClass {
    fn default() -> Self {
        Self::Wan
    }
}

impl TransportClass {
    pub fn rank(self) -> u8 {
        match self {
            TransportClass::Cellular => 0,
            TransportClass::Tailcat => 1,
            TransportClass::Wan => 2,
            TransportClass::Tailscale => 3,
            TransportClass::Lan => 4,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum VideoPreset {
    Preview,
    Low,
    Medium,
    High,
    Ultra,
}

impl Default for VideoPreset {
    fn default() -> Self {
        Self::High
    }
}

impl VideoPreset {
    pub fn rank(self) -> u8 {
        match self {
            VideoPreset::Preview => 0,
            VideoPreset::Low => 1,
            VideoPreset::Medium => 2,
            VideoPreset::High => 3,
            VideoPreset::Ultra => 4,
        }
    }

    pub fn target_fps(self) -> u32 {
        match self {
            VideoPreset::Ultra | VideoPreset::High => 60,
            VideoPreset::Medium => 30,
            VideoPreset::Low => 20,
            VideoPreset::Preview => 4,
        }
    }

    pub fn max_dim(self) -> u32 {
        match self {
            VideoPreset::Ultra => 3840,
            VideoPreset::High => 2560,
            VideoPreset::Medium => 1920,
            VideoPreset::Low => 1280,
            VideoPreset::Preview => 640,
        }
    }

    pub fn bitrate_bounds(self) -> (u32, u32, u32) {
        match self {
            VideoPreset::Ultra => (10_000, 30_000, 50_000),
            VideoPreset::High => (3_500, 14_000, 25_000),
            VideoPreset::Medium => (1_200, 4_500, 9_000),
            VideoPreset::Low => (450, 1_800, 3_500),
            VideoPreset::Preview => (250, 600, 1_000),
        }
    }

    pub fn step_down(self) -> Option<Self> {
        match self {
            VideoPreset::Ultra => Some(VideoPreset::High),
            VideoPreset::High => Some(VideoPreset::Medium),
            VideoPreset::Medium => Some(VideoPreset::Low),
            VideoPreset::Low | VideoPreset::Preview => None,
        }
    }

    pub fn step_up(self) -> Option<Self> {
        match self {
            VideoPreset::Low => Some(VideoPreset::Medium),
            VideoPreset::Medium => Some(VideoPreset::High),
            VideoPreset::High => Some(VideoPreset::Ultra),
            VideoPreset::Ultra | VideoPreset::Preview => None,
        }
    }

    pub fn as_str(self) -> &'static str {
        match self {
            VideoPreset::Preview => "preview",
            VideoPreset::Low => "low",
            VideoPreset::Medium => "medium",
            VideoPreset::High => "high",
            VideoPreset::Ultra => "ultra",
        }
    }

    pub fn parse(raw: &str) -> Option<Self> {
        match raw.trim().to_ascii_lowercase().as_str() {
            "preview" => Some(VideoPreset::Preview),
            "low" => Some(VideoPreset::Low),
            "medium" => Some(VideoPreset::Medium),
            "high" => Some(VideoPreset::High),
            "ultra" => Some(VideoPreset::Ultra),
            _ => None,
        }
    }
}

pub fn initial_auto_profile(
    transport: TransportClass,
    max_viewport_dim: u32,
) -> (VideoPreset, u32, VideoPreset, u32) {
    match transport {
        TransportClass::Cellular => {
            if max_viewport_dim > 0 && max_viewport_dim <= 1080 {
                (VideoPreset::High, 5_000, VideoPreset::High, 16_000)
            } else {
                (VideoPreset::High, 6_000, VideoPreset::Ultra, 24_000)
            }
        }
        TransportClass::Tailcat => {
            if max_viewport_dim > 0 && max_viewport_dim <= 1080 {
                (VideoPreset::High, 5_500, VideoPreset::High, 18_000)
            } else {
                (VideoPreset::High, 6_500, VideoPreset::Ultra, 25_000)
            }
        }
        TransportClass::Lan => {
            if max_viewport_dim == 0 || max_viewport_dim > 2560 {
                (VideoPreset::Ultra, 30_000, VideoPreset::Ultra, 50_000)
            } else if max_viewport_dim > 1920 {
                (VideoPreset::High, 16_000, VideoPreset::Ultra, 40_000)
            } else {
                (VideoPreset::High, 14_000, VideoPreset::High, 22_000)
            }
        }
        TransportClass::Tailscale => {
            if max_viewport_dim > 0 && max_viewport_dim <= 1080 {
                (VideoPreset::High, 8_000, VideoPreset::High, 20_000)
            } else {
                (VideoPreset::High, 12_000, VideoPreset::Ultra, 35_000)
            }
        }
        TransportClass::Wan => {
            if max_viewport_dim > 0 && max_viewport_dim <= 1080 {
                (VideoPreset::High, 6_500, VideoPreset::High, 18_000)
            } else {
                (VideoPreset::High, 8_000, VideoPreset::Ultra, 30_000)
            }
        }
    }
}

const BACKOFF_MIN_GAP_MS: u64 = 1_500;
const SEVERE_BACKOFF_MIN_GAP_MS: u64 = 800;
const EWMA_HOLD_DURATION_MS: u64 = 1_500;
const FLOOR_STEP_DOWN_HOLD_MS: u64 = 4_000;
const SEVERE_STEP_DOWN_HOLD_MS: u64 = 2_000;
const RAMP_INTERVAL_MS: u64 = 2_000;
const PRESET_UP_HOLD_LAN_MS: u64 = 2_000;
const PRESET_UP_HOLD_WAN_MS: u64 = 3_500;
const SLOW_WRITE_THRESHOLD_MS: f64 = 100.0;
const CATASTROPHIC_WRITE_MS: f64 = 800.0;
const HEALTHY_WRITE_MAX_MS: f64 = 50.0;
const EWMA_ALPHA: f64 = 0.25;
const EWMA_CONGESTED_MS: f64 = 80.0;
const EWMA_HEALTHY_MS: f64 = 35.0;
const SLOW_WRITES_FOR_ACTION: u32 = 3;
const SEVERE_RTT_MS: f64 = 500.0;
const DEFAULT_PLI_COOLDOWN_MS: u64 = 2_000;

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct QoSStepInput {
    pub now_ms: u64,
    #[serde(default)]
    pub write_ms: Option<f64>,
    #[serde(default)]
    pub frame_bytes: Option<u32>,
    #[serde(default)]
    pub is_keyframe: bool,
    #[serde(default)]
    pub rtt_ms: Option<f64>,
    #[serde(default)]
    pub decoded_fps: Option<f64>,
    #[serde(default)]
    pub dropped_frames: Option<u32>,
    #[serde(default)]
    pub queue_depth: Option<u32>,
    #[serde(default)]
    pub congestion_signal: bool,
    #[serde(default)]
    pub pli_requested: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct QoSStepOutput {
    pub preset: VideoPreset,
    pub bitrate_kbps: u32,
    pub target_fps: u32,
    pub frame_budget_ms: f64,
    pub bitrate_changed: bool,
    pub preset_changed: bool,
    pub request_keyframe: bool,
    pub ewma_write_ms: f64,
    pub budget_utilization: f64,
    pub frames_tracked: u64,
}

#[derive(Debug, Clone)]
pub struct QoSController {
    transport: TransportClass,
    max_viewport_dim: u32,
    auto_mode: bool,
    cur_preset: VideoPreset,
    max_preset: VideoPreset,
    max_ceiling_kbps: u32,
    cur_bitrate_kbps: u32,
    pli_cooldown_ms: u64,

    frames_tracked: u64,
    ewma_init: bool,
    ewma_write_ms: f64,
    consecutive_slow: u32,
    min_rtt_ms: f64,

    ewma_high_since_ms: Option<u64>,
    healthy_since_ms: Option<u64>,
    at_floor_since_ms: Option<u64>,
    last_backoff_ms: Option<u64>,
    last_ramp_ms: Option<u64>,
    last_preset_change_ms: Option<u64>,
    last_client_bad_ms: Option<u64>,
    last_pli_ms: Option<u64>,
}

impl QoSController {
    pub fn new(
        transport: TransportClass,
        requested_preset: Option<&str>,
        max_viewport_dim: u32,
        now_ms: u64,
    ) -> Self {
        let mut ctrl = Self {
            transport,
            max_viewport_dim,
            auto_mode: true,
            cur_preset: VideoPreset::High,
            max_preset: VideoPreset::Ultra,
            max_ceiling_kbps: 30_000,
            cur_bitrate_kbps: 8_000,
            pli_cooldown_ms: DEFAULT_PLI_COOLDOWN_MS,
            frames_tracked: 0,
            ewma_init: false,
            ewma_write_ms: 0.0,
            consecutive_slow: 0,
            min_rtt_ms: 0.0,
            ewma_high_since_ms: None,
            healthy_since_ms: Some(now_ms),
            at_floor_since_ms: None,
            last_backoff_ms: None,
            last_ramp_ms: Some(now_ms),
            last_preset_change_ms: Some(now_ms),
            last_client_bad_ms: None,
            last_pli_ms: None,
        };
        ctrl.apply_profile(requested_preset, max_viewport_dim, now_ms);
        ctrl
    }

    pub fn apply_profile(
        &mut self,
        requested_preset: Option<&str>,
        max_viewport_dim: u32,
        now_ms: u64,
    ) {
        if max_viewport_dim > 0 {
            self.max_viewport_dim = max_viewport_dim;
        }
        let want = requested_preset.unwrap_or("").trim().to_ascii_lowercase();
        if want.is_empty() || want == "auto" {
            self.auto_mode = true;
            let (p, init, max_p, max_ceil) =
                initial_auto_profile(self.transport, self.max_viewport_dim);
            self.cur_preset = p;
            self.cur_bitrate_kbps = init;
            self.max_preset = max_p;
            self.max_ceiling_kbps = max_ceil;
        } else {
            self.auto_mode = false;
            let resolved = VideoPreset::parse(&want).unwrap_or(VideoPreset::High);
            let (_, init, ceil) = resolved.bitrate_bounds();
            self.cur_preset = resolved;
            self.max_preset = resolved;
            self.cur_bitrate_kbps = init;
            self.max_ceiling_kbps = ceil;
        }
        self.ewma_init = false;
        self.ewma_write_ms = 0.0;
        self.consecutive_slow = 0;
        self.ewma_high_since_ms = None;
        self.at_floor_since_ms = None;
        self.healthy_since_ms = Some(now_ms);
        self.last_ramp_ms = Some(now_ms);
        self.last_preset_change_ms = Some(now_ms);
    }

    pub fn current_preset(&self) -> VideoPreset {
        self.cur_preset
    }

    pub fn current_bitrate_kbps(&self) -> u32 {
        self.cur_bitrate_kbps
    }

    fn tier_bounds(&self) -> (u32, u32, u32) {
        let (mut floor, mut init, mut ceil) = self.cur_preset.bitrate_bounds();
        if self.transport == TransportClass::Cellular && self.cur_preset == VideoPreset::Low {
            floor = 300;
        }
        if self.max_ceiling_kbps > 0 && ceil > self.max_ceiling_kbps {
            ceil = self.max_ceiling_kbps;
        }
        init = init.min(ceil);
        floor = floor.min(ceil);
        (floor, init, ceil)
    }

    fn sanitize_non_negative_f64(v: Option<f64>) -> Option<f64> {
        v.filter(|x| x.is_finite() && *x >= 0.0)
    }

    pub fn step(&mut self, input: &QoSStepInput) -> QoSStepOutput {
        let now = input.now_ms;
        let prev_bitrate = self.cur_bitrate_kbps;
        let prev_preset = self.cur_preset;

        let write_ms_opt = Self::sanitize_non_negative_f64(input.write_ms);
        let rtt_ms_opt = Self::sanitize_non_negative_f64(input.rtt_ms);
        let decoded_fps_opt = Self::sanitize_non_negative_f64(input.decoded_fps);

        let mut request_keyframe = false;
        if input.pli_requested {
            let allow_pli = match self.last_pli_ms {
                None => true,
                Some(last) => now.saturating_sub(last) >= self.pli_cooldown_ms,
            };
            if allow_pli {
                request_keyframe = true;
                self.last_pli_ms = Some(now);
            }
        }

        // Phase 1: Update write telemetry and detect write-side congestion.
        let mut write_congested = false;
        let mut write_severe = false;
        let mut write_healthy = false;
        if let Some(write_ms) = write_ms_opt {
            self.frames_tracked += 1;
            if !self.ewma_init {
                self.ewma_write_ms = write_ms;
                self.ewma_init = true;
            } else {
                self.ewma_write_ms =
                    (1.0 - EWMA_ALPHA) * self.ewma_write_ms + EWMA_ALPHA * write_ms;
            }

            if write_ms > SLOW_WRITE_THRESHOLD_MS {
                self.consecutive_slow += 1;
            } else if write_ms <= 60.0 {
                self.consecutive_slow = 0;
            }

            if self.ewma_write_ms > EWMA_CONGESTED_MS {
                if self.ewma_high_since_ms.is_none() {
                    self.ewma_high_since_ms = Some(now);
                }
            } else {
                self.ewma_high_since_ms = None;
            }

            let ewma_sustained = self
                .ewma_high_since_ms
                .is_some_and(|since| now.saturating_sub(since) >= EWMA_HOLD_DURATION_MS);
            let burst_slow = self.consecutive_slow >= SLOW_WRITES_FOR_ACTION;
            let catastrophic = write_ms >= CATASTROPHIC_WRITE_MS;

            if ewma_sustained || burst_slow || catastrophic {
                write_congested = true;
                write_severe = catastrophic;
            } else if write_ms <= HEALTHY_WRITE_MAX_MS && self.ewma_write_ms < EWMA_HEALTHY_MS {
                write_healthy = true;
            } else if write_ms > 80.0 {
                self.healthy_since_ms = Some(now);
            }
        }

        // Phase 2: Evaluate client feedback and explicit congestion signal BEFORE any ramp-up.
        let mut client_congested = false;
        let mut client_severe = false;
        let mut client_healthy = false;
        let has_client_feedback = rtt_ms_opt.is_some()
            || input.dropped_frames.is_some()
            || input.queue_depth.is_some()
            || decoded_fps_opt.is_some();
        if has_client_feedback {
            let rtt = rtt_ms_opt.unwrap_or(0.0);
            let drops = input.dropped_frames.unwrap_or(0);
            let qdepth = input.queue_depth.unwrap_or(0);
            let decoded_fps = decoded_fps_opt.unwrap_or(0.0);

            let total = decoded_fps + drops as f64;
            let drop_ratio = if drops > 0 {
                if total > 0.0 {
                    drops as f64 / total
                } else {
                    1.0
                }
            } else {
                0.0
            };

            if rtt > 0.0 && (self.min_rtt_ms <= 0.0 || rtt < self.min_rtt_ms) {
                self.min_rtt_ms = rtt;
            }

            let (congested_rtt, healthy_rtt, inflation_thresh, min_cong_rtt) =
                if self.transport == TransportClass::Lan {
                    (200.0, 80.0, 60.0, 80.0)
                } else {
                    (350.0, 180.0, 120.0, 180.0)
                };

            let rtt_inflation = if rtt > 0.0 && self.min_rtt_ms > 0.0 && rtt > self.min_rtt_ms {
                rtt - self.min_rtt_ms
            } else {
                0.0
            };
            let rtt_congested = rtt > congested_rtt
                || (self.min_rtt_ms > 0.0
                    && rtt_inflation >= inflation_thresh
                    && rtt >= min_cong_rtt);

            if drop_ratio > 0.05 || qdepth >= 4 || rtt_congested {
                client_congested = true;
                client_severe = rtt >= SEVERE_RTT_MS || drop_ratio >= 0.35 || qdepth >= 6;
            } else if decoded_fps >= 5.0
                && drops == 0
                && qdepth <= 1
                && (rtt <= 0.0 || rtt < healthy_rtt)
            {
                client_healthy = true;
            }
        }

        // Phase 3: Congestion ALWAYS takes precedence over ramp-up.
        if write_congested || input.congestion_signal || client_congested {
            if input.congestion_signal || client_congested {
                self.last_client_bad_ms = Some(now);
                self.healthy_since_ms = Some(now);
            }
            self.apply_backoff(now, write_severe || client_severe);
        } else if write_healthy || client_healthy {
            let bad_ok = !write_healthy
                || self
                    .last_client_bad_ms
                    .is_none_or(|t| now.saturating_sub(t) >= RAMP_INTERVAL_MS);
            if bad_ok || client_healthy {
                self.at_floor_since_ms = None;
                if self.healthy_since_ms.is_none() {
                    self.healthy_since_ms = Some(now);
                }
                self.maybe_ramp_up(now);
            }
        }

        let target_fps = self.cur_preset.target_fps();
        let frame_budget_ms = 1000.0 / target_fps as f64;
        let budget_utilization = if frame_budget_ms > 0.0 && self.ewma_write_ms.is_finite() {
            self.ewma_write_ms / frame_budget_ms
        } else {
            0.0
        };

        QoSStepOutput {
            preset: self.cur_preset,
            bitrate_kbps: self.cur_bitrate_kbps,
            target_fps,
            frame_budget_ms,
            bitrate_changed: self.cur_bitrate_kbps != prev_bitrate,
            preset_changed: self.cur_preset != prev_preset,
            request_keyframe,
            ewma_write_ms: self.ewma_write_ms,
            budget_utilization,
            frames_tracked: self.frames_tracked,
        }
    }

    fn apply_backoff(&mut self, now: u64, severe: bool) {
        let min_gap = if severe {
            SEVERE_BACKOFF_MIN_GAP_MS
        } else {
            BACKOFF_MIN_GAP_MS
        };
        if let Some(last) = self.last_backoff_ms {
            if now.saturating_sub(last) < min_gap {
                return;
            }
        }
        self.last_backoff_ms = Some(now);
        self.healthy_since_ms = Some(now);
        self.consecutive_slow = 0;

        let (floor, _, _) = self.tier_bounds();
        if self.cur_bitrate_kbps > floor {
            let next = if severe {
                self.cur_bitrate_kbps / 2
            } else {
                (self.cur_bitrate_kbps * 3) / 4
            }
            .max(floor);
            if next == floor && self.at_floor_since_ms.is_none() {
                self.at_floor_since_ms = Some(now);
            }
            self.cur_bitrate_kbps = next;
            return;
        }

        let Some(at_floor_since) = self.at_floor_since_ms else {
            self.at_floor_since_ms = Some(now);
            return;
        };

        let step_hold = if severe || self.transport == TransportClass::Cellular {
            SEVERE_STEP_DOWN_HOLD_MS
        } else {
            FLOOR_STEP_DOWN_HOLD_MS
        };
        if self.auto_mode && now.saturating_sub(at_floor_since) >= step_hold {
            if let Some(next_preset) = self.cur_preset.step_down() {
                self.cur_preset = next_preset;
                let (_, init, ceil) = self.tier_bounds();
                self.cur_bitrate_kbps = init.min(ceil);
                self.at_floor_since_ms = None;
                self.ewma_high_since_ms = None;
                self.last_preset_change_ms = Some(now);
            }
        }
    }

    fn maybe_ramp_up(&mut self, now: u64) {
        let ramp_ok = self
            .last_ramp_ms
            .is_none_or(|t| now.saturating_sub(t) >= RAMP_INTERVAL_MS);
        let healthy_ok = self
            .healthy_since_ms
            .is_some_and(|t| now.saturating_sub(t) >= RAMP_INTERVAL_MS);
        if !ramp_ok || !healthy_ok {
            return;
        }

        let (_, _, ceil) = self.tier_bounds();
        if self.cur_bitrate_kbps < ceil {
            let mut next = (self.cur_bitrate_kbps * 27) / 20;
            if next < self.cur_bitrate_kbps + 500 {
                next = self.cur_bitrate_kbps + 500;
            }
            self.cur_bitrate_kbps = next.min(ceil);
            self.last_ramp_ms = Some(now);
            return;
        }

        if self.auto_mode && self.cur_preset != self.max_preset {
            let hold = if self.transport == TransportClass::Lan {
                PRESET_UP_HOLD_LAN_MS
            } else {
                PRESET_UP_HOLD_WAN_MS
            };
            let hold_ok = self
                .healthy_since_ms
                .is_some_and(|t| now.saturating_sub(t) >= hold)
                && self
                    .last_preset_change_ms
                    .is_none_or(|t| now.saturating_sub(t) >= hold);
            if hold_ok {
                if let Some(next_preset) = self.cur_preset.step_up() {
                    if next_preset.rank() <= self.max_preset.rank() {
                        self.cur_preset = next_preset;
                        let (_, init, next_ceil) = self.tier_bounds();
                        self.cur_bitrate_kbps = init.min(next_ceil);
                        self.last_ramp_ms = Some(now);
                        self.last_preset_change_ms = Some(now);
                        self.healthy_since_ms = Some(now);
                    }
                }
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn congestion_step_down_and_steady_recovery() {
        let mut qos = QoSController::new(TransportClass::Wan, Some("auto"), 1920, 1_000);
        assert_eq!(qos.current_preset(), VideoPreset::High);
        assert_eq!(qos.current_bitrate_kbps(), 8_000);

        // Severe congestion halves bitrate
        let out = qos.step(&QoSStepInput {
            now_ms: 2_600,
            write_ms: Some(900.0),
            frame_bytes: Some(40_000),
            is_keyframe: false,
            rtt_ms: None,
            decoded_fps: None,
            dropped_frames: None,
            queue_depth: None,
            congestion_signal: false,
            pli_requested: false,
        });
        assert!(out.bitrate_changed);
        assert_eq!(out.bitrate_kbps, 4_000);

        // Healthy writes at ~20fps (50ms apart) decay EWMA below 35ms, then ramp bitrate back up after 2s
        let mut t = 2_650;
        for _ in 0..16 {
            t += 50;
            qos.step(&QoSStepInput {
                now_ms: t,
                write_ms: Some(8.0),
                frame_bytes: Some(12_000),
                is_keyframe: false,
                rtt_ms: None,
                decoded_fps: None,
                dropped_frames: None,
                queue_depth: None,
                congestion_signal: false,
                pli_requested: false,
            });
        }
        let ramped = qos.step(&QoSStepInput {
            now_ms: t + 2_500,
            write_ms: Some(8.0),
            frame_bytes: Some(12_000),
            is_keyframe: false,
            rtt_ms: None,
            decoded_fps: None,
            dropped_frames: None,
            queue_depth: None,
            congestion_signal: false,
            pli_requested: false,
        });
        assert!(ramped.bitrate_changed);
        assert!(ramped.bitrate_kbps > 4_000);
        assert_eq!(ramped.target_fps, 60);
    }

    #[test]
    fn pli_keyframe_cooldown_enforced() {
        let mut qos = QoSController::new(TransportClass::Lan, Some("high"), 1920, 10_000);
        let first = qos.step(&QoSStepInput {
            now_ms: 10_500,
            write_ms: None,
            frame_bytes: None,
            is_keyframe: false,
            rtt_ms: None,
            decoded_fps: None,
            dropped_frames: None,
            queue_depth: None,
            congestion_signal: false,
            pli_requested: true,
        });
        assert!(first.request_keyframe);

        let suppressed = qos.step(&QoSStepInput {
            now_ms: 11_000,
            write_ms: None,
            frame_bytes: None,
            is_keyframe: false,
            rtt_ms: None,
            decoded_fps: None,
            dropped_frames: None,
            queue_depth: None,
            congestion_signal: false,
            pli_requested: true,
        });
        assert!(!suppressed.request_keyframe);

        let allowed_again = qos.step(&QoSStepInput {
            now_ms: 12_600,
            write_ms: None,
            frame_bytes: None,
            is_keyframe: false,
            rtt_ms: None,
            decoded_fps: None,
            dropped_frames: None,
            queue_depth: None,
            congestion_signal: false,
            pli_requested: true,
        });
        assert!(allowed_again.request_keyframe);
    }

    #[test]
    fn healthy_write_does_not_suppress_congestion_signal_or_client_feedback() {
        let mut qos = QoSController::new(TransportClass::Wan, Some("auto"), 1920, 1_000);
        // Combined healthy write_ms + explicit congestion_signal must back off, not ramp up
        let out = qos.step(&QoSStepInput {
            now_ms: 4_000,
            write_ms: Some(5.0),
            frame_bytes: Some(10_000),
            is_keyframe: false,
            rtt_ms: None,
            decoded_fps: None,
            dropped_frames: None,
            queue_depth: None,
            congestion_signal: true,
            pli_requested: false,
        });
        assert!(out.bitrate_changed);
        assert_eq!(out.bitrate_kbps, 6_000);

        // Combined healthy write_ms + severe client feedback (high RTT + drops) must back off
        let out2 = qos.step(&QoSStepInput {
            now_ms: 6_000,
            write_ms: Some(5.0),
            frame_bytes: Some(10_000),
            is_keyframe: false,
            rtt_ms: Some(600.0),
            decoded_fps: Some(20.0),
            dropped_frames: Some(15),
            queue_depth: Some(7),
            congestion_signal: false,
            pli_requested: false,
        });
        assert!(out2.bitrate_changed);
        assert_eq!(out2.bitrate_kbps, 3_500);
    }

    #[test]
    fn non_finite_and_negative_f64_inputs_do_not_poison_state() {
        let mut qos = QoSController::new(TransportClass::Wan, Some("high"), 1920, 1_000);
        let out = qos.step(&QoSStepInput {
            now_ms: 2_000,
            write_ms: Some(f64::NAN),
            frame_bytes: Some(1_000),
            is_keyframe: false,
            rtt_ms: Some(f64::INFINITY),
            decoded_fps: Some(-10.0),
            dropped_frames: None,
            queue_depth: None,
            congestion_signal: false,
            pli_requested: false,
        });
        assert!(out.ewma_write_ms.is_finite());
        assert!(out.budget_utilization.is_finite());
        assert_eq!(out.frames_tracked, 0);

        let out2 = qos.step(&QoSStepInput {
            now_ms: 3_000,
            write_ms: Some(-5.0),
            frame_bytes: Some(1_000),
            is_keyframe: false,
            rtt_ms: Some(-20.0),
            decoded_fps: Some(f64::NEG_INFINITY),
            dropped_frames: None,
            queue_depth: None,
            congestion_signal: false,
            pli_requested: false,
        });
        assert!(out2.ewma_write_ms.is_finite());
        assert_eq!(out2.frames_tracked, 0);
    }
}
