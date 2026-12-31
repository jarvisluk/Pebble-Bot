import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import {
  BUBBLE_BODY_INTERACTIVE_SELECTOR,
  BUBBLE_COLLAPSE_CHAR_THRESHOLD,
  BUBBLE_COLLAPSE_MAX_HEIGHT_PX,
  BUBBLE_COLLAPSE_NEWLINE_THRESHOLD,
  bubbleExpandKey,
  getSelectionTextInContainer,
  liveProseExpandKey,
  liveProseTurnKey,
  shouldCollapseBubbleText,
  shouldCollapseMessage,
  shouldToggleBubbleOnBodyClick,
} from './chatBubbleCollapse.ts';
import { BOT_COLORS, deriveBotPalette, wcagContrast } from './theme.ts';

function makeMockElement(tags) {
  const tagSet = new Set(tags.map((t) => t.toLowerCase()));
  return {
    closest(selector) {
      const parts = selector.split(',').map((s) => s.trim().toLowerCase());
      for (const part of parts) {
        if (tagSet.has(part)) return { matched: part };
        // Support compound selector like "pre button" when both tags are present in ancestor chain.
        if (part.includes(' ')) {
          const tokens = part.split(/\s+/);
          if (tokens.every((tok) => tagSet.has(tok))) return { matched: part };
        }
      }
      return null;
    },
  };
}

test('thresholds match shared cross-platform spec', () => {
  assert.equal(BUBBLE_COLLAPSE_CHAR_THRESHOLD, 450);
  assert.equal(BUBBLE_COLLAPSE_NEWLINE_THRESHOLD, 12);
  assert.equal(BUBBLE_COLLAPSE_MAX_HEIGHT_PX, 240);
});

test('shouldCollapseBubbleText handles empty and short messages', () => {
  assert.equal(shouldCollapseBubbleText(''), false);
  assert.equal(shouldCollapseBubbleText('Hello, world!'), false);
  assert.equal(shouldCollapseBubbleText('Done. All checks passed.'), false);
});

test('shouldCollapseBubbleText enforces 450 Unicode code-point boundary', () => {
  assert.equal(shouldCollapseBubbleText('a'.repeat(450)), false);
  assert.equal(shouldCollapseBubbleText('a'.repeat(451)), true);
  assert.equal(shouldCollapseBubbleText('测'.repeat(450)), false);
  assert.equal(shouldCollapseBubbleText('测'.repeat(451)), true);
  // Surrogate-pair emoji counts as 1 code point each.
  assert.equal(shouldCollapseBubbleText('😀'.repeat(450)), false);
  assert.equal(shouldCollapseBubbleText('😀'.repeat(451)), true);
});

test('shouldCollapseBubbleText enforces 12 newline boundary', () => {
  const elevenNewlines = Array.from({ length: 12 }, (_, i) => `L${i + 1}`).join('\n');
  const twelveNewlines = Array.from({ length: 13 }, (_, i) => `L${i + 1}`).join('\n');
  assert.equal(shouldCollapseBubbleText(elevenNewlines), false);
  assert.equal(shouldCollapseBubbleText(twelveNewlines), true);
});

test('shouldCollapseBubbleText collapses long routine reports', () => {
  const report = Array.from({ length: 18 }, (_, i) => `Line ${i + 1}: ASR metric ok`).join('\n');
  assert.equal(shouldCollapseBubbleText(report), true);
});

test('shouldCollapseMessage collapses settled and live assistant/user messages with shared threshold', () => {
  const longText = 'a'.repeat(451);
  const twelveNewlines = Array.from({ length: 13 }, (_, i) => `L${i + 1}`).join('\n');
  assert.equal(shouldCollapseMessage('assistant', longText), true);
  assert.equal(shouldCollapseMessage('user', longText), true);
  assert.equal(shouldCollapseMessage('user', twelveNewlines), true);
  assert.equal(shouldCollapseMessage('user', 'short user prompt'), false);
  assert.equal(shouldCollapseMessage('assistant', 'short reply'), false);
  assert.equal(shouldCollapseMessage('assistant', longText, true), true);
  assert.equal(shouldCollapseMessage('assistant', twelveNewlines, true), true);
  assert.equal(shouldCollapseMessage('assistant', 'a'.repeat(450), true), false);
  assert.equal(shouldCollapseMessage('user', longText, true), true);
  assert.equal(shouldCollapseMessage('system', longText), false);
  assert.equal(shouldCollapseMessage('system', longText, true), false);
  assert.equal(shouldCollapseMessage('card', longText), false);
  assert.equal(shouldCollapseMessage('agent_reply', longText), false);
});

test('liveProseTurnKey and liveProseExpandKey build stable session keys for streaming prose', () => {
  assert.equal(liveProseTurnKey('sess-1:3', 'bot-a'), 'sess-1:3');
  assert.equal(liveProseTurnKey('  ', 'bot-a'), 'bot-a:live');
  assert.equal(liveProseTurnKey('', ''), '');
  assert.equal(liveProseExpandKey('sess-1:3', 'prose-2'), 'live:sess-1:3:prose-2');
  assert.equal(liveProseExpandKey('', 'prose-2'), '');
  assert.equal(liveProseExpandKey('sess-1:3', ''), '');
});

test('bubbleExpandKey preserves clientMsgId for user messages and uses id otherwise', () => {
  assert.equal(bubbleExpandKey({ id: 'srv-1', role: 'user', clientMsgId: 'cli-1' }), 'cli-1');
  assert.equal(bubbleExpandKey({ id: 'u-2', role: 'user' }), 'u-2');
  assert.equal(bubbleExpandKey({ id: 'a-1', role: 'assistant', clientMsgId: 'ignored' }), 'a-1');
});

test('shouldToggleBubbleOnBodyClick toggles on plain body click in both collapsed and expanded states', () => {
  let expanded = false;
  const plainParagraph = makeMockElement(['p', 'div']);
  const onBodyClick = (ctx) => {
    if (shouldToggleBubbleOnBodyClick(ctx)) expanded = !expanded;
  };

  onBodyClick({ target: plainParagraph, selectionText: '' });
  assert.equal(expanded, true, 'plain click in collapsed state expands bubble');

  onBodyClick({ target: plainParagraph, selectionText: '' });
  assert.equal(expanded, false, 'plain click in expanded state collapses bubble');

  // Text-node-like target (no closest method, delegates to parentElement)
  onBodyClick({ target: { parentElement: plainParagraph }, selectionText: '   ' });
  assert.equal(expanded, true, 'whitespace-only selection does not block toggle');
});

test('shouldToggleBubbleOnBodyClick ignores non-empty text selection', () => {
  const plainParagraph = makeMockElement(['p']);
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: plainParagraph, selectionText: 'copied text' }),
    false,
  );
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: plainParagraph, selectionText: '  hello  ' }),
    false,
  );
});

test('shouldToggleBubbleOnBodyClick ignores interactive child elements and modifiers', () => {
  const interactiveTags = [
    ['a'],
    ['span', 'a'],
    ['button'],
    ['svg', 'button'],
    ['pre', 'button'],
    ['input'],
    ['textarea'],
    ['select'],
    ['summary', 'details'],
    ['p', 'details'],
    ['[role="button"]'],
    ['img'],
  ];
  for (const chain of interactiveTags) {
    assert.equal(
      shouldToggleBubbleOnBodyClick({ target: makeMockElement(chain), selectionText: '' }),
      false,
      `must ignore clicks inside ${chain.join(' > ')}`,
    );
  }
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: { parentElement: makeMockElement(['a']) }, selectionText: '' }),
    false,
    'text node inside anchor must not toggle',
  );
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: makeMockElement(['p']), defaultPrevented: true }),
    false,
  );
  assert.equal(
    shouldToggleBubbleOnBodyClick({ target: makeMockElement(['p']), hasModifierKey: true }),
    false,
  );
  for (const required of ['a', 'button', 'input', 'textarea', 'select', 'summary', 'details', '[role="button"]', 'pre button', 'img']) {
    assert.ok(BUBBLE_BODY_INTERACTIVE_SELECTOR.includes(required), `selector must include ${required}`);
  }
});

test('getSelectionTextInContainer only blocks when selection intersects current bubble', () => {
  const insideNode = { id: 'inside-text' };
  const outsideNode = { id: 'other-bubble-text' };
  const bubbleContainer = {
    contains(node) {
      return node === insideNode;
    },
  };

  // Selection intersecting current bubble -> returns selected text
  const intersectingSel = {
    isCollapsed: false,
    rangeCount: 1,
    toString: () => 'selected inside',
    getRangeAt: () => ({
      intersectsNode: (node) => node === bubbleContainer,
    }),
  };
  assert.equal(getSelectionTextInContainer(intersectingSel, bubbleContainer), 'selected inside');

  // Lingering selection in a completely different region -> returns ''
  const disjointSel = {
    isCollapsed: false,
    rangeCount: 1,
    toString: () => 'lingering other bubble text',
    getRangeAt: () => ({
      intersectsNode: () => false,
    }),
  };
  assert.equal(getSelectionTextInContainer(disjointSel, bubbleContainer), '');
  assert.equal(
    shouldToggleBubbleOnBodyClick({
      target: makeMockElement(['p']),
      selectionText: getSelectionTextInContainer(disjointSel, bubbleContainer),
    }),
    true,
    'lingering selection in another region must not block clicking this bubble',
  );

  // Collapsed selection -> returns ''
  const collapsedSel = {
    isCollapsed: true,
    rangeCount: 1,
    toString: () => 'ignored',
    getRangeAt: () => ({ intersectsNode: () => true }),
  };
  assert.equal(getSelectionTextInContainer(collapsedSel, bubbleContainer), '');

  // Fallback without intersectsNode uses container.contains
  const fallbackInside = {
    isCollapsed: false,
    rangeCount: 1,
    toString: () => 'fallback inside',
    getRangeAt: () => ({ startContainer: insideNode, endContainer: insideNode }),
  };
  const fallbackOutside = {
    isCollapsed: false,
    rangeCount: 1,
    toString: () => 'fallback outside',
    getRangeAt: () => ({ startContainer: outsideNode, endContainer: outsideNode }),
  };
  assert.equal(getSelectionTextInContainer(fallbackInside, bubbleContainer), 'fallback inside');
  assert.equal(getSelectionTextInContainer(fallbackOutside, bubbleContainer), '');
});

test('MessageRow and CollabPanel wire container-scoped selection and body click handlers', () => {
  const rowSrc = readFileSync(new URL('../components/chat/MessageRow.tsx', import.meta.url), 'utf8');
  const collabSrc = readFileSync(new URL('../components/CollabPanel.tsx', import.meta.url), 'utf8');
  const cssSrc = readFileSync(new URL('../styles/features/chat.css', import.meta.url), 'utf8');
  assert.ok(rowSrc.includes('shouldToggleBubbleOnBodyClick'), 'MessageRow must use shouldToggleBubbleOnBodyClick');
  assert.ok(
    rowSrc.includes('getSelectionTextInContainer(window.getSelection(), e.currentTarget)'),
    'MessageRow must scope selection check to current bubble container',
  );
  assert.ok(
    rowSrc.includes('onClick={handleBubbleBodyClick}') && rowSrc.includes('className={`bubble-fold-body'),
    'MessageRow must attach body click handler to .bubble-fold-body',
  );
  // Ensure the toggle button stays a sibling of .bubble-fold-body (self-closing body div before <button>) so button click cannot double-toggle.
  assert.match(
    rowSrc,
    /<div className=\{`bubble-fold-body\$\{collapsed \? ' is-collapsed' : ''\}`\}[^>]*\/>\s*<button[^>]*className="bubble-fold-toggle"/,
    'toggle button must remain a sibling of .bubble-fold-body to avoid double toggle',
  );

  // CollabPanel must mirror body click toggle with container-scoped selection and sibling toggle button.
  assert.ok(collabSrc.includes('shouldToggleBubbleOnBodyClick'), 'CollabPanel must use shouldToggleBubbleOnBodyClick');
  assert.ok(
    collabSrc.includes('getSelectionTextInContainer(window.getSelection(), e.currentTarget)'),
    'CollabPanel must scope selection check to current collab entry body',
  );
  assert.ok(
    collabSrc.includes('onClick={collapsible ? (e) => handleToggleCollabBody(m.id, e) : undefined}'),
    'CollabPanel must wire body click toggle only when entry is collapsible',
  );
  assert.match(
    collabSrc,
    /className=\{`collab-entry-body md\$\{clamped \? ' is-clamped' : ''\}`\}[\s\S]*?\/>\)\s*:\s*null\}<MessageAttachments[^>]*\/>\{collapsible \? \(<button[^>]*className="collab-toggle-btn"/,
    'CollabPanel toggle button must remain a sibling of .collab-entry-body',
  );

  const foldBodyRule = cssSrc.match(/\.bubble-fold-body\s*\{[^}]*\}/)?.[0] ?? '';
  const foldBodyCollapsedRule = cssSrc.match(/\.bubble-fold-body\.is-collapsed\s*\{[^}]*\}/)?.[0] ?? '';
  const collabCssSrc = readFileSync(new URL('../styles/features/chat-collab.css', import.meta.url), 'utf8');
  const collabBodyRule = collabCssSrc.match(/\.collab-entry-body\s*\{[^}]*\}/)?.[0] ?? '';
  const collabBodyClampedRule = collabCssSrc.match(/\.collab-entry-body\.is-clamped\s*\{[^}]*\}/)?.[0] ?? '';
  assert.ok(!foldBodyRule.includes('user-select: none'), '.bubble-fold-body must keep text selectable');
  assert.ok(!foldBodyCollapsedRule.includes('user-select: none'), '.bubble-fold-body.is-collapsed must keep text selectable');
  assert.ok(!collabBodyRule.includes('user-select: none'), '.collab-entry-body must keep text selectable');
  assert.ok(!collabBodyClampedRule.includes('user-select: none'), '.collab-entry-body.is-clamped must keep text selectable');
  assert.ok(collabBodyClampedRule.includes('cursor: pointer'), '.collab-entry-body.is-clamped should advertise pointer cursor');

  // Stacking context isolation prevents markdown children from covering .bubble-fold-toggle.
  assert.ok(foldBodyRule.includes('isolation: isolate'), '.bubble-fold-body must isolate its stacking context');
  assert.ok(collabBodyRule.includes('isolation: isolate'), '.collab-entry-body must isolate its stacking context');
  const foldToggleRule = cssSrc.match(/\.bubble-fold\.is-collapsed\s+\.bubble-fold-toggle\s*\{[^}]*\}/)?.[0] ?? '';
  assert.ok(foldToggleRule.includes('z-index: 2'), 'collapsed expand toggle must stay above isolated body');

  // Closing side drawers must disable pointer events immediately so they never intercept expand clicks.
  const primCss = readFileSync(new URL('../styles/primitives.css', import.meta.url), 'utf8');
  const panelRule = primCss.match(/\.panel\s*\{[^}]*\}/)?.[0] ?? '';
  const panelOpenRule = primCss.match(/\.panel\.open\s*\{[^}]*\}/)?.[0] ?? '';
  assert.ok(panelRule.includes('pointer-events: none'), 'closed/closing .panel must not intercept pointer events');
  assert.ok(panelOpenRule.includes('pointer-events: auto'), 'open .panel.open must accept pointer events');

  // Returning from hidden secondary pages must preserve scrollTop and resync virtualized list without corrupting state while hidden.
  const chatViewSrc = readFileSync(new URL('../components/ChatView.tsx', import.meta.url), 'utf8');
  const msgListSrc = readFileSync(new URL('../components/chat/ChatMessageList.tsx', import.meta.url), 'utf8');
  assert.ok(chatViewSrc.includes('savedScrollTopRef'), 'ChatView must track savedScrollTopRef across secondary-page visibility transitions');
  assert.ok(chatViewSrc.includes('visible={isVisible}'), 'ChatView must pass visible={isVisible} to ChatMessageList');
  assert.ok(msgListSrc.includes('wasListVisibleRef'), 'ChatMessageList must resync scrollState and measureRev when returning visible');
  assert.ok(msgListSrc.includes('heightCacheRef.current.delete(id)'), 'ChatMessageList must invalidate height cache on bubble/reply toggle');

  // User messages must share the same fold wrapper, sibling toggle button, and stable key wiring.
  assert.ok(
    rowSrc.includes("const collapsible = hasText && shouldCollapseMessage(m.role, m.text);"),
    'MessageRow must evaluate collapsibility for user messages via shouldCollapseMessage',
  );
  assert.ok(
    rowSrc.includes('bubbleExpandKey(m)'),
    'MessageRow must key bubble expand toggles with stable bubbleExpandKey',
  );
  assert.ok(
    msgListSrc.includes("m.role === 'assistant' || m.role === 'user' ? Boolean(expandedLongBubbles[item.key]) : false"),
    'ChatMessageList must pass expanded state for both assistant and user messages using item.key',
  );
  // User bubble styles must override --bubble-bg and --bubble-fold-* tokens instead of inheriting assistant card colors.
  const tokensCss = readFileSync(new URL('../styles/tokens.css', import.meta.url), 'utf8');
  assert.ok(tokensCss.includes('--bot-bubble-fold-ink:'), 'tokens.css must define --bot-bubble-fold-ink');
  assert.ok(tokensCss.includes('--bot-bubble-fold-underline:'), 'tokens.css must define --bot-bubble-fold-underline');
  const meBubbleRule = cssSrc.match(/\.msg\.me\s+\.bubble\s*\{[^}]*\}/)?.[0] ?? '';
  assert.ok(meBubbleRule.includes('--bubble-bg: var(--bot-bubble-bg)'), '.msg.me .bubble must set --bubble-bg to --bot-bubble-bg');
  assert.ok(meBubbleRule.includes('--bubble-fold-ink: var(--bot-bubble-fold-ink)'), '.msg.me .bubble must set --bubble-fold-ink');
  assert.ok(meBubbleRule.includes('--bubble-fold-underline: var(--bot-bubble-fold-underline)'), '.msg.me .bubble must set --bubble-fold-underline');
});

test('LiveTurnCard, ChatMessageList, and useHubEvents wire streaming fold and atomic carryover', () => {
  const liveCardSrc = readFileSync(new URL('../components/chat/LiveTurnCard.tsx', import.meta.url), 'utf8');
  const msgListSrc = readFileSync(new URL('../components/chat/ChatMessageList.tsx', import.meta.url), 'utf8');
  const eventsSrc = readFileSync(new URL('../hooks/useHubEvents.ts', import.meta.url), 'utf8');

  assert.ok(
    liveCardSrc.includes("shouldCollapseMessage('assistant', effectiveText, isActive)"),
    'LiveProseItem must evaluate collapsibility via shared shouldCollapseMessage threshold',
  );
  assert.ok(
    liveCardSrc.includes('useBubbleExpanded(expandKey)'),
    'LiveProseItem must read expansion state from session-level bubbleExpandStore',
  );
  assert.ok(
    liveCardSrc.includes('bubbleExpandStore.toggle(expandKey)'),
    'LiveProseItem must toggle expansion in session-level bubbleExpandStore',
  );
  assert.ok(
    liveCardSrc.includes('if (!isActive || collapsed) {\n        shell.style.height = \'\';'),
    'LiveProseItem must clear inline shell.style.height and stop ResizeObserver writes when collapsed',
  );
  assert.ok(
    liveCardSrc.includes('className={`live-prose-shell${isActive && !collapsed ? \' is-active\' : \'\'}`}'),
    'LiveProseItem must disable height transition class on .live-prose-shell when collapsed',
  );
  assert.ok(
    liveCardSrc.includes('className={collapsible ? `bubble-fold${collapsed ? \' is-collapsed\' : \'\'}` : \'live-prose-wrap\'}'),
    'LiveProseItem must reuse .bubble-fold.is-collapsed wrapper without remounting tailRef',
  );
  // .live-prose-foot must sit outside .bubble-fold so max-height: 240px never clips the streaming indicator dot.
  const foldCloseIdx = liveCardSrc.indexOf('className="bubble-fold-toggle"');
  const footIdx = liveCardSrc.indexOf('className="live-prose-foot"');
  assert.ok(foldCloseIdx > 0 && footIdx > foldCloseIdx, '.live-prose-foot must render after .bubble-fold');

  assert.ok(
    msgListSrc.includes('useExpandedLongBubbles()'),
    'ChatMessageList must subscribe to shared session-level expandedLongBubbles store',
  );
  assert.ok(
    eventsSrc.includes('bubbleExpandStore.carryoverLiveTurn(m.botId, lt, m.id)'),
    'useHubEvents message SSE path must carry over tail prose expansion to settled assistant.id',
  );
  assert.ok(
    eventsSrc.includes('bubbleExpandStore.carryoverLiveTurn(botId, latest, durableAssistant?.id)'),
    'useHubEvents delayed bot_status handoff onClear must carry over tail prose expansion',
  );
  assert.ok(
    eventsSrc.includes('bubbleExpandStore.carryoverLiveTurn(st.id, activeLt, durableAssistant?.id)'),
    'useHubEvents immediate bot_status clear path must carry over tail prose expansion',
  );
});

test('user bubble fold toggle ink meets WCAG AA contrast across all bot OKLCH palettes in light and dark mode', () => {
  const blend = (fgHex, bgHex, alpha) => {
    const parse = (h) => [parseInt(h.slice(1, 3), 16), parseInt(h.slice(3, 5), 16), parseInt(h.slice(5, 7), 16)];
    const [fr, fg, fb] = parse(fgHex);
    const [br, bg, bb] = parse(bgHex);
    const mix = (a, b) => Math.round(a * alpha + b * (1 - alpha)).toString(16).padStart(2, '0');
    return `#${mix(fr, br)}${mix(fg, bg)}${mix(fb, bb)}`;
  };
  for (const hex of [...BOT_COLORS, '#000000', '#ffffff', '#808080', '#ffd700', '#00ff88']) {
    const light = deriveBotPalette(hex, false);
    const dark = deriveBotPalette(hex, true);
    const lightFoldInk = blend(light.bubbleText, light.bubbleBg, 0.76);
    assert.ok(
      wcagContrast(lightFoldInk, light.bubbleBg) >= 4.5,
      `light user bubble fold toggle contrast too low for ${hex}: ${wcagContrast(lightFoldInk, light.bubbleBg).toFixed(2)}`,
    );
    assert.ok(
      wcagContrast(dark.bubbleText, dark.bubbleBg) >= 4.5,
      `dark user bubble fold toggle contrast too low for ${hex}: ${wcagContrast(dark.bubbleText, dark.bubbleBg).toFixed(2)}`,
    );
  }
});
