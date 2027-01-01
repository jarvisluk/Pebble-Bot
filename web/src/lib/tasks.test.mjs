import assert from 'node:assert/strict'; import fs, { readFileSync } from 'node:fs'; import path from 'node:path'; import test from 'node:test'; import { blockedTasksForDock, buildChatTakeoverBannerModel, canSendToTask, effectiveTaskStatusKey, effectiveTaskStatusTone, findDesktopTargetMatch, findTaskTakeover, formatCloneAttributionLabel, formatHostBadgeLabel, formatTaskCurrentAction, formatTaskPlacement, formatTaskProgressAgo, formatWaitingOnDepsText, isCrossBotTask, isExtremeTakeoverReason, isMemberWaitingOnDeps, isRippleIdle, isSplitPlacementMode, isSubBotBlocked, isSubBotLive, isSubBotRunning, isTaskActive, isTaskCoveredByTopTakeover, isTaskPendingSummary, isTaskStalled, isTaskTerminal, isTaskWaiting, matchesTakeoverTarget, normalizeTakeoverTarget, resolveRemoteDeviceName, resolveSubtaskMessageOrigin, resolveTakeoverDeviceName, resolveTakeoverTarget, resolveTaskHostBadge, rippleMemberRepoBadge, selectChatBannerTakeover, subBotComposerPlaceholder, subBotHeaderSummary, taskDisplayTitle, taskElapsedMs, taskRoutingModeKey, taskStatusTone, tasksForStageLauncher, upsertTaskList, visibleBlockedTasksForDock } from './tasks.ts'; import { translate } from './i18n.ts';
test('blockedTasksForDock surfaces only human-blocked sub-bots in priority order and drops terminal/running tasks immediately', () => {
  const list = [
    { id: 'done', botId: 'b1', kind: 'worker', prompt: 'p0', status: 'completed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:00:00Z', finishedAt: '2026-11-26T10:05:00Z' }, { id: 'failed', botId: 'b1', kind: 'worker', prompt: 'p1', status: 'failed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:01:00Z', finishedAt: '2026-11-26T10:02:00Z' }, { id: 'running', botId: 'b1', kind: 'worker', prompt: 'p2', status: 'running', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:02:00Z' },
    { id: 'quota', botId: 'b1', kind: 'worker', prompt: 'p3', status: 'paused_quota', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:03:00Z' }, { id: 'approval', botId: 'b1', kind: 'worker', prompt: 'p4', status: 'waiting_approval', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:04:00Z' }, { id: 'takeover', botId: 'b1', kind: 'desktop', prompt: 'p5', status: 'waiting_takeover', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:05:00Z' }, { id: 'sleep', botId: 'b1', kind: 'worker', prompt: 'p6', status: 'waiting', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:06:00Z' }
  ];
  assert.deepEqual(blockedTasksForDock(list).map((x) => x.id), ['takeover', 'approval', 'quota']); const nonBlockedOnly = list.filter((x) => !isSubBotBlocked(x.status)); assert.equal(blockedTasksForDock(nonBlockedOnly).length, 0); const summary = subBotHeaderSummary(list); assert.deepEqual(summary, { runningCount: 1, blockedCount: 3, totalLiveCount: 4 }); assert.equal(isSubBotRunning('running'), true); assert.equal(isSubBotLive('waiting'), false); assert.equal(isSubBotLive('completed'), false);
});
test('isRippleIdle marks all-sleeping ripples idle while keeping active ripples live', () => { const ripples = [{ id: 'r_live', botId: 'b1', title: 'Live Ripple', status: 'active', activeCount: 1, waitingCount: 1, createdAt: '2026-11-26T10:00:00Z' }, { id: 'r_idle', botId: 'b1', title: 'Idle Ripple', status: 'active', activeCount: 0, waitingCount: 2, createdAt: '2026-11-26T09:00:00Z' }]; const tasks = [{ id: 't_live', botId: 'b1', kind: 'worker', prompt: 'a', status: 'running', rippleId: 'r_live', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:01:00Z' }, { id: 't_wait_1', botId: 'b1', kind: 'worker', prompt: 'b', status: 'waiting', rippleId: 'r_idle', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T09:01:00Z' }, { id: 't_wait_2', botId: 'b1', kind: 'worker', prompt: 'c', status: 'waiting', rippleId: 'r_idle', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T09:02:00Z' }]; assert.equal(isRippleIdle(ripples[0], tasks), false); assert.equal(isRippleIdle(ripples[1], tasks), true); }); test('tasksForStageLauncher puts active tasks first followed by recent terminal tasks up to limit', () => { const list = [{ id: 'done1', botId: 'b1', kind: 'worker', prompt: 'd1', status: 'completed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:05:00Z' }, { id: 'run1', botId: 'b1', kind: 'worker', prompt: 'r1', status: 'running', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:01:00Z' }]; assert.deepEqual(tasksForStageLauncher(list, 8).map((x) => x.id), ['run1', 'done1']); assert.deepEqual(tasksForStageLauncher(list, 1).map((x) => x.id), ['run1']); });
test('task status predicates and tones classify all lifecycle states', () => { for (const s of ['completed', 'failed', 'cancelled']) { assert.equal(isTaskTerminal(s), true); assert.equal(isTaskActive(s), false); assert.equal(isTaskWaiting(s), false); } for (const s of ['waiting_approval', 'waiting_question', 'waiting_takeover']) { assert.equal(isTaskWaiting(s), true); assert.equal(isTaskActive(s), true); assert.equal(isTaskTerminal(s), false); assert.equal(taskStatusTone(s), 'busy'); } assert.equal(isTaskActive('running'), true); assert.equal(isTaskActive('queued'), true); assert.equal(taskStatusTone('running'), 'ok'); assert.equal(taskStatusTone('completed'), 'ok'); assert.equal(taskStatusTone('failed'), 'bad'); assert.equal(taskStatusTone('cancelled'), 'bad'); assert.equal(taskStatusTone('queued'), 'busy'); assert.equal(taskStatusTone(undefined), 'busy'); });
test('canSendToTask allows worker follow-ups, active desktop steer/queue, and blocks finished desktop or routine tasks', () => { assert.equal(canSendToTask(null), false); assert.equal(canSendToTask({ kind: 'worker', status: 'running' }), true); assert.equal(canSendToTask({ kind: 'worker', status: 'completed' }), true); assert.equal(canSendToTask({ kind: 'worker', status: 'failed' }), true); assert.equal(canSendToTask({ kind: 'worker', status: 'cancelled' }), false); assert.equal(canSendToTask({ kind: 'desktop', status: 'running' }), true); assert.equal(canSendToTask({ kind: 'desktop', status: 'queued' }), true); assert.equal(canSendToTask({ kind: 'desktop', status: 'waiting_takeover' }), true); assert.equal(canSendToTask({ kind: 'desktop', status: 'completed' }), false); assert.equal(canSendToTask({ kind: 'desktop', status: 'failed' }), false); assert.equal(canSendToTask({ kind: 'desktop', status: 'cancelled' }), false); assert.equal(canSendToTask({ kind: 'routine', status: 'running' }), false); assert.equal(canSendToTask({ kind: 'routine', status: 'completed' }), false); });
test('taskElapsedMs handles recorded durations, terminal timestamps, running clocks, and invalid dates', () => { const base = { id: 't1', botId: 'b1', kind: 'worker', prompt: 'p', deviceId: 'local', delivery: 'receipt' }; assert.equal(taskElapsedMs({ ...base, status: 'completed', durationMs: 4200, createdAt: '2026-11-26T10:00:00Z' }, 999999), 4200); assert.equal(taskElapsedMs({ ...base, status: 'completed', createdAt: '2026-11-26T10:00:00Z', startedAt: '2026-11-26T10:00:05Z', finishedAt: '2026-11-26T10:00:20Z' }), 15000); assert.equal(taskElapsedMs({ ...base, status: 'running', createdAt: '2026-11-26T10:00:00Z' }, Date.parse('2026-11-26T10:00:12Z')), 12000); assert.equal(taskElapsedMs({ ...base, status: 'running', createdAt: '2026-11-26T10:05:00Z' }, Date.parse('2026-11-26T10:00:00Z')), 0); assert.equal(taskElapsedMs({ ...base, status: 'running', createdAt: 'invalid-date', durationMs: 300 }), 300); assert.equal(taskElapsedMs({ ...base, status: 'running', createdAt: 'invalid-date' }), 0); });
test('taskDisplayTitle strips system and cross-bot wrapper prefixes', () => {
  const base = { id: 'tsk_2', botId: 'b1', kind: 'worker', status: 'running', deviceId: 'local', delivery: 'silent', createdAt: '2026-12-29T00:00:00Z' };
  assert.equal(taskDisplayTitle({ ...base, title: 'message from bot', prompt: '[Message from bot:flint]\n请帮我找 Junrong 拍板上线方案\n细节' }), '请帮我找 Junrong 拍板上线方案');
  assert.equal(taskDisplayTitle({ ...base, title: '[Message from bot:flint] Audit API latency', prompt: 'ignored' }), 'Audit API latency');
  assert.equal(taskDisplayTitle({ ...base, title: '[User-facing handoff from bot:flint]\nConfirm release window', prompt: 'ignored' }), 'Confirm release window');
  assert.equal(taskDisplayTitle({ ...base, prompt: '[Pebble Platform Instructions]\n# Guide\n[/Pebble Platform Instructions]\n\n<pebble_memory_snapshot kind="reference-data">\n## User\n</pebble_memory_snapshot>\n\n[Routine notification: Nightly]\nCheck slow queries' }), 'Check slow queries');
  assert.equal(taskDisplayTitle({ ...base, title: 'Message from customer about billing', prompt: 'details' }), 'Message from customer about billing');
});
test('taskDisplayTitle, resolveRemoteDeviceName, and upsertTaskList behave deterministically', () => {
  const base = { id: 'tsk_1', botId: 'b1', kind: 'worker', status: 'running', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:00:00Z' }; assert.equal(taskDisplayTitle({ ...base, title: '  Ship release  ', routineName: 'Nightly', prompt: 'run' }), 'Ship release'); assert.equal(taskDisplayTitle({ ...base, routineName: 'Nightly', prompt: 'run' }), 'Nightly'); assert.equal(taskDisplayTitle({ ...base, prompt: 'First line\nSecond line' }), 'First line'); assert.equal(taskDisplayTitle({ ...base, prompt: '   ' }), 'tsk_1'); const longPrompt = 'a'.repeat(90); const truncated = taskDisplayTitle({ ...base, prompt: longPrompt }); assert.equal(truncated.length, 78); assert.equal(truncated, `${'a'.repeat(77)}\u2026`); const nodes = [{ id: 'mac-mini', name: 'Studio Mac Mini' }]; assert.equal(resolveRemoteDeviceName(undefined, nodes), ''); assert.equal(resolveRemoteDeviceName('local', nodes), ''); assert.equal(resolveRemoteDeviceName('mac-mini', nodes), 'Studio Mac Mini'); assert.equal(resolveRemoteDeviceName('node-unknown', nodes), 'node-unknown'); const t1 = { ...base, id: 't1', prompt: 'old', createdAt: '2026-11-26T10:00:00Z' }; const t2 = { ...base, id: 't2', prompt: 'newer', createdAt: '2026-11-26T10:05:00Z' }; const initial = [t1]; const afterAdd = upsertTaskList(initial, t2); assert.deepEqual(afterAdd.map((x) => x.id), ['t2', 't1']); assert.equal(initial.length, 1, 'upsertTaskList should not mutate input array'); const t1Updated = { ...t1, status: 'completed', createdAt: '2026-11-26T10:10:00Z' }; const afterUpdate = upsertTaskList(afterAdd, t1Updated); assert.deepEqual(afterUpdate.map((x) => [x.id, x.status]), [['t1', 'completed'], ['t2', 'running']]);
});
test('formatCloneAttributionLabel prefers taskAlias, falls back to taskTitle then taskId', () => { const tEn = (k, vars) => translate('en', k, vars); const tZh = (k, vars) => translate('zh-CN', k, vars); assert.equal(formatCloneAttributionLabel({ taskAlias: 'worker-1', taskTitle: 'Refactor API', taskId: 'tsk_1' }, tEn), 'From @worker-1'); assert.equal(formatCloneAttributionLabel({ taskAlias: 'worker-1', taskTitle: 'Refactor API', taskId: 'tsk_1' }, tZh), '来自 @worker-1'); assert.equal(formatCloneAttributionLabel({ taskTitle: 'Refactor API', taskId: 'tsk_1' }, tEn), 'Sub-bot: Refactor API'); assert.equal(formatCloneAttributionLabel({ taskId: 'tsk_42' }, tEn), 'Sub-bot: tsk_42'); assert.equal(formatCloneAttributionLabel({}, tEn), null); }); test('subBotComposerPlaceholder uses @alias when named and avoids leaking long task prompts', () => { const tEn = (k, vars) => translate('en', k, vars); const tZh = (k, vars) => translate('zh-CN', k, vars); assert.equal(subBotComposerPlaceholder({ alias: 'worker-1' }, tEn), 'Message @worker-1…'); assert.equal(subBotComposerPlaceholder({ alias: ' worker-1 ' }, tZh), '给 @worker-1 补充指令…'); assert.equal(subBotComposerPlaceholder({ alias: '' }, tEn), 'Message sub-bot…'); assert.equal(subBotComposerPlaceholder({ alias: '   ' }, tZh), '给子 Bot 补充指令…'); assert.equal(subBotComposerPlaceholder(null, tEn), 'Message sub-bot…'); assert.equal(subBotComposerPlaceholder(undefined, tZh), '给子 Bot 补充指令…'); });
test('formatTaskPlacement formats same-peer and split routing modes in EN and zh-CN', () => {
  const tEn = (k, vars) => translate('en', k, vars); const tZh = (k, vars) => translate('zh-CN', k, vars); const nodes = [{ id: 'mac-studio', name: 'Mac Studio', connected: true }, { id: 'linux-gpu', name: 'Linux-GPU', connected: true }]; assert.equal(formatTaskPlacement({ deviceId: 'local' }, nodes, tEn), null); assert.equal(isSplitPlacementMode('local_same_peer'), false); assert.equal(isSplitPlacementMode('remote_same_peer'), false); assert.equal(isSplitPlacementMode('split_git_sync'), true); assert.equal(isSplitPlacementMode('split_remote_shell'), true); assert.equal(isSplitPlacementMode('split_remote_tools'), true); assert.equal(taskRoutingModeKey('local_same_peer'), 'taskRoutingLocalSamePeer'); assert.equal(taskRoutingModeKey('remote_same_peer'), 'taskRoutingRemoteSamePeer'); assert.equal(taskRoutingModeKey('split_git_sync'), 'taskRoutingSplitGitSync'); assert.equal(taskRoutingModeKey('split_remote_shell'), 'taskRoutingSplitRemoteShell'); assert.equal(taskRoutingModeKey('split_remote_tools'), 'taskRoutingSplitRemoteTools');
  const localEn = formatTaskPlacement({ deviceId: 'mac-studio', placement: { mode: 'local_same_peer', agentHostId: 'mac-studio', targetDeviceId: 'mac-studio' } }, nodes, tEn); assert.equal(localEn.isSplit, false); assert.equal(localEn.modeLabel, 'Direct'); assert.equal(localEn.agentHostLabel, 'Mac Studio'); assert.equal(localEn.targetDeviceLabel, 'Mac Studio'); const remoteEn = formatTaskPlacement({ deviceId: 'linux-gpu', placement: { mode: 'remote_same_peer', agentHostId: 'linux-gpu', targetDeviceId: 'linux-gpu' } }, nodes, tEn); assert.equal(remoteEn.isSplit, false); assert.equal(remoteEn.modeLabel, 'Direct on Target'); assert.equal(remoteEn.targetDeviceLabel, 'Linux-GPU'); assert.equal(remoteEn.summary, 'Linux-GPU'); const splitEn = formatTaskPlacement({ deviceId: 'linux-gpu', placement: { mode: 'split_git_sync', agentHostId: 'mac-studio', agentHostName: 'Mac Studio', targetDeviceId: 'linux-gpu', targetDeviceName: 'Linux-GPU', reason: 'target_missing_cli' } }, nodes, tEn); assert.equal(splitEn.isSplit, true); assert.equal(splitEn.modeLabel, 'Git Sync'); assert.equal(splitEn.summary, 'Runs on Mac Studio → Linux-GPU'); assert.equal(splitEn.reason, 'target_missing_cli'); const splitZh = formatTaskPlacement({ deviceId: 'linux-gpu', placement: { mode: 'split_remote_shell', agentHostId: 'mac-studio', targetDeviceId: 'linux-gpu' } }, nodes, tZh); assert.equal(splitZh.isSplit, true); assert.equal(splitZh.modeLabel, '远程 Shell 执行'); assert.equal(splitZh.summary, '在 Mac Studio 运行 → 操作 Linux-GPU'); const splitToolsZh = formatTaskPlacement({ deviceId: 'linux-gpu', placement: { mode: 'split_remote_tools', agentHostName: 'Mac Studio', targetDeviceName: 'Linux-GPU' } }, nodes, tZh); assert.equal(splitToolsZh.modeLabel, '远程工具执行'); assert.equal(splitToolsZh.summary, '在 Mac Studio 运行 → 操作 Linux-GPU');
});
test('upsertTaskList preserves existing placement when subsequent update omits placement', () => { const initial = [{ id: 't1', botId: 'b1', kind: 'worker', prompt: 'run', status: 'running', deviceId: 'linux-gpu', delivery: 'receipt', createdAt: '2026-11-26T10:00:00Z', placement: { mode: 'split_git_sync', agentHostId: 'mac-studio', agentHostName: 'Mac Studio', targetDeviceId: 'linux-gpu', targetDeviceName: 'Linux-GPU' } }]; const updated = upsertTaskList(initial, { id: 't1', botId: 'b1', kind: 'worker', prompt: 'run', status: 'completed', deviceId: 'linux-gpu', delivery: 'receipt', createdAt: '2026-11-26T10:00:00Z' }); assert.equal(updated[0].status, 'completed'); assert.equal(updated[0].placement?.mode, 'split_git_sync'); assert.equal(updated[0].placement?.agentHostName, 'Mac Studio'); }); test('resolveTakeoverTarget prefers first non-local target and resolveTakeoverDeviceName / matchesTakeoverTarget / findTaskTakeover normalize across targets and nodes', () => {
  const splitTask = { id: 'tsk_1', botId: 'b1', status: 'waiting_takeover', deviceId: 'predator-a0c1', placement: { mode: 'split_remote_tools', agentHostId: 'predator-a0c1', targetDeviceId: 'luks-macbook-pro', targetDeviceName: 'Luk MacBook Pro' } };
  assert.equal(resolveTakeoverTarget({ target: 'luks-macbook-pro', deviceId: 'predator-a0c1' }, splitTask), 'luks-macbook-pro');
  assert.equal(resolveTakeoverTarget({ target: '  ', deviceId: 'luks-macbook-pro' }, splitTask), 'luks-macbook-pro');
  assert.equal(resolveTakeoverTarget({ target: 'local', deviceId: 'predator' }, splitTask), 'predator');
  assert.equal(resolveTakeoverTarget({ target: 'local', deviceId: 'local' }, splitTask), 'luks-macbook-pro');
  assert.equal(resolveTakeoverTarget({ target: '', deviceId: undefined }, splitTask), 'luks-macbook-pro');
  assert.equal(resolveTakeoverTarget(null, splitTask), 'luks-macbook-pro');
  assert.equal(resolveTakeoverTarget({ target: 'local' }, { deviceId: 'local' }), 'local');
  assert.equal(resolveTakeoverTarget(null, null), 'local');

  const desktopTargets = [
    { id: 'local', canonicalId: 'host:mac-mini', hostId: 'mac-mini', name: 'Mac mini', local: true },
    { id: 'host:predator', canonicalId: 'host:predator', hostId: 'predator', name: 'Predator Linux', local: false },
  ];
  const nodes = [{ id: 'node-gpu', name: 'GPU Box', connected: true }];

  assert.equal(resolveTakeoverDeviceName({ target: 'host:predator', targetName: 'Custom Predator' }, null, desktopTargets, nodes, 'My Mac'), 'Custom Predator');
  assert.equal(resolveTakeoverDeviceName({ target: 'predator' }, null, desktopTargets, nodes, 'My Mac'), 'Predator Linux');
  assert.equal(resolveTakeoverDeviceName({ target: 'node-gpu' }, null, desktopTargets, nodes, 'My Mac'), 'GPU Box');
  assert.equal(resolveTakeoverDeviceName(null, splitTask, desktopTargets, nodes, 'My Mac'), 'Luk MacBook Pro');
  assert.equal(resolveTakeoverDeviceName({ target: 'raw-remote' }, null, desktopTargets, nodes, 'My Mac'), 'raw-remote');
  assert.equal(resolveTakeoverDeviceName({ target: 'local' }, null, [], nodes, 'My Mac'), 'My Mac');

  assert.equal(findDesktopTargetMatch('predator', desktopTargets)?.id, 'host:predator');
  assert.equal(findDesktopTargetMatch('host:mac-mini', desktopTargets)?.id, 'local');
  assert.equal(matchesTakeoverTarget({ target: 'predator' }, 'host:predator', desktopTargets), true);
  assert.equal(matchesTakeoverTarget({ target: 'local', deviceId: 'predator' }, 'host:predator', desktopTargets), true);
  assert.equal(matchesTakeoverTarget({ target: 'host:mac-mini' }, 'local', desktopTargets), true);
  assert.equal(matchesTakeoverTarget({ target: 'predator' }, 'local', desktopTargets), false);

  const takeovers = [
    { id: 'to_1', target: 'host:predator', botId: 'b1', taskId: 'tsk_1', reason: '2FA' },
    { id: 'to_2', target: 'local', botId: 'b2', reason: 'Login' },
  ];
  assert.equal(findTaskTakeover(splitTask, takeovers)?.id, 'to_1');
  assert.equal(findTaskTakeover({ id: 'tsk_other', botId: 'b2', status: 'waiting_takeover' }, takeovers)?.id, 'to_2');
  assert.equal(findTaskTakeover({ id: 'tsk_other', botId: 'b2', status: 'running' }, takeovers), null);
});
test('effectiveTaskStatusKey, tone, stalled dock priority, pending summary, and progress ago helpers cover all 5 transparent states', () => {
  const tZh = (k, vars) => translate('zh-CN', k, vars);
  const tEn = (k, vars) => translate('en', k, vars);
  const base = { botId: 'b1', kind: 'worker', prompt: 'p', deviceId: 'local', delivery: 'wake', createdAt: '2026-12-28T10:00:00Z' };
  const queued = { ...base, id: 'q1', status: 'queued' };
  const active = { ...base, id: 'r1', status: 'running', lastProgressAt: '2026-12-28T10:08:00Z', currentAction: 'run_command' };
  const stalled = { ...base, id: 's1', status: 'running', stalledAt: '2026-12-28T10:10:00Z' };
  const confirm = { ...base, id: 'c1', status: 'waiting_confirm', recoveryState: 'needs_confirm' };
  const pendingSum = { ...base, id: 'p1', status: 'completed', pendingSummary: true };
  assert.equal(effectiveTaskStatusKey(queued), 'taskStatus_queued');
  assert.equal(effectiveTaskStatusTone(queued), 'neu');
  assert.equal(effectiveTaskStatusKey(active), 'taskStatus_running');
  assert.equal(effectiveTaskStatusTone(active), 'ok');
  assert.equal(isTaskStalled(stalled), true);
  assert.equal(effectiveTaskStatusKey(stalled), 'taskStatus_stalled');
  assert.equal(effectiveTaskStatusTone(stalled), 'warn');
  assert.equal(isTaskWaiting('waiting_confirm'), true);
  assert.equal(isSubBotBlocked('waiting_confirm'), true);
  assert.equal(isSubBotBlocked('running', stalled.stalledAt), true);
  assert.equal(isTaskPendingSummary(pendingSum), true);
  assert.equal(effectiveTaskStatusKey(pendingSum), 'taskStatus_pending_summary');
  assert.equal(effectiveTaskStatusTone(pendingSum), 'busy');
  assert.deepEqual(blockedTasksForDock([queued, active, stalled, confirm, pendingSum]).map((x) => x.id), ['c1', 's1']);
  assert.equal(formatTaskProgressAgo('2026-12-28T10:09:40Z', Date.parse('2026-12-28T10:10:00Z'), tZh), '刚刚有进展');
  assert.equal(formatTaskProgressAgo('2026-12-28T10:08:00Z', Date.parse('2026-12-28T10:10:00Z'), tZh), '2m前有进展');
  assert.equal(formatTaskProgressAgo('2026-12-28T10:08:00Z', Date.parse('2026-12-28T10:10:00Z'), tEn), 'Progress 2m ago');
  assert.equal(formatTaskCurrentAction('waiting_deps', tEn), 'Waiting on prerequisites');
  assert.equal(formatTaskCurrentAction('waiting_dep_offline', tEn), 'Paused · upstream host offline');
  assert.equal(formatTaskCurrentAction('host_offline', tZh), '原节点离线中断');
  assert.equal(formatTaskCurrentAction('resuming', tZh), '正在恢复执行…');
  assert.equal(formatTaskCurrentAction('working', tEn), '');
  assert.equal(isSubBotBlocked('paused_offline'), true);
  assert.equal(effectiveTaskStatusKey({ ...base, id: 'off1', status: 'paused_offline' }), 'taskStatus_paused_offline');
  assert.equal(effectiveTaskStatusTone({ ...base, id: 'off1', status: 'paused_offline' }), 'warn');
});
test('normalizeTakeoverTarget rewrites local targets with originHostId and isExtremeTakeoverReason only clamps >4-line essays', () => {
  assert.equal(normalizeTakeoverTarget('local', 'node-a'), 'host:node-a');
  assert.equal(normalizeTakeoverTarget('local', 'host:node-a'), 'host:node-a');
  assert.equal(normalizeTakeoverTarget('local:virtual:work', 'node-a'), 'host:node-a:virtual:work');
  assert.equal(normalizeTakeoverTarget('virtual:beacon', 'predator-a0c1'), 'host:predator-a0c1:virtual:beacon');
  assert.equal(normalizeTakeoverTarget('virtual:beacon', ''), 'virtual:beacon');
  assert.equal(normalizeTakeoverTarget('local:virtual', 'node-a'), 'host:node-a:virtual');
  assert.equal(normalizeTakeoverTarget('host:predator', 'node-a'), 'host:predator');
  assert.equal(normalizeTakeoverTarget('local', '', 'host:predator'), 'host:predator');
  assert.equal(normalizeTakeoverTarget('local', ''), 'local');
  assert.equal(normalizeTakeoverTarget('', 'node-a'), 'host:node-a');
  assert.equal(normalizeTakeoverTarget('', ''), 'local');
  assert.equal(resolveTakeoverTarget({ target: 'local', originHostId: 'node-a' }), 'host:node-a');

  assert.equal(isExtremeTakeoverReason('Complete Cloudflare turnstile and click Continue.'), false);
  assert.equal(isExtremeTakeoverReason('Line 1\nLine 2\nLine 3\nLine 4'), false);
  assert.equal(isExtremeTakeoverReason('Line 1\nLine 2\nLine 3\nLine 4\nLine 5'), true);
  assert.equal(isExtremeTakeoverReason('a'.repeat(261)), true);
});
test('isCrossBotTask excludes cross-bot collaboration tasks from sub-bot summary, dock, and stage launcher while keeping regular sub-tasks intact', () => {
  assert.equal(isCrossBotTask(null), false);
  assert.equal(isCrossBotTask(undefined), false);
  assert.equal(isCrossBotTask({ replyToBotId: undefined }), false);
  assert.equal(isCrossBotTask({ replyToBotId: '' }), false);
  assert.equal(isCrossBotTask({ replyToBotId: '   ' }), false);
  assert.equal(isCrossBotTask({ replyToBotId: 'coordinator' }), true);

  const base = { botId: 'worker-bot', deviceId: 'local', delivery: 'silent', createdAt: '2026-12-30T10:00:00Z' };
  const tasks = [
    { ...base, id: 'cb_run', kind: 'worker', prompt: 'cross-bot run', status: 'running', replyToBotId: 'flint', replyDelivery: 'wake' },
    { ...base, id: 'cb_blk', kind: 'worker', prompt: 'cross-bot blocked', status: 'waiting_approval', replyToBotId: 'flint', replyDelivery: 'record' },
    { ...base, id: 'cb_done', kind: 'worker', prompt: 'cross-bot done', status: 'completed', replyToBotId: 'prism' },
    { ...base, id: 'reg_worker', kind: 'worker', prompt: 'regular worker', status: 'running' },
    { ...base, id: 'reg_desktop', kind: 'desktop', prompt: 'regular desktop', status: 'waiting_takeover' },
    { ...base, id: 'reg_routine', kind: 'routine', prompt: 'nightly check', status: 'queued' },
    { ...base, id: 'reg_ripple', kind: 'worker', rippleId: 'rpl_1', prompt: 'ripple worker', status: 'running' },
    { ...base, id: 'reg_done', kind: 'worker', prompt: 'finished worker', status: 'completed' },
  ];

  assert.deepEqual(subBotHeaderSummary(tasks), { runningCount: 2, blockedCount: 1, totalLiveCount: 3 });
  assert.deepEqual(blockedTasksForDock(tasks).map((x) => x.id), ['reg_desktop']);
  assert.deepEqual(
    tasksForStageLauncher(tasks, 8).map((x) => x.id),
    ['reg_worker', 'reg_desktop', 'reg_routine', 'reg_ripple', 'reg_done']
  );

  // When only cross-bot tasks exist, all user-facing sub-bot views stay empty/zero.
  const crossBotOnly = tasks.filter((x) => isCrossBotTask(x));
  assert.deepEqual(subBotHeaderSummary(crossBotOnly), { runningCount: 0, blockedCount: 0, totalLiveCount: 0 });
  assert.deepEqual(blockedTasksForDock(crossBotOnly), []);
  assert.deepEqual(tasksForStageLauncher(crossBotOnly, 8), []);
});

test('subBotHeaderSummary and isSubBotRunning strictly exclude queued/waiting_deps tasks while keeping them visible', () => {
  const base = { botId: 'forge', kind: 'worker', deviceId: 'local', delivery: 'silent', createdAt: '2027-01-01T01:46:00Z' };
  const tasks = [
    { ...base, id: 'r1', prompt: 'Batch merge', status: 'running' },
    { ...base, id: 'r2', prompt: 'Ripple fix', status: 'running' },
    ...Array.from({ length: 8 }, (_, i) => ({
      ...base,
      id: `q${i + 1}`,
      prompt: `Queued dep ${i + 1}`,
      status: 'queued',
      currentAction: 'waiting_deps',
      dependsOn: ['r1'],
      waitingOnDeps: ['r1'],
    })),
  ];

  assert.equal(isSubBotRunning('running'), true);
  assert.equal(isSubBotRunning('queued'), false);
  assert.equal(isSubBotLive('queued'), false);
  assert.deepEqual(subBotHeaderSummary(tasks), { runningCount: 2, blockedCount: 0, totalLiveCount: 2 });
  assert.equal(tasksForStageLauncher(tasks, 12).length, 10);

  // A ripple whose members are queued waiting_deps must not be marked idle.
  const queuedRipple = { id: 'r_dep', botId: 'forge', title: 'Dep Ripple', status: 'active', activeCount: 0, waitingDepsCount: 2, createdAt: '2027-01-01T01:46:00Z' };
  assert.equal(isRippleIdle(queuedRipple, [{ ...base, id: 'q_m1', prompt: 'm1', status: 'queued', currentAction: 'waiting_deps', rippleId: 'r_dep' }]), false);
  assert.equal(isRippleIdle(queuedRipple, []), false);
});

test('resolveSubtaskMessageOrigin matches only subtask assistant bubbles and excludes normal, card, stage, user, and cross-bot messages', () => {
  const stageRef = { id: 'task:tsk_redis', kind: 'task', taskId: 'tsk_redis', title: 'Inspect Redis timeouts', subtitle: 'completed' };
  const assistantFromTask = {
    role: 'assistant',
    stage: stageRef,
    durationMs: 48_000,
  };
  const resolved = resolveSubtaskMessageOrigin(assistantFromTask, null);
  assert.ok(resolved);
  assert.equal(resolved.taskId, 'tsk_redis');
  assert.equal(resolved.title, 'Inspect Redis timeouts');
  assert.equal(resolved.durationText, '48.0s');
  assert.equal(resolved.subtitle, 'Inspect Redis timeouts · 48.0s');

  // Falls back to liveTask title & durationMs when message omits them
  const fallback = resolveSubtaskMessageOrigin(
    { role: 'assistant', stage: { kind: 'task', taskId: 'tsk_live' } },
    { id: 'tsk_live', title: 'Batch cursor fix', prompt: 'p', durationMs: 65_000 },
  );
  assert.ok(fallback);
  assert.equal(fallback.title, 'Batch cursor fix');
  assert.equal(fallback.subtitle, 'Batch cursor fix · 1m 5s');

  // Without duration, subtitle contains title only
  const noDur = resolveSubtaskMessageOrigin({ role: 'assistant', stage: { kind: 'task', taskId: 'tsk_nodur', title: 'Quick check' } }, null);
  assert.equal(noDur?.subtitle, 'Quick check');

  // Strictly excluded: normal assistant bubble, user message, card, stage, file stage, cross-bot collab task
  assert.equal(resolveSubtaskMessageOrigin({ role: 'assistant' }, null), null);
  assert.equal(resolveSubtaskMessageOrigin({ role: 'assistant', stage: { kind: 'file', path: 'README.md' } }, null), null);
  assert.equal(resolveSubtaskMessageOrigin({ role: 'assistant', stage: { kind: 'task', taskId: '   ' } }, null), null);
  assert.equal(resolveSubtaskMessageOrigin({ role: 'user', stage: stageRef }, null), null);
  assert.equal(resolveSubtaskMessageOrigin({ role: 'card', stage: stageRef }, null), null);
  assert.equal(resolveSubtaskMessageOrigin({ role: 'stage', stage: stageRef }, null), null);
  assert.equal(
    resolveSubtaskMessageOrigin(assistantFromTask, { id: 'tsk_redis', title: 'Collab', prompt: 'p', replyToBotId: 'coordinator' }),
    null,
  );
});

test('isMemberWaitingOnDeps, formatWaitingOnDepsText, and rippleMemberRepoBadge handle DAG deps and cross-repo members', () => {
  const tEn = (k, vars) => translate('en', k, vars);
  const tZh = (k, vars) => translate('zh-CN', k, vars);
  const depTask = { status: 'queued', waitingOnDeps: ['schema', '@api'], currentAction: 'waiting_deps' };
  const depActionOnly = { status: 'queued', currentAction: 'waiting_deps' };
  const plainQueued = { status: 'queued' };
  const runningDep = { status: 'running', waitingOnDeps: ['schema'] };

  assert.equal(isMemberWaitingOnDeps(depTask), true);
  assert.equal(isMemberWaitingOnDeps(depActionOnly), true);
  assert.equal(isMemberWaitingOnDeps(plainQueued), false);
  assert.equal(isMemberWaitingOnDeps(runningDep), false);
  assert.equal(isMemberWaitingOnDeps(null), false);

  assert.equal(formatWaitingOnDepsText(depTask, tEn), 'Waiting on prerequisites: @schema, @api');
  assert.equal(formatWaitingOnDepsText(depTask, tZh), '等待前置任务: @schema, @api');
  assert.equal(formatWaitingOnDepsText(depActionOnly, tEn), 'Waiting on prerequisites');

  const ripple = { projectId: 'bot-hub', workdir: '/srv/bot-hub/', targetBranch: 'pebble/main-sync' };
  // Same repo & targetBranch -> no clutter badge
  assert.equal(rippleMemberRepoBadge({ projectId: 'bot-hub', workdir: '/srv/bot-hub', targetBranch: 'pebble/main-sync' }, ripple), '');
  // Cross-repo via projectId + custom targetBranch
  assert.equal(rippleMemberRepoBadge({ projectId: 'pebble-kit', workdir: '/srv/pebble-kit', targetBranch: 'feat/kit-sync' }, ripple), 'pebble-kit · feat/kit-sync');
  // Cross-repo via workdir basename only
  assert.equal(rippleMemberRepoBadge({ workdir: '/srv/pebble-kit/' }, ripple), 'pebble-kit');
  // Same repo with custom targetBranch override
  assert.equal(rippleMemberRepoBadge({ workdir: '/srv/bot-hub', targetBranch: 'feat/custom' }, ripple), 'feat/custom');
});

test('UI consumers wire up unified running helpers without counting queued tasks as running', () => {
  const srcRoot = path.resolve(import.meta.dirname, '..');
  const sidebarSrc = fs.readFileSync(path.join(srcRoot, 'components/SidebarBotList.tsx'), 'utf8');
  const headerSrc = fs.readFileSync(path.join(srcRoot, 'components/chat/ChatHeader.tsx'), 'utf8');
  const subCardSrc = fs.readFileSync(path.join(srcRoot, 'components/chat/SubBotCard.tsx'), 'utf8');
  const ripplePaneSrc = fs.readFileSync(path.join(srcRoot, 'components/stage/StageRipplePane.tsx'), 'utf8');
  const newTabSrc = fs.readFileSync(path.join(srcRoot, 'components/stage/StageNewTabPane.tsx'), 'utf8');
  assert.ok(sidebarSrc.includes('subBotHeaderSummary(botTasks)'), 'SidebarBotList must derive counts from subBotHeaderSummary');
  assert.ok(headerSrc.includes('subBotSummary?.runningCount'), 'ChatHeader must read runningCount from subBotHeaderSummary');
  assert.ok(subCardSrc.includes('if (isSubBotBlocked(mem.status, mem.stalledAt)) blockedMembers.push(mem);'), 'SubBotCard ripple card must classify blocked/stalled members first');
  assert.ok(subCardSrc.includes('else if (isSubBotRunning(mem.status)) runningMembers.push(mem);'), 'SubBotCard ripple card must count running members via isSubBotRunning');
  assert.ok(ripplePaneSrc.includes('!isSubBotBlocked(m.status, m.stalledAt) && isSubBotRunning(m.status)'), 'StageRipplePane must exclude blocked/queued from running counts');
  assert.ok(newTabSrc.includes('orderedTasks.filter((tk) => isSubBotLive(tk.status, tk.stalledAt)).length'), 'StageNewTabPane must count activeSubBots via isSubBotLive, not isTaskActive');
});

test('visibleBlockedTasksForDock hides same-source waiting_takeover task when top takeover banner is active while preserving other blocked tasks', () => {
  const base = { botId: 'b1', deviceId: 'host:mac:virtual:1', delivery: 'wake', createdAt: '2026-12-31T10:00:00Z' };
  const takeoverTask = { ...base, id: 'tsk_to_1', kind: 'desktop', prompt: 'Login on virtual screen', status: 'waiting_takeover' };
  const secondTakeoverTask = { ...base, id: 'tsk_to_2', kind: 'desktop', prompt: 'Second takeover', status: 'waiting_takeover' };
  const desktopApprovalTask = { ...base, id: 'tsk_appr', kind: 'desktop', prompt: 'Approve action', status: 'waiting_approval' };
  const topTakeover = { id: 'to_1', botId: 'b1', taskId: 'tsk_to_1', target: 'host:mac:virtual:1', reason: 'Complete CAPTCHA at https://example.com/login' };
  const otherBotTakeover = { id: 'to_other', botId: 'b2', taskId: 'tsk_other', target: 'local', reason: 'Other bot' };

  // Prefer active bot's takeover for top banner selection
  assert.equal(selectChatBannerTakeover([otherBotTakeover, topTakeover], 'b1')?.id, 'to_1');
  assert.equal(selectChatBannerTakeover([otherBotTakeover], 'b1')?.id, 'to_other');
  assert.equal(selectChatBannerTakeover([], 'b1'), null);

  // Same-source taskId match hides bottom dock completely when no other blocked task exists
  assert.equal(isTaskCoveredByTopTakeover(takeoverTask, topTakeover, [topTakeover], 'b1'), true);
  assert.deepEqual(visibleBlockedTasksForDock([takeoverTask], [topTakeover], 'b1'), []);

  // Non-takeover desktop task (waiting_approval) stays visible when same-source takeover task is hidden
  assert.deepEqual(
    visibleBlockedTasksForDock([takeoverTask, desktopApprovalTask], [topTakeover], 'b1').map((tk) => tk.id),
    ['tsk_appr'],
  );

  // Distinct waiting_takeover task not shown in top banner stays visible
  const secondTakeover = { id: 'to_2', botId: 'b1', taskId: 'tsk_to_2', target: 'host:mac:virtual:2', reason: '2FA' };
  assert.deepEqual(
    visibleBlockedTasksForDock([takeoverTask, secondTakeoverTask], [topTakeover, secondTakeover], 'b1').map((tk) => tk.id),
    ['tsk_to_2'],
  );

  // Bot-level takeover without taskId covers same-bot waiting_takeover task, unless another takeover owns that taskId
  const botLevelTakeover = { id: 'to_bot', botId: 'b1', target: 'host:mac:virtual:1', reason: 'Manual login' };
  assert.deepEqual(visibleBlockedTasksForDock([takeoverTask], [botLevelTakeover], 'b1'), []);
  assert.deepEqual(
    visibleBlockedTasksForDock([takeoverTask], [botLevelTakeover, topTakeover], 'b1').map((tk) => tk.id),
    ['tsk_to_1'],
  );

  // No top takeover or unrelated bot takeover never hides current bot's waiting_takeover task
  assert.deepEqual(visibleBlockedTasksForDock([takeoverTask], [], 'b1').map((tk) => tk.id), ['tsk_to_1']);
  assert.deepEqual(visibleBlockedTasksForDock([takeoverTask], [otherBotTakeover], 'b1').map((tk) => tk.id), ['tsk_to_1']);
});

test('buildChatTakeoverBannerModel enforces slim default-collapsed single-row bar on mobile and wide desktop and full details on expand', () => {
  const longReason = 'Please finish login at https://console.example.com/auth/callback?next=/srv/pebble/state/worktrees/very/long/path\nLine 2\nLine 3';

  // Mobile collapsed (default): only title, hides device/reason/Cancel, keeps Resume + Handle
  const mobileCollapsed = buildChatTakeoverBannerModel({
    titleBase: '人工接管',
    deviceName: 'Mac mini 虚拟屏',
    botName: 'OpsBot',
    takeoverBotId: 'ops',
    activeBotId: 'ops',
    reason: longReason,
    compact: true,
    expanded: false,
  });
  assert.equal(mobileCollapsed.headerTitle, '人工接管');
  assert.equal(mobileCollapsed.canExpand, true);
  assert.equal(mobileCollapsed.showExpandedDetails, false);
  assert.equal(mobileCollapsed.showExpandedDeviceInfo, false);
  assert.equal(mobileCollapsed.showReason, false);
  assert.equal(mobileCollapsed.showHeaderActions, true);
  assert.equal(mobileCollapsed.showHeaderCancel, false);
  assert.equal(mobileCollapsed.showExpandedActions, false);

  // Mobile collapsed with empty reason still allows expanding so Cancel remains reachable
  const mobileEmptyReason = buildChatTakeoverBannerModel({
    titleBase: '人工接管',
    deviceName: '',
    reason: '',
    compact: true,
    expanded: false,
  });
  assert.equal(mobileEmptyReason.canExpand, true);
  assert.equal(mobileEmptyReason.showHeaderCancel, false);

  // Mobile expanded: reveals full device/screen info, multi-line reason, and all 3 actions including Cancel
  const mobileExpanded = buildChatTakeoverBannerModel({
    titleBase: '人工接管',
    deviceName: 'Mac mini 虚拟屏',
    botName: 'OtherBot',
    takeoverBotId: 'other',
    activeBotId: 'ops',
    reason: longReason,
    compact: true,
    expanded: true,
  });
  assert.equal(mobileExpanded.headerTitle, '人工接管');
  assert.equal(mobileExpanded.deviceInfo, 'Mac mini 虚拟屏 · OtherBot');
  assert.equal(mobileExpanded.showExpandedDetails, true);
  assert.equal(mobileExpanded.showExpandedDeviceInfo, true);
  assert.equal(mobileExpanded.showReason, true);
  assert.equal(mobileExpanded.reason, longReason);
  assert.equal(mobileExpanded.showHeaderActions, false);
  assert.equal(mobileExpanded.showExpandedActions, true);

  // Desktop wide collapsed (default): single-line title + device name, hides reason, keeps all 3 actions
  const wideCollapsed = buildChatTakeoverBannerModel({
    titleBase: '人工接管',
    deviceName: 'Mac mini 虚拟屏',
    botName: 'OpsBot',
    takeoverBotId: 'ops',
    activeBotId: 'ops',
    reason: longReason,
    compact: false,
    expanded: false,
  });
  assert.equal(wideCollapsed.headerTitle, '人工接管 · Mac mini 虚拟屏');
  assert.equal(wideCollapsed.canExpand, true);
  assert.equal(wideCollapsed.showExpandedDetails, false);
  assert.equal(wideCollapsed.showReason, false);
  assert.equal(wideCollapsed.showHeaderActions, true);
  assert.equal(wideCollapsed.showHeaderCancel, true);
  assert.equal(wideCollapsed.showExpandedActions, false);

  // Desktop wide expanded: reveals full reason while keeping all 3 actions in top row
  const wideExpanded = buildChatTakeoverBannerModel({
    titleBase: '人工接管',
    deviceName: 'Mac mini 虚拟屏',
    botName: 'OpsBot',
    takeoverBotId: 'ops',
    activeBotId: 'ops',
    reason: longReason,
    compact: false,
    expanded: true,
  });
  assert.equal(wideExpanded.showExpandedDetails, true);
  assert.equal(wideExpanded.showExpandedDeviceInfo, false);
  assert.equal(wideExpanded.showReason, true);
  assert.equal(wideExpanded.showHeaderActions, true);
  assert.equal(wideExpanded.showHeaderCancel, true);
  assert.equal(wideExpanded.showExpandedActions, false);

  // Wiring guard for ChatHeader, TaskStrip, and single-row narrow CSS
  const chatHeaderSrc = readFileSync(new URL('../components/chat/ChatHeader.tsx', import.meta.url), 'utf8');
  assert.ok(chatHeaderSrc.includes('selectChatBannerTakeover'), 'ChatHeader must select active-bot takeover consistently');
  assert.ok(chatHeaderSrc.includes('buildChatTakeoverBannerModel'), 'ChatHeader must use buildChatTakeoverBannerModel');
  const taskStripSrc = readFileSync(new URL('../components/chat/TaskStrip.tsx', import.meta.url), 'utf8');
  assert.ok(taskStripSrc.includes('visibleBlockedTasksForDock'), 'TaskStrip must deduplicate against active top takeover');
  const layoutCss = readFileSync(new URL('../styles/layout.css', import.meta.url), 'utf8');
  assert.ok(layoutCss.includes('.to-banner.is-takeover .to-banner-row { flex-direction: row; align-items: center; flex-wrap: nowrap;'), 'Mobile takeover row must stay single-row');
});

test('formatHostBadgeLabel and resolveTaskHostBadge produce compact host pills with full tooltips', () => {
  assert.equal(formatHostBadgeLabel('MacBook Pro'), 'MBP');
  assert.equal(formatHostBadgeLabel('macbook-pro-m4'), 'MBP');
  assert.equal(formatHostBadgeLabel('MacBook Air'), 'MBA');
  assert.equal(formatHostBadgeLabel('Mac mini'), 'Mini');
  assert.equal(formatHostBadgeLabel('host:mac-mini-01'), 'Mini');
  assert.equal(formatHostBadgeLabel('Mac Studio'), 'Studio');
  assert.equal(formatHostBadgeLabel('predator-a0c1'), 'Predator');
  assert.equal(formatHostBadgeLabel('Predator'), 'Predator');
  assert.equal(formatHostBadgeLabel('local'), 'Local');
  assert.equal(formatHostBadgeLabel(''), '');
  assert.equal(formatHostBadgeLabel('   '), '');
  assert.equal(formatHostBadgeLabel('buildbox-9f2a'), 'buildbox');
  const longHost = formatHostBadgeLabel('superlonghostname01');
  assert.ok(longHost.length <= 12);
  assert.equal(longHost, 'superlongho…');

  const nodes = [
    { id: 'n_mbp', name: 'MacBook Pro', online: true },
    { id: 'n_pred', name: 'predator-a0c1', online: true },
  ];
  assert.equal(resolveTaskHostBadge(null, nodes), null);
  assert.equal(resolveTaskHostBadge({ deviceId: '' }, nodes), null);
  assert.equal(resolveTaskHostBadge({ deviceId: '   ', originHost: '' }, nodes), null);
  assert.deepEqual(resolveTaskHostBadge({ deviceId: 'local' }, nodes), { label: 'Local', full: 'local' });
  assert.deepEqual(resolveTaskHostBadge({ deviceId: 'local' }, nodes, 'Mac mini'), { label: 'Mini', full: 'Mac mini' });
  assert.deepEqual(resolveTaskHostBadge({ deviceId: 'n_mbp' }, nodes), { label: 'MBP', full: 'MacBook Pro' });
  assert.deepEqual(resolveTaskHostBadge({ deviceId: 'host:n_pred' }, nodes), { label: 'Predator', full: 'predator-a0c1' });
  assert.deepEqual(resolveTaskHostBadge({ deviceId: '', originHost: 'host:MacBook Pro' }, nodes), { label: 'MBP', full: 'MacBook Pro' });
  assert.deepEqual(
    resolveTaskHostBadge({ deviceId: 'n_mbp', placement: { mode: 'remote_same_peer', targetDeviceName: 'Mac mini' } }, nodes),
    { label: 'Mini', full: 'Mac mini' },
  );
});
