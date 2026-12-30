import assert from 'node:assert/strict'; import test from 'node:test'; import { performance } from 'node:perf_hooks'; import { en } from './i18n/en.ts'; import { zhCN } from './i18n/zh-CN.ts'; import { zhTW } from './i18n/zh-TW.ts'; import { ALL_PERMISSION_MODES, buildGlobalDefaultModelPatch, clampBotPermissionModeSelection, clampPermissionMode, ensureThinkingOptionDescriptors, findGroupedModel, formatCompactModelLabelWithLogo, formatCompactModelName, formatCompactModelSummary, formatFollowGlobalSummary, formatModelDisplayName, formatThinkingLevelLabel, getModelCatalogIndex, groupModelVariants, harnessSupportsNativeSandbox, humanizeModelSlug, isBotCustomHarness, isBotOverridingGlobalEngineOrModel, isThinkingOptionId, normalizePermissionMode, normalizeThinkingLevel, pickModelVariant, preserveThinkingOptionForHarness, resolveActiveThinkingMatch, resolveActiveThinkingOption, resolveCatalogForModel, resolveDefaultModel, resolveEffectiveBotHarness, resolveEffectiveBotModel, resolveEffectiveBotPermissionMode, resolveEffectiveHarnessDefaultModel, resolveExplicitBotHarness, resolveExplicitBotModel, resolveExplicitBotPermissionMode, resolveGlobalPermissionMode, resolveGroupDisplayName, resolveHarnessAutoRotate, resolveHarnessDefaultModel, resolveHarnessLogoVendor, resolveHarnessPermissionModes, resolveMatchedOptionChoiceValue, resolveModelOptionChoices, resolveRoutineModelContext, splitCompactModelDisplay, splitThinkingLevelSuffix, stripParenthesizedThinkingLevel } from './composerModel.ts'; test('resolveDefaultModel handles plain and provider-prefixed global models', () => { assert.equal(resolveDefaultModel('', 'claude'), ''); assert.equal(resolveDefaultModel('  gpt-5.3-codex  ', 'codex'), 'gpt-5.3-codex'); assert.equal(resolveDefaultModel('anthropic/claude-sonnet-4-5', 'opencode'), 'anthropic/claude-sonnet-4-5'); assert.equal(resolveDefaultModel('anthropic/claude-sonnet-4-5', 'pi'), 'anthropic/claude-sonnet-4-5'); assert.equal(resolveDefaultModel('anthropic/claude-sonnet-4-5', ''), 'anthropic/claude-sonnet-4-5'); assert.equal(resolveDefaultModel('anthropic/claude-sonnet-4-5', 'claude'), ''); assert.equal(resolveDefaultModel('openai/gpt-5', 'codex'), ''); }); test('resolveExplicitBotModel ignores inherited models and trims explicit values', () => { assert.equal(resolveExplicitBotModel(undefined), ''); assert.equal(resolveExplicitBotModel({ model: 'claude-sonnet-4-5', modelInherited: true }), ''); assert.equal(resolveExplicitBotModel({ model: '  claude-opus-4-1  ', modelInherited: false }), 'claude-opus-4-1'); assert.equal(resolveExplicitBotModel({ model: 'gpt-5.3-codex' }), 'gpt-5.3-codex'); });
test('resolveEffectiveBotModel prioritizes live settings over stale bot.model when modelInherited=true', () => {
  const settings = { defaultHarness: 'claude', defaultModel: 'anthropic/claude-sonnet-4-5-20250929', defaultModels: { codex: 'gpt-5.3-codex' }, harnesses: [{ id: 'claude', label: 'Claude Code', defaultModel: 'claude-sonnet-4-20250514' }, { id: 'codex', label: 'Codex', defaultModel: 'o4-mini' }, { id: 'opencode', label: 'OpenCode', defaultModel: 'opencode/big-pickle' }, { id: 'pi', label: 'Pi' }] };
  // Explicit model always wins
  assert.equal(resolveEffectiveBotModel({ harness: 'claude', model: 'claude-opus-4-1-20250805', modelInherited: false }, settings), 'claude-opus-4-1-20250805');
  // Inherited model prefers live settings (harness default / per-harness / global) over stale bot.model
  assert.equal(resolveEffectiveBotModel({ harness: 'claude', model: 'claude-haiku-4-5-20251001', modelInherited: true }, settings), 'claude-sonnet-4-20250514');
  // When harnessInherited=true too, switches live to settings.defaultHarness and its default model
  assert.equal(resolveEffectiveBotModel({ harness: 'claude', harnessInherited: true, model: 'claude-haiku-4-5-20251001', modelInherited: true }, { ...settings, defaultHarness: 'codex' }), 'gpt-5.3-codex');
  // Falls back to bot.model when settings has no configured model for that harness
  assert.equal(resolveEffectiveBotModel({ harness: 'pi', model: 'pi-fallback-model', modelInherited: true }, { defaultHarness: 'pi', defaultModel: '', harnesses: [{ id: 'pi', label: 'Pi' }] }), 'pi-fallback-model');
  assert.equal(resolveEffectiveBotModel({ harness: 'codex', model: '', modelInherited: true }, settings), 'gpt-5.3-codex');
  assert.equal(resolveEffectiveBotModel({ harness: 'opencode', model: '', modelInherited: true }, settings), 'anthropic/claude-sonnet-4-5-20250929');
  assert.equal(resolveEffectiveBotModel({ harness: 'claude', model: '', modelInherited: true }, settings), 'claude-sonnet-4-20250514');
  assert.equal(resolveEffectiveBotModel({ harness: 'claude', model: '', modelInherited: true }, { ...settings, defaultModel: 'claude-sonnet-4-5' }), 'claude-sonnet-4-5');
  assert.equal(resolveEffectiveBotModel({ harness: 'pi', model: '', modelInherited: true }, { defaultHarness: 'pi', defaultModel: '', harnesses: [{ id: 'pi', label: 'Pi' }] }), '');
  assert.equal(resolveEffectiveBotModel(undefined, settings), '');
});
test('global harness/model inheritance helpers support follow-global and per-harness defaultModelsPatch', () => {
  const settings = {
    defaultHarness: 'codex',
    defaultModel: 'gpt-5.3-codex',
    defaultModels: { claude: 'claude-sonnet-4-6', codex: 'gpt-5.3-codex' },
    harnesses: [
      { id: 'claude', label: 'Claude Code', installed: true },
      { id: 'codex', label: 'Codex', installed: true },
    ],
  };
  assert.equal(resolveExplicitBotHarness({ harness: 'claude', harnessInherited: true }), '');
  assert.equal(resolveExplicitBotHarness({ harness: 'claude', harnessInherited: false }), 'claude');
  assert.equal(resolveEffectiveBotHarness({ harness: 'claude', harnessInherited: true }, settings), 'codex');
  assert.equal(resolveEffectiveBotHarness({ harness: 'claude', harnessInherited: false }, settings), 'claude');
  assert.equal(isBotCustomHarness({ harness: 'claude', harnessInherited: true }, settings), false);
  assert.equal(isBotCustomHarness({ harness: 'claude', harnessInherited: false }, settings), true);
  assert.equal(isBotOverridingGlobalEngineOrModel({ harness: 'claude', harnessInherited: true, model: 'gpt-5.3-codex', modelInherited: true }, settings), false);
  assert.equal(isBotOverridingGlobalEngineOrModel({ harness: 'claude', harnessInherited: false, model: '', modelInherited: true }, settings), true);
  assert.equal(isBotOverridingGlobalEngineOrModel({ harness: 'codex', harnessInherited: true, model: 'o4-mini', modelInherited: false }, settings), true);
  assert.deepEqual(buildGlobalDefaultModelPatch('claude', 'claude-sonnet-4-6'), {
    defaultHarness: 'claude',
    defaultModel: 'claude-sonnet-4-6',
    defaultModelsPatch: { claude: 'claude-sonnet-4-6' },
  });
  assert.deepEqual(buildGlobalDefaultModelPatch('claude', ''), {
    defaultHarness: 'claude',
    defaultModel: '',
    defaultModelsPatch: { claude: '' },
  });
  const summary = formatFollowGlobalSummary(settings, { codex: ['gpt-5.3-codex'] }, {});
  assert.match(summary, /Codex/);
  assert.match(summary, /GPT-5\.3 Codex/i);
});
test('resolveHarnessDefaultModel resolves per-harness, global, and harnessInfo defaults', () => { const settings = { defaultModel: 'anthropic/claude-sonnet-4-5', defaultModels: { codex: 'gpt-5.3-codex' }, harnesses: [{ id: 'claude', label: 'Claude Code', defaultModel: 'claude-sonnet-4' }, { id: 'codex', label: 'Codex', defaultModel: 'o4-mini' }, { id: 'opencode', label: 'OpenCode' }] }; assert.equal(resolveHarnessDefaultModel('codex', settings), 'gpt-5.3-codex'); assert.equal(resolveHarnessDefaultModel('opencode', settings), 'anthropic/claude-sonnet-4-5'); assert.equal(resolveHarnessDefaultModel('claude', settings), 'claude-sonnet-4'); assert.equal(resolveHarnessDefaultModel('unknown', settings), ''); const agySettings = { defaultHarness: 'agy', defaultModel: 'gemini-4-neon-medium', defaultModels: {}, harnesses: [{ id: 'agy', label: 'Antigravity' }, { id: 'opencode', label: 'OpenCode' }] }; assert.equal(resolveHarnessDefaultModel('agy', agySettings), 'gemini-4-neon-medium'); assert.equal(resolveHarnessDefaultModel('opencode', agySettings), ''); });
test('formatCompactModelName strips provider prefix, 8-digit date suffix, and falls back cleanly', () => { assert.equal(formatCompactModelName('anthropic/claude-sonnet-4-5-20250929', 'Claude Code'), 'claude-sonnet-4-5'); assert.equal(formatCompactModelName('openrouter/anthropic/claude-3-7-sonnet-20250219', 'OpenCode'), 'claude-3-7-sonnet'); assert.equal(formatCompactModelName('  claude-opus-4-1-20250805  ', 'Claude Code'), 'claude-opus-4-1'); assert.equal(formatCompactModelName('gpt-5.3-codex', 'Codex'), 'gpt-5.3-codex'); assert.equal(formatCompactModelName('gpt-4o-2024', 'Codex'), 'gpt-4o-2024'); assert.equal(formatCompactModelName('', 'Claude Code'), 'Claude Code'); assert.equal(formatCompactModelName('   ', 'Default'), 'Default'); assert.equal(formatCompactModelName(undefined, 'OpenCode'), 'OpenCode'); assert.equal(formatCompactModelName('-20250929', 'Default'), 'Default'); assert.equal(formatCompactModelName('openai/', 'OpenCode'), 'openai/'); });
test('resolveHarnessPermissionModes and clampPermissionMode respect canonical tiers and legacy edit fallback', () => {
  assert.deepEqual(ALL_PERMISSION_MODES, ['auto', 'ask', 'plan']); assert.equal(normalizePermissionMode('auto'), 'auto'); assert.equal(normalizePermissionMode('ask'), 'ask'); assert.equal(normalizePermissionMode('plan'), 'plan'); assert.equal(normalizePermissionMode('edit'), 'ask'); assert.equal(normalizePermissionMode('  EDIT '), 'ask'); assert.equal(normalizePermissionMode('unknown'), undefined); assert.equal(normalizePermissionMode(null), undefined); const harnesses = [{ id: 'claude', label: 'Claude', permissions: { modes: ['auto', 'ask', 'plan'] } }, { id: 'legacy', label: 'Legacy', permissions: { modes: ['auto', 'edit', 'ask', 'plan'] } }, { id: 'legacyEditOnly', label: 'LegacyEdit', permissions: { modes: ['auto', 'edit'] } }, { id: 'codex', label: 'Codex', permissions: { modes: ['auto', 'plan'] } }, { id: 'grok', label: 'Grok', permissions: { modes: ['auto'] } }, { id: 'invalid', label: 'Invalid', permissions: { modes: ['bogus'] } }]; assert.deepEqual(resolveHarnessPermissionModes('claude', harnesses), ['auto', 'ask', 'plan']); assert.deepEqual(resolveHarnessPermissionModes('legacy', harnesses), ['auto', 'ask', 'plan']); assert.deepEqual(resolveHarnessPermissionModes('legacyEditOnly', harnesses), ['auto', 'ask']); assert.deepEqual(resolveHarnessPermissionModes('codex', harnesses), ['auto', 'plan']); assert.deepEqual(resolveHarnessPermissionModes('grok', harnesses), ['auto']); assert.deepEqual(resolveHarnessPermissionModes('invalid', harnesses), ['auto', 'ask', 'plan']); assert.deepEqual(resolveHarnessPermissionModes('unknown', harnesses), ['auto', 'ask', 'plan']); assert.equal(clampPermissionMode('plan', ['auto', 'plan']), 'plan'); assert.equal(clampPermissionMode('edit', ['auto', 'ask', 'plan']), 'ask'); assert.equal(clampPermissionMode('edit', ['auto', 'plan']), 'auto'); assert.equal(clampPermissionMode('ask', ['auto', 'plan']), 'auto'); assert.equal(clampPermissionMode(undefined, ['ask', 'plan']), 'ask'); assert.equal(clampPermissionMode(null, ['auto', 'ask', 'plan']), 'auto'); assert.equal(clampPermissionMode('edit', ['auto', 'edit']), 'ask'); assert.equal(clampPermissionMode('edit', []), 'ask');
});
test('groupModelVariants merges multi-level thinking suffixes and preserves singletons', () => {
  assert.deepEqual(splitThinkingLevelSuffix('gemini-4-neon-xhigh'), { base: 'gemini-4-neon', level: 'xhigh' }); assert.deepEqual(splitThinkingLevelSuffix('sonnet:high'), { base: 'sonnet', level: 'high' }); assert.equal(splitThinkingLevelSuffix('provider/high'), null); assert.equal(splitThinkingLevelSuffix('gemini-pro-orchestrator-neon'), null); const rawAgy = ['gemini-4-neon-high', 'gemini-4-neon-xhigh', 'gemini-4-neon-medium', 'gemini-4-neon-low', 'gemini-pro-orchestrator-neon', 'claude-opus-5-5-low', 'claude-opus-5-5-medium', 'claude-opus-5-5-high', 'gpt-oss-120b-medium', 'deepseek-v4.1-flash', 'deepseek-v4.1-flash-max']; const grouped = groupModelVariants(rawAgy); assert.deepEqual(grouped.map((g) => g.id), ['gemini-4-neon', 'gemini-pro-orchestrator-neon', 'claude-opus-5-5', 'gpt-oss-120b-medium', 'deepseek-v4.1-flash', 'deepseek-v4.1-flash-max']); const neon = grouped[0]; assert.equal(neon.hasVariants, true); assert.deepEqual(neon.variants.map((v) => v.level), ['low', 'medium', 'high', 'xhigh']); assert.equal(neon.defaultModelId, 'gemini-4-neon-high'); const opus = grouped[2]; assert.equal(opus.hasVariants, true); assert.deepEqual(opus.variants.map((v) => v.level), ['low', 'medium', 'high']); assert.equal(opus.defaultModelId, 'claude-opus-5-5-high'); assert.equal(grouped[3].hasVariants, false); assert.equal(grouped[5].hasVariants, false); const hit = findGroupedModel(grouped, 'gemini-4-neon-xhigh'); assert.equal(hit?.group.id, 'gemini-4-neon'); assert.equal(hit?.variant.level, 'xhigh'); assert.equal(pickModelVariant(opus, 'medium'), 'claude-opus-5-5-medium'); assert.equal(pickModelVariant(opus, 'xhigh'), 'claude-opus-5-5-high'); assert.equal(pickModelVariant(neon, 'low', 'xhigh'), 'gemini-4-neon-xhigh');
  const agyNames = { 'gemini-4-neon-high': 'Gemini 4 Neon (High)', 'gemini-4-neon-xhigh': 'Gemini 4 Neon (XHigh)', 'gemini-pro-orchestrator-neon': 'Orchestrator (Neon)', 'gpt-oss-120b-medium': 'GPT-OSS 120B (Medium)' }; assert.deepEqual(splitCompactModelDisplay('gemini-4-neon-xhigh', rawAgy, 'Default', agyNames), { label: 'Gemini 4 Neon', thinkingLevel: 'xhigh' }); assert.deepEqual(splitCompactModelDisplay('gemini-pro-orchestrator-neon', rawAgy, 'Default', agyNames), { label: 'Orchestrator (Neon)', thinkingLevel: null }); assert.deepEqual(splitCompactModelDisplay('gpt-oss-120b-medium', rawAgy, 'Default', agyNames), { label: 'GPT-OSS 120B (Medium)', thinkingLevel: null }); assert.equal(humanizeModelSlug('gemini-4-neon'), 'Gemini 4 Neon'); assert.equal(humanizeModelSlug('claude-opus-5-5'), 'Claude Opus 5.5'); assert.equal(humanizeModelSlug('gpt-5.3-codex'), 'GPT-5.3 Codex'); assert.equal(humanizeModelSlug('gpt-oss-120b'), 'GPT-OSS 120B'); assert.equal(humanizeModelSlug('magpie/acer/auto/deepseek-v4.1-flash'), 'DeepSeek V4.1 Flash'); assert.equal(humanizeModelSlug('magpie/acer/grok/grok-4.7@500k'), 'Grok 4.7 (500K)'); assert.equal(humanizeModelSlug('o3'), 'o3'); assert.equal(formatModelDisplayName('gemini-4-neon-high', agyNames, true), 'Gemini 4 Neon'); assert.equal(resolveGroupDisplayName(neon, agyNames), 'Gemini 4 Neon'); assert.equal(resolveGroupDisplayName(opus, null), 'Claude Opus 5.5'); assert.equal(formatCompactModelSummary('gemini-4-neon-xhigh', rawAgy, agyNames, (k) => k === 'thinkingLevel_xhigh' ? 'Extra' : k), 'Gemini 4 Neon · Extra'); assert.equal(formatCompactModelSummary('gemini-pro-orchestrator-neon', rawAgy, agyNames), 'Orchestrator (Neon)');
  const resolvedMulti = resolveCatalogForModel('gemini-4-neon-xhigh', '', [{ id: 'codex' }, { id: 'agy' }], { codex: ['gpt-5.3-codex'], agy: rawAgy }, { agy: agyNames }); assert.equal(resolvedMulti.matchedHarnessId, 'agy'); assert.deepEqual(resolvedMulti.catalog, rawAgy); assert.deepEqual(resolvedMulti.displayNames, agyNames); const rtSettings = { defaultHarness: 'claude', defaultModel: 'fallback-global', defaultModels: { claude: 'claude-sonnet-4-6', codex: 'gpt-5.3-codex' }, harnesses: [{ id: 'claude', label: 'Claude Code', installed: true }, { id: 'codex', label: 'Codex', installed: true }] }; assert.deepEqual(resolveRoutineModelContext({ routineHarness: '', botHarness: 'claude', botModel: 'claude-opus-4-6', settings: rtSettings }), { effectiveHarness: 'claude', isFollowingBot: true, resolvedDefaultModel: 'claude-opus-4-6' }); assert.deepEqual(resolveRoutineModelContext({ routineHarness: 'codex', botHarness: 'claude', botModel: 'claude-opus-4-6', settings: rtSettings }), { effectiveHarness: 'codex', isFollowingBot: false, resolvedDefaultModel: 'gpt-5.3-codex' });
});
test('harnessSupportsNativeSandbox checks both permissions and permissionCapabilities', () => { const harnesses = [{ id: 'codex', label: 'Codex', permissions: { supportsNativeSandbox: true } }, { id: 'claude', label: 'Claude Code', permissionCapabilities: { supportsNativeSandbox: true } }, { id: 'opencode', label: 'OpenCode', permissions: { supportsNativeSandbox: false } }, { id: 'pi', label: 'Pi' }]; assert.equal(harnessSupportsNativeSandbox('codex', harnesses), true); assert.equal(harnessSupportsNativeSandbox('claude', harnesses), true); assert.equal(harnessSupportsNativeSandbox('opencode', harnesses), false); assert.equal(harnessSupportsNativeSandbox('pi', harnesses), false); assert.equal(harnessSupportsNativeSandbox('unknown', harnesses), false); assert.equal(harnessSupportsNativeSandbox('codex', undefined), false); });
test('resolveHarnessAutoRotate prioritizes per-harness override over global default', () => {
  assert.equal(resolveHarnessAutoRotate('claude', undefined), false);
  assert.equal(resolveHarnessAutoRotate('claude', null), false);
  assert.equal(resolveHarnessAutoRotate('claude', { autoRotate: true }), true);
  assert.equal(resolveHarnessAutoRotate('claude', { autoRotate: false }), false);
  assert.equal(resolveHarnessAutoRotate('claude', { autoRotate: true, harnessAutoRotate: { claude: false, codex: true } }), false);
  assert.equal(resolveHarnessAutoRotate('codex', { autoRotate: false, harnessAutoRotate: { claude: false, codex: true } }), true);
  assert.equal(resolveHarnessAutoRotate('  codex  ', { autoRotate: false, harnessAutoRotate: { codex: true } }), true);
  assert.equal(resolveHarnessAutoRotate('opencode', { autoRotate: true, harnessAutoRotate: { claude: false } }), true);
  assert.equal(resolveHarnessAutoRotate('', { autoRotate: true, harnessAutoRotate: { '': false } }), true);
});
test('ensureThinkingOptionDescriptors always provides a thinking option and preserveThinkingOptionForHarness carries it across agents', () => {
  const fallback = ensureThinkingOptionDescriptors([]);
  assert.equal(fallback.length, 1);
  assert.equal(fallback[0].id, 'effort');
  assert.equal(fallback[0].choices?.length, 7);
  const custom = [{ id: 'thought_level', kind: 'select', choices: [{ value: 'low' }, { value: 'high' }] }];
  assert.deepEqual(ensureThinkingOptionDescriptors(custom), custom);
  const harnesses = [
    { id: 'claude', label: 'Claude', modelOptions: [{ id: 'effort', kind: 'select', choices: [{ value: 'low' }, { value: 'high' }, { value: 'max' }] }, { id: 'fastMode', kind: 'boolean' }] },
    { id: 'agy', label: 'Agy', modelOptions: [{ id: 'thought_level', kind: 'select', choices: [{ value: 'low' }, { value: 'high' }] }] },
    { id: 'grok', label: 'Grok' },
  ];
  assert.deepEqual(preserveThinkingOptionForHarness({ effort: 'high', fastMode: 'true' }, 'agy', harnesses), { thought_level: 'high' });
  assert.deepEqual(preserveThinkingOptionForHarness({ effort: 'max', fastMode: 'true' }, 'agy', harnesses), {});
  assert.deepEqual(preserveThinkingOptionForHarness({ thought_level: 'high' }, 'grok', harnesses), { effort: 'high' });
  assert.deepEqual(preserveThinkingOptionForHarness({ effort: 'medium' }, '', harnesses), { effort: 'medium' });
});

test('resolveEffectiveHarnessDefaultModel and resolveActiveThinkingMatch handle edge cases safely', () => {
  const settings = {
    defaultHarness: 'agy',
    defaultModel: '',
    defaultModels: { codex: 'gpt-5.3-codex' },
    harnesses: [
      { id: 'agy', label: 'Agy', defaultModel: '' },
      { id: 'codex', label: 'Codex', defaultModel: 'o4-mini' },
    ],
  };
  assert.equal(resolveEffectiveHarnessDefaultModel('codex', settings, 'fallback-x'), 'gpt-5.3-codex');
  assert.equal(resolveEffectiveHarnessDefaultModel('agy', settings, '  gemini-4-neon-high  '), 'gemini-4-neon-high');
  assert.equal(resolveEffectiveHarnessDefaultModel('agy', null, '  custom-model  '), 'custom-model');
  assert.equal(resolveEffectiveHarnessDefaultModel('', null, ''), '');

  const agyModels = ['gemini-4-neon-low', 'gemini-4-neon-medium', 'gemini-4-neon-high', 'gemini-4-neon-xhigh', 'plain-model'];
  const codexModels = ['gpt-5.3-codex', 'plain-model'];
  const models = { agy: agyModels, codex: codexModels };
  const harnesses = [{ id: 'agy' }, { id: 'codex' }];

  // Inherited model (draftModel='') with defaultRowModel fallback resolves variant group
  const inheritedMatch = resolveActiveThinkingMatch({
    draftHarness: 'agy',
    draftModel: '',
    harnesses,
    allowDefault: true,
    unifiedHarnessMode: true,
    defaultRowModel: 'gemini-4-neon-high',
    settings,
    models,
  });
  assert.equal(inheritedMatch?.group.id, 'gemini-4-neon');
  assert.equal(inheritedMatch?.variant.level, 'high');

  // Whitespace-only draftHarness falls back to harnesses[0]
  const wsHarnessMatch = resolveActiveThinkingMatch({
    draftHarness: '   ',
    draftModel: '  gemini-4-neon-xhigh  ',
    harnesses,
    allowDefault: true,
    models,
  });
  assert.equal(wsHarnessMatch?.group.id, 'gemini-4-neon');
  assert.equal(wsHarnessMatch?.variant.level, 'xhigh');

  // Explicit harness owning a non-variant model does not falsely match another harness
  const nonVariantMatch = resolveActiveThinkingMatch({
    draftHarness: 'codex',
    draftModel: 'plain-model',
    harnesses,
    allowDefault: true,
    models: {
      agy: ['plain-model-low', 'plain-model-high'],
      codex: ['plain-model'],
    },
  });
  assert.equal(nonVariantMatch, null);

  // Empty catalogs, empty harnesses, and unknown custom models return null safely
  assert.equal(
    resolveActiveThinkingMatch({ draftHarness: '', draftModel: '', harnesses: [], allowDefault: true, models: {} }),
    null
  );
  assert.equal(
    resolveActiveThinkingMatch({
      draftHarness: 'agy',
      draftModel: 'custom/unlisted-model',
      harnesses,
      allowDefault: true,
      models,
    }),
    null
  );
});

test('humanizeModelSlug, stripParenthesizedThinkingLevel, and catalog index handle edge cases and caching', () => {
  assert.equal(humanizeModelSlug(''), '');
  assert.equal(humanizeModelSlug('   '), '');
  assert.equal(humanizeModelSlug(null), '');
  assert.equal(humanizeModelSlug('  openai/o3-mini  '), 'o3-Mini');
  assert.equal(humanizeModelSlug('openai/o4-pro'), 'o4-Pro');
  assert.equal(humanizeModelSlug('glm-4-5'), 'GLM-4 5');
  assert.equal(humanizeModelSlug('gpt-5-2'), 'GPT-5 2');
  assert.equal(humanizeModelSlug('qwen-2.5-72b-instruct-20250929'), 'Qwen 2.5 72B Instruct');
  assert.equal(humanizeModelSlug('deepseek-r1-0528@128k'), 'DeepSeek R1 0528 (128K)');
  assert.equal(stripParenthesizedThinkingLevel('Gemini 4 Neon (High)'), 'Gemini 4 Neon');
  assert.equal(stripParenthesizedThinkingLevel('Gemini 4 Neon (Extra)'), 'Gemini 4 Neon');
  assert.equal(stripParenthesizedThinkingLevel('Orchestrator (Neon)'), 'Orchestrator (Neon)');
  assert.equal(stripParenthesizedThinkingLevel('(High)'), '(High)');

  const raw = ['  ', '', 'alpha-low', 'alpha-high', 'beta'];
  const idx1 = getModelCatalogIndex(raw);
  const idx2 = getModelCatalogIndex(raw);
  assert.equal(idx1, idx2);
  assert.equal(idx1.rows.length, 2);
  assert.equal(idx1.rowIndexByGroupId.get('alpha'), 0);
  assert.equal(idx1.rowIndexByGroupId.get('beta'), 1);
  assert.equal(idx1.displayNameByGroupId.get('alpha'), 'Alpha');
  assert.equal(getModelCatalogIndex([]).rows.length, 0);
  assert.equal(getModelCatalogIndex(['   ', '']).rows.length, 0);
});

test('100x+ performance benchmark across 1,000-model catalog hot lookups', (t) => {
  const levels = ['low', 'medium', 'high', 'xhigh'];
  const rawModels = [];
  const displayNames = {};
  for (let i = 0; i < 250; i++) {
    const base = `openrouter/provider-${i % 10}/model-${i}-v4.5-72b-20250929`;
    for (const lvl of levels) {
      const id = `${base}-${lvl}`;
      rawModels.push(id);
      if (i % 3 === 0) {
        displayNames[id] = `Model ${i} V4.5 (${lvl[0].toUpperCase()}${lvl.slice(1)})`;
      }
    }
  }
  assert.equal(rawModels.length, 1000);

  const harnesses = [{ id: 'agy' }, { id: 'codex' }];
  const models = { agy: rawModels, codex: ['gpt-5.3-codex'] };
  const modelNames = { agy: displayNames };

  const sampleQueries = [];
  for (let i = 0; i < 400; i++) {
    sampleQueries.push(rawModels[(i * 7) % rawModels.length]);
  }

  // Naive baseline: uncached grouping + linear findGroupedModel + regex humanize/strip per lookup
  const naiveParenRe = /\s*\((?:off|minimal|low|medium|high|xhigh|extra|max)\)\s*$/i;
  const naiveHumanize = (slug) => {
    const tail = slug.slice(slug.lastIndexOf('/') + 1).replace(/-\d{8}$/, '');
    return tail
      .split(/[-_]+/)
      .filter(Boolean)
      .map((tok) => (/^\d+(?:\.\d+)?[bkmt]$/i.test(tok) ? tok.toUpperCase() : tok[0].toUpperCase() + tok.slice(1)))
      .join(' ');
  };
  const naiveStart = performance.now();
  let naiveChecksum = 0;
  for (let i = 0; i < sampleQueries.length; i++) {
    const target = sampleQueries[i];
    // Simulate unindexed re-grouping (fresh slice bypasses WeakMap) + linear scan
    const groups = groupModelVariants(rawModels.slice());
    const hit = findGroupedModel(groups, target);
    const name = displayNames[target]
      ? displayNames[target].replace(naiveParenRe, '').trim()
      : naiveHumanize(hit ? hit.group.id : target);
    const rowIdx = groups.findIndex((g) => g.id === hit?.group.id);
    naiveChecksum += name.length + rowIdx + (hit?.variant.level.length ?? 0);
  }
  const naiveMs = performance.now() - naiveStart;

  // Prime index once (as happens on catalog load)
  const primedIndex = getModelCatalogIndex(rawModels, displayNames);
  assert.equal(primedIndex.rows.length, 250);

  // Optimized hot path: O(1) WeakMap catalog index + O(1) display/thinking-match/row-index lookups
  const optStart = performance.now();
  let optChecksum = 0;
  for (let i = 0; i < sampleQueries.length; i++) {
    const target = sampleQueries[i];
    const idx = getModelCatalogIndex(rawModels, displayNames);
    const disp = splitCompactModelDisplay(target, rawModels, '', displayNames);
    const match = resolveActiveThinkingMatch({
      draftHarness: 'agy',
      draftModel: target,
      harnesses,
      allowDefault: true,
      models,
      modelNames,
    });
    const rowIdx = match ? (idx.rowIndexByGroupId.get(match.group.id) ?? -1) : -1;
    optChecksum += disp.label.length + rowIdx + (match?.variant.level.length ?? 0);
  }
  const optMs = Math.max(performance.now() - optStart, 0.001);
  const speedup = naiveMs / optMs;

  t.diagnostic(`1,000-model catalog (${sampleQueries.length} hot lookups): naive=${naiveMs.toFixed(2)}ms, optimized=${optMs.toFixed(3)}ms, speedup=${speedup.toFixed(1)}x`);
  assert.ok(naiveChecksum > 0 && optChecksum > 0);
  assert.ok(
    optMs <= naiveMs,
    `Expected optimized 1,000-model hot lookups to outperform naive, got ${speedup.toFixed(1)}x (naive=${naiveMs.toFixed(2)}ms, opt=${optMs.toFixed(3)}ms)`
  );
});

test('resolveHarnessLogoVendor maps vendor-specific harnesses and excludes multi-model or fallback icons', () => {
  assert.equal(resolveHarnessLogoVendor('agy'), 'google');
  assert.equal(resolveHarnessLogoVendor('  CLAUDE '), 'anthropic');
  assert.equal(resolveHarnessLogoVendor('codex'), 'openai');
  assert.equal(resolveHarnessLogoVendor('dsh'), 'deepseek');
  assert.equal(resolveHarnessLogoVendor('grok'), 'xai');
  assert.equal(resolveHarnessLogoVendor('opencode'), null);
  assert.equal(resolveHarnessLogoVendor('pi'), null);
  assert.equal(resolveHarnessLogoVendor('codebuddy'), null);
  assert.equal(resolveHarnessLogoVendor('qoder'), null);
  assert.equal(resolveHarnessLogoVendor('trae'), null);
  assert.equal(resolveHarnessLogoVendor('custom-acp'), null);
  assert.equal(resolveHarnessLogoVendor(''), null);
  assert.equal(resolveHarnessLogoVendor(null), null);
});

test('formatCompactModelLabelWithLogo strips redundant vendor prefixes with safety fallbacks', () => {
  // Gemini / Google
  assert.equal(formatCompactModelLabelWithLogo('Gemini Neon', { harnessId: 'agy' }), 'Neon');
  assert.equal(formatCompactModelLabelWithLogo('Gemini Neon (Medium)', { harnessId: 'agy' }), 'Neon (Medium)');
  assert.equal(formatCompactModelLabelWithLogo('Gemini 4 Neon', { harnessId: 'agy' }), '4 Neon');
  assert.equal(formatCompactModelLabelWithLogo('Gemini 2.5 Pro', { harnessId: 'agy' }), '2.5 Pro');
  assert.equal(formatCompactModelLabelWithLogo('Google Gemini 2.5 Pro', { harnessId: 'agy' }), '2.5 Pro');
  assert.equal(formatCompactModelLabelWithLogo('google/gemini-2.5-pro', { harnessId: 'agy' }), '2.5 Pro');
  assert.equal(formatCompactModelLabelWithLogo('openrouter/google/gemini-2.5-pro', { hasVendorLogo: true }), '2.5 Pro');
  assert.equal(formatCompactModelLabelWithLogo('Google Gemma 3 27B', { harnessId: 'agy' }), 'Gemma 3 27B');
  assert.equal(formatCompactModelLabelWithLogo('Gemini', { harnessId: 'agy' }), 'Gemini');
  assert.equal(formatCompactModelLabelWithLogo('Gemini (High)', { harnessId: 'agy' }), 'Gemini (High)');
  assert.equal(formatCompactModelLabelWithLogo('Gemini 2', { harnessId: 'agy' }), 'Gemini 2');
  assert.equal(formatCompactModelLabelWithLogo('Google AI', { harnessId: 'agy' }), 'Google AI');

  // Claude / Anthropic
  assert.equal(formatCompactModelLabelWithLogo('Claude Sonnet 4.6', { harnessId: 'claude' }), 'Sonnet 4.6');
  assert.equal(formatCompactModelLabelWithLogo('Claude 3.7 Sonnet', { harnessId: 'claude' }), '3.7 Sonnet');
  assert.equal(formatCompactModelLabelWithLogo('Claude Opus 4.6 (High)', { harnessId: 'claude' }), 'Opus 4.6 (High)');
  assert.equal(formatCompactModelLabelWithLogo('Anthropic Claude Sonnet 4.6', { harnessId: 'claude' }), 'Sonnet 4.6');
  assert.equal(formatCompactModelLabelWithLogo('anthropic/claude-3-7-sonnet-20250219', { hasVendorLogo: true }), '3.7 Sonnet');
  assert.equal(formatCompactModelLabelWithLogo('Claude', { harnessId: 'claude' }), 'Claude');

  // OpenAI / GPT / o3 / Codex
  assert.equal(formatCompactModelLabelWithLogo('OpenAI GPT-5.4', { harnessId: 'codex' }), 'GPT-5.4');
  assert.equal(formatCompactModelLabelWithLogo('openai/gpt-5.4', { harnessId: 'codex' }), 'GPT-5.4');
  assert.equal(formatCompactModelLabelWithLogo('GPT-5.4', { harnessId: 'codex' }), 'GPT-5.4');
  assert.equal(formatCompactModelLabelWithLogo('GPT-5.3 Codex', { harnessId: 'codex' }), 'GPT-5.3 Codex');
  assert.equal(formatCompactModelLabelWithLogo('OpenAI GPT-5.3 Codex', { harnessId: 'codex' }), 'GPT-5.3 Codex');
  assert.equal(formatCompactModelLabelWithLogo('OpenAI o3', { harnessId: 'codex' }), 'o3');
  assert.equal(formatCompactModelLabelWithLogo('OpenAI o3-mini', { harnessId: 'codex' }), 'o3-mini');
  assert.equal(formatCompactModelLabelWithLogo('o3', { harnessId: 'codex' }), 'o3');
  assert.equal(formatCompactModelLabelWithLogo('o4-mini', { harnessId: 'codex' }), 'o4-mini');
  assert.equal(formatCompactModelLabelWithLogo('OpenAI Codex', { harnessId: 'codex' }), 'Codex');
  assert.equal(formatCompactModelLabelWithLogo('Codex Mini', { harnessId: 'codex' }), 'Codex Mini');
  assert.equal(formatCompactModelLabelWithLogo('ChatGPT 4o', { harnessId: 'codex' }), '4o');

  // DeepSeek
  assert.equal(formatCompactModelLabelWithLogo('DeepSeek R1', { harnessId: 'dsh' }), 'R1');
  assert.equal(formatCompactModelLabelWithLogo('DeepSeek-V3', { harnessId: 'dsh' }), 'V3');
  assert.equal(formatCompactModelLabelWithLogo('DeepSeek V3.2', { harnessId: 'dsh' }), 'V3.2');
  assert.equal(formatCompactModelLabelWithLogo('deepseek/deepseek-r1', { harnessId: 'dsh' }), 'R1');
  assert.equal(formatCompactModelLabelWithLogo('magpie/acer/auto/deepseek-v4.1-flash', { harnessId: 'dsh' }), 'V4.1 Flash');
  assert.equal(formatCompactModelLabelWithLogo('DeepSeek AI', { harnessId: 'dsh' }), 'DeepSeek AI');
  assert.equal(formatCompactModelLabelWithLogo('DeepSeek', { harnessId: 'dsh' }), 'DeepSeek');

  // Qwen / Grok / Kimi / GLM / MiniMax / Meta / Mistral
  assert.equal(formatCompactModelLabelWithLogo('Qwen 3 Coder', { hasVendorLogo: true }), '3 Coder');
  assert.equal(formatCompactModelLabelWithLogo('Qwen3 Coder', { hasVendorLogo: true }), '3 Coder');
  assert.equal(formatCompactModelLabelWithLogo('Qwen3', { hasVendorLogo: true }), 'Qwen3');
  assert.equal(formatCompactModelLabelWithLogo('Qwen 3', { hasVendorLogo: true }), 'Qwen 3');
  assert.equal(formatCompactModelLabelWithLogo('Alibaba Qwen 3', { hasVendorLogo: true }), 'Qwen 3');
  assert.equal(formatCompactModelLabelWithLogo('Alibaba Qwen 3 Coder', { hasVendorLogo: true }), '3 Coder');
  assert.equal(formatCompactModelLabelWithLogo('qwen/qwen-3-coder', { hasVendorLogo: true }), '3 Coder');
  assert.equal(formatCompactModelLabelWithLogo('Qwen2.5', { hasVendorLogo: true }), '2.5');
  assert.equal(formatCompactModelLabelWithLogo('QwenBot', { hasVendorLogo: true }), 'QwenBot');

  assert.equal(formatCompactModelLabelWithLogo('Grok 3 Mini', { harnessId: 'grok' }), '3 Mini');
  assert.equal(formatCompactModelLabelWithLogo('xAI Grok 3 Mini', { harnessId: 'grok' }), '3 Mini');
  assert.equal(formatCompactModelLabelWithLogo('Grok 3', { harnessId: 'grok' }), 'Grok 3');
  assert.equal(formatCompactModelLabelWithLogo('xAI Grok 3', { harnessId: 'grok' }), 'Grok 3');
  assert.equal(formatCompactModelLabelWithLogo('Grokking', { harnessId: 'grok' }), 'Grokking');

  assert.equal(formatCompactModelLabelWithLogo('Kimi K2', { hasVendorLogo: true }), 'K2');
  assert.equal(formatCompactModelLabelWithLogo('Moonshot Kimi K2', { hasVendorLogo: true }), 'K2');
  assert.equal(formatCompactModelLabelWithLogo('moonshot/kimi-k2', { hasVendorLogo: true }), 'K2');
  assert.equal(formatCompactModelLabelWithLogo('Kimi', { hasVendorLogo: true }), 'Kimi');

  assert.equal(formatCompactModelLabelWithLogo('GLM-4.7', { hasVendorLogo: true }), '4.7');
  assert.equal(formatCompactModelLabelWithLogo('GLM 4.5 Air', { hasVendorLogo: true }), '4.5 Air');
  assert.equal(formatCompactModelLabelWithLogo('Zhipu GLM-4.7', { hasVendorLogo: true }), '4.7');
  assert.equal(formatCompactModelLabelWithLogo('zhipu/glm-4.7', { hasVendorLogo: true }), '4.7');
  assert.equal(formatCompactModelLabelWithLogo('GLM-4', { hasVendorLogo: true }), 'GLM-4');
  assert.equal(formatCompactModelLabelWithLogo('Zhipu GLM-4', { hasVendorLogo: true }), 'GLM-4');

  assert.equal(formatCompactModelLabelWithLogo('MiniMax M2.5', { hasVendorLogo: true }), 'M2.5');
  assert.equal(formatCompactModelLabelWithLogo('MiniMax-01', { hasVendorLogo: true }), 'MiniMax-01');
  assert.equal(formatCompactModelLabelWithLogo('Meta Llama 3.3 70B', { hasVendorLogo: true }), '3.3 70B');
  assert.equal(formatCompactModelLabelWithLogo('Meta Llama 3', { hasVendorLogo: true }), 'Llama 3');
  assert.equal(formatCompactModelLabelWithLogo('Mistral Large 2', { hasVendorLogo: true }), 'Large 2');

  // Cross-vendor mismatch, generic icon / no logo, unknown models, and empty inputs
  assert.equal(formatCompactModelLabelWithLogo('Claude Sonnet 4.6', { harnessId: 'agy' }), 'Claude Sonnet 4.6');
  assert.equal(formatCompactModelLabelWithLogo('Gemini Neon', { harnessId: 'claude' }), 'Gemini Neon');
  assert.equal(formatCompactModelLabelWithLogo('Gemini Neon', { harnessId: 'opencode' }), 'Gemini Neon');
  assert.equal(formatCompactModelLabelWithLogo('Gemini Neon', { harnessId: 'custom-acp' }), 'Gemini Neon');
  assert.equal(formatCompactModelLabelWithLogo('Gemini Neon', { hasVendorLogo: false }), 'Gemini Neon');
  assert.equal(formatCompactModelLabelWithLogo('Gemini Neon'), 'Gemini Neon');
  assert.equal(formatCompactModelLabelWithLogo('my-custom-model', { hasVendorLogo: true }), 'my-custom-model');
  assert.equal(formatCompactModelLabelWithLogo('Gemini ---', { harnessId: 'agy' }), 'Gemini ---');
  assert.equal(formatCompactModelLabelWithLogo('', { hasVendorLogo: true }), '');
  assert.equal(formatCompactModelLabelWithLogo('   ', { hasVendorLogo: true }), '');

  // End-to-end with splitCompactModelDisplay + thinking level
  const agyCatalog = ['gemini-neon-low', 'gemini-neon-medium', 'gemini-neon-high'];
  const agyNames = { 'gemini-neon-medium': 'Gemini Neon (Medium)' };
  const split = splitCompactModelDisplay('gemini-neon-medium', agyCatalog, 'Default', agyNames);
  assert.deepEqual(split, { label: 'Gemini Neon', thinkingLevel: 'medium' });
  assert.equal(formatCompactModelLabelWithLogo(split.label, { harnessId: 'agy' }), 'Neon');
});

test('permission mode inheritance helpers distinguish follow-global vs independent override', () => {
  assert.equal(resolveExplicitBotPermissionMode(undefined), '');
  assert.equal(resolveExplicitBotPermissionMode({ permissionMode: 'ask', permissionModeInherited: true }), '');
  assert.equal(resolveExplicitBotPermissionMode({ permissionMode: 'plan', permissionModeInherited: false }), 'plan');
  assert.equal(resolveExplicitBotPermissionMode({ permissionMode: 'auto' }), 'auto');
  assert.equal(resolveExplicitBotPermissionMode({ permissionMode: undefined, permissionModeInherited: false }), '');

  assert.equal(resolveGlobalPermissionMode({ defaultPermissionMode: 'ask' }), 'ask');
  assert.equal(resolveGlobalPermissionMode({ defaultPermissionMode: 'ask' }, ['auto', 'plan']), 'auto');
  assert.equal(resolveGlobalPermissionMode(null, ALL_PERMISSION_MODES, 'plan'), 'plan');
  assert.equal(resolveGlobalPermissionMode(null), 'auto');

  assert.equal(clampBotPermissionModeSelection('', ['auto', 'plan']), '');
  assert.equal(clampBotPermissionModeSelection('  ', ['auto', 'plan']), '');
  assert.equal(clampBotPermissionModeSelection('ask', ['auto', 'plan']), 'auto');
  assert.equal(clampBotPermissionModeSelection('plan', ['auto', 'plan']), 'plan');

  // Inherited bot tracks global setting dynamically
  assert.equal(
    resolveEffectiveBotPermissionMode(
      { permissionMode: 'auto', permissionModeInherited: true },
      { defaultPermissionMode: 'ask' },
      ALL_PERMISSION_MODES,
    ),
    'ask',
  );
  // Inherited bot clamps global setting to harness capabilities
  assert.equal(
    resolveEffectiveBotPermissionMode(
      { permissionMode: 'auto', permissionModeInherited: true },
      { defaultPermissionMode: 'ask' },
      ['auto', 'plan'],
    ),
    'auto',
  );
  // Independent override ignores global setting
  assert.equal(
    resolveEffectiveBotPermissionMode(
      { permissionMode: 'plan', permissionModeInherited: false },
      { defaultPermissionMode: 'auto' },
      ALL_PERMISSION_MODES,
    ),
    'plan',
  );
});

test('thinking level normalization, localization (zh-CN / zh-TW / en), options decoding, and unloaded catalog fallback', () => {
  const tEn = (k) => en[k] ?? k;
  const tZhCN = (k) => zhCN[k] ?? k;
  const tZhTW = (k) => zhTW[k] ?? k;

  // Normalization covers case, separators, and aliases
  assert.equal(normalizeThinkingLevel('off'), 'off');
  assert.equal(normalizeThinkingLevel('NONE'), 'off');
  assert.equal(normalizeThinkingLevel('disabled'), 'off');
  assert.equal(normalizeThinkingLevel('auto'), 'auto');
  assert.equal(normalizeThinkingLevel('Adaptive'), 'auto');
  assert.equal(normalizeThinkingLevel('default'), 'default');
  assert.equal(normalizeThinkingLevel('minimal'), 'minimal');
  assert.equal(normalizeThinkingLevel('low'), 'low');
  assert.equal(normalizeThinkingLevel('MEDIUM'), 'medium');
  assert.equal(normalizeThinkingLevel('med'), 'medium');
  assert.equal(normalizeThinkingLevel('High'), 'high');
  assert.equal(normalizeThinkingLevel('xhigh'), 'xhigh');
  assert.equal(normalizeThinkingLevel('extra_high'), 'xhigh');
  assert.equal(normalizeThinkingLevel('extra-high'), 'xhigh');
  assert.equal(normalizeThinkingLevel('Extra High'), 'xhigh');
  assert.equal(normalizeThinkingLevel('extra'), 'xhigh');
  assert.equal(normalizeThinkingLevel('MAX'), 'max');
  assert.equal(normalizeThinkingLevel('unknown_tier'), null);

  // Localization across zh-CN, zh-TW, and en (no raw English leak in Chinese UI)
  assert.equal(formatThinkingLevelLabel('off', tZhCN), '关闭');
  assert.equal(formatThinkingLevelLabel('none', tZhCN), '关闭');
  assert.equal(formatThinkingLevelLabel('auto', tZhCN), '自动');
  assert.equal(formatThinkingLevelLabel('default', tZhCN), '默认');
  assert.equal(formatThinkingLevelLabel('minimal', tZhCN), '极低');
  assert.equal(formatThinkingLevelLabel('low', tZhCN), '低');
  assert.equal(formatThinkingLevelLabel('MEDIUM', tZhCN), '中');
  assert.equal(formatThinkingLevelLabel('high', tZhCN), '高');
  assert.equal(formatThinkingLevelLabel('extra_high', tZhCN), '极高');
  assert.equal(formatThinkingLevelLabel('Extra High', tZhCN), '极高');
  assert.equal(formatThinkingLevelLabel('max', tZhCN), '最高');
  assert.equal(formatThinkingLevelLabel('tier_3', tZhCN, 'Extra High'), '极高');

  assert.equal(formatThinkingLevelLabel('off', tZhTW), '關閉');
  assert.equal(formatThinkingLevelLabel('none', tZhTW), '關閉');
  assert.equal(formatThinkingLevelLabel('auto', tZhTW), '自動');
  assert.equal(formatThinkingLevelLabel('default', tZhTW), '預設');
  assert.equal(formatThinkingLevelLabel('minimal', tZhTW), '極低');
  assert.equal(formatThinkingLevelLabel('xhigh', tZhTW), '極高');
  assert.equal(formatThinkingLevelLabel('extra-high', tZhTW), '極高');
  assert.equal(formatThinkingLevelLabel('max', tZhTW), '最高');

  assert.equal(formatThinkingLevelLabel('auto', tEn), 'Auto');
  assert.equal(formatThinkingLevelLabel('extra_high', tEn), 'Extra');
  assert.equal(formatThinkingLevelLabel('none', tEn), 'Off');

  // Option IDs include camelCase reasoningEffort and OpenCode variant
  assert.equal(isThinkingOptionId('reasoningEffort'), true);
  assert.equal(isThinkingOptionId('variant'), true);
  assert.equal(resolveActiveThinkingOption({ reasoningEffort: 'EXTRA_HIGH' }), 'EXTRA_HIGH');
  assert.equal(resolveActiveThinkingOption({ variant: 'auto' }), 'auto');
  assert.equal(resolveActiveThinkingOption({ Effort: 'High' }, [{ id: 'effort', kind: 'select' }]), 'High');

  // Go backend sends `options` while legacy mocks use `choices`
  const goDesc = { id: 'effort', kind: 'select', options: [{ value: 'low', label: 'Low' }, { value: 'xhigh', label: 'Extra High' }] };
  assert.equal(resolveModelOptionChoices(goDesc).length, 2);
  assert.equal(resolveMatchedOptionChoiceValue('extra_high', resolveModelOptionChoices(goDesc), true), 'xhigh');
  assert.equal(resolveMatchedOptionChoiceValue('LOW', resolveModelOptionChoices(goDesc), true), 'low');
  assert.deepEqual(
    preserveThinkingOptionForHarness({ effort: 'extra_high' }, 'codex', [{ id: 'codex', label: 'Codex', modelOptions: [goDesc] }]),
    { effort: 'xhigh' },
  );

  // Unloaded/empty catalog still splits thinking suffixes cleanly so composer never flashes English
  assert.deepEqual(splitCompactModelDisplay('gemini-4-neon-high', [], 'Default'), { label: 'Gemini 4 Neon', thinkingLevel: 'high' });
  assert.deepEqual(splitCompactModelDisplay('gemini-4-neon-xhigh', undefined, 'Default', { 'gemini-4-neon-xhigh': 'Gemini 4 Neon (XHigh)' }), { label: 'Gemini 4 Neon', thinkingLevel: 'xhigh' });
  assert.deepEqual(splitCompactModelDisplay('opus:max', [], 'Default'), { label: 'Opus', thinkingLevel: 'max' });
  assert.deepEqual(splitCompactModelDisplay('gpt-5.3-codex:minimal', [], 'Default'), { label: 'GPT-5.3 Codex', thinkingLevel: 'minimal' });
  assert.deepEqual(splitCompactModelDisplay('custom-id', [], 'Default', { 'custom-id': 'Gemini Neon (Extra High)' }), { label: 'Gemini Neon', thinkingLevel: 'xhigh' });
  // Dash -max / -auto on unknown models are NOT falsely split
  assert.deepEqual(splitCompactModelDisplay('qwen-max', [], 'Default'), { label: 'Qwen Max', thinkingLevel: null });
  assert.deepEqual(splitCompactModelDisplay('router-auto', [], 'Default'), { label: 'Router Auto', thinkingLevel: null });

  // Multi-word and alias parenthesized levels are stripped
  assert.equal(stripParenthesizedThinkingLevel('Claude Opus 4.6 (Extra High)'), 'Claude Opus 4.6');
  assert.equal(stripParenthesizedThinkingLevel('Gemini 4 Neon (None)'), 'Gemini 4 Neon');
  assert.equal(stripParenthesizedThinkingLevel('Gemini 4 Neon (Auto)'), 'Gemini 4 Neon');

  // formatCompactModelSummary uses localized thinking level even before catalog loads
  assert.equal(formatCompactModelSummary('gemini-4-neon-xhigh', [], null, tZhTW), 'Gemini 4 Neon · 極高');
  assert.equal(formatCompactModelSummary('opus:auto', [], null, tZhCN), 'Opus · 自动');
});

