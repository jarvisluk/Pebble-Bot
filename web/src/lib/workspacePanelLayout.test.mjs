import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

test('Web Workspace Panel aligns header, cards, section headers, and list items on unified leading/trailing rails', () => {
  const panelCss = readFileSync(new URL('../styles/features/panel-settings.css', import.meta.url), 'utf8');
  const tasksCss = readFileSync(new URL('../styles/features/tasks.css', import.meta.url), 'utf8');
  const artifactsTsx = readFileSync(new URL('../components/bot-detail/BotPinnedArtifactsSection.tsx', import.meta.url), 'utf8');
  const routinesTsx = readFileSync(new URL('../components/bot-detail/BotRoutinesSection.tsx', import.meta.url), 'utf8');
  const tasksTsx = readFileSync(new URL('../components/bot-detail/BotTasksSection.tsx', import.meta.url), 'utf8');

  // 1. Panel header leading edge sits flush with outer card rail (0px extra left padding).
  const panelHdRule = panelCss.match(/\.panel-hd\s*\{[^}]*\}/)?.[0] ?? '';
  assert.ok(panelHdRule.includes('padding-left: 0;'), '.panel-hd must not shift title right of card outer rail');

  // 2. Section headers (.sec) sit flush on outer rail (0 horizontal margin) instead of drifting 2px inward.
  const secRule = panelCss.match(/\.sec\s*\{[^}]*\}/)?.[0] ?? '';
  assert.ok(secRule.includes('margin: 16px 0 6px;'), '.sec must use 0 horizontal margin');

  // 3. #pView owns unified vertical spacing; cards use unified 12px horizontal inner padding.
  assert.ok(panelCss.includes('#pView { display: flex; flex-direction: column; gap: 8px; min-width: 0; }'));
  assert.ok(panelCss.includes('#pView .sec { margin: 8px 0 0; }'));
  assert.ok(panelCss.includes('#pView .msg-err { padding: 0; }'));

  const summaryRule = panelCss.match(/\.p-summary-card\s*\{[^}]*\}/)?.[0] ?? '';
  const deskRule = panelCss.match(/\.p-desk-card\s*\{[^}]*\}/)?.[0] ?? '';
  const emptyRule = panelCss.match(/\.p-empty-card\s*\{[^}]*\}/)?.[0] ?? '';
  const rtRowRule = panelCss.match(/#pRtList > \.mem-row\s*\{[^}]*\}/)?.[0] ?? '';
  const artRowRule = panelCss.match(/\.p-art-row\s*\{[^}]*\}/)?.[0] ?? '';
  const taskRowRule = tasksCss.match(/\.task-act-row\s*\{[^}]*\}/)?.[0] ?? '';

  assert.ok(summaryRule.includes('padding: 10px 12px;'), '.p-summary-card must use 12px horizontal padding');
  assert.ok(deskRule.includes('padding: 10px 12px;'), '.p-desk-card must use 12px horizontal padding');
  assert.ok(emptyRule.includes('padding: 10px 12px;'), '.p-empty-card must use 12px horizontal padding');
  assert.ok(rtRowRule.includes('padding: 10px 12px;'), '#pRtList > .mem-row must use 12px horizontal padding');
  assert.ok(rtRowRule.includes('background: var(--s1);'), '#pRtList > .mem-row must use card surface matching other sections');
  assert.ok(artRowRule.includes('padding: 6px 5px 6px 12px;'), '.p-art-row must align leading icon at 12px and trailing 14px glyph inside 28px button at 5+7=12px');
  assert.ok(taskRowRule.includes('padding: 9px 12px;'), '.task-act-row must use 12px horizontal padding');

  // 4. Task filter segmented bar and show-more button span full panel width (0..W).
  assert.ok(tasksCss.includes('.task-filter-seg { display: flex; width: 100%; }'));
  assert.ok(tasksCss.includes('.task-show-more-btn { width: 100%; justify-content: center; min-height: 32px; }'));
  assert.ok(tasksTsx.includes('className="mem-scope-seg task-filter-seg"'));
  assert.ok(tasksTsx.includes('className="mp task-show-more-btn"'));

  // 5. All three sections wrap empty/loading states in .p-empty-card so they align with populated cards.
  assert.ok(artifactsTsx.includes('className="p-empty-card"'));
  assert.ok(routinesTsx.includes('className="p-empty-card"'));
  assert.ok(tasksTsx.includes('className="p-empty-card"'));
  assert.ok(routinesTsx.includes('className="stack6 mt-6 rt-panel-runs"'));
});
