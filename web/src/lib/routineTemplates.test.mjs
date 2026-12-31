import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { I18N, SUPPORTED_LANGS, translate } from './i18n.ts';
import { classifyI18nKey } from './i18nNamespaces.ts';
import { ROUTINE_TEMPLATES, resolveRoutineTemplateDraft } from './routineTemplates.ts';

const srcRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..');

test('ROUTINE_TEMPLATES exposes the 4 required presets with exact IDs and cron schedules', () => {
  assert.deepEqual(
    ROUTINE_TEMPLATES.map((tpl) => [tpl.id, tpl.cron]),
    [
      ['daily_branch_cleanup', '0 21 * * *'],
      ['cross_bot_reconcile', '30 12,20 * * *'],
      ['fleet_health_sentinel', '0 */2 * * *'],
      ['morning_briefing', '30 8 * * 1-5'],
    ],
  );
});

test('all routine template i18n keys exist across all 9 locales and classify into routines namespace', () => {
  const keys = ['rtTplSectionTitle'];
  for (const tpl of ROUTINE_TEMPLATES) {
    keys.push(tpl.nameKey, tpl.summaryKey, tpl.promptKey);
  }
  for (const key of keys) {
    assert.equal(classifyI18nKey(key), 'routines', `${key} must belong to routines namespace`);
    for (const lang of SUPPORTED_LANGS) {
      const val = I18N[lang][key];
      assert.equal(typeof val, 'string', `missing ${key} in ${lang}`);
      assert.ok(val.trim().length > 0, `empty ${key} in ${lang}`);
    }
  }
});

test('resolveRoutineTemplateDraft pre-fills name, cron mode/expression, and prompt for zh-CN and en', () => {
  const zhBranch = resolveRoutineTemplateDraft('daily_branch_cleanup', 'zh-CN');
  assert.deepEqual(zhBranch, {
    templateId: 'daily_branch_cleanup',
    name: '每日未合入分支与工作区收口',
    mode: 'cron',
    cron: '0 21 * * *',
    prompt:
      '检查各关联 Git 仓库与工作区，列出所有未合入 main 的分支、滞留 worktree 及未提交改动。若均干净则回复 NO_REPLY；若有待收口项，按仓库汇总分支名、最近提交时间与建议处理动作（合入 main 或清理 worktree）并提醒收口。',
  });

  const enBrief = resolveRoutineTemplateDraft('morning_briefing', 'en');
  assert.deepEqual(enBrief, {
    templateId: 'morning_briefing',
    name: 'Morning Schedule & Mail Brief',
    mode: 'cron',
    cron: '30 8 * * 1-5',
    prompt:
      "Compile today's schedule (using absolute date YYYY-MM-DD), important unread emails from the last 24 hours, and high-priority todos into a concise morning brief grouped by Meetings & Conflicts, Emails Needing Reply, and Top 3 Priorities.",
  });

  for (const tpl of ROUTINE_TEMPLATES) {
    for (const lang of SUPPORTED_LANGS) {
      const draft = resolveRoutineTemplateDraft(tpl.id, lang);
      assert.ok(draft, `expected draft for ${tpl.id} in ${lang}`);
      assert.equal(draft.mode, 'cron');
      assert.equal(draft.cron, tpl.cron);
      assert.equal(draft.name, translate(lang, tpl.nameKey));
      assert.equal(draft.prompt, translate(lang, tpl.promptKey));
    }
  }

  assert.equal(resolveRoutineTemplateDraft('unknown_tpl', 'en'), null);
});

test('both Routine creation dialogs mount RoutineTemplateStrip only in create mode', () => {
  for (const rel of ['components/settings/RoutinesTab.tsx', 'components/bot-detail/BotRoutinesSection.tsx']) {
    const src = readFileSync(resolve(srcRoot, rel), 'utf8');
    assert.ok(src.includes('RoutineTemplateStrip'), `${rel} must render RoutineTemplateStrip`);
    assert.ok(
      src.includes('{!isEditing && (<RoutineTemplateStrip'),
      `${rel} must render RoutineTemplateStrip only when !isEditing`,
    );
    assert.ok(src.includes('setSelectedTemplateId(\'\')'), `${rel} must reset selected template on open`);
    assert.ok(src.includes('setRtCron(draft.cron)'), `${rel} must apply template cron expression`);
    assert.ok(src.includes('return draft.mode;'), `${rel} must switch trigger mode to draft.mode`);
  }
});
