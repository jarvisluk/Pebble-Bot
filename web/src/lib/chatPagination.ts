import type { ChatMessage, MessagePageResult } from '../types';
import { isSyntheticLocalMessage } from './hubSync.ts';

export const DEFAULT_PAGE_LIMIT = 50;
export const DEFAULT_AROUND_BEFORE = 40;
export const DEFAULT_AROUND_AFTER = 40;
export const DEFAULT_SCROLL_LOAD_THRESHOLD_PX = 160;

export interface BotPaginationState {
  hasMoreBefore: boolean;
  hasMoreAfter: boolean;
  oldestId: string;
  newestId: string;
  loadingBefore: boolean;
  loadingAfter: boolean;
  loadingAround: boolean;
  detached: boolean;
}

export const INITIAL_PAGINATION_STATE: Readonly<BotPaginationState> = Object.freeze({
  hasMoreBefore: false,
  hasMoreAfter: false,
  oldestId: '',
  newestId: '',
  loadingBefore: false,
  loadingAfter: false,
  loadingAround: false,
  detached: false,
});

export function firstDurableMessageId(messages: readonly ChatMessage[] | undefined): string {
  if (!messages || messages.length === 0) return '';
  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    if (m?.id && !isSyntheticLocalMessage(m)) return m.id;
  }
  return '';
}

export function lastDurableMessageId(messages: readonly ChatMessage[] | undefined): string {
  if (!messages || messages.length === 0) return '';
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (m?.id && !isSyntheticLocalMessage(m)) return m.id;
  }
  return '';
}

export function isMessageLoaded(messages: readonly ChatMessage[] | undefined, messageId: string): boolean {
  if (!messages || !messageId) return false;
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (m?.id === messageId && m.role !== 'context_rotation' && m.role !== 'internal') {
      return true;
    }
  }
  return false;
}

export function resolvePaginationFromLatest(
  messages: readonly ChatMessage[],
  meta: { hasMoreBefore?: boolean; hasMoreAfter?: boolean; oldestId?: string; newestId?: string } | undefined,
  supportsPagination: boolean,
): BotPaginationState {
  const oldestId = (meta?.oldestId || '').trim() || firstDurableMessageId(messages);
  const newestId = (meta?.newestId || '').trim() || lastDurableMessageId(messages);
  if (!supportsPagination) {
    return {
      hasMoreBefore: false,
      hasMoreAfter: false,
      oldestId,
      newestId,
      loadingBefore: false,
      loadingAfter: false,
      loadingAround: false,
      detached: false,
    };
  }
  return {
    hasMoreBefore: Boolean(meta?.hasMoreBefore),
    hasMoreAfter: Boolean(meta?.hasMoreAfter),
    oldestId,
    newestId,
    loadingBefore: false,
    loadingAfter: false,
    loadingAround: false,
    detached: Boolean(meta?.hasMoreAfter),
  };
}

export function resolvePaginationFromAround(
  page: Pick<MessagePageResult, 'messages' | 'hasMoreBefore' | 'hasMoreAfter' | 'oldestId' | 'newestId'>,
): BotPaginationState {
  const msgs = Array.isArray(page.messages) ? page.messages : [];
  const oldestId = (page.oldestId || '').trim() || firstDurableMessageId(msgs);
  const newestId = (page.newestId || '').trim() || lastDurableMessageId(msgs);
  const hasMoreAfter = Boolean(page.hasMoreAfter);
  return {
    hasMoreBefore: Boolean(page.hasMoreBefore),
    hasMoreAfter,
    oldestId,
    newestId,
    loadingBefore: false,
    loadingAfter: false,
    loadingAround: false,
    detached: hasMoreAfter,
  };
}

export function prependOlderMessages(
  current: readonly ChatMessage[],
  older: readonly ChatMessage[],
): { messages: ChatMessage[]; addedCount: number } {
  if (!older || older.length === 0) {
    return { messages: current as ChatMessage[], addedCount: 0 };
  }
  const existingIds = new Set<string>();
  for (let i = 0; i < current.length; i += 1) {
    const id = current[i]?.id;
    if (id) existingIds.add(id);
  }
  const prefix: ChatMessage[] = [];
  const seenOlder = new Set<string>();
  for (let i = 0; i < older.length; i += 1) {
    const m = older[i];
    if (!m) continue;
    if (m.id) {
      if (existingIds.has(m.id) || seenOlder.has(m.id)) continue;
      seenOlder.add(m.id);
    }
    prefix.push(m);
  }
  if (prefix.length === 0) {
    return { messages: current as ChatMessage[], addedCount: 0 };
  }
  return {
    messages: [...prefix, ...current],
    addedCount: prefix.length,
  };
}

export function appendNewerMessages(
  current: readonly ChatMessage[],
  newer: readonly ChatMessage[],
): { messages: ChatMessage[]; addedCount: number } {
  if (!newer || newer.length === 0) {
    return { messages: current as ChatMessage[], addedCount: 0 };
  }
  const existingIds = new Set<string>();
  for (let i = 0; i < current.length; i += 1) {
    const id = current[i]?.id;
    if (id) existingIds.add(id);
  }
  const suffix: ChatMessage[] = [];
  const seenNewer = new Set<string>();
  for (let i = 0; i < newer.length; i += 1) {
    const m = newer[i];
    if (!m) continue;
    if (m.id) {
      if (existingIds.has(m.id) || seenNewer.has(m.id)) continue;
      seenNewer.add(m.id);
    }
    suffix.push(m);
  }
  if (suffix.length === 0) {
    return { messages: current as ChatMessage[], addedCount: 0 };
  }
  return {
    messages: [...current, ...suffix],
    addedCount: suffix.length,
  };
}

export function computePrependScrollTop(
  prevScrollTop: number,
  prevScrollHeight: number,
  nextScrollHeight: number,
): number {
  const delta = nextScrollHeight - prevScrollHeight;
  if (!Number.isFinite(delta) || delta <= 0) {
    return Math.max(0, prevScrollTop);
  }
  return Math.max(0, prevScrollTop + delta);
}

export function shouldTriggerLoadOlder(
  scrollTop: number,
  hasMoreBefore: boolean,
  loadingBefore: boolean,
  loadingAround: boolean,
  thresholdPx: number = DEFAULT_SCROLL_LOAD_THRESHOLD_PX,
): boolean {
  if (!hasMoreBefore || loadingBefore || loadingAround) return false;
  return scrollTop <= thresholdPx;
}

export function shouldTriggerLoadNewer(
  scrollTop: number,
  clientHeight: number,
  scrollHeight: number,
  hasMoreAfter: boolean,
  loadingAfter: boolean,
  loadingAround: boolean,
  thresholdPx: number = DEFAULT_SCROLL_LOAD_THRESHOLD_PX,
): boolean {
  if (!hasMoreAfter || loadingAfter || loadingAround) return false;
  if (clientHeight <= 0 || scrollHeight <= 0) return false;
  const distFromBottom = scrollHeight - scrollTop - clientHeight;
  return distFromBottom <= thresholdPx;
}
