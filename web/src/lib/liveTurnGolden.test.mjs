import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { applyTurnChunkEvent, mergeChunkByOffset } from './liveTurn.ts';
import {
  advanceBootstrapCursorState,
  reconcileBotStatusesAgainstMessages,
  shouldDropStaleReplayEvent,
} from './hubSync.ts';

const golden = JSON.parse(
  readFileSync(new URL('../../../testdata/live_turn/golden_traces.json', import.meta.url), 'utf8'),
);

test('golden traces: cursor reconnect drops stale replay frames and handles epoch switch', () => {
  assert.equal(golden.schemaVersion, 1);
  for (const tc of golden.cursorReconnectCases) {
    let cursor = { epoch: tc.bootstrapCursor.split(':')[0], seq: tc.bootstrapSeq, bootstrapSeq: tc.bootstrapSeq };
    for (const ev of tc.events) {
      const [evEpoch, evSeqStr] = ev.id.split(':');
      const evSeq = Number(evSeqStr);
      const isNewEpoch = evEpoch !== cursor.epoch;
      if (isNewEpoch) {
        assert.equal(ev.wantAction, 'deliver_and_resync', `${tc.name}: ${ev.id}`);
        cursor = { epoch: evEpoch, seq: evSeq, bootstrapSeq: 0 };
        continue;
      }
      const drop = shouldDropStaleReplayEvent(cursor.epoch, cursor.bootstrapSeq, ev.id, evSeq);
      if (ev.wantAction === 'drop_stale') {
        assert.equal(drop, true, `${tc.name}: expected drop_stale for ${ev.id}`);
      } else {
        assert.equal(drop, false, `${tc.name}: expected deliver for ${ev.id}`);
        cursor = { ...cursor, seq: Math.max(cursor.seq, evSeq) };
      }
    }
    assert.equal(cursor.epoch, tc.wantFinalEpoch);
    assert.equal(cursor.seq, tc.wantFinalSeq);
    // Keep import exercised for bootstrap cursor advancement sanity.
    const advanced = advanceBootstrapCursorState({ bootstrapFloorEpoch: 'ep1', bootstrapFloorSeq: 50 }, { eventCursor: tc.bootstrapCursor, eventSeq: tc.bootstrapSeq });
    assert.equal(advanced.bootstrapFloorSeq, tc.bootstrapSeq);
  }
});

test('golden traces: UTF-16 chunk offset merge with CJK and emoji surrogates', () => {
  for (const tc of golden.utf16ChunkMergeCases) {
    if (tc.incoming !== undefined) {
      const res = mergeChunkByOffset(tc.existing, tc.existingOffset, tc.incoming, tc.incomingOffset);
      assert.equal(res.text, tc.wantText, tc.name);
      assert.equal(res.offset, tc.wantOffset, tc.name);
      continue;
    }
    let map = {};
    for (const ch of tc.chunks) {
      map = applyTurnChunkEvent(map, tc.botId, {
        turnId: tc.turnId,
        sessionId: tc.sessionId,
        turn: tc.turn,
        chunk: ch.chunk,
        segmentSeq: ch.segmentSeq,
        interimKind: ch.interimKind,
        interimText: ch.interimText,
        textOffset: ch.textOffset,
        interimOffset: ch.interimOffset,
      });
    }
    const lt = map[tc.botId];
    assert.ok(lt, `${tc.name}: expected liveTurn entry`);
    assert.equal(lt.text, tc.wantText, `${tc.name}: text mismatch`);
    assert.equal(lt.text.length, tc.wantTextUtf16Len, `${tc.name}: utf16 length mismatch`);
    assert.equal(lt.interimText, tc.wantInterimText, `${tc.name}: interimText mismatch`);
    assert.equal(lt.interimText.length, tc.wantInterimUtf16Len, `${tc.name}: interim utf16 length mismatch`);
  }
});

test('golden traces: stale remote bot_status does not resurrect settled turn', () => {
  for (const tc of golden.staleStatusAntiResurrectionCases) {
    const staleBot = {
      id: tc.botId,
      name: tc.botId,
      busy: tc.incomingStaleStatus.busy,
      liveTurn: {
        turnId: tc.incomingStaleStatus.turnId,
        sessionId: 'ses_1',
        turn: 1,
      },
    };
    const settledMsg = {
      id: tc.settledAssistantMsgId,
      botId: tc.botId,
      role: 'assistant',
      sessionId: 'ses_1',
      turn: 1,
      text: tc.settledAssistantText,
      isTerminal: true,
    };
    const reconciled = reconcileBotStatusesAgainstMessages([staleBot], { [tc.botId]: [settledMsg] });
    assert.equal(reconciled[0].busy, tc.wantBusy, tc.name);
    if (tc.wantLiveTurnCleared) {
      assert.equal(reconciled[0].liveTurn, undefined, tc.name);
    }
  }
});
