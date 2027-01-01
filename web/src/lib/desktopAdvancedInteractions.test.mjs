import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildRefreshStreamControlMsg,
  buildReleaseAllControlMsg,
  buildTypeTextControlMsg,
  mapRemoteCursorShapeToCss,
  normalizeDesktopQualityPreset,
} from '../components/desktop/desktopV2Protocol.ts';
import {
  detectClientPlatform,
  normalizeKeyMapMode,
  shouldAutoEnableSwapCmdCtrl,
  shouldCaptureSystemShortcut,
  shouldSuppressStandaloneMeta,
  translateDesktopShortcutEvent,
} from '../components/desktop/desktopShortcutMapper.ts';
import {
  DESKTOP_FUNCTION_KEYS,
  EDGE_PAN_MARGIN_PX,
  INITIAL_STICKY_MODS,
  applyStickyModifiersToKeyEvent,
  buildRemoteGestureEvent,
  classifyWheelAction,
  clearStickyModifiers,
  computeEdgePanDelta,
  computeEdgePanVelocity,
  consumeStickyModifiers,
  extractPointerStylusFields,
  shouldSuppressAutoClipboardPush,
  shouldSuppressOutgoingInput,
  toggleStickyModifier,
} from '../components/desktop/desktopInteraction.ts';
import {
  FULLSCREEN_KEYBOARD_LOCK_KEYS,
  lockFullscreenKeyboard,
} from './desktopFullscreen.ts';
import {
  DESKTOP_AUDIO_CODEC_PCM16LE,
  DESKTOP_AUDIO_HEADER_SIZE,
  DESKTOP_AUDIO_VERSION,
  buildDesktopAudioWsUrl,
  deinterleavePcm16ToFloat32,
  encodeDesktopAudioFrame,
  parseDesktopAudioFrame,
} from '../components/desktop/desktopAudio.ts';
import {
  base64ToUint8Array,
  buildDesktopFileDownloadUrl,
  buildDesktopFileListUrl,
  buildDesktopFileUploadUrl,
  buildDesktopScreenshotFilename,
  formatFileSize,
  uint8ArrayToBase64,
} from '../components/desktop/desktopFiles.ts';
import { I18N } from './i18n.ts';

test('mapRemoteCursorShapeToCss maps all 14 standard CSS cursors, aliases, and unknown fallback', () => {
  const exactShapes = [
    'default',
    'pointer',
    'text',
    'grab',
    'grabbing',
    'ew-resize',
    'ns-resize',
    'nesw-resize',
    'nwse-resize',
    'crosshair',
    'not-allowed',
    'wait',
    'move',
    'none',
  ];
  for (const shape of exactShapes) {
    assert.equal(mapRemoteCursorShapeToCss(shape), shape);
  }
  assert.equal(mapRemoteCursorShapeToCss('IBEAM'), 'text');
  assert.equal(mapRemoteCursorShapeToCss('pointing_hand'), 'pointer');
  assert.equal(mapRemoteCursorShapeToCss('open_hand'), 'grab');
  assert.equal(mapRemoteCursorShapeToCss('closed_hand'), 'grabbing');
  assert.equal(mapRemoteCursorShapeToCss('resize_ew'), 'ew-resize');
  assert.equal(mapRemoteCursorShapeToCss('resize_ns'), 'ns-resize');
  assert.equal(mapRemoteCursorShapeToCss('hidden'), 'none');
  assert.equal(mapRemoteCursorShapeToCss('unknown_cursor'), 'default');
  assert.equal(mapRemoteCursorShapeToCss(null), 'default');
});

test('key remap modes support auto, swap_cmd_ctrl, raw, and system shortcut capture toggle', () => {
  assert.equal(normalizeKeyMapMode(true), 'auto');
  assert.equal(normalizeKeyMapMode(false), 'raw');
  assert.equal(normalizeKeyMapMode('swap_cmd_ctrl'), 'swap_cmd_ctrl');
  assert.equal(normalizeKeyMapMode('raw'), 'raw');

  // Swap Cmd <-> Ctrl explicitly swaps modifiers regardless of platform
  const swappedCmdC = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'c', code: 'KeyC', meta: true },
    true,
    'darwin',
    'swap_cmd_ctrl'
  );
  assert.deepEqual(swappedCmdC, { kind: 'key', key: 'c', code: 'KeyC', ctrl: true, meta: false });

  const swappedCtrlC = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'c', code: 'KeyC', ctrl: true },
    true,
    'darwin',
    'swap_cmd_ctrl'
  );
  assert.deepEqual(swappedCtrlC, { kind: 'keydown', key: 'c', code: 'KeyC', ctrl: false, meta: true });

  const swappedStandaloneMeta = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'Meta', code: 'MetaLeft', meta: true },
    true,
    'darwin',
    'swap_cmd_ctrl'
  );
  assert.deepEqual(swappedStandaloneMeta, {
    kind: 'keydown',
    key: 'Control',
    code: 'ControlLeft',
    ctrl: true,
    meta: false,
  });

  // Raw mode passes through untouched
  const rawEv = { kind: 'keydown', key: 'c', code: 'KeyC', meta: true };
  assert.deepEqual(translateDesktopShortcutEvent(rawEv, true, 'linux', 'raw'), rawEv);
  assert.equal(shouldSuppressStandaloneMeta(true, 'linux', 'raw'), false);
  assert.equal(shouldSuppressStandaloneMeta(true, 'linux', 'swap_cmd_ctrl'), false);
  assert.equal(shouldSuppressStandaloneMeta(true, 'linux', 'auto'), true);

  // Capture System Shortcuts toggle
  assert.equal(shouldCaptureSystemShortcut({ key: 't', meta: true }, true, true), true);
  assert.equal(shouldCaptureSystemShortcut({ key: 't', meta: true }, false, true), false);
  assert.equal(shouldCaptureSystemShortcut({ key: 'w', ctrl: true }, false, false), false);
  assert.equal(shouldCaptureSystemShortcut({ key: 'Tab', alt: true }, false, false), false);
  assert.equal(shouldCaptureSystemShortcut({ key: 'F11' }, false, false), false);
  assert.equal(shouldCaptureSystemShortcut({ key: 'a', meta: true }, false, true), true);
});

test('audio PCM16LE 16-byte header encodes, decodes, deinterleaves, and rejects invalid packets', () => {
  const samples = new Int16Array([0, 16384, -16384, 32767, -32768, 8192]);
  const packet = encodeDesktopAudioFrame({
    channels: 2,
    sampleRate: 48000,
    ptsUsBigInt: 1_234_567_890n,
    samples,
  });
  assert.equal(packet.byteLength, DESKTOP_AUDIO_HEADER_SIZE + samples.length * 2);

  const parsed = parseDesktopAudioFrame(packet);
  assert.ok(parsed);
  assert.equal(parsed.ver, DESKTOP_AUDIO_VERSION);
  assert.equal(parsed.codec, DESKTOP_AUDIO_CODEC_PCM16LE);
  assert.equal(parsed.channels, 2);
  assert.equal(parsed.sampleRate, 48000);
  assert.equal(parsed.ptsUsBigInt, 1_234_567_890n);
  assert.equal(parsed.frameCount, 3);
  assert.deepEqual(Array.from(parsed.samples), Array.from(samples));

  const chs = deinterleavePcm16ToFloat32(parsed.samples, parsed.channels);
  assert.equal(chs.length, 2);
  assert.equal(chs[0].length, 3);
  assert.equal(chs[1].length, 3);
  assert.equal(chs[0][0], 0);
  assert.equal(chs[1][0], 0.5);
  assert.equal(chs[0][1], -0.5);
  assert.equal(chs[0][2], -1);

  // Rejects truncated header, wrong version, wrong codec, bad channels, bad sample rate
  assert.equal(parseDesktopAudioFrame(packet.subarray(0, 15)), null);
  const badVer = packet.slice();
  badVer[0] = 1;
  assert.equal(parseDesktopAudioFrame(badVer), null);
  const badCodec = packet.slice();
  badCodec[1] = 2;
  assert.equal(parseDesktopAudioFrame(badCodec), null);
  const badCh = packet.slice();
  badCh[2] = 0;
  assert.equal(parseDesktopAudioFrame(badCh), null);
  const badRate = packet.slice();
  new DataView(badRate.buffer).setUint32(4, 1000, false);
  assert.equal(parseDesktopAudioFrame(badRate), null);

  assert.equal(
    buildDesktopAudioWsUrl('host:mac-mini', { protocol: 'https:', host: 'pebble.local:3789' }),
    'wss://pebble.local:3789/api/desktop/v2/audio/ws?target=host%3Amac-mini&proto=2'
  );
  assert.equal(
    buildDesktopAudioWsUrl('local', { protocol: 'http:', host: '127.0.0.1:3789' }),
    'ws://127.0.0.1:3789/api/desktop/v2/audio/ws?target=local&proto=2'
  );
});

test('file transfer URL helpers, screenshot filename, size formatting, and base64 round-trip work cleanly', () => {
  assert.equal(
    buildDesktopFileUploadUrl('host:mac-mini'),
    '/api/desktop/v2/files/upload?target=host%3Amac-mini&proto=2'
  );
  assert.equal(
    buildDesktopFileListUrl('local'),
    '/api/desktop/v2/files/list?target=local&proto=2'
  );
  assert.equal(
    buildDesktopFileDownloadUrl('host:mac-mini', 'report final.pdf'),
    '/api/desktop/v2/files/download?target=host%3Amac-mini&name=report+final.pdf&proto=2'
  );

  const dt = new Date(2026, 11, 17, 9, 5, 3);
  assert.equal(buildDesktopScreenshotFilename(dt), 'pebble-desktop-20261217-090503.png');

  assert.equal(formatFileSize(512), '512 B');
  assert.equal(formatFileSize(2048), '2.0 KB');
  assert.equal(formatFileSize(3 * 1024 * 1024), '3.0 MB');
  assert.equal(formatFileSize(undefined), '—');

  const raw = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10, 0, 255]);
  const b64 = uint8ArrayToBase64(raw);
  assert.deepEqual(Array.from(base64ToUint8Array(b64)), Array.from(raw));
});

test('gesture mode routing, quick gestures, and stylus pressure/tilt extraction behave accurately', () => {
  assert.equal(
    classifyWheelAction({
      ctrlKey: true,
      physicalCtrlHeld: false,
      altKey: false,
      metaKey: false,
      deltaMode: 0,
      gestureMode: 'local_zoom',
    }),
    'viewport_zoom'
  );
  assert.equal(
    classifyWheelAction({
      ctrlKey: true,
      physicalCtrlHeld: false,
      altKey: false,
      metaKey: false,
      deltaMode: 0,
      gestureMode: 'remote_gestures',
    }),
    'remote_pinch'
  );
  assert.deepEqual(buildRemoteGestureEvent('space_left'), { kind: 'gesture', gesture: 'space_left' });
  assert.deepEqual(buildRemoteGestureEvent('space_right'), { kind: 'gesture', gesture: 'space_right' });
  assert.deepEqual(buildRemoteGestureEvent('mission_control'), { kind: 'gesture', gesture: 'mission_control' });
  assert.deepEqual(buildRemoteGestureEvent('app_expose'), { kind: 'gesture', gesture: 'app_expose' });
  assert.deepEqual(buildRemoteGestureEvent('swipe_left'), { kind: 'gesture', gesture: 'swipe_left' });
  assert.deepEqual(buildRemoteGestureEvent('swipe_right'), { kind: 'gesture', gesture: 'swipe_right' });

  assert.deepEqual(
    extractPointerStylusFields({ pointerType: 'pen', pressure: 0.75, tiltX: 15.4, tiltY: -22.6 }),
    { pointerType: 'pen', pressure: 0.75, tiltX: 15, tiltY: -23 }
  );
  assert.deepEqual(
    extractPointerStylusFields({ pointerType: 'mouse', pressure: 1.5, tiltX: 120, tiltY: -120 }),
    { pointerType: 'mouse', pressure: 1, tiltX: 90, tiltY: -90 }
  );
  assert.deepEqual(
    extractPointerStylusFields({ pointerType: 'touch' }),
    { pointerType: 'touch' }
  );
});

test('all new advanced desktop interaction i18n keys exist in EN and ZH without CJK leakage in EN', () => {
  const newKeys = [
    'deskAudioMute',
    'deskAudioUnmute',
    'deskAutoClipboard',
    'deskAutoMatchSize',
    'deskCaptureSystemShortcuts',
    'deskDisplay',
    'deskDisplayPrimary',
    'deskExitPointerLock',
    'deskFiles',
    'deskFilesDownload',
    'deskFilesDropHint',
    'deskFilesEmpty',
    'deskFilesLoading',
    'deskFilesUpload',
    'deskFilesUploadFailed',
    'deskFilesUploaded',
    'deskFilesUploading',
    'deskGestureAppExpose',
    'deskGestureLocalZoom',
    'deskGestureMissionControl',
    'deskMissionControl',
    'deskRemoteSpaces',
    'deskSpaceLeft',
    'deskSpaceRight',
    'deskGestureMode',
    'deskGestureRemote',
    'deskGestureSwipeLeft',
    'deskGestureSwipeRight',
    'deskKeyMap',
    'deskKeyMapAuto',
    'deskKeyMapRaw',
    'deskKeyMapSwap',
    'deskLockOnDisconnect',
    'deskMatchWindowSize',
    'deskMoreControls',
    'deskPointerLock',
    'deskPrivacyCurtain',
    'deskClipboardEmpty',
    'deskClipboardTyped',
    'deskFnKeys',
    'deskHoldEscExitFullscreen',
    'deskKeysReleased',
    'deskQualityPreset',
    'deskReleaseStuckKeys',
    'deskScreenshot',
    'deskScreenshotSaved',
    'deskStatsHud',
    'deskSwapCmdCtrl',
    'deskTypeClipboard',
    'deskViewOnly',
    'deskViewOnlyActive',
    'deskWakeUnlock',
  ];
  const cjkRe = /[\u3000-\u303F\u3400-\u4DBF\u4E00-\u9FFF\uFF01-\uFF5E]/;
  for (const key of newKeys) {
    assert.ok(I18N.en[key]?.length > 0, `missing EN key ${key}`);
    assert.ok(I18N['zh-CN'][key]?.length > 0, `missing ZH key ${key}`);
    assert.equal(cjkRe.test(I18N.en[key]), false, `EN key ${key} must not contain CJK`);
  }
});

test('cross-OS swapCmdCtrl auto-detection and Meta/Control remapping on keydown, keyup, and modifier masks', () => {
  assert.equal(detectClientPlatform({ platform: 'MacIntel', userAgent: '' }), 'darwin');
  assert.equal(detectClientPlatform({ platform: 'Win32', userAgent: '' }), 'windows');
  assert.equal(detectClientPlatform({ platform: 'Linux x86_64', userAgent: '' }), 'linux');

  assert.equal(shouldAutoEnableSwapCmdCtrl('darwin', 'windows'), true);
  assert.equal(shouldAutoEnableSwapCmdCtrl('darwin', 'linux'), true);
  assert.equal(shouldAutoEnableSwapCmdCtrl('windows', 'darwin'), true);
  assert.equal(shouldAutoEnableSwapCmdCtrl('linux', 'darwin'), true);
  assert.equal(shouldAutoEnableSwapCmdCtrl('darwin', 'darwin'), false);
  assert.equal(shouldAutoEnableSwapCmdCtrl('windows', 'linux'), false);
  assert.equal(shouldAutoEnableSwapCmdCtrl('darwin', ''), false);

  const metaUp = translateDesktopShortcutEvent(
    { kind: 'keyup', key: 'Meta', code: 'MetaRight', meta: false },
    true,
    'windows',
    'swap_cmd_ctrl'
  );
  assert.deepEqual(metaUp, {
    kind: 'keyup',
    key: 'Control',
    code: 'ControlRight',
    ctrl: false,
    meta: false,
  });

  const ctrlUp = translateDesktopShortcutEvent(
    { kind: 'keyup', key: 'Control', code: 'ControlLeft', ctrl: false },
    false,
    'darwin',
    'swap_cmd_ctrl'
  );
  assert.deepEqual(ctrlUp, {
    kind: 'keyup',
    key: 'Meta',
    code: 'MetaLeft',
    ctrl: false,
    meta: false,
  });

  const shiftWithMeta = translateDesktopShortcutEvent(
    { kind: 'keydown', key: 'Shift', code: 'ShiftLeft', shift: true, meta: true },
    true,
    'linux',
    'swap_cmd_ctrl'
  );
  assert.deepEqual(shiftWithMeta, {
    kind: 'keydown',
    key: 'Shift',
    code: 'ShiftLeft',
    shift: true,
    ctrl: true,
    meta: false,
  });
});

test('viewOnly suppression blocks outgoing input and auto-clipboard-push cleanly', () => {
  assert.equal(shouldSuppressOutgoingInput({ viewOnly: false, selfControl: false, inputEnabled: true }), false);
  assert.equal(shouldSuppressOutgoingInput({ viewOnly: true, selfControl: false, inputEnabled: true }), true);
  assert.equal(shouldSuppressOutgoingInput({ viewOnly: false, selfControl: true, inputEnabled: true }), true);
  assert.equal(shouldSuppressOutgoingInput({ viewOnly: false, selfControl: false, inputEnabled: false }), true);

  assert.equal(
    shouldSuppressAutoClipboardPush({ viewOnly: false, selfControl: false, inputEnabled: true, autoClipboardSync: true }),
    false
  );
  assert.equal(
    shouldSuppressAutoClipboardPush({ viewOnly: true, selfControl: false, inputEnabled: true, autoClipboardSync: true }),
    true
  );
  assert.equal(
    shouldSuppressAutoClipboardPush({ viewOnly: false, selfControl: false, inputEnabled: true, autoClipboardSync: false }),
    true
  );
});

test('v3 control message builders (type_text, release_all, refresh_stream) and quality presets', () => {
  assert.deepEqual(buildTypeTextControlMsg(7, 'hello world'), {
    type: 'type_text',
    id: 7,
    text: 'hello world',
  });
  assert.deepEqual(buildReleaseAllControlMsg(8), {
    type: 'release_all',
    id: 8,
  });
  assert.deepEqual(buildRefreshStreamControlMsg(9), {
    type: 'refresh_stream',
    id: 9,
  });

  assert.equal(normalizeDesktopQualityPreset('low'), 'low');
  assert.equal(normalizeDesktopQualityPreset('MEDIUM'), 'medium');
  assert.equal(normalizeDesktopQualityPreset('high'), 'high');
  assert.equal(normalizeDesktopQualityPreset('ultra'), 'ultra');
  assert.equal(normalizeDesktopQualityPreset('unknown'), 'auto');
  assert.equal(normalizeDesktopQualityPreset(null), 'auto');
});

test('viewport edge-panning velocity and delta math scale smoothly near edges and stay zero inside', () => {
  assert.equal(EDGE_PAN_MARGIN_PX, 36);
  // Center of 1000x600 viewport -> zero pan
  assert.deepEqual(computeEdgePanVelocity(500, 300, 1000, 600), { vx: 0, vy: 0 });
  assert.deepEqual(computeEdgePanDelta(500, 300, 1000, 600, 16), { dx: 0, dy: 0 });

  // Left edge (x=0) -> positive vx (shifts canvas right to reveal left area)
  const leftEdge = computeEdgePanVelocity(0, 300, 1000, 600, 36, 540);
  assert.equal(leftEdge.vx, 540);
  assert.equal(leftEdge.vy, 0);

  // Halfway into right edge (x = 1000 - 18 = 982) -> -50% max speed
  const rightHalf = computeEdgePanVelocity(982, 300, 1000, 600, 36, 540);
  assert.equal(rightHalf.vx, -270);
  assert.equal(rightHalf.vy, 0);

  // Top-left corner delta over 50ms -> positive dx & dy
  const cornerDelta = computeEdgePanDelta(0, 0, 1000, 600, 50, 36, 500);
  assert.equal(cornerDelta.dx, 25);
  assert.equal(cornerDelta.dy, 25);

  // Bottom-right corner clamps huge dtMs at 100ms
  const clampedDelta = computeEdgePanDelta(1000, 600, 1000, 600, 5000, 36, 500);
  assert.equal(clampedDelta.dx, -50);
  assert.equal(clampedDelta.dy, -50);
});

test('sticky modifier state machine toggles, applies, consumes, clears, and exposes F1-F12', () => {
  assert.equal(DESKTOP_FUNCTION_KEYS.length, 12);
  assert.equal(DESKTOP_FUNCTION_KEYS[0], 'F1');
  assert.equal(DESKTOP_FUNCTION_KEYS[11], 'F12');

  let mods = toggleStickyModifier(INITIAL_STICKY_MODS, 'ctrl');
  mods = toggleStickyModifier(mods, 'shift');
  assert.deepEqual(mods, { ctrl: true, alt: false, meta: false, shift: true });

  // Toggling ctrl off again
  mods = toggleStickyModifier(mods, 'ctrl');
  assert.deepEqual(mods, { ctrl: false, alt: false, meta: false, shift: true });

  const applied = applyStickyModifiersToKeyEvent({ kind: 'key', key: 'Tab', code: 'Tab' }, mods);
  assert.deepEqual(applied, { kind: 'key', key: 'Tab', code: 'Tab', shift: true });

  const consumed = consumeStickyModifiers(mods);
  assert.deepEqual(consumed.active, { ctrl: false, alt: false, meta: false, shift: true });
  assert.deepEqual(consumed.next, INITIAL_STICKY_MODS);

  assert.deepEqual(clearStickyModifiers(), INITIAL_STICKY_MODS);
});

test('fullscreen keyboard lock passes required system shortcut keyCodes', async () => {
  let receivedKeys = null;
  const fakeNav = {
    keyboard: {
      lock: async (keys) => {
        receivedKeys = keys;
      },
    },
  };
  const ok = await lockFullscreenKeyboard(fakeNav);
  assert.equal(ok, true);
  assert.deepEqual(receivedKeys, [...FULLSCREEN_KEYBOARD_LOCK_KEYS]);
  assert.deepEqual(receivedKeys, ['Escape', 'Tab', 'KeyW', 'KeyT', 'KeyN', 'KeyR', 'KeyQ']);
});
