import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

test('Web cross-bot expanded fold row uses unified light container without double vertical rails or nested cards', () => {
  const messageRowSrc = readFileSync(new URL('../components/chat/MessageRow.tsx', import.meta.url), 'utf8');
  const inlineBodySrc = readFileSync(new URL('../components/chat/CollabInlineBody.tsx', import.meta.url), 'utf8');
  const chatCssSrc = readFileSync(new URL('../styles/features/chat.css', import.meta.url), 'utf8');
  const collabCssSrc = readFileSync(new URL('../styles/features/chat-collab.css', import.meta.url), 'utf8');

  // 1. Expanded header converges to peers + count (no truncated summary) and right-aligned status + collapse chevron.
  assert.ok(messageRowSrc.includes("const expandedCountLabel = t('collabCount', { count: items.length });"));
  assert.match(messageRowSrc, /\{expanded \? \([\s\S]*?className="collab-bar-main"[\s\S]*?\{expandedCountLabel\}[\s\S]*?className="collab-bar-tail"[\s\S]*?\) : \(/);
  const expandedBranch = messageRowSrc.match(/\{expanded \? \(([\s\S]*?)\) : \(/)?.[1] ?? '';
  assert.ok(expandedBranch.length > 0, 'expanded header branch must exist');
  assert.ok(!expandedBranch.includes('collab-bar-summary'), 'expanded header must not repeat truncated summary');

  // 2. Inline body uses flat full-width entries with zero vertical rails or nested cards.
  assert.ok(!inlineBodySrc.includes('collab-entry-rail'), 'CollabInlineBody must not render inner colored rail');
  assert.ok(!inlineBodySrc.includes('collab-entry-card'), 'CollabInlineBody must not render nested inner card');
  assert.ok(!inlineBodySrc.includes('collab-entry-row'), 'CollabInlineBody must not wrap body in indented rail row');
  assert.ok(inlineBodySrc.includes('className="collab-inline-entry"'), 'CollabInlineBody must render flat full-width entries');
  assert.ok(inlineBodySrc.includes('collabShowMore'), 'CollabInlineBody must keep long-text expand toggle');

  // 3. CSS removes outer gray vertical line / left indent and uses unified light surface + 1px horizontal dividers.
  const inlineBodyRule = collabCssSrc.match(/\.collab-inline-body\s*\{[^}]*\}/)?.[0] ?? '';
  assert.ok(inlineBodyRule.length > 0, '.collab-inline-body rule must exist');
  assert.ok(!inlineBodyRule.includes('border-left'), '.collab-inline-body must not render outer vertical line');
  assert.ok(!inlineBodyRule.includes('margin-left'), '.collab-inline-body must not add extra left indent');
  assert.ok(inlineBodyRule.includes('border-top: 1px solid'), '.collab-inline-body must separate header with subtle 1px horizontal hairline');
  assert.ok(collabCssSrc.includes('.collab-inline-entry + .collab-inline-entry { border-top: 1px solid'), 'multi-turn entries must be separated by 1px horizontal hairline');

  const expandedCardRule = chatCssSrc.match(/\.collab-row\.is-expanded \.collab-card\s*\{[^}]*\}/)?.[0] ?? '';
  assert.ok(expandedCardRule.includes('--collab-surface: var(--card)'), 'expanded container must use subtle low-contrast card surface');
  assert.ok(!expandedCardRule.includes('border:'), 'expanded container must not draw a heavy outer box border');
  assert.ok(chatCssSrc.includes('.collab-row.is-expanded .collab-bar-chev { transform: rotate(-90deg); }'), 'expanded chevron must point upward');
});
