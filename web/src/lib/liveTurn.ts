export interface LiveTurnToolStep {
  seq: number;
  kind: 'tool';
  tool: string;
  createdAt: number;
  order?: number;
}

export interface LiveTurnSegment {
  seq: number;
  kind: 'prose' | 'thought';
  text: string;
  createdAt: number;
  order?: number;
}

export interface LiveTurnPlan {
  done: number;
  total: number;
  current?: string;
}

export interface LiveTurnRetry {
  attempt: number;
  reason?: string;
  delayMs?: number;
}

export interface LiveTurnState {
  turnId: string;
  sessionId?: string;
  turn?: number;
  text: string;
  textOffset?: number;
  steps: LiveTurnToolStep[];
  lastTool: string;
  toolCount: number;
  startedAt: number;
  afterMessageId?: string;
  segmentSeq: number;
  interimKind: '' | 'prose' | 'thought';
  interimText: string;
  interimOffset?: number;
  interimOrder?: number;
  segments: LiveTurnSegment[];
  plan?: LiveTurnPlan;
  retry?: LiveTurnRetry;
}

export type LinearTimelineItem =
  | {
      id: string;
      kind: 'thought';
      seq: number;
      order: number;
      createdAt: number;
      text: string;
      isActive: boolean;
    }
  | {
      id: string;
      kind: 'prose';
      seq: number;
      order: number;
      createdAt: number;
      text: string;
      isActive: boolean;
    }
  | {
      id: string;
      kind: 'tool_burst';
      order: number;
      createdAt: number;
      steps: LiveTurnToolStep[];
    };

export interface LiveTurnFromStatus {
  turnId: string;
  sessionId?: string;
  turn?: number;
  startedAt?: number | string;
  afterMessageId?: string;
  steps?: Array<{
    seq?: number;
    kind?: string;
    tool?: string;
    createdAt?: number | string;
    order?: number;
  }>;
  tools?: string[];
  toolCount?: number;
  lastTool?: string;
  text?: string;
  textOffset?: number;
  segmentSeq?: number;
  interimKind?: string;
  interimText?: string;
  interimOffset?: number;
  interimOrder?: number;
  segments?: Array<{
    seq?: number;
    kind?: string;
    text?: string;
    createdAt?: number | string;
    order?: number;
  }>;
  plan?: {
    done?: number;
    total?: number;
    current?: string;
  };
  retry?: {
    attempt?: number;
    reason?: string;
    delayMs?: number;
  };
}

export interface ToolUsePayload {
  botId?: string;
  tool?: string;
  turnId?: string;
  sessionId?: string;
  turn?: number;
  seq?: number;
  order?: number;
  createdAt?: number | string;
  startedAt?: number | string;
  afterMessageId?: string;
  tools?: string[];
  toolCount?: number;
  segmentSeq?: number;
  interimKind?: string;
  interimText?: string;
  interimOffset?: number;
  interimOrder?: number;
  segments?: LiveTurnFromStatus['segments'];
  plan?: LiveTurnFromStatus['plan'];
}

export interface TurnChunkPayload {
  botId?: string;
  turnId?: string;
  sessionId?: string;
  turn?: number;
  chunk?: string;
  textOffset?: number;
  startedAt?: number | string;
  afterMessageId?: string;
  segmentSeq?: number;
  interimKind?: string;
  interimText?: string;
  interimOffset?: number;
  interimOrder?: number;
  segments?: LiveTurnFromStatus['segments'];
}

export interface TurnPlanPayload {
  botId?: string;
  turnId?: string;
  sessionId?: string;
  turn?: number;
  startedAt?: number | string;
  afterMessageId?: string;
  plan?: LiveTurnFromStatus['plan'];
}

export interface TurnRetryPayload {
  botId?: string;
  turnId?: string;
  sessionId?: string;
  turn?: number;
  startedAt?: number | string;
  afterMessageId?: string;
  retry?: LiveTurnFromStatus['retry'] | null;
}

export interface TurnSteeredPayload {
  botId?: string;
  taskId?: string;
  messageId?: string;
  sessionId?: string;
  turn?: number;
  turnId?: string;
  afterMessageId?: string;
  startedAt?: number | string;
}

export type LiveTurnMap = Record<string, LiveTurnState>;

export const MAX_LIVE_TEXT_CHARS = 65536;
const MAX_LIVE_STEPS = 200;
const MAX_LIVE_SEGMENTS = 40;

function num(v: unknown, fallback = 0): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : fallback;
}

function posNum(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) && v > 0 ? v : undefined;
}

function nonNegNum(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) && v >= 0 ? Math.floor(v) : undefined;
}

function toEpochMs(v: unknown, fallback = 0): number {
  if (typeof v === 'number' && Number.isFinite(v) && v > 0) return v;
  if (typeof v === 'string' && v.trim()) {
    const parsed = Date.parse(v);
    if (Number.isFinite(parsed) && parsed > 0) return parsed;
  }
  return fallback;
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function normalizeInterimKind(v: unknown): '' | 'prose' | 'thought' {
  if (v === 'prose' || v === 'thought') return v;
  return '';
}

function trimText(text: string, maxChars = MAX_LIVE_TEXT_CHARS): string {
  return text.length > maxChars ? text.slice(-maxChars) : text;
}

export function mergeChunkByOffset(
  existingText: string,
  existingOffset: number | undefined,
  chunk: string,
  chunkOffset: number | undefined,
  maxChars = MAX_LIVE_TEXT_CHARS
): { text: string; offset: number | undefined; appended: string } {
  if (!chunk) {
    return { text: existingText, offset: existingOffset, appended: '' };
  }
  const off = nonNegNum(chunkOffset);
  if (off === undefined) {
    const nextText = trimText(existingText + chunk, maxChars);
    const nextOffset =
      existingOffset !== undefined ? existingOffset + chunk.length : undefined;
    return { text: nextText, offset: nextOffset, appended: chunk };
  }
  const currentEnd = Math.max(nonNegNum(existingOffset) ?? 0, existingText.length);
  const chunkEnd = off + chunk.length;
  if (chunkEnd <= currentEnd) {
    return { text: existingText, offset: currentEnd, appended: '' };
  }
  if (off <= currentEnd) {
    const overlap = currentEnd - off;
    const suffix = overlap > 0 ? chunk.slice(overlap) : chunk;
    if (!suffix) {
      return { text: existingText, offset: currentEnd, appended: '' };
    }
    return {
      text: trimText(existingText + suffix, maxChars),
      offset: chunkEnd,
      appended: suffix,
    };
  }
  return {
    text: trimText(existingText + chunk, maxChars),
    offset: chunkEnd,
    appended: chunk,
  };
}

function trimSteps(steps: LiveTurnToolStep[]): LiveTurnToolStep[] {
  return steps.length > MAX_LIVE_STEPS ? steps.slice(-MAX_LIVE_STEPS) : steps;
}

const EMPTY_SEGMENTS: LiveTurnSegment[] = [];

function parseSegments(raw: LiveTurnFromStatus['segments'], fallbackTs: number): LiveTurnSegment[] {
  if (!Array.isArray(raw) || raw.length === 0) return EMPTY_SEGMENTS;
  const out: LiveTurnSegment[] = [];
  for (let i = 0; i < raw.length; i += 1) {
    const item = raw[i];
    if (!item) continue;
    const text = str(item.text).trim();
    if (!text) continue;
    const order = posNum(item.order);
    const seg: LiveTurnSegment = {
      seq: num(item.seq, i + 1),
      kind: item.kind === 'thought' ? 'thought' : 'prose',
      text,
      createdAt: toEpochMs(item.createdAt, fallbackTs),
    };
    if (order !== undefined) seg.order = order;
    out.push(seg);
  }
  return out.length > MAX_LIVE_SEGMENTS ? out.slice(-MAX_LIVE_SEGMENTS) : out;
}

function isStrictlyAscendingSeq(items: readonly { seq: number }[]): boolean {
  for (let i = 1; i < items.length; i += 1) {
    if (items[i].seq <= items[i - 1].seq) return false;
  }
  return true;
}

function normalizeBySeq<T extends { seq: number; createdAt: number; order?: number }>(
  items: T[],
  mergeSame: (prev: T, next: T) => T,
): T[] {
  if (isStrictlyAscendingSeq(items)) return items;
  const sorted = items.slice().sort((a, b) => a.seq - b.seq);
  const out: T[] = [];
  for (let i = 0; i < sorted.length; i += 1) {
    const cur = sorted[i];
    const lastIdx = out.length - 1;
    if (lastIdx >= 0 && out[lastIdx].seq === cur.seq) {
      out[lastIdx] = mergeSame(out[lastIdx], cur);
    } else {
      out.push(cur);
    }
  }
  return out;
}

function mergeSegmentSame(prev: LiveTurnSegment, inc: LiveTurnSegment): LiveTurnSegment {
  const nextOrder = inc.order ?? prev.order;
  if (prev.text === inc.text && prev.kind === inc.kind && prev.order === nextOrder) {
    return prev;
  }
  const mergedSeg: LiveTurnSegment = {
    seq: inc.seq,
    kind: inc.kind,
    text: inc.text,
    createdAt: inc.createdAt || prev.createdAt || 0,
  };
  if (nextOrder !== undefined) mergedSeg.order = nextOrder;
  return mergedSeg;
}

function mergeStepSame(prev: LiveTurnToolStep, inc: LiveTurnToolStep): LiveTurnToolStep {
  const nextOrder = inc.order ?? prev.order;
  if (prev.tool === inc.tool && prev.order === nextOrder) {
    return prev;
  }
  const mergedStep: LiveTurnToolStep = {
    seq: inc.seq,
    kind: 'tool',
    tool: inc.tool,
    createdAt: inc.createdAt || prev.createdAt || 0,
  };
  if (nextOrder !== undefined) mergedStep.order = nextOrder;
  return mergedStep;
}

function mergeSortedUniqueBySeq<T extends { seq: number; createdAt: number; order?: number }>(
  existing: T[],
  incoming: T[],
  origExisting: T[],
  mergeSame: (prev: T, next: T) => T,
  cloneNew: (inc: T) => T,
): T[] {
  const eLen = existing.length;
  const iLen = incoming.length;
  let ei = 0;
  let ii = 0;
  let firstChangeEi = -1;
  let firstChangeIi = -1;
  while (ei < eLen && ii < iLen) {
    const e = existing[ei];
    const inc = incoming[ii];
    if (e.seq === inc.seq) {
      if (mergeSame(e, inc) !== e) {
        firstChangeEi = ei;
        firstChangeIi = ii;
        break;
      }
      ei += 1;
      ii += 1;
    } else if (e.seq < inc.seq) {
      ei += 1;
    } else {
      firstChangeEi = ei;
      firstChangeIi = ii;
      break;
    }
  }
  if (firstChangeEi === -1) {
    if (ii === iLen) return origExisting;
    firstChangeEi = ei;
    firstChangeIi = ii;
  }
  const out: T[] = firstChangeEi > 0 ? existing.slice(0, firstChangeEi) : [];
  ei = firstChangeEi;
  ii = firstChangeIi;
  while (ei < eLen && ii < iLen) {
    const e = existing[ei];
    const inc = incoming[ii];
    if (e.seq === inc.seq) {
      out.push(mergeSame(e, inc));
      ei += 1;
      ii += 1;
    } else if (e.seq < inc.seq) {
      out.push(e);
      ei += 1;
    } else {
      out.push(cloneNew(inc));
      ii += 1;
    }
  }
  while (ei < eLen) {
    out.push(existing[ei]);
    ei += 1;
  }
  while (ii < iLen) {
    out.push(cloneNew(incoming[ii]));
    ii += 1;
  }
  return out;
}

function cloneSegment(inc: LiveTurnSegment): LiveTurnSegment {
  const seg: LiveTurnSegment = {
    seq: inc.seq,
    kind: inc.kind,
    text: inc.text,
    createdAt: inc.createdAt || 0,
  };
  if (inc.order !== undefined) seg.order = inc.order;
  return seg;
}

function cloneStep(inc: LiveTurnToolStep): LiveTurnToolStep {
  const step: LiveTurnToolStep = {
    seq: inc.seq,
    kind: 'tool',
    tool: inc.tool,
    createdAt: inc.createdAt || 0,
  };
  if (inc.order !== undefined) step.order = inc.order;
  return step;
}

export function mergeSegmentsMonotonic(existing: LiveTurnSegment[], incoming: LiveTurnSegment[]): LiveTurnSegment[] {
  if (incoming.length === 0) return existing;
  if (existing.length === 0) return incoming;
  const eLen = existing.length;
  const iLen = incoming.length;
  if (iLen === 1 && incoming[0].seq > existing[eLen - 1].seq) {
    if (eLen < MAX_LIVE_SEGMENTS) return [...existing, incoming[0]];
    return [...existing.slice(eLen - MAX_LIVE_SEGMENTS + 1), incoming[0]];
  }
  // Sorted two-pointer merge avoids Map allocation and full-array re-sorting even when
  // incoming snapshots contain out-of-order or duplicate seq entries.
  const normExisting = normalizeBySeq(existing, mergeSegmentSame);
  const normIncoming = normalizeBySeq(incoming, mergeSegmentSame);
  const merged = mergeSortedUniqueBySeq(
    normExisting,
    normIncoming,
    existing,
    mergeSegmentSame,
    cloneSegment,
  );
  if (merged === existing) return existing;
  return merged.length > MAX_LIVE_SEGMENTS ? merged.slice(-MAX_LIVE_SEGMENTS) : merged;
}

function parsePlan(raw?: LiveTurnFromStatus['plan']): LiveTurnPlan | undefined {
  if (!raw) return undefined;
  const total = num(raw.total, 0);
  if (total <= 0) return undefined;
  const done = Math.max(0, Math.min(total, num(raw.done, 0)));
  const current = str(raw.current).trim();
  return current ? { done, total, current } : { done, total };
}

function plansEqual(a?: LiveTurnPlan, b?: LiveTurnPlan): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return a.done === b.done && a.total === b.total && (a.current || '') === (b.current || '');
}

function parseRetry(raw?: LiveTurnFromStatus['retry'] | null): LiveTurnRetry | undefined {
  if (!raw) return undefined;
  const attempt = num(raw.attempt, 0);
  if (attempt <= 0) return undefined;
  const reason = str(raw.reason).trim();
  const delayMs = num(raw.delayMs, 0);
  const out: LiveTurnRetry = { attempt };
  if (reason) out.reason = reason;
  if (delayMs > 0) out.delayMs = delayMs;
  return out;
}

function retriesEqual(a?: LiveTurnRetry, b?: LiveTurnRetry): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return a.attempt === b.attempt && (a.reason || '') === (b.reason || '') && (a.delayMs || 0) === (b.delayMs || 0);
}

function mergeInterimFields(
  existing: LiveTurnState,
  incoming: {
    segmentSeq?: number;
    interimKind?: string;
    interimText?: string;
    interimOffset?: number;
    interimOrder?: number;
    segments?: LiveTurnFromStatus['segments'];
    plan?: LiveTurnFromStatus['plan'];
  },
  fallbackTs: number,
  deltaChunk = '',
  legacyDeltaChunk?: string
): {
  segmentSeq: number;
  interimKind: '' | 'prose' | 'thought';
  interimText: string;
  interimOffset?: number;
  interimOrder?: number;
  segments: LiveTurnSegment[];
  plan?: LiveTurnPlan;
  retry?: LiveTurnRetry;
} {
  const inSegSeq = num(incoming.segmentSeq, 0);
  const inKind = normalizeInterimKind(incoming.interimKind);
  const inText = str(incoming.interimText);
  const inOffset = nonNegNum(incoming.interimOffset);
  const inOrder = posNum(incoming.interimOrder);
  let segmentSeq = existing.segmentSeq;
  let interimKind = existing.interimKind;
  let interimText = existing.interimText;
  let interimOffset = existing.interimOffset;
  let interimOrder = existing.interimOrder;

  if (inSegSeq > existing.segmentSeq) {
    segmentSeq = inSegSeq;
    interimKind = inKind || interimKind;
    if (inText) {
      interimText = inText;
      interimOffset = inOffset !== undefined ? Math.max(inOffset, inText.length) : undefined;
    } else if (interimKind === 'prose' && deltaChunk) {
      interimText = trimText(deltaChunk.trimStart());
      interimOffset = inOffset !== undefined ? inOffset + deltaChunk.length : undefined;
    } else {
      interimText = '';
      interimOffset = inOffset;
    }
    interimOrder = inOrder;
  } else if (inSegSeq === existing.segmentSeq && inSegSeq > 0) {
    if (inKind && !interimKind) interimKind = inKind;
    if (inOrder !== undefined && interimOrder !== inOrder) interimOrder = inOrder;
    if (inText) {
      const curOff = nonNegNum(existing.interimOffset);
      const acceptByOffset =
        inOffset !== undefined && curOff !== undefined
          ? inOffset > curOff ||
            (inOffset === curOff && inText.length >= existing.interimText.length && inText !== existing.interimText) ||
            (inKind === 'thought' && inText !== existing.interimText)
          : (inText.length >= existing.interimText.length && inText !== existing.interimText) ||
            (inKind === 'thought' && inText !== existing.interimText);
      if (acceptByOffset) {
        interimText = inText;
        interimOffset = inOffset !== undefined ? Math.max(inOffset, inText.length) : existing.interimOffset;
      } else if (inOffset !== undefined) {
        const nextOff = Math.max(curOff ?? 0, inOffset, interimText.length);
        if (nextOff !== existing.interimOffset) interimOffset = nextOff;
      }
    } else if (interimKind === 'prose' && deltaChunk) {
      if (inOffset !== undefined) {
        const merged = mergeChunkByOffset(existing.interimText, existing.interimOffset, deltaChunk, inOffset);
        interimText = merged.text;
        interimOffset = merged.offset;
      } else {
        const effectiveDelta = legacyDeltaChunk !== undefined ? legacyDeltaChunk : deltaChunk;
        if (effectiveDelta) {
          interimText = trimText(existing.interimText + effectiveDelta);
          if (existing.interimOffset !== undefined) {
            interimOffset = existing.interimOffset + effectiveDelta.length;
          }
        }
      }
    }
  } else if (existing.segmentSeq === 0 && (inText || deltaChunk)) {
    segmentSeq = inSegSeq || 1;
    interimKind = inKind || 'prose';
    if (inText) {
      interimText = inText;
      interimOffset = inOffset !== undefined ? Math.max(inOffset, inText.length) : undefined;
    } else {
      interimText = trimText(deltaChunk.trimStart());
      interimOffset = inOffset !== undefined ? inOffset + deltaChunk.length : undefined;
    }
    interimOrder = inOrder ?? interimOrder;
  } else if (inOrder !== undefined && interimOrder === undefined && segmentSeq > 0) {
    interimOrder = inOrder;
  }

  const segments =
    Array.isArray(incoming.segments) && incoming.segments.length > 0
      ? mergeSegmentsMonotonic(existing.segments, parseSegments(incoming.segments, fallbackTs))
      : existing.segments;
  const plan = incoming.plan ? (parsePlan(incoming.plan) ?? existing.plan) : existing.plan;

  const out: {
    segmentSeq: number;
    interimKind: '' | 'prose' | 'thought';
    interimText: string;
    interimOffset?: number;
    interimOrder?: number;
    segments: LiveTurnSegment[];
    plan?: LiveTurnPlan;
  } = { segmentSeq, interimKind, interimText, segments, plan };
  if (interimOffset !== undefined) out.interimOffset = interimOffset;
  if (interimOrder !== undefined) out.interimOrder = interimOrder;
  return out;
}

function stepsFromStatus(live: LiveTurnFromStatus, fallbackTs: number): LiveTurnToolStep[] {
  if (Array.isArray(live.steps)) {
    const out: LiveTurnToolStep[] = [];
    for (let i = 0; i < live.steps.length; i += 1) {
      const s = live.steps[i];
      if (!s || (s.kind && s.kind !== 'tool')) continue;
      const tool = str(s.tool);
      if (!tool) continue;
      const order = posNum(s.order);
      const step: LiveTurnToolStep = {
        seq: num(s.seq, out.length + 1),
        kind: 'tool' as const,
        tool,
        createdAt: toEpochMs(s.createdAt, fallbackTs),
      };
      if (order !== undefined) step.order = order;
      out.push(step);
    }
    return trimSteps(out);
  }
  if (Array.isArray(live.tools)) {
    const out: LiveTurnToolStep[] = [];
    for (let i = 0; i < live.tools.length; i += 1) {
      const tool = str(live.tools[i]);
      if (!tool) continue;
      out.push({
        seq: out.length + 1,
        kind: 'tool' as const,
        tool,
        createdAt: fallbackTs,
      });
    }
    return trimSteps(out);
  }
  return [];
}

export function mergeStepsMonotonic(existing: LiveTurnToolStep[], incoming: LiveTurnToolStep[]): LiveTurnToolStep[] {
  if (incoming.length === 0) return existing;
  if (existing.length === 0) return trimSteps(incoming);
  const eLen = existing.length;
  const iLen = incoming.length;
  if (iLen === 1 && incoming[0].seq > existing[eLen - 1].seq) {
    if (eLen < MAX_LIVE_STEPS) return [...existing, incoming[0]];
    return [...existing.slice(eLen - MAX_LIVE_STEPS + 1), incoming[0]];
  }
  const normExisting = normalizeBySeq(existing, mergeStepSame);
  const normIncoming = normalizeBySeq(incoming, mergeStepSame);
  const merged = mergeSortedUniqueBySeq(
    normExisting,
    normIncoming,
    existing,
    mergeStepSame,
    cloneStep,
  );
  if (merged === existing) return existing;
  return trimSteps(merged);
}

function stateFromStatus(live: LiveTurnFromStatus, nowMs = Date.now()): LiveTurnState {
  const startedAt = toEpochMs(live.startedAt, nowMs);
  const steps = stepsFromStatus(live, startedAt);
  const text = trimText(str(live.text));
  const rawTextOffset = nonNegNum(live.textOffset);
  const textOffset = rawTextOffset !== undefined ? Math.max(rawTextOffset, text.length) : undefined;
  const interimText = str(live.interimText) || text.trim();
  const rawInterimOffset = nonNegNum(live.interimOffset);
  const interimOffset = rawInterimOffset !== undefined ? Math.max(rawInterimOffset, interimText.length) : undefined;
  const interimKind = normalizeInterimKind(live.interimKind) || (interimText ? 'prose' : '');
  const segmentSeq = num(live.segmentSeq, interimText ? 1 : 0);
  const interimOrder = posNum(live.interimOrder);
  const afterMessageId = str(live.afterMessageId) || undefined;
  const state: LiveTurnState = {
    turnId: live.turnId,
    sessionId: live.sessionId,
    turn: live.turn,
    text,
    steps,
    lastTool: str(live.lastTool) || (steps.length > 0 ? steps[steps.length - 1].tool : ''),
    toolCount: Math.max(num(live.toolCount, 0), steps.length),
    startedAt,
    afterMessageId,
    segmentSeq,
    interimKind,
    interimText,
    segments: parseSegments(live.segments, startedAt),
    plan: parsePlan(live.plan),
    retry: parseRetry(live.retry),
  };
  if (textOffset !== undefined) state.textOffset = textOffset;
  if (interimOffset !== undefined) state.interimOffset = interimOffset;
  if (interimOrder !== undefined) state.interimOrder = interimOrder;
  return state;
}

export function parseTurnSteerEpoch(turnId?: string): number {
  if (!turnId) return 0;
  const idx = turnId.lastIndexOf(':s');
  if (idx < 0 || idx + 2 >= turnId.length) return 0;
  let n = 0;
  for (let i = idx + 2; i < turnId.length; i += 1) {
    const code = turnId.charCodeAt(i);
    if (code < 48 || code > 57) return 0;
    n = n * 10 + (code - 48);
  }
  return n;
}

function turnIdSessionTurnPrefix(turnId: string): string {
  const first = turnId.indexOf(':');
  if (first <= 0) return '';
  const second = turnId.indexOf(':', first + 1);
  if (second <= first + 1) return '';
  return turnId.slice(0, second + 1);
}

export function isStaleLiveTurnEvent(
  existing: LiveTurnState | undefined,
  incomingTurnId: string,
  incomingSessionId?: string,
  incomingTurn?: number
): boolean {
  if (!existing) return false;
  const curTurnId = existing.turnId.trim();
  const inTurnId = incomingTurnId.trim();
  if (curTurnId && inTurnId && curTurnId === inTurnId) {
    return false;
  }
  const curTurn = num(existing.turn, 0);
  const incTurn = num(incomingTurn, 0);
  const sameSession =
    !existing.sessionId ||
    !incomingSessionId ||
    existing.sessionId === incomingSessionId;
  if (curTurn > 0 && incTurn > 0 && sameSession) {
    if (incTurn < curTurn) return true;
    if (incTurn === curTurn && curTurnId && inTurnId) {
      return parseTurnSteerEpoch(inTurnId) < parseTurnSteerEpoch(curTurnId);
    }
    return false;
  }
  if (sameSession && curTurnId && inTurnId) {
    const curPrefix = turnIdSessionTurnPrefix(curTurnId);
    const incPrefix = turnIdSessionTurnPrefix(inTurnId);
    if (curPrefix && curPrefix === incPrefix) {
      return parseTurnSteerEpoch(inTurnId) < parseTurnSteerEpoch(curTurnId);
    }
  }
  return false;
}

export function isSameLiveTurnIdentity(
  existing: LiveTurnState | undefined,
  incomingTurnId: string,
  incomingSessionId?: string,
  incomingTurn?: number,
  incomingAfterMessageId?: string,
  currentInHandoff = false
): boolean {
  if (!existing) return false;
  const curTurnId = existing.turnId.trim();
  const inTurnId = incomingTurnId.trim();
  if (currentInHandoff && (!curTurnId || !inTurnId)) {
    return false;
  }
  if (curTurnId && inTurnId && curTurnId !== inTurnId) {
    return false;
  }
  const curSid = (existing.sessionId || '').trim();
  const inSid = (incomingSessionId || '').trim();
  if (curSid && inSid && curSid !== inSid) {
    return false;
  }
  const curTurn = num(existing.turn, 0);
  const inTurn = num(incomingTurn, 0);
  if (curTurn > 0 && inTurn > 0 && curTurn !== inTurn) {
    return false;
  }
  const curAfter = (existing.afterMessageId || '').trim();
  const inAfter = (incomingAfterMessageId || '').trim();
  if (curAfter && inAfter && curAfter !== inAfter) {
    return false;
  }
  return true;
}

export function applyTurnSteeredEvent(
  map: LiveTurnMap,
  botId: string,
  p: TurnSteeredPayload,
  nowMs = Date.now()
): LiveTurnMap {
  if (!botId || p.taskId) return map;
  const nextAfterId = str(p.afterMessageId) || str(p.messageId) || undefined;
  const nextTurnId = str(p.turnId);
  if (!nextAfterId && !nextTurnId) return map;
  const existing = map[botId];
  if (existing && nextTurnId && isStaleLiveTurnEvent(existing, nextTurnId, p.sessionId, p.turn)) {
    return map;
  }
  if (existing && isSameLiveTurnIdentity(existing, nextTurnId, p.sessionId, p.turn, nextAfterId)) {
    const turnId = nextTurnId || existing.turnId;
    const sessionId = p.sessionId ?? existing.sessionId;
    const turn = p.turn ?? existing.turn;
    const startedAt = existing.startedAt > 0 ? existing.startedAt : toEpochMs(p.startedAt, nowMs);
    const afterMessageId = nextAfterId || existing.afterMessageId;
    if (
      existing.turnId === turnId &&
      existing.sessionId === sessionId &&
      existing.turn === turn &&
      existing.startedAt === startedAt &&
      existing.afterMessageId === afterMessageId
    ) {
      return map;
    }
    return {
      ...map,
      [botId]: {
        ...existing,
        turnId,
        sessionId,
        turn,
        startedAt,
        afterMessageId,
      },
    };
  }
  return {
    ...map,
    [botId]: {
      turnId: nextTurnId,
      sessionId: p.sessionId ?? existing?.sessionId,
      turn: p.turn ?? existing?.turn,
      text: '',
      steps: [],
      lastTool: '',
      toolCount: 0,
      startedAt: toEpochMs(p.startedAt, nowMs),
      afterMessageId: nextAfterId || existing?.afterMessageId,
      segmentSeq: 0,
      interimKind: '',
      interimText: '',
      segments: EMPTY_SEGMENTS,
    },
  };
}

export function mergeLiveTurnFromStatus(
  map: LiveTurnMap,
  botId: string,
  live?: LiveTurnFromStatus | null,
  nowMs = Date.now()
): LiveTurnMap {
  if (!live || !live.turnId) {
    if (!(botId in map)) return map;
    const next = { ...map };
    delete next[botId];
    return next;
  }
  const existing = map[botId];
  if (isStaleLiveTurnEvent(existing, live.turnId, live.sessionId, live.turn)) {
    return map;
  }
  if (existing && isSameLiveTurnIdentity(existing, live.turnId, live.sessionId, live.turn, live.afterMessageId)) {
    const startedAt = existing.startedAt > 0 ? existing.startedAt : toEpochMs(live.startedAt, nowMs);
    const incomingSteps = Array.isArray(live.steps) || Array.isArray(live.tools) ? stepsFromStatus(live, startedAt) : [];
    const steps = mergeStepsMonotonic(existing.steps, incomingSteps);
    const incomingText = typeof live.text === 'string' ? trimText(live.text) : '';
    const inTextOff = nonNegNum(live.textOffset);
    const curTextOff = nonNegNum(existing.textOffset);
    let text = existing.text;
    let textOffset = existing.textOffset;
    if (inTextOff !== undefined) {
      const incomingEnd = Math.max(inTextOff, incomingText.length);
      const currentEnd = Math.max(curTextOff ?? 0, existing.text.length);
      if (incomingEnd > currentEnd || (incomingEnd === currentEnd && incomingText.length > existing.text.length)) {
        text = incomingText || existing.text;
        textOffset = incomingEnd;
      } else if (curTextOff === undefined) {
        textOffset = currentEnd;
      }
    } else if (
      incomingText.length > existing.text.length ||
      (incomingText.length >= MAX_LIVE_TEXT_CHARS && incomingText !== existing.text)
    ) {
      text = incomingText;
    }
    const incomingToolCount = num(live.toolCount, 0);
    const toolCount = Math.max(existing.toolCount, incomingToolCount, steps.length);
    const prevLastSeq = existing.steps.length > 0 ? existing.steps[existing.steps.length - 1].seq : -1;
    const nextLastStep = steps.length > 0 ? steps[steps.length - 1] : undefined;
    let lastTool = existing.lastTool;
    if (nextLastStep && nextLastStep.seq > prevLastSeq) {
      lastTool = nextLastStep.tool;
    } else if (incomingToolCount > existing.toolCount && str(live.lastTool)) {
      lastTool = str(live.lastTool);
    } else if (!lastTool) {
      lastTool = str(live.lastTool) || nextLastStep?.tool || '';
    }
    const sessionId = live.sessionId ?? existing.sessionId;
    const turn = live.turn ?? existing.turn;
    const afterMessageId = str(live.afterMessageId) || existing.afterMessageId;
    const interim = mergeInterimFields(existing, live, startedAt);
    if (
      existing.turnId === live.turnId &&
      steps === existing.steps &&
      text === existing.text &&
      textOffset === existing.textOffset &&
      toolCount === existing.toolCount &&
      lastTool === existing.lastTool &&
      startedAt === existing.startedAt &&
      afterMessageId === existing.afterMessageId &&
      sessionId === existing.sessionId &&
      turn === existing.turn &&
      interim.segmentSeq === existing.segmentSeq &&
      interim.interimKind === existing.interimKind &&
      interim.interimText === existing.interimText &&
      interim.interimOffset === existing.interimOffset &&
      interim.interimOrder === existing.interimOrder &&
      interim.segments === existing.segments &&
      plansEqual(interim.plan, existing.plan)
    ) {
      return map;
    }
    const mergedState: LiveTurnState = {
      ...existing,
      turnId: live.turnId,
      sessionId,
      turn,
      steps,
      text,
      lastTool,
      toolCount,
      startedAt,
      afterMessageId,
      ...interim,
    };
    if (textOffset !== undefined) mergedState.textOffset = textOffset;
    return {
      ...map,
      [botId]: mergedState,
    };
  }
  return { ...map, [botId]: stateFromStatus(live, nowMs) };
}

export function hydrateLiveTurnsFromBots(
  map: LiveTurnMap,
  bots: Array<{
    id: string;
    busy?: boolean;
    compacting?: boolean;
    liveTurn?: LiveTurnFromStatus | null;
  }>,
  nowMs = Date.now()
): LiveTurnMap {
  let next = map;
  const validIds = new Set<string>();
  for (const b of bots) {
    if (!b?.id) continue;
    validIds.add(b.id);
    if (!b.busy || b.compacting) {
      next = clearLiveTurn(next, b.id);
    } else if (b.liveTurn?.turnId) {
      next = mergeLiveTurnFromStatus(next, b.id, b.liveTurn, nowMs);
    } else {
      next = clearLiveTurn(next, b.id);
    }
  }
  for (const id of Object.keys(next)) {
    if (!validIds.has(id)) {
      next = clearLiveTurn(next, id);
    }
  }
  return next;
}

export function applyToolUseEvent(
  map: LiveTurnMap,
  botId: string,
  p: ToolUsePayload,
  nowMs = Date.now()
): LiveTurnMap {
  const tool = str(p.tool);
  const turnId = str(p.turnId);
  const existing = map[botId];
  if (isStaleLiveTurnEvent(existing, turnId, p.sessionId, p.turn)) {
    return map;
  }
  const sameTurn = isSameLiveTurnIdentity(existing, turnId, p.sessionId, p.turn, p.afterMessageId);
  const hasExplicitSeq = typeof p.seq === 'number' && Number.isFinite(p.seq) && p.seq > 0;
  const seq = hasExplicitSeq
    ? (p.seq as number)
    : sameTurn && existing
      ? (existing.steps.length > 0 ? existing.steps[existing.steps.length - 1].seq : 0) + 1
      : 1;
  const createdAt = toEpochMs(p.createdAt, nowMs);
  const order = posNum(p.order);
  const step: LiveTurnToolStep = { seq, kind: 'tool', tool, createdAt };
  if (order !== undefined) step.order = order;

  if (sameTurn && existing) {
    const startedAt = existing.startedAt > 0 ? existing.startedAt : toEpochMs(p.startedAt, createdAt);
    const afterMessageId = str(p.afterMessageId) || existing.afterMessageId;
    const interim = mergeInterimFields(existing, p, startedAt);
    let dupStep = false;
    if (tool && existing.steps.length > 0 && seq <= existing.steps[existing.steps.length - 1].seq) {
      for (let i = existing.steps.length - 1; i >= 0; i -= 1) {
        const s = existing.steps[i];
        if (s.seq === seq) {
          if (s.tool === tool && (order === undefined || s.order === order)) {
            dupStep = true;
          }
          break;
        }
        if (s.seq < seq) break;
      }
    }
    if (
      dupStep &&
      (!turnId || existing.turnId === turnId) &&
      afterMessageId === existing.afterMessageId &&
      interim.segmentSeq === existing.segmentSeq &&
      interim.interimKind === existing.interimKind &&
      interim.interimText === existing.interimText &&
      interim.interimOffset === existing.interimOffset &&
      interim.interimOrder === existing.interimOrder &&
      interim.segments === existing.segments &&
      plansEqual(interim.plan, existing.plan)
    ) {
      return map;
    }
    let steps = existing.steps;
    if (tool && !dupStep) {
      const exLen = existing.steps.length;
      if (exLen === 0) {
        steps = [step];
      } else if (seq > existing.steps[exLen - 1].seq) {
        steps =
          exLen < MAX_LIVE_STEPS
            ? [...existing.steps, step]
            : [...existing.steps.slice(exLen - MAX_LIVE_STEPS + 1), step];
      } else {
        steps = mergeStepsMonotonic(existing.steps, [step]);
      }
    }
    const toolCount = Math.max(existing.toolCount, num(p.toolCount, 0), steps.length);
    return {
      ...map,
      [botId]: {
        ...existing,
        turnId: turnId || existing.turnId,
        sessionId: p.sessionId ?? existing.sessionId,
        turn: p.turn ?? existing.turn,
        lastTool: tool || existing.lastTool,
        toolCount,
        startedAt,
        afterMessageId,
        steps,
        ...interim,
      },
    };
  }

  const startedAt = toEpochMs(p.startedAt, createdAt);
  const afterMessageId = str(p.afterMessageId) || undefined;
  const interimText = str(p.interimText);
  const rawInterimOffset = nonNegNum(p.interimOffset);
  const interimOffset = rawInterimOffset !== undefined ? Math.max(rawInterimOffset, interimText.length) : undefined;
  const interimOrder = posNum(p.interimOrder);
  const nextState: LiveTurnState = {
    turnId: turnId || '',
    sessionId: p.sessionId,
    turn: p.turn,
    text: '',
    steps: tool ? [step] : [],
    lastTool: tool,
    toolCount: Math.max(num(p.toolCount, 0), tool ? 1 : 0),
    startedAt,
    afterMessageId,
    segmentSeq: num(p.segmentSeq, interimText ? 1 : 0),
    interimKind: normalizeInterimKind(p.interimKind) || (interimText ? 'prose' : ''),
    interimText,
    segments: parseSegments(p.segments, startedAt),
    plan: parsePlan(p.plan),
  };
  if (interimOffset !== undefined) nextState.interimOffset = interimOffset;
  if (interimOrder !== undefined) nextState.interimOrder = interimOrder;
  return { ...map, [botId]: nextState };
}

export function applyTurnChunkState(
  existing: LiveTurnState | undefined,
  p: TurnChunkPayload,
  nowMs = Date.now()
): LiveTurnState | undefined {
  const turnId = str(p.turnId);
  const chunk = str(p.chunk);
  const hasInterim = Boolean(str(p.interimText) || num(p.segmentSeq, 0) > 0);
  if (!turnId || (!chunk && !hasInterim)) return existing;
  if (isStaleLiveTurnEvent(existing, turnId, p.sessionId, p.turn)) {
    return existing;
  }
  if (existing && isSameLiveTurnIdentity(existing, turnId, p.sessionId, p.turn, p.afterMessageId)) {
    const mergedText = mergeChunkByOffset(existing.text, existing.textOffset, chunk, p.textOffset);
    const text = mergedText.text;
    const textOffset = mergedText.offset;
    const startedAt = existing.startedAt > 0 ? existing.startedAt : toEpochMs(p.startedAt, nowMs);
    const afterMessageId = str(p.afterMessageId) || existing.afterMessageId;
    if (!hasInterim && chunk && !Array.isArray(p.segments) && nonNegNum(p.interimOffset) === undefined) {
      const nextInterimKind = existing.interimKind || 'prose';
      const nextSegmentSeq = existing.segmentSeq > 0 ? existing.segmentSeq : 1;
      const appended = mergedText.appended;
      let nextInterimText = existing.interimText;
      if (nextInterimKind === 'prose') {
        if (
          appended.length > 0 &&
          existing.interimKind === 'prose' &&
          existing.interimText.length > 0 &&
          existing.interimText.length === existing.text.length &&
          text.length === existing.text.length + appended.length &&
          appended.charCodeAt(appended.length - 1) > 32 &&
          appended.charCodeAt(appended.length - 1) < 127
        ) {
          nextInterimText = existing.interimText + appended;
        } else {
          nextInterimText = text.trim();
        }
      }
      if (
        text === existing.text &&
        textOffset === existing.textOffset &&
        existing.turnId === turnId &&
        startedAt === existing.startedAt &&
        afterMessageId === existing.afterMessageId &&
        nextSegmentSeq === existing.segmentSeq &&
        nextInterimKind === existing.interimKind &&
        nextInterimText === existing.interimText
      ) {
        return existing;
      }
      const nextState: LiveTurnState = {
        ...existing,
        turnId,
        sessionId: p.sessionId ?? existing.sessionId,
        turn: p.turn ?? existing.turn,
        startedAt,
        afterMessageId,
        text,
        segmentSeq: nextSegmentSeq,
        interimKind: nextInterimKind,
        interimText: nextInterimText,
      };
      if (textOffset !== undefined) nextState.textOffset = textOffset;
      return nextState;
    }
    const fallbackInterim = !hasInterim && chunk
      ? { interimText: text.trim(), interimKind: 'prose', interimOffset: p.interimOffset }
      : p;
    const interim = mergeInterimFields(existing, fallbackInterim, startedAt, chunk, mergedText.appended);
    if (
      text === existing.text &&
      textOffset === existing.textOffset &&
      existing.turnId === turnId &&
      startedAt === existing.startedAt &&
      afterMessageId === existing.afterMessageId &&
      interim.segmentSeq === existing.segmentSeq &&
      interim.interimKind === existing.interimKind &&
      interim.interimText === existing.interimText &&
      interim.interimOffset === existing.interimOffset &&
      interim.interimOrder === existing.interimOrder &&
      interim.segments === existing.segments
    ) {
      return existing;
    }
    const nextState: LiveTurnState = {
      ...existing,
      turnId,
      sessionId: p.sessionId ?? existing.sessionId,
      turn: p.turn ?? existing.turn,
      startedAt,
      afterMessageId,
      text,
      ...interim,
    };
    if (textOffset !== undefined) nextState.textOffset = textOffset;
    return nextState;
  }
  const startedAt = toEpochMs(p.startedAt, nowMs);
  const afterMessageId = str(p.afterMessageId) || undefined;
  const text = trimText(chunk);
  const rawTextOffset = nonNegNum(p.textOffset);
  const textOffset = rawTextOffset !== undefined ? rawTextOffset + chunk.length : undefined;
  const rawInterim = str(p.interimText);
  const interimText = rawInterim || text.trim();
  const rawInterimOffset = nonNegNum(p.interimOffset);
  const interimOffset =
    rawInterimOffset !== undefined
      ? rawInterim
        ? Math.max(rawInterimOffset, interimText.length)
        : rawInterimOffset + chunk.length
      : undefined;
  const interimKind = normalizeInterimKind(p.interimKind) || (interimText ? 'prose' : '');
  const interimOrder = posNum(p.interimOrder);
  const nextState: LiveTurnState = {
    turnId,
    sessionId: p.sessionId,
    turn: p.turn,
    text,
    steps: [],
    lastTool: '',
    toolCount: 0,
    startedAt,
    afterMessageId,
    segmentSeq: num(p.segmentSeq, interimText ? 1 : 0),
    interimKind,
    interimText,
    segments: parseSegments(p.segments, startedAt),
    plan: undefined,
  };
  if (textOffset !== undefined) nextState.textOffset = textOffset;
  if (interimOffset !== undefined) nextState.interimOffset = interimOffset;
  if (interimOrder !== undefined) nextState.interimOrder = interimOrder;
  return nextState;
}

export function applyTurnChunkEvent(
  map: LiveTurnMap,
  botId: string,
  p: TurnChunkPayload,
  nowMs = Date.now()
): LiveTurnMap {
  const existing = map[botId];
  const nextState = applyTurnChunkState(existing, p, nowMs);
  if (nextState === existing || !nextState) return map;
  return { ...map, [botId]: nextState };
}

export function applyTurnChunkBatch(
  map: LiveTurnMap,
  botId: string,
  items: TurnChunkPayload[],
  nowMs = Date.now()
): LiveTurnMap {
  const len = items.length;
  if (len === 0) return map;
  if (len === 1) return applyTurnChunkEvent(map, botId, items[0], nowMs);
  const existing: LiveTurnState | undefined = map[botId];
  let state: LiveTurnState | undefined = existing;
  let i = 0;
  while (i < len) {
    const first = items[i];
    const turnId = str(first.turnId);
    const firstChunk = str(first.chunk);
    const firstInterim = str(first.interimText);
    const firstSegSeq = num(first.segmentSeq, 0);
    if (!turnId || (!firstChunk && !firstInterim && firstSegSeq <= 0)) {
      i += 1;
      continue;
    }
    const firstHasSegments = Boolean(first.segments && first.segments.length > 0);
    const sameExistingTurn = Boolean(state && (state.turnId === turnId || state.turnId === ''));
    const canCoalescePlain = Boolean(sameExistingTurn && (firstSegSeq > 0 || (state && state.segmentSeq > 0)));
    if (firstHasSegments || (!firstInterim && !canCoalescePlain)) {
      state = applyTurnChunkState(state, first, nowMs);
      i += 1;
      continue;
    }
    const firstKind = normalizeInterimKind(first.interimKind);
    const firstOrder = posNum(first.interimOrder);
    const firstTextOffset = nonNegNum(first.textOffset);
    const firstInterimOffset = nonNegNum(first.interimOffset);
    let mergedChunk = firstChunk;
    let mergedInterim = firstInterim;
    let mergedTextEnd = firstTextOffset !== undefined ? firstTextOffset + firstChunk.length : undefined;
    let mergedInterimEnd =
      firstInterimOffset !== undefined
        ? firstInterim
          ? Math.max(firstInterimOffset, firstInterim.length)
          : firstInterimOffset + firstChunk.length
        : undefined;
    let sessionId = first.sessionId;
    let turn = first.turn;
    const startedAt = first.startedAt;
    let afterMessageId = first.afterMessageId;
    let j = i + 1;
    while (j < len) {
      const next = items[j];
      const nextTurnId = str(next.turnId);
      const nextChunk = str(next.chunk);
      const nextInterim = str(next.interimText);
      const nextSegSeq = num(next.segmentSeq, 0);
      if (!nextTurnId || (!nextChunk && !nextInterim && nextSegSeq <= 0)) {
        j += 1;
        continue;
      }
      if (
        nextTurnId !== turnId ||
        (next.segments && next.segments.length > 0) ||
        nextSegSeq !== firstSegSeq ||
        normalizeInterimKind(next.interimKind) !== firstKind ||
        posNum(next.interimOrder) !== firstOrder
      ) {
        break;
      }
      const nextTextOffset = nonNegNum(next.textOffset);
      const nextInterimOffset = nonNegNum(next.interimOffset);
      const textOffsetCompatible =
        (firstTextOffset === undefined && nextTextOffset === undefined) ||
        (mergedTextEnd !== undefined && nextTextOffset === mergedTextEnd);
      const interimOffsetCompatible =
        (firstInterimOffset === undefined && nextInterimOffset === undefined) ||
        (!nextInterim && mergedInterimEnd !== undefined && nextInterimOffset === mergedInterimEnd) ||
        (Boolean(nextInterim) && nextInterimOffset !== undefined && (mergedInterimEnd === undefined || nextInterimOffset >= mergedInterimEnd));
      if (!textOffsetCompatible || !interimOffsetCompatible) {
        break;
      }
      if (!mergedInterim && !nextInterim) {
        if (nextChunk) {
          mergedChunk += nextChunk;
          if (mergedTextEnd !== undefined) mergedTextEnd += nextChunk.length;
          if (mergedInterimEnd !== undefined) mergedInterimEnd += nextChunk.length;
        }
        if (next.sessionId !== undefined) sessionId = next.sessionId;
        if (next.turn !== undefined) turn = next.turn;
        if (next.afterMessageId) afterMessageId = next.afterMessageId;
        j += 1;
        continue;
      }
      if (mergedInterim && nextInterim && (nextInterim.length >= mergedInterim.length || firstKind === 'thought')) {
        if (nextChunk) {
          mergedChunk += nextChunk;
          if (mergedTextEnd !== undefined) mergedTextEnd += nextChunk.length;
        }
        mergedInterim = nextInterim;
        if (nextInterimOffset !== undefined) {
          mergedInterimEnd = Math.max(nextInterimOffset, nextInterim.length);
        }
        if (next.sessionId !== undefined) sessionId = next.sessionId;
        if (next.turn !== undefined) turn = next.turn;
        if (next.afterMessageId) afterMessageId = next.afterMessageId;
        j += 1;
        continue;
      }
      break;
    }
    if (j === i + 1) {
      state = applyTurnChunkState(state, first, nowMs);
    } else {
      state = applyTurnChunkState(
        state,
        {
          turnId,
          sessionId,
          turn,
          chunk: mergedChunk,
          textOffset: firstTextOffset,
          startedAt,
          afterMessageId,
          segmentSeq: first.segmentSeq,
          interimKind: first.interimKind,
          interimText: mergedInterim || undefined,
          interimOffset: mergedInterim ? mergedInterimEnd : firstInterimOffset,
          interimOrder: first.interimOrder,
        },
        nowMs
      );
    }
    i = j;
  }
  if (state === existing || !state) return map;
  return { ...map, [botId]: state };
}

export function applyTurnPlanEvent(
  map: LiveTurnMap,
  botId: string,
  p: TurnPlanPayload,
  nowMs = Date.now()
): LiveTurnMap {
  const turnId = str(p.turnId);
  const plan = parsePlan(p.plan);
  if (!turnId || !plan) return map;
  const existing = map[botId];
  if (isStaleLiveTurnEvent(existing, turnId, p.sessionId, p.turn)) {
    return map;
  }
  if (existing && isSameLiveTurnIdentity(existing, turnId, p.sessionId, p.turn, p.afterMessageId)) {
    const afterMessageId = str(p.afterMessageId) || existing.afterMessageId;
    if (existing.turnId === turnId && afterMessageId === existing.afterMessageId && plansEqual(existing.plan, plan)) {
      return map;
    }
    return {
      ...map,
      [botId]: {
        ...existing,
        turnId,
        sessionId: p.sessionId ?? existing.sessionId,
        turn: p.turn ?? existing.turn,
        startedAt: existing.startedAt > 0 ? existing.startedAt : toEpochMs(p.startedAt, nowMs),
        afterMessageId,
        plan,
      },
    };
  }
  return {
    ...map,
    [botId]: {
      turnId,
      sessionId: p.sessionId,
      turn: p.turn,
      text: '',
      steps: [],
      lastTool: '',
      toolCount: 0,
      startedAt: toEpochMs(p.startedAt, nowMs),
      afterMessageId: str(p.afterMessageId) || undefined,
      segmentSeq: 0,
      interimKind: '',
      interimText: '',
      segments: [],
      plan,
    },
  };
}

export function applyTurnRetryEvent(
  map: LiveTurnMap,
  botId: string,
  p: TurnRetryPayload,
  nowMs = Date.now()
): LiveTurnMap {
  const turnId = str(p.turnId);
  const retry = parseRetry(p.retry);
  if (!turnId) return map;
  const existing = map[botId];
  if (isStaleLiveTurnEvent(existing, turnId, p.sessionId, p.turn)) {
    return map;
  }
  if (existing && isSameLiveTurnIdentity(existing, turnId, p.sessionId, p.turn, p.afterMessageId)) {
    const afterMessageId = str(p.afterMessageId) || existing.afterMessageId;
    if (existing.turnId === turnId && afterMessageId === existing.afterMessageId && retriesEqual(existing.retry, retry)) {
      return map;
    }
    return {
      ...map,
      [botId]: {
        ...existing,
        turnId,
        sessionId: p.sessionId ?? existing.sessionId,
        turn: p.turn ?? existing.turn,
        startedAt: existing.startedAt > 0 ? existing.startedAt : toEpochMs(p.startedAt, nowMs),
        afterMessageId,
        retry,
      },
    };
  }
  if (!retry) return map;
  return {
    ...map,
    [botId]: {
      turnId,
      sessionId: p.sessionId,
      turn: p.turn,
      text: '',
      steps: [],
      lastTool: '',
      toolCount: 0,
      startedAt: toEpochMs(p.startedAt, nowMs),
      afterMessageId: str(p.afterMessageId) || undefined,
      segmentSeq: 0,
      interimKind: '',
      interimText: '',
      segments: [],
      retry,
    },
  };
}

export function clearLiveTurn(map: LiveTurnMap, botId: string): LiveTurnMap {
  if (!(botId in map)) return map;
  const next = { ...map };
  delete next[botId];
  return next;
}

type RawTimelineEntry =
  | {
      kind: 'thought' | 'prose';
      seq: number;
      order: number;
      createdAt: number;
      text: string;
      isActive: boolean;
    }
  | {
      kind: 'tool';
      seq: number;
      order: number;
      createdAt: number;
      step: LiveTurnToolStep;
      isActive: false;
    };

function timelineKindRank(kind: RawTimelineEntry['kind']): number {
  if (kind === 'thought') return 0;
  if (kind === 'tool') return 1;
  return 2;
}

function compareRawTimelineEntries(
  a: RawTimelineEntry,
  b: RawTimelineEntry,
  useOrderSort: boolean,
  maxOrder: number
): number {
  if (useOrderSort) {
    const ao = a.order > 0 ? a.order : maxOrder + 1;
    const bo = b.order > 0 ? b.order : maxOrder + 1;
    if (ao !== bo) return ao - bo;
  } else {
    const aAct = a.isActive ? 1 : 0;
    const bAct = b.isActive ? 1 : 0;
    if (aAct !== bAct) return aAct - bAct;
  }
  if (a.createdAt !== b.createdAt) return a.createdAt - b.createdAt;
  const aRank = timelineKindRank(a.kind);
  const bRank = timelineKindRank(b.kind);
  if (aRank !== bRank) return aRank - bRank;
  return a.seq - b.seq;
}

function trimIfNeeded(s: string): string {
  const len = s.length;
  if (len === 0) return '';
  const first = s.charCodeAt(0);
  const last = s.charCodeAt(len - 1);
  if (first > 32 && first < 127 && last > 32 && last < 127) return s;
  return s.trim();
}

function makeUniqueTimelineId(
  out: LinearTimelineItem[],
  usedIds: Set<string> | null,
  base: string
): { id: string; usedIds: Set<string> | null } {
  if (!usedIds && out.length < 6) {
    let dup = false;
    for (let i = 0; i < out.length; i += 1) {
      if (out[i].id === base) {
        dup = true;
        break;
      }
    }
    if (!dup) return { id: base, usedIds: null };
    const set = new Set<string>();
    for (let i = 0; i < out.length; i += 1) set.add(out[i].id);
    let n = 2;
    while (set.has(`${base}-${n}`)) n += 1;
    const unique = `${base}-${n}`;
    set.add(unique);
    return { id: unique, usedIds: set };
  }
  let set = usedIds;
  if (!set) {
    set = new Set<string>();
    for (let i = 0; i < out.length; i += 1) set.add(out[i].id);
  }
  if (!set.has(base)) {
    set.add(base);
    return { id: base, usedIds: set };
  }
  let n = 2;
  while (set.has(`${base}-${n}`)) n += 1;
  const unique = `${base}-${n}`;
  set.add(unique);
  return { id: unique, usedIds: set };
}

interface TimelinePrefixCacheEntry {
  stepsRef: LiveTurnToolStep[];
  startedAt: number;
  baseItems: LinearTimelineItem[];
  lastArchivedSeq: number;
  lastArchivedKind: '' | 'prose' | 'thought';
  lastArchivedTextLen: number;
  lastArchivedIdx: number;
  maxOrder: number;
  allNonActiveOrdered: boolean;
  usedIds: Set<string> | null;
}

const timelinePrefixCache = new WeakMap<LiveTurnSegment[], TimelinePrefixCacheEntry>();

const NO_REPLY_WRAPPER_RE = /^[\s`*_"'.,。!]*no_reply[\s`*_"'.,。!]*$/i; // i18n:allow-cjk

export function isNoReplyMarker(text: string): boolean {
  return Boolean(text) && NO_REPLY_WRAPPER_RE.test(text);
}

function buildLinearTimelineFromTail(
  liveTurn: LiveTurnState,
  prefix: TimelinePrefixCacheEntry
): LinearTimelineItem[] | null {
  if (prefix.stepsRef !== liveTurn.steps || prefix.startedAt !== (liveTurn.startedAt || 0)) {
    return null;
  }
  const activeText = trimIfNeeded(liveTurn.interimText);
  const segRawCount = prefix.baseItems.length;
  const fallbackText = !activeText && segRawCount === 0 ? trimIfNeeded(liveTurn.text) : '';
  const tailText = activeText || fallbackText;
  const tailKind: '' | 'prose' | 'thought' = activeText
    ? liveTurn.interimKind || 'prose'
    : fallbackText
      ? 'prose'
      : '';

  if (!tailText || !tailKind || (tailKind === 'prose' && isNoReplyMarker(tailText))) {
    return prefix.baseItems;
  }

  const tailOrder = posNum(liveTurn.interimOrder) ?? 0;
  // Fast path: active tail is a fresh trailing segment (not overwriting an earlier archived seq)
  if (
    prefix.lastArchivedIdx >= 0 &&
    liveTurn.segmentSeq > 0 &&
    liveTurn.segmentSeq === prefix.lastArchivedSeq
  ) {
    // Let full path handle rare overwrite of the exact last archived seq
    return null;
  }

  const lastBase = segRawCount > 0 ? prefix.baseItems[segRawCount - 1] : undefined;
  if (
    lastBase &&
    lastBase.kind !== 'tool_burst' &&
    lastBase.kind === tailKind &&
    lastBase.text === tailText
  ) {
    return prefix.baseItems;
  }

  // Only safe to append at the end in O(1) when order sorting either isn't active or puts tail last
  if (prefix.allNonActiveOrdered && prefix.maxOrder > 0 && tailOrder > 0 && tailOrder < prefix.maxOrder) {
    return null;
  }

  const tailSeq = liveTurn.segmentSeq > 0 ? liveTurn.segmentSeq : segRawCount + 1;
  const baseId = `${tailKind}-${tailSeq}`;
  let id = baseId;
  if (prefix.usedIds) {
    if (prefix.usedIds.has(baseId)) {
      let n = 2;
      while (prefix.usedIds.has(`${baseId}-${n}`)) n += 1;
      id = `${baseId}-${n}`;
    }
  } else {
    for (let i = 0; i < segRawCount; i += 1) {
      if (prefix.baseItems[i].id === baseId) {
        let n = 2;
        while (n < segRawCount + 4) {
          const cand = `${baseId}-${n}`;
          let taken = false;
          for (let k = 0; k < segRawCount; k += 1) {
            if (prefix.baseItems[k].id === cand) {
              taken = true;
              break;
            }
          }
          if (!taken) {
            id = cand;
            break;
          }
          n += 1;
        }
        break;
      }
    }
  }

  const tailItem: LinearTimelineItem = {
    id,
    kind: tailKind,
    seq: tailSeq,
    order: tailOrder,
    createdAt: liveTurn.startedAt || 0,
    text: tailText,
    isActive: true,
  };
  return segRawCount === 0 ? [tailItem] : [...prefix.baseItems, tailItem];
}

export function buildLinearTimeline(liveTurn: LiveTurnState): LinearTimelineItem[] {
  const segLen = liveTurn.segments.length;
  const stepLen = liveTurn.steps.length;
  if (segLen === 0 && stepLen === 0) {
    const activeText = trimIfNeeded(liveTurn.interimText);
    const tailText = activeText || trimIfNeeded(liveTurn.text);
    if (!tailText) return [];
    const tailKind: 'prose' | 'thought' = activeText ? liveTurn.interimKind || 'prose' : 'prose';
    if (tailKind === 'prose' && isNoReplyMarker(tailText)) return [];
    const tailSeq = liveTurn.segmentSeq > 0 ? liveTurn.segmentSeq : 1;
    return [
      {
        id: `${tailKind}-${tailSeq}`,
        kind: tailKind,
        seq: tailSeq,
        order: posNum(liveTurn.interimOrder) ?? 0,
        createdAt: liveTurn.startedAt || 0,
        text: tailText,
        isActive: true,
      },
    ];
  }

  // O(1) prefix reuse fast path when only the active trailing prose/thought text changed
  const cachedPrefix = timelinePrefixCache.get(liveTurn.segments);
  if (cachedPrefix) {
    const fast = buildLinearTimelineFromTail(liveTurn, cachedPrefix);
    if (fast !== null) return fast;
  }

  const raw: RawTimelineEntry[] = [];
  let archivedIdxBySeq: Map<number, number> | null = null;

  for (let i = 0; i < segLen; i += 1) {
    const seg = liveTurn.segments[i];
    const text = trimIfNeeded(seg.text);
    if (!text) continue;
    const normKind: 'prose' | 'thought' = seg.kind === 'thought' ? 'thought' : 'prose';
    if (normKind === 'prose' && isNoReplyMarker(text)) continue;
    const idx = raw.length;
    raw.push({
      kind: normKind,
      seq: seg.seq,
      order: posNum(seg.order) ?? 0,
      createdAt: seg.createdAt || liveTurn.startedAt || 0,
      text,
      isActive: false,
    });
    if (seg.seq > 0) {
      if (!archivedIdxBySeq) archivedIdxBySeq = new Map<number, number>();
      archivedIdxBySeq.set(seg.seq, idx);
    }
  }

  const segRawCount = raw.length;
  const activeText = trimIfNeeded(liveTurn.interimText);
  const fallbackText = !activeText && segRawCount === 0 ? trimIfNeeded(liveTurn.text) : '';
  const tailText = activeText || fallbackText;
  const tailKind: '' | 'prose' | 'thought' = activeText
    ? liveTurn.interimKind || 'prose'
    : fallbackText
      ? 'prose'
      : '';

  let pendingTailEntry: RawTimelineEntry | null = null;
  if (tailText && tailKind && !(tailKind === 'prose' && isNoReplyMarker(tailText))) {
    const tailOrder = posNum(liveTurn.interimOrder) ?? 0;
    const existingIdx =
      liveTurn.segmentSeq > 0 && archivedIdxBySeq ? archivedIdxBySeq.get(liveTurn.segmentSeq) : undefined;
    if (existingIdx !== undefined) {
      const prev = raw[existingIdx];
      if (prev.kind !== 'tool' && tailText.length >= prev.text.length) {
        raw[existingIdx] = {
          ...prev,
          kind: tailKind,
          text: tailText,
          order: tailOrder || prev.order,
          isActive: true,
        };
      }
    } else {
      const lastSeg = segRawCount > 0 ? raw[segRawCount - 1] : undefined;
      const isDuplicateTail = Boolean(
        lastSeg && lastSeg.kind !== 'tool' && lastSeg.kind === tailKind && lastSeg.text === tailText
      );
      if (!isDuplicateTail) {
        const tailSeq = liveTurn.segmentSeq > 0 ? liveTurn.segmentSeq : segRawCount + 1;
        pendingTailEntry = {
          kind: tailKind,
          seq: tailSeq,
          order: tailOrder,
          createdAt: liveTurn.startedAt || 0,
          text: tailText,
          isActive: true,
        };
      }
    }
  }

  for (let i = 0; i < stepLen; i += 1) {
    const step = liveTurn.steps[i];
    if (!trimIfNeeded(step.tool)) continue;
    raw.push({
      kind: 'tool',
      seq: step.seq,
      order: posNum(step.order) ?? 0,
      createdAt: step.createdAt || liveTurn.startedAt || 0,
      step,
      isActive: false,
    });
  }

  if (pendingTailEntry) {
    raw.push(pendingTailEntry);
  }

  const rawLen = raw.length;
  if (rawLen === 0) return [];
  if (rawLen === 1) {
    const entry = raw[0];
    if (entry.kind === 'tool') {
      return [
        {
          id: `tool-${entry.seq}`,
          kind: 'tool_burst',
          order: entry.order,
          createdAt: entry.createdAt,
          steps: [entry.step],
        },
      ];
    }
    return [
      {
        id: `${entry.kind}-${entry.seq}`,
        kind: entry.kind,
        seq: entry.seq,
        order: entry.order,
        createdAt: entry.createdAt,
        text: entry.text,
        isActive: entry.isActive,
      },
    ];
  }

  let maxOrder = 0;
  let allNonActiveOrdered = true;
  for (let i = 0; i < rawLen; i += 1) {
    const entry = raw[i];
    if (entry.order > maxOrder) maxOrder = entry.order;
    if (!entry.isActive && entry.order <= 0) {
      allNonActiveOrdered = false;
    }
  }

  const useOrderSort = allNonActiveOrdered && maxOrder > 0;
  let alreadySorted = true;
  if (useOrderSort) {
    let prevAo = raw[0].order > 0 ? raw[0].order : maxOrder + 1;
    for (let i = 1; i < rawLen; i += 1) {
      const ao = raw[i].order > 0 ? raw[i].order : maxOrder + 1;
      if (ao < prevAo) {
        alreadySorted = false;
        break;
      }
      if (ao === prevAo && compareRawTimelineEntries(raw[i - 1], raw[i], true, maxOrder) > 0) {
        alreadySorted = false;
        break;
      }
      prevAo = ao;
    }
    if (!alreadySorted) {
      raw.sort((a, b) => {
        const ao = a.order > 0 ? a.order : maxOrder + 1;
        const bo = b.order > 0 ? b.order : maxOrder + 1;
        if (ao !== bo) return ao - bo;
        if (a.createdAt !== b.createdAt) return a.createdAt - b.createdAt;
        const aRank = a.kind === 'thought' ? 0 : a.kind === 'tool' ? 1 : 2;
        const bRank = b.kind === 'thought' ? 0 : b.kind === 'tool' ? 1 : 2;
        if (aRank !== bRank) return aRank - bRank;
        return a.seq - b.seq;
      });
    }
  } else {
    for (let i = 1; i < rawLen; i += 1) {
      if (compareRawTimelineEntries(raw[i - 1], raw[i], false, maxOrder) > 0) {
        alreadySorted = false;
        break;
      }
    }
    if (!alreadySorted) {
      raw.sort((a, b) => {
        const aAct = a.isActive ? 1 : 0;
        const bAct = b.isActive ? 1 : 0;
        if (aAct !== bAct) return aAct - bAct;
        if (a.createdAt !== b.createdAt) return a.createdAt - b.createdAt;
        const aRank = a.kind === 'thought' ? 0 : a.kind === 'tool' ? 1 : 2;
        const bRank = b.kind === 'thought' ? 0 : b.kind === 'tool' ? 1 : 2;
        if (aRank !== bRank) return aRank - bRank;
        return a.seq - b.seq;
      });
    }
  }

  const out: LinearTimelineItem[] = [];
  let usedIds: Set<string> | null = null;

  for (let i = 0; i < rawLen; i += 1) {
    const entry = raw[i];
    if (entry.kind === 'tool') {
      const prev = out[out.length - 1];
      if (prev && prev.kind === 'tool_burst') {
        prev.steps.push(entry.step);
      } else {
        const u = makeUniqueTimelineId(out, usedIds, `tool-${entry.seq}`);
        usedIds = u.usedIds;
        out.push({
          id: u.id,
          kind: 'tool_burst',
          order: entry.order,
          createdAt: entry.createdAt,
          steps: [entry.step],
        });
      }
      continue;
    }
    const u = makeUniqueTimelineId(out, usedIds, `${entry.kind}-${entry.seq}`);
    usedIds = u.usedIds;
    out.push({
      id: u.id,
      kind: entry.kind,
      seq: entry.seq,
      order: entry.order,
      createdAt: entry.createdAt,
      text: entry.text,
      isActive: entry.isActive,
    });
  }

  // Cache the immutable prefix (segments + steps) so active prose ticks run in O(1)
  if (segLen > 0 || stepLen > 0) {
    const lastEntry = out.length > 0 ? out[out.length - 1] : undefined;
    const isTailActive = Boolean(lastEntry && lastEntry.kind !== 'tool_burst' && lastEntry.isActive);
    const baseItems = isTailActive ? out.slice(0, out.length - 1) : out;
    const tailWasOverwrite = Boolean(
      isTailActive &&
        lastEntry &&
        lastEntry.kind !== 'tool_burst' &&
        archivedIdxBySeq &&
        archivedIdxBySeq.has(lastEntry.seq)
    );
    if (!tailWasOverwrite) {
      const lastSeg = segLen > 0 ? liveTurn.segments[segLen - 1] : undefined;
      timelinePrefixCache.set(liveTurn.segments, {
        stepsRef: liveTurn.steps,
        startedAt: liveTurn.startedAt || 0,
        baseItems,
        lastArchivedSeq: lastSeg ? lastSeg.seq : -1,
        lastArchivedKind: lastSeg ? (lastSeg.kind === 'thought' ? 'thought' : 'prose') : '',
        lastArchivedTextLen: lastSeg ? lastSeg.text.length : 0,
        lastArchivedIdx: lastSeg ? segLen - 1 : -1,
        maxOrder,
        allNonActiveOrdered,
        usedIds,
      });
    }
  }

  return out;
}

export function visibleLiveTimelineItems(
  items: LinearTimelineItem[],
  expanded: boolean
): LinearTimelineItem[] {
  if (expanded || items.length <= 1) return items;
  const lastIdx = items.length - 1;
  let pairedThoughtIdx = -1;
  if (items[lastIdx].kind === 'tool_burst') {
    for (let i = lastIdx - 1; i >= 0; i -= 1) {
      if (items[i].kind === 'thought') {
        pairedThoughtIdx = i;
        break;
      }
      if (items[i].kind === 'prose') {
        break;
      }
    }
  }
  let allVisible = true;
  for (let i = 0; i < lastIdx; i += 1) {
    if (items[i].kind !== 'prose' && i !== pairedThoughtIdx) {
      allVisible = false;
      break;
    }
  }
  if (allVisible) return items;
  const out: LinearTimelineItem[] = [];
  for (let i = 0; i < lastIdx; i += 1) {
    if (items[i].kind === 'prose' || i === pairedThoughtIdx) out.push(items[i]);
  }
  out.push(items[lastIdx]);
  return out;
}
