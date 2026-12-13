import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  DESKTOP_ERROR_I18N_KEYS,
  DESKTOP_V2_HEADER_SIZE,
  DESKTOP_V2_VERSION,
  DesktopSessionFSM,
  DesktopV2Codec,
  DesktopV2Flag,
  DesktopV2MsgType,
  DesktopV2ProtocolError,
  FIRST_FRAME_WATCHDOG_MS,
  FRAME_POLL_MAX_CONSEC_ERRORS,
  FRAME_POLL_TIMEOUT_MS,
  PING_INTERVAL_MS,
  PONG_TIMEOUT_MS,
  RECONNECT_BACKOFF_MS,
  STREAMING_RESET_BACKOFF_MS,
  WS_CONNECT_TIMEOUT_MS,
  buildTransportLadder,
  computeReconnectDelayMs,
  desktopErrorCodeToI18nKey,
  encodeDesktopV2CodecConfig,
  encodeDesktopV2Packet,
  isLocalDesktopTarget,
  isLoopbackHostname,
  isSelfControlDesktopTarget,
  isVirtualDesktopTarget,
  parseDesktopV2CodecConfig,
  parseDesktopV2Header,
  parseDesktopV2Packet,
  validateAvccAccessUnit,
} from '../components/desktop/desktopV2Protocol.ts';
import { I18N } from './i18n.ts';

function hexToBytes(hex) {
  const clean = hex.replace(/\s+/g, '');
  assert.equal(clean.length % 2, 0, 'hex length must be even');
  const out = new Uint8Array(clean.length / 2);
  for (let i = 0; i < out.length; i++) {
    out[i] = Number.parseInt(clean.slice(i * 2, i * 2 + 2), 16);
  }
  return out;
}

function bytesToHex(bytes) {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

const GOLDEN_CODEC_CONFIG_HEX = [
  '02 01 01 02',
  '00 01 00 00',
  '00 00 00 00 00 0F 42 40',
  '00 00 00 01',
  '00 00 00 32',
  '07 80 04 38',
  '07 80 04 38',
  '00 00 00 00',
  '0B 61 76 63 31 2E 36 34 30 30 32 38',
  '00 14 01 64 00 28 FF E1 00 05 67 64 00 28 AC 01 00 04 68 CE 38 80',
  '02',
  '07 00 05 67 64 00 28 AC',
  '08 00 04 68 CE 38 80',
].join(' ');

test('Golden 86-byte CodecConfig packet parses and round-trips byte-for-byte', () => {
  const bytes = hexToBytes(GOLDEN_CODEC_CONFIG_HEX);
  assert.equal(bytes.byteLength, 86);

  const pkt = parseDesktopV2Packet(bytes);
  assert.equal(pkt.header.ver, DESKTOP_V2_VERSION);
  assert.equal(pkt.header.msgType, DesktopV2MsgType.CodecConfig);
  assert.equal(pkt.header.codec, DesktopV2Codec.H264);
  assert.equal(pkt.header.flags, DesktopV2Flag.ConfigChanged);
  assert.equal(pkt.header.streamEpoch, 1);
  assert.equal(pkt.header.reserved, 0);
  assert.equal(pkt.header.ptsUs, 1_000_000);
  assert.equal(pkt.header.ptsUsBigInt, 1_000_000n);
  assert.equal(pkt.header.seq, 1);
  assert.equal(pkt.header.payloadLen, 50);
  assert.equal(pkt.header.width, 1920);
  assert.equal(pkt.header.height, 1080);
  assert.equal(pkt.header.logicalW, 1920);
  assert.equal(pkt.header.logicalH, 1080);
  assert.equal(pkt.header.logicalX, 0);
  assert.equal(pkt.header.logicalY, 0);
  assert.equal(pkt.payload.byteLength, 50);
  assert.equal(pkt.payload.buffer, bytes.buffer);
  assert.equal(pkt.payload.byteOffset, DESKTOP_V2_HEADER_SIZE);

  const cfg = parseDesktopV2CodecConfig(pkt.payload);
  assert.equal(cfg.codecStr, 'avc1.640028');
  assert.equal(cfg.description.byteLength, 20);
  assert.equal(
    bytesToHex(cfg.description),
    '01640028ffe1000567640028ac01000468ce3880'
  );
  assert.ok(cfg.avcCOrHvcC instanceof Uint8Array);
  assert.equal(bytesToHex(cfg.avcCOrHvcC), bytesToHex(cfg.description));
  assert.equal(cfg.paramSets.length, 2);
  assert.equal(cfg.paramSets[0].nalType, 7);
  assert.equal(bytesToHex(cfg.paramSets[0].data), '67640028ac');
  assert.equal(cfg.paramSets[1].nalType, 8);
  assert.equal(bytesToHex(cfg.paramSets[1].data), '68ce3880');

  const encodedPayload = encodeDesktopV2CodecConfig({
    codecStr: cfg.codecStr,
    description: cfg.description,
    paramSets: cfg.paramSets,
  });
  const encodedPkt = encodeDesktopV2Packet(pkt.header, encodedPayload);
  assert.equal(bytesToHex(encodedPkt), bytesToHex(bytes));
});

test('36-byte header supports signed negative multi-monitor coords, StillJPEG, AVCC validation, and non-zero byteOffset', () => {
  const jpegBytes = new Uint8Array([0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0xff, 0xd9]);
  const raw = encodeDesktopV2Packet(
    {
      msgType: DesktopV2MsgType.StillJPEG,
      codec: DesktopV2Codec.JPEG,
      flags: DesktopV2Flag.RemoteFallback | DesktopV2Flag.IdleHeartbeat,
      streamEpoch: 3,
      reserved: 0x1234,
      ptsUs: 987_654_321,
      seq: 42,
      width: 2560,
      height: 1440,
      logicalW: 1280,
      logicalH: 720,
      logicalX: -1920,
      logicalY: -1080,
    },
    jpegBytes
  );

  const padded = new Uint8Array(raw.byteLength + 7);
  padded.set(raw, 5);
  const view = padded.subarray(5, 5 + raw.byteLength);

  const pkt = parseDesktopV2Packet(view);
  assert.equal(pkt.header.msgType, DesktopV2MsgType.StillJPEG);
  assert.equal(pkt.header.codec, DesktopV2Codec.JPEG);
  assert.equal(pkt.header.streamEpoch, 3);
  assert.equal(pkt.header.reserved, 0x1234);
  assert.equal(pkt.header.ptsUs, 987_654_321);
  assert.equal(pkt.header.seq, 42);
  assert.equal(pkt.header.logicalX, -1920);
  assert.equal(pkt.header.logicalY, -1080);
  assert.equal(bytesToHex(pkt.payload), bytesToHex(jpegBytes));

  const validAvcc = hexToBytes('00000003 658884 00000002 0601');
  assert.equal(validateAvccAccessUnit(validAvcc), true);
  assert.equal(validateAvccAccessUnit(hexToBytes('00000000')), false);
  assert.equal(validateAvccAccessUnit(hexToBytes('00000005 658884')), false);
  assert.equal(validateAvccAccessUnit(hexToBytes('00000002 6588 99')), false);
});

test('v2 parser rejects truncated headers, wrong versions, unknown types/codecs, payload mismatches, and malformed CodecConfig', () => {
  const valid = hexToBytes(GOLDEN_CODEC_CONFIG_HEX);

  for (const len of [0, 1, 16, 35]) {
    assert.throws(
      () => parseDesktopV2Header(valid.subarray(0, len)),
      (err) => err instanceof DesktopV2ProtocolError && err.code === 'truncated_header'
    );
  }

  const badVer = valid.slice();
  badVer[0] = 0x01;
  assert.throws(
    () => parseDesktopV2Packet(badVer),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'invalid_version'
  );

  const badType = valid.slice();
  badType[1] = 0x09;
  assert.throws(
    () => parseDesktopV2Packet(badType),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'invalid_msg_type'
  );

  const badCodec = valid.slice();
  badCodec[2] = 0x07;
  assert.throws(
    () => parseDesktopV2Packet(badCodec),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'invalid_codec'
  );

  const badMismatch1 = valid.slice();
  badMismatch1[1] = DesktopV2MsgType.VideoFrame;
  badMismatch1[2] = DesktopV2Codec.JPEG;
  assert.throws(
    () => parseDesktopV2Packet(badMismatch1),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'codec_mismatch'
  );
  const badMismatch2 = valid.slice();
  badMismatch2[1] = DesktopV2MsgType.StillJPEG;
  badMismatch2[2] = DesktopV2Codec.H264;
  assert.throws(
    () => parseDesktopV2Packet(badMismatch2),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'codec_mismatch'
  );

  const zeroDim = valid.slice();
  zeroDim[24] = 0;
  zeroDim[25] = 0;
  assert.throws(
    () => parseDesktopV2Packet(zeroDim),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'invalid_dimensions'
  );

  const badAvccOverflow = encodeDesktopV2Packet(
    {
      msgType: DesktopV2MsgType.VideoFrame,
      codec: DesktopV2Codec.H264,
      flags: DesktopV2Flag.Key,
      streamEpoch: 1,
      ptsUs: 1000,
      seq: 2,
      width: 1920,
      height: 1080,
      logicalW: 1920,
      logicalH: 1080,
      logicalX: 0,
      logicalY: 0,
    },
    hexToBytes('00000010 6588')
  );
  assert.throws(
    () => parseDesktopV2Packet(badAvccOverflow),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'invalid_avcc_payload'
  );
  const badAvccZero = encodeDesktopV2Packet(
    {
      msgType: DesktopV2MsgType.VideoFrame,
      codec: DesktopV2Codec.H264,
      flags: DesktopV2Flag.Key,
      streamEpoch: 1,
      ptsUs: 1000,
      seq: 2,
      width: 1920,
      height: 1080,
      logicalW: 1920,
      logicalH: 1080,
      logicalX: 0,
      logicalY: 0,
    },
    hexToBytes('00000000')
  );
  assert.throws(
    () => parseDesktopV2Packet(badAvccZero),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'invalid_avcc_payload'
  );

  assert.throws(
    () => parseDesktopV2Packet(valid.subarray(0, valid.byteLength - 1)),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'truncated_payload'
  );

  const extra = new Uint8Array(valid.byteLength + 1);
  extra.set(valid, 0);
  assert.throws(
    () => parseDesktopV2Packet(extra),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'trailing_bytes'
  );

  const validPayload = valid.subarray(DESKTOP_V2_HEADER_SIZE);
  assert.throws(() => parseDesktopV2CodecConfig(new Uint8Array(0)), DesktopV2ProtocolError);
  assert.throws(() => parseDesktopV2CodecConfig(new Uint8Array([0x00, 0x00, 0x00, 0x00])), DesktopV2ProtocolError);
  assert.throws(
    () => parseDesktopV2CodecConfig(validPayload.subarray(0, validPayload.byteLength - 2)),
    DesktopV2ProtocolError
  );
  const trailingCfg = new Uint8Array(validPayload.byteLength + 1);
  trailingCfg.set(validPayload, 0);
  assert.throws(
    () => parseDesktopV2CodecConfig(trailingCfg),
    (err) => err instanceof DesktopV2ProtocolError && err.code === 'trailing_bytes'
  );
});

test('isLocalDesktopTarget recognizes host:<selfHostId> and fallback ladder matches §6.1', () => {
  assert.equal(isLocalDesktopTarget(''), true);
  assert.equal(isLocalDesktopTarget('local'), true);
  assert.equal(isLocalDesktopTarget('virtual:1'), true);
  assert.equal(isLocalDesktopTarget('local:virtual:2'), true);
  assert.equal(isLocalDesktopTarget('host:mac-pro', { selfHostId: 'mac-pro' }), true);
  assert.equal(isLocalDesktopTarget('host:mac-pro:virtual:1', { selfHostId: 'mac-pro' }), true);
  assert.equal(isLocalDesktopTarget('host:mac-mini', { selfHostId: 'mac-pro' }), false);
  assert.equal(isLocalDesktopTarget('node:ubuntu-01', { selfHostId: 'mac-pro' }), false);
  assert.equal(
    isLocalDesktopTarget('host:custom', {
      selfHostId: 'other',
      targets: [{ id: 'host:custom', local: true }],
    }),
    true
  );
  assert.equal(
    isLocalDesktopTarget('host:mac-pro', {
      selfHostId: 'mac-pro',
      targets: [{ id: 't1', canonicalId: 'host:mac-pro', local: false }],
    }),
    false
  );

  assert.deepEqual(
    buildTransportLadder({
      supportsV2: true,
      supportsV2Hevc: true,
      supportsV1Ws: true,
      supportsV1Hevc: true,
      isLocalTarget: true,
      hasWebCodecs: true,
      clientHwHevc: true,
    }),
    ['v2-hevc', 'v2-h264', 'v2-jpeg', 'degraded_polling']
  );

  assert.deepEqual(
    buildTransportLadder({
      supportsV2: true,
      supportsV2Hevc: true,
      supportsV1Ws: true,
      supportsV1Hevc: true,
      isLocalTarget: true,
      hasWebCodecs: true,
      clientHwHevc: false,
    }),
    ['v2-h264', 'v2-jpeg', 'degraded_polling']
  );

  assert.deepEqual(
    buildTransportLadder({
      supportsV2: true,
      supportsV2Hevc: true,
      supportsV1Ws: true,
      supportsV1Hevc: true,
      isLocalTarget: false,
      hasWebCodecs: true,
      clientHwHevc: true,
    }),
    ['v2-jpeg', 'degraded_polling']
  );

  assert.deepEqual(
    buildTransportLadder({
      supportsV2: true,
      supportsV2Hevc: true,
      supportsV1Ws: true,
      supportsV1Hevc: true,
      isLocalTarget: false,
      hasWebCodecs: true,
      clientHwHevc: true,
      supportsV2RemoteVideo: true,
    }),
    ['v2-hevc', 'v2-h264', 'v2-jpeg', 'degraded_polling']
  );

  assert.deepEqual(
    buildTransportLadder({
      supportsV2: false,
      supportsV2Hevc: false,
      supportsV1Ws: true,
      supportsV1Hevc: false,
      isLocalTarget: true,
      hasWebCodecs: true,
      clientHwHevc: false,
    }),
    ['v1-h264', 'degraded_polling']
  );
});

test('Unified 9-state FSM enforces exact timers, backoff jitter, fallback ladder, and zero infinite spinners', () => {
  assert.equal(WS_CONNECT_TIMEOUT_MS, 5_000);
  assert.equal(FIRST_FRAME_WATCHDOG_MS, 4_000);
  assert.equal(PING_INTERVAL_MS, 5_000);
  assert.equal(PONG_TIMEOUT_MS, 15_000);
  assert.deepEqual([...RECONNECT_BACKOFF_MS], [500, 1000, 2000, 4000, 8000]);
  assert.equal(STREAMING_RESET_BACKOFF_MS, 10_000);
  assert.equal(FRAME_POLL_TIMEOUT_MS, 10_000);
  assert.equal(FRAME_POLL_MAX_CONSEC_ERRORS, 2);

  for (let i = 0; i < RECONNECT_BACKOFF_MS.length; i++) {
    const base = RECONNECT_BACKOFF_MS[i];
    assert.equal(computeReconnectDelayMs(i, () => 0), Math.round(base * 0.8));
    assert.equal(computeReconnectDelayMs(i, () => 0.5), base);
    assert.equal(computeReconnectDelayMs(i, () => 1), Math.round(base * 1.2));
  }

  const fsm = new DesktopSessionFSM(
    ['v2-hevc', 'v2-h264', 'v2-jpeg', 'degraded_polling'],
    () => 0.5
  );
  assert.equal(fsm.snapshot.state, 'disconnected');

  let tr = fsm.dispatch({ type: 'open' });
  assert.equal(tr.snapshot.state, 'connecting');
  assert.equal(tr.snapshot.tier, 'v2-hevc');
  const attempt1 = tr.snapshot.attemptId;

  tr = fsm.dispatch({ type: 'connect_timeout', attemptId: attempt1 });
  assert.equal(tr.snapshot.state, 'connecting');
  assert.equal(tr.snapshot.tier, 'v2-h264');
  const attempt2 = tr.snapshot.attemptId;
  assert.notEqual(attempt2, attempt1);

  tr = fsm.dispatch({ type: 'connect_timeout', attemptId: attempt1 });
  assert.equal(tr.changed, false);
  assert.equal(tr.snapshot.tier, 'v2-h264');

  tr = fsm.dispatch({ type: 'ws_open', attemptId: attempt2 });
  assert.equal(tr.snapshot.state, 'waiting_first_frame');
  assert.equal(tr.effect, 'start_first_frame_watchdog');

  tr = fsm.dispatch({ type: 'first_frame_timeout', attemptId: attempt2 });
  assert.equal(tr.snapshot.state, 'connecting');
  assert.equal(tr.snapshot.tier, 'v2-jpeg');
  const attempt3 = tr.snapshot.attemptId;

  tr = fsm.dispatch({ type: 'ws_open', attemptId: attempt3 });
  assert.equal(tr.snapshot.state, 'waiting_first_frame');
  tr = fsm.dispatch({ type: 'decoder_failed', attemptId: attempt3, error: 'bad jpeg' });
  assert.equal(tr.snapshot.state, 'degraded_polling');
  assert.equal(tr.snapshot.tier, 'degraded_polling');
  const pollAttempt = tr.snapshot.attemptId;

  tr = fsm.dispatch({ type: 'poll_error', attemptId: pollAttempt, code: 'stream_timeout' });
  assert.equal(tr.snapshot.state, 'degraded_polling');
  assert.equal(tr.snapshot.consecutivePollErrors, 1);

  tr = fsm.dispatch({ type: 'poll_error', attemptId: pollAttempt, code: 'stream_timeout' });
  assert.equal(tr.snapshot.state, 'error');
  assert.equal(tr.snapshot.errorCode, 'stream_timeout');

  tr = fsm.dispatch({ type: 'switch_compat' });
  assert.equal(tr.snapshot.state, 'degraded_polling');

  tr = fsm.dispatch({ type: 'manual_retry' });
  assert.equal(tr.snapshot.state, 'connecting');
  assert.equal(tr.snapshot.tier, 'v2-hevc');
  let aid = tr.snapshot.attemptId;
  fsm.dispatch({ type: 'ws_open', attemptId: aid });
  tr = fsm.dispatch({ type: 'frame_rendered', attemptId: aid, nowMs: 1_000, codec: 'hevc' });
  assert.equal(tr.snapshot.state, 'streaming');
  assert.equal(tr.snapshot.activeCodec, 'hevc');

  tr = fsm.dispatch({ type: 'pause' });
  assert.equal(tr.snapshot.state, 'paused');
  assert.equal(tr.effect, 'stop_streams');

  tr = fsm.dispatch({ type: 'resume' });
  assert.equal(tr.snapshot.state, 'connecting');
  aid = tr.snapshot.attemptId;
  fsm.dispatch({ type: 'ws_open', attemptId: aid });
  fsm.dispatch({ type: 'frame_rendered', attemptId: aid, nowMs: 2_000, codec: 'hevc' });
  assert.equal(fsm.snapshot.state, 'streaming');

  tr = fsm.dispatch({ type: 'decoder_failed', attemptId: aid });
  assert.equal(tr.snapshot.state, 'streaming');
  assert.equal(tr.effect, 'request_keyframe');
  tr = fsm.dispatch({ type: 'decoder_failed', attemptId: aid });
  assert.equal(tr.snapshot.state, 'streaming');
  assert.equal(tr.effect, 'request_keyframe');
  tr = fsm.dispatch({ type: 'decoder_failed', attemptId: aid });
  assert.equal(tr.snapshot.state, 'reconnecting');
  assert.equal(tr.reconnectDelayMs, 500);

  aid = tr.snapshot.attemptId;
  tr = fsm.dispatch({ type: 'frame_rendered', attemptId: aid, nowMs: 5_000, codec: 'hevc' });
  assert.equal(tr.snapshot.state, 'streaming');
  assert.equal(tr.snapshot.backoffIndex, 1);
  tr = fsm.dispatch({ type: 'frame_rendered', attemptId: aid, nowMs: 15_000, codec: 'hevc' });
  assert.equal(tr.snapshot.backoffIndex, 0);

  tr = fsm.dispatch({ type: 'pong_timeout', attemptId: aid });
  assert.equal(tr.snapshot.state, 'reconnecting');
  assert.equal(tr.reconnectDelayMs, 500);
  tr = fsm.dispatch({ type: 'ws_error', attemptId: tr.snapshot.attemptId });
  assert.equal(tr.snapshot.state, 'reconnecting');
  assert.equal(tr.reconnectDelayMs, 1000);
  tr = fsm.dispatch({ type: 'ws_error', attemptId: tr.snapshot.attemptId });
  assert.equal(tr.snapshot.state, 'reconnecting');
  assert.equal(tr.reconnectDelayMs, 2000);
  tr = fsm.dispatch({ type: 'ws_error', attemptId: tr.snapshot.attemptId });
  assert.equal(tr.snapshot.state, 'connecting');
  assert.equal(tr.snapshot.tier, 'v2-h264');

  const singleFsm = new DesktopSessionFSM(['v2-h264'], () => 0.5);
  tr = singleFsm.dispatch({ type: 'open' });
  singleFsm.dispatch({ type: 'ws_open', attemptId: tr.snapshot.attemptId });
  singleFsm.dispatch({ type: 'frame_rendered', attemptId: tr.snapshot.attemptId, nowMs: 1_000 });
  tr = singleFsm.dispatch({ type: 'ws_error', attemptId: tr.snapshot.attemptId });
  assert.equal(tr.snapshot.state, 'reconnecting');
  assert.equal(tr.reconnectDelayMs, 500);
  const expectedDelays = [1000, 2000, 4000, 8000];
  for (const expectedDelay of expectedDelays) {
    tr = singleFsm.dispatch({ type: 'ws_error', attemptId: tr.snapshot.attemptId });
    assert.equal(tr.snapshot.state, 'reconnecting');
    assert.equal(tr.reconnectDelayMs, expectedDelay);
  }
  tr = singleFsm.dispatch({ type: 'ws_error', attemptId: tr.snapshot.attemptId });
  assert.equal(tr.snapshot.state, 'error');

  tr = fsm.dispatch({ type: 'permission_denied', code: 'screen_recording_denied' });
  assert.equal(tr.snapshot.state, 'blocked_permission');
  assert.equal(tr.snapshot.errorCode, 'screen_recording_denied');
});

test('All structured desktop error codes and i18n keys exist in EN and ZH dictionaries', () => {
  const expectedErrorCodes = [
    'screen_recording_denied',
    'accessibility_denied',
    'capture_stalled',
    'capture_interrupted',
    'stream_timeout',
    'decoder_failed',
    'target_offline',
    'input_disabled',
    'input_overloaded',
    'too_many_viewers',
    'unsupported_slot',
    'peer_view_disabled',
    'peer_control_disabled',
    'self_control_blocked',
    'control_held',
  ];
  assert.equal(Object.keys(DESKTOP_ERROR_I18N_KEYS).length, expectedErrorCodes.length);
  for (const code of expectedErrorCodes) {
    const key = desktopErrorCodeToI18nKey(code);
    assert.ok(key, `missing i18n key for error code ${code}`);
    assert.ok(I18N.en[key]?.length > 0, `missing en translation for ${key}`);
    assert.ok(I18N['zh-CN'][key]?.length > 0, `missing zh-CN translation for ${key}`);
  }
  assert.equal(desktopErrorCodeToI18nKey('control_held'), 'deskControlHeld');
  assert.ok(I18N.en.deskControlHeldBy?.includes('{name}'));
  assert.ok(I18N['zh-CN'].deskControlHeldBy?.includes('{name}'));

  const newKeys22 = [
    'deskAccessibilityDenied',
    'deskCaptureStalled',
    'deskCaptureInterrupted',
    'deskStreamTimeout',
    'deskDecoderFailed',
    'deskTargetOffline',
    'deskInputDisabled',
    'deskInputOverloaded',
    'deskTooManyViewers',
    'deskUnsupportedSlot',
    'deskPeerViewDisabled',
    'deskPeerControlDisabled',
    'deskSelfControlBlocked',
    'deskSelfControlTitle',
    'deskSelfControlDesc',
    'deskSelfControlGotIt',
    'deskSelfControlSwitchBtn',
    'deskSelfControlTag',
    'deskSelfControlViewOnlyBadge',
    'stageGridHideSelf',
    'stageGridShowSelf',
    'stageGridSelfHiddenPill',
    'deskStateConnecting',
    'deskStateWaitingFrame',
    'deskStateReconnecting',
    'deskStatePaused',
    'deskSwitchCompat',
    'deskRestartToApplyPerm',
    'deskInputTrackpad',
    'deskInputDirectTouch',
    'deskLockCanvas',
    'deskCaptureShortcuts',
  ];
  const cjkRe = /[\u3000-\u303F\u3400-\u4DBF\u4E00-\u9FFF\uFF01-\uFF5E]/;
  for (const key of newKeys22) {
    assert.ok(I18N.en[key]?.length > 0, `missing EN key ${key}`);
    assert.ok(I18N['zh-CN'][key]?.length > 0, `missing ZH key ${key}`);
    assert.equal(cjkRe.test(I18N.en[key]), false, `EN key ${key} must not contain CJK`);
  }
});

test('Shared testdata/desktop_v2/*.json conformance fixtures pass when present', () => {
  const here = path.dirname(fileURLToPath(import.meta.url));
  const fixtureDir = path.resolve(here, '../../../testdata/desktop_v2');
  if (!fs.existsSync(fixtureDir)) {
    return;
  }

  const framingPath = path.join(fixtureDir, 'framing_vectors.json');
  if (fs.existsSync(framingPath)) {
    const doc = JSON.parse(fs.readFileSync(framingPath, 'utf8'));
    const validCases = doc.validFrames || doc.valid || doc.validVectors || doc.vectors || [];
    for (const vec of validCases) {
      if (vec.expectError || vec.valid === false) continue;
      const hex = vec.hex || vec.packetHex || vec.rawHex;
      if (!hex) continue;
      const pkt = parseDesktopV2Packet(hexToBytes(hex));
      const expH = vec.header || vec.expected?.header || vec.expected || {};
      if (typeof expH.msgType === 'number') assert.equal(pkt.header.msgType, expH.msgType, vec.name);
      if (typeof expH.codec === 'number') assert.equal(pkt.header.codec, expH.codec, vec.name);
      if (typeof expH.flags === 'number') assert.equal(pkt.header.flags, expH.flags, vec.name);
      if (typeof expH.streamEpoch === 'number') {
        assert.equal(pkt.header.streamEpoch, expH.streamEpoch, vec.name);
      }
      if (typeof expH.ptsUs === 'number') assert.equal(pkt.header.ptsUs, expH.ptsUs, vec.name);
      if (typeof expH.seq === 'number') assert.equal(pkt.header.seq, expH.seq, vec.name);
      if (typeof expH.payloadLen === 'number') {
        assert.equal(pkt.header.payloadLen, expH.payloadLen, vec.name);
      }
      if (typeof expH.width === 'number') assert.equal(pkt.header.width, expH.width, vec.name);
      if (typeof expH.height === 'number') assert.equal(pkt.header.height, expH.height, vec.name);
      if (typeof expH.logicalW === 'number') {
        assert.equal(pkt.header.logicalW, expH.logicalW, vec.name);
      }
      if (typeof expH.logicalH === 'number') {
        assert.equal(pkt.header.logicalH, expH.logicalH, vec.name);
      }
      if (typeof expH.logicalX === 'number') {
        assert.equal(pkt.header.logicalX, expH.logicalX, vec.name);
      }
      if (typeof expH.logicalY === 'number') {
        assert.equal(pkt.header.logicalY, expH.logicalY, vec.name);
      }
      if (pkt.header.msgType === DesktopV2MsgType.CodecConfig) {
        const cfg = parseDesktopV2CodecConfig(pkt.payload);
        const expCfg = vec.codecConfig || vec.expected?.codecConfig;
        if (expCfg?.codecStr) assert.equal(cfg.codecStr, expCfg.codecStr, vec.name);
        if (expCfg?.descriptionHex) {
          assert.equal(bytesToHex(cfg.description), expCfg.descriptionHex, vec.name);
        }
        if (Array.isArray(expCfg?.paramSets)) {
          assert.equal(cfg.paramSets.length, expCfg.paramSets.length, vec.name);
          for (let i = 0; i < expCfg.paramSets.length; i++) {
            assert.equal(cfg.paramSets[i].nalType, expCfg.paramSets[i].nalType, vec.name);
            assert.equal(bytesToHex(cfg.paramSets[i].data), expCfg.paramSets[i].dataHex, vec.name);
          }
        }
      }
    }

    const invalidCases = doc.invalidFrames || doc.invalid || doc.invalidVectors || [];
    for (const vec of invalidCases) {
      const hex = vec.hex || vec.packetHex || vec.rawHex;
      if (hex === undefined) continue;
      assert.throws(() => {
        const pkt = parseDesktopV2Packet(hexToBytes(hex));
        if (pkt.header.msgType === DesktopV2MsgType.CodecConfig) {
          parseDesktopV2CodecConfig(pkt.payload);
        }
      }, DesktopV2ProtocolError, `expected rejection for ${vec.name || hex}`);
    }
  }

  const controlPath = path.join(fixtureDir, 'control_vectors.json');
  if (fs.existsSync(controlPath)) {
    const doc = JSON.parse(fs.readFileSync(controlPath, 'utf8'));
    const errorCodes = doc.errorCodes || doc.errors || [];
    for (const item of errorCodes) {
      const code = typeof item === 'string' ? item : item.code;
      if (!code) continue;
      const mapped = desktopErrorCodeToI18nKey(code);
      assert.ok(mapped, `control fixture error code ${code} unmapped`);
      if (typeof item === 'object' && item.i18nKey) {
        assert.equal(mapped, item.i18nKey, `i18n key mismatch for ${code}`);
      }
    }
  }

  const fsmPath = path.join(fixtureDir, 'state_machine_vectors.json');
  if (fs.existsSync(fsmPath)) {
    const doc = JSON.parse(fs.readFileSync(fsmPath, 'utf8'));
    if (doc.constants) {
      assert.equal(doc.constants.wsConnectTimeoutMs, WS_CONNECT_TIMEOUT_MS);
      assert.equal(doc.constants.firstFrameWatchdogMs, FIRST_FRAME_WATCHDOG_MS);
      assert.equal(doc.constants.pingIntervalMs, PING_INTERVAL_MS);
      assert.equal(doc.constants.pongTimeoutMs, PONG_TIMEOUT_MS);
      assert.deepEqual(doc.constants.reconnectBackoffMs, [...RECONNECT_BACKOFF_MS]);
      assert.equal(doc.constants.backoffResetStreamingMs, STREAMING_RESET_BACKOFF_MS);
      assert.equal(doc.constants.framePollTimeoutMs, FRAME_POLL_TIMEOUT_MS);
      assert.equal(doc.constants.framePollMaxConsecutiveErrors, FRAME_POLL_MAX_CONSEC_ERRORS);
    }
    for (const tc of doc.localTargetCases || []) {
      const targets = tc.targetLocalFlag
        ? [{ id: tc.target, local: true }]
        : undefined;
      assert.equal(
        isLocalDesktopTarget(tc.target, { selfHostId: tc.selfHostId, targets }),
        tc.expectedLocal,
        tc.name
      );
    }
  }
});

test('isSelfControlDesktopTarget selectively blocks local physical screens and allows remote/virtual/mobile', () => {
  assert.equal(isVirtualDesktopTarget('virtual:1'), true);
  assert.equal(isVirtualDesktopTarget('local:virtual:2'), true);
  assert.equal(isVirtualDesktopTarget('host:mac-pro:virtual:1'), true);
  assert.equal(isVirtualDesktopTarget('local'), false);

  assert.equal(isLoopbackHostname('localhost'), true);
  assert.equal(isLoopbackHostname('127.0.0.1'), true);
  assert.equal(isLoopbackHostname('[::1]'), true);
  assert.equal(isLoopbackHostname('192.168.1.50'), false);

  assert.equal(
    isSelfControlDesktopTarget('local', {
      selfHostId: 'mac-pro',
      clientSameHost: true,
    }),
    true
  );
  assert.equal(
    isSelfControlDesktopTarget('host:mac-pro', {
      selfHostId: 'mac-pro',
      clientSameHost: true,
    }),
    true
  );
  assert.equal(
    isSelfControlDesktopTarget('virtual:1', {
      selfHostId: 'mac-pro',
      clientSameHost: true,
    }),
    false
  );
  assert.equal(
    isSelfControlDesktopTarget('host:mac-pro:virtual:1', {
      selfHostId: 'mac-pro',
      clientSameHost: true,
    }),
    false
  );
  assert.equal(
    isSelfControlDesktopTarget('local', {
      selfHostId: 'mac-pro',
      clientSameHost: true,
      targets: [{ id: 'local', local: true, virtual: true }],
    }),
    false
  );
  assert.equal(
    isSelfControlDesktopTarget('host:mac-mini', {
      selfHostId: 'mac-pro',
      clientSameHost: true,
    }),
    false
  );
  assert.equal(
    isSelfControlDesktopTarget('node:macbook', {
      selfHostId: 'mac-mini',
      clientSameHost: false,
      targets: [{ id: 'node:macbook', local: false, selfControl: true }],
    }),
    true
  );
  assert.equal(
    isSelfControlDesktopTarget('local', {
      selfHostId: 'mac-pro',
      hostname: 'localhost',
      userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Mobile/15E148',
    }),
    false
  );
  assert.equal(
    isSelfControlDesktopTarget('local', {
      selfHostId: 'mac-pro',
      hostname: '127.0.0.1',
      userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)',
    }),
    true
  );
  assert.equal(
    isSelfControlDesktopTarget('local', {
      selfHostId: 'mac-pro',
      clientSameHost: false,
      hostname: '127.0.0.1',
      userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)',
    }),
    false
  );
  assert.equal(
    isSelfControlDesktopTarget('', {
      selfHostId: 'predator',
      hostname: '127.0.0.1',
      userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)',
      targets: [{ id: 'local', canonicalId: 'host:predator', local: true, selfControl: false }],
    }),
    false
  );
});
