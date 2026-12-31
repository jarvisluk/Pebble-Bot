import assert from 'node:assert/strict';
import fs from 'node:fs';
import test from 'node:test';
import {
  applyIncomingMessageToReadState,
  captureUnreadDividerSnapshot,
  computeWebPresenceState,
  findLatestDurableReadTarget,
  getOrCreateWebClientId,
  getOrCreateWebDeviceId,
  hasUnreadIndicator,
  isMessageCoveredByReadCursor,
  isUnreadCountingRole,
  readStateFromBotStatus,
  readStateFromPayload,
  resolveUnreadDividerMessageId,
  shouldReportReadCursor,
} from './chatReadSync.ts';

function createMemoryStorage(initial = {}) {
  const map = new Map(Object.entries(initial));
  return {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => { map.set(k, String(v)); },
  };
}

const msg = (id, role = 'assistant', createdAt = '2026-12-30T10:00:00.000000Z', extra = {}) => ({
  id,
  botId: 'alpha',
  role,
  text: id,
  createdAt,
  ...extra,
});

test('readStateFromBotStatus and readStateFromPayload normalize unread fields', () => {
  const st = readStateFromBotStatus({
    unreadCount: 3,
    lastReadAt: '2026-12-30T10:00:00Z',
    lastReadMsgId: 'm10',
    firstUnreadMsgId: 'm11',
    manualUnread: false,
  });
  assert.deepEqual(st, {
    unreadCount: 3,
    lastReadAt: '2026-12-30T10:00:00Z',
    lastReadMsgId: 'm10',
    firstUnreadMsgId: 'm11',
    manualUnread: false,
  });
  assert.equal(hasUnreadIndicator(st), true);

  const manualOnly = readStateFromPayload({
    botId: 'alpha',
    unreadCount: 0,
    manualUnread: true,
  });
  assert.equal(hasUnreadIndicator(manualOnly), true);

  const cleared = readStateFromPayload({
    botId: 'alpha',
    unreadCount: 0,
    manualUnread: false,
  });
  assert.equal(hasUnreadIndicator(cleared), false);
});

test('isUnreadCountingRole matches backend SQL unread role filter', () => {
  for (const r of ['assistant', 'stage', 'card', 'bot_in', 'bot_out']) {
    assert.equal(isUnreadCountingRole(r), true, `expected ${r} to count`);
  }
  for (const r of ['user', 'system', 'context_rotation', 'agent_reply', 'internal', '']) {
    assert.equal(isUnreadCountingRole(r), false, `expected ${r} not to count`);
  }
});

test('resolveUnreadDividerMessageId prefers explicit firstUnreadMsgId, then falls back to lastReadMsgId or lastReadAt', () => {
  const msgs = [
    msg('m1', 'user', '2026-12-30T10:00:01Z'),
    msg('m2', 'assistant', '2026-12-30T10:00:02Z'),
    msg('m3', 'user', '2026-12-30T10:00:03Z'),
    msg('m4', 'assistant', '2026-12-30T10:00:04Z'),
    msg('m5', 'assistant', '2026-12-30T10:00:05Z'),
  ];

  // Explicit firstUnreadMsgId
  const snap1 = captureUnreadDividerSnapshot('alpha', {
    unreadCount: 2,
    lastReadAt: '2026-12-30T10:00:02Z',
    lastReadMsgId: 'm2',
    firstUnreadMsgId: 'm4',
    manualUnread: false,
  });
  assert.equal(resolveUnreadDividerMessageId(msgs, snap1), 'm4');

  // Fallback to first unread-counting message after lastReadMsgId (skips user m3)
  const snap2 = captureUnreadDividerSnapshot('alpha', {
    unreadCount: 2,
    lastReadAt: '2026-12-30T10:00:02Z',
    lastReadMsgId: 'm2',
    firstUnreadMsgId: '',
    manualUnread: false,
  });
  assert.equal(resolveUnreadDividerMessageId(msgs, snap2), 'm4');

  // Fallback to lastReadAt when lastReadMsgId is outside loaded window
  const snap3 = captureUnreadDividerSnapshot('alpha', {
    unreadCount: 2,
    lastReadAt: '2026-12-30T10:00:03Z',
    lastReadMsgId: 'm_old',
    firstUnreadMsgId: '',
    manualUnread: false,
  });
  assert.equal(resolveUnreadDividerMessageId(msgs, snap3), 'm4');

  // No unread -> null snapshot
  assert.equal(captureUnreadDividerSnapshot('alpha', {
    unreadCount: 0,
    lastReadAt: '2026-12-30T10:00:05Z',
    lastReadMsgId: 'm5',
    firstUnreadMsgId: '',
    manualUnread: true,
  }), null);
});

test('findLatestDurableReadTarget skips synthetic and internal messages', () => {
  const msgs = [
    msg('m1', 'assistant', '2026-12-30T10:00:01Z'),
    msg('m2', 'internal', '2026-12-30T10:00:02Z'),
    msg('local_1', 'user', '2026-12-30T10:00:03Z', { sendStatus: 'sending' }),
  ];
  assert.deepEqual(findLatestDurableReadTarget(msgs), {
    lastReadMsgId: 'm1',
    lastReadAt: '2026-12-30T10:00:01Z',
  });
});

test('shouldReportReadCursor avoids redundant PUTs while allowing unread clears and forward advances', () => {
  const t1 = { lastReadMsgId: 'm10', lastReadAt: '2026-12-30T10:00:10Z' };
  const t2 = { lastReadMsgId: 'm11', lastReadAt: '2026-12-30T10:00:11Z' };
  const tOld = { lastReadMsgId: 'm05', lastReadAt: '2026-12-30T10:00:05Z' };

  assert.equal(shouldReportReadCursor(undefined, t1, false), true);
  assert.equal(shouldReportReadCursor(t1, t1, false), false);
  assert.equal(shouldReportReadCursor(t1, t1, true), true); // manualUnread or unreadCount > 0 still clears
  assert.equal(shouldReportReadCursor(t1, t2, false), true);
  assert.equal(shouldReportReadCursor(t2, tOld, false), false); // never regress
});

test('getOrCreateWebClientId and getOrCreateWebDeviceId persist stable IDs per storage', () => {
  const sess = createMemoryStorage();
  const local = createMemoryStorage();
  const c1 = getOrCreateWebClientId(sess);
  const c2 = getOrCreateWebClientId(sess);
  assert.ok(c1.startsWith('web_'));
  assert.equal(c1, c2);

  const d1 = getOrCreateWebDeviceId(local);
  const d2 = getOrCreateWebDeviceId(local);
  assert.ok(d1.startsWith('webdev_'));
  assert.equal(d1, d2);
});

test('computeWebPresenceState reflects focus, visibility, view, and stage chat state', () => {
  const base = {
    visibilityState: 'visible',
    windowFocused: true,
    view: 'chat',
    loginOpen: false,
    unboxOpen: false,
    botInfoOpen: false,
    standaloneDeskOpen: false,
    deskOpen: false,
    deskChatOpen: false,
    activeBotId: 'alpha',
  };
  assert.deepEqual(computeWebPresenceState(base), { focused: true, activeBotId: 'alpha' });
  assert.deepEqual(computeWebPresenceState({ ...base, visibilityState: 'hidden' }), { focused: false, activeBotId: '' });
  assert.deepEqual(computeWebPresenceState({ ...base, windowFocused: false }), { focused: false, activeBotId: '' });
  assert.deepEqual(computeWebPresenceState({ ...base, view: 'settings' }), { focused: false, activeBotId: '' });
  assert.deepEqual(computeWebPresenceState({ ...base, loginOpen: true }), { focused: false, activeBotId: '' });
  assert.deepEqual(computeWebPresenceState({ ...base, botInfoOpen: true }), { focused: false, activeBotId: '' });
  assert.deepEqual(computeWebPresenceState({ ...base, standaloneDeskOpen: true }), { focused: false, activeBotId: '' });
  assert.deepEqual(computeWebPresenceState({ ...base, deskOpen: true, deskChatOpen: false }), { focused: false, activeBotId: '' });
  assert.deepEqual(computeWebPresenceState({ ...base, deskOpen: true, deskChatOpen: true }), { focused: true, activeBotId: 'alpha' });
  assert.deepEqual(computeWebPresenceState({ ...base, activeBotId: null }), { focused: false, activeBotId: '' });
});

test('App.tsx rolls back optimistic lastReportedReadRef when markBotRead fails transiently', () => {
  const src = fs.readFileSync(new URL('../App.tsx', import.meta.url), 'utf8');
  assert.match(src, /const prevReported = lastReportedReadRef\.current\[botId\];/);
  assert.match(src, /if \(normalizedTarget && lastReportedReadRef\.current\[botId\] === normalizedTarget\)/);
  assert.match(src, /if \(prevReported\) lastReportedReadRef\.current\[botId\] = prevReported;\s*else delete lastReportedReadRef\.current\[botId\];/);
});

test('isMessageCoveredByReadCursor prevents ghost unread when bot_read arrives before SSE message', () => {
  const readState = readStateFromPayload({
    botId: 'alpha',
    lastReadAt: '2026-12-30T10:00:05.000000000Z',
    lastReadMsgId: 'm05',
    unreadCount: 0,
    manualUnread: false,
  });

  // Older timestamp, equal timestamp with id <= lastReadMsgId, and non-padded UTC format are all covered.
  assert.equal(isMessageCoveredByReadCursor(msg('m04', 'assistant', '2026-12-30T10:00:04.000000000Z'), readState), true);
  assert.equal(isMessageCoveredByReadCursor(msg('m05', 'assistant', '2026-12-30T10:00:05Z'), readState), true);
  assert.equal(isMessageCoveredByReadCursor(msg('m04_tie', 'assistant', '2026-12-30T10:00:05.000000000Z'), readState), true);
  assert.equal(
    isMessageCoveredByReadCursor(
      msg('any_id', 'assistant', '2026-12-30T10:00:05.000000000Z'),
      { lastReadAt: '2026-12-30T10:00:05Z', lastReadMsgId: '' },
    ),
    true,
  );

  // Applying covered messages does NOT increment unreadCount or set firstUnreadMsgId.
  const unchanged1 = applyIncomingMessageToReadState(readState, msg('m04', 'assistant', '2026-12-30T10:00:04Z'));
  assert.equal(unchanged1, readState);
  const unchanged2 = applyIncomingMessageToReadState(readState, msg('m05', 'assistant', '2026-12-30T10:00:05.000000000Z'));
  assert.equal(unchanged2, readState);

  // Newer message (same timestamp with id > lastReadMsgId, or later timestamp) increments unread.
  const sameTsNewer = applyIncomingMessageToReadState(readState, msg('m06', 'assistant', '2026-12-30T10:00:05.000000000Z'));
  assert.equal(sameTsNewer.unreadCount, 1);
  assert.equal(sameTsNewer.firstUnreadMsgId, 'm06');

  const later = applyIncomingMessageToReadState(readState, msg('m07', 'assistant', '2026-12-30T10:00:05.000000001Z'));
  assert.equal(later.unreadCount, 1);
  assert.equal(later.firstUnreadMsgId, 'm07');

  // Verify useHubEvents.ts and App.tsx wire applyIncomingMessageToReadState.
  const eventsSrc = fs.readFileSync(new URL('../hooks/useHubEvents.ts', import.meta.url), 'utf8');
  assert.match(eventsSrc, /applyIncomingMessageToReadState\(/);
  const appSrc = fs.readFileSync(new URL('../App.tsx', import.meta.url), 'utf8');
  assert.match(appSrc, /applyIncomingMessageToReadState\(/);
});
