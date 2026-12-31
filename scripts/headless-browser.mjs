/**
 * Shared zero-dependency headless Chromium discovery, launch flags, and
 * macOS zero-display-wake screenshot helpers for audit and E2E scripts.
 *
 * Why macOS needs both parts:
 * 1. Launching full Google Chrome.app with `--headless=new` registers
 *    com.google.Chrome with LaunchServices / WindowServer. Preferring
 *    `chrome-headless-shell` (a pure non-.app binary, omitting `--headless=new`)
 *    avoids GUI app activation and daily-browser singleton hijacking.
 * 2. Even inside `chrome-headless-shell`, Chromium's CDP `Page.captureScreenshot`
 *    unconditionally calls `WebContentsImpl::IncrementCapturerCount(..., stay_awake=true)`,
 *    which acquires `IOPMAssertionCreateWithName(kIOPMAssertionTypeNoDisplaySleep, "Capturing")`
 *    and causes `powerd` to wake an asleep macOS display.
 *    Rendering via `Page.printToPDF` with `Emulation.setEmulatedMedia({ media: 'screen' })`
 *    and rasterizing with built-in `/usr/bin/sips` produces crisp viewport PNGs with
 *    zero `NoDisplaySleepAssertion` power assertions.
 */

import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync } from 'node:child_process';

const HEADLESS_SHELL_BASENAMES = new Set([
  'chrome-headless-shell',
  'chrome-headless-shell.exe',
  'headless_shell',
  'headless_shell.exe',
]);

export function isHeadlessShellBinary(binPath) {
  if (!binPath) return false;
  return HEADLESS_SHELL_BASENAMES.has(path.basename(String(binPath).replace(/\\/g, '/')).toLowerCase());
}

export function compareVersionStrings(a, b) {
  let ia = 0;
  let ib = 0;
  const sa = String(a);
  const sb = String(b);
  const isDigit = (c) => c >= '0' && c <= '9';
  while (ia < sa.length && ib < sb.length) {
    const da = isDigit(sa[ia]);
    const db = isDigit(sb[ib]);
    if (da && db) {
      let ja = ia;
      while (ja < sa.length && isDigit(sa[ja])) ja++;
      let jb = ib;
      while (jb < sb.length && isDigit(sb[jb])) jb++;
      const na = BigInt(sa.slice(ia, ja));
      const nb = BigInt(sb.slice(ib, jb));
      if (na !== nb) return na > nb ? 1 : -1;
      ia = ja;
      ib = jb;
      continue;
    }
    if (sa[ia] !== sb[ib]) return sa[ia] > sb[ib] ? 1 : -1;
    ia++;
    ib++;
  }
  if (sa.length !== sb.length) return sa.length > sb.length ? 1 : -1;
  return 0;
}

function defaultIsExecutable(p, platform) {
  try {
    const st = fs.statSync(p);
    if (!st.isFile()) return false;
    if (platform !== 'win32') {
      fs.accessSync(p, fs.constants.X_OK);
    }
    return true;
  } catch {
    return false;
  }
}

function defaultReadDirNames(dir) {
  try {
    return fs.readdirSync(dir, { withFileTypes: true })
      .filter((e) => e.isDirectory())
      .map((e) => e.name);
  } catch {
    return [];
  }
}

function defaultWhich(name) {
  try {
    return execFileSync('which', [name], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
  } catch {
    return '';
  }
}

function darwinArchOrder(arch, arm64Name, x64Name, genericName) {
  if (arch === 'x64') return [x64Name, genericName, arm64Name];
  return [arm64Name, genericName, x64Name];
}

function linuxHeadlessArchOrder(arch) {
  if (arch === 'arm64') return ['chrome-headless-shell-linux-arm64', 'chrome-headless-shell-linux64'];
  return ['chrome-headless-shell-linux64', 'chrome-headless-shell-linux-arm64'];
}

function darwinArchPriority(arch, name) {
  const lower = String(name).toLowerCase();
  const isArm = lower.includes('arm64') || lower.includes('mac_arm');
  const isX64 = lower.includes('x64') || lower.includes('x86_64');
  if (arch === 'x64') {
    if (isX64) return 2;
    if (!isArm) return 1;
    return 0;
  }
  if (isArm) return 2;
  if (!isX64) return 1;
  return 0;
}

function sortDarwinArchVersionsDesc(arch, names) {
  return [...names].sort((a, b) => {
    const pa = darwinArchPriority(arch, a);
    const pb = darwinArchPriority(arch, b);
    if (pa !== pb) return pb - pa;
    return compareVersionStrings(b, a);
  });
}

function sortVersionsDesc(names) {
  return [...names].sort((a, b) => compareVersionStrings(b, a));
}

function findNewestBinaryInDir(root, binName, archSubdirs, ctx) {
  const direct = path.join(root, binName);
  if (ctx.isExecutable(direct)) return direct;
  for (const sub of archSubdirs) {
    const p = path.join(root, sub, binName);
    if (ctx.isExecutable(p)) return p;
  }
  const dirs = sortDarwinArchVersionsDesc(ctx.arch, ctx.readDirNames(root));
  for (const d of dirs) {
    const base = path.join(root, d);
    const nestedDirect = path.join(base, binName);
    if (ctx.isExecutable(nestedDirect)) return nestedDirect;
    for (const sub of archSubdirs) {
      const p = path.join(base, sub, binName);
      if (ctx.isExecutable(p)) return p;
    }
  }
  return '';
}

function playwrightCacheRoots(ctx) {
  const roots = [];
  const custom = String(ctx.env.PLAYWRIGHT_BROWSERS_PATH || '').trim();
  if (custom && custom !== '0') roots.push(custom);
  if (ctx.homeDir) {
    if (ctx.platform === 'darwin') {
      roots.push(path.join(ctx.homeDir, 'Library', 'Caches', 'ms-playwright'));
    }
    roots.push(path.join(ctx.homeDir, '.cache', 'ms-playwright'));
  }
  return roots;
}

function findNewestPlaywrightHeadlessShell(root, archSubdirs, ctx) {
  const dirs = sortVersionsDesc(
    ctx.readDirNames(root).filter((n) => n.startsWith('chromium_headless_shell-')),
  );
  for (const d of dirs) {
    const base = path.join(root, d);
    for (const sub of archSubdirs) {
      const p = path.join(base, sub, 'chrome-headless-shell');
      if (ctx.isExecutable(p)) return p;
    }
    for (const legacy of [
      path.join(base, 'chrome-mac', 'headless_shell'),
      path.join(base, 'chrome-linux', 'headless_shell'),
      path.join(base, 'chrome-headless-shell'),
    ]) {
      if (ctx.isExecutable(legacy)) return legacy;
    }
  }
  return '';
}

function findDarwinHeadlessShell(ctx) {
  const fromPath = ctx.which('chrome-headless-shell');
  if (fromPath && ctx.isExecutable(fromPath)) return fromPath;

  for (const p of ['/opt/homebrew/bin/chrome-headless-shell', '/usr/local/bin/chrome-headless-shell']) {
    if (ctx.isExecutable(p)) return p;
  }

  const archSubdirs = darwinArchOrder(
    ctx.arch,
    'chrome-headless-shell-mac-arm64',
    'chrome-headless-shell-mac-x64',
    'chrome-headless-shell-mac',
  );

  if (ctx.homeDir) {
    const cacheRoots = [
      path.join(ctx.homeDir, 'Library', 'Caches', 'pebble', 'chrome-headless-shell'),
      path.join(ctx.homeDir, '.cache', 'pebble', 'chrome-headless-shell'),
    ];
    for (const root of cacheRoots) {
      const found = findNewestBinaryInDir(root, 'chrome-headless-shell', archSubdirs, ctx);
      if (found) return found;
    }
  }

  for (const root of playwrightCacheRoots(ctx)) {
    const found = findNewestPlaywrightHeadlessShell(root, archSubdirs, ctx);
    if (found) return found;
  }

  if (ctx.homeDir) {
    for (const root of [
      path.join(ctx.homeDir, '.cache', 'puppeteer', 'chrome-headless-shell'),
      path.join(ctx.homeDir, 'Library', 'Caches', 'puppeteer', 'chrome-headless-shell'),
    ]) {
      const found = findNewestBinaryInDir(root, 'chrome-headless-shell', archSubdirs, ctx);
      if (found) return found;
    }

    const t3Root = path.join(ctx.homeDir, '.t3', 'tools', 'chrome-headless-shell');
    for (const archDir of darwinArchOrder(ctx.arch, 'mac-arm64', 'mac-x64', 'mac')) {
      const found = findNewestBinaryInDir(path.join(t3Root, archDir), 'chrome-headless-shell', archSubdirs, ctx);
      if (found) return found;
    }
    const agentFound = findNewestBinaryInDir(
      path.join(ctx.homeDir, '.agent-browser', 'browsers'),
      'chrome-headless-shell',
      archSubdirs,
      ctx,
    );
    if (agentFound) return agentFound;
  }

  return '';
}

function findDarwinChromeForTesting(ctx) {
  const direct = [
    '/Applications/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing',
    ...(ctx.homeDir ? [path.join(ctx.homeDir, 'Applications', 'Google Chrome for Testing.app', 'Contents', 'MacOS', 'Google Chrome for Testing')] : []),
  ];
  for (const p of direct) {
    if (ctx.isExecutable(p)) return p;
  }

  const archSubdirs = darwinArchOrder(ctx.arch, 'chrome-mac-arm64', 'chrome-mac-x64', 'chrome-mac');
  for (const root of playwrightCacheRoots(ctx)) {
    const dirs = sortVersionsDesc(ctx.readDirNames(root).filter((n) => n.startsWith('chromium-')));
    for (const d of dirs) {
      const base = path.join(root, d);
      for (const sub of archSubdirs) {
        for (const rel of [
          path.join(sub, 'Google Chrome for Testing.app', 'Contents', 'MacOS', 'Google Chrome for Testing'),
          path.join(sub, 'Chromium.app', 'Contents', 'MacOS', 'Chromium'),
        ]) {
          const p = path.join(base, rel);
          if (ctx.isExecutable(p)) return p;
        }
      }
    }
  }

  if (ctx.homeDir) {
    for (const root of [
      path.join(ctx.homeDir, '.cache', 'puppeteer', 'chrome'),
      path.join(ctx.homeDir, 'Library', 'Caches', 'puppeteer', 'chrome'),
    ]) {
      const dirs = sortDarwinArchVersionsDesc(ctx.arch, ctx.readDirNames(root));
      for (const d of dirs) {
        const base = path.join(root, d);
        for (const sub of archSubdirs) {
          const p = path.join(base, sub, 'Google Chrome for Testing.app', 'Contents', 'MacOS', 'Google Chrome for Testing');
          if (ctx.isExecutable(p)) return p;
        }
      }
    }
  }

  return '';
}

function findLinuxHeadlessShell(ctx) {
  const fromPath = ctx.which('chrome-headless-shell');
  if (fromPath && ctx.isExecutable(fromPath)) return fromPath;
  const archSubdirs = linuxHeadlessArchOrder(ctx.arch);
  const cacheRoots = [];
  const xdg = String(ctx.env.XDG_CACHE_HOME || '').trim();
  if (xdg) cacheRoots.push(path.join(xdg, 'pebble', 'chrome-headless-shell'));
  if (ctx.homeDir) cacheRoots.push(path.join(ctx.homeDir, '.cache', 'pebble', 'chrome-headless-shell'));
  for (const root of cacheRoots) {
    const found = findNewestBinaryInDir(root, 'chrome-headless-shell', archSubdirs, ctx);
    if (found) return found;
  }
  for (const root of playwrightCacheRoots(ctx)) {
    const found = findNewestPlaywrightHeadlessShell(root, archSubdirs, ctx);
    if (found) return found;
  }
  return '';
}

export function findHeadlessBrowser(preferred = '', options = {}) {
  const platform = options.platform || process.platform;
  const arch = options.arch || process.arch;
  const headed = Boolean(options.headed);
  const env = options.env || process.env;
  const homeDir = options.homeDir !== undefined ? options.homeDir : os.homedir();
  const isExecutable = options.isExecutable || ((p) => defaultIsExecutable(p, platform));
  const readDirNames = options.readDirNames || defaultReadDirNames;
  const which = options.which || defaultWhich;
  const ctx = { platform, arch, headed, env, homeDir, isExecutable, readDirNames, which };

  if (preferred && isExecutable(preferred)) return preferred;

  const alias = String(preferred || '').trim().toLowerCase();
  if (alias === 'headless-shell' || alias === 'chrome-headless-shell') {
    const found = platform === 'darwin' ? findDarwinHeadlessShell(ctx) : findLinuxHeadlessShell(ctx);
    if (found) return found;
  }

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
    if (platform === 'darwin') {
      for (const c of aliasMap[alias].mac) {
        if (isExecutable(c)) return c;
      }
    }
    for (const name of aliasMap[alias].bin) {
      const resolved = which(name);
      if (resolved && isExecutable(resolved)) return resolved;
    }
  }

  if (platform === 'darwin') {
    if (!headed) {
      // 1. Strongly prefer pure non-.app chrome-headless-shell.
      const shell = findDarwinHeadlessShell(ctx);
      if (shell) return shell;

      // 2. Prefer distinct-bundle Chromium binaries over daily-driver Chrome.app.
      const cft = findDarwinChromeForTesting(ctx);
      if (cft) return cft;

      const distinctApps = [
        '/Applications/Chromium.app/Contents/MacOS/Chromium',
        '/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary',
        '/Applications/Google Chrome Beta.app/Contents/MacOS/Google Chrome Beta',
        '/Applications/Google Chrome Dev.app/Contents/MacOS/Google Chrome Dev',
        ...(homeDir
          ? [
              path.join(homeDir, 'Applications', 'Chromium.app', 'Contents', 'MacOS', 'Chromium'),
              path.join(homeDir, 'Applications', 'Google Chrome Canary.app', 'Contents', 'MacOS', 'Google Chrome Canary'),
            ]
          : []),
      ];
      for (const c of distinctApps) {
        if (isExecutable(c)) return c;
      }
    }

    // Headed mode or safe fallback when chrome-headless-shell is unavailable.
    const macFallbacks = [
      '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
      '/Applications/Chromium.app/Contents/MacOS/Chromium',
      '/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge',
    ];
    for (const c of macFallbacks) {
      if (isExecutable(c)) return c;
    }
  } else if (!headed) {
    const shell = findLinuxHeadlessShell(ctx);
    if (shell) return shell;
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
    const resolved = which(name);
    if (resolved && isExecutable(resolved)) return resolved;
  }

  throw new Error(
    'No headless Edge/Chrome/Chromium binary found. Pass --browser <path> or set WEB_LAYOUT_AUDIT_BROWSER.',
  );
}

export function buildHeadlessModeArgs(browserBin, options = {}) {
  const headed = Boolean(options.headed);
  const platform = options.platform || process.platform;
  const preferFrameRateLimitOnMacFullChrome = options.preferFrameRateLimitOnMacFullChrome !== false;
  if (headed) return [];
  if (isHeadlessShellBinary(browserBin)) {
    // chrome-headless-shell is natively headless; omit --headless=new and use software GPU path.
    return ['--disable-gpu'];
  }
  return [
    '--headless=new',
    ...(platform === 'darwin' && preferFrameRateLimitOnMacFullChrome ? ['--disable-frame-rate-limit'] : ['--disable-gpu']),
  ];
}

async function resolveViewportMetrics(cdp, options) {
  let width = Number(options.width) || 0;
  let height = Number(options.height) || 0;
  let dpr = Number(options.deviceScaleFactor) || 0;
  if (width > 0 && height > 0 && dpr > 0) {
    return { width, height, deviceScaleFactor: dpr };
  }
  try {
    const metrics = await cdp.eval(`({
      width: Math.max(1, Math.round(window.innerWidth || document.documentElement.clientWidth || 1280)),
      height: Math.max(1, Math.round(window.innerHeight || document.documentElement.clientHeight || 800)),
      deviceScaleFactor: Number(window.devicePixelRatio) || 1
    })`);
    if (!width) width = Number(metrics?.width) || 1280;
    if (!height) height = Number(metrics?.height) || 800;
    if (!dpr) dpr = Number(metrics?.deviceScaleFactor) || 1;
  } catch {
    if (!width) width = 1280;
    if (!height) height = 800;
    if (!dpr) dpr = 1;
  }
  return { width, height, deviceScaleFactor: dpr };
}

/**
 * Capture a viewport PNG screenshot via CDP without waking a sleeping macOS display.
 *
 * On macOS headless runs, uses `Page.printToPDF` under `media: "screen"` plus
 * built-in `/usr/bin/sips` rasterization so Chromium never acquires
 * `NoDisplaySleepAssertion "Capturing"`. On non-macOS or headed runs, uses
 * standard `Page.captureScreenshot`.
 */
export async function captureScreenshotPng(cdp, options = {}) {
  const platform = options.platform || process.platform;
  const headed = Boolean(options.headed);
  const outPath = options.outPath || '';
  const useZeroWakePdf = platform === 'darwin' && !headed;

  if (!useZeroWakePdf) {
    const shot = await cdp.send('Page.captureScreenshot', { format: 'png' });
    if (!shot?.data) {
      throw new Error('Page.captureScreenshot returned empty image data');
    }
    const buf = Buffer.from(shot.data, 'base64');
    if (outPath) {
      fs.mkdirSync(path.dirname(outPath), { recursive: true });
      fs.writeFileSync(outPath, buf);
    }
    return buf;
  }

  const { width, height, deviceScaleFactor } = await resolveViewportMetrics(cdp, options);
  const pxWidth = Math.max(1, Math.round(width * deviceScaleFactor));
  const pxHeight = Math.max(1, Math.round(height * deviceScaleFactor));

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pebble-shot-'));
  const tmpPdf = path.join(tmpDir, 'page.pdf');
  const tmpPng = outPath || path.join(tmpDir, 'page.png');
  if (outPath) {
    fs.mkdirSync(path.dirname(outPath), { recursive: true });
  }

  try {
    await cdp.send('Emulation.setEmulatedMedia', { media: 'screen' });
    const pdf = await cdp.send('Page.printToPDF', {
      printBackground: true,
      preferCSSPageSize: false,
      paperWidth: width / 96,
      paperHeight: height / 96,
      marginTop: 0,
      marginBottom: 0,
      marginLeft: 0,
      marginRight: 0,
      pageRanges: '1',
    });
    if (!pdf?.data) {
      throw new Error('Page.printToPDF returned empty PDF data');
    }
    fs.writeFileSync(tmpPdf, Buffer.from(pdf.data, 'base64'));
    execFileSync(
      '/usr/bin/sips',
      ['-s', 'format', 'png', '-z', String(pxHeight), String(pxWidth), tmpPdf, '--out', tmpPng],
      { stdio: ['ignore', 'ignore', 'pipe'] },
    );
    return fs.readFileSync(tmpPng);
  } finally {
    try {
      await cdp.send('Emulation.setEmulatedMedia', { media: '' });
    } catch {
      // ignore cleanup error
    }
    try {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    } catch {
      // ignore cleanup error
    }
  }
}
