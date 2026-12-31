import test from 'node:test';
import assert from 'node:assert/strict';
import path from 'node:path';

import {
  buildHeadlessModeArgs,
  captureScreenshotPng,
  compareVersionStrings,
  findHeadlessBrowser,
  isHeadlessShellBinary,
} from './headless-browser.mjs';

test('isHeadlessShellBinary identifies chrome-headless-shell variants', () => {
  assert.equal(isHeadlessShellBinary('/Users/test/.t3/tools/chrome-headless-shell/mac-arm64/158.0.8127.88/chrome-headless-shell'), true);
  assert.equal(isHeadlessShellBinary('/cache/chromium_headless_shell-1208/chrome-mac/headless_shell'), true);
  assert.equal(isHeadlessShellBinary('C:\\tools\\chrome-headless-shell.exe'), true);
  assert.equal(isHeadlessShellBinary('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'), false);
  assert.equal(isHeadlessShellBinary('/usr/bin/chromium'), false);
});

test('compareVersionStrings sorts numeric segments naturally', () => {
  assert.ok(compareVersionStrings('158.0.8127.88', '158.0.8127.9') > 0);
  assert.ok(compareVersionStrings('chromium_headless_shell-1208', 'chromium_headless_shell-999') > 0);
  assert.equal(compareVersionStrings('158.0.8127.88', '158.0.8127.88'), 0);
});

test('findHeadlessBrowser prefers chrome-headless-shell over Chrome.app on macOS headless', () => {
  const chsOld = '/Users/test/.t3/tools/chrome-headless-shell/mac-arm64/158.0.8127.9/chrome-headless-shell';
  const chsNew = '/Users/test/.t3/tools/chrome-headless-shell/mac-arm64/158.0.8127.88/chrome-headless-shell';
  const chromeApp = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
  const existing = new Set([chsOld, chsNew, chromeApp]);
  const dirs = new Map([
    ['/Users/test/.t3/tools/chrome-headless-shell/mac-arm64', ['158.0.8127.9', '158.0.8127.88']],
  ]);

  const found = findHeadlessBrowser('', {
    platform: 'darwin',
    arch: 'arm64',
    headed: false,
    env: {},
    homeDir: '/Users/test',
    isExecutable: (p) => existing.has(p),
    readDirNames: (d) => dirs.get(d) || [],
    which: () => '',
  });
  assert.equal(found, chsNew);
});

test('findHeadlessBrowser prefers Playwright chromium_headless_shell over Chrome.app on macOS', () => {
  const pwShell = '/Users/test/Library/Caches/ms-playwright/chromium_headless_shell-1208/chrome-headless-shell-mac-arm64/chrome-headless-shell';
  const chromeApp = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
  const existing = new Set([pwShell, chromeApp]);
  const dirs = new Map([
    ['/Users/test/Library/Caches/ms-playwright', ['chromium_headless_shell-1208']],
  ]);

  const found = findHeadlessBrowser('', {
    platform: 'darwin',
    arch: 'arm64',
    headed: false,
    env: {},
    homeDir: '/Users/test',
    isExecutable: (p) => existing.has(p),
    readDirNames: (d) => dirs.get(d) || [],
    which: () => '',
  });
  assert.equal(found, pwShell);
});

test('findHeadlessBrowser falls back to Chrome.app on macOS when headless shell is absent', () => {
  const chromeApp = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
  const found = findHeadlessBrowser('', {
    platform: 'darwin',
    arch: 'arm64',
    headed: false,
    env: {},
    homeDir: '/Users/test',
    isExecutable: (p) => p === chromeApp,
    readDirNames: () => [],
    which: () => '',
  });
  assert.equal(found, chromeApp);
});

test('findHeadlessBrowser skips chrome-headless-shell in headed mode on macOS', () => {
  const chs = '/opt/homebrew/bin/chrome-headless-shell';
  const chromeApp = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
  const existing = new Set([chs, chromeApp]);
  const found = findHeadlessBrowser('', {
    platform: 'darwin',
    arch: 'arm64',
    headed: true,
    env: {},
    homeDir: '/Users/test',
    isExecutable: (p) => existing.has(p),
    readDirNames: () => [],
    which: (n) => (n === 'chrome-headless-shell' ? chs : ''),
  });
  assert.equal(found, chromeApp);
});

test('findHeadlessBrowser keeps Linux CI google-chrome resolution intact', () => {
  const found = findHeadlessBrowser('', {
    platform: 'linux',
    arch: 'x64',
    headed: false,
    env: {},
    homeDir: '/home/runner',
    isExecutable: (p) => p === '/usr/bin/google-chrome',
    readDirNames: () => [],
    which: (n) => (n === 'google-chrome' ? '/usr/bin/google-chrome' : ''),
  });
  assert.equal(found, '/usr/bin/google-chrome');
});

test('buildHeadlessModeArgs omits --headless=new for chrome-headless-shell and keeps it for full Chrome', () => {
  assert.deepEqual(
    buildHeadlessModeArgs('/Users/test/.t3/tools/chrome-headless-shell/mac-arm64/158.0.8127.88/chrome-headless-shell', {
      platform: 'darwin',
      headed: false,
    }),
    ['--disable-gpu'],
  );
  assert.deepEqual(
    buildHeadlessModeArgs('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', {
      platform: 'darwin',
      headed: false,
    }),
    ['--headless=new', '--disable-frame-rate-limit'],
  );
  assert.deepEqual(
    buildHeadlessModeArgs('/usr/bin/google-chrome', {
      platform: 'linux',
      headed: false,
    }),
    ['--headless=new', '--disable-gpu'],
  );
  assert.deepEqual(
    buildHeadlessModeArgs('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', {
      platform: 'darwin',
      headed: true,
    }),
    [],
  );
});

test('captureScreenshotPng uses Page.captureScreenshot on Linux and headed macOS', async () => {
  const calls = [];
  const fakePng = Buffer.from('fake-png-bytes');
  const fakeCdp = {
    async send(method, params) {
      calls.push({ method, params });
      if (method === 'Page.captureScreenshot') {
        return { data: fakePng.toString('base64') };
      }
      throw new Error(`unexpected method: ${method}`);
    },
  };

  const linuxBuf = await captureScreenshotPng(fakeCdp, { platform: 'linux', headed: false });
  assert.deepEqual(linuxBuf, fakePng);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].method, 'Page.captureScreenshot');

  calls.length = 0;
  const headedBuf = await captureScreenshotPng(fakeCdp, { platform: 'darwin', headed: true });
  assert.deepEqual(headedBuf, fakePng);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].method, 'Page.captureScreenshot');
});

test('captureScreenshotPng never calls Page.captureScreenshot on macOS headless even if printToPDF fails', async () => {
  const calls = [];
  const fakeCdp = {
    async send(method, params) {
      calls.push({ method, params });
      if (method === 'Page.printToPDF') {
        throw new Error('simulated printToPDF failure');
      }
      return {};
    },
  };

  await assert.rejects(
    () => captureScreenshotPng(fakeCdp, { platform: 'darwin', headed: false, width: 960, height: 720 }),
    /simulated printToPDF failure/,
  );
  const methods = calls.map((c) => c.method);
  assert.equal(methods.includes('Page.captureScreenshot'), false);
  assert.deepEqual(methods, [
    'Emulation.setEmulatedMedia',
    'Page.printToPDF',
    'Emulation.setEmulatedMedia',
  ]);
  assert.deepEqual(calls[0].params, { media: 'screen' });
  assert.deepEqual(calls[2].params, { media: '' });
  assert.equal(path.basename(calls[1].params.pageRanges), '1');
});
