// Pure live-turn state for chat live progress. Kept free of React so the
// merge logic is unit-testable; the SSE hook owns the map state.

export interface LiveTurnToolStep {
  seq: number;
  kind: 'tool';
  tool: string;
  createdAt: number;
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
}

export interface TurnChunkPayload {
  botId?: string;
  turnId?: string;
  sessionId?: string;
  turn?: number;
  chunk?: string;
  startedAt?: number | string;
}

export type LiveTurnMap = Record<string, LiveTurnState>;

const MAX_LIVE_TEXT_CHARS = 65536;
const MAX_LIVE_STEPS = 200;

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

function trimText(text: string): string {
  return text.length > MAX_LIVE_TEXT_CHARS ? text.slice(-MAX_LIVE_TEXT_CHARS) : text;
}

function trimSteps(steps: LiveTurnToolStep[]): LiveTurnToolStep[] {
  return steps.length > MAX_LIVE_STEPS ? steps.slice(-MAX_LIVE_STEPS) : steps;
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
  return {
    turnId: live.turnId,
    sessionId: live.sessionId,
    turn: live.turn,
    text: trimText(str(live.text)),
    steps,
    lastTool: str(live.lastTool) || (steps.length > 0 ? steps[steps.length - 1].tool : ''),
    toolCount: Math.max(num(live.toolCount, 0), steps.length),
    startedAt,
  };
}

/** Merge BotStatus.liveTurn into the map monotonically; missing liveTurn clears the entry. */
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
    if (
      existing.turnId === live.turnId &&
      steps === existing.steps &&
      text === existing.text &&
      toolCount === existing.toolCount &&
      lastTool === existing.lastTool &&
      startedAt === existing.startedAt &&
      sessionId === existing.sessionId &&
      turn === existing.turn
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
      },
    };
  }
  return { ...map, [botId]: stateFromStatus(live, nowMs) };
}

/** Hydrate liveTurnMap from a full /api/bots snapshot without regressing live SSE state. */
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

/** Append a tool_use SSE event; a different turnId starts a fresh turn. */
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
    if (tool && existing.steps.some((s) => s.seq === seq && s.tool === tool)) {
      if (turnId && !existing.turnId) {
        return { ...map, [botId]: { ...existing, turnId } };
      }
      return map;
    }
    const steps = tool ? mergeStepsMonotonic(existing.steps, [step]) : existing.steps;
    const toolCount = Math.max(existing.toolCount, num(p.toolCount, 0), steps.length);
    const startedAt =
      existing.startedAt > 0 ? existing.startedAt : toEpochMs(p.startedAt, createdAt);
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
      },
    };
  }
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
      startedAt: toEpochMs(p.startedAt, createdAt),
    },
  };
}

/** Append a turn_chunk SSE event's text to the live turn. */
export function applyTurnChunkEvent(
  map: LiveTurnMap,
  botId: string,
  p: TurnChunkPayload,
  nowMs = Date.now()
): LiveTurnMap {
  const turnId = str(p.turnId);
  const chunk = str(p.chunk);
  if (!turnId || !chunk) return map;
  const existing = map[botId];
  if (existing && (existing.turnId === turnId || existing.turnId === '')) {
    const text = trimText(existing.text + chunk);
    const startedAt = existing.startedAt > 0 ? existing.startedAt : toEpochMs(p.startedAt, nowMs);
    if (text === existing.text && existing.turnId === turnId && startedAt === existing.startedAt) {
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
      },
    };
  }
  return {
    ...map,
    [botId]: {
      turnId,
      sessionId: p.sessionId,
      turn: p.turn,
      text: trimText(chunk),
      steps: [],
      lastTool: '',
      toolCount: 0,
      startedAt: toEpochMs(p.startedAt, nowMs),
    },
  };
}

/** Clear the live turn for a bot (agent_reply finalized, bot idle). */
export function clearLiveTurn(map: LiveTurnMap, botId: string): LiveTurnMap {
  if (!(botId in map)) return map;
  const next = { ...map };
  delete next[botId];
  return next;
}
