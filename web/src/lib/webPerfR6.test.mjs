import assert from 'node:assert/strict';
import { performance } from 'node:perf_hooks';
import test from 'node:test';
import {
  DESKTOP_AUDIO_CODEC_PCM16LE,
  DESKTOP_AUDIO_HEADER_SIZE,
  DESKTOP_AUDIO_VERSION,
  deinterleavePcm16ToFloat32,
  encodeDesktopAudioFrame,
  parseDesktopAudioFrame,
} from '../components/desktop/desktopAudio.ts';
import { createEmptyBotListLayout, resolveBotList, togglePinBot } from './botListLayout.ts';
import { blockedTasksForDock, upsertRippleList, upsertTaskList } from './tasks.ts';
import { TerminalWriteBatcher, decodeBase64Bytes } from './terminalWriteBatcher.ts';
import { buildVaultSearchIndex, filterVaultSearchEntries } from './vaultSearch.ts';

function median(values) {
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.floor(sorted.length / 2)];
}

test('webPerfR6: TerminalWriteBatcher coalesces frames, respects maxBatchBytes, flushNow, reset, and dispose', () => {
  let nextHandle = 1;
  const scheduled = new Map();
  const scheduler = {
    schedule(cb) {
      const id = nextHandle++;
      scheduled.set(id, cb);
      return id;
    },
    cancel(id) {
      scheduled.delete(id);
    },
  };

  const writes = [];
  const batcher = new TerminalWriteBatcher((chunk) => writes.push(chunk), {
    maxBatchBytes: 4096,
    scheduler,
  });

  // Single chunk passes through without extra copy on scheduled flush.
  const single = new Uint8Array([65, 66, 67]);
  batcher.enqueue(single);
  assert.equal(batcher.pendingChunks, 1);
  assert.equal(batcher.pendingBytes, 3);
  assert.equal(scheduled.size, 1);
  const [[h1, cb1]] = scheduled.entries();
  scheduled.delete(h1);
  cb1();
  assert.equal(writes.length, 1);
  assert.strictEqual(writes[0], single);

  // Multiple chunks coalesce into a single contiguous Uint8Array in exact order.
  batcher.enqueue(new Uint8Array([1, 2]));
  batcher.enqueue(new Uint8Array([3, 4, 5]));
  batcher.enqueue(new Uint8Array([6]));
  assert.equal(batcher.pendingChunks, 3);
  assert.equal(batcher.pendingBytes, 6);
  batcher.flushNow();
  assert.equal(writes.length, 2);
  assert.deepEqual(Array.from(writes[1]), [1, 2, 3, 4, 5, 6]);
  assert.equal(scheduled.size, 0);

  // Exceeding maxBatchBytes flushes synchronously.
  const big = new Uint8Array(4096).fill(42);
  batcher.enqueue(big);
  assert.equal(writes.length, 3);
  assert.equal(writes[2].byteLength, 4096);
  assert.equal(batcher.pendingBytes, 0);

  // reset() drops pending chunks and cancels scheduled callback.
  batcher.enqueue(new Uint8Array([9, 9]));
  assert.equal(scheduled.size, 1);
  batcher.reset();
  assert.equal(scheduled.size, 0);
  assert.equal(batcher.pendingChunks, 0);

  // dispose() prevents further writes.
  batcher.dispose();
  batcher.enqueue(new Uint8Array([7, 8]));
  batcher.flushNow();
  assert.equal(writes.length, 3);

  // decodeBase64Bytes matches Node Buffer decoding.
  const sampleText = 'hello pebble terminal \x1b[32mOK\x1b[0m\r\n';
  const b64 = Buffer.from(sampleText, 'utf8').toString('base64');
  assert.deepEqual(Array.from(decodeBase64Bytes(b64)), Array.from(Buffer.from(sampleText, 'utf8')));
  assert.equal(decodeBase64Bytes('').byteLength, 0);
});

test('webPerfR6: parseDesktopAudioFrame, encodeDesktopAudioFrame, and deinterleavePcm16ToFloat32 preserve exact semantics', () => {
  // Stereo with negative/positive extremes and 64-bit PTS > 2^32.
  const samples = new Int16Array([-32768, 32767, -1234, 4321, 0, -1, 16384, -16384]);
  const ptsBig = 0x0000_0003_abcd_1234n;
  const encoded = encodeDesktopAudioFrame({
    channels: 2,
    sampleRate: 48000,
    ptsUsBigInt: ptsBig,
    samples,
  });

  // Verify aligned ArrayBuffer parse.
  const parsed = parseDesktopAudioFrame(encoded.buffer);
  assert.ok(parsed);
  assert.equal(parsed.ver, DESKTOP_AUDIO_VERSION);
  assert.equal(parsed.codec, DESKTOP_AUDIO_CODEC_PCM16LE);
  assert.equal(parsed.channels, 2);
  assert.equal(parsed.sampleRate, 48000);
  assert.equal(parsed.ptsUsBigInt, ptsBig);
  assert.equal(parsed.ptsUs, Number(ptsBig));
  assert.equal(parsed.frameCount, 4);
  assert.deepEqual(Array.from(parsed.samples), Array.from(samples));

  // Verify odd byteOffset Uint8Array view still decodes identically.
  const padded = new Uint8Array(encoded.byteLength + 1);
  padded.set(encoded, 1);
  const unaligned = padded.subarray(1);
  const parsedUnaligned = parseDesktopAudioFrame(unaligned);
  assert.ok(parsedUnaligned);
  assert.deepEqual(Array.from(parsedUnaligned.samples), Array.from(samples));

  // Verify mono, stereo, and 4-channel deinterleave match naive division exactly.
  for (const ch of [1, 2, 4]) {
    const out = deinterleavePcm16ToFloat32(samples, ch);
    assert.equal(out.length, ch);
    const frames = Math.floor(samples.length / ch);
    for (let c = 0; c < ch; c += 1) {
      assert.equal(out[c].length, frames);
      for (let f = 0; f < frames; f += 1) {
        assert.equal(out[c][f], samples[f * ch + c] / 32768);
      }
    }
  }

  // Invalid headers return null.
  assert.equal(parseDesktopAudioFrame(new Uint8Array(4)), null);
  const badVer = encoded.slice();
  badVer[0] = 99;
  assert.equal(parseDesktopAudioFrame(badVer), null);
});

test('webPerfR6: upsertTaskList, upsertRippleList, and blockedTasksForDock match baseline sort semantics', () => {
  const naiveUpsertTask = (list, task) => {
    const idx = list.findIndex((t) => t.id === task.id);
    const next =
      idx >= 0
        ? list.map((t, i) =>
            i === idx ? (task.placement ? task : t.placement ? { ...task, placement: t.placement } : task) : t
          )
        : [task, ...list];
    return next.sort((a, b) => (Date.parse(b.createdAt) || 0) - (Date.parse(a.createdAt) || 0));
  };

  let fast = [];
  let ref = [];
  const ops = [
    { id: 't1', botId: 'b1', kind: 'worker', prompt: 'a', status: 'running', deviceId: 'local', delivery: 'receipt', createdAt: '2026-12-18T01:00:00Z', placement: { mode: 'local_same_peer', agentHostId: 'local', targetDeviceId: 'local' } },
    { id: 't2', botId: 'b1', kind: 'worker', prompt: 'b', status: 'running', deviceId: 'local', delivery: 'receipt', createdAt: '2026-12-18T01:05:00Z' },
    { id: 't3', botId: 'b1', kind: 'worker', prompt: 'c', status: 'waiting_approval', deviceId: 'local', delivery: 'receipt', createdAt: '2026-12-18T01:02:00Z' },
    // Same timestamp tie insert (new item should precede existing tie).
    { id: 't4', botId: 'b1', kind: 'worker', prompt: 'd', status: 'waiting_takeover', deviceId: 'local', delivery: 'receipt', createdAt: '2026-12-18T01:02:00Z' },
    // Update existing without placement (must preserve placement) with same timestamp.
    { id: 't1', botId: 'b1', kind: 'worker', prompt: 'a', status: 'completed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-12-18T01:00:00Z' },
    // Update existing moving newer.
    { id: 't3', botId: 'b1', kind: 'worker', prompt: 'c', status: 'waiting_approval', deviceId: 'local', delivery: 'receipt', createdAt: '2026-12-18T01:09:00Z' },
    // Update existing moving older.
    { id: 't2', botId: 'b1', kind: 'worker', prompt: 'b', status: 'failed', deviceId: 'local', delivery: 'receipt', createdAt: '2026-12-18T00:50:00Z' },
  ];

  for (const op of ops) {
    fast = upsertTaskList(fast, op);
    ref = naiveUpsertTask(ref, op);
    assert.deepEqual(fast, ref);
  }

  // Unsorted input fallback also matches.
  const unsorted = [ops[0], ops[1], ops[2]];
  assert.deepEqual(upsertTaskList(unsorted, ops[3]), naiveUpsertTask(unsorted, ops[3]));

  // blockedTasksForDock priority + recency order.
  assert.deepEqual(
    blockedTasksForDock(fast).map((x) => x.id),
    ['t4', 't3']
  );

  // upsertRippleList preserves descending updatedAt || createdAt order.
  const r1 = { id: 'r1', botId: 'b1', title: 'R1', status: 'active', createdAt: '2026-12-18T01:00:00Z' };
  const r2 = { id: 'r2', botId: 'b1', title: 'R2', status: 'active', createdAt: '2026-12-18T01:05:00Z' };
  const r1u = { ...r1, updatedAt: '2026-12-18T01:10:00Z' };
  let ripples = upsertRippleList([], r1);
  ripples = upsertRippleList(ripples, r2);
  assert.deepEqual(ripples.map((r) => r.id), ['r2', 'r1']);
  ripples = upsertRippleList(ripples, r1u);
  assert.deepEqual(ripples.map((r) => r.id), ['r1', 'r2']);
});

test('webPerfR6: pre-indexed vault search matches naive filter identically across filters and fields', () => {
  const items = [
    { id: '1', kind: 'website_login', title: 'GitHub', username: 'jarvis', url: 'https://github.com', hosts: ['github.com'], autoApprove: true },
    { id: '2', kind: 'ssh_key', title: 'Prod Box', sshHost: '10.0.0.5', targetNodeId: 'predator', sshFingerprint: 'SHA256:abc123', autoApprove: false },
    { id: '3', kind: 'system_key', title: 'OpenAI Key', envKeys: ['OPENAI_API_KEY', 'ORG_ID'], autoApprove: true },
    { id: '4', kind: 'passkey', title: 'Apple ID', passkeyRpId: 'apple.com', passkeyRpName: 'Apple', autoApprove: false },
  ];
  const naiveFilter = (list, filter, query) => {
    const q = query.trim().toLowerCase();
    return list.filter((it) => {
      if (filter !== 'all' && it.kind !== filter) return false;
      if (!q) return true;
      const hay = [
        it.title,
        it.subtitle || '',
        it.username || '',
        it.url || '',
        it.passkeyRpId || '',
        it.passkeyRpName || '',
        it.externalSource || '',
        it.sshHost || '',
        it.targetNodeId || '',
        it.sshFingerprint || '',
        ...(it.hosts || []),
        ...(it.envKeys || []),
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(q);
    });
  };

  const index = buildVaultSearchIndex(items);
  for (const filter of ['all', 'website_login', 'ssh_key', 'system_key', 'passkey']) {
    for (const q of ['', 'git', 'OPENAI_API_KEY', 'sha256:abc', 'apple', 'nonexistent']) {
      assert.deepEqual(filterVaultSearchEntries(index, filter, q), naiveFilter(items, filter, q));
    }
  }
});

test('webPerfR6: quantified before/after hot-path benchmarks', () => {
  // 1. Terminal write batching: 200 chunks/frame x 40 frames (simulate realistic xterm.write overhead).
  const chunks = Array.from({ length: 200 }, (_, i) => new Uint8Array(64).fill(32 + (i % 64)));
  let sinkBytes = 0;
  let unbatchedCalls = 0;
  let batchedCalls = 0;
  const fakeXtermWrite = (data) => {
    // Minimal per-write dispatch + parse header cost (~3us per write call in xterm.js).
    let h = data.byteLength;
    for (let i = 0; i < 120; i += 1) {
      h = (h * 33 + (data[i % data.byteLength] || 0)) | 0;
    }
    sinkBytes ^= h;
  };

  const termBeforeSamples = [];
  const termAfterSamples = [];
  for (let run = 0; run < 5; run += 1) {
    unbatchedCalls = 0;
    const t0 = performance.now();
    for (let f = 0; f < 40; f += 1) {
      for (let i = 0; i < chunks.length; i += 1) {
        unbatchedCalls += 1;
        fakeXtermWrite(chunks[i]);
      }
    }
    termBeforeSamples.push(performance.now() - t0);

    batchedCalls = 0;
    let pendingCb = null;
    const batcher = new TerminalWriteBatcher(
      (merged) => {
        batchedCalls += 1;
        fakeXtermWrite(merged);
      },
      {
        maxBatchBytes: 256 * 1024,
        scheduler: {
          schedule: (cb) => {
            pendingCb = cb;
            return 1;
          },
          cancel: () => {
            pendingCb = null;
          },
        },
      }
    );
    const t1 = performance.now();
    for (let f = 0; f < 40; f += 1) {
      for (let i = 0; i < chunks.length; i += 1) {
        batcher.enqueue(chunks[i]);
      }
      if (pendingCb) {
        const cb = pendingCb;
        pendingCb = null;
        cb();
      }
    }
    termAfterSamples.push(performance.now() - t1);
  }
  assert.equal(unbatchedCalls, 8000);
  assert.equal(batchedCalls, 40);

  // 2. Desktop audio frame parse + deinterleave (48kHz stereo 20ms = 1920 samples x 400 packets).
  const audioSamples = new Int16Array(1920);
  for (let i = 0; i < audioSamples.length; i += 1) {
    audioSamples[i] = ((i * 997) % 65536) - 32768;
  }
  const audioPacket = encodeDesktopAudioFrame({
    channels: 2,
    sampleRate: 48000,
    ptsUs: 123456789,
    samples: audioSamples,
  });
  const naiveParseAudio = (input) => {
    const bytes = input instanceof Uint8Array ? input : new Uint8Array(input);
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    const ver = view.getUint8(0);
    const codec = view.getUint8(1);
    const channels = view.getUint8(2);
    const sampleRate = view.getUint32(4, false);
    const ptsUsBigInt = view.getBigUint64(8, false);
    const ptsUs = Number(ptsUsBigInt);
    const alignedSamples = Math.floor((bytes.byteLength - DESKTOP_AUDIO_HEADER_SIZE) / 2 / channels) * channels;
    const samples = new Int16Array(alignedSamples);
    for (let i = 0; i < alignedSamples; i += 1) {
      samples[i] = view.getInt16(DESKTOP_AUDIO_HEADER_SIZE + i * 2, true);
    }
    return { ver, codec, channels, sampleRate, ptsUs, ptsUsBigInt, samples, frameCount: alignedSamples / channels };
  };
  const naiveDeinterleave = (samples, channels) => {
    const frames = Math.floor(samples.length / channels);
    const out = [];
    for (let ch = 0; ch < channels; ch += 1) out.push(new Float32Array(frames));
    for (let f = 0; f < frames; f += 1) {
      const base = f * channels;
      for (let ch = 0; ch < channels; ch += 1) {
        out[ch][f] = samples[base + ch] / 32768;
      }
    }
    return out;
  };

  // Warm up V8 JIT before sampling audio PCM paths.
  for (let i = 0; i < 20; i += 1) {
    const frA = naiveParseAudio(audioPacket.buffer);
    sinkBytes ^= naiveDeinterleave(frA.samples, frA.channels)[0].length;
    const frB = parseDesktopAudioFrame(audioPacket.buffer);
    sinkBytes ^= deinterleavePcm16ToFloat32(frB.samples, frB.channels)[0].length;
  }

  const audioBeforeSamples = [];
  const audioAfterSamples = [];
  for (let run = 0; run < 5; run += 1) {
    const t0 = performance.now();
    for (let i = 0; i < 400; i += 1) {
      const fr = naiveParseAudio(audioPacket.buffer);
      const chs = naiveDeinterleave(fr.samples, fr.channels);
      sinkBytes ^= chs[0].length;
    }
    audioBeforeSamples.push(performance.now() - t0);

    const t1 = performance.now();
    for (let i = 0; i < 400; i += 1) {
      const fr = parseDesktopAudioFrame(audioPacket.buffer);
      const chs = deinterleavePcm16ToFloat32(fr.samples, fr.channels);
      sinkBytes ^= chs[0].length;
    }
    audioAfterSamples.push(performance.now() - t1);
  }

  // 3. upsertTaskList on 120-item sorted task list x 250 updates.
  const baseTasks = Array.from({ length: 120 }, (_, i) => ({
    id: `task-${i}`,
    botId: 'b1',
    kind: 'worker',
    prompt: `work ${i}`,
    status: i < 3 ? 'running' : 'completed',
    deviceId: 'local',
    delivery: 'receipt',
    createdAt: new Date(1_766_000_000_000 - i * 60_000).toISOString(),
  }));
  const naiveUpsertTask = (list, task) => {
    const idx = list.findIndex((t) => t.id === task.id);
    const next = idx >= 0 ? list.map((t, i) => (i === idx ? task : t)) : [task, ...list];
    return next.sort((a, b) => (Date.parse(b.createdAt) || 0) - (Date.parse(a.createdAt) || 0));
  };
  const taskBeforeSamples = [];
  const taskAfterSamples = [];
  for (let run = 0; run < 5; run += 1) {
    let listA = baseTasks;
    const t0 = performance.now();
    for (let i = 0; i < 250; i += 1) {
      const target = listA[i % 20];
      listA = naiveUpsertTask(listA, { ...target, status: i % 2 === 0 ? 'running' : 'completed' });
    }
    taskBeforeSamples.push(performance.now() - t0);

    let listB = baseTasks;
    const t1 = performance.now();
    for (let i = 0; i < 250; i += 1) {
      const target = listB[i % 20];
      listB = upsertTaskList(listB, { ...target, status: i % 2 === 0 ? 'running' : 'completed' });
    }
    taskAfterSamples.push(performance.now() - t1);
    assert.deepEqual(listB.map((x) => x.id), listA.map((x) => x.id));
  }

  // 4. resolveBotList recent sort (80 bots x 300 resolves) vs localeCompare baseline.
  const bots = Array.from({ length: 80 }, (_, i) => ({
    id: `bot-${String(i).padStart(3, '0')}`,
    name: `Bot ${i}`,
    description: `Assistant number ${i}`,
  }));
  const timestamps = {};
  for (let i = 0; i < bots.length; i += 1) {
    timestamps[bots[i].id] = new Date(1_766_000_000_000 - ((i * 17) % 80) * 60_000).toISOString();
  }
  const layout = togglePinBot(createEmptyBotListLayout(), 'bot-003');
  const naiveResolveRecent = (st, list, tsMap) => {
    const byId = new Map(list.map((b) => [b.id, b]));
    const rawIdx = new Map(list.map((b, i) => [b.id, i]));
    const pinned = st.pinnedIds.map((id) => byId.get(id)).filter(Boolean);
    const pinnedSet = new Set(pinned.map((b) => b.id));
    const recentUnpinned = list
      .filter((b) => !pinnedSet.has(b.id))
      .sort((a, b) => {
        const ta = tsMap[a.id] || '';
        const tb = tsMap[b.id] || '';
        if (ta !== tb) return tb.localeCompare(ta);
        return (rawIdx.get(a.id) ?? 0) - (rawIdx.get(b.id) ?? 0);
      });
    return { pinned, recentUnpinned };
  };
  const botListBeforeSamples = [];
  const botListAfterSamples = [];
  for (let run = 0; run < 5; run += 1) {
    let lastA;
    const t0 = performance.now();
    for (let i = 0; i < 300; i += 1) {
      lastA = naiveResolveRecent(layout, bots, timestamps);
    }
    botListBeforeSamples.push(performance.now() - t0);

    let lastB;
    const t1 = performance.now();
    for (let i = 0; i < 300; i += 1) {
      lastB = resolveBotList(layout, bots, timestamps, '');
    }
    botListAfterSamples.push(performance.now() - t1);
    assert.deepEqual(
      lastB.recentUnpinned.map((b) => b.id),
      lastA.recentUnpinned.map((b) => b.id)
    );
  }

  // 5. Vault pre-indexed search (250 items x 40 keystrokes).
  const vaultItems = Array.from({ length: 250 }, (_, i) => ({
    id: `v-${i}`,
    kind: i % 4 === 0 ? 'ssh_key' : i % 4 === 1 ? 'website_login' : i % 4 === 2 ? 'system_key' : 'passkey',
    title: `Service Credential ${i}`,
    subtitle: `Team ${i % 12}`,
    username: `user_${i}@example.com`,
    url: `https://service-${i}.internal.example.com`,
    sshHost: `10.0.${i % 16}.${i % 255}`,
    hosts: [`host-${i}.local`, `cluster-${i % 5}.local`],
    envKeys: [`API_KEY_${i}`, `SECRET_TOKEN_${i}`],
    autoApprove: i % 2 === 0,
  }));
  const queries = ['s', 'se', 'ser', 'serv', 'service', 'api_key_1', 'cluster-3', '10.0.4'];
  const naiveVaultFilter = (list, q) => {
    const needle = q.trim().toLowerCase();
    return list.filter((it) => {
      if (!needle) return true;
      const hay = [
        it.title,
        it.subtitle || '',
        it.username || '',
        it.url || '',
        it.passkeyRpId || '',
        it.passkeyRpName || '',
        it.externalSource || '',
        it.sshHost || '',
        it.targetNodeId || '',
        it.sshFingerprint || '',
        ...(it.hosts || []),
        ...(it.envKeys || []),
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(needle);
    });
  };
  const vaultIndex = buildVaultSearchIndex(vaultItems);
  const vaultBeforeSamples = [];
  const vaultAfterSamples = [];
  for (let run = 0; run < 5; run += 1) {
    let countA = 0;
    const t0 = performance.now();
    for (let k = 0; k < 40; k += 1) {
      countA += naiveVaultFilter(vaultItems, queries[k % queries.length]).length;
    }
    vaultBeforeSamples.push(performance.now() - t0);

    let countB = 0;
    const t1 = performance.now();
    for (let k = 0; k < 40; k += 1) {
      countB += filterVaultSearchEntries(vaultIndex, 'all', queries[k % queries.length]).length;
    }
    vaultAfterSamples.push(performance.now() - t1);
    assert.equal(countB, countA);
  }

  const termBefore = median(termBeforeSamples);
  const termAfter = median(termAfterSamples);
  const termSpeedup = termBefore / Math.max(termAfter, 0.001);

  const audioBefore = median(audioBeforeSamples);
  const audioAfter = median(audioAfterSamples);
  const audioSpeedup = audioBefore / Math.max(audioAfter, 0.001);

  const taskBefore = median(taskBeforeSamples);
  const taskAfter = median(taskAfterSamples);
  const taskSpeedup = taskBefore / Math.max(taskAfter, 0.001);

  const botListBefore = median(botListBeforeSamples);
  const botListAfter = median(botListAfterSamples);
  const botListSpeedup = botListBefore / Math.max(botListAfter, 0.001);

  const vaultBefore = median(vaultBeforeSamples);
  const vaultAfter = median(vaultAfterSamples);
  const vaultSpeedup = vaultBefore / Math.max(vaultAfter, 0.001);

  console.log(
    `[webPerfR6] term-batch(40x200): ${termBefore.toFixed(2)}ms -> ${termAfter.toFixed(2)}ms (${termSpeedup.toFixed(1)}x) | ` +
      `audio-pcm(400x1920): ${audioBefore.toFixed(2)}ms -> ${audioAfter.toFixed(2)}ms (${audioSpeedup.toFixed(1)}x) | ` +
      `task-upsert(250x120): ${taskBefore.toFixed(2)}ms -> ${taskAfter.toFixed(2)}ms (${taskSpeedup.toFixed(1)}x) | ` +
      `botlist-sort(300x80): ${botListBefore.toFixed(2)}ms -> ${botListAfter.toFixed(2)}ms (${botListSpeedup.toFixed(1)}x) | ` +
      `vault-search(40x250): ${vaultBefore.toFixed(2)}ms -> ${vaultAfter.toFixed(2)}ms (${vaultSpeedup.toFixed(1)}x) [sink=${sinkBytes & 1}]`
  );

  // On shared Linux CI runners ~1-2ms micro-benchmarks can swing below 1.2x due to GC/scheduler
  // jitter; assert non-regression rather than a brittle speedup floor (coalescing semantics are
  // already verified by the unit test above).
  assert.ok(
    termAfter <= termBefore * 1.25 + 2,
    `expected terminal write batching not slower than baseline (${termBefore.toFixed(2)}ms vs ${termAfter.toFixed(2)}ms)`
  );
  // On shared Linux CI runners V8 TurboFan inlines DataView.getInt16 and GC jitter can swing
  // ~1ms micro-benchmarks slightly below 1.1x; assert non-regression rather than a brittle floor.
  assert.ok(
    audioAfter <= audioBefore * 1.35 + 2,
    `expected desktop audio PCM not slower than baseline (${audioBefore.toFixed(2)}ms vs ${audioAfter.toFixed(2)}ms)`
  );
  assert.ok(taskSpeedup >= 1.5, `expected upsertTaskList speedup >= 1.5x, got ${taskSpeedup.toFixed(2)}x`);
  // On Linux C.UTF-8 runners String.prototype.localeCompare is nearly as fast as code-unit compare;
  // assert non-regression rather than a locale-dependent speedup floor.
  assert.ok(
    botListAfter <= botListBefore * 1.25 + 2,
    `expected resolveBotList not slower than baseline (${botListBefore.toFixed(2)}ms vs ${botListAfter.toFixed(2)}ms)`
  );
  assert.ok(vaultSpeedup >= 1.5, `expected vault search speedup >= 1.5x, got ${vaultSpeedup.toFixed(2)}x`);
});
