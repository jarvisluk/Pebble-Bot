import assert from 'node:assert/strict';
import test from 'node:test';
import {
  hasRoutinePortabilityRisk,
  isRoutineHardPinned,
  nextFailoverPolicyForTargetDevice,
} from './routinePortability.ts';

test('isRoutineHardPinned and nextFailoverPolicyForTargetDevice enforce strict host pin defaults', () => {
  assert.equal(isRoutineHardPinned('', 'auto'), false);
  assert.equal(isRoutineHardPinned('auto', 'primary_only'), false);
  assert.equal(isRoutineHardPinned('predator-a0c1', 'auto'), false);
  assert.equal(isRoutineHardPinned('predator-a0c1', 'primary_only'), true);
  assert.equal(isRoutineHardPinned('host:mac-mini', ''), true);

  assert.equal(nextFailoverPolicyForTargetDevice('', 'predator-a0c1', 'auto'), 'primary_only');
  assert.equal(nextFailoverPolicyForTargetDevice('predator-a0c1', 'mac-mini', 'primary_only'), 'primary_only');
  assert.equal(nextFailoverPolicyForTargetDevice('predator-a0c1', 'mac-mini', 'auto'), 'auto');
  assert.equal(nextFailoverPolicyForTargetDevice('predator-a0c1', '', 'primary_only'), 'auto');
});

test('hasRoutinePortabilityRisk flags unsynced host-local paths and SSH on unpinned routines only', () => {
  assert.equal(
    hasRoutinePortabilityRisk({
      watchCommand: 'python3 _shared/scripts/ci_watch.py --fp',
      setupCommand: 'bash scripts/setup.sh',
      prompt: 'Report CI failures.',
      targetDevice: '',
      failoverPolicy: 'auto',
    }),
    false
  );

  assert.equal(
    hasRoutinePortabilityRisk({
      watchCommand: 'python3 "$HOME/.ezra-mail-watch.py" --ci-fp-other',
      prompt: 'Report CI failures.',
      targetDevice: '',
      failoverPolicy: 'auto',
    }),
    true
  );

  assert.equal(
    hasRoutinePortabilityRisk({
      watchCommand: 'ssh -o BatchMode=yes acer python3 check.py',
      prompt: 'Report CI failures.',
      targetDevice: '',
      failoverPolicy: 'auto',
    }),
    true
  );

  assert.equal(
    hasRoutinePortabilityRisk({
      watchCommand: 'python3 "$HOME/.ezra-mail-watch.py" --ci-fp-other',
      prompt: 'Report CI failures.',
      targetDevice: 'predator-a0c1',
      failoverPolicy: 'primary_only',
    }),
    false
  );

  assert.equal(
    hasRoutinePortabilityRisk({
      watchCommand: 'python3 "$HOME/.ezra-mail-watch.py" --ci-fp-other',
      prompt: 'Report CI failures.',
      targetDevice: 'predator-a0c1',
      failoverPolicy: 'auto',
    }),
    true
  );
});
