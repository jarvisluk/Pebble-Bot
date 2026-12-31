import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import {
  formatVaultAutoReuseText,
  isCardItemResolved,
  isTaskSystemCard,
  isVaultAutoReusedReceipt,
  isVaultOverwriteCard,
  isVaultSaveCard,
  resolveActionCardItems,
  resolveCardActionLabel,
  resolveCardEyebrow,
  resolveCardItemStatusLabel,
  resolveCardTaskAttribution,
  resolveSystemCardCopy,
  resolveSystemFieldLabel,
  resolveSystemFieldValue,
  resolveTakeoverBadge,
  resolveTakeoverOpenDesktopInvocation,
  resolveTakeoverTerminalState,
  resolveTaskCardTerminalDetail,
  resolveTaskCardTerminalState,
  resolveVaultCardErrorText,
  resolveVaultSaveTerminalState,
} from './actionCardModel.ts';
import { SUPPORTED_LANGS, translate } from './i18n.ts';
import { classifyI18nKey } from './i18nNamespaces.ts';

const FROZEN_KEYS = [
  'secretReceiptVaultAuto',
  'cardTakeoverBadge',
  'cardTakeoverTitle',
  'cardTakeoverOpenAction',
  'cardTakeoverResolved',
  'cardTakeoverRevoked',
  'cardTakeoverSuperseded',
  'cardTakeoverCancelled',
  'cardFieldApp',
];

test('frozen 9-locale i18n keys exist across all locales and classify into core', () => {
  for (const key of FROZEN_KEYS) {
    assert.equal(classifyI18nKey(key), 'core', `${key} should belong to core namespace`);
    for (const loc of SUPPORTED_LANGS) {
      const val = translate(loc, key, { name: 'GitHub' });
      assert.notEqual(val, key, `missing translation for ${key} in ${loc}`);
      assert.ok(val.trim().length > 0, `empty translation for ${key} in ${loc}`);
      if (key === 'secretReceiptVaultAuto') {
        assert.ok(val.includes('GitHub'), `secretReceiptVaultAuto should interpolate {name} in ${loc}`);
      }
    }
  }
  assert.equal(translate('en', 'secretReceiptVaultAuto', { name: 'AWS' }), 'Auto-reused Vault · AWS');
  assert.equal(translate('zh-CN', 'secretReceiptVaultAuto', { name: 'AWS' }), '已自动复用 Vault · AWS');
  assert.equal(translate('zh-TW', 'secretReceiptVaultAuto', { name: 'AWS' }), '已自動復用 Vault · AWS');
});

test('vault auto-reuse receipt is distinguished from manual secret receipt', () => {
  const tEn = (k, vars) => translate('en', k, vars);
  const tZh = (k, vars) => translate('zh-CN', k, vars);

  const autoCard = {
    id: 'rcpt_1',
    kind: 'secret_receipt',
    code: 'vault_auto_reused',
    title: 'Fallback Title',
    resultSummary: 'Binance Login',
    status: 'confirmed',
    resolvedActionId: 'saved',
  };
  const manualCard = {
    id: 'rcpt_2',
    kind: 'secret_receipt',
    title: 'API Key',
    status: 'confirmed',
    resolvedActionId: 'saved',
  };

  assert.equal(isVaultAutoReusedReceipt(autoCard), true);
  assert.equal(isVaultAutoReusedReceipt(manualCard), false);
  assert.equal(formatVaultAutoReuseText(autoCard, tEn), 'Auto-reused Vault · Binance Login');
  assert.equal(formatVaultAutoReuseText(autoCard, tZh), '已自动复用 Vault · Binance Login');
  assert.equal(
    formatVaultAutoReuseText({ title: 'Stripe Key', resultSummary: '' }, tEn),
    'Auto-reused Vault · Stripe Key',
  );
});

test('takeover_progress card localizes badge, title, App/Device fields, actions, and terminal outcomes', () => {
  const tEn = (k) => translate('en', k);
  const tZh = (k) => translate('zh-CN', k);

  const pendingCard = {
    id: 'card_to_1',
    kind: 'info',
    code: 'takeover_progress',
    badge: 'Takeover · predator',
    title: 'Human takeover required',
    description: 'Scan the QR code in Chrome and approve the passkey prompt.\nClick Resume once the dashboard loads.',
    fields: [
      { label: 'Device', value: 'predator' },
      { label: 'App', value: 'Google Chrome' },
    ],
    actions: [
      {
        id: 'open_desktop',
        label: 'Take over',
        kind: 'takeover_open_desktop',
        style: 'primary',
        payload: { target: 'local', originHostId: 'predator-a0c1', botId: 'forge' },
      },
    ],
    status: 'pending',
  };

  const copyEn = resolveSystemCardCopy(pendingCard, tEn);
  assert.equal(copyEn.badge, 'Takeover · predator');
  assert.equal(copyEn.title, 'Human takeover required');
  assert.equal(copyEn.description, pendingCard.description);
  assert.equal(copyEn.isTakeover, true);

  const copyZh = resolveSystemCardCopy(pendingCard, tZh);
  assert.equal(copyZh.badge, '人工接管 · predator');
  assert.equal(copyZh.title, '需要人工接管');
  assert.equal(copyZh.description, pendingCard.description);

  assert.equal(resolveTakeoverBadge({ badge: 'Mac mini' }, tZh), '人工接管 · Mac mini');
  assert.equal(resolveTakeoverBadge({ badge: 'Takeover' }, tEn), 'Takeover');
  assert.equal(resolveTakeoverBadge({ badge: '', actions: [{ id: 'a', label: 'Open', payload: { targetName: 'Studio' } }] }, tZh), '人工接管 · Studio');

  assert.equal(resolveSystemFieldLabel('takeover_progress', 'App', tEn), 'App');
  assert.equal(resolveSystemFieldLabel('takeover_progress', 'App', tZh), '应用');
  assert.equal(resolveSystemFieldLabel('takeover_progress', 'Device', tZh), '设备');

  assert.equal(resolveCardActionLabel(pendingCard.actions[0], tEn), 'Take over');
  assert.equal(resolveCardActionLabel(pendingCard.actions[0], tZh), '前往接管');

  assert.deepEqual(resolveTakeoverOpenDesktopInvocation(pendingCard.actions[0], { activeBotId: 'main' }), {
    target: 'host:predator-a0c1',
    botId: 'forge',
  });
  assert.deepEqual(
    resolveTakeoverOpenDesktopInvocation(
      { payload: { target: 'local:virtual:work' } },
      { messageOriginHost: 'node-b', activeBotId: 'main' },
    ),
    { target: 'host:node-b:virtual:work', botId: 'main' },
  );

  assert.equal(resolveTakeoverTerminalState(pendingCard), null);
  assert.deepEqual(
    resolveTakeoverTerminalState({ code: 'takeover_progress', status: 'confirmed', resolvedActionId: 'resolved' }),
    { key: 'cardTakeoverResolved', tone: 'confirmed' },
  );
  assert.deepEqual(
    resolveTakeoverTerminalState({ code: 'takeover_progress', status: 'dismissed', resolvedActionId: 'revoked' }),
    { key: 'cardTakeoverRevoked', tone: 'dismissed' },
  );
  assert.deepEqual(
    resolveTakeoverTerminalState({ code: 'takeover_progress', status: 'dismissed', resolvedActionId: 'superseded' }),
    { key: 'cardTakeoverSuperseded', tone: 'dismissed' },
  );
  assert.deepEqual(
    resolveTakeoverTerminalState({ code: 'takeover_progress', status: 'dismissed', resolvedActionId: 'cancelled' }),
    { key: 'cardTakeoverCancelled', tone: 'dismissed' },
  );
  assert.deepEqual(
    resolveTakeoverTerminalState({ code: 'takeover_progress', status: 'superseded' }),
    { key: 'cardTakeoverSuperseded', tone: 'dismissed' },
  );
});

test('ActionCard wiring and non-truncating takeover banner CSS remain intact', () => {
  const msgRowSrc = readFileSync(new URL('../components/chat/MessageRow.tsx', import.meta.url), 'utf8');
  assert.ok(msgRowSrc.includes('onOpenDesktopTarget={onOpenDesktopTarget}'), 'MessageRow must pass onOpenDesktopTarget to ActionCard');

  const actionCardSrc = readFileSync(new URL('../components/ActionCard.tsx', import.meta.url), 'utf8');
  assert.ok(actionCardSrc.includes("act.kind === 'takeover_open_desktop'"), 'ActionCard must intercept takeover_open_desktop');
  assert.ok(actionCardSrc.includes('sc-vault-auto-receipt'), 'ActionCard must render lightweight vault auto-reuse receipt');

  const stageCss = readFileSync(new URL('../styles/features/stage.css', import.meta.url), 'utf8');
  const toReasonRule = stageCss.match(/\.to-banner-reason\s*\{[^}]*\}/)?.[0] || '';
  assert.ok(toReasonRule.includes('white-space: normal'), '.to-banner-reason must wrap lines');
  assert.ok(toReasonRule.includes('word-break: break-word'), '.to-banner-reason must break long words');
  assert.equal(toReasonRule.includes('nowrap'), false, '.to-banner-reason must not use nowrap');
  assert.equal(toReasonRule.includes('ellipsis'), false, '.to-banner-reason must not use ellipsis');

  const desktopCss = readFileSync(new URL('../styles/features/desktop-stage.css', import.meta.url), 'utf8');
  const dReasonRule = desktopCss.match(/\.d-takeover-reason\s*\{[^}]*\}/)?.[0] || '';
  assert.ok(dReasonRule.includes('white-space: normal'), '.d-takeover-reason must wrap lines');
  assert.ok(dReasonRule.includes('word-break: break-word'), '.d-takeover-reason must break long words');
  assert.equal(dReasonRule.includes('nowrap'), false, '.d-takeover-reason must not use nowrap');
  assert.equal(dReasonRule.includes('ellipsis'), false, '.d-takeover-reason must not use ellipsis');
});

test('dream_global_rule card localizes badge, title, description, per-item actions, statuses, and legacy choice compatibility', () => {
  const tEn = (k) => translate('en', k);
  const tZh = (k) => translate('zh-CN', k);

  const perItemCard = {
    id: 'card_dream_1',
    kind: 'info',
    code: 'dream_global_rule',
    badge: 'Dream',
    title: 'Global rule auto-activated',
    description: 'Active by default.',
    items: [
      {
        id: 'mem_1',
        title: 'Rule With Project',
        description: 'Run race tests.',
        badge: 'pebble',
        status: 'pending',
        actions: [
          { id: 'demote', label: 'Keep in project only', kind: 'memory_demote_to_project', style: 'secondary' },
          { id: 'revert', label: 'Revert', kind: 'memory_revert_global', style: 'danger' },
        ],
      },
      {
        id: 'mem_2',
        title: 'Rule Without Project',
        description: 'Use explicit dates.',
        status: 'confirmed',
        resolvedActionId: 'revert',
        resolvedActionKind: 'memory_revert_global',
      },
    ],
    status: 'pending',
  };

  assert.equal(resolveSystemCardCopy(perItemCard, tEn).title, 'Global rule auto-activated');
  assert.equal(resolveSystemCardCopy(perItemCard, tZh).title, '已自动生效全局规则');
  assert.equal(resolveSystemCardCopy(perItemCard, tZh).description, '默认持续生效，可随时一键撤回或降为仅留本项目。');
  assert.equal(resolveSystemFieldLabel('dream_global_rule', 'Rule', tZh), '规则');
  assert.equal(resolveSystemFieldLabel('dream_global_rule', 'Project', tZh), '项目');
  assert.equal(resolveCardActionLabel(perItemCard.items[0].actions[0], tZh), '降为仅留本项目');
  assert.equal(resolveCardActionLabel(perItemCard.items[0].actions[1], tZh), '撤回');
  assert.equal(isCardItemResolved(perItemCard.items[0]), false);
  assert.equal(isCardItemResolved(perItemCard.items[1]), true);
  assert.equal(resolveCardItemStatusLabel(perItemCard.items[1], tZh), '已撤回');
  assert.equal(resolveCardItemStatusLabel(perItemCard.items[1], tEn), 'Reverted');
  assert.equal(
    resolveCardItemStatusLabel({ status: 'confirmed', resolvedActionId: 'demote', resolvedActionKind: 'memory_demote_to_project' }, tZh),
    '已降为仅留本项目',
  );

  // When no rule has a source project, subtitle drops the demote mention.
  const revertOnlyCard = {
    ...perItemCard,
    items: [
      {
        id: 'mem_only',
        title: 'Global Only Rule',
        status: 'pending',
        actions: [{ id: 'revert', label: 'Revert', kind: 'memory_revert_global', style: 'danger' }],
      },
    ],
  };
  assert.equal(resolveSystemCardCopy(revertOnlyCard, tZh).description, '默认持续生效，可随时一键撤回。');
  assert.equal(resolveSystemCardCopy(revertOnlyCard, tEn).description, 'Active by default. Revert anytime.');

  // Legacy choice dream_global_rule card converts safely to non-radio per-item entries.
  const legacyChoiceCard = {
    id: 'card_dream_legacy',
    kind: 'choice',
    code: 'dream_global_rule',
    title: 'Global rule auto-activated',
    status: 'pending',
    selectedOption: 'mem_a',
    options: [
      { id: 'mem_a', label: 'Rule A', description: 'Desc A', badge: 'pebble' },
      { id: 'mem_b', label: 'Rule B', description: 'Desc B' },
    ],
    actions: [{ id: 'revert', label: 'Revert', kind: 'memory_revert_global', style: 'danger' }],
  };
  const derived = resolveActionCardItems(legacyChoiceCard);
  assert.equal(derived.length, 2);
  assert.deepEqual(derived[0].actions.map((a) => a.kind), ['memory_demote_to_project', 'memory_revert_global']);
  assert.deepEqual(derived[1].actions.map((a) => a.kind), ['memory_revert_global']);

  // New 9-locale Dream card i18n keys exist across all supported locales.
  for (const key of ['cardDreamGlobalRuleDescRevertOnly', 'cardDreamGlobalRuleStatusDemoted', 'cardDreamGlobalRuleStatusReverted']) {
    assert.equal(classifyI18nKey(key), 'core', `${key} should belong to core namespace`);
    for (const loc of SUPPORTED_LANGS) {
      const val = translate(loc, key);
      assert.notEqual(val, key, `missing translation for ${key} in ${loc}`);
      assert.ok(val.trim().length > 0, `empty translation for ${key} in ${loc}`);
    }
  }

  const actionCardSrc = readFileSync(new URL('../components/ActionCard.tsx', import.meta.url), 'utf8');
  assert.ok(actionCardSrc.includes('resolveActionCardItems(card)'), 'ActionCard must use resolveActionCardItems');
  assert.ok(actionCardSrc.includes('className="ac-items"'), 'ActionCard must render non-radio per-item list');
});

const VAULT_SAVE_I18N_KEYS = [
  'cardFieldVaultItem',
  'cardFieldVaultKind',
  'cardFieldVaultSource',
  'cardFieldVaultSummary',
  'cardFieldVaultTarget',
  'cardVaultErrExpired',
  'cardVaultErrSystemProtected',
  'cardVaultKindApiEnv',
  'cardVaultKindOsPassword',
  'cardVaultKindPersonalInfo',
  'cardVaultKindSshKey',
  'cardVaultKindWebsiteLogin',
  'cardVaultOverwriteApproveAction',
  'cardVaultOverwriteBadge',
  'cardVaultOverwriteTitle',
  'cardVaultOverwriteWarning',
  'cardVaultSaveApproveAction',
  'cardVaultSaveBadge',
  'cardVaultSaveRejectAction',
  'cardVaultSaveTitle',
  'cardVaultStatusCancelled',
  'cardVaultStatusExpired',
  'cardVaultStatusRejected',
  'cardVaultStatusSaved',
  'cardVaultStatusUpdated',
];

test('vault save proposal 9-locale i18n keys exist across all locales and classify into core', () => {
  for (const key of VAULT_SAVE_I18N_KEYS) {
    assert.equal(classifyI18nKey(key), 'core', `${key} should belong to core namespace`);
    for (const loc of SUPPORTED_LANGS) {
      const val = translate(loc, key);
      assert.notEqual(val, key, `missing translation for ${key} in ${loc}`);
      assert.ok(val.trim().length > 0, `empty translation for ${key} in ${loc}`);
    }
  }
});

test('vault_save_proposal and vault_save_overwrite cards localize copy, fields, actions, terminal states, and errors', () => {
  const tEn = (k) => translate('en', k);
  const tZh = (k) => translate('zh-CN', k);

  const createCard = {
    id: 'card_vs_1',
    kind: 'confirm',
    code: 'vault_save_proposal',
    badge: 'Vault',
    title: 'OpenAI Production',
    fields: [
      { label: 'Item', value: 'OpenAI Production' },
      { label: 'Type', value: 'api_env' },
      { label: 'Source', value: 'OpenAI Console' },
      { label: 'Summary', value: 'OPENAI_API_KEY=••••9876', mono: true },
    ],
    actions: [
      { id: 'reject', label: 'Reject', kind: 'vault_save_reject', style: 'secondary', payload: { proposalId: 'vsp_1' } },
      { id: 'approve', label: 'Approve & Save', kind: 'vault_save_approve', style: 'primary', payload: { proposalId: 'vsp_1', overwrite: false } },
    ],
    status: 'pending',
  };

  assert.equal(isVaultSaveCard(createCard), true);
  assert.equal(isVaultOverwriteCard(createCard), false);

  const copyCreateEn = resolveSystemCardCopy(createCard, tEn);
  assert.equal(copyCreateEn.badge, 'Vault');
  assert.equal(copyCreateEn.title, 'Save to Vault');
  assert.equal(copyCreateEn.isWarn, false);
  assert.equal(copyCreateEn.isVaultSave, true);
  assert.equal(copyCreateEn.isVaultOverwrite, false);

  const copyCreateZh = resolveSystemCardCopy(createCard, tZh);
  assert.equal(copyCreateZh.title, '存入 Vault');
  assert.equal(resolveSystemFieldLabel('vault_save_proposal', 'Item', tZh), '条目名称');
  assert.equal(resolveSystemFieldLabel('vault_save_proposal', 'Type', tZh), '凭据类型');
  assert.equal(resolveSystemFieldLabel('vault_save_proposal', 'Source', tZh), '来源 / 用途');
  assert.equal(resolveSystemFieldLabel('vault_save_proposal', 'Summary', tZh), '脱敏摘要');
  assert.equal(resolveSystemFieldLabel('vault_save_overwrite', 'Existing item', tZh), '已有条目');

  assert.equal(resolveSystemFieldValue('vault_save_proposal', 'Type', 'api_env', tZh), 'API 密钥 / 环境变量');
  assert.equal(resolveSystemFieldValue('vault_save_proposal', 'Type', 'website_login', tEn), 'Website Login');
  assert.equal(resolveSystemFieldValue('vault_save_proposal', 'Type', 'ssh_key', tZh), 'SSH 密钥');
  assert.equal(resolveSystemFieldValue('vault_save_proposal', 'Type', 'os_password', tEn), 'System Password');
  assert.equal(resolveSystemFieldValue('vault_save_proposal', 'Type', 'personal_info', tZh), '机密笔记');

  assert.equal(resolveCardActionLabel(createCard.actions[0], tZh), '拒绝');
  assert.equal(resolveCardActionLabel(createCard.actions[1], tZh), '同意存入');

  const overwriteCard = {
    ...createCard,
    id: 'card_vs_2',
    code: 'vault_save_overwrite',
    actions: [
      { id: 'reject', label: 'Reject', kind: 'vault_save_reject', style: 'secondary', payload: { proposalId: 'vsp_2' } },
      { id: 'approve', label: 'Approve & Overwrite', kind: 'vault_save_approve', style: 'primary', payload: { proposalId: 'vsp_2', overwrite: true } },
    ],
  };
  assert.equal(isVaultOverwriteCard(overwriteCard), true);
  const copyOverwriteZh = resolveSystemCardCopy(overwriteCard, tZh);
  assert.equal(copyOverwriteZh.isWarn, true);
  assert.equal(copyOverwriteZh.isVaultOverwrite, true);
  assert.equal(copyOverwriteZh.title, '覆盖更新已有 Vault 条目');
  assert.equal(resolveCardActionLabel(overwriteCard.actions[1], tZh), '同意覆盖更新');

  assert.equal(resolveVaultSaveTerminalState(createCard), null);
  assert.deepEqual(
    resolveVaultSaveTerminalState({ code: 'vault_save_proposal', status: 'confirmed', resolvedActionId: 'saved' }),
    { key: 'cardVaultStatusSaved', tone: 'confirmed' },
  );
  assert.deepEqual(
    resolveVaultSaveTerminalState({ code: 'vault_save_overwrite', status: 'confirmed', resolvedActionId: 'updated' }),
    { key: 'cardVaultStatusUpdated', tone: 'confirmed' },
  );
  assert.deepEqual(
    resolveVaultSaveTerminalState({ code: 'vault_save_proposal', status: 'dismissed', resolvedActionId: 'rejected' }),
    { key: 'cardVaultStatusRejected', tone: 'dismissed' },
  );
  assert.deepEqual(
    resolveVaultSaveTerminalState({ code: 'vault_save_proposal', status: 'dismissed', resolvedActionId: 'expired' }),
    { key: 'cardVaultStatusExpired', tone: 'dismissed' },
  );
  assert.deepEqual(
    resolveVaultSaveTerminalState({ code: 'vault_save_proposal', status: 'dismissed', resolvedActionId: 'cancelled' }),
    { key: 'cardVaultStatusCancelled', tone: 'dismissed' },
  );

  assert.equal(resolveVaultCardErrorText('vault_proposal_expired', 'raw', tZh), '该保存请求已过期，请让 Bot 重新发起。');
  assert.equal(resolveVaultCardErrorText('vault_system_managed_protected', 'raw', tEn), 'System-managed Vault items cannot be modified by bot proposals.');
  assert.equal(resolveVaultCardErrorText('other_err', 'raw', tEn), 'raw');

  const actionCardSrc = readFileSync(new URL('../components/ActionCard.tsx', import.meta.url), 'utf8');
  assert.ok(actionCardSrc.includes('cardVaultOverwriteWarning'), 'ActionCard must render overwrite warning banner');
  assert.ok(actionCardSrc.includes('ac-vault-terminal'), 'ActionCard must render vault terminal state');
});

test('task_stalled and recovery cards deduplicate Task title in eyebrow and use Recent progress wording', () => {
  const tEn = (k) => translate('en', k);
  const tZhCN = (k) => translate('zh-CN', k);
  const tZhTW = (k) => translate('zh-TW', k);

  const stalledCard = {
    id: 'card_stall_1',
    kind: 'confirm',
    code: 'task_stalled',
    badge: 'May be stalled',
    title: 'Sub-bot has no new progress',
    taskTitle: 'Very long sub-task title that should not be repeated twice in the card',
    fields: [
      { label: 'Task', value: 'Very long sub-task title that should not be repeated twice in the card' },
      { label: 'Silent', value: '11m' },
      { label: 'Last action', value: 'Sub-agent' },
      { label: 'Summary', value: 'Waiting for sub-agent' },
    ],
    status: 'pending',
  };

  // When a Task field is present without a taskAlias, eyebrow MUST omit taskTitle to avoid duplication.
  assert.equal(resolveCardEyebrow(stalledCard, resolveSystemCardCopy(stalledCard, tZhCN).badge), '疑似卡住');
  assert.equal(resolveCardEyebrow(stalledCard, resolveSystemCardCopy(stalledCard, tEn).badge), 'May be stalled');

  // When a short Ripple @alias is set and differs from Task value, eyebrow keeps "@alias · badge".
  assert.equal(
    resolveCardEyebrow({ ...stalledCard, taskAlias: 'builder' }, resolveSystemCardCopy(stalledCard, tZhCN).badge),
    '@builder · 疑似卡住',
  );
  // If Task value itself is already "@builder", do not duplicate it in eyebrow.
  assert.equal(
    resolveCardEyebrow(
      { ...stalledCard, taskAlias: 'builder', fields: [{ label: 'Task', value: '@builder' }] },
      resolveSystemCardCopy(stalledCard, tZhCN).badge,
    ),
    '疑似卡住',
  );

  // Cards without a Task field retain taskTitle in eyebrow.
  assert.equal(
    resolveCardEyebrow({ taskTitle: 'Browser Checkout', fields: [{ label: 'Device', value: 'mac' }] }, 'Takeover'),
    'Browser Checkout · Takeover',
  );

  // Summary/Progress field label MUST say Recent progress / 最近进展 / 最近進展 (never "中断前进度" / "中斷前進度").
  assert.equal(resolveSystemFieldLabel('task_stalled', 'Summary', tEn), 'Recent progress');
  assert.equal(resolveSystemFieldLabel('task_stalled', 'Summary', tZhCN), '最近进展');
  assert.equal(resolveSystemFieldLabel('task_stalled', 'Summary', tZhTW), '最近進展');
  for (const loc of SUPPORTED_LANGS) {
    const lbl = translate(loc, 'cardFieldProgress');
    assert.ok(lbl.trim().length > 0 && lbl !== 'cardFieldProgress', `cardFieldProgress missing in ${loc}`);
    assert.equal(lbl.includes('中断前'), false, `cardFieldProgress in ${loc} must not say 中断前`);
    assert.equal(lbl.includes('中斷前'), false, `cardFieldProgress in ${loc} must not say 中斷前`);
  }

  const cardsCss = readFileSync(new URL('../styles/features/cards.css', import.meta.url), 'utf8');
  assert.ok(cardsCss.includes('.ac-eyebrow-txt') && cardsCss.includes('text-overflow: ellipsis'), 'cards.css must truncate long eyebrow text');
  assert.ok(cardsCss.includes('.ac-field-val.is-clamp') && cardsCss.includes('-webkit-line-clamp: 2'), 'cards.css must clamp long Task field values');
});

const TASK_STALL_TERMINAL_I18N_KEYS = [
  'cardTaskDetailAutoAborted',
  'cardTaskDetailAutoAbortedAction',
  'cardTaskDetailKeepWaitingExtended',
  'cardTaskDetailQuotaPaused',
  'cardTaskDetailRedispatchedTask',
  'cardTaskDetailResumedAction',
  'cardTaskDetailResumedAfterRestart',
  'cardTaskDetailResumedProgress',
  'cardTaskDetailResumedUser',
  'cardTaskStatusAutoAborted',
  'cardTaskStatusCompleted',
  'cardTaskStatusFailed',
  'cardTaskStatusKeptWaiting',
  'cardTaskStatusRedispatched',
  'cardTaskStatusResumed',
  'cardTaskStatusStopped',
];

test('task stall terminal 9-locale i18n keys exist across all locales, classify into core, and interpolate placeholders', () => {
  for (const key of TASK_STALL_TERMINAL_I18N_KEYS) {
    assert.equal(classifyI18nKey(key), 'core', `${key} should belong to core namespace`);
    for (const loc of SUPPORTED_LANGS) {
      const val = translate(loc, key, {
        time: '30m',
        action: 'go test',
        minutes: 45,
        taskId: 'tsk_new_1',
      });
      assert.notEqual(val, key, `missing translation for ${key} in ${loc}`);
      assert.ok(val.trim().length > 0, `empty translation for ${key} in ${loc}`);
      assert.equal(val.includes('{'), false, `unreplaced placeholder in ${key} (${loc}): ${val}`);
    }
  }
  assert.equal(translate('zh-CN', 'cardTaskStatusResumed'), '已恢复');
  assert.equal(translate('zh-CN', 'cardTaskStatusCompleted'), '已完成');
  assert.equal(translate('zh-CN', 'cardTaskStatusFailed'), '已失败');
  assert.equal(translate('zh-CN', 'cardTaskStatusAutoAborted'), '已自动中止');
  assert.equal(translate('zh-CN', 'cardTaskStatusKeptWaiting'), '已继续等待');
  assert.equal(translate('zh-CN', 'cardTaskStatusStopped'), '已中止');
  assert.equal(translate('zh-CN', 'cardTaskStatusRedispatched'), '已重派');
});

test('resolveCardTaskAttribution extracts sub-task title across new, alias, and legacy cards', () => {
  assert.equal(isTaskSystemCard({ code: 'task_stalled' }), true);
  assert.equal(isTaskSystemCard({ code: 'task_recovery_confirm' }), true);
  assert.equal(isTaskSystemCard({ code: 'task_recovery_offline' }), true);
  assert.equal(isTaskSystemCard({ code: 'takeover_progress' }), false);

  assert.equal(
    resolveCardTaskAttribution({ taskTitle: 'Build Android release APK', fields: [{ label: 'Task', value: 'Fallback' }] }),
    'Build Android release APK',
  );
  assert.equal(
    resolveCardTaskAttribution({ taskAlias: 'builder', taskTitle: 'Build Android release APK' }),
    '@builder · Build Android release APK',
  );
  assert.equal(
    resolveCardTaskAttribution({ taskAlias: 'builder', taskTitle: '@builder' }),
    '@builder',
  );
  // Legacy card without taskTitle falls back to Task field
  assert.equal(
    resolveCardTaskAttribution({ fields: [{ label: 'Task', value: 'Legacy parser job' }, { label: 'Silent', value: '12m' }] }),
    'Legacy parser job',
  );
  // Minimal card falls back to taskId, then empty string
  assert.equal(resolveCardTaskAttribution({ taskId: 'tsk_42' }), 'tsk_42');
  assert.equal(resolveCardTaskAttribution({}), '');
});

test('resolveTaskCardTerminalState distinguishes every backend resolvedReason and handles legacy fallbacks', () => {
  // Pending card returns null
  assert.equal(resolveTaskCardTerminalState({ code: 'task_stalled', status: 'pending' }), null);
  // Non-task card returns null
  assert.equal(resolveTaskCardTerminalState({ code: 'takeover_progress', status: 'dismissed', resolvedReason: 'resumed' }), null);

  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'dismissed', resolvedReason: 'resumed' }),
    { reason: 'resumed', key: 'cardTaskStatusResumed', tone: 'confirmed' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'dismissed', resolvedReason: 'completed' }),
    { reason: 'completed', key: 'cardTaskStatusCompleted', tone: 'confirmed' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'dismissed', resolvedReason: 'failed' }),
    { reason: 'failed', key: 'cardTaskStatusFailed', tone: 'failed' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'dismissed', resolvedReason: 'auto_aborted' }),
    { reason: 'auto_aborted', key: 'cardTaskStatusAutoAborted', tone: 'warn' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'confirmed', resolvedReason: 'keep_waiting' }),
    { reason: 'keep_waiting', key: 'cardTaskStatusKeptWaiting', tone: 'confirmed' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'confirmed', resolvedReason: 'stop' }),
    { reason: 'stop', key: 'cardTaskStatusStopped', tone: 'dismissed' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'confirmed', resolvedReason: 'redispatch' }),
    { reason: 'redispatch', key: 'cardTaskStatusRedispatched', tone: 'confirmed' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_recovery_confirm', status: 'confirmed', resolvedReason: 'resume' }),
    { reason: 'resume', key: 'cardTaskStatusResumed', tone: 'confirmed' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_recovery_offline', status: 'dismissed', resolvedReason: 'cancelled' }),
    { reason: 'cancelled', key: 'cardStatusDismissed', tone: 'dismissed' },
  );

  // Legacy cards without resolvedReason fall back to resolvedActionId (including legacy auto_stopped)
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'dismissed', resolvedActionId: 'auto_stopped' }),
    { reason: 'auto_aborted', key: 'cardTaskStatusAutoAborted', tone: 'warn' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'dismissed', resolvedActionId: 'resumed' }),
    { reason: 'resumed', key: 'cardTaskStatusResumed', tone: 'confirmed' },
  );
  // Legacy card with only resolvedLabel
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'dismissed', resolvedLabel: 'Completed' }),
    { reason: 'completed', key: 'cardTaskStatusCompleted', tone: 'confirmed' },
  );
  // Bare legacy card with no reason/actionId/label degrades cleanly without crashing
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'dismissed' }),
    { reason: '', key: 'cardStatusDismissed', tone: 'dismissed' },
  );
  assert.deepEqual(
    resolveTaskCardTerminalState({ code: 'task_stalled', status: 'confirmed' }),
    { reason: '', key: 'cardStatusConfirmed', tone: 'confirmed' },
  );
});

test('resolveTaskCardTerminalDetail localizes backend summaries, suppresses redundant boilerplate, and preserves custom notes', () => {
  const tZh = (k, vars) => translate('zh-CN', k, vars);
  const tEn = (k, vars) => translate('en', k, vars);

  const resumedState = { reason: 'resumed', key: 'cardTaskStatusResumed', tone: 'confirmed' };
  assert.equal(
    resolveTaskCardTerminalDetail({ resultSummary: 'Task resumed progress (go test ./...)' }, resumedState, tZh),
    '已恢复进展（go test ./...）',
  );
  assert.equal(
    resolveTaskCardTerminalDetail({ resultSummary: 'Task resumed progress (go test ./...)' }, resumedState, tEn),
    'Resumed progress (go test ./...)',
  );
  assert.equal(
    resolveTaskCardTerminalDetail({ resultSummary: 'Task resumed producing progress' }, resumedState, tZh),
    '任务已恢复新进展',
  );
  assert.equal(
    resolveTaskCardTerminalDetail({ resultSummary: 'Task auto-resumed after restart' }, resumedState, tZh),
    '重启后已自动恢复',
  );
  assert.equal(
    resolveTaskCardTerminalDetail({ resultSummary: 'Task resumed on follow-up' }, resumedState, tZh),
    '收到新消息后已恢复执行',
  );

  const completedState = { reason: 'completed', key: 'cardTaskStatusCompleted', tone: 'confirmed' };
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Task completed' }, completedState, tZh), '');
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Task turn completed' }, completedState, tZh), '');

  const failedState = { reason: 'failed', key: 'cardTaskStatusFailed', tone: 'failed' };
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Task failed: exit status 1' }, failedState, tZh), 'exit status 1');
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Task paused due to model quota/rate limit' }, failedState, tZh), '因模型配额或限流已暂停');
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Task ended with error' }, failedState, tZh), '');

  const autoAbortState = { reason: 'auto_aborted', key: 'cardTaskStatusAutoAborted', tone: 'warn' };
  assert.equal(
    resolveTaskCardTerminalDetail({ resultSummary: 'Auto-stopped after 30m with no progress (last action: run_command)' }, autoAbortState, tZh),
    '连续 30m 无进展，已自动中止（run_command）',
  );
  assert.equal(
    resolveTaskCardTerminalDetail({ resultSummary: 'Auto-stopped after 30m with no progress' }, autoAbortState, tZh),
    '连续 30m 无进展，已自动止损中止',
  );

  const keepWaitingState = { reason: 'keep_waiting', key: 'cardTaskStatusKeptWaiting', tone: 'confirmed' };
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Kept waiting' }, keepWaitingState, tZh), '');
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Continuing to wait (+45m)' }, keepWaitingState, tZh), '已延长等待 45 分钟');
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Continuing to wait: compiling workspace' }, keepWaitingState, tZh), 'compiling workspace');

  const stopState = { reason: 'stop', key: 'cardTaskStatusStopped', tone: 'dismissed' };
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Stopped' }, stopState, tZh), '');
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Task stopped' }, stopState, tZh), '');
  assert.equal(
    resolveTaskCardTerminalDetail({ resultSummary: 'Task stopped (re-dispatch failed)' }, stopState, tZh),
    'Task stopped (re-dispatch failed)',
  );

  const redispatchState = { reason: 'redispatch', key: 'cardTaskStatusRedispatched', tone: 'confirmed' };
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Re-dispatched (tsk_next_9)' }, redispatchState, tZh), '新任务：tsk_next_9');
  assert.equal(resolveTaskCardTerminalDetail({ resultSummary: 'Re-dispatched as a new task' }, redispatchState, tZh), '');
});

test('ActionCard, cards.css, and chatCache wire task terminal rendering, tones, and resolvedReason reconciliation', () => {
  const actionCardSrc = readFileSync(new URL('../components/ActionCard.tsx', import.meta.url), 'utf8');
  assert.ok(actionCardSrc.includes('resolveTaskCardTerminalState'), 'ActionCard must resolve task terminal state');
  assert.ok(actionCardSrc.includes('resolveCardTaskAttribution'), 'ActionCard must render task attribution in terminal row');
  assert.ok(actionCardSrc.includes('ac-task-terminal'), 'ActionCard must render ac-task-terminal container');
  assert.ok(actionCardSrc.includes('data-resolve-reason'), 'ActionCard must expose data-resolve-reason attribute');

  const cardsCss = readFileSync(new URL('../styles/features/cards.css', import.meta.url), 'utf8');
  assert.ok(cardsCss.includes('.ac-dot.failed') && cardsCss.includes('.ac-term-status.failed'), 'cards.css must style failed terminal tone');
  assert.ok(cardsCss.includes('.ac-dot.warn') && cardsCss.includes('.ac-term-status.warn'), 'cards.css must style warn terminal tone');

  const chatCacheSrc = readFileSync(new URL('./chatCache.ts', import.meta.url), 'utf8');
  assert.ok(chatCacheSrc.includes('a.card.resolvedReason !== b.card.resolvedReason'), 'chatCache must compare card.resolvedReason');
  assert.ok(chatCacheSrc.includes('a.card.taskTitle !== b.card.taskTitle'), 'chatCache must compare card.taskTitle');
});
