import assert from 'node:assert/strict';
import test from 'node:test';
import {
  getVisibleSettingsTabs,
  isGlobalUIModeNewer,
  resolveClientUIMode,
} from './uiMode.ts';

test('getVisibleSettingsTabs exposes all 11 Plan A tabs including diagnostics', () => {
  const resolved = resolveClientUIMode(null, undefined, null);
  const tabs = getVisibleSettingsTabs({ uiMode: resolved });
  for (const id of ['local', 'chat', 'voice', 'models', 'memory', 'bots', 'projects', 'routines', 'vault', 'devices', 'diagnostics']) {
    assert.equal(tabs.has(id), true, `expected tab ${id} to be visible`);
  }
  assert.equal(tabs.size, 11);
});

test('isGlobalUIModeNewer handles RFC3339Nano timestamps and sub-millisecond bumps', () => {
  assert.equal(isGlobalUIModeNewer('', ''), false);
  assert.equal(isGlobalUIModeNewer('2027-01-01T01:00:00Z', ''), true);
  assert.equal(isGlobalUIModeNewer('2027-01-01T01:00:00Z', '2027-01-01T01:00:00Z'), false);
  assert.equal(isGlobalUIModeNewer('2027-01-01T01:00:00.000000001Z', '2027-01-01T01:00:00Z'), true);
  assert.equal(isGlobalUIModeNewer('2027-01-01T00:59:59Z', '2027-01-01T01:00:00Z'), false);
  assert.equal(isGlobalUIModeNewer('2027-01-01T02:00:00Z', '2027-01-01T01:00:00Z'), true);
});

test('resolveClientUIMode applies local per-device override and converges on newer global sync', () => {
  const baseSettings = {
    harnesses: [],
    uiMode: {
      mode: 'focus',
      chatDetail: 'compact',
      updatedAt: '2027-01-01T01:00:00Z',
    },
    resolvedUiMode: {
      mode: 'focus',
      showDeveloperSettings: false,
      chatDetail: 'compact',
      chatFlags: { tools: true, thinking: false, subagents: true, usageMetrics: false, contextCache: false, devChips: false },
      chatCustom: false,
      categories: { chat: false, aiSafety: false, usageCost: false, memoryEngine: false, devicesNet: false, toolsRoutines: false, devDiag: false },
      isOverridden: false,
      legacyAutoDetected: false,
      globalUpdatedAt: '2027-01-01T01:00:00Z',
    },
  };

  // Local override applies while server timestamp has not advanced.
  const withLocal = resolveClientUIMode(baseSettings, 'mbp', {
    chatDetail: 'minimal',
    chatFlags: { tools: true },
    baseGlobalUpdatedAt: '2027-01-01T01:00:00Z',
  });
  assert.equal(withLocal.chatDetail, 'minimal');
  assert.equal(withLocal.chatFlags.tools, true);
  assert.equal(withLocal.chatFlags.usageMetrics, false);
  assert.equal(withLocal.chatCustom, true);
  assert.equal(withLocal.isLocalOverride, true);

  // When another device clicks Sync to other devices, server globalUpdatedAt advances -> converges.
  const syncedSettings = {
    ...baseSettings,
    uiMode: { ...baseSettings.uiMode, chatDetail: 'detailed', updatedAt: '2027-01-01T03:00:00Z' },
    resolvedUiMode: {
      ...baseSettings.resolvedUiMode,
      chatDetail: 'detailed',
      chatFlags: { tools: true, thinking: true, subagents: true, usageMetrics: true, contextCache: true, devChips: true },
      globalUpdatedAt: '2027-01-01T03:00:00Z',
    },
  };
  const converged = resolveClientUIMode(syncedSettings, 'mbp', {
    chatDetail: 'minimal',
    baseGlobalUpdatedAt: '2027-01-01T01:00:00Z',
  });
  assert.equal(converged.chatDetail, 'detailed');
  assert.equal(converged.chatFlags.devChips, true);
  assert.equal(converged.isLocalOverride, false);
});
