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
  startedAt?: number;
  steps?: LiveTurnToolStep[];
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
  createdAt?: number;
  startedAt?: number;
  tools?: string[];
  toolCount?: number;
}

export interface TurnChunkPayload {
  botId?: string;
  turnId?: string;
  sessionId?: string;
  turn?: number;
  chunk?: string;
  startedAt?: number;
}

export type LiveTurnMap = Record<string, LiveTurnState>;

const MAX_LIVE_TEXT_CHARS = 20000;

function num(v: unknown, fallback = 0): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : fallback;
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function stepsFromStatus(live: LiveTurnFromStatus): LiveTurnToolStep[] {
  if (Array.isArray(live.steps)) {
    return live.steps
      .filter((s) => s && s.kind === 'tool')
      .map((s, i) => ({ seq: num(s.seq, i), kind: 'tool', tool: str(s.tool), createdAt: num(s.createdAt) }));
  }
  if (Array.isArray(live.tools)) {
    return live.tools.map((tool, i) => ({ seq: i, kind: 'tool', tool: str(tool), createdAt: num(live.startedAt) }));
  }
  return [];
}

function stateFromStatus(live: LiveTurnFromStatus): LiveTurnState {
  const steps = stepsFromStatus(live);
  return {
    turnId: live.turnId,
    sessionId: live.sessionId,
    turn: live.turn,
    text: str(live.text),
    steps,
    lastTool: str(live.lastTool) || (steps.length > 0 ? steps[steps.length - 1].tool : ''),
    toolCount: num(live.toolCount, steps.length),
    startedAt: num(live.startedAt),
  };
}

/** Merge BotStatus.liveTurn into the map; a missing liveTurn clears the entry. */
export function mergeLiveTurnFromStatus(
  map: LiveTurnMap,
  botId: string,
  live?: LiveTurnFromStatus | null
): LiveTurnMap {
  if (!live || !live.turnId) {
    if (!(botId in map)) return map;
    const next = { ...map };
    delete next[botId];
    return next;
  }
  const existing = map[botId];
  if (existing && existing.turnId === live.turnId) {
    const steps = Array.isArray(live.steps) || Array.isArray(live.tools) ? stepsFromStatus(live) : existing.steps;
    const text = typeof live.text === 'string' ? live.text : existing.text;
    if (
      steps === existing.steps &&
      text === existing.text &&
      live.toolCount === undefined &&
      live.lastTool === undefined
    ) {
      return map;
    }
    return {
      ...map,
      [botId]: {
        ...existing,
        sessionId: live.sessionId ?? existing.sessionId,
        turn: live.turn ?? existing.turn,
        steps,
        text,
        lastTool: str(live.lastTool) || existing.lastTool,
        toolCount: num(live.toolCount, steps.length),
      },
    };
  }
  return { ...map, [botId]: stateFromStatus(live) };
}

/** Append a tool_use SSE event; a different turnId starts a fresh turn. */
export function applyToolUseEvent(map: LiveTurnMap, botId: string, p: ToolUsePayload): LiveTurnMap {
  const tool = str(p.tool);
  const turnId = str(p.turnId);
  const existing = map[botId];
  const sameTurn = existing && (turnId === '' || turnId === existing.turnId);
  const seq = num(p.seq, sameTurn ? existing.steps.length : 0);
  const step: LiveTurnToolStep = {
    seq,
    kind: 'tool',
    tool,
    createdAt: num(p.createdAt, Date.now()),
  };
  if (sameTurn && existing) {
    if (existing.steps.some((s) => s.seq === seq && s.tool === tool)) return map;
    const steps = [...existing.steps, step];
    return {
      ...map,
      [botId]: {
        ...existing,
        lastTool: tool || existing.lastTool,
        toolCount: num(p.toolCount, steps.length),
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
      toolCount: num(p.toolCount, tool ? 1 : 0),
      startedAt: num(p.startedAt, num(p.createdAt, Date.now())),
    },
  };
}

/** Append a turn_chunk SSE event's text to the live turn. */
export function applyTurnChunkEvent(map: LiveTurnMap, botId: string, p: TurnChunkPayload): LiveTurnMap {
  const turnId = str(p.turnId);
  const chunk = str(p.chunk);
  if (!turnId || !chunk) return map;
  const existing = map[botId];
  if (existing && existing.turnId === turnId) {
    const text = (existing.text + chunk).slice(-MAX_LIVE_TEXT_CHARS);
    if (text === existing.text) return map;
    return { ...map, [botId]: { ...existing, text } };
  }
  return {
    ...map,
    [botId]: {
      turnId,
      sessionId: p.sessionId,
      turn: p.turn,
      text: chunk,
      steps: [],
      lastTool: '',
      toolCount: 0,
      startedAt: num(p.startedAt),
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
