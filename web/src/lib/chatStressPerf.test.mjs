import assert from 'node:assert/strict';
import test from 'node:test';
import { performance } from 'node:perf_hooks';

import {
  applyToolUseEvent,
  applyTurnChunkBatch,
  buildLinearTimeline,
  clearLiveTurn,
  visibleLiveTimelineItems,
} from './liveTurn.ts';
import { renderMarkdownHtml, renderStreamingMarkdownParts } from './markdown.ts';
import { advanceDripText } from './streamDrip.ts';
import { aggregateToolChips } from './toolSummary.ts';
import { findLiveTurnInsertIndex, orderMessagesForDisplay } from './chatTimeline.ts';
import {
  MAIN_MIN_VIRTUALIZE_COUNT,
  buildPrefixOffsets,
  computeVirtualWindow,
  estimateVirtualItemHeightRaw,
} from './chatVirtualWindow.ts';

function buildRichMarkdownPayload() {
  const sections = [
    '# Web Chat Multi-Turn Streaming Performance Audit 🚀',
    '',
    'This benchmark exercises an **8KB multi-block Markdown reply** containing CJK (中文排版与断行测试), inline math $E = mc^2$ and $\\alpha + \\beta \\leq \\gamma$, GFM tables, nested lists, and three fenced code blocks.',
    '',
    '## 1. Key Findings & Latency Matrix',
    '',
    '| Metric | Baseline | Target | Status | Notes |',
    '|---|---:|---:|:---:|---|',
    '| Effective FPS | 58.2 | >= 24 | Pass | Smooth 60fps drip reveal |',
    '| P95 Frame Time | 18.4ms | <= 50ms | Pass | Main thread headroom |',
    '| Input Latency | 14.2ms | <= 120ms | Pass | Concurrent typing |',
    '| Handoff Snap | 8px | <= 48px | Pass | Zero reverse snap |',
    '| Anchor Drift | 0px | <= 3px | Pass | Scrolled-up lock |',
    '',
    '## 2. Streaming Pipeline Architecture',
    '',
    '- Step 1: `useHubEvents` buffers rapid `turn_chunk` events within a 16ms frame window.',
    '  - Coalesces same-`(turnId, segmentSeq, interimKind)` deltas in `applyTurnChunkBatch`.',
    '  - Avoids cloning `LiveTurnState` repeatedly when bursts arrive.',
    '- Step 2: `LiveTurnCard` builds the linear timeline and renders prose blocks via `useStreamDrip`.',
    '  - Completed segments stay memoized with `renderMarkdownHtml`.',
    '  - Active trailing segment uses incremental `renderStreamingMarkdownParts`.',
    '- Step 3: 验证中英文混排、表情符号 ✨🔥🛠️ 与行内公式 $\\sum_{i=1}^{n} x_i / n$ 的稳定性。',
    '',
    '```ts',
    'export function coalesceChunkBatch(items: TurnChunkPayload[]): TurnChunkPayload[] {',
    '  const out: TurnChunkPayload[] = [];',
    '  for (let i = 0; i < items.length; i += 1) {',
    '    const cur = items[i];',
    '    const prev = out[out.length - 1];',
    '    if (prev && prev.turnId === cur.turnId && prev.segmentSeq === cur.segmentSeq) {',
    '      prev.chunk = (prev.chunk || "") + (cur.chunk || "");',
    '    } else {',
    '      out.push({ ...cur });',
    '    }',
    '  }',
    '  return out;',
    '}',
    '```',
    '',
    '## 3. Virtual Window & History Scaling',
    '',
    'When a thread accumulates 500+ messages with interleaved `agent_reply`, `bot_out`/`bot_in` collab entries, and `assistant` turns, `orderMessagesForDisplay` and `computeVirtualWindow` must stay bounded so scrolling and typing remain instantaneous. 长会话历史场景下，虚拟窗口应只挂载可视区及其 overscan 缓冲区。',
    '',
    '```go',
    'func StreamTurnChunks(ctx context.Context, emit func(Chunk)) error {',
    '    ticker := time.NewTicker(16 * time.Millisecond)',
    '    defer ticker.Stop()',
    '    for i := 0; i < 64; i++ {',
    '        select {',
    '        case <-ctx.Done():',
    '            return ctx.Err()',
    '        case <-ticker.C:',
    '            emit(Chunk{Seq: i + 1, Text: "streaming frame ok"})',
    '        }',
    '    }',
    '    return nil',
    '}',
    '```',
    '',
    '## 4. Verification Checklist',
    '',
    '1. Verify zero duplicate frames during live-to-persisted handoff.',
    '2. Verify zero blank frames after `LiveTurnCard` unmounts.',
    '3. Verify mathematical invariant: $\\Delta y = \\max(0, h_{next} - h_{prev}) \\le 48\\text{px}$.',
    '4. Verify multi-line composer expands and collapses without occluding the last message.',
    '',
    '```json',
    '{',
    '  "suite": "chat-stress-web",',
    '  "markdownBytes": 8192,',
    '  "toolSteps": 60,',
    '  "status": "ok",',
    '  "unicode": "中文测试 🎯⚡"',
    '}',
    '```',
    '',
  ];
  let payload = sections.join('\n');
  let round = 1;
  while (payload.length < 8192) {
    payload += `\n### Supplemental Analysis Block ${round}\n\n` +
      `第 ${round} 段补充分析：当 \`LiveTurnCard\` 持续接收增量字符并同步渲染 60 个工具步骤时，前端必须保持 O(active trailing block) 的增量计算开销。` +
      `Inline check: **bold ${round}**, *italic ${round}*, \`metric_${round} = ${(round * 1.37).toFixed(2)}ms\`, formula $x_${round} = \\sqrt{${round} + 1}$.\n` +
      `- Bullet A-${round}: checking CJK wrapping 中文断行与 Emoji ✅\n` +
      `- Bullet B-${round}: checking [link ${round}](https://example.com/item/${round}) parsing.\n`;
    round += 1;
  }
  return payload.slice(0, 8400);
}

test('STRESS-1: 240+ frame streaming markdown drip + 60 tool steps pipeline', () => {
  const fullMarkdown = buildRichMarkdownPayload();
  assert.ok(fullMarkdown.length >= 8192, `expected >=8KB markdown, got ${fullMarkdown.length}`);

  const baseTs = Date.parse('2026-12-21T08:00:00Z');
  const steps = Array.from({ length: 60 }, (_, i) => ({
    seq: i + 1,
    kind: 'tool',
    tool: i % 3 === 0 ? `read_file web/src/lib/mod_${i}.ts` : i % 3 === 1 ? `search_files pattern_${i}` : `bash npm test -- --shard=${i % 4}`,
    createdAt: baseTs + i * 100,
    order: i + 1,
  }));
  const completedSegments = [
    { seq: 1, kind: 'thought', text: 'Planning multi-block audit across chat pipeline and virtualizer.', createdAt: baseTs, order: 0 },
    { seq: 2, kind: 'prose', text: 'Completed initial scan of **60 tool steps** and preparing final report.\n\n- Checked `liveTurn.ts`\n- Checked `markdown.ts`', createdAt: baseTs + 2000, order: 61 },
  ];

  const labels = { details: 'Details', image: 'Image' };

  // Warmup
  let warmDisplayed = '';
  let warmCarry = 0;
  for (let i = 0; i < 10; i += 1) {
    const step = advanceDripText(warmDisplayed, fullMarkdown, 16.67, warmCarry, {
      isActive: true,
      reducedMotion: false,
      baseCharsPerSec: 220,
      skipPrefixCheck: true,
    });
    warmDisplayed = step.displayed;
    warmCarry = step.nextCarry;
    renderStreamingMarkdownParts(warmDisplayed, 'Copy', labels);
  }

  let displayed = '';
  let carry = 0;
  let frames = 0;
  let totalPartsLen = 0;
  let totalItems = 0;

  const t0 = performance.now();
  while (frames < 260) {
    const remainingTarget = fullMarkdown.slice(0, Math.min(fullMarkdown.length, 40 + frames * 34));
    const step = advanceDripText(displayed, remainingTarget, 16.67, carry, {
      isActive: true,
      reducedMotion: false,
      baseCharsPerSec: 180,
      skipPrefixCheck: true,
    });
    displayed = step.displayed;
    carry = step.nextCarry;

    const liveTurn = {
      turnId: 'stress-turn-1',
      sessionId: 'ses-stress',
      turn: 1,
      text: displayed,
      steps,
      lastTool: steps[steps.length - 1].tool,
      toolCount: steps.length,
      startedAt: baseTs,
      segmentSeq: 3,
      interimKind: 'prose',
      interimText: displayed,
      interimOrder: 62,
      segments: completedSegments,
    };

    const timeline = buildLinearTimeline(liveTurn);
    const visible = visibleLiveTimelineItems(timeline, false);
    const chips = aggregateToolChips(liveTurn.steps);
    const parts = renderStreamingMarkdownParts(displayed, 'Copy', labels);
    for (const item of visible) {
      if (item.kind === 'prose' && !item.isActive) {
        totalPartsLen += renderMarkdownHtml(item.text, 'Copy', labels).length;
      }
    }
    totalPartsLen += parts.stableHtml.length + parts.tailHtml.length + chips.length;
    totalItems += visible.length;
    frames += 1;
  }
  const elapsedMs = performance.now() - t0;
  assert.ok(frames >= 240);
  assert.ok(totalPartsLen > 0 && totalItems > 0);
  console.log(
    `[STRESS-1] drip+timeline+md (${frames} frames, ${fullMarkdown.length} chars, 60 tools): total=${elapsedMs.toFixed(2)}ms avg=${(elapsedMs / frames).toFixed(3)}ms/frame fps_cap=${(1000 / Math.max(0.001, elapsedMs / frames)).toFixed(0)}`,
  );
});

test('STRESS-2: 1000 turn_chunk + 80 tool_use events across 20 consecutive turns', () => {
  const botId = 'stress-bot';
  const baseTs = Date.parse('2026-12-21T08:10:00Z');
  let map = {};

  const t0 = performance.now();
  let totalChunks = 0;
  let totalTools = 0;
  for (let turn = 1; turn <= 20; turn += 1) {
    const turnId = `turn-${turn}`;
    const chunks = [];
    for (let c = 0; c < 50; c += 1) {
      chunks.push({
        botId,
        turnId,
        sessionId: 'ses-multi',
        turn,
        chunk: `chunk-${turn}-${c} 中文流式内容 `,
        segmentSeq: 1 + Math.floor(c / 20),
        interimKind: 'prose',
        startedAt: baseTs + turn * 5000,
      });
    }
    for (let i = 0; i < chunks.length; i += 5) {
      map = applyTurnChunkBatch(map, botId, chunks.slice(i, i + 5), baseTs + turn * 5000 + i * 16);
      totalChunks += 5;
      if (i % 15 === 0) {
        const seq = Math.floor(i / 15) + 1;
        map = applyToolUseEvent(
          map,
          botId,
          {
            botId,
            turnId,
            sessionId: 'ses-multi',
            turn,
            seq,
            tool: `read_file file_${turn}_${seq}.ts`,
            createdAt: baseTs + turn * 5000 + i * 16,
          },
          baseTs + turn * 5000 + i * 16,
        );
        totalTools += 1;
      }
    }
    assert.ok(map[botId], `expected live turn state for ${turnId}`);
    assert.equal(map[botId].turnId, turnId);
    map = clearLiveTurn(map, botId);
    assert.equal(map[botId], undefined);
  }
  const elapsedMs = performance.now() - t0;
  assert.equal(totalChunks, 1000);
  assert.equal(totalTools, 80);
  console.log(
    `[STRESS-2] SSE batch ingestion (${totalChunks} chunks + ${totalTools} tools / 20 turns): total=${elapsedMs.toFixed(2)}ms avg=${(elapsedMs / (totalChunks + totalTools)).toFixed(4)}ms/ev`,
  );
});

test('STRESS-3: 500-message history timeline ordering, live insert index & virtual window', () => {
  const baseTs = Date.parse('2026-12-21T06:00:00Z');
  const messages = [];
  for (let t = 1; t <= 100; t += 1) {
    const ts = baseTs + t * 20000;
    messages.push({
      id: `u-${t}`,
      botId: 'stress-bot',
      role: 'user',
      text: `User turn ${t}: check pipeline metrics and summarize changes.`,
      turn: t,
      sessionId: 'ses-500',
      createdAt: new Date(ts).toISOString(),
    });
    messages.push({
      id: `ar-${t}`,
      botId: 'stress-bot',
      role: 'agent_reply',
      text: `Tool trace for turn ${t}: inspected 4 files and ran tests.`,
      turn: t,
      sessionId: 'ses-500',
      createdAt: new Date(ts + 4000).toISOString(),
    });
    messages.push({
      id: `bo-${t}`,
      botId: 'stress-bot',
      role: 'bot_out',
      to: 'bot:helper-1',
      text: `Delegating check ${t}`,
      turn: t,
      sessionId: 'ses-500',
      createdAt: new Date(ts + 6000).toISOString(),
    });
    messages.push({
      id: `bi-${t}`,
      botId: 'stress-bot',
      role: 'bot_in',
      from: 'bot:helper-1',
      text: `Check ${t} passed`,
      turn: t,
      sessionId: 'ses-500',
      createdAt: new Date(ts + 8000).toISOString(),
    });
    messages.push({
      id: `a-${t}`,
      botId: 'stress-bot',
      role: 'assistant',
      text: `Assistant reply for turn ${t}: all checks green with CJK 中文输出 and code snippet \`ok: true\`.`,
      turn: t,
      sessionId: 'ses-500',
      createdAt: new Date(ts + 10000).toISOString(),
    });
  }
  assert.equal(messages.length, 500);

  const t0 = performance.now();
  let lastWinCount = 0;
  for (let i = 0; i < 60; i += 1) {
    const ordered = orderMessagesForDisplay(messages);
    const entries = ordered.map((m) => ({ kind: 'msg', msg: m }));
    const insertIdx = findLiveTurnInsertIndex(entries, 'ses-500', 101, 0, baseTs + 101 * 20000);
    const heights = new Array(entries.length);
    for (let k = 0; k < entries.length; k += 1) {
      const m = entries[k].msg;
      heights[k] = estimateVirtualItemHeightRaw(false, m.role, m.text.length, 0, false, k % 5 === 0);
    }
    const offsets = buildPrefixOffsets(heights);
    const totalH = offsets[offsets.length - 1];
    const scrollTop = Math.floor((totalH * (i % 10)) / 10);
    const win = computeVirtualWindow({
      heights,
      offsets,
      scrollTop,
      viewportHeight: 800,
      minVirtualizeCount: MAIN_MIN_VIRTUALIZE_COUNT,
      forceAll: false,
      anchorBottom: i % 10 === 9,
      pinnedIndex: null,
    });
    assert.ok(insertIdx >= 0 && insertIdx <= entries.length);
    assert.ok(win.endIndex >= win.startIndex);
    lastWinCount = win.endIndex - win.startIndex;
  }
  const elapsedMs = performance.now() - t0;
  console.log(
    `[STRESS-3] 500-msg timeline+virtual (60 scrolls): total=${elapsedMs.toFixed(2)}ms avg=${(elapsedMs / 60).toFixed(3)}ms/pass visibleItems=${lastWinCount}`,
  );
});
