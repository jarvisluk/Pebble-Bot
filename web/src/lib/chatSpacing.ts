import type { BotTask, ChatCard, ChatMessage, Ripple } from '../types';
import type { TimelineEntry } from './chatTimeline.ts';
import { isRippleActive, isSubBotBlocked, isTaskPendingSummary, isTaskStalled, isTaskTerminal } from './tasks.ts';

export type ChatGapTier = 'tight' | 'normal' | 'turn';
export type ChatVisualTier = 'L1' | 'L2' | 'L3' | 'L4' | 'sys';
export type ChatStreamKind =
  | 'user'
  | 'assistant'
  | 'collab'
  | 'bg_activity'
  | 'agent_reply'
  | 'subtask_done'
  | 'subtask_live'
  | 'ripple_done'
  | 'ripple_live'
  | 'stage_jump'
  | 'card_terminal'
  | 'card_active'
  | 'blocking'
  | 'live_turn'
  | 'sys';

export interface ChatStreamItemMeta {
  side: 'me' | 'bot' | 'sys';
  tier: ChatVisualTier;
  kind: ChatStreamKind;
  turn?: number;
  sessionId?: string;
  isRoutine?: boolean;
}

export const CHAT_GAP_TIGHT_PX = 6;
export const CHAT_GAP_NORMAL_PX = 12;
export const CHAT_GAP_TURN_PX = 22;

export function extraGapPxForTier(tier: ChatGapTier): number {
  if (tier === 'turn') return CHAT_GAP_TURN_PX - CHAT_GAP_TIGHT_PX;
  if (tier === 'normal') return CHAT_GAP_NORMAL_PX - CHAT_GAP_TIGHT_PX;
  return 0;
}

const TAKEOVER_TERMINAL_OUTCOMES = new Set(['resolved', 'revoked', 'superseded', 'cancelled']);

export function isActionCardTerminalTier(card: ChatCard): boolean {
  if (card.kind === 'secret_receipt') {
    return true;
  }
  const hasItems =
    Boolean(card.items && card.items.length > 0) ||
    Boolean(
      card.code === 'dream_global_rule' &&
      card.status !== 'confirmed' &&
      card.status !== 'dismissed' &&
      card.options &&
      card.options.length > 0,
    );
  if (hasItems) return false;
  if (card.status === 'confirmed' || card.status === 'dismissed') return true;
  if (card.code === 'takeover_progress') {
    const outcome = (card.resolvedActionId || '').trim() || (card.status || '').trim();
    return TAKEOVER_TERMINAL_OUTCOMES.has(outcome);
  }
  return false;
}

export function isSubtaskDemotedToL1(task?: BotTask, stageSubtitle?: string): boolean {
  const status = task?.status || stageSubtitle || 'completed';
  const stalled = isTaskStalled(task);
  const pendingSummary = isTaskPendingSummary(task);
  const blocked = isSubBotBlocked(status, task?.stalledAt);
  return isTaskTerminal(status) && !blocked && !stalled && !pendingSummary;
}

export function isRippleDemotedToL1(ripple?: Ripple): boolean {
  const status = ripple?.status || 'active';
  return !isRippleActive(status);
}

export function classifyChatMessageMeta(
  m: ChatMessage,
  stageTask?: BotTask,
  stageRipple?: Ripple,
): ChatStreamItemMeta {
  if (m.role === 'user') {
    return {
      side: 'me',
      tier: 'L2',
      kind: 'user',
      turn: m.turn,
      sessionId: m.sessionId,
    };
  }
  if (m.role === 'assistant') {
    return {
      side: 'bot',
      tier: 'L2',
      kind: 'assistant',
      turn: m.turn,
      sessionId: m.sessionId,
      isRoutine: Boolean(m.from && m.from.startsWith('routine:')),
    };
  }
  if (m.role === 'agent_reply') {
    return {
      side: 'bot',
      tier: 'L1',
      kind: 'agent_reply',
      turn: m.turn,
      sessionId: m.sessionId,
    };
  }
  if (m.role === 'stage' && m.stage) {
    if (m.stage.kind === 'ripple' && m.stage.rippleId) {
      const done = isRippleDemotedToL1(stageRipple);
      return {
        side: 'bot',
        tier: done ? 'L1' : 'L3',
        kind: done ? 'ripple_done' : 'ripple_live',
        turn: m.turn,
        sessionId: m.sessionId,
      };
    }
    if (m.stage.kind === 'task' && m.stage.taskId) {
      const done = isSubtaskDemotedToL1(stageTask, m.stage.subtitle);
      return {
        side: 'bot',
        tier: done ? 'L1' : 'L3',
        kind: done ? 'subtask_done' : 'subtask_live',
        turn: m.turn,
        sessionId: m.sessionId,
      };
    }
    return {
      side: 'bot',
      tier: 'L3',
      kind: 'stage_jump',
      turn: m.turn,
      sessionId: m.sessionId,
    };
  }
  if ((m.role === 'card' || m.role === 'bot_out' || m.role === 'bot_in') && m.card) {
    const done = isActionCardTerminalTier(m.card);
    return {
      side: 'bot',
      tier: done ? 'L1' : 'L4',
      kind: done ? 'card_terminal' : 'card_active',
      turn: m.turn,
      sessionId: m.sessionId,
    };
  }
  return {
    side: 'sys',
    tier: 'sys',
    kind: 'sys',
    turn: m.turn,
    sessionId: m.sessionId,
  };
}

export function classifyTimelineEntryMeta(
  entry: TimelineEntry,
  taskById?: ReadonlyMap<string, BotTask>,
  rippleById?: ReadonlyMap<string, Ripple>,
): ChatStreamItemMeta {
  if (entry.kind === 'collab') {
    const first = entry.items[0];
    return {
      side: 'bot',
      tier: 'L1',
      kind: 'collab',
      turn: first?.turn,
      sessionId: first?.sessionId,
    };
  }
  const m = entry.msg;
  const stageTask = m.stage?.taskId ? taskById?.get(m.stage.taskId) : undefined;
  const stageRipple = m.stage?.rippleId ? rippleById?.get(m.stage.rippleId) : undefined;
  return classifyChatMessageMeta(m, stageTask, stageRipple);
}

export function classifyOverlayMeta(kind: 'task' | 'approval' | 'question' | 'secret', task?: BotTask): ChatStreamItemMeta {
  if (kind === 'task') {
    const done = isSubtaskDemotedToL1(task);
    return {
      side: 'bot',
      tier: done ? 'L1' : 'L3',
      kind: done ? 'subtask_done' : 'subtask_live',
    };
  }
  return {
    side: 'bot',
    tier: 'L4',
    kind: 'blocking',
  };
}

export function classifyBgActivityMeta(turn?: number, sessionId?: string): ChatStreamItemMeta {
  return {
    side: 'bot',
    tier: 'L1',
    kind: 'bg_activity',
    turn,
    sessionId,
  };
}

export const LIVE_TURN_ITEM_META: ChatStreamItemMeta = {
  side: 'bot',
  tier: 'L3',
  kind: 'live_turn',
};

function isDifferentTurn(prev: ChatStreamItemMeta, curr: ChatStreamItemMeta): boolean {
  if (prev.sessionId && curr.sessionId && prev.sessionId !== curr.sessionId) {
    return true;
  }
  const prevTurn = prev.turn ?? 0;
  const currTurn = curr.turn ?? 0;
  return prevTurn > 0 && currTurn > 0 && prevTurn !== currTurn;
}

export function resolveChatGapTier(
  prev: ChatStreamItemMeta | null,
  curr: ChatStreamItemMeta,
  hasStampBefore = false,
): ChatGapTier {
  if (!prev || hasStampBefore) {
    return 'tight';
  }
  if (prev.side === 'sys' || curr.side === 'sys') {
    return 'normal';
  }
  // Speaker switch (user <-> bot): 22px turn rhythm
  if (prev.side !== curr.side) {
    return 'turn';
  }
  // Consecutive user bubbles: 6px tight
  if (prev.side === 'me' && curr.side === 'me') {
    return 'tight';
  }
  // Bot-side new independent event paragraph: 22px turn rhythm
  if (prev.kind === 'assistant') {
    if (curr.kind === 'collab' || curr.kind === 'agent_reply' || curr.isRoutine) {
      return 'turn';
    }
    if (curr.kind === 'assistant') {
      return isDifferentTurn(prev, curr) ? 'turn' : 'tight';
    }
    if (curr.tier === 'L1' && isDifferentTurn(prev, curr)) {
      return 'turn';
    }
  }
  // Same-group attached items on bot side: 6px tight
  if (prev.tier === 'L1' && curr.tier === 'L1') {
    return 'tight';
  }
  if ((prev.kind === 'collab' || prev.kind === 'agent_reply') && curr.tier === 'L3') {
    return 'tight';
  }
  if (prev.tier === 'L3' && curr.tier === 'L3') {
    return 'tight';
  }
  if (prev.tier === 'L1' && curr.kind === 'live_turn') {
    return 'tight';
  }
  // Different-nature blocks on the same side (e.g., L1/L3/L4 <-> L2): 12px normal
  return 'normal';
}
