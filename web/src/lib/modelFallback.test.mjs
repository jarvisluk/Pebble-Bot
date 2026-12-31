import assert from 'node:assert/strict';
import test from 'node:test';
import { I18N, SUPPORTED_LANGS, translate } from './i18n.ts';
import { formatModelFallbackNotice } from './modelFallback.ts';

test('formatModelFallbackNotice renders server display names and humanizes raw slugs cleanly', () => {
  const tZh = (k, vars) => translate('zh-CN', k, vars);
  const tEn = (k, vars) => translate('en', k, vars);

  assert.equal(
    formatModelFallbackNotice(
      {
        fromHarness: 'pi',
        fromModel: 'magpie/auto/deepseek-v4.1-flash:high',
        fromDisplayName: 'DeepSeek V4.1 Flash',
        toHarness: 'claude',
        toModel: 'claude-sonnet-4-6',
        toDisplayName: 'Claude Sonnet 4.6',
      },
      { t: tZh },
    ),
    '原模型 DeepSeek V4.1 Flash 暂不可用，已自动改用 Claude Sonnet 4.6 执行',
  );

  // Client fallback humanization when server display names are absent (offline / legacy payload)
  assert.equal(
    formatModelFallbackNotice(
      {
        fromHarness: 'pi',
        fromModel: 'pi/magpie/auto/deepseek-v4.1-flash:high',
        toHarness: 'claude',
        toModel: 'claude-sonnet-4-6',
      },
      { t: tEn },
    ),
    'Model DeepSeek V4.1 Flash was unavailable; ran with Claude Sonnet 4.6 instead.',
  );

  // Fallback when fromModel is empty -> uses msgModelFallbackTo
  assert.equal(
    formatModelFallbackNotice(
      {
        fromHarness: 'pi',
        toHarness: 'claude',
        toModel: 'claude-sonnet-4-6',
        toDisplayName: 'Claude Sonnet 4.6',
      },
      { t: tZh },
    ),
    '原模型暂不可用，已自动改用 Claude Sonnet 4.6 执行',
  );

  // Fallback when both models are empty -> uses msgModelFallbackDefault
  assert.equal(
    formatModelFallbackNotice({ tier: 'global_default' }, { t: tZh }),
    '原模型暂不可用，已自动改用默认模型执行',
  );

  // Standalone system notice includes routineName prefix when requested
  assert.equal(
    formatModelFallbackNotice(
      {
        fromDisplayName: 'DeepSeek V4.1 Flash',
        toDisplayName: 'Claude Sonnet 4.6',
        routineName: 'Morning Patrol',
      },
      { t: tZh, includeRoutineName: true },
    ),
    'Morning Patrol · 原模型 DeepSeek V4.1 Flash 暂不可用，已自动改用 Claude Sonnet 4.6 执行',
  );
});

test('all 9 locales define non-empty model fallback translations without raw brackets', () => {
  assert.equal(SUPPORTED_LANGS.length, 9);
  for (const lang of SUPPORTED_LANGS) {
    const dict = I18N[lang];
    assert.ok(dict.msgModelFallback && dict.msgModelFallback.includes('{from}') && dict.msgModelFallback.includes('{to}'), `${lang} missing msgModelFallback placeholders`);
    assert.ok(dict.msgModelFallbackTo && dict.msgModelFallbackTo.includes('{to}'), `${lang} missing msgModelFallbackTo placeholder`);
    assert.ok(dict.msgModelFallbackDefault && dict.msgModelFallbackDefault.length > 0, `${lang} missing msgModelFallbackDefault`);
    assert.ok(!dict.msgModelFallback.includes('[Model fallback:'), `${lang} must not use legacy English bracket prefix`);
  }
});
