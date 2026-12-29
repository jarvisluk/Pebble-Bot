import assert from 'node:assert/strict';
import test from 'node:test';
import {
  computeDisplayableAgentReplyFlags,
  computeUserMessageStatuses,
  computeUserMessageStatusesFromEntries,
  shouldDisplayAgentReplyEntry,
} from './chatTimeline.ts';
import { clearMarkdownCache, renderStreamingMarkdownParts } from './markdown.ts';

test('computeDisplayableAgentReplyFlags matches shouldDisplayAgentReplyEntry on all edge cases', () => {
  const entries = [
    { kind: 'msg', msg: { id: 'ar-empty', role: 'agent_reply', text: '   \n\t', turn: 1, sessionId: 's1' } },
    { kind: 'msg', msg: { id: 'ar-tools', role: 'agent_reply', text: '', tools: ['read'], turn: 1, sessionId: 's1' } },
    { kind: 'msg', msg: { id: 'in-1', role: 'internal', text: 'noop', sessionId: 's1' } },
    { kind: 'collab', id: 'c-1', peerId: 'p1', items: [{ id: 'cm-1', role: 'bot_out', text: 'hi' }], createdAt: '2026-12-28T00:00:00Z' },
    { kind: 'msg', msg: { id: 'as-1', role: 'assistant', text: 'done', turn: 1, sessionId: 's1' } },
    { kind: 'msg', msg: { id: 'ar-diff-turn', role: 'agent_reply', text: 'step', turn: 2, sessionId: 's1' } },
    { kind: 'msg', msg: { id: 'as-2', role: 'assistant', text: 'other turn', turn: 3, sessionId: 's1' } },
    { kind: 'msg', msg: { id: 'ar-diff-sess', role: 'agent_reply', text: 'step', turn: 3, sessionId: 's1' } },
    { kind: 'msg', msg: { id: 'as-3', role: 'assistant', text: 'other sess', turn: 3, sessionId: 's2' } },
    { kind: 'msg', msg: { id: 'ar-before-steer', role: 'agent_reply', text: 'step', turn: 4, sessionId: 's2' } },
    { kind: 'msg', msg: { id: 'u-steer', role: 'user', text: 'steer', steered: true, turn: 4, sessionId: 's2' } },
    { kind: 'msg', msg: { id: 'ar-before-user', role: 'agent_reply', text: 'step', turn: 5, sessionId: 's2' } },
    { kind: 'msg', msg: { id: 'u-normal', role: 'user', text: 'next', turn: 5, sessionId: 's2' } },
    { kind: 'msg', msg: { id: 'ar-before-sys', role: 'agent_reply', text: 'step', turn: 6, sessionId: 's2' } },
    { kind: 'msg', msg: { id: 'sys-1', role: 'system', text: 'notice' } },
    { kind: 'msg', msg: { id: 'ar-before-rot', role: 'agent_reply', text: 'step', turn: 7, sessionId: 's2' } },
    { kind: 'msg', msg: { id: 'rot-1', role: 'context_rotation', text: 'rotated' } },
    { kind: 'msg', msg: { id: 'ar-tail', role: 'agent_reply', text: 'still working', turn: 8, sessionId: 's2' } },
  ];

  const flags = computeDisplayableAgentReplyFlags(entries);
  assert.equal(flags.length, entries.length);
  for (let i = 0; i < entries.length; i += 1) {
    const e = entries[i];
    if (e.kind === 'msg' && e.msg.role === 'agent_reply') {
      const expected = shouldDisplayAgentReplyEntry(entries, i) ? 1 : 0;
      assert.equal(flags[i], expected, `mismatch at index ${i} (${e.msg.id})`);
    } else {
      assert.equal(flags[i], 0);
    }
  }
});

test('computeUserMessageStatusesFromEntries matches computeUserMessageStatuses', () => {
  const entries = [
    { kind: 'msg', msg: { id: 'u1', role: 'user', text: 'q1', sessionId: 's1', turn: 1 } },
    { kind: 'collab', id: 'c1', peerId: 'p1', items: [{ id: 'cm1', role: 'bot_out', text: 'hi' }], createdAt: '2026-12-28T00:00:00Z' },
    { kind: 'msg', msg: { id: 'a1', role: 'assistant', text: 'ans1', sessionId: 's1', turn: 1 } },
    { kind: 'msg', msg: { id: 'u2', role: 'user', text: 'sending', sendStatus: 'sending', sessionId: 's1', turn: 2 } },
    { kind: 'msg', msg: { id: 'u3', role: 'user', text: 'failed', sendStatus: 'failed', sessionId: 's1', turn: 2 } },
    { kind: 'msg', msg: { id: 'u4', role: 'user', text: 'explicit', botReadAt: '2026-12-28T00:01:00Z', sessionId: 's2', turn: 1 } },
    { kind: 'msg', msg: { id: 'u5', role: 'user', text: 'live', sessionId: 's1', turn: 2 } },
    { kind: 'msg', msg: { id: 'u6', role: 'user', text: 'steered', steered: true, sessionId: 's1', turn: 2 } },
  ];
  const msgsOnly = entries.filter((e) => e.kind === 'msg').map((e) => e.msg);
  const opts = { botBusy: true, botCompacting: false, liveTurn: { sessionId: 's1', turn: 2 } };

  const expected = computeUserMessageStatuses(msgsOnly, opts);
  const actual = computeUserMessageStatusesFromEntries(entries, opts);
  assert.deepEqual([...actual.entries()].sort(), [...expected.entries()].sort());
});

test('renderStreamingMarkdownParts handles open and closing fences including tilde fences', () => {
  clearMarkdownCache();
  const base = '```ts\nconst a = 1;\n';
  const open = renderStreamingMarkdownParts(base + 'const b = 2', 'Copy');
  const openText = open.tailHtml.replace(/<[^>]+>/g, '');
  assert.ok(open.tailHtml.includes('<pre><code>'));
  assert.ok(openText.includes('const b = 2'));

  const closing = renderStreamingMarkdownParts(base + '   ```   ', 'Copy');
  const closingText = closing.tailHtml.replace(/<[^>]+>/g, '');
  assert.ok(closingText.includes('const a = 1;'));
  assert.ok(!closing.tailHtml.includes('```'));

  clearMarkdownCache();
  const tilde = renderStreamingMarkdownParts('~~~js\nconst c = 3;\n   ~~~  ', 'Copy');
  const tildeText = tilde.tailHtml.replace(/<[^>]+>/g, '');
  assert.ok(tilde.tailHtml.includes('<pre><code>'));
  assert.ok(tildeText.includes('const c = 3;'));
  assert.ok(!tilde.tailHtml.includes('~~~'));
});
