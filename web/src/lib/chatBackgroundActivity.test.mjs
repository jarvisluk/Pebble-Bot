import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import {
  BACKGROUND_ACTIVITY_MIN_GROUP_SIZE,
  buildBackgroundActivitySummaryParts,
  classifyRippleActivityCategory,
  classifyTaskActivityCategory,
  findBackgroundActivityGroupForMessage,
  groupBackgroundActivityStream,
  isBackgroundActivityExpanded,
  toggleBackgroundActivityExpanded,
} from './chatBackgroundActivity.ts';
import { SUPPORTED_LANGS, translate } from './i18n.ts';
import { classifyI18nKey } from './i18nNamespaces.ts';

function msgItem(msg, origIdx) {
  const key = msg.role === 'user' && msg.clientMsgId ? msg.clientMsgId : msg.id;
  const vrole =
    msg.role === 'user'
      ? 'me'
      : msg.role === 'assistant' ||
          msg.role === 'agent_reply' ||
          msg.role === 'stage' ||
          msg.role === 'card' ||
          Boolean(msg.card)
        ? 'bot'
        : 'sys';
  return { kind: 'entry', entry: { kind: 'msg', msg }, key, vrole, origIdx };
}

function collabItem(id, peerId, msgIds, createdAt, origIdx) {
  return {
    kind: 'entry',
    entry: {
      kind: 'collab',
      id,
      peerId,
      createdAt,
      items: msgIds.map((mid, idx) => ({
        id: mid,
        botId: 'forge',
        role: idx % 2 === 0 ? 'bot_out' : 'bot_in',
        from: idx % 2 === 0 ? 'forge' : `bot:${peerId}`,
        to: idx % 2 === 0 ? `bot:${peerId}` : 'forge',
        text: `collab ${mid}`,
        createdAt,
      })),
    },
    key: id,
    vrole: 'bot',
    origIdx,
  };
}

function stageTaskMsg(id, taskId, createdAt, subtitle = 'completed') {
  return {
    id,
    botId: 'forge',
    role: 'stage',
    text: '',
    createdAt,
    stage: { id: `st-${taskId}`, kind: 'task', taskId, title: `Task ${taskId}`, subtitle },
  };
}

function stageRippleMsg(id, rippleId, createdAt, subtitle = 'active') {
  return {
    id,
    botId: 'forge',
    role: 'stage',
    text: '',
    createdAt,
    stage: { id: `sr-${rippleId}`, kind: 'ripple', rippleId, title: `Ripple ${rippleId}`, subtitle },
  };
}

function taskErrorReceiptMsg(id, taskId, text, createdAt) {
  return {
    id,
    botId: 'forge',
    role: 'system',
    from: 'error',
    text,
    createdAt,
    stage: { id: `st-${taskId}`, kind: 'task', taskId, title: `Task ${taskId}` },
  };
}

function liveTaskItem(task, origIdx) {
  return {
    kind: 'live_task',
    task,
    key: `live-task-${task.id}`,
    vrole: 'bot',
    origIdx,
  };
}

function makeTask(id, status, extra = {}) {
  return {
    id,
    botId: 'forge',
    kind: 'worker',
    prompt: `work ${id}`,
    status,
    deviceId: 'local',
    delivery: 'wake',
    createdAt: extra.createdAt || '2026-12-31T10:00:00Z',
    ...extra,
  };
}

test('0 and 1 background activity items between prose bubbles are never packed', () => {
  assert.equal(BACKGROUND_ACTIVITY_MIN_GROUP_SIZE, 2);
  assert.deepEqual(groupBackgroundActivityStream([]), []);

  const taskById = new Map([
    ['t-run', makeTask('t-run', 'running')],
    ['t-done', makeTask('t-done', 'completed')],
    ['t-cancel', makeTask('t-cancel', 'cancelled')],
    ['t-fail', makeTask('t-fail', 'failed')],
  ]);
  const rippleById = new Map([
    ['r-act', { id: 'r-act', botId: 'forge', title: 'R', goal: '', status: 'active', maxTurns: 6, totalTurns: 1, totalCostUsd: 0, createdAt: '2026-12-31T10:00:00Z', updatedAt: '2026-12-31T10:00:00Z' }],
  ]);

  const stream = [
    msgItem({ id: 'u1', botId: 'forge', role: 'user', text: 'hi', createdAt: '2026-12-31T10:00:00Z' }, 0),
    collabItem('collab-c1', 'prism', ['c1'], '2026-12-31T10:00:01Z', 1),
    msgItem({ id: 'a1', botId: 'forge', role: 'assistant', text: 'reply 1', createdAt: '2026-12-31T10:00:02Z' }, 2),
    msgItem(stageTaskMsg('m-t1', 't-run', '2026-12-31T10:00:03Z', 'running'), 3),
    msgItem({ id: 'a2', botId: 'forge', role: 'assistant', text: 'reply 2', createdAt: '2026-12-31T10:00:04Z' }, 4),
    msgItem(stageTaskMsg('m-t2', 't-cancel', '2026-12-31T10:00:05Z', 'cancelled'), 5),
    msgItem({ id: 'a3', botId: 'forge', role: 'assistant', text: 'reply 3', createdAt: '2026-12-31T10:00:06Z' }, 6),
    msgItem(stageTaskMsg('m-t3', 't-fail', '2026-12-31T10:00:07Z', 'failed'), 7),
    msgItem({ id: 'a4', botId: 'forge', role: 'assistant', text: 'reply 4', createdAt: '2026-12-31T10:00:08Z' }, 8),
    msgItem(stageRippleMsg('m-r1', 'r-act', '2026-12-31T10:00:09Z', 'active'), 9),
    msgItem({ id: 'a5', botId: 'forge', role: 'assistant', text: 'reply 5', createdAt: '2026-12-31T10:00:10Z' }, 10),
    liveTaskItem(makeTask('t-live-only', 'running'), 11),
  ];

  const grouped = groupBackgroundActivityStream(stream, { taskById, rippleById });
  assert.equal(grouped.length, stream.length);
  assert.equal(
    grouped.some((it) => it.kind === 'bg_activity'),
    false,
    'single background item between prose bubbles or at tail must stay unwrapped',
  );
});

test('>=2 mixed background items (cross-bot + running + cancelled + failed) pack into 1 summary row with red failure alert', () => {
  const taskById = new Map([
    ['t1', makeTask('t1', 'running')],
    ['t2', makeTask('t2', 'queued')],
    ['t3', makeTask('t3', 'cancelled')],
    ['t4', makeTask('t4', 'failed', { error: 'boom' })],
  ]);
  const collabStatusById = new Map([
    ['collab-c1', 'completed'],
    ['collab-c2', 'completed'],
    ['collab-c3', 'completed'],
  ]);

  const stream = [
    msgItem({ id: 'u1', botId: 'forge', role: 'user', text: 'ship wave', createdAt: '2026-12-31T10:00:00Z' }, 0),
    msgItem(stageTaskMsg('m1', 't1', '2026-12-31T10:00:01Z', 'running'), 1),
    msgItem(stageTaskMsg('m2', 't2', '2026-12-31T10:00:02Z', 'queued'), 2),
    collabItem('collab-c1', 'prism', ['c1a', 'c1b'], '2026-12-31T10:00:03Z', 3),
    collabItem('collab-c2', 'radar', ['c2a'], '2026-12-31T10:00:04Z', 4),
    collabItem('collab-c3', 'chief', ['c3a'], '2026-12-31T10:00:05Z', 5),
    msgItem(stageTaskMsg('m3', 't3', '2026-12-31T10:00:06Z', 'cancelled'), 6),
    msgItem(stageTaskMsg('m4', 't4', '2026-12-31T10:00:07Z', 'failed'), 7),
    msgItem({ id: 'a1', botId: 'forge', role: 'assistant', text: 'all checked', createdAt: '2026-12-31T10:00:08Z' }, 8),
  ];

  const grouped = groupBackgroundActivityStream(stream, { taskById, collabStatusById });
  assert.equal(grouped.length, 3);
  assert.equal(grouped[0].kind, 'entry');
  assert.equal(grouped[1].kind, 'bg_activity');
  assert.equal(grouped[2].kind, 'entry');

  const bg = grouped[1];
  assert.equal(bg.key, 'bg:task:t1');
  assert.equal(bg.items.length, 7);
  assert.deepEqual(bg.counts, {
    total: 7,
    running: 2,
    crossBot: 3,
    completed: 0,
    cancelled: 1,
    failed: 1,
    hasActiveRunning: true,
  });
  assert.deepEqual(bg.messageIds, ['m1', 'm2', 'c1a', 'c1b', 'c2a', 'c3a', 'm3', 'm4']);

  const zhSummary = buildBackgroundActivitySummaryParts(bg.counts, (k, v) => translate('zh-CN', k, v));
  assert.equal(zhSummary.title, '后台动态');
  assert.deepEqual(zhSummary.neutralParts, ['2 运行中', '3 跨 Bot', '1 已取消']);
  assert.equal(zhSummary.hasFailed, true);
  assert.equal(zhSummary.failedLabel, '1 失败');
  assert.equal(zhSummary.plainText, '后台动态 · 2 运行中 · 3 跨 Bot · 1 已取消 · 1 失败');

  const enSummary = buildBackgroundActivitySummaryParts(bg.counts, (k, v) => translate('en', k, v));
  assert.equal(enSummary.title, 'Background activity');
  assert.deepEqual(enSummary.neutralParts, ['2 running', '3 cross-bot', '1 cancelled']);
  assert.equal(enSummary.hasFailed, true);
  assert.equal(enSummary.failedLabel, '1 failed');
  assert.equal(enSummary.plainText, 'Background activity · 2 running · 3 cross-bot · 1 cancelled · 1 failed');
});

test('summary omits zero-count categories and matches spec example verbatim', () => {
  const counts = {
    total: 6,
    running: 2,
    crossBot: 3,
    completed: 0,
    cancelled: 0,
    failed: 1,
    hasActiveRunning: true,
  };
  const zh = buildBackgroundActivitySummaryParts(counts, (k, v) => translate('zh-CN', k, v));
  assert.equal(zh.plainText, '后台动态 · 2 运行中 · 3 跨 Bot · 1 失败');
  assert.equal(zh.hasFailed, true);
  assert.equal(zh.failedLabel, '1 失败');

  const en = buildBackgroundActivitySummaryParts(counts, (k, v) => translate('en', k, v));
  assert.equal(en.plainText, 'Background activity · 2 running · 3 cross-bot · 1 failed');
  assert.equal(en.hasFailed, true);
  assert.equal(en.failedLabel, '1 failed');

  // Cancelled-only group does not produce empty summary bar.
  const cancelledOnly = {
    total: 2,
    running: 0,
    crossBot: 0,
    completed: 0,
    cancelled: 2,
    failed: 0,
    hasActiveRunning: false,
  };
  const zhCancel = buildBackgroundActivitySummaryParts(cancelledOnly, (k, v) => translate('zh-CN', k, v));
  assert.equal(zhCancel.plainText, '后台动态 · 2 已取消');
  assert.equal(zhCancel.hasFailed, false);
  assert.equal(zhCancel.failedLabel, null);
});

test('failed cross-bot collab, failed ripple, and task error/cancelled receipts all trigger accurate categorization and red failure alert', () => {
  const taskById = new Map([
    ['t-err', makeTask('t-err', 'failed')],
    ['t-can', makeTask('t-can', 'cancelled')],
  ]);
  const rippleById = new Map([
    ['r-fail', { id: 'r-fail', botId: 'forge', title: 'RF', goal: '', status: 'failed', maxTurns: 6, totalTurns: 2, totalCostUsd: 0, createdAt: '2026-12-31T10:00:00Z', updatedAt: '2026-12-31T10:00:00Z' }],
    ['r-can', { id: 'r-can', botId: 'forge', title: 'RC', goal: '', status: 'cancelled', maxTurns: 6, totalTurns: 1, totalCostUsd: 0, createdAt: '2026-12-31T10:00:01Z', updatedAt: '2026-12-31T10:00:01Z' }],
  ]);
  const collabStatusById = new Map([
    ['collab-bad', 'failed'],
    ['collab-run', 'running'],
  ]);

  const stream = [
    collabItem('collab-bad', 'prism', ['cb1'], '2026-12-31T10:00:00Z', 0),
    collabItem('collab-run', 'radar', ['cr1'], '2026-12-31T10:00:01Z', 1),
    msgItem(stageRippleMsg('mr1', 'r-fail', '2026-12-31T10:00:02Z', 'failed'), 2),
    msgItem(stageRippleMsg('mr2', 'r-can', '2026-12-31T10:00:03Z', 'cancelled'), 3),
    msgItem(taskErrorReceiptMsg('me1', 't-err', 'Task failed: timeout', '2026-12-31T10:00:04Z'), 4),
    msgItem(taskErrorReceiptMsg('me2', 't-can', 'Task cancelled: user stop', '2026-12-31T10:00:05Z'), 5),
  ];

  const grouped = groupBackgroundActivityStream(stream, { taskById, rippleById, collabStatusById });
  assert.equal(grouped.length, 1);
  assert.equal(grouped[0].kind, 'bg_activity');
  assert.deepEqual(grouped[0].counts, {
    total: 6,
    running: 0,
    crossBot: 1,
    completed: 0,
    cancelled: 2,
    failed: 3,
    hasActiveRunning: true,
  });
});

test('prose bubbles and non-background boundaries split segments cleanly, including trailing background activity', () => {
  const taskById = new Map([
    ['t1', makeTask('t1', 'completed')],
    ['t2', makeTask('t2', 'completed')],
    ['t3', makeTask('t3', 'running')],
    ['t4', makeTask('t4', 'failed')],
    ['t5', makeTask('t5', 'completed')],
    ['t6', makeTask('t6', 'running')],
  ]);

  const stream = [
    // Segment 1 (between user and assistant): 2 completed tasks -> packed
    msgItem({ id: 'u1', botId: 'forge', role: 'user', text: 'start', createdAt: '2026-12-31T10:00:00Z' }, 0),
    msgItem(stageTaskMsg('m1', 't1', '2026-12-31T10:00:01Z'), 1),
    msgItem(stageTaskMsg('m2', 't2', '2026-12-31T10:00:02Z'), 2),
    msgItem({ id: 'a1', botId: 'forge', role: 'assistant', text: 'mid update', createdAt: '2026-12-31T10:00:03Z' }, 3),
    // Segment 2 split by ActionCard (non-background boundary) -> 1 before card, 1 after card -> neither packed
    msgItem(stageTaskMsg('m3', 't3', '2026-12-31T10:00:04Z', 'running'), 4),
    msgItem({ id: 'card1', botId: 'forge', role: 'card', text: '', createdAt: '2026-12-31T10:00:05Z', card: { id: 'c1', kind: 'confirm', title: 'Confirm?', status: 'pending' } }, 5),
    msgItem(stageTaskMsg('m4', 't4', '2026-12-31T10:00:06Z', 'failed'), 6),
    msgItem({ id: 'a2', botId: 'forge', role: 'assistant', text: 'after confirm', createdAt: '2026-12-31T10:00:07Z' }, 7),
    // Trailing segment after last prose bubble: stage task + live task overlay -> packed
    msgItem(stageTaskMsg('m5', 't5', '2026-12-31T10:00:08Z'), 8),
    liveTaskItem(makeTask('t6', 'running', { createdAt: '2026-12-31T10:00:09Z' }), 9),
  ];

  const grouped = groupBackgroundActivityStream(stream, { taskById });
  assert.deepEqual(
    grouped.map((g) => (g.kind === 'bg_activity' ? `bg:${g.items.length}` : g.key)),
    ['u1', 'bg:2', 'a1', 'm3', 'card1', 'm4', 'a2', 'bg:2'],
  );

  // Explicit boundaryBeforeIndices (e.g. unreadDivider / liveTurn / blocking overlay) splits contiguous items
  const splitByBoundary = groupBackgroundActivityStream(
    [
      msgItem(stageTaskMsg('m1', 't1', '2026-12-31T10:00:01Z'), 0),
      msgItem(stageTaskMsg('m2', 't2', '2026-12-31T10:00:02Z'), 1),
      msgItem(stageTaskMsg('m3', 't3', '2026-12-31T10:00:03Z', 'running'), 2),
    ],
    { taskById, boundaryBeforeIndices: new Set([1]) },
  );
  assert.deepEqual(
    splitByBoundary.map((g) => (g.kind === 'bg_activity' ? `bg:${g.items.length}` : g.key)),
    ['m1', 'bg:2'],
  );
});

test('hidden items (cross-bot task stages, disabled subagents, hidden agent_reply) are skipped without falsely splitting runs', () => {
  const taskById = new Map([
    ['t1', makeTask('t1', 'completed')],
    ['t-xbot', makeTask('t-xbot', 'completed', { replyToBotId: 'prism' })],
    ['t2', makeTask('t2', 'running')],
  ]);

  const stream = [
    msgItem(stageTaskMsg('m1', 't1', '2026-12-31T10:00:01Z'), 0),
    msgItem(stageTaskMsg('m-xbot', 't-xbot', '2026-12-31T10:00:02Z'), 1),
    msgItem({ id: 'ar1', botId: 'forge', role: 'agent_reply', text: '', tools: ['rg'], createdAt: '2026-12-31T10:00:03Z' }, 2),
    msgItem(stageTaskMsg('m2', 't2', '2026-12-31T10:00:04Z', 'running'), 3),
  ];

  // When showTools=false, hidden agent_reply and cross-bot task stage are skipped -> t1 + t2 still fold together!
  const groupedNoTools = groupBackgroundActivityStream(stream, { taskById, showTools: false, showSubagents: true });
  assert.equal(groupedNoTools.length, 1);
  assert.equal(groupedNoTools[0].kind, 'bg_activity');
  assert.equal(groupedNoTools[0].items.length, 2);

  // When showSubagents=false, task stage items are hidden, leaving only non-background rows.
  const groupedNoSub = groupBackgroundActivityStream(stream, { taskById, showTools: true, showSubagents: false });
  assert.deepEqual(groupedNoSub.map((g) => g.key), ['ar1']);
});

test('expand/collapse key stays stable across streaming appends, live_task -> stage promotion, status updates, and top prepends', () => {
  const t1Live = makeTask('t1', 'running', { createdAt: '2026-12-31T10:00:01Z' });
  const t2Live = makeTask('t2', 'running', { createdAt: '2026-12-31T10:00:02Z' });

  // Step 1: Two live task overlays at tail -> user expands group
  const step1 = groupBackgroundActivityStream([
    msgItem({ id: 'u1', botId: 'forge', role: 'user', text: 'run', createdAt: '2026-12-31T10:00:00Z' }, 0),
    liveTaskItem(t1Live, 1),
    liveTaskItem(t2Live, 2),
  ]);
  const bg1 = step1[1];
  assert.equal(bg1.kind, 'bg_activity');
  assert.equal(bg1.key, 'bg:task:t1');

  let expandedMap = {};
  assert.equal(isBackgroundActivityExpanded(expandedMap, bg1.key), false);
  expandedMap = toggleBackgroundActivityExpanded(expandedMap, bg1.key);
  assert.equal(isBackgroundActivityExpanded(expandedMap, bg1.key), true);

  // Step 2: t1 promotes from live_task overlay to persisted stage message, t2 finishes, collab c1 appends!
  const taskById2 = new Map([
    ['t1', makeTask('t1', 'completed', { createdAt: '2026-12-31T10:00:01Z' })],
    ['t2', makeTask('t2', 'failed', { createdAt: '2026-12-31T10:00:02Z' })],
  ]);
  const step2 = groupBackgroundActivityStream(
    [
      msgItem({ id: 'u1', botId: 'forge', role: 'user', text: 'run', createdAt: '2026-12-31T10:00:00Z' }, 0),
      msgItem(stageTaskMsg('m-st-t1', 't1', '2026-12-31T10:00:01Z', 'completed'), 1),
      msgItem(stageTaskMsg('m-st-t2', 't2', '2026-12-31T10:00:02Z', 'failed'), 2),
      collabItem('collab-c1', 'prism', ['c1'], '2026-12-31T10:00:03Z', 3),
    ],
    { taskById: taskById2 },
  );
  const bg2 = step2[1];
  assert.equal(bg2.kind, 'bg_activity');
  assert.equal(bg2.key, bg1.key, 'group key must survive live_task -> stage promotion and streaming appends');
  assert.equal(isBackgroundActivityExpanded(expandedMap, bg2.key), true, 'expanded state must remain open');
  assert.equal(bg2.counts.completed, 1);
  assert.equal(bg2.counts.failed, 1);
  assert.equal(bg2.counts.crossBot, 1);

  // Step 3: Older messages prepend at the top of history -> index shifts, key stays identical!
  const step3 = groupBackgroundActivityStream(
    [
      msgItem({ id: 'u0', botId: 'forge', role: 'user', text: 'earlier', createdAt: '2026-12-31T09:00:00Z' }, 0),
      msgItem({ id: 'a0', botId: 'forge', role: 'assistant', text: 'earlier reply', createdAt: '2026-12-31T09:00:01Z' }, 1),
      msgItem({ id: 'u1', botId: 'forge', role: 'user', text: 'run', createdAt: '2026-12-31T10:00:00Z' }, 2),
      msgItem(stageTaskMsg('m-st-t1', 't1', '2026-12-31T10:00:01Z', 'completed'), 3),
      msgItem(stageTaskMsg('m-st-t2', 't2', '2026-12-31T10:00:02Z', 'failed'), 4),
      collabItem('collab-c1', 'prism', ['c1'], '2026-12-31T10:00:03Z', 5),
    ],
    { taskById: taskById2 },
  );
  const bg3 = step3[3];
  assert.equal(bg3.kind, 'bg_activity');
  assert.equal(bg3.key, bg1.key);
  assert.equal(isBackgroundActivityExpanded(expandedMap, bg3.key), true);

  // Jump-to-message lookup locates containing group for any child message ID
  assert.equal(findBackgroundActivityGroupForMessage(step3, 'c1')?.key, bg1.key);
  assert.equal(findBackgroundActivityGroupForMessage(step3, 'm-st-t2')?.key, bg1.key);
  assert.equal(findBackgroundActivityGroupForMessage(step3, 'u1'), null);

  // Clicking toggle again collapses cleanly
  expandedMap = toggleBackgroundActivityExpanded(expandedMap, bg3.key);
  assert.equal(isBackgroundActivityExpanded(expandedMap, bg3.key), false);
});

test('task and ripple category helpers cover blocked, stalled, pendingSummary, paused, and terminal states', () => {
  assert.deepEqual(classifyTaskActivityCategory({ status: 'running' }), { category: 'running', isActiveRunning: true });
  assert.deepEqual(classifyTaskActivityCategory({ status: 'queued' }), { category: 'running', isActiveRunning: true });
  assert.deepEqual(classifyTaskActivityCategory({ status: 'waiting_approval' }), { category: 'running', isActiveRunning: true });
  assert.deepEqual(classifyTaskActivityCategory({ status: 'waiting_takeover' }), { category: 'running', isActiveRunning: true });
  assert.deepEqual(classifyTaskActivityCategory({ status: 'running', stalledAt: '2026-12-31T10:00:00Z' }), { category: 'running', isActiveRunning: true });
  assert.deepEqual(classifyTaskActivityCategory({ status: 'completed', pendingSummary: true }), { category: 'running', isActiveRunning: true });
  assert.deepEqual(classifyTaskActivityCategory({ status: 'completed' }), { category: 'completed', isActiveRunning: false });
  assert.deepEqual(classifyTaskActivityCategory({ status: 'cancelled' }), { category: 'cancelled', isActiveRunning: false });
  assert.deepEqual(classifyTaskActivityCategory({ status: 'failed' }), { category: 'failed', isActiveRunning: false });

  assert.deepEqual(classifyRippleActivityCategory({ status: 'active' }), { category: 'running', isActiveRunning: true });
  assert.deepEqual(classifyRippleActivityCategory({ status: 'paused' }), { category: 'running', isActiveRunning: true });
  assert.deepEqual(classifyRippleActivityCategory({ status: 'completed' }), { category: 'completed', isActiveRunning: false });
  assert.deepEqual(classifyRippleActivityCategory({ status: 'cancelled' }), { category: 'cancelled', isActiveRunning: false });
  assert.deepEqual(classifyRippleActivityCategory({ status: 'failed' }), { category: 'failed', isActiveRunning: false });
});

test('all 9 locales include chatBgActivity keys in core namespace and UI/CSS wiring is intact', () => {
  const keys = [
    'chatBgActivityTitle',
    'chatBgActivityRunning',
    'chatBgActivityCrossBot',
    'chatBgActivityCompleted',
    'chatBgActivityCancelled',
    'chatBgActivityFailed',
    'chatBgActivityExpandHint',
    'chatBgActivityCollapseHint',
  ];
  for (const key of keys) {
    assert.equal(classifyI18nKey(key), 'core', `${key} must live in core i18n namespace`);
    for (const lang of SUPPORTED_LANGS) {
      const val = translate(lang, key, { count: 2 });
      assert.notEqual(val, key, `${lang} missing translation for ${key}`);
      assert.ok(val.trim().length > 0, `${lang} empty translation for ${key}`);
    }
  }

  const rowSrc = readFileSync(new URL('../components/chat/BackgroundActivityRow.tsx', import.meta.url), 'utf8');
  const listSrc = readFileSync(new URL('../components/chat/ChatMessageList.tsx', import.meta.url), 'utf8');
  const cssSrc = readFileSync(new URL('../styles/features/chat.css', import.meta.url), 'utf8');

  assert.ok(rowSrc.includes('className="bg-activity-failed"'));
  assert.ok(rowSrc.includes('className="bg-activity-failed-dot"'));
  assert.ok(rowSrc.includes('aria-expanded={expanded}'));
  assert.ok(rowSrc.includes('<CollabRow'));
  assert.ok(rowSrc.includes('<SubBotCard'));
  assert.ok(rowSrc.includes('<MessageRow'));

  assert.ok(listSrc.includes('groupBackgroundActivityStream'));
  assert.ok(listSrc.includes('<BackgroundActivityRow'));
  assert.ok(listSrc.includes('findBackgroundActivityGroupForMessage'));

  assert.ok(cssSrc.includes('.bg-activity-bar'));
  assert.match(cssSrc, /\.bg-activity-failed\s*\{[^}]*color:\s*var\(--danger\)/);
  assert.match(cssSrc, /@media \(max-width: 820px\), \(pointer: coarse\) \{[^}]*\.bg-activity-bar \{ min-height: 44px/);
  assert.match(cssSrc, /@media \(prefers-reduced-motion: reduce\) \{[^\n]*\.bg-activity-run-dot/);
});
