import assert from 'node:assert/strict';
import test from 'node:test';
import {
  isRemoteMacPlatform,
  shouldSuppressStandaloneMeta,
  translateDesktopShortcutEvent,
} from '../components/desktop/desktopShortcutMapper.ts';

test('macOS browser to Linux/Windows remote maps Cmd shortcuts to Ctrl atomically', () => {
  const out = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'c', code: 'KeyC', meta: true },
    true,
    'linux',
    true,
  );
  assert.deepEqual(out, {
    kind: 'key',
    key: 'c',
    code: 'KeyC',
    ctrl: true,
    meta: false,
  });
});

test('macOS browser to Windows maps Cmd+Arrow to Home/End and Option+Backspace to Ctrl+Backspace', () => {
  const left = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'ArrowLeft', code: 'ArrowLeft', meta: true, shift: true },
    true,
    'windows',
    true,
  );
  assert.deepEqual(left, {
    kind: 'key',
    key: 'Home',
    code: 'Home',
    shift: true,
    meta: false,
  });

  const optDel = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'Backspace', code: 'Backspace', alt: true },
    true,
    'linux',
    true,
  );
  assert.deepEqual(optDel, {
    kind: 'key',
    key: 'Backspace',
    code: 'Backspace',
    ctrl: true,
    alt: false,
  });
});

test('macOS browser to Linux preserves native Ctrl+* terminal chords', () => {
  const ctrlC = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'c', code: 'KeyC', ctrl: true },
    true,
    'linux',
    true,
  );
  assert.deepEqual(ctrlC, {
    kind: 'keydown',
    key: 'c',
    code: 'KeyC',
    ctrl: true,
  });
});

test('Windows/Linux browser to macOS remote maps Ctrl editing shortcuts to Cmd and word nav to Option', () => {
  const paste = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'v', code: 'KeyV', ctrl: true },
    false,
    'darwin',
    true,
  );
  assert.deepEqual(paste, {
    kind: 'key',
    key: 'v',
    code: 'KeyV',
    meta: true,
    ctrl: false,
  });

  const wordLeft = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'ArrowLeft', code: 'ArrowLeft', ctrl: true },
    false,
    'darwin',
    true,
  );
  assert.deepEqual(wordLeft, {
    kind: 'key',
    key: 'ArrowLeft',
    code: 'ArrowLeft',
    alt: true,
    ctrl: false,
  });
});

test('standalone Meta suppression and platform detection behave accurately', () => {
  assert.equal(isRemoteMacPlatform('darwin'), true);
  assert.equal(isRemoteMacPlatform('macOS'), true);
  assert.equal(isRemoteMacPlatform('linux'), false);

  assert.equal(shouldSuppressStandaloneMeta(true, 'linux', true), true);
  assert.equal(shouldSuppressStandaloneMeta(true, 'windows', true), true);
  assert.equal(shouldSuppressStandaloneMeta(true, 'darwin', true), false);
  assert.equal(shouldSuppressStandaloneMeta(true, 'linux', false), false);
  assert.equal(shouldSuppressStandaloneMeta(false, 'linux', true), false);
});
