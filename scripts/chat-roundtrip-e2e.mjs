#!/usr/bin/env node
/**
 * Zero-dependency Real Browser (Headless/Headed Edge/Chrome CDP) + Real Pebble Hub Sandbox
 * Multi-Turn Chat Round-Trip Operational E2E Test Suite.
 *
 * Usage:
 *   node scripts/chat-roundtrip-e2e.mjs [options]
 *     --bin <path>          Path to pebble binary (default: bin/pebble)
 *     --web-dir <dir>       Optional PEBBLE_WEB_DIST_DIR override
 *     --browser <path>      Path to Chrome/Edge/Chromium binary
 *     --out-dir <dir>       Report & screenshot dir (default: /tmp/pebble-chat-roundtrip-report)
 *     --keep-screenshots    Save key frame PNG screenshots for every test case
 *     --cases <csv>         Comma-separated subset (e.g. TC-01,TC-03)
 *     --min-fps <n>         Minimum effective FPS for TC-03 (default: 24)
 *     --headed              Launch browser with visible window instead of --headless=new
 *     --json                Emit final report JSON to stdout
 *     --telemetry-out <p>   Export frame & longtask samples as pebble.streamlab.v1 JSONL
 *     --perf-only           Use layout-read-free rAF probe mode (no forced sync layout)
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
const REPO_ROOT = path.resolve(__dirname, '..');
const MOCK_ACP_SCRIPT = path.join(REPO_ROOT, 'scripts', 'fixtures', 'mock_stream_acp.py');
const BOT_ID = 'roundtrip-bot';
const RAPID_BOT_ID = 'stress-rapid-bot';
const HISTORY_BOT_ID = 'stress-history-bot';
const HARNESS_ID = 'mock-stream-acp';
const MODEL_ID = 'mock-stream-1';

const ALL_CASES = ['TC-01', 'TC-02', 'TC-03', 'TC-04', 'TC-05', 'TC-06', 'TC-07', 'TC-08'];

function parseArgs(argv) {
  const opts = {
    bin: '',
    webDir: '',
    browser: process.env.WEB_LAYOUT_AUDIT_BROWSER || '',
    outDir: '/tmp/pebble-chat-roundtrip-report',
    keepScreenshots: false,
    cases: null,
    minFps: 24,
    headed: false,
    json: false,
    strictThoughtCollapse: false,
    telemetryOut: '',
    perfOnly: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--bin' && argv[i + 1]) opts.bin = path.resolve(argv[++i]);
    else if (a.startsWith('--bin=')) opts.bin = path.resolve(a.slice(6));
    else if (a === '--web-dir' && argv[i + 1]) opts.webDir = path.resolve(argv[++i]);
    else if (a.startsWith('--web-dir=')) opts.webDir = path.resolve(a.slice(10));
    else if (a === '--browser' && argv[i + 1]) opts.browser = argv[++i];
    else if (a.startsWith('--browser=')) opts.browser = a.slice(10);
    else if (a === '--out-dir' && argv[i + 1]) opts.outDir = path.resolve(argv[++i]);
    else if (a.startsWith('--out-dir=')) opts.outDir = path.resolve(a.slice(10));
    else if (a === '--keep-screenshots') opts.keepScreenshots = true;
    else if (a === '--cases' && argv[i + 1]) opts.cases = argv[++i].split(',').map((s) => s.trim().toUpperCase()).filter(Boolean);
    else if (a.startsWith('--cases=')) opts.cases = a.slice(8).split(',').map((s) => s.trim().toUpperCase()).filter(Boolean);
    else if (a === '--min-fps' && argv[i + 1]) opts.minFps = Number(argv[++i]) || 24;
    else if (a.startsWith('--min-fps=')) opts.minFps = Number(a.slice(10)) || 24;
    else if (a === '--headed') opts.headed = true;
    else if (a === '--json') opts.json = true;
    else if (a === '--strict-thought-collapse') opts.strictThoughtCollapse = true;
    else if (a === '--telemetry-out' && argv[i + 1]) opts.telemetryOut = path.resolve(argv[++i]);
    else if (a.startsWith('--telemetry-out=')) opts.telemetryOut = path.resolve(a.slice(16));
    else if (a === '--perf-only') opts.perfOnly = true;
    else if (a === '-h' || a === '--help') {
      console.log(`Usage: node scripts/chat-roundtrip-e2e.mjs [options]
  --bin <path>          Path to pebble binary (default: bin/pebble)
  --web-dir <dir>       Optional PEBBLE_WEB_DIST_DIR override
  --browser <path>      Path to Chrome/Edge/Chromium binary
  --out-dir <dir>       Report & screenshot dir (default: /tmp/pebble-chat-roundtrip-report)
  --keep-screenshots    Save key frame PNG screenshots for every test case
  --cases <csv>         Comma-separated subset (default: ${ALL_CASES.join(',')})
  --min-fps <n>         Minimum effective FPS for TC-03 (default: 24)
  --headed              Launch browser with visible window
  --json                Emit final report JSON to stdout
  --telemetry-out <p>   Export frame & longtask samples as pebble.streamlab.v1 JSONL
  --perf-only           Use layout-read-free rAF probe mode (no forced sync layout)`);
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

function percentile(values, p) {
  if (!values.length) return 0;
  const sorted = [...values].sort((a, b) => a - b);
  const idx = Math.min(sorted.length - 1, Math.max(0, Math.ceil((p / 100) * sorted.length) - 1));
  return sorted[idx];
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
  for (let i = 0; i < 20; i++) {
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
  throw new Error('Failed to allocate a free non-3789 port on 127.0.0.1');
}

async function startPebbleSandbox(opts) {
  if (!fs.existsSync(opts.bin)) {
    throw new Error(`pebble binary not found at ${opts.bin}. Run 'make web && make build' first.`);
  }
  if (!fs.existsSync(MOCK_ACP_SCRIPT)) {
    throw new Error(`mock ACP fixture missing at ${MOCK_ACP_SCRIPT}`);
  }
  const port = await allocateFreePort();
  const token = `rt_${crypto.randomBytes(16).toString('hex')}`;
  const sandboxDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pebble-rt-e2e-'));
  fs.mkdirSync(path.join(sandboxDir, 'config'), { recursive: true });
  fs.mkdirSync(path.join(sandboxDir, 'state', 'messages'), { recursive: true });
  fs.mkdirSync(path.join(sandboxDir, 'workspaces', BOT_ID), { recursive: true });
  fs.mkdirSync(path.join(sandboxDir, 'workspaces', RAPID_BOT_ID), { recursive: true });
  fs.mkdirSync(path.join(sandboxDir, 'workspaces', HISTORY_BOT_ID), { recursive: true });

  // Seed 300 persisted messages for TC-08 long-history virtual scroll stress test
  const seedLines = [];
  const seedBaseMs = Date.parse('2026-12-20T00:00:00Z');
  for (let i = 1; i <= 150; i++) {
    const uTs = new Date(seedBaseMs + i * 20000).toISOString();
    const aTs = new Date(seedBaseMs + i * 20000 + 8000).toISOString();
    seedLines.push(JSON.stringify({
      id: `seed-u-${i}`,
      botId: HISTORY_BOT_ID,
      role: 'user',
      text: `History turn ${i}: check metrics and summarize status (历史记录第 ${i} 轮).`,
      sessionId: 'seed-ses-1',
      turn: i,
      createdAt: uTs,
    }));
    seedLines.push(JSON.stringify({
      id: `seed-a-${i}`,
      botId: HISTORY_BOT_ID,
      role: 'assistant',
      text: `Turn ${i} summary: verified pipeline latency, virtual window height cache, and **Markdown** rendering (\`ok: true\`). 第 ${i} 轮结果正常。`,
      sessionId: 'seed-ses-1',
      turn: i,
      createdAt: aTs,
    }));
  }
  fs.writeFileSync(
    path.join(sandboxDir, 'state', 'messages', `${HISTORY_BOT_ID}.jsonl`),
    seedLines.join('\n') + '\n',
    'utf8'
  );

  const cfg = {
    schemaVersion: 1,
    defaultHarness: HARNESS_ID,
    defaultModel: MODEL_ID,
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
    customHarnesses: [
      {
        id: HARNESS_ID,
        label: 'Mock Stream ACP',
        command: 'python3',
        args: [MOCK_ACP_SCRIPT],
        defaultModels: [MODEL_ID],
        summary: 'Deterministic streaming ACP fixture for chat round-trip E2E',
      },
    ],
    bots: [
      {
        id: BOT_ID,
        name: 'Roundtrip Bot',
        description: 'Dedicated bot for multi-turn chat round-trip E2E verification',
        avatar: 'pebble-2',
        color: '#5b8bb5',
        workspace: `./workspaces/${BOT_ID}`,
        harness: HARNESS_ID,
        model: MODEL_ID,
        permissionMode: 'auto',
      },
      {
        id: RAPID_BOT_ID,
        name: 'Rapid Stress Bot',
        description: 'Dedicated bot for TC-07 10-turn rapid back-and-forth stress verification',
        avatar: 'pebble-4',
        color: '#8a6bb5',
        workspace: `./workspaces/${RAPID_BOT_ID}`,
        harness: HARNESS_ID,
        model: MODEL_ID,
        permissionMode: 'auto',
      },
      {
        id: HISTORY_BOT_ID,
        name: 'History Stress Bot',
        description: 'Dedicated bot seeded with 300 persisted messages for TC-08',
        avatar: 'pebble-3',
        color: '#6b9a72',
        workspace: `./workspaces/${HISTORY_BOT_ID}`,
        harness: HARNESS_ID,
        model: MODEL_ID,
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
  if (opts.webDir) {
    env.PEBBLE_WEB_DIST_DIR = opts.webDir;
  } else {
    delete env.PEBBLE_WEB_DIST_DIR;
  }

  const proc = spawn(opts.bin, ['serve', '-config', cfgPath], {
    cwd: sandboxDir,
    env,
    stdio: ['ignore', logStream, logStream],
  });

  const baseUrl = `http://127.0.0.1:${port}`;
  const deadline = Date.now() + 15000;
  while (Date.now() < deadline) {
    if (proc.exitCode !== null) {
      const tail = fs.existsSync(logPath) ? fs.readFileSync(logPath, 'utf8').slice(-2000) : '';
      throw new Error(`pebble serve exited prematurely (code=${proc.exitCode}):\n${tail}`);
    }
    try {
      const res = await fetch(`${baseUrl}/healthz`);
      if (res.ok) break;
    } catch {
      // retry
    }
    await sleep(100);
  }

  const cleanup = () => {
    try { proc.kill('SIGTERM'); } catch {}
    try { execFileSync('pkill', ['-TERM', '-f', sandboxDir], { stdio: 'ignore' }); } catch {}
    try { execFileSync('pkill', ['-KILL', '-f', sandboxDir], { stdio: 'ignore' }); } catch {}
    try { proc.kill('SIGKILL'); } catch {}
    try { fs.closeSync(logStream); } catch {}
    try { fs.rmSync(sandboxDir, { recursive: true, force: true }); } catch {}
  };

  return { proc, baseUrl, port, token, sandboxDir, logPath, cleanup };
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
      }, 45000);
      this.pending.set(id, {
        resolve: (val) => { clearTimeout(timer); resolve(val); },
        reject: (err) => { clearTimeout(timer); reject(err); },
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
      throw new Error(`Page eval error: ${res.exceptionDetails.text || JSON.stringify(res.exceptionDetails)}`);
    }
    return res.result?.value;
  }

  close() {
    try { this.ws?.close(); } catch {}
  }
}

async function launchBrowser(browserBin, headed) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pebble-rt-browser-'));
  const args = [
    ...(headed ? [] : ['--headless=new']),
    '--remote-debugging-port=0',
    '--disable-features=OverlayScrollbar',
    '--no-sandbox',
    ...(process.platform === 'darwin' ? ['--disable-frame-rate-limit'] : ['--disable-gpu']),
    '--disable-dev-shm-usage',
    '--disable-background-timer-throttling',
    '--disable-backgrounding-occluded-windows',
    '--disable-renderer-backgrounding',
    '--disable-background-networking',
    '--disable-sync',
    '--disable-crash-reporter',
    '--disable-breakpad',
    '--disable-extensions',
    '--disable-component-update',
    '--no-first-run',
    '--use-mock-keychain',
    '--password-store=basic',
    '--mute-audio',
    `--user-data-dir=${userDataDir}`,
    'about:blank',
  ];
  const env = { ...process.env };
  delete env.DBUS_SESSION_BUS_ADDRESS;
  const proc = spawn(browserBin, args, { stdio: ['ignore', 'pipe', 'pipe'], env });
  const debugUrl = await new Promise((resolve, reject) => {
    let stderr = '';
    const timer = setTimeout(() => {
      try { proc.kill('SIGKILL'); } catch {}
      reject(new Error(`Timed out launching browser (${browserBin}). stderr:\n${stderr}`));
    }, 30000);
    proc.stderr.on('data', (chunk) => {
      stderr += chunk.toString();
      const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) {
        clearTimeout(timer);
        resolve(m[1]);
      }
    });
    proc.on('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`Browser exited prematurely (${code}). stderr:\n${stderr}`));
    });
  });

  const debugPort = (debugUrl.match(/:(\d+)\//) || [])[1];
  const targets = await (await fetch(`http://127.0.0.1:${debugPort}/json/list`)).json();
  const pageTarget = targets.find((t) => t.type === 'page') || targets[0];
  if (!pageTarget?.webSocketDebuggerUrl) {
    throw new Error('Could not find CDP page target');
  }
  const cleanup = () => {
    try { proc.kill('SIGTERM'); } catch {}
    try { execFileSync('pkill', ['-KILL', '-f', userDataDir], { stdio: 'ignore' }); } catch {}
    try { proc.kill('SIGKILL'); } catch {}
    try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
  };
  return { proc, wsUrl: pageTarget.webSocketDebuggerUrl, cleanup };
}

async function waitForComposer(cdp, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const ready = await cdp.eval(`Boolean(document.querySelector('textarea[data-testid="chat.composer.input"], #input'))`);
    if (ready) return;
    await sleep(100);
  }
  throw new Error('Timed out waiting for chat composer textarea to mount');
}

async function saveScreenshot(cdp, opts, name) {
  if (!opts.keepScreenshots) return null;
  fs.mkdirSync(opts.outDir, { recursive: true });
  const filePath = path.join(opts.outDir, `${name}.png`);
  try {
    const shot = await cdp.send('Page.captureScreenshot', { format: 'png' });
    if (shot?.data) {
      fs.writeFileSync(filePath, Buffer.from(shot.data, 'base64'));
      return filePath;
    }
  } catch {
    // ignore
  }
  return null;
}

async function setViewport(cdp, width, height, mobile = false) {
  await cdp.send('Emulation.setDeviceMetricsOverride', {
    width,
    height,
    deviceScaleFactor: 1,
    mobile,
  });
  try {
    await cdp.send('Page.bringToFront');
  } catch {
    // ignore
  }
  await sleep(120);
}

async function openBotCleanly(cdp, baseUrl, botId, expectedTitleFragment = '') {
  try {
    await cdp.send('Page.bringToFront');
  } catch {
    // ignore
  }
  await cdp.send('Page.navigate', {
    url: `${baseUrl}/?bot_case=${encodeURIComponent(botId)}_${Date.now()}#/bot/${encodeURIComponent(botId)}?lang=zh-CN&theme=light`,
  });
  await waitForComposer(cdp);
  try {
    await cdp.send('Page.bringToFront');
  } catch {
    // ignore
  }
  const deadline = Date.now() + 10000;
  while (Date.now() < deadline) {
    const ready = await cdp.eval(`(() => {
      const hd = document.querySelector('.chat-hd');
      if (!hd) return false;
      if (document.body.innerText.includes('需要访问令牌')) return false;
      if (document.querySelector('.hello h2')?.textContent?.includes('还没有 Bot')) return false;
      const frag = ${JSON.stringify(expectedTitleFragment)};
      return !frag || Boolean(hd.textContent?.includes(frag));
    })()`);
    if (ready) break;
    await sleep(80);
  }
  await sleep(250);
}

async function loginAndOpenBot(cdp, baseUrl, token) {
  await cdp.send('Page.navigate', { url: `${baseUrl}/healthz` });
  await sleep(150);
  const ok = await cdp.eval(`(async () => {
    const r = await fetch('/api/login', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token: ${JSON.stringify(token)} }),
    });
    return r.ok;
  })()`);
  if (!ok) {
    throw new Error('POST /api/login failed inside browser');
  }
  await openBotCleanly(cdp, baseUrl, BOT_ID, 'Roundtrip Bot');
}

async function focusComposer(cdp) {
  const rect = await cdp.eval(`(() => {
    const el = document.querySelector('textarea[data-testid="chat.composer.input"], #input');
    if (!el) return null;
    el.focus();
    const r = el.getBoundingClientRect();
    return { x: r.left + r.width / 2, y: r.top + r.height / 2, height: r.height, value: el.value };
  })()`);
  if (!rect) throw new Error('Composer textarea not found');
  await cdp.send('Input.dispatchMouseEvent', { type: 'mousePressed', x: rect.x, y: rect.y, button: 'left', clickCount: 1 });
  await cdp.send('Input.dispatchMouseEvent', { type: 'mouseReleased', x: rect.x, y: rect.y, button: 'left', clickCount: 1 });
  await sleep(30);
  return rect;
}

async function insertText(cdp, text) {
  await cdp.send('Input.insertText', { text });
}

async function pressEnter(cdp, { shift = false } = {}) {
  const modifiers = shift ? 8 : 0;
  if (shift) {
    await cdp.send('Input.dispatchKeyEvent', {
      type: 'rawKeyDown',
      key: 'Enter',
      code: 'Enter',
      windowsVirtualKeyCode: 13,
      nativeVirtualKeyCode: 13,
      modifiers,
    });
    await cdp.send('Input.dispatchKeyEvent', {
      type: 'keyUp',
      key: 'Enter',
      code: 'Enter',
      windowsVirtualKeyCode: 13,
      nativeVirtualKeyCode: 13,
      modifiers,
    });
    await cdp.send('Input.insertText', { text: '\n' });
    return;
  }
  await cdp.send('Input.dispatchKeyEvent', {
    type: 'keyDown',
    key: 'Enter',
    code: 'Enter',
    windowsVirtualKeyCode: 13,
    nativeVirtualKeyCode: 13,
    modifiers,
    text: '\r',
  });
  await cdp.send('Input.dispatchKeyEvent', {
    type: 'keyUp',
    key: 'Enter',
    code: 'Enter',
    windowsVirtualKeyCode: 13,
    nativeVirtualKeyCode: 13,
    modifiers,
  });
}

async function clickSendButton(cdp) {
  const rect = await cdp.eval(`(() => {
    const btn = document.querySelector('[data-testid="chat.composer.send"], #sendBtn');
    if (!btn) return null;
    const r = btn.getBoundingClientRect();
    return { x: r.left + r.width / 2, y: r.top + r.height / 2, disabled: btn.disabled };
  })()`);
  if (!rect) throw new Error('Send button not found');
  await cdp.send('Input.dispatchMouseEvent', { type: 'mousePressed', x: rect.x, y: rect.y, button: 'left', clickCount: 1 });
  await cdp.send('Input.dispatchMouseEvent', { type: 'mouseReleased', x: rect.x, y: rect.y, button: 'left', clickCount: 1 });
}

async function typeAndSend(cdp, text, { viaClick = false } = {}) {
  await focusComposer(cdp);
  await insertText(cdp, text);
  await sleep(40);
  if (viaClick) {
    await clickSendButton(cdp);
  } else {
    await pressEnter(cdp);
  }
}

async function waitForPersistedAssistantCount(cdp, minCount, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const state = await cdp.eval(`(() => {
      const assistantCount = document.querySelectorAll('.msg.bot[data-msg-role="assistant"]').length;
      const hasLive = Boolean(document.querySelector('.live-turn-row, .live'));
      return { assistantCount, hasLive };
    })()`);
    if (state.assistantCount >= minCount && !state.hasLive) {
      return state;
    }
    await sleep(60);
  }
  const diag = await cdp.eval(`(() => ({
    url: location.href,
    assistantCount: document.querySelectorAll('.msg.bot[data-msg-role="assistant"]').length,
    userCount: document.querySelectorAll('.msg.me[data-msg-role="user"]').length,
    hasLive: Boolean(document.querySelector('.live-turn-row, .live')),
    liveText: (document.querySelector('.live-turn-row')?.innerText || '').slice(0, 200),
    errText: (document.querySelector('.err-row, .toast, [role="alert"]')?.innerText || '').slice(0, 200),
    taVal: (document.querySelector('textarea[data-testid="chat.composer.input"], #input')?.value || '').slice(0, 100),
    sendDisabled: Boolean(document.querySelector('[data-testid="chat.composer.send"], #sendBtn')?.disabled),
    bodyPreview: (document.body.innerText || '').slice(0, 240),
  }))()`);
  throw new Error(`Timed out waiting for persisted assistant count >= ${minCount}: ${JSON.stringify(diag)}`);
}

async function waitForAssistantMarkerSettled(cdp, marker, timeoutMs = 20000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const done = await cdp.eval(`(() => {
      const hasLive = Boolean(document.querySelector('.live-turn-row, .live'));
      if (hasLive) return false;
      const bots = Array.from(document.querySelectorAll('.msg.bot[data-msg-role="assistant"]'));
      return bots.some((el) => (el.textContent || '').includes(${JSON.stringify(marker)}));
    })()`);
    if (done) return true;
    await sleep(50);
  }
  throw new Error(`Timed out waiting for assistant marker ${JSON.stringify(marker)} to persist`);
}

async function waitForLiveProseChars(cdp, minChars, timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const len = await cdp.eval(`(() => {
      const bodies = Array.from(document.querySelectorAll('.live-tl-prose-bubble .live-prose-body'));
      return bodies.reduce((acc, el) => acc + (el.textContent || '').trim().length, 0);
    })()`);
    if (len >= minChars) return len;
    await sleep(40);
  }
  throw new Error(`Timed out waiting for live prose >= ${minChars} chars: ${JSON.stringify(await cdp.eval(`(() => ({
    url: location.href,
    header: (document.querySelector('.chat-hd')?.textContent || '').trim().slice(0, 80),
    hasLive: Boolean(document.querySelector('.live-turn-row, .live')),
    liveText: (document.querySelector('.live-turn-row')?.innerText || '').slice(0, 200),
    errText: (document.querySelector('.err-row, .toast, [role="alert"]')?.innerText || '').slice(0, 200),
    taVal: (document.querySelector('textarea[data-testid="chat.composer.input"], #input')?.value || '').slice(0, 100),
    sendDisabled: Boolean(document.querySelector('[data-testid="chat.composer.send"], #sendBtn')?.disabled),
    hasSeed: Boolean(document.querySelector('.msg[data-mid^="seed-"]')),
    virtCount: document.querySelectorAll('.chat-virt-item').length,
    msgCount: document.querySelectorAll('.msg[data-mid]').length,
    lastMsg: (Array.from(document.querySelectorAll('.msg[data-mid]')).pop()?.innerText || '').slice(0, 160),
    scrollInfo: (() => { const sc = document.querySelector('#scroll, .scroll'); return sc ? { top: sc.scrollTop, h: sc.scrollHeight, ch: sc.clientHeight } : null; })(),
  }))()`))}`);
}

let activeTelemetryConfig = {
  runId: '',
  telemetryOut: '',
  perfOnly: false,
  scenario: '',
};

function appendTelemetryJsonl(filePath, records) {
  if (!filePath || !Array.isArray(records) || records.length === 0) return;
  fs.mkdirSync(path.dirname(filePath), { recursive: true });
  const content = records.map((r) => JSON.stringify(r)).join('\n') + '\n';
  fs.appendFileSync(filePath, content, 'utf8');
}

function buildStreamlabRecords(raw, { platform = 'web', scenario = '', runId = '' } = {}) {
  const records = [];
  const frameSamples = Array.isArray(raw.frameSamples) ? raw.frameSamples : [];
  for (const f of frameSamples) {
    records.push({
      schema: 'pebble.streamlab.v1',
      platform,
      scenario,
      runId,
      tsMonoMs: round2(f.tsMonoMs),
      kind: 'frame',
      frameDeltaMs: round2(f.frameDeltaMs),
      liveChars: Number(f.liveChars) || 0,
      liveCharGain: Number(f.liveCharGain) || 0,
      liveBubbleHeightPx: round2(f.liveBubbleHeightPx || 0),
      anchorId: String(f.anchorId || ''),
      anchorTopPx: round2(f.anchorTopPx || 0),
      anchorDriftPx: round2(f.anchorDriftPx || 0),
      duplicate: Boolean(f.duplicate),
      blankAfterLive: Boolean(f.blankAfterLive),
      longTaskMs: 0,
      meta: {},
    });
  }
  const longTasks = Array.isArray(raw.longTasks) ? raw.longTasks : [];
  for (const lt of longTasks) {
    records.push({
      schema: 'pebble.streamlab.v1',
      platform,
      scenario,
      runId,
      tsMonoMs: round2(lt.startTime),
      kind: 'longtask',
      frameDeltaMs: 0,
      liveChars: 0,
      liveCharGain: 0,
      liveBubbleHeightPx: 0,
      anchorId: '',
      anchorTopPx: 0,
      anchorDriftPx: 0,
      duplicate: false,
      blankAfterLive: false,
      longTaskMs: round2(lt.duration),
      meta: lt.name ? { name: String(lt.name) } : {},
    });
  }
  return records;
}

async function startProbe(cdp, {
  trackUserId = null,
  trackAnchorId = null,
  echoMarker = null,
  perfOnly = activeTelemetryConfig.perfOnly,
  recordSamples = Boolean(activeTelemetryConfig.telemetryOut),
  scenario = activeTelemetryConfig.scenario,
  runId = activeTelemetryConfig.runId,
} = {}) {
  await cdp.eval(`(() => {
    if (window.__rtProbeRaf) cancelAnimationFrame(window.__rtProbeRaf);
    if (window.__rtProbeLongTaskObserver) {
      try { window.__rtProbeLongTaskObserver.disconnect(); } catch {}
      window.__rtProbeLongTaskObserver = null;
    }
    const perfOnly = ${JSON.stringify(Boolean(perfOnly))};
    const recordSamples = ${JSON.stringify(Boolean(recordSamples))};
    const s = {
      running: true,
      perfOnly,
      recordSamples,
      scenario: ${JSON.stringify(String(scenario || ''))},
      runId: ${JSON.stringify(String(runId || ''))},
      startTs: 0,
      lastTs: 0,
      totalFrames: 0,
      frameDeltas: [],
      frameSamples: [],
      longTaskSupported: false,
      longTaskCount: 0,
      maxLongTaskMs: 0,
      longTasks: [],
      textProgressFrames: 0,
      lastLiveTextLen: -1,
      lastRawLiveLen: -1,
      maxSingleFrameCharGain: 0,
      maxLiveTextLen: 0,
      proseRegressions: 0,
      domTextContractions: 0,
      duplicateFrames: 0,
      blankAfterLiveFrames: 0,
      sawLiveProse: false,
      sawEchoInLive: false,
      maxHeightJumpPx: 0,
      lastActiveHeight: -1,
      maxHandoffReverseSnapPx: 0,
      maxMidTurnCollapseSnapPx: 0,
      prevTrackedTop: null,
      trackedTopHistory: [],
      headerClipViolations: 0,
      composerOcclusionFrames: 0,
      overflowViolations: 0,
      siblingOverlapViolations: 0,
      anchorDriftMaxPx: 0,
      anchorInitialTop: null,
    };
    const trackUserId = ${JSON.stringify(trackUserId)};
    const trackAnchorId = ${JSON.stringify(trackAnchorId)};
    const echoMarker = ${JSON.stringify(echoMarker)};
    window.__rtProbeState = s;

    if (typeof PerformanceObserver === 'function') {
      try {
        const obs = new PerformanceObserver((list) => {
          for (const entry of list.getEntries()) {
            const dur = Number(entry.duration) || 0;
            s.longTaskCount += 1;
            if (dur > s.maxLongTaskMs) s.maxLongTaskMs = dur;
            if (s.recordSamples) {
              s.longTasks.push({
                startTime: Number(entry.startTime) || 0,
                duration: dur,
                name: entry.name || '',
              });
            }
          }
        });
        obs.observe({ type: 'longtask', buffered: true });
        s.longTaskSupported = true;
        window.__rtProbeLongTaskObserver = obs;
      } catch {
        s.longTaskSupported = false;
      }
    }

    const step = (ts) => {
      if (!s.running) return;
      if (s.startTs === 0) s.startTs = ts;
      const frameDelta = s.lastTs > 0 ? ts - s.lastTs : 0;
      if (s.lastTs > 0) s.frameDeltas.push(frameDelta);
      s.lastTs = ts;
      s.totalFrames += 1;

      if (s.perfOnly) {
        if (s.recordSamples && frameDelta > 0) {
          s.frameSamples.push({
            tsMonoMs: ts,
            frameDeltaMs: frameDelta,
            liveChars: 0,
            liveCharGain: 0,
            liveBubbleHeightPx: 0,
            anchorId: '',
            anchorTopPx: 0,
            anchorDriftPx: 0,
            duplicate: false,
            blankAfterLive: false,
          });
        }
        window.__rtProbeRaf = requestAnimationFrame(step);
        return;
      }

      const liveRow = document.querySelector('.live-turn-row');
      const liveBodies = Array.from(document.querySelectorAll('.live-tl-prose-bubble .live-prose-body'));
      const liveText = liveBodies.map((el) => (el.textContent || '').trim()).join('\\n');
      const liveLen = liveText.length;
      const rawBubbles = Array.from(document.querySelectorAll('.live-tl-prose-bubble[data-displayed-chars]'));
      const rawLiveLen = rawBubbles.length > 0
        ? rawBubbles.reduce((acc, el) => {
            const n = Number(el.getAttribute('data-displayed-chars'));
            return acc + (Number.isFinite(n) && n >= 0 ? n : 0);
          }, 0)
        : liveLen;

      const persistedEls = Array.from(document.querySelectorAll('.msg.bot[data-msg-role="assistant"]'));
      const persistedTexts = persistedEls.map((el) => (el.textContent || '').trim());

      let frameCharGain = 0;
      let frameDuplicate = false;
      let frameBlankAfterLive = false;
      let frameBubbleHeightPx = 0;
      let frameAnchorTopPx = 0;
      let frameAnchorDriftPx = 0;

      if (liveLen > 0) {
        s.sawLiveProse = true;
        const activeBubbleBody = document.querySelector('.live-tl-prose-bubble.is-active .live-prose-body');
        if (s.lastLiveTextLen >= 0) {
          if (liveLen > s.lastLiveTextLen) {
            s.textProgressFrames += 1;
            const gain = liveLen - s.lastLiveTextLen;
            frameCharGain = gain;
            if (gain > s.maxSingleFrameCharGain) s.maxSingleFrameCharGain = gain;
          } else if (liveLen < s.lastLiveTextLen) {
            // DOM textContent contraction (e.g. Markdown syntax closing strips markers)
            if (activeBubbleBody && liveLen < s.lastLiveTextLen - 2) {
              s.domTextContractions += 1;
            }
          }
        }
        if (s.lastRawLiveLen >= 0 && rawLiveLen < s.lastRawLiveLen - 2 && activeBubbleBody) {
          // True drip cursor regression on an active live bubble
          s.proseRegressions += 1;
        }
        s.lastLiveTextLen = liveLen;
        s.lastRawLiveLen = rawLiveLen;
        if (liveLen > s.maxLiveTextLen) s.maxLiveTextLen = liveLen;
      } else {
        // Reset baseline on live turn unmount / cross-turn transition
        s.lastLiveTextLen = -1;
        s.lastRawLiveLen = -1;
      }

      if (echoMarker) {
        const inLive = liveText.includes(echoMarker);
        const inPersisted = persistedTexts.some((t) => t.includes(echoMarker));
        if (inLive) s.sawEchoInLive = true;
        if (inLive && inPersisted) {
          s.duplicateFrames += 1;
          frameDuplicate = true;
        }
        if (s.sawEchoInLive && !inLive && !inPersisted) {
          s.blankAfterLiveFrames += 1;
          frameBlankAfterLive = true;
        }
      }

      const activeBubble = document.querySelector('.live-tl-prose-bubble.is-active')
        || document.querySelector('.live-tl-prose-bubble');
      if (activeBubble) {
        const h = activeBubble.getBoundingClientRect().height;
        frameBubbleHeightPx = h;
        if (s.lastActiveHeight >= 0 && h > s.lastActiveHeight) {
          const jump = h - s.lastActiveHeight;
          if (jump > s.maxHeightJumpPx) s.maxHeightJumpPx = jump;
        }
        s.lastActiveHeight = h;
      }

      if (trackUserId) {
        const uEl = document.querySelector('[data-mid="' + CSS.escape(trackUserId) + '"]');
        if (uEl) {
          const top = uEl.getBoundingClientRect().top;
          if (s.prevTrackedTop !== null) {
            const delta = top - s.prevTrackedTop;
            if (delta > 0) {
              if (delta > 8 && s.trackedTopHistory.length < 16) {
                const scEl = document.querySelector('#scroll, .scroll');
                s.trackedTopHistory.push({
                  frame: s.totalFrames,
                  delta: Math.round(delta * 10) / 10,
                  prevTop: Math.round(s.prevTrackedTop * 10) / 10,
                  top: Math.round(top * 10) / 10,
                  scrollTop: scEl ? Math.round(scEl.scrollTop) : -1,
                  scrollHeight: scEl ? Math.round(scEl.scrollHeight) : -1,
                  hasLive: Boolean(liveRow),
                  liveH: liveRow ? Math.round(liveRow.getBoundingClientRect().height) : 0,
                  prevRows: s.prevRowSummary || [],
                  curRows: Array.from(document.querySelectorAll('.msg.me, .msg.bot, .live-turn-row')).map((e) => e.className.replace(/\s+/g, '.') + '=' + Math.round(e.getBoundingClientRect().height)),
                  liveLen,
                  persistedCount: persistedEls.length,
                  sawEchoInLive: s.sawEchoInLive,
                });
              }
              if (s.sawEchoInLive) {
                if (delta > s.maxHandoffReverseSnapPx) s.maxHandoffReverseSnapPx = delta;
              } else {
                if (delta > s.maxMidTurnCollapseSnapPx) s.maxMidTurnCollapseSnapPx = delta;
              }
            }
          }
          s.prevTrackedTop = top;
          s.prevRowSummary = Array.from(document.querySelectorAll('.msg.me, .msg.bot, .live-turn-row')).map((e) => e.className.replace(/\s+/g, '.') + '=' + Math.round(e.getBoundingClientRect().height));
        }
      }

      if (trackAnchorId) {
        const aEl = document.querySelector('[data-mid="' + CSS.escape(trackAnchorId) + '"]');
        if (aEl) {
          const top = aEl.getBoundingClientRect().top;
          frameAnchorTopPx = top;
          if (s.anchorInitialTop === null) s.anchorInitialTop = top;
          const drift = Math.abs(top - s.anchorInitialTop);
          frameAnchorDriftPx = drift;
          if (drift > s.anchorDriftMaxPx) s.anchorDriftMaxPx = drift;
        }
      }

      const sc = document.querySelector('#scroll, .scroll');
      const hd = document.querySelector('.chat-hd');
      const cw = document.querySelector('.composer-wrap');
      if (sc && cw) {
        const scRect = sc.getBoundingClientRect();
        const cwRect = cw.getBoundingClientRect();
        const docOverflow = document.documentElement.scrollWidth > window.innerWidth + 1;
        if (docOverflow) s.overflowViolations += 1;

        if (hd) {
          const hdRect = hd.getBoundingClientRect();
          const thread = document.querySelector('#thread, .thread');
          if (thread && thread.scrollHeight <= sc.clientHeight + 2) {
            const firstMsg = document.querySelector('.msg');
            if (firstMsg && firstMsg.getBoundingClientRect().top < hdRect.bottom - 2) {
              s.headerClipViolations += 1;
            }
          }
        }

        const rows = Array.from(document.querySelectorAll('.msg.me, .msg.bot, .live-turn-row'))
          .filter((el) => el.getBoundingClientRect().height > 0);
        for (let i = 1; i < rows.length; i++) {
          const prev = rows[i - 1].getBoundingClientRect();
          const curr = rows[i].getBoundingClientRect();
          if (curr.top < prev.bottom - 2) {
            s.siblingOverlapViolations += 1;
          }
        }
      }

      if (s.recordSamples && frameDelta > 0) {
        s.frameSamples.push({
          tsMonoMs: ts,
          frameDeltaMs: frameDelta,
          liveChars: liveLen,
          liveCharGain: frameCharGain,
          liveBubbleHeightPx: frameBubbleHeightPx,
          anchorId: trackAnchorId || '',
          anchorTopPx: frameAnchorTopPx,
          anchorDriftPx: frameAnchorDriftPx,
          duplicate: frameDuplicate,
          blankAfterLive: frameBlankAfterLive,
        });
      }

      window.__rtProbeRaf = requestAnimationFrame(step);
    };
    window.__rtProbeRaf = requestAnimationFrame(step);
  })()`);
}

async function stopProbe(cdp, {
  scenario = '',
  runId = '',
  telemetryOut = activeTelemetryConfig.telemetryOut,
} = {}) {
  const raw = await cdp.eval(`(() => {
    const s = window.__rtProbeState;
    if (s) s.running = false;
    if (window.__rtProbeRaf) {
      cancelAnimationFrame(window.__rtProbeRaf);
      window.__rtProbeRaf = 0;
    }
    if (window.__rtProbeLongTaskObserver) {
      try {
        const pending = window.__rtProbeLongTaskObserver.takeRecords ? window.__rtProbeLongTaskObserver.takeRecords() : [];
        if (s && Array.isArray(pending)) {
          for (const entry of pending) {
            const dur = Number(entry.duration) || 0;
            s.longTaskCount += 1;
            if (dur > s.maxLongTaskMs) s.maxLongTaskMs = dur;
            if (s.recordSamples) {
              s.longTasks.push({
                startTime: Number(entry.startTime) || 0,
                duration: dur,
                name: entry.name || '',
              });
            }
          }
        }
      } catch {}
      try { window.__rtProbeLongTaskObserver.disconnect(); } catch {}
      window.__rtProbeLongTaskObserver = null;
    }
    return s || null;
  })()`);
  if (!raw) return null;
  const resolvedScenario = scenario || raw.scenario || activeTelemetryConfig.scenario || '';
  const resolvedRunId = runId || raw.runId || activeTelemetryConfig.runId || '';
  if (telemetryOut && raw.recordSamples) {
    const records = buildStreamlabRecords(raw, {
      platform: 'web',
      scenario: resolvedScenario,
      runId: resolvedRunId,
    });
    appendTelemetryJsonl(telemetryOut, records);
  }
  const durationMs = Math.max(0, raw.lastTs - raw.startTs);
  const frameDeltas = Array.isArray(raw.frameDeltas) ? raw.frameDeltas : [];
  const effectiveFps = durationMs > 0 ? raw.totalFrames / (durationMs / 1000) : 0;
  return {
    durationMs: round2(durationMs),
    totalFrames: raw.totalFrames,
    effectiveFps: round2(effectiveFps),
    p95FrameMs: round2(percentile(frameDeltas, 95)),
    maxFrameMs: round2(frameDeltas.length ? Math.max(...frameDeltas) : 0),
    droppedFrames: frameDeltas.filter((d) => d > 50).length,
    longTaskCount: Number(raw.longTaskCount) || 0,
    maxLongTaskMs: round2(raw.maxLongTaskMs || 0),
    longTaskSupported: Boolean(raw.longTaskSupported),
    perfOnly: Boolean(raw.perfOnly),
    textProgressFrames: raw.textProgressFrames,
    maxSingleFrameCharGain: raw.maxSingleFrameCharGain,
    maxLiveTextLen: raw.maxLiveTextLen,
    proseRegressions: raw.proseRegressions,
    domTextContractions: raw.domTextContractions || 0,
    duplicateFrames: raw.duplicateFrames,
    blankAfterLiveFrames: raw.blankAfterLiveFrames,
    maxHeightJumpPx: round2(raw.maxHeightJumpPx),
    maxHandoffReverseSnapPx: round2(raw.maxHandoffReverseSnapPx),
    maxMidTurnCollapseSnapPx: round2(raw.maxMidTurnCollapseSnapPx || 0),
    snapEvents: raw.trackedTopHistory || [],
    headerClipViolations: raw.headerClipViolations,
    overflowViolations: raw.overflowViolations,
    siblingOverlapViolations: raw.siblingOverlapViolations,
    anchorDriftMaxPx: round2(raw.anchorDriftMaxPx),
  };
}

async function checkSettledGeometry(cdp) {
  return cdp.eval(`(() => {
    const sc = document.querySelector('#scroll, .scroll');
    const hd = document.querySelector('.chat-hd');
    const cw = document.querySelector('.composer-wrap');
    const thread = document.querySelector('#thread, .thread');
    const rows = Array.from(document.querySelectorAll('.msg.me, .msg.bot, .live-turn-row'))
      .filter((el) => el.getBoundingClientRect().height > 0);
    const lastRow = rows.length ? rows[rows.length - 1] : null;
    const firstRow = rows.length ? rows[0] : null;
    const cwRect = cw ? cw.getBoundingClientRect() : null;
    const hdRect = hd ? hd.getBoundingClientRect() : null;
    const lastRect = lastRow ? lastRow.getBoundingClientRect() : null;
    const firstRect = firstRow ? firstRow.getBoundingClientRect() : null;
    const composerEl = document.querySelector('.composer');
    const compBoxRect = composerEl ? composerEl.getBoundingClientRect() : cwRect;
    const contentFits = Boolean(sc && thread && thread.scrollHeight <= sc.clientHeight + 2);
    const distFromBottom = sc ? sc.scrollHeight - sc.scrollTop - sc.clientHeight : 0;
    let overlapCount = 0;
    for (let i = 1; i < rows.length; i++) {
      const prev = rows[i - 1].getBoundingClientRect();
      const curr = rows[i].getBoundingClientRect();
      if (curr.top < prev.bottom - 2) overlapCount++;
    }
    return {
      docScrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
      horizontalOverflowPx: Math.max(0, document.documentElement.scrollWidth - window.innerWidth),
      contentFits,
      distFromBottom: Math.round(distFromBottom),
      headerBottom: hdRect ? Math.round(hdRect.bottom * 10) / 10 : null,
      firstRowTop: firstRect ? Math.round(firstRect.top * 10) / 10 : null,
      lastRowBottom: lastRect ? Math.round(lastRect.bottom * 10) / 10 : null,
      composerTop: compBoxRect ? Math.round(compBoxRect.top * 10) / 10 : null,
      composerOcclusionPx: (lastRect && compBoxRect) ? Math.round((lastRect.bottom - compBoxRect.top) * 10) / 10 : 0,
      overlapCount,
      rowCount: rows.length,
      composerWrapH: cwRect ? Math.round(cwRect.height * 10) / 10 : null,
      composerHVar: (() => { const col = document.querySelector('.chat-col'); return col ? getComputedStyle(col).getPropertyValue('--composer-h').trim() : ''; })(),
      threadPaddingBottom: thread ? getComputedStyle(thread).paddingBottom : '',
    };
  })()`);
}

async function runCaseTC01(cdp, baseUrl, opts) {
  const failures = [];
  await setViewport(cdp, 1440, 900, false);

  const baselineCount = await cdp.eval(`document.querySelectorAll('.msg.bot[data-msg-role="assistant"]').length`);
  await startProbe(cdp, { echoMarker: '[TURN_1_ECHO:' });

  const t1Prompt = '[SCENARIO:NORMAL] 第一轮测试：检查发送与流式落库';
  const beforeSend = Date.now();
  await typeAndSend(cdp, t1Prompt);

  // Optimistic user bubble within 200ms + composer cleared
  let optimisticOk = false;
  let composerCleared = false;
  while (Date.now() - beforeSend < 600) {
    const st = await cdp.eval(`(() => {
      const ta = document.querySelector('textarea[data-testid="chat.composer.input"], #input');
      const users = Array.from(document.querySelectorAll('.msg.me[data-msg-role="user"]'));
      const last = users.length ? users[users.length - 1] : null;
      return {
        val: ta ? ta.value : '',
        lastMid: last ? last.getAttribute('data-mid') : '',
        lastText: last ? (last.textContent || '') : '',
      };
    })()`);
    if (st.lastText.includes('第一轮测试')) optimisticOk = true;
    if (st.val === '') composerCleared = true;
    if (optimisticOk && composerCleared) break;
    await sleep(25);
  }
  const optimisticMs = Date.now() - beforeSend;
  if (!optimisticOk) failures.push('Turn 1 optimistic user bubble did not render promptly');
  if (!composerCleared) failures.push('Composer value did not clear after Turn 1 Enter');

  await waitForPersistedAssistantCount(cdp, baselineCount + 1, 15000);
  const t1Metrics = await stopProbe(cdp);

  // Capture Turn 1 user message id to track reverse snap-back during Turn 2
  const t1UserId = await cdp.eval(`(() => {
    const users = Array.from(document.querySelectorAll('.msg.me[data-msg-role="user"]'));
    return users.length ? users[users.length - 1].getAttribute('data-mid') : null;
  })()`);

  await startProbe(cdp, { trackUserId: t1UserId, echoMarker: '[TURN_2_ECHO:' });
  await typeAndSend(cdp, '[SCENARIO:NORMAL] 第二轮追问：检查连续对话布局稳定性');
  await waitForPersistedAssistantCount(cdp, baselineCount + 2, 15000);
  const t2Metrics = await stopProbe(cdp);

  const apiCheck = await cdp.eval(`(async () => {
    const r = await fetch('/api/bots/${BOT_ID}/messages');
    if (!r.ok) return { ok: false, status: r.status };
    const d = await r.json();
    const list = Array.isArray(d.messages) ? d.messages : Array.isArray(d) ? d : [];
    const texts = list.map((m) => m.text || '');
    return {
      ok: true,
      count: list.length,
      hasTurn1Echo: texts.some((t) => t.includes('[TURN_1_ECHO:')),
      hasTurn2Echo: texts.some((t) => t.includes('[TURN_2_ECHO:')),
    };
  })()`);

  if (!apiCheck.ok) failures.push(`/api/bots/${BOT_ID}/messages failed with status ${apiCheck.status}`);
  if (!apiCheck.hasTurn1Echo) failures.push('Turn 1 reply missing [TURN_1_ECHO: in persisted API messages');
  if (!apiCheck.hasTurn2Echo) failures.push('Turn 2 reply missing [TURN_2_ECHO: in persisted API messages');
  if ((t1Metrics?.duplicateFrames || 0) > 0) failures.push(`Turn 1 had ${t1Metrics.duplicateFrames} duplicate live+persisted frames`);
  if ((t2Metrics?.duplicateFrames || 0) > 0) failures.push(`Turn 2 had ${t2Metrics.duplicateFrames} duplicate live+persisted frames`);
  if ((t1Metrics?.blankAfterLiveFrames || 0) > 0) failures.push(`Turn 1 had ${t1Metrics.blankAfterLiveFrames} blank frames after live prose`);
  if ((t2Metrics?.blankAfterLiveFrames || 0) > 0) failures.push(`Turn 2 had ${t2Metrics.blankAfterLiveFrames} blank frames after live prose`);
  if ((t2Metrics?.maxHandoffReverseSnapPx || 0) > 48) {
    failures.push(`Turn 1 user bubble commit-handoff snapped by ${t2Metrics.maxHandoffReverseSnapPx}px (> 48px)`);
  }
  if (opts.strictThoughtCollapse && (t2Metrics?.maxMidTurnCollapseSnapPx || 0) > 12) {
    failures.push(`Turn 1 user bubble mid-turn thought collapse snapped by ${t2Metrics.maxMidTurnCollapseSnapPx}px (> 12px)`);
  }

  await saveScreenshot(cdp, opts, 'tc01-after-turn2');
  return {
    id: 'TC-01',
    name: '标准多轮来回交互与落库切换零跳变',
    passed: failures.length === 0,
    optimisticMs,
    t1Metrics,
    t2Metrics,
    apiCheck,
    failures,
  };
}

async function runCaseTC02(cdp, opts) {
  const failures = [];
  const viewports = [
    { name: 'desktop', width: 1440, height: 900, mobile: false },
    { name: 'win-app', width: 1100, height: 760, mobile: false },
    { name: 'mobile', width: 390, height: 844, mobile: true },
  ];
  const results = [];

  for (const vp of viewports) {
    await setViewport(cdp, vp.width, vp.height, vp.mobile);
    const baseline = await cdp.eval(`document.querySelectorAll('.msg.bot[data-msg-role="assistant"]').length`);
    await startProbe(cdp);

    if (vp.name === 'desktop') {
      await typeAndSend(cdp, '[SCENARIO:MULTI_SEGMENT] 多段流式与表格检查');
    } else if (vp.name === 'win-app') {
      await typeAndSend(cdp, '[SCENARIO:TALL_OVERFLOW] 长回复跨视口溢出与遮挡检查');
    } else {
      await typeAndSend(cdp, '[SCENARIO:NORMAL] 移动端短追问检查');
    }
    await waitForPersistedAssistantCount(cdp, baseline + 1, 20000);
    await sleep(260);
    const probe = await stopProbe(cdp);
    const geo = await checkSettledGeometry(cdp);

    const vpFailures = [];
    if (geo.horizontalOverflowPx > 1) vpFailures.push(`${vp.name}: horizontal overflow ${geo.horizontalOverflowPx}px`);
    if (geo.overlapCount > 0) vpFailures.push(`${vp.name}: ${geo.overlapCount} overlapping sibling rows`);
    if (geo.contentFits && geo.headerBottom !== null && geo.firstRowTop !== null && geo.firstRowTop < geo.headerBottom - 2) {
      vpFailures.push(`${vp.name}: header clips first message (top=${geo.firstRowTop} < headerBottom=${geo.headerBottom})`);
    }
    if (geo.distFromBottom < 96 && geo.composerOcclusionPx > 6) {
      vpFailures.push(`${vp.name}: last message occluded by composer by ${geo.composerOcclusionPx}px (> 6px)`);
    }
    if ((probe?.overflowViolations || 0) > 0) vpFailures.push(`${vp.name}: ${probe.overflowViolations} frames with horizontal overflow`);
    if ((probe?.siblingOverlapViolations || 0) > 0) vpFailures.push(`${vp.name}: ${probe.siblingOverlapViolations} frames with sibling overlap`);

    failures.push(...vpFailures);
    results.push({ viewport: vp.name, geo, probe, passed: vpFailures.length === 0 });
    await saveScreenshot(cdp, opts, `tc02-${vp.name}`);
  }

  return {
    id: 'TC-02',
    name: '多段流式与跨视口防“文字顶上去”几何审计',
    passed: failures.length === 0,
    results,
    failures,
  };
}

async function runCaseTC03(cdp, opts) {
  const failures = [];
  await setViewport(cdp, 1440, 900, false);
  const baseline = await cdp.eval(`document.querySelectorAll('.msg.bot[data-msg-role="assistant"]').length`);

  await startProbe(cdp);
  await typeAndSend(cdp, '[SCENARIO:BURST_STALL] 突发流量与停顿流畅度测试');
  await waitForPersistedAssistantCount(cdp, baseline + 1, 20000);
  await sleep(180);
  const metrics = await stopProbe(cdp);

  const maxGainRatio = metrics && metrics.maxLiveTextLen > 0
    ? round2(metrics.maxSingleFrameCharGain / metrics.maxLiveTextLen)
    : 0;

  if (!metrics) {
    failures.push('No probe metrics captured');
  } else {
    if (metrics.effectiveFps < opts.minFps) {
      failures.push(`effectiveFps ${metrics.effectiveFps} < ${opts.minFps}`);
    }
    if (metrics.maxFrameMs > 220) {
      failures.push(`maxFrameMs ${metrics.maxFrameMs}ms > 220ms`);
    }
    if (metrics.p95FrameMs > 55) {
      failures.push(`p95FrameMs ${metrics.p95FrameMs}ms > 55ms`);
    }
    if (!opts.perfOnly && metrics.textProgressFrames < 8) {
      failures.push(`textProgressFrames ${metrics.textProgressFrames} < 8`);
    }
    if (metrics.maxLiveTextLen > 0 && maxGainRatio >= 0.75) {
      failures.push(`maxSingleFrameCharGainRatio ${maxGainRatio} >= 0.75 (burst popped in 1 frame)`);
    }
    if (metrics.proseRegressions > 0) {
      failures.push(`proseRegressions ${metrics.proseRegressions} > 0`);
    }
  }

  await saveScreenshot(cdp, opts, 'tc03-burst-stall');
  return {
    id: 'TC-03',
    name: '流式文字弹出流畅度与主线程防卡顿审计',
    passed: failures.length === 0,
    metrics: { ...metrics, maxSingleFrameCharGainRatio: maxGainRatio },
    failures,
  };
}

async function runCaseTC04(cdp, opts) {
  const failures = [];
  await setViewport(cdp, 1440, 900, false);
  const baseline = await cdp.eval(`document.querySelectorAll('.msg.bot[data-msg-role="assistant"]').length`);

  await typeAndSend(cdp, '[SCENARIO:SLOW_STREAM] 慢速流式测试并发打字草稿保护');
  await waitForLiveProseChars(cdp, 30, 12000);

  // Focus composer and type draft chunks while SSE continues streaming
  await focusComposer(cdp);
  const draftChunks = ['并发草稿：', 'Mid-stream ', 'draft ', '检查不丢字 ', '12345'];
  const expectedDraft = draftChunks.join('');
  let maxInputLatencyMs = 0;

  for (const part of draftChunks) {
    const t0 = Date.now();
    await insertText(cdp, part);
    await sleep(60);
    const lat = Date.now() - t0;
    if (lat > maxInputLatencyMs) maxInputLatencyMs = lat;
  }

  const midCheck = await cdp.eval(`(() => {
    const ta = document.querySelector('textarea[data-testid="chat.composer.input"], #input');
    return {
      value: ta ? ta.value : '',
      selectionStart: ta ? ta.selectionStart : -1,
      focused: document.activeElement === ta,
    };
  })()`);

  if (midCheck.value !== expectedDraft) {
    failures.push(`Mid-stream draft corrupted: got=${JSON.stringify(midCheck.value)} want=${JSON.stringify(expectedDraft)}`);
  }
  if (!midCheck.focused) {
    failures.push('Composer lost focus during active SSE streaming');
  }

  // Wait for Turn 1 to finish committing and verify draft is STILL 100% preserved
  await waitForPersistedAssistantCount(cdp, baseline + 1, 20000);
  await sleep(120);
  const postCommitCheck = await cdp.eval(`(() => {
    const ta = document.querySelector('textarea[data-testid="chat.composer.input"], #input');
    return {
      value: ta ? ta.value : '',
      selectionStart: ta ? ta.selectionStart : -1,
      focused: document.activeElement === ta,
    };
  })()`);

  if (postCommitCheck.value !== expectedDraft) {
    failures.push(`Post-commit draft wiped/corrupted: got=${JSON.stringify(postCommitCheck.value)} want=${JSON.stringify(expectedDraft)}`);
  }

  // Immediately send Turn 2 draft via Enter
  await pressEnter(cdp);
  await waitForPersistedAssistantCount(cdp, baseline + 2, 20000);
  await saveScreenshot(cdp, opts, 'tc04-draft-isolation');

  return {
    id: 'TC-04',
    name: 'AI 回吐中并发打字草稿保护与毫秒级连发',
    passed: failures.length === 0,
    maxInputLatencyMs,
    midCheck,
    postCommitCheck,
    failures,
  };
}

async function runCaseTC05(cdp, opts) {
  const failures = [];
  await setViewport(cdp, 1440, 900, false);
  const baseline = await cdp.eval(`document.querySelectorAll('.msg.bot[data-msg-role="assistant"]').length`);

  await typeAndSend(cdp, '[SCENARIO:SLOW_STREAM] 上滑阅读历史消息锚点锁定测试');
  await waitForLiveProseChars(cdp, 40, 12000);

  // Scroll up ~260px inside #scroll using real user mouseWheel events
  const scCenter = await cdp.eval(`(() => {
    const sc = document.querySelector('#scroll, .scroll');
    if (!sc) return null;
    const r = sc.getBoundingClientRect();
    const maxScroll = Math.max(0, sc.scrollHeight - sc.clientHeight);
    return { x: r.left + r.width / 2, y: r.top + r.height / 2, maxScroll, beforeTop: sc.scrollTop };
  })()`);
  if (!scCenter || scCenter.maxScroll < 120) {
    failures.push(`Could not establish scroll-up anchor: ${JSON.stringify(scCenter)}`);
    return { id: 'TC-05', name: '上滑阅读历史消息时的滚动锚点防顶走', passed: false, anchorInfo: scCenter, failures };
  }
  await cdp.send('Input.dispatchMouseEvent', {
    type: 'mouseWheel',
    x: scCenter.x,
    y: scCenter.y,
    deltaX: 0,
    deltaY: -260,
  });
  await sleep(120);

  const anchorInfo = await cdp.eval(`(() => {
    const sc = document.querySelector('#scroll, .scroll');
    if (!sc) return null;
    const maxScroll = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const scRect = sc.getBoundingClientRect();
    const candidates = Array.from(document.querySelectorAll('.msg[data-mid]')).filter((el) => {
      const r = el.getBoundingClientRect();
      return r.top >= scRect.top + 40 && r.bottom <= scRect.bottom - 80;
    });
    const chosen = candidates.length ? candidates[Math.floor(candidates.length / 2)] : null;
    return {
      tooShort: false,
      maxScroll,
      scrollTop: sc.scrollTop,
      distFromBottom: Math.round(maxScroll - sc.scrollTop),
      anchorId: chosen ? chosen.getAttribute('data-mid') : null,
      initialTop: chosen ? chosen.getBoundingClientRect().top : null,
    };
  })()`);

  if (!anchorInfo || anchorInfo.tooShort || !anchorInfo.anchorId) {
    failures.push(`Could not establish scroll-up anchor: ${JSON.stringify(anchorInfo)}`);
    return { id: 'TC-05', name: '上滑阅读历史消息时的滚动锚点防顶走', passed: false, anchorInfo, failures };
  }

  await sleep(80);
  await startProbe(cdp, { trackAnchorId: anchorInfo.anchorId });
  await waitForPersistedAssistantCount(cdp, baseline + 1, 20000);
  await sleep(220);
  const metrics = await stopProbe(cdp);

  if ((metrics?.anchorDriftMaxPx || 0) > 3) {
    failures.push(`Historical anchor drifted by ${metrics.anchorDriftMaxPx}px (> 3px) during active stream`);
  }

  // Restore scroll to bottom for TC-06
  await cdp.eval(`(() => {
    const sc = document.querySelector('#scroll, .scroll');
    if (sc) { sc.scrollTop = sc.scrollHeight; sc.dispatchEvent(new Event('scroll', { bubbles: true })); }
  })()`);
  await sleep(120);
  await saveScreenshot(cdp, opts, 'tc05-anchor-lock');

  return {
    id: 'TC-05',
    name: '上滑阅读历史消息时的滚动锚点防顶走',
    passed: failures.length === 0,
    anchorInfo,
    metrics,
    failures,
  };
}

async function runCaseTC06(cdp, opts) {
  const failures = [];
  await setViewport(cdp, 1440, 900, false);
  const baseline = await cdp.eval(`document.querySelectorAll('.msg.bot[data-msg-role="assistant"]').length`);

  // Ensure scrolled to bottom
  await cdp.eval(`(() => {
    const sc = document.querySelector('#scroll, .scroll');
    if (sc) { sc.scrollTop = sc.scrollHeight; sc.dispatchEvent(new Event('scroll', { bubbles: true })); }
  })()`);
  await sleep(150);

  const beforeBox = await cdp.eval(`(() => {
    const ta = document.querySelector('textarea[data-testid="chat.composer.input"], #input');
    const c = document.querySelector('.composer');
    return {
      taH: ta ? Math.round(ta.getBoundingClientRect().height * 10) / 10 : 0,
      compH: c ? Math.round(c.getBoundingClientRect().height * 10) / 10 : 0,
    };
  })()`);

  await focusComposer(cdp);
  for (let i = 1; i <= 6; i++) {
    await insertText(cdp, `第 ${i} 行输入框撑高测试`);
    if (i < 6) {
      await pressEnter(cdp, { shift: true });
      await sleep(25);
    }
  }
  await sleep(180);

  const expandedBox = await cdp.eval(`(() => {
    const ta = document.querySelector('textarea[data-testid="chat.composer.input"], #input');
    const c = document.querySelector('.composer');
    return {
      taH: ta ? Math.round(ta.getBoundingClientRect().height * 10) / 10 : 0,
      compH: c ? Math.round(c.getBoundingClientRect().height * 10) / 10 : 0,
    };
  })()`);
  const expandedGeo = await checkSettledGeometry(cdp);
  await saveScreenshot(cdp, opts, 'tc06-expanded');

  if (expandedBox.taH <= beforeBox.taH + 40) {
    failures.push(`Composer textarea did not expand for 6 lines (before=${beforeBox.taH}px after=${expandedBox.taH}px)`);
  }
  if (expandedGeo.composerOcclusionPx > 6) {
    failures.push(`Expanded composer occluded last message by ${expandedGeo.composerOcclusionPx}px (> 6px)`);
  }

  // Send with Enter and verify height collapses back to 1-line baseline
  await pressEnter(cdp);
  await sleep(200);
  const collapsedBox = await cdp.eval(`(() => {
    const ta = document.querySelector('textarea[data-testid="chat.composer.input"], #input');
    const c = document.querySelector('.composer');
    return {
      taH: ta ? Math.round(ta.getBoundingClientRect().height * 10) / 10 : 0,
      compH: c ? Math.round(c.getBoundingClientRect().height * 10) / 10 : 0,
      val: ta ? ta.value : '',
    };
  })()`);

  if (Math.abs(collapsedBox.taH - beforeBox.taH) > 4) {
    failures.push(`Composer textarea did not collapse to baseline (before=${beforeBox.taH}px collapsed=${collapsedBox.taH}px)`);
  }

  await waitForPersistedAssistantCount(cdp, baseline + 1, 20000);
  await sleep(180);
  const finalGeo = await checkSettledGeometry(cdp);
  if (finalGeo.composerOcclusionPx > 6) {
    failures.push(`Post-collapse last message occluded by composer by ${finalGeo.composerOcclusionPx}px (> 6px)`);
  }
  await saveScreenshot(cdp, opts, 'tc06-collapsed');

  return {
    id: 'TC-06',
    name: '多行输入框撑高与发送回缩几何稳定性',
    passed: failures.length === 0,
    beforeBox,
    expandedBox,
    expandedGeo,
    collapsedBox,
    finalGeo,
    failures,
  };
}

async function runCaseTC07(cdp, baseUrl, opts) {
  const failures = [];
  await setViewport(cdp, 1440, 900, false);
  await openBotCleanly(cdp, baseUrl, RAPID_BOT_ID, 'Rapid Stress Bot');

  const beforePerf = await cdp.eval(`(() => ({
    domNodes: document.getElementsByTagName('*').length,
    heapUsedMB: performance.memory ? Math.round((performance.memory.usedJSHeapSize / 1048576) * 100) / 100 : null,
  }))()`);

  await startProbe(cdp, {});
  const tStart = Date.now();
  const totalTurns = 10;
  for (let i = 1; i <= totalTurns; i++) {
    const scenario = i === 1 ? 'STRESS_BURST40' : 'STRESS_STREAM';
    await typeAndSend(cdp, `[SCENARIO:${scenario}] stress-turn-${i}`);
    await waitForPersistedAssistantCount(cdp, i, 20000);
  }
  const elapsedMs = Date.now() - tStart;
  await sleep(150);
  const metrics = await stopProbe(cdp);

  const afterPerf = await cdp.eval(`(() => ({
    domNodes: document.getElementsByTagName('*').length,
    heapUsedMB: performance.memory ? Math.round((performance.memory.usedJSHeapSize / 1048576) * 100) / 100 : null,
  }))()`);

  const heapDeltaMB =
    beforePerf.heapUsedMB !== null && afterPerf.heapUsedMB !== null
      ? round2(afterPerf.heapUsedMB - beforePerf.heapUsedMB)
      : null;

  if (metrics.effectiveFps < opts.minFps) {
    failures.push(`effectiveFps ${metrics.effectiveFps} < minFps ${opts.minFps}`);
  }
  if ((metrics.maxHandoffReverseSnapPx || 0) > 48) {
    failures.push(`maxHandoffReverseSnapPx ${metrics.maxHandoffReverseSnapPx} > 48px`);
  }
  if ((metrics.duplicateFrames || 0) > 0) {
    failures.push(`duplicateFrames ${metrics.duplicateFrames} !== 0`);
  }
  if ((metrics.blankAfterLiveFrames || 0) > 0) {
    failures.push(`blankAfterLiveFrames ${metrics.blankAfterLiveFrames} !== 0`);
  }
  if (!opts.perfOnly && (metrics.proseRegressions || 0) > 0) {
    failures.push(`proseRegressions ${metrics.proseRegressions} > 0`);
  }

  await saveScreenshot(cdp, opts, 'tc07-10turn-stress');

  return {
    id: 'TC-07',
    name: '10轮连续对话 + 40工具爆发 + 富Markdown流式压测',
    passed: failures.length === 0,
    elapsedMs,
    metrics,
    beforePerf,
    afterPerf,
    heapDeltaMB,
    failures,
  };
}

async function runCaseTC08(cdp, baseUrl, opts) {
  const failures = [];
  await setViewport(cdp, 1440, 900, false);

  // Switch cleanly via full page navigate to the seeded 300-message bot so probes/DOM start pristine
  await openBotCleanly(cdp, baseUrl, HISTORY_BOT_ID, 'History Stress Bot');

  // Wait for seeded messages to load and virtualizer to render
  const loadDeadline = Date.now() + 10000;
  let initialCount = 0;
  while (Date.now() < loadDeadline) {
    const ready = await cdp.eval(`({
      count: document.querySelectorAll('.chat-virt-item').length,
      hasSeed: Boolean(document.querySelector('.msg[data-mid^="seed-"]')),
    })`);
    if (ready.count > 0 && ready.hasSeed) {
      initialCount = ready.count;
      break;
    }
    await sleep(100);
  }
  if (initialCount === 0) {
    failures.push('Seeded 300-message history did not render virtual items');
    return { id: 'TC-08', name: '300条长历史虚拟滚动 + 突发流并发打字压测', passed: false, failures };
  }

  const scInfo = await cdp.eval(`(() => {
    const sc = document.querySelector('#scroll, .scroll');
    if (!sc) return null;
    sc.scrollTop = sc.scrollHeight;
    sc.dispatchEvent(new Event('scroll', { bubbles: true }));
    return { scrollHeight: sc.scrollHeight, clientHeight: sc.clientHeight, scrollTop: sc.scrollTop };
  })()`);
  if (!scInfo || scInfo.scrollHeight <= scInfo.clientHeight + 200) {
    failures.push(`Expected tall scrollable history container, got ${JSON.stringify(scInfo)}`);
  }
  await sleep(120);

  // Trigger a sustained 3.8s stream, scroll up mid-history, type a 55-char CJK+ASCII draft concurrently
  await typeAndSend(cdp, '[SCENARIO:LONG_SLOW_STREAM] long-history-concurrent-stream');
  await waitForLiveProseChars(cdp, 20, 15000);

  // Scroll to mid-history using wheel/scrollTop
  const scCenter = await cdp.eval(`(() => {
    const sc = document.querySelector('#scroll, .scroll');
    if (!sc) return null;
    const r = sc.getBoundingClientRect();
    const target = Math.max(0, Math.floor((sc.scrollHeight - sc.clientHeight) * 0.45));
    sc.scrollTop = target;
    sc.dispatchEvent(new Event('scroll', { bubbles: true }));
    return { x: r.left + r.width / 2, y: r.top + r.height / 2, target };
  })()`);
  await sleep(180);

  // Dispatch a tiny wheel up so ChatView locks userScrolledAwayRef = true
  if (scCenter) {
    await cdp.send('Input.dispatchMouseEvent', {
      type: 'mouseWheel',
      x: scCenter.x,
      y: scCenter.y,
      deltaX: 0,
      deltaY: -120,
    });
    await sleep(400);
  }

  const anchorInfo = await cdp.eval(`(() => {
    const sc = document.querySelector('#scroll, .scroll');
    if (!sc) return null;
    const scRect = sc.getBoundingClientRect();
    const candidates = Array.from(document.querySelectorAll('.msg[data-mid]')).filter((el) => {
      const r = el.getBoundingClientRect();
      return r.top >= scRect.top + 60 && r.bottom <= scRect.bottom - 80;
    });
    const chosen = candidates.length ? candidates[Math.floor(candidates.length / 2)] : null;
    return {
      anchorId: chosen ? chosen.getAttribute('data-mid') : null,
      initialTop: chosen ? chosen.getBoundingClientRect().top : null,
    };
  })()`);

  await startProbe(cdp, { trackAnchorId: anchorInfo?.anchorId || null });
  await focusComposer(cdp);

  const draft = '并发压测草稿1234567890中文混合TypingCheckABCDE-XYZ-9876543210-完成!';
  const inputLatencies = [];
  for (let i = 0; i < draft.length; i += 3) {
    const chunk = draft.slice(i, i + 3);
    const t0 = Date.now();
    await insertText(cdp, chunk);
    await sleep(10);
    inputLatencies.push(Date.now() - t0 - 10);
  }
  await sleep(300);
  const metrics = await stopProbe(cdp);

  const finalDraft = await cdp.eval(`(() => {
    const ta = document.querySelector('textarea[data-testid="chat.composer.input"], #input');
    return ta ? ta.value : '';
  })()`);
  const maxInputLatencyMs = inputLatencies.length ? Math.max(...inputLatencies) : 0;

  if (finalDraft !== draft) {
    failures.push(`Dropped or corrupted composer characters (expectedLen=${draft.length}, gotLen=${finalDraft.length})`);
  }
  if (maxInputLatencyMs > 120) {
    failures.push(`maxInputLatencyMs ${maxInputLatencyMs}ms > 120ms`);
  }
  if (anchorInfo?.anchorId && (metrics?.anchorDriftMaxPx || 0) > 3) {
    failures.push(`Historical anchor drifted by ${metrics.anchorDriftMaxPx}px (> 3px) while scrolled up`);
  }

  // Clear draft and return to bottom
  await cdp.eval(`(() => {
    const ta = document.querySelector('textarea[data-testid="chat.composer.input"], #input');
    if (ta) {
      const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value')?.set;
      if (setter) setter.call(ta, ''); else ta.value = '';
      ta.dispatchEvent(new Event('input', { bubbles: true }));
    }
    const sc = document.querySelector('#scroll, .scroll');
    if (sc) { sc.scrollTop = sc.scrollHeight; sc.dispatchEvent(new Event('scroll', { bubbles: true })); }
  })()`);
  await saveScreenshot(cdp, opts, 'tc08-history-stress');

  return {
    id: 'TC-08',
    name: '300条长历史虚拟滚动 + 突发流并发打字压测',
    passed: failures.length === 0,
    initialVirtualItems: initialCount,
    draftLen: draft.length,
    finalDraftLen: finalDraft.length,
    maxInputLatencyMs,
    anchorInfo,
    metrics,
    failures,
  };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const selected = new Set(opts.cases || ALL_CASES);
  const browserBin = findBrowser(opts.browser);
  const runId = `web-${Date.now()}-${crypto.randomBytes(3).toString('hex')}`;
  activeTelemetryConfig = {
    runId,
    telemetryOut: opts.telemetryOut || '',
    perfOnly: Boolean(opts.perfOnly),
    scenario: '',
  };
  if (opts.telemetryOut) {
    fs.mkdirSync(path.dirname(opts.telemetryOut), { recursive: true });
    fs.writeFileSync(opts.telemetryOut, '', 'utf8');
  }

  const sandbox = await startPebbleSandbox(opts);
  const browser = await launchBrowser(browserBin, opts.headed);
  const cdp = new CDPClient(browser.wsUrl);

  const cleanAll = () => {
    try { cdp.close(); } catch {}
    browser.cleanup();
    sandbox.cleanup();
  };
  process.on('SIGINT', () => { cleanAll(); process.exit(130); });
  process.on('SIGTERM', () => { cleanAll(); process.exit(143); });

  const results = [];
  try {
    await cdp.connect();
    await cdp.send('Page.enable');
    await cdp.send('Runtime.enable');
    try {
      await cdp.send('Emulation.setFocusEmulationEnabled', { enabled: true });
    } catch {
      // ignore on older Chromium
    }
    try {
      await cdp.send('Page.bringToFront');
    } catch {
      // ignore
    }
    await setViewport(cdp, 1440, 900, false);
    await loginAndOpenBot(cdp, sandbox.baseUrl, sandbox.token);

    if (selected.has('TC-01')) { activeTelemetryConfig.scenario = 'TC-01'; results.push(await runCaseTC01(cdp, sandbox.baseUrl, opts)); }
    if (selected.has('TC-02')) { activeTelemetryConfig.scenario = 'TC-02'; results.push(await runCaseTC02(cdp, opts)); }
    if (selected.has('TC-03')) { activeTelemetryConfig.scenario = 'TC-03'; results.push(await runCaseTC03(cdp, opts)); }
    if (selected.has('TC-04')) { activeTelemetryConfig.scenario = 'TC-04'; results.push(await runCaseTC04(cdp, opts)); }
    if (selected.has('TC-05')) { activeTelemetryConfig.scenario = 'TC-05'; results.push(await runCaseTC05(cdp, opts)); }
    if (selected.has('TC-06')) { activeTelemetryConfig.scenario = 'TC-06'; results.push(await runCaseTC06(cdp, opts)); }
    if (selected.has('TC-07')) { activeTelemetryConfig.scenario = 'TC-07'; results.push(await runCaseTC07(cdp, sandbox.baseUrl, opts)); }
    if (selected.has('TC-08')) { activeTelemetryConfig.scenario = 'TC-08'; results.push(await runCaseTC08(cdp, sandbox.baseUrl, opts)); }
  } finally {
    cleanAll();
  }

  fs.mkdirSync(opts.outDir, { recursive: true });
  const reportPath = path.join(opts.outDir, 'report.json');
  const passedCount = results.filter((r) => r.passed).length;
  const allPassed = results.length > 0 && passedCount === results.length;
  const report = {
    passed: allPassed,
    totalCases: results.length,
    passedCases: passedCount,
    browser: path.basename(browserBin),
    timestamp: new Date().toISOString(),
    results,
  };
  fs.writeFileSync(reportPath, JSON.stringify(report, null, 2) + '\n', 'utf8');

  if (opts.json) {
    console.log(JSON.stringify(report, null, 2));
  } else {
    for (const r of results) {
      const status = r.passed ? 'PASS' : 'FAIL';
      console.log(`[${status}] ${r.id} ${r.name}`);
      if (!r.passed) {
        for (const f of r.failures) {
          console.error(`  - ${f}`);
        }
      }
    }
    console.log(`\nchat-roundtrip-e2e: ${allPassed ? 'PASS' : 'FAIL'} (${passedCount}/${results.length}). Report: ${reportPath}`);
  }

  process.exit(allPassed ? 0 : 1);
}

main().catch((err) => {
  console.error('chat-roundtrip-e2e fatal:', err);
  process.exit(1);
});
