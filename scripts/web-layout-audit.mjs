#!/usr/bin/env node
/**
 * Zero-dependency headless Chromium/Edge DOM geometry & Windows layout audit.
 * Runs on macOS and Linux CI using Node's built-in http, child_process, fetch, and WebSocket.
 *
 * Usage:
 *   node scripts/web-layout-audit.mjs [--dist <dir>] [--browser <path>] [--out-dir <dir>]
 *                                     [--routes <csv>] [--langs <csv>] [--modes <csv>]
 *                                     [--pseudo] [--keep-screenshots]
 *                                     [--stream-fps-only] [--skip-stream-fps]
 *                                     [--min-stream-fps <n>] [--min-text-frames <n>]
 */

import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import { spawn, execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '..');

const ALL_LANGS = ['en', 'zh-CN', 'zh-TW', 'ja', 'ko', 'ru', 'es', 'fr', 'de'];

function parseArgs(argv) {
  const opts = {
    distDir: '',
    browser: process.env.WEB_LAYOUT_AUDIT_BROWSER || '',
    outDir: '/tmp/web-layout-audit-failures',
    routes: null,
    langs: ['zh-CN', 'en'],
    modes: ['web', 'win-app'],
    pseudo: false,
    keepScreenshots: false,
    streamFpsOnly: false,
    skipStreamFps: false,
    minStreamFps: 20,
    minTextFrames: 4,
  };
  const parseLangList = (raw) => {
    const items = raw.split(',').map((s) => s.trim()).filter(Boolean);
    if (items.length === 1 && items[0].toLowerCase() === 'all') return [...ALL_LANGS];
    return items;
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--dist' && argv[i + 1]) opts.distDir = path.resolve(argv[++i]);
    else if (a.startsWith('--dist=')) opts.distDir = path.resolve(a.slice(7));
    else if (a === '--browser' && argv[i + 1]) opts.browser = argv[++i];
    else if (a.startsWith('--browser=')) opts.browser = a.slice(10);
    else if (a === '--out-dir' && argv[i + 1]) opts.outDir = path.resolve(argv[++i]);
    else if (a.startsWith('--out-dir=')) opts.outDir = path.resolve(a.slice(10));
    else if (a === '--routes' && argv[i + 1]) opts.routes = argv[++i].split(',').map((s) => s.trim()).filter(Boolean);
    else if (a.startsWith('--routes=')) opts.routes = a.slice(9).split(',').map((s) => s.trim()).filter(Boolean);
    else if (a === '--langs' && argv[i + 1]) opts.langs = parseLangList(argv[++i]);
    else if (a.startsWith('--langs=')) opts.langs = parseLangList(a.slice(8));
    else if (a === '--all-langs') opts.langs = [...ALL_LANGS];
    else if (a === '--modes' && argv[i + 1]) opts.modes = argv[++i].split(',').map((s) => s.trim()).filter(Boolean);
    else if (a.startsWith('--modes=')) opts.modes = a.slice(8).split(',').map((s) => s.trim()).filter(Boolean);
    else if (a === '--pseudo') opts.pseudo = true;
    else if (a === '--keep-screenshots') opts.keepScreenshots = true;
    else if (a === '--stream-fps-only') opts.streamFpsOnly = true;
    else if (a === '--skip-stream-fps') opts.skipStreamFps = true;
    else if (a === '--min-stream-fps' && argv[i + 1]) opts.minStreamFps = Number(argv[++i]) || 20;
    else if (a.startsWith('--min-stream-fps=')) opts.minStreamFps = Number(a.slice(17)) || 20;
    else if (a === '--min-text-frames' && argv[i + 1]) opts.minTextFrames = Number(argv[++i]) || 4;
    else if (a.startsWith('--min-text-frames=')) opts.minTextFrames = Number(a.slice(18)) || 4;
    else if (a === '-h' || a === '--help') {
      console.log(`Usage: node scripts/web-layout-audit.mjs [options]
Options:
  --dist <dir>         Built web dist directory (default: internal/web/dist or web/dist)
  --browser <path>     Path to Edge/Chrome/Chromium binary
  --out-dir <dir>      Failure screenshot & JSON report dir (default: /tmp/web-layout-audit-failures)
  --routes <csv>       Comma-separated route list override
  --langs <csv>        Comma-separated locales or "all" for all 9 locales (default: zh-CN,en)
  --all-langs          Audit all 9 supported locales (${ALL_LANGS.join(',')})
  --modes <csv>        Comma-separated shell modes (default: web,win-app)
  --pseudo             Enable pseudo-localization (+35% string expansion stress)
  --keep-screenshots   Save screenshots for all audited states, not just failures
  --stream-fps-only    Run only the live streaming text FPS audit
  --skip-stream-fps    Skip the live streaming text FPS audit
  --min-stream-fps <n> Minimum effective FPS threshold (default: 20)
  --min-text-frames <n> Minimum text-progress frames threshold (default: 4)`);
      process.exit(0);
    }
  }
  if (!opts.distDir) {
    const candidates = [
      path.join(REPO_ROOT, 'internal', 'web', 'dist'),
      path.join(REPO_ROOT, 'web', 'dist'),
    ];
    opts.distDir = candidates.find((d) => fs.existsSync(path.join(d, 'index.html'))) || candidates[0];
  }
  return opts;
}

function findBrowser(preferred) {
  if (preferred && fs.existsSync(preferred)) return preferred;
  const alias = String(preferred || '').trim().toLowerCase();
  const aliasMap = {
    edge: {
      mac: ['/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge'],
      bin: ['microsoft-edge', 'microsoft-edge-stable'],
    },
    chrome: {
      mac: ['/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'],
      bin: ['google-chrome', 'google-chrome-stable'],
    },
    chromium: {
      mac: ['/Applications/Chromium.app/Contents/MacOS/Chromium'],
      bin: ['chromium', 'chromium-browser'],
    },
  };
  if (alias && aliasMap[alias]) {
    for (const c of aliasMap[alias].mac) {
      if (fs.existsSync(c)) return c;
    }
    for (const name of aliasMap[alias].bin) {
      try {
        const resolved = execFileSync('which', [name], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
        if (resolved && fs.existsSync(resolved)) return resolved;
      } catch {
        // ignore
      }
    }
  }
  const macCandidates = [
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/Applications/Chromium.app/Contents/MacOS/Chromium',
    '/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge',
  ];
  for (const c of macCandidates) {
    if (fs.existsSync(c)) return c;
  }
  const pathNames = [
    'google-chrome',
    'google-chrome-stable',
    'chromium',
    'chromium-browser',
    'microsoft-edge',
    'microsoft-edge-stable',
  ];
  for (const name of pathNames) {
    try {
      const resolved = execFileSync('which', [name], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
      if (resolved && fs.existsSync(resolved)) return resolved;
    } catch {
      // ignore
    }
  }
  throw new Error('No headless Edge/Chrome/Chromium binary found. Pass --browser <path> or set WEB_LAYOUT_AUDIT_BROWSER.');
}

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.ico': 'image/x-icon',
  '.json': 'application/json; charset=utf-8',
  '.woff2': 'font/woff2',
  '.woff': 'font/woff',
  '.txt': 'text/plain; charset=utf-8',
};

function buildMockApiData() {
  const now = new Date('2026-12-17T08:00:00Z').toISOString();
  const bots = [
    {
      id: 'assistant',
      name: 'Pebble Assistant',
      tag: 'Coordinator',
      description: 'Primary engineering coordinator for multi-platform builds and audits.',
      avatar: 'pebble:a1b2c3',
      color: '#5b8bb5',
      harness: 'claude',
      model: 'claude-sonnet-4-5',
      effort: 'high',
      permissionMode: 'plan',
      running: false,
      unread: 0,
      pinned: true,
      lastMessageAt: now,
      lastMessagePreview: 'Completed the Windows DPI layout audit across all settings views.',
      context: {
        usedTokens: 42800,
        limitTokens: 200000,
        percent: 21.4,
        level: 'normal',
        cacheWarm: true,
        cacheReadTokens: 31200,
        cacheTtlSec: 280,
      },
    },
    {
      id: 'coder',
      name: 'Systems Engineer',
      tag: 'Backend',
      description: 'Go runtime, mesh sync, and CI verification specialist.',
      avatar: 'pebble:d4e5f6',
      color: '#7aaa98',
      harness: 'codex',
      model: 'gpt-5.3-codex',
      effort: 'medium',
      permissionMode: 'default',
      running: true,
      unread: 2,
      pinned: false,
      lastMessageAt: now,
      lastMessagePreview: 'Running go test ./internal/webcheck on worktree...',
    },
    {
      id: 'designer',
      name: 'Visual QA Reviewer',
      tag: 'Design',
      description: 'Cross-platform typography and layout consistency auditor.',
      avatar: 'pebble:g7h8i9',
      color: '#d9774b',
      harness: 'gemini',
      model: 'gemini-2.5-pro',
      effort: 'high',
      permissionMode: 'default',
      running: false,
      unread: 0,
      pinned: false,
      lastMessageAt: now,
      lastMessagePreview: 'Checked 125% and 150% DPI pill alignment.',
    },
  ];

  const messages = [
    {
      id: 'msg_1',
      role: 'user',
      text: 'Please audit our Windows WebView2 layout across narrow and wide viewports.',
      timestamp: now,
    },
    {
      id: 'msg_2',
      role: 'system',
      kind: 'context_rotation',
      text: 'Context rotated',
      timestamp: now,
      contextRotation: {
        fromTokens: 164200,
        toTokens: 24800,
        savedTokens: 139400,
        savedPercent: 84.9,
        reason: 'auto_threshold',
        summary: 'Archived 38 older turns into compact handoff summary.',
      },
    },
    {
      id: 'msg_3',
      role: 'assistant',
      text: 'I have checked the CSS tokens, header safe zones, and pill line heights.\n\n| Surface | Min Width | Status |\n|---|---|---|\n| Chat Header | 680px | Pass |\n| Settings Models | 821px | Pass |\n\n```css\n.btn { min-height: 36px; line-height: 1.35; }\n```',
      timestamp: now,
      model: 'claude-sonnet-4-5',
      harness: 'claude',
      usage: { inputTokens: 18200, outputTokens: 640, cacheReadTokens: 14000 },
    },
    {
      id: 'msg_4',
      role: 'stage',
      text: 'Sub-bot layout audit completed',
      timestamp: now,
      stage: {
        kind: 'task',
        taskId: 'tsk_audit_1',
        title: 'Verify Windows 125% DPI metrics',
        status: 'completed',
        summary: 'Zero clipped pills across 9 routes.',
      },
    },
  ];

  const harnesses = [
    {
      id: 'claude',
      name: 'Claude Code',
      installed: true,
      version: '2.1.40',
      path: '/usr/local/bin/claude',
      models: [
        { id: 'claude-sonnet-4-5', name: 'Claude Sonnet 4.5', efforts: ['low', 'medium', 'high'] },
        { id: 'claude-opus-4-5', name: 'Claude Opus 4.5', efforts: ['medium', 'high'] },
      ],
    },
    {
      id: 'codex',
      name: 'Codex CLI',
      installed: true,
      version: '0.42.0',
      path: '/usr/local/bin/codex',
      models: [
        { id: 'gpt-5.3-codex', name: 'GPT-5.3 Codex', efforts: ['low', 'medium', 'high'] },
      ],
    },
    {
      id: 'gemini',
      name: 'Gemini CLI',
      installed: true,
      version: '0.18.2',
      path: '/usr/local/bin/gemini',
      models: [
        { id: 'gemini-2.5-pro', name: 'Gemini 2.5 Pro', efforts: ['medium', 'high'] },
      ],
    },
  ];

  const nodes = [
    {
      id: 'node-win-desktop',
      name: 'Win11-Workstation',
      os: 'windows',
      arch: 'amd64',
      online: true,
      self: true,
      priorityTier: 'primary',
      priorityWeight: 100,
      protocol: 'direct',
      latencyMs: 2,
      capabilities: ['desktop', 'terminal', 'browser'],
    },
    {
      id: 'node-mac-mini',
      name: 'Mac-Mini-Studio',
      os: 'darwin',
      arch: 'arm64',
      online: true,
      self: false,
      priorityTier: 'secondary',
      priorityWeight: 60,
      protocol: 'tailscale',
      latencyMs: 14,
      capabilities: ['desktop', 'terminal', 'ios-sim'],
    },
    {
      id: 'node-linux-gpu',
      name: 'Predator-Ubuntu',
      os: 'linux',
      arch: 'amd64',
      online: false,
      self: false,
      priorityTier: 'on_demand',
      priorityWeight: 20,
      protocol: 'relay',
      latencyMs: 0,
      capabilities: ['terminal'],
    },
  ];

  const settings = {
    defaultHarness: 'claude',
    defaultModel: 'claude-sonnet-4-5',
    primaryBotId: 'assistant',
    sendModeWhileRunning: 'steer',
    unboxCompleted: true,
    pinnedBots: ['assistant'],
    harnesses,
    node: {
      id: 'node-win-desktop',
      name: 'Win11-Workstation',
      priorityTier: 'primary',
      priorityWeight: 100,
      allowIntranetProxy: true,
    },
    mesh: {
      enabled: true,
      meshId: 'mesh_pebble_audit_01',
      nodeId: 'node-win-desktop',
      nodeName: 'Win11-Workstation',
      role: 'hub',
      onlineCount: 2,
      totalCount: 3,
      peers: nodes,
    },
    sessionContext: {
      autoRotate: true,
      thresholdPercent: 80,
      harnessAutoRotate: { claude: 80, codex: 75 },
    },
    memory: {
      enabled: true,
      totalCount: 24,
      embedding: { enabled: true, provider: 'local', localModel: 'bge-small-zh' },
    },
    update: {
      currentVersion: '0.2.254',
      channel: 'stable',
      autoCheck: true,
      autoInstall: false,
      lastCheckedAt: now,
    },
  };

  const serverInfo = {
    version: '0.2.254',
    os: 'windows',
    arch: 'amd64',
    hostname: 'Win11-Workstation',
    authEnabled: false,
    unboxCompleted: true,
    desktopAvailable: true,
  };

  const vaultItems = [
    {
      id: 'vlt_1',
      title: 'GitHub Personal Access Token',
      kind: 'token',
      domain: 'github.com',
      username: 'jarvisluk',
      updatedAt: now,
      hasTotp: true,
      tags: ['ci', 'git'],
    },
    {
      id: 'vlt_2',
      title: 'Staging SSH Deploy Key',
      kind: 'ssh_key',
      domain: 'staging.pebble.internal',
      username: 'deploy',
      updatedAt: now,
      hasTotp: false,
      tags: ['infra'],
    },
  ];

  return { bots, messages, harnesses, nodes, settings, serverInfo, vaultItems, now };
}

function startMockServer(distDir) {
  const mock = buildMockApiData();
  const sseClients = new Set();
  let sseSeq = 1;
  const broadcastSse = (eventName, payload) => {
    const seq = sseSeq++;
    const frame = `id: audit:${seq}\nevent: ${eventName}\ndata: ${JSON.stringify({ seq, payload })}\n\n`;
    for (const clientRes of sseClients) {
      try {
        clientRes.write(frame);
      } catch {
        sseClients.delete(clientRes);
      }
    }
  };
  const server = http.createServer((req, res) => {
    const urlObj = new URL(req.url || '/', 'http://127.0.0.1');
    const pathname = urlObj.pathname;

    if (pathname.startsWith('/api/')) {
      const sendJson = (obj, status = 200) => {
        const body = JSON.stringify(obj);
        res.writeHead(status, {
          'Content-Type': 'application/json; charset=utf-8',
          'Cache-Control': 'no-store',
        });
        res.end(body);
      };

      if (pathname === '/api/events') {
        res.writeHead(200, {
          'Content-Type': 'text/event-stream; charset=utf-8',
          'Cache-Control': 'no-store',
          Connection: 'keep-alive',
          'X-Accel-Buffering': 'no',
        });
        if (typeof res.flushHeaders === 'function') res.flushHeaders();
        res.write(': epoch=audit-epoch\nevent: ready\ndata: {}\n\n');
        sseClients.add(res);
        req.on('close', () => sseClients.delete(res));
        return;
      }
      if (pathname === '/api/bootstrap') {
        return sendJson({
          bots: mock.bots,
          server: mock.serverInfo,
          settings: mock.settings,
          nodes: mock.nodes,
          botPreviewsIncluded: true,
        });
      }
      if (pathname === '/api/bots') {
        return sendJson({ bots: mock.bots, server: mock.serverInfo, botPreviewsIncluded: true });
      }
      const botMatch = pathname.match(/^\/api\/bots\/([^/]+)(?:\/(.*))?$/);
      if (botMatch) {
        const botId = decodeURIComponent(botMatch[1]);
        const sub = botMatch[2] || '';
        const bot = mock.bots.find((b) => b.id === botId) || mock.bots[0];
        if (!sub) {
          return sendJson({
            ...bot,
            workspace: '/Users/zippy/workspaces/assistant',
            instructions: '# Assistant Instructions\nKeep layouts crisp across Windows 100%/125%/150% DPI.',
            permissions: ['files', 'terminal', 'desktop'],
            allowedProjects: ['pebble'],
            stats: { messages: 142, turns: 48, tools: 319 },
          });
        }
        if (sub === 'messages') return sendJson({ messages: mock.messages, hasMore: false });
        if (sub === 'commands') return sendJson({ commands: [{ name: '/status', description: 'Show bot status', source: 'hub' }] });
        if (sub === 'routines') return sendJson({ routines: [] });
        if (sub === 'files') return sendJson({ path: '', entries: [{ name: 'README.md', isDir: false, size: 2048 }] });
        if (sub === 'tasks') return sendJson({ tasks: [] });
        if (sub === 'ripples') return sendJson({ ripples: [] });
        return sendJson({ ok: true });
      }
      if (pathname === '/api/settings') return sendJson(mock.settings);
      if (pathname === '/api/harnesses') return sendJson({ harnesses: mock.harnesses });
      if (pathname === '/api/models') return sendJson({ harnesses: mock.harnesses });
      if (pathname === '/api/mesh/status') return sendJson(mock.settings.mesh);
      if (pathname === '/api/mesh/peers') return sendJson({ peers: mock.nodes });
      if (pathname === '/api/mesh/join-requests') return sendJson({ requests: [] });
      if (pathname === '/api/nodes') return sendJson({ nodes: mock.nodes });
      if (pathname === '/api/desktop') {
        return sendJson({
          mode: 'choose',
          status: '',
          statusState: '',
          dataDir: 'C:\\Users\\zippy\\AppData\\Local\\Pebble',
          deviceName: 'Win11-Workstation',
          lanPeers: [
            { name: 'Mac-Mini-Studio', host: '192.168.1.24', port: 3789, meshId: 'mesh_01' },
          ],
        });
      }
      if (pathname === '/api/desktop/targets') {
        return sendJson({
          targets: [
            { id: 'local', name: 'Win11-Workstation', online: true, self: true, os: 'windows' },
            { id: 'mac-mini', name: 'Mac-Mini-Studio', online: true, self: false, os: 'darwin' },
          ],
          machines: [
            { id: 'local', name: 'Win11-Workstation', online: true, self: true, os: 'windows' },
            { id: 'mac-mini', name: 'Mac-Mini-Studio', online: true, self: false, os: 'darwin' },
          ],
          takeovers: [],
        });
      }
      if (pathname === '/api/desktop/state') {
        return sendJson({ status: { available: true, permissionGranted: true }, takeovers: [] });
      }
      if (pathname === '/api/vault/status') {
        return sendJson({ unlocked: true, initialized: true, itemCount: mock.vaultItems.length, externalAgentEnabled: false, sshAgentEnabled: true });
      }
      if (pathname === '/api/vault/items') return sendJson({ items: mock.vaultItems });
      if (pathname === '/api/projects') {
        return sendJson({
          projects: [
            {
              config: {
                id: 'pebble',
                name: 'Pebble',
                description: 'Cross-platform AI workspace and remote hub.',
                defaultBranch: 'main',
                sync: { autoPush: true, autoFetch: true, intervalSec: 60 },
              },
              mounts: [
                {
                  nodeId: 'node-win-desktop',
                  nodeName: 'Win11-Workstation',
                  online: true,
                  path: '/Users/zippy/codespace/bot-hub',
                  currentBranch: 'main',
                  dirty: false,
                  syncEnabled: true,
                  lastSyncAt: mock.now,
                },
              ],
            },
          ],
        });
      }
      if (pathname === '/api/cluster/status') {
        const peers = [
          {
            id: 'node-win-desktop',
            name: 'Win11-Workstation',
            isSelf: true,
            online: true,
            os: 'windows',
            arch: 'amd64',
            version: '0.2.254',
            scheduleMode: 'auto',
            scheduleRank: 1,
            priorityTier: 'primary',
            priorityWeight: 100,
            allowPeerView: true,
            allowPeerControl: true,
            allowPeerIntranet: true,
            sourceKind: 'host',
            canRemove: false,
          },
          {
            id: 'node-mac-mini',
            name: 'Mac-Mini-Studio',
            isSelf: false,
            online: true,
            os: 'darwin',
            arch: 'arm64',
            version: '0.2.254',
            scheduleMode: 'auto',
            scheduleRank: 2,
            priorityTier: 'secondary',
            priorityWeight: 60,
            allowPeerView: true,
            allowPeerControl: true,
            allowPeerIntranet: true,
            sourceKind: 'host',
            canRemove: true,
          },
          {
            id: 'node-linux-gpu',
            name: 'Predator-Ubuntu',
            isSelf: false,
            online: false,
            os: 'linux',
            arch: 'amd64',
            version: '0.2.254',
            scheduleMode: 'on_demand',
            scheduleRank: 0,
            priorityTier: 'on_demand',
            priorityWeight: 20,
            sourceKind: 'host',
            canRemove: true,
          },
        ];
        return sendJson({
          selfHostId: 'node-win-desktop',
          activeHostId: 'node-win-desktop',
          roleState: 'primary',
          version: '0.2.254',
          hosts: peers.map((p) => ({ hostId: p.id, ...p })),
          nodes: [],
          peers,
          mobileClients: [],
          conflicts: [],
          mesh: mock.settings.mesh,
        });
      }
      if (pathname === '/api/routines') {
        return sendJson({
          routines: [
            {
              id: 'rtn_1',
              botId: 'assistant',
              botName: 'Pebble Assistant',
              name: 'Daily Build Health Check',
              dailyAt: '09:00',
              timezone: 'Asia/Taipei',
              prompt: 'Check build status and summarize any regressions.',
              mainDelivery: 'notify',
              enabled: true,
              nextRunAt: mock.now,
            },
          ],
        });
      }
      if (pathname === '/api/mcp/servers') {
        return sendJson({ servers: [] });
      }
      if (pathname === '/api/push/categories') {
        return sendJson({ categories: { reply: true, approval: true, routine: true, system: true } });
      }
      if (pathname === '/api/harnesses/quota') {
        return sendJson({ harnesses: [] });
      }
      if (pathname === '/api/harnesses/quota/alerts/config') {
        return sendJson({ enabled: false, thresholdPercent: 20, cooldownMinutes: 60 });
      }
      if (pathname === '/api/mesh/invites') {
        const inviteRecord = {
          id: 'inv_audit_1',
          uri: 'pebble://invite/audit_token?a=192.168.1.24:3789&r=1',
          meshId: 'mesh_pebble_audit_01',
          meshSize: 3,
          qrUrl: 'data:image/svg+xml;utf8,<svg xmlns="http://www.w3.org/2000/svg" width="120" height="120"><rect width="120" height="120" fill="%23eee"/></svg>',
          createdAt: mock.now,
          expiresAt: new Date(Date.now() + 3600_000).toISOString(),
          maxUses: 5,
          usedCount: 0,
          channels: ['lan', 'relay'],
        };
        if (req.method === 'POST') return sendJson(inviteRecord);
        return sendJson({ invites: [inviteRecord] });
      }
      if (pathname === '/api/tailcat') {
        return sendJson({ state: 'disabled', enabled: false, ready: false });
      }
      if (pathname === '/api/tailscale') {
        return sendJson({ state: 'disabled', enabled: false, ready: false });
      }
      if (pathname === '/api/sync/conflicts') {
        return sendJson({ items: [] });
      }
      if (pathname === '/api/desktop/lan-peers') {
        return sendJson({ groups: [] });
      }
      if (pathname === '/api/memory') return sendJson({ items: [], total: 24 });
      if (pathname === '/api/context/stats' || pathname === '/api/context-stats' || pathname === '/api/session-context/stats') {
        return sendJson({
          totalRotations: 12,
          avgSavedPercent: 78.4,
          totalTokensSaved: 1420000,
          activeWarmCaches: 3,
          rotations: [
            {
              id: 'rot_1',
              botId: 'assistant',
              fromTokens: 164200,
              toTokens: 24800,
              savedPercent: 84.9,
              createdAt: mock.now,
            },
          ],
          diagnostics: [{ level: 'ok', message: 'Prompt cache hit rate healthy (82%).' }],
        });
      }
      if (pathname === '/api/update/status') return sendJson(mock.settings.update);
      if (pathname === '/api/bots/trash') return sendJson({ bots: [] });
      return sendJson({ ok: true });
    }

    let filePath = path.join(distDir, pathname === '/' ? 'index.html' : pathname.replace(/^\/+/, ''));
    if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
      filePath = path.join(distDir, 'index.html');
    }
    const ext = path.extname(filePath).toLowerCase();
    res.writeHead(200, { 'Content-Type': MIME_TYPES[ext] || 'application/octet-stream' });
    fs.createReadStream(filePath).pipe(res);
  });

  return new Promise((resolve, reject) => {
    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      resolve({
        server,
        port: addr.port,
        baseUrl: `http://127.0.0.1:${addr.port}`,
        mock,
        sseClients,
        broadcastSse,
      });
    });
  });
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
          // ignore malformed event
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

async function launchBrowser(browserBin) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pebble-win-layout-audit-'));
  const args = [
    '--headless=new',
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
  const browserEnv = { ...process.env };
  delete browserEnv.DBUS_SESSION_BUS_ADDRESS;
  const proc = spawn(browserBin, args, { stdio: ['ignore', 'pipe', 'pipe'], env: browserEnv });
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

  const portMatch = debugUrl.match(/:(\d+)\//);
  const debugPort = portMatch ? portMatch[1] : '';
  const targetsRes = await fetch(`http://127.0.0.1:${debugPort}/json/list`);
  const targets = await targetsRes.json();
  const pageTarget = targets.find((t) => t.type === 'page') || targets[0];
  if (!pageTarget?.webSocketDebuggerUrl) {
    throw new Error('Could not find CDP page target');
  }

  const cleanup = () => {
    try { proc.kill('SIGTERM'); } catch {}
    setTimeout(() => { try { proc.kill('SIGKILL'); } catch {} }, 1000).unref();
    try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
  };
  return { proc, wsUrl: pageTarget.webSocketDebuggerUrl, cleanup };
}

// Script injected into every document to emulate Windows metrics & classic 17px scrollbars.
const WINDOWS_EMULATION_SCRIPT = `
(() => {
  try {
    const sp = new URLSearchParams(window.location.search || '');
    let urlLang = sp.get('lang') || sp.get('audit_lang') || '';
    if (!urlLang && window.location.hash && window.location.hash.includes('?')) {
      const hsp = new URLSearchParams(window.location.hash.slice(window.location.hash.indexOf('?') + 1));
      urlLang = hsp.get('lang') || '';
    }
    if (urlLang) {
      localStorage.setItem('bothub.lang', urlLang);
      document.documentElement.lang = urlLang;
    }
  } catch {}
  if (window.__pebbleAuditInjected) return;
  window.__pebbleAuditInjected = true;
  window.__applyPebbleAuditMode = function(mode, pseudo) {
    const root = document.documentElement;
    if (mode === 'win-app') {
      root.classList.add('win-app');
      let ctrl = document.querySelector('.win-caption-controls');
      if (!ctrl) {
        ctrl = document.createElement('div');
        ctrl.className = 'win-caption-controls';
        ctrl.setAttribute('data-audit-mock', '1');
        ctrl.style.cssText = 'position:fixed;top:0;right:0;width:138px;height:32px;display:flex;z-index:9999;';
        document.body.appendChild(ctrl);
      }
    } else {
      root.classList.remove('win-app');
      document.querySelectorAll('.win-caption-controls[data-audit-mock="1"]').forEach((el) => el.remove());
    }

    let styleEl = document.getElementById('__pebble_win_audit_style');
    if (!styleEl) {
      styleEl = document.createElement('style');
      styleEl.id = '__pebble_win_audit_style';
      document.head.appendChild(styleEl);
    }
    // Emulate Windows classic 17px scrollbar on auto-scrollbar containers (not thin/none)
    // and Microsoft YaHei / Segoe UI slightly taller metric stress (~1.32x line box).
    if (mode === 'win-app') {
      styleEl.textContent = [
        ':root { --font: "Microsoft YaHei", "Segoe UI", -apple-system, BlinkMacSystemFont, "PingFang SC", sans-serif; }',
        '.__audit-classic-sb::-webkit-scrollbar { width: 17px !important; height: 17px !important; }',
        '.__audit-classic-sb::-webkit-scrollbar-thumb { background: rgba(128,128,128,0.45); }',
      ].join('\\n');
      document.querySelectorAll('div, main, section, aside, nav, ul, ol, pre, textarea').forEach((el) => {
        if (el.scrollHeight <= el.clientHeight && el.scrollWidth <= el.clientWidth) {
          el.classList.remove('__audit-classic-sb');
          return;
        }
        const cs = getComputedStyle(el);
        const scrollable = (cs.overflowY === 'auto' || cs.overflowY === 'scroll' || cs.overflowX === 'auto' || cs.overflowX === 'scroll');
        if (scrollable && cs.scrollbarWidth === 'auto') {
          el.classList.add('__audit-classic-sb');
        } else {
          el.classList.remove('__audit-classic-sb');
        }
      });
    } else {
      styleEl.textContent = '';
      document.querySelectorAll('.__audit-classic-sb').forEach((el) => el.classList.remove('__audit-classic-sb'));
    }

    if (pseudo) {
      const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      const nodes = [];
      while (walker.nextNode()) nodes.push(walker.currentNode);
      for (const n of nodes) {
        const p = n.parentElement;
        if (!p || p.closest('script,style,code,pre')) continue;
        if (p.dataset.auditPseudoDone) continue;
        const txt = (n.nodeValue || '').trim();
        if (txt.length >= 2 && txt.length <= 40) {
          const extra = Math.max(2, Math.ceil(txt.length * 0.35));
          n.nodeValue = txt + ' ' + 'x'.repeat(extra);
          p.dataset.auditPseudoDone = '1';
        }
      }
    }
  };
})();
`;

const GEOMETRY_AUDIT_EXPR = `
(() => {
  const violations = [];
  const isVisible = (el) => {
    if (!el || !el.isConnected) return false;
    const cs = getComputedStyle(el);
    if (cs.display === 'none' || cs.visibility === 'hidden' || parseFloat(cs.opacity) === 0) return false;
    const r = el.getBoundingClientRect();
    if (r.width < 1 || r.height < 1) return false;
    // Skip elements fully off-screen (e.g. closed slide-out drawer/panel)
    if (r.right <= 0 || r.left >= window.innerWidth || r.bottom <= 0 || r.top >= window.innerHeight) return false;
    return true;
  };
  const desc = (el) => {
    const tag = el.tagName.toLowerCase();
    const id = el.id ? '#' + el.id : '';
    const cls = typeof el.className === 'string' && el.className.trim()
      ? '.' + el.className.trim().split(/\\s+/).slice(0, 3).join('.')
      : '';
    const txt = (el.textContent || '').trim().replace(/\\s+/g, ' ').slice(0, 32);
    return tag + id + cls + (txt ? '("' + txt + '")' : '');
  };

  // 0. Detect React ErrorBoundary crash or unrendered Suspense settings body
  const errTitle = document.getElementById('errorBoundaryTitle');
  if (errTitle && isVisible(errTitle)) {
    const errMsg = (document.querySelector('.diag-err')?.textContent || '').trim();
    violations.push({
      rule: 'react-error-boundary',
      selector: '#errorBoundaryTitle',
      detail: errMsg || errTitle.textContent || 'ErrorBoundary triggered',
    });
    return violations;
  }
  const settingsView = document.getElementById('settingsView');
  if (settingsView && !settingsView.hidden && isVisible(settingsView)) {
    const settingsForm = document.getElementById('settingsForm');
    if (settingsForm && settingsForm.childElementCount === 0) {
      violations.push({
        rule: 'empty-settings-body',
        selector: '#settingsForm',
        detail: 'Settings tab body remained empty (Suspense did not mount)',
      });
    }
  }

  // 1. Document horizontal overflow check
  if (document.documentElement.scrollWidth > window.innerWidth + 1) {
    violations.push({
      rule: 'doc-horizontal-overflow',
      selector: 'html',
      detail: 'scrollWidth=' + document.documentElement.scrollWidth + ' > innerWidth=' + window.innerWidth,
    });
  }

  const hasHorizScrollAncestor = (el) => {
    let p = el.parentElement;
    while (p && p !== document.body && p !== document.documentElement) {
      const pcs = getComputedStyle(p);
      if (pcs.overflowX === 'auto' || pcs.overflowX === 'scroll') return true;
      p = p.parentElement;
    }
    return false;
  };

  // 2. Visible buttons/pills/badges/headings vertical clipping & text containment
  const checkSel = 'button, a.btn, a.mp, .mp, .perm, .btn, .task-pill, .ctx-rot-saved-inline, .composer-plan-tag, .mem-badge-n, h1, h2, h3, .side-ft-btn';
  const checked = document.querySelectorAll(checkSel);
  for (const el of checked) {
    if (!isVisible(el)) continue;
    if (el.closest('.win-caption-controls')) continue;
    if (el.classList.contains('sw') || el.getAttribute('role') === 'switch') continue;
    const cs = getComputedStyle(el);
    const hasLineClamp = cs.webkitLineClamp && cs.webkitLineClamp !== 'none';
    const isScrollableY = cs.overflowY === 'auto' || cs.overflowY === 'scroll';
    if (!hasLineClamp && !isScrollableY && el.clientHeight > 0 && el.scrollHeight > el.clientHeight + 2) {
      violations.push({
        rule: 'vertical-clip',
        selector: desc(el),
        detail: 'scrollHeight=' + el.scrollHeight + ' > clientHeight=' + el.clientHeight,
      });
    }

    // Text Range containment check (vertical always; horizontal when not intentional text-overflow: ellipsis)
    const rect = el.getBoundingClientRect();
    // Viewport / card right-edge clipping check for interactive controls outside horizontal scroll strips
    if (!hasHorizScrollAncestor(el)) {
      if (rect.right > window.innerWidth + 1.5) {
        violations.push({
          rule: 'viewport-horizontal-overflow',
          selector: desc(el),
          detail: 'right=' + rect.right.toFixed(1) + ' > innerWidth=' + window.innerWidth,
        });
      } else {
        const card = el.closest('.set-card, .dsetup-card, .dlg');
        if (card && isVisible(card)) {
          const cr = card.getBoundingClientRect();
          if (rect.right > cr.right + 1.5) {
            violations.push({
              rule: 'container-horizontal-overflow',
              selector: desc(el),
              detail: 'right=' + rect.right.toFixed(1) + ' > ' + desc(card) + '.right=' + cr.right.toFixed(1),
            });
          }
        }
      }
    }
    const isEllipsis = cs.textOverflow === 'ellipsis' && cs.overflowX === 'hidden';
    const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    let node;
    while ((node = walker.nextNode())) {
      if (!node.nodeValue || !node.nodeValue.trim()) continue;
      const parentEl = node.parentElement;
      if (parentEl && !isVisible(parentEl)) continue;
      const range = document.createRange();
      range.selectNodeContents(node);
      const rects = range.getClientRects();
      for (const tr of rects) {
        if (tr.width < 0.5 || tr.height < 0.5) continue;
        if (tr.top < rect.top - 2.5 || tr.bottom > rect.bottom + 2.5) {
          violations.push({
            rule: 'text-vertical-overflow',
            selector: desc(el),
            detail: 'text [' + tr.top.toFixed(1) + ',' + tr.bottom.toFixed(1) + '] outside el [' + rect.top.toFixed(1) + ',' + rect.bottom.toFixed(1) + ']',
          });
          break;
        }
        if (!isEllipsis && (tr.left < rect.left - 2.5 || tr.right > rect.right + 2.5)) {
          // Only flag if parent doesn't itself clip with ellipsis
          const pCs = parentEl ? getComputedStyle(parentEl) : cs;
          if (!(pCs.textOverflow === 'ellipsis' && pCs.overflowX === 'hidden')) {
            violations.push({
              rule: 'text-horizontal-overflow',
              selector: desc(el),
              detail: 'text [' + tr.left.toFixed(1) + ',' + tr.right.toFixed(1) + '] outside el [' + rect.left.toFixed(1) + ',' + rect.right.toFixed(1) + ']',
            });
            break;
          }
        }
      }
    }
  }

  // 2b. Check text containment inside cards/dialogs/stat tiles (catches overflowing labels, hints, stat values, switches)
  const cardTextContainers = document.querySelectorAll('.set-card, .dsetup-card, .dlg, .bot-info-page');
  for (const box of cardTextContainers) {
    if (!isVisible(box)) continue;
    const br = box.getBoundingClientRect();
    const limitRight = Math.min(br.right, window.innerWidth) + 1.5;
    const tw = document.createTreeWalker(box, NodeFilter.SHOW_TEXT);
    let tn;
    let boxReported = 0;
    while ((tn = tw.nextNode())) {
      if (boxReported >= 4) break;
      if (!tn.nodeValue || !tn.nodeValue.trim()) continue;
      const pe = tn.parentElement;
      if (!pe || !isVisible(pe)) continue;
      if (pe.closest('code, pre, table, input, textarea, select, button, h1, h2, h3')) continue;
      if (hasHorizScrollAncestor(pe)) continue;
      const pcs = getComputedStyle(pe);
      if (pcs.textOverflow === 'ellipsis' && pcs.overflowX === 'hidden') continue;
      const pr = pe.getBoundingClientRect();
      const range = document.createRange();
      range.selectNodeContents(tn);
      const rects = range.getClientRects();
      for (const tr of rects) {
        if (tr.width < 0.5 || tr.height < 0.5) continue;
        if (tr.right > limitRight) {
          violations.push({
            rule: 'text-horizontal-overflow',
            selector: desc(pe),
            detail: 'text right=' + tr.right.toFixed(1) + ' > container right=' + limitRight.toFixed(1),
          });
          boxReported++;
          break;
        }
        if (tr.right > pr.right + 2.5) {
          violations.push({
            rule: 'text-horizontal-overflow',
            selector: desc(pe),
            detail: 'text [' + tr.left.toFixed(1) + ',' + tr.right.toFixed(1) + '] outside el [' + pr.left.toFixed(1) + ',' + pr.right.toFixed(1) + ']',
          });
          boxReported++;
          break;
        }
      }
    }
  }

  // 3. Under html.win-app: .win-caption-controls ZERO intersection with visible interactive elements or text in headers
  if (document.documentElement.classList.contains('win-app')) {
    const cap = document.querySelector('.win-caption-controls');
    if (cap && isVisible(cap)) {
      const cr = cap.getBoundingClientRect();
      const headerSelectors = '.chat-hd, .set-hd, .bot-info-hd, .stage-topbar, .standalone-grid-bar, .dsetup-head, .unbox-full-head';
      const headers = document.querySelectorAll(headerSelectors);
      for (const hd of headers) {
        if (!isVisible(hd)) continue;
        const items = hd.querySelectorAll('button, a, input, select, h1, h2, h3, span');
        for (const item of items) {
          if (!isVisible(item)) continue;
          const ir = item.getBoundingClientRect();
          const overlapX = Math.min(cr.right, ir.right) - Math.max(cr.left, ir.left);
          const overlapY = Math.min(cr.bottom, ir.bottom) - Math.max(cr.top, ir.top);
          if (overlapX > 1 && overlapY > 1) {
            violations.push({
              rule: 'win-caption-overlap',
              selector: desc(item),
              detail: 'overlaps .win-caption-controls by ' + overlapX.toFixed(1) + 'x' + overlapY.toFixed(1) + 'px',
            });
          }
        }
      }
      // Verify real .win-caption-btn maximize/restore icons never display simultaneously.
      const maxIcon = cap.querySelector('.win-caption-btn .win-icon-max');
      const restoreIcon = cap.querySelector('.win-caption-btn .win-icon-restore');
      if (maxIcon && restoreIcon) {
        const root = document.documentElement;
        const wasMax = root.classList.contains('win-maximized');
        root.classList.remove('win-maximized');
        const maxShowA = getComputedStyle(maxIcon).display !== 'none';
        const resShowA = getComputedStyle(restoreIcon).display !== 'none';
        if (!maxShowA || resShowA) {
          violations.push({
            rule: 'win-caption-icon-toggle',
            selector: '.win-caption-btn',
            detail: 'unmaximized state expects max=visible,restore=none; got max=' + getComputedStyle(maxIcon).display + ',restore=' + getComputedStyle(restoreIcon).display,
          });
        }
        root.classList.add('win-maximized');
        const maxShowB = getComputedStyle(maxIcon).display !== 'none';
        const resShowB = getComputedStyle(restoreIcon).display !== 'none';
        if (maxShowB || !resShowB) {
          violations.push({
            rule: 'win-caption-icon-toggle',
            selector: '.win-caption-btn',
            detail: 'maximized state expects max=none,restore=visible; got max=' + getComputedStyle(maxIcon).display + ',restore=' + getComputedStyle(restoreIcon).display,
          });
        }
        if (!wasMax) root.classList.remove('win-maximized');
      }
    }
  }

  // 4. Adjacent flex siblings in headers/footers/card rows must not overlap horizontally
  const flexBarSelectors = '.chat-hd, .set-hd, .bot-info-hd, .stage-topbar, .side-ft, .unbox-full-foot, .dsetup-card-hd, .set-card-hd, .set-row, .set-group-hd, .seg, .set-subtabs, .hd-acts, .row-inline-sm';
  for (const bar of document.querySelectorAll(flexBarSelectors)) {
    if (!isVisible(bar)) continue;
    const kids = Array.from(bar.children).filter((c) => {
      if (!isVisible(c)) return false;
      const cs = getComputedStyle(c);
      return cs.position !== 'absolute' && cs.position !== 'fixed';
    });
    const rects = kids.map((el) => ({ el, r: el.getBoundingClientRect() }));
    rects.sort((a, b) => a.r.left - b.r.left);
    for (let i = 1; i < rects.length; i++) {
      const prev = rects[i - 1];
      const curr = rects[i];
      // Only compare siblings on the same horizontal row
      const sameRow = Math.min(prev.r.bottom, curr.r.bottom) - Math.max(prev.r.top, curr.r.top) > 4;
      if (sameRow && prev.r.right > curr.r.left + 1.5) {
        violations.push({
          rule: 'flex-sibling-overlap',
          selector: desc(bar),
          detail: desc(prev.el) + ' (right=' + prev.r.right.toFixed(1) + ') overlaps ' + desc(curr.el) + ' (left=' + curr.r.left.toFixed(1) + ')',
        });
      }
    }
  }

  return violations;
})()
`;

const DEFAULT_ROUTES = [
  { name: 'chat', path: '/#/bot/assistant' },
  { name: 'bot-info', path: '/#/bot/assistant?panel=info' },
  { name: 'stage', path: '/#/bot/assistant?panel=stage&kind=new' },
  { name: 'settings-general', path: '/#/settings/general' },
  { name: 'settings-voice', path: '/#/settings/voice' },
  { name: 'settings-system', path: '/#/settings/system' },
  { name: 'settings-models', path: '/#/settings/models' },
  { name: 'settings-quota', path: '/#/settings/quota' },
  { name: 'settings-context', path: '/#/settings/context' },
  { name: 'settings-memory', path: '/#/settings/memory' },
  { name: 'settings-bots', path: '/#/settings/bots' },
  { name: 'settings-projects', path: '/#/settings/projects' },
  { name: 'settings-routines', path: '/#/settings/routines' },
  { name: 'settings-vault', path: '/#/settings/vault' },
  { name: 'settings-devices', path: '/#/settings/remote' },
  { name: 'settings-desktop', path: '/#/settings/desktop' },
  { name: 'desktop-setup', path: '/desktop-setup' },
];

const VIEWPORTS_WEB = [
  { name: '1100x760', width: 1100, height: 760 },
  { name: '960x720', width: 960, height: 720 },
  { name: '821x640', width: 821, height: 640 },
  { name: '680x520', width: 680, height: 520 },
  { name: '390x844', width: 390, height: 844 },
];

const VIEWPORTS_WIN_APP = [
  { name: '1100x760', width: 1100, height: 760 },
  { name: '960x720', width: 960, height: 720 },
  { name: '821x640', width: 821, height: 640 },
  { name: '680x520', width: 680, height: 520 },
];

function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
}

async function waitRouteReady(cdp, routeName) {
  await cdp.eval(`(async () => {
    const name = ${JSON.stringify(routeName)};
    const deadline = Date.now() + 3500;
    const isReady = () => {
      if (document.getElementById('errorBoundaryTitle')) return true;
      if (document.querySelector('.view-pane[data-view-state="leaving"]')) return false;
      if (name.startsWith('settings-')) {
        const sv = document.getElementById('settingsView');
        const sf = document.getElementById('settingsForm');
        return Boolean(sv && !sv.hidden && sf && sf.childElementCount > 0);
      }
      if (name === 'bot-info') {
        return Boolean(document.querySelector('.bot-info-hd'));
      }
      if (name === 'stage') {
        return Boolean(document.querySelector('.stage-topbar'));
      }
      if (name === 'desktop-setup') {
        return Boolean(document.querySelector('.dsetup-page'));
      }
      return Boolean(document.querySelector('.chat-hd'));
    };
    while (Date.now() < deadline && !isReady()) {
      await new Promise((r) => setTimeout(r, 40));
    }
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  })()`);
}

async function waitSettle(cdp) {
  await cdp.eval(`(async () => {
    const deadline = Date.now() + 3500;
    while (Date.now() < deadline) {
      const root = document.getElementById('root');
      if (document.readyState === 'complete' && root && root.childElementCount > 0) break;
      await new Promise((r) => setTimeout(r, 50));
    }
    if (document.fonts && document.fonts.ready) {
      await Promise.race([document.fonts.ready, new Promise((r) => setTimeout(r, 400))]);
    }
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  })()`);
  await sleep(180);
}


const STREAM_FPS_CHUNKS = [
  { text: 'I checked the streaming bubble renderer ', delayMs: 45 },
  { text: 'and traced how incoming SSE chunks flow ', delayMs: 70 },
  { text: 'through `useHubEvents` into `LiveTurnCard`.\n\n', delayMs: 55 },
  { text: 'Key observations:\n', delayMs: 95 },
  { text: '- Uneven bursts should be smoothed by the ', delayMs: 40 },
  { text: 'adaptive **Drip pacer** across frames.\n', delayMs: 80 },
  { text: '- Newly revealed words rise cleanly with ', delayMs: 65 },
  { text: 'zero blur over `170ms` (`pebble-rise`).\n', delayMs: 110 },
  { text: '- Container height eases over `220ms` ', delayMs: 50 },
  { text: 'so adjacent chat messages never snap.\n\n', delayMs: 75 },
  { text: 'Next steps:\n', delayMs: 60 },
  { text: '1. Verify `textProgressFrames` advances smoothly ', delayMs: 90 },
  { text: 'across multiple `requestAnimationFrame` ticks.\n', delayMs: 45 },
  { text: '2. Confirm `p95FrameMs` stays responsive and ', delayMs: 85 },
  { text: 'no severe frame freezes exceed `250ms`.', delayMs: 70 },
];

function percentile(values, p) {
  if (!values.length) return 0;
  const sorted = [...values].sort((a, b) => a - b);
  const idx = Math.min(sorted.length - 1, Math.max(0, Math.ceil((p / 100) * sorted.length) - 1));
  return sorted[idx];
}

async function runStreamFpsAudit(cdp, baseUrl, mockCtx, opts) {
  const botId = 'assistant';
  const baseBot = mockCtx.mock.bots.find((b) => b.id === botId) || mockCtx.mock.bots[0];
  const turnId = `audit-stream-${Date.now()}`;
  const targetUrl = `${baseUrl}/#/bot/${encodeURIComponent(botId)}?lang=en&theme=light`;

  await cdp.send('Emulation.setDeviceMetricsOverride', {
    width: 1280,
    height: 820,
    deviceScaleFactor: 1,
    mobile: false,
  });
  await cdp.send('Page.navigate', { url: targetUrl });
  await waitSettle(cdp);
  await cdp.eval(`(() => {
    try { localStorage.setItem('bothub.lang', 'en'); } catch {}
    document.documentElement.lang = 'en';
    if (window.__applyPebbleAuditMode) window.__applyPebbleAuditMode('web', false);
  })()`);

  // Wait briefly for the SPA EventSource to subscribe to /api/events.
  const sseDeadline = Date.now() + 2500;
  while (mockCtx.sseClients.size === 0 && Date.now() < sseDeadline) {
    await sleep(40);
  }
  const sseConnected = mockCtx.sseClients.size > 0;

  // Kick off active busy turn so LiveTurnCard mounts before rAF sampling.
  const startedAt = Date.now();
  mockCtx.broadcastSse('bot_status', {
    ...baseBot,
    id: botId,
    busy: true,
    running: true,
    liveTurn: {
      turnId,
      startedAt,
      tools: ['read_file'],
      toolCount: 1,
      lastTool: 'read_file',
    },
  });
  await sleep(60);

  // Start in-page rAF sampler measuring frames, text advancement, and bubble height jumps.
  await cdp.eval(`(() => {
    if (window.__pebbleStreamFpsRaf) cancelAnimationFrame(window.__pebbleStreamFpsRaf);
    const state = {
      running: true,
      startTs: 0,
      lastTs: 0,
      totalFrames: 0,
      frameDeltas: [],
      textProgressFrames: 0,
      lastTextLen: -1,
      firstTextLen: -1,
      finalTextLen: 0,
      lastHeight: -1,
      firstHeight: -1,
      finalHeight: 0,
      maxSingleFrameHeightJumpPx: 0,
      bubbleSeen: false,
    };
    window.__pebbleStreamFpsState = state;
    const step = (ts) => {
      if (!state.running) return;
      if (state.startTs === 0) state.startTs = ts;
      if (state.lastTs > 0) {
        state.frameDeltas.push(ts - state.lastTs);
      }
      state.lastTs = ts;
      state.totalFrames += 1;

      const bubble = document.querySelector('.live-tl-prose-bubble.is-active')
        || document.querySelector('.live-tl-prose-bubble')
        || document.querySelector('.live-turn-row .bubble');
      if (bubble) {
        state.bubbleSeen = true;
        const body = bubble.querySelector('.live-prose-body') || bubble;
        const textLen = (body.textContent || '').trim().length;
        const rectH = bubble.getBoundingClientRect().height;
        if (state.firstTextLen < 0 && textLen > 0) state.firstTextLen = textLen;
        if (state.lastTextLen >= 0 && textLen > state.lastTextLen) {
          state.textProgressFrames += 1;
        }
        state.lastTextLen = textLen;
        state.finalTextLen = textLen;

        if (state.firstHeight < 0 && rectH > 0) state.firstHeight = rectH;
        if (state.lastHeight >= 0 && rectH > state.lastHeight) {
          const jump = rectH - state.lastHeight;
          if (jump > state.maxSingleFrameHeightJumpPx) {
            state.maxSingleFrameHeightJumpPx = jump;
          }
        }
        state.lastHeight = rectH;
        state.finalHeight = rectH;
      }

      window.__pebbleStreamFpsRaf = requestAnimationFrame(step);
    };
    window.__pebbleStreamFpsRaf = requestAnimationFrame(step);
  })()`);

  // Stream realistic uneven prose chunks over ~1s via SSE turn_chunk.
  const streamStart = Date.now();
  let cumulative = '';
  for (const item of STREAM_FPS_CHUNKS) {
    cumulative += item.text;
    mockCtx.broadcastSse('turn_chunk', {
      botId,
      turnId,
      chunk: item.text,
      interimKind: 'prose',
      interimText: cumulative,
      segmentSeq: 1,
      interimOrder: 1,
    });
    await sleep(item.delayMs);
  }
  const streamDurationMs = Date.now() - streamStart;

  // Brief tail window so adaptive Drip pacer and height easing finish rendering.
  await sleep(320);

  const raw = await cdp.eval(`(() => {
    const s = window.__pebbleStreamFpsState;
    if (s) s.running = false;
    if (window.__pebbleStreamFpsRaf) {
      cancelAnimationFrame(window.__pebbleStreamFpsRaf);
      window.__pebbleStreamFpsRaf = 0;
    }
    return s ? {
      durationMs: Math.max(0, s.lastTs - s.startTs),
      totalFrames: s.totalFrames,
      frameDeltas: s.frameDeltas,
      textProgressFrames: s.textProgressFrames,
      firstTextLen: s.firstTextLen,
      finalTextLen: s.finalTextLen,
      firstHeightPx: s.firstHeight,
      finalHeightPx: s.finalHeight,
      maxSingleFrameHeightJumpPx: s.maxSingleFrameHeightJumpPx,
      bubbleSeen: s.bubbleSeen,
    } : null;
  })()`);

  // Cleanly end the mock live turn.
  mockCtx.broadcastSse('bot_status', { ...baseBot, id: botId, busy: false, running: false });

  const durationMs = raw?.durationMs || 0;
  const durationSec = durationMs > 0 ? durationMs / 1000 : 0;
  const totalFrames = raw?.totalFrames || 0;
  const frameDeltas = Array.isArray(raw?.frameDeltas) ? raw.frameDeltas : [];
  const effectiveFps = durationSec > 0 ? totalFrames / durationSec : 0;
  const p95FrameMs = percentile(frameDeltas, 95);
  const maxFrameMs = frameDeltas.length ? Math.max(...frameDeltas) : 0;
  const droppedFrames = frameDeltas.filter((d) => d > 50).length;
  const droppedFrameRatio = frameDeltas.length ? droppedFrames / frameDeltas.length : 0;
  const textProgressFrames = raw?.textProgressFrames || 0;
  const maxSingleFrameHeightJumpPx = raw?.maxSingleFrameHeightJumpPx || 0;

  const failures = [];
  if (!sseConnected) failures.push('SSE client did not connect to /api/events');
  if (!raw?.bubbleSeen) failures.push('LiveTurnCard prose bubble was not rendered');
  if ((raw?.finalTextLen || 0) === 0) failures.push('Prose bubble remained empty during streaming');
  if (textProgressFrames < opts.minTextFrames) {
    failures.push(`textProgressFrames ${textProgressFrames} < ${opts.minTextFrames}`);
  }
  if (effectiveFps < opts.minStreamFps) {
    failures.push(`effectiveFps ${effectiveFps.toFixed(1)} < ${opts.minStreamFps}`);
  }
  if (maxFrameMs > 250) {
    failures.push(`maxFrameMs ${maxFrameMs.toFixed(1)}ms > 250ms freeze threshold`);
  }

  const round2 = (n) => Math.round(n * 100) / 100;
  return {
    passed: failures.length === 0,
    sseConnected,
    bubbleSeen: Boolean(raw?.bubbleSeen),
    chunkCount: STREAM_FPS_CHUNKS.length,
    streamDurationMs,
    durationMs: round2(durationMs),
    totalFrames,
    effectiveFps: round2(effectiveFps),
    textProgressFrames,
    p95FrameMs: round2(p95FrameMs),
    maxFrameMs: round2(maxFrameMs),
    droppedFrames,
    droppedFrameRatio: round2(droppedFrameRatio),
    firstTextLen: raw?.firstTextLen ?? -1,
    finalTextLen: raw?.finalTextLen ?? 0,
    firstHeightPx: round2(raw?.firstHeightPx ?? -1),
    finalHeightPx: round2(raw?.finalHeightPx ?? 0),
    maxSingleFrameHeightJumpPx: round2(maxSingleFrameHeightJumpPx),
    thresholds: {
      minStreamFps: opts.minStreamFps,
      minTextFrames: opts.minTextFrames,
      maxFreezeMs: 250,
    },
    failures,
  };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (!fs.existsSync(path.join(opts.distDir, 'index.html'))) {
    console.error(`ERROR: dist directory missing index.html: ${opts.distDir}`);
    console.error('Run `npm --prefix web run build` first.');
    process.exit(2);
  }

  const browserBin = findBrowser(opts.browser);
  const mockCtx = await startMockServer(opts.distDir);
  const { server, baseUrl } = mockCtx;
  const { wsUrl, cleanup } = await launchBrowser(browserBin);
  const cdp = new CDPClient(wsUrl);

  const routes = opts.routes
    ? opts.routes.map((r) => {
        const preset = DEFAULT_ROUTES.find((d) => d.name === r);
        if (preset) return preset;
        return { name: r.replace(/[^a-zA-Z0-9_-]+/g, '_'), path: r.startsWith('/') ? r : `/#/${r}` };
      })
    : DEFAULT_ROUTES;

  const allFailures = [];
  let totalChecks = 0;
  let streamFps = null;

  try {
    await cdp.connect();
    await cdp.send('Page.enable');
    await cdp.send('Runtime.enable');
    await cdp.send('Page.addScriptToEvaluateOnNewDocument', { source: WINDOWS_EMULATION_SCRIPT });

    const spaRoutes = opts.streamFpsOnly ? [] : routes.filter((r) => r.path.startsWith('/#/'));
    const pageRoutes = opts.streamFpsOnly ? [] : routes.filter((r) => !r.path.startsWith('/#/'));
    const routeGroups = [
      ...(spaRoutes.length > 0 ? [{ kind: 'spa', routes: spaRoutes }] : []),
      ...pageRoutes.map((r) => ({ kind: `page:${r.path}`, routes: [r] })),
    ];

    for (const lang of opts.langs) {
      for (const group of routeGroups) {
        let loaded = false;
        for (const mode of opts.modes) {
          const viewports = mode === 'win-app' ? VIEWPORTS_WIN_APP : VIEWPORTS_WEB;
          for (const vp of viewports) {
            await cdp.send('Emulation.setDeviceMetricsOverride', {
              width: vp.width,
              height: vp.height,
              deviceScaleFactor: mode === 'win-app' ? 1.25 : 1,
              mobile: vp.width <= 480,
            });

            for (const route of group.routes) {
              totalChecks++;
              const isSpaHash = route.path.startsWith('/#/');
              const sep = route.path.includes('?') ? '&' : '?';
              const hashPart = isSpaHash ? `${route.path.slice(1)}${sep}lang=${encodeURIComponent(lang)}&theme=light` : '';
              const fullUrl = isSpaHash
                ? `${baseUrl}/?audit_lang=${encodeURIComponent(lang)}${hashPart}`
                : `${baseUrl}${route.path}?lang=${encodeURIComponent(lang)}`;

              if (loaded) {
                if (isSpaHash) {
                  await cdp.eval(`(() => {
                    try { localStorage.setItem('bothub.lang', ${JSON.stringify(lang)}); } catch {}
                    if (window.location.hash !== ${JSON.stringify(hashPart)}) {
                      window.location.hash = ${JSON.stringify(hashPart)};
                    }
                  })()`);
                }
                await waitRouteReady(cdp, route.name);
              } else {
                await cdp.send('Page.navigate', { url: fullUrl });
                loaded = true;
                await waitSettle(cdp);
                await waitRouteReady(cdp, route.name);
              }

              await cdp.eval(`(() => {
                try { localStorage.setItem('bothub.lang', ${JSON.stringify(lang)}); } catch {}
                document.documentElement.lang = ${JSON.stringify(lang)};
                if (window.__applyPebbleAuditMode) {
                  window.__applyPebbleAuditMode(${JSON.stringify(mode)}, ${JSON.stringify(opts.pseudo)});
                }
              })()`);
              await sleep(60);

              const violations = await cdp.eval(GEOMETRY_AUDIT_EXPR);
              if (Array.isArray(violations) && violations.length > 0) {
                fs.mkdirSync(opts.outDir, { recursive: true });
                const slug = `${mode}_${lang}_${vp.name}_${route.name}`;
                const shotPath = path.join(opts.outDir, `${slug}.png`);
                try {
                  const shot = await cdp.send('Page.captureScreenshot', { format: 'png' });
                  if (shot?.data) {
                    fs.writeFileSync(shotPath, Buffer.from(shot.data, 'base64'));
                  }
                } catch {
                  // ignore screenshot error
                }
                allFailures.push({ mode, lang, viewport: vp.name, route: route.name, screenshot: shotPath, violations });
                console.error(`FAIL [${mode} | ${lang} | ${vp.name} | ${route.name}] (${violations.length} violation(s)):`);
                for (const v of violations.slice(0, 8)) {
                  console.error(`  - [${v.rule}] ${v.selector}: ${v.detail}`);
                }
              } else if (opts.keepScreenshots) {
                fs.mkdirSync(opts.outDir, { recursive: true });
                const slug = `ok_${mode}_${lang}_${vp.name}_${route.name}`;
                const shotPath = path.join(opts.outDir, `${slug}.png`);
                try {
                  const shot = await cdp.send('Page.captureScreenshot', { format: 'png' });
                  if (shot?.data) fs.writeFileSync(shotPath, Buffer.from(shot.data, 'base64'));
                } catch {}
              }
            }
          }
        }
      }
    }

    if (!opts.skipStreamFps) {
      streamFps = await runStreamFpsAudit(cdp, baseUrl, mockCtx, opts);
      console.log(
        `Stream FPS audit: effectiveFps=${streamFps.effectiveFps}, textProgressFrames=${streamFps.textProgressFrames}, `
        + `p95FrameMs=${streamFps.p95FrameMs}, maxFrameMs=${streamFps.maxFrameMs}, `
        + `droppedRatio=${streamFps.droppedFrameRatio}, maxHeightJumpPx=${streamFps.maxSingleFrameHeightJumpPx} `
        + `(${streamFps.passed ? 'PASS' : 'FAIL'})`
      );
      if (!streamFps.passed) {
        for (const msg of streamFps.failures) {
          console.error(`  - [stream-fps] ${msg}`);
        }
      }
    }
  } finally {
    cdp.close();
    cleanup();
    for (const clientRes of mockCtx.sseClients) {
      try { clientRes.end(); } catch {}
    }
    mockCtx.sseClients.clear();
    server.close();
  }

  const streamFailed = Boolean(streamFps && !streamFps.passed);
  if (allFailures.length > 0 || streamFailed) {
    fs.mkdirSync(opts.outDir, { recursive: true });
    const reportPath = path.join(opts.outDir, 'report.json');
    fs.writeFileSync(
      reportPath,
      JSON.stringify({ totalChecks, failedChecks: allFailures.length, failures: allFailures, streamFps }, null, 2) + '\n'
    );
    const reason = allFailures.length > 0 && streamFailed
      ? `${allFailures.length}/${totalChecks} matrix states failed + stream-fps failed`
      : streamFailed
        ? 'stream-fps failed'
        : `${allFailures.length}/${totalChecks} matrix states failed`;
    console.error(`\nweb-layout-audit: FAILED (${reason}). Report: ${reportPath}`);
    process.exit(1);
  }

  if (opts.streamFpsOnly) {
    fs.mkdirSync(opts.outDir, { recursive: true });
    const reportPath = path.join(opts.outDir, 'report.json');
    fs.writeFileSync(reportPath, JSON.stringify({ totalChecks: 0, failedChecks: 0, failures: [], streamFps }, null, 2) + '\n');
    console.log(`web-layout-audit: PASS (stream-fps only; report=${reportPath}; browser=${path.basename(browserBin)})`);
    return;
  }

  console.log(`web-layout-audit: PASS (${totalChecks}/${totalChecks} matrix states clean, 0 violations; browser=${path.basename(browserBin)})`);
}

main().catch((err) => {
  console.error('web-layout-audit fatal:', err);
  process.exit(1);
});
