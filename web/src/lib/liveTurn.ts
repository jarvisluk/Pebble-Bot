export interface LiveTurnToolStep {
  seq: number;
  kind: 'tool';
  tool: string;
  createdAt: number;
}

export interface LiveTurnSegment {
  seq: number;
  kind: 'prose' | 'thought';
  text: string;
  createdAt: number;
}

export interface LiveTurnPlan {
  done: number;
  total: number;
  current?: string;
}

export interface LiveTurnState {
  turnId: string;
  sessionId?: string;
  turn?: number;
  text: string;
  steps: LiveTurnToolStep[];
  lastTool: string;
  toolCount: number;
  startedAt: number;
  segmentSeq: number;
  interimKind: '' | 'prose' | 'thought';
  interimText: string;
  segments: LiveTurnSegment[];
  plan?: LiveTurnPlan;
}

export interface LiveTurnFromStatus {
  turnId: string;
  sessionId?: string;
  turn?: number;
  startedAt?: number | string;
  steps?: Array<{
    seq?: number;
    kind?: string;
    tool?: string;
    createdAt?: number | string;
  }>;
  tools?: string[];
  toolCount?: number;
  lastTool?: string;
  text?: string;
  segmentSeq?: number;
  interimKind?: string;
  interimText?: string;
  segments?: Array<{
    seq?: number;
    kind?: string;
    text?: string;
    createdAt?: number | string;
  }>;
  plan?: {
    done?: number;
    total?: number;
    current?: string;
  };
}

export interface ToolUsePayload {
  botId?: string;
  tool?: string;
  turnId?: string;
  sessionId?: string;
  turn?: number;
  seq?: number;
  createdAt?: number | string;
  startedAt?: number | string;
  tools?: string[];
  toolCount?: number;
  segmentSeq?: number;
  interimKind?: string;
  interimText?: string;
  segments?: LiveTurnFromStatus['segments'];
  plan?: LiveTurnFromStatus['plan'];
}

export interface TurnChunkPayload {
  botId?: string;
  turnId?: string;
  sessionId?: string;
  turn?: number;
  chunk?: string;
  startedAt?: number | string;
  segmentSeq?: number;
  interimKind?: string;
  interimText?: string;
  segments?: LiveTurnFromStatus['segments'];
}

export interface TurnPlanPayload {
  botId?: string;
  turnId?: string;
  sessionId?: string;
  turn?: number;
  startedAt?: number | string;
  plan?: LiveTurnFromStatus['plan'];
}

export type LiveTurnMap = Record<string, LiveTurnState>;

const MAX_LIVE_TEXT_CHARS = 65536;
const MAX_LIVE_STEPS = 200;
const MAX_LIVE_SEGMENTS = 40;

function num(v: unknown, fallback = 0): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : fallback;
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

function trimText(text: string): string {
  return text.length > MAX_LIVE_TEXT_CHARS ? text.slice(-MAX_LIVE_TEXT_CHARS) : text;
}

function trimSteps(steps: LiveTurnToolStep[]): LiveTurnToolStep[] {
  return steps.length > MAX_LIVE_STEPS ? steps.slice(-MAX_LIVE_STEPS) : steps;
}

function parseSegments(
  raw: LiveTurnFromStatus['segments'],
  fallbackTs: number
): LiveTurnSegment[] {
  if (!Array.isArray(raw)) return [];
  const out: LiveTurnSegment[] = [];
  for (let i = 0; i < raw.length; i += 1) {
    const item = raw[i];
    if (!item) continue;
    const text = str(item.text).trim();
    if (!text) continue;
    out.push({
      seq: num(item.seq, i + 1),
      kind: item.kind === 'thought' ? 'thought' : 'prose',
      text,
      createdAt: toEpochMs(item.createdAt, fallbackTs),
    });
  }
  return out.length > MAX_LIVE_SEGMENTS ? out.slice(-MAX_LIVE_SEGMENTS) : out;
}

function mergeSegmentsMonotonic(
  existing: LiveTurnSegment[],
  incoming: LiveTurnSegment[]
): LiveTurnSegment[] {
  if (incoming.length === 0) return existing;
  if (existing.length === 0) return incoming;
  const bySeq = new Map<number, LiveTurnSegment>();
  for (const seg of existing) bySeq.set(seg.seq, seg);
  let changed = false;
  for (const seg of incoming) {
    const prev = bySeq.get(seg.seq);
    if (!prev || prev.text !== seg.text || prev.kind !== seg.kind) {
      bySeq.set(seg.seq, seg);
      changed = true;
    }
  }
  if (!changed) return existing;
  const merged = Array.from(bySeq.values()).sort((a, b) => a.seq - b.seq);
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

function mergeInterimFields(
  existing: LiveTurnState,
  incoming: {
    segmentSeq?: number;
    interimKind?: string;
    interimText?: string;
    segments?: LiveTurnFromStatus['segments'];
    plan?: LiveTurnFromStatus['plan'];
  },
  fallbackTs: number,
  deltaChunk = ''
): {
  segmentSeq: number;
  interimKind: '' | 'prose' | 'thought';
  interimText: string;
  segments: LiveTurnSegment[];
  plan?: LiveTurnPlan;
} {
  const inSegSeq = num(incoming.segmentSeq, 0);
  const inKind = normalizeInterimKind(incoming.interimKind);
  const inText = str(incoming.interimText);

  let segmentSeq = existing.segmentSeq;
  let interimKind = existing.interimKind;
  let interimText = existing.interimText;

  if (inSegSeq > existing.segmentSeq) {
    segmentSeq = inSegSeq;
    interimKind = inKind || interimKind;
    interimText = inText || (interimKind === 'prose' && deltaChunk ? trimText(deltaChunk.trimStart()) : '');
  } else if (inSegSeq === existing.segmentSeq && inSegSeq > 0) {
    if (inKind && !interimKind) interimKind = inKind;
    if (inText.length >= existing.interimText.length && inText !== existing.interimText) {
      interimText = inText;
    } else if (inKind === 'thought' && inText && inText !== existing.interimText) {
      interimText = inText;
    } else if (interimKind === 'prose' && !inText && deltaChunk) {
      interimText = trimText(existing.interimText + deltaChunk);
    }
  } else if (existing.segmentSeq === 0 && (inText || deltaChunk)) {
    segmentSeq = inSegSeq || 1;
    interimKind = inKind || 'prose';
    interimText = inText || trimText(deltaChunk.trimStart());
  }

  const incomingSegments = parseSegments(incoming.segments, fallbackTs);
  const segments = mergeSegmentsMonotonic(existing.segments, incomingSegments);
  const incomingPlan = parsePlan(incoming.plan);
  const plan = incomingPlan ?? existing.plan;

  return { segmentSeq, interimKind, interimText, segments, plan };
}

function stepsFromStatus(live: LiveTurnFromStatus, fallbackTs: number): LiveTurnToolStep[] {
  if (Array.isArray(live.steps)) {
    return trimSteps(
      live.steps
        .filter((s) => s && (!s.kind || s.kind === 'tool') && str(s.tool))
        .map((s, i) => ({
          seq: num(s.seq, i + 1),
          kind: 'tool' as const,
          tool: str(s.tool),
          createdAt: toEpochMs(s.createdAt, fallbackTs),
        }))
    );
  }
  if (Array.isArray(live.tools)) {
    return trimSteps(
      live.tools
        .map((tool) => str(tool))
        .filter(Boolean)
        .map((tool, i) => ({
          seq: i + 1,
          kind: 'tool' as const,
          tool,
          createdAt: fallbackTs,
        }))
    );
  }
  return [];
}

function mergeStepsMonotonic(
  existing: LiveTurnToolStep[],
  incoming: LiveTurnToolStep[]
): LiveTurnToolStep[] {
  if (incoming.length === 0) return existing;
  if (existing.length === 0) return trimSteps(incoming);
  const bySeq = new Map<number, LiveTurnToolStep>();
  for (const s of existing) {
    bySeq.set(s.seq, s);
  }
  let changed = false;
  for (const s of incoming) {
    const prev = bySeq.get(s.seq);
    if (!prev || prev.tool !== s.tool) {
      bySeq.set(s.seq, s);
      changed = true;
    }
  }
  if (!changed) return existing;
  const merged = Array.from(bySeq.values()).sort((a, b) => a.seq - b.seq);
  return trimSteps(merged);
}

function stateFromStatus(live: LiveTurnFromStatus, nowMs = Date.now()): LiveTurnState {
  const startedAt = toEpochMs(live.startedAt, nowMs);
  const steps = stepsFromStatus(live, startedAt);
  const text = trimText(str(live.text));
  const interimText = str(live.interimText) || text.trim();
  const interimKind = normalizeInterimKind(live.interimKind) || (interimText ? 'prose' : '');
  const segmentSeq = num(live.segmentSeq, interimText ? 1 : 0);
  return {
    turnId: live.turnId,
    sessionId: live.sessionId,
    turn: live.turn,
    text,
    steps,
    lastTool: str(live.lastTool) || (steps.length > 0 ? steps[steps.length - 1].tool : ''),
    toolCount: Math.max(num(live.toolCount, 0), steps.length),
    startedAt,
    segmentSeq,
    interimKind,
    interimText,
    segments: parseSegments(live.segments, startedAt),
    plan: parsePlan(live.plan),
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
  if (existing && (existing.turnId === live.turnId || existing.turnId === '')) {
    const startedAt = existing.startedAt > 0 ? existing.startedAt : toEpochMs(live.startedAt, nowMs);
    const incomingSteps =
      Array.isArray(live.steps) || Array.isArray(live.tools)
        ? stepsFromStatus(live, startedAt)
        : [];
    const steps = mergeStepsMonotonic(existing.steps, incomingSteps);
    const incomingText = typeof live.text === 'string' ? trimText(live.text) : '';
    const text = incomingText.length > existing.text.length ? incomingText : existing.text;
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
    const interim = mergeInterimFields(existing, live, startedAt);
    if (
      existing.turnId === live.turnId &&
      steps === existing.steps &&
      text === existing.text &&
      toolCount === existing.toolCount &&
      lastTool === existing.lastTool &&
      startedAt === existing.startedAt &&
      sessionId === existing.sessionId &&
      turn === existing.turn &&
      interim.segmentSeq === existing.segmentSeq &&
      interim.interimKind === existing.interimKind &&
      interim.interimText === existing.interimText &&
      interim.segments === existing.segments &&
      plansEqual(interim.plan, existing.plan)
    ) {
      return map;
    }
    return {
      ...map,
      [botId]: {
        ...existing,
        turnId: live.turnId,
        sessionId,
        turn,
        steps,
        text,
        lastTool,
        toolCount,
        startedAt,
        ...interim,
      },
    };
  }
  return { ...map, [botId]: stateFromStatus(live, nowMs) };
}

export function hydrateLiveTurnsFromBots(
  map: LiveTurnMap,
  bots: Array<{ id: string; busy?: boolean; compacting?: boolean; liveTurn?: LiveTurnFromStatus | null }>,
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
  const sameTurn = Boolean(
    existing && (turnId === '' || existing.turnId === '' || turnId === existing.turnId)
  );
  const hasExplicitSeq = typeof p.seq === 'number' && Number.isFinite(p.seq) && p.seq > 0;
  const seq = hasExplicitSeq
    ? (p.seq as number)
    : sameTurn && existing
      ? (existing.steps.length > 0 ? existing.steps[existing.steps.length - 1].seq : 0) + 1
      : 1;
  const createdAt = toEpochMs(p.createdAt, nowMs);
  const step: LiveTurnToolStep = {
    seq,
    kind: 'tool',
    tool,
    createdAt,
  };
  if (sameTurn && existing) {
    const startedAt =
      existing.startedAt > 0 ? existing.startedAt : toEpochMs(p.startedAt, createdAt);
    const interim = mergeInterimFields(existing, p, startedAt);
    const dupStep = Boolean(tool && existing.steps.some((s) => s.seq === seq && s.tool === tool));
    if (
      dupStep &&
      (!turnId || existing.turnId === turnId) &&
      interim.segmentSeq === existing.segmentSeq &&
      interim.interimKind === existing.interimKind &&
      interim.interimText === existing.interimText &&
      interim.segments === existing.segments &&
      plansEqual(interim.plan, existing.plan)
    ) {
      return map;
    }
    const steps = tool && !dupStep ? mergeStepsMonotonic(existing.steps, [step]) : existing.steps;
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
        steps,
        ...interim,
      },
    };
  }
  const startedAt = toEpochMs(p.startedAt, createdAt);
  const interimText = str(p.interimText);
  return {
    ...map,
    [botId]: {
      turnId: turnId || '',
      sessionId: p.sessionId,
      turn: p.turn,
      text: '',
      steps: tool ? [step] : [],
      lastTool: tool,
      toolCount: Math.max(num(p.toolCount, 0), tool ? 1 : 0),
      startedAt,
      segmentSeq: num(p.segmentSeq, interimText ? 1 : 0),
      interimKind: normalizeInterimKind(p.interimKind) || (interimText ? 'prose' : ''),
      interimText,
      segments: parseSegments(p.segments, startedAt),
      plan: parsePlan(p.plan),
    },
  };
}

/** Append a turn_chunk SSE event's text or thought interim update to the live turn. */
export function applyTurnChunkEvent(
  map: LiveTurnMap,
  botId: string,
  p: TurnChunkPayload,
  nowMs = Date.now()
): LiveTurnMap {
  const turnId = str(p.turnId);
  const chunk = str(p.chunk);
  const hasInterim = Boolean(str(p.interimText) || num(p.segmentSeq, 0) > 0);
  if (!turnId || (!chunk && !hasInterim)) return map;
  const existing = map[botId];
  if (existing && (existing.turnId === turnId || existing.turnId === '')) {
    const text = chunk ? trimText(existing.text + chunk) : existing.text;
    const startedAt = existing.startedAt > 0 ? existing.startedAt : toEpochMs(p.startedAt, nowMs);
    const fallbackInterim = !hasInterim && chunk ? { interimText: text.trim(), interimKind: 'prose' } : p;
    const interim = mergeInterimFields(existing, fallbackInterim, startedAt, chunk);
    if (
      text === existing.text &&
      existing.turnId === turnId &&
      startedAt === existing.startedAt &&
      interim.segmentSeq === existing.segmentSeq &&
      interim.interimKind === existing.interimKind &&
      interim.interimText === existing.interimText &&
      interim.segments === existing.segments
    ) {
      return map;
    }
    return {
      ...map,
      [botId]: {
        ...existing,
        turnId,
        sessionId: p.sessionId ?? existing.sessionId,
        turn: p.turn ?? existing.turn,
        startedAt,
        text,
        ...interim,
      },
    };
  }
  const startedAt = toEpochMs(p.startedAt, nowMs);
  const text = trimText(chunk);
  const interimText = str(p.interimText) || text.trim();
  const interimKind = normalizeInterimKind(p.interimKind) || (interimText ? 'prose' : '');
  return {
    ...map,
    [botId]: {
      turnId,
      sessionId: p.sessionId,
      turn: p.turn,
      text,
      steps: [],
      lastTool: '',
      toolCount: 0,
      startedAt,
      segmentSeq: num(p.segmentSeq, interimText ? 1 : 0),
      interimKind,
      interimText,
      segments: parseSegments(p.segments, startedAt),
      plan: undefined,
    },
  };
}

/** Update plan progress from a turn_plan SSE event. */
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
  if (existing && (existing.turnId === turnId || existing.turnId === '')) {
    if (existing.turnId === turnId && plansEqual(existing.plan, plan)) {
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
      segmentSeq: 0,
      interimKind: '',
      interimText: '',
      segments: [],
      plan,
    },
  };
}

export function clearLiveTurn(map: LiveTurnMap, botId: string): LiveTurnMap {
  if (!(botId in map)) return map;
  const next = { ...map };
  delete next[botId];
  return next;
}
