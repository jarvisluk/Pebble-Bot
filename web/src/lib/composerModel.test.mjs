import assert from 'node:assert/strict';
import test from 'node:test';
import {
  ALL_PERMISSION_MODES,
  clampPermissionMode,
  findGroupedModel,
  formatCompactModelName,
  formatCompactModelSummary,
  formatModelDisplayName,
  groupModelVariants,
  harnessSupportsNativeSandbox,
  humanizeModelSlug,
  normalizePermissionMode,
  pickModelVariant,
  resolveCatalogForModel,
  resolveDefaultModel,
  resolveEffectiveBotModel,
  resolveExplicitBotModel,
  resolveGroupDisplayName,
  resolveHarnessDefaultModel,
  resolveHarnessPermissionModes,
  resolveRoutineModelContext,
  splitCompactModelDisplay,
  splitThinkingLevelSuffix,
} from './composerModel.ts';

test('resolveDefaultModel handles plain and provider-prefixed global models', () => {
  assert.equal(resolveDefaultModel('', 'claude'), '');
  assert.equal(resolveDefaultModel('  gpt-5.3-codex  ', 'codex'), 'gpt-5.3-codex');
  assert.equal(resolveDefaultModel('anthropic/claude-sonnet-4-5', 'opencode'), 'anthropic/claude-sonnet-4-5');
  assert.equal(resolveDefaultModel('anthropic/claude-sonnet-4-5', 'pi'), 'anthropic/claude-sonnet-4-5');
  assert.equal(resolveDefaultModel('anthropic/claude-sonnet-4-5', ''), 'anthropic/claude-sonnet-4-5');
  assert.equal(resolveDefaultModel('anthropic/claude-sonnet-4-5', 'claude'), '');
  assert.equal(resolveDefaultModel('openai/gpt-5', 'codex'), '');
});

test('resolveExplicitBotModel ignores inherited models and trims explicit values', () => {
  assert.equal(resolveExplicitBotModel(undefined), '');
  assert.equal(
    resolveExplicitBotModel({ model: 'claude-sonnet-4-5', modelInherited: true }),
    ''
  );
  assert.equal(
    resolveExplicitBotModel({ model: '  claude-opus-4-1  ', modelInherited: false }),
    'claude-opus-4-1'
  );
  assert.equal(
    resolveExplicitBotModel({ model: 'gpt-5.3-codex' }),
    'gpt-5.3-codex'
  );
});

test('resolveEffectiveBotModel follows explicit -> populated -> per-harness -> global -> harness default', () => {
  const settings = {
    defaultHarness: 'claude',
    defaultModel: 'anthropic/claude-sonnet-4-5-20250929',
    defaultModels: {
      codex: 'gpt-5.3-codex',
    },
    harnesses: [
      { id: 'claude', label: 'Claude Code', defaultModel: 'claude-sonnet-4-20250514' },
      { id: 'codex', label: 'Codex', defaultModel: 'o4-mini' },
      { id: 'opencode', label: 'OpenCode', defaultModel: 'opencode/big-pickle' },
      { id: 'pi', label: 'Pi' },
    ],
  };

  assert.equal(
    resolveEffectiveBotModel(
      { harness: 'claude', model: 'claude-opus-4-1-20250805', modelInherited: false },
      settings
    ),
    'claude-opus-4-1-20250805'
  );

  assert.equal(
    resolveEffectiveBotModel(
      { harness: 'claude', model: 'claude-haiku-4-5-20251001', modelInherited: true },
      settings
    ),
    'claude-haiku-4-5-20251001'
  );

  assert.equal(
    resolveEffectiveBotModel(
      { harness: 'codex', model: '', modelInherited: true },
      settings
    ),
    'gpt-5.3-codex'
  );

  assert.equal(
    resolveEffectiveBotModel(
      { harness: 'opencode', model: '', modelInherited: true },
      settings
    ),
    'anthropic/claude-sonnet-4-5-20250929'
  );

  assert.equal(
    resolveEffectiveBotModel(
      { harness: 'claude', model: '', modelInherited: true },
      settings
    ),
    'claude-sonnet-4-20250514'
  );

  assert.equal(
    resolveEffectiveBotModel(
      { harness: 'claude', model: '', modelInherited: true },
      { ...settings, defaultModel: 'claude-sonnet-4-5' }
    ),
    'claude-sonnet-4-5'
  );

  assert.equal(
    resolveEffectiveBotModel(
      { harness: 'pi', model: '', modelInherited: true },
      { defaultHarness: 'pi', defaultModel: '', harnesses: [{ id: 'pi', label: 'Pi' }] }
    ),
    ''
  );
  assert.equal(resolveEffectiveBotModel(undefined, settings), '');
});

test('resolveHarnessDefaultModel resolves per-harness, global, and harnessInfo defaults', () => {
  const settings = {
    defaultModel: 'anthropic/claude-sonnet-4-5',
    defaultModels: { codex: 'gpt-5.3-codex' },
    harnesses: [
      { id: 'claude', label: 'Claude Code', defaultModel: 'claude-sonnet-4' },
      { id: 'codex', label: 'Codex', defaultModel: 'o4-mini' },
      { id: 'opencode', label: 'OpenCode' },
    ],
  };

  assert.equal(resolveHarnessDefaultModel('codex', settings), 'gpt-5.3-codex');
  assert.equal(resolveHarnessDefaultModel('opencode', settings), 'anthropic/claude-sonnet-4-5');
  assert.equal(resolveHarnessDefaultModel('claude', settings), 'claude-sonnet-4');
  assert.equal(resolveHarnessDefaultModel('unknown', settings), '');

  const agySettings = {
    defaultHarness: 'agy',
    defaultModel: 'gemini-4-neon-medium',
    defaultModels: {},
    harnesses: [
      { id: 'agy', label: 'Antigravity' },
      { id: 'opencode', label: 'OpenCode' },
    ],
  };
  assert.equal(resolveHarnessDefaultModel('agy', agySettings), 'gemini-4-neon-medium');
  assert.equal(resolveHarnessDefaultModel('opencode', agySettings), '');
});

test('formatCompactModelName strips provider prefix, 8-digit date suffix, and falls back cleanly', () => {
  assert.equal(
    formatCompactModelName('anthropic/claude-sonnet-4-5-20250929', 'Claude Code'),
    'claude-sonnet-4-5'
  );
  assert.equal(
    formatCompactModelName('openrouter/anthropic/claude-3-7-sonnet-20250219', 'OpenCode'),
    'claude-3-7-sonnet'
  );
  assert.equal(
    formatCompactModelName('  claude-opus-4-1-20250805  ', 'Claude Code'),
    'claude-opus-4-1'
  );
  assert.equal(formatCompactModelName('gpt-5.3-codex', 'Codex'), 'gpt-5.3-codex');
  assert.equal(formatCompactModelName('gpt-4o-2024', 'Codex'), 'gpt-4o-2024');
  assert.equal(formatCompactModelName('', 'Claude Code'), 'Claude Code');
  assert.equal(formatCompactModelName('   ', 'Default'), 'Default');
  assert.equal(formatCompactModelName(undefined, 'OpenCode'), 'OpenCode');
  assert.equal(formatCompactModelName('-20250929', 'Default'), 'Default');
  assert.equal(formatCompactModelName('openai/', 'OpenCode'), 'openai/');
});

test('resolveHarnessPermissionModes and clampPermissionMode respect canonical tiers and legacy edit fallback', () => {
  assert.deepEqual(ALL_PERMISSION_MODES, ['auto', 'ask', 'plan']);

  assert.equal(normalizePermissionMode('auto'), 'auto');
  assert.equal(normalizePermissionMode('ask'), 'ask');
  assert.equal(normalizePermissionMode('plan'), 'plan');
  assert.equal(normalizePermissionMode('edit'), 'ask');
  assert.equal(normalizePermissionMode('  EDIT '), 'ask');
  assert.equal(normalizePermissionMode('unknown'), undefined);
  assert.equal(normalizePermissionMode(null), undefined);

  const harnesses = [
    { id: 'claude', label: 'Claude', permissions: { modes: ['auto', 'ask', 'plan'] } },
    { id: 'legacy', label: 'Legacy', permissions: { modes: ['auto', 'edit', 'ask', 'plan'] } },
    { id: 'legacyEditOnly', label: 'LegacyEdit', permissions: { modes: ['auto', 'edit'] } },
    { id: 'codex', label: 'Codex', permissions: { modes: ['auto', 'plan'] } },
    { id: 'grok', label: 'Grok', permissions: { modes: ['auto'] } },
    { id: 'invalid', label: 'Invalid', permissions: { modes: ['bogus'] } },
  ];

  assert.deepEqual(resolveHarnessPermissionModes('claude', harnesses), ['auto', 'ask', 'plan']);
  assert.deepEqual(resolveHarnessPermissionModes('legacy', harnesses), ['auto', 'ask', 'plan']);
  assert.deepEqual(resolveHarnessPermissionModes('legacyEditOnly', harnesses), ['auto', 'ask']);
  assert.deepEqual(resolveHarnessPermissionModes('codex', harnesses), ['auto', 'plan']);
  assert.deepEqual(resolveHarnessPermissionModes('grok', harnesses), ['auto']);
  assert.deepEqual(resolveHarnessPermissionModes('invalid', harnesses), ['auto', 'ask', 'plan']);
  assert.deepEqual(resolveHarnessPermissionModes('unknown', harnesses), ['auto', 'ask', 'plan']);

  assert.equal(clampPermissionMode('plan', ['auto', 'plan']), 'plan');
  assert.equal(clampPermissionMode('edit', ['auto', 'ask', 'plan']), 'ask');
  assert.equal(clampPermissionMode('edit', ['auto', 'plan']), 'auto');
  assert.equal(clampPermissionMode('ask', ['auto', 'plan']), 'auto');
  assert.equal(clampPermissionMode(undefined, ['ask', 'plan']), 'ask');
  assert.equal(clampPermissionMode(null, ['auto', 'ask', 'plan']), 'auto');
  assert.equal(clampPermissionMode('edit', ['auto', 'edit']), 'ask');
  assert.equal(clampPermissionMode('edit', []), 'ask');
});

test('groupModelVariants merges multi-level thinking suffixes and preserves singletons', () => {
  assert.deepEqual(splitThinkingLevelSuffix('gemini-4-neon-xhigh'), {
    base: 'gemini-4-neon',
    level: 'xhigh',
  });
  assert.deepEqual(splitThinkingLevelSuffix('sonnet:high'), {
    base: 'sonnet',
    level: 'high',
  });
  assert.equal(splitThinkingLevelSuffix('provider/high'), null);
  assert.equal(splitThinkingLevelSuffix('gemini-pro-orchestrator-neon'), null);

  const rawAgy = [
    'gemini-4-neon-high',
    'gemini-4-neon-xhigh',
    'gemini-4-neon-medium',
    'gemini-4-neon-low',
    'gemini-pro-orchestrator-neon',
    'claude-opus-5-5-low',
    'claude-opus-5-5-medium',
    'claude-opus-5-5-high',
    'gpt-oss-120b-medium',
    'deepseek-v4.1-flash',
    'deepseek-v4.1-flash-max',
  ];

  const grouped = groupModelVariants(rawAgy);
  assert.deepEqual(
    grouped.map((g) => g.id),
    [
      'gemini-4-neon',
      'gemini-pro-orchestrator-neon',
      'claude-opus-5-5',
      'gpt-oss-120b-medium',
      'deepseek-v4.1-flash',
      'deepseek-v4.1-flash-max',
    ]
  );

  const neon = grouped[0];
  assert.equal(neon.hasVariants, true);
  assert.deepEqual(
    neon.variants.map((v) => v.level),
    ['low', 'medium', 'high', 'xhigh']
  );
  assert.equal(neon.defaultModelId, 'gemini-4-neon-high');

  const opus = grouped[2];
  assert.equal(opus.hasVariants, true);
  assert.deepEqual(
    opus.variants.map((v) => v.level),
    ['low', 'medium', 'high']
  );
  assert.equal(opus.defaultModelId, 'claude-opus-5-5-high');

  assert.equal(grouped[3].hasVariants, false);
  assert.equal(grouped[5].hasVariants, false);

  const hit = findGroupedModel(grouped, 'gemini-4-neon-xhigh');
  assert.equal(hit?.group.id, 'gemini-4-neon');
  assert.equal(hit?.variant.level, 'xhigh');
  assert.equal(pickModelVariant(opus, 'medium'), 'claude-opus-5-5-medium');
  assert.equal(pickModelVariant(opus, 'xhigh'), 'claude-opus-5-5-high');
  assert.equal(pickModelVariant(neon, 'low', 'xhigh'), 'gemini-4-neon-xhigh');

  const agyNames = {
    'gemini-4-neon-high': 'Gemini 4 Neon (High)',
    'gemini-4-neon-xhigh': 'Gemini 4 Neon (XHigh)',
    'gemini-pro-orchestrator-neon': 'Orchestrator (Neon)',
    'gpt-oss-120b-medium': 'GPT-OSS 120B (Medium)',
  };
  assert.deepEqual(splitCompactModelDisplay('gemini-4-neon-xhigh', rawAgy, 'Default', agyNames), {
    label: 'Gemini 4 Neon',
    thinkingLevel: 'xhigh',
  });
  assert.deepEqual(splitCompactModelDisplay('gemini-pro-orchestrator-neon', rawAgy, 'Default', agyNames), {
    label: 'Orchestrator (Neon)',
    thinkingLevel: null,
  });
  assert.deepEqual(splitCompactModelDisplay('gpt-oss-120b-medium', rawAgy, 'Default', agyNames), {
    label: 'GPT-OSS 120B (Medium)',
    thinkingLevel: null,
  });

  assert.equal(humanizeModelSlug('gemini-4-neon'), 'Gemini 4 Neon');
  assert.equal(humanizeModelSlug('claude-opus-5-5'), 'Claude Opus 5.5');
  assert.equal(humanizeModelSlug('gpt-5.3-codex'), 'GPT-5.3 Codex');
  assert.equal(humanizeModelSlug('gpt-oss-120b'), 'GPT-OSS 120B');
  assert.equal(humanizeModelSlug('magpie/acer/auto/deepseek-v4.1-flash'), 'DeepSeek V4.1 Flash');
  assert.equal(humanizeModelSlug('magpie/acer/grok/grok-4.7@500k'), 'Grok 4.7 (500K)');
  assert.equal(humanizeModelSlug('o3'), 'o3');
  assert.equal(formatModelDisplayName('gemini-4-neon-high', agyNames, true), 'Gemini 4 Neon');
  assert.equal(resolveGroupDisplayName(neon, agyNames), 'Gemini 4 Neon');
  assert.equal(resolveGroupDisplayName(opus, null), 'Claude Opus 5.5');
  assert.equal(
    formatCompactModelSummary('gemini-4-neon-xhigh', rawAgy, agyNames, (k) =>
      k === 'thinkingLevel_xhigh' ? 'Extra' : k
    ),
    'Gemini 4 Neon · Extra'
  );
  assert.equal(
    formatCompactModelSummary('gemini-pro-orchestrator-neon', rawAgy, agyNames),
    'Orchestrator (Neon)'
  );

  const resolvedMulti = resolveCatalogForModel(
    'gemini-4-neon-xhigh',
    '',
    [{ id: 'codex' }, { id: 'agy' }],
    { codex: ['gpt-5.3-codex'], agy: rawAgy },
    { agy: agyNames }
  );
  assert.equal(resolvedMulti.matchedHarnessId, 'agy');
  assert.deepEqual(resolvedMulti.catalog, rawAgy);
  assert.deepEqual(resolvedMulti.displayNames, agyNames);

  const rtSettings = {
    defaultHarness: 'claude',
    defaultModel: 'fallback-global',
    defaultModels: {
      claude: 'claude-sonnet-4-6',
      codex: 'gpt-5.3-codex',
    },
    harnesses: [
      { id: 'claude', label: 'Claude Code', installed: true },
      { id: 'codex', label: 'Codex', installed: true },
    ],
  };
  assert.deepEqual(
    resolveRoutineModelContext({
      routineHarness: '',
      botHarness: 'claude',
      botModel: 'claude-opus-4-6',
      settings: rtSettings,
    }),
    {
      effectiveHarness: 'claude',
      isFollowingBot: true,
      resolvedDefaultModel: 'claude-opus-4-6',
    }
  );
  assert.deepEqual(
    resolveRoutineModelContext({
      routineHarness: 'codex',
      botHarness: 'claude',
      botModel: 'claude-opus-4-6',
      settings: rtSettings,
    }),
    {
      effectiveHarness: 'codex',
      isFollowingBot: false,
      resolvedDefaultModel: 'gpt-5.3-codex',
    }
  );
});

test('harnessSupportsNativeSandbox checks both permissions and permissionCapabilities', () => {
  const harnesses = [
    { id: 'codex', label: 'Codex', permissions: { supportsNativeSandbox: true } },
    {
      id: 'claude',
      label: 'Claude Code',
      permissionCapabilities: { supportsNativeSandbox: true },
    },
    { id: 'opencode', label: 'OpenCode', permissions: { supportsNativeSandbox: false } },
    { id: 'pi', label: 'Pi' },
  ];

  assert.equal(harnessSupportsNativeSandbox('codex', harnesses), true);
  assert.equal(harnessSupportsNativeSandbox('claude', harnesses), true);
  assert.equal(harnessSupportsNativeSandbox('opencode', harnesses), false);
  assert.equal(harnessSupportsNativeSandbox('pi', harnesses), false);
  assert.equal(harnessSupportsNativeSandbox('unknown', harnesses), false);
  assert.equal(harnessSupportsNativeSandbox('codex', undefined), false);
});
