import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const readSrc = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

const LAZY_CSS_SPLITS = [
  {
    file: '../styles/features/chat-text-att.css',
    mustInclude: ['.text-att-badge', '.text-att-pre', '.text-att-dlg'],
    mustExcludeFromChat: ['.text-att-badge', '.text-att-pre', '.text-att-dlg'],
    importers: ['../components/chat/TextAttachmentPreviewModal.tsx'],
  },
  {
    file: '../styles/features/chat-live-turn.css',
    mustInclude: ['.live-tl-thought', '.live-tl-tool-burst', '.live-prose-shell', '@keyframes liveProseRise'],
    mustExcludeFromChat: ['.live-tl-thought', '.live-tl-tool-burst', '.live-prose-shell', '@keyframes liveProseRise'],
    importers: ['../components/chat/LiveTurnCard.tsx'],
  },
  {
    file: '../styles/features/chat-search.css',
    mustInclude: ['.chat-search-row', '.chat-search-field', '.chat-search-results'],
    mustExcludeFromChat: ['.chat-search-row', '.chat-search-field', '.chat-search-results'],
    importers: ['../components/chat/ChatSearchBar.tsx'],
  },
  {
    file: '../styles/features/chat-wakeup.css',
    mustInclude: ['.wakeup-target-link', '.wakeup-seg-btn', '.wakeup-chip'],
    mustExcludeFromChat: ['.wakeup-target-link', '.wakeup-seg-btn', '.wakeup-chip'],
    importers: ['../components/chat/WakeupModal.tsx', '../components/chat/QueuedTray.tsx'],
  },
  {
    file: '../styles/features/chat-queue-tray.css',
    mustInclude: ['.queue-tray-act', '.queue-tray-resume'],
    mustExcludeFromChat: ['.queue-tray-act', '.queue-tray-resume'],
    importers: ['../components/chat/QueuedTray.tsx'],
  },
  {
    file: '../styles/features/chat-collab.css',
    mustInclude: ['.collab-stamp', '.collab-entry', '.collab-entry-target'],
    mustExcludeFromChat: ['.collab-stamp', '.collab-entry-target'],
    importers: ['../components/CollabPanel.tsx'],
  },
  {
    file: '../styles/features/chat-error-card.css',
    mustInclude: ['.err-pill-text', '.err-raw'],
    mustExcludeFromChat: ['.err-pill-text', '.err-raw'],
    importers: ['../components/chat/ChatErrorCard.tsx'],
  },
  {
    file: '../styles/features/chat-stage-jump.css',
    mustInclude: ['.stage-jump-card', '.stage-jump-ico', '.stage-jump-title'],
    mustExcludeFromChat: ['.stage-jump-card', '.stage-jump-ico', '.stage-jump-title'],
    importers: ['../components/stage/StageJumpCard.tsx'],
  },
  {
    file: '../styles/features/chat-msg-ctx.css',
    mustInclude: ['.msg-ctx-item'],
    mustExcludeFromChat: ['.msg-ctx-item'],
    importers: ['../components/chat/MessageContextMenu.tsx'],
  },
  {
    file: '../styles/features/chat-fwd-modal.css',
    mustInclude: ['.fwd-preview-text', '.fwd-search', '.fwd-row', '.fwd-preview'],
    mustExcludeFromChat: ['.fwd-preview-text', '.fwd-search', '.fwd-row', '.fwd-preview'],
    importers: ['../components/chat/ForwardMessageModal.tsx', '../components/settings/IntranetForwardsCard.tsx'],
  },
  {
    file: '../styles/features/chat-model-menu.css',
    mustInclude: ['.cset-group', '.cset-row', '.cset-opt-row', '.cset-search'],
    mustExcludeFromChat: ['.cset-group', '.cset-row', '.cset-opt-row', '.cset-search'],
    importers: ['../components/UnifiedModelMenu.tsx', '../components/chat/ChatSettingsPopover.tsx'],
  },
];

test('eager chat.css excludes lazy-only CSS chunks while preserving eager rules', () => {
  const chatCss = readSrc('../styles/features/chat.css');

  // Eager rules that must remain in chat.css
  for (const sel of [
    '.scroll',
    '.bubble',
    '.md code',
    '.ctx-pill',
    '.cset-layer',
    '.cset-spin',
    '.stage-jump-row',
    '.err-row',
    '.composer-voice-btn',
    '.composer-ghost-text',
  ]) {
    assert.ok(chatCss.includes(sel), `chat.css must keep eager selector ${sel}`);
  }

  for (const spec of LAZY_CSS_SPLITS) {
    const cssName = spec.file.split('/').pop();
    const lazyCss = readSrc(spec.file);
    for (const sel of spec.mustInclude) {
      assert.ok(lazyCss.includes(sel), `${cssName} must include ${sel}`);
    }
    for (const sel of spec.mustExcludeFromChat) {
      assert.ok(!chatCss.includes(sel), `chat.css must exclude lazy ${sel}`);
    }
    for (const importer of spec.importers) {
      const src = readSrc(importer);
      assert.ok(src.includes(cssName), `${importer} must import ${cssName}`);
    }
  }
});

test('all split CSS files have balanced braces', () => {
  const files = ['../styles/features/chat.css', ...LAZY_CSS_SPLITS.map((s) => s.file)];
  for (const f of files) {
    const css = readSrc(f);
    let depth = 0;
    for (let i = 0; i < css.length; i += 1) {
      const ch = css[i];
      if (ch === '{') depth += 1;
      else if (ch === '}') depth -= 1;
      assert.ok(depth >= 0, `${f} has unmatched closing brace at index ${i}`);
    }
    assert.equal(depth, 0, `${f} has unclosed braces (depth=${depth})`);
  }
});
