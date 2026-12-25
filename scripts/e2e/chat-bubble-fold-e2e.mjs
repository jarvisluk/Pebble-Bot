#!/usr/bin/env node
/**
 * Zero-dependency Real Browser (Headless/Headed Chrome/Edge/Chromium CDP) E2E
 * for inline long-bubble collapse/expand and composer non-occlusion.
 *
 * Usage:
 *   node scripts/e2e/chat-bubble-fold-e2e.mjs [options]
 *     --bin <path>          Path to pebble binary (default: bin/pebble)
 *     --web-dir <dir>       Optional PEBBLE_WEB_DIST_DIR override
 *     --url <baseUrl>       Attach to an already-running sandbox hub instead of spawning one
 *     --token <tok>         API token for --url
 *     --bot <id>            Bot ID for --url (default: fold-e2e-bot)
 *     --browser <path>      Path to Chrome/Edge/Chromium binary
 *     --out-dir <dir>       Report & screenshot dir (default: /tmp/pebble-bubble-fold-report)
 *     --keep-screenshots    Save PNG screenshots (collapsed, expanded, re-collapsed) per viewport
 *     --headed              Launch browser with visible window instead of --headless=new
 *     --json                Emit final JSON report to stdout
 */

import fs from 'node:fs';
import os from 'node:os';
import net from 'node:net';
import path from 'node:path';
import crypto from 'node:crypto';
import { spawn, execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '..', '..');

const DEFAULT_BOT_ID = 'fold-e2e-bot';
const SHORT_MSG_ID = 'fold-short-1';
const LONG_MSG_ID = 'fold-long-1';
const SHORT_TEXT = 'Quick status: build passed in 1.2s.';
const TAIL_MARKER = 'ECHO_ASR_REPORT_TAIL_MARKER';

const LONG_REPORT_TEXT = [
  'Echo ASR Daily Benchmark Report (2026-12-25)',
  '1. Dataset: zh-CN 420 utterances, en-US 310 utterances, mixed 180 utterances.',
  '2. Acoustic model: whisper-large-v3-turbo quantized int8 on Apple Silicon M4.',
  '3. Streaming latency p50: 142ms, p95: 268ms, p99: 341ms (target < 300ms p95).',
  '4. Final WER zh-CN: 3.12% (delta -0.18% vs yesterday baseline).',
  '5. Final WER en-US: 2.84% (delta -0.05% vs yesterday baseline).',
  '6. Mixed code-switch accuracy: 96.4% (+0.6% after punctuation post-filter).',
  '7. VAD false-trigger rate in quiet room: 0.4 per hour (within 1.0 budget).',
  '8. VAD false-trigger rate with coffee-shop noise: 1.9 per hour.',
  '9. Peak memory footprint during 30-min session: 1.18 GB RSS.',
  '10. Thermal throttling events observed: 0 across all 3 runs.',
  '11. Punctuation restoration latency: median 18ms per finalized segment.',
  '12. Speaker diarization DER on 2-speaker meetings: 5.7%.',
  '13. Audio chunk drop count over loopback capture: 0 packets dropped.',
  '14. Fallback cloud retry count: 2 transient timeouts recovered cleanly.',
  '15. Recommended action: keep int8 checkpoint as default for local capture.',
  '16. Follow-up: profile coffee-shop noise suppression threshold next week.',
  `17. Verification token: ${TAIL_MARKER}`,
].join('\n');

const VIEWPORTS = [
  { name: 'desktop', width: 1280, height: 800, mobile: false },
  { name: 'mobile', width: 390, height: 844, mobile: true },
];

function parseArgs(argv) {
  const opts = {
    bin: '',
    webDir: '',
    url: '',
    token: '',
    botId: DEFAULT_BOT_ID,
    browser: process.env.WEB_LAYOUT_AUDIT_BROWSER || '',
    outDir: '/tmp/pebble-bubble-fold-report',
    keepScreenshots: false,
    headed: false,
    json: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--bin' && argv[i + 1]) opts.bin = path.resolve(argv[++i]);
    else if (a.startsWith('--bin=')) opts.bin = path.resolve(a.slice(6));
    else if (a === '--web-dir' && argv[i + 1]) opts.webDir = path.resolve(argv[++i]);
    else if (a.startsWith('--web-dir=')) opts.webDir = path.resolve(a.slice(10));
    else if (a === '--url' && argv[i + 1]) opts.url = argv[++i].replace(/\/+$/, '');
    else if (a.startsWith('--url=')) opts.url = a.slice(6).replace(/\/+$/, '');
    else if (a === '--token' && argv[i + 1]) opts.token = argv[++i];
    else if (a.startsWith('--token=')) opts.token = a.slice(8);
    else if (a === '--bot' && argv[i + 1]) opts.botId = argv[++i];
    else if (a.startsWith('--bot=')) opts.botId = a.slice(6);
    else if (a === '--browser' && argv[i + 1]) opts.browser = argv[++i];
    else if (a.startsWith('--browser=')) opts.browser = a.slice(10);
    else if (a === '--out-dir' && argv[i + 1]) opts.outDir = path.resolve(argv[++i]);
    else if (a.startsWith('--out-dir=')) opts.outDir = path.resolve(a.slice(10));
    else if (a === '--keep-screenshots') opts.keepScreenshots = true;
    else if (a === '--headed') opts.headed = true;
    else if (a === '--json') opts.json = true;
    else if (a === '-h' || a === '--help') {
      console.log(`Usage: node scripts/e2e/chat-bubble-fold-e2e.mjs [options]
  --bin <path>          Path to pebble binary (default: bin/pebble)
  --web-dir <dir>       Optional PEBBLE_WEB_DIST_DIR override
  --url <baseUrl>       Attach to an already-running sandbox hub
  --token <tok>         API token for --url
  --bot <id>            Bot ID (default: ${DEFAULT_BOT_ID})
  --browser <path>      Path to Chrome/Edge/Chromium binary
  --out-dir <dir>       Report & screenshot dir (default: /tmp/pebble-bubble-fold-report)
  --keep-screenshots    Save PNG screenshots per viewport
  --headed              Launch browser with visible window
  --json                Emit final JSON report to stdout`);
      process.exit(0);
    }
  }
  if (!opts.bin) {
    opts.bin = path.join(REPO_ROOT, 'bin', 'pebble');
  }
  if (!opts.webDir) {
    const candidate = path.join(REPO_ROOT, 'internal', 'web', 'dist');
    if (fs.existsSync(path.join(candidate, 'index.html'))) {
      opts.webDir = candidate;
    }
  }
  return opts;
}

function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
}

function round2(n) {
  return Math.round((Number(n) || 0) * 100) / 100;
}

function findBrowser(preferred) {
  if (preferred && fs.existsSync(preferred)) return preferred;
  const macCandidates = [
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/Applications/Chromium.app/Contents/MacOS/Chromium',
    '/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge',
  ];
  for (const c of macCandidates) {
    if (fs.existsSync(c)) return c;
  }
  const names = [
    'google-chrome',
    'google-chrome-stable',
    'chromium',
    'chromium-browser',
    'microsoft-edge',
    'microsoft-edge-stable',
  ];
  for (const name of names) {
    try {
      const resolved = execFileSync('which', [name], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
      if (resolved && fs.existsSync(resolved)) return resolved;
    } catch {
      // ignore
    }
  }
  throw new Error('No Chrome/Chromium/Edge binary found. Pass --browser <path>.');
}

async function allocateFreePort() {
  for (let i = 0; i < 24; i++) {
    const port = await new Promise((resolve, reject) => {
      const srv = net.createServer();
      srv.on('error', reject);
      srv.listen(0, '127.0.0.1', () => {
        const addr = srv.address();
        srv.close((err) => (err ? reject(err) : resolve(addr.port)));
      });
    });
    if (port && port !== 3789) return port;
  }
  throw new Error('Failed to allocate a free non-3789 loopback port');
}

function buildSeedLines(botId) {
  const baseMs = Date.parse('2026-12-25T01:00:00Z');
  return [
    JSON.stringify({
      id: 'fold-u-1',
      botId,
      role: 'user',
      text: 'Give me a quick build status.',
      sessionId: 'fold-ses-1',
      turn: 1,
      createdAt: new Date(baseMs).toISOString(),
    }),
    JSON.stringify({
      id: SHORT_MSG_ID,
      botId,
      role: 'assistant',
      text: SHORT_TEXT,
      sessionId: 'fold-ses-1',
      turn: 1,
      createdAt: new Date(baseMs + 5000).toISOString(),
    }),
    JSON.stringify({
      id: 'fold-u-2',
      botId,
      role: 'user',
      text: 'Share the full Echo ASR benchmark report.',
      sessionId: 'fold-ses-1',
      turn: 2,
      createdAt: new Date(baseMs + 10000).toISOString(),
    }),
    JSON.stringify({
      id: LONG_MSG_ID,
      botId,
      role: 'assistant',
      from: 'routine:echo-asr-report',
      text: LONG_REPORT_TEXT,
      sessionId: 'fold-ses-1',
      turn: 2,
      createdAt: new Date(baseMs + 15000).toISOString(),
    }),
  ];
}

async function startPebbleSandbox(opts) {
  if (!fs.existsSync(opts.bin)) {
    throw new Error(`pebble binary not found at ${opts.bin}. Run 'make web && make build' first.`);
  }
  const port = await allocateFreePort();
  const token = `fold_${crypto.randomBytes(16).toString('hex')}`;
  const sandboxDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pebble-fold-e2e-'));
  fs.mkdirSync(path.join(sandboxDir, 'config'), { recursive: true });
  fs.mkdirSync(path.join(sandboxDir, 'state', 'messages'), { recursive: true });
  fs.mkdirSync(path.join(sandboxDir, 'workspaces', opts.botId), { recursive: true });

  fs.writeFileSync(
    path.join(sandboxDir, 'state', 'messages', `${opts.botId}.jsonl`),
    buildSeedLines(opts.botId).join('\n') + '\n',
    'utf8'
  );

  const cfg = {
    schemaVersion: 1,
    defaultHarness: 'echo',
    defaultPermissionMode: 'auto',
    onboardingCompleted: true,
    sharedDir: './workspaces/_shared',
    stateFile: './state/sessions.json',
    messagesDir: './state/messages',
    http: {
      enabled: true,
      host: '127.0.0.1',
      port,
      apiToken: token,
    },
    push: { enabled: false },
    desktop: { mode: 'auto', autoInstall: false },
    bots: [
      {
        id: opts.botId,
        name: 'Echo ASR Bot',
        description: 'Seeded bot for long-bubble collapse/expand E2E verification',
        avatar: 'pebble-2',
        color: '#5b8bb5',
        workspace: `./workspaces/${opts.botId}`,
        permissionMode: 'auto',
      },
    ],
  };

  const cfgPath = path.join(sandboxDir, 'config', 'bots.json');
  fs.writeFileSync(cfgPath, JSON.stringify(cfg, null, 2) + '\n', 'utf8');

  const logPath = path.join(sandboxDir, 'pebble.log');
  const logStream = fs.openSync(logPath, 'a');
  const env = { ...process.env };
  delete env.PEBBLE_API_TOKEN;
  delete env.BOT_HUB_API_TOKEN;
  delete env.PEBBLE_HUB_URL;
  delete env.BOT_HUB_URL;
  delete env.PEBBLE_CONFIG;
  delete env.BOT_HUB_CONFIG;
  if (opts.webDir) env.PEBBLE_WEB_DIST_DIR = opts.webDir;
  else delete env.PEBBLE_WEB_DIST_DIR;

  const proc = spawn(opts.bin, ['serve', '-config', cfgPath], {
    cwd: sandboxDir,
    env,
    stdio: ['ignore', logStream, logStream],
  });

  const baseUrl = `http://127.0.0.1:${port}`;
  const deadline = Date.now() + 15000;
  let ready = false;
  while (Date.now() < deadline) {
    if (proc.exitCode !== null) {
      const tail = fs.existsSync(logPath) ? fs.readFileSync(logPath, 'utf8').slice(-2000) : '';
      throw new Error(`pebble serve exited prematurely (code=${proc.exitCode}):\n${tail}`);
    }
    try {
      const res = await fetch(`${baseUrl}/healthz`);
      if (res.ok) {
        ready = true;
        break;
      }
    } catch {
      // retry
    }
    await sleep(30);
  }
  if (!ready) {
    try { proc.kill('SIGKILL'); } catch {}
    throw new Error(`Timed out waiting for ${baseUrl}/healthz`);
  }

  const cleanup = () => {
    try { proc.kill('SIGTERM'); } catch {}
    if (proc.exitCode === null) {
      try { proc.kill('SIGKILL'); } catch {}
    }
    try { fs.closeSync(logStream); } catch {}
    try { fs.rmSync(sandboxDir, { recursive: true, force: true }); } catch {}
  };

  return { baseUrl, token, sandboxDir, cleanup };
}

class CDPClient {
  constructor(wsUrl) {
    this.wsUrl = wsUrl;
    this.nextId = 1;
    this.pending = new Map();
    this.ws = null;
  }

  async connect() {
    await new Promise((resolve, reject) => {
      const ws = new WebSocket(this.wsUrl);
      this.ws = ws;
      ws.addEventListener('open', () => resolve(), { once: true });
      ws.addEventListener('error', (err) => reject(err), { once: true });
      ws.addEventListener('message', (ev) => {
        try {
          const msg = JSON.parse(typeof ev.data === 'string' ? ev.data : ev.data.toString());
          if (msg.id && this.pending.has(msg.id)) {
            const { resolve: res, reject: rej } = this.pending.get(msg.id);
            this.pending.delete(msg.id);
            if (msg.error) rej(new Error(`CDP ${msg.error.code}: ${msg.error.message}`));
            else res(msg.result);
          }
        } catch {
          // ignore
        }
      });
    });
  }

  send(method, params = {}) {
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        if (this.pending.has(id)) {
          this.pending.delete(id);
          reject(new Error(`CDP timeout on ${method}`));
        }
      }, 15000);
      this.pending.set(id, {
        resolve: (val) => {
          clearTimeout(timer);
          resolve(val);
        },
        reject: (err) => {
          clearTimeout(timer);
          reject(err);
        },
      });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  async eval(expression) {
    const res = await this.send('Runtime.evaluate', {
      expression,
      awaitPromise: true,
      returnByValue: true,
    });
    if (res.exceptionDetails) {
      throw new Error(`JS eval error: ${res.exceptionDetails.text || JSON.stringify(res.exceptionDetails)}`);
    }
    return res.result?.value;
  }

  close() {
    try { this.ws?.close(); } catch {}
  }
}

async function launchBrowser(browserBin, headed) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pebble-fold-chrome-'));
  const args = [
    '--remote-debugging-port=0',
    `--user-data-dir=${userDataDir}`,
    '--no-first-run',
    '--no-default-browser-check',
    '--disable-extensions',
    '--disable-sync',
    '--disable-default-apps',
    '--disable-component-update',
    '--disable-background-networking',
    '--disable-background-timer-throttling',
    '--disable-backgrounding-occluded-windows',
    '--disable-renderer-backgrounding',
    '--disable-features=Translate,OptimizationHints,MediaRouter,CalculateNativeWinOcclusion',
    '--mute-audio',
    '--disable-gpu-sandbox',
    '--disable-dev-shm-usage',
    'about:blank',
  ];
  if (!headed) args.unshift('--headless=new');
  const proc = spawn(browserBin, args, { stdio: ['ignore', 'ignore', 'pipe'] });
  const stderrChunks = [];
  let wsUrl = '';
  const deadline = Date.now() + 15000;

  await new Promise((resolve, reject) => {
    const onData = (chunk) => {
      const text = chunk.toString('utf8');
      stderrChunks.push(text);
      const match = text.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (match) {
        wsUrl = match[1];
        resolve();
      }
    };
    proc.stderr.on('data', onData);
    proc.on('exit', (code) => {
      if (!wsUrl) reject(new Error(`Browser exited (code=${code}): ${stderrChunks.join('').slice(-1000)}`));
    });
    const timer = setInterval(() => {
      if (wsUrl || Date.now() > deadline) {
        clearInterval(timer);
        if (!wsUrl) reject(new Error('Timed out waiting for Chrome DevTools WS URL'));
      }
    }, 100);
  });

  const debugPort = new URL(wsUrl).port;
  const targetsRes = await fetch(`http://127.0.0.1:${debugPort}/json/list`);
  const targets = await targetsRes.json();
  const pageTarget = targets.find((t) => t.type === 'page') || targets[0];
  if (!pageTarget?.webSocketDebuggerUrl) {
    try { proc.kill('SIGKILL'); } catch {}
    throw new Error('No page target found in Chrome DevTools');
  }

  const cleanup = () => {
    try { proc.kill('SIGTERM'); } catch {}
    try { proc.kill('SIGKILL'); } catch {}
    try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
  };

  return { debugPort, pageWsUrl: pageTarget.webSocketDebuggerUrl, cleanup };
}

async function openNewPageWsUrl(debugPort) {
  const res = await fetch(`http://127.0.0.1:${debugPort}/json/new?about:blank`, { method: 'PUT' });
  if (!res.ok) {
    throw new Error(`Failed to open CDP tab: HTTP ${res.status}`);
  }
  const target = await res.json();
  if (!target?.webSocketDebuggerUrl) {
    throw new Error('New CDP tab missing webSocketDebuggerUrl');
  }
  return target.webSocketDebuggerUrl;
}

async function saveScreenshot(cdp, outPath) {
  const { data } = await cdp.send('Page.captureScreenshot', { format: 'png' });
  fs.writeFileSync(outPath, Buffer.from(data, 'base64'));
}

async function loginToHubViaCookie(baseUrl, token) {
  const res = await fetch(`${baseUrl}/api/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ token }),
  });
  if (!res.ok) {
    throw new Error(`POST /api/login failed: HTTP ${res.status}`);
  }
  const setCookies = typeof res.headers.getSetCookie === 'function'
    ? res.headers.getSetCookie()
    : (res.headers.get('set-cookie') ? [res.headers.get('set-cookie')] : []);
  const parsed = [];
  for (const raw of setCookies) {
    const first = String(raw).split(';')[0] || '';
    const idx = first.indexOf('=');
    if (idx > 0) {
      parsed.push({ name: first.slice(0, idx).trim(), value: first.slice(idx + 1).trim(), url: baseUrl });
    }
  }
  return parsed;
}

async function runViewportChecks(cdp, opts, baseUrl, vp) {
  const checks = [];
  const assert = (name, ok, details) => {
    checks.push({ name, ok: Boolean(ok), details });
  };

  await cdp.send('Emulation.setDeviceMetricsOverride', {
    width: vp.width,
    height: vp.height,
    deviceScaleFactor: vp.mobile ? 2 : 1,
    mobile: vp.mobile,
  });

  const targetUrl = `${baseUrl}/?fold_case=${vp.name}_${Date.now()}#/bot/${encodeURIComponent(opts.botId)}?lang=en&theme=light`;
  await cdp.send('Page.navigate', { url: targetUrl });

  // Wait for both seeded messages to render.
  const waitDeadline = Date.now() + 20000;
  let loaded = false;
  while (Date.now() < waitDeadline) {
    loaded = await cdp.eval(`(() => {
      const s = document.querySelector('[data-mid="${SHORT_MSG_ID}"]');
      const l = document.querySelector('[data-mid="${LONG_MSG_ID}"]');
      const c = document.querySelector('.composer-wrap');
      return Boolean(s && l && c);
    })()`);
    if (loaded) break;
    await sleep(30);
  }
  assert('seeded_messages_loaded', loaded, { botId: opts.botId, shortMsgId: SHORT_MSG_ID, longMsgId: LONG_MSG_ID });
  if (!loaded) {
    return { viewport: vp.name, width: vp.width, height: vp.height, ok: false, checks };
  }

  // Settle layout (ResizeObserver --composer-h + scroll to bottom) without blind long sleeps.
  await cdp.eval(`(async () => {
    const tick = () => new Promise((r) => setTimeout(r, 20));
    await tick();
    await tick();
    const sc = document.querySelector('.scroll');
    if (sc) sc.scrollTop = sc.scrollHeight;
    await tick();
  })()`);

  // Measure initial state.
  const initial = await cdp.eval(`(() => {
    const shortEl = document.querySelector('[data-mid="${SHORT_MSG_ID}"]');
    const longEl = document.querySelector('[data-mid="${LONG_MSG_ID}"]');
    const shortToggle = shortEl ? shortEl.querySelector('[data-testid="chat.bubble.expandToggle"]') : null;
    const longBody = longEl ? longEl.querySelector('[data-collapsed]') : null;
    const longToggle = longEl ? longEl.querySelector('[data-testid="chat.bubble.expandToggle"]') : null;
    const longBubble = longEl ? longEl.querySelector('.bubble') : null;
    const composerWrap = document.querySelector('.composer-wrap');
    const r = (el) => {
      if (!el) return null;
      const b = el.getBoundingClientRect();
      return { top: b.top, bottom: b.bottom, left: b.left, right: b.right, height: b.height };
    };
    return {
      shortHasToggle: Boolean(shortToggle),
      longCollapsedAttr: longBody ? longBody.getAttribute('data-collapsed') : null,
      longAriaExpanded: longToggle ? longToggle.getAttribute('aria-expanded') : null,
      longToggleText: longToggle ? longToggle.textContent.trim() : '',
      longBodyRect: r(longBody),
      longToggleRect: r(longToggle),
      longBubbleRect: r(longBubble),
      composerWrapRect: r(composerWrap),
    };
  })()`);

  assert('short_bubble_has_no_toggle', initial.shortHasToggle === false, { shortHasToggle: initial.shortHasToggle });
  assert('long_bubble_starts_collapsed', initial.longCollapsedAttr === 'true', {
    dataCollapsed: initial.longCollapsedAttr,
  });
  assert('toggle_initial_aria_expanded_false', initial.longAriaExpanded === 'false', {
    ariaExpanded: initial.longAriaExpanded,
    toggleText: initial.longToggleText,
  });
  const collapsedHeight = initial.longBodyRect?.height ?? 0;
  assert('collapsed_body_height_bounded', collapsedHeight > 0 && collapsedHeight <= 270, {
    collapsedHeight: round2(collapsedHeight),
    maxAllowed: 270,
  });

  const composerTop = initial.composerWrapRect?.top ?? 0;
  const toggleBottom = initial.longToggleRect?.bottom ?? Infinity;
  const bubbleBottom = initial.longBubbleRect?.bottom ?? Infinity;
  assert(
    'composer_non_occlusion_toggle',
    initial.composerWrapRect && initial.longToggleRect && toggleBottom <= composerTop + 1,
    {
      toggleBottom: round2(toggleBottom),
      composerTop: round2(composerTop),
      clearancePx: round2(composerTop - toggleBottom),
    }
  );
  assert(
    'composer_non_occlusion_last_bubble',
    initial.composerWrapRect && initial.longBubbleRect && bubbleBottom <= composerTop + 1,
    {
      bubbleBottom: round2(bubbleBottom),
      composerTop: round2(composerTop),
      clearancePx: round2(composerTop - bubbleBottom),
    }
  );

  if (opts.keepScreenshots) {
    await saveScreenshot(cdp, path.join(opts.outDir, `${vp.name}_1_collapsed.png`));
  }

  // Click expand toggle and wait for DOM state flip + layout settle.
  const expanded = await cdp.eval(`(async () => {
    const btn = document.querySelector('[data-mid="${LONG_MSG_ID}"] [data-testid="chat.bubble.expandToggle"]');
    if (btn) btn.click();
    const deadline = performance.now() + 3000;
    while (performance.now() < deadline) {
      const longEl = document.querySelector('[data-mid="${LONG_MSG_ID}"]');
      const longBody = longEl ? longEl.querySelector('[data-collapsed]') : null;
      if (longBody && longBody.getAttribute('data-collapsed') === 'false') break;
      await new Promise((r) => setTimeout(r, 15));
    }
    await new Promise((r) => setTimeout(r, 15));
    const longEl = document.querySelector('[data-mid="${LONG_MSG_ID}"]');
    const longBody = longEl ? longEl.querySelector('[data-collapsed]') : null;
    const longToggle = longEl ? longEl.querySelector('[data-testid="chat.bubble.expandToggle"]') : null;
    const bodyRect = longBody ? longBody.getBoundingClientRect() : null;
    return {
      longCollapsedAttr: longBody ? longBody.getAttribute('data-collapsed') : null,
      longAriaExpanded: longToggle ? longToggle.getAttribute('aria-expanded') : null,
      longToggleText: longToggle ? longToggle.textContent.trim() : '',
      bodyHeight: bodyRect ? bodyRect.height : 0,
      hasTailMarker: Boolean(longBody && longBody.textContent.includes('${TAIL_MARKER}')),
    };
  })()`);

  assert('expand_sets_data_collapsed_false', expanded.longCollapsedAttr === 'false', {
    dataCollapsed: expanded.longCollapsedAttr,
  });
  assert('expand_sets_aria_expanded_true', expanded.longAriaExpanded === 'true', {
    ariaExpanded: expanded.longAriaExpanded,
    toggleText: expanded.longToggleText,
  });
  assert('expand_increases_body_height', expanded.bodyHeight > collapsedHeight + 120, {
    collapsedHeight: round2(collapsedHeight),
    expandedHeight: round2(expanded.bodyHeight),
    deltaPx: round2(expanded.bodyHeight - collapsedHeight),
  });
  assert('expand_reveals_full_tail_text', expanded.hasTailMarker === true, { tailMarker: TAIL_MARKER });

  if (opts.keepScreenshots) {
    await cdp.eval(`(() => {
      const sc = document.querySelector('.scroll');
      if (sc) sc.scrollTop = sc.scrollHeight;
    })()`);
    await sleep(100);
    await saveScreenshot(cdp, path.join(opts.outDir, `${vp.name}_2_expanded.png`));
  }

  // Click collapse toggle again and wait for DOM state flip + layout settle.
  const recollapsed = await cdp.eval(`(async () => {
    const btn = document.querySelector('[data-mid="${LONG_MSG_ID}"] [data-testid="chat.bubble.expandToggle"]');
    if (btn) btn.click();
    const deadline = performance.now() + 3000;
    while (performance.now() < deadline) {
      const longEl = document.querySelector('[data-mid="${LONG_MSG_ID}"]');
      const longBody = longEl ? longEl.querySelector('[data-collapsed]') : null;
      if (longBody && longBody.getAttribute('data-collapsed') === 'true') break;
      await new Promise((r) => setTimeout(r, 15));
    }
    await new Promise((r) => setTimeout(r, 15));
    const longEl = document.querySelector('[data-mid="${LONG_MSG_ID}"]');
    const longBody = longEl ? longEl.querySelector('[data-collapsed]') : null;
    const longToggle = longEl ? longEl.querySelector('[data-testid="chat.bubble.expandToggle"]') : null;
    const bodyRect = longBody ? longBody.getBoundingClientRect() : null;
    return {
      longCollapsedAttr: longBody ? longBody.getAttribute('data-collapsed') : null,
      longAriaExpanded: longToggle ? longToggle.getAttribute('aria-expanded') : null,
      bodyHeight: bodyRect ? bodyRect.height : 0,
    };
  })()`);

  assert('recollapse_restores_data_collapsed_true', recollapsed.longCollapsedAttr === 'true', {
    dataCollapsed: recollapsed.longCollapsedAttr,
  });
  assert('recollapse_restores_aria_expanded_false', recollapsed.longAriaExpanded === 'false', {
    ariaExpanded: recollapsed.longAriaExpanded,
  });
  assert(
    'recollapse_restores_height',
    Math.abs(recollapsed.bodyHeight - collapsedHeight) <= 8,
    {
      collapsedHeight: round2(collapsedHeight),
      recollapsedHeight: round2(recollapsed.bodyHeight),
    }
  );

  if (opts.keepScreenshots) {
    await saveScreenshot(cdp, path.join(opts.outDir, `${vp.name}_3_recollapsed.png`));
  }

  return {
    viewport: vp.name,
    width: vp.width,
    height: vp.height,
    ok: checks.every((c) => c.ok),
    checks,
  };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  fs.mkdirSync(opts.outDir, { recursive: true });
  const tStart = performance.now();

  let sandbox = null;
  let browser = null;
  const cdps = [];

  try {
    const browserBin = findBrowser(opts.browser);
    const tBoot = performance.now();
    const [sb, br] = await Promise.all([
      opts.url ? Promise.resolve(null) : startPebbleSandbox(opts),
      launchBrowser(browserBin, opts.headed),
    ]);
    sandbox = sb;
    browser = br;
    const bootMs = round2(performance.now() - tBoot);

    const baseUrl = opts.url || sandbox.baseUrl;
    const token = opts.token || sandbox.token;

    const cookies = token ? await loginToHubViaCookie(baseUrl, token) : [];
    const extraWsUrls = await Promise.all(
      VIEWPORTS.slice(1).map(() => openNewPageWsUrl(browser.debugPort))
    );
    const pageWsUrls = [browser.pageWsUrl, ...extraWsUrls];

    const tChecks = performance.now();
    const results = await Promise.all(
      VIEWPORTS.map(async (vp, idx) => {
        const client = new CDPClient(pageWsUrls[idx]);
        cdps.push(client);
        await client.connect();
        await Promise.all([client.send('Page.enable'), client.send('Runtime.enable')]);
        for (const c of cookies) {
          await client.send('Network.setCookie', c);
        }
        return runViewportChecks(client, opts, baseUrl, vp);
      })
    );
    const checksMs = round2(performance.now() - tChecks);

    const report = {
      suite: 'chat-bubble-fold-e2e',
      timestamp: new Date().toISOString(),
      baseUrl,
      botId: opts.botId,
      ok: results.every((r) => r.ok),
      timingsMs: {
        bootParallel: bootMs,
        viewportsParallel: checksMs,
        total: round2(performance.now() - tStart),
      },
      viewports: results,
    };

    const reportPath = path.join(opts.outDir, 'report.json');
    fs.writeFileSync(reportPath, JSON.stringify(report, null, 2) + '\n', 'utf8');

    if (opts.json) {
      console.log(JSON.stringify(report, null, 2));
    } else {
      for (const vp of results) {
        console.log(`[${vp.ok ? 'PASS' : 'FAIL'}] viewport=${vp.viewport} (${vp.width}x${vp.height})`);
        for (const c of vp.checks) {
          console.log(`  ${c.ok ? '✓' : '✗'} ${c.name} ${JSON.stringify(c.details)}`);
        }
      }
      console.log(`Timings: ${JSON.stringify(report.timingsMs)} | Report saved to ${reportPath}`);
    }

    process.exitCode = report.ok ? 0 : 1;
  } finally {
    for (const c of cdps) c?.close();
    browser?.cleanup();
    sandbox?.cleanup();
  }
}

main().catch((err) => {
  console.error(`ERROR: ${err?.stack || err}`);
  process.exit(1);
});
