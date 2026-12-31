import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

import {
  CHAT_GAP_NORMAL_PX,
  CHAT_GAP_TIGHT_PX,
  CHAT_GAP_TURN_PX,
  classifyChatMessageMeta,
  classifyOverlayMeta,
  classifyTimelineEntryMeta,
  extraGapPxForTier,
  resolveChatGapTier,
} from './chatSpacing.ts';

const readSrc = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

test('3-tier spacing constants and extra gap deltas match 6 / 12 / 22 spec', () => {
  assert.equal(CHAT_GAP_TIGHT_PX, 6);
  assert.equal(CHAT_GAP_NORMAL_PX, 12);
  assert.equal(CHAT_GAP_TURN_PX, 22);
  assert.equal(extraGapPxForTier('tight'), 0);
  assert.equal(extraGapPxForTier('normal'), 6);
  assert.equal(extraGapPxForTier('turn'), 16);
});

test('resolveChatGapTier reproduces the full Forge 6 / 12 / 22 rhythm sequence', () => {
  const user1 = classifyChatMessageMeta({ id: 'u1', role: 'user', text: 'check fold', createdAt: '2026-12-31T10:00:00Z' });
  const tools = classifyChatMessageMeta({ id: 'ar1', role: 'agent_reply', text: '', tools: ['rg'], createdAt: '2026-12-31T10:00:05Z' });
  const doneTask = classifyChatMessageMeta(
    { id: 'st1', role: 'stage', text: '', stage: { id: 's1', kind: 'task', taskId: 't1', title: 'audit' }, createdAt: '2026-12-31T10:00:10Z' },
    { id: 't1', botId: 'forge', prompt: 'audit', status: 'completed', createdAt: '2026-12-31T10:00:10Z' },
  );
  const bot1 = classifyChatMessageMeta({ id: 'b1', role: 'assistant', text: 'dispatched', createdAt: '2026-12-31T10:00:20Z' });
  const collab1 = classifyTimelineEntryMeta({
    kind: 'collab',
    id: 'c1',
    peerId: 'prism',
    createdAt: '2026-12-31T10:01:00Z',
    items: [{ id: 'co1', role: 'bot_out', text: 'done', createdAt: '2026-12-31T10:01:00Z' }],
  });
  const bot2 = classifyChatMessageMeta({ id: 'b2', role: 'assistant', text: 'merged', createdAt: '2026-12-31T10:01:10Z' });
  const collab2 = classifyTimelineEntryMeta({
    kind: 'collab',
    id: 'c2',
    peerId: 'prism',
    createdAt: '2026-12-31T10:02:00Z',
    items: [{ id: 'ci1', role: 'bot_in', text: 'ack', createdAt: '2026-12-31T10:02:00Z' }],
  });
  const liveRipple = classifyChatMessageMeta(
    { id: 'st2', role: 'stage', text: '', stage: { id: 's2', kind: 'ripple', rippleId: 'r1', title: 'fix 3 ends' }, createdAt: '2026-12-31T10:02:05Z' },
    undefined,
    { id: 'r1', botId: 'forge', title: 'fix 3 ends', status: 'active', createdAt: '2026-12-31T10:02:05Z' },
  );
  const bot3 = classifyChatMessageMeta({ id: 'b3', role: 'assistant', text: 'root cause found', createdAt: '2026-12-31T10:02:30Z' });
  const liveTask = classifyChatMessageMeta(
    { id: 'st3', role: 'stage', text: '', stage: { id: 's3', kind: 'task', taskId: 't2', title: 'ci monitor' }, createdAt: '2026-12-31T10:02:40Z' },
    { id: 't2', botId: 'forge', prompt: 'ci', status: 'running', createdAt: '2026-12-31T10:02:40Z' },
  );
  const user2 = classifyChatMessageMeta({ id: 'u2', role: 'user', text: 'ship it', createdAt: '2026-12-31T10:03:00Z' });
  const decision = classifyOverlayMeta('approval');
  const stageJump = classifyChatMessageMeta({
    id: 'st4',
    role: 'stage',
    text: '',
    stage: { id: 's4', kind: 'terminal', title: 'Stage Terminal' },
    createdAt: '2026-12-31T10:03:10Z',
  });

  // Tier classification assertions
  assert.equal(user1.tier, 'L2');
  assert.equal(tools.tier, 'L1');
  assert.equal(doneTask.tier, 'L1');
  assert.equal(bot1.tier, 'L2');
  assert.equal(collab1.tier, 'L1');
  assert.equal(liveRipple.tier, 'L3');
  assert.equal(liveTask.tier, 'L3');
  assert.equal(decision.tier, 'L4');
  assert.equal(stageJump.tier, 'L3');

  // Gap rhythm transitions
  assert.equal(resolveChatGapTier(null, user1), 'tight');
  assert.equal(resolveChatGapTier(user1, tools), 'turn');        // 22px speaker switch
  assert.equal(resolveChatGapTier(tools, doneTask), 'tight');    // 6px L1 -> L1
  assert.equal(resolveChatGapTier(doneTask, bot1), 'normal');    // 12px L1 -> L2
  assert.equal(resolveChatGapTier(bot1, collab1), 'turn');       // 22px L2 -> new cross-bot event
  assert.equal(resolveChatGapTier(collab1, bot2), 'normal');     // 12px L1 -> L2
  assert.equal(resolveChatGapTier(bot2, collab2), 'turn');       // 22px L2 -> new cross-bot event
  assert.equal(resolveChatGapTier(collab2, liveRipple), 'tight');// 6px cross-bot -> attached L3 Ripple
  assert.equal(resolveChatGapTier(liveRipple, bot3), 'normal');  // 12px L3 -> L2
  assert.equal(resolveChatGapTier(bot3, liveTask), 'normal');    // 12px L2 -> L3
  assert.equal(resolveChatGapTier(liveTask, user2), 'turn');     // 22px speaker switch
  assert.equal(resolveChatGapTier(user2, decision), 'turn');     // 22px speaker switch to L4
  assert.equal(resolveChatGapTier(decision, stageJump), 'normal');// 12px L4 -> L3

  // Timestamp break suppresses extra top padding
  assert.equal(resolveChatGapTier(user1, bot1, true), 'tight');
});

test('L3 tasks/ripples and L4 ActionCards automatically demote to L1 when terminal', () => {
  const activeRipple = classifyChatMessageMeta(
    { id: 'r-act', role: 'stage', text: '', stage: { id: 'sr1', kind: 'ripple', rippleId: 'rp1' }, createdAt: '2026-12-31T10:00:00Z' },
    undefined,
    { id: 'rp1', botId: 'b', title: 'R', status: 'active', createdAt: '2026-12-31T10:00:00Z' },
  );
  const doneRipple = classifyChatMessageMeta(
    { id: 'r-done', role: 'stage', text: '', stage: { id: 'sr1', kind: 'ripple', rippleId: 'rp1' }, createdAt: '2026-12-31T10:00:00Z' },
    undefined,
    { id: 'rp1', botId: 'b', title: 'R', status: 'completed', createdAt: '2026-12-31T10:00:00Z' },
  );
  assert.equal(activeRipple.tier, 'L3');
  assert.equal(doneRipple.tier, 'L1');

  const activeCard = classifyChatMessageMeta({
    id: 'c-act',
    role: 'card',
    text: '',
    createdAt: '2026-12-31T10:00:00Z',
    card: { id: 'k1', kind: 'confirm', title: 'Ship?', status: 'pending' },
  });
  const confirmedCard = classifyChatMessageMeta({
    id: 'c-done',
    role: 'card',
    text: '',
    createdAt: '2026-12-31T10:00:00Z',
    card: { id: 'k1', kind: 'confirm', title: 'Ship?', status: 'confirmed' },
  });
  const vaultAuto = classifyChatMessageMeta({
    id: 'c-vault',
    role: 'card',
    text: '',
    createdAt: '2026-12-31T10:00:00Z',
    card: { id: 'k2', kind: 'secret_receipt', code: 'vault_auto_reused', title: 'GitHub', status: 'confirmed' },
  });
  assert.equal(activeCard.tier, 'L4');
  assert.equal(confirmedCard.tier, 'L1');
  assert.equal(vaultAuto.tier, 'L1');
});

test('Web CSS & TSX enforce 4-tier card hierarchy (L1 frameless, L3 460px/14px no green pill, L4 480px/16px single eyebrow)', () => {
  const chatCss = readSrc('../styles/features/chat.css');
  const tasksCss = readSrc('../styles/features/tasks.css');
  const cardsCss = readSrc('../styles/features/cards.css');
  const unboxCss = readSrc('../styles/features/unbox.css');
  const stageJumpCss = readSrc('../styles/features/chat-stage-jump.css');
  const subBotSrc = readSrc('../components/chat/SubBotCard.tsx');
  const approvalSrc = readSrc('../components/ApprovalCard.tsx');
  const questionSrc = readSrc('../components/QuestionCard.tsx');
  const secretSrc = readSrc('../components/SecretRequestCard.tsx');

  // 3-tier gap CSS tokens
  assert.ok(chatCss.includes('--chat-gap-tight: 6px'));
  assert.ok(chatCss.includes('--chat-gap-normal: 12px'));
  assert.ok(chatCss.includes('--chat-gap-turn: 22px'));

  // L1 frameless light rows
  assert.match(chatCss, /\.collab-bar\s*\{[^}]*background:\s*transparent/);
  assert.match(tasksCss, /\.sub-card\.is-l1[^{]*\{[^}]*background:\s*transparent/);
  assert.match(cardsCss, /\.ac-card\.is-terminal\s*\{[^}]*background:\s*transparent/);
  assert.match(cardsCss, /\.sc-vault-auto-receipt\s*\{[^}]*background:\s*transparent/);

  // L3 active light cards: 460px / 14px, no solid green task-pill in SubBotCard
  assert.match(tasksCss, /\.sub-card\s*\{[^}]*460px[^}]*border-radius:\s*14px/);
  assert.ok(!subBotSrc.includes('task-pill'), 'SubBotCard must use soft pulse dot + fine status text instead of heavy task-pill capsule');
  assert.match(stageJumpCss, /\.stage-jump-card\s*\{[^}]*460px[^}]*border-radius:\s*14px/);
  assert.match(cardsCss, /\.ns-grid\s*\{[^}]*460px[^}]*border-radius:\s*14px/);

  // L4 blocking decision cards unified to 480px / 16px with single eyebrow
  assert.match(unboxCss, /\.q-card\s*\{[^}]*min\(480px,\s*100%\)[^}]*border-radius:\s*16px/);
  assert.match(cardsCss, /\.ac-card\s*\{[^}]*min\(480px,\s*100%\)[^}]*border-radius:\s*16px/);
  assert.match(cardsCss, /\.sc-card\s*\{[^}]*min\(480px,\s*100%\)[^}]*border-radius:\s*16px/);
  assert.ok(!approvalSrc.includes('q-hd-badges'), 'ApprovalCard must use single eyebrow instead of stacked badge pills');
  assert.ok(!questionSrc.includes('q-hd-badges'), 'QuestionCard must use single eyebrow instead of stacked badge pills');
  assert.ok(!secretSrc.includes('sc-node-pill'), 'SecretRequestCard must use single eyebrow instead of stacked pill badges');
});
