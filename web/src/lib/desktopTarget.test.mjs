import assert from 'node:assert/strict';
import test from 'node:test';
import {
  extractVirtualDesktopSlot,
  filterActiveVirtualScreens,
  filterPhysicalDesktopTargets,
  findMachineForDesktopTarget,
  isActiveVirtualPowerState,
  isVirtualDesktopTarget,
  resolveBasePhysicalTarget,
  stripVirtualDesktopTarget,
} from '../components/desktop/desktopTarget.ts';
import { I18N } from './i18n.ts';

test('filterPhysicalDesktopTargets keeps only physical machines and strips flat virtual entries', () => {
  const raw = [
    { id: 'host:predator-a0c1', name: 'predator', local: true },
    { id: 'virtual:beacon', name: 'Virtual Screen · beacon', local: true, virtual: true },
    { id: 'host:mac-mini', name: 'Junrongs-Mac-mini', local: false },
    { id: 'host:predator-a0c1:virtual:beacon', name: 'predator · Virtual Screen beacon', virtual: true },
    { id: 'linux-node', name: 'Linux Node', local: false },
    { id: 'linux-node:virtual:worker', name: 'Linux Node · Virtual Screen worker' },
  ];
  const physical = filterPhysicalDesktopTargets(raw);
  assert.deepEqual(
    physical.map((item) => item.id),
    ['host:predator-a0c1', 'host:mac-mini', 'linux-node']
  );
  assert.equal(isVirtualDesktopTarget('host:predator-a0c1:virtual:beacon'), true);
  assert.equal(isVirtualDesktopTarget('virtual:beacon'), true);
  assert.equal(isVirtualDesktopTarget('host:predator-a0c1'), false);
});

test('filterActiveVirtualScreens exposes only running and frozen slots (Option A)', () => {
  const slots = [
    { id: 'host:predator-a0c1:virtual:beacon', slot: 'beacon', powerState: 'running' },
    { id: 'host:predator-a0c1:virtual:atlas', slot: 'atlas', powerState: 'frozen' },
    { id: 'host:predator-a0c1:virtual:released', slot: 'released', powerState: 'stopped' },
    { id: 'host:predator-a0c1:virtual:unstarted', slot: 'unstarted' },
    { id: 'host:predator-a0c1:virtual:beacon', slot: 'beacon', powerState: 'running' },
  ];
  const active = filterActiveVirtualScreens(slots);
  assert.deepEqual(
    active.map((s) => `${s.slot}:${s.powerState}`),
    ['beacon:running', 'atlas:frozen']
  );
  assert.equal(isActiveVirtualPowerState('running'), true);
  assert.equal(isActiveVirtualPowerState('FROZEN'), true);
  assert.equal(isActiveVirtualPowerState('stopped'), false);
  assert.equal(isActiveVirtualPowerState(''), false);
});

test('base physical target and machine lookup map virtual screens back to their physical machine', () => {
  const targets = [
    { id: 'host:predator-a0c1', canonicalId: 'host:predator-a0c1', local: true },
    { id: 'host:mac-mini', canonicalId: 'host:mac-mini', local: false },
    { id: 'linux-node', canonicalId: 'node:linux-node', local: false },
  ];
  assert.equal(extractVirtualDesktopSlot('host:predator-a0c1:virtual:beacon'), 'beacon');
  assert.equal(extractVirtualDesktopSlot('virtual:atlas'), 'atlas');
  assert.equal(extractVirtualDesktopSlot('host:mac-mini'), '');
  assert.equal(stripVirtualDesktopTarget('virtual:beacon', 'host:predator-a0c1'), 'host:predator-a0c1');
  assert.equal(stripVirtualDesktopTarget('host:predator-a0c1:virtual:beacon'), 'host:predator-a0c1');
  assert.equal(resolveBasePhysicalTarget('virtual:beacon', targets, 'predator-a0c1'), 'host:predator-a0c1');
  assert.equal(resolveBasePhysicalTarget('host:predator-a0c1:virtual:beacon', targets, 'mac-mini'), 'host:predator-a0c1');
  assert.equal(resolveBasePhysicalTarget('node:linux-node:virtual:worker', targets, 'mac-mini'), 'linux-node');

  const machines = [
    { machineId: 'host:predator-a0c1', hostId: 'predator-a0c1', primaryTargetId: 'host:predator-a0c1', canonicalId: 'host:predator-a0c1' },
    { machineId: 'node:linux-node', nodeId: 'linux-node', primaryTargetId: 'linux-node', canonicalId: 'node:linux-node' },
  ];
  assert.equal(
    findMachineForDesktopTarget('host:predator-a0c1:virtual:beacon', machines, 'mac-mini')?.machineId,
    'host:predator-a0c1'
  );
  assert.equal(
    findMachineForDesktopTarget('linux-node:virtual:worker', machines, 'mac-mini')?.machineId,
    'node:linux-node'
  );
});

test('unified display switcher i18n keys exist in en and zh-CN', () => {
  const keys = [
    'deskSwitchDisplay',
    'deskPhysicalDisplay',
    'deskPhysicalDisplaysSection',
    'deskVirtualScreensSection',
    'deskVirtualScreenRunning',
    'deskVirtualScreenFrozen',
    'deskVirtualScreenReleasedFallback',
  ];
  for (const k of keys) {
    assert.ok(I18N.en[k], `missing en key ${k}`);
    assert.ok(I18N['zh-CN'][k], `missing zh-CN key ${k}`);
  }
});
