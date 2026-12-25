// GENERATED FROM pebble-kit/sdk/web/desktopHealthCore.ts
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-web-desktop.sh to update.

export type DesktopHealthTier = 'healthy' | 'jitter' | 'lag' | 'reconnecting';
export type DesktopHealthMood = '' | 'think' | 'wait' | 'read';

export interface DesktopHealthInput {
  connectionState: 'live' | 'http' | 'connecting' | 'reconnecting' | 'error' | 'disconnected' | string;
  fps: number;
  rttMs?: number | null;
  deltaDrops?: number;
  stallGapMs?: number;
  isIdleFrame?: boolean;
}

export interface DesktopHealthEval {
  tier: DesktopHealthTier;
  bars: 0 | 1 | 2 | 3;
  mood: DesktopHealthMood;
  outline: boolean;
  waitDot: boolean;
  autoPop: boolean;
}

export interface DesktopHealthSample {
  ts: number;
  fps: number;
  rttMs: number;
  droppedFrames: number;
  bitrateKbps: number;
}

export interface DesktopHealthSummary {
  avgFps: number;
  peakRttMs: number;
  totalDrops: number;
}

export function evaluateDesktopHealth(input: DesktopHealthInput): DesktopHealthEval {
  const st = String(input.connectionState || '').toLowerCase();
  const isLive = st === 'live' || st === 'connected' || st === 'streaming' || st === 'http' || st === 'degraded_polling';

  if (!isLive) {
    const isReconnecting = st === 'reconnecting';
    return {
      tier: 'reconnecting',
      bars: 0,
      mood: 'read',
      outline: true,
      waitDot: false,
      autoPop: isReconnecting,
    };
  }

  const fps = Math.max(0, Number(input.fps) || 0);
  const rttMs = input.rttMs != null && Number.isFinite(Number(input.rttMs)) ? Math.max(0, Number(input.rttMs)) : 0;
  const deltaDrops = Math.max(0, Number(input.deltaDrops) || 0);
  const stallGapMs = Math.max(0, Number(input.stallGapMs) || 0);

  if (
    (!input.isIdleFrame && fps > 0 && fps < 22) ||
    rttMs >= 180 ||
    deltaDrops >= 3 ||
    stallGapMs >= 300
  ) {
    return {
      tier: 'lag',
      bars: 1,
      mood: 'wait',
      outline: false,
      waitDot: true,
      autoPop: true,
    };
  }

  if (
    (!input.isIdleFrame && fps > 0 && fps < 45) ||
    rttMs >= 80 ||
    deltaDrops >= 1
  ) {
    return {
      tier: 'jitter',
      bars: 2,
      mood: 'think',
      outline: false,
      waitDot: false,
      autoPop: false,
    };
  }

  return {
    tier: 'healthy',
    bars: 3,
    mood: '',
    outline: false,
    waitDot: false,
    autoPop: false,
  };
}

export function appendHealthSample(
  samples: readonly DesktopHealthSample[],
  next: DesktopHealthSample,
  maxLen = 30
): DesktopHealthSample[] {
  const limit = Math.max(1, maxLen);
  const merged = samples.length >= limit ? samples.slice(samples.length - limit + 1) : samples.slice();
  merged.push(next);
  return merged;
}

export function summarizeHealthSamples(samples: readonly DesktopHealthSample[]): DesktopHealthSummary {
  if (!samples.length) {
    return { avgFps: 0, peakRttMs: 0, totalDrops: 0 };
  }
  let fpsSum = 0;
  let fpsCount = 0;
  let peakRttMs = 0;
  let totalDrops = 0;
  for (const s of samples) {
    if (s.fps > 0) {
      fpsSum += s.fps;
      fpsCount += 1;
    }
    if (s.rttMs > peakRttMs) peakRttMs = s.rttMs;
    if (s.droppedFrames > 0) totalDrops += s.droppedFrames;
  }
  return {
    avgFps: fpsCount > 0 ? Math.round(fpsSum / fpsCount) : 0,
    peakRttMs: Math.round(peakRttMs),
    totalDrops,
  };
}

/* ── Compact Pebble Soft-Jade Avatar Geometry (mirrors pebbleCore.js) ── */

export interface PebbleGaze {
  k: number;
  gx: number;
  gy: number;
  eye?: number;
}

export interface PebbleEyeRect {
  x: number;
  y: number;
  width: number;
  height: number;
  rx: number;
  cx: number;
  cy: number;
  lean: number;
}

export interface PebbleHealthFrame {
  pathD: string;
  bodyRotDeg: number;
  eyes: [PebbleEyeRect, PebbleEyeRect];
}

const lerp = (a: number, b: number, t: number) => a + (b - a) * t;
const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v));
const smoothstep = (t: number) => {
  const x = clamp(t, 0, 1);
  return x * x * (3 - 2 * x);
};

// Canonical 4-sided soft squircle vertices (pebble-v6 silhouette)
const BASE_OUTLINE: ReadonlyArray<readonly [number, number]> = [
  [-33.5, 34.2],
  [-34.8, -32.6],
  [33.8, -34.0],
  [34.6, 32.8],
];
const BASE_CORNER = 0.41;
const BASE_TILT_DEG = -8.2;
const BASE_SIDE = 1;

function cutPt(a: readonly [number, number], b: readonly [number, number], k: number): [number, number] {
  return [a[0] + (b[0] - a[0]) * k, a[1] + (b[1] - a[1]) * k];
}

function moodPose(t: number, mood: DesktopHealthMood) {
  const s = Math.sin;
  if (mood === 'think') {
    const ph = t * 1.15;
    const sway = s(ph);
    const lift = s(ph * 0.7 + 0.8);
    return {
      tx: sway * 1.1,
      ty: -0.9 + lift * 1.4,
      rot: BASE_SIDE * (5.2 + sway * 3.2),
      sx: 1 - 0.035 * lift,
      sy: 1 + 0.035 * lift,
      lx: BASE_SIDE * (6.2 + sway * 1.6),
      ly: -6.0 + s(ph * 1.3) * 0.8,
      eyeL: 0.82,
      eyeR: 0.94,
      eyeLDy: -1.1,
      eyeRDy: 0.7,
      eyeLeanExtra: BASE_SIDE * -4,
      deformKind: 1,
      deformA: ph,
      deformB: lift,
    };
  }
  if (mood === 'read') {
    const lineDur = 1.35;
    const u = (t % lineDur) / lineDur;
    const lineIdx = Math.floor(t / lineDur) % 3;
    let scanX: number;
    let returnPulse = 0;
    if (u < 0.76) {
      const p = u / 0.76;
      scanX = lerp(-8.2, 8.2, p + 0.06 * s(p * Math.PI * 2));
    } else {
      const p = smoothstep((u - 0.76) / 0.24);
      scanX = lerp(8.2, -8.2, p);
      returnPulse = s(p * Math.PI);
    }
    const eyeS = (1 - 0.55 * returnPulse) * 0.92;
    return {
      tx: scanX * 0.14,
      ty: 1.0 - returnPulse * 0.8,
      rot: scanX * 0.36,
      sx: 1.025,
      sy: 0.975,
      lx: scanX,
      ly: -0.2 + lineIdx * 2.0,
      eyeL: eyeS,
      eyeR: eyeS,
      eyeLDy: 0,
      eyeRDy: 0,
      eyeLeanExtra: scanX * 0.45,
      deformKind: 2,
      deformA: 0,
      deformB: 0,
    };
  }
  if (mood === 'wait') {
    const cyc = 2.3;
    const u = (t % cyc) / cyc;
    let hop = 0;
    let crouch = 0;
    let tilt = 0;
    let eyeOpen = 1.12;
    if (u < 0.08) crouch = s((u / 0.08) * Math.PI * 0.5);
    else if (u < 0.24) hop = s(((u - 0.08) / 0.16) * Math.PI);
    else if (u < 0.38) hop = s(((u - 0.24) / 0.14) * Math.PI) * 0.72;
    else if (u < 0.86) {
      const p = (u - 0.38) / 0.48;
      const env = smoothstep(p / 0.18) * (1 - smoothstep((p - 0.82) / 0.18));
      tilt = BASE_SIDE * 9.0 * env;
      eyeOpen = 1.16 + 0.04 * env;
    }
    return {
      tx: tilt * 0.1,
      ty: crouch * 1.8 - hop * 3.8,
      rot: tilt + hop * BASE_SIDE * 3.2,
      sx: 1 + crouch * 0.065 - hop * 0.045,
      sy: 1 - crouch * 0.065 + hop * 0.045,
      lx: 0,
      ly: -1.6 - hop * 1.5,
      eyeL: eyeOpen,
      eyeR: eyeOpen,
      eyeLDy: -tilt * 0.08,
      eyeRDy: tilt * 0.08,
      eyeLeanExtra: -tilt * 0.3,
      deformKind: 6,
      deformA: tilt,
      deformB: 0,
    };
  }
  return null;
}

export function computePebbleHealthFrame(
  t: number,
  mood: DesktopHealthMood,
  gaze: PebbleGaze = { k: 0, gx: 0, gy: 0, eye: 1 }
): PebbleHealthFrame {
  const pose = mood ? moodPose(t, mood) : null;
  const tx = pose ? pose.tx : 0;
  const ty = pose ? pose.ty : 0;
  const sx = pose ? pose.sx : 1;
  const sy = pose ? pose.sy : 1;

  const verts: Array<[number, number]> = BASE_OUTLINE.map(([x, y]) => {
    let px = x * sx;
    let py = y * sy;
    if (pose) {
      if (pose.deformKind === 1) {
        const top = clamp(-py / 45, 0, 1);
        px += Math.sin(pose.deformA + py * 0.05) * 1.3;
        py -= top * (1.4 + 0.9 * pose.deformB);
      } else if (pose.deformKind === 2) {
        const bot = clamp(py / 45, 0, 1);
        px *= 1 + 0.025 * bot;
        py += bot * 1.0;
      } else if (pose.deformKind === 6) {
        const top = clamp(-py / 45, 0, 1);
        px += pose.deformA * 0.14 * top;
      }
    }
    return [50 + tx + px, 50 + ty + py];
  });

  const n = verts.length;
  let pathD = '';
  for (let i = 0; i < n; i++) {
    const v = verts[i];
    const a = cutPt(v, verts[(i - 1 + n) % n], BASE_CORNER);
    const b = cutPt(v, verts[(i + 1) % n], BASE_CORNER);
    pathD += `${i ? 'L' : 'M'}${a[0].toFixed(2)} ${a[1].toFixed(2)}Q${v[0].toFixed(2)} ${v[1].toFixed(2)} ${b[0].toFixed(2)} ${b[1].toFixed(2)}`;
  }
  pathD += 'Z';

  const blinkPeriod = 4.2;
  const bp = (t % blinkPeriod) / blinkPeriod;
  const blink = mood && t > 0 && bp > 0.965 ? Math.max(0.12, Math.abs(Math.cos(((bp - 0.965) / 0.035) * Math.PI))) : 1;

  const lx = lerp(pose ? pose.lx : 0, gaze.gx, gaze.k);
  const ly = lerp(pose ? pose.ly : 0, gaze.gy, gaze.k);
  const w = 5;
  const baseH = 9.5;
  const eyeScale = gaze.eye ?? 1;
  const hL = baseH * clamp(blink * eyeScale * (pose ? pose.eyeL : 1), 0.12, 1.25) * (1 + 0.08 * gaze.k);
  const hR = baseH * clamp(blink * eyeScale * (pose ? pose.eyeR : 1), 0.12, 1.25) * (1 + 0.08 * gaze.k);
  const gap = 19;
  const lean = (-BASE_SIDE * 14 + (pose ? pose.eyeLeanExtra : 0)) * (1 - gaze.k);
  const ex = 50 + tx + lx;
  const ey = 47 + ty + ly;

  const mkEye = (cx: number, cy: number, h: number): PebbleEyeRect => ({
    x: cx - w,
    y: cy - h,
    width: w * 2,
    height: h * 2,
    rx: Math.min(w, h),
    cx,
    cy,
    lean,
  });

  return {
    pathD,
    bodyRotDeg: BASE_TILT_DEG + (pose ? pose.rot : 0),
    eyes: [
      mkEye(ex - gap / 2, ey + (pose ? pose.eyeLDy : 0), hL),
      mkEye(ex + gap / 2, ey + (pose ? pose.eyeRDy : 0), hR),
    ],
  };
}
