import assert from 'node:assert/strict';
import test from 'node:test';
import {
  blockedTasksForDock,
  canSendToTask,
  formatCloneAttributionLabel,
  formatTaskPlacement,
  isRippleIdle,
  isSplitPlacementMode,
  isSubBotBlocked,
  isSubBotLive,
  isSubBotRunning,
  isTaskActive,
  isTaskTerminal,
  isTaskWaiting,
  resolveRemoteDeviceName,
  resolveTakeoverTarget,
  subBotComposerPlaceholder,
  subBotHeaderSummary,
  taskDisplayTitle,
  taskElapsedMs,
  taskRoutingModeKey,
  taskStatusTone,
  tasksForStageLauncher,
  upsertTaskList,
} from './tasks.ts';
import { translate } from './i18n.ts';

test('blockedTasksForDock surfaces only human-blocked sub-bots in priority order and drops terminal/running tasks immediately', () => {
  const list = [
    { id: 'done', botId: 'b1', kind: 'worker', prompt: 'p0', status: 'completed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:00:00Z', finishedAt: '2026-11-26T10:05:00Z' },
    { id: 'failed', botId: 'b1', kind: 'worker', prompt: 'p1', status: 'failed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:01:00Z', finishedAt: '2026-11-26T10:02:00Z' },
    { id: 'running', botId: 'b1', kind: 'worker', prompt: 'p2', status: 'running', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:02:00Z' },
    { id: 'quota', botId: 'b1', kind: 'worker', prompt: 'p3', status: 'paused_quota', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:03:00Z' },
    { id: 'approval', botId: 'b1', kind: 'worker', prompt: 'p4', status: 'waiting_approval', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:04:00Z' },
    { id: 'takeover', botId: 'b1', kind: 'desktop', prompt: 'p5', status: 'waiting_takeover', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:05:00Z' },
    { id: 'sleep', botId: 'b1', kind: 'worker', prompt: 'p6', status: 'waiting', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:06:00Z' },
  ];

  assert.deepEqual(
    blockedTasksForDock(list).map((x) => x.id),
    ['takeover', 'approval', 'quota']
  );

  const nonBlockedOnly = list.filter((x) => !isSubBotBlocked(x.status));
  assert.equal(blockedTasksForDock(nonBlockedOnly).length, 0);

  const summary = subBotHeaderSummary(list);
  assert.deepEqual(summary, { runningCount: 1, blockedCount: 3, totalLiveCount: 4 });
  assert.equal(isSubBotRunning('running'), true);
  assert.equal(isSubBotLive('waiting'), false);
  assert.equal(isSubBotLive('completed'), false);
});

test('isRippleIdle marks all-sleeping ripples idle while keeping active ripples live', () => {
  const ripples = [
    { id: 'r_live', botId: 'b1', title: 'Live Ripple', status: 'active', activeCount: 1, waitingCount: 1, createdAt: '2026-11-26T10:00:00Z' },
    { id: 'r_idle', botId: 'b1', title: 'Idle Ripple', status: 'active', activeCount: 0, waitingCount: 2, createdAt: '2026-11-26T09:00:00Z' },
  ];
  const tasks = [
    { id: 't_live', botId: 'b1', kind: 'worker', prompt: 'a', status: 'running', rippleId: 'r_live', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:01:00Z' },
    { id: 't_wait_1', botId: 'b1', kind: 'worker', prompt: 'b', status: 'waiting', rippleId: 'r_idle', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T09:01:00Z' },
    { id: 't_wait_2', botId: 'b1', kind: 'worker', prompt: 'c', status: 'waiting', rippleId: 'r_idle', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T09:02:00Z' },
  ];

  assert.equal(isRippleIdle(ripples[0], tasks), false);
  assert.equal(isRippleIdle(ripples[1], tasks), true);
});

test('tasksForStageLauncher puts active tasks first followed by recent terminal tasks up to limit', () => {
  const list = [
    { id: 'done1', botId: 'b1', kind: 'worker', prompt: 'd1', status: 'completed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:05:00Z' },
    { id: 'run1', botId: 'b1', kind: 'worker', prompt: 'r1', status: 'running', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:01:00Z' },
  ];
  assert.deepEqual(
    tasksForStageLauncher(list, 8).map((x) => x.id),
    ['run1', 'done1']
  );
  assert.deepEqual(
    tasksForStageLauncher(list, 1).map((x) => x.id),
    ['run1']
  );
});

test('task status predicates and tones classify all lifecycle states', () => {
  for (const s of ['completed', 'failed', 'cancelled']) {
    assert.equal(isTaskTerminal(s), true);
    assert.equal(isTaskActive(s), false);
    assert.equal(isTaskWaiting(s), false);
  }
  for (const s of ['waiting_approval', 'waiting_question', 'waiting_takeover']) {
    assert.equal(isTaskWaiting(s), true);
    assert.equal(isTaskActive(s), true);
    assert.equal(isTaskTerminal(s), false);
    assert.equal(taskStatusTone(s), 'busy');
  }

  assert.equal(isTaskActive('running'), true);
  assert.equal(isTaskActive('queued'), true);
  assert.equal(taskStatusTone('running'), 'ok');
  assert.equal(taskStatusTone('completed'), 'ok');
  assert.equal(taskStatusTone('failed'), 'bad');
  assert.equal(taskStatusTone('cancelled'), 'bad');
  assert.equal(taskStatusTone('queued'), 'busy');
  assert.equal(taskStatusTone(undefined), 'busy');
});

test('canSendToTask allows worker follow-ups, active desktop steer/queue, and blocks finished desktop or routine tasks', () => {
  assert.equal(canSendToTask(null), false);
  assert.equal(canSendToTask({ kind: 'worker', status: 'running' }), true);
  assert.equal(canSendToTask({ kind: 'worker', status: 'completed' }), true);
  assert.equal(canSendToTask({ kind: 'worker', status: 'failed' }), true);
  assert.equal(canSendToTask({ kind: 'worker', status: 'cancelled' }), false);

  assert.equal(canSendToTask({ kind: 'desktop', status: 'running' }), true);
  assert.equal(canSendToTask({ kind: 'desktop', status: 'queued' }), true);
  assert.equal(canSendToTask({ kind: 'desktop', status: 'waiting_takeover' }), true);
  assert.equal(canSendToTask({ kind: 'desktop', status: 'completed' }), false);
  assert.equal(canSendToTask({ kind: 'desktop', status: 'failed' }), false);
  assert.equal(canSendToTask({ kind: 'desktop', status: 'cancelled' }), false);

  assert.equal(canSendToTask({ kind: 'routine', status: 'running' }), false);
  assert.equal(canSendToTask({ kind: 'routine', status: 'completed' }), false);
});

test('taskElapsedMs handles recorded durations, terminal timestamps, running clocks, and invalid dates', () => {
  const base = { id: 't1', botId: 'b1', kind: 'worker', prompt: 'p', deviceId: 'local', delivery: 'receipt' };

  assert.equal(
    taskElapsedMs({ ...base, status: 'completed', durationMs: 4200, createdAt: '2026-11-26T10:00:00Z' }, 999999),
    4200
  );
  assert.equal(
    taskElapsedMs({
      ...base,
      status: 'completed',
      createdAt: '2026-11-26T10:00:00Z',
      startedAt: '2026-11-26T10:00:05Z',
      finishedAt: '2026-11-26T10:00:20Z',
    }),
    15000
  );
  assert.equal(
    taskElapsedMs(
      { ...base, status: 'running', createdAt: '2026-11-26T10:00:00Z' },
      Date.parse('2026-11-26T10:00:12Z')
    ),
    12000
  );
  assert.equal(
    taskElapsedMs(
      { ...base, status: 'running', createdAt: '2026-11-26T10:05:00Z' },
      Date.parse('2026-11-26T10:00:00Z')
    ),
    0
  );
  assert.equal(
    taskElapsedMs({ ...base, status: 'running', createdAt: 'invalid-date', durationMs: 300 }),
    300
  );
  assert.equal(taskElapsedMs({ ...base, status: 'running', createdAt: 'invalid-date' }), 0);
});

test('taskDisplayTitle, resolveRemoteDeviceName, and upsertTaskList behave deterministically', () => {
  const base = { id: 'tsk_1', botId: 'b1', kind: 'worker', status: 'running', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:00:00Z' };

  assert.equal(taskDisplayTitle({ ...base, title: '  Ship release  ', routineName: 'Nightly', prompt: 'run' }), 'Ship release');
  assert.equal(taskDisplayTitle({ ...base, routineName: 'Nightly', prompt: 'run' }), 'Nightly');
  assert.equal(taskDisplayTitle({ ...base, prompt: 'First line\nSecond line' }), 'First line');
  assert.equal(taskDisplayTitle({ ...base, prompt: '   ' }), 'tsk_1');

  const longPrompt = 'a'.repeat(90);
  const truncated = taskDisplayTitle({ ...base, prompt: longPrompt });
  assert.equal(truncated.length, 78);
  assert.equal(truncated, `${'a'.repeat(77)}\u2026`);

  const nodes = [{ id: 'mac-mini', name: 'Studio Mac Mini' }];
  assert.equal(resolveRemoteDeviceName(undefined, nodes), '');
  assert.equal(resolveRemoteDeviceName('local', nodes), '');
  assert.equal(resolveRemoteDeviceName('mac-mini', nodes), 'Studio Mac Mini');
  assert.equal(resolveRemoteDeviceName('node-unknown', nodes), 'node-unknown');

  const t1 = { ...base, id: 't1', prompt: 'old', createdAt: '2026-11-26T10:00:00Z' };
  const t2 = { ...base, id: 't2', prompt: 'newer', createdAt: '2026-11-26T10:05:00Z' };
  const initial = [t1];
  const afterAdd = upsertTaskList(initial, t2);
  assert.deepEqual(
    afterAdd.map((x) => x.id),
    ['t2', 't1']
  );
  assert.equal(initial.length, 1, 'upsertTaskList should not mutate input array');

  const t1Updated = { ...t1, status: 'completed', createdAt: '2026-11-26T10:10:00Z' };
  const afterUpdate = upsertTaskList(afterAdd, t1Updated);
  assert.deepEqual(
    afterUpdate.map((x) => [x.id, x.status]),
    [
      ['t1', 'completed'],
      ['t2', 'running'],
    ]
  );
});

test('formatCloneAttributionLabel prefers taskAlias, falls back to taskTitle then taskId', () => {
  const tEn = (k, vars) => translate('en', k, vars);
  const tZh = (k, vars) => translate('zh-CN', k, vars);

  assert.equal(
    formatCloneAttributionLabel({ taskAlias: 'worker-1', taskTitle: 'Refactor API', taskId: 'tsk_1' }, tEn),
    'From @worker-1'
  );
  assert.equal(
    formatCloneAttributionLabel({ taskAlias: 'worker-1', taskTitle: 'Refactor API', taskId: 'tsk_1' }, tZh),
    '来自 @worker-1'
  );
  assert.equal(
    formatCloneAttributionLabel({ taskTitle: 'Refactor API', taskId: 'tsk_1' }, tEn),
    'Sub-bot: Refactor API'
  );
  assert.equal(
    formatCloneAttributionLabel({ taskId: 'tsk_42' }, tEn),
    'Sub-bot: tsk_42'
  );
  assert.equal(formatCloneAttributionLabel({}, tEn), null);
});

test('subBotComposerPlaceholder uses @alias when named and avoids leaking long task prompts', () => {
  const tEn = (k, vars) => translate('en', k, vars);
  const tZh = (k, vars) => translate('zh-CN', k, vars);

  assert.equal(
    subBotComposerPlaceholder({ alias: 'worker-1' }, tEn),
    'Message @worker-1…'
  );
  assert.equal(
    subBotComposerPlaceholder({ alias: ' worker-1 ' }, tZh),
    '给 @worker-1 补充指令…'
  );
  assert.equal(
    subBotComposerPlaceholder({ alias: '' }, tEn),
    'Message sub-bot…'
  );
  assert.equal(
    subBotComposerPlaceholder({ alias: '   ' }, tZh),
    '给子 Bot 补充指令…'
  );
  assert.equal(subBotComposerPlaceholder(null, tEn), 'Message sub-bot…');
  assert.equal(subBotComposerPlaceholder(undefined, tZh), '给子 Bot 补充指令…');
});

test('formatTaskPlacement formats same-peer and split routing modes in EN and zh-CN', () => {
  const tEn = (k, vars) => translate('en', k, vars);
  const tZh = (k, vars) => translate('zh-CN', k, vars);
  const nodes = [
    { id: 'mac-studio', name: 'Mac Studio', connected: true },
    { id: 'linux-gpu', name: 'Linux-GPU', connected: true },
  ];

  assert.equal(formatTaskPlacement({ deviceId: 'local' }, nodes, tEn), null);
  assert.equal(isSplitPlacementMode('local_same_peer'), false);
  assert.equal(isSplitPlacementMode('remote_same_peer'), false);
  assert.equal(isSplitPlacementMode('split_git_sync'), true);
  assert.equal(isSplitPlacementMode('split_remote_shell'), true);
  assert.equal(isSplitPlacementMode('split_remote_tools'), true);
  assert.equal(taskRoutingModeKey('local_same_peer'), 'taskRoutingLocalSamePeer');
  assert.equal(taskRoutingModeKey('remote_same_peer'), 'taskRoutingRemoteSamePeer');
  assert.equal(taskRoutingModeKey('split_git_sync'), 'taskRoutingSplitGitSync');
  assert.equal(taskRoutingModeKey('split_remote_shell'), 'taskRoutingSplitRemoteShell');
  assert.equal(taskRoutingModeKey('split_remote_tools'), 'taskRoutingSplitRemoteTools');

  const localEn = formatTaskPlacement(
    {
      deviceId: 'local',
      placement: { mode: 'local_same_peer', agentHostId: 'local', targetDeviceId: 'local' },
    },
    nodes,
    tEn
  );
  assert.equal(localEn.isSplit, false);
  assert.equal(localEn.modeLabel, 'Direct (Local)');
  assert.equal(localEn.agentHostLabel, 'Local');
  assert.equal(localEn.targetDeviceLabel, 'Local');

  const remoteEn = formatTaskPlacement(
    {
      deviceId: 'linux-gpu',
      placement: {
        mode: 'remote_same_peer',
        agentHostId: 'linux-gpu',
        targetDeviceId: 'linux-gpu',
      },
    },
    nodes,
    tEn
  );
  assert.equal(remoteEn.isSplit, false);
  assert.equal(remoteEn.modeLabel, 'Direct on Target');
  assert.equal(remoteEn.targetDeviceLabel, 'Linux-GPU');
  assert.equal(remoteEn.summary, 'Linux-GPU');

  const splitEn = formatTaskPlacement(
    {
      deviceId: 'linux-gpu',
      placement: {
        mode: 'split_git_sync',
        agentHostId: 'mac-studio',
        agentHostName: 'Mac Studio',
        targetDeviceId: 'linux-gpu',
        targetDeviceName: 'Linux-GPU',
        reason: 'target_missing_cli',
      },
    },
    nodes,
    tEn
  );
  assert.equal(splitEn.isSplit, true);
  assert.equal(splitEn.modeLabel, 'Git Sync');
  assert.equal(splitEn.summary, 'Runs on Mac Studio → Linux-GPU');
  assert.equal(splitEn.reason, 'target_missing_cli');

  const splitZh = formatTaskPlacement(
    {
      deviceId: 'linux-gpu',
      placement: {
        mode: 'split_remote_shell',
        agentHostId: 'mac-studio',
        targetDeviceId: 'linux-gpu',
      },
    },
    nodes,
    tZh
  );
  assert.equal(splitZh.isSplit, true);
  assert.equal(splitZh.modeLabel, '远程 Shell 执行');
  assert.equal(splitZh.summary, '在 Mac Studio 运行 → 操作 Linux-GPU');

  const splitToolsZh = formatTaskPlacement(
    {
      deviceId: 'linux-gpu',
      placement: {
        mode: 'split_remote_tools',
        agentHostName: 'Mac Studio',
        targetDeviceName: 'Linux-GPU',
      },
    },
    nodes,
    tZh
  );
  assert.equal(splitToolsZh.modeLabel, '远程工具执行');
  assert.equal(splitToolsZh.summary, '在 Mac Studio 运行 → 操作 Linux-GPU');
});

test('upsertTaskList preserves existing placement when subsequent update omits placement', () => {
  const initial = [
    {
      id: 't1',
      botId: 'b1',
      kind: 'worker',
      prompt: 'run',
      status: 'running',
      deviceId: 'linux-gpu',
      delivery: 'receipt',
      createdAt: '2026-11-26T10:00:00Z',
      placement: {
        mode: 'split_git_sync',
        agentHostId: 'mac-studio',
        agentHostName: 'Mac Studio',
        targetDeviceId: 'linux-gpu',
        targetDeviceName: 'Linux-GPU',
      },
    },
  ];
  const updated = upsertTaskList(initial, {
    id: 't1',
    botId: 'b1',
    kind: 'worker',
    prompt: 'run',
    status: 'completed',
    deviceId: 'linux-gpu',
    delivery: 'receipt',
    createdAt: '2026-11-26T10:00:00Z',
  });
  assert.equal(updated[0].status, 'completed');
  assert.equal(updated[0].placement?.mode, 'split_git_sync');
  assert.equal(updated[0].placement?.agentHostName, 'Mac Studio');
});

test('resolveTakeoverTarget prefers takeover target/deviceId and split placement targetDeviceId over brain deviceId', () => {
  const splitTask = {
    deviceId: 'predator-a0c1',
    placement: {
      mode: 'split_remote_tools',
      agentHostId: 'predator-a0c1',
      targetDeviceId: 'luks-macbook-pro',
    },
  };
  assert.equal(
    resolveTakeoverTarget({ target: 'luks-macbook-pro', deviceId: 'predator-a0c1' }, splitTask),
    'luks-macbook-pro'
  );
  assert.equal(
    resolveTakeoverTarget({ target: '  ', deviceId: 'luks-macbook-pro' }, splitTask),
    'luks-macbook-pro'
  );
  assert.equal(
    resolveTakeoverTarget({ target: '', deviceId: undefined }, splitTask),
    'luks-macbook-pro'
  );
  assert.equal(resolveTakeoverTarget(null, splitTask), 'luks-macbook-pro');
  assert.equal(resolveTakeoverTarget(null, null), 'local');
});
