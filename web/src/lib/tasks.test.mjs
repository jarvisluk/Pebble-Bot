import assert from 'node:assert/strict';
import test from 'node:test';
import {
  activeTasksForStrip,
  formatCloneAttributionLabel,
  isTaskActive,
  isTaskTerminal,
  isTaskWaiting,
  resolveRemoteDeviceName,
  taskDisplayTitle,
  taskElapsedMs,
  taskStatusTone,
  tasksForStageLauncher,
  upsertTaskList,
} from './tasks.ts';
import { translate } from './i18n.ts';

test('activeTasksForStrip returns only active tasks and yields empty when idle', () => {
  const list = [
    { id: 't1', botId: 'b1', kind: 'worker', prompt: 'p1', status: 'completed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:00:00Z' },
    { id: 't2', botId: 'b1', kind: 'worker', prompt: 'p2', status: 'running', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:01:00Z' },
    { id: 't3', botId: 'b1', kind: 'worker', prompt: 'p3', status: 'waiting_approval', deviceId: 'mac-mini', delivery: 'receipt', createdAt: '2026-11-26T10:02:00Z' },
    { id: 't4', botId: 'b1', kind: 'routine', prompt: 'p4', status: 'failed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-11-26T10:03:00Z' },
  ];

  assert.deepEqual(
    activeTasksForStrip(list).map((x) => x.id),
    ['t2', 't3']
  );

  const idleOnly = list.filter((x) => x.status === 'completed' || x.status === 'failed');
  assert.equal(activeTasksForStrip(idleOnly).length, 0);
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
